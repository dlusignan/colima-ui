package dockerc

import "regexp"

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
