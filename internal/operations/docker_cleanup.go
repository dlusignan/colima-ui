package operations

// ActionDockerCleanup is the Docker clean-up job of a profile: stopped
// containers, unused networks, dangling images and the build cache, in that
// order (issue #196). It is a task job (SubmitTask): it holds no profile slot
// and no Launcher sees it. Its action log row is written by the task itself,
// because the step counts only the task knows belong in it, and the action log
// recorder skips this action.
const ActionDockerCleanup Action = "docker-cleanup"

// DockerCleanupSubject is the fixed subject of a clean-up job. Because it is
// the same for every clean-up on a profile, a second one is refused as a
// duplicate and the answer names the running job.
const DockerCleanupSubject = "all"
