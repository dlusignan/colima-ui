package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

const (
	crPrune   = caBase + "prune"
	crConfirm = `{"confirm":"delete-stopped-containers"}`
)

func TestContainerRemoveSuccess(t *testing.T) {
	e := newCAEnv()
	rec := e.do(t, "POST", caBase+caID64+"/remove", "")
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"removed":true}` {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if c := e.fake.CallsTo("RemoveContainer"); len(c) != 1 || c[0].Args[0] != caID64 || len(e.fake.Calls()) != 1 {
		t.Fatalf("calls = %+v", e.fake.Calls())
	}
	rows := e.audit.Rows()
	if len(rows) != 1 || rows[0].Action != "docker.container.remove" || rows[0].Outcome != "success" || *rows[0].Detail != caID12+" removed=true" {
		t.Fatalf("rows = %+v", rows)
	}
	if e.audit.ctxErrs[0] != nil {
		t.Fatal("audit ran on a dead context")
	}
}

func TestContainerRemoveDockerErrors(t *testing.T) {
	secret := "/home/user/.colima/synthetic"
	for _, tc := range []struct {
		name    string
		err     error
		status  int
		code    string
		removed string
	}{
		{"unknown", dockerc.ErrObjectNotFound, 404, "not_found", "false"},
		{"running or paused", fmt.Errorf("%w %s", dockerc.ErrConflict, secret), 409, "conflict", "false"},
		{"docker down", dockerc.ErrDockerUnavailable, 502, "docker_unavailable", "unknown"},
		{"daemon", fmt.Errorf("%w %s", dockerc.ErrDaemon, secret), 502, "docker_unavailable", "unknown"},
		{"timeout", fmt.Errorf("x: %w", context.DeadlineExceeded), 502, "docker_unavailable", "unknown"},
		{"vm stopped under us", dockerc.ErrVMNotRunning, 409, "invalid_state", "false"},
		{"not docker", dockerc.ErrRuntimeNotDocker, 409, "invalid_state", "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newCAEnv()
			e.fake.FailWith("RemoveContainer", tc.err)
			rec := e.do(t, "POST", caBase+caID64+"/remove", "")
			wantErr(t, rec, tc.status, tc.code)
			if strings.Contains(rec.Body.String(), secret) || strings.Contains(rec.Body.String(), `"removed"`) {
				t.Fatalf("leak or success body: %s", rec.Body.String())
			}
			rows := e.audit.Rows()
			if len(rows) != 1 || rows[0].Action != "docker.container.remove" || rows[0].Outcome != "failed" || *rows[0].Detail != caID12+" removed="+tc.removed {
				t.Fatalf("rows = %+v", rows)
			}
			if tc.code == "conflict" {
				if m := decodeMap(t, rec)["error"].(map[string]any)["message"]; m != containerConflictMessage {
					t.Fatalf("message = %v", m)
				}
			}
		})
	}
}

func TestContainerRemoveGateBusyAndBody(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(*volEnv)
		body   string
		status int
		code   string
	}{
		{"unknown profile", func(e *volEnv) { e.gate.err = ErrProfileNotFound }, "", 404, "profile_not_found"},
		{"stopped", func(e *volEnv) { e.gate.status = "Stopped" }, "", 409, "invalid_state"},
		{"busy", func(e *volEnv) { *e.busy = fakeBusy{id: "j_1"} }, "", 409, "profile_busy"},
		{"object body", nil, `{}`, 400, "bad_request"},
		{"force body", nil, `{"force":true}`, 400, "bad_request"},
		{"volumes body", nil, `{"v":true}`, 400, "bad_request"},
		{"null body", nil, `null`, 400, "bad_request"},
		{"garbage", nil, `x`, 400, "bad_request"},
		{"oversize", nil, strings.Repeat("a", 5000), 400, "bad_request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newCAEnv()
			if tc.setup != nil {
				tc.setup(e)
			}
			wantErr(t, e.do(t, "POST", caBase+caID64+"/remove", tc.body), tc.status, tc.code)
			noDockerCall(t, e)
			if len(e.audit.Rows()) != 0 {
				t.Fatal("row for a refused request")
			}
		})
	}
	// Query parameters are ignored: they never reach Docker.
	e := newCAEnv()
	if rec := e.do(t, "POST", caBase+caID64+"/remove?force=1&v=1", ""); rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	if c := e.fake.Calls(); len(c) != 1 || len(c[0].Args) != 1 {
		t.Fatalf("calls = %+v", c)
	}
}

func TestContainerRemoveHostileIDs(t *testing.T) {
	ids := []string{
		"web", "synthetic-web", "0123456789a", caID12, caID64[:63], caID64 + "0", strings.ToUpper(caID64),
		caID64[:63] + "g", "%2e%2e", "0123456789a%2fb", caID64[:62] + "%2f", caID64[:60] + "%3fx",
		caID64[:63] + "%23", caID64[:63] + "%00", caID64[:63] + "%0a", caID64[:61] + "%e2%80%8b",
		caID64[:61] + "%e2%80%ae", "%ff", "%", caID64[:63] + "%5c", "sha256:" + caID64, "prune",
	}
	for _, id := range ids {
		if _, err := url.ParseRequestURI(caBase + id + "/remove"); err != nil {
			continue
		}
		e := newCAEnv()
		rec := e.do(t, "POST", caBase+id+"/remove", "")
		if rec.Code != 422 {
			t.Errorf("%q: %d %s", id, rec.Code, rec.Body.String())
		}
		noDockerCall(t, e)
		if len(e.audit.Rows()) != 0 {
			t.Errorf("%q: audit row for a hostile id", id)
		}
		if dec, err := url.PathUnescape(id); err == nil && len(dec) > 3 && strings.Contains(rec.Body.String(), dec) {
			t.Errorf("%q echoed: %s", id, rec.Body.String())
		}
	}
}

func TestContainerRemoveMethodsAndAuth(t *testing.T) {
	e := newCAEnv()
	for _, m := range []string{"GET", "PUT", "DELETE", "PATCH"} {
		wantErr(t, e.do(t, m, caBase+caID64+"/remove", ""), 405, "method_not_allowed")
	}
	for _, p := range []string{caBase + caID64 + "/remove", crPrune} {
		req := httptest.NewRequest("POST", p, strings.NewReader(crConfirm))
		req.Host = goodHost
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s no token: %d", p, rec.Code)
		}
	}
	noDockerCall(t, e)
}

func TestContainerPruneSuccess(t *testing.T) {
	e := newCAEnv()
	n, size := 2, int64(1024)
	e.fake.ContainerPrune = dockerc.ContainerPruneResult{Removed: []string{"aaaaaaaaaaaa", "bbbbbbbbbbbb"}, RemovedCount: &n, ReclaimedBytes: &size, Complete: true}
	rec := e.do(t, "POST", crPrune, crConfirm)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	m := decodeMap(t, rec)
	if len(m) != 5 || len(m["removed"].([]any)) != 2 || m["removedCount"] != float64(2) || m["truncated"] != false ||
		m["reclaimedBytes"] != float64(1024) || m["resultComplete"] != true {
		t.Fatalf("body = %v", m)
	}
	if c := e.fake.Calls(); len(c) != 1 || c[0].Method != "PruneContainers" || len(c[0].Args) != 0 {
		t.Fatalf("calls = %+v", c)
	}
	e.fake.ContainerPrune = dockerc.ContainerPruneResult{Complete: true, RemovedCount: new(int), ReclaimedBytes: new(int64)}
	rec = e.do(t, "POST", crPrune, " "+crConfirm+"\n")
	if !strings.Contains(rec.Body.String(), `"removed":[]`) {
		t.Fatalf("body = %s", rec.Body.String())
	}
	rows := e.audit.Rows()
	if len(rows) != 2 || rows[0].Action != "docker.container.prune" || rows[0].Outcome != "success" || *rows[0].Detail != "removed=2" || *rows[1].Detail != "removed=0" {
		t.Fatalf("rows = %+v", rows)
	}
}

// A prune whose answer Docker sent unreadable already deleted the containers:
// the route says success with unknown figures, and so does the log row.
func TestContainerPruneUnknownResultIsSuccess(t *testing.T) {
	e := newCAEnv()
	e.fake.ContainerPrune = dockerc.ContainerPruneResult{Removed: []string{}}
	rec := e.do(t, "POST", crPrune, crConfirm)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	m := decodeMap(t, rec)
	if m["removedCount"] != nil || m["reclaimedBytes"] != nil || m["resultComplete"] != false || len(m["removed"].([]any)) != 0 {
		t.Fatalf("body = %v", m)
	}
	if rows := e.audit.Rows(); len(rows) != 1 || rows[0].Outcome != "success" || *rows[0].Detail != "removed=unknown" {
		t.Fatalf("rows = %+v", rows)
	}
	n := 1500
	e.fake.ContainerPrune = dockerc.ContainerPruneResult{Removed: []string{"aaaaaaaaaaaa"}, RemovedCount: &n, Truncated: true}
	m = decodeMap(t, e.do(t, "POST", crPrune, crConfirm))
	if m["truncated"] != true || m["removedCount"] != float64(1500) {
		t.Fatalf("body = %v", m)
	}
}

func TestContainerPruneDockerErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		status  int
		code    string
		removed string
	}{
		{"refused", dockerc.ErrConflict, 409, "conflict", "0"},
		{"docker down", dockerc.ErrDockerUnavailable, 502, "docker_unavailable", "unknown"},
		{"daemon", dockerc.ErrDaemon, 502, "docker_unavailable", "unknown"},
		{"timeout", context.DeadlineExceeded, 502, "docker_unavailable", "unknown"},
		{"not docker", dockerc.ErrRuntimeNotDocker, 409, "invalid_state", "0"},
	} {
		e := newCAEnv()
		e.fake.FailWith("PruneContainers", tc.err)
		wantErr(t, e.do(t, "POST", crPrune, crConfirm), tc.status, tc.code)
		rows := e.audit.Rows()
		if len(rows) != 1 || rows[0].Outcome != "failed" || *rows[0].Detail != "removed="+tc.removed {
			t.Errorf("%s: rows = %+v", tc.name, rows)
		}
	}
}

func TestContainerPruneNeedsTheConfirmation(t *testing.T) {
	for name, body := range map[string]string{
		"empty": ``, "spaces": "  \n", "empty object": `{}`, "null confirm": `{"confirm":null}`,
		"empty string": `{"confirm":""}`, "wrong string": `{"confirm":"yes"}`, "wrong case": `{"confirm":"DELETE-STOPPED-CONTAINERS"}`,
		"trailing space": `{"confirm":"delete-stopped-containers "}`, "leading space": `{"confirm":" delete-stopped-containers"}`,
		"newline": `{"confirm":"delete-stopped-containers\n"}`, "true": `{"confirm":"true"}`,
		"volume text": `{"confirm":"delete-unused-volumes"}`, "image text": `{"confirm":"delete-unused-images"}`,
		"zero width": `{"confirm":"delete-stopped-containers​"}`,
	} {
		e := newCAEnv()
		rec := e.do(t, "POST", crPrune, body)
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
		"extra key":  `{"confirm":"delete-stopped-containers","filters":{"label":["a"]}}`,
		"only extra": `{"filters":{}}`, "wrong case key": `{"Confirm":"delete-stopped-containers"}`,
		"duplicate":         `{"confirm":"x","confirm":"delete-stopped-containers"}`,
		"duplicate reverse": `{"confirm":"delete-stopped-containers","confirm":"x"}`,
		"same twice":        `{"confirm":"delete-stopped-containers","confirm":"delete-stopped-containers"}`,
		"escaped duplicate": `{"confirm":"x","\u0063onfirm":"delete-stopped-containers"}`,
		"escaped key only":  `{"\u0043onfirm":"delete-stopped-containers"}`,
		"not an object":     `"delete-stopped-containers"`,
		"array":             `[]`, "array of object": `[` + crConfirm + `]`, "null": `null`, "garbage": `x`,
		"wrong type": `{"confirm":1}`, "bool": `{"confirm":true}`, "object": `{"confirm":{}}`, "list": `{"confirm":["delete-stopped-containers"]}`,
		"trailing data": crConfirm + ` {}`, "trailing garbage": crConfirm + `x`, "two objects": crConfirm + crConfirm,
		"oversize":              `{"confirm":"` + strings.Repeat("a", 2000) + `"}`,
		"oversize valid prefix": crConfirm + strings.Repeat(" ", 2000) + `x`,
	} {
		e := newCAEnv()
		wantErr(t, e.do(t, "POST", crPrune, body), 400, "bad_request")
		noDockerCall(t, e)
		if len(e.audit.Rows()) != 0 {
			t.Fatalf("%s: the log was reached", name)
		}
	}
	// Query parameters never reach Docker.
	e := newCAEnv()
	if rec := e.do(t, "POST", crPrune+"?filters=%7B%7D&all=1", crConfirm); rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	if c := e.fake.Calls(); len(c) != 1 || len(c[0].Args) != 0 {
		t.Fatalf("calls = %+v", c)
	}
}

func TestContainerPruneGateAndBusy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(*volEnv)
		status int
		code   string
	}{
		{"unknown profile", func(e *volEnv) { e.gate.err = ErrProfileNotFound }, 404, "profile_not_found"},
		{"stopped", func(e *volEnv) { e.gate.status = "Stopped" }, 409, "invalid_state"},
		{"busy", func(e *volEnv) { *e.busy = fakeBusy{id: "j_1"} }, 409, "profile_busy"},
	} {
		e := newCAEnv()
		tc.setup(e)
		wantErr(t, e.do(t, "POST", crPrune, crConfirm), tc.status, tc.code)
		noDockerCall(t, e)
		if len(e.audit.Rows()) != 0 {
			t.Fatalf("%s: row for a refused request", tc.name)
		}
	}
}

// GET on the prune path is the inspect route with the id "prune": a 422, never
// a prune.
func TestContainerPruneIsPostOnly(t *testing.T) {
	e := newCAEnv()
	wantErr(t, e.do(t, "GET", crPrune, ""), 422, "invalid_request")
	for _, m := range []string{"PUT", "DELETE", "PATCH"} {
		wantErr(t, e.do(t, m, crPrune, crConfirm), 405, "method_not_allowed")
	}
	noDockerCall(t, e)
}

// A failed state read sent no DELETE: the row says removed=false, and the
// answer is still the one of the cause.
func TestContainerRemoveStateReadFailureLogsRemovedFalse(t *testing.T) {
	for _, cause := range []error{dockerc.ErrDockerUnavailable, context.DeadlineExceeded, dockerc.ErrObjectNotFound} {
		e := newCAEnv()
		e.fake.FailWith("RemoveContainer", &dockerc.StateCheckError{Err: cause})
		rec := e.do(t, "POST", caBase+caID64+"/remove", "")
		if rec.Code != 502 && rec.Code != 404 {
			t.Fatalf("%v: %d", cause, rec.Code)
		}
		rows := e.audit.Rows()
		if len(rows) != 1 || rows[0].Outcome != "failed" || *rows[0].Detail != caID12+" removed=false" {
			t.Fatalf("%v: rows = %+v", cause, rows)
		}
	}
}
