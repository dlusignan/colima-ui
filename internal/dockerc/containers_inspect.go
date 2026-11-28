package dockerc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// Bounds of the lists of a container inspect.
	maxDetailPorts    = 200
	maxDetailMounts   = 100
	maxDetailNetworks = 50
	// maxDetailPath bounds a mount source or destination.
	maxDetailPath = 1024
)

// ContainerMount is one mount of a container. Source is the host path of a bind
// mount and the volume name of a volume mount (never the engine's mountpoint
// path); it is empty for other types.
type ContainerMount struct {
	Type        string // plain token such as "bind", "volume", "tmpfs"
	Source      string
	Destination string
	ReadWrite   bool
}

// ContainerNetwork is one network a container is attached to.
type ContainerNetwork struct {
	Name      string
	IPAddress string // "" when the container has none
}

// ContainerDetail is the inspect answer for one container. It has no
// environment, no command or entrypoint, no labels, no state error text, no log
// path and no raw JSON, by construction: those fields are not decoded.
type ContainerDetail struct {
	ID           string // 12-char short form
	FullID       string
	Name         string // plain name, else the short id
	Image        string // reference the container was created from; "" unless a valid reference
	Created      time.Time
	Platform     string // plain token or ""
	Status       string // plain token: "running", "paused", "exited", ...
	ExitCode     int
	RestartCount int       // never negative
	OOMKilled    bool      // the last run was killed for running out of memory
	StartedAt    time.Time // zero when never started
	FinishedAt   time.Time // zero when still running or never run
	Health       string    // plain token or "" when the container has no health check
	RestartName  string    // restart policy name ("no", "always", ...) or ""
	RestartRetry int       // maximum retry count of an on-failure policy
	Ports        []Port    // never nil
	Mounts       []ContainerMount
	Networks     []ContainerNetwork
	MemoryLimit  *int64   // bytes; nil when unlimited
	CPULimit     *float64 // CPUs (NanoCpus / 1e9); nil when unlimited
}

// plainText returns s when it is valid UTF-8 of at most max bytes with no
// control, format (zero width, bidirectional), line separator or non-ASCII space characters, and no leading or trailing space,
// else "".
func plainText(s string, max int) string {
	if len(s) > max || !utf8.ValidString(s) || s != strings.TrimSpace(s) {
		return ""
	}
	for _, r := range s {
		if (r != ' ' && unicode.Is(unicode.Zs, r)) || r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == ' ' || r == ' ' || unicode.Is(unicode.Cf, r) {
			return ""
		}
	}
	return s
}

// parseDockerTime reads one of Docker's timestamps. Docker's "never" value is
// year 1, which becomes the zero time.
func parseDockerTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() <= 1 {
		return time.Time{}
	}
	return t.UTC()
}

// InspectContainer reads one container by full id (ValidContainerID; anything
// else gives ErrBadName before any request). Only the fields of ContainerDetail
// are decoded and free text is dropped unless it is plain (see plainText). An
// unknown id gives ErrObjectNotFound. It is a read: it sends no query.
func (c *httpClient) InspectContainer(ctx context.Context, id string) (ContainerDetail, error) {
	if !ValidContainerID(id) {
		return ContainerDetail{}, ErrBadName
	}
	t, err := containerTarget(id, "/json")
	if err != nil {
		return ContainerDetail{}, err
	}
	resp, callCtx, cancel, err := c.do(ctx, c.listTimeout, t.path, nil,
		map[int]error{404: ErrObjectNotFound, 409: fmt.Errorf("%w: unexpected status 409", ErrDockerUnavailable)})
	if err != nil {
		return ContainerDetail{}, err
	}
	defer cancel()
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, c.maxBody+1))
	if err != nil {
		return ContainerDetail{}, c.transportErr(ctx, callCtx)
	}
	if int64(len(body)) > c.maxBody {
		return ContainerDetail{}, fmt.Errorf("%w: response too large", ErrDockerUnavailable)
	}
	var raw rawContainerInspect
	if err := json.Unmarshal(body, &raw); err != nil || raw.ID != id {
		return ContainerDetail{}, fmt.Errorf("%w: malformed response", ErrDockerUnavailable)
	}
	return raw.detail(), nil
}

// rawContainerInspect is the allowlist: the only parts of Docker's inspect
// answer that are decoded. Config.Env, Cmd, Entrypoint and Labels, State.Error,
// the log and hosts paths and the rest are absent on purpose.
type rawContainerInspect struct {
	ID       string `json:"Id"`
	Created  string `json:"Created"`
	Name     string `json:"Name"`
	Platform string `json:"Platform"`
	// RestartCount is the engine's count of automatic restarts.
	RestartCount int `json:"RestartCount"`
	State        struct {
		Status     string `json:"Status"`
		ExitCode   int    `json:"ExitCode"`
		OOMKilled  bool   `json:"OOMKilled"`
		StartedAt  string `json:"StartedAt"`
		FinishedAt string `json:"FinishedAt"`
		Health     *struct {
			Status string `json:"Status"`
		} `json:"Health"`
	} `json:"State"`
	Config struct {
		Image string `json:"Image"`
	} `json:"Config"`
	HostConfig struct {
		RestartPolicy struct {
			Name              string `json:"Name"`
			MaximumRetryCount int    `json:"MaximumRetryCount"`
		} `json:"RestartPolicy"`
		Memory    int64 `json:"Memory"`
		NanoCPUs  int64 `json:"NanoCpus"`
		CPUQuota  int64 `json:"CpuQuota"`
		CPUPeriod int64 `json:"CpuPeriod"`
	} `json:"HostConfig"`
	Mounts []struct {
		Type        string `json:"Type"`
		Name        string `json:"Name"`
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
		RW          bool   `json:"RW"`
	} `json:"Mounts"`
	NetworkSettings struct {
		Ports map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"Ports"`
		Networks map[string]struct {
			IPAddress string `json:"IPAddress"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
}

func (r rawContainerInspect) detail() ContainerDetail {
	d := ContainerDetail{
		ID: shortID(r.ID), FullID: r.ID, Name: containerLabel(trimSlash(r.Name), r.ID),
		Created: parseDockerTime(r.Created), Platform: plainToken(r.Platform),
		Status: plainToken(r.State.Status), ExitCode: r.State.ExitCode,
		OOMKilled: r.State.OOMKilled, RestartCount: max(r.RestartCount, 0),
		StartedAt: parseDockerTime(r.State.StartedAt), FinishedAt: parseDockerTime(r.State.FinishedAt),
		RestartName: plainToken(r.HostConfig.RestartPolicy.Name), RestartRetry: r.HostConfig.RestartPolicy.MaximumRetryCount,
		Ports: []Port{}, Mounts: []ContainerMount{}, Networks: []ContainerNetwork{},
	}
	if ValidImageRef(r.Config.Image) {
		d.Image = r.Config.Image
	}
	if r.State.Health != nil {
		d.Health = plainToken(r.State.Health.Status)
	}
	if d.RestartRetry < 0 {
		d.RestartRetry = 0
	}
	if r.HostConfig.Memory > 0 {
		m := r.HostConfig.Memory
		d.MemoryLimit = &m
	}
	switch {
	case r.HostConfig.NanoCPUs > 0:
		cpus := float64(r.HostConfig.NanoCPUs) / 1e9
		d.CPULimit = &cpus
	case r.HostConfig.CPUQuota > 0 && r.HostConfig.CPUPeriod > 0:
		// --cpu-quota with --cpu-period: quota/period CPUs.
		cpus := float64(r.HostConfig.CPUQuota) / float64(r.HostConfig.CPUPeriod)
		d.CPULimit = &cpus
	}
	for key, binds := range r.NetworkSettings.Ports {
		num, proto, _ := strings.Cut(key, "/")
		cp, err := strconv.ParseUint(num, 10, 16)
		if err != nil || cp == 0 || (proto != "tcp" && proto != "udp" && proto != "sctp") {
			continue
		}
		if len(binds) == 0 {
			d.Ports = append(d.Ports, Port{ContainerPort: uint16(cp), Protocol: proto})
		}
		for _, b := range binds {
			p := Port{ContainerPort: uint16(cp), Protocol: proto}
			if a, err := netip.ParseAddr(b.HostIP); err == nil && a.Zone() == "" {
				p.HostIP = a.String()
			}
			if hp, err := strconv.ParseUint(b.HostPort, 10, 16); err == nil {
				p.HostPort = uint16(hp)
			}
			d.Ports = append(d.Ports, p)
		}
	}
	sort.Slice(d.Ports, func(i, j int) bool {
		a, b := d.Ports[i], d.Ports[j]
		switch {
		case a.ContainerPort != b.ContainerPort:
			return a.ContainerPort < b.ContainerPort
		case a.Protocol != b.Protocol:
			return a.Protocol < b.Protocol
		case a.HostPort != b.HostPort:
			return a.HostPort < b.HostPort
		}
		return a.HostIP < b.HostIP
	})
	if len(d.Ports) > maxDetailPorts {
		d.Ports = d.Ports[:maxDetailPorts]
	}
	for _, m := range r.Mounts {
		cm := ContainerMount{Type: plainToken(m.Type), Destination: plainText(m.Destination, maxDetailPath), ReadWrite: m.RW}
		if cm.Destination == "" {
			continue
		}
		switch cm.Type {
		case "bind":
			cm.Source = plainText(m.Source, maxDetailPath)
		case "volume":
			// The volume name, not the engine's mountpoint path.
			if ValidObjectName(m.Name) {
				cm.Source = m.Name
			}
		}
		d.Mounts = append(d.Mounts, cm)
	}
	sort.SliceStable(d.Mounts, func(i, j int) bool { return d.Mounts[i].Destination < d.Mounts[j].Destination })
	if len(d.Mounts) > maxDetailMounts {
		d.Mounts = d.Mounts[:maxDetailMounts]
	}
	for name, n := range r.NetworkSettings.Networks {
		if !ValidObjectName(name) {
			continue
		}
		d.Networks = append(d.Networks, ContainerNetwork{Name: name, IPAddress: addrOnly(n.IPAddress)})
	}
	sort.Slice(d.Networks, func(i, j int) bool { return d.Networks[i].Name < d.Networks[j].Name })
	if len(d.Networks) > maxDetailNetworks {
		d.Networks = d.Networks[:maxDetailNetworks]
	}
	return d
}
