package httpapi

import (
	"context"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

// Methods of the Docker client interface that this package's fake does not
// use (kept apart from the rest of the fake).
func (f *fakeDockerClient) DiskUsageDetail(context.Context) (dockerc.DiskUsageDetail, error) {
	return dockerc.DiskUsageDetail{}, nil
}

func (f *fakeDockerClient) PruneBuildCache(context.Context) (dockerc.BuildCachePruneResult, error) {
	return dockerc.BuildCachePruneResult{}, nil
}

func (f *fakeDockerClient) RunImage(context.Context, string, dockerc.RunSpec) (dockerc.RunResult, error) {
	return dockerc.RunResult{}, nil
}
