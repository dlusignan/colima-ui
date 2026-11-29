package httpapi

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

const (
	runPath   = imgBase + "/app%3Av1/run"
	runFullID = "abcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcd"
	canary    = "CANARY-ENV-VALUE-9f3"
)

const maximalRun = `{"name":"web","ports":[{"containerPort":80,"hostPort":8080,"protocol":"tcp"}],` +
	`"restartPolicy":{"name":"on-failure","maxRetries":2},"env":[{"name":"MODE","value":"` + canary + `"},{"name":"CANARY_NAME_7","value":"x"}],` +
	`"volumes":[{"volume":"data","destination":"/var/lib/data","readOnly":true}],"memoryMiB":512,"cpus":1.5}`

func okRun(e *imgEnv) {
	e.fake.RunResult = dockerc.RunResult{ID: runFullID[:12], FullID: runFullID, Name: "web", Started: true}
}

func TestImageRunSuccess(t *testing.T) {
	e := newImgEnv()
	okRun(e)
	rec := e.do(t, "POST", runPath, maximalRun)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	m := decodeMap(t, rec)
	if m["id"] != runFullID[:12] || m["fullId"] != runFullID || m["name"] != "web" || m["started"] != true || len(m) != 4 {
		t.Fatalf("body = %v", m)
	}
	c := e.fake.CallsTo("RunImage")
	if len(c) != 1 || c[0].Args[0] != "app:v1" {
		t.Fatalf("calls = %+v", c)
	}
	spec := c[0].Args[1].(dockerc.RunSpec)
	if spec.Name != "web" || len(spec.Ports) != 1 || spec.Ports[0] != (dockerc.RunPort{ContainerPort: 80, HostPort: 8080, Protocol: "tcp"}) ||
		spec.RestartPolicy != "on-failure" || spec.MaxRetries != 2 || len(spec.Env) != 2 || spec.Env[0].Value != canary ||
		len(spec.Volumes) != 1 || !spec.Volumes[0].ReadOnly || spec.MemoryMiB != 512 || spec.CPUs != 1.5 {
		t.Fatalf("spec = %+v", spec)
	}
	rows := e.audit.Rows()
	want := "image=app:v1 ports=1 env=2 volumes=1 container=" + runFullID[:12] + " started=true"
	if len(rows) != 1 || rows[0].Action != "docker.image.run" || rows[0].Outcome != "success" || *rows[0].Detail != want {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestImageRunEmptyBodies(t *testing.T) {
	for _, body := range []string{`{}`, ``, `  `} {
		e := newImgEnv()
		okRun(e)
		if rec := e.do(t, "POST", runPath, body); rec.Code != 200 {
			t.Fatalf("%q: %d %s", body, rec.Code, rec.Body.String())
		}
		spec := e.fake.CallsTo("RunImage")[0].Args[1].(dockerc.RunSpec)
		if fmt.Sprintf("%+v", spec) != fmt.Sprintf("%+v", dockerc.RunSpec{}) {
			t.Fatalf("spec = %+v", spec)
		}
		if got := *e.audit.Rows()[0].Detail; got != "image=app:v1 ports=0 env=0 volumes=0 container="+runFullID[:12]+" started=true" {
			t.Fatalf("detail = %q", got)
		}
	}
	// A protocol left out means tcp.
	e := newImgEnv()
	okRun(e)
	e.do(t, "POST", runPath, `{"ports":[{"containerPort":80,"hostPort":8080}]}`)
	if p := e.fake.CallsTo("RunImage")[0].Args[1].(dockerc.RunSpec).Ports[0].Protocol; p != "tcp" {
		t.Fatalf("protocol = %q", p)
	}
}

func TestImageRunBadBodyIs400(t *testing.T) {
	big := `{"env":[` + strings.Repeat(`{"name":"A","value":"`+strings.Repeat("v", 1000)+`"},`, 20) + `{"name":"B","value":"v"}]}`
	tests := map[string]string{
		"unknown key":            `{"privileged":true}`,
		"unknown key command":    `{"command":["sh"]}`,
		"wrong case":             `{"Name":"a"}`,
		"duplicate":              `{"name":"a","name":"b"}`,
		"name number":            `{"name":5}`,
		"name null item":         `{"ports":[null]}`,
		"ports object":           `{"ports":{}}`,
		"port unknown key":       `{"ports":[{"containerPort":80,"hostPort":1,"hostIp":"0.0.0.0"}]}`,
		"port wrong case":        `{"ports":[{"ContainerPort":80,"hostPort":1}]}`,
		"port duplicate key":     `{"ports":[{"containerPort":80,"hostPort":1,"hostPort":2}]}`,
		"port string":            `{"ports":[{"containerPort":"80","hostPort":1}]}`,
		"port float":             `{"ports":[{"containerPort":80.5,"hostPort":1}]}`,
		"port element string":    `{"ports":["80"]}`,
		"port null field":        `{"ports":[{"containerPort":null,"hostPort":1}]}`,
		"env null value":         `{"env":[{"name":"A","value":null}]}`,
		"volume null readOnly":   `{"volumes":[{"volume":"a","destination":"/a","readOnly":null}]}`,
		"restart null name":      `{"restartPolicy":{"name":null}}`,
		"restart unknown key":    `{"restartPolicy":{"name":"no","x":1}}`,
		"restart string":         `{"restartPolicy":"no"}`,
		"restart retries string": `{"restartPolicy":{"name":"on-failure","maxRetries":"1"}}`,
		"env unknown key":        `{"env":[{"name":"A","value":"b","secret":true}]}`,
		"env value number":       `{"env":[{"name":"A","value":1}]}`,
		"env duplicate key":      `{"env":[{"name":"A","name":"B","value":"b"}]}`,
		"env object form":        `{"env":{"A":"b"}}`,
		"volume unknown key":     `{"volumes":[{"volume":"a","destination":"/a","bind":"/etc"}]}`,
		"volume readOnly string": `{"volumes":[{"volume":"a","destination":"/a","readOnly":"yes"}]}`,
		"memory string":          `{"memoryMiB":"512"}`,
		"memory float":           `{"memoryMiB":512.5}`,
		"cpus string":            `{"cpus":"1"}`,
		"trailing data":          `{} {}`,
		"array body":             `[]`,
		"oversize":               `{"name":"` + strings.Repeat("a", 17<<10) + `"}`,
		"oversize env":           big + strings.Repeat(" ", 1<<10),
		"truncated":              `{"name":`,
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			e := newImgEnv()
			wantErr(t, e.do(t, "POST", runPath, body), 400, "bad_request")
			if !e.untouched() {
				t.Fatal("Docker, provider or audit reached")
			}
		})
	}
}

func TestImageRunBodyLimitBoundary(t *testing.T) {
	// At the limit the body is read (and refused for its content, 422), one
	// byte over it is a 400.
	pad := func(n int) string { return `{"name":"` + strings.Repeat("a", n-len(`{"name":""}`)) + `"}` }
	e := newImgEnv()
	wantErr(t, e.do(t, "POST", runPath, pad(16<<10)), 422, "invalid_request")
	wantErr(t, e.do(t, "POST", runPath, pad(16<<10+1)), 400, "bad_request")
}

func TestImageRunValidation(t *testing.T) {
	port := func(c, h int, p string) string {
		return fmt.Sprintf(`{"containerPort":%d,"hostPort":%d,"protocol":"%s"}`, c, h, p)
	}
	rep := func(s string, n int) string { return strings.TrimSuffix(strings.Repeat(s+",", n), ",") }
	tests := []struct {
		name, body string
		field      string
	}{
		{"empty name", `{"name":""}`, "name"},
		{"bad name", `{"name":"../x"}`, "name"},
		{"one char name", `{"name":"a"}`, "name"},
		{"long name", `{"name":"` + strings.Repeat("a", 129) + `"}`, "name"},
		{"21 ports", `{"ports":[` + func() string {
			var l []string
			for i := 0; i < 21; i++ {
				l = append(l, port(80, 1000+i, "tcp"))
			}
			return strings.Join(l, ",")
		}() + `]}`, "ports"},
		{"container port 0", `{"ports":[` + port(0, 1, "tcp") + `]}`, "ports[0].containerPort"},
		{"container port 65536", `{"ports":[` + port(65536, 1, "tcp") + `]}`, "ports[0].containerPort"},
		{"host port missing", `{"ports":[{"containerPort":80,"protocol":"tcp"}]}`, "ports[0].hostPort"},
		{"host port 0", `{"ports":[` + port(80, 0, "tcp") + `]}`, "ports[0].hostPort"},
		{"host port 65536", `{"ports":[` + port(80, 65536, "tcp") + `]}`, "ports[0].hostPort"},
		{"protocol sctp", `{"ports":[` + port(80, 1, "sctp") + `]}`, "ports[0].protocol"},
		{"protocol upper", `{"ports":[` + port(80, 1, "TCP") + `]}`, "ports[0].protocol"},
		{"duplicate host port", `{"ports":[` + port(80, 5, "tcp") + `,` + port(81, 5, "tcp") + `]}`, "ports[1].hostPort"},
		{"restart name missing", `{"restartPolicy":{}}`, "restartPolicy.name"},
		{"restart bogus", `{"restartPolicy":{"name":"sometimes"}}`, "restartPolicy.name"},
		{"retries on always", `{"restartPolicy":{"name":"always","maxRetries":1}}`, "restartPolicy.maxRetries"},
		{"retries 11", `{"restartPolicy":{"name":"on-failure","maxRetries":11}}`, "restartPolicy.maxRetries"},
		{"retries -1", `{"restartPolicy":{"name":"on-failure","maxRetries":-1}}`, "restartPolicy.maxRetries"},
		{"51 env", `{"env":[` + func() string {
			var l []string
			for i := 0; i < 51; i++ {
				l = append(l, fmt.Sprintf(`{"name":"V%d","value":""}`, i))
			}
			return strings.Join(l, ",")
		}() + `]}`, "env"},
		{"env name digit", `{"env":[{"name":"1A","value":""}]}`, "env[0].name"},
		{"env name missing", `{"env":[{"value":"x"}]}`, "env[0].name"},
		{"env name 129", `{"env":[{"name":"` + strings.Repeat("A", 129) + `","value":""}]}`, "env[0].name"},
		{"env duplicate", `{"env":[{"name":"A","value":"1"},{"name":"A","value":"2"}]}`, "env[1].name"},
		{"env value 4097", `{"env":[{"name":"A","value":"` + strings.Repeat("v", 4097) + `"}]}`, "env[0].value"},
		{"env value NUL", `{"env":[{"name":"A","value":"a\u0000b"}]}`, "env[0].value"},
		{"env value LF", `{"env":[{"name":"A","value":"a\nb"}]}`, "env[0].value"},
		{"env value CR", `{"env":[{"name":"A","value":"a\rb"}]}`, "env[0].value"},
		{"11 volumes", `{"volumes":[` + rep(`{"volume":"d","destination":"/x"}`, 11) + `]}`, "volumes"},
		{"volume bad name", `{"volumes":[{"volume":"/etc","destination":"/x"}]}`, "volumes[0].volume"},
		{"volume missing", `{"volumes":[{"destination":"/x"}]}`, "volumes[0].volume"},
		{"dest root", `{"volumes":[{"volume":"d","destination":"/"}]}`, "volumes[0].destination"},
		{"dest relative", `{"volumes":[{"volume":"d","destination":"x"}]}`, "volumes[0].destination"},
		{"dest dotdot", `{"volumes":[{"volume":"d","destination":"/a/../b"}]}`, "volumes[0].destination"},
		{"dest colon", `{"volumes":[{"volume":"d","destination":"/a:ro"}]}`, "volumes[0].destination"},
		{"dest NUL", `{"volumes":[{"volume":"d","destination":"/a\u0000"}]}`, "volumes[0].destination"},
		{"dest 256", `{"volumes":[{"volume":"d","destination":"/` + strings.Repeat("a", 255) + `"}]}`, "volumes[0].destination"},
		{"dest duplicate", `{"volumes":[{"volume":"d","destination":"/a"},{"volume":"e","destination":"/a"}]}`, "volumes[1].destination"},
		{"memory 15", `{"memoryMiB":15}`, "memoryMiB"},
		{"memory 0", `{"memoryMiB":0}`, "memoryMiB"},
		{"memory over", `{"memoryMiB":262145}`, "memoryMiB"},
		{"cpus 0.09", `{"cpus":0.09}`, "cpus"},
		{"cpus 0", `{"cpus":0}`, "cpus"},
		{"cpus 64.1", `{"cpus":64.1}`, "cpus"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newImgEnv()
			rec := e.do(t, "POST", runPath, tc.body)
			wantErr(t, rec, 422, "invalid_request")
			if f := fieldsOf(t, rec); f[tc.field] == nil {
				t.Fatalf("fields = %v, want %s", f, tc.field)
			}
			if strings.Contains(rec.Body.String(), "../x") {
				t.Fatalf("answer echoes request text: %s", rec.Body.String())
			}
			if !e.untouched() {
				t.Fatal("Docker, provider or audit reached")
			}
		})
	}
}

func TestImageRunBoundariesAccepted(t *testing.T) {
	var ports, envs, vols []string
	for i := 0; i < 20; i++ {
		ports = append(ports, fmt.Sprintf(`{"containerPort":65535,"hostPort":%d,"protocol":"udp"}`, 65535-i))
	}
	for i := 0; i < 50; i++ {
		envs = append(envs, fmt.Sprintf(`{"name":"V%d","value":"é"}`, i))
	}
	for i := 0; i < 10; i++ {
		vols = append(vols, fmt.Sprintf(`{"volume":"d","destination":"/%s%d"}`, "a", i))
	}
	body := `{"ports":[` + strings.Join(ports, ",") + `],"env":[` + strings.Join(envs, ",") + `,{"name":"` + strings.Repeat("A", 128) + `","value":"` + strings.Repeat("v", 4096) + `"}]` +
		`,"volumes":[` + strings.Join(vols, ",") + `],"memoryMiB":16,"cpus":64}`
	// 51 env entries is over the limit; drop one to sit exactly on it.
	body = strings.Replace(body, `{"name":"V0","value":"é"},`, "", 1)
	e := newImgEnv()
	okRun(e)
	if rec := e.do(t, "POST", runPath, body); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	for _, b := range []string{`{"memoryMiB":262144,"cpus":0.1}`, `{"restartPolicy":{"name":"on-failure","maxRetries":10}}`, `{"restartPolicy":{"name":"on-failure"}}`, `{"restartPolicy":{"name":"no"}}`,
		`{"restartPolicy":{"name":"unless-stopped"}}`, `{"restartPolicy":{"name":"always"}}`, `{"ports":[{"containerPort":1,"hostPort":1,"protocol":"tcp"},{"containerPort":1,"hostPort":1,"protocol":"udp"}]}`,
		`{"name":"` + strings.Repeat("a", 128) + `"}`, `{"volumes":[{"volume":"d","destination":"/` + strings.Repeat("a", 254) + `"}]}`} {
		if rec := newImgEnvOK(e, t, b); rec.Code != 200 {
			t.Fatalf("%s: %d %s", b, rec.Code, rec.Body.String())
		}
	}
}

func newImgEnvOK(e *imgEnv, t *testing.T, body string) *httptest.ResponseRecorder {
	return e.do(t, "POST", runPath, body)
}

func TestImageRunDockerFailures(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"unknown image", dockerc.ErrObjectNotFound, 404, "not_found"},
		{"name or port in use", dockerc.ErrConflict, 409, "conflict"},
		{"docker 400", dockerc.ErrInvalidRequest, 422, "invalid_request"},
		{"unavailable", dockerc.ErrDockerUnavailable, 502, "docker_unavailable"},
		{"daemon", dockerc.ErrDaemon, 502, "docker_unavailable"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newImgEnv()
			e.fake.FailWith("RunImage", fmt.Errorf("%w: CANARY-DOCKER-TEXT", tc.err))
			rec := e.do(t, "POST", runPath, maximalRun)
			wantErr(t, rec, tc.status, tc.code)
			for _, leak := range []string{"CANARY", canary} {
				if strings.Contains(rec.Body.String(), leak) {
					t.Fatalf("answer leaks %q: %s", leak, rec.Body.String())
				}
			}
			rows := e.audit.Rows()
			if len(rows) != 1 || rows[0].Outcome != "failed" ||
				*rows[0].Detail != "image=app:v1 ports=1 env=2 volumes=1 container=none started=false" {
				t.Fatalf("rows = %+v", rows)
			}
		})
	}
}

func TestImageRunUnsafeVolumeIs422(t *testing.T) {
	e := newImgEnv()
	e.fake.FailWith("RunImage", dockerc.ErrUnsafeVolume)
	rec := e.do(t, "POST", runPath, maximalRun)
	wantErr(t, rec, 422, "invalid_request")
	if fieldsOf(t, rec)["volumes"] == nil {
		t.Fatalf("fields = %v", fieldsOf(t, rec))
	}
}

func TestImageRunConflictMessageAndUnknownOutcome(t *testing.T) {
	e := newImgEnv()
	e.fake.FailWith("RunImage", dockerc.ErrConflict)
	rec := e.do(t, "POST", runPath, `{}`)
	w := wantErr(t, rec, 409, "conflict")
	if w.Error.Message != "The container name or a host port is already in use." {
		t.Fatalf("message = %q", w.Error.Message)
	}
	e = newImgEnv()
	e.fake.FailWith("RunImage", dockerc.ErrCreateUnknown)
	wantErr(t, e.do(t, "POST", runPath, `{}`), 502, "docker_unavailable")
	rows := e.audit.Rows()
	if len(rows) != 1 || *rows[0].Detail != "image=app:v1 ports=0 env=0 volumes=0 container=unknown started=false" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestImageRunUnknownVolumeIs422(t *testing.T) {
	e := newImgEnv()
	e.fake.FailWith("RunImage", dockerc.ErrUnknownVolume)
	rec := e.do(t, "POST", runPath, maximalRun)
	wantErr(t, rec, 422, "invalid_request")
	if fieldsOf(t, rec)["volumes"] == nil {
		t.Fatalf("fields = %v", fieldsOf(t, rec))
	}
	if rows := e.audit.Rows(); len(rows) != 1 || rows[0].Outcome != "failed" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestImageRunStartFailureNamesTheContainer(t *testing.T) {
	e := newImgEnv()
	e.fake.RunFunc = func(string, dockerc.RunSpec) (dockerc.RunResult, error) {
		return dockerc.RunResult{ID: runFullID[:12], FullID: runFullID, Name: "web"},
			fmt.Errorf("%w: %w", dockerc.ErrStartFailed, dockerc.ErrDaemon)
	}
	rec := e.do(t, "POST", runPath, maximalRun)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	m := decodeMap(t, rec)
	if m["started"] != false || m["fullId"] != runFullID || m["name"] != "web" {
		t.Fatalf("body = %v", m)
	}
	rows := e.audit.Rows()
	want := "image=app:v1 ports=1 env=2 volumes=1 container=" + runFullID[:12] + " started=false"
	if len(rows) != 1 || rows[0].Outcome != "failed" || *rows[0].Detail != want {
		t.Fatalf("rows = %+v", rows)
	}
	// A start failure without a container id is just an error.
	e = newImgEnv()
	e.fake.RunFunc = func(string, dockerc.RunSpec) (dockerc.RunResult, error) {
		return dockerc.RunResult{}, dockerc.ErrStartFailed
	}
	wantErr(t, e.do(t, "POST", runPath, `{}`), 500, "internal_error")
}

func TestImageRunNeverLeaksEnvToLogsAuditOrErrors(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	defer slog.SetDefault(old)
	for _, setup := range []func(*imgEnv){
		okRun,
		func(e *imgEnv) { e.fake.FailWith("RunImage", errors.New("boom")) },
		func(e *imgEnv) { e.fake.FailWith("RunImage", dockerc.ErrDaemon) },
		func(e *imgEnv) {
			e.fake.RunFunc = func(string, dockerc.RunSpec) (dockerc.RunResult, error) {
				return dockerc.RunResult{FullID: runFullID, ID: runFullID[:12]}, dockerc.ErrStartFailed
			}
		},
	} {
		e := newImgEnv()
		setup(e)
		rec := e.do(t, "POST", runPath, maximalRun)
		dump := rec.Body.String() + fmt.Sprintf("%+v", e.audit.Rows())
		for _, row := range e.audit.Rows() {
			dump += *row.Detail
		}
		for _, leak := range []string{canary, "CANARY_NAME_7", "MODE"} {
			if strings.Contains(dump, leak) {
				t.Fatalf("answer or audit leaks %q: %s", leak, dump)
			}
		}
	}
	// Bad bodies (400 and 422) carry the canary too.
	for _, body := range []string{`{"env":[{"name":"A","value":"` + canary + `","x":1}]}`, `{"env":[{"name":"A b","value":"` + canary + `"}]}`, `{"env":[{"name":"A","value":"` + canary + `\u0000"}]}`} {
		e := newImgEnv()
		rec := e.do(t, "POST", runPath, body)
		if strings.Contains(rec.Body.String(), canary) || strings.Contains(fmt.Sprint(e.audit.Rows()), canary) {
			t.Fatalf("leak: %s", rec.Body.String())
		}
	}
	if strings.Contains(logs.String(), canary) || strings.Contains(logs.String(), "CANARY_NAME_7") {
		t.Fatalf("log leaks env: %s", logs.String())
	}
}

func TestImageRunSharedRules(t *testing.T) {
	setups := []struct {
		name   string
		setup  func(*imgEnv)
		status int
		code   string
	}{
		{"unknown profile", func(e *imgEnv) { e.gate.err = ErrProfileNotFound }, 404, "profile_not_found"},
		{"stopped", func(e *imgEnv) { e.gate.status = "Stopped" }, 409, "invalid_state"},
		{"busy", func(e *imgEnv) { *e.busy = fakeBusy{id: "j_1"} }, 409, "profile_busy"},
	}
	for _, s := range setups {
		t.Run(s.name, func(t *testing.T) {
			e := newImgEnv()
			s.setup(e)
			wantErr(t, e.do(t, "POST", runPath, maximalRun), s.status, s.code)
			if !e.untouched() {
				t.Fatal("Docker, provider or audit reached")
			}
		})
	}
	e := newImgEnv()
	e.provider.Err = dockerc.ErrRuntimeNotDocker
	wantErr(t, e.do(t, "POST", runPath, `{}`), 409, "invalid_state")
	e = newImgEnv()
	e.provider.Err = dockerc.ErrVMNotRunning
	wantErr(t, e.do(t, "POST", runPath, `{}`), 409, "invalid_state")
}

func TestImageRunHostileImageRefs(t *testing.T) {
	for _, p := range []string{"%2e%2e", "a%0Ab", "a%00b", strings.Repeat("a", 300), "a%20b", "a%3Fb", "A", "a%2F..%2Fb", "a:b:c", "a%E2%80%8Bb"} {
		e := newImgEnv()
		rec := e.do(t, "POST", imgBase+"/"+p+"/run", `{}`)
		if rec.Code == 200 || !e.untouched() {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	e := newImgEnv()
	wantErr(t, e.do(t, "GET", runPath, ""), 405, "method_not_allowed")
	wantErr(t, e.do(t, "DELETE", runPath, ""), 405, "method_not_allowed")
}

func TestImageRunIDAndTagReferences(t *testing.T) {
	for _, ref := range []string{"0123456789ab", "team%2Fapp%3Av1", "registry.example.com%3A5000%2Fteam%2Fapp%3Av1"} {
		e := newImgEnv()
		okRun(e)
		if rec := e.do(t, "POST", imgBase+"/"+ref+"/run", `{}`); rec.Code != 200 {
			t.Fatalf("%s: %d", ref, rec.Code)
		}
	}
}
