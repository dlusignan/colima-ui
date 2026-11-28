package dockerc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

func detailFor(t *testing.T, body string) (DiskUsageDetail, []string) {
	t.Helper()
	var mu sync.Mutex
	var reqs []string
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reqs = append(reqs, r.Method+" "+r.URL.RequestURI())
		mu.Unlock()
		io.WriteString(w, body)
	}))
	d, err := newHTTPClient(sock).DiskUsageDetail(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return d, reqs
}

func want(t *testing.T, name string, c UsageCategory, total, reclaim *int64, count int) {
	t.Helper()
	eq := func(a, b *int64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	if !eq(c.TotalBytes, total) || !eq(c.ReclaimableBytes, reclaim) || c.Count != count {
		show := func(p *int64) string {
			if p == nil {
				return "nil"
			}
			return fmt.Sprint(*p)
		}
		t.Errorf("%s = total %s reclaim %s count %d, want total %s reclaim %s count %d", name,
			show(c.TotalBytes), show(c.ReclaimableBytes), c.Count, show(total), show(reclaim), count)
	}
}

func i64(n int64) *int64 { return &n }

func TestDiskUsageDetailAllCategories(t *testing.T) {
	// Two images share 100 bytes of layers. The in-use one is 600 with 100
	// shared (500 unique); the unused one is 400 with 100 shared. Layers total
	// 900 (600 + 400 - 100).
	d, reqs := detailFor(t, `{
	  "LayersSize": 900,
	  "Images": [
	    {"Size": 600, "SharedSize": 100, "Containers": 1},
	    {"Size": 400, "SharedSize": 100, "Containers": 0}
	  ],
	  "Containers": [
	    {"SizeRw": 10, "State": "running"},
	    {"SizeRw": 20, "State": "exited"},
	    {"SizeRw": 30, "State": "created"},
	    {"SizeRw": 40, "State": "dead"},
	    {"SizeRw": 50, "State": "paused"},
	    {"SizeRw": 60, "State": "restarting"},
	    {"SizeRw": 70, "State": "somethingnew"}
	  ],
	  "Volumes": [
	    {"UsageData": {"Size": 1000, "RefCount": 2}},
	    {"UsageData": {"Size": 200, "RefCount": 0}},
	    {"UsageData": {"Size": 30, "RefCount": 0}}
	  ],
	  "BuildCache": [
	    {"Size": 5, "InUse": true, "Shared": false},
	    {"Size": 6, "InUse": false, "Shared": false},
	    {"Size": 7, "InUse": false, "Shared": true}
	  ]
	}`)
	if len(reqs) != 1 || reqs[0] != "GET /v1.41/system/df" {
		t.Fatalf("requests = %v", reqs)
	}
	want(t, "images", d.Images, i64(900), i64(400), 2)
	want(t, "containers", d.Containers, i64(280), i64(90), 7)
	want(t, "volumes", d.Volumes, i64(1230), i64(230), 3)
	want(t, "buildCache", d.BuildCache, i64(11), i64(6), 3)
}

func TestDiskUsageDetailEmptyEngine(t *testing.T) {
	d, _ := detailFor(t, `{"LayersSize":0,"Images":null,"Containers":null,"Volumes":null,"BuildCache":null}`)
	want(t, "images", d.Images, i64(0), i64(0), 0)
	want(t, "containers", d.Containers, i64(0), i64(0), 0)
	want(t, "volumes", d.Volumes, i64(0), i64(0), 0)
	want(t, "buildCache", d.BuildCache, i64(0), i64(0), 0)
}

func TestDiskUsageDetailMissingSizesOfOmittedFields(t *testing.T) {
	// Docker leaves SizeRw and the build cache Size out when they are 0.
	d, _ := detailFor(t, `{"LayersSize":0,
	  "Containers":[{"State":"exited"},{"SizeRw":5,"State":"exited"}],
	  "BuildCache":[{"InUse":false,"Shared":false},{"Size":3,"InUse":false,"Shared":false}]}`)
	want(t, "containers", d.Containers, i64(5), i64(5), 2)
	want(t, "buildCache", d.BuildCache, i64(3), i64(3), 2)
}

func TestDiskUsageDetailUnknownAndNegativeAreNil(t *testing.T) {
	// Images: an unknown LayersSize makes both figures nil; an unknown size on
	// an unused image changes nothing; on an in-use image reclaimable is nil.
	d, _ := detailFor(t, `{"LayersSize":-1,"Images":[{"Size":1,"SharedSize":0,"Containers":0}]}`)
	want(t, "images unknown layers", d.Images, nil, nil, 1)
	d, _ = detailFor(t, `{"LayersSize":10,"Images":[{"Size":-1,"SharedSize":-1,"Containers":0}]}`)
	want(t, "images unused unknown size", d.Images, i64(10), i64(10), 1)
	d, _ = detailFor(t, `{"LayersSize":10,"Images":[{"Size":5,"SharedSize":-1,"Containers":1}]}`)
	want(t, "images used unknown shared", d.Images, i64(10), nil, 1)
	d, _ = detailFor(t, `{"LayersSize":10,"Images":[{"Size":5,"SharedSize":0,"Containers":-1}]}`)
	want(t, "images unknown users", d.Images, i64(10), nil, 1)
	// More used than the total: inconsistent, so unknown, never negative.
	d, _ = detailFor(t, `{"LayersSize":10,"Images":[{"Size":50,"SharedSize":0,"Containers":1}]}`)
	want(t, "images used above total", d.Images, i64(10), nil, 1)
	d, _ = detailFor(t, `{"LayersSize":10,"Images":[{"Size":5,"SharedSize":9,"Containers":1}]}`)
	want(t, "images shared above size", d.Images, i64(10), nil, 1)

	// Containers: unknown size of a running container leaves reclaimable known.
	d, _ = detailFor(t, `{"Containers":[{"SizeRw":-1,"State":"running"},{"SizeRw":4,"State":"exited"}]}`)
	want(t, "containers running unknown", d.Containers, nil, i64(4), 2)
	d, _ = detailFor(t, `{"Containers":[{"SizeRw":-1,"State":"exited"},{"SizeRw":4,"State":"exited"}]}`)
	want(t, "containers stopped unknown", d.Containers, nil, nil, 2)

	// Volumes: no usage data, or unknown size or refcount.
	d, _ = detailFor(t, `{"Volumes":[{"UsageData":null},{"UsageData":{"Size":1,"RefCount":0}}]}`)
	want(t, "volumes null usage", d.Volumes, nil, nil, 2)
	d, _ = detailFor(t, `{"Volumes":[{"Name":"x"}]}`)
	want(t, "volumes no usage key", d.Volumes, nil, nil, 1)
	d, _ = detailFor(t, `{"Volumes":[{"UsageData":{"Size":-1,"RefCount":2}},{"UsageData":{"Size":8,"RefCount":0}}]}`)
	want(t, "volumes unknown size in use", d.Volumes, nil, i64(8), 2)
	d, _ = detailFor(t, `{"Volumes":[{"UsageData":{"Size":9,"RefCount":-1}}]}`)
	want(t, "volumes unknown refcount", d.Volumes, i64(9), nil, 1)
	d, _ = detailFor(t, `{"Volumes":[{"UsageData":{"RefCount":0}}]}`)
	want(t, "volumes missing size", d.Volumes, nil, nil, 1)

	// Build cache: unknown size, missing InUse.
	d, _ = detailFor(t, `{"BuildCache":[{"Size":-5,"InUse":false,"Shared":false}]}`)
	want(t, "cache negative", d.BuildCache, nil, nil, 1)
	d, _ = detailFor(t, `{"BuildCache":[{"Size":5,"Shared":false}]}`)
	want(t, "cache no InUse", d.BuildCache, i64(5), nil, 1)
}

func TestDiskUsageDetailBuildCacheSharedRecordsAreNotCounted(t *testing.T) {
	// Shared records are left out of total and reclaimable (docker system df),
	// whatever their size or InUse flag, but still counted.
	d, _ := detailFor(t, `{"BuildCache":[
	  {"Size":100,"InUse":false,"Shared":true},
	  {"Size":-1,"InUse":false,"Shared":true},
	  {"Size":50,"InUse":true,"Shared":true},
	  {"Size":4,"InUse":false,"Shared":false}]}`)
	want(t, "mixed", d.BuildCache, i64(4), i64(4), 4)
	d, _ = detailFor(t, `{"BuildCache":[{"Size":100,"InUse":false,"Shared":true}]}`)
	want(t, "all shared", d.BuildCache, i64(0), i64(0), 1)
	// A record without the Shared flag: unknown.
	d, _ = detailFor(t, `{"BuildCache":[{"Size":4,"InUse":false}]}`)
	want(t, "no shared flag", d.BuildCache, nil, nil, 1)
	d, _ = detailFor(t, `{"BuildCache":[{"Size":4,"InUse":false,"Shared":null}]}`)
	want(t, "null shared flag", d.BuildCache, nil, nil, 1)
}

func TestDiskUsageDetailOddJSONValuesAreUnknownNotErrors(t *testing.T) {
	for _, v := range []string{`null`, `"7"`, `1.5`, `1e30`, `9223372036854775808`, `true`, `[]`, `{}`, `-9223372036854775809`} {
		d, _ := detailFor(t, `{"LayersSize":`+v+`,"Containers":[{"SizeRw":`+v+`,"State":"exited"}],`+
			`"Volumes":[{"UsageData":{"Size":`+v+`,"RefCount":`+v+`}}],"BuildCache":[{"Size":`+v+`,"InUse":false,"Shared":false}]}`)
		want(t, "images "+v, d.Images, nil, nil, 0)
		want(t, "containers "+v, d.Containers, nil, nil, 1)
		want(t, "volumes "+v, d.Volumes, nil, nil, 1)
		want(t, "cache "+v, d.BuildCache, nil, nil, 1)
	}
}

func TestDiskUsageDetailHugeValuesNeverOverflow(t *testing.T) {
	const max = `9223372036854775807`
	// A single max value is fine; two of them would overflow int64.
	d, _ := detailFor(t, `{"LayersSize":`+max+`,"Containers":[{"SizeRw":`+max+`,"State":"exited"}],
	  "Volumes":[{"UsageData":{"Size":`+max+`,"RefCount":0}}],"BuildCache":[{"Size":`+max+`,"InUse":false,"Shared":false}]}`)
	want(t, "images", d.Images, i64(9223372036854775807), i64(9223372036854775807), 0)
	want(t, "containers", d.Containers, i64(9223372036854775807), i64(9223372036854775807), 1)
	want(t, "volumes", d.Volumes, i64(9223372036854775807), i64(9223372036854775807), 1)
	want(t, "cache", d.BuildCache, i64(9223372036854775807), i64(9223372036854775807), 1)

	d, _ = detailFor(t, `{"LayersSize":`+max+`,
	  "Containers":[{"SizeRw":`+max+`,"State":"exited"},{"SizeRw":1,"State":"exited"}],
	  "Volumes":[{"UsageData":{"Size":`+max+`,"RefCount":0}},{"UsageData":{"Size":`+max+`,"RefCount":0}}],
	  "BuildCache":[{"Size":`+max+`,"InUse":false,"Shared":false},{"Size":`+max+`,"InUse":true,"Shared":false}],
	  "Images":[{"Size":`+max+`,"SharedSize":0,"Containers":1},{"Size":`+max+`,"SharedSize":0,"Containers":1}]}`)
	want(t, "containers overflow", d.Containers, nil, nil, 2)
	want(t, "volumes overflow", d.Volumes, nil, nil, 2)
	// The reclaimable part of the build cache fits; the total does not.
	want(t, "cache overflow", d.BuildCache, nil, i64(9223372036854775807), 2)
	want(t, "images overflow", d.Images, i64(9223372036854775807), nil, 2)
}

func TestDiskUsageDetailSharedLayersCountedOnce(t *testing.T) {
	// Three images on one 1000 byte base: each 1000 + own layers, all sharing
	// the 1000. The total is the engine's LayersSize, not the sum of sizes.
	d, _ := detailFor(t, `{"LayersSize":1300,"Images":[
	  {"Size":1100,"SharedSize":1000,"Containers":1},
	  {"Size":1100,"SharedSize":1000,"Containers":0},
	  {"Size":1100,"SharedSize":1000,"Containers":0}]}`)
	want(t, "images", d.Images, i64(1300), i64(1200), 3)
}

func TestDiskUsageDetailErrorsFailClosedWithoutDaemonText(t *testing.T) {
	for code, wantErr := range map[int]error{500: ErrDockerUnavailable, 404: ErrDockerUnavailable} {
		sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(code)
			io.WriteString(w, `{"message":"secret /home/user"}`)
		}))
		_, err := newHTTPClient(sock).DiskUsageDetail(context.Background())
		if !errors.Is(err, wantErr) || strings.Contains(fmt.Sprint(err), "secret") {
			t.Errorf("status %d: %v", code, err)
		}
	}
	// Not JSON, and an oversize answer: an error, not a guess.
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "nope") }))
	if _, err := newHTTPClient(sock).DiskUsageDetail(context.Background()); err == nil {
		t.Error("garbage answer accepted")
	}
	sock = startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"LayersSize":`+strings.Repeat("1", 200)+`}`)
	}))
	c := newHTTPClient(sock)
	c.maxBody = 50
	if _, err := c.DiskUsageDetail(context.Background()); !errors.Is(err, ErrDockerUnavailable) {
		t.Errorf("oversize: %v", err)
	}
	if _, err := newHTTPClient(t.TempDir() + "/missing.sock").DiskUsageDetail(context.Background()); !errors.Is(err, ErrDockerUnavailable) {
		t.Errorf("unreachable: %v", err)
	}
}

func pruneBuildCache(t *testing.T, code int, body string) (BuildCachePruneResult, []string, error) {
	t.Helper()
	var mu sync.Mutex
	var reqs []string
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, r.Method+" "+r.URL.EscapedPath()+"?"+r.URL.RawQuery+" body="+string(b))
		mu.Unlock()
		w.WriteHeader(code)
		io.WriteString(w, body)
	}))
	res, err := newHTTPClient(sock).PruneBuildCache(context.Background())
	return res, reqs, err
}

func TestPruneBuildCacheSendsAllOneAndNothingElse(t *testing.T) {
	res, reqs, err := pruneBuildCache(t, 200, `{"CachesDeleted":["abc","def"],"SpaceReclaimed":4096}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(reqs) != 1 || reqs[0] != "POST /v1.41/build/prune?all=1 body=" {
		t.Fatalf("requests = %v", reqs)
	}
	if !res.Complete || *res.RemovedCount != 2 || *res.ReclaimedBytes != 4096 {
		t.Fatalf("result = %+v", res)
	}
	res, _, _ = pruneBuildCache(t, 200, `{"CachesDeleted":null,"SpaceReclaimed":0}`)
	if !res.Complete || *res.RemovedCount != 0 || *res.ReclaimedBytes != 0 {
		t.Fatalf("nothing to remove: %+v", res)
	}
	res, _, _ = pruneBuildCache(t, 200, `{"CachesDeleted":["a"],"SpaceReclaimed":-9}`)
	if !res.Complete || *res.ReclaimedBytes != 0 {
		t.Fatalf("negative: %+v", res)
	}
}

func TestPruneBuildCacheUnreadableAnswerAfter200IsSuccess(t *testing.T) {
	for name, body := range map[string]string{
		"not json": `not json`, "truncated": `{"CachesDeleted":["a"`, "wrong type": `{"CachesDeleted":"a"}`,
		"empty body": ``, "not an object": `[]`,
	} {
		res, _, err := pruneBuildCache(t, 200, body)
		if err != nil || res.Complete || res.RemovedCount != nil || res.ReclaimedBytes != nil {
			t.Errorf("%s: %v %+v", name, err, res)
		}
	}
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"CachesDeleted":["`+strings.Repeat("a", 200)+`"]}`)
	}))
	c := newHTTPClient(sock)
	c.maxBody = 50
	if res, err := c.PruneBuildCache(context.Background()); err != nil || res.Complete || res.RemovedCount != nil {
		t.Fatalf("oversize: %v %+v", err, res)
	}
}

func TestPruneBuildCacheConnectionDropAfter200IsSuccess(t *testing.T) {
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "500")
		w.WriteHeader(200)
		io.WriteString(w, `{"CachesDeleted":["`)
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	res, err := newHTTPClient(sock).PruneBuildCache(context.Background())
	if err != nil || res.Complete || res.RemovedCount != nil || res.ReclaimedBytes != nil {
		t.Fatalf("drop: %v %+v", err, res)
	}
}

func TestPruneBuildCacheSpaceBeyondInt64KeepsTheCount(t *testing.T) {
	for _, space := range []string{`9223372036854775808`, `1e30`, `null`, `"7"`, `1.5`, ``} {
		body := `{"CachesDeleted":["a","b"],"SpaceReclaimed":` + space + `}`
		if space == "" {
			body = `{"CachesDeleted":["a","b"]}`
		}
		res, _, err := pruneBuildCache(t, 200, body)
		if err != nil || res.Complete || res.ReclaimedBytes != nil || *res.RemovedCount != 2 {
			t.Errorf("space %q: %v %+v", space, err, res)
		}
	}
	res, _, _ := pruneBuildCache(t, 200, `{"CachesDeleted":[],"SpaceReclaimed":9223372036854775807}`)
	if !res.Complete || *res.ReclaimedBytes != 9223372036854775807 {
		t.Fatalf("max int64: %+v", res)
	}
}

func TestPruneBuildCacheErrorStatusesStayErrors(t *testing.T) {
	for code, want := range map[int]error{500: ErrDaemon, 404: ErrObjectNotFound, 409: ErrConflict} {
		_, _, err := pruneBuildCache(t, code, `{"message":"secret /home/user"}`)
		if !errors.Is(err, want) || strings.Contains(fmt.Sprint(err), "secret") {
			t.Errorf("status %d: %v", code, err)
		}
	}
	if _, err := newHTTPClient(t.TempDir() + "/missing.sock").PruneBuildCache(context.Background()); !errors.Is(err, ErrDockerUnavailable) {
		t.Fatal(err)
	}
}
