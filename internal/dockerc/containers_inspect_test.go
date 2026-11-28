package dockerc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// inspectReply is a synthetic Docker inspect answer that carries every kind of
// value the allowlist must keep out: environment, command, entrypoint, labels,
// state error text, paths.
func inspectReply(id string) string {
	return `{
  "Id": "` + id + `",
  "Created": "2026-01-02T03:04:05.123456789Z",
  "Path": "/bin/secret-entrypoint --token=SECRET-PATH-VALUE",
  "Args": ["--password=SECRET-ARG-VALUE"],
  "Name": "/synthetic-web",
  "Platform": "linux",
  "LogPath": "/var/lib/docker/containers/SECRET-LOGPATH/log.json",
  "HostsPath": "/var/lib/docker/containers/SECRET-HOSTS/hosts",
  "State": {"Status": "running", "ExitCode": 0, "Error": "SECRET-STATE-ERROR /home/user",
    "StartedAt": "2026-01-02T03:04:06Z", "FinishedAt": "0001-01-01T00:00:00Z",
    "Health": {"Status": "healthy", "Log": [{"Output": "SECRET-HEALTH-OUTPUT"}]}},
  "Config": {
    "Image": "synthetic/web:1.2",
    "Env": ["API_KEY=SECRET-ENV-VALUE", "PASSWORD=SECRET-ENV-PW"],
    "Cmd": ["run", "--secret=SECRET-CMD-VALUE"],
    "Entrypoint": ["/entry", "SECRET-ENTRYPOINT-VALUE"],
    "Labels": {"com.example.token": "SECRET-LABEL-VALUE"}
  },
  "HostConfig": {"RestartPolicy": {"Name": "on-failure", "MaximumRetryCount": 3}, "Memory": 268435456, "NanoCpus": 1500000000,
    "Binds": ["/home/user/SECRET-BIND:/data"]},
  "Mounts": [
    {"Type": "volume", "Name": "synthetic-vol", "Source": "/var/lib/docker/volumes/synthetic-vol/_data", "Destination": "/data", "RW": true},
    {"Type": "bind", "Source": "/srv/synthetic", "Destination": "/srv", "RW": false},
    {"Type": "bind", "Source": "/srv/bad‮", "Destination": "/bad‮", "RW": true}
  ],
  "NetworkSettings": {
    "Ports": {"443/tcp": [{"HostIp": "0.0.0.0", "HostPort": "8443"}, {"HostIp": "::", "HostPort": "8443"}], "80/tcp": null, "bad/tcp": null, "70000/tcp": null, "53/icmp": null},
    "Networks": {"bridge": {"IPAddress": "172.17.0.2", "Aliases": ["SECRET-ALIAS"]}, "bad name\n": {"IPAddress": "10.0.0.1"}},
    "SandboxKey": "/var/run/docker/netns/SECRET-SANDBOX"
  }
}`
}

func TestInspectContainerReturnsOnlyTheAllowlist(t *testing.T) {
	c, last, _ := recordingDocker(t, 200, inspectReply(synthID64))
	d, err := c.InspectContainer(context.Background(), synthID64)
	if err != nil {
		t.Fatal(err)
	}
	if last.method != "GET" || last.path != "/v1.41/containers/"+synthID64+"/json" || last.rawQuery != "" || last.body != "" {
		t.Fatalf("request = %+v", *last)
	}
	if d.ID != synthID12 || d.FullID != synthID64 || d.Name != "synthetic-web" || d.Image != "synthetic/web:1.2" ||
		d.Platform != "linux" || d.Status != "running" || d.Health != "healthy" {
		t.Fatalf("detail = %+v", d)
	}
	if !d.Created.Equal(time.Date(2026, 1, 2, 3, 4, 5, 123456789, time.UTC)) || d.StartedAt.IsZero() || !d.FinishedAt.IsZero() {
		t.Fatalf("times = %v %v %v", d.Created, d.StartedAt, d.FinishedAt)
	}
	if d.RestartName != "on-failure" || d.RestartRetry != 3 || d.MemoryLimit == nil || *d.MemoryLimit != 268435456 ||
		d.CPULimit == nil || *d.CPULimit != 1.5 {
		t.Fatalf("limits = %+v", d)
	}
	// Volume source is the name, never the engine path; the bad mount is dropped.
	if len(d.Mounts) != 2 || d.Mounts[0] != (ContainerMount{"volume", "synthetic-vol", "/data", true}) ||
		d.Mounts[1] != (ContainerMount{"bind", "/srv/synthetic", "/srv", false}) {
		t.Fatalf("mounts = %+v", d.Mounts)
	}
	if len(d.Networks) != 1 || d.Networks[0] != (ContainerNetwork{"bridge", "172.17.0.2"}) {
		t.Fatalf("networks = %+v", d.Networks)
	}
	want := []Port{{80, "tcp", "", 0}, {443, "tcp", "0.0.0.0", 8443}, {443, "tcp", "::", 8443}}
	if len(d.Ports) != len(want) {
		t.Fatalf("ports = %+v", d.Ports)
	}
	for i := range want {
		if d.Ports[i] != want[i] {
			t.Fatalf("ports = %+v", d.Ports)
		}
	}
	// Nothing secret survives anywhere in the typed answer.
	if s := strings.ToUpper(fmt.Sprintf("%+v", d)); strings.Contains(s, "SECRET") || strings.Contains(s, "/HOME") || strings.Contains(s, "/VAR/LIB") {
		t.Fatalf("secret in %s", s)
	}
}

func TestInspectContainerToleratesMissingFields(t *testing.T) {
	c, _, _ := recordingDocker(t, 200, `{"Id":"`+synthID64+`"}`)
	d, err := c.InspectContainer(context.Background(), synthID64)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != synthID12 || d.Image != "" || !d.Created.IsZero() || d.Ports == nil || d.Mounts == nil || d.Networks == nil ||
		d.MemoryLimit != nil || d.CPULimit != nil || d.Health != "" {
		t.Fatalf("detail = %+v", d)
	}
}

func TestInspectContainerDropsUnplainText(t *testing.T) {
	reply := `{"Id":"` + synthID64 + `","Name":"/bad name\n","Platform":"li nux","Config":{"Image":"UPPER/Bad Ref"},
	"State":{"Status":"run‮ning","Health":{"Status":"x\ny"}},"HostConfig":{"RestartPolicy":{"Name":"a b","MaximumRetryCount":-4},"Memory":-1,"NanoCpus":-5}}`
	c, _, _ := recordingDocker(t, 200, reply)
	d, err := c.InspectContainer(context.Background(), synthID64)
	if err != nil {
		t.Fatal(err)
	}
	if d.Name != synthID12 || d.Platform != "" || d.Image != "" || d.Status != "" || d.Health != "" || d.RestartName != "" ||
		d.RestartRetry != 0 || d.MemoryLimit != nil || d.CPULimit != nil {
		t.Fatalf("detail = %+v", d)
	}
}

func TestInspectContainerStatusAndShapeErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"unknown", 404, "Error: secret /home/user/.colima/synthetic", ErrObjectNotFound},
		{"conflict is unexpected", 409, "x", ErrDockerUnavailable},
		{"server error", 500, "x", ErrDockerUnavailable},
		{"not json", 200, "<html>", ErrDockerUnavailable},
		{"other id", 200, `{"Id":"` + strings.Repeat("a", 64) + `"}`, ErrDockerUnavailable},
		{"no id", 200, `{}`, ErrDockerUnavailable},
		{"array", 200, `[]`, ErrDockerUnavailable},
	}
	for _, tc := range tests {
		c, _, _ := recordingDocker(t, tc.status, tc.body)
		_, err := c.InspectContainer(context.Background(), synthID64)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v", tc.name, err)
			continue
		}
		if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "/home") {
			t.Errorf("%s: daemon text in %q", tc.name, err)
		}
	}
}

func TestInspectContainerBodyIsCapped(t *testing.T) {
	c, _, _ := recordingDocker(t, 200, `{"Id":"`+synthID64+`","Name":"/`+strings.Repeat("a", 4096)+`"}`)
	c.maxBody = 1024
	if _, err := c.InspectContainer(context.Background(), synthID64); !errors.Is(err, ErrDockerUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestInspectContainerBoundsLists(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"Id":"` + synthID64 + `","Mounts":[`)
	for i := 0; i < 300; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"Type":"bind","Source":"/s","Destination":"/d` + strings.Repeat("x", i%7) + `","RW":true}`)
	}
	b.WriteString(`],"NetworkSettings":{"Ports":{`)
	for i := 1; i <= 400; i++ {
		if i > 1 {
			b.WriteString(",")
		}
		b.WriteString(`"` + itoa(i) + `/tcp":null`)
	}
	b.WriteString(`}}}`)
	c, _, _ := recordingDocker(t, 200, b.String())
	d, err := c.InspectContainer(context.Background(), synthID64)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Mounts) != maxDetailMounts || len(d.Ports) != maxDetailPorts {
		t.Fatalf("mounts=%d ports=%d", len(d.Mounts), len(d.Ports))
	}
}

func TestInspectContainerRefusesHostileIDsBeforeTheSocket(t *testing.T) {
	var n atomic.Int32
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.WriteHeader(200)
	}))
	c := newHTTPClient(sock)
	for _, id := range hostileContainerIDs {
		if _, err := c.InspectContainer(context.Background(), id); !errors.Is(err, ErrBadName) {
			t.Errorf("inspect %q: err = %v", id, err)
		}
	}
	if n.Load() != 0 {
		t.Fatalf("%d requests reached the socket", n.Load())
	}
}

func TestInspectContainerUnreachableDocker(t *testing.T) {
	c := newHTTPClient(t.TempDir() + "/missing.sock")
	if _, err := c.InspectContainer(context.Background(), synthID64); !errors.Is(err, ErrDockerUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func TestInspectContainerCPULimitFromQuota(t *testing.T) {
	for _, tc := range []struct {
		hc   string
		want *float64
	}{
		{`{"CpuQuota":150000,"CpuPeriod":100000}`, ptrF(1.5)},
		{`{"NanoCpus":2000000000,"CpuQuota":50000,"CpuPeriod":100000}`, ptrF(2)},
		{`{"CpuQuota":150000}`, nil},
		{`{"CpuQuota":150000,"CpuPeriod":0}`, nil},
		{`{"CpuQuota":-1,"CpuPeriod":100000}`, nil},
		{`{"CpuQuota":0,"CpuPeriod":100000}`, nil},
	} {
		c, _, _ := recordingDocker(t, 200, `{"Id":"`+synthID64+`","HostConfig":`+tc.hc+`}`)
		d, err := c.InspectContainer(context.Background(), synthID64)
		if err != nil {
			t.Fatal(err)
		}
		if (d.CPULimit == nil) != (tc.want == nil) || (tc.want != nil && *d.CPULimit != *tc.want) {
			t.Errorf("%s: limit = %v", tc.hc, d.CPULimit)
		}
	}
}

func ptrF(f float64) *float64 { return &f }

func TestPlainTextRejectsLookalikeSpaces(t *testing.T) {
	for _, s := range []string{"/data\u00a0", "\u00a0/data", "/da\u00a0ta", "/data ", " /data", "/da\u2003ta", "/da\u3000ta", "/da\tta", "/data\u200b"} {
		if plainText(s, 100) != "" {
			t.Errorf("%q accepted", s)
		}
	}
	for _, s := range []string{"/data", "/my data", "/srv/\u00e9t\u00e9"} {
		if plainText(s, 100) != s {
			t.Errorf("%q refused", s)
		}
	}
}

func TestInspectContainerRestartCountAndOOM(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		count       int
		oom         bool
		exit        int
	}{
		{"set", `"RestartCount":5,"State":{"OOMKilled":true,"ExitCode":137}`, 5, true, 137},
		{"negative", `"RestartCount":-3`, 0, false, 0},
		{"absent", `"State":{}`, 0, false, 0},
	} {
		c, _, _ := recordingDocker(t, 200, `{"Id":"`+synthID64+`",`+tc.reply+`}`)
		d, err := c.InspectContainer(context.Background(), synthID64)
		if err != nil {
			t.Fatal(err)
		}
		if d.RestartCount != tc.count || d.OOMKilled != tc.oom || d.ExitCode != tc.exit {
			t.Fatalf("%s: %+v", tc.name, d)
		}
	}
}
