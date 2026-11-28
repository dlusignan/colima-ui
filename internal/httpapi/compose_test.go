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
	"github.com/dlusignan/colima-ui/internal/dockerc"
	"github.com/dlusignan/colima-ui/internal/dockerc/dockerctest"
	"github.com/dlusignan/colima-ui/internal/operations"
)

func cidc(c byte) string { return strings.Repeat(string(c), 64) }

// Short ids of the synthetic web project: db, api, web, and one container of
// another project.
var dbID, apiID, webID, otherID = cidc('1'), cidc('2'), cidc('3'), cidc('4')

func member(id, svc, state string, deps ...dockerc.ComposeDependency) dockerc.ComposeMember {
	return dockerc.ComposeMember{FullID: id, Name: "synthetic-" + svc, Service: svc, State: state, DependsOn: deps}
}

func webProject(state string) []dockerc.ComposeMember {
	return []dockerc.ComposeMember{
		member(webID, "websvc", state, dockerc.ComposeDependency{Service: "apisvc", Condition: dockerc.ConditionStarted}),
		member(apiID, "apisvc", state, dockerc.ComposeDependency{Service: "dbsvc", Condition: dockerc.ConditionHealthy}),
		member(dbID, "dbsvc", state),
	}
}

type composeEnv struct {
	gate     *fakeGate
	fake     *dockerctest.Fake
	provider *dockerctest.Provider
	audit    *recordingAudit
	rec      *actionlog.Recorder
	mgr      *operations.Manager
	h        http.Handler
}

func newComposeEnv(t *testing.T, opts ...ComposeOption) *composeEnv {
	t.Helper()
	base := runtime.NumGoroutine()
	e := &composeEnv{gate: &fakeGate{status: "Running"}, fake: &dockerctest.Fake{}, audit: &recordingAudit{}}
	e.fake.ComposeMembers = map[string][]dockerc.ComposeMember{
		"web":   webProject("exited"),
		"other": {member(otherID, "othersvc", "exited")},
	}
	e.fake.ContainerDetail = dockerc.ContainerDetail{Status: "running", Health: "healthy"}
	e.provider = &dockerctest.Provider{Client: e.fake}
	e.rec = actionlog.New(e.audit)
	e.mgr = operations.New(operations.Options{Launcher: holdLauncher{}, Observers: []operations.Observer{e.rec}})
	opts = append([]ComposeOption{WithComposeWait(2*time.Second, 2*time.Millisecond)}, opts...)
	e.h = NewHandler(testPort, testToken, NewAPI(WithJobs(e.mgr, e.gate),
		WithComposeProjects(e.gate, e.provider, e.mgr, e.mgr, e.audit, opts...)), nil)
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

func (e *composeEnv) post(t *testing.T, project, verb, body string) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, e.h, "POST", "/api/profiles/synthetic-a/compose/"+project+"/"+verb, body)
}

func (e *composeEnv) accepted(t *testing.T, project, verb, body string) string {
	t.Helper()
	rec := e.post(t, project, verb, body)
	if rec.Code != 202 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	m := decodeMap(t, rec)
	if len(m) != 4 || m["action"] != "compose-"+verb || m["profile"] != "synthetic-a" || m["state"] != "running" {
		t.Fatalf("answer = %v", m)
	}
	return m["jobId"].(string)
}

func (e *composeEnv) waitState(t *testing.T, id, want string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		rec := call(t, e.h, "GET", "/api/jobs/"+id, "")
		j := decodeMap(t, rec)
		if j["state"] == want {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s is %v, want %s (%v)", id, j["state"], want, outputLines(j))
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// mutations lists the container calls that change something, as Method:short.
func (e *composeEnv) mutations() []string {
	var out []string
	for _, c := range e.fake.Calls() {
		switch c.Method {
		case "StartContainer", "StopContainer", "RestartContainer", "RemoveContainer", "PauseContainer", "UnpauseContainer", "PruneContainers":
			out = append(out, c.Method[:len(c.Method)-len("Container")]+":"+fmt.Sprint(c.Args[0])[:2])
		}
	}
	return out
}

func (e *composeEnv) rows(t *testing.T, n int) []string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for len(e.audit.Rows()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("audit rows = %d, want %d: %v", len(e.audit.Rows()), n, e.rowText())
		}
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(10 * time.Millisecond)
	if got := len(e.audit.Rows()); got != n {
		t.Fatalf("audit rows = %d, want %d: %v", got, n, e.rowText())
	}
	return e.rowText()
}

func (e *composeEnv) rowText() []string {
	var out []string
	for _, r := range e.audit.Rows() {
		d := "<nil>"
		if r.Detail != nil {
			d = *r.Detail
		}
		out = append(out, r.Action+"|"+r.Outcome+"|"+d+"|"+r.Profile)
	}
	return out
}

func join(s []string) string { return strings.Join(s, " ") }

func TestComposeStartOrdersDependenciesFirst(t *testing.T) {
	e := newComposeEnv(t)
	id := e.accepted(t, "web", "start", "")
	j := e.waitState(t, id, "succeeded")
	if got := join(e.mutations()); got != "Start:11 Start:22 Start:33" {
		t.Fatalf("mutations = %s", got)
	}
	// The wait line comes before the container that needs the wait.
	want := "Starting dbsvc (1 of 3)|Waiting for dbsvc to be healthy|Starting apisvc (2 of 3)|Starting websvc (3 of 3)|Project web started: 3 started, 0 already running."
	if got := strings.Join(outputLines(j), "|"); got != want {
		t.Fatalf("output = %s", got)
	}
	if j["exitCode"].(float64) != 0 {
		t.Fatalf("job = %v", j)
	}
	rows := e.rows(t, 4)
	if join(rows[:3]) != "docker.container.start|success|111111111111 changed=true|synthetic-a docker.container.start|success|222222222222 changed=true|synthetic-a docker.container.start|success|333333333333 changed=true|synthetic-a" {
		t.Fatalf("rows = %v", rows)
	}
	if rows[3] != "docker.compose.start|success|project=web started=3 skipped=0 failed=0 of 3|synthetic-a" {
		t.Fatalf("job row = %s", rows[3])
	}
	for _, r := range rows[3:] {
		for _, svc := range []string{"dbsvc", "apisvc", "websvc"} {
			if strings.Contains(r, svc) {
				t.Fatalf("a label value reached the log: %s", r)
			}
		}
	}
	// Only the project's own containers were looked at.
	for _, c := range e.fake.Calls() {
		if c.Method != "ComposeProject" && c.Method != "InspectContainer" && !strings.Contains(fmt.Sprint(dbID, apiID, webID), fmt.Sprint(c.Args[0])) {
			t.Fatalf("call %+v", c)
		}
	}
}

func TestComposeStopAndRemoveRunInReverse(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ComposeMembers["web"] = webProject("running")
	e.waitState(t, e.accepted(t, "web", "stop", ""), "succeeded")
	if got := join(e.mutations()); got != "Stop:33 Stop:22 Stop:11" {
		t.Fatalf("stop order = %s", got)
	}
	e.fake.Reset()
	e.fake.ComposeMembers["web"] = webProject("exited")
	id := e.accepted(t, "web", "remove", `{"confirm":"remove-project"}`)
	j := e.waitState(t, id, "succeeded")
	if got := join(e.mutations()); got != "Remove:33 Remove:22 Remove:11" {
		t.Fatalf("remove order = %s", got)
	}
	last := outputLines(j)
	if last[len(last)-1] != "Project web removed: 3 containers removed, 0 already gone. Volumes were kept." {
		t.Fatalf("output = %v", last)
	}
	all := e.rows(t, 3+1+3+1)
	if all[len(all)-1] != "docker.compose.remove|success|project=web removed=3 skipped=0 failed=0 of 3|synthetic-a" {
		t.Fatalf("rows = %v", all)
	}
}

func TestComposeRestartStopsThenStarts(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ComposeMembers["web"] = webProject("running")
	id := e.accepted(t, "web", "restart", "")
	j := e.waitState(t, id, "succeeded")
	if got := join(e.mutations()); got != "Stop:33 Stop:22 Stop:11 Start:11 Start:22 Start:33" {
		t.Fatalf("restart order = %s", got)
	}
	if len(e.fake.CallsTo("RestartContainer")) != 0 {
		t.Fatal("a project restart is stop then start")
	}
	last := outputLines(j)
	if last[len(last)-1] != "Project web restarted: 3 stopped, 3 started." {
		t.Fatalf("output = %v", last)
	}
	rows := e.rows(t, 7)
	if rows[6] != "docker.compose.restart|success|project=web stopped=3 started=3 skipped=0 failed=0 of 3|synthetic-a" {
		t.Fatalf("rows = %v", rows)
	}
}

func TestComposeSkipsContainersAlreadyInTheTargetState(t *testing.T) {
	e := newComposeEnv(t)
	ms := webProject("exited")
	ms[2].State = "running" // db
	e.fake.ComposeMembers["web"] = ms
	j := e.waitState(t, e.accepted(t, "web", "start", ""), "succeeded")
	if got := join(e.mutations()); got != "Start:22 Start:33" {
		t.Fatalf("mutations = %s", got)
	}
	if !strings.Contains(strings.Join(outputLines(j), "|"), "Skipping dbsvc, already running (1 of 3)") {
		t.Fatalf("output = %v", outputLines(j))
	}
	rows := e.rows(t, 3)
	if rows[2] != "docker.compose.start|success|project=web started=2 skipped=1 failed=0 of 3|synthetic-a" {
		t.Fatalf("rows = %v", rows)
	}
	// A stop of an already stopped project touches nothing.
	e.fake.Reset()
	e.waitState(t, e.accepted(t, "web", "stop", ""), "succeeded") // db is running: one stop
	if got := join(e.mutations()); got != "Stop:11" {
		t.Fatalf("stop = %s", got)
	}
}

func TestComposeOtherProjectsAreNeverTouched(t *testing.T) {
	e := newComposeEnv(t)
	e.waitState(t, e.accepted(t, "web", "start", ""), "succeeded")
	for _, m := range e.mutations() {
		if strings.HasSuffix(m, ":44") {
			t.Fatalf("other project's container was touched: %s", m)
		}
	}
	for _, c := range e.fake.CallsTo("ComposeProject") {
		if c.Args[0] != "web" {
			t.Fatalf("listed %v", c.Args)
		}
	}
	// The other project is its own list.
	e.fake.Reset()
	e.waitState(t, e.accepted(t, "other", "start", ""), "succeeded")
	if got := join(e.mutations()); got != "Start:44" {
		t.Fatalf("other = %s", got)
	}
}

func TestComposeHostileProjectNamesNeverReachDocker(t *testing.T) {
	e := newComposeEnv(t)
	for _, bad := range []string{
		"WEB", "-web", "_web", "web.1", "web%2Fx", "web%00", "web%0a", "a%20b", "web%22%5D%7D", "web%2Cevil%3D1",
		"%e2%80%8bweb", strings.Repeat("a", 65), "web%3B", "web%24%28id%29",
	} {
		for _, verb := range []string{"start", "stop", "restart", "remove"} {
			rec := call(t, e.h, "POST", "/api/profiles/synthetic-a/compose/"+bad+"/"+verb, `{"confirm":"remove-project"}`)
			if rec.Code != 404 {
				t.Fatalf("%s %s: %d %s", bad, verb, rec.Code, rec.Body.String())
			}
			for _, leak := range []string{"evil", "id)"} {
				if strings.Contains(rec.Body.String(), leak) {
					t.Fatalf("answer echoes %q", leak)
				}
			}
		}
	}
	if len(e.fake.Calls()) != 0 || len(e.provider.Profiles()) != 0 || len(e.audit.Rows()) != 0 {
		t.Fatalf("Docker or the log was reached: %+v %v", e.fake.Calls(), e.provider.Profiles())
	}
	// A project with no containers is a 404 and starts nothing.
	rec := e.post(t, "empty", "start", "")
	wantErr(t, rec, 404, "not_found")
	if len(e.mutations()) != 0 {
		t.Fatal("mutated")
	}
	if _, running := e.mgr.Busy("synthetic-a"); running {
		t.Fatal("slot taken")
	}
}

func TestComposeBodyRules(t *testing.T) {
	tests := []struct {
		name, verb, body string
		status           int
		code             string
	}{
		{"start with a body", "start", `{}`, 400, "bad_request"},
		{"stop with a body", "stop", `{"force":true}`, 400, "bad_request"},
		{"restart with a body", "restart", `x`, 400, "bad_request"},
		{"remove no body", "remove", ``, 422, "invalid_request"},
		{"remove empty object", "remove", `{}`, 422, "invalid_request"},
		{"remove wrong text", "remove", `{"confirm":"remove"}`, 422, "invalid_request"},
		{"remove wrong case", "remove", `{"confirm":"Remove-Project"}`, 422, "invalid_request"},
		{"remove padded", "remove", `{"confirm":" remove-project"}`, 422, "invalid_request"},
		{"remove other prune text", "remove", `{"confirm":"delete-stopped-containers"}`, 422, "invalid_request"},
		{"remove null", "remove", `{"confirm":null}`, 422, "invalid_request"},
		{"remove wrong key case", "remove", `{"Confirm":"remove-project"}`, 400, "bad_request"},
		{"remove unknown key", "remove", `{"confirm":"remove-project","force":true}`, 400, "bad_request"},
		{"remove volumes key", "remove", `{"confirm":"remove-project","volumes":true}`, 400, "bad_request"},
		{"remove duplicate key", "remove", `{"confirm":"x","confirm":"remove-project"}`, 400, "bad_request"},
		{"remove not json", "remove", `remove-project`, 400, "bad_request"},
		{"remove array", "remove", `["remove-project"]`, 400, "bad_request"},
		{"remove number", "remove", `{"confirm":5}`, 400, "bad_request"},
		{"remove trailing data", "remove", `{"confirm":"remove-project"} {}`, 400, "bad_request"},
		{"remove oversize", "remove", `{"confirm":"` + strings.Repeat("a", 2000) + `"}`, 400, "bad_request"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newComposeEnv(t)
			rec := e.post(t, "web", tc.verb, tc.body)
			wantErr(t, rec, tc.status, tc.code)
			if tc.status == 422 {
				if f := fieldsOf(t, rec); len(f) != 1 || f["confirm"] == nil {
					t.Fatalf("fields = %v", f)
				}
			}
			if len(e.fake.Calls()) != 0 || len(e.audit.Rows()) != 0 {
				t.Fatalf("Docker or the log was reached: %+v", e.fake.Calls())
			}
		})
	}
}

func TestComposeGateRules(t *testing.T) {
	e := newComposeEnv(t)
	e.gate.err = ErrProfileNotFound
	wantErr(t, e.post(t, "web", "start", ""), 404, "profile_not_found")
	e.gate.err = ErrInvalidProfileName
	wantErr(t, e.post(t, "web", "start", ""), 404, "profile_not_found")
	e.gate.err, e.gate.status = nil, "stopped"
	wantErr(t, e.post(t, "web", "start", ""), 409, "invalid_state")
	e.gate.status = "running"
	e.provider.Err = dockerc.ErrRuntimeNotDocker
	wantErr(t, e.post(t, "web", "start", ""), 409, "invalid_state")
	e.provider.Err = dockerc.ErrDockerUnavailable
	wantErr(t, e.post(t, "web", "stop", ""), 502, "docker_unavailable")
	if len(e.fake.Calls()) != 0 || len(e.audit.Rows()) != 0 {
		t.Fatal("a refused request reached Docker or the log")
	}
	// A lifecycle job on the profile answers profile_busy and takes no Docker call.
	e.provider.Err = nil
	if _, err := e.mgr.Submit(operations.Request{Action: operations.ActionStop, Profile: "synthetic-a"}); err != nil {
		t.Fatal(err)
	}
	w := wantErr(t, e.post(t, "web", "start", ""), 409, "profile_busy")
	if w.Error.Details["jobId"] == nil || len(e.fake.Calls()) != 0 {
		t.Fatalf("details = %v calls = %v", w.Error.Details, e.fake.Calls())
	}
}

func TestComposeNeedsTheToken(t *testing.T) {
	e := newComposeEnv(t)
	req := httptest.NewRequest("POST", "/api/profiles/synthetic-a/compose/web/start", nil)
	req.Host = goodHost
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != 401 || len(e.fake.Calls()) != 0 {
		t.Fatalf("%d", rec.Code)
	}
}

func TestComposeRemoveRefusesARunningProject(t *testing.T) {
	e := newComposeEnv(t)
	for _, bad := range []string{"running", "paused", "restarting", "removing", "", "weird"} {
		ms := webProject("exited")
		ms[1].State = bad
		e.fake.ComposeMembers["web"] = ms
		w := wantErr(t, e.post(t, "web", "remove", `{"confirm":"remove-project"}`), 409, "invalid_state")
		if w.Error.Details["reason"] != "project_running" {
			t.Fatalf("%q: details = %v", bad, w.Error.Details)
		}
	}
	if len(e.mutations()) != 0 || len(e.audit.Rows()) != 0 {
		t.Fatalf("mutated: %v", e.mutations())
	}
	if _, running := e.mgr.Busy("synthetic-a"); running {
		t.Fatal("slot taken")
	}
}

// A project that started running between the route's check and the job is
// refused inside the job: it fails, never removes anything and says it did not
// run.
func TestComposeRemoveRechecksInsideTheJob(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ComposeMembers["web"] = webProject("running")
	sum, err := e.mgr.SubmitTask(operations.TaskRequest{
		Action: operations.ActionComposeRemove, Profile: "synthetic-a", Subject: "web", Group: composeGroup,
		Run: composeTask("synthetic-a", "web", composeRemove, e.fake, e.audit, composeTimings{wait: time.Second, poll: time.Millisecond}),
	})
	if err != nil {
		t.Fatal(err)
	}
	j := e.waitState(t, sum.ID, "failed")
	if len(e.mutations()) != 0 {
		t.Fatalf("mutated: %v", e.mutations())
	}
	if got := outputLines(j); len(got) != 1 || got[0] != "error: some containers are not stopped, nothing was removed." {
		t.Fatalf("output = %v", got)
	}
	if rows := e.rows(t, 1); rows[0] != "docker.compose.remove|failed|project=web not run|synthetic-a" {
		t.Fatalf("rows = %v", rows)
	}
}

func TestComposeJobThatCannotReadTheProjectNeverRan(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.FailWith("ComposeProject", dockerc.ErrDockerUnavailable)
	sum, err := e.mgr.SubmitTask(operations.TaskRequest{
		Action: operations.ActionComposeStart, Profile: "synthetic-a", Subject: "web", Group: composeGroup,
		Run: composeTask("synthetic-a", "web", composeStart, e.fake, e.audit, composeTimings{wait: time.Second, poll: time.Millisecond}),
	})
	if err != nil {
		t.Fatal(err)
	}
	j := e.waitState(t, sum.ID, "failed")
	if len(e.mutations()) != 0 {
		t.Fatal("mutated")
	}
	if got := outputLines(j); len(got) != 1 || got[0] != "error: the containers of the project could not be read." {
		t.Fatalf("output = %v", got)
	}
	if rows := e.rows(t, 1); rows[0] != "docker.compose.start|failed|project=web not run|synthetic-a" {
		t.Fatalf("rows = %v", rows)
	}
	// An empty project at job time is the same.
	e.fake.FailWith("ComposeProject", nil)
	e.fake.ComposeMembers["web"] = nil
	sum, _ = e.mgr.SubmitTask(operations.TaskRequest{
		Action: operations.ActionComposeStart, Profile: "synthetic-a", Subject: "web", Group: composeGroup,
		Run: composeTask("synthetic-a", "web", composeStart, e.fake, e.audit, composeTimings{wait: time.Second, poll: time.Millisecond}),
	})
	j = e.waitState(t, sum.ID, "failed")
	if got := outputLines(j); got[0] != "error: the project has no containers." {
		t.Fatalf("output = %v", got)
	}
}

func TestComposeFailureStopsDependantsAndNamesTheContainer(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ContainerHook = func(_ context.Context, method, id string) error {
		if method == "StartContainer" && id == apiID {
			return dockerc.ErrConflict
		}
		return nil
	}
	id := e.accepted(t, "web", "start", "")
	j := e.waitState(t, id, "failed")
	if got := join(e.mutations()); got != "Start:11 Start:22" {
		t.Fatalf("mutations = %s (websvc depends on apisvc and must not start)", got)
	}
	out := outputLines(j)
	if out[len(out)-1] != "error: Docker refused to start apisvc in its current state. Nothing further was run." {
		t.Fatalf("output = %v", out)
	}
	if j["exitCode"].(float64) != 1 {
		t.Fatalf("job = %v", j)
	}
	rows := e.rows(t, 3)
	if rows[1] != "docker.container.start|failed|222222222222 changed=false|synthetic-a" ||
		rows[2] != "docker.compose.start|failed|project=web started=1 skipped=0 failed=1 of 3|synthetic-a" {
		t.Fatalf("rows = %v", rows)
	}
	// The earlier container is left as it is: no stop was sent.
	if len(e.fake.CallsTo("StopContainer")) != 0 {
		t.Fatal("rolled back")
	}
}

func TestComposeFailureOfTheFirstCallIsNotRun(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ContainerHook = func(_ context.Context, method, id string) error { return dockerc.ErrObjectNotFound }
	j := e.waitState(t, e.accepted(t, "web", "start", ""), "failed")
	out := outputLines(j)
	if out[len(out)-1] != "error: dbsvc no longer exists. Nothing further was run." {
		t.Fatalf("output = %v", out)
	}
	rows := e.rows(t, 2)
	if rows[1] != "docker.compose.start|failed|project=web not run|synthetic-a" {
		t.Fatalf("rows = %v", rows)
	}
}

func TestComposeUnknownFailureTextIsFixed(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ContainerHook = func(_ context.Context, method, id string) error {
		return errors.New("secret /home/user/.colima/x says no")
	}
	j := e.waitState(t, e.accepted(t, "web", "start", ""), "failed")
	body := strings.Join(outputLines(j), "|")
	if strings.Contains(body, "secret") || strings.Contains(body, ".colima") {
		t.Fatalf("output leaks: %s", body)
	}
	if out := outputLines(j); out[len(out)-1] != "error: Docker could not start dbsvc. Nothing further was run." {
		t.Fatalf("output = %v", out)
	}
	for _, r := range e.rows(t, 2) {
		if strings.Contains(r, "secret") {
			t.Fatalf("row leaks: %s", r)
		}
	}
}

// detailFunc builds a ContainerDetailFunc from a per-id sequence of answers; the
// last answer repeats.
func detailSeq(m map[string][]dockerc.ContainerDetail) func(string) (dockerc.ContainerDetail, bool) {
	var mu sync.Mutex
	n := map[string]int{}
	return func(id string) (dockerc.ContainerDetail, bool) {
		mu.Lock()
		defer mu.Unlock()
		seq, ok := m[id]
		if !ok {
			return dockerc.ContainerDetail{}, false
		}
		i := n[id]
		if i < len(seq)-1 {
			n[id]++
		}
		return seq[i], true
	}
}

func TestComposeWaitsForHealthy(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ContainerDetailFunc = detailSeq(map[string][]dockerc.ContainerDetail{dbID: {
		{Status: "running", Health: "starting"}, {Status: "running", Health: "starting"}, {Status: "running", Health: "healthy"},
	}})
	j := e.waitState(t, e.accepted(t, "web", "start", ""), "succeeded")
	if got := join(e.mutations()); got != "Start:11 Start:22 Start:33" {
		t.Fatalf("mutations = %s", got)
	}
	if n := len(e.fake.CallsTo("InspectContainer")); n != 3 {
		t.Fatalf("inspects = %d", n)
	}
	// The start of apisvc came after the third look, never before.
	calls := e.fake.Calls()
	var seq []string
	for _, c := range calls {
		if c.Method == "StartContainer" || c.Method == "InspectContainer" {
			seq = append(seq, c.Method[:5]+fmt.Sprint(c.Args[0])[:1])
		}
	}
	if join(seq) != "Start1 Inspe1 Inspe1 Inspe1 Start2 Start3" {
		t.Fatalf("sequence = %v", seq)
	}
	_ = j
}

func TestComposeWaitsForCompletedSuccessfully(t *testing.T) {
	e := newComposeEnv(t)
	ms := webProject("exited")
	ms[1].DependsOn = []dockerc.ComposeDependency{{Service: "dbsvc", Condition: dockerc.ConditionCompleted}}
	e.fake.ComposeMembers["web"] = ms
	e.fake.ContainerDetailFunc = detailSeq(map[string][]dockerc.ContainerDetail{dbID: {
		{Status: "running"}, {Status: "exited", ExitCode: 0},
	}})
	e.waitState(t, e.accepted(t, "web", "start", ""), "succeeded")
	if got := join(e.mutations()); got != "Start:11 Start:22 Start:33" {
		t.Fatalf("mutations = %s", got)
	}
}

func TestComposeWaitFailures(t *testing.T) {
	tests := []struct {
		name string
		cond string
		seq  []dockerc.ContainerDetail
		line string
	}{
		{"unhealthy", dockerc.ConditionHealthy, []dockerc.ContainerDetail{{Status: "running", Health: "unhealthy"}},
			"error: dbsvc reported unhealthy. apisvc was not started."},
		{"no health check", dockerc.ConditionHealthy, []dockerc.ContainerDetail{{Status: "running"}},
			"error: dbsvc has no health check to wait for. apisvc was not started."},
		{"health none", dockerc.ConditionHealthy, []dockerc.ContainerDetail{{Status: "running", Health: "none"}},
			"error: dbsvc has no health check to wait for. apisvc was not started."},
		{"exited before healthy", dockerc.ConditionHealthy, []dockerc.ContainerDetail{{Status: "exited", ExitCode: 1}},
			"error: dbsvc stopped before it became healthy. apisvc was not started."},
		{"nonzero exit", dockerc.ConditionCompleted, []dockerc.ContainerDetail{{Status: "exited", ExitCode: 3}},
			"error: dbsvc exited with code 3. apisvc was not started."},
		{"timeout healthy", dockerc.ConditionHealthy, []dockerc.ContainerDetail{{Status: "running", Health: "starting"}},
			"error: dbsvc did not become healthy in time. apisvc was not started."},
		{"timeout completed", dockerc.ConditionCompleted, []dockerc.ContainerDetail{{Status: "running"}},
			"error: dbsvc did not become completed in time. apisvc was not started."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newComposeEnv(t, WithComposeWait(60*time.Millisecond, 2*time.Millisecond))
			ms := webProject("exited")
			ms[1].DependsOn = []dockerc.ComposeDependency{{Service: "dbsvc", Condition: tc.cond}}
			e.fake.ComposeMembers["web"] = ms
			e.fake.ContainerDetailFunc = detailSeq(map[string][]dockerc.ContainerDetail{dbID: tc.seq})
			j := e.waitState(t, e.accepted(t, "web", "start", ""), "failed")
			out := outputLines(j)
			if out[len(out)-1] != tc.line {
				t.Fatalf("output = %v", out)
			}
			if got := join(e.mutations()); got != "Start:11" {
				t.Fatalf("mutations = %s: the dependant must not start", got)
			}
			rows := e.rows(t, 2)
			if rows[1] != "docker.compose.start|failed|project=web started=1 skipped=0 failed=1 of 3|synthetic-a" {
				t.Fatalf("rows = %v", rows)
			}
		})
	}
}

func TestComposeWaitReadFailureFailsTheJob(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.FailWith("InspectContainer", errors.New("secret /home/x"))
	j := e.waitState(t, e.accepted(t, "web", "start", ""), "failed")
	out := outputLines(j)
	if out[len(out)-1] != "error: the state of dbsvc could not be read. apisvc was not started." || strings.Contains(strings.Join(out, ""), "secret") {
		t.Fatalf("output = %v", out)
	}
}

func TestComposeCancelDuringAWait(t *testing.T) {
	e := newComposeEnv(t)
	inWait := make(chan struct{}, 1)
	e.fake.ContainerDetailFunc = func(id string) (dockerc.ContainerDetail, bool) {
		select {
		case inWait <- struct{}{}:
		default:
		}
		return dockerc.ContainerDetail{Status: "running", Health: "starting"}, true
	}
	id := e.accepted(t, "web", "start", "")
	<-inWait
	if rec := call(t, e.h, "POST", "/api/jobs/"+id+"/cancel", ""); rec.Code != 200 {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body.String())
	}
	j := e.waitState(t, id, "cancelled")
	out := outputLines(j)
	if out[len(out)-1] != "Project web start cancelled after 1 of 3 containers." {
		t.Fatalf("output = %v", out)
	}
	if got := join(e.mutations()); got != "Start:11" {
		t.Fatalf("mutations = %s", got)
	}
	rows := e.rows(t, 2)
	if rows[1] != "docker.compose.start|cancelled|project=web started=1 skipped=0 failed=0 of 3|synthetic-a" {
		t.Fatalf("rows = %v", rows)
	}
}

func TestComposeCancelBeforeAnyCallIsNotRun(t *testing.T) {
	e := newComposeEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := composeTask("synthetic-a", "web", composeStop, e.fake, e.audit, composeTimings{wait: time.Second, poll: time.Millisecond})(ctx, func(string) {})
	if !errors.Is(err, operations.ErrTaskNotRun) || len(e.mutations()) != 0 {
		t.Fatalf("err = %v, mutations = %v", err, e.mutations())
	}
}

func TestComposeCancelInsideACall(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ComposeMembers["web"] = webProject("running")
	inCall := make(chan struct{})
	e.fake.ContainerHook = func(ctx context.Context, method, id string) error {
		if method == "StopContainer" && id == apiID {
			close(inCall)
			<-ctx.Done()
			return fmt.Errorf("dockerc: %w", ctx.Err())
		}
		return nil
	}
	id := e.accepted(t, "web", "stop", "")
	<-inCall
	if rec := call(t, e.h, "POST", "/api/jobs/"+id+"/cancel", ""); rec.Code != 200 {
		t.Fatalf("cancel: %d", rec.Code)
	}
	j := e.waitState(t, id, "cancelled")
	out := outputLines(j)
	if out[len(out)-1] != "Project web stop cancelled after 1 of 3 containers." {
		t.Fatalf("output = %v", out)
	}
	rows := e.rows(t, 3)
	if rows[1] != "docker.container.stop|failed|222222222222 changed=unknown|synthetic-a" ||
		rows[2] != "docker.compose.stop|cancelled|project=web stopped=1 skipped=0 failed=0 of 3|synthetic-a" {
		t.Fatalf("rows = %v", rows)
	}
}

func TestComposeShutdownCancelsAndAwaitsTheJob(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ComposeMembers["web"] = webProject("running")
	inCall := make(chan struct{})
	e.fake.ContainerHook = func(ctx context.Context, method, id string) error {
		if method == "StopContainer" {
			close(inCall)
			<-ctx.Done()
			return fmt.Errorf("dockerc: %w", ctx.Err())
		}
		return nil
	}
	id := e.accepted(t, "web", "stop", "")
	<-inCall
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.mgr.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	// Shutdown returns only after the job's end is recorded.
	j := e.waitState(t, id, "cancelled")
	out := outputLines(j)
	if !strings.HasPrefix(out[len(out)-1], "Project web stop cancelled after 0 of 3") {
		t.Fatalf("output = %v", out)
	}
	if _, err := e.mgr.SubmitTask(operations.TaskRequest{Action: operations.ActionComposeStart, Profile: "p", Subject: "web", Run: func(context.Context, func(string)) error { return nil }}); !errors.Is(err, operations.ErrClosed) {
		t.Fatalf("submit after shutdown: %v", err)
	}
}

func TestComposeOneJobPerProjectAndAtMostTwoPerProfile(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ComposeMembers["web"] = webProject("running")
	e.fake.ComposeMembers["p2"] = []dockerc.ComposeMember{member(cidc('5'), "s2", "running")}
	e.fake.ComposeMembers["p3"] = []dockerc.ComposeMember{member(cidc('6'), "s3", "running")}
	block := make(chan struct{})
	started := make(chan struct{}, 8)
	e.fake.ContainerHook = func(ctx context.Context, method, id string) error {
		if method == "StopContainer" {
			started <- struct{}{}
			select {
			case <-block:
			case <-ctx.Done():
			}
		}
		return nil
	}
	id1 := e.accepted(t, "web", "stop", "")
	e.accepted(t, "p2", "stop", "")
	<-started
	<-started
	// Same project, any verb: 409 conflict naming the running job.
	for _, verb := range []string{"stop", "start", "restart"} {
		w := wantErr(t, e.post(t, "web", verb, ""), 409, "conflict")
		if w.Error.Details["jobId"] != id1 || w.Error.Details["name"] != "web" {
			t.Fatalf("%s details = %v", verb, w.Error.Details)
		}
	}
	// A third project hits the per-profile limit.
	w := wantErr(t, e.post(t, "p3", "stop", ""), 409, "conflict")
	if w.Error.Details["limit"] != float64(2) {
		t.Fatalf("details = %v", w.Error.Details)
	}
	// Another profile has its own budget.
	if rec := call(t, e.h, "POST", "/api/profiles/synthetic-b/compose/p3/stop", ""); rec.Code != 202 {
		t.Fatalf("other profile: %d %s", rec.Code, rec.Body.String())
	}
	<-started
	close(block)
	e.waitState(t, id1, "succeeded")
	// A finished job frees its project and its place.
	deadline := time.Now().Add(3 * time.Second)
	for {
		rec := e.post(t, "p3", "stop", "")
		if rec.Code == 202 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("limit never released: %d %s", rec.Code, rec.Body.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestComposeStartRefusedByLifecycleJobInsideSubmit(t *testing.T) {
	e := newComposeEnv(t)
	for _, act := range []operations.Action{operations.ActionStop, operations.ActionStart, operations.ActionRestart, operations.ActionDelete, operations.ActionUpdate, operations.ActionKubernetesStart} {
		mgr := operations.New(operations.Options{Launcher: holdLauncher{}})
		if _, err := mgr.Submit(operations.Request{Action: act, Profile: "synthetic-a"}); err != nil {
			t.Fatal(err)
		}
		_, err := mgr.SubmitTask(operations.TaskRequest{
			Action: operations.ActionComposeStart, Profile: "synthetic-a", Subject: "web", Group: composeGroup,
			RefuseWhileProfileBusy: true,
			Run:                    func(context.Context, func(string)) error { t.Error("ran"); return nil },
		})
		var blocked *operations.TaskBlockedError
		if !errors.As(err, &blocked) || blocked.Action != act {
			t.Fatalf("%s: err = %v", act, err)
		}
		// Another profile is not blocked.
		done := make(chan struct{})
		if _, err := mgr.SubmitTask(operations.TaskRequest{
			Action: operations.ActionComposeStart, Profile: "synthetic-b", Subject: "web", Group: composeGroup,
			RefuseWhileProfileBusy: true,
			Run:                    func(context.Context, func(string)) error { close(done); return nil },
		}); err != nil {
			t.Fatal(err)
		}
		<-done
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		if err := mgr.Shutdown(ctx); err != nil {
			t.Fatal(err)
		}
		cancel()
	}
	_ = e
}

// A task job on a profile refuses a delete of that profile (the existing
// TaskRunning rule covers Compose jobs because they are task jobs).
func TestComposeJobRefusesDeleteOfItsProfile(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ComposeMembers["web"] = webProject("running")
	release := make(chan struct{})
	e.fake.ContainerHook = func(ctx context.Context, method, id string) error {
		if method == "StopContainer" {
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
		return nil
	}
	id := e.accepted(t, "web", "stop", "")
	var delErr *operations.TaskRunningError
	for i := 0; i < 200; i++ {
		_, err := e.mgr.Submit(operations.Request{Action: operations.ActionDelete, Profile: "synthetic-a"})
		if errors.As(err, &delErr) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if delErr == nil || delErr.JobID != id {
		t.Fatalf("delete err = %v", delErr)
	}
	close(release)
	e.waitState(t, id, "succeeded")
}

func TestComposeStartSkipsPausedAndRestartingContainers(t *testing.T) {
	e := newComposeEnv(t)
	ms := webProject("exited")
	ms[2].State = "paused"     // db
	ms[1].State = "restarting" // api
	e.fake.ComposeMembers["web"] = ms
	j := e.waitState(t, e.accepted(t, "web", "start", ""), "succeeded")
	if got := join(e.mutations()); got != "Start:33" {
		t.Fatalf("mutations = %s", got)
	}
	out := strings.Join(outputLines(j), "|")
	if !strings.Contains(out, "Skipping dbsvc, paused (unpause it first) (1 of 3)") || !strings.Contains(out, "Skipping apisvc, already running (2 of 3)") {
		t.Fatalf("output = %s", out)
	}
	if rows := e.rows(t, 2); rows[1] != "docker.compose.start|success|project=web started=1 skipped=2 failed=0 of 3|synthetic-a" {
		t.Fatalf("rows = %v", rows)
	}
	// The wait for a skipped dependency still looks at it (apisvc needs dbsvc healthy).
}

// A 304 no-op and a refusal made before Docker did anything are not attempts:
// a job made of those alone is reported as not run.
func TestComposeNoOpCallsAreNotAttempts(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ContainerUnchanged = true
	e.fake.ContainerHook = func(_ context.Context, method, id string) error {
		if method == "StartContainer" && id == apiID {
			return dockerc.ErrConflict
		}
		return nil
	}
	e.waitState(t, e.accepted(t, "web", "start", ""), "failed")
	rows := e.rows(t, 3)
	if rows[2] != "docker.compose.start|failed|project=web not run|synthetic-a" {
		t.Fatalf("rows = %v", rows)
	}
	// All no-ops and no failure still succeeds, with honest counts.
	e2 := newComposeEnv(t)
	e2.fake.ContainerUnchanged = true
	e2.waitState(t, e2.accepted(t, "web", "start", ""), "succeeded")
	if rows := e2.rows(t, 4); rows[3] != "docker.compose.start|success|project=web started=0 skipped=3 failed=0 of 3|synthetic-a" {
		t.Fatalf("rows = %v", rows)
	}
}

// The limits are looked up before Docker is read, so a remove sent during a stop
// job answers conflict with the running job, not project_running.
func TestComposeConflictIsAnsweredBeforeDockerIsRead(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ComposeMembers["web"] = webProject("running")
	block := make(chan struct{})
	started := make(chan struct{}, 4)
	e.fake.ContainerHook = func(ctx context.Context, method, id string) error {
		if method == "StopContainer" {
			started <- struct{}{}
			select {
			case <-block:
			case <-ctx.Done():
			}
		}
		return nil
	}
	id := e.accepted(t, "web", "stop", "")
	<-started
	listed := len(e.fake.CallsTo("ComposeProject"))
	w := wantErr(t, e.post(t, "web", "remove", `{"confirm":"remove-project"}`), 409, "conflict")
	if w.Error.Details["jobId"] != id {
		t.Fatalf("details = %v", w.Error.Details)
	}
	e.fake.FailWith("ComposeProject", dockerc.ErrDockerUnavailable)
	wantErr(t, e.post(t, "web", "start", ""), 409, "conflict")
	if n := len(e.fake.CallsTo("ComposeProject")); n != listed {
		t.Fatalf("Docker was read %d more times", n-listed)
	}
	close(block)
	e.waitState(t, id, "succeeded")
}

func TestComposeTooLargeProject(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.FailWith("ComposeProject", dockerc.ErrProjectTooLarge)
	w := wantErr(t, e.post(t, "web", "start", ""), 409, "invalid_state")
	if w.Error.Details["reason"] != "project_too_large" || w.Error.Details["limit"] != float64(dockerc.MaxComposeMembers) {
		t.Fatalf("details = %v", w.Error.Details)
	}
	if len(e.mutations()) != 0 {
		t.Fatal("mutated")
	}
	// Inside the job the same refusal is a failed job that never ran.
	sum, err := e.mgr.SubmitTask(operations.TaskRequest{
		Action: operations.ActionComposeStart, Profile: "synthetic-a", Subject: "web", Group: composeGroup,
		Run: composeTask("synthetic-a", "web", composeStart, e.fake, e.audit, composeTimings{wait: time.Second, poll: time.Millisecond}),
	})
	if err != nil {
		t.Fatal(err)
	}
	j := e.waitState(t, sum.ID, "failed")
	if got := outputLines(j); len(got) != 1 || got[0] != "error: the project has more than 200 containers, which a project job does not manage." {
		t.Fatalf("output = %v", got)
	}
	if rows := e.rows(t, 1); rows[0] != "docker.compose.start|failed|project=web not run|synthetic-a" {
		t.Fatalf("rows = %v", rows)
	}
}

// Restart starts every member, including one that was stopped before.
func TestComposeRestartStartsPreviouslyStoppedMembers(t *testing.T) {
	e := newComposeEnv(t)
	ms := webProject("running")
	ms[0].State = "exited" // web was already stopped
	e.fake.ComposeMembers["web"] = ms
	e.waitState(t, e.accepted(t, "web", "restart", ""), "succeeded")
	if got := join(e.mutations()); got != "Stop:22 Stop:11 Start:11 Start:22 Start:33" {
		t.Fatalf("mutations = %s", got)
	}
}
