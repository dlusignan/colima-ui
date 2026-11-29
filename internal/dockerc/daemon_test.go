package dockerc

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func infoSample(t *testing.T, info, version string) (Engine, []string) {
	t.Helper()
	var paths []string
	sock := startFakeDocker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/v1.41/info":
			w.Write([]byte(info))
		case "/v1.41/version":
			w.Write([]byte(version))
		default:
			http.NotFound(w, r)
		}
	}))
	e, err := newHTTPClient(sock).Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return e, paths
}

func TestInfoDecodesDaemonSummary(t *testing.T) {
	e, paths := infoSample(t, `{"ServerVersion":"27.3.1","Driver":"overlay2","LoggingDriver":"json-file",
	 "CgroupDriver":"systemd","CgroupVersion":"2","KernelVersion":"6.8.0-synthetic",
	 "OperatingSystem":"Synthetic Linux 24.04 LTS",
	 "Runtimes":{"runc":{"path":"runc"},"io.containerd.runc.v2":{"path":"x"},"bad name":{}},
	 "DefaultRuntime":"runc","SecurityOptions":["name=seccomp,profile=builtin","name=rootless"],
	 "LiveRestoreEnabled":true}`, `{"ApiVersion":"1.47","MinAPIVersion":"1.24"}`)
	want := Daemon{
		StorageDriver: "overlay2", LoggingDriver: "json-file", CgroupDriver: "systemd", CgroupVersion: "2",
		KernelVersion: "6.8.0-synthetic", OperatingSystem: "Synthetic Linux 24.04 LTS",
		Runtimes: []string{"io.containerd.runc.v2", "runc"}, DefaultRuntime: "runc",
		Rootless: true, LiveRestore: true, MinAPIVersion: "1.24",
	}
	if !reflect.DeepEqual(e.Daemon, want) {
		t.Fatalf("got %+v", e.Daemon)
	}
	if len(paths) != 2 {
		t.Fatalf("extra requests: %v", paths)
	}
}

func TestInfoDaemonAbsentFieldsAreZero(t *testing.T) {
	e, _ := infoSample(t, `{}`, `{}`)
	if !reflect.DeepEqual(e.Daemon, Daemon{Runtimes: []string{}}) {
		t.Fatalf("got %+v", e.Daemon)
	}
}

func TestInfoDaemonHostileValues(t *testing.T) {
	long := strings.Repeat("a", 129)
	var rt []string
	for i := 0; i < 50; i++ {
		rt = append(rt, fmt.Sprintf(`"r%02d":{}`, i))
	}
	rt = append(rt, `"r00":{}`, `"`+strings.Repeat("x", 40)+`":{}`)
	info := fmt.Sprintf(`{"Driver":"over\u0000lay","LoggingDriver":"a‮b","CgroupDriver":"​x",
	 "CgroupVersion":"%s","KernelVersion":"6.8\n1","OperatingSystem":"\ud800bad",
	 "DefaultRuntime":" runc","Runtimes":{%s},
	 "SecurityOptions":["name=rootlessx","rootless"]}`, long, strings.Join(rt, ","))
	e, _ := infoSample(t, info, `{"MinAPIVersion":"1.2\u0007"}`)
	d := e.Daemon
	for name, v := range map[string]string{
		"storage": d.StorageDriver, "logging": d.LoggingDriver, "cgroupDriver": d.CgroupDriver,
		"cgroupVersion": d.CgroupVersion, "kernel": d.KernelVersion, "os": d.OperatingSystem,
		"default": d.DefaultRuntime, "min": d.MinAPIVersion,
	} {
		if v != "" {
			t.Errorf("%s = %q, want empty", name, v)
		}
	}
	if len(d.Runtimes) != 20 || d.Runtimes[0] != "r00" || d.Runtimes[19] != "r19" {
		t.Errorf("runtimes %v", d.Runtimes)
	}
	if d.Rootless {
		t.Error("rootless set without name=rootless")
	}
}

func TestCompatibilityStatus(t *testing.T) {
	for _, c := range []struct{ engine, min, want string }{
		{"1.47", "1.24", CompatOK},
		{"1.41", "1.41", CompatOK},
		{"1.47", "", CompatOK},
		{"1.9", "1.1", CompatEngineOld}, // numeric: 1.9 < 1.41
		{"1.40", "1.12", CompatEngineOld},
		{"0.99", "", CompatEngineOld},
		{"1.47", "1.42", CompatClientOld},
		{"1.50", "1.100", CompatClientOld},
		{"2.0", "1.24", CompatOK},
		{"", "1.24", CompatUnknown},
		{"v1.47", "1.24", CompatUnknown},
		{"1.47.1", "1.24", CompatUnknown},
		{"1.x", "", CompatUnknown},
		{"1.47", "abc", CompatUnknown},
		{"1.99999999", "", CompatUnknown},
	} {
		if got := CompatibilityStatus(c.engine, c.min); got != c.want {
			t.Errorf("(%q,%q) = %s, want %s", c.engine, c.min, got, c.want)
		}
	}
}

func TestInfoVerdictUsesRawMinimum(t *testing.T) {
	for _, min := range []string{`1.2\u0007`, `\ud8001.24`, `1.24\n`} {
		e, _ := infoSample(t, `{}`, `{"ApiVersion":"1.47","MinAPIVersion":"`+min+`"}`)
		if e.Compatibility != CompatUnknown || e.Daemon.MinAPIVersion != "" {
			t.Errorf("min %q: %q / %q", min, e.Compatibility, e.Daemon.MinAPIVersion)
		}
	}
	e, _ := infoSample(t, `{}`, `{"ApiVersion":"1.47","MinAPIVersion":"1.42"}`)
	if e.Compatibility != CompatClientOld {
		t.Errorf("got %q", e.Compatibility)
	}
	e, _ = infoSample(t, `{}`, `{"ApiVersion":"1.47"}`)
	if e.Compatibility != CompatOK {
		t.Errorf("got %q", e.Compatibility)
	}
}

func TestInfoSanitisesEngineFacts(t *testing.T) {
	e, _ := infoSample(t, `{"ServerVersion":"27\u0000","OSType":"li‮nux","Architecture":"`+strings.Repeat("a", 129)+`"}`,
		`{"ApiVersion":"1.47\u0007"}`)
	if e.Version != "" || e.OS != "" || e.Arch != "" || e.APIVersion != "" || e.Compatibility != CompatUnknown {
		t.Fatalf("got %+v", e)
	}
}
