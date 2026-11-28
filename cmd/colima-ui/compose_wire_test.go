package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
	"github.com/dlusignan/colima-ui/internal/dockerc/dockerctest"
)

// A Compose project job goes through the real wiring: the route, the manager's
// task job, the hub observer, the action log rows (per container and per job)
// and the shutdown order. Docker is a fake.
func TestAppComposeStartEndToEnd(t *testing.T) {
	baseline := ownGoroutines()
	a, _ := testAppAt(t, &fakeRunner{list: listJSON})
	id := func(c byte) string { return strings.Repeat(string(c), 64) }
	fake := &dockerctest.Fake{ComposeMembers: map[string][]dockerc.ComposeMember{"web": {
		{FullID: id('a'), Name: "web-api-1", Service: "api", State: "exited", DependsOn: []dockerc.ComposeDependency{{Service: "db", Condition: dockerc.ConditionStarted}}},
		{FullID: id('b'), Name: "web-db-1", Service: "db", State: "exited"},
	}}}
	a.containers = &dockerctest.Provider{Client: fake}
	ts := serve(t, a)
	ch, _ := ts.openStream(t, "?profile=default")

	code, body := ts.do(t, "POST", "/api/profiles/default/compose/web/start", "")
	if code != 202 || !strings.Contains(body, `"action":"compose-start"`) || !strings.Contains(body, `"profile":"default"`) {
		t.Fatalf("start: %d %s", code, body)
	}
	var lines []string
	for {
		e := nextJobEvent(t, ch)
		if e.name == "job.output" {
			lines = append(lines, e.data["line"].(string))
			continue
		}
		if e.name != "job.finished" || e.data["state"] != "succeeded" {
			t.Fatalf("event: %#v", e)
		}
		break
	}
	if strings.Join(lines, "|") != "Starting db (1 of 2)|Starting api (2 of 2)|Project web started: 2 started, 0 already running." {
		t.Fatalf("lines = %q", lines)
	}
	eventually(t, "action rows", func() bool { return len(ts.actions(t, "default")) == 3 })
	var names []string
	for _, r := range ts.actions(t, "default") {
		names = append(names, r.Action+"/"+r.Outcome)
	}
	if got := strings.Join(names, " "); !strings.Contains(got, "docker.compose.start/success") || strings.Count(got, "docker.container.start/success") != 2 {
		t.Fatalf("rows = %s", got)
	}
	// A hostile project and a remove without its confirmation never reach Docker.
	if code, _ := ts.do(t, "POST", "/api/profiles/default/compose/WEB%22/start", ""); code != 404 {
		t.Fatalf("hostile: %d", code)
	}
	if code, _ := ts.do(t, "POST", "/api/profiles/default/compose/web/remove", `{}`); code != 422 {
		t.Fatalf("remove without confirm: %d", code)
	}
	if n := len(fake.CallsTo("RemoveContainer")); n != 0 {
		t.Fatalf("%d removes reached Docker", n)
	}
	a.closeStreams()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := ts.srv.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	assertNoLeak(t, baseline)
}
