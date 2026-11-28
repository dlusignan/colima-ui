package dockerevents

import (
	"errors"
	"log/slog"
	"testing"
	"time"
)

func TestLogOnceRateLimitsFlapping(t *testing.T) {
	lc := &logCapture{}
	now := time.Unix(1700000000, 0)
	l := newLogOnce(slog.New(lc), 5*time.Minute, func() time.Time { return now })
	err := errors.New("down")
	l.set("p", true, "msg", err)
	l.set("p", true, "msg", err) // same outage: silent
	l.set("p", false, "msg", nil)
	if lc.count(slog.LevelWarn) != 1 || lc.count(slog.LevelInfo) != 1 {
		t.Fatalf("warn %d info %d", lc.count(slog.LevelWarn), lc.count(slog.LevelInfo))
	}
	now = now.Add(time.Minute)
	l.set("p", true, "msg", err)  // flapping: no warning ...
	l.set("p", false, "msg", nil) // ... and no recovery line
	if lc.count(slog.LevelWarn) != 1 || lc.count(slog.LevelInfo) != 1 {
		t.Fatalf("flap: warn %d info %d", lc.count(slog.LevelWarn), lc.count(slog.LevelInfo))
	}
	now = now.Add(5 * time.Minute)
	l.set("p", true, "msg", err)
	l.set("p", false, "msg", nil)
	if lc.count(slog.LevelWarn) != 2 || lc.count(slog.LevelInfo) != 2 {
		t.Fatalf("later: warn %d info %d", lc.count(slog.LevelWarn), lc.count(slog.LevelInfo))
	}
}
