package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dlusignan/colima-ui/internal/actionlog"
	"github.com/dlusignan/colima-ui/internal/colima"
	"github.com/dlusignan/colima-ui/internal/dockerc"
	"github.com/dlusignan/colima-ui/internal/dockerc/dockerctest"
	"github.com/dlusignan/colima-ui/internal/operations"
)

const (
	dcPath    = "/api/profiles/synthetic-a/docker/cleanup"
	dcConfirm = `{"confirm":"clean-up-docker"}`
)

// cleanHoldLauncher starts a colima "process" that runs until released or cancelled.
type cleanHoldLauncher struct{ release chan struct{} }

type cleanHoldProc struct {
	ch      chan string
	release chan struct{}
	cancel  chan struct{}
	once    sync.Once
}

func (l cleanHoldLauncher) Launch(context.Context, operations.Request) (colima.Process, error) {
	p := &cleanHoldProc{ch: make(chan string), release: l.release, cancel: make(chan struct{})}
	go func() {
		select {
		case <-p.release:
		case <-p.cancel:
		}
		close(p.ch)
	}()
	return p, nil
}
func (p *cleanHoldProc) Lines() <-chan string { return p.ch }
func (p *cleanHoldProc) Wait() (colima.Exit, error) {
	<-p.ch
	return colima.Exit{}, nil
}
func (p *cleanHoldProc) Cancel() { p.once.Do(func() { close(p.cancel) }) }

type cleanEnv struct {
	gate     *fakeGate
	busy     *fakeBusy
	fake     *dockerctest.Fake
	provider *dockerctest.Provider
	audit    *recordingAudit
	rec      *actionlog.Recorder
	mgr      *operations.Manager
	release  chan struct{}
	h        http.Handler
}

func newCleanEnv(t *testing.T) *cleanEnv {
	t.Helper()
	base := runtime.NumGoroutine()
	e := &cleanEnv{gate: &fakeGate{status: "Running"}, busy: &fakeBusy{}, fake: &dockerctest.Fake{},
		audit: &recordingAudit{}, release: make(chan struct{})}
	e.provider = &dockerctest.Provider{Client: e.fake}
	e.rec = actionlog.New(e.audit)
	e.mgr = operations.New(operations.Options{Launcher: cleanHoldLauncher{release: e.release}, Observers: []operations.Observer{e.rec}})
	// A real manager is the busy lookup, so a lifecycle job shows up in it.
	e.h = NewHandler(testPort, testToken, NewAPI(WithJobs(e.mgr, e.gate),
		WithDockerCleanup(e.gate, e.provider, e.mgr, e.audit, e.mgr)), nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := e.mgr.Shutdown(ctx); err != nil {
			t.Errorf("shutdown: %v", err)
		}
		if err := e.rec.Close(ctx); err != nil {
			t.Errorf("recorder: %v", err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for runtime.NumGoroutine() > base && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if n := runtime.NumGoroutine(); n > base {
			buf := make([]byte, 1<<16)
			t.Errorf("goroutine leak: %d now, %d before\n%s", n, base, buf[:runtime.Stack(buf, true)])
		}
	})
	return e
}

func (e *cleanEnv) post(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, e.h, "POST", dcPath, body)
}

func (e *cleanEnv) accepted(t *testing.T) string {
	t.Helper()
	rec := e.post(t, dcConfirm)
	if rec.Code != 202 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	m := decodeMap(t, rec)
	if m["action"] != "docker-cleanup" || m["profile"] != "synthetic-a" || m["state"] != "running" {
		t.Fatalf("answer = %v", m)
	}
	return m["jobId"].(string)
}

func (e *cleanEnv) waitState(t *testing.T, id, want string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		rec := call(t, e.h, "GET", "/api/jobs/"+id, "")
		if rec.Code != 200 {
			t.Fatalf("GET job: %d", rec.Code)
		}
		j := decodeMap(t, rec)
		if j["state"] == want {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s is %v, want %s", id, j["state"], want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// rows waits for n rows and returns them as "action|outcome|detail|profile".
func (e *cleanEnv) rows(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for len(e.audit.Rows()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("audit rows = %d, want %d", len(e.audit.Rows()), n)
		}
		time.Sleep(2 * time.Millisecond)
	}
	// Give a (wrong) duplicate row from the observer time to show up.
	time.Sleep(30 * time.Millisecond)
	var out []string
	for _, r := range e.audit.Rows() {
		d := "<nil>"
		if r.Detail != nil {
			d = *r.Detail
		}
		out = append(out, r.Action+"|"+r.Outcome+"|"+d+"|"+r.Profile)
	}
	if len(out) != n {
		t.Fatalf("rows = %q, want %d", out, n)
	}
	return out
}

func (e *cleanEnv) pruneCalls() []string {
	var out []string
	for _, c := range e.fake.Calls() {
		if strings.Contains(c.Method, "Prune") || strings.HasPrefix(c.Method, "Remove") {
			out = append(out, c.Method)
		}
	}
	return out
}

func ip(n int) *int { return &n }

func (e *cleanEnv) happyData() {
	e.fake.ContainerPrune = dockerc.ContainerPruneResult{RemovedCount: ip(2), ReclaimedBytes: p64(4096), Complete: true, Removed: []string{}}
	e.fake.NetworkPrune = dockerc.NetworkPruneResult{RemovedCount: ip(1), Complete: true, Removed: []string{}}
	e.fake.ImagePrune = dockerc.ImagePruneResult{
		ImageRemoval:   dockerc.ImageRemoval{Count: ip(3), Complete: true},
		ReclaimedBytes: p64(8192),
	}
	e.fake.BuildCachePrune = dockerc.BuildCachePruneResult{RemovedCount: ip(4), ReclaimedBytes: p64(1024), Complete: true}
}

// ---- preview ----

func TestDockerCleanupPreviewCountsEachCategory(t *testing.T) {
	e := newCleanEnv(t)
	e.fake.ContainerList = []dockerc.Container{
		{Name: "a", State: "exited"}, {Name: "b", State: "created"}, {Name: "c", State: "dead"},
		{Name: "d", State: "running"}, {Name: "e", State: "paused"}, {Name: "f", State: "restarting"},
	}
	e.fake.NetworkList = []dockerc.Network{
		{Name: "bridge"}, {Name: "host"}, {Name: "none"}, {Name: "Bridge"}, {Name: "ingress"},
		{Name: "unused-one"}, {Name: "unused-two"}, {Name: "used", Containers: 1, ActiveContainers: 1},
		{Name: "stopped-only", Containers: 2}, // only stopped containers: pruned first, so removable
	}
	e.fake.ImageList = []dockerc.Image{
		{ID: "a1", SizeBytes: 100},                                    // dangling
		{ID: "a2", SizeBytes: 50},                                     // dangling
		{ID: "a3", Tags: []string{"app:1"}, SizeBytes: 1000},          // tagged: never
		{ID: "a4", SizeBytes: 7, Containers: 1},                       // dangling but used
		{ID: "a5", Tags: []string{}, SizeBytes: 5000, Containers: 2},  // dangling but used
		{ID: "a6", Tags: []string{"app:2", "app:3"}, SizeBytes: 1000}, // tagged
	}
	e.fake.DiskDetail = dockerc.DiskUsageDetail{
		Containers: dockerc.UsageCategory{ReclaimableBytes: p64(2048), Count: 6},
		BuildCache: dockerc.UsageCategory{ReclaimableBytes: p64(777), Count: 3},
		Volumes:    dockerc.UsageCategory{ReclaimableBytes: p64(999999), Count: 3},
	}
	rec := call(t, e.h, "GET", dcPath, "")
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	got := strings.TrimSpace(rec.Body.String())
	want := `{"containers":{"count":3,"bytes":2048},"networks":{"count":3},"images":{"count":2,"bytes":150},"buildCache":{"bytes":777}}`
	if got != want {
		t.Fatalf("body = %s\nwant   %s", got, want)
	}
	// Four reads and nothing else: volumes are not part of it.
	var methods []string
	for _, c := range e.fake.Calls() {
		methods = append(methods, c.Method)
	}
	if strings.Join(methods, ",") != "Containers,Networks,Images,DiskUsageDetail" {
		t.Fatalf("calls = %v", methods)
	}
}

func TestDockerCleanupPreviewUnknownBytesAreNull(t *testing.T) {
	e := newCleanEnv(t)
	e.fake.ImageList = []dockerc.Image{{ID: "a", SizeBytes: 1<<63 - 1}, {ID: "b", SizeBytes: 1}}
	rec := call(t, e.h, "GET", dcPath, "")
	want := `{"containers":{"count":0,"bytes":null},"networks":{"count":0},"images":{"count":2,"bytes":null},"buildCache":{"bytes":null}}`
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestDockerCleanupPreviewIsAReadWithErrors(t *testing.T) {
	e := newCleanEnv(t)
	// A running lifecycle job does not matter for a read, and nothing is logged.
	*e.busy = fakeBusy{id: "j_1"}
	for i := 0; i < 3; i++ {
		if rec := call(t, e.h, "GET", dcPath, ""); rec.Code != 200 {
			t.Fatalf("busy profile: %d %s", rec.Code, rec.Body.String())
		}
	}
	if len(e.audit.Rows()) != 0 || len(e.pruneCalls()) != 0 || e.taskCount() != 0 {
		t.Fatal("a preview wrote or pruned something")
	}
	for _, m := range []string{"Containers", "Networks", "Images", "DiskUsageDetail"} {
		e.fake.FailWith(m, errors.New("boom /home/user/.colima/synthetic"))
		rec := call(t, e.h, "GET", dcPath, "")
		if rec.Code == 200 || strings.Contains(rec.Body.String(), "/home/user") {
			t.Fatalf("%s failure: %d %s", m, rec.Code, rec.Body.String())
		}
		e.fake.FailWith(m, nil)
	}
	e.fake.FailWith("Images", dockerc.ErrDockerUnavailable)
	wantErr(t, call(t, e.h, "GET", dcPath, ""), 502, "docker_unavailable")
	e.fake.FailWith("Images", nil)

	e.gate.status = "Stopped"
	wantErr(t, call(t, e.h, "GET", dcPath, ""), 409, "invalid_state")
	e.gate.status = "Running"
	e.provider.Err = dockerc.ErrRuntimeNotDocker
	wantErr(t, call(t, e.h, "GET", dcPath, ""), 409, "invalid_state")
	e.provider.Err = nil
	e.gate.err = ErrProfileNotFound
	wantErr(t, call(t, e.h, "GET", dcPath, ""), 404, "profile_not_found")
	if len(e.audit.Rows()) != 0 {
		t.Fatal("a failed preview wrote a row")
	}
}

// ---- run ----

func TestDockerCleanupRunsFourStepsInOrder(t *testing.T) {
	e := newCleanEnv(t)
	e.happyData()
	id := e.accepted(t)
	j := e.waitState(t, id, "succeeded")
	if j["exitCode"] != float64(0) {
		t.Fatalf("exitCode = %v", j["exitCode"])
	}
	if got := strings.Join(e.pruneCalls(), ","); got != "PruneContainers,PruneNetworks,PruneImages,PruneBuildCache" {
		t.Fatalf("calls = %s", got)
	}
	// Dangling only (all=false), and nothing but the four prunes was called.
	if args := e.fake.CallsTo("PruneImages")[0].Args; len(args) != 1 || args[0] != false {
		t.Fatalf("PruneImages args = %v", args)
	}
	for _, c := range e.fake.Calls() {
		switch c.Method {
		case "PruneContainers", "PruneNetworks", "PruneImages", "PruneBuildCache":
		default:
			t.Fatalf("unexpected Docker call %s", c.Method)
		}
	}
	want := []string{
		"Removing stopped containers...",
		"Stopped containers: removed 2 containers, reclaimed 4096 bytes.",
		"Removing unused networks...",
		"Unused networks: removed 1 networks.",
		"Removing dangling images...",
		"Dangling images: removed 3 image entries, reclaimed 8192 bytes.",
		"Clearing the build cache...",
		"Build cache: removed 4 records, reclaimed 1024 bytes.",
		"Clean-up finished.",
	}
	if got := outputLines(j); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("output:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if rows := e.rows(t, 1); rows[0] != "docker.cleanup|success|containers=2 networks=1 images=3 buildcache=4|synthetic-a" {
		t.Fatalf("rows = %q", rows)
	}
	// The job holds no profile slot.
	if _, running := e.mgr.Busy("synthetic-a"); running {
		t.Fatal("clean-up holds the slot")
	}
}

func TestDockerCleanupUnknownResultsAreSaidPlainly(t *testing.T) {
	e := newCleanEnv(t)
	e.fake.ContainerPrune = dockerc.ContainerPruneResult{Removed: []string{}} // ran, answer unreadable
	e.fake.NetworkPrune = dockerc.NetworkPruneResult{Removed: []string{}}
	e.fake.ImagePrune = dockerc.ImagePruneResult{}
	e.fake.BuildCachePrune = dockerc.BuildCachePruneResult{RemovedCount: ip(0), Complete: false}
	id := e.accepted(t)
	j := e.waitState(t, id, "succeeded")
	out := strings.Join(outputLines(j), "\n")
	for _, w := range []string{"Stopped containers: unknown result.", "Unused networks: unknown result.",
		"Dangling images: unknown result.", "Build cache: removed 0 records, reclaimed an unknown number of bytes."} {
		if !strings.Contains(out, w) {
			t.Fatalf("missing %q in\n%s", w, out)
		}
	}
	if rows := e.rows(t, 1); rows[0] != "docker.cleanup|success|containers=unknown networks=unknown images=unknown buildcache=0|synthetic-a" {
		t.Fatalf("rows = %q", rows)
	}
}

func TestDockerCleanupFailingStepDoesNotStopTheRest(t *testing.T) {
	secret := "/home/user/.colima/synthetic token=abc"
	e := newCleanEnv(t)
	e.happyData()
	e.fake.FailWith("PruneNetworks", fmt.Errorf("%w: %s", dockerc.ErrDaemon, secret))
	id := e.accepted(t)
	j := e.waitState(t, id, "failed")
	if got := strings.Join(e.pruneCalls(), ","); got != "PruneContainers,PruneNetworks,PruneImages,PruneBuildCache" {
		t.Fatalf("calls = %s", got)
	}
	lines := outputLines(j)
	out := strings.Join(lines, "\n")
	if strings.Contains(out, "/home") || strings.Contains(out, "token") {
		t.Fatalf("raw error in output: %s", out)
	}
	if !strings.Contains(out, "Unused networks: failed. Docker answered with an error.") ||
		!strings.Contains(out, "Build cache: removed 4 records") {
		t.Fatalf("output:\n%s", out)
	}
	if last := lines[len(lines)-1]; last != "Clean-up finished with errors. Failed: networks." {
		t.Fatalf("closing line = %q", last)
	}
	if j["exitCode"] != float64(1) {
		t.Fatalf("exitCode = %v", j["exitCode"])
	}
	if rows := e.rows(t, 1); rows[0] != "docker.cleanup|failed|containers=2 networks=failed images=3 buildcache=4|synthetic-a" {
		t.Fatalf("rows = %q", rows)
	}
}

func TestDockerCleanupEveryStepFailing(t *testing.T) {
	e := newCleanEnv(t)
	for _, m := range []string{"PruneContainers", "PruneNetworks", "PruneImages", "PruneBuildCache"} {
		e.fake.FailWith(m, dockerc.ErrDockerUnavailable)
	}
	id := e.accepted(t)
	j := e.waitState(t, id, "failed")
	lines := outputLines(j)
	if lines[len(lines)-1] != "Clean-up finished with errors. Failed: containers, networks, images, buildcache." {
		t.Fatalf("closing line = %q", lines[len(lines)-1])
	}
	if rows := e.rows(t, 1); rows[0] != "docker.cleanup|failed|containers=failed networks=failed images=failed buildcache=failed|synthetic-a" {
		t.Fatalf("rows = %q", rows)
	}
}

func TestDockerCleanupCancelMidStep(t *testing.T) {
	e := newCleanEnv(t)
	e.happyData()
	started := make(chan struct{}, 1)
	e.fake.PruneHook = func(ctx context.Context, method string) error {
		if method == "PruneNetworks" {
			started <- struct{}{}
			<-ctx.Done()
			return fmt.Errorf("dockerc: %w", ctx.Err())
		}
		return nil
	}
	id := e.accepted(t)
	<-started
	rec := call(t, e.h, "POST", "/api/jobs/"+id+"/cancel", "")
	if rec.Code != 200 || decodeMap(t, rec)["state"] != "cancelled" {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body.String())
	}
	j := e.waitState(t, id, "cancelled")
	if j["exitCode"] != nil {
		t.Fatalf("exitCode = %v", j["exitCode"])
	}
	lines := outputLines(j)
	if lines[len(lines)-1] != cleanupCancelledLine {
		t.Fatalf("closing line = %q", lines[len(lines)-1])
	}
	if got := strings.Join(e.pruneCalls(), ","); got != "PruneContainers,PruneNetworks" {
		t.Fatalf("calls after cancel = %s", got)
	}
	if rows := e.rows(t, 1); rows[0] != "docker.cleanup|cancelled|containers=2 networks=unknown images=skipped buildcache=skipped|synthetic-a" {
		t.Fatalf("rows = %q", rows)
	}
	wantErr(t, call(t, e.h, "POST", "/api/jobs/"+id+"/cancel", ""), 409, "job_not_running")
}

func TestDockerCleanupCancelBetweenSteps(t *testing.T) {
	e := newCleanEnv(t)
	e.happyData()
	started := make(chan struct{}, 1)
	e.fake.PruneHook = func(ctx context.Context, method string) error {
		if method == "PruneContainers" {
			started <- struct{}{}
			<-ctx.Done() // the call finished although the job was cancelled meanwhile
		}
		return nil
	}
	id := e.accepted(t)
	<-started
	if rec := call(t, e.h, "POST", "/api/jobs/"+id+"/cancel", ""); rec.Code != 200 {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body.String())
	}
	e.waitState(t, id, "cancelled")
	if got := strings.Join(e.pruneCalls(), ","); got != "PruneContainers" {
		t.Fatalf("a step started after the cancel: %s", got)
	}
	if rows := e.rows(t, 1); rows[0] != "docker.cleanup|cancelled|containers=2 networks=skipped images=skipped buildcache=skipped|synthetic-a" {
		t.Fatalf("rows = %q", rows)
	}
}

func TestDockerCleanupCancelAfterTheLastStepStaysSucceeded(t *testing.T) {
	e := newCleanEnv(t)
	e.happyData()
	started := make(chan struct{}, 1)
	e.fake.PruneHook = func(ctx context.Context, method string) error {
		if method == "PruneBuildCache" {
			started <- struct{}{}
			<-ctx.Done()
		}
		return nil
	}
	id := e.accepted(t)
	<-started
	go call(t, e.h, "POST", "/api/jobs/"+id+"/cancel", "")
	// Every step ran, so the job reports success and the row says so.
	e.waitState(t, id, "succeeded")
	if rows := e.rows(t, 1); rows[0] != "docker.cleanup|success|containers=2 networks=1 images=3 buildcache=4|synthetic-a" {
		t.Fatalf("rows = %q", rows)
	}
}

func TestDockerCleanupPanicFailsSafelyAndIsRecorded(t *testing.T) {
	e := newCleanEnv(t)
	e.fake.PruneHook = func(_ context.Context, method string) error {
		if method == "PruneNetworks" {
			panic("boom /home/user/secret")
		}
		return nil
	}
	id := e.accepted(t)
	j := e.waitState(t, id, "failed")
	if strings.Contains(strings.Join(outputLines(j), "\n"), "secret") {
		t.Fatal("panic text reached the output")
	}
	if rows := e.rows(t, 1); rows[0] != "docker.cleanup|failed|containers=unknown networks=unknown images=skipped buildcache=skipped|synthetic-a" {
		t.Fatalf("rows = %q", rows)
	}
	if _, running := e.mgr.TaskRunning("synthetic-a"); running {
		t.Fatal("task limit not released")
	}
}

func TestDockerCleanupShutdownCancelsAndRecords(t *testing.T) {
	e := newCleanEnv(t)
	started := make(chan struct{}, 1)
	e.fake.PruneHook = func(ctx context.Context, method string) error {
		if method == "PruneContainers" {
			started <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	e.accepted(t)
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := e.mgr.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	// The row is written before the task returns, so it exists once Shutdown has.
	if got := len(e.audit.Rows()); got != 1 {
		t.Fatalf("rows after shutdown = %d", got)
	}
	if r := e.audit.Rows()[0]; r.Outcome != "cancelled" {
		t.Fatalf("row = %+v", r)
	}
	if got := strings.Join(e.pruneCalls(), ","); got != "PruneContainers" {
		t.Fatalf("calls = %s", got)
	}
}

func TestDockerCleanupConfirmBypassAttemptsFail(t *testing.T) {
	big := `{"confirm":"` + strings.Repeat("a", 5000) + `"}`
	tests := []struct {
		name, body string
		status     int
		code       string
	}{
		{"no body", ``, 422, "invalid_request"},
		{"empty object", `{}`, 422, "invalid_request"},
		{"empty string", `{"confirm":""}`, 422, "invalid_request"},
		{"null", `{"confirm":null}`, 422, "invalid_request"},
		{"wrong text", `{"confirm":"yes"}`, 422, "invalid_request"},
		{"other prune text", `{"confirm":"delete-build-cache"}`, 422, "invalid_request"},
		{"container prune text", `{"confirm":"delete-stopped-containers"}`, 422, "invalid_request"},
		{"image prune text", `{"confirm":"delete-unused-images"}`, 422, "invalid_request"},
		{"volume prune text", `{"confirm":"delete-unused-volumes"}`, 422, "invalid_request"},
		{"upper case", `{"confirm":"Clean-Up-Docker"}`, 422, "invalid_request"},
		{"leading space", `{"confirm":" clean-up-docker"}`, 422, "invalid_request"},
		{"trailing space", `{"confirm":"clean-up-docker "}`, 422, "invalid_request"},
		{"trailing newline", `{"confirm":"clean-up-docker\n"}`, 422, "invalid_request"},
		{"nul suffix", `{"confirm":"clean-up-docker\u0000"}`, 422, "invalid_request"},
		{"look-alike dash", `{"confirm":"clean‑up-docker"}`, 422, "invalid_request"},
		{"wrong case key", `{"Confirm":"clean-up-docker"}`, 400, "bad_request"},
		{"extra key all", `{"confirm":"clean-up-docker","all":true}`, 400, "bad_request"},
		{"extra key volumes", `{"confirm":"clean-up-docker","volumes":true}`, 400, "bad_request"},
		{"extra key filters", `{"confirm":"clean-up-docker","filters":{"dangling":["false"]}}`, 400, "bad_request"},
		{"extra key force", `{"confirm":"clean-up-docker","force":true}`, 400, "bad_request"},
		{"duplicate key", `{"confirm":"nope","confirm":"clean-up-docker"}`, 400, "bad_request"},
		{"duplicate escaped key", `{"confirm":"clean-up-docker","confirm":"x"}`, 400, "bad_request"},
		{"nested", `{"confirm":{"confirm":"clean-up-docker"}}`, 400, "bad_request"},
		{"number", `{"confirm":5}`, 400, "bad_request"},
		{"array", `["clean-up-docker"]`, 400, "bad_request"},
		{"bare string", `"clean-up-docker"`, 400, "bad_request"},
		{"trailing data", `{"confirm":"clean-up-docker"} {}`, 400, "bad_request"},
		{"not json", `clean-up-docker`, 400, "bad_request"},
		{"oversize", big, 400, "bad_request"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newCleanEnv(t)
			wantErr(t, e.post(t, tc.body), tc.status, tc.code)
			if len(e.fake.Calls()) != 0 || len(e.audit.Rows()) != 0 || e.taskCount() != 0 {
				t.Fatal("a refused request reached Docker, the log or the job manager")
			}
		})
	}
	// The query string cannot carry the confirmation or any option.
	e := newCleanEnv(t)
	rec := call(t, e.h, "POST", dcPath+"?confirm=clean-up-docker&all=1&volumes=1", ``)
	wantErr(t, rec, 422, "invalid_request")
	if len(e.fake.Calls()) != 0 {
		t.Fatal("query reached Docker")
	}
}

func TestDockerCleanupProfileRules(t *testing.T) {
	e := newCleanEnv(t)
	e.gate.status = "Stopped"
	wantErr(t, e.post(t, dcConfirm), 409, "invalid_state")
	e.gate.status = "Running"
	e.provider.Err = dockerc.ErrRuntimeNotDocker
	wantErr(t, e.post(t, dcConfirm), 409, "invalid_state")
	e.provider.Err = nil
	e.gate.err = ErrProfileNotFound
	wantErr(t, e.post(t, dcConfirm), 404, "profile_not_found")
	e.gate.err = nil
	if len(e.fake.Calls()) != 0 || len(e.audit.Rows()) != 0 || e.taskCount() != 0 {
		t.Fatal("a refused request did work")
	}
	// A malformed profile name is the gate's invalid-name answer.
	e.gate.err = ErrInvalidProfileName
	wantErr(t, call(t, e.h, "POST", "/api/profiles/%24%28id%29/docker/cleanup", dcConfirm), 404, "profile_not_found")
}

func TestDockerCleanupNeedsTheToken(t *testing.T) {
	e := newCleanEnv(t)
	for _, m := range []string{"GET", "POST"} {
		req := httptest.NewRequest(m, dcPath, strings.NewReader(dcConfirm))
		req.Host = goodHost
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != 401 {
			t.Fatalf("%s: %d", m, rec.Code)
		}
	}
	if len(e.fake.Calls()) != 0 || e.taskCount() != 0 {
		t.Fatal("unauthenticated request did work")
	}
}

func TestDockerCleanupOneAtATimePerProfile(t *testing.T) {
	e := newCleanEnv(t)
	e.happyData()
	started := make(chan struct{}, 4)
	e.fake.PruneHook = func(ctx context.Context, method string) error {
		if method == "PruneContainers" {
			started <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	id := e.accepted(t)
	<-started
	w := wantErr(t, e.post(t, dcConfirm), 409, "conflict")
	if w.Error.Details["jobId"] != id {
		t.Fatalf("details = %v", w.Error.Details)
	}
	if n := len(e.fake.CallsTo("PruneContainers")); n != 1 {
		t.Fatalf("%d clean-ups reached Docker", n)
	}
	// Another profile has its own clean-up.
	if rec := call(t, e.h, "POST", "/api/profiles/synthetic-b/docker/cleanup", dcConfirm); rec.Code != 202 {
		t.Fatalf("other profile: %d %s", rec.Code, rec.Body.String())
	}
	<-started
	// Once the first one ends a new one is accepted.
	if rec := call(t, e.h, "POST", "/api/jobs/"+id+"/cancel", ""); rec.Code != 200 {
		t.Fatalf("cancel: %d", rec.Code)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		rec := e.post(t, dcConfirm)
		if rec.Code == 202 {
			<-started
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("place never freed: %d %s", rec.Code, rec.Body.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDockerCleanupAndLifecycleJobsRefuseEachOther(t *testing.T) {
	e := newCleanEnv(t)
	e.happyData()
	// A running restart refuses the clean-up with the job id.
	rec := call(t, e.h, "POST", "/api/profiles/synthetic-a/restart", "")
	if rec.Code != 202 {
		t.Fatalf("restart: %d %s", rec.Code, rec.Body.String())
	}
	restartID := decodeMap(t, rec)["jobId"].(string)
	// The route's own busy check answers first, from the same manager.
	w := wantErr(t, e.post(t, dcConfirm), 409, "profile_busy")
	if w.Error.Details["jobId"] != restartID {
		t.Fatalf("details = %v", w.Error.Details)
	}
	if len(e.fake.Calls()) != 0 || len(e.audit.Rows()) != 0 {
		t.Fatal("a refused clean-up reached Docker or the log")
	}
	close(e.release)
	e.waitState(t, restartID, "succeeded")
}

func TestDockerCleanupRefusesAtSubmitWhenALifecycleJobRaced(t *testing.T) {
	// The route's busy lookup says free (a start slipped in right after it);
	// the manager refuses under its own lock.
	e := newCleanEnv(t)
	e.h = NewHandler(testPort, testToken, NewAPI(WithJobs(e.mgr, e.gate),
		WithDockerCleanup(e.gate, e.provider, &fakeBusy{}, e.audit, e.mgr)), nil)
	rec := call(t, e.h, "POST", "/api/profiles/synthetic-a/restart", "")
	if rec.Code != 202 {
		t.Fatalf("restart: %d", rec.Code)
	}
	restartID := decodeMap(t, rec)["jobId"].(string)
	w := wantErr(t, e.post(t, dcConfirm), 409, "profile_busy")
	if w.Error.Details["jobId"] != restartID {
		t.Fatalf("details = %v", w.Error.Details)
	}
	if len(e.fake.Calls()) != 0 || len(e.audit.Rows()) != 0 {
		t.Fatal("a refused clean-up reached Docker or the log")
	}
	close(e.release)
	e.waitState(t, restartID, "succeeded")
}

func TestDockerCleanupBlocksDeleteWhileItRuns(t *testing.T) {
	e := newCleanEnv(t)
	started := make(chan struct{}, 1)
	e.fake.PruneHook = func(ctx context.Context, method string) error {
		if method == "PruneContainers" {
			started <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	e.accepted(t)
	<-started
	_, err := e.mgr.Submit(operations.Request{Action: operations.ActionDelete, Profile: "synthetic-a"})
	var tr *operations.TaskRunningError
	if !errors.As(err, &tr) {
		t.Fatalf("delete during clean-up: %v", err)
	}
}

func TestDockerCleanupRequiresAManager(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("no panic")
		}
	}()
	WithDockerCleanup(&fakeGate{}, &dockerctest.Provider{}, &fakeBusy{}, nil, nil)
}

// taskCount is 1 while a clean-up runs on the profile the tests use.
func (e *cleanEnv) taskCount() int {
	if _, running := e.mgr.TaskRunning("synthetic-a"); running {
		return 1
	}
	return 0
}

// Failures followed by a cancel end the job cancelled, and the closing line, the
// row and the state all say cancelled (the row keeps the failed word).
func TestDockerCleanupFailureThenCancelAgrees(t *testing.T) {
	e := newCleanEnv(t)
	e.happyData()
	e.fake.FailWith("PruneContainers", dockerc.ErrDockerUnavailable)
	started := make(chan struct{}, 1)
	e.fake.PruneHook = func(ctx context.Context, method string) error {
		if method == "PruneBuildCache" {
			started <- struct{}{}
			<-ctx.Done() // finishes fine although cancelled meanwhile
		}
		return nil
	}
	id := e.accepted(t)
	<-started
	go call(t, e.h, "POST", "/api/jobs/"+id+"/cancel", "")
	j := e.waitState(t, id, "cancelled")
	lines := outputLines(j)
	if lines[len(lines)-1] != cleanupCancelledLine {
		t.Fatalf("closing line = %q", lines[len(lines)-1])
	}
	if rows := e.rows(t, 1); rows[0] != "docker.cleanup|cancelled|containers=failed networks=1 images=3 buildcache=4|synthetic-a" {
		t.Fatalf("rows = %q", rows)
	}
}

// A panic after a cancel ends the job cancelled, and the row agrees.
func TestDockerCleanupPanicAfterCancelAgrees(t *testing.T) {
	e := newCleanEnv(t)
	started := make(chan struct{}, 1)
	e.fake.PruneHook = func(ctx context.Context, method string) error {
		started <- struct{}{}
		<-ctx.Done()
		panic("boom")
	}
	id := e.accepted(t)
	<-started
	go call(t, e.h, "POST", "/api/jobs/"+id+"/cancel", "")
	j := e.waitState(t, id, "cancelled")
	lines := outputLines(j)
	if lines[len(lines)-1] != cleanupCancelledLine {
		t.Fatalf("closing line = %q", lines[len(lines)-1])
	}
	if rows := e.rows(t, 1); rows[0] != "docker.cleanup|cancelled|containers=unknown networks=skipped images=skipped buildcache=skipped|synthetic-a" {
		t.Fatalf("rows = %q", rows)
	}
}
