package dockerevents

import (
	"fmt"
	"testing"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

func TestQueueCoalescesPerKeyWithinTheWindow(t *testing.T) {
	now := time.Unix(1700000000, 0)
	q := newQueue(100, 250*time.Millisecond, func() time.Time { return now })
	ev := dockerc.Event{Type: "container", Action: "start", ID: id1}
	q.push(ev)
	now = now.Add(249 * time.Millisecond)
	q.push(ev) // same key inside the window: dropped
	q.push(dockerc.Event{Type: "container", Action: "start", ID: id2})
	q.push(dockerc.Event{Type: "container", Action: "die", ID: id1})
	now = now.Add(time.Millisecond) // 250 ms after the first one
	q.push(ev)
	items, dropped := q.drain()
	if len(items) != 4 || dropped {
		t.Fatalf("items = %d, dropped = %v, want 4 and false", len(items), dropped)
	}
	if items, _ := q.drain(); len(items) != 0 {
		t.Fatal("drain did not empty the queue")
	}
}

func TestQueueDropsOldestAndReportsOnce(t *testing.T) {
	now := time.Unix(1700000000, 0)
	q := newQueue(3, time.Millisecond, func() time.Time { return now })
	for i := 0; i < 10; i++ {
		q.push(dockerc.Event{Type: "container", Action: "start", ID: fmt.Sprintf("%064x", i)})
	}
	items, dropped := q.drain()
	if len(items) != 3 || !dropped {
		t.Fatalf("items = %d, dropped = %v", len(items), dropped)
	}
	if items[0].ID != fmt.Sprintf("%064x", 7) || items[2].ID != fmt.Sprintf("%064x", 9) {
		t.Fatalf("kept %v, want the newest three", items)
	}
	if _, dropped := q.drain(); dropped {
		t.Fatal("dropped flag was not reset")
	}
}

func TestQueueCoalescingTableIsBounded(t *testing.T) {
	now := time.Unix(1700000000, 0)
	q := newQueue(10, time.Hour, func() time.Time { return now })
	for i := 0; i < 3*maxSeenKeys; i++ {
		q.push(dockerc.Event{Type: "container", Action: "start", ID: fmt.Sprintf("%064x", i)})
		q.drain()
	}
	q.mu.Lock()
	n := len(q.seen)
	q.mu.Unlock()
	if n > maxSeenKeys {
		t.Fatalf("seen table = %d, want at most %d", n, maxSeenKeys)
	}
}
