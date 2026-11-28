package operations

import (
	"context"
	"errors"
	"testing"
)

// RefuseWhileProfileBusy refuses a task while a colima job holds the slot of the
// SAME profile, with that job's id, and lets it through on other profiles and
// while an exclusive hold (no job) is in place.
func TestTaskRefusedWhileALifecycleJobRunsOnTheProfile(t *testing.T) {
	m, _, _ := newTestManager(t, nil)
	run := func(ctx context.Context, _ func(string)) error { <-ctx.Done(); return ctx.Err() }
	req := func(profile string) TaskRequest {
		return TaskRequest{Action: ActionDockerCleanup, Profile: profile, Subject: DockerCleanupSubject,
			RefuseWhileProfileBusy: true, Run: run}
	}
	job, err := m.Submit(Request{Action: ActionStart, Profile: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	var blocked *TaskBlockedError
	if _, err := m.SubmitTask(req("dev")); !errors.As(err, &blocked) || blocked.JobID != job.ID || blocked.Profile != "dev" {
		t.Fatalf("err = %v", err)
	}
	// Another profile is unaffected.
	other, err := m.SubmitTask(req("other"))
	if err != nil {
		t.Fatalf("other profile: %v", err)
	}
	// A second clean-up on the same profile is the duplicate error with the id.
	var busy *TaskBusyError
	if _, err := m.SubmitTask(req("other")); !errors.Is(err, ErrDuplicateTask) || !errors.As(err, &busy) || busy.JobID != other.ID {
		t.Fatalf("duplicate: %v", err)
	}
	// Without the flag the same request is not refused.
	r := req("dev")
	r.RefuseWhileProfileBusy = false
	if _, err := m.SubmitTask(r); err != nil {
		t.Fatalf("flag off: %v", err)
	}
	if _, err := m.Cancel(context.Background(), job.ID); err != nil {
		t.Fatal(err)
	}
	// An exclusive hold carries no job, so it does not refuse.
	held, err := m.TryExclusive("held", func() error {
		_, err := m.SubmitTask(TaskRequest{Action: ActionDockerCleanup, Profile: "held",
			Subject: DockerCleanupSubject, RefuseWhileProfileBusy: true,
			Run: func(context.Context, func(string)) error { return nil }})
		return err
	})
	if !held || err != nil {
		t.Fatalf("exclusive hold: %v %v", held, err)
	}
	eventually(t, "tasks to end", func() bool {
		_, ok := m.TaskRunning("held")
		return !ok
	})
}
