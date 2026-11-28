# Container management, first batch: implementation plan

**Goal:** add to the Containers table of a profile: Inspect, Pause and Unpause, Remove (one stopped container), Remove all stopped, and a link to published ports.

**Architecture:** new routes on the Docker write foundation (`internal/dockerc` typed targets and validators, `internal/httpapi/dockerwrite.go` writer with profile gate, advisory busy check, strict body, audit rows and error mapping), then UI pieces on the shared ConfirmDialog, RowActions, ActionButton and `useDockerMutation`. Same rules as the container actions plan (`2026-11-24-container-actions.md`).

## Design decisions (owner approved the batch on 2026-11-28; calls marked "mine" are mine)
1. Container ids are the full 64 lowercase hex characters only (Docker resolves id, then name, then prefix); the list exposes `fullId`.
2. Inspect is a read: `GET /api/profiles/{name}/containers/{id}` (no busy check, no audit row, UI must not poll, fetched once per dialog opening). Mine: it returns an allowlist only: name, image, created, state (status, exit code, started and finished times, health status), restart policy, published ports, mounts (type, source, destination, read-write or read-only), networks (name and address), memory and CPU limits, platform. It never returns environment values, command or entrypoint arguments, or labels (they often hold secrets), as for image inspect.
3. Pause and unpause: `POST .../containers/{id}/pause` and `/unpause`, no body, response `{"changed": true}`. A Docker 409 (already paused, not paused, not running) maps to the existing conflict answer with the fixed container message. Paused rows show Unpause; running rows show Pause, Stop and Restart.
4. Remove: `DELETE`-style route `POST .../containers/{id}/remove` (like the image remove route), never forced, never removes volumes (anonymous volumes stay behind and the dialog says so), refuses a running or paused container with the conflict answer, 404 when gone. Response `{"removed": true}`.
5. Remove all stopped: `POST .../containers/prune` with the fixed confirm string `delete-stopped-containers` in the body (422 if missing or wrong, 400 malformed), honest result like volume prune (removed names up to 1000, removedCount, truncated, resultComplete, nullable reclaimedBytes). Docker removes every stopped container of the VM at the moment it runs, including ones created after the UI listed them; the dialog says so and lists the names it knows.
6. Port link (UI only): a published TCP port becomes a link to `http://localhost:{hostPort}` opened in a new tab with `rel="noopener noreferrer"`. Mine: every published TCP port gets the link (the UI cannot know which are HTTP) with a tooltip naming the URL.
7. Out of scope: kill, rename, update limits, top, log follow, run, exec, copy files.

## Tasks
1. Backend A: inspect, pause, unpause. Opus security review.
2. Backend B: remove, prune stopped. Opus security review.
3. UI C: Inspect dialog, Pause and Unpause buttons, port link (depends on A).
4. UI D: Remove button and the Remove all stopped action on the Stopped group header (depends on B).

## Review focus
1. Hostile ids: names, prefixes, uppercase, path characters refused before any socket request.
2. Remove never deletes a running or paused container and never passes force or volumes.
3. Prune lists and confirm string cannot be bypassed; the answer is honest when Docker's reply cannot be read.
4. Inspect leaks no env, command, labels or daemon text.
5. Double click: one request; second answers truthfully.
