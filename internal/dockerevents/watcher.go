package dockerevents

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
	"github.com/dlusignan/colima-ui/internal/events"
)

// Defaults of Options.
const (
	DefaultCoalesce   = 250 * time.Millisecond
	DefaultQueue      = 256
	DefaultMinBackoff = time.Second
	DefaultMaxBackoff = 30 * time.Second
	// DefaultStableAfter is how long a connection must live, without ever
	// delivering an event, to count as healthy and reset the backoff.
	DefaultStableAfter = 60 * time.Second
	// DefaultReopen is how often a healthy stream is closed and opened again,
	// so a half-open socket cannot stay silent forever.
	DefaultReopen = 5 * time.Minute
	// DefaultWarnEvery is the least time between two outage warnings of a profile.
	DefaultWarnEvery = 5 * time.Minute
)

// ClientSource gives the Docker client of a profile (satisfied by
// *sampler.ClientCache, so the sampler and the watcher share one client).
type ClientSource interface {
	Get(ctx context.Context, profile string) (dockerc.Client, error)
	// Drop forgets the client after a broken socket, so the next Get resolves it again.
	Drop(profile string)
	// Probe resolves the profile's endpoint afresh: nil when the VM runs
	// Docker, dockerc.ErrVMNotRunning or dockerc.ErrRuntimeNotDocker when it
	// does not, another error when the engine cannot be reached.
	Probe(ctx context.Context, profile string) error
}

// Publisher receives the messages (satisfied by *events.Hub). Publish must not
// block.
type Publisher interface{ Publish(e events.Event) }

// Options configures a Watcher. Every field is optional; the time fields and
// hooks exist for tests.
type Options struct {
	Logger     *slog.Logger
	Coalesce   time.Duration // default 250 ms
	QueueSize  int           // default 256
	MinBackoff time.Duration // default 1 s
	MaxBackoff time.Duration // default 30 s
	// StableAfter: a connection that lived this long, or delivered an event,
	// resets the backoff. Default 60 s.
	StableAfter time.Duration
	Reopen      time.Duration // periodic re-open of a stream; default 5 min
	WarnEvery   time.Duration // least time between two outage warnings; default 5 min
	// AfterFunc calls f after d unless the returned stop is called first.
	// Default time.AfterFunc.
	AfterFunc func(d time.Duration, f func()) (stop func())
	Now       func() time.Time
	// Jitter turns the backoff into the wait. Default: a random value between
	// half and all of it.
	Jitter func(time.Duration) time.Duration
	// Sleep waits d or until ctx ends, and reports whether the wait completed.
	Sleep func(ctx context.Context, d time.Duration) bool
}

// Watcher runs one event stream per running Docker profile.
type Watcher struct {
	src  ClientSource
	pub  Publisher
	opts Options
	logs *logOnce

	mu     sync.Mutex
	closed bool
	procs  map[string]context.CancelFunc
	wg     sync.WaitGroup
}

// New returns a Watcher with no profiles. Call Sync to start streams and Stop
// to end them.
func New(src ClientSource, pub Publisher, opts Options) *Watcher {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.Coalesce <= 0 {
		opts.Coalesce = DefaultCoalesce
	}
	if opts.QueueSize <= 0 {
		opts.QueueSize = DefaultQueue
	}
	if opts.MinBackoff <= 0 {
		opts.MinBackoff = DefaultMinBackoff
	}
	if opts.MaxBackoff < opts.MinBackoff {
		opts.MaxBackoff = max(DefaultMaxBackoff, opts.MinBackoff)
	}
	if opts.StableAfter <= 0 {
		opts.StableAfter = DefaultStableAfter
	}
	if opts.Reopen <= 0 {
		opts.Reopen = DefaultReopen
	}
	if opts.WarnEvery <= 0 {
		opts.WarnEvery = DefaultWarnEvery
	}
	if opts.AfterFunc == nil {
		opts.AfterFunc = func(d time.Duration, f func()) func() {
			t := time.AfterFunc(d, f)
			return func() { t.Stop() }
		}
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Jitter == nil {
		opts.Jitter = func(d time.Duration) time.Duration {
			return d/2 + time.Duration(rand.Int64N(int64(d/2)+1))
		}
	}
	if opts.Sleep == nil {
		opts.Sleep = sleep
	}
	return &Watcher{src: src, pub: pub, opts: opts, logs: newLogOnce(opts.Logger, opts.WarnEvery, opts.Now), procs: map[string]context.CancelFunc{}}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// Sync makes the running streams match profiles: it starts one for each new
// name and cancels the ones that are gone. It never blocks and does nothing
// after Stop.
func (w *Watcher) Sync(profiles []string) {
	want := make(map[string]bool, len(profiles))
	for _, p := range profiles {
		want[p] = true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	for name, cancel := range w.procs {
		if !want[name] {
			cancel()
			delete(w.procs, name)
			w.logs.forget(name)
		}
	}
	for name := range want {
		if _, ok := w.procs[name]; ok {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		w.procs[name] = cancel
		q := newQueue(w.opts.QueueSize, w.opts.Coalesce, w.opts.Now)
		w.wg.Add(2)
		go w.publish(ctx, name, q)
		go w.read(ctx, name, q)
	}
}

// Stop cancels every stream and waits for the goroutines. It is idempotent.
func (w *Watcher) Stop() {
	w.mu.Lock()
	w.closed = true
	for name, cancel := range w.procs {
		cancel()
		delete(w.procs, name)
	}
	w.mu.Unlock()
	w.wg.Wait()
}

// publish moves queued events to the hub. After ctx ends it publishes nothing
// more.
func (w *Watcher) publish(ctx context.Context, profile string, q *queue) {
	defer w.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case <-q.wake:
		}
		items, dropped := q.drain()
		// First, so a client learns that something may be missing before it
		// reads anything that came after.
		if dropped && ctx.Err() == nil {
			w.pub.Publish(events.DockerEventsDropped{Profile: profile})
		}
		for _, ev := range items {
			if ctx.Err() != nil {
				return
			}
			w.pub.Publish(events.DockerEvent{
				Profile: profile, Type: ev.Type, Action: ev.Action,
				ID: ev.ID, Name: ev.Name, ExitCode: ev.ExitCode,
			})
		}
	}
}

// read keeps one stream open until ctx ends, reconnecting with backoff.
func (w *Watcher) read(ctx context.Context, profile string, q *queue) {
	defer w.wg.Done()
	backoff := w.opts.MinBackoff
	for ctx.Err() == nil {
		start := w.opts.Now()
		r := w.stream(ctx, profile, q)
		if ctx.Err() != nil {
			return
		}
		if r.reopen { // the periodic re-open of a healthy stream: no wait
			backoff = w.opts.MinBackoff
			continue
		}
		// Only a connection that proved itself resets the backoff, so an
		// engine that accepts and drops at once is retried ever more slowly.
		if r.delivered || w.opts.Now().Sub(start) >= w.opts.StableAfter {
			backoff = w.opts.MinBackoff
		}
		if !w.opts.Sleep(ctx, w.opts.Jitter(backoff)) {
			return
		}
		backoff = min(backoff*2, w.opts.MaxBackoff)
	}
}

type streamResult struct {
	delivered bool // at least one event arrived
	reopen    bool // ended by the periodic re-open
}

// stream runs one connection. It returns when the stream ends, fails, is
// re-opened on schedule or ctx is cancelled; read decides about the wait.
//
// Every open publishes docker.events_dropped (through the queue): events
// between the VM start, or the last connection, and this open are not
// replayed, so the client must refetch.
func (w *Watcher) stream(ctx context.Context, profile string, q *queue) streamResult {
	const what = "docker events unavailable, will keep retrying"
	var res streamResult
	cl, err := w.src.Get(ctx, profile)
	if err != nil {
		if ctx.Err() != nil {
			return res
		}
		// A VM that is not running, or not Docker, is not an outage: the
		// sampler's profile list ends this watcher soon.
		if !notDocker(err) {
			w.logs.set(profile, true, what, err)
		}
		return res
	}
	es, ok := cl.(dockerc.EventStreamer)
	if !ok {
		w.logs.set(profile, true, what, errors.New("client cannot stream events"))
		return res
	}
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var reopen atomic.Bool
	stop := w.opts.AfterFunc(w.opts.Reopen, func() { reopen.Store(true); cancel() })
	defer stop()

	opened := false
	err = es.StreamEvents(sctx, func(ev dockerc.Event) {
		res.delivered = true
		q.push(ev)
	}, func() {
		opened = true
		w.logs.set(profile, false, "docker events", nil)
		q.markGap()
	})
	if ctx.Err() != nil {
		return res
	}
	if reopen.Load() {
		res.reopen = true
		return res
	}
	if err == nil {
		return res // the engine ended the stream; reconnect after the backoff
	}
	// The stream failed. First find out whether the VM is simply gone (a stop
	// is not an outage), then decide whether this is worth a warning: a stream
	// that was open and broke is retried silently, and only a failed
	// reconnect warns.
	perr := w.src.Probe(ctx, profile)
	switch {
	case ctx.Err() != nil:
	case notDocker(perr):
	case perr == nil:
		w.src.Drop(profile) // the VM still runs, so the connection really broke
		if !opened {
			w.logs.set(profile, true, what, err)
		}
	default:
		w.logs.set(profile, true, what, err)
	}
	return res
}

func notDocker(err error) bool {
	return errors.Is(err, dockerc.ErrVMNotRunning) || errors.Is(err, dockerc.ErrRuntimeNotDocker)
}
