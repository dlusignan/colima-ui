package dockerc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

const (
	composeProjectLabel = "com.docker.compose.project"
	composeServiceLabel = "com.docker.compose.service"
	maxComposeNameLen   = 64
)

var composeProjectPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// composeNames derives the Compose project and service from a container's
// list labels. They are the only two label values that are ever kept: each is
// plain text (see plainText) of at most 64 bytes, and the project must match
// ^[a-z0-9][a-z0-9_-]*$. An invalid project gives "" for both, an invalid
// service gives "" for the service only.
func composeNames(labels map[string]string) (project, service string) {
	project = plainText(labels[composeProjectLabel], maxComposeNameLen)
	if !composeProjectPattern.MatchString(project) {
		return "", ""
	}
	return project, plainText(labels[composeServiceLabel], maxComposeNameLen)
}

const (
	composeDependsOnLabel = "com.docker.compose.depends_on"
	maxDependsOnLen       = 4096
	// MaxComposeMembers is the most containers a project job manages. A bigger
	// project is refused with ErrProjectTooLarge instead of acting on a part.
	MaxComposeMembers  = 200
	maxComposeMembers  = MaxComposeMembers
	composeOneoffLabel = "com.docker.compose.oneoff"
	maxComposeDeps     = 64

	// Dependency conditions of a depends_on entry. A condition the label names
	// that is not one of these is read as ConditionStarted.
	ConditionStarted   = "service_started"
	ConditionHealthy   = "service_healthy"
	ConditionCompleted = "service_completed_successfully"
)

// composeServicePattern is what a Compose service name may look like.
var composeServicePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidComposeProject reports whether name can be a Compose project in a list
// filter: ^[a-z0-9][a-z0-9_-]*$ and at most 64 bytes. The server checks it
// before any Docker call, so a hostile name never reaches the engine.
func ValidComposeProject(name string) bool {
	return len(name) <= maxComposeNameLen && composeProjectPattern.MatchString(name)
}

// ValidComposeService reports whether name can be a Compose service name:
// ^[A-Za-z0-9][A-Za-z0-9._-]*$ and at most 64 bytes.
func ValidComposeService(name string) bool { return validComposeService(name) }

func validComposeService(s string) bool {
	return len(s) <= maxComposeNameLen && composeServicePattern.MatchString(s)
}

// ComposeDependency is one entry of a container's depends_on label.
type ComposeDependency struct {
	Service   string // a valid service name
	Condition string // ConditionStarted, ConditionHealthy or ConditionCompleted
	// Unknown is true when the label named a condition that is none of the
	// three (so Condition fell back to ConditionStarted for the project jobs)
	// and no other entry for the service named a known one. The project read
	// route drops such an edge; the jobs ignore the flag.
	Unknown bool
}

// ComposeMember is one container of a Compose project as the project jobs see
// it. It is a server-side read and never leaves the server: the public list
// carries only the project and the service. It has no label other than what is
// decoded here.
type ComposeMember struct {
	FullID    string // 64 hex characters, always valid
	Name      string // a plain container name, else the short id
	Service   string // "" when the label is missing or not a valid name
	State     string // Docker's list state: "running", "exited", ...
	DependsOn []ComposeDependency
}

// ComposeReader is the optional Client extension the project jobs read. The
// real client and dockerctest.Fake implement it.
type ComposeReader interface {
	// ComposeProject lists the containers (every state) that carry the label
	// com.docker.compose.project=<project>. The project must pass
	// ValidComposeProject, else ErrBadName before any request. The filter is
	// built by code as JSON from the validated name, never by joining text.
	// A container whose labels do not repeat the project is dropped, and so is a
	// one-off container (label com.docker.compose.oneoff=True, made by
	// `compose run`): it is not a member of the project's services. More than
	// MaxComposeMembers containers give ErrProjectTooLarge.
	ComposeProject(ctx context.Context, project string) ([]ComposeMember, error)
}

// ErrProjectTooLarge means the project has more than MaxComposeMembers
// containers, so no job acts on it.
var ErrProjectTooLarge = errors.New("dockerc: the Compose project has too many containers")

// parseDependsOn reads the depends_on label. Compose writes it as
// "service:condition:restart" entries joined by commas (checked against
// docker/compose pkg/compose/depends_on_label.go: the third field is the
// restart flag, not "required"; the required flag is not stored in the label at
// all and Compose itself reads every entry back as required). The third field is
// ignored here, and a dependency is always treated as required. It is tolerant: an entry with a bad service name, a label that is too long and
// a duplicate service are skipped, an unknown or missing condition is
// ConditionStarted, and the stronger of two conditions for one service wins.
func parseDependsOn(label string) []ComposeDependency {
	if label == "" || len(label) > maxDependsOnLen {
		return nil
	}
	var out []ComposeDependency
	index := map[string]int{}
	for _, entry := range strings.Split(label, ",") {
		parts := strings.Split(strings.TrimSpace(entry), ":")
		svc := parts[0]
		if !validComposeService(svc) {
			continue
		}
		cond, unknown := ConditionStarted, false
		if len(parts) > 1 {
			switch parts[1] {
			case ConditionHealthy, ConditionCompleted:
				cond = parts[1]
			case ConditionStarted, "":
			default:
				unknown = true
			}
		}
		if i, ok := index[svc]; ok {
			if out[i].Unknown && !unknown {
				out[i].Condition, out[i].Unknown = cond, false
			} else if out[i].Condition == ConditionStarted && !unknown {
				out[i].Condition = cond
			}
			continue
		}
		if len(out) >= maxComposeDeps {
			break
		}
		index[svc] = len(out)
		out = append(out, ComposeDependency{Service: svc, Condition: cond, Unknown: unknown})
	}
	return out
}

// ComposeProject is ComposeReader for the real client.
func (c *httpClient) ComposeProject(ctx context.Context, project string) ([]ComposeMember, error) {
	if !ValidComposeProject(project) {
		return nil, ErrBadName
	}
	filters, err := json.Marshal(map[string][]string{"label": {composeProjectLabel + "=" + project, composeOneoffLabel + "=False"}})
	if err != nil {
		return nil, err
	}
	var raw []struct {
		ID     string            `json:"Id"`
		Names  []string          `json:"Names"`
		State  string            `json:"State"`
		Labels map[string]string `json:"Labels"`
	}
	q := url.Values{"all": {"1"}, "filters": {string(filters)}}
	if err := c.get(ctx, c.listTimeout, "/containers/json", q, &raw); err != nil {
		if errors.Is(err, ErrContainerNotFound) {
			return nil, fmt.Errorf("%w: unexpected status 404", ErrDockerUnavailable)
		}
		return nil, err
	}
	out := make([]ComposeMember, 0, len(raw))
	for _, r := range raw {
		// Docker's filter is trusted for the query, not for the answer: the
		// label is read again, and a container that does not carry exactly this
		// project, or has no full id, is never acted on.
		if !ValidContainerID(r.ID) || r.Labels[composeProjectLabel] != project ||
			strings.EqualFold(strings.TrimSpace(r.Labels[composeOneoffLabel]), "true") {
			continue
		}
		name := ""
		if len(r.Names) > 0 {
			name = trimSlash(r.Names[0])
		}
		m := ComposeMember{
			FullID: r.ID, Name: containerLabel(name, r.ID), State: plainToken(r.State),
			DependsOn: parseDependsOn(r.Labels[composeDependsOnLabel]),
		}
		if svc := plainText(r.Labels[composeServiceLabel], maxComposeNameLen); validComposeService(svc) {
			m.Service = svc
		}
		out = append(out, m)
		if len(out) > maxComposeMembers {
			return nil, ErrProjectTooLarge
		}
	}
	return out, nil
}

var _ ComposeReader = (*httpClient)(nil)
