package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
	"github.com/dlusignan/colima-ui/internal/dockerc/dockerctest"
)

func hid(i int) string { return fmt.Sprintf("%064x", i+1) }

func hcontainer(i int, state string) dockerc.Container {
	return dockerc.Container{ID: hid(i)[:12], FullID: hid(i), Name: fmt.Sprintf("c%03d", i), State: state}
}

func newHealthEnv(t *testing.T, list []dockerc.Container) (*dockerctest.Fake, func() containersBody) {
	t.Helper()
	zeroWait(t)
	f := &dockerctest.Fake{ContainerList: list, ContainerDetails: map[string]dockerc.ContainerDetail{}}
	h := containersServer(&fakeGate{status: "running"}, &dockerctest.Provider{Client: f})
	return f, func() containersBody {
		rec := call(t, h, "GET", "/api/profiles/synthetic-a/containers", "")
		if rec.Code != 200 {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		var b containersBody
		if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
			t.Fatal(err)
		}
		return b
	}
}

func byName(b containersBody) map[string]containerJSON {
	m := map[string]containerJSON{}
	for _, c := range b.Containers {
		m[c.Name] = c
	}
	return m
}

func TestContainerHealthStates(t *testing.T) {
	f, get := newHealthEnv(t, []dockerc.Container{
		hcontainer(0, "running"), hcontainer(1, "exited"), hcontainer(2, "paused"), hcontainer(3, "dead"), hcontainer(4, "created"),
	})
	f.ContainerDetails[hid(0)] = dockerc.ContainerDetail{RestartCount: 7}
	f.ContainerDetails[hid(1)] = dockerc.ContainerDetail{ExitCode: 137, OOMKilled: true}
	m := byName(get())
	for _, n := range []string{"c000", "c001", "c002", "c003"} {
		c := m[n]
		if c.RestartCount == nil || c.OOMKilled == nil || c.ExitCode == nil {
			t.Fatalf("%s not filled: %+v", n, c)
		}
	}
	if *m["c000"].RestartCount != 7 || *m["c001"].ExitCode != 137 || !*m["c001"].OOMKilled || *m["c002"].OOMKilled {
		t.Fatalf("values: %+v", m)
	}
	if c := m["c004"]; c.RestartCount != nil || c.OOMKilled != nil || c.ExitCode != nil {
		t.Fatalf("created not null: %+v", c)
	}
	if n := len(f.CallsTo("InspectContainer")); n != 4 {
		t.Fatalf("inspects = %d", n)
	}
}

func TestContainerHealthWireNull(t *testing.T) {
	zeroWait(t)
	rec := call(t, containersServer(&fakeGate{status: "running"}, &dockerctest.Provider{Client: &dockerctest.Fake{ContainerList: []dockerc.Container{hcontainer(0, "created")}}}), "GET", "/api/profiles/synthetic-a/containers", "")
	for _, k := range []string{`"restartCount":null`, `"oomKilled":null`, `"exitCode":null`} {
		if !strings.Contains(rec.Body.String(), k) {
			t.Fatalf("missing %s in %s", k, rec.Body.String())
		}
	}
}

func TestContainerHealthCapAndConcurrency(t *testing.T) {
	var list []dockerc.Container
	for i := 0; i < 130; i++ {
		list = append(list, hcontainer(i, "running"))
	}
	f, get := newHealthEnv(t, list)
	var cur, peak atomic.Int32
	f.ContainerHook = func(ctx context.Context, method, id string) error {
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
	b := get()
	if len(b.Containers) != 130 {
		t.Fatalf("len %d", len(b.Containers))
	}
	for _, c := range b.Containers {
		idx := 0
		fmt.Sscanf(c.Name, "c%d", &idx)
		if (idx < 100) != (c.RestartCount != nil) {
			t.Fatalf("%s enriched=%v", c.Name, c.RestartCount != nil)
		}
	}
	if n := len(f.CallsTo("InspectContainer")); n != 100 {
		t.Fatalf("inspects = %d", n)
	}
	if p := peak.Load(); p > 8 || p < 2 {
		t.Fatalf("peak concurrency %d", p)
	}
}

func TestContainerHealthOneFailureLeavesOthers(t *testing.T) {
	f, get := newHealthEnv(t, []dockerc.Container{hcontainer(0, "running"), hcontainer(1, "running")})
	f.ContainerHook = func(_ context.Context, method, id string) error {
		if method == "InspectContainer" && id == hid(0) {
			return errors.New("secret /home/x")
		}
		return nil
	}
	rec := call(t, containersServer(&fakeGate{status: "running"}, &dockerctest.Provider{Client: f}), "GET", "/api/profiles/synthetic-a/containers", "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	m := byName(get())
	if m["c000"].RestartCount != nil || m["c001"].RestartCount == nil {
		t.Fatalf("%+v", m)
	}
}

func TestContainerHealthTimeoutBudget(t *testing.T) {
	old := healthBudget
	healthBudget = 50 * time.Millisecond
	t.Cleanup(func() { healthBudget = old })
	f, get := newHealthEnv(t, []dockerc.Container{hcontainer(0, "running"), hcontainer(1, "running")})
	f.ContainerHook = func(ctx context.Context, method, id string) error {
		if method == "InspectContainer" && id == hid(0) {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	m := byName(get())
	if m["c000"].RestartCount != nil || m["c001"].RestartCount == nil {
		t.Fatalf("%+v", m)
	}
}

func TestContainerHealthCacheAndStateChange(t *testing.T) {
	now := time.Unix(1000, 0)
	oldNow := healthNow
	healthNow = func() time.Time { return now }
	t.Cleanup(func() { healthNow = oldNow })
	list := []dockerc.Container{hcontainer(0, "running"), hcontainer(1, "running")}
	f, get := newHealthEnv(t, list)
	get()
	if n := len(f.CallsTo("InspectContainer")); n != 2 {
		t.Fatalf("first: %d", n)
	}
	now = now.Add(9 * time.Second)
	b := get()
	if n := len(f.CallsTo("InspectContainer")); n != 2 || b.Containers[0].RestartCount == nil {
		t.Fatalf("cached: %d", n)
	}
	// A state change re-reads exactly that container.
	f.ContainerList = []dockerc.Container{hcontainer(0, "running"), hcontainer(1, "exited")}
	get()
	calls := f.CallsTo("InspectContainer")
	if len(calls) != 3 || calls[2].Args[0] != hid(1) {
		t.Fatalf("state change calls: %+v", calls)
	}
	// Past the TTL everything is read again.
	now = now.Add(11 * time.Second)
	get()
	if n := len(f.CallsTo("InspectContainer")); n != 5 {
		t.Fatalf("expired: %d", n)
	}
}

func TestContainerHealthCancelNoLeak(t *testing.T) {
	base := runtime.NumGoroutine()
	var list []dockerc.Container
	for i := 0; i < 30; i++ {
		list = append(list, hcontainer(i, "running"))
	}
	f := &dockerctest.Fake{ContainerList: list}
	started := make(chan struct{})
	var once sync.Once
	f.ContainerHook = func(ctx context.Context, method, id string) error {
		if method != "InspectContainer" {
			return nil
		}
		once.Do(func() { close(started) })
		<-ctx.Done()
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan []*containerHealth)
	go func() { done <- (&healthCache{}).enrich(ctx, "p", f, list) }()
	<-started
	cancel()
	select {
	case out := <-done:
		for _, h := range out {
			if h != nil {
				t.Fatal("expected all unknown")
			}
		}
	case <-time.After(3 * time.Second):
		t.Fatal("enrich did not return after cancel")
	}
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > base && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > base {
		t.Fatalf("goroutine leak: %d now, %d before", n, base)
	}
}
