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
// exponential backoff from 1 s to 30 s with jitter, and every reopen starts
// at the connection time, so old events are never replayed. The backoff
// resets once a connection lived for a while.
//
// Bounds. Each profile has one reader goroutine (the stream) and one
// publisher goroutine. They share a queue of at most 256 events: when the
// engine is faster than the hub, the oldest events are dropped and one
// docker.events_dropped message follows the rest, which tells the UI to
// refresh. A repeat of the same (type, action, id) within 250 ms is
// coalesced into the first, so the UI treats every message as a hint to
// refetch, not as state. Publishing never blocks (events.Hub drops a slow
// SSE client), and the reader never waits for the publisher. A gap after a
// reconnect also produces docker.events_dropped.
//
// Failure. Docker's events being unavailable never affects the rest of the
// app. It is logged once per outage at warn level and once on recovery. No
// raw Docker text is logged or published: events are reduced by dockerc.
//
// The design is task E1 of docs/superpowers/plans/2026-11-28-docker-batch-two.md.
package dockerevents
