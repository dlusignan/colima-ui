package dockerc

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// maxEventLine is the longest event line that is decoded; a longer one is
	// skipped whole, so one hostile line cannot grow memory.
	maxEventLine = 64 << 10
	// maxExitCode bounds the exit code that is passed on (a shell reports
	// 128 plus a signal number at most).
	maxExitCode = 255
)

// Event is one Docker engine event reduced to what the UI may see. It is built
// only by the decoder of StreamEvents, which keeps an allowlist of types and
// actions: the id and name of a container, and for a die its exit code. An
// image, volume or network event carries neither id nor name, and no
// attribute, label, environment value or image name is ever copied.
type Event struct {
	Type   string // container, image, volume or network
	Action string // see eventActions
	// ID is the full 64 hex id of a container, empty for every other type.
	ID string
	// Name is the plain text name of a container (ValidObjectName), empty when
	// Docker sent none or one that does not validate.
	Name string
	// ExitCode is set for a container die with a numeric exit code.
	ExitCode *int
	// Ref is the engine's own id of the object (a container id, an image,
	// volume or network id or name), at most maxEventRef bytes, empty when
	// longer. It exists only so a consumer can tell two objects of the same
	// type apart (coalescing); it must never be published or logged.
	Ref string
}

// maxEventRef bounds Event.Ref.
const maxEventRef = 256

// eventActions is the allowlist of actions per event type. Anything else,
// including exec_*, attach, resize and the actions of other types, is dropped.
var eventActions = map[string]map[string]bool{
	"container": set("create", "start", "die", "stop", "kill", "oom", "pause", "unpause", "destroy", "health_status"),
	"image":     set("pull", "delete", "tag", "untag"),
	"volume":    set("create", "destroy"),
	"network":   set("create", "destroy", "connect", "disconnect"),
}

func set(v ...string) map[string]bool {
	m := make(map[string]bool, len(v))
	for _, s := range v {
		m[s] = true
	}
	return m
}

// EventStreamer is implemented by the real Client and by the fake. It is a
// separate interface, not part of Client, because a long-lived stream is not a
// call: only the events watcher needs it.
type EventStreamer interface {
	// StreamEvents opens Docker's event stream for containers, images, volumes
	// and networks and calls emit for each allowed event, in order. opened, when not nil, is called
	// once the engine has accepted the request. It blocks until the stream
	// ends: nil for a clean end, an error wrapping ErrDockerUnavailable for a
	// refused or broken stream, or an error wrapping ctx.Err() when ctx is
	// cancelled. emit must not block. Lines that are too long, malformed or
	// not allowed are skipped.
	StreamEvents(ctx context.Context, emit func(Event), opened func()) error
}

var _ EventStreamer = (*httpClient)(nil)

var eventsTarget = fixedTarget("/events")

// StreamEvents implements EventStreamer. The request is GET /events with only
// the type filter. Without since Docker sends only events from now on, so
// nothing is replayed. It has no overall deadline (the stream is meant
// to stay open) but the answer headers must arrive within the list timeout.
func (c *httpClient) StreamEvents(ctx context.Context, emit func(Event), opened func()) error {
	if !safeURLPath(eventsTarget.path) {
		return ErrBadName
	}
	filters, err := json.Marshal(map[string][]string{"type": {"container", "image", "volume", "network"}})
	if err != nil {
		return fmt.Errorf("%w: bad request", ErrDockerUnavailable)
	}
	q := url.Values{"filters": {string(filters)}}
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(callCtx, http.MethodGet, "http://docker/"+apiVersion+eventsTarget.path+"?"+q.Encode(), nil)
	if err != nil {
		return fmt.Errorf("%w: bad request", ErrDockerUnavailable)
	}
	headerWait := time.AfterFunc(c.listTimeout, cancel)
	resp, err := c.hc.Do(req)
	headerWait.Stop()
	if err != nil {
		return c.eventsErr(ctx)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("%w: unexpected status %d", ErrDockerUnavailable, resp.StatusCode)
	}
	if opened != nil {
		opened()
	}
	br := bufio.NewReaderSize(resp.Body, 4096)
	for {
		line, tooLong, err := readBoundedLine(br, maxEventLine)
		if len(line) > 0 && !tooLong {
			if ev, ok := decodeEvent(line); ok {
				emit(ev)
			}
		}
		if err != nil {
			if err == io.EOF && ctx.Err() == nil {
				return nil
			}
			return c.eventsErr(ctx)
		}
	}
}

func (c *httpClient) eventsErr(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("dockerc: %w", err)
	}
	return fmt.Errorf("%w: events stream unavailable", ErrDockerUnavailable)
}

// decodeEvent reduces one line of the stream. ok is false for a line that is
// not JSON, has an unknown type or action, or names a container with an id
// that is not a full id.
func decodeEvent(line []byte) (Event, bool) {
	var raw struct {
		Type   string `json:"Type"`
		Action string `json:"Action"`
		Actor  struct {
			ID         string `json:"ID"`
			Attributes struct {
				Name     string `json:"name"`
				ExitCode string `json:"exitCode"`
			} `json:"Attributes"`
		} `json:"Actor"`
	}
	if err := json.Unmarshal(line, &raw); err != nil {
		return Event{}, false
	}
	// Docker appends detail to some actions ("health_status: healthy").
	action, _, _ := strings.Cut(raw.Action, ":")
	action = strings.TrimSpace(action)
	if !eventActions[raw.Type][action] {
		return Event{}, false
	}
	ev := Event{Type: raw.Type, Action: action}
	if len(raw.Actor.ID) <= maxEventRef {
		ev.Ref = raw.Actor.ID
	}
	if raw.Type != "container" {
		return ev, true
	}
	if !ValidContainerID(raw.Actor.ID) {
		return Event{}, false
	}
	ev.ID = raw.Actor.ID
	if ValidObjectName(raw.Actor.Attributes.Name) {
		ev.Name = raw.Actor.Attributes.Name
	}
	if action == "die" {
		if n, err := strconv.Atoi(raw.Actor.Attributes.ExitCode); err == nil && n >= 0 && n <= maxExitCode {
			ev.ExitCode = &n
		}
	}
	return ev, true
}
