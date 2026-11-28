package dockerevents

import (
	"sync"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

// maxSeenKeys bounds the coalescing table; past it expired keys are swept,
// and if the table is still full it is cleared (a few repeats get through).
const maxSeenKeys = 4096

type eventKey struct{ typ, action, id string }

// coalesced reports whether repeats of ev are merged. State transitions of a
// container (create, start, die, stop, kill, oom, pause, unpause, destroy)
// never are: a client reading them in order must see every one, so the last
// message always shows the real end state. Only the noisy kinds are merged:
// health_status, and image, volume and network events.
func coalesced(ev dockerc.Event) bool {
	return ev.Type != "container" || ev.Action == "health_status"
}

// key tells objects apart. A container is its id. Another type is keyed by the
// engine's own id (Event.Ref), so two images or volumes in a burst are not
// merged; the id is used here only and never published.
func key(ev dockerc.Event) eventKey {
	if ev.Type == "container" {
		return eventKey{ev.Type, ev.Action, ev.ID}
	}
	return eventKey{ev.Type, ev.Action, ev.Ref}
}

// queue sits between the stream reader and the publisher of one profile. It
// coalesces repeats and holds at most max events, dropping the oldest.
type queue struct {
	max    int
	window time.Duration
	now    func() time.Time
	wake   chan struct{} // capacity 1

	mu      sync.Mutex
	items   []dockerc.Event
	dropped bool
	seen    map[eventKey]time.Time
}

func newQueue(max int, window time.Duration, now func() time.Time) *queue {
	return &queue{max: max, window: window, now: now, wake: make(chan struct{}, 1), seen: map[eventKey]time.Time{}}
}

func (q *queue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// push adds an event unless it repeats one seen within the window. It never
// blocks. A full queue drops its oldest event and remembers that it did.
func (q *queue) push(ev dockerc.Event) {
	now := q.now()
	k := key(ev)
	merge := coalesced(ev)
	q.mu.Lock()
	if merge {
		if last, ok := q.seen[k]; ok && now.Sub(last) < q.window {
			q.mu.Unlock()
			return
		}
	}
	if merge && len(q.seen) >= maxSeenKeys {
		for key, t := range q.seen {
			if now.Sub(t) >= q.window {
				delete(q.seen, key)
			}
		}
		if len(q.seen) >= maxSeenKeys {
			clear(q.seen)
		}
	}
	if merge {
		q.seen[k] = now
	}
	if len(q.items) >= q.max {
		copy(q.items, q.items[1:])
		q.items = q.items[:len(q.items)-1]
		q.dropped = true
	}
	q.items = append(q.items, ev)
	q.mu.Unlock()
	q.signal()
}

// markGap records that events may have been missed (a reconnect).
func (q *queue) markGap() {
	q.mu.Lock()
	q.dropped = true
	q.mu.Unlock()
	q.signal()
}

// drain takes everything queued, and whether anything was lost since the last
// drain.
func (q *queue) drain() (items []dockerc.Event, dropped bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	items, dropped = q.items, q.dropped
	q.items, q.dropped = nil, false
	return items, dropped
}
