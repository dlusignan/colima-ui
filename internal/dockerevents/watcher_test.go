package dockerevents

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
	"github.com/dlusignan/colima-ui/internal/dockerc/dockerctest"
	"github.com/dlusignan/colima-ui/internal/events"
)

const (
	id1 = "aaaaaaaaaaaa1111111111111111111111111111111111111111111111111111"
	id2 = "bbbbbbbbbbbb2222222222222222222222222222222222222222222222222222"
)

// ---- fakes ----

type fakeSource struct {
	mu      sync.Mutex
	clients map[string]dockerc.Client
	errs    map[string]error
	probe   map[string]error
	dropped []string
	gets    int
}

func newSource() *fakeSource {
	return &fakeSource{clients: map[string]dockerc.Client{}, errs: map[string]error{}, probe: map[string]error{}}
}

func (s *fakeSource) Get(_ context.Context, p string) (dockerc.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	if err := s.errs[p]; err != nil {
		return nil, err
	}
	return s.clients[p], nil
}

// Probe answers probeErr[profile], nil when unset (the VM runs Docker).
func (s *fakeSource) Probe(_ context.Context, p string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.probe[p]
}

func (s *fakeSource) setProbe(p string, err error) {
	s.mu.Lock()
	s.probe[p] = err
	s.mu.Unlock()
}

func (s *fakeSource) Drop(p string) { s.mu.Lock(); s.dropped = append(s.dropped, p); s.mu.Unlock() }
func (s *fakeSource) setErr(p string, err error) {
	s.mu.Lock()
	s.errs[p] = err
	s.mu.Unlock()
}
func (s *fakeSource) drops() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.dropped...)
}

type recPub struct {
	mu   sync.Mutex
	got  []events.Event
	gate chan struct{} // when set, Publish blocks until it is closed
}

func (p *recPub) Publish(e events.Event) {
	if p.gate != nil {
		<-p.gate
	}
	p.mu.Lock()
	p.got = append(p.got, e)
	p.mu.Unlock()
}

func (p *recPub) all() []events.Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]events.Event(nil), p.got...)
}

func (p *recPub) json() []string {
	var out []string
	for _, e := range p.all() {
		b, _ := json.Marshal(e)
		out = append(out, string(b))
	}
	return out
}

type logRec struct {
	level slog.Level
	msg   string
}
type logCapture struct {
	mu   sync.Mutex
	recs []logRec
}

func (l *logCapture) Enabled(context.Context, slog.Level) bool { return true }
func (l *logCapture) Handle(_ context.Context, r slog.Record) error {
	l.mu.Lock()
	l.recs = append(l.recs, logRec{r.Level, r.Message})
	l.mu.Unlock()
	return nil
}
func (l *logCapture) WithAttrs([]slog.Attr) slog.Handler { return l }
func (l *logCapture) WithGroup(string) slog.Handler      { return l }
func (l *logCapture) count(level slog.Level) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, r := range l.recs {
		if r.level == level {
			n++
		}
	}
	return n
}

// pacer replaces the backoff wait: each wait is recorded and then blocks until
// the test releases it.
type pacer struct {
	mu    sync.Mutex
	waits []time.Duration
	gate  chan struct{}
}

func newPacer() *pacer { return &pacer{gate: make(chan struct{}, 1024)} }
func (p *pacer) sleep(ctx context.Context, d time.Duration) bool {
	p.mu.Lock()
	p.waits = append(p.waits, d)
	p.mu.Unlock()
	select {
	case <-p.gate:
		return true
	case <-ctx.Done():
		return false
	}
}
func (p *pacer) release()   { p.gate <- struct{}{} }
func (p *pacer) count() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.waits) }
func (p *pacer) list() []time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]time.Duration(nil), p.waits...)
}

func eventually(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(time.Millisecond)
	}
}

func identity(d time.Duration) time.Duration { return d }

type fixture struct {
	src *fakeSource
	pub *recPub
	pc  *pacer
	log *logCapture
	w   *Watcher
}

func newFixture(t *testing.T, mod func(*Options)) *fixture {
	t.Helper()
	f := &fixture{src: newSource(), pub: &recPub{}, pc: newPacer(), log: &logCapture{}}
	opts := Options{Logger: slog.New(f.log), Jitter: identity, Sleep: f.pc.sleep}
	if mod != nil {
		mod(&opts)
	}
	f.w = New(f.src, f.pub, opts)
	t.Cleanup(f.w.Stop)
	return f
}

// ---- tests ----

func TestPublishesMinimalMessages(t *testing.T) {
	f := newFixture(t, nil)
	code, zero := 137, 0
	fk := &dockerctest.Fake{EventList: []dockerc.Event{
		{Type: "container", Action: "start", ID: id1, Name: "synthetic-web"},
		{Type: "container", Action: "die", ID: id1, Name: "synthetic-web", ExitCode: &code},
		{Type: "container", Action: "die", ID: id2, Name: "synthetic-db", ExitCode: &zero},
		{Type: "container", Action: "oom", ID: id1, Name: "synthetic-web"},
		{Type: "container", Action: "health_status", ID: id1},
		{Type: "image", Action: "pull"},
		{Type: "network", Action: "connect"},
		{Type: "volume", Action: "create"},
	}}
	f.src.clients["synthetic-a"] = fk
	f.w.Sync([]string{"synthetic-a"})
	eventually(t, func() bool { return len(f.pub.all()) == 9 })
	want := []string{
		`{"profile":"synthetic-a"}`, // the first open: events before it were not replayed, so refetch
		`{"profile":"synthetic-a","type":"container","action":"start","id":"` + id1 + `","name":"synthetic-web"}`,
		`{"profile":"synthetic-a","type":"container","action":"die","id":"` + id1 + `","name":"synthetic-web","exitCode":137}`,
		`{"profile":"synthetic-a","type":"container","action":"die","id":"` + id2 + `","name":"synthetic-db","exitCode":0}`,
		`{"profile":"synthetic-a","type":"container","action":"oom","id":"` + id1 + `","name":"synthetic-web"}`,
		`{"profile":"synthetic-a","type":"container","action":"health_status","id":"` + id1 + `"}`,
		`{"profile":"synthetic-a","type":"image","action":"pull"}`,
		`{"profile":"synthetic-a","type":"network","action":"connect"}`,
		`{"profile":"synthetic-a","type":"volume","action":"create"}`,
	}
	got := f.pub.json()
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("message %d = %s, want %s", i, got[i], want[i])
		}
	}
}

func TestMessageReachesHubWithEventNameAndProfileFilter(t *testing.T) {
	hub := events.New()
	defer hub.Shutdown()
	a, _ := hub.Subscribe("synthetic-a", "")
	b, _ := hub.Subscribe("synthetic-b", "")
	src := newSource()
	src.clients["synthetic-a"] = &dockerctest.Fake{EventList: []dockerc.Event{{Type: "image", Action: "pull"}}}
	w := New(src, hub, Options{Logger: slog.New(&logCapture{})})
	defer w.Stop()
	w.Sync([]string{"synthetic-a"})
	select { // the first open comes first
	case frame := <-a.C:
		if !strings.Contains(string(frame), "event: docker.events_dropped\n") {
			t.Fatalf("first frame = %q", frame)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no frame")
	}
	select {
	case frame := <-a.C:
		s := string(frame)
		if !strings.Contains(s, "event: docker.event\n") || !strings.Contains(s, `"type":"image"`) {
			t.Fatalf("frame = %q", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no frame")
	}
	select {
	case frame := <-b.C:
		t.Fatalf("other profile got %q", frame)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestReconnectsWithBackoffAfterErrorAndEOF(t *testing.T) {
	var mu sync.Mutex
	var calls int
	fk := &dockerctest.Fake{}
	fk.EventsFunc = func(ctx context.Context, emit func(dockerc.Event), opened func()) error {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		switch n {
		case 1:
			opened()
			return fmt.Errorf("%w: broken", dockerc.ErrDockerUnavailable) // error after opening
		case 2:
			return nil // clean EOF without opening
		}
		opened()
		emit(dockerc.Event{Type: "image", Action: "pull"})
		<-ctx.Done()
		return ctx.Err()
	}
	f := newFixture(t, func(o *Options) { o.StableAfter = time.Hour })
	f.src.clients["synthetic-a"] = fk
	f.w.Sync([]string{"synthetic-a"})

	eventually(t, func() bool { return f.pc.count() == 1 })
	f.pc.release()
	eventually(t, func() bool { return f.pc.count() == 2 })
	f.pc.release()
	eventually(t, func() bool { return len(f.pub.all()) >= 3 })

	if got := f.pc.list(); got[0] != time.Second || got[1] != 2*time.Second {
		t.Fatalf("waits = %v, want 1s then 2s", got)
	}
	// Every open (the first, and the one after each outage) says that events
	// may have been missed, and the stream never asks Docker for old events.
	var types []string
	for _, e := range f.pub.all() {
		types = append(types, fmt.Sprintf("%T", e))
	}
	want := []string{"events.DockerEventsDropped", "events.DockerEventsDropped", "events.DockerEvent"}
	if len(types) < 3 || types[0] != want[0] || types[1] != want[1] || types[2] != want[2] {
		t.Fatalf("messages = %v", types)
	}
	if got := f.src.drops(); len(got) != 1 || got[0] != "synthetic-a" {
		t.Fatalf("client drops = %v, want one for the broken socket", got)
	}
	// A stream that was open and broke is retried without a warning.
	if n := f.log.count(slog.LevelWarn); n != 0 {
		t.Fatalf("warnings = %d, want 0", n)
	}
}

func TestVMStopIsNotAnOutageAndDropsNoClient(t *testing.T) {
	f := newFixture(t, nil)
	f.src.clients["synthetic-a"] = &dockerctest.Fake{EventsFunc: func(_ context.Context, _ func(dockerc.Event), opened func()) error {
		opened()
		return fmt.Errorf("%w: broken", dockerc.ErrDockerUnavailable)
	}}
	f.src.setProbe("synthetic-a", dockerc.ErrVMNotRunning)
	f.w.Sync([]string{"synthetic-a"})
	eventually(t, func() bool { return f.pc.count() == 1 })
	if f.log.count(slog.LevelWarn) != 0 || len(f.src.drops()) != 0 {
		t.Fatalf("warns %d, drops %v", f.log.count(slog.LevelWarn), f.src.drops())
	}
}

func TestFailedReconnectWarnsAfterABrokenStream(t *testing.T) {
	f := newFixture(t, nil)
	var mu sync.Mutex
	n := 0
	f.src.clients["synthetic-a"] = &dockerctest.Fake{EventsFunc: func(_ context.Context, _ func(dockerc.Event), opened func()) error {
		mu.Lock()
		n++
		first := n == 1
		mu.Unlock()
		if first {
			opened()
		}
		return fmt.Errorf("%w: broken", dockerc.ErrDockerUnavailable)
	}}
	f.w.Sync([]string{"synthetic-a"})
	eventually(t, func() bool { return f.pc.count() == 1 })
	if f.log.count(slog.LevelWarn) != 0 {
		t.Fatal("the first break must not warn")
	}
	f.pc.release()
	eventually(t, func() bool { return f.pc.count() == 2 })
	if f.log.count(slog.LevelWarn) != 1 {
		t.Fatalf("warnings = %d, want 1 after the failed reconnect", f.log.count(slog.LevelWarn))
	}
}

func TestDeliveringAnEventResetsTheBackoff(t *testing.T) {
	var mu sync.Mutex
	n := 0
	f := newFixture(t, nil)
	f.src.clients["synthetic-a"] = &dockerctest.Fake{EventsFunc: func(_ context.Context, emit func(dockerc.Event), opened func()) error {
		mu.Lock()
		n++
		k := n
		mu.Unlock()
		opened()
		if k == 4 {
			emit(dockerc.Event{Type: "image", Action: "pull"})
		}
		return fmt.Errorf("%w: down", dockerc.ErrDockerUnavailable)
	}}
	f.w.Sync([]string{"synthetic-a"})
	for i := 1; i <= 5; i++ {
		eventually(t, func() bool { return f.pc.count() == i })
		f.pc.release()
	}
	want := []time.Duration{1, 2, 4, 1, 2}
	for i, w := range f.pc.list()[:5] {
		if w != want[i]*time.Second {
			t.Fatalf("waits = %v", f.pc.list())
		}
	}
}

func TestStreamIsReopenedOnScheduleWithAGapMarker(t *testing.T) {
	var mu sync.Mutex
	var fire []func()
	var ctxs []context.Context
	f := newFixture(t, func(o *Options) {
		o.Reopen = 5 * time.Minute
		o.AfterFunc = func(d time.Duration, fn func()) func() {
			if d != 5*time.Minute {
				t.Errorf("reopen delay = %v", d)
			}
			mu.Lock()
			fire = append(fire, fn)
			mu.Unlock()
			return func() {}
		}
	})
	fk := &dockerctest.Fake{}
	fk.EventsFunc = func(ctx context.Context, _ func(dockerc.Event), opened func()) error {
		mu.Lock()
		ctxs = append(ctxs, ctx)
		mu.Unlock()
		opened()
		<-ctx.Done()
		return ctx.Err()
	}
	f.src.clients["synthetic-a"] = fk
	f.w.Sync([]string{"synthetic-a"})
	eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(fire) == 1 && len(ctxs) == 1 })
	eventually(t, func() bool { return len(f.pub.all()) == 1 })

	mu.Lock()
	fn := fire[0]
	mu.Unlock()
	fn() // five minutes passed with no event: a half-open socket looks like this
	eventually(t, func() bool { return len(fk.CallsTo("StreamEvents")) == 2 })
	eventually(t, func() bool { return len(f.pub.all()) == 2 })
	mu.Lock()
	first := ctxs[0]
	mu.Unlock()
	if first.Err() == nil {
		t.Fatal("the old stream was not closed")
	}
	for _, e := range f.pub.all() {
		if _, ok := e.(events.DockerEventsDropped); !ok {
			t.Fatalf("unexpected %T", e)
		}
	}
	if f.pc.count() != 0 || f.log.count(slog.LevelWarn) != 0 {
		t.Fatalf("a scheduled re-open must not wait or warn: waits %d", f.pc.count())
	}
}

func TestBackoffGrowsToCapAndResetsAfterAStableConnection(t *testing.T) {
	var mu sync.Mutex
	var clock time.Time = time.Unix(1700000000, 0)
	now := func() time.Time { mu.Lock(); defer mu.Unlock(); return clock }
	advance := func(d time.Duration) { mu.Lock(); clock = clock.Add(d); mu.Unlock() }
	var calls int
	fk := &dockerctest.Fake{}
	fk.EventsFunc = func(ctx context.Context, _ func(dockerc.Event), _ func()) error {
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 8 {
			advance(time.Minute) // one long-lived connection
		}
		return fmt.Errorf("%w: down", dockerc.ErrDockerUnavailable)
	}
	f := newFixture(t, func(o *Options) { o.Now = now })
	f.src.clients["synthetic-a"] = fk
	f.w.Sync([]string{"synthetic-a"})
	for i := 1; i <= 9; i++ {
		eventually(t, func() bool { return f.pc.count() == i })
		f.pc.release()
	}
	want := []time.Duration{1, 2, 4, 8, 16, 30, 30, 1, 2}
	got := f.pc.list()
	for i, w := range want {
		if got[i] != w*time.Second {
			t.Fatalf("waits = %v", got)
		}
	}
}

func TestJitterIsAppliedToEveryWait(t *testing.T) {
	f := newFixture(t, func(o *Options) { o.Jitter = func(d time.Duration) time.Duration { return d / 4 } })
	f.src.clients["synthetic-a"] = &dockerctest.Fake{EventsFunc: func(context.Context, func(dockerc.Event), func()) error { return nil }}
	f.w.Sync([]string{"synthetic-a"})
	eventually(t, func() bool { return f.pc.count() == 1 })
	if got := f.pc.list()[0]; got != 250*time.Millisecond {
		t.Fatalf("wait = %v", got)
	}
	// The default jitter stays between half and all of the backoff.
	w := New(newSource(), &recPub{}, Options{})
	for i := 0; i < 200; i++ {
		if d := w.opts.Jitter(time.Second); d < 500*time.Millisecond || d > time.Second {
			t.Fatalf("jitter = %v", d)
		}
	}
}

func TestStopAndSyncEndStreamsWithoutLeaks(t *testing.T) {
	base := runtime.NumGoroutine()
	var mu sync.Mutex
	cancelled := map[string]bool{}
	mk := func(name string) *dockerctest.Fake {
		return &dockerctest.Fake{EventsFunc: func(ctx context.Context, emit func(dockerc.Event), opened func()) error {
			opened()
			emit(dockerc.Event{Type: "image", Action: "pull"})
			<-ctx.Done()
			mu.Lock()
			cancelled[name] = true
			mu.Unlock()
			return ctx.Err()
		}}
	}
	f := newFixture(t, nil)
	f.src.clients["synthetic-a"] = mk("a")
	f.src.clients["synthetic-b"] = mk("b")
	f.w.Sync([]string{"synthetic-a", "synthetic-b"})
	eventually(t, func() bool { return len(f.pub.all()) == 4 })

	f.w.Sync([]string{"synthetic-b"}) // a stopped or was deleted
	eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return cancelled["a"] && !cancelled["b"] })

	f.w.Sync([]string{"synthetic-b"}) // idempotent: no second stream for b
	start := time.Now()
	f.w.Stop()
	if time.Since(start) > 2*time.Second {
		t.Fatal("Stop was not prompt")
	}
	mu.Lock()
	if !cancelled["b"] {
		t.Fatal("b not cancelled")
	}
	mu.Unlock()
	f.w.Sync([]string{"synthetic-a"}) // after Stop nothing starts
	f.w.Stop()
	eventually(t, func() bool { return runtime.NumGoroutine() <= base })
	if n := len(f.src.clients["synthetic-b"].(*dockerctest.Fake).CallsTo("StreamEvents")); n != 1 {
		t.Fatalf("b streamed %d times, want 1", n)
	}
}

func TestStopDuringBackoffAndDuringClientLookup(t *testing.T) {
	base := runtime.NumGoroutine()
	f := newFixture(t, nil)
	f.src.clients["synthetic-a"] = &dockerctest.Fake{EventsFunc: func(context.Context, func(dockerc.Event), func()) error {
		return fmt.Errorf("%w: down", dockerc.ErrDockerUnavailable)
	}}
	f.w.Sync([]string{"synthetic-a"})
	eventually(t, func() bool { return f.pc.count() == 1 }) // now sleeping
	f.w.Stop()
	eventually(t, func() bool { return runtime.NumGoroutine() <= base })
}

func TestStopCancelsAStalledClientLookup(t *testing.T) {
	base := runtime.NumGoroutine()
	hang := &hangSource{entered: make(chan struct{})}
	w := New(hang, &recPub{}, Options{Logger: slog.New(&logCapture{})})
	w.Sync([]string{"synthetic-a"})
	<-hang.entered
	w.Stop()
	eventually(t, func() bool { return runtime.NumGoroutine() <= base })
}

type hangSource struct{ entered chan struct{} }

func (h *hangSource) Get(ctx context.Context, _ string) (dockerc.Client, error) {
	close(h.entered)
	<-ctx.Done()
	return nil, ctx.Err()
}
func (h *hangSource) Drop(string)                         {}
func (h *hangSource) Probe(context.Context, string) error { return nil }

func TestOutageWarnsOnceAndRecoversSilently(t *testing.T) {
	f := newFixture(t, nil)
	var mu sync.Mutex
	fail := true
	fk := &dockerctest.Fake{}
	fk.EventsFunc = func(ctx context.Context, _ func(dockerc.Event), opened func()) error {
		mu.Lock()
		bad := fail
		mu.Unlock()
		if bad {
			return fmt.Errorf("%w: down", dockerc.ErrDockerUnavailable)
		}
		opened()
		<-ctx.Done()
		return ctx.Err()
	}
	f.src.clients["synthetic-a"] = fk
	f.w.Sync([]string{"synthetic-a"})
	for i := 1; i <= 4; i++ {
		eventually(t, func() bool { return f.pc.count() == i })
		f.pc.release()
	}
	if n := f.log.count(slog.LevelWarn); n != 1 {
		t.Fatalf("warnings during one outage = %d, want 1", n)
	}
	mu.Lock()
	fail = false
	mu.Unlock()
	eventually(t, func() bool { return f.log.count(slog.LevelInfo) == 1 })
	if n := f.log.count(slog.LevelWarn); n != 1 {
		t.Fatalf("warnings after recovery = %d", n)
	}
}

func TestClientLookupFailures(t *testing.T) {
	f := newFixture(t, nil)
	f.src.setErr("synthetic-a", dockerc.ErrVMNotRunning)
	f.src.setErr("synthetic-b", dockerc.ErrRuntimeNotDocker)
	f.src.setErr("synthetic-c", fmt.Errorf("%w: cannot reach docker socket", dockerc.ErrDockerUnavailable))
	f.w.Sync([]string{"synthetic-a", "synthetic-b", "synthetic-c"})
	eventually(t, func() bool { return f.pc.count() == 3 })
	if n := f.log.count(slog.LevelWarn); n != 1 {
		t.Fatalf("warnings = %d, want 1 (only the unreachable socket)", n)
	}
	if len(f.pub.all()) != 0 {
		t.Fatal("nothing is published without a stream")
	}
}

func TestClientWithoutEventsIsAnOutageNotACrash(t *testing.T) {
	f := newFixture(t, nil)
	f.src.clients["synthetic-a"] = noEvents{}
	f.w.Sync([]string{"synthetic-a"})
	eventually(t, func() bool { return f.pc.count() == 1 })
	if f.log.count(slog.LevelWarn) != 1 {
		t.Fatal("expected one warning")
	}
}

type noEvents struct{ dockerc.Client }

func TestSlowPublisherNeverBlocksTheStreamAndOverflowSaysDropped(t *testing.T) {
	pub := &recPub{gate: make(chan struct{})}
	src := newSource()
	const total = 1000
	streamed := make(chan struct{})
	src.clients["synthetic-a"] = &dockerctest.Fake{EventsFunc: func(ctx context.Context, emit func(dockerc.Event), opened func()) error {
		opened()
		for i := 0; i < total; i++ {
			emit(dockerc.Event{Type: "container", Action: "start", ID: fmt.Sprintf("%064x", i)})
		}
		close(streamed)
		<-ctx.Done()
		return ctx.Err()
	}}
	w := New(src, pub, Options{Logger: slog.New(&logCapture{}), QueueSize: 8})
	defer w.Stop()
	w.Sync([]string{"synthetic-a"})
	select {
	case <-streamed:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream reader was blocked by a slow publisher")
	}
	close(pub.gate) // the consumer wakes up
	eventually(t, func() bool {
		for _, e := range pub.all() {
			if _, ok := e.(events.DockerEventsDropped); ok {
				return true
			}
		}
		return false
	})
	all := pub.all()
	dropped := 0
	for _, e := range all {
		if _, ok := e.(events.DockerEventsDropped); ok {
			dropped++
		}
	}
	// At most one batch already taken by the publisher when it blocked, one
	// queue's worth since, and one dropped notice per batch.
	if dropped < 1 || len(all) > 2*8+dropped || len(all) >= total {
		t.Fatalf("%d messages, %d dropped notices", len(all), dropped)
	}
	// The kept events are the newest ones.
	last, ok := all[len(all)-1].(events.DockerEvent)
	if !ok || last.ID != fmt.Sprintf("%064x", total-1) {
		t.Fatalf("newest event not kept: %+v", all[len(all)-1])
	}
	// A client reads the notice before the events of the same batch.
	if _, ok := all[0].(events.DockerEventsDropped); !ok {
		t.Fatalf("first message = %T, want the dropped notice", all[0])
	}
}

func TestSlowSSEConsumerNeverBlocksTheWatcher(t *testing.T) {
	hub := events.New(events.WithBuffer(2))
	defer hub.Shutdown()
	sub, _ := hub.Subscribe("synthetic-a", "") // never read
	src := newSource()
	finished := make(chan struct{})
	src.clients["synthetic-a"] = &dockerctest.Fake{EventsFunc: func(ctx context.Context, emit func(dockerc.Event), opened func()) error {
		opened()
		for i := 0; i < 500; i++ {
			emit(dockerc.Event{Type: "container", Action: "start", ID: fmt.Sprintf("%064x", i)})
		}
		close(finished)
		<-ctx.Done()
		return ctx.Err()
	}}
	w := New(src, hub, Options{Logger: slog.New(&logCapture{})})
	defer w.Stop()
	w.Sync([]string{"synthetic-a"})
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("watcher blocked")
	}
	select {
	case <-sub.Done(): // the hub dropped the slow client
	case <-time.After(5 * time.Second):
		t.Fatal("slow client was not dropped")
	}
}

func TestNoisyEventsAreCoalescedButTransitionsNeverAre(t *testing.T) {
	f := newFixture(t, func(o *Options) { o.Coalesce = time.Hour })
	f.src.clients["synthetic-a"] = &dockerctest.Fake{EventsFunc: func(ctx context.Context, emit func(dockerc.Event), opened func()) error {
		opened()
		for i := 0; i < 50; i++ {
			emit(dockerc.Event{Type: "container", Action: "health_status", ID: id1})
		}
		emit(dockerc.Event{Type: "container", Action: "health_status", ID: id2})
		// A restart loop: every transition must arrive, in order.
		for _, a := range []string{"start", "die", "start", "kill", "die", "start"} {
			emit(dockerc.Event{Type: "container", Action: a, ID: id1})
		}
		emit(dockerc.Event{Type: "container", Action: "oom", ID: id1})
		emit(dockerc.Event{Type: "container", Action: "oom", ID: id1})
		// Distinct images and volumes are different objects.
		for _, ref := range []string{"sha256:one", "sha256:two", "sha256:one", "sha256:three"} {
			emit(dockerc.Event{Type: "image", Action: "delete", Ref: ref})
		}
		for _, ref := range []string{"vol-a", "vol-b", "vol-a"} {
			emit(dockerc.Event{Type: "volume", Action: "destroy", Ref: ref})
		}
		<-ctx.Done()
		return ctx.Err()
	}}
	f.w.Sync([]string{"synthetic-a"})
	// notice + 2 health + 6 transitions + 2 oom + 3 images + 2 volumes
	eventually(t, func() bool { return len(f.pub.all()) >= 16 })
	time.Sleep(20 * time.Millisecond)
	all := f.pub.all()
	if len(all) != 16 {
		t.Fatalf("messages = %d, want 16", len(all))
	}
	var actions []string
	for _, e := range all[3:9] {
		actions = append(actions, e.(events.DockerEvent).Action)
	}
	if got := strings.Join(actions, ","); got != "start,die,start,kill,die,start" {
		t.Fatalf("transitions = %s", got)
	}
	if last := all[8].(events.DockerEvent); last.Action != "start" {
		t.Fatalf("end state = %s, want start", last.Action)
	}
	// The object id used to tell images apart is never published.
	for _, j := range f.pub.json() {
		if strings.Contains(j, "sha256") || strings.Contains(j, "vol-") {
			t.Fatalf("object id leaked: %s", j)
		}
	}
}

func TestStopRacingConcurrentSyncLeavesNothingRunning(t *testing.T) {
	base := runtime.NumGoroutine()
	for round := 0; round < 20; round++ {
		f := newFixture(t, nil)
		for _, p := range []string{"synthetic-a", "synthetic-b", "synthetic-c"} {
			f.src.clients[p] = &dockerctest.Fake{}
		}
		var wg sync.WaitGroup
		for g := 0; g < 4; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < 50; i++ {
					f.w.Sync([]string{"synthetic-a", "synthetic-b"})
					f.w.Sync([]string{"synthetic-c"})
					f.w.Sync(nil)
				}
			}()
		}
		time.Sleep(time.Millisecond)
		f.w.Stop()
		wg.Wait()
		f.w.Stop()
	}
	eventually(t, func() bool { return runtime.NumGoroutine() <= base })
}

func TestSyncDoesNotRestartARunningStreamAndRestartsAfterRemoval(t *testing.T) {
	f := newFixture(t, nil)
	fk := &dockerctest.Fake{}
	f.src.clients["synthetic-a"] = fk
	f.w.Sync([]string{"synthetic-a"})
	eventually(t, func() bool { return len(fk.CallsTo("StreamEvents")) == 1 })
	f.w.Sync([]string{"synthetic-a"})
	f.w.Sync(nil)
	f.w.Sync([]string{"synthetic-a"})
	eventually(t, func() bool { return len(fk.CallsTo("StreamEvents")) == 2 })
}

func TestLogsCarryTheSentinelTextOnly(t *testing.T) {
	var buf strings.Builder
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	f := newFixture(t, func(o *Options) { o.Logger = logger })
	f.src.clients["synthetic-a"] = &dockerctest.Fake{EventsFunc: func(context.Context, func(dockerc.Event), func()) error {
		return fmt.Errorf("%w: unexpected status 500", dockerc.ErrDockerUnavailable)
	}}
	f.w.Sync([]string{"synthetic-a"})
	eventually(t, func() bool { return f.pc.count() == 1 })
	if !strings.Contains(buf.String(), "unexpected status 500") || strings.Contains(buf.String(), "/") {
		t.Fatalf("log = %q", buf.String())
	}
}
