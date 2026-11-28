// Package dockerevents is the Docker events watcher: for each running Docker
// profile it keeps one stream of the engine's events open (through
// dockerc.EventStreamer) and publishes minimal docker.event messages on the
// event hub, so the UI can refetch a list when something changed instead of
// only polling.
//
// Lifecycle. The sampler tells the watcher which profiles are running Docker
// (Watcher.Sync, called from the sampler's profile refresh). A profile that
// drops out of that set, or the whole watcher (Stop), cancels its goroutines,
// and Stop joins them. A stream that ends or fails is reopened with an
// exponential backoff from 1 s to 30 s with jitter, which resets only after a
// connection that delivered an event or lived 60 s. The request has no since,
// so Docker sends only new events and nothing is replayed. A healthy stream is
// also closed and opened again every 5 minutes, so a half-open socket cannot
// stay silent forever.
//
// Bounds and ordering. Each profile has one reader goroutine (the stream) and
// one publisher goroutine. They share a queue of at most 256 events: when the
// engine is faster than the hub, the oldest events are dropped. Every open of
// the stream, a lost stream and an overflow produce one
// docker.events_dropped, published before the events of the same batch, and
// the UI refetches on it. Container state transitions are never coalesced, so
// the last message shows the real end state; only health_status and image,
// volume and network events are merged within 250 ms (the latter by the
// engine's object id, which is never published). Publishing never blocks
// (events.Hub drops a slow SSE client), and the reader never waits for the
// publisher.
//
// Failure. Docker's events being unavailable never affects the rest of the
// app. A stopped VM is not an outage: after a stream error the watcher probes
// the profile first and stays quiet when the VM is gone. A failed reconnect
// logs one warning (at most one per 5 minutes per profile) and recovery one
// line. The cached client is dropped only when the connection broke while the
// VM still runs. No raw Docker text is logged or published: events are
// reduced by dockerc.
//
// The design is task E1 of docs/superpowers/plans/2026-11-28-docker-batch-two.md.
package dockerevents
