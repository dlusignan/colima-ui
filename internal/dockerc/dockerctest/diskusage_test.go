package dockerctest

import (
	"context"
	"errors"
	"testing"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

func TestFakeDiskUsageDetailAndBuildCachePrune(t *testing.T) {
	n := 3
	f := &Fake{
		DiskDetail:      dockerc.DiskUsageDetail{Images: dockerc.UsageCategory{Count: 2}},
		BuildCachePrune: dockerc.BuildCachePruneResult{RemovedCount: &n, Complete: true},
	}
	ctx := context.Background()
	if d, err := f.DiskUsageDetail(ctx); err != nil || d.Images.Count != 2 {
		t.Fatalf("DiskUsageDetail = %+v, %v", d, err)
	}
	if r, err := f.PruneBuildCache(ctx); err != nil || *r.RemovedCount != 3 || !r.Complete {
		t.Fatalf("PruneBuildCache = %+v, %v", r, err)
	}
	if len(f.CallsTo("DiskUsageDetail")) != 1 || len(f.CallsTo("PruneBuildCache")) != 1 {
		t.Fatalf("calls = %+v", f.Calls())
	}
	boom := errors.New("boom")
	f.FailWith("DiskUsageDetail", boom)
	f.FailWith("PruneBuildCache", boom)
	if d, err := f.DiskUsageDetail(ctx); err == nil || d.Images.Count != 0 {
		t.Errorf("DiskUsageDetail after failure = %+v, %v", d, err)
	}
	if r, err := f.PruneBuildCache(ctx); err == nil || r.RemovedCount != nil || r.Complete {
		t.Errorf("PruneBuildCache after failure = %+v, %v", r, err)
	}
}

func TestFakePruneHookRunsAfterRecording(t *testing.T) {
	f := &Fake{}
	boom := errors.New("boom")
	var seen []string
	f.PruneHook = func(_ context.Context, method string) error {
		seen = append(seen, method)
		if method == "PruneNetworks" {
			return boom
		}
		return nil
	}
	ctx := context.Background()
	_, _ = f.PruneContainers(ctx)
	if _, err := f.PruneNetworks(ctx); !errors.Is(err, boom) {
		t.Fatalf("PruneNetworks err = %v", err)
	}
	_, _ = f.PruneImages(ctx, false)
	_, _ = f.PruneBuildCache(ctx)
	if len(seen) != 4 || len(f.CallsTo("PruneNetworks")) != 1 {
		t.Fatalf("seen = %v", seen)
	}
}
