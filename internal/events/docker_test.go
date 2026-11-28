package events

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDockerEventShapes(t *testing.T) {
	code := 137
	b, _ := json.Marshal(DockerEvent{Profile: "synthetic", Type: "container", Action: "die", ID: strings.Repeat("a", 64), Name: "web", ExitCode: &code})
	want := `{"profile":"synthetic","type":"container","action":"die","id":"` + strings.Repeat("a", 64) + `","name":"web","exitCode":137}`
	if string(b) != want {
		t.Fatalf("container die = %s", b)
	}
	b, _ = json.Marshal(DockerEvent{Profile: "synthetic", Type: "image", Action: "pull"})
	if string(b) != `{"profile":"synthetic","type":"image","action":"pull"}` {
		t.Fatalf("image pull = %s", b)
	}
	zero := 0
	b, _ = json.Marshal(DockerEvent{Profile: "p", Type: "container", Action: "die", ExitCode: &zero})
	if !strings.Contains(string(b), `"exitCode":0`) {
		t.Fatalf("exit code 0 must be kept: %s", b)
	}
	b, _ = json.Marshal(DockerEventsDropped{Profile: "synthetic"})
	if string(b) != `{"profile":"synthetic"}` {
		t.Fatalf("dropped = %s", b)
	}
}

func TestDockerEventsAreProfileScopedAndPassJobFilter(t *testing.T) {
	h := New()
	defer h.Shutdown()
	a, _ := h.Subscribe("p1", "some-job")
	b, _ := h.Subscribe("p2", "")
	h.Publish(DockerEvent{Profile: "p1", Type: "image", Action: "pull"})
	h.Publish(DockerEventsDropped{Profile: "p1"})
	if len(a.C) != 2 || len(b.C) != 0 {
		t.Fatalf("p1 got %d, p2 got %d", len(a.C), len(b.C))
	}
	if f := string(<-a.C); !strings.Contains(f, "event: docker.event\n") {
		t.Fatalf("frame = %q", f)
	}
	if f := string(<-a.C); !strings.Contains(f, "event: docker.events_dropped\n") {
		t.Fatalf("frame = %q", f)
	}
}
