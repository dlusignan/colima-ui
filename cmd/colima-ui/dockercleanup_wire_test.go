package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc/dockerctest"
)

// A clean-up goes through the real wiring: the route, the manager's task job,
// the observers and the history store. It leaves exactly one row, written by
// the job with the step counts, and shutdown awaits it.
func TestAppDockerCleanupEndToEnd(t *testing.T) {
	baseline := ownGoroutines()
	a, _ := testAppAt(t, &fakeRunner{list: listJSON})
	fake := &dockerctest.Fake{}
	a.containers = &dockerctest.Provider{Client: fake}
	ts := serve(t, a)
	ch, _ := ts.openStream(t, "?profile=default")

	if code, body := ts.do(t, "GET", "/api/profiles/default/docker/cleanup", ""); code != 200 || !strings.Contains(body, `"buildCache"`) {
		t.Fatalf("preview: %d %s", code, body)
	}
	if code, _ := ts.do(t, "POST", "/api/profiles/default/docker/cleanup", `{"confirm":"nope"}`); code != 422 {
		t.Fatalf("bad confirm: %d", code)
	}
	code, body := ts.do(t, "POST", "/api/profiles/default/docker/cleanup", `{"confirm":"clean-up-docker"}`)
	if code != 202 || !strings.Contains(body, `"action":"docker-cleanup"`) {
		t.Fatalf("cleanup: %d %s", code, body)
	}
	for {
		e := nextJobEvent(t, ch)
		if e.name == "job.finished" {
			if e.data["state"] != "succeeded" {
				t.Fatalf("event: %#v", e)
			}
			break
		}
	}
	eventually(t, "action row", func() bool { return len(ts.actions(t, "default")) == 1 })
	time.Sleep(50 * time.Millisecond)
	rows := ts.actions(t, "default")
	if len(rows) != 1 || rows[0].Action != "docker.cleanup" || rows[0].Outcome != "success" {
		t.Fatalf("rows = %#v", rows)
	}
	if got := len(fake.CallsTo("PruneVolumes")); got != 0 {
		t.Fatalf("volume prune called %d times", got)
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

// Shutdown cancels a running clean-up and waits for it, so its single row is in
// the history before the store closes.
func TestAppShutdownCancelsARunningDockerCleanup(t *testing.T) {
	baseline := ownGoroutines()
	a, dbPath := testAppAt(t, &fakeRunner{list: listJSON})
	started := make(chan struct{})
	fake := &dockerctest.Fake{PruneHook: func(ctx context.Context, method string) error {
		if method == "PruneContainers" {
			close(started)
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}}
	a.containers = &dockerctest.Provider{Client: fake}
	ts := serve(t, a)
	if code, body := ts.do(t, "POST", "/api/profiles/default/docker/cleanup", `{"confirm":"clean-up-docker"}`); code != 202 {
		t.Fatalf("cleanup: %d %s", code, body)
	}
	<-started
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
	rows := historyAt(t, dbPath, "default")
	if len(rows) != 1 || rows[0].Action != "docker.cleanup" || rows[0].Outcome != "cancelled" {
		t.Fatalf("rows = %+v", rows)
	}
}
