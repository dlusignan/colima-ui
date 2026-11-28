package operations

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dlusignan/colima-ui/internal/colima"
)

// TaskFunc is the work of a task job. It must stop when ctx ends. emit adds one
// output line to the job; it never blocks past ctx. A nil return means the task
// succeeded, an error from a task whose ctx ended means cancelled, any other
// error means failed. A panic is recovered and fails the task.
type TaskFunc func(ctx context.Context, emit func(line string)) error

// TaskRequest starts a job that is not a colima process, such as an image pull.
// Task jobs share the job table, output capture, cancel, subscriptions,
// observers and shutdown of colima jobs, but they do NOT take the profile's
// slot: a pull must not block start, stop or restart, and the slot is not meant
// for Docker work. They are limited on their own instead.
type TaskRequest struct {
	Action  Action
	Profile string
	// Subject names what the task works on. The submitter validates it. At
	// most one running task per profile, action and subject exists.
	Subject string
	// MaxPerProfile is how many tasks of this action may run on this profile at
	// once. Zero or negative means no limit.
	MaxPerProfile int
	// RefuseWhileRunning lists colima job actions that, while one runs on any
	// profile, make SubmitTask fail with *TaskBlockedError. The check happens
	// under the same mutex as the limits, so it cannot race the reservation.
	RefuseWhileRunning []Action
	// RefuseWhileProfileBusy makes SubmitTask fail with *TaskBlockedError while
	// ANY colima job holds THIS profile's slot (start, stop, restart, create,
	// update, delete, the Kubernetes verbs). Checked under the same mutex as the
	// limits, like RefuseWhileRunning. It is a start-time check only: a job that
	// takes the slot later does not stop a task that is already running.
	RefuseWhileProfileBusy bool
	// Group, when set, replaces the action in the limit key, so several
	// actions share one MaxPerProfile limit and one duplicate check per
	// subject (the four Compose project actions share "compose": one job per
	// project, at most N per profile).
	Group string
	Run   TaskFunc
}

// emitAfterCancelWait bounds how long a line emitted after cancel waits for
// the pump.
const emitAfterCancelWait = 100 * time.Millisecond

func taskGroupKey(profile string, a Action, group string) string {
	if group != "" {
		return slotKey(profile) + "\x00group:" + group
	}
	return slotKey(profile) + "\x00" + string(a)
}

// SubmitTask starts a task job. It fails with ErrClosed after Shutdown,
// ErrDuplicateTask when the same subject is already running on the profile, and
// ErrTooManyTasks when the profile already runs MaxPerProfile tasks of the
// action. The limits are reserved under the manager mutex and released when the
// job's final state is recorded, whatever way it ended. The task runs under the
// manager's own context, never the caller's.
func (m *Manager) SubmitTask(r TaskRequest) (JobSummary, error) {
	if r.Run == nil {
		return JobSummary{}, fmt.Errorf("operations: task has no function")
	}
	m.mu.Lock()
	if err := m.checkTaskLocked(r); err != nil {
		m.mu.Unlock()
		return JobSummary{}, err
	}
	group := taskGroupKey(r.Profile, r.Action, r.Group)
	dup := group + "\x00" + r.Subject
	id := m.allocIDLocked()
	if id == "" {
		m.mu.Unlock()
		return JobSummary{}, ErrIDExhausted
	}
	ctx, cancel := context.WithCancel(m.base)
	td := &taskDetail{}
	ctx = context.WithValue(ctx, taskDetailKey{}, td)
	j := &job{
		id:        id,
		profile:   r.Profile,
		action:    r.Action,
		subject:   r.Subject,
		groupKey:  group,
		dupKey:    dup,
		cancel:    cancel,
		recorded:  make(chan struct{}),
		state:     StateRunning,
		startedAt: m.opts.Now(),
		ring:      newOutputRing(m.opts.MaxLines, m.opts.MaxBytes),
	}
	m.tasks[group]++
	m.taskKeys[dup] = id
	if r.Action == ActionCachePrune {
		m.pruneID = id
	}
	m.jobs[id] = j
	m.wg.Add(1)
	m.mu.Unlock()

	// The snapshot is taken before the task can run, so a task that ends at
	// once is still reported as running to the caller that started it.
	sum := j.summary()
	proc := startTaskProc(ctx, cancel, r.Run)
	proc.detail = td
	j.setProc(proc)
	go m.pump(j, proc)
	return sum, nil
}

// checkTaskLocked runs the refusals of SubmitTask that do not reserve anything:
// ErrClosed, *TaskBlockedError, then ErrDuplicateTask and ErrTooManyTasks (both
// as *TaskBusyError). The manager mutex must be held.
func (m *Manager) checkTaskLocked(r TaskRequest) error {
	if m.closed {
		return ErrClosed
	}
	for _, s := range m.slots {
		if s.job != nil && slices.Contains(r.RefuseWhileRunning, s.job.action) {
			return &TaskBlockedError{Action: s.job.action, Profile: s.job.profile, JobID: s.job.id}
		}
	}
	if r.RefuseWhileProfileBusy {
		if s, ok := m.slots[slotKey(r.Profile)]; ok && s.job != nil {
			return &TaskBlockedError{Action: s.job.action, Profile: s.job.profile, JobID: s.job.id}
		}
	}
	group := taskGroupKey(r.Profile, r.Action, r.Group)
	if id, ok := m.taskKeys[group+"\x00"+r.Subject]; ok {
		return &TaskBusyError{Err: ErrDuplicateTask, JobID: id}
	}
	if r.MaxPerProfile > 0 && m.tasks[group] >= r.MaxPerProfile {
		id := ""
		if r.Action == ActionCachePrune {
			id = m.pruneID
		}
		return &TaskBusyError{Err: ErrTooManyTasks, JobID: id}
	}
	return nil
}

// CheckTask reports what SubmitTask would refuse right now, without starting or
// reserving anything (Run is not read). It lets a route answer a clean 409 before
// it does slow work. It is advisory: SubmitTask stays authoritative.
func (m *Manager) CheckTask(r TaskRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.checkTaskLocked(r)
}

// releaseTaskLocked gives back the limits a task job held. The manager mutex
// must be held. It is a no-op for colima jobs and safe to call twice.
func (m *Manager) releaseTaskLocked(j *job) {
	if j.groupKey == "" {
		return
	}
	if m.tasks[j.groupKey] > 0 {
		m.tasks[j.groupKey]--
		if m.tasks[j.groupKey] == 0 {
			delete(m.tasks, j.groupKey)
		}
	}
	delete(m.taskKeys, j.dupKey)
	if m.pruneID == j.id {
		m.pruneID = ""
	}
	j.groupKey, j.dupKey = "", ""
}

// taskProc adapts a TaskFunc to colima.Process so the colima pump runs it.
type taskProc struct {
	lines  chan string
	cancel context.CancelFunc
	once   sync.Once
	done   chan struct{}
	exit   colima.Exit
	// notRun is written before done closes: the task ended with ErrTaskNotRun.
	notRun bool
	detail *taskDetail
}

type taskDetailKey struct{}

// taskDetail holds the fixed audit text a task sets about its own work.
type taskDetail struct {
	mu sync.Mutex
	s  string
}

// SetTaskDetail records a short text for the action log row of a task job (for
// example counts of what the task did). The last call wins. The task must build
// it from validated parts only: the action log keeps printable ASCII and drops
// anything else. It is a no-op outside a task job.
func SetTaskDetail(ctx context.Context, s string) {
	if td, ok := ctx.Value(taskDetailKey{}).(*taskDetail); ok {
		td.mu.Lock()
		td.s = s
		td.mu.Unlock()
	}
}

// TaskDetail returns what the task set with SetTaskDetail. It is read after Wait.
func (p *taskProc) TaskDetail() string {
	if p.detail == nil {
		return ""
	}
	p.detail.mu.Lock()
	defer p.detail.mu.Unlock()
	return p.detail.s
}

func startTaskProc(ctx context.Context, cancel context.CancelFunc, run TaskFunc) *taskProc {
	p := &taskProc{lines: make(chan string), cancel: cancel, done: make(chan struct{})}
	emit := func(line string) {
		// A task that outruns the pump waits for it. After cancel the pump is
		// still draining, so a line sent now (a task's closing message) is
		// delivered, with a short bound in case it is not.
		line = strings.TrimRight(line, "\r\n")
		select {
		case p.lines <- line:
		case <-ctx.Done():
			t := time.NewTimer(emitAfterCancelWait)
			defer t.Stop()
			select {
			case p.lines <- line:
			case <-t.C:
			}
		}
	}
	go func() {
		err := runRecovered(ctx, emit, run)
		p.notRun = errors.Is(err, ErrTaskNotRun)
		switch {
		case err == nil:
			p.exit = colima.Exit{ExitCode: 0}
		case ctx.Err() != nil:
			p.exit = colima.Exit{ExitCode: -1, Killed: true}
		default:
			p.exit = colima.Exit{ExitCode: 1}
		}
		close(p.lines)
		close(p.done)
	}()
	return p
}

func runRecovered(ctx context.Context, emit func(string), run TaskFunc) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			slog.Error("operations: task panicked", "panic", fmt.Sprintf("%T", rec))
			err = fmt.Errorf("operations: task panicked")
		}
	}()
	return run(ctx, emit)
}

func (p *taskProc) Lines() <-chan string { return p.lines }

func (p *taskProc) Wait() (colima.Exit, error) {
	<-p.done
	return p.exit, nil
}

func (p *taskProc) Cancel() { p.once.Do(p.cancel) }

// NotRun reports that the task ended with ErrTaskNotRun. It is read after Wait.
func (p *taskProc) NotRun() bool { return p.notRun }
