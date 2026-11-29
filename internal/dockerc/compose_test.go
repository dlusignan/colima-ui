package dockerc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func cid(c byte) string { return strings.Repeat(string(c), 64) }

func mem(c byte, svc string, deps ...ComposeDependency) ComposeMember {
	return ComposeMember{FullID: cid(c), Name: "synthetic-" + svc, Service: svc, State: "exited", DependsOn: deps}
}

func dep(svc, cond string) ComposeDependency { return ComposeDependency{Service: svc, Condition: cond} }

func order(steps []ComposeStep) string {
	var s []string
	for _, st := range steps {
		s = append(s, st.Member.Service)
	}
	return strings.Join(s, ",")
}

func TestPlanComposeStartDependenciesFirst(t *testing.T) {
	ms := []ComposeMember{
		mem('a', "web", dep("api", ConditionStarted)),
		mem('b', "api", dep("db", ConditionHealthy), dep("cache", ConditionStarted)),
		mem('c', "db"),
		mem('d', "cache"),
	}
	steps := PlanComposeStart(ms)
	if got := order(steps); got != "cache,db,api,web" {
		t.Fatalf("order = %s", got)
	}
	if got := order(ReverseSteps(steps)); got != "web,api,db,cache" {
		t.Fatalf("reverse = %s", got)
	}
	api := steps[2]
	if len(api.Waits) != 1 || api.Waits[0].Service != "db" || api.Waits[0].Condition != ConditionHealthy ||
		len(api.Waits[0].Targets) != 1 || api.Waits[0].Targets[0] != cid('c') {
		t.Fatalf("api waits = %+v", api.Waits)
	}
	if len(steps[3].Waits) != 0 {
		t.Fatalf("a started-only dependency must not be waited for: %+v", steps[3].Waits)
	}
	// The input is not reordered.
	if ms[0].Service != "web" {
		t.Fatal("input changed")
	}
}

func TestPlanComposeStartIsDeterministicWhateverTheInputOrder(t *testing.T) {
	a := []ComposeMember{mem('a', "x"), mem('b', "y"), mem('c', "z", dep("x", ConditionStarted))}
	b := []ComposeMember{a[2], a[1], a[0]}
	if order(PlanComposeStart(a)) != order(PlanComposeStart(b)) {
		t.Fatal("plan depends on the input order")
	}
}

func TestPlanComposeStartCyclesDoNotHang(t *testing.T) {
	ms := []ComposeMember{
		mem('a', "a", dep("b", ConditionHealthy)),
		mem('b', "b", dep("c", ConditionHealthy)),
		mem('c', "c", dep("a", ConditionHealthy)),
		mem('d', "self", dep("self", ConditionHealthy)),
	}
	done := make(chan []ComposeStep, 1)
	go func() { done <- PlanComposeStart(ms) }()
	select {
	case steps := <-done:
		if len(steps) != 4 {
			t.Fatalf("steps = %d", len(steps))
		}
		seen := map[string]bool{}
		for _, s := range steps {
			if seen[s.Member.Service] {
				t.Fatalf("duplicate %s", s.Member.Service)
			}
			seen[s.Member.Service] = true
		}
		// "self" is ready at once. The cycle is then cut at "a", the first
		// remaining container in sorted order; it must not wait for the
		// container the cut left unplaced.
		if order(steps) != "self,a,c,b" || len(steps[1].Waits) != 0 {
			t.Fatalf("order = %s, a waits = %+v", order(steps), steps[1].Waits)
		}
		if len(steps[2].Waits) != 1 || steps[2].Waits[0].Service != "a" {
			t.Fatalf("c waits = %+v", steps[2].Waits)
		}
		if got := order(PlanComposeStart(ms)); got != order(steps) {
			t.Fatal("cycle breaking is not deterministic")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("PlanComposeStart hung on a cycle")
	}
}

func TestPlanComposeStartIgnoresUnknownServicesAndScaledSiblings(t *testing.T) {
	ms := []ComposeMember{
		mem('a', "web", dep("ghost", ConditionHealthy), dep("db", ConditionHealthy)),
		mem('b', "db"),
		{FullID: cid('c'), Name: "synthetic-db-2", Service: "db", State: "exited"},
		{FullID: cid('d'), Name: "no-service", State: "exited"},
	}
	steps := PlanComposeStart(ms)
	if len(steps) != 4 || steps[3].Member.Service != "web" {
		t.Fatalf("order = %s", order(steps))
	}
	w := steps[3].Waits
	if len(w) != 1 || w[0].Service != "db" || len(w[0].Targets) != 2 {
		t.Fatalf("waits = %+v", w)
	}
}

func TestParseDependsOn(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"db:service_healthy:true", "db/service_healthy"},
		{"db:service_healthy:true,cache:service_started:false", "db/service_healthy cache/service_started"},
		{"db", "db/service_started"},
		{"db:weird:true", "db/service_started"},
		{" db : service_healthy ", ""}, // spaces inside an entry are not a valid name
		{"db:service_started:true,db:service_completed_successfully:true", "db/service_completed_successfully"},
		{"db:service_completed_successfully:true,db:service_started:true", "db/service_completed_successfully"},
		{",,:,a:b:c:d:e,../x:service_healthy,ok:service_healthy:true:restart", "a/service_started ok/service_healthy"},
		{"bad name:service_healthy", ""},
		// Compose writes service:condition:restart; the third field is ignored
		// and a "false" never turns a dependency optional.
		{"db:service_healthy:false", "db/service_healthy"},
		{"db:service_completed_successfully:true", "db/service_completed_successfully"},
		{"ünï:service_healthy", ""},
	}
	for _, tt := range tests {
		var got []string
		for _, d := range parseDependsOn(tt.in) {
			got = append(got, d.Service+"/"+d.Condition)
		}
		if strings.Join(got, " ") != tt.want {
			t.Errorf("%q: got %q want %q", tt.in, got, tt.want)
		}
	}
	if got := parseDependsOn(strings.Repeat("a,", maxDependsOnLen)); got != nil {
		t.Fatal("an oversized label must be ignored")
	}
	var many []string
	for i := 0; i < 200; i++ {
		many = append(many, fmt.Sprintf("s%d:service_started", i))
	}
	if got := parseDependsOn(strings.Join(many, ",")); len(got) != maxComposeDeps {
		t.Fatalf("deps = %d", len(got))
	}
}

func TestParseDependsOnFlagsUnknownConditions(t *testing.T) {
	got := parseDependsOn("a:weird:true,b:weird,b:service_healthy,c:service_started,d,e:")
	var out []string
	for _, d := range got {
		out = append(out, fmt.Sprintf("%s/%s/%v", d.Service, d.Condition, d.Unknown))
	}
	want := "a/service_started/true b/service_healthy/false c/service_started/false d/service_started/false e/service_started/false"
	if strings.Join(out, " ") != want {
		t.Fatalf("got %v", out)
	}
}

func TestValidComposeProject(t *testing.T) {
	for _, ok := range []string{"a", "web", "my-app_2", "0abc", strings.Repeat("a", 64)} {
		if !ValidComposeProject(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "-a", "_a", "A", "a b", "a/b", "a\n", "a\x00", "a,b", "a=b", `a"b`, "a%2f", "..", strings.Repeat("a", 65), "é", "a.b"} {
		if ValidComposeProject(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

type composeDocker struct {
	mu   sync.Mutex
	reqs []string
	body string
}

func (d *composeDocker) client(t *testing.T) *httpClient {
	t.Helper()
	return newHTTPClient(startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.mu.Lock()
		d.reqs = append(d.reqs, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		d.mu.Unlock()
		fmt.Fprint(w, d.body)
	})))
}

func TestComposeProjectSendsATypedLabelFilter(t *testing.T) {
	d := &composeDocker{body: fmt.Sprintf(`[
	 {"Id":%q,"Names":["/synthetic-db"],"State":"running","Labels":{"com.docker.compose.project":"web","com.docker.compose.service":"db"}},
	 {"Id":%q,"Names":["/synthetic-api"],"State":"exited","Labels":{"com.docker.compose.project":"web","com.docker.compose.service":"api","com.docker.compose.depends_on":"db:service_healthy:true","secret":"x"}},
	 {"Id":%q,"Names":["/other"],"State":"running","Labels":{"com.docker.compose.project":"other"}},
	 {"Id":"short","Names":["/bad"],"State":"running","Labels":{"com.docker.compose.project":"web"}},
	 {"Id":%q,"Names":["/nolabels"],"State":"running"},
	 {"Id":%q,"Names":["/oneoff"],"State":"running","Labels":{"com.docker.compose.project":"web","com.docker.compose.service":"tool","com.docker.compose.oneoff":"True"}},
	 {"Id":%q,"Names":["/oneoff2"],"State":"running","Labels":{"com.docker.compose.project":"web","com.docker.compose.service":"tool","com.docker.compose.oneoff":" true"}},
	 {"Id":%q,"Names":["/explicit-false"],"State":"running","Labels":{"com.docker.compose.project":"web","com.docker.compose.service":"w2","com.docker.compose.oneoff":"False"}}
	]`, cid('a'), cid('b'), cid('c'), cid('d'), cid('e'), cid('f'), cid('9'))}
	got, err := d.client(t).ComposeProject(context.Background(), "web")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[2].Service != "w2" || got[0].Service != "db" || got[1].Service != "api" || got[1].State != "exited" ||
		len(got[1].DependsOn) != 1 || got[1].DependsOn[0].Condition != ConditionHealthy {
		t.Fatalf("members = %+v", got)
	}
	if len(d.reqs) != 1 {
		t.Fatalf("reqs = %v", d.reqs)
	}
	u, _ := url.Parse("http://x" + strings.SplitN(d.reqs[0], " ", 2)[1])
	var f map[string][]string
	if err := json.Unmarshal([]byte(u.Query().Get("filters")), &f); err != nil {
		t.Fatalf("filters: %v", err)
	}
	if len(f) != 1 || len(f["label"]) != 2 || f["label"][0] != "com.docker.compose.project=web" || f["label"][1] != "com.docker.compose.oneoff=False" || u.Query().Get("all") != "1" {
		t.Fatalf("query = %s", u.RawQuery)
	}
}

func TestComposeProjectReportsUnknownConditionsThroughTheRealClient(t *testing.T) {
	d := &composeDocker{body: fmt.Sprintf(`[{"Id":%q,"Names":["/x"],"State":"running","Labels":{"com.docker.compose.project":"web","com.docker.compose.service":"api","com.docker.compose.depends_on":"db:weird:true,cache:service_healthy:true"}}]`, cid('a'))}
	got, err := d.client(t).ComposeProject(context.Background(), "web")
	if err != nil || len(got) != 1 || len(got[0].DependsOn) != 2 {
		t.Fatalf("%v %+v", err, got)
	}
	db, cache := got[0].DependsOn[0], got[0].DependsOn[1]
	if db.Service != "db" || db.Condition != ConditionStarted || !db.Unknown || cache.Unknown || cache.Condition != ConditionHealthy {
		t.Fatalf("deps = %+v", got[0].DependsOn)
	}
}

func TestComposeProjectHostileNamesNeverReachDocker(t *testing.T) {
	d := &composeDocker{body: "[]"}
	c := d.client(t)
	for _, bad := range []string{"", "a\"]}", "web,evil=1", "A", "web\n", "a b", "../x", `web","x":["y`, strings.Repeat("a", 65)} {
		if _, err := c.ComposeProject(context.Background(), bad); !errors.Is(err, ErrBadName) {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
	if len(d.reqs) != 0 {
		t.Fatalf("requests reached the socket: %v", d.reqs)
	}
}

func TestComposeProjectTooManyContainersFails(t *testing.T) {
	var items []string
	for i := 0; i < maxComposeMembers+1; i++ {
		items = append(items, fmt.Sprintf(`{"Id":"%064x","Names":["/c%d"],"State":"running","Labels":{"com.docker.compose.project":"web"}}`, i+1, i))
	}
	d := &composeDocker{body: "[" + strings.Join(items, ",") + "]"}
	if _, err := d.client(t).ComposeProject(context.Background(), "web"); !errors.Is(err, ErrProjectTooLarge) || errors.Is(err, ErrDockerUnavailable) {
		t.Fatalf("err = %v", err)
	}
	// Exactly the cap is fine.
	d = &composeDocker{body: "[" + strings.Join(items[:maxComposeMembers], ",") + "]"}
	if got, err := d.client(t).ComposeProject(context.Background(), "web"); err != nil || len(got) != maxComposeMembers {
		t.Fatalf("at the cap: %d, %v", len(got), err)
	}
}
