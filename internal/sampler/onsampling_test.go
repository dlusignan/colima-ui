package sampler

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"sync"
	"testing"

	"github.com/dlusignan/colima-ui/internal/dockerc"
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

// Probe asks the provider every time and leaves the cache alone.
func TestClientCacheProbeBypassesTheCache(t *testing.T) {
	prov := newFakeProvider()
	prov.by["synthetic-a"] = &fakeDocker{}
	cache := NewClientCache(prov, newFakeClock())
	defer cache.Close()
	if _, err := cache.Get(context.Background(), "synthetic-a"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Probe(context.Background(), "synthetic-a"); err != nil {
		t.Fatal(err)
	}
	prov.mu.Lock()
	prov.err = dockerc.ErrVMNotRunning
	calls := prov.calls["synthetic-a"]
	prov.mu.Unlock()
	if calls != 2 {
		t.Fatalf("provider calls = %d, want 2 (Get and Probe)", calls)
	}
	if err := cache.Probe(context.Background(), "synthetic-a"); !errors.Is(err, dockerc.ErrVMNotRunning) {
		t.Fatalf("Probe = %v", err)
	}
	// The cached client is still served by Get.
	if _, err := cache.Get(context.Background(), "synthetic-a"); err != nil {
		t.Fatalf("Get after a failed Probe = %v", err)
	}
}
