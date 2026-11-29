package dockerc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Limits of a run request. They are enforced by RunSpec.Validate, which the
// route and RunImage both call, so a value that passed the route is checked
// again before it can reach Docker.
const (
	MaxRunPorts       = 20
	MaxRunEnv         = 50
	MaxRunVolumes     = 10
	MaxRunEnvValue    = 4096
	MaxRunDestination = 255
	MinRunMemoryMiB   = 16
	MaxRunMemoryMiB   = 262144
	MinRunCPUs        = 0.1
	MaxRunCPUs        = 64
	MaxRunRetries     = 10
)

// runHostIP is the only address a published port is ever bound to. No request
// field can change it.
const runHostIP = "127.0.0.1"

var runEnvName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// RunPort publishes one container port on 127.0.0.1.
type RunPort struct {
	ContainerPort int
	HostPort      int
	Protocol      string // "tcp" or "udp"
}

// RunEnv is one environment variable. Neither part may ever be logged, put in
// an error or recorded: callers use counts only.
type RunEnv struct{ Name, Value string }

// RunVolume mounts an existing named volume.
type RunVolume struct {
	Volume      string
	Destination string
	ReadOnly    bool
}

// RunSpec is everything a run request may set. The Docker create body is
// built from these typed fields and nothing else.
type RunSpec struct {
	Name          string // optional container name
	Ports         []RunPort
	RestartPolicy string // "no" (default), "unless-stopped", "on-failure", "always"
	MaxRetries    int    // only for "on-failure"
	Env           []RunEnv
	Volumes       []RunVolume
	MemoryMiB     int     // 0 means unlimited
	CPUs          float64 // 0 means unlimited
}

// RunResult describes the container RunImage made. FullID is empty when no
// container exists.
type RunResult struct {
	ID      string // 12 hex
	FullID  string // 64 hex
	Name    string
	Started bool
}

// ErrStartFailed means the container was created but could not be started. The
// container is left in place and RunImage's result names it. It wraps the
// cause, which can be matched with errors.Is but is never shown.
var ErrStartFailed = errors.New("dockerc: container created but not started")

// ErrUnsafeVolume means a requested volume exists but is not a plain local
// volume: it has another driver or any driver option (a bind-style volume with
// o=bind and device=... mounts a host or VM path). Nothing was created.
var ErrUnsafeVolume = errors.New("dockerc: volume is not a plain local volume")

// ErrCreateUnknown means Docker answered the create with a success status but
// the answer was unreadable, and no container with the requested name could be
// found. A container may exist that this backend cannot name.
var ErrCreateUnknown = fmt.Errorf("%w: create outcome unknown", ErrDockerUnavailable)

// ErrUnknownVolume means a requested volume does not exist. Nothing was created.
var ErrUnknownVolume = errors.New("dockerc: unknown volume")

// Validate checks every rule and returns a fixed message per offending field
// (nil when valid). The messages never contain request text.
func (s RunSpec) Validate() map[string]string {
	f := map[string]string{}
	// Docker needs at least 2 characters for a container name.
	if s.Name != "" && (len(s.Name) < 2 || !ValidObjectName(s.Name)) {
		f["name"] = "Not a valid container name."
	}
	if len(s.Ports) > MaxRunPorts {
		f["ports"] = "At most " + strconv.Itoa(MaxRunPorts) + " ports."
	}
	seenPort := map[string]bool{}
	for i, p := range s.Ports {
		k := "ports[" + strconv.Itoa(i) + "]"
		if i >= MaxRunPorts {
			break
		}
		if p.ContainerPort < 1 || p.ContainerPort > 65535 {
			f[k+".containerPort"] = "Container port must be 1 to 65535."
		}
		if p.HostPort < 1 || p.HostPort > 65535 {
			f[k+".hostPort"] = "Host port is required: 1 to 65535."
		}
		if p.Protocol != "tcp" && p.Protocol != "udp" {
			f[k+".protocol"] = "Protocol must be tcp or udp."
		}
		hk := strconv.Itoa(p.HostPort) + "/" + p.Protocol
		if seenPort[hk] && p.HostPort >= 1 {
			f[k+".hostPort"] = "Host port and protocol are used twice."
		}
		seenPort[hk] = true
	}
	switch s.RestartPolicy {
	case "", "no", "unless-stopped", "always":
		if s.MaxRetries != 0 {
			f["restartPolicy.maxRetries"] = "Max retries only apply to on-failure."
		}
	case "on-failure":
		if s.MaxRetries < 0 || s.MaxRetries > MaxRunRetries {
			f["restartPolicy.maxRetries"] = "Max retries must be 0 to " + strconv.Itoa(MaxRunRetries) + "."
		}
	default:
		f["restartPolicy.name"] = "Restart policy must be no, unless-stopped, on-failure or always."
	}
	if len(s.Env) > MaxRunEnv {
		f["env"] = "At most " + strconv.Itoa(MaxRunEnv) + " variables."
	}
	seenEnv := map[string]bool{}
	for i, e := range s.Env {
		if i >= MaxRunEnv {
			break
		}
		k := "env[" + strconv.Itoa(i) + "]"
		if !runEnvName.MatchString(e.Name) {
			f[k+".name"] = "Not a valid variable name."
		} else if seenEnv[e.Name] {
			f[k+".name"] = "Variable name is used twice."
		}
		seenEnv[e.Name] = true
		if len(e.Value) > MaxRunEnvValue || !utf8.ValidString(e.Value) || strings.ContainsAny(e.Value, "\x00\n\r") {
			f[k+".value"] = "Value is too long or has characters that are not allowed."
		}
	}
	if len(s.Volumes) > MaxRunVolumes {
		f["volumes"] = "At most " + strconv.Itoa(MaxRunVolumes) + " volumes."
	}
	seenDest := map[string]bool{}
	for i, v := range s.Volumes {
		if i >= MaxRunVolumes {
			break
		}
		k := "volumes[" + strconv.Itoa(i) + "]"
		if !ValidObjectName(v.Volume) {
			f[k+".volume"] = "Not a valid volume name."
		}
		if !validRunDestination(v.Destination) {
			f[k+".destination"] = "Destination must be a clean absolute path other than /."
		} else if seenDest[v.Destination] {
			f[k+".destination"] = "Destination is used twice."
		}
		seenDest[v.Destination] = true
	}
	if s.MemoryMiB != 0 && (s.MemoryMiB < MinRunMemoryMiB || s.MemoryMiB > MaxRunMemoryMiB) {
		f["memoryMiB"] = "Memory must be 16 to 262144 MiB."
	}
	if s.CPUs != 0 && (math.IsNaN(s.CPUs) || s.CPUs < MinRunCPUs || s.CPUs > MaxRunCPUs) {
		f["cpus"] = "CPUs must be 0.1 to 64."
	}
	if len(f) == 0 {
		return nil
	}
	return f
}

func validRunDestination(d string) bool {
	if d == "" || len(d) > MaxRunDestination || d == "/" || d[0] != '/' || !utf8.ValidString(d) {
		return false
	}
	for _, r := range d {
		if r < 0x20 || r == 0x7f || r == ':' {
			return false
		}
	}
	return path.Clean(d) == d
}

// runCreateBody is the create request. It holds exactly the settings a run may
// make; there is no field for privileged mode, capabilities, devices, host
// namespaces, security options, user, working directory, entrypoint, command,
// labels, links, auto-remove, extra hosts, DNS, tmpfs or sysctls.
type runCreateBody struct {
	Image        string              `json:"Image"`
	Env          []string            `json:"Env,omitempty"`
	ExposedPorts map[string]struct{} `json:"ExposedPorts,omitempty"`
	HostConfig   runCreateHostConfig `json:"HostConfig"`
}

type runCreateHostConfig struct {
	PortBindings  map[string][]runPortBinding `json:"PortBindings,omitempty"`
	RestartPolicy runRestartPolicy            `json:"RestartPolicy"`
	Mounts        []runMount                  `json:"Mounts,omitempty"`
	Memory        int64                       `json:"Memory,omitempty"`
	NanoCpus      int64                       `json:"NanoCpus,omitempty"`
}

type runPortBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}

type runRestartPolicy struct {
	Name              string `json:"Name"`
	MaximumRetryCount int    `json:"MaximumRetryCount"`
}

type runMount struct {
	Type     string `json:"Type"`
	Source   string `json:"Source"`
	Target   string `json:"Target"`
	ReadOnly bool   `json:"ReadOnly"`
}

func buildRunBody(imageID string, s RunSpec) runCreateBody {
	b := runCreateBody{Image: imageID}
	for _, e := range s.Env {
		b.Env = append(b.Env, e.Name+"="+e.Value)
	}
	for _, p := range s.Ports {
		if b.ExposedPorts == nil {
			b.ExposedPorts = map[string]struct{}{}
			b.HostConfig.PortBindings = map[string][]runPortBinding{}
		}
		k := strconv.Itoa(p.ContainerPort) + "/" + p.Protocol
		b.ExposedPorts[k] = struct{}{}
		b.HostConfig.PortBindings[k] = append(b.HostConfig.PortBindings[k],
			runPortBinding{HostIP: runHostIP, HostPort: strconv.Itoa(p.HostPort)})
	}
	b.HostConfig.RestartPolicy = runRestartPolicy{Name: s.RestartPolicy}
	if s.RestartPolicy == "" {
		b.HostConfig.RestartPolicy.Name = "no"
	}
	if s.RestartPolicy == "on-failure" {
		b.HostConfig.RestartPolicy.MaximumRetryCount = s.MaxRetries
	}
	for _, v := range s.Volumes {
		b.HostConfig.Mounts = append(b.HostConfig.Mounts, runMount{Type: "volume", Source: v.Volume, Target: v.Destination, ReadOnly: v.ReadOnly})
	}
	if s.MemoryMiB > 0 {
		b.HostConfig.Memory = int64(s.MemoryMiB) << 20
	}
	if s.CPUs > 0 {
		b.HostConfig.NanoCpus = int64(math.Round(s.CPUs * 1e9))
	}
	return b
}

// RunImage creates a container from a local image and starts it. ref is an
// image ID or exact local tag (the matching rule of imageLookup; there is no
// pull). The spec is validated here as well (ErrBadName on any failure). Before
// anything is created it checks that every volume exists (ErrUnknownVolume) and
// that no running container already publishes a requested host port and
// protocol (ErrConflict). The image is sent to Docker by its full ID, so a tag
// that moves in between cannot change which image runs. Docker's own 409 for a
// name in use is an ErrConflict and an unknown image ErrObjectNotFound.
//
// When the container was created but not started, the result names it and the
// error wraps ErrStartFailed; the container is left in place, never removed.
// Env names and values appear in no error.
func (c *httpClient) RunImage(ctx context.Context, ref string, spec RunSpec) (RunResult, error) {
	if !ValidImageRef(ref) || spec.Validate() != nil {
		return RunResult{}, ErrBadName
	}
	raw, _, err := c.imageLookup(ctx, ref)
	if err != nil {
		return RunResult{}, err
	}
	checked := map[string]bool{}
	for _, v := range spec.Volumes {
		if checked[v.Volume] {
			continue
		}
		checked[v.Volume] = true
		if err := c.plainVolume(ctx, v.Volume); err != nil {
			return RunResult{}, err
		}
	}
	if len(spec.Ports) > 0 {
		list, err := c.Containers(ctx)
		if err != nil {
			return RunResult{}, err
		}
		for _, ct := range list {
			for _, p := range ct.Ports {
				if p.HostPort == 0 || !publishesOnLoopback(p.HostIP) {
					continue
				}
				for _, want := range spec.Ports {
					if int(p.HostPort) == want.HostPort && p.Protocol == want.Protocol {
						return RunResult{}, ErrConflict
					}
				}
			}
		}
	}
	var q url.Values
	if spec.Name != "" {
		q = url.Values{"name": {spec.Name}}
	}
	var created struct {
		ID string `json:"Id"`
	}
	fullID := ""
	err = c.post(ctx, writeTimeout, fixedTarget("/containers/create"), q, buildRunBody(raw.ID, spec), &created, 201)
	switch {
	case err == nil && ValidContainerID(created.ID):
		fullID = created.ID
	case err == nil || errors.Is(err, errUnusableAnswer):
		// Docker said 201 (or the answer was lost after it acted) but the id is
		// unusable: the container may exist. With a requested name it can be
		// found by that name; without one it cannot be named.
		fullID = c.findByName(ctx, spec.Name)
		if fullID == "" {
			return RunResult{}, ErrCreateUnknown
		}
	default:
		return RunResult{}, err
	}
	created.ID = fullID
	res := RunResult{ID: created.ID[:12], FullID: created.ID, Name: spec.Name}
	if res.Name == "" {
		res.Name = res.ID
		if d, derr := c.InspectContainer(ctx, created.ID); derr == nil && d.Name != "" {
			res.Name = d.Name
		}
	}
	if _, err := c.StartContainer(ctx, created.ID); err != nil {
		return res, fmt.Errorf("%w: %w", ErrStartFailed, err)
	}
	res.Started = true
	return res, nil
}

// publishesOnLoopback reports whether a published address would clash with a
// bind to 127.0.0.1: the wildcard addresses and 127.0.0.1 itself.
func publishesOnLoopback(ip string) bool {
	switch ip {
	case "", "0.0.0.0", "::", runHostIP:
		return true
	}
	return false
}

// plainVolume checks that a volume exists and is a plain local volume: driver
// local and no driver options at all. Options such as type, device and o can
// make a local volume mount an arbitrary host or VM path.
func (c *httpClient) plainVolume(ctx context.Context, name string) error {
	p, err := ObjectPath("/volumes", name)
	if err != nil {
		return err
	}
	var raw struct {
		Driver  string          `json:"Driver"`
		Options json.RawMessage `json:"Options"`
	}
	if err := c.get(ctx, c.listTimeout, p, nil, &raw); err != nil {
		if errors.Is(err, ErrContainerNotFound) {
			return ErrUnknownVolume
		}
		return err
	}
	opts := strings.TrimSpace(string(raw.Options))
	if raw.Driver != "local" || (opts != "" && opts != "null" && opts != "{}") {
		return ErrUnsafeVolume
	}
	return nil
}

// findByName returns the full id of the container with exactly this name, or
// "" when name is empty, none matches or the list cannot be read.
func (c *httpClient) findByName(ctx context.Context, name string) string {
	if name == "" {
		return ""
	}
	list, err := c.Containers(ctx)
	if err != nil {
		return ""
	}
	for _, ct := range list {
		if ct.Name == name && ValidContainerID(ct.FullID) {
			return ct.FullID
		}
	}
	return ""
}
