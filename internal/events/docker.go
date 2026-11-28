package events

// DockerEvent is one change in a profile's Docker engine (SSE event
// "docker.event"). It is deliberately minimal: ID and Name are set for a
// container only, ExitCode for a container die, and nothing else of Docker's
// event (attributes, labels, environment, image names) is ever carried. The
// UI treats it as a hint to refetch, not as state.
type DockerEvent struct {
	Profile  string `json:"profile"`
	Type     string `json:"type"`
	Action   string `json:"action"`
	ID       string `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
	ExitCode *int   `json:"exitCode,omitempty"`
}

func (DockerEvent) eventName() string         { return "docker.event" }
func (e DockerEvent) scope() (string, string) { return e.Profile, "" }

// DockerEventsDropped says that docker.event messages of a profile were lost
// (a full queue, or a gap while the engine stream was down), so a client
// should refresh its Docker lists (SSE event "docker.events_dropped").
type DockerEventsDropped struct {
	Profile string `json:"profile"`
}

func (DockerEventsDropped) eventName() string         { return "docker.events_dropped" }
func (e DockerEventsDropped) scope() (string, string) { return e.Profile, "" }
