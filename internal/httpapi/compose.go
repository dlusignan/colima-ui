package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
	"github.com/dlusignan/colima-ui/internal/operations"
)

const (
	// MaxComposeJobsPerProfile is how many Compose project jobs may run on one
	// profile at the same time, across all projects and verbs. A third answers
	// 409 conflict. One project never runs two jobs at once.
	MaxComposeJobsPerProfile = 2

	// ComposeRemoveConfirmation is the fixed string a project remove must
	// carry. It is compared exactly: no trimming, no case folding.
	ComposeRemoveConfirmation = "remove-project"

	composeBodyLimit    = 1 << 10
	composeGroup        = "compose"
	composeNoProjectMsg = "No such Compose project."
)

// Defaults of the wait before a start that depends on a healthy or completed
// service. Tests shorten them through WithComposeWait.
const (
	defaultComposeWait = 60 * time.Second
	defaultComposePoll = time.Second
)

// ComposeJobs is the job manager as the Compose routes see it.
// *operations.Manager satisfies it.
type ComposeJobs interface {
	SubmitTask(r operations.TaskRequest) (operations.JobSummary, error)
}

// ComposeOption customizes WithComposeProjects.
type ComposeOption func(*composeRoutes)

// WithComposeWait sets how long a start waits for a dependency that must be
// healthy or completed (default 60 seconds) and how often it looks (default 1
// second). It exists for tests; non-positive values keep the defaults.
func WithComposeWait(timeout, poll time.Duration) ComposeOption {
	return func(c *composeRoutes) {
		if timeout > 0 {
			c.wait = timeout
		}
		if poll > 0 {
			c.poll = poll
		}
	}
}

// composeVerb ties one route to its job action and its action log names.
type composeVerb struct {
	word   string // "start", used in the route, the log row and the text
	action operations.Action
}

var (
	composeStart   = composeVerb{"start", operations.ActionComposeStart}
	composeStop    = composeVerb{"stop", operations.ActionComposeStop}
	composeRestart = composeVerb{"restart", operations.ActionComposeRestart}
	composeRemove  = composeVerb{"remove", operations.ActionComposeRemove}
)

// WithComposeProjects registers the Compose project routes:
//
//	POST /api/profiles/{name}/compose/{project}/start
//	POST /api/profiles/{name}/compose/{project}/stop
//	POST /api/profiles/{name}/compose/{project}/restart
//	POST /api/profiles/{name}/compose/{project}/remove   {"confirm":"remove-project"}
//
// Each answers 202 with a task job (operations.Manager.SubmitTask): it holds no
// profile slot, streams one progress line per container, can be cancelled and
// is awaited at shutdown, like an image pull. The route goes through the shared
// Docker write rules (dockerwrite.go: profile gate, running Docker runtime,
// busy check, strict body), after the project name has been checked against
// ^[a-z0-9][a-z0-9_-]*$ (404 otherwise, before any Docker call).
//
// The client names the project, never a container: the server lists the
// containers that carry the project label with a typed filter and acts on
// exactly those (see composetask.go for order, waiting and failure rules). A
// project with no containers is 404. A remove is refused with 409 invalid_state
// (details.reason project_running) while any container of the project is not
// stopped, and is never forced and never removes volumes. At most one job per
// profile and project and MaxComposeJobsPerProfile per profile run at once, and
// a start, stop, restart or delete job on the profile refuses them (409
// profile_busy). The per-job action log row (docker.compose.<verb>) is written by
// the manager's observer when the job ends; audit, when not nil, also gets the
// per-container rows the container routes write.
func WithComposeProjects(gate ProfileGate, docker dockerc.Provider, busy ConfigBusy, jobs ComposeJobs, audit ActionRecorder, opts ...ComposeOption) Option {
	if jobs == nil {
		panic("httpapi: WithComposeProjects needs a job manager")
	}
	c := &composeRoutes{jobs: jobs, audit: audit, w: newDockerWriter(gate, docker, busy, nil),
		wait: defaultComposeWait, poll: defaultComposePoll}
	for _, o := range opts {
		o(c)
	}
	return func(rt *Router) {
		rt.Handle("POST /api/profiles/{name}/compose/{project}/start", c.handler(composeStart))
		rt.Handle("POST /api/profiles/{name}/compose/{project}/stop", c.handler(composeStop))
		rt.Handle("POST /api/profiles/{name}/compose/{project}/restart", c.handler(composeRestart))
		rt.Handle("POST /api/profiles/{name}/compose/{project}/remove", c.handler(composeRemove))
	}
}

type composeRoutes struct {
	jobs  ComposeJobs
	audit ActionRecorder
	w     *dockerWriter
	wait  time.Duration
	poll  time.Duration
}

func composeProjectNotFound() *APIError {
	return newAPIError(http.StatusNotFound, "not_found", composeNoProjectMsg, map[string]any{})
}

func (c *composeRoutes) handler(v composeVerb) apiHandler {
	return func(w http.ResponseWriter, r *http.Request) error {
		profile := r.PathValue("name")
		project := r.PathValue("project")
		// A hostile name stops here: nothing below, and no Docker call, sees it.
		if !dockerc.ValidComposeProject(project) {
			return composeProjectNotFound()
		}
		var in struct{ Confirm string }
		var out pullAcceptedJSON
		spec := writeSpec{
			Action: "docker.compose." + v.word, NoAudit: true,
			Plan: func() (writePlan, error) {
				if v == composeRemove && in.Confirm != ComposeRemoveConfirmation {
					return writePlan{}, errInvalidRequest(map[string]string{
						"confirm": "Send the confirmation text to remove the containers of this project.",
					})
				}
				return writePlan{Status: http.StatusAccepted, Result: &out,
					Run: func(ctx context.Context, cl dockerc.Client) error {
						sum, err := c.submit(ctx, cl, profile, project, v)
						if err != nil {
							return err
						}
						out = pullAcceptedJSON{JobID: sum.ID, Action: string(sum.Action), Profile: sum.Profile, State: string(sum.State)}
						return nil
					}}, nil
			},
		}
		if v == composeRemove {
			spec.EmptyBodyIsObject = true
			spec.BodyLimit = composeBodyLimit
			spec.Body = map[string]any{"confirm": &in.Confirm}
		} else {
			spec.EmptyBodyOnly = true
		}
		return c.w.serve(w, r, spec)
	}
}

// submit checks the project against Docker for a clean answer and submits the
// job. The job reads the project again inside itself and is authoritative.
func (c *composeRoutes) submit(ctx context.Context, cl dockerc.Client, profile, project string, v composeVerb) (operations.JobSummary, error) {
	rd, ok := cl.(dockerc.ComposeReader)
	if !ok {
		slog.Error("docker client cannot list compose projects")
		return operations.JobSummary{}, errInternal()
	}
	members, err := rd.ComposeProject(ctx, project)
	if err != nil {
		return operations.JobSummary{}, err
	}
	if len(members) == 0 {
		return operations.JobSummary{}, composeProjectNotFound()
	}
	if v == composeRemove && !allStopped(members) {
		return operations.JobSummary{}, projectRunningError()
	}
	sum, err := c.jobs.SubmitTask(operations.TaskRequest{
		Action: v.action, Profile: profile, Subject: project, Group: composeGroup,
		MaxPerProfile:             MaxComposeJobsPerProfile,
		RefuseWhileProfileRunning: profileLifecycleActions,
		Run:                       composeTask(profile, project, v, cl, c.audit, composeTimings{wait: c.wait, poll: c.poll}),
	})
	var blocked *operations.TaskBlockedError
	var busy *operations.TaskBusyError
	switch {
	case err == nil:
		return sum, nil
	case errors.As(err, &blocked):
		return operations.JobSummary{}, busyError(profile, blocked.JobID)
	case errors.Is(err, operations.ErrDuplicateTask):
		details := map[string]any{"name": project}
		if errors.As(err, &busy) && busy.JobID != "" {
			details["jobId"] = busy.JobID
		}
		return operations.JobSummary{}, newAPIError(http.StatusConflict, "conflict",
			"A job is already running on this Compose project.", details)
	case errors.Is(err, operations.ErrTooManyTasks):
		return operations.JobSummary{}, newAPIError(http.StatusConflict, "conflict",
			"Too many Compose jobs are running on this profile. Wait for one to finish.",
			map[string]any{"limit": MaxComposeJobsPerProfile})
	case errors.Is(err, operations.ErrClosed):
		return operations.JobSummary{}, newAPIError(http.StatusServiceUnavailable, "shutting_down", "The backend is shutting down.", nil)
	}
	slog.Error("compose job submit failed", "error", err)
	return operations.JobSummary{}, errInternal()
}

// profileLifecycleActions are the colima jobs that refuse a Compose job on the
// same profile: they change whether Docker runs at all.
var profileLifecycleActions = []operations.Action{
	operations.ActionStart, operations.ActionStop, operations.ActionRestart,
	operations.ActionDelete, operations.ActionCreate,
}

func projectRunningError() *APIError {
	return newAPIError(http.StatusConflict, "invalid_state",
		"Some containers of this project are not stopped. Stop the project first.",
		map[string]any{"status": "running", "reason": "project_running"})
}

// stoppedStates are the list states of a container that is certainly not
// running. Anything else, including a state that cannot be read, is not stopped
// (fail closed).
var stoppedStates = map[string]bool{"created": true, "exited": true, "dead": true}

func allStopped(ms []dockerc.ComposeMember) bool {
	for _, m := range ms {
		if !stoppedStates[m.State] {
			return false
		}
	}
	return true
}
