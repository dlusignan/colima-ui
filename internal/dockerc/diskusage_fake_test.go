package dockerc

import (
	"context"
)

// Methods of the Docker client interface that this package's fake does not
// use (kept apart from the rest of the fake).
func (f *fakeClient) DiskUsageDetail(context.Context) (DiskUsageDetail, error) {
	return DiskUsageDetail{}, nil
}

func (f *fakeClient) PruneBuildCache(context.Context) (BuildCachePruneResult, error) {
	return BuildCachePruneResult{}, nil
}
