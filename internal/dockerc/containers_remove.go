package dockerc

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// ContainerPruneResult is the outcome of a container prune. Docker has already
// removed the containers when this is built, so an answer that cannot be read is
// not an error: it is a result with Complete false.
type ContainerPruneResult struct {
	Removed        []string // short ids of valid answers, sorted, at most maxPrunedNames; never nil
	RemovedCount   *int     // how many containers Docker says it deleted; nil when unknown
	Truncated      bool     // Removed lists fewer ids than RemovedCount
	ReclaimedBytes *int64   // nil when unknown
	Complete       bool     // false when RemovedCount or ReclaimedBytes is unknown
}

// removableStates are the container states RemoveContainer lets through to
// Docker: only a container that is certainly not running. Anything else,
// including a state this client cannot read, is refused (fail closed).
var removableStates = map[string]bool{"created": true, "exited": true, "dead": true}

// StateCheckError wraps a failure of the state read that RemoveContainer makes
// before its DELETE. No DELETE was sent when it is returned, so the container
// is certainly unchanged; the wrapped error (not found, Docker unavailable,
// timeout) still matches errors.Is as before.
type StateCheckError struct{ Err error }

func (e *StateCheckError) Error() string { return e.Err.Error() }
func (e *StateCheckError) Unwrap() error { return e.Err }

// RemoveContainer removes one stopped container by full id (ValidContainerID;
// anything else gives ErrBadName before any request). It never forces and never
// removes volumes or links: force=0, v=0 and link=0 are sent explicitly. The
// container's state is read first (InspectContainer): a running, paused,
// restarting or removing container, or one in a state that cannot be read, gives
// ErrConflict without a DELETE. The container can still change between that
// read and the DELETE, so Docker's own 409 (and 403) also give ErrConflict. An
// unknown id gives ErrObjectNotFound, also when it vanished after the check. A failed state read is a *StateCheckError (no DELETE was sent).
func (c *httpClient) RemoveContainer(ctx context.Context, id string) error {
	t, err := containerTarget(id, "")
	if err != nil {
		return err
	}
	d, err := c.InspectContainer(ctx, id)
	if err != nil {
		return &StateCheckError{Err: err}
	}
	if !removableStates[d.Status] {
		return ErrConflict
	}
	q := url.Values{"force": {"0"}, "v": {"0"}, "link": {"0"}}
	return c.delete(ctx, writeTimeout, t, q, nil, 204)
}

// PruneContainers removes every stopped container at the moment it runs. No
// filters are sent. A 200 means the prune ran; if Docker's answer is then too
// large, not JSON, cut off by a dropped connection, or carries a SpaceReclaimed
// that does not fit an int64, the call still succeeds and reports what is
// unknown (Complete), because failing would tell the user nothing happened after
// their containers are gone. Docker lists ids, not names; only valid full ids
// are kept, as short ids.
func (c *httpClient) PruneContainers(ctx context.Context) (ContainerPruneResult, error) {
	var raw struct {
		Deleted []string        `json:"ContainersDeleted"`
		Space   json.RawMessage `json:"SpaceReclaimed"`
	}
	err := c.post(ctx, pruneTimeout, fixedTarget("/containers/prune"), nil, nil, &raw, 200)
	if errors.Is(err, errUnusableAnswer) {
		return ContainerPruneResult{Removed: []string{}}, nil
	}
	if err != nil {
		return ContainerPruneResult{}, err
	}
	count := len(raw.Deleted)
	out := ContainerPruneResult{Removed: []string{}, RemovedCount: &count, Complete: true}
	if n, perr := strconv.ParseInt(strings.TrimSpace(string(raw.Space)), 10, 64); perr == nil {
		out.ReclaimedBytes = ptr(nonNeg(n))
	} else {
		out.Complete = false
	}
	for _, id := range raw.Deleted {
		if ValidContainerID(id) && len(out.Removed) < maxPrunedNames {
			out.Removed = append(out.Removed, id[:12])
		}
	}
	out.Truncated = len(out.Removed) < count
	sort.Strings(out.Removed)
	return out, nil
}

func ptr[T any](v T) *T { return &v }
