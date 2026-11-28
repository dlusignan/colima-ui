package sampler

import (
	"context"
	"log/slog"
	"reflect"
	"sync"
	"testing"
)

// The OnSampling hook reports the running Docker profiles after each list, and
// not for a stopped profile, one on another runtime, or a failed list.
func TestOnSamplingFollowsRunningDockerProfiles(t *testing.T) {
	var mu sync.Mutex
	var calls [][]string
	lst := &fakeLister{}
	lst.set(running("synthetic-a"),
		Target{Name: "synthetic-b", Status: "Stopped", Runtime: "docker"},
		Target{Name: "synthetic-c", Status: "Running", Runtime: "containerd"})
	s := New(lst, nil, &fakeSink{}, &fakePub{}, Options{
		Clock: newFakeClock(), Logger: slog.New(&logCapture{}),
		OnSampling: func(n []string) { mu.Lock(); calls = append(calls, n); mu.Unlock() },
	})
	s.syncTargets(context.Background())
	lst.set(running("synthetic-a"), running("synthetic-b"))
	s.syncTargets(context.Background())
	lst.setErr(context.DeadlineExceeded)
	s.syncTargets(context.Background())
	lst.setErr(nil)
	lst.set()
	s.syncTargets(context.Background())

	want := [][]string{{"synthetic-a"}, {"synthetic-a", "synthetic-b"}, {}}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}
