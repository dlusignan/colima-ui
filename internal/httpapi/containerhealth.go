package httpapi

import (
	"context"
	"sync"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

// Bounds of the list enrichment. Variables only so tests can change them.
var (
	// healthMaxContainers caps the containers enriched per request.
	healthMaxContainers = 100
	// healthMaxInFlight caps concurrent inspect calls.
	healthMaxInFlight = 8
	// healthBudget is the one shared time budget of the whole enrichment.
	healthBudget = 3 * time.Second
	// healthTTL is how long an enrichment result is reused.
	healthTTL = 10 * time.Second
	// healthNow is the clock of the cache.
	healthNow = time.Now
)

// containerHealth is the three crash figures of one container. A nil pointer
// on the wire (see healthJSON) means unknown.
type containerHealth struct {
	RestartCount int
	OOMKilled    bool
	ExitCode     int
	// Health is Docker's health status, "" for no health check.
	Health string
}

type healthKey struct{ fullID, state string }

type healthEntry struct {
	h  containerHealth
	at time.Time
}

// healthCache holds enrichment results per profile, keyed by full container id
// and state string, so a container that changes state is read again. Entries
// of containers that left the list are dropped on the next request.
type healthCache struct {
	mu       sync.Mutex
	profiles map[string]map[healthKey]healthEntry
}

func (c *healthCache) get(profile string, k healthKey) (containerHealth, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.profiles[profile][k]
	if !ok || healthNow().Sub(e.at) >= healthTTL {
		return containerHealth{}, false
	}
	return e.h, true
}

func (c *healthCache) put(profile string, k healthKey, h containerHealth) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.profiles == nil {
		c.profiles = map[string]map[healthKey]healthEntry{}
	}
	if c.profiles[profile] == nil {
		c.profiles[profile] = map[healthKey]healthEntry{}
	}
	c.profiles[profile][k] = healthEntry{h: h, at: healthNow()}
}

// prune drops the entries of the profile that are expired or not in keep.
func (c *healthCache) prune(profile string, keep map[healthKey]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.profiles[profile]
	now := healthNow()
	for k, e := range m {
		if !keep[k] || now.Sub(e.at) >= healthTTL {
			delete(m, k)
		}
	}
}

// enrich reads restart count, OOM flag and exit code for the listed containers
// (Docker's list does not carry them). It inspects the first
// healthMaxContainers containers that are not in state "created" and have a
// full id, at most healthMaxInFlight at a time, under one shared healthBudget.
// The result is indexed like list; a nil entry is unknown: skipped, failed or
// out of time. It never fails the request and decodes nothing but the
// integers and the boolean (see dockerc.ContainerDetail), never error text.
func (c *healthCache) enrich(ctx context.Context, profile string, client dockerc.Client, list []dockerc.Container) []*containerHealth {
	out := make([]*containerHealth, len(list))
	type job struct {
		idx int
		key healthKey
	}
	var jobs []job
	keep := map[healthKey]bool{}
	for i, ct := range list {
		if len(keep) >= healthMaxContainers {
			break
		}
		if ct.State == "created" || !dockerc.ValidContainerID(ct.FullID) {
			continue
		}
		k := healthKey{ct.FullID, ct.State}
		keep[k] = true
		if h, ok := c.get(profile, k); ok {
			out[i] = &h
			continue
		}
		jobs = append(jobs, job{i, k})
	}
	c.prune(profile, keep)
	if len(jobs) == 0 {
		return out
	}

	bctx, cancel := context.WithTimeout(ctx, healthBudget)
	defer cancel()
	sem := make(chan struct{}, healthMaxInFlight)
	var wg sync.WaitGroup
loop:
	for _, j := range jobs {
		select {
		case sem <- struct{}{}:
		case <-bctx.Done():
			break loop
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			d, err := client.InspectContainer(bctx, j.key.fullID)
			if err != nil {
				return
			}
			h := containerHealth{RestartCount: max(d.RestartCount, 0), OOMKilled: d.OOMKilled, ExitCode: d.ExitCode, Health: d.Health}
			c.put(profile, j.key, h)
			out[j.idx] = &h // each goroutine owns its own index
		}()
	}
	// wg.Wait relies on InspectContainer honouring bctx (the shared budget and
	// the request's cancellation): a client that ignored it would hold the
	// request past healthBudget.
	wg.Wait()
	return out
}
