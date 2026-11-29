package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
	"github.com/dlusignan/colima-ui/internal/operations"
)

func (e *composeEnv) get(t *testing.T, project string) (int, composeProjectJSON, string) {
	t.Helper()
	rec := call(t, e.h, "GET", "/api/profiles/synthetic-a/compose/"+project, "")
	var out composeProjectJSON
	if rec.Code == 200 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Code, out, rec.Body.String()
}

func dep(s, c string) dockerc.ComposeDependency {
	return dockerc.ComposeDependency{Service: s, Condition: c}
}

func TestComposeReadShapesServices(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ComposeMembers["shop"] = []dockerc.ComposeMember{
		{FullID: cidc('a'), Name: "shop-web-2", Service: "web", State: "exited",
			DependsOn: []dockerc.ComposeDependency{dep("db", dockerc.ConditionHealthy), dep("cache", "bogus"), dep("bad name", dockerc.ConditionStarted), dep("db", dockerc.ConditionStarted)}},
		{FullID: cidc('b'), Name: "shop-web-1", Service: "web", State: "running",
			DependsOn: []dockerc.ComposeDependency{dep("db", dockerc.ConditionStarted), dep("migrate", dockerc.ConditionCompleted), dep("db", dockerc.ConditionStarted)}},
		{FullID: cidc('c'), Name: "shop-db-1", Service: "db", State: "running"},
		{FullID: cidc('d'), Name: "shop-odd-1", Service: "", State: "running"},
		{FullID: cidc('e'), Name: "shop-db-2", Service: "db", State: "created"},
	}
	e.fake.ContainerDetails = map[string]dockerc.ContainerDetail{
		cidc('b'): {RestartCount: 3, Health: "unhealthy"},
		cidc('c'): {RestartCount: 0, Health: "healthy"},
		cidc('a'): {RestartCount: 0},
	}
	code, got, body := e.get(t, "shop")
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if got.Project != "shop" || got.Ungrouped != 1 || len(got.Services) != 3 {
		t.Fatalf("%+v", got)
	}
	db, migrate, web := got.Services[0], got.Services[1], got.Services[2]
	if db.Name != "db" || migrate.Name != "migrate" || web.Name != "web" {
		t.Fatalf("order: %s %s %s", db.Name, migrate.Name, web.Name)
	}
	// db: two containers sorted by name; the created one is unknown (null).
	if db.Total != 2 || db.Running != 1 || db.Containers[0].Name != "shop-db-1" || db.Containers[1].Name != "shop-db-2" ||
		db.Containers[0].ID != strings.Repeat("c", 12) || db.Containers[0].FullID != cidc('c') {
		t.Fatalf("db = %+v", db)
	}
	if h := db.Containers[0].Health; h == nil || *h != "healthy" {
		t.Fatalf("health = %v", h)
	}
	if c := db.Containers[1]; c.Health != nil || c.RestartCount != nil {
		t.Fatalf("created container must be unknown: %+v", c)
	}
	if len(db.DependsOn) != 0 || db.DependsOn == nil {
		t.Fatalf("db deps = %#v", db.DependsOn)
	}
	// A service named only in depends_on: no containers.
	if migrate.Total != 0 || migrate.Running != 0 || migrate.Containers == nil || len(migrate.Containers) != 0 {
		t.Fatalf("migrate = %+v", migrate)
	}
	// Edges: union of both containers, deduplicated, strongest condition, sorted,
	// bad condition and bad name dropped.
	want := []composeDependencyJSON{{"db", dockerc.ConditionHealthy}, {"migrate", dockerc.ConditionCompleted}}
	if len(web.DependsOn) != 2 || web.DependsOn[0] != want[0] || web.DependsOn[1] != want[1] {
		t.Fatalf("web deps = %+v", web.DependsOn)
	}
	// Health null when no health check, restartCount null never defaulted.
	if web.Containers[0].Name != "shop-web-1" || web.Containers[0].RestartCount == nil || *web.Containers[0].RestartCount != 3 {
		t.Fatalf("web = %+v", web.Containers)
	}
	if web.Containers[1].Health != nil || web.Containers[1].RestartCount == nil || *web.Containers[1].RestartCount != 0 {
		t.Fatalf("no health check: %+v", web.Containers[1])
	}
	for _, leak := range []string{"env", "label", "command", "mount"} {
		if strings.Contains(strings.ToLower(body), `"`+leak) {
			t.Fatalf("body carries %q", leak)
		}
	}
	if len(e.audit.Rows()) != 0 || len(e.mutations()) != 0 {
		t.Fatal("a read wrote something")
	}
}

func TestComposeReadInspectFailureIsNull(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.FailWith("InspectContainer", dockerc.ErrDockerUnavailable)
	code, got, body := e.get(t, "web")
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	for _, s := range got.Services {
		for _, c := range s.Containers {
			if c.Health != nil || c.RestartCount != nil {
				t.Fatalf("unknown must be null: %+v", c)
			}
		}
	}
	if !strings.Contains(body, `"health":null`) || !strings.Contains(body, `"restartCount":null`) {
		t.Fatal(body)
	}
}

func TestComposeReadRules(t *testing.T) {
	e := newComposeEnv(t)
	// Hostile and unknown names: 404 before anything is read.
	for _, bad := range []string{"WEB", "-web", "web.1", "web%2Fx", "web%00", strings.Repeat("a", 65)} {
		rec := call(t, e.h, "GET", "/api/profiles/synthetic-a/compose/"+bad, "")
		wantErr(t, rec, 404, "not_found")
	}
	e.gate.err = ErrProfileNotFound
	wantErr(t, call(t, e.h, "GET", "/api/profiles/synthetic-a/compose/web%2Fx", ""), 404, "not_found")
	e.gate.err = nil
	if len(e.fake.Calls()) != 0 || len(e.provider.Profiles()) != 0 {
		t.Fatal("Docker was reached")
	}
	wantErr(t, call(t, e.h, "GET", "/api/profiles/synthetic-a/compose/ghost", ""), 404, "not_found")
	// Body rules.
	wantErr(t, call(t, e.h, "GET", "/api/profiles/synthetic-a/compose/web", "{}"), 400, "bad_request")
	// Gate rules.
	e.gate.status = "stopped"
	wantErr(t, call(t, e.h, "GET", "/api/profiles/synthetic-a/compose/web", ""), 409, "invalid_state")
	e.gate.status = "running"
	e.provider.Err = dockerc.ErrRuntimeNotDocker
	wantErr(t, call(t, e.h, "GET", "/api/profiles/synthetic-a/compose/web", ""), 409, "invalid_state")
	e.provider.Err = nil
	e.fake.FailWith("ComposeProject", dockerc.ErrDockerUnavailable)
	rec := call(t, e.h, "GET", "/api/profiles/synthetic-a/compose/web", "")
	wantErr(t, rec, 502, "docker_unavailable")
	e.fake.FailWith("ComposeProject", dockerc.ErrProjectTooLarge)
	w := wantErr(t, call(t, e.h, "GET", "/api/profiles/synthetic-a/compose/web", ""), 409, "invalid_state")
	if w.Error.Details["reason"] != "project_too_large" {
		t.Fatalf("%v", w.Error.Details)
	}
	e.fake.FailWith("ComposeProject", nil)
}

func TestComposeReadIgnoresBusyProfileAndWritesNothing(t *testing.T) {
	e := newComposeEnv(t)
	if _, err := e.mgr.Submit(operations.Request{Action: operations.ActionStop, Profile: "synthetic-a"}); err != nil {
		t.Fatal(err)
	}
	code, got, body := e.get(t, "web")
	if code != 200 || len(got.Services) != 3 {
		t.Fatalf("%d %s", code, body)
	}
	if len(e.audit.Rows()) != 0 || len(e.mutations()) != 0 {
		t.Fatal("a read wrote something")
	}
}

func TestComposeReadNeedsTheToken(t *testing.T) {
	e := newComposeEnv(t)
	req := httptest.NewRequest("GET", "/api/profiles/synthetic-a/compose/web", nil)
	req.Host = goodHost
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	if rec.Code != 401 || len(e.fake.Calls()) != 0 {
		t.Fatalf("%d", rec.Code)
	}
}

func manyMembers(n int) []dockerc.ComposeMember {
	out := make([]dockerc.ComposeMember, n)
	for i := range out {
		out[i] = dockerc.ComposeMember{FullID: fmt.Sprintf("%064x", i+1), Name: fmt.Sprintf("m%03d", i), Service: "svc", State: "running"}
	}
	return out
}

func TestComposeReadCachesInspects(t *testing.T) {
	e := newComposeEnv(t)
	if code, _, body := e.get(t, "web"); code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	first := len(e.fake.CallsTo("InspectContainer"))
	if first != 3 {
		t.Fatalf("first read inspected %d", first)
	}
	code, got, _ := e.get(t, "web")
	if code != 200 || len(e.fake.CallsTo("InspectContainer")) != first {
		t.Fatalf("second read within 10s must not inspect: %d", len(e.fake.CallsTo("InspectContainer")))
	}
	if h := got.Services[0].Containers[0].Health; h == nil || *h != "healthy" {
		t.Fatalf("cached health lost: %v", h)
	}
}

func TestComposeReadFailuresAreNotCached(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.FailWith("InspectContainer", dockerc.ErrDockerUnavailable)
	e.get(t, "web")
	e.fake.FailWith("InspectContainer", nil)
	_, got, _ := e.get(t, "web")
	if c := got.Services[0].Containers[0]; c.RestartCount == nil {
		t.Fatalf("a failure was cached: %+v", c)
	}
}

func TestComposeReadInspectCapAndConcurrency(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ComposeMembers["big"] = manyMembers(150)
	var cur, peak atomic.Int32
	e.fake.ContainerHook = func(ctx context.Context, method, _ string) error {
		if method != "InspectContainer" {
			return nil
		}
		n := cur.Add(1)
		defer cur.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
		return nil
	}
	code, got, body := e.get(t, "big")
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if n := len(e.fake.CallsTo("InspectContainer")); n != healthMaxContainers {
		t.Fatalf("inspected %d, want the cap %d", n, healthMaxContainers)
	}
	if p := peak.Load(); p > int32(healthMaxInFlight) {
		t.Fatalf("peak in flight %d", p)
	}
	known := 0
	for _, c := range got.Services[0].Containers {
		if c.RestartCount != nil {
			known++
		}
	}
	if got.Services[0].Total != 150 || known != healthMaxContainers {
		t.Fatalf("total %d known %d", got.Services[0].Total, known)
	}
}

func TestComposeReadBudgetEndsASlowInspect(t *testing.T) {
	old := healthBudget
	healthBudget = 50 * time.Millisecond
	t.Cleanup(func() { healthBudget = old })
	e := newComposeEnv(t)
	slow := cidc('3')
	e.fake.ContainerHook = func(ctx context.Context, method, id string) error {
		if method == "InspectContainer" && id == slow {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	start := time.Now()
	code, got, body := e.get(t, "web")
	if code != 200 || time.Since(start) > 2*time.Second {
		t.Fatalf("%d after %v: %s", code, time.Since(start), body)
	}
	for _, s := range got.Services {
		for _, c := range s.Containers {
			if (c.FullID == slow) != (c.RestartCount == nil) {
				t.Fatalf("%+v", c)
			}
		}
	}
}

func TestComposeReadDropsUnknownConditionFlag(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ComposeMembers["shop"] = []dockerc.ComposeMember{
		{FullID: cidc('a'), Name: "a", Service: "web", State: "running",
			DependsOn: []dockerc.ComposeDependency{{Service: "cache", Condition: dockerc.ConditionStarted, Unknown: true}, dep("db", dockerc.ConditionHealthy)}},
	}
	_, got, _ := e.get(t, "shop")
	if len(got.Services) != 2 || got.Services[0].Name != "db" || len(got.Services[1].DependsOn) != 1 {
		t.Fatalf("%+v", got.Services)
	}
}
