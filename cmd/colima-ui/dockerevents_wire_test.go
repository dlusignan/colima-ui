package main

import (
	"context"
	"runtime"
	"testing"
	"time"
)

// The sampler's profile list starts the events watcher for a running Docker
// profile, and shutdown ends it without leaving a goroutine behind. The fake
// runner has no docker socket, so the stream stays unavailable (one warning)
// and the watcher keeps retrying until it is stopped.
func TestDockerEventsWatcherFollowsTheSamplerAndStopsOnShutdown(t *testing.T) {
	a := testApp(t, &fakeRunner{list: listJSON})
	if a.dockerEvents == nil {
		t.Fatal("watcher not wired")
	}
	base := runtime.NumGoroutine()
	a.sampler.Start(context.Background())
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() <= base+2 { // loop, source goroutines, and the watcher's two
		if time.Now().After(deadline) {
			t.Fatal("watcher goroutines never started")
		}
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > base {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines = %d, want at most %d", runtime.NumGoroutine(), base)
		}
		time.Sleep(time.Millisecond)
	}
}
