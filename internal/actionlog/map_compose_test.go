package actionlog

import (
	"strings"
	"testing"

	"github.com/dlusignan/colima-ui/internal/operations"
)

func TestComposeRowsUseTheTasksCountsOnly(t *testing.T) {
	for _, c := range []struct {
		action  operations.Action
		state   operations.State
		detail  string
		subject string
		name    string
		outcome string
		want    string
	}{
		{operations.ActionComposeStart, operations.StateSucceeded, "project=web started=3 skipped=0 failed=0 of 3", "web", "docker.compose.start", OutcomeSuccess, "project=web started=3 skipped=0 failed=0 of 3"},
		{operations.ActionComposeStop, operations.StateFailed, "project=web not run", "web", "docker.compose.stop", OutcomeFailed, "project=web not run"},
		{operations.ActionComposeRestart, operations.StateCancelled, "project=web stopped=1 started=0 skipped=0 failed=0 of 3", "web", "docker.compose.restart", OutcomeCancelled, "project=web stopped=1 started=0 skipped=0 failed=0 of 3"},
		{operations.ActionComposeRemove, operations.StateSucceeded, "", "web", "docker.compose.remove", OutcomeSuccess, "project=web"},
		// Text that is not plain printable ASCII is never stored.
		{operations.ActionComposeRemove, operations.StateFailed, "project=web\nsecret", "web", "docker.compose.remove", OutcomeFailed, "project=web"},
		{operations.ActionComposeRemove, operations.StateFailed, "p​q", "w​x", "docker.compose.remove", OutcomeFailed, ""},
		{operations.ActionComposeStart, operations.StateFailed, strings.Repeat("a", 300), "web", "docker.compose.start", OutcomeFailed, "project=web"},
	} {
		s := summary(c.action, c.state, intp(1))
		s.Subject, s.TaskDetail = c.subject, c.detail
		e, ok := entryForJob(s)
		if !ok || e.Action != c.name || e.Outcome != c.outcome {
			t.Fatalf("%+v: got %+v %v", c, e, ok)
		}
		got := ""
		if e.Detail != nil {
			got = *e.Detail
		}
		if got != c.want {
			t.Fatalf("%+v: detail %q", c, got)
		}
	}
	if _, ok := entryForJob(summary(operations.ActionComposeStart, operations.StateRunning, nil)); ok {
		t.Fatal("running job mapped")
	}
}
