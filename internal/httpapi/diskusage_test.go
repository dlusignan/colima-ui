package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/dlusignan/colima-ui/internal/dockerc"
	"github.com/dlusignan/colima-ui/internal/dockerc/dockerctest"
)

const (
	duUsage   = "/api/profiles/synthetic-a/docker/usage"
	duPrune   = "/api/profiles/synthetic-a/docker/build-cache/prune"
	duConfirm = `{"confirm":"delete-build-cache"}`
)

func newDUEnv() *volEnv {
	e := &volEnv{gate: &fakeGate{status: "Running"}, busy: &fakeBusy{}, fake: &dockerctest.Fake{}, audit: &recordingAudit{}}
	e.provider = &dockerctest.Provider{Client: e.fake}
	e.h = NewHandler(testPort, testToken, NewAPI(WithDiskUsage(e.gate, e.provider, e.busy, e.audit)), nil)
	return e
}

func p64(n int64) *int64 { return &n }

func TestDockerUsageAllCategories(t *testing.T) {
	e := newDUEnv()
	e.fake.DiskDetail = dockerc.DiskUsageDetail{
		Images:     dockerc.UsageCategory{TotalBytes: p64(900), ReclaimableBytes: p64(400), Count: 2},
		Containers: dockerc.UsageCategory{TotalBytes: p64(9223372036854775807), ReclaimableBytes: nil, Count: 7},
		Volumes:    dockerc.UsageCategory{TotalBytes: p64(0), ReclaimableBytes: p64(0), Count: 0},
		BuildCache: dockerc.UsageCategory{TotalBytes: nil, ReclaimableBytes: nil, Count: 3},
	}
	rec := e.do(t, "GET", duUsage, "")
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	got := strings.TrimSpace(rec.Body.String())
	want := `{"images":{"totalBytes":900,"reclaimableBytes":400,"count":2},` +
		`"containers":{"totalBytes":9223372036854775807,"reclaimableBytes":null,"count":7},` +
		`"volumes":{"totalBytes":0,"reclaimableBytes":0,"count":0},` +
		`"buildCache":{"totalBytes":null,"reclaimableBytes":null,"count":3}}`
	if got != want {
		t.Fatalf("body = %s\nwant   %s", got, want)
	}
	if c := e.fake.Calls(); len(c) != 1 || c[0].Method != "DiskUsageDetail" {
		t.Fatalf("calls = %+v", c)
	}
}

// The usage route reads: no busy check and no action log row, so a screen that
// asks for it leaves no trace and works while a start or stop job runs.
func TestDockerUsageIsAReadWithoutBusyCheckOrAuditRow(t *testing.T) {
	e := newDUEnv()
	*e.busy = fakeBusy{id: "j_1"}
	for i := 0; i < 3; i++ {
		if rec := e.do(t, "GET", duUsage, ""); rec.Code != 200 {
			t.Fatalf("busy profile: %d %s", rec.Code, rec.Body.String())
		}
	}
	if rows := e.audit.Rows(); len(rows) != 0 {
		t.Fatalf("rows = %+v", rows)
	}
	e.fake.FailWith("DiskUsageDetail", dockerc.ErrDockerUnavailable)
	wantErr(t, e.do(t, "GET", duUsage, ""), 502, "docker_unavailable")
	if rows := e.audit.Rows(); len(rows) != 0 {
		t.Fatalf("rows after failure = %+v", rows)
	}
}

func TestDockerUsageErrors(t *testing.T) {
	secret := "/home/user/.colima/synthetic"
	for _, tc := range []struct {
		name   string
		setup  func(*volEnv)
		status int
		code   string
	}{
		{"unknown profile", func(e *volEnv) { e.gate.err = ErrProfileNotFound }, 404, "profile_not_found"},
		{"malformed profile", func(e *volEnv) { e.gate.err = ErrInvalidProfileName }, 404, "profile_not_found"},
		{"stopped", func(e *volEnv) { e.gate.status = "Stopped" }, 409, "invalid_state"},
		{"broken", func(e *volEnv) { e.gate.status = "Broken" }, 409, "invalid_state"},
		{"vm stopped under us", func(e *volEnv) { e.fake.FailWith("DiskUsageDetail", dockerc.ErrVMNotRunning) }, 409, "invalid_state"},
		{"provider says stopped", func(e *volEnv) { e.provider.Err = dockerc.ErrVMNotRunning }, 409, "invalid_state"},
		{"not docker", func(e *volEnv) { e.provider.Err = dockerc.ErrRuntimeNotDocker }, 409, "invalid_state"},
		{"socket down", func(e *volEnv) {
			e.fake.FailWith("DiskUsageDetail", fmt.Errorf("%w %s", dockerc.ErrDockerUnavailable, secret))
		}, 502, "docker_unavailable"},
		{"daemon", func(e *volEnv) { e.fake.FailWith("DiskUsageDetail", fmt.Errorf("%w %s", dockerc.ErrDaemon, secret)) }, 502, "docker_unavailable"},
		{"timeout", func(e *volEnv) { e.fake.FailWith("DiskUsageDetail", fmt.Errorf("x: %w", context.DeadlineExceeded)) }, 502, "docker_unavailable"},
	} {
		e := newDUEnv()
		tc.setup(e)
		rec := e.do(t, "GET", duUsage, "")
		wantErr(t, rec, tc.status, tc.code)
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("%s: daemon text leaked", tc.name)
		}
		if len(e.audit.Rows()) != 0 {
			t.Errorf("%s: audit row for a read", tc.name)
		}
	}
	// A GET with a body is refused like the other reads.
	e := newDUEnv()
	wantErr(t, e.do(t, "GET", duUsage, `{"x":1}`), 400, "bad_request")
	noDockerCall(t, e)
}

func TestDockerUsageMethodsAndAuth(t *testing.T) {
	e := newDUEnv()
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		wantErr(t, e.do(t, m, duUsage, ""), 405, "method_not_allowed")
	}
	for _, m := range []string{"GET", "PUT", "DELETE", "PATCH"} {
		wantErr(t, e.do(t, m, duPrune, ""), 405, "method_not_allowed")
	}
	for _, r := range [][2]string{{"GET", duUsage}, {"POST", duPrune}} {
		req := httptest.NewRequest(r[0], r[1], strings.NewReader(duConfirm))
		req.Host = goodHost
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s no token: %d", r[1], rec.Code)
		}
	}
	noDockerCall(t, e)
}

func TestBuildCachePruneSuccess(t *testing.T) {
	e := newDUEnv()
	n, size := 4, int64(1<<20)
	e.fake.BuildCachePrune = dockerc.BuildCachePruneResult{RemovedCount: &n, ReclaimedBytes: &size, Complete: true}
	rec := e.do(t, "POST", duPrune, duConfirm)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"removedCount":4,"reclaimedBytes":1048576,"resultComplete":true}` {
		t.Fatalf("body = %s", got)
	}
	if c := e.fake.Calls(); len(c) != 1 || c[0].Method != "PruneBuildCache" || len(c[0].Args) != 0 {
		t.Fatalf("calls = %+v", c)
	}
	rows := e.audit.Rows()
	if len(rows) != 1 || rows[0].Action != "docker.buildcache.prune" || rows[0].Outcome != "success" ||
		rows[0].Profile != "synthetic-a" || rows[0].Detail == nil || *rows[0].Detail != "removed=4" {
		t.Fatalf("rows = %+v", rows)
	}
}

// The prune ran but Docker's answer was unreadable: success with null figures.
func TestBuildCachePruneUnknownResultIsSuccess(t *testing.T) {
	e := newDUEnv()
	rec := e.do(t, "POST", duPrune, duConfirm)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"removedCount":null,"reclaimedBytes":null,"resultComplete":false}` {
		t.Fatalf("body = %s", got)
	}
	if rows := e.audit.Rows(); len(rows) != 1 || rows[0].Outcome != "success" || *rows[0].Detail != "removed=unknown" {
		t.Fatalf("rows = %+v", rows)
	}
	// Count known, bytes unknown.
	n := 2
	e.fake.BuildCachePrune = dockerc.BuildCachePruneResult{RemovedCount: &n}
	m := decodeMap(t, e.do(t, "POST", duPrune, duConfirm))
	if m["removedCount"] != float64(2) || m["reclaimedBytes"] != nil || m["resultComplete"] != false {
		t.Fatalf("body = %v", m)
	}
}

func TestBuildCachePruneDockerErrors(t *testing.T) {
	secret := "/home/user/.colima/synthetic"
	for _, tc := range []struct {
		name    string
		err     error
		status  int
		code    string
		removed string
	}{
		{"refused", dockerc.ErrConflict, 409, "conflict", "0"},
		{"docker down", fmt.Errorf("%w %s", dockerc.ErrDockerUnavailable, secret), 502, "docker_unavailable", "unknown"},
		{"daemon", fmt.Errorf("%w %s", dockerc.ErrDaemon, secret), 502, "docker_unavailable", "unknown"},
		{"timeout", context.DeadlineExceeded, 502, "docker_unavailable", "unknown"},
		{"not docker", dockerc.ErrRuntimeNotDocker, 409, "invalid_state", "0"},
		{"vm stopped", dockerc.ErrVMNotRunning, 409, "invalid_state", "0"},
	} {
		e := newDUEnv()
		e.fake.FailWith("PruneBuildCache", tc.err)
		rec := e.do(t, "POST", duPrune, duConfirm)
		wantErr(t, rec, tc.status, tc.code)
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("%s: daemon text leaked", tc.name)
		}
		rows := e.audit.Rows()
		if len(rows) != 1 || rows[0].Action != "docker.buildcache.prune" || rows[0].Outcome != "failed" || *rows[0].Detail != "removed="+tc.removed {
			t.Errorf("%s: rows = %+v", tc.name, rows)
		}
	}
}

func TestBuildCachePruneNeedsTheConfirmation(t *testing.T) {
	for name, body := range map[string]string{
		"empty": ``, "spaces": "  \n", "empty object": `{}`, "null confirm": `{"confirm":null}`,
		"empty string": `{"confirm":""}`, "wrong string": `{"confirm":"yes"}`, "wrong case": `{"confirm":"DELETE-BUILD-CACHE"}`,
		"mixed case":     `{"confirm":"Delete-Build-Cache"}`,
		"trailing space": `{"confirm":"delete-build-cache "}`, "leading space": `{"confirm":" delete-build-cache"}`,
		"newline": `{"confirm":"delete-build-cache\n"}`, "tab": `{"confirm":"\tdelete-build-cache"}`, "true": `{"confirm":"true"}`,
		"prefix": `{"confirm":"delete-build"}`, "suffix": `{"confirm":"delete-build-cache-now"}`,
		"volume text": `{"confirm":"delete-unused-volumes"}`, "image text": `{"confirm":"delete-unused-images"}`,
		"container text": `{"confirm":"delete-stopped-containers"}`, "network text": `{"confirm":"delete-unused-networks"}`,
		"zero width": "{\"confirm\":\"delete-build-cache\u200b\"}", "escaped zero width": `{"confirm":"delete-build-cache\u200b"}`,
		"escaped nul": `{"confirm":"delete-build-cache\u0000"}`,
	} {
		e := newDUEnv()
		rec := e.do(t, "POST", duPrune, body)
		wantErr(t, rec, 422, "invalid_request")
		d := decodeMap(t, rec)["error"].(map[string]any)["details"].(map[string]any)
		if f, _ := d["fields"].(map[string]any); len(f) != 1 || f["confirm"] == nil {
			t.Fatalf("%s: details = %v", name, d)
		}
		noDockerCall(t, e)
		if len(e.audit.Rows()) != 0 {
			t.Fatalf("%s: the log was reached", name)
		}
	}
	for name, body := range map[string]string{
		"extra key":  `{"confirm":"delete-build-cache","all":false}`,
		"filters":    `{"confirm":"delete-build-cache","filters":{"until":["1h"]}}`,
		"keep":       `{"confirm":"delete-build-cache","keep-storage":0}`,
		"only extra": `{"filters":{}}`, "wrong case key": `{"Confirm":"delete-build-cache"}`,
		"duplicate":         `{"confirm":"x","confirm":"delete-build-cache"}`,
		"duplicate reverse": `{"confirm":"delete-build-cache","confirm":"x"}`,
		"same twice":        `{"confirm":"delete-build-cache","confirm":"delete-build-cache"}`,
		"escaped duplicate": `{"confirm":"x","\u0063onfirm":"delete-build-cache"}`,
		"escaped key only":  `{"\u0043onfirm":"delete-build-cache"}`,
		"not an object":     `"delete-build-cache"`,
		"array":             `[]`, "array of object": `[` + duConfirm + `]`, "null": `null`, "garbage": `x`,
		"wrong type": `{"confirm":1}`, "bool": `{"confirm":true}`, "object": `{"confirm":{}}`, "list": `{"confirm":["delete-build-cache"]}`,
		"trailing data": duConfirm + ` {}`, "trailing garbage": duConfirm + `x`, "two objects": duConfirm + duConfirm,
		"oversize":              `{"confirm":"` + strings.Repeat("a", 2000) + `"}`,
		"oversize valid prefix": duConfirm + strings.Repeat(" ", 2000) + `x`,
	} {
		e := newDUEnv()
		wantErr(t, e.do(t, "POST", duPrune, body), 400, "bad_request")
		noDockerCall(t, e)
		if len(e.audit.Rows()) != 0 {
			t.Fatalf("%s: the log was reached", name)
		}
	}
	// The exact text works, with surrounding whitespace around the JSON only.
	e := newDUEnv()
	if rec := e.do(t, "POST", duPrune, " \n"+duConfirm+"\n "); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	// Query parameters never reach Docker: the client takes no arguments.
	e = newDUEnv()
	if rec := e.do(t, "POST", duPrune+"?all=0&filters=%7B%7D&keep-storage=1", duConfirm); rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	if c := e.fake.Calls(); len(c) != 1 || len(c[0].Args) != 0 {
		t.Fatalf("calls = %+v", c)
	}
}

func TestBuildCachePruneGateAndBusy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(*volEnv)
		status int
		code   string
	}{
		{"unknown profile", func(e *volEnv) { e.gate.err = ErrProfileNotFound }, 404, "profile_not_found"},
		{"malformed profile", func(e *volEnv) { e.gate.err = ErrInvalidProfileName }, 404, "profile_not_found"},
		{"stopped", func(e *volEnv) { e.gate.status = "Stopped" }, 409, "invalid_state"},
		{"busy", func(e *volEnv) { *e.busy = fakeBusy{id: "j_1"} }, 409, "profile_busy"},
	} {
		e := newDUEnv()
		tc.setup(e)
		wantErr(t, e.do(t, "POST", duPrune, duConfirm), tc.status, tc.code)
		noDockerCall(t, e)
		if len(e.audit.Rows()) != 0 {
			t.Fatalf("%s: row for a refused request", tc.name)
		}
	}
}

// The gate decides whether a profile name is acceptable; a name it refuses
// never reaches the Docker provider, whatever the route.
func TestDiskUsageHostileProfileNamesNeverReachDocker(t *testing.T) {
	valid := regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	for _, p := range []string{"%2e%2e", "a%2Fb", "a%0Ab", "a%00b", "a%20b", "a%5Cb", "a%3Fb", "a%23b", "..%2f..%2fetc", "a;b", "a%24%28id%29"} {
		for _, route := range []struct{ method, tail, body string }{
			{"GET", "/docker/usage", ""},
			{"POST", "/docker/build-cache/prune", duConfirm},
		} {
			e := newDUEnv()
			e.h = NewHandler(testPort, testToken, NewAPI(WithDiskUsage(refusingGate{valid}, e.provider, e.busy, e.audit)), nil)
			rec := e.do(t, route.method, "/api/profiles/"+p+route.tail, route.body)
			if rec.Code != 404 && rec.Code != 301 && rec.Code != 307 {
				t.Errorf("%s %s: %d %s", route.method, p, rec.Code, rec.Body.String())
			}
			noDockerCall(t, e)
			if len(e.audit.Rows()) != 0 {
				t.Errorf("%s %s reached the log", route.method, p)
			}
		}
	}
}

type refusingGate struct{ valid *regexp.Regexp }

func (g refusingGate) ProfileStatus(_ context.Context, name string) (string, error) {
	if !g.valid.MatchString(name) || name == "." || name == ".." || strings.Contains(name, "..") {
		return "", ErrInvalidProfileName
	}
	return "Running", nil
}
