package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/dlusignan/colima-ui/internal/dockerc"
	"github.com/dlusignan/colima-ui/internal/operations"
	"github.com/dlusignan/colima-ui/internal/store"
)

// dockerCleanupConfirmation is the fixed string a Docker clean-up must carry.
// It is compared exactly: no trimming, no case folding.
const dockerCleanupConfirmation = "clean-up-docker"

const (
	cleanupBodyLimit = 1 << 10
	// cleanupActionName is the action log name of a finished clean-up job.
	cleanupActionName = "docker.cleanup"

	// Closing lines. They are fixed text: what a step prints is built from
	// counts, never from Docker's own answer.
	cleanupDoneLine      = "Clean-up finished."
	cleanupCancelledLine = "Clean-up cancelled. Steps already finished stay done, and the step that was running may have removed some objects."
)

// CleanupJobs is the job manager as the clean-up route sees it.
// *operations.Manager satisfies it.
type CleanupJobs interface {
	SubmitTask(r operations.TaskRequest) (operations.JobSummary, error)
}

// cleanupPreviewJSON is the answer of the preview. Bytes are null when they
// cannot be stated. Counts are what a clean-up started now would select; they
// are never names.
type cleanupPreviewJSON struct {
	Containers cleanupCountBytesJSON `json:"containers"`
	Networks   struct {
		Count int `json:"count"`
	} `json:"networks"`
	Images     cleanupCountBytesJSON `json:"images"`
	BuildCache struct {
		Bytes *int64 `json:"bytes"`
	} `json:"buildCache"`
}

type cleanupCountBytesJSON struct {
	Count int    `json:"count"`
	Bytes *int64 `json:"bytes"`
}

// WithDockerCleanup registers the Docker clean-up routes:
//
//	GET  /api/profiles/{name}/docker/cleanup
//	POST /api/profiles/{name}/docker/cleanup   {"confirm":"clean-up-docker"}
//
// The preview reads (no busy check, no action log row). The run follows the
// shared Docker write rules (dockerwrite.go): profile gate, running Docker
// runtime, busy check, strict body of one key. It answers 202 with a task job
// (operations.Manager.SubmitTask, action docker-cleanup) that runs the four
// prunes in a fixed order. The job holds no profile slot. Its action log row is
// written by the job itself when it ends, with the step counts.
func WithDockerCleanup(gate ProfileGate, docker dockerc.Provider, busy ConfigBusy, audit ActionRecorder, jobs CleanupJobs) Option {
	if jobs == nil {
		panic("httpapi: WithDockerCleanup needs a job manager")
	}
	c := &cleanupRoutes{jobs: jobs, audit: audit, w: newDockerWriter(gate, docker, busy, nil)}
	return func(rt *Router) {
		rt.Handle("GET /api/profiles/{name}/docker/cleanup", c.preview)
		rt.Handle("POST /api/profiles/{name}/docker/cleanup", c.run)
	}
}

type cleanupRoutes struct {
	jobs  CleanupJobs
	audit ActionRecorder
	w     *dockerWriter
}

// sumKnown adds sizes and goes unknown on a negative one or an overflow.
func sumKnown(sizes []int64) *int64 {
	var n int64
	for _, s := range sizes {
		if s < 0 || n > 1<<63-1-s {
			return nil
		}
		n += s
	}
	return &n
}

// preview: GET /api/profiles/{name}/docker/cleanup. Four reads, one after the
// other, each failing the whole answer: a partial preview would understate what
// a clean-up removes.
//
// What is counted follows what each prune selects:
//
//  1. Containers: created, exited and dead ones (what the container prune
//     removes); bytes are the writable layers of stopped containers from the
//     usage read.
//  2. Networks: user networks that no running, paused or restarting container
//     is attached to (the predefined bridge, host and none and the ingress
//     network are never pruned). Containers a prune removes first do not count,
//     so a network only stopped containers use is included.
//  3. Images: untagged images no container uses, which is what the prune with
//     dangling=true selects; bytes add their listed sizes, which count shared
//     layers in every image, so the figure is an upper bound. An image only a
//     stopped container uses is removable after step 1 but is not counted
//     here, so the preview can understate.
//  4. Build cache: the reclaimable bytes of the usage read.
func (c *cleanupRoutes) preview(w http.ResponseWriter, r *http.Request) error {
	var out cleanupPreviewJSON
	return c.w.serve(w, r, writeSpec{
		Action: "docker.cleanup.preview", ReadOnly: true,
		Plan: func() (writePlan, error) {
			return writePlan{Result: &out, Run: func(ctx context.Context, cl dockerc.Client) error {
				cts, err := cl.Containers(ctx)
				if err != nil {
					return err
				}
				nets, err := cl.Networks(ctx)
				if err != nil {
					return err
				}
				imgs, err := cl.Images(ctx)
				if err != nil {
					return err
				}
				usage, err := cl.DiskUsageDetail(ctx)
				if err != nil {
					return err
				}
				var res cleanupPreviewJSON
				for _, ct := range cts {
					switch ct.State {
					case "created", "exited", "dead":
						res.Containers.Count++
					}
				}
				res.Containers.Bytes = usage.Containers.ReclaimableBytes
				for _, n := range nets {
					// The job prunes containers first, so only an attached
					// container the container prune keeps makes a network used.
					if n.ActiveContainers == 0 && !dockerc.ReservedNetworkName(n.Name) {
						res.Networks.Count++
					}
				}
				var sizes []int64
				for _, im := range imgs {
					if len(im.Tags) == 0 && im.Containers == 0 {
						res.Images.Count++
						sizes = append(sizes, im.SizeBytes)
					}
				}
				res.Images.Bytes = sumKnown(sizes)
				res.BuildCache.Bytes = usage.BuildCache.ReclaimableBytes
				out = res
				return nil
			}}, nil
		},
	})
}

// run: POST /api/profiles/{name}/docker/cleanup.
func (c *cleanupRoutes) run(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Confirm string }
	var out pullAcceptedJSON
	profile := r.PathValue("name")
	return c.w.serve(w, r, writeSpec{
		Action: cleanupActionName, NoAudit: true, EmptyBodyIsObject: true, BodyLimit: cleanupBodyLimit,
		Body: map[string]any{"confirm": &in.Confirm},
		Plan: func() (writePlan, error) {
			if in.Confirm != dockerCleanupConfirmation {
				return writePlan{}, errInvalidRequest(map[string]string{
					"confirm": "Send the confirmation text to clean up Docker.",
				})
			}
			return writePlan{Status: http.StatusAccepted, Result: &out,
				Run: func(_ context.Context, cl dockerc.Client) error {
					// The job outlives this request: it runs on the manager's
					// context with the client resolved above.
					sum, err := c.jobs.SubmitTask(operations.TaskRequest{
						Action: operations.ActionDockerCleanup, Profile: profile,
						Subject: operations.DockerCleanupSubject, RefuseWhileProfileBusy: true,
						Run: cleanupTask(cl, c.audit, profile),
					})
					var blocked *operations.TaskBlockedError
					var busy *operations.TaskBusyError
					switch {
					case err == nil:
						out = pullAcceptedJSON{JobID: sum.ID, Action: string(sum.Action), Profile: sum.Profile, State: string(sum.State)}
						return nil
					case errors.As(err, &blocked):
						return busyError(profile, blocked.JobID)
					case errors.Is(err, operations.ErrDuplicateTask):
						details := map[string]any{}
						if errors.As(err, &busy) && busy.JobID != "" {
							details["jobId"] = busy.JobID
						}
						return newAPIError(http.StatusConflict, "conflict",
							"A clean-up is already running on this profile.", details)
					case errors.Is(err, operations.ErrClosed):
						return newAPIError(http.StatusServiceUnavailable, "shutting_down", "The backend is shutting down.", nil)
					}
					slog.Error("docker cleanup submit failed", "error", err)
					return errInternal()
				}}, nil
		},
	})
}

// cleanupStepResult is what one prune reported. A nil count or bytes is
// unknown.
type cleanupStepResult struct {
	count *int
	bytes *int64
}

// cleanupStep is one prune of the clean-up. The list is the whole contract of
// the job: containers, networks, dangling images, build cache, in that order.
// Volumes and tagged images are not in it, and nothing here forces anything.
type cleanupStep struct {
	key      string // audit key
	title    string // label of the step's lines
	progress string
	noun     string
	run      func(ctx context.Context, c dockerc.Client) (cleanupStepResult, error)
}

func cleanupSteps() []cleanupStep {
	return []cleanupStep{
		{"containers", "Stopped containers", "Removing stopped containers...", "containers",
			func(ctx context.Context, c dockerc.Client) (cleanupStepResult, error) {
				r, err := c.PruneContainers(ctx)
				return cleanupStepResult{r.RemovedCount, r.ReclaimedBytes}, err
			}},
		{"networks", "Unused networks", "Removing unused networks...", "networks",
			func(ctx context.Context, c dockerc.Client) (cleanupStepResult, error) {
				r, err := c.PruneNetworks(ctx)
				return cleanupStepResult{count: r.RemovedCount}, err
			}},
		{"images", "Dangling images", "Removing dangling images...", "image entries",
			func(ctx context.Context, c dockerc.Client) (cleanupStepResult, error) {
				// Only untagged images: all=false sends dangling=true.
				r, err := c.PruneImages(ctx, false)
				return cleanupStepResult{r.Count, r.ReclaimedBytes}, err
			}},
		{"buildcache", "Build cache", "Clearing the build cache...", "records",
			func(ctx context.Context, c dockerc.Client) (cleanupStepResult, error) {
				r, err := c.PruneBuildCache(ctx)
				return cleanupStepResult{r.RemovedCount, r.ReclaimedBytes}, err
			}},
	}
}

// Audit words of a step that has no count.
const (
	cleanupAuditUnknown = "unknown"
	cleanupAuditFailed  = "failed"
	cleanupAuditSkipped = "skipped"
)

// cleanupResultLine writes what a finished step removed. A step Docker ran but
// whose figures could not be read says so.
func cleanupResultLine(s cleanupStep, r cleanupStepResult) string {
	if r.count == nil && r.bytes == nil {
		return s.title + ": unknown result."
	}
	var parts []string
	if r.count != nil {
		parts = append(parts, "removed "+strconv.Itoa(*r.count)+" "+s.noun)
	} else {
		parts = append(parts, "removed an unknown number of "+s.noun)
	}
	if r.bytes != nil {
		parts = append(parts, "reclaimed "+strconv.FormatInt(*r.bytes, 10)+" bytes")
	} else if s.key != "networks" {
		parts = append(parts, "reclaimed an unknown number of bytes")
	}
	return s.title + ": " + strings.Join(parts, ", ") + "."
}

// cleanupFailureText is the fixed text of a failed step: never Docker's own.
func cleanupFailureText(err error) string {
	switch {
	case errors.Is(err, dockerc.ErrDockerUnavailable), errors.Is(err, dockerc.ErrVMNotRunning),
		errors.Is(err, dockerc.ErrRuntimeNotDocker):
		return "Docker is not reachable."
	case errors.Is(err, context.DeadlineExceeded):
		return "Docker did not answer in time."
	case errors.Is(err, dockerc.ErrConflict):
		return "Docker refused the request."
	case errors.Is(err, dockerc.ErrDaemon):
		return "Docker answered with an error."
	}
	slog.Warn("docker cleanup step failed", "error", err)
	return "The step failed."
}

// cleanupTask is the job body. It runs the steps in order, one progress line and
// one result line each. A failing step is reported and the next steps still run;
// a cancelled job stops before the next step (and the call in flight is
// cancelled with it). The job ends failed when any step failed, naming the
// steps in its closing line. One action log row is written when the task ends,
// from a deferred call so that even a panic leaves a truthful "failed" row.
func cleanupTask(c dockerc.Client, audit ActionRecorder, profile string) operations.TaskFunc {
	return func(ctx context.Context, emit func(string)) (taskErr error) {
		steps := cleanupSteps()
		words := make([]string, len(steps))
		for i := range words {
			words[i] = cleanupAuditSkipped
		}
		outcome := auditFailed // what a panic leaves behind
		finished := false
		defer func() {
			if !finished && ctx.Err() != nil {
				// A panic after a cancel: the job ends cancelled, so the output
				// and the row must say so too.
				emit(cleanupCancelledLine)
				outcome = "cancelled"
			}
			recordCleanup(audit, profile, outcome, steps, words)
		}()

		var failed []string
		for i, s := range steps {
			if ctx.Err() != nil {
				finished = true
				emit(cleanupCancelledLine)
				outcome = "cancelled"
				return fmt.Errorf("clean-up cancelled: %w", ctx.Err())
			}
			emit(s.progress)
			words[i] = cleanupAuditUnknown // the call may take effect even if its answer is lost
			res, err := s.run(ctx, c)
			switch {
			case err == nil:
				emit(cleanupResultLine(s, res))
				if res.count != nil {
					words[i] = strconv.Itoa(*res.count)
				}
			case ctx.Err() != nil:
				finished = true
				emit(cleanupCancelledLine)
				outcome = "cancelled"
				return fmt.Errorf("clean-up cancelled: %w", ctx.Err())
			default:
				words[i] = cleanupAuditFailed
				failed = append(failed, s.key)
				emit(s.title + ": failed. " + cleanupFailureText(err))
			}
		}
		// A cancel that arrives after the last step finished changes nothing:
		// every step ran, so the job reports what happened (like a cancel
		// that races a clean exit anywhere else in the manager).
		if len(failed) > 0 {
			finished = true
			if ctx.Err() != nil {
				// Failures and a cancel: the job state is cancelled (the
				// manager reads the cancel request), so the line, the row and
				// the state agree. The row still shows which steps failed.
				emit(cleanupCancelledLine)
				outcome = "cancelled"
				return fmt.Errorf("clean-up cancelled: %w", ctx.Err())
			}
			emit("Clean-up finished with errors. Failed: " + strings.Join(failed, ", ") + ".")
			return errors.New("clean-up: a step failed")
		}
		finished = true
		emit(cleanupDoneLine)
		outcome = auditSuccess
		return nil
	}
}

// recordCleanup appends the clean-up's single action log row. The detail is
// built from fixed words and counts only.
func recordCleanup(audit ActionRecorder, profile, outcome string, steps []cleanupStep, words []string) {
	if audit == nil {
		return
	}
	parts := make([]string, len(steps))
	for i, s := range steps {
		parts[i] = s.key + "=" + words[i]
	}
	detail := strings.Join(parts, " ")
	ctx, cancel := context.WithTimeout(context.Background(), auditTimeout)
	defer cancel()
	e := store.ActionEntry{Profile: profile, Action: cleanupActionName, Outcome: outcome, Detail: &detail}
	if err := audit.AppendAction(ctx, e); err != nil {
		slog.Error("action log append failed", "action", cleanupActionName, "error", err)
	}
}
