package dockerc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
)

// UsageCategory is the disk accounting of one kind of Docker object. A nil
// figure is unknown: Docker reported -1 or no value for an entry the figure
// needs, the value did not fit an int64, or a sum would overflow. Count is
// always known.
type UsageCategory struct {
	TotalBytes       *int64
	ReclaimableBytes *int64
	Count            int
}

// DiskUsageDetail is the engine's disk accounting per category, with what a
// prune of that category could free.
type DiskUsageDetail struct {
	Images     UsageCategory
	Containers UsageCategory
	Volumes    UsageCategory
	BuildCache UsageCategory
}

// dfSize reads one /system/df number. A value that is null, not an integer or
// beyond an int64 reads as unknown (-1), so one odd entry cannot fail the whole
// read; the sums below turn it into a nil figure. A field behind a *dfSize that
// is missing is unknown too; a plain dfSize field that is missing is 0, for the
// two sizes Docker leaves out when they are 0 (SizeRw, build cache Size).
type dfSize int64

func (s *dfSize) UnmarshalJSON(b []byte) error {
	n, err := strconv.ParseInt(string(bytes.TrimSpace(b)), 10, 64)
	if err != nil || n < 0 {
		n = -1
	}
	*s = dfSize(n)
	return nil
}

// known returns the value of a figure, false for a missing or unknown one.
func (s *dfSize) known() (int64, bool) {
	if s == nil || *s < 0 {
		return 0, false
	}
	return int64(*s), true
}

// usageSum adds figures and goes unknown (ok false) when one is unknown or the
// sum would overflow.
type usageSum struct {
	n  int64
	ok bool
}

func newUsageSum() usageSum { return usageSum{ok: true} }

func (u *usageSum) add(v int64, known bool) {
	if !u.ok {
		return
	}
	if !known || v < 0 || u.n > math.MaxInt64-v {
		u.ok = false
		return
	}
	u.n += v
}

func (u *usageSum) unknown() { u.ok = false }

func (u usageSum) ptr() *int64 {
	if !u.ok {
		return nil
	}
	n := u.n
	return &n
}

// DiskUsageDetail reads /system/df once and works out, per category, the total,
// what is reclaimable and the count. It follows what the matching prune
// removes, so the figure is what a clean-up could free, not a promise:
//
//  1. Images: total is Docker's LayersSize (shared layers once). Reclaimable is
//     the total minus the unique size (Size minus SharedSize) of every image
//     some container uses, the formula of docker system df. Images no container
//     uses are the reclaimable part.
//  2. Containers: total is the sum of the writable layers (SizeRw); reclaimable
//     is the part of stopped containers (created, exited, dead; a state this
//     client does not know counts as in use).
//  3. Volumes: total is the sum of the volume sizes; reclaimable is the part of
//     volumes no container references (RefCount 0).
//  4. Build cache: total is the sum of the sizes of records not shared with
//     image layers; reclaimable is the part of those not in use. A record
//     with no Shared flag makes both unknown.
//
// A figure that needs an entry Docker reports as unknown or negative is nil.
func (c *httpClient) DiskUsageDetail(ctx context.Context) (DiskUsageDetail, error) {
	var raw struct {
		LayersSize *dfSize `json:"LayersSize"`
		Images     []struct {
			Size       *dfSize `json:"Size"`
			SharedSize *dfSize `json:"SharedSize"`
			Containers *dfSize `json:"Containers"`
		} `json:"Images"`
		Containers []struct {
			SizeRw dfSize `json:"SizeRw"` // omitted by Docker when 0
			State  string `json:"State"`
		} `json:"Containers"`
		Volumes []struct {
			UsageData *struct {
				Size     *dfSize `json:"Size"`
				RefCount *dfSize `json:"RefCount"`
			} `json:"UsageData"`
		} `json:"Volumes"`
		BuildCache []struct {
			Size   dfSize `json:"Size"` // omitted by Docker when 0
			InUse  *bool  `json:"InUse"`
			Shared *bool  `json:"Shared"`
		} `json:"BuildCache"`
	}
	if err := c.get(ctx, c.diskUsageTimeout, "/system/df", nil, &raw); err != nil {
		if errors.Is(err, ErrContainerNotFound) {
			return DiskUsageDetail{}, fmt.Errorf("%w: unexpected status 404", ErrDockerUnavailable)
		}
		return DiskUsageDetail{}, err
	}
	var out DiskUsageDetail

	// Images.
	out.Images.Count = len(raw.Images)
	if total, ok := raw.LayersSize.known(); ok {
		out.Images.TotalBytes = &total
		used := newUsageSum()
		for _, i := range raw.Images {
			n, inUse := i.Containers.known()
			switch {
			case !inUse:
				used.unknown() // cannot tell whether a container uses it
			case n > 0:
				size, ok1 := i.Size.known()
				shared, ok2 := i.SharedSize.known()
				if !ok1 || !ok2 || shared > size {
					used.unknown()
				} else {
					used.add(size-shared, true)
				}
			}
		}
		if used.ok && used.n <= total {
			r := total - used.n
			out.Images.ReclaimableBytes = &r
		}
	}

	// Containers.
	out.Containers.Count = len(raw.Containers)
	total, rec := newUsageSum(), newUsageSum()
	for _, ct := range raw.Containers {
		n, ok := ct.SizeRw.known()
		total.add(n, ok)
		if ct.State == "created" || ct.State == "exited" || ct.State == "dead" {
			rec.add(n, ok)
		}
	}
	out.Containers.TotalBytes, out.Containers.ReclaimableBytes = total.ptr(), rec.ptr()

	// Volumes.
	out.Volumes.Count = len(raw.Volumes)
	total, rec = newUsageSum(), newUsageSum()
	for _, v := range raw.Volumes {
		if v.UsageData == nil {
			total.unknown()
			rec.unknown()
			continue
		}
		n, ok := v.UsageData.Size.known()
		total.add(n, ok)
		refs, refsKnown := v.UsageData.RefCount.known()
		switch {
		case !refsKnown:
			rec.unknown()
		case refs == 0:
			rec.add(n, ok)
		}
	}
	out.Volumes.TotalBytes, out.Volumes.ReclaimableBytes = total.ptr(), rec.ptr()

	// Build cache.
	out.BuildCache.Count = len(raw.BuildCache)
	total, rec = newUsageSum(), newUsageSum()
	for _, b := range raw.BuildCache {
		// Records shared with image layers are left out of both figures, as
		// docker system df does: pruning them frees nothing while the images
		// remain. Count still holds every record.
		if b.Shared == nil {
			total.unknown()
			rec.unknown()
			continue
		}
		if *b.Shared {
			continue
		}
		n, ok := b.Size.known()
		total.add(n, ok)
		switch {
		case b.InUse == nil:
			rec.unknown()
		case !*b.InUse:
			rec.add(n, ok)
		}
	}
	out.BuildCache.TotalBytes, out.BuildCache.ReclaimableBytes = total.ptr(), rec.ptr()
	return out, nil
}

// BuildCachePruneResult is the outcome of a build cache prune. Docker has
// already removed the records when this is built, so an answer that cannot be
// read is not an error: it is a result with Complete false. The record ids
// Docker lists are not kept, only their count.
type BuildCachePruneResult struct {
	RemovedCount   *int   // how many cache records Docker says it deleted; nil when unknown
	ReclaimedBytes *int64 // nil when unknown
	Complete       bool   // false when RemovedCount or ReclaimedBytes is unknown
}

// PruneBuildCache removes the whole build cache: POST /build/prune?all=1, no
// other query value and no filters, so no keep-storage and no age limit. The
// engine skips records a running build uses. `all=1` is what the published
// Docker Engine API v1.41 description of POST /build/prune calls "Remove all
// types of build cache"; without it Docker keeps the records it may reuse. A
// 200 means the prune ran; an answer that is then too large, not JSON, cut off
// by a dropped connection or carrying a SpaceReclaimed that does not fit an
// int64 still succeeds and reports what is unknown (Complete), because failing
// would tell the user nothing happened after the cache is gone.
func (c *httpClient) PruneBuildCache(ctx context.Context) (BuildCachePruneResult, error) {
	var raw struct {
		Deleted []json.RawMessage `json:"CachesDeleted"`
		Space   json.RawMessage   `json:"SpaceReclaimed"`
	}
	q := url.Values{"all": {"1"}}
	err := c.post(ctx, pruneTimeout, fixedTarget("/build/prune"), q, nil, &raw, 200)
	if errors.Is(err, errUnusableAnswer) {
		return BuildCachePruneResult{}, nil
	}
	if err != nil {
		return BuildCachePruneResult{}, err
	}
	count := len(raw.Deleted)
	out := BuildCachePruneResult{RemovedCount: &count, Complete: true}
	if n, perr := strconv.ParseInt(strings.TrimSpace(string(raw.Space)), 10, 64); perr == nil {
		out.ReclaimedBytes = ptr(nonNeg(n))
	} else {
		out.Complete = false
	}
	return out, nil
}
