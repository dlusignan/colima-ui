package httpapi

import (
	"context"
	"net/http"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

// containerDetailJSON is the answer of the container inspect route. It is an
// allowlist: it has no environment, command, entrypoint, labels or daemon text,
// and the dockerc side never decodes them.
type containerDetailJSON struct {
	ID            string                 `json:"id"`
	FullID        string                 `json:"fullId"`
	Name          string                 `json:"name"`
	Image         string                 `json:"image"`
	CreatedAt     *string                `json:"createdAt"`
	Platform      string                 `json:"platform"`
	State         containerStateJSON     `json:"state"`
	RestartPolicy restartPolicyJSON      `json:"restartPolicy"`
	Ports         []portJSON             `json:"ports"`
	Mounts        []containerMountJSON   `json:"mounts"`
	Networks      []containerNetworkJSON `json:"networks"`
	MemoryLimit   *int64                 `json:"memoryLimitBytes"`
	CPULimit      *float64               `json:"cpuLimit"`
}

type containerStateJSON struct {
	Status   string `json:"status"`
	ExitCode int    `json:"exitCode"`
	// RestartCount is never negative; OOMKilled is true when the last run was
	// killed for running out of memory.
	RestartCount int     `json:"restartCount"`
	OOMKilled    bool    `json:"oomKilled"`
	StartedAt    *string `json:"startedAt"`
	FinishedAt   *string `json:"finishedAt"`
	Health       *string `json:"health"`
}

type restartPolicyJSON struct {
	Name       string `json:"name"`
	MaxRetries int    `json:"maxRetries"`
}

type containerMountJSON struct {
	Type        string `json:"type"`
	Source      string `json:"source"`
	Destination string `json:"destination"`
	ReadWrite   bool   `json:"readWrite"`
}

type containerNetworkJSON struct {
	Name      string  `json:"name"`
	IPAddress *string `json:"ipAddress"`
}

// inspect: GET /api/profiles/{name}/containers/{id}. A read: no busy check and
// no action log row. The id must be a full container id, like the actions.
func (c *containerActionRoutes) inspect(w http.ResponseWriter, r *http.Request) error {
	var out containerDetailJSON
	return c.w.serve(w, r, writeSpec{
		Action: "docker.container.inspect", ReadOnly: true,
		Plan: func() (writePlan, error) {
			id := r.PathValue("id")
			if !dockerc.ValidContainerID(id) {
				return writePlan{}, errInvalidRequest(map[string]string{"id": invalidContainerIDMessage})
			}
			return writePlan{Object: id, Result: &out, Run: func(ctx context.Context, cl dockerc.Client) error {
				d, err := cl.InspectContainer(ctx, id)
				if err != nil {
					return err
				}
				out = containerDetailFrom(d)
				return nil
			}}, nil
		},
	})
}

func containerDetailFrom(d dockerc.ContainerDetail) containerDetailJSON {
	out := containerDetailJSON{
		ID: d.ID, FullID: d.FullID, Name: d.Name, Image: d.Image, CreatedAt: rfc3339OrNil(d.Created), Platform: d.Platform,
		State: containerStateJSON{
			Status: d.Status, ExitCode: d.ExitCode, RestartCount: d.RestartCount, OOMKilled: d.OOMKilled, StartedAt: rfc3339OrNil(d.StartedAt), FinishedAt: rfc3339OrNil(d.FinishedAt),
		},
		RestartPolicy: restartPolicyJSON{Name: d.RestartName, MaxRetries: d.RestartRetry},
		Ports:         portsJSON(d.Ports),
		Mounts:        make([]containerMountJSON, 0, len(d.Mounts)),
		Networks:      make([]containerNetworkJSON, 0, len(d.Networks)),
		MemoryLimit:   d.MemoryLimit, CPULimit: d.CPULimit,
	}
	if d.Health != "" {
		h := d.Health
		out.State.Health = &h
	}
	for _, m := range d.Mounts {
		out.Mounts = append(out.Mounts, containerMountJSON{Type: m.Type, Source: m.Source, Destination: m.Destination, ReadWrite: m.ReadWrite})
	}
	for _, n := range d.Networks {
		nj := containerNetworkJSON{Name: n.Name}
		if n.IPAddress != "" {
			ip := n.IPAddress
			nj.IPAddress = &ip
		}
		out.Networks = append(out.Networks, nj)
	}
	return out
}
