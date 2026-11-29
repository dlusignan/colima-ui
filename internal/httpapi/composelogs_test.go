package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

const logsBase = "/api/profiles/synthetic-a/compose/shop/logs"

func (e *composeEnv) logs(t *testing.T, query string) (int, composeLogsJSON, string) {
	t.Helper()
	target := logsBase
	if query != "" {
		target += "?" + query
	}
	rec := call(t, e.h, "GET", target, "")
	var out composeLogsJSON
	if rec.Code == 200 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	}
	return rec.Code, out, rec.Body.String()
}

func ts(sec int, ns int) string {
	return time.Date(2026, 11, 28, 10, 0, sec, ns, time.UTC).Format("2006-01-02T15:04:05.000000000Z07:00")
}

func shopMembers(n int) []dockerc.ComposeMember {
	var ms []dockerc.ComposeMember
	for i := 0; i < n; i++ {
		ms = append(ms, dockerc.ComposeMember{
			FullID: fmt.Sprintf("%064x", i+1), Name: fmt.Sprintf("shop-svc%02d-1", i),
			Service: fmt.Sprintf("svc%02d", i), State: "running",
		})
	}
	return ms
}

func TestComposeLogsMergeOrderAndTies(t *testing.T) {
	e := newComposeEnv(t)
	a, b := cidc('a'), cidc('b')
	e.fake.ComposeMembers["shop"] = []dockerc.ComposeMember{
		{FullID: b, Name: "shop-web-1", Service: "web", State: "running"},
		{FullID: a, Name: "shop-db-1", Service: "db", State: "running"},
	}
	e.fake.LogResults = map[string]dockerc.LogResult{
		a: {Lines: []string{ts(1, 0) + " db1", ts(3, 0) + " db2", ts(3, 0) + " db3"}},
		b: {Lines: []string{ts(2, 0) + " web1", ts(3, 0) + " web2", ts(3, 0) + " web3", "nostamp"}},
	}
	code, got, body := e.logs(t, "")
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var texts []string
	for _, l := range got.Lines {
		texts = append(texts, l.Container+":"+strings.TrimPrefix(l.Text, l.Text[:strings.IndexByte(l.Text, ' ')+1]))
	}
	want := "shop-web-1:nostamp,shop-db-1:db1,shop-web-1:web1,shop-db-1:db2,shop-db-1:db3,shop-web-1:web2,shop-web-1:web3"
	if strings.Join(texts, ",") != want {
		t.Fatalf("order:\n%s\nwant\n%s", strings.Join(texts, ","), want)
	}
	if got.Truncated || len(got.Skipped) != 0 || got.Lines[1].Service != "db" {
		t.Fatalf("%+v", got)
	}
	// tail is forwarded per container; default 100.
	for _, c := range e.fake.Calls() {
		if c.Method == "Logs" && c.Args[1] != 100 {
			t.Fatalf("tail %v", c.Args)
		}
	}
}

func TestComposeLogsKeepsNewest1000(t *testing.T) {
	e := newComposeEnv(t)
	ms := shopMembers(3)
	e.fake.ComposeMembers["shop"] = ms
	e.fake.LogResults = map[string]dockerc.LogResult{}
	for i, m := range ms {
		var lines []string
		for j := 0; j < 500; j++ {
			lines = append(lines, ts(i, j)+" x")
		}
		e.fake.LogResults[m.FullID] = dockerc.LogResult{Lines: lines}
	}
	code, got, body := e.logs(t, "tail=500")
	if code != 200 {
		t.Fatalf("%d %s", code, body[:100])
	}
	if len(got.Lines) != 1000 || !got.Truncated {
		t.Fatalf("%d lines, truncated %v", len(got.Lines), got.Truncated)
	}
	// Oldest 500 (svc00) are gone: the first kept line is the 1st of svc01... no,
	// 1500 lines, 500 dropped: all of svc00.
	if got.Lines[0].Container != "shop-svc01-1" || got.Lines[999].Container != "shop-svc02-1" {
		t.Fatalf("%s .. %s", got.Lines[0].Container, got.Lines[999].Container)
	}
}

func TestComposeLogsBodyCap(t *testing.T) {
	e := newComposeEnv(t)
	ms := shopMembers(2)
	e.fake.ComposeMembers["shop"] = ms
	long := strings.Repeat("é", 4000)
	e.fake.LogResults = map[string]dockerc.LogResult{}
	for i, m := range ms {
		var lines []string
		for j := 0; j < 500; j++ {
			lines = append(lines, ts(i, j)+" "+long)
		}
		e.fake.LogResults[m.FullID] = dockerc.LogResult{Lines: lines}
	}
	code, got, body := e.logs(t, "tail=500")
	if code != 200 || len(body) > 1<<20 {
		t.Fatalf("%d, %d bytes", code, len(body))
	}
	if !got.Truncated || len(got.Lines) == 0 || len(got.Lines) >= 1000 {
		t.Fatalf("%d lines truncated %v", len(got.Lines), got.Truncated)
	}
	// The newest line survives and the oldest is dropped first.
	if !strings.HasPrefix(got.Lines[len(got.Lines)-1].Text, ts(1, 499)) {
		t.Fatal("newest line missing")
	}
}

func TestComposeLogsPicksTwentyMostRecentWithBoundedReads(t *testing.T) {
	e := newComposeEnv(t)
	ms := shopMembers(25)
	e.fake.ComposeMembers["shop"] = ms
	e.fake.ContainerDetails = map[string]dockerc.ContainerDetail{}
	for i, m := range ms {
		// Higher index, later start; the 5 lowest are left out.
		e.fake.ContainerDetails[m.FullID] = dockerc.ContainerDetail{StartedAt: time.Date(2026, 11, 28, 9, i, 0, 0, time.UTC)}
	}
	var cur, peak atomic.Int32
	hook := func(ctx context.Context, _ string) error {
		n := cur.Add(1)
		defer cur.Add(-1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		return nil
	}
	e.fake.LogHook = hook
	code, got, body := e.logs(t, "")
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	if !got.Truncated {
		t.Fatal("want truncated")
	}
	read := map[string]bool{}
	for _, c := range e.fake.Calls() {
		if c.Method == "Logs" {
			read[c.Args[0].(string)] = true
		}
	}
	if len(read) != 20 {
		t.Fatalf("read %d containers", len(read))
	}
	for i, m := range ms {
		if read[m.FullID] != (i >= 5) {
			t.Fatalf("container %d read=%v", i, read[m.FullID])
		}
	}
	if p := peak.Load(); p > 8 || p < 2 {
		t.Fatalf("peak in flight %d, want 2..8", p)
	}
}

func TestComposeLogsSkipsFailingAndKeepsTheRest(t *testing.T) {
	old := composeLogsBudget
	composeLogsBudget = 400 * time.Millisecond
	t.Cleanup(func() { composeLogsBudget = old })
	e := newComposeEnv(t)
	ms := shopMembers(4)
	e.fake.ComposeMembers["shop"] = ms
	e.fake.LogResults = map[string]dockerc.LogResult{ms[0].FullID: {Lines: []string{ts(1, 0) + " ok"}}}
	e.fake.LogErrs = map[string]error{
		ms[1].FullID: dockerc.ErrLogsUnavailable,
		ms[2].FullID: errors.New("secret docker detail"),
	}
	e.fake.LogHook = func(ctx context.Context, id string) error {
		if id == ms[3].FullID {
			<-ctx.Done() // slow: never answers in time
			return ctx.Err()
		}
		return nil
	}
	start := time.Now()
	code, got, body := e.logs(t, "")
	if code != 200 || time.Since(start) > 3*time.Second {
		t.Fatalf("%d after %v", code, time.Since(start))
	}
	if len(got.Lines) != 1 || got.Lines[0].Container != ms[0].Name {
		t.Fatalf("%+v", got.Lines)
	}
	want := []composeLogSkippedJSON{{ms[1].Name, "logs_unavailable"}, {ms[2].Name, "unavailable"}, {ms[3].Name, "unavailable"}}
	if len(got.Skipped) != 3 || got.Skipped[0] != want[0] || got.Skipped[1] != want[1] || got.Skipped[2] != want[2] {
		t.Fatalf("%+v", got.Skipped)
	}
	if strings.Contains(body, "secret") {
		t.Fatal("docker error text leaked")
	}
}

func TestComposeLogsClientCancelLeavesNoGoroutines(t *testing.T) {
	e := newComposeEnv(t) // its cleanup fails the test on a goroutine leak
	e.fake.ComposeMembers["shop"] = shopMembers(12)
	var started sync.WaitGroup
	started.Add(8)
	var once atomic.Int32
	e.fake.LogHook = func(ctx context.Context, _ string) error {
		if once.Add(1) <= 8 {
			started.Done()
		}
		<-ctx.Done()
		return ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("GET", logsBase, nil).WithContext(ctx)
	req.Host = goodHost
	req.Header.Set("Authorization", "Bearer "+testToken)
	done := make(chan struct{})
	go func() {
		e.h.ServeHTTP(httptest.NewRecorder(), req)
		close(done)
	}()
	started.Wait()
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not stop after cancel")
	}
}

func TestComposeLogsValidationAndErrors(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ComposeMembers["shop"] = []dockerc.ComposeMember{
		{FullID: cidc('a'), Name: "shop-db-1", Service: "db", State: "running"},
		{FullID: cidc('b'), Name: "shop-web-1", Service: "web", State: "running",
			DependsOn: []dockerc.ComposeDependency{{Service: "cache", Condition: dockerc.ConditionStarted}}},
	}
	e.fake.LogResult = dockerc.LogResult{Lines: []string{ts(1, 0) + " hi"}}
	for _, q := range []string{"tail=1", "tail=500", "tail=0100", "tail=100&unrelated=%zz", "service=db", "service=cache", "tail=7&service=web"} {
		if code, _, body := e.logs(t, q); code != 200 {
			t.Fatalf("%s: %d %s", q, code, body)
		}
	}
	for _, q := range []string{"tail=0", "tail=501", "tail=", "tail=-1", "tail=+5", "tail=1.5", "tail=0x10", "tail=1&tail=2", "tail=%zz",
		"tail=1000000000000", "service=", "service=db&service=web", "service=bad%20name", "service=-x", "service=" + strings.Repeat("a", 65), "service=%zz"} {
		rec := call(t, e.h, "GET", logsBase+"?"+q, "")
		w := wantErr(t, rec, 400, "invalid_range")
		p, _ := w.Error.Details["parameter"].(string)
		if p != "tail" && p != "service" {
			t.Fatalf("%s: parameter %q", q, p)
		}
	}
	wantErr(t, call(t, e.h, "GET", logsBase+"?service=nope", ""), 404, "not_found")
	wantErr(t, call(t, e.h, "GET", "/api/profiles/synthetic-a/compose/Bad_Name/logs", ""), 404, "not_found")
	wantErr(t, call(t, e.h, "GET", "/api/profiles/synthetic-a/compose/empty/logs", ""), 404, "not_found")
	wantErr(t, call(t, e.h, "GET", logsBase, `{}`), 400, "bad_request")
	// A non-reading method is refused.
	wantErr(t, call(t, e.h, "POST", logsBase, ""), 405, "method_not_allowed")

	// Too large.
	e.fake.ComposeMembers["big"] = nil
	e.fake.FailWith("ComposeProject", dockerc.ErrProjectTooLarge)
	w := wantErr(t, call(t, e.h, "GET", "/api/profiles/synthetic-a/compose/big/logs", ""), 409, "invalid_state")
	if w.Error.Details["reason"] != "project_too_large" {
		t.Fatalf("%v", w.Error.Details)
	}
	e.fake.FailWith("ComposeProject", fmt.Errorf("%w: secret", dockerc.ErrDockerUnavailable))
	rec := call(t, e.h, "GET", logsBase, "")
	wantErr(t, rec, 502, "docker_unavailable")
	if strings.Contains(rec.Body.String(), "secret") {
		t.Fatal("error text leaked")
	}
	if len(e.audit.rows) != 0 {
		t.Fatal("a read wrote an action log row")
	}
}

func TestComposeLogsServiceFilterReadsOnlyThatService(t *testing.T) {
	e := newComposeEnv(t)
	e.fake.ComposeMembers["shop"] = shopMembers(3)
	e.fake.LogResult = dockerc.LogResult{Lines: []string{ts(1, 0) + " hi"}}
	code, got, body := e.logs(t, "service=svc01")
	if code != 200 || len(got.Lines) != 1 || got.Lines[0].Service != "svc01" {
		t.Fatalf("%d %s", code, body)
	}
	n := 0
	for _, c := range e.fake.Calls() {
		if c.Method == "Logs" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d reads", n)
	}
}

func TestComposeLogsPanickingReadIsSkipped(t *testing.T) {
	e := newComposeEnv(t)
	ms := shopMembers(3)
	e.fake.ComposeMembers["shop"] = ms
	e.fake.LogResult = dockerc.LogResult{Lines: []string{ts(1, 0) + " ok"}}
	e.fake.LogHook = func(_ context.Context, id string) error {
		if id == ms[1].FullID {
			panic("log text that must not be logged")
		}
		return nil
	}
	code, got, body := e.logs(t, "")
	if code != 200 || len(got.Lines) != 2 || len(got.Skipped) != 1 ||
		got.Skipped[0] != (composeLogSkippedJSON{ms[1].Name, "unavailable"}) {
		t.Fatalf("%d %s", code, body)
	}
}

// The merge keeps only the newest lines while reading, and must give the same
// answer as sorting everything at once.
func TestComposeLogsIncrementalTrimMatchesFullSort(t *testing.T) {
	e := newComposeEnv(t)
	ms := shopMembers(20)
	e.fake.ComposeMembers["shop"] = ms
	e.fake.LogResults = map[string]dockerc.LogResult{}
	var all []stampedLine
	for i, m := range ms {
		var lines []string
		for j := 0; j < 500; j++ {
			// Interleaved, with many equal stamps to exercise the ties.
			l := ts((j*7+i)%40, 0) + fmt.Sprintf(" c%d-%d", i, j)
			lines = append(lines, l)
			all = append(all, stampedLine{lineTime(l), m.Name, m.Service, j, l})
		}
		e.fake.LogResults[m.FullID] = dockerc.LogResult{Lines: lines}
	}
	sortLines(all)
	want := all[len(all)-1000:]
	code, got, body := e.logs(t, "tail=500")
	if code != 200 {
		t.Fatalf("%d %.100s", code, body)
	}
	if !got.Truncated || len(got.Lines) != 1000 {
		t.Fatalf("%d lines", len(got.Lines))
	}
	for i, l := range got.Lines {
		if l.Text != want[i].text || l.Container != want[i].container {
			t.Fatalf("line %d differs", i)
		}
	}
}
