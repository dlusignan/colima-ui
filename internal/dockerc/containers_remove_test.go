package dockerc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// rmDocker is a fake engine for RemoveContainer: it answers the inspect read
// with the given state and the DELETE with deleteCode, and records every request.
type rmDocker struct {
	mu         sync.Mutex
	reqs       []string
	state      string
	inspect    int // inspect status, 0 = 200
	deleteCode int
}

func (d *rmDocker) requests() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string{}, d.reqs...)
}

func (d *rmDocker) client(t *testing.T) *httpClient {
	t.Helper()
	return newHTTPClient(startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		d.mu.Lock()
		d.reqs = append(d.reqs, r.Method+" "+r.URL.EscapedPath()+"?"+r.URL.RawQuery)
		d.mu.Unlock()
		switch r.Method {
		case "GET":
			if d.inspect != 0 {
				w.WriteHeader(d.inspect)
				return
			}
			fmt.Fprintf(w, `{"Id":%q,"Name":"/synthetic-web","State":{"Status":%q}}`, synthID64, d.state)
		case "DELETE":
			w.WriteHeader(d.deleteCode)
			io.WriteString(w, `{"message":"secret /home/user/.colima/synthetic"}`)
		default:
			w.WriteHeader(500)
		}
	})))
}

func TestRemoveContainerSendsNoForceNoVolumesNoLink(t *testing.T) {
	d := &rmDocker{state: "exited", deleteCode: 204}
	if err := d.client(t).RemoveContainer(context.Background(), synthID64); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"GET /v1.41/containers/" + synthID64 + "/json?",
		"DELETE /v1.41/containers/" + synthID64 + "?force=0&link=0&v=0",
	}
	if got := d.requests(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("requests = %v", got)
	}
}

func TestRemoveContainerAllowsOnlyStoppedStates(t *testing.T) {
	for state, ok := range map[string]bool{
		"created": true, "exited": true, "dead": true,
		"running": false, "paused": false, "restarting": false, "removing": false, "": false, "unknown": false, "RUNNING": false,
		"exited\n": false,
	} {
		d := &rmDocker{state: state, deleteCode: 204}
		err := d.client(t).RemoveContainer(context.Background(), synthID64)
		reqs := d.requests()
		if ok {
			if err != nil || len(reqs) != 2 {
				t.Errorf("%q: err=%v reqs=%v", state, err, reqs)
			}
			continue
		}
		if !errors.Is(err, ErrConflict) {
			t.Errorf("%q: err = %v", state, err)
		}
		for _, r := range reqs {
			if strings.HasPrefix(r, "DELETE") {
				t.Errorf("%q: a DELETE was sent: %v", state, reqs)
			}
		}
	}
}

func TestRemoveContainerStatusMapping(t *testing.T) {
	for _, tc := range []struct {
		inspect, del int
		want         error
	}{
		{404, 0, ErrObjectNotFound},    // unknown id
		{500, 0, ErrDockerUnavailable}, // cannot read the state: fail closed, no DELETE
		{0, 404, ErrObjectNotFound},    // vanished after the check
		{0, 409, ErrConflict},          // started after the check, or removal in progress
		{0, 403, ErrConflict},
		{0, 400, ErrInvalidRequest},
		{0, 500, ErrDaemon},
		{0, 200, ErrDaemon}, // not what Docker documents
	} {
		d := &rmDocker{state: "exited", inspect: tc.inspect, deleteCode: tc.del}
		err := d.client(t).RemoveContainer(context.Background(), synthID64)
		if !errors.Is(err, tc.want) {
			t.Errorf("%+v: err = %v", tc, err)
			continue
		}
		if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "/home") {
			t.Errorf("%+v: error carries daemon text: %v", tc, err)
		}
		if tc.inspect != 0 {
			for _, r := range d.requests() {
				if strings.HasPrefix(r, "DELETE") {
					t.Errorf("%+v: DELETE after a failed state read", tc)
				}
			}
		}
	}
}

func TestRemoveContainerRefusesHostileIDsBeforeTheSocket(t *testing.T) {
	var n atomic.Int32
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		w.WriteHeader(204)
	}))
	c := newHTTPClient(sock)
	for _, id := range hostileContainerIDs {
		if err := c.RemoveContainer(context.Background(), id); !errors.Is(err, ErrBadName) {
			t.Errorf("remove %q: %v", id, err)
		}
	}
	if n.Load() != 0 {
		t.Fatalf("%d requests reached the socket", n.Load())
	}
}

func TestRemoveContainerUnreachableDocker(t *testing.T) {
	c := newHTTPClient(t.TempDir() + "/missing.sock")
	if err := c.RemoveContainer(context.Background(), synthID64); !errors.Is(err, ErrDockerUnavailable) {
		t.Fatal(err)
	}
	if _, err := c.PruneContainers(context.Background()); !errors.Is(err, ErrDockerUnavailable) {
		t.Fatal(err)
	}
}

func pruneContainers(t *testing.T, code int, body string) (ContainerPruneResult, []string, error) {
	t.Helper()
	var mu sync.Mutex
	var reqs []string
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, r.Method+" "+r.URL.EscapedPath()+"?"+r.URL.RawQuery+" body="+string(b))
		mu.Unlock()
		w.WriteHeader(code)
		io.WriteString(w, body)
	}))
	res, err := newHTTPClient(sock).PruneContainers(context.Background())
	return res, reqs, err
}

func id64(i int) string { return fmt.Sprintf("%012x%052x", i+1, 0) }

func TestPruneContainersSendsNoFiltersAndCleansIDs(t *testing.T) {
	res, reqs, err := pruneContainers(t, 200,
		`{"ContainersDeleted":["`+id64(2)+`","`+id64(1)+`","synthetic-web","../evil","`+strings.ToUpper(id64(11))+`"],"SpaceReclaimed":-5}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 1 || reqs[0] != "POST /v1.41/containers/prune? body=" {
		t.Fatalf("requests = %v", reqs)
	}
	// Three of the five entries are not valid ids: they are not listed, and the
	// result says the list is short.
	if strings.Join(res.Removed, ",") != id64(1)[:12]+","+id64(2)[:12] || *res.RemovedCount != 5 || !res.Truncated ||
		*res.ReclaimedBytes != 0 || !res.Complete {
		t.Fatalf("result = %+v", res)
	}
	res, _, _ = pruneContainers(t, 200, `{"ContainersDeleted":null,"SpaceReclaimed":7}`)
	if res.Removed == nil || len(res.Removed) != 0 || *res.RemovedCount != 0 || res.Truncated || *res.ReclaimedBytes != 7 || !res.Complete {
		t.Fatalf("result = %+v", res)
	}
}

func TestPruneContainersCapsTheListAndSaysSo(t *testing.T) {
	var ids []string
	for i := 0; i < maxPrunedNames+5; i++ {
		ids = append(ids, id64(i))
	}
	j, _ := json.Marshal(map[string]any{"ContainersDeleted": ids, "SpaceReclaimed": 1})
	res, _, err := pruneContainers(t, 200, string(j))
	if err != nil || len(res.Removed) != maxPrunedNames || *res.RemovedCount != maxPrunedNames+5 || !res.Truncated {
		t.Fatalf("err = %v, %d ids, count %v, truncated %v", err, len(res.Removed), res.RemovedCount, res.Truncated)
	}
}

// After a 200 the containers are gone: an unreadable answer is a success with
// an unknown result, never an error.
func TestPruneContainersUnreadableAnswerAfter200IsSuccess(t *testing.T) {
	for name, body := range map[string]string{
		"not json":       `not json`,
		"truncated json": `{"ContainersDeleted":["a"`,
		"wrong type":     `{"ContainersDeleted":[1,2]}`,
		"empty body":     ``,
		"ids not array":  `{"ContainersDeleted":"a"}`,
	} {
		res, _, err := pruneContainers(t, 200, body)
		if err != nil {
			t.Errorf("%s: err = %v", name, err)
			continue
		}
		if res.Complete || res.RemovedCount != nil || res.ReclaimedBytes != nil || len(res.Removed) != 0 || res.Removed == nil {
			t.Errorf("%s: result = %+v", name, res)
		}
	}
	// Oversize answer.
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"ContainersDeleted":["`+strings.Repeat("a", 200)+`"]}`)
	}))
	c := newHTTPClient(sock)
	c.maxBody = 50
	res, err := c.PruneContainers(context.Background())
	if err != nil || res.Complete || res.RemovedCount != nil {
		t.Fatalf("oversize: %v %+v", err, res)
	}
}

// The connection drops while Docker's answer is read, after a 200 and part of
// the body: Docker acted, so this is a success with an unknown result.
func TestPruneContainersConnectionDropAfter200IsSuccess(t *testing.T) {
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "500")
		w.WriteHeader(200)
		io.WriteString(w, `{"ContainersDeleted":["`)
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	res, err := newHTTPClient(sock).PruneContainers(context.Background())
	if err != nil || res.Complete || res.RemovedCount != nil || res.ReclaimedBytes != nil || res.Removed == nil || len(res.Removed) != 0 {
		t.Fatalf("drop: %v %+v", err, res)
	}
}

func TestPruneContainersSpaceBeyondInt64KeepsTheIDs(t *testing.T) {
	for _, space := range []string{`9223372036854775808`, `1e30`, `null`, `"7"`, `1.5`} {
		res, _, err := pruneContainers(t, 200, `{"ContainersDeleted":["`+id64(1)+`","`+id64(2)+`"],"SpaceReclaimed":`+space+`}`)
		if err != nil || res.Complete || res.ReclaimedBytes != nil || *res.RemovedCount != 2 || len(res.Removed) != 2 {
			t.Errorf("space %s: %v %+v", space, err, res)
		}
	}
	res, _, _ := pruneContainers(t, 200, `{"ContainersDeleted":["`+id64(1)+`"],"SpaceReclaimed":9223372036854775807}`)
	if !res.Complete || *res.ReclaimedBytes != 9223372036854775807 {
		t.Fatalf("max int64: %+v", res)
	}
}

func TestPruneContainersErrorStatusesStayErrors(t *testing.T) {
	for code, want := range map[int]error{500: ErrDaemon, 404: ErrObjectNotFound, 409: ErrConflict} {
		_, _, err := pruneContainers(t, code, `{"message":"secret /home/user"}`)
		if !errors.Is(err, want) || strings.Contains(fmt.Sprint(err), "secret") {
			t.Errorf("status %d: %v", code, err)
		}
	}
}

// A failed state read means no DELETE was sent: the error says so, and still
// matches the cause.
func TestRemoveContainerStateReadFailureIsTyped(t *testing.T) {
	for _, tc := range []struct {
		inspect int
		want    error
	}{{404, ErrObjectNotFound}, {500, ErrDockerUnavailable}} {
		d := &rmDocker{state: "exited", inspect: tc.inspect, deleteCode: 204}
		err := d.client(t).RemoveContainer(context.Background(), synthID64)
		var sc *StateCheckError
		if !errors.As(err, &sc) || !errors.Is(err, tc.want) {
			t.Errorf("inspect %d: %v", tc.inspect, err)
		}
	}
	c := newHTTPClient(t.TempDir() + "/missing.sock")
	var sc *StateCheckError
	if err := c.RemoveContainer(context.Background(), synthID64); !errors.As(err, &sc) {
		t.Errorf("unreachable: %v", err)
	}
	// A refusal because of the state is not a read failure.
	d := &rmDocker{state: "running", deleteCode: 204}
	if err := d.client(t).RemoveContainer(context.Background(), synthID64); errors.As(err, &sc) || !errors.Is(err, ErrConflict) {
		t.Errorf("running: %v", err)
	}
	// A failure of the DELETE itself is not a state-check failure.
	d = &rmDocker{state: "exited", deleteCode: 500}
	if err := d.client(t).RemoveContainer(context.Background(), synthID64); errors.As(err, &sc) {
		t.Errorf("delete 500: %v", err)
	}
}
