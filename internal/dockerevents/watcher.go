package dockerevents

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
	"github.com/dlusignan/colima-ui/internal/events"
)

// Defaults of Options.
const (
	DefaultCoalesce    = 250 * time.Millisecond
	DefaultQueue       = 256
	DefaultMinBackoff  = time.Second
	DefaultMaxBackoff  = 30 * time.Second
	DefaultStableAfter = 10 * time.Second
)

// ClientSource gives the Docker client of a profile (satisfied by
// *sampler.ClientCache, so the sampler and the watcher share one client).
type ClientSource interface {
	Get(ctx context.Context, profile string) (dockerc.Client, error)
	// Drop forgets the client after a broken socket, so the next Get resolves it again.
	Drop(profile string)
}

// Publisher receives the messages (satisfied by *events.Hub). Publish must not
// block.
type Publisher interface{ Publish(e events.Event) }

// Options configures a Watcher. Every field is optional; the time fields and
// hooks exist for tests.
type Options struct {
	Logger      *slog.Logger
	Coalesce    time.Duration // default 250 ms
	QueueSize   int           // default 256
	MinBackoff  time.Duration // default 1 s
	MaxBackoff  time.Duration // default 30 s
	StableAfter time.Duration // a connection this old resets the backoff; default 10 s
	Now         func() time.Time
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
	return &Watcher{src: src, pub: pub, opts: opts, logs: newLogOnce(opts.Logger), procs: map[string]context.CancelFunc{}}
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
		for _, ev := range items {
			if ctx.Err() != nil {
				return
			}
			w.pub.Publish(events.DockerEvent{
				Profile: profile, Type: ev.Type, Action: ev.Action,
				ID: ev.ID, Name: ev.Name, ExitCode: ev.ExitCode,
			})
		}
		if dropped && ctx.Err() == nil {
			w.pub.Publish(events.DockerEventsDropped{Profile: profile})
		}
	}
}

// read keeps one stream open until ctx ends, reconnecting with backoff.
func (w *Watcher) read(ctx context.Context, profile string, q *queue) {
	defer w.wg.Done()
	backoff := w.opts.MinBackoff
	everOpened := false
	for ctx.Err() == nil {
		start := w.opts.Now()
		w.stream(ctx, profile, q, &everOpened)
		if ctx.Err() != nil {
			return
		}
		if w.opts.Now().Sub(start) >= w.opts.StableAfter {
			backoff = w.opts.MinBackoff
		}
		if !w.opts.Sleep(ctx, w.opts.Jitter(backoff)) {
			return
		}
		backoff = min(backoff*2, w.opts.MaxBackoff)
	}
}

// stream runs one connection. It returns when the stream ends, fails or ctx is
// cancelled; read decides about the wait.
func (w *Watcher) stream(ctx context.Context, profile string, q *queue, everOpened *bool) {
	const what = "docker events unavailable, will keep retrying"
	cl, err := w.src.Get(ctx, profile)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		// A VM that is not running, or not Docker, is not an outage: the
		// sampler's profile list ends this watcher soon.
		quiet := errors.Is(err, dockerc.ErrVMNotRunning) || errors.Is(err, dockerc.ErrRuntimeNotDocker)
		if !quiet {
			w.logs.set(profile, true, what, err)
		}
		return
	}
	es, ok := cl.(dockerc.EventStreamer)
	if !ok {
		w.logs.set(profile, true, what, errors.New("client cannot stream events"))
		return
	}
	err = es.StreamEvents(ctx, w.opts.Now(), q.push, func() {
		w.logs.set(profile, false, "docker events", nil)
		if *everOpened {
			q.markGap() // events of the outage were not replayed
		}
		*everOpened = true
	})
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		w.logs.set(profile, true, what, err)
		if errors.Is(err, dockerc.ErrDockerUnavailable) {
			w.src.Drop(profile)
		}
	}
}
