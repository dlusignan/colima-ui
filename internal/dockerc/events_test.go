package dockerc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	evID1 = "aaaaaaaaaaaa1111111111111111111111111111111111111111111111111111"
	evID2 = "bbbbbbbbbbbb2222222222222222222222222222222222222222222222222222"
)

func evLine(typ, action, id string, attrs string) string {
	return `{"Type":"` + typ + `","Action":"` + action + `","Actor":{"ID":"` + id + `","Attributes":{` + attrs + `}},"scope":"local","time":1700000000,"timeNano":1700000000000000000}`
}

// streamOf serves lines and then ends the stream, and records the request.
func streamOf(t *testing.T, lines ...string) (sock string, req func() *http.Request) {
	t.Helper()
	var mu sync.Mutex
	var got *http.Request
	sock = startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = r
		mu.Unlock()
		for _, l := range lines {
			w.Write([]byte(l + "\n"))
		}
	}))
	return sock, func() *http.Request { mu.Lock(); defer mu.Unlock(); return got }
}

func collectEvents(t *testing.T, sock string) ([]Event, error) {
	t.Helper()
	var out []Event
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := newHTTPClient(sock).StreamEvents(ctx, func(e Event) { out = append(out, e) }, nil)
	return out, err
}

func TestStreamEventsRequestShape(t *testing.T) {
	sock, req := streamOf(t)
	opened := 0
	err := newHTTPClient(sock).StreamEvents(context.Background(), func(Event) {}, func() { opened++ })
	if err != nil {
		t.Fatalf("clean end = %v, want nil", err)
	}
	r := req()
	if r.Method != http.MethodGet || r.URL.Path != "/v1.41/events" || opened != 1 {
		t.Fatalf("request = %s %s, opened %d", r.Method, r.URL.Path, opened)
	}
	q := r.URL.Query()
	// No since: Docker then sends only new events, so nothing is replayed.
	if len(q) != 1 {
		t.Fatalf("query = %v", q)
	}
	var f map[string][]string
	if err := json.Unmarshal([]byte(q.Get("filters")), &f); err != nil || len(f) != 1 ||
		strings.Join(f["type"], ",") != "container,image,volume,network" {
		t.Fatalf("filters = %q", q.Get("filters"))
	}
	if _, err := url.ParseQuery(r.URL.RawQuery); err != nil {
		t.Fatal(err)
	}
}

func TestStreamEventsDecodesMinimalEvents(t *testing.T) {
	sock, _ := streamOf(t,
		evLine("container", "start", evID1, `"name":"synthetic-web","image":"secret/image:1","com.example.label":"hush","env":"TOKEN=abc"`),
		evLine("container", "die", evID1, `"name":"synthetic-web","exitCode":"137"`),
		evLine("container", "die", evID2, `"name":"synthetic-db","exitCode":"abc"`),
		evLine("container", "oom", evID1, `"name":"synthetic-web"`),
		evLine("container", "health_status: healthy", evID1, `"name":"synthetic-web"`),
		evLine("container", "health_status", evID2, `"name":"bad name; rm"`),
		evLine("image", "pull", "sha256:abcdef", `"name":"docker.io/library/secret"`),
		evLine("network", "connect", "net1", `"container":"`+evID1+`","name":"bridge","type":"bridge"`),
		evLine("volume", "destroy", "vol1", `"driver":"local"`),
	)
	got, err := collectEvents(t, sock)
	if err != nil {
		t.Fatal(err)
	}
	code := 137
	want := []Event{
		{Type: "container", Action: "start", ID: evID1, Name: "synthetic-web"},
		{Type: "container", Action: "die", ID: evID1, Name: "synthetic-web", ExitCode: &code},
		{Type: "container", Action: "die", ID: evID2, Name: "synthetic-db"},
		{Type: "container", Action: "oom", ID: evID1, Name: "synthetic-web"},
		{Type: "container", Action: "health_status", ID: evID1, Name: "synthetic-web"},
		{Type: "container", Action: "health_status", ID: evID2},
		{Type: "image", Action: "pull"},
		{Type: "network", Action: "connect"},
		{Type: "volume", Action: "destroy"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d events %+v, want %d", len(got), got, len(want))
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Type != w.Type || g.Action != w.Action || g.ID != w.ID || g.Name != w.Name ||
			(g.ExitCode == nil) != (w.ExitCode == nil) || (g.ExitCode != nil && *g.ExitCode != *w.ExitCode) {
			t.Fatalf("event %d = %+v, want %+v", i, g, w)
		}
	}
	// Nothing hostile survives anywhere in the result (Ref, the object id used
	// only to tell objects apart, is checked in its own test).
	for i := range got {
		got[i].Ref = ""
	}
	all, _ := json.Marshal(got)
	for _, bad := range []string{"secret", "hush", "TOKEN", "sha256", "net1", "vol1", "rm"} {
		if strings.Contains(string(all), bad) {
			t.Fatalf("%q leaked into %s", bad, all)
		}
	}
}

func TestStreamEventsDropsUnknownAndMalformed(t *testing.T) {
	huge := `{"Type":"container","Action":"start","Actor":{"ID":"` + evID1 + `","Attributes":{"name":"` + strings.Repeat("x", maxEventLine) + `"}}}`
	sock, _ := streamOf(t,
		evLine("container", "exec_start: sh -c 'echo hi'", evID1, `"name":"synthetic-web"`),
		evLine("container", "exec_create", evID1, ``),
		evLine("container", "attach", evID1, ``),
		evLine("container", "pull", evID1, ``), // an image action on a container
		evLine("image", "start", "x", ``),      // a container action on an image
		evLine("plugin", "enable", "x", ``),
		evLine("daemon", "reload", "x", ``),
		evLine("container", "start", "abc123", ``),               // short id
		evLine("container", "start", strings.ToUpper(evID1), ``), // uppercase
		`not json`,
		`[]`,
		`null`,
		`{"Type":5}`,
		`{"Type":"container","Action":"start","Actor":{"ID":"`+evID1+`","Attributes":{"name":["x"]}}}`,
		huge,
		evLine("container", "start", evID2, `"name":"synthetic-ok"`),
	)
	got, err := collectEvents(t, sock)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != evID2 || got[0].Name != "synthetic-ok" {
		t.Fatalf("got %+v, want only the last event", got)
	}
}

func TestStreamEventsHostileExitCodes(t *testing.T) {
	var lines []string
	for _, c := range []string{"-1", "256", "99999999999999999999", "1e3", " 3", "", "0x10", "0"} {
		lines = append(lines, evLine("container", "die", evID1, `"exitCode":"`+c+`"`))
	}
	sock, _ := streamOf(t, lines...)
	got, err := collectEvents(t, sock)
	if err != nil || len(got) != len(lines) {
		t.Fatalf("got %d events, err %v", len(got), err)
	}
	for i, e := range got {
		if i == len(got)-1 {
			if e.ExitCode == nil || *e.ExitCode != 0 {
				t.Fatalf("exit 0 = %v", e.ExitCode)
			}
			continue
		}
		if e.ExitCode != nil {
			t.Fatalf("line %d kept exit code %d", i, *e.ExitCode)
		}
	}
}

func TestStreamEventsStatusErrorKeepsNoText(t *testing.T) {
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"/var/run/secret.sock exploded"}`, http.StatusInternalServerError)
	}))
	opened := false
	err := newHTTPClient(sock).StreamEvents(context.Background(), func(Event) {}, func() { opened = true })
	if !errors.Is(err, ErrDockerUnavailable) || opened {
		t.Fatalf("err = %v, opened %v", err, opened)
	}
	if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), sock) {
		t.Fatalf("error leaks text: %v", err)
	}
}

func TestStreamEventsUnreachableSocket(t *testing.T) {
	err := newHTTPClient("/nonexistent/synthetic.sock").StreamEvents(context.Background(), func(Event) {}, nil)
	if !errors.Is(err, ErrDockerUnavailable) || strings.Contains(err.Error(), "synthetic.sock") {
		t.Fatalf("err = %v", err)
	}
}

func TestStreamEventsCancelStopsAnOpenStream(t *testing.T) {
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	ctx, cancel := context.WithCancel(context.Background())
	opened := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- newHTTPClient(sock).StreamEvents(ctx, func(Event) {}, func() { close(opened) })
	}()
	select {
	case <-opened:
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not open")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not stop the stream")
	}
}

func TestStreamEventsStalledHeadersTimeOut(t *testing.T) {
	release := make(chan struct{})
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release) })
	c := newHTTPClient(sock)
	c.listTimeout = 50 * time.Millisecond
	err := c.StreamEvents(context.Background(), func(Event) {}, nil)
	if !errors.Is(err, ErrDockerUnavailable) {
		t.Fatalf("err = %v, want ErrDockerUnavailable", err)
	}
}

func TestStreamEventsLongLineMemoryStaysBounded(t *testing.T) {
	// A single endless line must be consumed without being kept: the stream
	// ends after 40 MiB with no newline and nothing is emitted.
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := []byte(strings.Repeat("y", 1<<20))
		for i := 0; i < 40; i++ {
			w.Write(chunk)
		}
	}))
	got, err := collectEvents(t, sock)
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, err %v", got, err)
	}
}

// lineOfLength is a valid event line of exactly n bytes (without the newline).
func lineOfLength(n int) string {
	base := evLine("container", "start", evID1, `"name":"synthetic-web","pad":""`)
	return strings.Replace(base, `"pad":""`, `"pad":"`+strings.Repeat("p", n-len(base))+`"`, 1)
}

func TestStreamEventsLineCapBoundary(t *testing.T) {
	exact, over := lineOfLength(maxEventLine), lineOfLength(maxEventLine+1)
	if len(exact) != maxEventLine || len(over) != maxEventLine+1 {
		t.Fatalf("lengths %d %d", len(exact), len(over))
	}
	ok := evLine("container", "start", evID2, `"name":"synthetic-ok"`)
	sock, _ := streamOf(t, exact, over, ok)
	got, err := collectEvents(t, sock)
	if err != nil {
		t.Fatal(err)
	}
	// Exactly at the cap is decoded, one over is skipped, the next line is fine.
	if len(got) != 2 || got[0].ID != evID1 || got[1].ID != evID2 {
		t.Fatalf("got %+v", got)
	}
}

func TestStreamEventsCapBoundaryWithCRLF(t *testing.T) {
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(lineOfLength(maxEventLine) + "\r\n"))
	}))
	got, err := collectEvents(t, sock)
	if err != nil || len(got) != 1 {
		t.Fatalf("got %v, err %v", got, err)
	}
}

func TestStreamEventsFinalUnterminatedLine(t *testing.T) {
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(evLine("container", "start", evID1, ``) + "\n" + evLine("container", "stop", evID1, ``))) // no final newline
	}))
	got, err := collectEvents(t, sock)
	if err != nil || len(got) != 2 || got[1].Action != "stop" {
		t.Fatalf("got %+v, err %v", got, err)
	}
	// An unterminated line that is over the cap is dropped, not decoded.
	sock = startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(lineOfLength(maxEventLine + 1)))
	}))
	got, err = collectEvents(t, sock)
	if err != nil || len(got) != 0 {
		t.Fatalf("got %+v, err %v", got, err)
	}
}

func TestStreamEventsRefIsTheObjectIDOnly(t *testing.T) {
	sock, _ := streamOf(t,
		evLine("image", "delete", "sha256:abc", `"name":"secret/image"`),
		evLine("volume", "create", "vol-1", ``),
		evLine("image", "delete", strings.Repeat("x", maxEventRef+1), ``),
	)
	got, err := collectEvents(t, sock)
	if err != nil || len(got) != 3 {
		t.Fatalf("got %+v, err %v", got, err)
	}
	if got[0].Ref != "sha256:abc" || got[0].Name != "" || got[1].Ref != "vol-1" || got[2].Ref != "" {
		t.Fatalf("got %+v", got)
	}
}
