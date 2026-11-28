package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
	"github.com/dlusignan/colima-ui/internal/operations"
	"github.com/dlusignan/colima-ui/internal/store"
)

// composeTimings are the waiting rules of a start.
type composeTimings struct{ wait, poll time.Duration }

// errComposeFailed ends a job whose failure line has been written.
var errComposeFailed = errors.New("compose job failed")

// composeRun is the state of one Compose project job.
type composeRun struct {
	profile, project string
	verb             composeVerb
	c                dockerc.Client
	audit            ActionRecorder
	t                composeTimings
	emit             func(string)

	total int
	// attempted counts mutating Docker calls that may have changed something.
	// A job that ends with none is reported as not run.
	attempted int
	started   int
	stopped   int
	removed   int
	skipped   int
	failed    int
	// closed is set once a closing line has been written.
	closed bool
}

// composeTask is the body of a Compose project job. It resolves the project's
// containers itself from the label (never from client input), orders them by
// the depends_on label and runs the existing validated per-container Docker
// operations one by one:
//
//  1. start: dependencies first. A container that others need healthy or
//     completed is waited for (up to the wait timeout, cancellable) before the
//     container that needs it starts.
//  2. stop and remove: reverse of the start order.
//  3. restart: stop everything (reverse order), then start everything.
//
// Containers already in the target state are skipped. The first failure ends the
// job: its dependants are not touched and the containers already done stay as
// they are. A cancel is checked between containers and inside every call. A job
// that never changed anything (the project could not be read, a remove found a
// running container, a cancel before the first call) wraps ErrTaskNotRun, so no
// log row claims work happened. Every end writes one closing line.
func composeTask(profile, project string, v composeVerb, c dockerc.Client, audit ActionRecorder, t composeTimings) operations.TaskFunc {
	return func(ctx context.Context, emit func(string)) error {
		r := &composeRun{profile: profile, project: project, verb: v, c: c, audit: audit, t: t, emit: emit}
		err := r.run(ctx)
		switch {
		case err == nil:
		case !r.closed && ctx.Err() != nil:
			r.emit(fmt.Sprintf("Project %s %s cancelled after %d of %d containers.", project, v.word, r.done(), r.total))
		case !r.closed:
			r.emit(fmt.Sprintf("error: project %s %s did not finish.", project, v.word))
		}
		operations.SetTaskDetail(ctx, r.detail(err))
		if err != nil && r.attempted == 0 {
			return fmt.Errorf("%w: %w", operations.ErrTaskNotRun, err)
		}
		return err
	}
}

func (r *composeRun) done() int { return r.started + r.stopped + r.removed + r.skipped }

// detail is the action log text: the project and counts, never a label value
// other than the project name and never Docker text.
func (r *composeRun) detail(err error) string {
	if err != nil && r.attempted == 0 {
		return "project=" + r.project + " not run"
	}
	var counts string
	switch r.verb {
	case composeStart:
		counts = fmt.Sprintf("started=%d", r.started)
	case composeStop:
		counts = fmt.Sprintf("stopped=%d", r.stopped)
	case composeRestart:
		counts = fmt.Sprintf("stopped=%d started=%d", r.stopped, r.started)
	case composeRemove:
		counts = fmt.Sprintf("removed=%d", r.removed)
	}
	return fmt.Sprintf("project=%s %s skipped=%d failed=%d of %d", r.project, counts, r.skipped, r.failed, r.total)
}

// closing writes the last line of the job.
func (r *composeRun) closing(line string) {
	r.closed = true
	r.emit(line)
}

func (r *composeRun) fail(line string) error {
	r.failed++
	r.closing(line)
	return errComposeFailed
}

func (r *composeRun) run(ctx context.Context) error {
	rd, ok := r.c.(dockerc.ComposeReader)
	if !ok {
		slog.Error("docker client cannot list compose projects")
		return r.fail("error: the project could not be read.")
	}
	members, err := rd.ComposeProject(ctx, r.project)
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, dockerc.ErrProjectTooLarge):
		return r.fail(fmt.Sprintf("error: the project has more than %d containers, which a project job does not manage.", dockerc.MaxComposeMembers))
	case err != nil:
		slog.Warn("compose project read failed", "error", err)
		return r.fail("error: the containers of the project could not be read.")
	case len(members) == 0:
		return r.fail("error: the project has no containers.")
	}
	r.total = len(members)
	if r.verb == composeRemove && !allStopped(members) {
		return r.fail("error: some containers are not stopped, nothing was removed.")
	}
	steps := dockerc.PlanComposeStart(members)
	var runErr error
	switch r.verb {
	case composeStart:
		runErr = r.startAll(ctx, steps, true)
	case composeStop:
		runErr = r.stopAll(ctx, dockerc.ReverseSteps(steps))
	case composeRestart:
		if runErr = r.stopAll(ctx, dockerc.ReverseSteps(steps)); runErr == nil {
			runErr = r.startAll(ctx, steps, false)
		}
	case composeRemove:
		runErr = r.removeAll(ctx, dockerc.ReverseSteps(steps))
	}
	if runErr != nil {
		return runErr
	}
	r.closing(r.successLine())
	return nil
}

func (r *composeRun) successLine() string {
	switch r.verb {
	case composeStart:
		return fmt.Sprintf("Project %s started: %d started, %d already running.", r.project, r.started, r.skipped)
	case composeStop:
		return fmt.Sprintf("Project %s stopped: %d stopped, %d already stopped.", r.project, r.stopped, r.skipped)
	case composeRestart:
		return fmt.Sprintf("Project %s restarted: %d stopped, %d started.", r.project, r.stopped, r.started)
	}
	return fmt.Sprintf("Project %s removed: %d containers removed, %d already gone. Volumes were kept.", r.project, r.removed, r.skipped)
}

// label names a container in a line: its service, else its name, else its short
// id. All three are validated tokens.
func composeLabel(m dockerc.ComposeMember) string {
	if m.Service != "" {
		return m.Service
	}
	if m.Name != "" {
		return m.Name
	}
	return m.FullID[:12]
}

func isRunningState(s string) bool { return s == "running" || s == "restarting" || s == "paused" }

func (r *composeRun) startAll(ctx context.Context, steps []dockerc.ComposeStep, skipRunning bool) error {
	for i, st := range steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		m, name, pos := st.Member, composeLabel(st.Member), fmt.Sprintf("(%d of %d)", i+1, len(steps))
		// A pure start leaves alone what is already up (running, or being
		// restarted by its own policy) and what is paused (Docker refuses to
		// start it; unpausing is the container route's job). Both are named, not
		// failed.
		if skipRunning && (m.State == "running" || m.State == "restarting") {
			r.emit(fmt.Sprintf("Skipping %s, already running %s", name, pos))
			r.skipped++
			continue
		}
		if skipRunning && m.State == "paused" {
			r.emit(fmt.Sprintf("Skipping %s, paused (unpause it first) %s", name, pos))
			r.skipped++
			continue
		}
		if err := r.waitFor(ctx, st); err != nil {
			return err
		}
		r.emit(fmt.Sprintf("Starting %s %s", name, pos))
		changed, err := r.c.StartContainer(ctx, m.FullID)
		r.audited("start", m.FullID, "changed", changed, err)
		if err != nil {
			return r.containerFailed(ctx, "start", name, err)
		}
		if changed {
			r.started++
		} else {
			r.skipped++
		}
	}
	return nil
}

func (r *composeRun) stopAll(ctx context.Context, steps []dockerc.ComposeStep) error {
	for i, st := range steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		m, name, pos := st.Member, composeLabel(st.Member), fmt.Sprintf("(%d of %d)", i+1, len(steps))
		if m.State != "" && !isRunningState(m.State) {
			r.emit(fmt.Sprintf("Skipping %s, already stopped %s", name, pos))
			if r.verb == composeStop {
				r.skipped++
			}
			continue
		}
		r.emit(fmt.Sprintf("Stopping %s %s", name, pos))
		changed, err := r.c.StopContainer(ctx, m.FullID)
		r.audited("stop", m.FullID, "changed", changed, err)
		if err != nil {
			return r.containerFailed(ctx, "stop", name, err)
		}
		if changed {
			r.stopped++
		} else if r.verb == composeStop {
			r.skipped++
		}
	}
	return nil
}

func (r *composeRun) removeAll(ctx context.Context, steps []dockerc.ComposeStep) error {
	for i, st := range steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		m, name, pos := st.Member, composeLabel(st.Member), fmt.Sprintf("(%d of %d)", i+1, len(steps))
		r.emit(fmt.Sprintf("Removing %s %s", name, pos))
		err := r.c.RemoveContainer(ctx, m.FullID)
		r.audited("remove", m.FullID, "removed", err == nil, err)
		switch {
		case err == nil:
			r.removed++
		case errors.Is(err, dockerc.ErrObjectNotFound) && ctx.Err() == nil:
			r.skipped++ // it vanished since the list: gone is what was asked
		default:
			return r.containerFailed(ctx, "remove", name, err)
		}
	}
	return nil
}

// containerFailed handles the error of a mutating call (audited has already
// counted it as attempted unless Docker certainly did nothing). A cancel is left
// to the caller's cancelled line.
func (r *composeRun) containerFailed(ctx context.Context, verb, name string, err error) error {
	if ctx.Err() != nil {
		return err
	}
	var why string
	switch {
	case errors.Is(err, dockerc.ErrConflict):
		why = "Docker refused to " + verb + " " + name + " in its current state."
	case errors.Is(err, dockerc.ErrObjectNotFound):
		why = name + " no longer exists."
	case errors.Is(err, dockerc.ErrVMNotRunning), errors.Is(err, dockerc.ErrRuntimeNotDocker), errors.Is(err, dockerc.ErrDockerUnavailable):
		why = "Docker is not reachable."
	case errors.Is(err, context.DeadlineExceeded):
		why = "Docker did not answer in time."
	default:
		slog.Warn("compose container action failed", "verb", verb, "error", err)
		why = "Docker could not " + verb + " " + name + "."
	}
	return r.fail("error: " + why + " Nothing further was run.")
}

// audited writes the per-container action log row the container routes write
// for the same verb and counts a call that may have changed something. changed
// is only meaningful when err is nil.
func (r *composeRun) audited(verb, id, key string, changed bool, err error) {
	// Only a call that changed something, or may have, is an attempt: a 304
	// no-op (changed false) and a refusal Docker made before doing anything are
	// not, so a job made of those alone is still reported as not run.
	if (err == nil && changed) || (err != nil && !refusedBeforeWork(err)) {
		r.attempted++
	}
	if r.audit == nil {
		return
	}
	var state string
	switch {
	case err == nil && changed:
		state = "true"
	case err == nil || refusedBeforeWork(err):
		state = "false"
	default:
		state = "unknown"
	}
	detail := id[:12] + " " + key + "=" + state
	e := store.ActionEntry{Profile: r.profile, Action: "docker.container." + verb, Outcome: auditSuccess, Detail: &detail}
	if err != nil {
		e.Outcome = auditFailed
	}
	actx, cancel := context.WithTimeout(context.WithoutCancel(context.Background()), auditTimeout)
	defer cancel()
	if aerr := r.audit.AppendAction(actx, e); aerr != nil {
		slog.Error("action log append failed", "action", e.Action, "error", aerr)
	}
}

// waitFor waits, before a container starts, for every dependency it needs
// healthy or completed.
func (r *composeRun) waitFor(ctx context.Context, st dockerc.ComposeStep) error {
	for _, w := range st.Waits {
		wantWord := "healthy"
		if w.Condition == dockerc.ConditionCompleted {
			wantWord = "completed"
		}
		r.emit(fmt.Sprintf("Waiting for %s to be %s", w.Service, wantWord))
		wctx, cancel := context.WithTimeout(ctx, r.t.wait)
		err := r.waitTargets(wctx, w)
		cancel()
		if err == nil {
			continue
		}
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, context.DeadlineExceeded):
			return r.fail(fmt.Sprintf("error: %s did not become %s in time. %s was not started.", w.Service, wantWord, composeLabel(st.Member)))
		}
		var ce *composeWaitError
		if errors.As(err, &ce) {
			return r.fail(fmt.Sprintf("error: %s %s. %s was not started.", w.Service, ce.why, composeLabel(st.Member)))
		}
		return r.fail(fmt.Sprintf("error: the state of %s could not be read. %s was not started.", w.Service, composeLabel(st.Member)))
	}
	return nil
}

// composeWaitError is a dependency that can no longer meet its condition. why
// is fixed text.
type composeWaitError struct{ why string }

func (e *composeWaitError) Error() string { return e.why }

func (r *composeRun) waitTargets(ctx context.Context, w dockerc.ComposeWait) error {
	for _, id := range w.Targets {
		for {
			d, err := r.c.InspectContainer(ctx, id)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				slog.Warn("compose wait could not inspect", "error", err)
				return err
			}
			met, why := composeConditionMet(w.Condition, d)
			if why != "" {
				return &composeWaitError{why: why}
			}
			if met {
				break
			}
			t := time.NewTimer(r.t.poll)
			select {
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			case <-t.C:
			}
		}
	}
	return nil
}

// composeConditionMet reads one inspect answer. why is not empty when the
// condition can never be met (so waiting longer is pointless).
func composeConditionMet(cond string, d dockerc.ContainerDetail) (met bool, why string) {
	switch cond {
	case dockerc.ConditionHealthy:
		switch {
		case d.Health == "healthy":
			return true, ""
		case d.Health == "unhealthy":
			return false, "reported unhealthy"
		case d.Status == "exited" || d.Status == "dead":
			return false, "stopped before it became healthy"
		case (d.Health == "" || d.Health == "none") && d.Status == "running":
			return false, "has no health check to wait for"
		}
	case dockerc.ConditionCompleted:
		switch {
		case d.Status == "exited" && d.ExitCode == 0:
			return true, ""
		case d.Status == "exited":
			return false, fmt.Sprintf("exited with code %d", d.ExitCode)
		case d.Status == "dead":
			return false, "is dead"
		}
	}
	return false, ""
}
