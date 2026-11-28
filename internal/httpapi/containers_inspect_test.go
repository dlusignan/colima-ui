package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

func ciDetail() dockerc.ContainerDetail {
	mem, cpu := int64(268435456), 1.5
	return dockerc.ContainerDetail{
		ID: caID12, FullID: caID64, Name: "synthetic-web", Image: "synthetic/web:1.2",
		Created: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), Platform: "linux",
		Status: "running", ExitCode: 0, RestartCount: 4, OOMKilled: true, StartedAt: time.Date(2026, 1, 2, 3, 4, 6, 0, time.UTC), Health: "healthy",
		RestartName: "on-failure", RestartRetry: 3,
		Ports:       []dockerc.Port{{ContainerPort: 80, Protocol: "tcp"}, {ContainerPort: 443, Protocol: "tcp", HostIP: "0.0.0.0", HostPort: 8443}},
		Mounts:      []dockerc.ContainerMount{{Type: "volume", Source: "synthetic-vol", Destination: "/data", ReadWrite: true}},
		Networks:    []dockerc.ContainerNetwork{{Name: "bridge", IPAddress: "172.17.0.2"}, {Name: "none"}},
		MemoryLimit: &mem, CPULimit: &cpu,
	}
}

func keys(m map[string]any) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestContainerInspectAnswer(t *testing.T) {
	e := newCAEnv()
	e.fake.ContainerDetail = ciDetail()
	rec := e.do(t, "GET", caBase+caID64, "")
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	m := decodeMap(t, rec)
	// Exactly the allowlisted keys, nothing else.
	want := []string{"createdAt", "cpuLimit", "fullId", "id", "image", "memoryLimitBytes", "mounts", "name", "networks", "platform", "ports", "restartPolicy", "state"}
	sort.Strings(want)
	if got := keys(m); !reflect.DeepEqual(got, want) {
		t.Fatalf("keys = %v", got)
	}
	if got := keys(m["state"].(map[string]any)); !reflect.DeepEqual(got, []string{"exitCode", "finishedAt", "health", "oomKilled", "restartCount", "startedAt", "status"}) {
		t.Fatalf("state keys = %v", got)
	}
	var d containerDetailJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	if d.ID != caID12 || d.FullID != caID64 || d.Name != "synthetic-web" || *d.CreatedAt != "2026-01-02T03:04:05Z" ||
		d.State.Status != "running" || d.State.RestartCount != 4 || !d.State.OOMKilled || *d.State.Health != "healthy" || *d.State.StartedAt != "2026-01-02T03:04:06Z" || d.State.FinishedAt != nil ||
		d.RestartPolicy.Name != "on-failure" || d.RestartPolicy.MaxRetries != 3 ||
		len(d.Ports) != 2 || d.Ports[0].HostPort != nil || *d.Ports[1].HostPort != 8443 ||
		len(d.Mounts) != 1 || d.Mounts[0].Source != "synthetic-vol" || !d.Mounts[0].ReadWrite ||
		len(d.Networks) != 2 || *d.Networks[0].IPAddress != "172.17.0.2" || d.Networks[1].IPAddress != nil ||
		*d.MemoryLimit != 268435456 || *d.CPULimit != 1.5 {
		t.Fatalf("answer = %s", rec.Body.String())
	}
	c := e.fake.CallsTo("InspectContainer")
	if len(c) != 1 || c[0].Args[0] != caID64 {
		t.Fatalf("calls = %+v", e.fake.Calls())
	}
	// A read: no audit row.
	if n := len(e.audit.Rows()); n != 0 {
		t.Fatalf("%d audit rows", n)
	}
}

func TestContainerInspectEmptyAnswerHasEmptyListsAndNulls(t *testing.T) {
	e := newCAEnv()
	rec := e.do(t, "GET", caBase+caID64, "")
	if rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	b := rec.Body.String()
	for _, w := range []string{`"ports":[]`, `"mounts":[]`, `"networks":[]`, `"createdAt":null`, `"memoryLimitBytes":null`, `"cpuLimit":null`, `"health":null`, `"startedAt":null`} {
		if !strings.Contains(b, w) {
			t.Errorf("missing %s in %s", w, b)
		}
	}
}

func TestContainerInspectIsNotBlockedByBusyAndLeavesNoRow(t *testing.T) {
	e := newCAEnv()
	*e.busy = fakeBusy{id: "j_1"}
	if rec := e.do(t, "GET", caBase+caID64, ""); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if len(e.audit.Rows()) != 0 {
		t.Fatal("audit row for a read")
	}
}

func TestContainerInspectErrors(t *testing.T) {
	secret := "/home/user/.colima/synthetic"
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"unknown", dockerc.ErrObjectNotFound, 404, "not_found"},
		{"docker down", dockerc.ErrDockerUnavailable, 502, "docker_unavailable"},
		{"daemon", fmt.Errorf("%w %s", dockerc.ErrDaemon, secret), 502, "docker_unavailable"},
		{"timeout", fmt.Errorf("x: %w", context.DeadlineExceeded), 502, "docker_unavailable"},
		{"vm stopped under us", dockerc.ErrVMNotRunning, 409, "invalid_state"},
		{"not docker", dockerc.ErrRuntimeNotDocker, 409, "invalid_state"},
	} {
		e := newCAEnv()
		e.fake.FailWith("InspectContainer", tc.err)
		rec := e.do(t, "GET", caBase+caID64, "")
		wantErr(t, rec, tc.status, tc.code)
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("%s: daemon text leaked", tc.name)
		}
		if len(e.audit.Rows()) != 0 {
			t.Errorf("%s: audit row", tc.name)
		}
	}
}

func TestContainerInspectGate(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(*volEnv)
		status int
		code   string
	}{
		{"unknown profile", func(e *volEnv) { e.gate.err = ErrProfileNotFound }, 404, "profile_not_found"},
		{"stopped", func(e *volEnv) { e.gate.status = "Stopped" }, 409, "invalid_state"},
	} {
		e := newCAEnv()
		tc.setup(e)
		wantErr(t, e.do(t, "GET", caBase+caID64, ""), tc.status, tc.code)
		noDockerCall(t, e)
	}
	e := newCAEnv()
	e.provider.Err = dockerc.ErrDockerUnavailable
	wantErr(t, e.do(t, "GET", caBase+caID64, ""), 502, "docker_unavailable")
}

func TestContainerInspectHostileIDs(t *testing.T) {
	ids := []string{
		"web", "synthetic-web", "0123456789a", caID12, caID64[:63], caID64 + "0", strings.ToUpper(caID64),
		caID64[:63] + "g", "%2e%2e", "0123456789a%2fb", caID64[:62] + "%2f", caID64[:60] + "%3fx",
		caID64[:63] + "%23", caID64[:63] + "%00", caID64[:63] + "%0a", caID64[:61] + "%e2%80%8b",
		caID64[:61] + "%e2%80%ae", caID64[:63] + "+", "%ff", "%", caID64[:63] + "%5c", "sha256:" + caID64,
		"json", "logs", "start",
	}
	for _, id := range ids {
		if _, err := url.ParseRequestURI(caBase + id); err != nil {
			continue
		}
		e := newCAEnv()
		rec := e.do(t, "GET", caBase+id, "")
		if rec.Code != 422 {
			t.Errorf("%q: %d %s", id, rec.Code, rec.Body.String())
		}
		noDockerCall(t, e)
		if dec, err := url.PathUnescape(id); err == nil && len(dec) > 3 && strings.Contains(rec.Body.String(), dec) {
			t.Errorf("%q echoed: %s", id, rec.Body.String())
		}
	}
}

func TestContainerInspectIsGetOnlyAndNeedsToken(t *testing.T) {
	e := newCAEnv()
	for _, m := range []string{"PUT", "DELETE", "PATCH"} {
		wantErr(t, e.do(t, m, caBase+caID64, ""), 405, "method_not_allowed")
	}
	noDockerCall(t, e)
}

func TestContainerInspectBodyRules(t *testing.T) {
	// Like every route without a body: empty or {} is fine, anything else is 400.
	for _, body := range []string{"junk", `{"a":1}`, `[]`, `null`} {
		e := newCAEnv()
		wantErr(t, e.do(t, "GET", caBase+caID64, body), 400, "bad_request")
		noDockerCall(t, e)
	}
	e := newCAEnv()
	if rec := e.do(t, "GET", caBase+caID64, "{}"); rec.Code != 200 {
		t.Fatalf("{}: %d", rec.Code)
	}
}
