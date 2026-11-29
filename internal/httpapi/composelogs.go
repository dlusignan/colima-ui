package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

// Bounds of the project log snapshot. Variables only so tests can change them.
var (
	// composeLogsBudget is the one time budget of the whole request.
	composeLogsBudget = 15 * time.Second
	// composeLogsStartBudget is the share of it the start time reads may use.
	composeLogsStartBudget = 3 * time.Second
	// composeLogsMaxContainers caps the containers read per request.
	composeLogsMaxContainers = 20
	// composeLogsMaxInFlight caps concurrent log (and start time) reads.
	composeLogsMaxInFlight = 8
	// composeLogsMaxLines caps the merged lines.
	composeLogsMaxLines = 1000
	// composeLogsMaxBody caps the encoded response body (1 MiB). The slack
	// covers the wrapper object and the skipped list.
	composeLogsMaxBody = 1 << 20
)

const (
	composeLogsDefaultTail = 100
	composeLogsMaxTail     = 500
	composeLogsBodySlop    = 8 << 10

	skipLogsUnavailable = "logs_unavailable"
	skipUnavailable     = "unavailable"
)

type composeLogLineJSON struct {
	Service   string `json:"service"`
	Container string `json:"container"`
	Text      string `json:"text"`
}

type composeLogSkippedJSON struct {
	Container string `json:"container"`
	Reason    string `json:"reason"`
}

type composeLogsJSON struct {
	Lines     []composeLogLineJSON    `json:"lines"`
	Truncated bool                    `json:"truncated"`
	Skipped   []composeLogSkippedJSON `json:"skipped"`
}

// composeLogsQuery reads the two optional parameters strictly. Every pair is
// read on its own, so an unrelated malformed parameter is never blamed on tail
// or service. Values come back unvalidated apart from the shape of tail.
func composeLogsQuery(rawQuery string) (tail int, service string, hasService bool, err *APIError) {
	vals := map[string][]string{}
	for _, pair := range strings.Split(rawQuery, "&") {
		k, v, _ := strings.Cut(pair, "=")
		key, kerr := url.QueryUnescape(k)
		if kerr != nil || (key != "tail" && key != "service") {
			continue
		}
		val, verr := url.QueryUnescape(v)
		if verr != nil {
			vals[key] = append(vals[key], "", "") // two values: refused below
			continue
		}
		vals[key] = append(vals[key], val)
	}
	badTail := errInvalidRange("tail", "tail must be an integer from 1 to 500.")
	tail = composeLogsDefaultTail
	if t := vals["tail"]; len(t) > 0 {
		if len(t) != 1 || t[0] == "" {
			return 0, "", false, badTail
		}
		for i := 0; i < len(t[0]); i++ {
			if t[0][i] < '0' || t[0][i] > '9' {
				return 0, "", false, badTail
			}
		}
		digits := strings.TrimLeft(t[0], "0")
		if digits == "" || len(digits) > 3 {
			return 0, "", false, badTail
		}
		n, _ := strconv.Atoi(digits)
		if n > composeLogsMaxTail {
			return 0, "", false, badTail
		}
		tail = n
	}
	if sv := vals["service"]; len(sv) > 0 {
		if len(sv) != 1 || !dockerc.ValidComposeService(sv[0]) {
			return 0, "", false, errInvalidRange("service", "service must be a valid Compose service name, given once.")
		}
		service, hasService = sv[0], true
	}
	return tail, service, hasService, nil
}

// logs: GET /api/profiles/{name}/compose/{project}/logs. A read: no busy check,
// no action log row, no stream. It never logs or stores container output.
func (c *composeRoutes) logs(w http.ResponseWriter, r *http.Request) error {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		return errMethodNotAllowed()
	}
	project := r.PathValue("project")
	if !dockerc.ValidComposeProject(project) {
		return composeProjectNotFound()
	}
	var out composeLogsJSON
	return c.w.serve(w, r, writeSpec{
		Action: "docker.compose.logs", ReadOnly: true, EmptyBodyOnly: true,
		Timeout: composeLogsBudget,
		Plan: func() (writePlan, error) {
			tail, service, hasService, qerr := composeLogsQuery(r.URL.RawQuery)
			if qerr != nil {
				return writePlan{}, qerr
			}
			return writePlan{Result: &out, Run: func(ctx context.Context, cl dockerc.Client) error {
				rd, ok := cl.(dockerc.ComposeReader)
				if !ok {
					return errInternal()
				}
				// The serve context is detached from the request so that writes
				// finish; this read stops when the client leaves.
				ctx, cancel := context.WithCancel(ctx)
				defer cancel()
				defer context.AfterFunc(r.Context(), cancel)()

				members, err := rd.ComposeProject(ctx, project)
				if errors.Is(err, dockerc.ErrProjectTooLarge) {
					return projectTooLargeError()
				}
				switch {
				case errors.Is(err, dockerc.ErrVMNotRunning), errors.Is(err, dockerc.ErrRuntimeNotDocker):
					return err
				case err != nil:
					// Fixed answer and no log line: Docker's text is never kept.
					return newAPIError(http.StatusBadGateway, "docker_unavailable",
						"The containers of the project could not be listed.", nil)
				}
				if len(members) == 0 {
					return composeProjectNotFound()
				}
				picked := members
				if hasService {
					if !composeServiceKnown(members, service) {
						return composeProjectNotFound()
					}
					picked = nil
					for _, m := range members {
						if m.Service == service {
							picked = append(picked, m)
						}
					}
				}
				out = readComposeLogs(ctx, cl, picked, tail)
				return nil
			}}, nil
		},
	})
}

// composeServiceKnown reports whether service is one the project read route
// (3.47) would list: a member's service label or a name in a depends_on.
func composeServiceKnown(ms []dockerc.ComposeMember, service string) bool {
	for _, m := range ms {
		if m.Service == service {
			return true
		}
		for _, d := range m.DependsOn {
			if d.Service == service && !d.Unknown {
				return true
			}
		}
	}
	return false
}

// pickRecent returns the n members that started most recently (never started or
// unknown last, ties by name then full id) and whether any were left out. The
// start times are read only when there are more than n members, at most
// composeLogsMaxInFlight at a time, under composeLogsStartBudget; a failed read
// leaves the start time unknown.
func pickRecent(ctx context.Context, cl dockerc.Client, ms []dockerc.ComposeMember, n int) ([]dockerc.ComposeMember, bool) {
	if len(ms) <= n {
		return ms, false
	}
	started := make([]time.Time, len(ms))
	bctx, cancel := context.WithTimeout(ctx, composeLogsStartBudget)
	defer cancel()
	_, _ = boundedEach(bctx, len(ms), composeLogsMaxInFlight, func(i int) {
		if d, err := cl.InspectContainer(bctx, ms[i].FullID); err == nil {
			started[i] = d.StartedAt
		}
	})
	idx := make([]int, len(ms))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		x, y := idx[a], idx[b]
		if !started[x].Equal(started[y]) {
			return started[x].After(started[y])
		}
		if ms[x].Name != ms[y].Name {
			return ms[x].Name < ms[y].Name
		}
		return ms[x].FullID < ms[y].FullID
	})
	out := make([]dockerc.ComposeMember, n)
	for i := range out {
		out[i] = ms[idx[i]]
	}
	return out, true
}

// boundedEach runs fn(i) for 0 <= i < n, at most limit at a time, and returns
// when every started call has returned. It stops starting calls once ctx is
// done; the indexes never started are false in ran. A call that panics is
// recovered and true in panicked, so one bad read cannot take the process down.
// fn must honour ctx, or the caller is held past it.
func boundedEach(ctx context.Context, n, limit int, fn func(i int)) (ran, panicked []bool) {
	ran = make([]bool, n)
	panicked = make([]bool, n)
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
loop:
	for i := 0; i < n; i++ {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Add(1)
		ran[i] = true // written before the goroutine starts
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			defer func() {
				if recover() != nil {
					panicked[i] = true // no value is logged: it could hold log text
				}
			}()
			fn(i)
		}()
	}
	wg.Wait()
	return ran, panicked
}

type stampedLine struct {
	at        time.Time
	container string
	service   string
	seq       int
	text      string
}

// lineTime parses Docker's timestamp prefix; a line without one is the oldest.
func lineTime(text string) time.Time {
	head, _, _ := strings.Cut(text, " ")
	t, err := time.Parse(time.RFC3339Nano, head)
	if err != nil {
		return time.Time{}
	}
	return t
}

// readComposeLogs reads the last tail lines of the picked members and merges
// them. It never fails: a container that cannot be read is listed in Skipped
// with a fixed reason, and no error text or log content goes anywhere else.
func readComposeLogs(ctx context.Context, cl dockerc.Client, ms []dockerc.ComposeMember, tail int) composeLogsJSON {
	ms, cut := pickRecent(ctx, cl, ms, composeLogsMaxContainers)
	errs := make([]error, len(ms))
	// Lines are merged while they arrive and only the newest composeLogsMaxLines
	// are kept, so memory stays bounded however many containers are read.
	var mu sync.Mutex
	dropped := false
	var all []stampedLine
	ran, panicked := boundedEach(ctx, len(ms), composeLogsMaxInFlight, func(i int) {
		res, err := cl.Logs(ctx, ms[i].FullID, tail)
		if err != nil {
			errs[i] = err
			return
		}
		lines := res.Lines
		if len(lines) > tail {
			lines = lines[len(lines)-tail:]
		}
		mine := make([]stampedLine, len(lines))
		for seq, text := range lines {
			mine[seq] = stampedLine{lineTime(text), ms[i].Name, ms[i].Service, seq, text}
		}
		mu.Lock()
		defer mu.Unlock()
		all = append(all, mine...)
		if len(all) > 2*composeLogsMaxLines {
			sortLines(all)
			all = append([]stampedLine(nil), all[len(all)-composeLogsMaxLines:]...)
			dropped = true
		}
	})

	out := composeLogsJSON{Lines: []composeLogLineJSON{}, Skipped: []composeLogSkippedJSON{}, Truncated: cut}
	for i, m := range ms {
		switch {
		case !ran[i] || panicked[i] || (errs[i] != nil && !errors.Is(errs[i], dockerc.ErrLogsUnavailable)):
			out.Skipped = append(out.Skipped, composeLogSkippedJSON{m.Name, skipUnavailable})
		case errs[i] != nil:
			out.Skipped = append(out.Skipped, composeLogSkippedJSON{m.Name, skipLogsUnavailable})
		}
	}
	sort.Slice(out.Skipped, func(a, b int) bool { return out.Skipped[a].Container < out.Skipped[b].Container })

	sortLines(all)
	if dropped {
		out.Truncated = true
	}
	if len(all) > composeLogsMaxLines {
		all = all[len(all)-composeLogsMaxLines:]
		out.Truncated = true
	}
	budget := composeLogsMaxBody - composeLogsBodySlop
	keep := 0
	for i := len(all) - 1; i >= 0; i-- {
		enc, err := json.Marshal(composeLogLineJSON{all[i].service, all[i].container, all[i].text})
		if err != nil || len(enc)+1 > budget {
			break
		}
		budget -= len(enc) + 1
		keep++
	}
	if keep < len(all) {
		all = all[len(all)-keep:]
		out.Truncated = true
	}
	for _, l := range all {
		out.Lines = append(out.Lines, composeLogLineJSON{l.service, l.container, l.text})
	}
	return out
}

// sortLines orders lines oldest first: timestamp, then container name, then
// the order in the container's own output. The order is total, so trimming to
// the newest N at any point gives the same result as trimming once at the end.
func sortLines(all []stampedLine) {
	sort.Slice(all, func(a, b int) bool {
		x, y := all[a], all[b]
		if !x.at.Equal(y.at) {
			return x.at.Before(y.at)
		}
		if x.container != y.container {
			return x.container < y.container
		}
		return x.seq < y.seq
	})
}
