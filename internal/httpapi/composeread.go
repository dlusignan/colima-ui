package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/dlusignan/colima-ui/internal/dockerc"
)

type composeDependencyJSON struct {
	Service   string `json:"service"`
	Condition string `json:"condition"`
}

type composeContainerJSON struct {
	ID           string  `json:"id"`
	FullID       string  `json:"fullId"`
	Name         string  `json:"name"`
	State        string  `json:"state"`
	Health       *string `json:"health"`
	RestartCount *int    `json:"restartCount"`
}

type composeServiceJSON struct {
	Name       string                  `json:"name"`
	DependsOn  []composeDependencyJSON `json:"dependsOn"`
	Containers []composeContainerJSON  `json:"containers"`
	Running    int                     `json:"running"`
	Total      int                     `json:"total"`
}

// composeProjectJSON is the answer of the project read route. It is an
// allowlist: no environment, command, labels or mounts.
type composeProjectJSON struct {
	Project   string               `json:"project"`
	Services  []composeServiceJSON `json:"services"`
	Ungrouped int                  `json:"ungrouped"`
}

// conditionRank orders the dependency conditions, the stronger one winning when
// two containers of a service name the same dependency.
var conditionRank = map[string]int{
	dockerc.ConditionStarted: 1, dockerc.ConditionHealthy: 2, dockerc.ConditionCompleted: 3,
}

// read: GET /api/profiles/{name}/compose/{project}. A read: no busy check and
// no action log row. The project name is checked before the profile is read.
func (c *composeRoutes) read(w http.ResponseWriter, r *http.Request) error {
	project := r.PathValue("project")
	if !dockerc.ValidComposeProject(project) {
		return composeProjectNotFound()
	}
	var out composeProjectJSON
	return c.w.serve(w, r, writeSpec{
		Action: "docker.compose.read", ReadOnly: true, EmptyBodyOnly: true,
		Plan: func() (writePlan, error) {
			return writePlan{Result: &out, Run: func(ctx context.Context, cl dockerc.Client) error {
				rd, ok := cl.(dockerc.ComposeReader)
				if !ok {
					return errInternal()
				}
				members, err := rd.ComposeProject(ctx, project)
				if errors.Is(err, dockerc.ErrProjectTooLarge) {
					return projectTooLargeError()
				}
				if err != nil {
					return err
				}
				if len(members) == 0 {
					return composeProjectNotFound()
				}
				out = buildComposeProject(project, members, inspectMembers(ctx, cl, members))
				return nil
			}}, nil
		},
	})
}

// inspectMembers reads health and restart count for the members, bounded like
// the list enrichment (healthMaxContainers, healthMaxInFlight, healthBudget). A
// nil entry is unknown: created, past the cap, failed or out of time.
func inspectMembers(ctx context.Context, cl dockerc.Client, ms []dockerc.ComposeMember) []*dockerc.ContainerDetail {
	out := make([]*dockerc.ContainerDetail, len(ms))
	bctx, cancel := context.WithTimeout(ctx, healthBudget)
	defer cancel()
	sem := make(chan struct{}, healthMaxInFlight)
	var wg sync.WaitGroup
	n := 0
loop:
	for i, m := range ms {
		if n >= healthMaxContainers {
			break
		}
		if m.State == "created" || !dockerc.ValidContainerID(m.FullID) {
			continue
		}
		n++
		select {
		case sem <- struct{}{}:
		case <-bctx.Done():
			break loop
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			d, err := cl.InspectContainer(bctx, m.FullID)
			if err != nil {
				return
			}
			out[i] = &d // each goroutine owns its own index
		}()
	}
	wg.Wait()
	return out
}

func buildComposeProject(project string, ms []dockerc.ComposeMember, details []*dockerc.ContainerDetail) composeProjectJSON {
	type svc struct {
		containers []composeContainerJSON
		deps       map[string]string
	}
	services := map[string]*svc{}
	get := func(name string) *svc {
		s := services[name]
		if s == nil {
			s = &svc{containers: []composeContainerJSON{}, deps: map[string]string{}}
			services[name] = s
		}
		return s
	}
	out := composeProjectJSON{Project: project, Services: []composeServiceJSON{}}
	for i, m := range ms {
		if !dockerc.ValidComposeService(m.Service) {
			out.Ungrouped++
			continue
		}
		s := get(m.Service)
		cj := composeContainerJSON{ID: m.FullID, FullID: m.FullID, Name: m.Name, State: m.State}
		if len(m.FullID) >= 12 {
			cj.ID = m.FullID[:12]
		}
		if d := details[i]; d != nil {
			rc := max(d.RestartCount, 0)
			cj.RestartCount = &rc
			if d.Health != "" {
				h := d.Health
				cj.Health = &h
			}
		}
		s.containers = append(s.containers, cj)
		for _, d := range m.DependsOn {
			rank := conditionRank[d.Condition]
			if rank == 0 || !dockerc.ValidComposeService(d.Service) {
				continue
			}
			if cur := s.deps[d.Service]; conditionRank[cur] < rank {
				s.deps[d.Service] = d.Condition
			}
		}
	}
	// A service named only in a depends_on is listed with no container.
	for _, s := range slices.Collect(mapValues(services)) {
		for dep := range s.deps {
			get(dep)
		}
	}
	for name, s := range services {
		sort.SliceStable(s.containers, func(i, j int) bool {
			a, b := s.containers[i], s.containers[j]
			if a.Name != b.Name {
				return a.Name < b.Name
			}
			return a.FullID < b.FullID
		})
		sj := composeServiceJSON{Name: name, DependsOn: []composeDependencyJSON{}, Containers: s.containers, Total: len(s.containers)}
		for _, c := range s.containers {
			if c.State == "running" {
				sj.Running++
			}
		}
		for dep, cond := range s.deps {
			sj.DependsOn = append(sj.DependsOn, composeDependencyJSON{Service: dep, Condition: cond})
		}
		sort.Slice(sj.DependsOn, func(i, j int) bool { return sj.DependsOn[i].Service < sj.DependsOn[j].Service })
		out.Services = append(out.Services, sj)
	}
	sort.Slice(out.Services, func(i, j int) bool { return strings.Compare(out.Services[i].Name, out.Services[j].Name) < 0 })
	return out
}

func mapValues[K comparable, V any](m map[K]V) func(func(V) bool) {
	return func(yield func(V) bool) {
		for _, v := range m {
			if !yield(v) {
				return
			}
		}
	}
}
