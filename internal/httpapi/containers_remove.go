package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

// containerPruneConfirmation is the fixed string a container prune must carry.
const containerPruneConfirmation = "delete-stopped-containers"

// containerRemoveJSON is the answer of a container remove.
type containerRemoveJSON struct {
	Removed bool `json:"removed"`
}

// containerPruneJSON is the prune answer. Removed lists short container ids
// (Docker reports ids, not names). RemovedCount and ReclaimedBytes are null,
// and ResultComplete false, when the prune ran but Docker's answer could not be
// read; the containers are gone anyway. Truncated is true when Removed lists
// fewer ids than RemovedCount.
type containerPruneJSON struct {
	Removed        []string `json:"removed"`
	RemovedCount   *int     `json:"removedCount"`
	Truncated      bool     `json:"truncated"`
	ReclaimedBytes *int64   `json:"reclaimedBytes"`
	ResultComplete bool     `json:"resultComplete"`
}

// remove: POST /api/profiles/{name}/containers/{id}/remove. Full id and an empty
// body only. The container is never forced and its volumes stay (dockerc sends
// force=0, v=0, link=0); a container that is not stopped is refused with the
// container conflict text. The log row says removed=true when Docker removed it,
// removed=false when it refused or the container was not there, and
// removed=unknown when the outcome is not known (transport, timeout and daemon
// failures: the container may be gone).
func (c *containerActionRoutes) remove(w http.ResponseWriter, r *http.Request) error {
	var out containerRemoveJSON
	return c.w.serve(w, r, writeSpec{
		Action: "docker.container.remove", Timeout: containerActionTimeout, EmptyBodyOnly: true, ConflictMessage: containerConflictMessage,
		Plan: func() (writePlan, error) {
			id := r.PathValue("id")
			if !dockerc.ValidContainerID(id) {
				return writePlan{}, errInvalidRequest(map[string]string{"id": invalidContainerIDMessage})
			}
			short := id[:12]
			return writePlan{
				Object: id,
				Result: &out,
				Run: func(ctx context.Context, cl dockerc.Client) error {
					err := cl.RemoveContainer(ctx, id)
					out.Removed = err == nil
					return err
				},
				AuditDetailAfter: func(runErr error) string {
					switch {
					case runErr == nil:
						return short + " removed=true"
					case refusedBeforeWork(runErr):
						return short + " removed=false"
					}
					return short + " removed=unknown"
				},
			}, nil
		},
	})
}

// refusedBeforeWork reports whether err means Docker certainly did nothing.
func refusedBeforeWork(err error) bool {
	var sc *dockerc.StateCheckError
	return errors.As(err, &sc) || errors.Is(err, dockerc.ErrObjectNotFound) ||
		errors.Is(err, dockerc.ErrConflict) ||
		errors.Is(err, dockerc.ErrBadName) ||
		errors.Is(err, dockerc.ErrVMNotRunning) ||
		errors.Is(err, dockerc.ErrRuntimeNotDocker)
}

// prune: POST /api/profiles/{name}/containers/prune. It deletes every stopped
// container at the moment it runs, so the body must be
// {"confirm":"delete-stopped-containers"}: an empty body, a missing key or any
// other string is a 422 naming confirm and Docker is not reached. No filters
// exist.
func (c *containerActionRoutes) prune(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Confirm string }
	var out containerPruneJSON
	return c.w.serve(w, r, writeSpec{
		Action: "docker.container.prune", Timeout: pruneRouteTimeout, EmptyBodyIsObject: true,
		BodyLimit: 1 << 10, Body: map[string]any{"confirm": &in.Confirm},
		Plan: func() (writePlan, error) {
			if in.Confirm != containerPruneConfirmation {
				return writePlan{}, errInvalidRequest(map[string]string{
					"confirm": "Send the confirmation text to delete all stopped containers.",
				})
			}
			var count *int
			return writePlan{
				Result: &out,
				Run: func(ctx context.Context, cl dockerc.Client) error {
					res, err := cl.PruneContainers(ctx)
					if err != nil {
						return err
					}
					count = res.RemovedCount
					removed := res.Removed
					if removed == nil {
						removed = []string{}
					}
					out = containerPruneJSON{
						Removed: removed, RemovedCount: res.RemovedCount, Truncated: res.Truncated,
						ReclaimedBytes: res.ReclaimedBytes, ResultComplete: res.Complete,
					}
					return nil
				},
				AuditDetailAfter: func(runErr error) string {
					switch {
					case runErr == nil && count != nil:
						return "removed=" + strconv.Itoa(*count)
					case runErr == nil:
						return "removed=unknown"
					case refusedBeforeWork(runErr):
						return "removed=0"
					}
					return "removed=unknown"
				},
			}, nil
		},
	})
}
