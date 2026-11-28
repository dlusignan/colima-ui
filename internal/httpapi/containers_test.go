package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

type fakeDockerClient struct {
	mu       sync.Mutex
	list     []dockerc.Container
	images   []dockerc.Image
	imageErr error
	volumes  []dockerc.Volume
	volErr   error
	networks []dockerc.Network
	netErr   error
	listErr  error
	statsErr error
	gone     map[string]bool
	calls    map[string]int
	info     dockerc.Engine
	infoErr  error
	infoFn   func(context.Context) (dockerc.Engine, error)
	disk     dockerc.DiskUsage
	diskErr  error
	diskFn   func(context.Context) (dockerc.DiskUsage, error)
	logs     dockerc.LogResult
	logsErr  error
	logsArgs []logsCall
}

type logsCall struct {
	id   string
	tail int
}

func (f *fakeDockerClient) Containers(context.Context) ([]dockerc.Container, error) {
	return f.list, f.listErr
}

func (f *fakeDockerClient) Stats(_ context.Context, id string) (dockerc.Reading, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.calls == nil {
		f.calls = map[string]int{}
	}
	f.calls[id]++
	if f.statsErr != nil {
		return dockerc.Reading{}, f.statsErr
	}
	if f.gone[id] {
		return dockerc.Reading{}, dockerc.ErrContainerNotFound
	}
	n := uint64(f.calls[id])
	return dockerc.Reading{
		At:            time.Unix(int64(n), 0),
		CPUTotalNanos: n * 100,
		SystemNanos:   n * 1000,
		OnlineCPUs:    2,
		MemoryBytes:   4096,
	}, nil
}

func (f *fakeDockerClient) DiskUsage(ctx context.Context) (dockerc.DiskUsage, error) {
	if f.diskFn != nil {
		return f.diskFn(ctx)
	}
	return f.disk, f.diskErr
}

func (f *fakeDockerClient) Info(ctx context.Context) (dockerc.Engine, error) {
	if f.infoFn != nil {
		return f.infoFn(ctx)
	}
	return f.info, f.infoErr
}

func (f *fakeDockerClient) Images(context.Context) ([]dockerc.Image, error) {
	return f.images, f.imageErr
}

func (f *fakeDockerClient) Volumes(context.Context) ([]dockerc.Volume, error) {
	return f.volumes, f.volErr
}

func (f *fakeDockerClient) Networks(context.Context) ([]dockerc.Network, error) {
	return f.networks, f.netErr
}

func (f *fakeDockerClient) Logs(_ context.Context, id string, tail int) (dockerc.LogResult, error) {
	f.mu.Lock()
	f.logsArgs = append(f.logsArgs, logsCall{id, tail})
	f.mu.Unlock()
	return f.logs, f.logsErr
}

func (f *fakeDockerClient) CreateVolume(context.Context, string, map[string]string) (dockerc.Volume, error) {
	return dockerc.Volume{}, nil
}

func (f *fakeDockerClient) InspectVolume(context.Context, string) (dockerc.VolumeDetail, error) {
	return dockerc.VolumeDetail{}, nil
}

func (f *fakeDockerClient) RemoveVolume(context.Context, string) error { return nil }

func (f *fakeDockerClient) PruneVolumes(context.Context) (dockerc.PruneResult, error) {
	return dockerc.PruneResult{}, nil
}

func (f *fakeDockerClient) CreateNetwork(context.Context, string, bool, string) (dockerc.Network, error) {
	return dockerc.Network{}, nil
}

func (f *fakeDockerClient) InspectNetwork(context.Context, string) (dockerc.NetworkDetail, error) {
	return dockerc.NetworkDetail{}, nil
}

func (f *fakeDockerClient) RemoveNetwork(context.Context, string) error { return nil }

func (f *fakeDockerClient) PruneNetworks(context.Context) (dockerc.NetworkPruneResult, error) {
	return dockerc.NetworkPruneResult{}, nil
}

type fakeProvider struct {
	client dockerc.Client
	err    error
}

func (p *fakeProvider) For(context.Context, string) (dockerc.Client, error) { return p.client, p.err }

func containersServer(g ProfileGate, p dockerc.Provider) http.Handler {
	return NewHandler(testPort, testToken, NewAPI(WithContainers(g, p)), nil)
}

func zeroWait(t *testing.T) {
	t.Helper()
	old := cpuSampleWait
	cpuSampleWait = 0
	t.Cleanup(func() { cpuSampleWait = old })
}

type containersBody struct {
	Containers []containerJSON `json:"containers"`
}

func TestContainersRunning(t *testing.T) {
	zeroWait(t)
	fc := &fakeDockerClient{list: []dockerc.Container{
		{ID: "bbb", Name: "web", Image: "nginx:1.27", State: "running"},
		{ID: "ccc", Name: "old", Image: "busybox", State: "exited"},
		{ID: "aaa", Name: "db", Image: "postgres:16", State: "running"},
	}}
	g := &fakeGate{status: "Running"}
	rec := call(t, containersServer(g, &fakeProvider{client: fc}), "GET", "/api/profiles/synthetic-a/containers", "")
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var body containersBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	got := body.Containers
	if len(got) != 3 || got[0].Name != "db" || got[1].Name != "old" || got[2].Name != "web" {
		t.Fatalf("order/len: %+v", got)
	}
	// Two rounds: second reading minus first is 100 of 1000 over 2 cpus = 20%.
	if got[0].CPUPercent < 19.99 || got[0].CPUPercent > 20.01 || got[0].MemoryBytes != 4096 {
		t.Fatalf("db usage: %+v", got[0])
	}
	if got[0].ID != "aaa" || got[0].Image != "postgres:16" || got[0].State != "running" {
		t.Fatalf("db fields: %+v", got[0])
	}
	if got[1].CPUPercent != 0 || got[1].MemoryBytes != 0 || got[1].State != "exited" {
		t.Fatalf("exited container should be zero: %+v", got[1])
	}
	if fc.calls["aaa"] != 2 || fc.calls["ccc"] != 0 {
		t.Fatalf("stats calls: %v", fc.calls)
	}
	if len(g.names) != 1 || g.names[0] != "synthetic-a" {
		t.Fatalf("gate names %v", g.names)
	}
}

func TestContainersEmpty(t *testing.T) {
	zeroWait(t)
	rec := call(t, containersServer(&fakeGate{status: "running"}, &fakeProvider{client: &fakeDockerClient{}}),
		"GET", "/api/profiles/default/containers", "")
	if rec.Code != 200 || rec.Body.String() != "{\"containers\":[]}\n" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
}

func TestContainersNoRunningSkipsWait(t *testing.T) {
	old := cpuSampleWait
	cpuSampleWait = time.Hour
	t.Cleanup(func() { cpuSampleWait = old })
	fc := &fakeDockerClient{list: []dockerc.Container{{ID: "a", Name: "x", State: "exited"}}}
	rec := call(t, containersServer(&fakeGate{status: "running"}, &fakeProvider{client: fc}),
		"GET", "/api/profiles/default/containers", "")
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestContainersVanishedKeepsZeros(t *testing.T) {
	zeroWait(t)
	fc := &fakeDockerClient{
		list: []dockerc.Container{{ID: "a", Name: "x", State: "running"}},
		gone: map[string]bool{"a": true},
	}
	rec := call(t, containersServer(&fakeGate{status: "running"}, &fakeProvider{client: fc}),
		"GET", "/api/profiles/default/containers", "")
	var body containersBody
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if rec.Code != 200 || len(body.Containers) != 1 || body.Containers[0].MemoryBytes != 0 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestContainersStoppedGate(t *testing.T) {
	p := &fakeProvider{err: errors.New("must not be called")}
	rec := call(t, containersServer(&fakeGate{status: "stopped"}, p), "GET", "/api/profiles/default/containers", "")
	w := wantErr(t, rec, 409, "invalid_state")
	if w.Error.Details["status"] != "stopped" {
		t.Fatalf("details %v", w.Error.Details)
	}
}

func TestContainersProviderErrors(t *testing.T) {
	zeroWait(t)
	cases := []struct {
		name   string
		p      dockerc.Provider
		status int
		code   string
	}{
		{"vm stopped", &fakeProvider{err: dockerc.ErrVMNotRunning}, 409, "invalid_state"},
		{"docker unavailable", &fakeProvider{err: dockerc.ErrDockerUnavailable}, 502, "docker_unavailable"},
		{"list unavailable", &fakeProvider{client: &fakeDockerClient{listErr: dockerc.ErrDockerUnavailable}}, 502, "docker_unavailable"},
		{"stats unavailable", &fakeProvider{client: &fakeDockerClient{
			list:     []dockerc.Container{{ID: "a", Name: "x", State: "running"}},
			statsErr: dockerc.ErrDockerUnavailable}}, 502, "docker_unavailable"},
		{"other provider error", &fakeProvider{err: errors.New("/home/user/secret path")}, 500, "internal_error"},
		{"other list error", &fakeProvider{client: &fakeDockerClient{listErr: errors.New("/home/user/x")}}, 500, "internal_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := call(t, containersServer(&fakeGate{status: "running"}, tc.p), "GET", "/api/profiles/default/containers", "")
			wantErr(t, rec, tc.status, tc.code)
			if got := rec.Body.String(); len(got) > 0 && (strings.Contains(got, "/home/user") || strings.Contains(got, "secret")) {
				t.Fatalf("cause leaked: %s", got)
			}
		})
	}
}

func TestContainersNonDockerRuntime(t *testing.T) {
	rec := call(t, containersServer(&fakeGate{status: "running"}, &fakeProvider{err: dockerc.ErrRuntimeNotDocker}),
		"GET", "/api/profiles/default/containers", "")
	if rec.Code != 200 || rec.Body.String() != "{\"containers\":[]}\n" {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
}

func TestContainersGateErrors(t *testing.T) {
	p := &fakeProvider{err: errors.New("must not be called")}
	wantErr(t, call(t, containersServer(&fakeGate{err: ErrProfileNotFound}, p), "GET", "/api/profiles/nope/containers", ""), 404, "profile_not_found")
	wantErr(t, call(t, containersServer(&fakeGate{err: ErrInvalidProfileName}, p), "GET", "/api/profiles/bad/containers", ""), 404, "profile_not_found")
	wantErr(t, call(t, containersServer(&fakeGate{err: errors.New("boom")}, p), "GET", "/api/profiles/default/containers", ""), 502, "colima_failed")
}

func TestContainersNeedsToken(t *testing.T) {
	g := &fakeGate{status: "running"}
	req := httptest.NewRequest("GET", "/api/profiles/default/containers", nil)
	req.Host = goodHost
	rec := httptest.NewRecorder()
	containersServer(g, &fakeProvider{client: &fakeDockerClient{}}).ServeHTTP(rec, req)
	wantErr(t, rec, 401, "unauthorized")
	if len(g.names) != 0 {
		t.Fatal("gate reached without token")
	}
}

func TestContainersWaitHonoursCancel(t *testing.T) {
	old := cpuSampleWait
	cpuSampleWait = time.Hour
	t.Cleanup(func() { cpuSampleWait = old })
	fc := &fakeDockerClient{list: []dockerc.Container{{ID: "a", Name: "x", State: "running"}}}
	h := containersServer(&fakeGate{status: "running"}, &fakeProvider{client: fc})

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", "/api/profiles/default/containers", nil).WithContext(ctx)
	req.Host = goodHost
	req.Header.Set("Authorization", "Bearer "+testToken)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { h.ServeHTTP(rec, req); close(done) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not return after cancel")
	}
	if rec.Code != 500 {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestContainersNewFields(t *testing.T) {
	zeroWait(t)
	created := time.Date(2023, 11, 14, 22, 13, 20, 0, time.UTC)
	fc := &fakeDockerClient{list: []dockerc.Container{
		{ID: "aaa", Name: "a", State: "running", Status: "Up 2 hours", Created: created, Ports: []dockerc.Port{
			{ContainerPort: 443, Protocol: "tcp", HostIP: "::", HostPort: 8443},
			{ContainerPort: 80, Protocol: "udp"},
			{ContainerPort: 443, Protocol: "tcp", HostIP: "0.0.0.0", HostPort: 8443},
			{ContainerPort: 80, Protocol: "tcp", HostIP: "0.0.0.0", HostPort: 8080},
			{ContainerPort: 80, Protocol: "tcp"},
		}},
		{ID: "bbb", Name: "b", State: "exited", Status: "Exited (0) 3 days ago", Created: created},
	}}
	rec := call(t, containersServer(&fakeGate{status: "running"}, &fakeProvider{client: fc}),
		"GET", "/api/profiles/default/containers", "")
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	var body containersBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	a := body.Containers[0]
	if a.Status != "Up 2 hours" || a.CreatedAt != "2023-11-14T22:13:20Z" {
		t.Fatalf("fields: %+v", a)
	}
	var keys []string
	for _, p := range a.Ports {
		ip, hp := "null", "null"
		if p.HostIP != nil {
			ip = *p.HostIP
		}
		if p.HostPort != nil {
			hp = strconv.Itoa(*p.HostPort)
		}
		keys = append(keys, fmt.Sprintf("%d/%s/%s/%s", p.ContainerPort, p.Protocol, ip, hp))
	}
	want := []string{"80/tcp/null/null", "80/tcp/0.0.0.0/8080", "80/udp/null/null", "443/tcp/0.0.0.0/8443", "443/tcp/::/8443"}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("ports %v", keys)
	}
	if !strings.Contains(rec.Body.String(), `"hostIp":null,"hostPort":null`) ||
		!strings.Contains(rec.Body.String(), `"status":"Exited (0) 3 days ago","createdAt":"2023-11-14T22:13:20Z","ports":[]`) {
		t.Fatalf("raw body %s", rec.Body.String())
	}
}

func (f *fakeDockerClient) TagImage(context.Context, string, string, string) error { return nil }
func (f *fakeDockerClient) InspectImage(context.Context, string) (dockerc.ImageDetail, error) {
	return dockerc.ImageDetail{}, nil
}
func (f *fakeDockerClient) RemoveImage(context.Context, string) (dockerc.ImageRemoval, error) {
	return dockerc.ImageRemoval{}, nil
}
func (f *fakeDockerClient) PruneImages(context.Context, bool) (dockerc.ImagePruneResult, error) {
	return dockerc.ImagePruneResult{}, nil
}

func (f *fakeDockerClient) PullImage(context.Context, string, func(string)) error { return nil }

func (f *fakeDockerClient) StartContainer(context.Context, string) (bool, error) { return false, nil }
func (f *fakeDockerClient) StopContainer(context.Context, string) (bool, error)  { return false, nil }
func (f *fakeDockerClient) RestartContainer(context.Context, string) (bool, error) {
	return false, nil
}
func (f *fakeDockerClient) PauseContainer(context.Context, string) (bool, error)   { return false, nil }
func (f *fakeDockerClient) UnpauseContainer(context.Context, string) (bool, error) { return false, nil }
func (f *fakeDockerClient) InspectContainer(context.Context, string) (dockerc.ContainerDetail, error) {
	return dockerc.ContainerDetail{}, nil
}

func TestContainersCarryTheFullID(t *testing.T) {
	full := strings.Repeat("ab", 32)
	fc := &fakeDockerClient{list: []dockerc.Container{
		{ID: full[:12], FullID: full, Name: "x", State: "exited"},
		{ID: "short", Name: "y", State: "exited"},
	}}
	rec := call(t, containersServer(&fakeGate{status: "running"}, &fakeProvider{client: fc}),
		"GET", "/api/profiles/default/containers", "")
	m := decodeMap(t, rec)["containers"].([]any)
	var gotFull, gotEmpty bool
	for _, c := range m {
		c := c.(map[string]any)
		if c["id"] == full[:12] && c["fullId"] == full {
			gotFull = true
		}
		if c["id"] == "short" && c["fullId"] == "" {
			gotEmpty = true
		}
	}
	if !gotFull || !gotEmpty {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func (f *fakeDockerClient) RemoveContainer(context.Context, string) error { return nil }
func (f *fakeDockerClient) PruneContainers(context.Context) (dockerc.ContainerPruneResult, error) {
	return dockerc.ContainerPruneResult{}, nil
}

// TestContainersComposeKeys pins the exact key set of one list entry, so a new
// field (such as a raw label map) cannot slip into the response unnoticed.
func TestContainersComposeKeys(t *testing.T) {
	zeroWait(t)
	fc := &fakeDockerClient{list: []dockerc.Container{
		{ID: "aaa", Name: "web", State: "running", ComposeProject: "shop", ComposeService: "web"},
		{ID: "bbb", Name: "solo", State: "exited"},
	}}
	rec := call(t, containersServer(&fakeGate{status: "Running"}, &fakeProvider{client: fc}), "GET", "/api/profiles/synthetic-a/containers", "")
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Containers []map[string]json.RawMessage `json:"containers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	wantKeys := []string{"composeProject", "composeService", "cpuPercent", "createdAt", "exitCode", "fullId", "id", "image", "memoryBytes", "name", "oomKilled", "ports", "restartCount", "state", "status"}
	for _, c := range body.Containers {
		var keys []string
		for k := range c {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if !reflect.DeepEqual(keys, wantKeys) {
			t.Fatalf("keys = %v", keys)
		}
	}
	// solo sorts first; it has empty strings, never null.
	if string(body.Containers[0]["composeProject"]) != `""` || string(body.Containers[0]["composeService"]) != `""` ||
		string(body.Containers[1]["composeProject"]) != `"shop"` || string(body.Containers[1]["composeService"]) != `"web"` {
		t.Fatalf("compose values: %v", body.Containers)
	}
}
