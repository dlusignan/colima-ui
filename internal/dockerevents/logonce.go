package dockerevents

import (
	"log/slog"
	"sync"
)

// logOnce warns when a profile's events become unavailable and logs one line
// when they recover, and nothing in between, so an outage is one warning and
// not one per retry (the same idea as the sampler's).
type logOnce struct {
	log *slog.Logger
	mu  sync.Mutex
	bad map[string]bool
}

func newLogOnce(l *slog.Logger) *logOnce { return &logOnce{log: l, bad: map[string]bool{}} }

// set records the current state of a profile's stream.
func (l *logOnce) set(profile string, bad bool, msg string, err error) {
	l.mu.Lock()
	was := l.bad[profile]
	if bad {
		l.bad[profile] = true
	} else {
		delete(l.bad, profile)
	}
	l.mu.Unlock()
	switch {
	case bad && !was:
		attrs := []any{"profile", profile}
		if err != nil {
			attrs = append(attrs, "error", err)
		}
		l.log.Warn(msg, attrs...)
	case !bad && was:
		l.log.Info("recovered: "+msg, "profile", profile)
	}
}

// forget drops the state of a profile without logging.
func (l *logOnce) forget(profile string) {
	l.mu.Lock()
	delete(l.bad, profile)
	l.mu.Unlock()
}
