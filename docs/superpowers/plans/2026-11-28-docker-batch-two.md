# Docker batch two: Compose projects, disk usage and clean-up, live events

**Goal:** (1) group containers by Compose project with project-level Start, Stop, Restart and Remove; (2) a disk usage card with build cache clearing and a one-click "clean up unused" with preview; (3) live updates from Docker events plus a crash notification.

**Architecture:** same Docker write foundation as the earlier batches (typed targets and validators in `internal/dockerc`, `internal/httpapi/dockerwrite.go`, audit rows, error mapping). Long multi-step work (project actions, clean-up) runs as task jobs in `internal/operations` (`SubmitTask`, like image pull and cache prune: no profile slot, progress lines, cancel, closing line, truthful audit). Events are consumed server-side per running profile and republished on the existing SSE stream (`internal/events`).

## Design decisions (owner approved the three features on 2026-11-28; calls marked "mine" are mine)
1. Compose: only Docker's own API, never the `docker compose` command. The list exposes two labels only, `composeProject` and `composeService` (plain text, length capped, validated); no other label ever leaves the server. Project names match `^[a-z0-9][a-z0-9_-]*$`.
2. Project actions (Start, Stop, Restart, Remove) are task jobs that resolve the project's containers on the server by the project label (never from client-supplied ids), order them by the `com.docker.compose.depends_on` label (start: dependencies first; stop and remove: reverse), and run the existing per-container operations one by one with the existing validation. Mine: before starting a container that others depend on with `service_healthy` or `service_completed_successfully`, wait up to 60 seconds (cancellable) for that condition; if it is not met the job fails with a closing line naming the service and leaves already started containers started. Remove only when every container of the project is stopped (refused otherwise, never forced, never removes volumes). Restart is stop then start. One project job at a time per profile and project; cancel supported; a job row plus the per-container audit rows.
3. Disk usage: extends the existing `DiskUsage` read (`internal/dockerc/client.go`) with reclaimable figures per category and the build cache; read-only, fetched when the card is opened or the Docker tab loads, no polling.
4. Build cache clearing: `POST /api/profiles/{name}/docker/build-cache/prune` with the fixed confirm string `delete-build-cache` (Docker `POST /build/prune` with `all=1`, no filters; the cache is regenerable). Honest result like the other prunes (nullable `reclaimedBytes`, `resultComplete`).
5. Clean up unused: a preview read (`GET .../docker/cleanup`) with counts and sizes of stopped containers, unused networks, dangling images and build cache; and a task job (`POST .../docker/cleanup`, fixed confirm string `clean-up-docker`) running those four prunes in that order, one progress line each. Never volumes, never tagged-but-unused images (`dangling=true` only). The result lists what each step removed.
6. Events: one watcher per running Docker profile reads `GET /events` (filters for container, image, volume and network events), reconnects with backoff, stops when the profile stops or the server shuts down, and publishes minimal `docker.event` messages (profile, type, action, full container id when it is a container, plain-text name, exit code for `die`, never attributes such as environment). The UI invalidates the matching queries (debounced) so tables update without a timer, and keeps a slow fallback poll.
7. Crash notification (UI, mine): a toast "<name> stopped with exit code N" for a `die` with a non-zero exit code that was not preceded by a `kill` or `stop` event for the same container in the previous 15 seconds, and "<name> was killed: out of memory" for `oom`. Our own Stop does not toast.
8. Out of scope: Compose rebuild or recreate, `docker compose` command, volumes in clean-up, desktop notifications.

## Tasks (dependencies in brackets)
Compose: C1 backend labels in the list; C2 backend project jobs [C1]; C3 UI grouping and project buttons [C1, C2].
Disk: D1 backend usage and build cache prune; D2 backend clean-up preview and job [D1]; D3 UI card [D1, D2].
Events: E1 backend watcher and SSE; E2 UI refresh and crash toast [E1].

## Review focus
1. Project actions never act on containers outside the named project and never force or remove running containers.
2. Clean-up never touches volumes or tagged images and the confirm strings cannot be bypassed.
3. The events watcher is bounded (reconnect backoff, no goroutine leak, no unbounded buffering) and never leaks environment or labels.
4. Jobs are cancellable and always record a truthful closing line and audit row.
