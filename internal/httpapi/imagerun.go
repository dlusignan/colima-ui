package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

// runBodyLimit is the largest run request body.
const runBodyLimit = 16 << 10

// runRouteTimeout bounds a run request: an image lookup, volume and container
// lists, a create and a start (which waits for the container's process).
const runRouteTimeout = 90 * time.Second

// runResultJSON is the run answer. Started is false when the container was
// created but Docker could not start it; the container is left in place.
type runResultJSON struct {
	ID      string `json:"id"`
	FullID  string `json:"fullId"`
	Name    string `json:"name"`
	Started bool   `json:"started"`
}

// decodeStrictBytes is decodeStrictObject for a nested object already in
// memory: only the exact keys of targets, each at most once, and the value
// must be an object. Any failure is a plain error (the caller answers 400).
func decodeStrictBytes(raw []byte, targets map[string]any) error {
	bad := errors.New("bad object")
	dec := json.NewDecoder(bytes.NewReader(raw))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return bad
	}
	seen := map[string]bool{}
	for dec.More() {
		t, err := dec.Token()
		key, ok := t.(string)
		if err != nil || !ok || seen[key] {
			return bad
		}
		target, known := targets[key]
		if !known {
			return bad
		}
		seen[key] = true
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return bad
		}
		sub := json.NewDecoder(bytes.NewReader(v))
		sub.DisallowUnknownFields()
		if err := sub.Decode(target); err != nil {
			return bad
		}
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('}') {
		return bad
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return bad
	}
	return nil
}

// The nested request types decode strictly (unknown, duplicate, wrong-case
// and wrong-type keys fail, so the route answers 400).
type runPortIn struct {
	ContainerPort int
	HostPort      int
	Protocol      string
}

func (p *runPortIn) UnmarshalJSON(b []byte) error {
	return decodeStrictBytes(b, map[string]any{"containerPort": &p.ContainerPort, "hostPort": &p.HostPort, "protocol": &p.Protocol})
}

type runRestartIn struct {
	Name       string
	MaxRetries int
}

func (p *runRestartIn) UnmarshalJSON(b []byte) error {
	return decodeStrictBytes(b, map[string]any{"name": &p.Name, "maxRetries": &p.MaxRetries})
}

type runEnvIn struct{ Name, Value string }

func (p *runEnvIn) UnmarshalJSON(b []byte) error {
	return decodeStrictBytes(b, map[string]any{"name": &p.Name, "value": &p.Value})
}

type runVolumeIn struct {
	Volume, Destination string
	ReadOnly            bool
}

func (p *runVolumeIn) UnmarshalJSON(b []byte) error {
	return decodeStrictBytes(b, map[string]any{"volume": &p.Volume, "destination": &p.Destination, "readOnly": &p.ReadOnly})
}

// run: POST /api/profiles/{name}/images/{image}/run. It creates a container
// from a local image and starts it, from the typed fields of the body only (see
// dockerc.RunSpec). An invalid value is a 422 before Docker is reached. If the
// container is created but cannot be started, the answer is 200 with
// started=false and the container is left in place. The log row holds counts
// only: no environment name or value, path or Docker text.
func (i *imageRoutes) run(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Name      *string
		Ports     []runPortIn
		Restart   *runRestartIn
		Env       []runEnvIn
		Volumes   []runVolumeIn
		MemoryMiB *int
		CPUs      *float64
	}
	var out runResultJSON
	return i.w.serve(w, r, writeSpec{
		Action: "docker.image.run", Timeout: runRouteTimeout, ConflictMessage: "The container name or a host port is already in use.", BodyLimit: runBodyLimit, EmptyBodyIsObject: true,
		Body: map[string]any{
			"name": &in.Name, "ports": &in.Ports, "restartPolicy": &in.Restart, "env": &in.Env,
			"volumes": &in.Volumes, "memoryMiB": &in.MemoryMiB, "cpus": &in.CPUs,
		},
		Plan: func() (writePlan, error) {
			ref, err := requireImageRef("image", r.PathValue("image"))
			if err != nil {
				return writePlan{}, err
			}
			var spec dockerc.RunSpec
			if in.Name != nil {
				spec.Name = *in.Name
				if spec.Name == "" {
					return writePlan{}, errInvalidRequest(map[string]string{"name": "Not a valid container name."})
				}
			}
			for _, p := range in.Ports {
				spec.Ports = append(spec.Ports, dockerc.RunPort{ContainerPort: p.ContainerPort, HostPort: p.HostPort, Protocol: defaultProtocol(p.Protocol)})
			}
			if in.Restart != nil {
				spec.RestartPolicy, spec.MaxRetries = in.Restart.Name, in.Restart.MaxRetries
				if spec.RestartPolicy == "" {
					return writePlan{}, errInvalidRequest(map[string]string{"restartPolicy.name": "Restart policy must be no, unless-stopped, on-failure or always."})
				}
			}
			for _, e := range in.Env {
				spec.Env = append(spec.Env, dockerc.RunEnv{Name: e.Name, Value: e.Value})
			}
			for _, v := range in.Volumes {
				spec.Volumes = append(spec.Volumes, dockerc.RunVolume{Volume: v.Volume, Destination: v.Destination, ReadOnly: v.ReadOnly})
			}
			if in.MemoryMiB != nil {
				if *in.MemoryMiB == 0 {
					return writePlan{}, errInvalidRequest(map[string]string{"memoryMiB": "Memory must be 16 to 262144 MiB."})
				}
				spec.MemoryMiB = *in.MemoryMiB
			}
			if in.CPUs != nil {
				if *in.CPUs == 0 {
					return writePlan{}, errInvalidRequest(map[string]string{"cpus": "CPUs must be 0.1 to 64."})
				}
				spec.CPUs = *in.CPUs
			}
			if fields := spec.Validate(); fields != nil {
				return writePlan{}, errInvalidRequest(fields)
			}
			prefix := "image=" + ref + " ports=" + strconv.Itoa(len(spec.Ports)) + " env=" + strconv.Itoa(len(spec.Env)) +
				" volumes=" + strconv.Itoa(len(spec.Volumes)) + " container="
			var res dockerc.RunResult
			return writePlan{
				Object: ref, Result: &out,
				Run: func(ctx context.Context, cl dockerc.Client) error {
					var err error
					res, err = cl.RunImage(ctx, ref, spec)
					if errors.Is(err, dockerc.ErrUnknownVolume) {
						return errInvalidRequest(map[string]string{"volumes": "A volume does not exist."})
					}
					if errors.Is(err, dockerc.ErrUnsafeVolume) {
						return errInvalidRequest(map[string]string{"volumes": "A volume is not a plain local volume."})
					}
					out = runResultJSON{ID: res.ID, FullID: res.FullID, Name: res.Name, Started: res.Started}
					return err
				},
				Recover: func(runErr error) (any, bool) {
					if errors.Is(runErr, dockerc.ErrStartFailed) && res.FullID != "" {
						return &out, true
					}
					return nil, false
				},
				AuditDetailAfter: func(runErr error) string {
					id := "none"
					if res.ID != "" {
						id = res.ID
					} else if errors.Is(runErr, dockerc.ErrCreateUnknown) {
						id = "unknown"
					}
					return prefix + id + " started=" + strconv.FormatBool(res.Started && runErr == nil)
				},
			}, nil
		},
	})
}

func defaultProtocol(p string) string {
	if p == "" {
		return "tcp"
	}
	return p
}
