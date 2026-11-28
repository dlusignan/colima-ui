package dockerevents

import (
	"log/slog"
	"sync"
	"time"
)

// logOnce warns when a profile's events become unavailable and logs one line
// when they recover, and nothing in between. It is also rate limited: a new
// outage within every of the last warning is not logged, and its recovery is
// not logged either, so an engine that flaps cannot fill the log.
type logOnce struct {
	log   *slog.Logger
	every time.Duration
	now   func() time.Time
	mu    sync.Mutex
	state map[string]*outage
}

type outage struct {
	bad      bool      // an outage is going on
	warned   bool      // this outage was logged
	lastWarn time.Time // zero: never
}

func newLogOnce(l *slog.Logger, every time.Duration, now func() time.Time) *logOnce {
	return &logOnce{log: l, every: every, now: now, state: map[string]*outage{}}
}

// set records the current state of a profile's stream.
func (l *logOnce) set(profile string, bad bool, msg string, err error) {
	l.mu.Lock()
	st := l.state[profile]
	if st == nil {
		st = &outage{}
		l.state[profile] = st
	}
	var warn, recovered bool
	switch {
	case bad && !st.bad:
		st.bad = true
		if st.lastWarn.IsZero() || l.now().Sub(st.lastWarn) >= l.every {
			st.warned, st.lastWarn, warn = true, l.now(), true
		} else {
			st.warned = false
		}
	case !bad && st.bad:
		st.bad = false
		recovered = st.warned
		st.warned = false
	}
	l.mu.Unlock()
	if warn {
		attrs := []any{"profile", profile}
		if err != nil {
			attrs = append(attrs, "error", err)
		}
		l.log.Warn(msg, attrs...)
	}
	if recovered {
		l.log.Info("recovered: "+msg, "profile", profile)
	}
}

// forget drops the state of a profile without logging.
func (l *logOnce) forget(profile string) {
	l.mu.Lock()
	delete(l.state, profile)
	l.mu.Unlock()
}
