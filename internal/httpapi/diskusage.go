package httpapi

import (
	"context"
	"net/http"
	"strconv"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

// buildCachePruneConfirmation is the fixed string a build cache prune must
// carry. It is compared exactly: no trimming, no case folding.
const buildCachePruneConfirmation = "delete-build-cache"

// usageCategoryJSON is one category of the usage answer. TotalBytes and
// ReclaimableBytes are null when Docker reports the figure as unknown or
// negative, or when it cannot be summed without overflow.
type usageCategoryJSON struct {
	TotalBytes       *int64 `json:"totalBytes"`
	ReclaimableBytes *int64 `json:"reclaimableBytes"`
	Count            int    `json:"count"`
}

// dockerUsageJSON is the answer of the usage route.
type dockerUsageJSON struct {
	Images     usageCategoryJSON `json:"images"`
	Containers usageCategoryJSON `json:"containers"`
	Volumes    usageCategoryJSON `json:"volumes"`
	BuildCache usageCategoryJSON `json:"buildCache"`
}

// buildCachePruneJSON is the prune answer. RemovedCount and ReclaimedBytes are
// null, and ResultComplete false, when the prune ran but Docker's answer could
// not be read; the cache is gone anyway.
type buildCachePruneJSON struct {
	RemovedCount   *int   `json:"removedCount"`
	ReclaimedBytes *int64 `json:"reclaimedBytes"`
	ResultComplete bool   `json:"resultComplete"`
}

// WithDiskUsage registers the Docker disk usage routes:
//
//	GET  /api/profiles/{name}/docker/usage
//	POST /api/profiles/{name}/docker/build-cache/prune
//
// Both go through the shared Docker write rules (dockerwrite.go). The usage
// read is marked ReadOnly: no busy check and no action log row. The prune has
// the busy check, the strict confirmation body and an action log row.
func WithDiskUsage(gate ProfileGate, docker dockerc.Provider, busy ConfigBusy, audit ActionRecorder) Option {
	r := &diskUsageRoutes{w: newDockerWriter(gate, docker, busy, audit)}
	return func(rt *Router) {
		rt.Handle("GET /api/profiles/{name}/docker/usage", r.usage)
		rt.Handle("POST /api/profiles/{name}/docker/build-cache/prune", r.pruneBuildCache)
	}
}

type diskUsageRoutes struct{ w *dockerWriter }

func usageCategory(c dockerc.UsageCategory) usageCategoryJSON {
	return usageCategoryJSON{TotalBytes: c.TotalBytes, ReclaimableBytes: c.ReclaimableBytes, Count: c.Count}
}

// usage: GET /api/profiles/{name}/docker/usage. One /system/df call, which can
// be slow on a large engine; a failure is an error, never a partial answer.
func (d *diskUsageRoutes) usage(w http.ResponseWriter, r *http.Request) error {
	var out dockerUsageJSON
	return d.w.serve(w, r, writeSpec{
		Action: "docker.usage.read", ReadOnly: true,
		Plan: func() (writePlan, error) {
			return writePlan{Result: &out, Run: func(ctx context.Context, c dockerc.Client) error {
				u, err := c.DiskUsageDetail(ctx)
				if err != nil {
					return err
				}
				out = dockerUsageJSON{
					Images: usageCategory(u.Images), Containers: usageCategory(u.Containers),
					Volumes: usageCategory(u.Volumes), BuildCache: usageCategory(u.BuildCache),
				}
				return nil
			}}, nil
		},
	})
}

// pruneBuildCache: POST /api/profiles/{name}/docker/build-cache/prune. It
// deletes the whole build cache, so the body must be
// {"confirm":"delete-build-cache"}: an empty body, a missing key or any other
// string is a 422 naming confirm and Docker is not reached. No filters exist.
func (d *diskUsageRoutes) pruneBuildCache(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Confirm string }
	var out buildCachePruneJSON
	return d.w.serve(w, r, writeSpec{
		Action: "docker.buildcache.prune", Timeout: pruneRouteTimeout, EmptyBodyIsObject: true,
		BodyLimit: 1 << 10, Body: map[string]any{"confirm": &in.Confirm},
		Plan: func() (writePlan, error) {
			if in.Confirm != buildCachePruneConfirmation {
				return writePlan{}, errInvalidRequest(map[string]string{
					"confirm": "Send the confirmation text to delete the build cache.",
				})
			}
			var count *int
			return writePlan{
				Result: &out,
				Run: func(ctx context.Context, c dockerc.Client) error {
					res, err := c.PruneBuildCache(ctx)
					if err != nil {
						return err
					}
					count = res.RemovedCount
					out = buildCachePruneJSON{
						RemovedCount: res.RemovedCount, ReclaimedBytes: res.ReclaimedBytes, ResultComplete: res.Complete,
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
