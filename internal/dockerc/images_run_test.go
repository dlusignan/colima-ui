package dockerc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
)

const runCID = "abcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcd"

// runDocker is a fake engine for RunImage. It records requests and the create
// body.
type runDocker struct {
	mu         sync.Mutex
	reqs       []string
	createBody []byte
	createCode int
	startCode  int
	volumes    map[string]bool
	list       string
	badID      bool
	volBody    string // answer for an existing volume; default is a plain local one
	noName     bool   // the container list never shows the created container
}

func (d *runDocker) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		p := r.URL.EscapedPath()
		d.mu.Lock()
		d.reqs = append(d.reqs, r.Method+" "+p+"?"+r.URL.RawQuery)
		d.mu.Unlock()
		switch {
		case r.Method == "GET" && p == "/v1.41/images/app:v1/json":
			io.WriteString(w, `{"Id":"sha256:`+imgFull+`","RepoTags":["app:v1"]}`)
		case r.Method == "GET" && strings.HasPrefix(p, "/v1.41/images/"):
			w.WriteHeader(404)
		case r.Method == "GET" && strings.HasPrefix(p, "/v1.41/volumes/"):
			if !d.volumes[strings.TrimPrefix(p, "/v1.41/volumes/")] {
				w.WriteHeader(404)
				return
			}
			if d.volBody != "" {
				io.WriteString(w, d.volBody)
				return
			}
			io.WriteString(w, `{"Name":"x","Driver":"local","Options":null,"CreatedAt":"2026-04-11T18:02:55Z"}`)
		case r.Method == "GET" && p == "/v1.41/containers/json":
			if d.badID && !d.noName {
				io.WriteString(w, `[{"Id":"`+runCID+`","Names":["/web"],"State":"created"}]`)
				return
			}
			if d.list == "" {
				io.WriteString(w, `[]`)
				return
			}
			io.WriteString(w, d.list)
		case r.Method == "POST" && p == "/v1.41/containers/create":
			d.mu.Lock()
			d.createBody = b
			d.mu.Unlock()
			if d.createCode != 0 {
				w.WriteHeader(d.createCode)
				io.WriteString(w, `{"message":"CANARY-DOCKER-TEXT"}`)
				return
			}
			w.WriteHeader(201)
			if d.badID {
				io.WriteString(w, `{"Id":"nothex"}`)
				return
			}
			io.WriteString(w, `{"Id":"`+runCID+`","Warnings":[]}`)
		case r.Method == "GET" && p == "/v1.41/containers/"+runCID+"/json":
			io.WriteString(w, `{"Id":"`+runCID+`","Name":"/quirky_name","State":{"Status":"running"}}`)
		case r.Method == "POST" && p == "/v1.41/containers/"+runCID+"/start":
			c := d.startCode
			if c == 0 {
				c = 204
			}
			w.WriteHeader(c)
			io.WriteString(w, `{"message":"CANARY-DOCKER-TEXT"}`)
		default:
			w.WriteHeader(500)
		}
	})
}

func (d *runDocker) count(prefix string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, r := range d.reqs {
		if strings.HasPrefix(r, prefix) {
			n++
		}
	}
	return n
}

func newRunClient(t *testing.T, d *runDocker) *httpClient {
	t.Helper()
	return newHTTPClient(startFakeDocker(t, d.handler()))
}

func maximalSpec() RunSpec {
	return RunSpec{
		Name:          "web",
		Ports:         []RunPort{{80, 8080, "tcp"}, {80, 8081, "tcp"}, {53, 5353, "udp"}},
		RestartPolicy: "on-failure", MaxRetries: 3,
		Env:       []RunEnv{{"MODE", "CANARY-ENV-VALUE"}, {"_X1", ""}},
		Volumes:   []RunVolume{{"data", "/var/lib/data", true}, {"data", "/other", false}},
		MemoryMiB: 512, CPUs: 1.5,
	}
}

func TestRunImageCreateBodyHasOnlyAllowedFields(t *testing.T) {
	d := &runDocker{volumes: map[string]bool{"data": true}}
	res, err := newRunClient(t, d).RunImage(context.Background(), "app:v1", maximalSpec())
	if err != nil || !res.Started || res.FullID != runCID || res.ID != runCID[:12] || res.Name != "web" {
		t.Fatalf("%+v %v", res, err)
	}
	var body map[string]any
	if err := json.Unmarshal(d.createBody, &body); err != nil {
		t.Fatal(err)
	}
	if keys := mapKeys(body); !reflect.DeepEqual(keys, []string{"Env", "ExposedPorts", "HostConfig", "Image"}) {
		t.Fatalf("top keys = %v", keys)
	}
	if body["Image"] != imgFull {
		t.Fatalf("image = %v", body["Image"])
	}
	hc := body["HostConfig"].(map[string]any)
	if keys := mapKeys(hc); !reflect.DeepEqual(keys, []string{"Memory", "Mounts", "NanoCpus", "PortBindings", "RestartPolicy"}) {
		t.Fatalf("host config keys = %v", keys)
	}
	if hc["Memory"] != float64(512<<20) || hc["NanoCpus"] != float64(1.5e9) {
		t.Fatalf("limits = %v %v", hc["Memory"], hc["NanoCpus"])
	}
	if !reflect.DeepEqual(hc["RestartPolicy"], map[string]any{"Name": "on-failure", "MaximumRetryCount": float64(3)}) {
		t.Fatalf("restart = %v", hc["RestartPolicy"])
	}
	pb := hc["PortBindings"].(map[string]any)
	if len(pb) != 2 || len(pb["80/tcp"].([]any)) != 2 {
		t.Fatalf("bindings = %v", pb)
	}
	for k, list := range pb {
		for _, e := range list.([]any) {
			m := e.(map[string]any)
			if m["HostIp"] != "127.0.0.1" || len(m) != 2 {
				t.Fatalf("%s binding = %v", k, m)
			}
		}
	}
	mounts := hc["Mounts"].([]any)
	m0 := mounts[0].(map[string]any)
	if len(mounts) != 2 || m0["Type"] != "volume" || m0["Source"] != "data" || m0["Target"] != "/var/lib/data" || m0["ReadOnly"] != true || len(m0) != 4 {
		t.Fatalf("mounts = %v", mounts)
	}
	if got := body["Env"].([]any); got[0] != "MODE=CANARY-ENV-VALUE" || got[1] != "_X1=" {
		t.Fatalf("env = %v", got)
	}
	reqs := d.reqs
	if reqs[len(reqs)-2] != "POST /v1.41/containers/create?name=web" || reqs[len(reqs)-1] != "POST /v1.41/containers/"+runCID+"/start?" {
		t.Fatalf("reqs = %v", reqs)
	}
	// The volume was checked once although two mounts use it.
	if d.count("GET /v1.41/volumes/data") != 1 {
		t.Fatalf("reqs = %v", reqs)
	}
}

func TestRunImageEmptySpec(t *testing.T) {
	d := &runDocker{}
	res, err := newRunClient(t, d).RunImage(context.Background(), "app:v1", RunSpec{})
	if err != nil || !res.Started || res.Name != "quirky_name" {
		t.Fatalf("%+v %v", res, err)
	}
	var body map[string]any
	json.Unmarshal(d.createBody, &body)
	hc := body["HostConfig"].(map[string]any)
	if !reflect.DeepEqual(mapKeys(body), []string{"HostConfig", "Image"}) || !reflect.DeepEqual(mapKeys(hc), []string{"RestartPolicy"}) ||
		!reflect.DeepEqual(hc["RestartPolicy"], map[string]any{"Name": "no", "MaximumRetryCount": float64(0)}) {
		t.Fatalf("body = %s", d.createBody)
	}
	if containsReq(d.reqs, "POST /v1.41/containers/create?") == false {
		t.Fatalf("a name must not be sent: %v", d.reqs)
	}
}

func mapKeys(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestRunImageFailures(t *testing.T) {
	t.Run("unknown image", func(t *testing.T) {
		d := &runDocker{}
		_, err := newRunClient(t, d).RunImage(context.Background(), "other:v1", RunSpec{})
		if !errors.Is(err, ErrObjectNotFound) || d.count("POST") != 0 {
			t.Fatalf("%v %v", err, d.reqs)
		}
	})
	t.Run("unknown volume", func(t *testing.T) {
		d := &runDocker{}
		_, err := newRunClient(t, d).RunImage(context.Background(), "app:v1", RunSpec{Volumes: []RunVolume{{"nope", "/x", false}}})
		if !errors.Is(err, ErrUnknownVolume) || d.count("POST") != 0 {
			t.Fatalf("%v %v", err, d.reqs)
		}
	})
	t.Run("name conflict", func(t *testing.T) {
		d := &runDocker{createCode: 409}
		res, err := newRunClient(t, d).RunImage(context.Background(), "app:v1", RunSpec{Name: "web"})
		if !errors.Is(err, ErrConflict) || res.FullID != "" || d.count("POST /v1.41/containers/"+runCID) != 0 || strings.Contains(err.Error(), "CANARY") {
			t.Fatalf("%v %+v", err, res)
		}
	})
	t.Run("port in use", func(t *testing.T) {
		d := &runDocker{list: `[{"Id":"` + runCID + `","Names":["/o"],"State":"running","Ports":[{"IP":"0.0.0.0","PrivatePort":9,"PublicPort":8080,"Type":"tcp"}]}]`}
		_, err := newRunClient(t, d).RunImage(context.Background(), "app:v1", RunSpec{Ports: []RunPort{{80, 8080, "tcp"}}})
		if !errors.Is(err, ErrConflict) || d.count("POST") != 0 {
			t.Fatalf("%v %v", err, d.reqs)
		}
		// The same number with another protocol is free.
		d2 := &runDocker{list: d.list}
		if _, err := newRunClient(t, d2).RunImage(context.Background(), "app:v1", RunSpec{Ports: []RunPort{{80, 8080, "udp"}}}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("create 500 leaves nothing and hides text", func(t *testing.T) {
		d := &runDocker{createCode: 500}
		_, err := newRunClient(t, d).RunImage(context.Background(), "app:v1", RunSpec{Env: []RunEnv{{"A", "CANARY-ENV-VALUE"}}})
		if !errors.Is(err, ErrDaemon) || d.count("POST /v1.41/containers/"+runCID) != 0 ||
			strings.Contains(err.Error(), "CANARY") {
			t.Fatalf("%v", err)
		}
	})
	t.Run("malformed create answer without a name", func(t *testing.T) {
		d := &runDocker{badID: true}
		_, err := newRunClient(t, d).RunImage(context.Background(), "app:v1", RunSpec{})
		if !errors.Is(err, ErrCreateUnknown) || !errors.Is(err, ErrDockerUnavailable) || d.count("POST /v1.41/containers/nothex") != 0 {
			t.Fatalf("%v", err)
		}
	})
	t.Run("malformed create answer with a name finds the container", func(t *testing.T) {
		d := &runDocker{badID: true}
		res, err := newRunClient(t, d).RunImage(context.Background(), "app:v1", RunSpec{Name: "web"})
		if err != nil || !res.Started || res.FullID != runCID {
			t.Fatalf("%v %+v", err, res)
		}
	})
	t.Run("malformed create answer with a name nobody has", func(t *testing.T) {
		d := &runDocker{badID: true, noName: true}
		_, err := newRunClient(t, d).RunImage(context.Background(), "app:v1", RunSpec{Name: "web"})
		if !errors.Is(err, ErrCreateUnknown) {
			t.Fatalf("%v", err)
		}
	})
	for name, body := range map[string]string{
		"other driver": `{"Name":"x","Driver":"nfs"}`,
		"bind options": `{"Name":"x","Driver":"local","Options":{"type":"none","o":"bind","device":"/synthetic/path"}}`,
		"any option":   `{"Name":"x","Driver":"local","Options":{"size":"1g"}}`,
		"empty driver": `{"Name":"x","Driver":""}`,
	} {
		t.Run("unsafe volume "+name, func(t *testing.T) {
			d := &runDocker{volumes: map[string]bool{"data": true}, volBody: body}
			_, err := newRunClient(t, d).RunImage(context.Background(), "app:v1", RunSpec{Volumes: []RunVolume{{"data", "/x", false}}})
			if !errors.Is(err, ErrUnsafeVolume) || d.count("POST") != 0 {
				t.Fatalf("%v %v", err, d.reqs)
			}
		})
	}
	t.Run("plain volume with empty options", func(t *testing.T) {
		d := &runDocker{volumes: map[string]bool{"data": true}, volBody: `{"Name":"x","Driver":"local","Options":{}}`}
		if _, err := newRunClient(t, d).RunImage(context.Background(), "app:v1", RunSpec{Volumes: []RunVolume{{"data", "/x", false}}}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("start failure keeps the container", func(t *testing.T) {
		d := &runDocker{startCode: 500}
		res, err := newRunClient(t, d).RunImage(context.Background(), "app:v1", RunSpec{Name: "web", Env: []RunEnv{{"A", "CANARY-ENV-VALUE"}}})
		if !errors.Is(err, ErrStartFailed) || res.Started || res.FullID != runCID || res.Name != "web" ||
			strings.Contains(err.Error(), "CANARY") {
			t.Fatalf("%v %+v", err, res)
		}
		for _, r := range d.reqs {
			if strings.HasPrefix(r, "DELETE") {
				t.Fatalf("container removed: %v", d.reqs)
			}
		}
	})
}

func TestRunImageRefusesBadInputBeforeAnyRequest(t *testing.T) {
	bad := []struct {
		ref  string
		spec RunSpec
	}{
		{"App", RunSpec{}},
		{"app:v1", RunSpec{Name: "../x"}},
		{"app:v1", RunSpec{Ports: []RunPort{{80, 0, "tcp"}}}},
		{"app:v1", RunSpec{Env: []RunEnv{{"A=B", "x"}}}},
		{"app:v1", RunSpec{Volumes: []RunVolume{{"data", "/a/../b", false}}}},
		{"app:v1", RunSpec{CPUs: 100}},
	}
	for _, tc := range bad {
		d := &runDocker{}
		if _, err := newRunClient(t, d).RunImage(context.Background(), tc.ref, tc.spec); !errors.Is(err, ErrBadName) || len(d.reqs) != 0 {
			t.Fatalf("%+v: %v %v", tc, err, d.reqs)
		}
	}
}

func TestRunSpecValidateBoundaries(t *testing.T) {
	ports := func(n int) []RunPort {
		out := make([]RunPort, n)
		for i := range out {
			out[i] = RunPort{80, 1000 + i, "tcp"}
		}
		return out
	}
	envs := func(n int) []RunEnv {
		out := make([]RunEnv, n)
		for i := range out {
			out[i] = RunEnv{"V" + strings.Repeat("a", i%5) + string(rune('a'+i/5)) + string(rune('a'+i%26)), "v"}
		}
		return out
	}
	vols := func(n int) []RunVolume {
		out := make([]RunVolume, n)
		for i := range out {
			out[i] = RunVolume{"data", "/d" + strings.Repeat("x", i), false}
		}
		return out
	}
	long := func(n int) string { return "/" + strings.Repeat("a", n-1) }
	tests := []struct {
		name string
		spec RunSpec
		ok   bool
	}{
		{"empty", RunSpec{}, true},
		{"name ok", RunSpec{Name: strings.Repeat("a", 128)}, true},
		{"name one char", RunSpec{Name: "a"}, false},
		{"name two chars", RunSpec{Name: "ab"}, true},
		{"name long", RunSpec{Name: strings.Repeat("a", 129)}, false},
		{"name slash", RunSpec{Name: "a/b"}, false},
		{"ports 20", RunSpec{Ports: ports(20)}, true},
		{"ports 21", RunSpec{Ports: ports(21)}, false},
		{"container port 0", RunSpec{Ports: []RunPort{{0, 1, "tcp"}}}, false},
		{"container port 65535", RunSpec{Ports: []RunPort{{65535, 65535, "tcp"}}}, true},
		{"container port 65536", RunSpec{Ports: []RunPort{{65536, 1, "tcp"}}}, false},
		{"host port 0", RunSpec{Ports: []RunPort{{1, 0, "tcp"}}}, false},
		{"host port 65536", RunSpec{Ports: []RunPort{{1, 65536, "tcp"}}}, false},
		{"protocol sctp", RunSpec{Ports: []RunPort{{1, 1, "sctp"}}}, false},
		{"protocol empty", RunSpec{Ports: []RunPort{{1, 1, ""}}}, false},
		{"duplicate host port", RunSpec{Ports: []RunPort{{1, 5, "tcp"}, {2, 5, "tcp"}}}, false},
		{"same host port other protocol", RunSpec{Ports: []RunPort{{1, 5, "tcp"}, {2, 5, "udp"}}}, true},
		{"restart no", RunSpec{RestartPolicy: "no"}, true},
		{"restart always", RunSpec{RestartPolicy: "always"}, true},
		{"restart bogus", RunSpec{RestartPolicy: "sometimes"}, false},
		{"retries on always", RunSpec{RestartPolicy: "always", MaxRetries: 1}, false},
		{"retries on default", RunSpec{MaxRetries: 1}, false},
		{"retries 10", RunSpec{RestartPolicy: "on-failure", MaxRetries: 10}, true},
		{"retries 11", RunSpec{RestartPolicy: "on-failure", MaxRetries: 11}, false},
		{"retries -1", RunSpec{RestartPolicy: "on-failure", MaxRetries: -1}, false},
		{"env 50", RunSpec{Env: envs(50)}, true},
		{"env 51", RunSpec{Env: envs(51)}, false},
		{"env name digit start", RunSpec{Env: []RunEnv{{"1A", ""}}}, false},
		{"env name dash", RunSpec{Env: []RunEnv{{"A-B", ""}}}, false},
		{"env name empty", RunSpec{Env: []RunEnv{{"", ""}}}, false},
		{"env name 128", RunSpec{Env: []RunEnv{{strings.Repeat("A", 128), ""}}}, true},
		{"env name 129", RunSpec{Env: []RunEnv{{strings.Repeat("A", 129), ""}}}, false},
		{"env duplicate", RunSpec{Env: []RunEnv{{"A", "1"}, {"A", "2"}}}, false},
		{"env value 4096", RunSpec{Env: []RunEnv{{"A", strings.Repeat("v", 4096)}}}, true},
		{"env value 4097", RunSpec{Env: []RunEnv{{"A", strings.Repeat("v", 4097)}}}, false},
		{"env value NUL", RunSpec{Env: []RunEnv{{"A", "a\x00b"}}}, false},
		{"env value LF", RunSpec{Env: []RunEnv{{"A", "a\nb"}}}, false},
		{"env value CR", RunSpec{Env: []RunEnv{{"A", "a\rb"}}}, false},
		{"env value bad utf8", RunSpec{Env: []RunEnv{{"A", "a\xffb"}}}, false},
		{"env value unicode", RunSpec{Env: []RunEnv{{"A", "héllo ✓ = x"}}}, true},
		{"volumes 10", RunSpec{Volumes: vols(10)}, true},
		{"volumes 11", RunSpec{Volumes: vols(11)}, false},
		{"volume name bad", RunSpec{Volumes: []RunVolume{{"/etc", "/d", false}}}, false},
		{"volume bind path", RunSpec{Volumes: []RunVolume{{"../x", "/d", false}}}, false},
		{"dest root", RunSpec{Volumes: []RunVolume{{"v", "/", false}}}, false},
		{"dest relative", RunSpec{Volumes: []RunVolume{{"v", "d", false}}}, false},
		{"dest dotdot", RunSpec{Volumes: []RunVolume{{"v", "/a/../b", false}}}, false},
		{"dest dot", RunSpec{Volumes: []RunVolume{{"v", "/a/./b", false}}}, false},
		{"dest trailing slash", RunSpec{Volumes: []RunVolume{{"v", "/a/", false}}}, false},
		{"dest double slash", RunSpec{Volumes: []RunVolume{{"v", "/a//b", false}}}, false},
		{"dest colon", RunSpec{Volumes: []RunVolume{{"v", "/a:ro", false}}}, false},
		{"dest NUL", RunSpec{Volumes: []RunVolume{{"v", "/a\x00", false}}}, false},
		{"dest newline", RunSpec{Volumes: []RunVolume{{"v", "/a\nb", false}}}, false},
		{"dest 255", RunSpec{Volumes: []RunVolume{{"v", long(255), false}}}, true},
		{"dest 256", RunSpec{Volumes: []RunVolume{{"v", long(256), false}}}, false},
		{"dest duplicate", RunSpec{Volumes: []RunVolume{{"v", "/a", false}, {"w", "/a", false}}}, false},
		{"memory 16", RunSpec{MemoryMiB: 16}, true},
		{"memory 15", RunSpec{MemoryMiB: 15}, false},
		{"memory max", RunSpec{MemoryMiB: 262144}, true},
		{"memory over", RunSpec{MemoryMiB: 262145}, false},
		{"memory negative", RunSpec{MemoryMiB: -1}, false},
		{"cpus 0.1", RunSpec{CPUs: 0.1}, true},
		{"cpus 0.09", RunSpec{CPUs: 0.09}, false},
		{"cpus 64", RunSpec{CPUs: 64}, true},
		{"cpus 64.1", RunSpec{CPUs: 64.1}, false},
		{"cpus negative", RunSpec{CPUs: -1}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.spec.Validate()
			if (f == nil) != tc.ok {
				t.Fatalf("fields = %v", f)
			}
			for _, msg := range f {
				for _, leak := range []string{"CANARY", "\x00"} {
					if strings.Contains(msg, leak) {
						t.Fatalf("message echoes request text: %q", msg)
					}
				}
			}
		})
	}
}
