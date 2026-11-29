# REST and SSE API contract

This document is the single written contract between the Go backend and the React frontend. Backend handlers implement it and the frontend client and its types follow it. If the code and this file disagree, fix one of them in the same change.

It covers every route the five views need (dashboard, profile detail, capacity, configuration editor, operation log panel), one Server Sent Events stream, and one error body shape. It does not cover how routes are implemented.

The format is Markdown, not OpenAPI. The frontend keeps its response types in one TypeScript file and checks them against the example payloads here. An OpenAPI file can be added later without changing any route.

## 1. Conventions

- Base URL: `http://127.0.0.1:8787`. The server listens on loopback only, default port 8787.
- Every request and response body is JSON (`Content-Type: application/json`), except the event stream in section 5.
- Timestamps are RFC 3339 strings in UTC, for example `2026-11-23T01:08:04Z`.
- Every profile route carries the profile name in the path as `{name}`. The name is the Colima profile name (`default` for the default profile). It is path-escaped like any URL segment.
- Memory and disk sizes are in bytes in profile and metric payloads. The configuration routes use GiB, the unit Colima's YAML uses: `memoryGiB` may be fractional, `cpu` and `diskGiB` are whole numbers. Field names carry the unit (`memoryBytes`, `memoryGiB`) so the two cannot be mixed up.
- Unknown JSON fields in a request body are rejected with `400`.

### 1.1 Authentication

Every route under `/api` requires the startup token as `Authorization: Bearer <token>`. This is the only accepted channel. There is no query-string token, because query strings end up in history and logs.

- `GET /healthz` is outside `/api`, needs no token and returns `200 {"status":"ok"}`.
- The Host and Origin checks apply to every request, including `/healthz`. A bad Host or a foreign Origin returns `403`.
- A missing or wrong token returns `401` with `WWW-Authenticate: Bearer`. This also applies to unknown paths under `/api`, so an unauthenticated caller cannot map the routes.
- The server prints `http://127.0.0.1:<port>/#token=<token>` at startup. The browser keeps the token in memory and sends it on every call.

In the route tables below, "Token" is "yes" for every route under `/api`.

### 1.1.1 UI and asset routes (outside `/api`)

These routes are not part of the REST contract. They need no token, because a browser must load them before it can read the `#token` fragment, but the Host and Origin checks apply to all of them. Only `GET` and `HEAD` are accepted (`405` with `Allow: GET, HEAD` otherwise).

| Method | Path | Purpose |
| --- | --- | --- |
| `GET`, `HEAD` | `/`, `/assets/*`, `/theme-init.js`, other UI files | The embedded React build, with `index.html` for deep links (a missing path with a file extension is `404`) |
| `GET`, `HEAD` | `/docs/c4` and `/docs/c4/` | The C4 architecture page (HTML) |
| `GET`, `HEAD` | `/docs/c4/C4_Architecture.md` | The embedded architecture document, `text/markdown`, `Cache-Control: no-store` |

Nothing else under `/docs` is served: any other path is `404` and is never answered with `index.html`. The two document responses carry `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer` and their own `Content-Security-Policy`. The page's policy allows scripts only from `https://cdn.jsdelivr.net` (the two pinned, SRI-checked libraries `marked` and `mermaid`) and its own inline script by SHA-256 hash, inline styles, `connect-src 'self'`, and sets `object-src 'none'`, `base-uri 'none'`, `form-action 'none'` and `frame-ancestors 'none'`. The page needs internet access to load the two libraries.

### 1.2 Status codes

| Code | Meaning |
| --- | --- |
| `200` | Success with a body |
| `202` | Operation accepted and running as a job |
| `400` | Malformed input, unknown field, or an invalid range or query value |
| `401` | Missing or wrong token |
| `403` | Host or Origin not allowed |
| `404` | Unknown profile, job or path |
| `405` | Method not allowed for the path (the `Allow` header lists the allowed methods) |
| `409` | Conflict with current state |
| `422` | Field validation failed (configuration writes) |
| `500` | Unexpected server error |
| `502` | Colima or Docker failed or is not reachable |
| `503` | The backend is shutting down |

### 1.3 Docker write routes

Routes that change Docker objects (volumes, networks, images) live under `/api/profiles/{name}/...` and all follow the same rules, in this order. The first rule that fails answers; nothing reaches Docker before the last step.

1. **Profile.** `404 profile_not_found` for an unknown or malformed profile name, `409 invalid_state` when the VM is not running (`details.status` names the state).
2. **Busy check.** `409 profile_busy` (with `details.jobId`) while a start, stop or restart job runs on the profile, the same answer as the config route. The check is advisory: it sees only this backend's own jobs, not a `colima` run from a terminal or a configuration write in progress, and a job can start right after it. For that reason a slow Docker route (image pull, 3.30) does not hold the profile slot: it runs as a job that is not counted by this check, so a pull never blocks a start, stop, restart or configuration write.
3. **Body.** The body is a JSON object with the route's own keys, at most 1 MiB unless the route says otherwise. Unknown keys, repeated keys, keys in the wrong case, a `null` or non-object body, trailing data and a body over the limit are `400 bad_request`. A route that takes no body accepts an empty body or `{}` and nothing else. The strict decoder checks the top-level keys only: write bodies stay flat (no nested objects), unless the route validates the nested keys itself.
4. **Validation.** Object names (volumes, networks) match `[a-zA-Z0-9][a-zA-Z0-9_.-]*` and are at most 128 characters. Image references follow a narrower form of Docker's reference grammar (`[domain[:port]/]path[:tag][@digest]`): the registry domain may use uppercase letters, the path may not, IPv6 registry hosts are rejected, and the limit of 255 characters covers the whole reference, tag and digest included. The same rules apply to path parameters and body values, so `..`, `/`, `%`, spaces and control characters never reach a Docker URL. A failure is `422 invalid_request` with `details.fields` mapping the rejected key or path parameter to a fixed message, never to the request value.
5. **Docker call.** One fixed, typed call. Docker's own error text is never returned; only the fixed message and, for 404 and 409, `details.name` with the validated object name:

| Docker answer | Status | `code` | `details` |
| --- | --- | --- | --- |
| Object does not exist | `404` | `not_found` | `{"name":"pgdata"}` |
| In use (409) or predefined and protected (403) | `409` | `conflict` | `{"name":"pgdata"}` |
| Request values rejected (400) | `422` | `invalid_request` | `{"fields":{}}` |
| Socket missing or not answering, timeout, Docker 5xx | `502` | `docker_unavailable` | `{}` |
| Profile does not use the Docker runtime | `409` | `invalid_state` | `{"runtime":"not_docker"}` |
| The VM stopped between the profile lookup and the Docker client lookup | `409` | `invalid_state` | `{"status":"stopped"}` |
| Any other failure while getting the Docker client | `500` | `internal_error` | `{}` (a `failed` row is still written) |

The `502 docker_unavailable` message tells the causes apart: the socket is missing or not answering, Docker answered with an error, or Docker did not answer in time.

6. **Audit.** Every attempt that reaches step 5 appends one row to the action log (3.11) with the route's action name (`docker.<resource>.<verb>`, for example `docker.volume.remove`), the outcome `success` or `failed`, and as `detail` only the object name or reference. Requests refused in steps 1 to 4 write no row, so a hostile name never lands in the log. The row never contains body content, registry credentials or paths. A failed append is logged on the server and never changes the answer. The one exception is the image pull (3.30): it answers before its work is done, so its row is written when the job ends, with the job's real outcome (`success`, `failed` or `cancelled`). From step 5 on the call runs even if the browser disconnects (it is bounded by the route's own timeout), so the row says what happened. `failed` means the write was not confirmed: for `404`, `409` and `422` Docker refused it and nothing changed, but after a timeout, a dropped socket or a Docker `5xx` the change may or may not have been applied. The answer's status code tells the two apart; the row does not.

A successful write answers `200` with a JSON body, or `204` with none, as each route documents.

## 2. Error body

Every error response, from any route and from the middleware, has this shape. It is defined here once and every route's error table refers to it by status and `code`.

```json
{
  "error": {
    "code": "profile_busy",
    "message": "A job is already running on profile \"default\".",
    "details": { "jobId": "j_8f3a2c" }
  }
}
```

- `code` is a stable snake_case string that clients may switch on.
- `message` is text for people. Clients must not parse it.
- `details` is always an object, empty (`{}`) when there is nothing to add.

Error codes in use:

| Status | `code` | When | `details` |
| --- | --- | --- | --- |
| `400` | `bad_request` | Malformed JSON, unknown field, wrong type | `{}` |
| `400` | `invalid_range` | `from` after `to`, non-integer or non-positive `limit` or `maxPoints`, unparseable time | `{"parameter":"from"}` |
| `401` | `unauthorized` | Missing or wrong token | `{}` |
| `403` | `forbidden_host` | Host not allowed | `{}` |
| `403` | `forbidden_origin` | Origin not allowed | `{}` |
| `404` | `profile_not_found` | No profile with that name, or a malformed name | `{"name":"dev"}`, or `{}` when the name is malformed |
| `404` | `job_not_found` | No job with that id | `{"jobId":"j_x"}` |
| `404` | `not_found` | Unknown path (token present), or a Docker object a write route names does not exist (1.3) | `{}`, or `{"name":"pgdata"}` |
| `405` | `method_not_allowed` | Known path, wrong method (`Allow` header set) | `{}` |
| `409` | `profile_busy` | A job is running on that profile | `{"jobId":"<running job>"}` |
| `409` | `job_not_running` | Cancel on a job that already finished | `{"jobId":"...","state":"succeeded"}` |
| `409` | `conflict` | A Docker object is in use or protected (1.3) | `{"name":"pgdata"}` |
| `409` | `invalid_state` | Start on a running profile, stop on a stopped one, container list on a stopped VM, engine route on a running profile that does not use Docker | `{"status":"running"}` |
| `422` | `validation_failed` | Configuration values rejected | `{"fields":{"cpu":"must be between 1 and 16"}}` |
| `422` | `invalid_request` | A Docker write route rejected a name, reference or value (1.3) | `{"fields":{"name":"Not a valid Docker name."}}` |
| `500` | `internal_error` | Unexpected server error; the text never carries internal detail | `{}` |
| `502` | `colima_failed` | Colima could not be run or returned an error | `{}` |
| `502` | `docker_unavailable` | The Docker socket is missing or not answering | `{}` |
| `503` | `shutting_down` | The backend is stopping and accepts no new jobs | `{}` |

Reserved for later: `unsupported_version` (`502` or `409`, decided in the Colima versions issue #1). It is additive and no route changes if it arrives.

For `422`, `details.fields` maps each rejected field name to a message. The volume routes (3.18 to 3.21) use `name`, `labels`, `volume` (the path parameter) and `confirm`; the network routes (3.22 to 3.25) use `name`, `subnet`, `network` (the path parameter) and `confirm`; the image routes (3.26 to 3.29) use `image` (the path parameter), `repository`, `tag` and `confirm`; the run route (3.46) uses `name`, `ports[i].containerPort`, `ports[i].hostPort`, `ports[i].protocol`, `restartPolicy.name`, `restartPolicy.maxRetries`, `env[i].name`, `env[i].value`, `volumes[i].volume`, `volumes[i].destination`, `memoryMiB`, `cpus` and `volumes` (an unknown volume); the container routes (3.36, 3.38 and 3.39) use `id` (the path parameter), and the container prune (3.40) the build cache prune (3.42) and the Compose project remove (3.43) use `confirm`. Field names are the request body keys: `cpu`, `memoryGiB` and `diskGiB` for the config route (3.8), and `name`, `cpus`, `memoryGiB`, `diskGiB`, `rootDiskGiB`, `runtime`, `vmType`, `arch`, `mountType`, `kubernetesVersion`, `hostname`, `dns`, `dnsHosts`, `vzRosetta`, `portForwarder`, `networkMode`, `networkInterface`, `cpuType`, `mounts` and `env` for profile creation (3.17; array elements are named `dns[0]`, `dnsHosts[0].name`, `dnsHosts[0].address` and `mounts[0].path`; environment entries are named `env[0]` or `env.KEY`, see 3.17).

## 3. Routes

There are 61 routes under `/api` plus `/healthz`. All `/api` routes need the token and can also return `401` and `403` as described in 1.1, so those two are not repeated in each error table.

| Method | Path | Purpose |
| --- | --- | --- |
| `GET` | `/healthz` | Liveness, no token |
| `GET` | `/api/profiles` | List profiles |
| `GET` | `/api/profiles/{name}` | One profile |
| `POST` | `/api/profiles` | Create a profile (a start job on a new name) |
| `POST` | `/api/profiles/{name}/start` | Start a profile |
| `POST` | `/api/profiles/{name}/stop` | Stop a profile |
| `POST` | `/api/profiles/{name}/restart` | Restart a profile |
| `POST` | `/api/profiles/{name}/update` | Update the container runtime of a running profile |
| `POST` | `/api/profiles/{name}/delete` | Delete a profile as a job, only when its VM holds no Docker containers, images or volumes; needs the profile name as confirmation (3.32) |
| `GET` | `/api/profiles/{name}/contents` | Counts of Docker containers, images and volumes in a running profile (3.37) |
| `GET` | `/api/jobs/{id}` | Job status and captured output |
| `POST` | `/api/jobs/{id}/cancel` | Cancel a running job |
| `GET` | `/api/profiles/{name}/config` | Read configuration |
| `PUT` | `/api/profiles/{name}/config` | Update configuration |
| `GET` | `/api/profiles/{name}/metrics` | Metric history |
| `GET` | `/api/profiles/{name}/containers` | Containers with current usage |
| `GET` | `/api/profiles/{name}/images` | Docker images |
| `POST` | `/api/profiles/{name}/images/{image}/tag` | Add a tag to an image (3.26) |
| `GET` | `/api/profiles/{name}/images/{image}` | Inspect one image (3.27) |
| `DELETE` | `/api/profiles/{name}/images/{image}` | Remove an image or untag one reference, never forced (3.28) |
| `POST` | `/api/profiles/{name}/images/prune` | Remove unused images (dangling only, or all); needs a confirmation text (3.29) |
| `POST` | `/api/profiles/{name}/images/pull` | Pull an image as a job with progress; public registries only (3.30) |
| `GET` | `/api/profiles/{name}/volumes` | Docker volumes |
| `POST` | `/api/profiles/{name}/volumes` | Create a volume (3.18) |
| `GET` | `/api/profiles/{name}/volumes/{volume}` | Inspect one volume (3.19) |
| `DELETE` | `/api/profiles/{name}/volumes/{volume}` | Remove a volume, never forced (3.20) |
| `POST` | `/api/profiles/{name}/volumes/prune` | Remove all unused volumes, named ones included; needs a confirmation text (3.21) |
| `GET` | `/api/profiles/{name}/networks` | Docker networks |
| `POST` | `/api/profiles/{name}/networks` | Create a bridge network (3.22) |
| `GET` | `/api/profiles/{name}/networks/{network}` | Inspect one network (3.23) |
| `DELETE` | `/api/profiles/{name}/networks/{network}` | Remove a network, never forced (3.24) |
| `POST` | `/api/profiles/{name}/networks/prune` | Remove all unused networks; needs a confirmation text (3.25) |
| `GET` | `/api/profiles/{name}/engine` | Docker engine facts and disk usage |
| `GET` | `/api/profiles/{name}/containers/{id}/logs` | Recent output of one container |
| `POST` | `/api/profiles/{name}/containers/{id}/start` | Start a stopped container (3.36) |
| `POST` | `/api/profiles/{name}/containers/{id}/stop` | Stop a running container with Docker's default grace period (3.36) |
| `POST` | `/api/profiles/{name}/containers/{id}/restart` | Restart a container with Docker's default grace period (3.36) |
| `POST` | `/api/profiles/{name}/containers/{id}/pause` | Freeze a running container (3.36) |
| `POST` | `/api/profiles/{name}/containers/{id}/unpause` | Thaw a paused container (3.36) |
| `GET` | `/api/profiles/{name}/containers/{id}` | Details of one container: state, limits, ports, mounts, networks; never environment, command or labels (3.38) |
| `POST` | `/api/profiles/{name}/containers/{id}/remove` | Remove one stopped container, never forced, volumes kept (3.39) |
| `POST` | `/api/profiles/{name}/containers/prune` | Remove every stopped container; needs a confirmation text (3.40) |
| `GET` | `/api/profiles/{name}/docker/usage` | Docker disk usage per category with reclaimable figures (3.41) |
| `POST` | `/api/profiles/{name}/docker/build-cache/prune` | Delete the whole build cache; needs a confirmation text (3.42) |
| `GET` | `/api/profiles/{name}/docker/cleanup` | Preview what a Docker clean-up would remove now: stopped containers, unused networks, dangling images, build cache (3.44) |
| `POST` | `/api/profiles/{name}/docker/cleanup` | Run the Docker clean-up as a job; needs a confirmation text (3.45) |
| `POST` | `/api/profiles/{name}/images/{image}/run` | Create and start a container from a local image, from a strict allowlist of settings (3.46) |
| `GET` | `/api/profiles/{name}/actions` | Recent action log entries |
| `GET` | `/api/profiles/{name}/ssh-config` | SSH settings of a profile's VM (3.31) |
| `GET` | `/api/profiles/{name}/kubernetes` | Whether Kubernetes is enabled in a running profile's configuration (3.33) |
| `POST` | `/api/profiles/{name}/kubernetes/start` | Start the Kubernetes cluster as a job (3.34) |
| `POST` | `/api/profiles/{name}/kubernetes/stop` | Stop the Kubernetes cluster as a job (3.34) |
| `POST` | `/api/profiles/{name}/kubernetes/reset` | Reset the cluster, destroying its workloads and state; needs a confirmation text (3.34) |
| `POST` | `/api/profiles/{name}/kubernetes/delete` | Delete the cluster, destroying its workloads and state; needs a confirmation text (3.34) |
| `POST` | `/api/colima/cache/prune` | Clear Colima's cached downloads as a global job; needs a confirmation text (3.35) |
| `POST` | `/api/profiles/{name}/compose/{project}/start` | Start every container of a Compose project as a job, dependencies first (3.43) |
| `POST` | `/api/profiles/{name}/compose/{project}/stop` | Stop every container of a Compose project as a job, dependants first (3.43) |
| `POST` | `/api/profiles/{name}/compose/{project}/restart` | Stop, then start, a Compose project as a job (3.43) |
| `POST` | `/api/profiles/{name}/compose/{project}/remove` | Remove the containers of a stopped Compose project as a job; needs a confirmation text (3.43) |
| `GET` | `/api/profiles/{name}/compose/{project}` | Read one Compose project: services, dependencies and container states (3.47) |
| `GET` | `/api/profiles/{name}/compose/{project}/logs` | One merged, time-ordered log snapshot of the containers of a Compose project (3.48) |
| `GET` | `/api/events` | Server Sent Events stream |

### 3.1 `GET /healthz`

Token: no. Request body: none.

Response `200`:

```json
{ "status": "ok" }
```

Errors: `403` `forbidden_host` only (section 2).

### 3.2 `GET /api/profiles`

Token: yes. Request body: none. Used by the dashboard.

Response `200`:

```json
{
  "profiles": [
    {
      "name": "default",
      "status": "running",
      "runtime": "docker",
      "cpus": 4,
      "memoryBytes": 8589934592,
      "diskBytes": 107374182400,
      "colimaVersion": "0.8.1",
      "source": "both",
      "activeJobId": null
    },
    {
      "name": "dev",
      "status": "stopped",
      "runtime": "containerd",
      "cpus": 2,
      "memoryBytes": 4294967296,
      "diskBytes": 64424509440,
      "colimaVersion": "0.8.1",
      "source": "file_only",
      "activeJobId": "j_8f3a2c",
      "warnings": [
        {
          "code": "colima_version_unsupported",
          "message": "The installed Colima version is outside the tested 0.10.x line."
        }
      ]
    }
  ]
}
```

Fields:

- `status`: `running`, `stopped` or `unknown`.
- `runtime`: the container runtime name as Colima reports it.
- `cpus`, `memoryBytes`, `diskBytes`: allocated resources from configuration.
- `colimaVersion`: a string. Empty string when unknown.
- `source`: `both` (known to the CLI and to a config file), `cli_only` (running without a file) or `file_only` (a file that Colima does not list).
- `activeJobId`: the id of the running job on this profile, or `null`. The frontend uses it to disable buttons and to open the log panel.
- `warnings`: optional array of `{"code": "...", "message": "..."}` for non-fatal problems with that profile. The key is omitted when there are none. The codes in use are `colima_unavailable` (Colima could not be queried, so live fields are unknown), `config_unreadable` (the configuration folder could not be read), `config_invalid` (the profile file could not be read or parsed) and `colima_version_unsupported` (the installed Colima version is outside the tested 0.10.x line). Messages are fixed texts without paths. Clients must ignore codes they do not know.

State is read live on every call. An empty list is `{"profiles":[]}`.

Errors: `502` `colima_failed` when Colima cannot be queried and no profile data could be built.

### 3.3 `GET /api/profiles/{name}`

Token: yes. Request body: none. Used by the profile detail page.

Response `200`: one profile object, the same fields as an element of the list above (not wrapped), including the optional `warnings` array.

Errors: `404` `profile_not_found`, `502` `colima_failed`.

### 3.4 Start, stop, restart and update

`POST /api/profiles/{name}/start`, `POST /api/profiles/{name}/stop`, `POST /api/profiles/{name}/restart`, `POST /api/profiles/{name}/update`

`update` runs `colima update -p <profile>`, which refreshes the container runtime inside a running VM, and is refused with `409 invalid_state` unless the profile is running. The job has `action` `update`, holds the profile slot, streams output, can be cancelled and writes an `update` action log row.

Token: yes. Request body: none (an empty body or `{}`). The call returns at once and does not wait for the command.

Response `202`:

```json
{ "jobId": "j_8f3a2c" }
```

The client then follows the job with the event stream (section 5) and `GET /api/jobs/{id}`.

Errors:

- `404` `profile_not_found`.
- `409` `profile_busy`: another job is running on that profile. `details.jobId` is the running job.
- `409` `invalid_state`: start on a running profile, or stop on a stopped one. `details.status` is the current status. Restart is allowed from either state.
- `409` `invalid_state` with `details.reason` `cache_prune_running` (`details.jobId` is the prune) for start and restart while a cache prune runs (3.35).
- `409` `invalid_state` for `update` when the profile is not running (`details.status` is the current status; nothing is started).
- `400` `bad_request`: the body is not empty or `{}`.
- `502` `colima_failed`: Colima could not be queried or launched.
- `503` `shutting_down`: the backend is stopping and accepts no new jobs.
- `500` `internal_error`: unexpected failure.

### 3.5 `GET /api/jobs/{id}`

Token: yes. Request body: none. Used by the operation log panel.

Response `200`:

```json
{
  "id": "j_8f3a2c",
  "profile": "default",
  "action": "start",
  "state": "failed",
  "startedAt": "2026-11-23T01:10:00Z",
  "finishedAt": "2026-11-23T01:10:42Z",
  "exitCode": 1,
  "output": [
    { "seq": 1, "line": "\u001b[32mstarting colima\u001b[0m" },
    { "seq": 2, "line": "waiting for the VM to boot" }
  ],
  "truncated": false,
  "droppedLines": 0
}
```

Fields:

- `action`: `start`, `stop`, `restart`, `update`, `delete` (3.32), `create` (3.17), `image-pull` (3.30), `compose-start`, `compose-stop`, `compose-restart` or `compose-remove` (3.43), `docker-cleanup` (3.45), or `kubernetes-start`, `kubernetes-stop`, `kubernetes-reset` or `kubernetes-delete` (3.34). An `image-pull`, `docker-cleanup` or Compose job has `exitCode` `0` when it succeeded, `1` when it failed and `null` when it was cancelled; its `output` is a compact progress text, not process output.
- `state`: `running`, `succeeded`, `failed` or `cancelled`.
- `finishedAt` and `exitCode` are `null` while the job is running. `exitCode` is also `null` for a cancelled job whose process was killed.
- `output` holds the captured lines in order. Each line has a per-job `seq` that starts at 1 and rises by 1. Lines keep their ANSI escape sequences.
- Captured output is bounded. When the bound is hit the oldest lines are dropped, `truncated` is `true` and `droppedLines` counts them. The first `seq` in `output` is then `droppedLines + 1`, so the gap is visible and not silent.

How the panel avoids losing or repeating lines: open the stream first, call this route, render `output`, then render streamed `job.output` events whose `seq` is greater than the last `seq` already shown.

Finished jobs after a backend restart: jobs are kept in memory only, so while the backend process lives this route returns finished jobs with their full captured output. After a restart the in-memory jobs are gone and this route returns `404` `job_not_found` for them. The action log (section 3.11) still holds a summary row for each finished job, without its output.

Errors: `404` `job_not_found`.

### 3.6 `POST /api/jobs/{id}/cancel`

Token: yes. Request body: none.

Response `200`: the job object from 3.5, with `state` `cancelled`. The response is sent after the manager has recorded the cancellation, so a following `GET /api/jobs/{id}` shows `cancelled`.

Errors:

- `404` `job_not_found`.
- `409` `job_not_running`: the job already finished. `details.state` holds its final state.
- `400` `bad_request`: the body is not empty or `{}`.
- `500` `internal_error`: the cancellation was not recorded within 10 seconds (a repeated cancel then returns `200` or `409`).

### 3.7 `GET /api/profiles/{name}/config`

Token: yes. Request body: none. Used by the configuration editor.

Response `200`:

```json
{
  "name": "default",
  "cpu": 4,
  "memoryGiB": 8,
  "diskGiB": 100
}
```

These are the editable settings. The values are the ones the Config Service read from the profile's YAML file. Other keys in the file are not returned and are preserved on write.

Errors: `404` `profile_not_found`. The file is read directly, so `502` does not apply.

### 3.8 `PUT /api/profiles/{name}/config`

Token: yes. Used by the configuration editor.

Request body: the fields to change. Fields that are absent are left alone.

```json
{
  "cpu": 6,
  "memoryGiB": 12
}
```

Response `200`: the saved configuration and the restart-required list.

```json
{
  "config": { "name": "default", "cpu": 6, "memoryGiB": 12, "diskGiB": 100 },
  "restartRequired": ["cpu", "memoryGiB"]
}
```

`restartRequired` lists the changed fields that only take effect after a restart. It is empty (`[]`) when nothing needs one. The route never restarts the VM. The user starts a restart as a normal operation (3.4).

Errors:

- `400` `bad_request`: malformed body or unknown field.
- `404` `profile_not_found`.
- `409` `profile_busy`: a job is running on that profile. Nothing is written.
- `422` `validation_failed`: `details.fields` maps each bad field to a message. Nothing is written. Example:

```json
{
  "error": {
    "code": "validation_failed",
    "message": "Some values are not allowed.",
    "details": { "fields": { "cpu": "must be between 1 and 16", "diskGiB": "cannot be reduced" } }
  }
}
```

### 3.9 `GET /api/profiles/{name}/metrics`

Token: yes. Request body: none. Used by the capacity view for history. Current usage has no separate route: it is the last point of this route plus `metric` events (section 5).

Query parameters:

| Parameter | Default | Meaning |
| --- | --- | --- |
| `scope` | `vm` | `vm` or a container id |
| `from` | one hour before `to` | Start of the range, RFC 3339 |
| `to` | now | End of the range, RFC 3339 |
| `maxPoints` | `300` | Upper bound on returned points, at most `2000` (larger values are clamped) |

Response `200`:

```json
{
  "profile": "default",
  "scope": "vm",
  "from": "2026-11-23T00:10:00Z",
  "to": "2026-11-23T01:10:00Z",
  "points": [
    { "takenAt": "2026-11-23T00:10:00Z", "cpuPercent": 12.5, "memoryBytes": 2147483648, "diskBytes": 21474836480 },
    { "takenAt": "2026-11-23T00:10:30Z", "cpuPercent": 14.1, "memoryBytes": 2181038080, "diskBytes": 21474836480 }
  ]
}
```

`cpuPercent`, `memoryBytes` and `diskBytes` are each `null` when the sampler could not read that value (the first tick after a start, a Docker outage, a disk figure older than three minutes). A client must draw a gap for `null`, never `0`.

Points are in time order and are downsampled when the range holds more than `maxPoints` samples, so `points` never exceeds `maxPoints`. A range with no samples, or a scope with no samples, returns `"points": []`. A stopped profile also returns history, not an error.

Errors: `400` `invalid_range` (`from` after `to`, `maxPoints` below 1, unparseable time; `details.parameter` names the field), `404` `profile_not_found`.

### 3.10 `GET /api/profiles/{name}/containers`

Token: yes. Request body: none. Used by the capacity view for the per-container breakdown.

Response `200`:

```json
{
  "containers": [
    {
      "id": "3f9a1c0b7d2e",
      "fullId": "3f9a1c0b7d2e5a46c8d1f0b92e7a3c5d8f1b4e6a07c9d2e5f8a1b3c6d9e0f247",
      "name": "web",
      "image": "nginx:1.27",
      "state": "running",
      "cpuPercent": 0.8,
      "memoryBytes": 31457280,
      "status": "Up 2 hours",
      "createdAt": "2025-06-01T09:30:00Z",
      "ports": [
        { "containerPort": 80, "protocol": "tcp", "hostIp": null, "hostPort": null },
        { "containerPort": 443, "protocol": "tcp", "hostIp": "0.0.0.0", "hostPort": 8443 },
        { "containerPort": 443, "protocol": "tcp", "hostIp": "::", "hostPort": 8443 }
      ],
      "composeProject": "shop",
      "composeService": "web",
      "restartCount": 0,
      "oomKilled": false,
      "exitCode": 0
    }
  ]
}
```

- `id` is the value used as `scope` in the metrics route and in `metric` events, and in the logs route (3.16). It is the first 12 characters of the container id.
- `fullId` is the full 64 character lowercase hex id, the only id the container action routes (3.36) accept. It is an empty string if Docker reported an id of another shape.
- `state` is the Docker state string (`running`, `exited`, `paused`, and so on).
- `status` is Docker's human readable status text, for example `Up 2 hours` or `Exited (0) 3 days ago`. Never null.
- `createdAt` is the creation time as RFC 3339 in UTC.
- `ports` is an array, `[]` when the container has none. `hostIp` and `hostPort` are `null` for a port that is exposed but not published. The array is sorted by `containerPort`, then `protocol`, then `hostPort` (unpublished first), then `hostIp`. Docker lists a published port once per bound address, so one port can appear twice (`0.0.0.0` and `::`); both entries are kept.
- `composeProject` and `composeService` come from the container's Compose labels (`com.docker.compose.project` and `com.docker.compose.service`). They are the only label values the route ever returns. Each is plain text (no control or format characters) of at most 64 characters, and `composeProject` must match `^[a-z0-9][a-z0-9_-]*$`. A value that does not qualify is an empty string, and an invalid project empties both fields. A container without the labels has `""` for both, never `null`.
- `restartCount` (integer, never negative), `oomKilled` (boolean) and `exitCode` (integer) describe how the container ran and ended: Docker's restart count, whether the last run was killed for running out of memory, and the last exit code. Docker's list does not return them, so the server reads one inspect (3.38) per listed container whose state is not `created`. The three fields are all `null` together for a `created` container, for a container past the cap, and for one whose inspect failed or timed out. The list itself never fails because of this.
  1. At most 100 containers are read per request (the first 100 in Docker's list order that are not `created`; the rest get `null`), at most 8 inspect calls run at once, and one shared budget of 3 seconds covers the whole step. A container still unread when the budget ends gets `null`.
  2. The result is cached per profile for 10 seconds, keyed by the full container id and its `state` string, so the polling UI does not repeat the calls. A container whose state changed is read again. A failed read is not cached.
  3. Only the decoded integers and the boolean are used. No other inspect field is read and Docker's error text is never returned.
- `cpuPercent` and `memoryBytes` are current usage read live from the Docker Client when the request is handled. For a container that is not running both are `0`.
- A running VM with no containers returns `{"containers":[]}`. So does a running profile whose runtime is not Docker.

This route only reads. Control is in 3.36 and one container's details are in 3.38.

Errors:

- `404` `profile_not_found`.
- `409` `invalid_state`: the VM is stopped (`details.status` is `stopped`). This is the expected answer for a stopped VM, not a server error.
- `502` `docker_unavailable`: the VM is running but the Docker socket is missing or not answering.

### 3.11 `GET /api/profiles/{name}/actions`

Token: yes. Request body: none. Used by the profile detail page. History only: it never says what the current state is.

Query parameters:

| Parameter | Default | Meaning |
| --- | --- | --- |
| `limit` | `20` | Maximum entries, at most `100` (larger values are clamped) |

Response `200`, newest first:

```json
{
  "entries": [
    {
      "startedAt": "2026-11-23T01:10:00Z",
      "action": "start",
      "outcome": "failed",
      "detail": "colima exited with status 1"
    },
    {
      "startedAt": "2026-11-22T22:03:11Z",
      "action": "config_change",
      "outcome": "success",
      "detail": null
    }
  ]
}
```

- `action` is a string such as `start`, `stop`, `restart`, `delete`, `create`, `config_change`, `docker.image.pull`, `docker.cleanup`, `docker.container.restart` or `kubernetes-reset`. Clients must tolerate new values. The `detail` of a Kubernetes row names the verb (`kubernetes reset`, `kubernetes stop: colima exited with status 1`); a reset or delete that was cancelled or failed after colima ran adds `; the cluster may be partly changed`, and one that never ran says `not run: profile was not running or Kubernetes is not enabled`.
- `outcome` is `success`, `failed` or `cancelled`.
- `detail` is a short string or `null`.
- Entries carry no job id. Finished job output is not kept across a restart (see the C4 decisions table), so there is nothing to reopen.
- An empty log returns `{"entries":[]}`.

Errors: `400` `invalid_range` (`limit` below 1 or not an integer), `404` `profile_not_found`.

### 3.12 `GET /api/profiles/{name}/images`

Token: yes. Request body: none. Used by the Docker tab to list the images on the VM.

Response `200`:

```json
{
  "images": [
    {
      "id": "3f9a1c0b7d2e",
      "tags": ["nginx:1.27"],
      "sizeBytes": 192000000,
      "createdAt": "2026-05-02T09:41:07Z",
      "containers": 2
    }
  ]
}
```

- `id` is the first 12 characters of the image ID, without the `sha256:` prefix.
- `tags` is `[]` for an untagged image. It is never null.
- `sizeBytes` is the image size with shared layers counted in every image that uses them, so the sum over all images can exceed the disk use in the engine overview.
- `createdAt` is the creation time as RFC 3339 in UTC.
- `containers` is the number of containers, running or not, that use the image. It is counted from each container's image ID, so a container created from a tag that has since moved still counts against the old image. The count is a snapshot: a container started while the request runs can be missed.
- The list is sorted by first tag (untagged images last), then by `id`.
- A running VM with no images returns `{"images":[]}`. So does a running profile whose runtime is not Docker.

This route only reads. Tag, inspect, remove and prune are 3.26 to 3.29; there is no pull yet.

Errors:

- `404` `profile_not_found`.
- `409` `invalid_state`: the VM is stopped (`details.status` is `stopped`).
- `502` `docker_unavailable`: the VM is running but the Docker socket is missing or not answering.

### 3.13 `GET /api/profiles/{name}/volumes`

Token: yes. Request body: none. Used by the Docker tab to list the volumes on the VM.

Response `200`:

```json
{
  "volumes": [
    {
      "name": "pgdata",
      "driver": "local",
      "createdAt": "2026-04-11T18:02:55Z",
      "sizeBytes": 73400320,
      "containers": 1
    }
  ]
}
```

- `sizeBytes` and `containers` come from the engine's disk usage report. Both are `null` when the engine has no usage figure for the volume (older engines, or a value Docker reports as unknown). A volume of size zero or with no containers returns `0`, not `null`.
- `containers` is the number of containers, running or not, that mount the volume.
- `createdAt` is the creation time as RFC 3339 in UTC, or an empty string if the engine's value cannot be parsed.
- The response never contains the volume's mountpoint or any other host path.
- The list is sorted by `name`.
- A running VM with no volumes returns `{"volumes":[]}`. So does a running profile whose runtime is not Docker.
- The engine measures volume sizes while it answers, so this route is slower on VMs with large volumes. It has a 15 second budget.

This route only reads. Volumes are created, inspected, removed and pruned by the routes in 3.18 to 3.21.

Errors:

- `404` `profile_not_found`.
- `409` `invalid_state`: the VM is stopped (`details.status` is `stopped`).
- `502` `docker_unavailable`: the VM is running but the Docker socket is missing or not answering.

### 3.14 `GET /api/profiles/{name}/networks`

Token: yes. Request body: none. Used by the Docker tab to list the networks on the VM.

Response `200`:

```json
{
  "networks": [
    {
      "id": "9d1c0a47be12",
      "name": "bridge",
      "driver": "bridge",
      "scope": "local",
      "internal": false,
      "containers": 3
    }
  ]
}
```

- `id` is the first 12 characters of the network ID.
- `containers` is the number of containers attached to the network, and it includes stopped containers. The engine's network list has no attached containers, so the count is taken from the container list (each container's network ID). The count is a snapshot: a container started while the request runs can be missed.
- The list is sorted by `name`, then by `id`.
- A running VM always has the built-in networks, so the list is empty only for a running profile whose runtime is not Docker, which returns `{"networks":[]}`.

This route only reads. Networks are created, inspected, removed and pruned by the routes in 3.22 to 3.25.

Errors are the same as for 3.13.

### 3.15 `GET /api/profiles/{name}/engine`

Token: yes. Request body: none. Used by the Docker tab to show the engine facts and disk usage of the VM.

Response `200`:

```json
{
  "version": "27.3.1",
  "apiVersion": "1.47",
  "os": "linux",
  "arch": "aarch64",
  "cpus": 4,
  "memoryBytes": 8350000000,
  "containers": { "total": 5, "running": 3, "paused": 0, "stopped": 2 },
  "images": 12,
  "diskUsage": {
    "imagesBytes": 1200000000,
    "containersBytes": 4000000,
    "volumesBytes": 73400320,
    "buildCacheBytes": 0,
    "layersBytes": 900000000
  },
  "daemon": {
    "storageDriver": "overlay2",
    "loggingDriver": "json-file",
    "cgroupDriver": "systemd",
    "cgroupVersion": "2",
    "kernelVersion": "6.8.0-colima",
    "operatingSystem": "Ubuntu 24.04 LTS",
    "runtimes": ["runc"],
    "defaultRuntime": "runc",
    "rootless": false,
    "liveRestore": false,
    "minApiVersion": "1.24"
  },
  "compatibility": { "status": "ok", "clientApiVersion": "1.41" }
}
```

- `version` is the engine's version. `os` is the engine's OS type (`linux`), `arch` its architecture and `cpus` and `memoryBytes` what the engine sees inside the VM.
- `apiVersion` is the highest API version the engine supports, read from the engine's version call. It is not the API version this backend speaks to the engine, which is older and fixed.
- `containers` and `images` are the engine's own counts. They are a snapshot taken when the engine answers, so they can differ slightly from the list routes, which are separate calls.
- `diskUsage` is the engine's disk accounting in bytes, the same figures the sampler records for the capacity charts. `layersBytes` counts shared layers once, so it is not the sum of the image sizes.
- `daemon` summarises the engine's configuration, read from the same `/info` and `/version` answers (no extra request). Every string is plain text: a value with control or format characters, invalid UTF-8, or more than 128 bytes is returned as `""`. A field the engine does not report is `""` or `false`, never guessed. `runtimes` is the sorted, deduplicated list of the engine's runtime names (plain tokens of at most 32 characters, at most 20 entries, `[]` when none). `rootless` is `true` when the engine's security options list `name=rootless`. `minApiVersion` is the lowest API version the engine still accepts.
- `compatibility.status` compares the engine's `apiVersion` and `daemon.minApiVersion` with `clientApiVersion`, the API version this backend speaks (a constant, `1.41`), numerically on `major.minor` (so `1.9` is lower than `1.41`). `ok`: compatible. `engine_old`: the engine's highest API version is lower than the client's. `client_old`: the engine's `minApiVersion` is higher than the client's. `unknown`: a reported version cannot be parsed. An engine that reports no `minApiVersion` is judged on `apiVersion` alone. The status is one of these four fixed words, never free text.
- The response is a fixed subset. It never contains the engine's host name or name, its data directory, registry mirrors or insecure registries, proxy settings, labels, node or swarm details, plugins, init binary or any other host path. `daemon` does not change that: it is a fixed list of the fields above.
- The engine facts and the disk usage are read in parallel under one 15 second budget. If either read fails, the route answers `502`.

This route only reads. There is no prune or cleanup.

Errors:

- `404` `profile_not_found`.
- `409` `invalid_state`: the VM is stopped (`details.status` is `stopped`).
- `409` `invalid_state`: the VM is running but the profile does not use the Docker runtime, so there is no engine to describe. `details` is `{"runtime":"not_docker"}`. This differs from the list routes, which return an empty list.
- `502` `docker_unavailable`: the VM is running but the Docker socket is missing or not answering.

### 3.16 `GET /api/profiles/{name}/containers/{id}/logs`

Token: yes. Request body: none. Used by the Docker tab to show why a container stopped or failed.

Query parameter, optional: `tail`, the number of lines wanted. The default is 200 and values above 1000 are clamped to 1000. A value below 1, a value that is not a plain base 10 integer (no sign, no spaces, no hex, no decimals), an empty value or a repeated `tail` returns `400` `invalid_range` with `details.parameter` set to `tail`.

Response `200`:

```json
{
  "lines": [
    "2026-05-02T09:41:07.405003140Z server started",
    "2026-05-02T09:41:08.112003900Z listening on :8080"
  ],
  "truncated": false
}
```

1. `id` is the container id as `GET /api/profiles/{name}/containers` returns it: 12 to 64 lowercase hexadecimal characters. A name, a prefix, an uppercase id or anything else returns `404` `container_not_found` with a fixed message that does not repeat the input.
2. Each line starts with Docker's timestamp (RFC 3339 with nanoseconds, UTC) followed by a space and the text. Stdout and stderr are merged in the order Docker sent them, and there is no field that tells them apart.
3. The text is UTF-8: invalid bytes are replaced with U+FFFD. Trailing `\n` and `\r` are removed. A line is cut at 4000 characters, timestamp included. Output is split on newlines, so there is one entry per line. A line that Docker stored as several pieces (the json-file driver splits lines over 16 KiB) is joined back into one line, which is then cut at 4000 characters. A final line without a newline is kept.
4. `truncated` is `true` when the container has older output than `tail` lines, when any line was cut, when lines were dropped to keep the response under 512 KiB, or when Docker reported a read error part way through the output (the text of that error is never returned). The oldest lines are dropped first.
5. `lines` is `[]` for a container that has written nothing.
6. Stopped containers work, because Docker keeps their output. A container whose log driver does not keep readable logs (for example `none` or `syslog`) returns `409` `invalid_state` with `details` set to `{"reason":"logs_unavailable"}`.
7. Lines are raw container output. They can contain ANSI escape sequences, control characters and secrets, so clients must render them as plain text and never as HTML. The backend does not log or store them.
8. The snapshot is bounded by a 15 second read budget. There is no follow mode and no streaming.

This route only reads. Container control is in 3.36.

Errors:

1. `400` `invalid_range`: `tail` is not valid (`details.parameter` is `tail`).
2. `404` `profile_not_found`.
3. `404` `container_not_found`: the id is malformed, the container does not exist, or the profile is running but does not use the Docker runtime.
4. `409` `invalid_state`: the VM is stopped (`details.status` is `stopped`).
5. `409` `invalid_state`: the log driver cannot be read (`details.reason` is `logs_unavailable`).
6. `502` `docker_unavailable`: the VM is running but the Docker socket is missing or not answering, or Docker sent a stream that is not valid log framing.

### 3.17 `POST /api/profiles`

Token: yes. Creates a profile by starting a new VM with the basic settings and, optionally, the advanced ones (networking, DNS, hostname, SSH agent, Rosetta, port forwarder) and host folder mounts and environment variables for the VM. It is the same kind of job as a start (3.4), so the call returns at once, the output streams over the event stream (section 5) and the job appears in the action log with the action `create`.

Request body: a JSON object with a required `name` and these optional settings. Unknown keys are rejected, keys match exactly (case included) and may appear once. A key set to `null` counts as absent. The body is at most 256 KiB.

```json
{
  "name": "dev",
  "cpus": 4,
  "memoryGiB": 8,
  "diskGiB": 100,
  "rootDiskGiB": 20,
  "runtime": "docker",
  "vmType": "vz",
  "arch": "aarch64",
  "mountType": "virtiofs",
  "kubernetes": false,
  "kubernetesVersion": "",
  "hostname": "dev-vm",
  "dns": ["1.1.1.1", "2001:db8::1"],
  "dnsHosts": [{ "name": "example.com", "address": "192.0.2.10" }],
  "sshAgent": true,
  "vzRosetta": true,
  "portForwarder": "ssh",
  "mountInotify": false,
  "networkAddress": true,
  "networkMode": "bridged",
  "networkInterface": "en0",
  "mounts": [{ "path": "/home/user/src", "writable": false }],
  "env": { "HTTP_PROXY": "http://192.0.2.1:3128" }
}
```

1. A setting that is left out is not passed to Colima, so Colima's default applies. A body with only `name` is valid.
2. `name` follows the same rules as every other route (a letter or digit first, then letters, digits, dots, underscores and hyphens, at most 64 characters, no `..`). `default` is allowed. `colima` and any name starting with `colima-` (in any letter case) are rejected on `name`, because Colima maps them onto the default profile or another profile, so a creation would rewrite an existing profile. Names that merely contain the word (`colimadev`, `my-colima`) are fine. Names that differ only by letter case are the same profile.
3. `cpus`, `memoryGiB`, `diskGiB` and `rootDiskGiB` use the same ranges as the config route (3.8). `runtime` is `docker`, `containerd` or `incus`; `vmType` is `qemu`, `vz` or `krunkit`; `arch` is `aarch64` or `x86_64`; `mountType` is `sshfs`, `9p` or `virtiofs`. `kubernetesVersion` must look like `v1.31.2+k3s1`.
4. `kubernetesVersion` needs `kubernetes` to be `true`; otherwise it is rejected on `kubernetesVersion`. The route does not check which other combinations Colima accepts (for example Kubernetes with the `incus` runtime, or `9p` with the `vz` VM type). Colima refuses those itself and the job then fails with its output.
5. Colima saves the settings to the new profile's YAML file, so later starts reuse them.
6. The advanced settings are all optional, and each one becomes exactly one Colima flag (an array becomes the flag repeated, once per element). Every value is checked against the rule below before anything starts. A rejected value is answered on its key (for an array element on `dns[0]`, `dnsHosts[1].name` or `dnsHosts[1].address`) and nothing is launched. `false` and an empty value mean the same as leaving the key out.
   1. `hostname` (`--hostname`): one DNS label, 1 to 63 letters, digits or hyphens, starting and ending with a letter or digit.
   2. `dns` (`--dns`, repeated): an array of at most 8 IPv4 or IPv6 addresses. IPv4-mapped IPv6 addresses (`::ffff:192.0.2.1`) are accepted. A zone (`fe80::1%en0`), a port, a prefix or a host name is rejected. Repeated addresses are passed on as given.
   3. `dnsHosts` (`--dns-host name=address`, repeated): an array of at most 16 objects with exactly the keys `name` and `address`. `name` is a host name of dot-separated labels (letters, digits and hyphens, each label at most 63 characters, at most 253 in all, no trailing dot); `address` is an IPv4 or IPv6 address. A null element, an unknown or repeated key, or a value that is not a string is a `400`.
   4. `sshAgent` (`--ssh-agent`): boolean, forwards the SSH agent into the VM.
   5. `vzRosetta` (`--vz-rosetta`): boolean, enables Rosetta for amd64 emulation. Accepted only with `vmType` `vz` and `arch` `aarch64`; a left-out `vmType` or `arch` counts as Colima's default for this machine (`vz` and, on Apple Silicon, `aarch64`; on an Intel Mac a left-out `arch` is `x86_64`, so Rosetta then needs `arch` set to `aarch64` explicitly). Otherwise `422` on `vzRosetta`.
   6. `portForwarder` (`--port-forwarder`): `ssh`, `grpc` or `none`.
   7. `mountInotify` (`--mount-inotify`): boolean, propagates inotify file events to the VM.
   8. `networkAddress` (`--network-address`): boolean, assigns a reachable IP address to the VM.
   9. `networkMode` (`--network-mode`): `shared` or `bridged`.
   10. `networkInterface` (`--network-interface`): a host interface name, a letter or digit first, then letters, digits, dots, underscores and hyphens, at most 15 characters. Accepted only with `networkMode` `bridged`, otherwise `422` on `networkInterface`.
   11. `cpuType` (`--cpu-type`): a single CPU model name such as `max` or `cortex-a72`, a letter or digit first, then letters, digits, dots, underscores and hyphens, at most 64 characters. A feature list such as `host,+x2apic` is rejected.
7. Only the two cross-field rules above are checked here, because Colima's help text states them. Other combinations (`cpuType` with a VM type other than `qemu`, `bridged` without `networkAddress`, a port forwarder that a VM type does not support) are left to Colima: it refuses what it cannot run and the job then fails with its output.
8. `mounts` and `env` are the settings with real security weight, so they are validated more strictly than the rest. Both are optional; `null`, `[]` and `{}` mean the same as leaving the key out. Neither is ever repeated back in an error message or written to a log: a rejection names only the field.
   1. `mounts` (`--mount`, repeated): an array of at most 16 objects with exactly the keys `path` (a string) and `writable` (a boolean, default `false`). A read-only mount becomes `--mount path` and a writable one `--mount path:w`, in array order. Every mounted folder is visible to every container in the VM, and a writable one can be changed from inside it. An array of more than 16 is rejected on `mounts` alone, before any element is examined. A null or non-object element, an unknown key, a differently cased key (`Path`) or a repeated key is a `400`.
   2. `mounts[i].path` must be absolute and already clean: it starts with `/` and has no `..` or `.` segment, no repeated slash and no trailing slash (`/` itself is clean). It is at most 4096 bytes, valid UTF-8, and has no control character (NUL, newline and so on). It must not contain a comma, a double quote or a colon: Colima reads `--mount` as a comma separated, CSV-quoted list (so a comma would add a second mount and a quote is a parse error), and a colon begins the `:w` suffix. It must not contain `{`, `}` or `$` either, which start template and environment expansion in the tools Colima passes the value to. Spaces and other punctuation are fine and stay inside one argument.
   3. The path must exist on this machine at request time and be a directory. A missing path, a file and an unreadable path get the same message. Symlinks are resolved on purpose: the path that is checked is the resolved one, and the resolved path is what is passed to Colima, so a link cannot hide a broad folder, two names for one folder count as a duplicate, and a link swapped after the check has no effect. Two entries that are the same folder are rejected on the later `mounts[i].path`; sameness is decided by file identity, so case, Unicode normalisation and firmlink variants of one folder count too. The root `/` and the home folder, and the folders that contain the home folder (such as `/Users`), are too broad: they are refused when `writable` is `true` and allowed read-only. If the home folder cannot be determined, every writable mount is refused. The too-broad check is by file identity (device and inode), not by string, so APFS firmlinks (`/System/Volumes/Data/Users/me` is `/Users/me`), case and Unicode normalisation variants and bind mounts cannot get past it; a case-insensitive string comparison runs first as a cheap guard. A path whose identity cannot be read counts as not matching.
   4. `env` (`--env KEY=value`, repeated): a JSON object of string values, at most 32 entries. A repeated key is a `400`; keys that differ only in case are different variables. The entries are passed in the order of their keys (byte order), so the same body always gives the same command. Each key matches `[A-Za-z_][A-Za-z0-9_]*` and has at most 128 characters. Each value is at most 4096 bytes, has no NUL byte, may be empty and is passed as one argument, but two parser quirks are refused. Colima's `--env` is a pflag `stringToString`, probed read-only on 0.10.3 with `colima start --env ... --help`: with exactly one `=` in `KEY=value` it only trims double quotes off both ends of the whole argument, so `A=x"` would lose its quote (`A=x"y` is fine); with two or more `=` it parses the argument as one CSV record, so `A=x=1,"B=2"` silently creates a second variable `B` (past the key pattern and the 32 cap), `A=x=1,junk` and `A=x=1,B"q` fail with the value echoed into the job output, and a line break after the second `=` drops the rest. A value is therefore rejected when it ends with a double quote, or when it contains `=` together with a comma, a double quote, a carriage return or a line feed. Commas, quotes inside, line breaks, semicolons and a lone `=` are otherwise fine. An object of more than 32 entries is rejected on `env` alone. A bad key is answered on `env[i]`, `i` being its position in the sorted order (the key text is never echoed); a bad value is answered on `env.KEY`, where KEY has already passed the key pattern.
   5. What Colima does with the values is Colima's: for example, how it writes a value that holds a newline into the VM is not checked here.
9. What `colima start --help` (Colima 0.10.3, read-only) says about these flags: `-V, --mount strings: directories to mount, suffix ':w' for writable, disable with 'none'` and `--env stringToString: environment variables for the VM (default [])`. The help does not say whether giving `--mount` replaces the default mount of the home folder; that behaviour is unverified here. The UI must therefore tell the user that mounts they list may replace the default home mount. The API never sends `none`, so a request cannot ask for the default mounts to be disabled.

Response `202`:

```json
{ "jobId": "j_8f3a2c", "profile": "dev" }
```

`profile` echoes the requested name. The client then follows the job as in 3.4.

Errors:

1. `400` `bad_request`: malformed JSON, a body that is not an object, an unknown, repeated or differently cased key, a value of the wrong type (including a number that is not an integer where one is needed or does not fit), or a body over 256 KiB. Nothing is launched.
2. `422` `validation_failed`: `details.fields` maps every rejected key to a fixed message, `name` included (missing, empty or malformed). Messages never repeat the request text. Nothing is launched. Example:

```json
{
  "error": {
    "code": "validation_failed",
    "message": "Some values are not allowed.",
    "details": { "fields": { "name": "is required", "cpus": "must be between 1 and 16" } }
  }
}
```

3. `409` `profile_exists`: the name is listed by Colima or has a folder under the Colima home, in any letter case. Nothing is launched, so an existing profile's settings are never rewritten.
4. `409` `profile_busy`: a job is already running on that name, in any letter case. `details.jobId` is the running job.
5. `502` `colima_failed`: Colima could not be queried or launched.
6. `503` `shutting_down`: the backend is stopping and accepts no new jobs.
7. `500` `internal_error`: unexpected failure.

A failed creation can leave a half-created profile behind (a folder, a YAML file, a partial VM). It then shows up in the profile list as stopped. The user can remove it with the delete route (3.32). Until Colima has written the profile's folder, `GET /api/profiles/{name}/actions` answers `404` for the new name, even though the job and its action row exist.

### 3.18 `POST /api/profiles/{name}/volumes`

Token: yes. Creates a local volume. It follows the Docker write rules in 1.3 (profile, busy check, strict body, validation, one fixed Docker call, action log row `docker.volume.create`). The body is at most 16 KiB.

Request:

```json
{
  "name": "data",
  "labels": { "team": "backend" }
}
```

- `name` is required and follows the object name rule of 1.3.
- `labels` is optional (absent, `null` and `{}` mean none). It is the one nested value of a write body, so this route validates it itself, by hand, before Docker is reached: it must be an object whose values are all strings; at most 16 labels; a repeated key is refused (the usual JSON parsers let the last one win, so it is refused instead); two keys that differ only in letter case are refused; a key is 1 to 63 characters of `[a-zA-Z0-9_.-]` starting with a letter or digit, and may not start with `com.docker.`, `io.docker.` or `org.dockerproject.` (compared without regard to case), which Docker reserves; a value is valid UTF-8 of at most 256 bytes without control characters, and may be empty. Any failure is `422 invalid_request` with `details.fields` holding the single key `labels` and a fixed message: the answer never repeats a key or a value.
- No driver and no driver options are accepted (`driver`, `driverOpts` are unknown keys, `400`). The volume is always created with the `local` driver.

Response `201`, the same fields as a list entry (3.13):

```json
{
  "name": "data",
  "driver": "local",
  "createdAt": "2026-04-11T18:02:55Z",
  "sizeBytes": null,
  "containers": null
}
```

`sizeBytes` and `containers` are `null` because Docker's create answer carries no usage figures. The labels are not echoed; read them with 3.19.

Errors: the shared ones of 1.3, plus `409 conflict` (`details.name`) when a volume with that name already exists. Docker itself answers `201` with the existing volume when the name and driver match, so the backend checks for the name first (an inspect, `404` means free) and refuses. Two creates of the same name racing each other can both pass that check; Docker then treats the second as a no-op on the same volume, nothing is overwritten.

### 3.19 `GET /api/profiles/{name}/volumes/{volume}`

Token: yes. Request body: none. Inspects one volume. It follows the profile, body, validation and error rules of 1.3 but it is a read: it does not check the busy state (it works while a job runs) and it writes no action log row. Clients should still not poll it: it is meant to be asked for when the user opens a volume, and it can be slow because the size comes from the engine's disk usage report.

Response `200`:

```json
{
  "name": "pgdata",
  "driver": "local",
  "createdAt": "2026-04-11T18:02:55Z",
  "sizeBytes": 73400320,
  "labels": { "team": "backend" },
  "containers": 1,
  "containerNames": ["db"]
}
```

- `labels` are the volume's labels as Docker reports them (an empty object when none). They are the user's own data and are returned as stored; they are never logged and never appear in an error answer.
- `containers` is the number of containers, running or not, that mount the volume, and `containerNames` lists their names (sorted; a container without a name shows its short id).
- `sizeBytes` is `null` when the engine has no figure. It comes from the engine's disk usage report, the only call that has sizes, so this route can be slow on VMs with large volumes.
- The response never contains the mountpoint, the driver options or any other host path.

Errors: the shared ones of 1.3, plus `404 not_found` (`details.name`) for an unknown volume and `422 invalid_request` (`details.fields.volume`) for a malformed name.

### 3.20 `DELETE /api/profiles/{name}/volumes/{volume}`

Token: yes. Request body: none. Removes one volume. Response `204` with no body. Action log row `docker.volume.remove`.

The removal is never forced: no `force` parameter exists, and the backend never sends one to Docker. Before removing, it asks Docker which containers, running or stopped, mount the volume. If there is at least one, no remove request is sent and the answer is `409 conflict` with `details.name` and `details.containers` (the number of containers; no names, no paths). If a container starts using the volume after that check, Docker refuses itself and the answer is the same `409` without `details.containers`.

Errors: the shared ones of 1.3, plus `404 not_found` for an unknown volume, `409 conflict` for a mounted volume and `422 invalid_request` (`details.fields.volume`) for a malformed name. A volume literally named `prune` is removed with this route like any other.

### 3.21 `POST /api/profiles/{name}/volumes/prune`

Token: yes. Removes unused volumes. **This deletes data and cannot be undone.** Because of that the request must carry a fixed confirmation text. Action log row `docker.volume.prune` with no detail. It has a 2 minute budget.

Request:

```json
{
  "confirm": "delete-unused-volumes"
}
```

- `confirm` must be exactly `delete-unused-volumes`. An empty body, `{}`, a missing or `null` key and any other string answer `422 invalid_request` with `details.fields` holding `confirm`; Docker is not reached and no log row is written. Any other key (including a filter), a repeated key, trailing data and a non-object body are `400 bad_request`. The body is at most 1 KiB.

Response `200`:

```json
{
  "removed": ["scratch", "9f2c0d1e4b7a3c5d8e6f0a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5"],
  "removedCount": 2,
  "truncated": false,
  "reclaimedBytes": 104857600,
  "includesNamedVolumes": true,
  "resultComplete": true
}
```

- `removed` lists the volumes Docker deleted (sorted, `[]` when there was nothing to remove), at most 1000 names. Names that do not follow the object name rule of 1.3 are never listed or echoed.
- `removedCount` is the number of volumes Docker says it deleted. `truncated` is `true` when `removed` lists fewer names than `removedCount` (more than 1000 volumes, or names that were left out). Names are never dropped without `truncated` being set.
- `reclaimedBytes` is the space Docker says it freed, at least `0`.
- `includesNamedVolumes` is `true`: on the Docker API version this backend pins (v1.41) the prune removes every volume that no container uses, **named volumes included**, not only anonymous ones. A volume you created by name and have not attached yet is removed too.
- `resultComplete` is `false` when Docker ran the prune (it answered `200`) but its answer could not be read in full: the body was too large, not the expected JSON or cut off by a dropped connection or the deadline, or `SpaceReclaimed` does not fit a 64-bit integer. The volumes are already gone, so the route still answers `200` and writes a `success` row; it reports what it does not know as `null` (`removedCount`, `reclaimedBytes`) and `removed` may be empty or short. A client must show this as "the prune ran, the figures are unknown", never as a failure:

```json
{
  "removed": [],
  "removedCount": null,
  "truncated": false,
  "reclaimedBytes": null,
  "includesNamedVolumes": true,
  "resultComplete": false
}
```

How the v1.41 behaviour was verified. The v1.41 API description of `POST /volumes/prune` lists `label` as the only filter and no `all` filter. The API version history for v1.42 says: "`POST /volumes/prune` will now only prune "anonymous" volumes (volumes which were not given a name) by default. A new filter parameter `all` can be set to a truth-y value (`true`, `1`) to get the old behavior." The backend sends `/v1.41/volumes/prune` with no filters, so it gets the pre-1.42 behaviour: all unused volumes. A newer engine keeps that behaviour for a client that asks for v1.41 (the engine answers each request according to the version in its URL). The check was made against the published documentation only; nothing was pruned on any engine to test it. A unit test pins the API version and fails if it changes, so moving the pin forces this decision to be made again.

Errors: the shared ones of 1.3, plus the `422` and `400` above.

### 3.22 `POST /api/profiles/{name}/networks`

Token: yes. Creates a bridge network. It follows the Docker write rules in 1.3 (profile, busy check, strict body, validation, one fixed Docker call, action log row `docker.network.create`). The body is at most 4 KiB.

Request:

```json
{
  "name": "backend",
  "internal": false,
  "subnet": "172.28.0.0/16"
}
```

- `name` is required and follows the object name rule of 1.3. The names `bridge`, `host`, `none` and `ingress` are refused in any letter case (`422`, `details.fields.name`), like their removal.
- `internal` is optional (absent and `null` mean `false`). An internal network has no route to the outside.
- `subnet` is optional (absent and `null` mean that Docker chooses). It is one CIDR, IPv4 or IPv6, and nothing else: no list, no gateway, no IP range. Anything that fails the rules below is `422 invalid_request` with `details.fields` holding the single key `subnet` and a fixed message; the answer never repeats the value.
  1. It must be ASCII text of at most 64 characters, with no spaces, control or format characters, no zone and no bare address, and an IPv4-mapped IPv6 address (`::ffff:...`) is refused.
  2. The prefix length must be 8 to 28 for IPv4 and 48 to 120 for IPv6. That refuses `/0` and ranges too wide to be a network, and ranges too small to hold a gateway and containers.
  3. The range must not overlap any of these, and overlap is what counts, so a short prefix cannot contain a refused range (`192.168.0.0/16` is refused because it contains `192.168.5.0/24`):
     1. `127.0.0.0/8` and `::1`, loopback.
     2. `0.0.0.0/8` and `::/8`, the unspecified or "this network" range, never valid for hosts (this also refuses `0.1.0.0/16`).
     3. `169.254.0.0/16` and `fe80::/10`, link-local.
     4. `224.0.0.0/4` and `ff00::/8`, multicast.
     5. `240.0.0.0/4`, reserved, and `::ffff:0:0/96`, IPv4-mapped.
     6. `192.168.5.0/24`, the user-mode network Colima's VM uses for its own gateway and DNS. A network on it would cut the VM off.
  4. **Host bits are ignored.** `172.28.0.5/16` is read as `172.28.0.0/16`, and the masked form is what is sent to Docker, so Docker never stores something other than what was checked.
  Docker checks the new range against its other networks only and answers `409 conflict` on an overlap there. It does not check the host's or the VM's routes: apart from `192.168.5.0/24` above, a range that collides with something else on the VM or the host's network is not detected.
- No driver and no options are accepted (`driver`, `options`, `attachable`, `enableIPv6`, `gateway` and the like are unknown keys, `400`). The network is always created with the `bridge` driver. The Docker request carries exactly: the name, the driver `bridge`, `Internal`, `CheckDuplicate: true`, at most one IPAM subnet, and `EnableIPv6: true` only when that subnet is IPv6 (Docker ignores an IPv6 subnet on a network without IPv6). It never carries driver options, labels, `Attachable`, `Ingress` or a swarm scope.

Response `201`, the same fields as a list entry (3.14):

```json
{
  "id": "9d1c0a47be12",
  "name": "backend",
  "driver": "bridge",
  "scope": "local",
  "internal": false,
  "containers": 0
}
```

If Docker answered `201` but its answer could not be read (too large, not the expected JSON, or cut off by a dropped connection or the deadline), the network exists and the route still answers `201` with `"id": ""`: the list (3.14) has the id.

Errors: the shared ones of 1.3, plus `409 conflict` (`details.name`) when a network with that exact name exists, and `422` for `name` or `subnet`. Duplicate names are refused in two ways. The backend first looks the name up (an inspect) and does not create anything if that lookup fails for any reason other than "no such network". Only a network whose name equals the requested one counts as a duplicate: a name that merely starts an existing network's id is free, and so is a lookup Docker answers with `400` (an ambiguous id prefix or two networks of one name, where no single network is meant). The create request also carries `CheckDuplicate`, because on Docker API v1.41 a create without it makes a second network with the same name, which then cannot be addressed by name. Docker's own documentation calls that check best effort, so two creates of one name racing each other can both pass and leave two networks with that name; the list shows both by id. This was checked against the published API description only; no network was created on any engine to test it.

### 3.23 `GET /api/profiles/{name}/networks/{network}`

Token: yes. Request body: none. Inspects one network by name, or by its short (12 characters) or full (64 characters) lowercase hex id. It follows the profile, body, validation and error rules of 1.3 but it is a read: it does not check the busy state and it writes no action log row. Clients should not poll it; ask for it when the user opens a network.

Response `200`:

```json
{
  "id": "9d1c0a47be12",
  "name": "backend",
  "driver": "bridge",
  "scope": "local",
  "internal": false,
  "subnets": [{ "subnet": "172.28.0.0/16", "gateway": "172.28.0.1" }],
  "containers": [{ "name": "api", "ipv4Address": "172.28.0.2", "ipv6Address": "" }]
}
```

- `subnets` lists the network's address ranges in canonical form, `gateway` is `""` when there is none. Ranges the engine reports in a form that is not a CIDR are left out.
- `containers` lists the containers that are attached: those the engine reports as connected (with their addresses, without the prefix length) and those the container list says use the network, found by the network's id or name, stopped and never-started ones included (with empty addresses). A never-started container that was configured with the network by id rather than by name cannot be found before it starts, so the list is a best effort, not a guarantee. It is sorted by name. A container name that is not a plain name is replaced by its short id. Nothing else about a container is returned.
- Options, labels, endpoint ids and MAC addresses are never returned.
- A name and a 12 character id look alike: Docker resolves names before id prefixes, so a network whose name is a 12 character hex string is the one found for that text, not the network with that id. A client must send the network's name (the UI of issue #123 sends the name). A text that two networks match (an ambiguous id prefix, or two networks of one name) is `404`.
- `name` is the network's name when it is a plain object name, else its short id. All other strings are re-parsed or fixed values.
- Text that is neither a valid name nor a 12 or 64 character hex id is `422` (`details.fields.network`). Docker also resolves a name by any id prefix; the backend does not: if the network Docker finds is not the one the text names exactly (its name, or a 12 or 64 character id prefix), the answer is `404`.

Errors: the shared ones of 1.3, plus `404 not_found` (`details.name`) for an unknown network and `422 invalid_request` (`details.fields.network`).

### 3.24 `DELETE /api/profiles/{name}/networks/{network}`

Token: yes. Request body: none. Removes one network, found by name or id as in 3.23. Response `204` with no body. Action log row `docker.network.remove`.

The removal is never forced: no `force` parameter exists and the backend never sends one. Before removing, it looks the network up and refuses, without sending any remove request:

1. The predefined networks `bridge`, `host` and `none`, matched by name in any letter case (so also when reached by id), and the swarm `ingress` network: `409 conflict` with `details.name`.
2. A network with attached containers, running, stopped or created but not started (found as in 3.23, with the same best-effort limit): `409 conflict` with `details.name` and `details.containers` (the number of containers; no names, no addresses). If a container attaches after that check, Docker refuses itself and the answer is the same `409` without `details.containers`.

The remove request then goes to the network's full id, as Docker reported it in the lookup, never to the text of the URL.

Errors: the shared ones of 1.3, plus `404 not_found` for an unknown network, `409 conflict` as above and `422 invalid_request` (`details.fields.network`). A network literally named `prune` is removed with this route like any other.

### 3.25 `POST /api/profiles/{name}/networks/prune`

Token: yes. Removes unused networks. This cannot be undone. Because of that the request must carry a fixed confirmation text. Action log row `docker.network.prune` with no detail. It has a 2 minute budget. Docker never prunes the predefined networks (`bridge`, `host`, `none`). What counts as unused is Docker's own rule and the backend does not second-guess it: a network that no running container uses may be removed even if a stopped container is configured for it. No filters are sent and none can be given.

Request:

```json
{
  "confirm": "delete-unused-networks"
}
```

- `confirm` must be exactly `delete-unused-networks`. An empty body, `{}`, a missing or `null` key and any other string (including the volume prune text) answer `422 invalid_request` with `details.fields` holding `confirm`; Docker is not reached and no log row is written. Any other key, a repeated key, trailing data and a non-object body are `400 bad_request`. The body is at most 1 KiB.

Response `200`:

```json
{
  "removed": ["old-backend", "scratch"],
  "removedCount": 2,
  "truncated": false,
  "resultComplete": true
}
```

- `removed` lists the networks Docker deleted (sorted, `[]` when there was nothing to remove), at most 1000 valid names. Names that do not follow the object name rule of 1.3 are never listed or echoed.
- `removedCount` is the number of networks Docker says it deleted. `truncated` is `true` when `removed` lists fewer names than `removedCount`.
- `resultComplete` is `false` when Docker ran the prune (it answered `200`) but its answer could not be read: the body was too large, not the expected JSON or cut off by a dropped connection or the deadline. The networks are already gone, so the route still answers `200`, writes a `success` row and reports `removedCount` as `null` with `removed` empty. A client must show this as "the prune ran, the list is unknown", never as a failure:

```json
{
  "removed": [],
  "removedCount": null,
  "truncated": false,
  "resultComplete": false
}
```

Errors: the shared ones of 1.3, plus the `422` and `400` above.

### 3.26 `POST /api/profiles/{name}/images/{image}/tag`

Token: yes. Adds a tag to an image. It follows the Docker write rules in 1.3 (profile, busy check, strict body, validation, Docker calls, action log row `docker.image.tag`; the `detail` is `<image text> -> <repository>:<tag>`, built from the validated values). The body is at most 4 KiB.

`{image}` is the image's short (12 characters) or full (64 characters) lowercase hex id, or a reference the image carries (3.27 explains how it is matched). A reference containing `/` or `:` must be sent URL-escaped (`team%2Fapp%3Av1`).

Request:

```json
{
  "repository": "registry.example.com:5000/team/app",
  "tag": "v2"
}
```

- `repository` and `tag` are both required (no default `latest`). A missing or `null` value is `422 invalid_request` with `details.fields` naming each rejected key; the answer never repeats a value.
- `repository` is the name part of a reference: lowercase path components separated by `/`, optionally preceded by a registry host with an optional port (`localhost:5000/app`, `ghcr.io/owner/app`; the host may use uppercase letters, IPv6 hosts are refused). No tag, no digest, no `@`, no whitespace, no control or format characters. A single 64 character hex name and the name `sha256` are refused (they would make `sha256:<hex>` read like an image id). The text is passed to Docker as given and Docker applies its own defaults (an unqualified name means Docker Hub); no registry is contacted.
- `tag` is 1 to 128 characters of `[a-zA-Z0-9_.-]`, not starting with `.` or `-`.
- Repository, `:` and tag together are at most 255 characters.

Response `204` with no body (read the image list, 3.12, for the new tag list).

What the backend does, in order: looks the image up (3.27 rules, `404` when unknown); looks `repository:tag` up (only a `404` means the tag is free; any other answer, a `409` included, stops the request); and only then sends the tag request, to the image's **full id**, never to the URL text. Docker's own tag call silently moves a tag that already exists from the image that holds it to the new one, which would leave the old image untagged. The backend refuses that: a `repository:tag` that is already on **another** image is `409 conflict` and no tag request is sent (untag it first with 3.28). A tag that is already on this very image succeeds without a request. If the lookup of the target cannot be answered, nothing is sent (fail closed). The lookup and the tag request run one at a time per engine inside this backend, so two tag requests through the UI cannot steal a tag from each other. They are still not atomic against Docker: a tag created by a `docker` command in a terminal in between can still be moved by Docker.

Errors: the shared ones of 1.3, plus `404 not_found` (`details.name` is the image text), `409 conflict`, `422 invalid_request` (`details.fields` with `image`, `repository` and or `tag`) and `400 bad_request` (unknown key such as `force`, wrong type, trailing data).

### 3.27 `GET /api/profiles/{name}/images/{image}`

Token: yes. Request body: none. Inspects one image. It follows the profile, body, validation and error rules of 1.3 but it is a read: it does not check the busy state and it writes no action log row. Clients must not poll it; ask for it when the user opens an image.

How `{image}` is matched, for this route and for 3.26 and 3.28. A 12 or 64 character lowercase hex text is an image id: the image Docker finds must have an id starting with it. Any other text must be a valid image reference and must equal, exactly, one of the tags or digests of the image Docker found (or equal one of them once `:latest` is added, when the text has no tag and no digest). Docker itself also resolves id prefixes of any length and normalises registry names (`docker.io/library/...`); neither is accepted, so the image acted on is always the one the text names. Consequences: use the tag or digest exactly as the image list shows it; a repository literally named like a 12 character hex id is read as an id and cannot be addressed by name; an ambiguous id prefix (Docker answers `400`) is `404`.

Response `200`:

```json
{
  "id": "3f9a1c0b7d2e",
  "tags": ["app:v1", "app:v2"],
  "digests": ["app@sha256:9b2f5d1c0a7e4b3d8c6f2a1e0d9c8b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e2d1c"],
  "sizeBytes": 192000000,
  "createdAt": "2026-05-02T09:41:07Z",
  "architecture": "amd64",
  "os": "linux",
  "exposedPorts": [80, 443],
  "containers": 1,
  "containerNames": ["web"],
  "layers": [
    { "createdAt": "2026-05-02T09:41:07Z", "sizeBytes": 4096 },
    { "createdAt": null, "sizeBytes": 0 }
  ],
  "layerCount": 2
}
```

- `id` is the first 12 characters of the image id. `tags` and `digests` list the references the image carries (only well-formed ones; sorted; `[]` for none).
- `createdAt` is RFC 3339 in UTC, or `null` when Docker's value could not be read. `architecture` and `os` are plain tokens (`amd64`, `linux`) or `""`.
- `exposedPorts` are port numbers only, sorted and without duplicates (the protocol is dropped), at most 100.
- `containers` is the number of containers, in any state, whose image id is this image, and `containerNames` lists their names (sorted; a name that is not a plain name shows the container's short id).
- `layers` is the history as creation time and size only, newest first, at most 200 entries; `layerCount` is the real number of layers.
- **What is never returned.** The command that built each layer (`CreatedBy`: it can hold secrets from `ARG` and `ENV` lines), a layer's comment, tags or author, the image's environment variables, labels, command, entrypoint, user, working directory, volumes, the graph driver paths and the layer digests. They are not decoded from Docker's answer at all, so no later code change can leak them by accident. A test feeds an answer with secrets in every one of those fields and checks that none appears.

Errors: the shared ones of 1.3, plus `404 not_found` (`details.name`) and `422 invalid_request` (`details.fields.image`).

### 3.28 `DELETE /api/profiles/{name}/images/{image}`

Token: yes. Request body: none. Removes an image, or one reference of it. Action log row `docker.image.remove` with the image text as `detail`. It has a 2 minute budget.

The removal is never forced: no `force` parameter exists and the backend never sends one. It sends `noprune=1`, so Docker keeps untagged parent images (only what the caller named is touched; leftover dangling parents are removed by a prune, 3.29). The text is matched as in 3.27 and the delete requests go to the **exact reference Docker reported**, or the image's full id, never to the URL text.

1. **By id** (12 or 64 hex characters): the image and all its tags and digests are removed, but only when no container uses it. Docker refuses a delete by id when the image has more than one reference unless forced, so the backend removes the references on its own, never forced. It deletes the **tags** first, each as a separate request, and skips a tag Docker has already listed as untagged. Docker drops a repository's digest references itself when that repository's last tag goes (and deletes the image with its last reference), so after the tags the backend reads the image again by its full id: `404` there means it is gone; otherwise it removes what is left from that fresh answer (digests, or the image by its full id once no reference remains). A `404` on any request after the first success counts as "already removed", not as an error. If the image has a reference that is not a well-formed reference, nothing is removed and the answer is `409 conflict`.
2. **By tag or digest reference**: only that reference is removed (untag). Docker deletes the image when it was its last reference. On Docker's classic image store removing the last tag of a repository also drops that repository's digest references. On the containerd image store, removing a digest reference may also remove the tags of that repository that point at the image. The `untagged` list of the answer is authoritative about what happened.

Partial failure. A removal by id can take several requests. If one of them fails after an earlier one succeeded, the answer is the usual error (`409` or `502`, same codes and messages as 1.3) and its `details` also carry `untagged` and `deleted` (the validated references and 12 character ids Docker had already reported), so the client can say that part of the removal happened. The action log row says `failed`. A failure of the first request carries neither key.

In use. Before any delete the backend asks Docker for all containers, running, stopped or created, and counts those whose image id is this image. If there is at least one, no delete is sent and the answer is `409 conflict` with `details.name` and `details.containers` (a count, no names). This also applies to an untag of one of several tags: the rule is deliberately simple and conservative. If a container starts using the image after that check, Docker refuses itself and the answer is the same `409` without `details.containers`.

Response `200`:

```json
{
  "untagged": ["app:v1"],
  "deleted": ["3f9a1c0b7d2e"],
  "removedCount": 2,
  "truncated": false,
  "resultComplete": true
}
```

- `untagged` lists the references Docker removed and `deleted` the images it deleted (12 character ids). Both are sorted, at most 1000 entries each, and contain only validated strings: anything else is never listed or echoed.
- `removedCount` is the number of entries Docker reported (untagged plus deleted). `truncated` is `true` when the lists hold fewer entries than `removedCount`.
- `resultComplete` is `false` when Docker answered `200` (it acted) but an answer could not be read in full (too large, not the expected JSON, or cut off by a dropped connection or the deadline). The route still answers `200`, writes a `success` row and reports `removedCount` as `null`; the lists may be short. A client must show this as "the removal ran, the details are unknown", never as a failure:

```json
{
  "untagged": [],
  "deleted": [],
  "removedCount": null,
  "truncated": false,
  "resultComplete": false
}
```

Errors: the shared ones of 1.3, plus `404 not_found` (`details.name`), `409 conflict` as above and `422 invalid_request` (`details.fields.image`). An image reference literally named `prune` is removed with this route like any other (the prune route is `POST`).

### 3.29 `POST /api/profiles/{name}/images/prune`

Token: yes. Removes unused images. **This cannot be undone.** The request must carry a fixed confirmation text. Action log row `docker.image.prune` with no detail. It has a 2 minute budget. An image counts as used when any container, in any state, was created from it (Docker's rule; the backend does not second-guess it).

Request:

```json
{
  "confirm": "delete-unused-images",
  "all": false
}
```

- `confirm` must be exactly `delete-unused-images`. An empty body, `{}`, a missing or `null` key and any other string (including the volume and network prune texts) answer `422 invalid_request` with `details.fields` holding `confirm`; Docker is not reached and no log row is written. Any other key (including a filter or `until`), a repeated key, a wrong type, trailing data and a non-object body are `400 bad_request`. The body is at most 1 KiB.
- `all` is optional (absent and `null` mean `false`). `false` removes **dangling** images only (untagged and unused). `true` removes **every** image that no container uses, **tagged images included**.
- The Docker request carries one query value, `filters`, built from fixed text: `{"dangling":["true"]}` for `all: false` and `{"dangling":["false"]}` for `all: true`. The filter is always sent explicitly, never left to Docker's default. No other filter exists.

How the filter was verified. The published Docker Engine API v1.41 description of `POST /images/prune` says for `dangling=<boolean>`: "When set to `true` (or `1`), prune only unused *and* untagged images. When set to `false` (or `0`), all unused images are pruned." The backend pins `/v1.41`. The check was made against the published description only (`https://docs.docker.com/reference/api/engine/version/v1.41.yaml`); nothing was pruned on any engine. A unit test checks the exact query of both modes.

Response `200`:

```json
{
  "untagged": ["app@sha256:9b2f5d1c0a7e4b3d8c6f2a1e0d9c8b7a6f5e4d3c2b1a0f9e8d7c6b5a4f3e2d1c"],
  "deleted": ["3f9a1c0b7d2e"],
  "removedCount": 2,
  "truncated": false,
  "reclaimedBytes": 104857600,
  "all": false,
  "resultComplete": true
}
```

- `untagged`, `deleted`, `removedCount` and `truncated` mean what they mean in 3.28 (sorted, at most 1000 validated entries each, nothing dropped without `truncated`).
- `reclaimedBytes` is the space Docker says it freed, at least `0`. `all` echoes the mode that ran.
- `resultComplete` is `false` when Docker ran the prune (it answered `200`) but its answer could not be read in full: the body was too large, not the expected JSON or cut off by a dropped connection or the deadline, or `SpaceReclaimed` does not fit a 64-bit integer. The images are already gone, so the route still answers `200` and writes a `success` row; what it does not know is `null` (`removedCount` and or `reclaimedBytes`) and the lists may be empty or short. A client must show this as "the prune ran, the figures are unknown":

```json
{
  "untagged": [],
  "deleted": [],
  "removedCount": null,
  "truncated": false,
  "reclaimedBytes": null,
  "all": true,
  "resultComplete": false
}
```

Errors: the shared ones of 1.3, plus the `422` and `400` above.

### 3.30 `POST /api/profiles/{name}/images/pull`

Token: yes. Pulls an image from a **public registry** as a job. A pull can take minutes and reports progress per layer, so the route answers `202` at once and the client follows the job like a start or stop (3.5, 3.6 and section 5).

Request:

```json
{
  "reference": "postgres:18-alpine"
}
```

- `reference` is required: an image reference (the grammar of 1.3, rule 4) that carries a **tag or a digest**, such as `postgres:18-alpine`, `ghcr.io/owner/app:1.2` or `postgres@sha256:...`. A reference with neither (`postgres`, `localhost:5000/app`) is `422 invalid_request` with `details.fields.reference`, so a pull never takes `latest` by accident. A repository named `sha256` or a 64 character hex string is refused too, because it would read like an image ID. A missing key, an empty body and `null` are `422` as well; Docker is not reached.
- Any other key (a platform, credentials, a registry, a filter), a repeated key, a wrong type, trailing data, a nested body and a non-object body are `400 bad_request`. The body is at most 1 KiB.
- Only the profile rules of 1.3 apply before the job starts (profile, running VM, busy check, strict body, validation). The busy check is advisory and the pull does **not** hold the profile's start, stop and restart slot.

Response `202`:

```json
{
  "jobId": "j_8f3a2c",
  "action": "image-pull",
  "profile": "default",
  "state": "running"
}
```

`jobId` is the same key start, stop and restart answer with; the other three fields let a client show the job without a first `GET`. `GET /api/jobs/{id}` (3.5) then returns the job, `POST /api/jobs/{id}/cancel` (3.6) cancels it, and `job.output` and `job.finished` (5.3) carry its output and its end, all with `action` `image-pull`.

The job:

- Output is a compact progress text, one line per layer state change, never Docker's raw stream: `Pulling postgres:18-alpine`, `Pulling from library/postgres`, then per layer (identified by its first 12 hex characters) `waiting`, `downloading (4.0 MB)`, `downloading 25%`, `downloading 50%`, `downloading 75%`, `download complete`, `extracting`, `pull complete` or `already exists`, then `Digest: sha256:...` and a final `Status: downloaded newer image` or `Status: image is up to date, nothing was downloaded`. Byte ticks are not lines. A pull of an image that is already up to date succeeds and says so. The output is bounded like any job output (3.5: `truncated`, `droppedLines`), and the server also keeps at most 256 layers and 3000 lines per pull.
- A failure ends the job `failed` with a last line `error: <message>`. For a registry or daemon error (not found, access denied, a network error) the message is the registry's own text, because it answers the user's own request. It is cleaned before it is shown: control characters, ANSI sequences and bidirectional or zero width characters are removed, whitespace is collapsed, absolute paths and socket addresses become `[path]`, text that looks like raw JSON is dropped, and it is cut to 300 characters. Where there is no usable text, a fixed message is shown (`The pull failed.`, `Docker is not reachable.`). A stream that ends without Docker's final status line is a failed pull.
- Cancelling closes the HTTP stream to Docker and the job ends `cancelled`. A pull that goes quiet for 2 minutes, or runs for 30 minutes, is stopped and fails.
- When the backend shuts down, running pulls are cancelled and awaited like other jobs.
- Action log row `docker.image.pull` with the validated reference as `detail` and the outcome `success`, `failed` or `cancelled`, written when the job ends (this is the one Docker write whose row is not written by the route itself).
- Limits per profile: at most 2 pulls at the same time, and one pull per identical reference. Both limits are released whatever way a pull ends, a moment after the job's final state is recorded, so a cancel followed by an immediate pull of the same reference can briefly answer `409 conflict`. "Identical" means the same spelling: `postgres:18` and `docker.io/library/postgres:18` are two pulls. Finished pulls stay readable in memory with the other finished jobs and share their retention of 50.
- The registry host in the reference is contacted by the VM's Docker daemon as given. Loopback, link-local and private hosts are not refused: the token already implies full Docker control, and local registries such as `localhost:5000` are legitimate. The cleaned registry error text in the job output can therefore tell the token holder whether a host is reachable from the VM.
- When a job is cancelled, its last output line is `Pull cancelled.`

How the Docker call was verified. The backend sends `POST /v1.41/images/create` with the query values `fromImage` and, for a tag reference, `tag`. The published Docker Engine API v1.41 description (`https://docs.docker.com/reference/api/engine/version/v1.41.yaml`, checked while writing this) says for `fromImage`: "Name of the image to pull. The name may include a tag or digest. [...] The pull is cancelled if the HTTP connection is closed." and for `tag`: "Tag or digest. If empty when pulling an image, this causes all tags for the given image to be pulled." So a tag reference is sent as `fromImage=<repository, with registry host and port>` plus `tag=<tag>` (never empty), and a digest reference is sent whole in `fromImage` (`name@sha256:...`) with no `tag`. No other query value is ever sent: not `fromSrc`, `repo`, `changes` or `message` (import), and not `platform`. The `X-Registry-Auth` header is never sent. The route was checked against the published description only; no test pulls a real image, every test uses a fake socket or a fake Docker client.

The stream is newline-delimited JSON objects (`status`, `id`, `progressDetail`, `error`, `errorDetail`). Docker reports a pull that failed after it started as an `error` object inside a `200` answer, and the backend turns that into a failed job. A line that is not the expected JSON, or is longer than 64 KiB, is skipped and never echoed.

Errors (before the job exists): the shared ones of 1.3, plus:

- `422` `invalid_request` with `details.fields.reference`: not a valid reference, or no tag or digest.
- `400` `bad_request`: the body rules above.
- `409` `conflict`: the profile already runs 2 pulls (`details.limit` is `2`), or the same reference is already being pulled on it (`details.name` is the reference).
- `503` `shutting_down`: the backend is stopping and accepts no new jobs.

### 3.31 `GET /api/profiles/{name}/ssh-config`

Token: yes. Request body: none. Shows the SSH settings `colima ssh-config -p <profile>` prints, for IDE remote access or `scp`. It is a read: no busy check, no action log row, and the UI fetches it once when its dialog opens and never polls.

Response `200`:

```json
{
  "raw": "Host colima-synthetic\n  HostName 127.0.0.1\n  Port 60022\n  User synthetic-user\n  IdentityFile \"/home/user/.colima/_lima/_config/user\"\n",
  "entries": [
    { "key": "Host", "value": "colima-synthetic" },
    { "key": "HostName", "value": "127.0.0.1" },
    { "key": "Port", "value": "60022" },
    { "key": "User", "value": "synthetic-user" },
    { "key": "IdentityFile", "value": "/home/user/.colima/_lima/_config/user" }
  ]
}
```

1. `raw` is Colima's text unchanged. It contains the path of the identity file, because showing it is the purpose of the route. It holds no key material, only the path.
2. `entries` lists every key and value line in the order Colima printed it, `Host` included. Comments and blank lines are skipped, `Key=value` and `Key value` forms are both read, and one pair of double quotes around a value is removed. A key may repeat (for example two `IdentityFile` lines). Clients must tolerate keys they do not know.
3. The profile name is checked first: an unknown or malformed name is `404` and never reaches a process.
4. A profile that is not running is not rejected up front. Colima answers whatever it answers; if it refuses, the route returns `409` `invalid_state` with `details.status`.

Errors:

1. `404` `profile_not_found`.
2. `409` `invalid_state`: Colima refused to print a config and the profile is not running (`details.status`).
3. `502` `colima_failed`: Colima could not be run, failed on a running profile, or printed text that is not an SSH config. The output is logged on the server only.

### 3.32 `POST /api/profiles/{name}/delete`

Token: yes. Deletes the profile's VM, only when it holds no Docker containers, images or volumes (see the errors below), with `colima delete -p <name> --force` as a job (action `delete`), plus `--data` when asked. `--force` is always passed so the process never waits on a prompt the UI cannot answer; the confirmation lives in this request instead. **This cannot be undone.** The call answers `202` once the job exists: unlike start and stop, it waits for the in-slot status read and Docker count described below (normally well under a second, at most 35 seconds) before the job is created. Follow the job like a start (3.4, 3.5, 3.6, section 5). The job holds the profile's slot, can be cancelled, writes an action log row (`delete`) and its output streams like a stop. When it succeeds the profile leaves the list and the sampler stops for it; its recorded history stays in the database.

Request body (at most 1 KiB, strict: exact keys, each at most once):

```json
{ "confirm": "dev", "deleteData": false }
```

1. `confirm` must equal the profile name exactly (case and spacing count). An empty body, `{}`, a missing or `null` key and any other string answer `422 confirmation_required`; no process starts.
2. `deleteData` is optional (default `false`). When `true` the container runtime data (the Docker or containerd disk) is deleted too (`--data`).
3. Any other key, a repeated key, a wrong type, trailing data and a non-object body are `400 bad_request`.

Response `202`:

```json
{ "jobId": "j_8f3a2c" }
```

Errors:

1. `404` `profile_not_found`: the name is malformed, or the profile is neither listed by Colima nor present in Colima's folder as a real directory (a file or a symlink with the name does not count; names compare ignoring letter case). Unlike the other routes, `default` gets no special case here: it can be deleted only when it exists.
2. `422` `confirmation_required`: `confirm` is missing or does not equal the name.
3. `409` `profile_busy`: another job runs on the profile (`details.jobId`).
4. `409` `invalid_state`: the state does not allow a delete. `details.status` is the current status (as in 3.4) and, except for a plain refusal, `details.reason` says why:
   1. `docker_not_empty`: the VM is `running` with the Docker runtime and holds at least one container (of any state), image or volume. `details` also carries `containers`, `images` and `volumes` (counts only, never names or ids). Remove the Docker objects first.
   2. `cannot_verify`: the VM is `stopped`. Its Docker engine cannot be read, so it cannot be shown empty. Start it, empty it, then delete it.
   3. `task_running`: a task job (an image pull) is running on the profile (`details.jobId`; `details.status` is `busy`). Wait for it or cancel it. The route checks it right after the busy check, before the slow reads, and the manager checks it again under the same lock that reserves the slot, so it cannot race the delete.
   4. No `reason`: any other status (`starting`, `stopping`, an unknown one) is refused.
   Only these are allowed: `running` with nothing in Docker, `running` on the containerd or incus runtime (there is no Docker engine to count), and `broken`.
   A `broken` profile is always deletable and its Docker contents are not read: Colima cannot be asked about a broken VM, so the contents cannot be checked. The typed-name confirmation is the guard there, and a UI should say that contents cannot be checked.
   The runtime is read from `colima list` and `colima status`, lowercased and trimmed, with a `+k3s` suffix dropped. Only `docker` counts as Docker and only `containerd` and `incus` count as not Docker. An empty or unknown runtime, or a list and a status that disagree, fail closed as `502 docker_unavailable`. If the status read says `running` but the VM is no longer found running when Docker is resolved (a stop in between, or a name that differs from the listed one in letter case), the answer is `502 docker_unavailable`, never `409` `stopped`.
5. `502` `docker_unavailable`: the profile is `running` but its Docker contents could not be read (missing socket, daemon error, timeout, an unrecognised runtime, or a failure to resolve the socket). The delete fails closed: nothing is deleted, and no daemon text or path is returned.
6. `400` `bad_request`, `502` `colima_failed`, `503` `shutting_down`, `500` `internal_error` as in 3.4.

Order of checks: body shape, busy, profile lookup, confirmation, state (and for a running profile the Docker count), then the job is submitted. The busy check runs before the slow reads (`colima list`, then three Docker list calls) so a job that began meanwhile is seen. The job re-reads the status inside the profile slot, right before running `colima delete`, and for a running profile counts the Docker objects again. If the state no longer allows the delete (for example the VM was started or stopped from a terminal in between), the count of a running VM is not zero, or it cannot be made (it fails closed, like the route; a VM that is no longer found running counts as unreadable), nothing is deleted and the job ends as `failed` with one closing line in its output. Its action log row names the reason, one of `not run: docker not empty`, `not run: could not check docker contents`, `not run: profile is stopped, docker contents cannot be checked` or `not run: profile state did not allow deleting`, never a Colima exit status. A task job that starts after the delete began is not checked again inside the slot (a pull on a VM being deleted fails by itself).

Residual race: the count and `colima delete` are not atomic. A container, image or volume created (for example from a terminal) after the in-slot count and before the VM is removed is deleted with the VM. Like the busy check in 1.3, the guard is best effort against anything outside this backend's own jobs; it cannot be closed by a one-shot check.

A running profile can now be deleted: `colima delete -p <name> --force` stops and removes the VM. The job output, the cancel behaviour and the action log row are the same as for any delete. The profile leaves the list when the job finishes (the sampler is told to refresh and drops it), and the event stream carries the usual `job.finished` event.

Things to know:

1. While the delete is waiting for that status read, `GET /api/profiles` and a `409 profile_busy` answer can already show the job id, but `GET /api/jobs/{id}` answers `404 job_not_found` for it until the job exists (up to 35 seconds). Clients should retry a `404` for an id they just received.
2. The action log row (`delete`, 3.11) carries `with runtime data` as its detail when `deleteData` was `true`. Once the profile is gone, `GET /api/profiles/{name}/actions` answers `404` for it, so the row cannot be read through the API any more. History is keyed by profile name only, so a profile created later with the same name shows the older rows too.
3. The UI asks `GET /api/profiles/{name}/contents` (3.37) when its delete dialog opens, to show what blocks a delete. That answer is advisory; this route decides.
4. A cancelled, interrupted (backend shutdown) or failed delete can leave a half-deleted profile that Colima lists as `broken`. Delete it again; that is why `broken` is allowed.


### 3.33 `GET /api/profiles/{name}/kubernetes`

Token: yes. Request body: none. Tells the UI whether to show the Kubernetes actions. The answer is the profile's configured `kubernetes.enabled`, read through the config service. It is not whether the cluster is running: `colima status` reports `kubernetes: false` for a stopped cluster, which would make Start unreachable, so the status output is never used for this. A profile without a configuration file or without the key is not enabled. Because the flag is the configured one, hand-editing the YAML while the VM runs can make it drift from the real cluster: `true` while the VM booted without Kubernetes means Start may run against a VM that has none, and `false` while a cluster is running means the UI cannot stop or delete that cluster. It is a read: no busy check, no action log row.

Response `200`:

```json
{ "enabled": true }
```

Errors:

1. `404` `profile_not_found`.
2. `409` `invalid_state`: the profile is not running (`details.status` is exactly what the profile list reports). The configuration is not read.
3. `500` `internal_error`: the configuration could not be read.
4. `502` `colima_failed`: Colima could not be queried for the profile's state.

### 3.34 `POST /api/profiles/{name}/kubernetes/{start|stop|reset|delete}`

Token: yes. Each route runs one fixed command, `colima kubernetes <verb> -p <profile>`, as a job with `action` `kubernetes-start`, `kubernetes-stop`, `kubernetes-reset` or `kubernetes-delete`. The job holds the profile slot, streams output, can be cancelled with `POST /api/jobs/{id}/cancel` and writes an action log row whose `detail` names the verb. The call answers `202` once the job exists: like a delete (3.32) it waits for the in-slot checks below.

Request body:

1. `start` and `stop`: none (an empty body or `{}`); anything else is `400`.
2. `reset` needs the flat body `{ "confirm": "reset-kubernetes" }` and `delete` needs `{ "confirm": "delete-kubernetes" }`. The key is exactly `confirm` (case-sensitive, at most once) and the text is compared exactly. The body is at most 1 KiB. An empty body, `{}`, a missing key, `{"confirm": null}` and a different text are `422 invalid_request` with `details.fields.confirm`. Any other key, a repeated key, a wrong type, trailing data and a non-object body (a bare `null` included) are `400 bad_request`. These checks run before anything else, so a refused body never starts a process.

```json
{ "confirm": "reset-kubernetes" }
```

Response `202`:

```json
{ "jobId": "j_8f3a2c" }
```

Rules, in the order they are checked:

1. The profile name is validated first; an unknown or malformed name is `404` and never reaches a process.
2. A job already running on the profile is `409 profile_busy` (`details.jobId`), checked before the state reads.
3. The profile must be exactly `running`, otherwise `409 invalid_state` with `details.status`. A stopped, broken or unknown profile is refused.
4. Kubernetes must be enabled in the profile's configuration (3.33), otherwise `409 invalid_state` with `details.reason` `kubernetes_not_enabled` and `details.status` `running`. The cluster itself may be stopped: Start exists for that case. These routes never enable Kubernetes.
5. The job repeats both checks once it holds the profile slot. If either now fails, colima is not run and the job ends as `failed` with one closing line; its action log row says `not run: ...`. The checks fail closed: a status or configuration read that fails, or a backend wired without them, means colima is not run.

Things to know:

1. While the in-slot checks run (at most 15 seconds), `GET /api/profiles` and a `409 profile_busy` answer can already show the job id, but `GET /api/jobs/{id}` answers `404 job_not_found` for it until the job exists. Clients should retry a `404` for an id they just received; the web app does.
2. `reset` and `delete` destroy the cluster's workloads and state. A reset or delete that is cancelled, interrupted by a backend shutdown or fails after colima started may leave the cluster half done; the action log row says so, and the way forward is to run the action again.
3. A configuration read that fails inside the slot surfaces as `502 colima_failed` with no job and no action log row (the same holds for a failed status read).

Errors:

1. `404` `profile_not_found`.
2. `400` `bad_request`: the body is not valid for the route.
3. `422` `invalid_request` with `details.fields.confirm`: the confirmation text is missing or wrong (`reset` and `delete`).
4. `409` `profile_busy`, or `409` `invalid_state` (`details.status`, plus `details.reason` `kubernetes_not_enabled` when the cause is Kubernetes being off).
5. `500` `internal_error`: the configuration could not be read.
6. `502` `colima_failed`: Colima could not be queried or launched.
7. `503` `shutting_down`: the backend is stopping and accepts no new jobs.

### 3.35 `POST /api/colima/cache/prune`

Token: yes. Deletes Colima's cached downloaded assets (VM images) with `colima prune --force` as a job (action `cache-prune`), plus `--all` when `includeLima` is true, which also deletes Lima's cached assets. The cache is shared by every profile, so the route has no profile in its path and the job's `profile` is the empty string. `--force` is always passed so the process never waits on a prompt the UI cannot answer; the confirmation lives in this request instead. The only effect is that the next create or start may download its assets again. The vector is fixed: no other argument or flag can be sent.

Request body (at most 1 KiB, strict: exact keys, each at most once, case sensitive):

```json
{ "confirm": "delete-cached-assets", "includeLima": false }
```

1. `confirm` must equal `delete-cached-assets` exactly (case and spacing count). An empty body, `{}`, a missing or `null` key, an empty string and any other string answer `422 confirmation_required`; no process starts.
2. `includeLima` is optional (default `false`; `null` counts as absent). `true` adds `--all`.
3. Any other key (including a key with different letter case), a repeated key, a wrong type, trailing data, a body over 1 KiB and a non-object body are `400 bad_request`.

Response `202`:

```json
{
  "jobId": "j_8f3a2c",
  "action": "cache-prune",
  "profile": "",
  "state": "running"
}
```

`GET /api/jobs/{id}` (3.5) then returns the job, `POST /api/jobs/{id}/cancel` (3.6) cancels it, and `job.output` and `job.finished` (5.3) carry its output and its end, all with `action` `cache-prune` and `profile` `""`. A client that filters the event stream by profile does not see these events; one without a filter does.

The job:

1. It is a task job like an image pull (3.30): it holds no profile slot, so it never blocks stop, delete or update and is not blocked by them, and it is allowed while profiles run (item 3 lists what it does refuse and what refuses it). Its output is Colima's own output, streamed as it comes, followed on failure or cancel by one fixed closing line of the backend's own.
2. At most one cache prune runs at a time across the whole backend. A second request answers `409 conflict` until the first has ended and its final state is recorded, a moment after it finishes.
3. It is refused while a **create, start, restart or kubernetes-start** job runs on any profile, because those download the very assets a prune removes (`update` refreshes the runtime inside the VM, not the host cache, so it is not refused). The other way round, a prune that runs refuses those four actions with `409 invalid_state` (`details.reason` `cache_prune_running`, `details.status` `busy`, `details.jobId` the prune job) from the routes that start them (3.4, 3.17, 3.34); stop, delete, update and the other Kubernetes verbs are allowed. Both checks run under the manager's own lock, in the same step that reserves the profile slot or the single prune place, so neither side can slip past the other. A start from a terminal is not seen. `details.jobId` of a refusal is read from the profile slot, which exists a moment before the job is readable, so `GET /api/jobs/{id}` can answer `404` for it briefly. Colima removes the cache folder regardless of what is using it, which is why the two sides refuse each other instead of relying on files being closed.
4. Cancelling kills the Colima process and the job ends `cancelled` once the process is gone. **A cancelled or interrupted prune can leave a partial cache**: some files may already be removed. That is harmless, the next create or start downloads what is missing, and the last output line says so (`Cache prune cancelled. Some cached files may already have been removed.`). When the backend shuts down a running prune is cancelled and awaited like other jobs.
5. Action log row `cache-prune` with the outcome `success`, `failed` or `cancelled`, written when the job ends. The detail is the vector that ran (`colima prune --force` or `colima prune --force --all`), so `--all` is always visible. When Colima could not be started the detail starts with `not run:` and never claims an exit status; a cancelled prune says `some cached files may already be removed`. The row belongs to no profile, so it is stored under the reserved key `_global` (a name no profile can have). No route reads it yet: `GET /api/profiles/{name}/actions` (3.11) only serves real profiles.
6. A failed job has the exit code `1`: the backend does not pass Colima's status through for tasks. Colima's output can contain absolute paths of the cache folder, like the output of every other job. They are the user's own paths, and the UI and API are loopback only and need the token.

Errors:

1. `422` `confirmation_required`: `confirm` is missing or not the exact text.
2. `400` `bad_request`: the body rules above.
3. `409` `invalid_state` with `details.reason` `assets_in_use`, `details.status` `starting` and `details.jobId`: a create, start, restart or kubernetes-start job is running on some profile. Nothing starts.
4. `409` `conflict`: a cache prune is already running (`details.jobId` is that job, so a client can follow it after a reload).
5. `503` `shutting_down`: the backend is stopping and accepts no new jobs.
6. `500` `internal_error`: unexpected failure.

Order of checks: body shape (400), confirmation (422), then the job is submitted and the create/start check and the single-prune check happen together (409). Colima is not run before every check has passed.

### 3.36 `POST /api/profiles/{name}/containers/{id}/{start|stop|restart|pause|unpause}`

Token: yes. Starts, stops, restarts, pauses or unpauses one container. It follows the Docker write rules in 1.3 (profile, busy check, body, validation, one fixed Docker call, action log row) with these specifics.

1. **No body.** The request carries no data. An empty body is the only accepted one: a body of any kind, `{}` included, is `400 bad_request`, and the retry is the same request.
2. **The id.** `{id}` is the full container id: exactly 64 lowercase hex characters, the `fullId` field of 3.10. Anything else is `422 invalid_request` with `details.fields.id` before Docker is contacted: a container name, a 12 character short id (the `id` field), any other prefix, uppercase, and any character that is not `0-9a-f`. The request text is never echoed. Only a full id is accepted because Docker resolves a full id first, so a container whose name looks like an id cannot take the place of another one, and no request can be ambiguous.
3. **The call.** `POST /containers/{id}/start`, `/stop`, `/restart`, `/pause` or `/unpause` on the pinned API v1.41, with no query: stop and restart send no `t` parameter, so Docker applies the container's own stop timeout, 10 seconds unless the container sets another. The route has a 60 second budget. The client cannot change the grace period.
4. **The answer.** Docker's `204` means it did the work and Docker's `304` means the container was already in that state (start on a running container, stop on a stopped one). Restart has no already-state, so a successful restart is always `changed: true`. Pause and unpause have none either: Docker answers `204`, or `409` when the container is already paused or not running (pause) or not paused (unpause), so a success is always `changed: true`.

Response `200`:

```json
{ "changed": true }
```

`changed` is `false` for the `304` case: the request succeeded and nothing changed.

Errors, on top of the shared ones of 1.3:

| Status | `code` | When |
| --- | --- | --- |
| `404` | `not_found` | Docker does not know the id (`details.name` is the validated id) |
| `409` | `conflict` | Docker refused to act on the container as it is: a paused container (start), one that is already paused or not running (pause), one that is not paused (unpause), one marked for removal, or a start whose resource limits no longer fit the host (Docker's `409` and `400`). The message is fixed text, `Docker refused to change this container in its current state.`; Docker's own text is dropped (`details.name` is the validated id) |
| `409` | `invalid_state` | The VM is not running (`details.status`), or the profile does not use Docker (`details.runtime`) |
| `409` | `profile_busy` | A start, stop or restart job is running on the profile (advisory, see 1.3) |
| `422` | `invalid_request` | The id is not a container id (`details.fields.id`) |
| `502` | `docker_unavailable` | The socket is missing or not answering, Docker answered with an error, or it did not answer in time |

Docker's error text is never returned. One action log row is written per request that reaches Docker, with the action `docker.container.start`, `.stop`, `.restart`, `.pause` or `.unpause`, and as `detail` the first 12 characters of the id followed by `changed=true`, `changed=false` or `changed=unknown`. The `304` case is a `success` row with `changed=false`. A `failed` row says `changed=false` when Docker refused (`404`, `409`, or the VM not running) and `changed=unknown` when the outcome is not known (the socket failed, Docker answered `5xx` or any other unexpected status such as a `304` on restart, pause or unpause, which is a `502`, or the call timed out), because the container may have changed. A refused request (steps 1 to 4 of 1.3, a body, an invalid id) writes no row.

### 3.37 `GET /api/profiles/{name}/contents`

Token: yes. Request body: none. Counts the Docker objects inside a running profile, so the delete dialog (3.32) can say what blocks a delete. It counts containers of every state (stopped ones count), images (the list behind 3.12, without intermediate layers) and volumes. It is a read: no busy check and no action log row. It makes three Docker calls (`GET /containers/json?all=1`, `GET /images/json` and `GET /volumes`), so clients must ask once when the dialog opens and must not poll it. Intermediate image layers and build cache are not counted: `colima delete` destroys them too, so they never block a delete. It returns counts only, never a name or an id.

Response `200`, a running profile with the Docker runtime:

```json
{ "applicable": true, "containers": 3, "images": 5, "volumes": 1 }
```

Response `200`, a running profile whose runtime is containerd or incus (there is no engine to count; a delete is allowed):

```json
{ "applicable": false }
```

Errors:

1. `404` `profile_not_found`: the name is unknown or malformed (it never reaches a process or Docker).
2. `409` `invalid_state`: the profile is not `running` (`details.status`, as in 3.10; a listed profile whose name differs from the request only in letter case reports its own status).
3. `502` `docker_unavailable`: the Docker socket is missing or not answering, any of the three reads failed or answered in an unexpected shape (a volumes answer without a `Volumes` key is never counted as zero), the runtime is empty, unknown or reported differently by `colima list` and `colima status` (only `docker`, `containerd` and `incus`, each optionally with `+k3s`, are recognised), or the VM is no longer found running when Docker is resolved. Nothing partial is returned.
4. `502` `colima_failed` and `500` `internal_error` as in 3.4.

The numbers are a snapshot: the three reads are separate calls, and a delete (3.32) counts again on its own, so this answer never authorizes a delete.

### 3.38 `GET /api/profiles/{name}/containers/{id}`

Token: yes. Request body: none (empty or `{}`; anything else is `400 bad_request`, as in 1.3). Details of one container, for an inspect dialog. It is a read: no busy check and no action log row, so clients must fetch it once when the dialog opens and must not poll it. `{id}` follows the rule of 3.36: the full 64 lowercase hex characters, else `422 invalid_request` with `details.fields.id` before Docker is contacted. It makes one Docker call, `GET /containers/{id}/json`, with the 5 second read budget and an 8 MiB cap on Docker's answer.

The answer is an allowlist. Only the fields below are decoded from Docker's reply. The environment (`Config.Env`), the command and entrypoint (`Config.Cmd`, `Config.Entrypoint`, `Path`, `Args`), the labels, the state error text, health check output, log and hosts file paths and Docker's raw JSON are never read or returned, because they often hold secrets or host paths. Free text that is returned (image reference, mount paths, names) is dropped when it is not plain: control and format characters, invalid UTF-8 or an over-long value.

Response `200`:

```json
{
  "id": "0123456789ab",
  "fullId": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
  "name": "web",
  "image": "nginx:1.27",
  "createdAt": "2026-01-02T03:04:05Z",
  "platform": "linux",
  "state": { "status": "running", "exitCode": 0, "restartCount": 0, "oomKilled": false, "startedAt": "2026-01-02T03:04:06Z", "finishedAt": null, "health": "healthy" },
  "restartPolicy": { "name": "on-failure", "maxRetries": 3 },
  "ports": [
    { "containerPort": 80, "protocol": "tcp", "hostIp": null, "hostPort": null },
    { "containerPort": 443, "protocol": "tcp", "hostIp": "0.0.0.0", "hostPort": 8443 }
  ],
  "mounts": [
    { "type": "volume", "source": "data", "destination": "/var/lib/data", "readWrite": true },
    { "type": "bind", "source": "/srv/site", "destination": "/usr/share/nginx/html", "readWrite": false }
  ],
  "networks": [ { "name": "bridge", "ipAddress": "172.17.0.2" } ],
  "memoryLimitBytes": 268435456,
  "cpuLimit": 1.5
}
```

1. `name` is the container name without the leading slash, or the 12 character id when Docker's name is not a plain name. `image` is the reference the container was created from, `""` when it is not a valid reference.
2. `state.restartCount` is Docker's restart count (never negative; an absent or negative value is `0`) and `state.oomKilled` is true when the last run was killed for running out of memory. `state.status` is Docker's state word (`running`, `paused`, `exited`, ...); `startedAt` and `finishedAt` are `null` when Docker has no time (never started, still running). `health` is `null` when the container has no health check.
3. `ports` has the shape and order of 3.10. `ports` are capped at 200. `mounts` are sorted by destination and capped at 100; `source` is the host path of a bind mount, the volume name of a volume mount (never the engine's own path) and `""` otherwise. `networks` are sorted by name and capped at 50; `ipAddress` is `null` when there is none.
4. `memoryLimitBytes` and `cpuLimit` (CPUs, from Docker's `NanoCpus`, else `CpuQuota` divided by `CpuPeriod` when both are positive) are `null` when no limit is set. Other CPU limits (shares, cpuset) are not shown. `platform` is `""` when unknown.

Errors, on top of the shared ones of 1.3: `404` `not_found` (Docker does not know the id; `details.name` is the validated id), `409` `invalid_state` (the VM is not running, or the profile does not use Docker), `422` `invalid_request` (the id is not a container id), `502` `docker_unavailable` (the socket is missing or not answering, Docker answered with an error or an unreadable or oversized body, or it answered for another id). Docker's error text is never returned.

### 3.39 `POST /api/profiles/{name}/containers/{id}/remove`

Token: yes. Removes one stopped container. **This deletes the container and cannot be undone.** It follows the Docker write rules in 1.3 and the id and body rules of 3.36: no body (an empty body is the only accepted one, `{}` is `400 bad_request`), `{id}` is the full 64 lowercase hex id (else `422 invalid_request` with `details.fields.id` before Docker is contacted). The route has a 60 second budget.

1. **Never forced, volumes kept.** The backend sends `DELETE /containers/{id}` on the pinned API v1.41 with the query `force=0&v=0&link=0` written out explicitly: the container is never killed or removed while running, its anonymous volumes are not removed, and no link is removed. The request has no way to change that: it carries no body and its query string is ignored.
2. **State check first.** Before the `DELETE` the backend reads the container's state (the inspect read of 3.38). Only `created`, `exited` and `dead` pass. A `running`, `paused`, `restarting` or `removing` container, and any state the backend cannot read, is `409 conflict` and no `DELETE` is sent. The container can still change between that read and the `DELETE`, so Docker's own `409` (and `403`) is also `409 conflict`. A container that vanished in between is `404`.

Response `200`:

```json
{ "removed": true }
```

Errors, on top of the shared ones of 1.3:

| Status | `code` | When |
| --- | --- | --- |
| `404` | `not_found` | Docker does not know the id (`details.name` is the validated id) |
| `409` | `conflict` | The container is not stopped (running, paused, restarting, removing), or Docker refused the removal. The message is fixed text, `Docker refused to change this container in its current state.`; Docker's own text is dropped |
| `409` | `invalid_state` | The VM is not running (`details.status`), or the profile does not use Docker (`details.runtime`) |
| `409` | `profile_busy` | A start, stop or restart job is running on the profile (advisory, see 1.3) |
| `422` | `invalid_request` | The id is not a container id (`details.fields.id`) |
| `502` | `docker_unavailable` | The socket is missing or not answering, Docker answered with an error, or it did not answer in time |

Docker's error text is never returned. One action log row `docker.container.remove` is written per request that reaches Docker, with as `detail` the first 12 characters of the id followed by `removed=true`, `removed=false` or `removed=unknown`. A `failed` row says `removed=false` when the container was refused or not there (`404`, `409`, or the VM not running) or when its state could not be read (the socket failed or timed out on that read: no `DELETE` was sent), and `removed=unknown` when the outcome is not known (the socket failed, Docker answered `5xx`, or the call timed out during the `DELETE` itself), because the container may be gone. A refused request (steps 1 to 4 of 1.3, a body, an invalid id) writes no row.

### 3.40 `POST /api/profiles/{name}/containers/prune`

Token: yes. Removes every stopped container. **This deletes containers and cannot be undone, and it removes every stopped container at the moment it runs**, not only the ones the client last listed: a container that stopped after the list was loaded is removed too. Because of that the request must carry a fixed confirmation text. It runs Docker's container prune (`POST /containers/prune`) with no filters; Docker's prune never removes volumes. It has a 2 minute budget and follows the Docker write rules in 1.3.

Request:

```json
{
  "confirm": "delete-stopped-containers"
}
```

- `confirm` must be exactly `delete-stopped-containers` (case-sensitive, no surrounding space). An empty body, `{}`, a missing or `null` key and any other string answer `422 invalid_request` with `details.fields` holding `confirm`; Docker is not reached and no log row is written. Any other key (including a filter), a repeated key (also when written with escapes), a value of another type, trailing data and a non-object body are `400 bad_request`. The body is at most 1 KiB. Query parameters are ignored.

Response `200`:

```json
{
  "removed": ["0123456789ab", "ba9876543210"],
  "removedCount": 2,
  "truncated": false,
  "reclaimedBytes": 4096,
  "resultComplete": true
}
```

- `removed` lists the containers Docker deleted as 12 character short ids (Docker reports ids, not names; sorted, `[]` when there was nothing to remove), at most 1000. Entries that are not full container ids are never listed or echoed.
- `removedCount` is the number of containers Docker says it deleted. `truncated` is `true` when `removed` lists fewer ids than `removedCount` (more than 1000 containers, or entries that were left out).
- `reclaimedBytes` is the space Docker says it freed, at least `0`.
- `resultComplete` is `false` when Docker ran the prune (it answered `200`) but its answer could not be read in full: the body was too large, not the expected JSON or cut off by a dropped connection or the deadline, or `SpaceReclaimed` does not fit a 64-bit integer. The containers are already gone, so the route still answers `200` and writes a `success` row; it reports what it does not know as `null` (`removedCount`, `reclaimedBytes`) and `removed` may be empty or short. A client must show this as "the prune ran, the figures are unknown", never as a failure.

Errors: the shared ones of 1.3, plus the `422` and `400` above. One action log row `docker.container.prune` is written per request that reaches Docker, with the detail `removed=N` (Docker's count), `removed=unknown` when the count is unknown (also after a failure that may have happened, such as a timeout), and `removed=0` when Docker refused. Docker's error text is never returned.

### 3.41 `GET /api/profiles/{name}/docker/usage`

Token: yes. Request body: none. Disk usage of the profile's Docker engine per category, with how much of it a clean-up could free. It makes one `GET /system/df` call, which can be slow on a large engine (15 second budget; a failure is an error, never a partial answer). It only reads: no busy check (it works while a start or stop job runs), no action log row, and the browser is meant to fetch it when a screen opens, not on a timer. It follows the profile, Docker client and error rules of 1.3 without the busy check and the log row.

Response `200`:

```json
{
  "images": { "totalBytes": 1073741824, "reclaimableBytes": 402653184, "count": 12 },
  "containers": { "totalBytes": 52428800, "reclaimableBytes": 1048576, "count": 5 },
  "volumes": { "totalBytes": 2147483648, "reclaimableBytes": 0, "count": 3 },
  "buildCache": { "totalBytes": 268435456, "reclaimableBytes": 134217728, "count": 40 }
}
```

1. `totalBytes` is the disk the category uses, `reclaimableBytes` the part a prune of that category would remove, `count` the number of objects (always a number, also when a figure is `null`).
2. **Images.** `totalBytes` is Docker's `LayersSize`, which counts layers shared between images once. `reclaimableBytes` is `totalBytes` minus the unique size (`Size` minus `SharedSize`) of every image some container, in any state, uses: the formula of `docker system df`. Layers shared only between images that no container uses are counted as reclaimable, but removing one such image does not free them while another still needs them, so treat the figure as an upper bound.
3. **Containers.** `totalBytes` is the sum of the writable layers (`SizeRw`), `reclaimableBytes` the part held by stopped containers (`created`, `exited`, `dead`), which is what the container prune (3.40) removes. A running, paused, restarting or unknown state counts as in use.
4. **Volumes.** `totalBytes` is the sum of the volume sizes, `reclaimableBytes` the part of volumes that no container references (reference count 0), which is what the volume prune (3.21) removes, named volumes included. Volumes are counted the way Docker counts them: a volume that only a stopped container mounts is in use.
5. **Build cache.** `totalBytes` is the sum of the sizes of cache records that are not shared with image layers, `reclaimableBytes` the part of those not in use by a build, as `docker system df` counts them. Records Docker marks `Shared` are left out of both figures (pruning them frees nothing while the images they share data with remain); `count` still counts every record. A record with no `Shared` or `InUse` flag makes the figures that need it `null`. The build cache prune (3.42) removes the unused records.
6. A figure is `null` when it cannot be stated: Docker reports a size or reference count it needs as unknown (`-1`) or negative, leaves out the usage data of a volume, sends a value that is not a 64-bit integer, the sum would overflow a 64-bit integer, or the figures contradict each other (more image data in use than exists). Values are never clamped or guessed, and one unknown entry makes the figures that need it `null` (an unknown size on a running container leaves `reclaimableBytes` of containers known, because only stopped containers count there). Very large values (up to 2^63-1) are returned as they are, so a client that reads numbers as 64-bit floats loses precision above 2^53.

Errors: `404 profile_not_found`, `409 invalid_state` (the VM is not running, or the profile does not use the Docker runtime: there is no usage to show), `502 docker_unavailable` (socket missing or not answering, Docker error, no answer in time, or an unreadable or oversize answer). Docker's error text is never returned.

### 3.42 `POST /api/profiles/{name}/docker/build-cache/prune`

Token: yes. Deletes the whole Docker build cache. **This cannot be undone**, though the cache only holds data a build can produce again (slower). The request must carry a fixed confirmation text. It runs Docker's build prune (`POST /build/prune?all=1`) and follows the Docker write rules in 1.3 with a 2 minute budget. Action log row `docker.buildcache.prune` with the detail `removed=N` (Docker's count), `removed=unknown` when the count is unknown (also after a failure that may have happened, such as a timeout), and `removed=0` when Docker refused.

Request:

```json
{
  "confirm": "delete-build-cache"
}
```

- `confirm` must be exactly `delete-build-cache` (case-sensitive, no surrounding space). An empty body, `{}`, a missing or `null` key and any other string (including the other prune texts) answer `422 invalid_request` with `details.fields` holding `confirm`; Docker is not reached and no log row is written. Any other key (including `all`, `filters` or `keep-storage`), a repeated key (also when written with escapes), a value of another type, trailing data and a non-object body are `400 bad_request`. The body is at most 1 KiB. Query parameters are ignored.
- The Docker request carries exactly one query value, `all=1`, and no body and no filters: no age limit, no kept storage, no record selection.

How the query was verified. The published Docker Engine API v1.41 description of `POST /build/prune` lists the query values `keep-storage`, `all` ("Remove all types of build cache") and `filters`, and answers `{"CachesDeleted": [...], "SpaceReclaimed": <int64>}`. The backend pins `/v1.41`. The check was made against the published description only (`https://docs.docker.com/reference/api/engine/version/v1.41.yaml`); nothing was pruned on any engine. A unit test checks that the exact request is `POST /v1.41/build/prune?all=1` with an empty body. Without `all=1` Docker keeps the records it may reuse, so the route would not do what its confirmation text says. Records a running build uses are left in place by Docker. `removedCount` and `reclaimedBytes` are Docker's own figures; records shared with image layers free nothing while those images remain, which is why 3.41 does not count them.

Response `200`:

```json
{
  "removedCount": 40,
  "reclaimedBytes": 134217728,
  "resultComplete": true
}
```

- `removedCount` is the number of cache records Docker says it deleted (their ids are not returned). `reclaimedBytes` is the space Docker says it freed, at least `0`.
- `resultComplete` is `false` when Docker ran the prune (it answered `200`) but its answer could not be read in full: the body was too large, not the expected JSON or cut off by a dropped connection or the deadline, or `SpaceReclaimed` does not fit a 64-bit integer. The cache is already gone, so the route still answers `200` and writes a `success` row; what it does not know is `null` (`removedCount`, `reclaimedBytes`). A client must show this as "the prune ran, the figures are unknown", never as a failure:

```json
{
  "removedCount": null,
  "reclaimedBytes": null,
  "resultComplete": false
}
```

Errors: the shared ones of 1.3, plus the `422` and `400` above. Docker's error text is never returned.

### 3.43 `POST /api/profiles/{name}/compose/{project}/{start|stop|restart|remove}`

Token: yes. Acts on every container of one Compose project as a job. A project action can take minutes (a stop waits out each container's grace period), so the route answers `202` at once and the client follows the job like an image pull (3.30, 3.5, 3.6 and section 5). The project is named in the path; the client never names a container. The backend finds the containers itself with Docker's own list filter on the label `com.docker.compose.project=<project>` (the filter is built as JSON from the validated name, never from joined text) and acts on exactly those. Containers of other projects, and containers without the label, are never touched. One-off containers (label `com.docker.compose.oneoff=True`, made by `compose run`) are not members: the filter also asks for `com.docker.compose.oneoff=False` and every returned container is checked again, so a container without the oneoff label is not a member either. A project of more than 200 containers is refused (`409 invalid_state`, `details.reason` `project_too_large`, `details.limit` `200`) instead of acting on part of it. The `docker compose` command is never run.

1. **The project name.** `{project}` must match `^[a-z0-9][a-z0-9_-]*$` and be at most 64 characters. Anything else is `404 not_found` before the profile is read and before any Docker call, and the text is never echoed. A valid name with no containers is `404 not_found` as well.
2. **Body.** `start`, `stop` and `restart` take no body (an empty body only; anything else, `{}` included, is `400 bad_request`). `remove` deletes containers, so it needs `{"confirm": "remove-project"}`: the key is exactly `confirm` (case-sensitive, no duplicates), the value exactly `remove-project`. A missing body, a missing or `null` key and any other string are `422 invalid_request` with `details.fields.confirm`; another key, a repeated key, a wrong type, trailing data, a non-object body and a body over 1 KiB are `400 bad_request`. Docker is not reached in any of these cases.
3. **Rules of 1.3 first.** The profile must exist and run the Docker runtime (`409 invalid_state`), and any job holding the profile's slot (start, stop, restart, create, update, delete or a Kubernetes job) is `409 profile_busy` (the manager repeats the check under its own lock when it creates the job). The job holds no profile slot, like an image pull. The check happens only when the job is created: a profile stop or restart sent while a project job runs is not refused, and the project job then fails on its own when Docker stops answering (a failed job whose closing line says so, with the earlier containers left as they are).
4. **Limits.** One project job at a time per profile and project, whatever the verb: a second is `409 conflict` with `details.jobId` (the running job) and `details.name` (the project). This and the limit below are looked up before Docker is read, so a remove sent while a stop job runs answers `conflict` with that job, not `project_running`, and does so even when Docker cannot be reached. At most 2 project jobs per profile: a third is `409 conflict` with `details.limit` `2`. Both limits are released when the job's final state is recorded. A delete of the profile is refused while a project job runs on it (`task_running`, 3.32).
5. **Remove only a stopped project.** The route answers `409 invalid_state` with `details.reason` `project_running` (and `details.status` `running`) when any container of the project is not `created`, `exited` or `dead` (a state that cannot be read counts as not stopped). The job checks this again when it runs and fails without removing anything if a container has started meanwhile. Containers are removed one by one with the same call as 3.39: never forced, never with their volumes or links.

Response `202`:

```json
{
  "jobId": "j_8f3a2c",
  "action": "compose-start",
  "profile": "default",
  "state": "running"
}
```

`action` is `compose-start`, `compose-stop`, `compose-restart` or `compose-remove`; `profile` is the real profile. `GET /api/jobs/{id}` (3.5), `POST /api/jobs/{id}/cancel` (3.6) and the `job.output` and `job.finished` events (5.3) work as for any job.

The job:

1. **Order.** Each container's `com.docker.compose.depends_on` label (`service:condition:required,...`) says which services it needs. The label is read tolerantly: entries with an invalid service name, a label over 4096 bytes, more than 64 entries and repeated services are ignored, an unknown or missing condition counts as `service_started`, and a dependency on a service that has no container in the project is ignored. Compose writes the label as `service:condition:restart` entries (checked against the Compose source, `pkg/compose/depends_on_label.go`): the third field is the restart flag, not `required`, and the required flag is not stored in the label at all. The backend ignores the third field and treats every dependency as required, as Compose does when it reads the label back. Start runs dependencies first. Stop and remove run in the reverse order. Restart stops everything in reverse order, then starts everything in start order, including members that were stopped before (like `docker compose restart`). Ties are broken by service, name and id, and a dependency cycle is broken at the first remaining container in that order, so the order is always the same for the same project and a cycle never hangs.
2. **One call per container.** The job calls the same validated operations as 3.36 and 3.39 with the full id, one container at a time, and writes one progress line each: `Starting api (2 of 5)`, `Stopping api (1 of 5)`, `Removing api (3 of 5)`. A container already in the target state is skipped with a line (`Skipping db, already running (1 of 5)`); a start also skips a paused container (`Skipping db, paused (unpause it first) (1 of 5)`) and one that is restarting, and never fails the job for them; a container that was removed since the list is counted as gone. Lines name a container by its service, else its name, else its short id, never anything else from a label.
3. **Waiting.** Before a container starts, the job waits for each dependency whose condition is `service_healthy` (the dependency's health must be `healthy`) or `service_completed_successfully` (it must have exited with code 0), for up to 60 seconds per dependency, looking once a second and stopping at once on cancel. It fails at once, without waiting longer, when the dependency reports `unhealthy`, has no health check (Docker reports none, or the status `none`), has exited before becoming healthy, or exited with another code. Otherwise a timeout fails the job. The closing line names the dependency service, for example `error: db did not become healthy in time. api was not started.`
4. **Failure.** The first failure ends the job `failed` (`exitCode` `1`). The dependants of the failed container are not touched, nothing after it runs, and the containers already done stay as they are (no rollback). The closing line names the container or service. The text is fixed (`Docker refused to start api in its current state.`, `Docker is not reachable.`, `Docker did not answer in time.`); Docker's own text is never shown.
5. **Closing line.** Every end writes one: `Project web started: 3 started, 1 already running.`, `Project web stopped: ...`, `Project web restarted: 3 stopped, 3 started.`, `Project web removed: 3 containers removed, 0 already gone. Volumes were kept.`, an `error: ...` line for a failure, or `Project web start cancelled after 2 of 5 containers.` after a cancel.
6. **Cancel and shutdown.** A cancel is checked between containers and inside every call (including a wait); a container call that was in flight is cut. The backend's shutdown cancels running project jobs and waits for them.
7. **Not run.** A job that never changed anything (the project could not be read or is over the size limit, it had no containers by the time the job ran, a remove found a running container, a cancel before the first call, or every call was a no-op or was refused before Docker did anything) is reported as not run in its log row, and the output says why.

Errors (before the job exists): the shared ones of 1.3, plus:

| Status | `code` | When |
| --- | --- | --- |
| `404` | `not_found` | The project name is not valid, or the project has no containers |
| `409` | `invalid_state` | `remove` while a container of the project is not stopped (`details.reason` `project_running`), the project has more than 200 containers (`details.reason` `project_too_large`), the VM is not running, or the profile does not use Docker |
| `409` | `conflict` | A job already runs on this project (`details.jobId`, `details.name`), or the profile already runs 2 project jobs (`details.limit`) |
| `409` | `profile_busy` | A job holds the profile's slot (`details.jobId`) |
| `422` | `invalid_request` | `remove` without the exact confirmation text (`details.fields.confirm`) |
| `400` | `bad_request` | The body rules of point 2 |
| `502` | `docker_unavailable` | The project's containers could not be listed |
| `503` | `shutting_down` | The backend is stopping and accepts no new jobs |

Audit. The per-container rows of 3.36 and 3.39 (`docker.container.start`, `.stop`, `.remove`, with the short id and `changed=` or `removed=`) are written for every call the job makes, so the log reads the same whether a container was acted on alone or through its project. In addition one row `docker.compose.<verb>` (`start`, `stop`, `restart` or `remove`) is written when the job ends, with the outcome `success`, `failed` or `cancelled` and a detail of the project name and counts, such as `project=web started=3 skipped=1 failed=0 of 4`, or `project=web not run`. No label value other than the project name is ever logged: service names, dependency lists and Docker text stay out of the log.

### 3.44 `GET /api/profiles/{name}/docker/cleanup`

Token: yes. Request body: none. Previews what the Docker clean-up (3.45) would remove if it started right now. It only reads: no busy check (it works while a start or stop job runs), no action log row, and the browser is meant to fetch it when a screen opens, not on a timer. It makes four reads one after the other (the container list, the network list, the image list and the usage read of 3.41) and follows the profile, Docker client and error rules of 1.3 without the busy check and the log row. A failing read fails the whole answer, because a partial preview would understate the clean-up.

Response `200`:

```json
{
  "containers": { "count": 3, "bytes": 1048576 },
  "networks": { "count": 2 },
  "images": { "count": 4, "bytes": 402653184 },
  "buildCache": { "bytes": 134217728 }
}
```

Counts only, never names. Each figure follows what the matching prune selects:

1. `containers.count` is the number of containers in the state `created`, `exited` or `dead`, which is what the container prune (3.40) removes; a running, paused or restarting container is not counted. `containers.bytes` is the writable-layer size of stopped containers (the `reclaimableBytes` of `containers` in 3.41).
2. `networks.count` is the number of networks that no running, paused or restarting container is attached to, leaving out the predefined `bridge`, `host` and `none` and the `ingress` network (any letter case), which the network prune (3.25) never removes. The clean-up prunes containers first, so a network that only stopped containers (or containers in a state the container prune removes) are attached to is counted: it is removable once step 1 has run. A container in a state the server does not recognise counts as in use. Networks have no size.
3. `images.count` is the number of images with no tag that no container uses, which is what the image prune with the filter `dangling=true` selects (3.29). `images.bytes` adds their listed sizes. The list counts shared layers in every image, so the figure is an upper bound. An image that only a stopped container uses becomes removable once step 1 of the clean-up has run, but it is not counted here, so the preview can understate. Tagged images are never counted.
4. `buildCache.bytes` is the `reclaimableBytes` of the build cache in 3.41.

A byte figure is `null` when it cannot be stated (the usage read has no value for it, an image size is negative or the sum would overflow a 64-bit integer). Volumes are not part of the preview and are never touched by the clean-up. The preview is a snapshot: the clean-up removes what exists when each step runs.

Errors: `404 profile_not_found`, `409 invalid_state` (the VM is not running, or the profile does not use the Docker runtime), `502 docker_unavailable` (socket missing or not answering, Docker error, no answer in time, or an unreadable or oversize answer). The shared Docker error mapping also applies to a read: `409 conflict` and `422 invalid_request` are possible in principle if Docker answers a list with a refusal, though these lists do not normally do so. Docker's error text is never returned.

### 3.45 `POST /api/profiles/{name}/docker/cleanup`

Token: yes. Removes everything unused in one action: stopped containers, unused networks, dangling images and the build cache. **This deletes objects and cannot be undone**, so the request must carry a fixed confirmation text. The clean-up can take minutes, so it is a task job like an image pull (3.30): the route answers `202` at once and the client follows the job (3.5, 3.6 and section 5). The job holds no profile start, stop and restart slot.

Request:

```json
{
  "confirm": "clean-up-docker"
}
```

- `confirm` must be exactly `clean-up-docker` (case-sensitive, no surrounding space, no other text such as the confirmation of another prune). An empty body, `{}`, a missing or `null` key and any other string answer `422 invalid_request` with `details.fields` holding `confirm`; Docker is not reached, no job exists and no log row is written. Any other key (`all`, `volumes`, `filters`, `force` and so on), a repeated key (also when written with escapes), a key in another letter case, a value of another type, trailing data and a non-object body are `400 bad_request`. The body is at most 1 KiB. Query parameters are ignored.
- The profile rules of 1.3 apply before the job starts: `404`, `409 invalid_state` (VM not running, or not the Docker runtime) and the busy check.

Response `202`:

```json
{
  "jobId": "j_8f3a2c",
  "action": "docker-cleanup",
  "profile": "default",
  "state": "running"
}
```

The job runs these four steps in this order, and nothing else:

1. The container prune (`POST /containers/prune`, 3.40): every stopped container.
2. The network prune (`POST /networks/prune`, 3.25): every unused network; Docker keeps the predefined ones.
3. The image prune with the filter `dangling=true` (3.29): untagged images that no container uses. Tagged images are never removed, and the call that would remove them is never made.
4. The build cache prune (`POST /build/prune?all=1`, 3.42).

Volumes are never touched: no volume call is made. Nothing is forced, and no step takes a filter or an option from the request.

Output, in the job's `output` (compact text, never Docker's raw answer): per step a progress line (`Removing stopped containers...`, `Removing unused networks...`, `Removing dangling images...`, `Clearing the build cache...`) and then a result line, for example `Stopped containers: removed 2 containers, reclaimed 4096 bytes.`, `Unused networks: removed 1 networks.`, `Dangling images: removed 3 image entries, reclaimed 8192 bytes.` or `Build cache: removed 4 records, reclaimed 1024 bytes.`. When Docker ran a step but its answer could not be read, the line says `Stopped containers: unknown result.` (or names the unknown figure); it never claims zero. A failing step prints `<Step>: failed.` and a fixed reason (`Docker is not reachable.`, `Docker did not answer in time.`, `Docker refused the request.`, `Docker answered with an error.` or `The step failed.`), never Docker's own text, and the later steps still run.

How it ends:

1. All steps ran without a failure: `succeeded`, `exitCode` `0`, last line `Clean-up finished.`
2. At least one step failed: `failed`, `exitCode` `1`, last line `Clean-up finished with errors. Failed: networks, images.` naming the steps (`containers`, `networks`, `images`, `buildcache`).
3. The job was cancelled (3.6): `cancelled`, `exitCode` `null`, last line `Clean-up cancelled. Steps already finished stay done, and the step that was running may have removed some objects.` Cancel is checked between steps, and it also cancels the Docker call in flight. A cancel that arrives after the last step has finished and no step failed changes nothing: the job is `succeeded`. A backend shutdown cancels and awaits a running clean-up like any job. The same holds when a step had already failed and the cancel arrives after the last step: the job is `cancelled`, the closing line is the cancelled one and the row is `cancelled`, with the failed step still shown as `failed` in its detail. A step that panics after a cancel ends the same way.

Limits and refusals:

1. One clean-up at a time per profile: a second request answers `409 conflict` with `details.jobId` of the running one. Another profile has its own.
2. While a start, stop, restart, create, update, delete or Kubernetes job runs on the profile the request answers `409 profile_busy` (with `details.jobId`). The route checks it first and the manager checks it again under its own lock when it reserves the job, so a start that begins in between is refused too.
3. A profile delete (3.32) is refused with `task_running` while a clean-up runs on that profile. A start, stop or restart is not refused: a clean-up that loses its VM reports the steps that could not reach Docker as failed.
4. `503 shutting_down` when the backend is stopping.

Audit: exactly one action log row `docker.cleanup` per job, written by the job when it ends (the log recorder skips this action, and the route writes none, so there is no duplicate). The outcome is `success`, `failed` or `cancelled`. The detail holds the step counts as fixed words and numbers: `containers=2 networks=1 images=3 buildcache=4`, where each value is the count Docker reported, `unknown` (the step ran or was in flight when the job ended, so its result is not known), `failed` or `skipped` (the step never started). The existing per-prune rows (`docker.container.prune`, `docker.buildcache.prune` and the others) are not written by this job. A job whose task panicked ends `failed` and its row says so.

### 3.46 `POST /api/profiles/{name}/images/{image}/run`

Token: yes. Creates a container from a local image and starts it. It follows the Docker write rules in 1.3 (profile gate, advisory busy check, strict body, validation, then the Docker calls on a context that ignores a client hang-up). `{image}` matches like 3.26 and 3.27: a short or full lowercase hex id, or a reference the image carries exactly (an ambiguous or look-alike reference is refused). The image must already exist locally: there is no implicit pull. The route has a 90 second budget.

Request, every key optional and `{}` valid (an empty body counts as `{}`):

```json
{
  "name": "web",
  "ports": [{ "containerPort": 80, "hostPort": 8080, "protocol": "tcp" }],
  "restartPolicy": { "name": "unless-stopped", "maxRetries": 0 },
  "env": [{ "name": "MODE", "value": "dev" }],
  "volumes": [{ "volume": "data", "destination": "/var/lib/data", "readOnly": false }],
  "memoryMiB": 512,
  "cpus": 1.5
}
```

The body is at most 16 KiB. Unknown, repeated, wrong-case and wrong-type keys are `400 bad_request`, at the top level and inside every `ports`, `restartPolicy`, `env` and `volumes` element; so are a `null` element, trailing data and a non-object body. Every rule below is checked before Docker is contacted and fails as `422 invalid_request` with `details.fields` naming each rejected field (`ports[0].hostPort`, `env[1].name`, ...) with a fixed message that never repeats a value:

1. `name`: optional; when present it must be a valid Docker object name (2 to 128 characters, of `[a-zA-Z0-9_.-]`, starting with a letter or digit; Docker refuses a one character container name). Without it Docker generates one.
2. `ports`: at most 20. `containerPort` and `hostPort` are 1 to 65535 and `hostPort` is required (no random host ports). `protocol` is `tcp` or `udp` (default `tcp`). The same host port with the same protocol twice is refused. A port the image does not expose may be published. **The host side is always bound to `127.0.0.1`**, never to all interfaces, and no request field can change it.
3. `restartPolicy.name` is `no`, `unless-stopped`, `on-failure` or `always` (default `no` when the object is absent; the name is required when the object is given). `maxRetries` is 0 to 10 and only allowed with `on-failure`.
4. `env`: at most 50 entries. `name` matches `^[A-Za-z_][A-Za-z0-9_]{0,127}$` and is not repeated. `value` is at most 4096 bytes of valid UTF-8 with no NUL, newline or carriage return. Names such as `PATH` and `LD_PRELOAD` are accepted on purpose: they only reach the container's own process.
5. `volumes`: at most 10. `volume` must be the name of an existing named volume (checked with one read per distinct volume before the create; an unknown one is `422` with `details.fields.volumes`). A volume that is not a plain local volume is refused the same way (`422`, `details.fields.volumes`): its driver must be `local` and it must have no driver options at all, because options such as `type`, `device` and `o=bind` can make a volume mount a host or VM path. `destination` is a clean absolute path: no `..`, `.` or empty segment, no trailing slash, no NUL or control character, no colon, at most 255 bytes, not `/`, and not repeated. Bind mounts and anonymous volumes cannot be requested. A volume is always mounted as a `volume` mount, never copied from a host path.
6. `memoryMiB` is 16 to 262144 and `cpus` 0.1 to 64, both optional. A value of 0 is refused (leave the key out for no limit). The profile's own CPU count is not enforced.

The Docker create body is built from these typed fields and nothing else. There is no request field, and the backend sets nothing, for privileged mode, capabilities, devices, host network, PID or IPC mode, security options, user, working directory, entrypoint, command, labels, links, auto-remove, extra hosts, DNS, tmpfs or sysctls. The image is sent to Docker by its full id, so a tag that moves in between cannot change which image runs.

What the backend does, in order:

1. Looks the image up (`404 not_found` when unknown) and checks the requested volumes.
2. Reads the container list and refuses with `409 conflict` when a running container already publishes one of the requested host ports with the same protocol on `127.0.0.1` or a wildcard address. Nothing exists yet. This check and the start are not atomic: two requests for the same host port can both pass it, and the loser gets `200` with `started: false` and a leftover container. A port taken by something outside Docker is likewise only found when Docker tries to start the container (see below).
3. Creates the container. Docker's `409` (name already in use) is `409 conflict` with the fixed message `The container name or a host port is already in use.`; `404` (the image vanished) is `404 not_found`. Nothing exists after a failed create. If Docker answers the create with a success status but the answer cannot be read, and a name was requested, the container is looked up by that name and the request continues with it. Without a name (or when no container of that name is found) the answer is `502 docker_unavailable`, the audit row says `container=unknown`, and a container may exist that the backend cannot name; it shows up in the container list.
4. Starts it. If the start fails, the created container is left in place and never removed.

Response `200`:

```json
{
  "id": "abcdefabcdef",
  "fullId": "abcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcd",
  "name": "web",
  "started": true
}
```

`started` is `false` when the container was created but Docker could not start it (a host port taken outside Docker or by a concurrent request, or an image whose process cannot start). A CPU limit above the VM's CPU count is not one of them: Docker refuses it at create, as `422 invalid_request`. The route still answers `200`, with the container named, so the client can show it, retry the start (3.36) or remove it (3.39). Docker's reason is not returned. `name` is the requested name, or the name Docker generated (the short id when it cannot be read).

Errors, on top of the shared ones of 1.3: `404 not_found` (image, `details.name` is the validated reference), `409 conflict` (name in use, host port in use, or Docker's `409`), `409 invalid_state` (VM not running or not Docker), `409 profile_busy`, `422 invalid_request` (fields above, or Docker's `400`) and `502 docker_unavailable`. Docker's error text is never returned or logged.

Audit: one action log row `docker.image.run` per request that reaches Docker, with the detail `image=<reference> ports=<n> env=<n> volumes=<n> container=<12 hex, none or unknown> started=<true|false>`. The outcome is `failed` when the create or the start failed. **Environment names and values are never written to the action log, to the logs or to any error answer**: only their count is. A refused request (steps 1 to 4 of 1.3, the body, validation) writes no row.

### 3.47 `GET /api/profiles/{name}/compose/{project}`

Token: yes. Request body: none (empty only; anything else, `{}` included, is `400 bad_request`). Reads one Compose project as a whole, for a project page. It is a read: no busy check (it answers while a job holds the profile's slot) and no action log row, and clients must not poll it faster than the container list (3.10). `{project}` follows 3.43: a name that does not match `^[a-z0-9][a-z0-9_-]*$` or is over 64 characters is `404 not_found` before the profile is read and before any Docker call, and a valid name with no containers is `404 not_found` too.

The members are found as in 3.43 (the project label filter, checked again; one-off `compose run` containers are not members; more than 200 members is `409 invalid_state` with `details.reason` `project_too_large` and `details.limit` `200`). The route then makes one inspect call per member for health and restart count, at most 100 members, 8 at a time, under one shared 3 second budget. A member in state `created`, past the cap, or whose inspect failed or timed out has `null` for both fields: never `0` by default. Results are cached per profile, full id and state for 10 seconds, like the list enrichment (failures are not cached), so a second read within 10 seconds makes no inspect call. Only allowlisted fields are returned; environment, command, labels and mounts are never read.

Response `200`:

```json
{
  "project": "shop",
  "services": [
    {
      "name": "db",
      "dependsOn": [],
      "containers": [
        { "id": "0123456789ab", "fullId": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", "name": "shop-db-1", "state": "running", "health": "healthy", "restartCount": 0 }
      ],
      "running": 1,
      "total": 1
    },
    { "name": "web", "dependsOn": [{ "service": "db", "condition": "service_healthy" }], "containers": [], "running": 0, "total": 0 }
  ],
  "ungrouped": 0
}
```

1. `services` has one entry per service named by a member's service label, plus any service named in a `depends_on` that has no container (listed with `containers: []`, `running` and `total` `0`), sorted by name. A service name must match `^[A-Za-z0-9][A-Za-z0-9._-]*$` (at most 64 characters); a member whose service label is missing or invalid counts under `ungrouped` and appears in no service.
2. `dependsOn` is deduplicated by service, sorted by service, and uses only valid service names and the conditions `service_started`, `service_healthy` and `service_completed_successfully`. An entry whose condition is none of these is dropped (the project jobs, 3.43, read it as `service_started`; this route does not); a missing condition is `service_started`. The edges of all containers of a service are merged (they share the label), and when two name the same dependency the stronger condition wins (`service_completed_successfully`, then `service_healthy`, then `service_started`).
3. `containers` are sorted by name (then full id). `id` is the first 12 characters of `fullId`, `name` is the plain container name or the short id, and `state` is Docker's list state word. `health` is Docker's health status (`starting`, `healthy`, `unhealthy`) and `null` for a container without a health check or an unknown one; `restartCount` is never negative and `null` when unknown. `running` counts the containers whose state is `running`; `total` counts all of them.

Errors, on top of the shared ones of 1.3: `404` `not_found` (invalid project name, or no containers), `409` `invalid_state` (the VM is not running, the profile does not use Docker, or `details.reason` `project_too_large`), `400` `bad_request` (a body), `502` `docker_unavailable` (the containers could not be listed). Docker's error text is never returned.

### 3.48 `GET /api/profiles/{name}/compose/{project}/logs`

Token: yes. Request body: none (empty only; anything else, `{}` included, is `400 bad_request`). One merged, time-ordered log snapshot of a Compose project, so the user does not open each container's logs one by one. It is a read: no busy check, no action log row, no follow mode and no streaming, and `HEAD` and other methods are `405`. `{project}`, the profile rules, the member list (one-off containers excluded) and the 200 member limit (`409 invalid_state`, `details.reason` `project_too_large`) are those of 3.47; the member list is read first, and a valid name with no containers is `404 not_found`.

Query parameters, both optional:

1. `tail`: lines read per container. The default is 100. It must be a plain base 10 integer from 1 to 500 (leading zeros are allowed; no sign, spaces, hex or decimals). Unlike 3.16, a value above 500 is not clamped: it is refused. A value outside the range, an empty value or a repeated `tail` returns `400 invalid_range` with `details.parameter` `tail`.
2. `service`: read only the containers of one service. It must match the service name rule of 3.47. A repeated, empty or malformed `service` returns `400 invalid_range` with `details.parameter` `service`. Both format errors (`400`) are checked after the profile gate (an unknown profile is `404` and a stopped one `409` first) and before any Docker call. A name that is not a service of the project (no member carries it and no member's `depends_on` names it, the same services 3.47 lists) is `404 not_found`; a service that exists but has no container answers an empty `lines`.

Response `200`:

```json
{
  "lines": [
    { "service": "db", "container": "shop-db-1", "text": "2026-11-28T10:00:00.000000000Z ready" }
  ],
  "truncated": false,
  "skipped": [{ "container": "shop-web-1", "reason": "logs_unavailable" }]
}
```

1. The route reads the last `tail` lines of at most 20 containers, with the log read of 3.16, at most 8 reads in flight, under one 15 second budget for the whole request. When more than 20 containers match, it reads the 20 that started most recently (Docker's start time, read with one inspect per container, at most 8 at a time, within the first 3 seconds of the budget; a container whose start time is unknown or that never started counts as the oldest, ties by name) and `truncated` is `true`.
2. A container whose read fails, times out, is not reached before the budget ends, or whose log driver does not keep readable logs is not in `lines` and is listed in `skipped`, sorted by container name, with one of two fixed reasons: `logs_unavailable` (the log driver cannot be read) or `unavailable` (anything else). No Docker text is returned or logged. The other containers are still returned. `skipped` is `[]` when nothing was skipped.
3. All lines are merged by Docker's timestamp. Ties are ordered by container name, then by the order in the container's own output. A line without a readable timestamp counts as the oldest. The newest 1000 lines overall are kept, in time order, oldest first.
4. `text` follows 3.16: it starts with Docker's timestamp, is UTF-8 (invalid bytes are replaced with U+FFFD), has the trailing `\n` and `\r` removed and is cut at 4000 characters, timestamp included. `service` is the service label, or `""` for a container without a valid one; `container` is the plain container name, or the short id.
5. `truncated` is `true` when more than 20 containers matched, when more than 1000 lines were left out, or when lines were dropped to keep the encoded response under 1 MiB (the oldest lines first). Older output beyond `tail` lines and a shortened line do not set it.
6. Lines are raw container output. They can contain ANSI escape sequences, control characters and secrets, so clients must render them as plain text and never as HTML. The backend never logs or stores them.

Errors, on top of the shared ones of 1.3: `400` `invalid_range` (`tail` or `service`), `400` `bad_request` (a body), `404` `not_found` (invalid project name, no containers, or an unknown service), `405` (a method other than `GET`), `409` `invalid_state` (the VM is not running, the profile does not use Docker, or `project_too_large`), `502` `docker_unavailable` (the containers could not be listed). Docker's error text is never returned.

## 4. Routes that do not exist

By design the API has no route for arbitrary commands (the Kubernetes routes of 3.34 run four fixed verbs, and none of them enables or configures Kubernetes), container control other than start, stop, restart, pause, unpause (3.36), remove and prune of stopped containers (3.39, 3.40) (no kill, rename, exec or forced removal), profile renaming, YAML editing, or VM and control logs. Profiles can be created (3.17) with the basic and advanced settings, host folder mounts and environment variables, and nothing else. These `colima start` options are deliberately not supported: `--disk-image` and `--force-disk-image` (a custom disk image is an arbitrary file), `--k3s-arg` (raw k3s arguments), `--edit`, `--editor` and `--foreground` (interactive editor and a process that never returns), `--template`, `--save-config` (Colima's default, saving the settings, is left as it is) and `--downloader`. Mounts and environment variables of an existing profile cannot be edited here either; they cannot be renamed here (Colima has no rename); a whole profile can be deleted (3.32), and Colima's download cache can be cleared (3.35), but no other Colima maintenance command (`template`, `update` of the Colima binary itself) is reachable. Container output is readable, but only as a bounded snapshot (see 3.16 and, merged per Compose project, 3.48), never as a stream. Volumes can be created, inspected, removed and pruned (3.18 to 3.21), but volume drivers, driver options, copying data in or out, and the volume's host path are not available. Networks can be created (bridge driver only), inspected, removed and pruned (3.22 to 3.25), but other drivers, driver and IPAM options beyond one subnet, and connecting or disconnecting containers are not available. The build cache can be deleted as a whole (3.42), but not selectively (no age limit, kept storage, filters or single records), and the usage read (3.41) has no per-object detail. Images can be tagged, inspected, removed, pruned (3.26 to 3.29), pulled by tag or digest from public registries (3.30) and run from an allowlist of settings (3.46: no privileged mode, devices, host namespaces, bind mounts, command or entrypoint), but push, save, load, import, build, registry login and credentials (private registries), pulling every tag of a repository, and choosing a platform are not available. A separate "current usage" route is also not defined, see 3.9.

## 5. Event stream

`GET /api/events` returns `text/event-stream`. There is one connection per browser tab. Token: yes.

Query parameters, both optional: `profile={name}` limits events to one profile, and `job={id}` limits `job.output` and `job.finished` to one job. A `metric` event is not tied to a job, so it passes a `job` filter.

### 5.1 Token transport

`EventSource` cannot set headers, so the client does not use it. The client calls `fetch` on this route with the same `Authorization: Bearer <token>` header as every REST call and reads the response body as a stream. The token never goes in the URL.

### 5.2 Framing

Each event is a standard SSE frame. The `data` is one line of JSON:

```
id: 42
event: job.output
data: {"jobId":"j_8f3a2c","profile":"default","seq":3,"line":"waiting for the VM to boot"}

```

- `id` is a number that rises by 1 for each event the hub sends. It gives an order and is the value a client sends back as `Last-Event-ID` when it reconnects.
- The server sends a comment line (`: keepalive`) on an idle connection so proxies keep it open.
- A client that cannot keep up is disconnected by the server. The client reconnects with backoff.
- The server does not promise to replay events missed while disconnected. After a reconnect the client reloads state over REST (`GET /api/jobs/{id}` for an open job, the metrics route for charts) and drops streamed lines it already has by `seq`.

### 5.3 Event types

Timestamps and `state` values use the same formats as the REST routes.

**`job.output`**: one captured output line. `seq` is the same per-job number that appears in `GET /api/jobs/{id}`. ANSI sequences are kept in `line`.

```json
{
  "jobId": "j_8f3a2c",
  "profile": "default",
  "seq": 3,
  "line": "\u001b[33mwaiting for the VM to boot\u001b[0m"
}
```

**`job.finished`**: the job reached a final state. No more `job.output` follows for that job.

```json
{
  "jobId": "j_8f3a2c",
  "profile": "default",
  "state": "succeeded",
  "finishedAt": "2026-11-23T01:10:42Z",
  "exitCode": 0
}
```

`state` is `succeeded`, `failed` or `cancelled`. `exitCode` is `null` when the process did not exit normally.

**`metric`**: the latest sample for one scope, published each time the sampler writes one. One event per scope per tick (the VM, and each container).

```json
{
  "profile": "default",
  "scope": "vm",
  "takenAt": "2026-11-23T01:10:30Z",
  "cpuPercent": 14.1,
  "memoryBytes": 2181038080,
  "diskBytes": 21474836480
}
```

`scope` is `vm` or a container id. For a container scope `diskBytes` can be `null`.

**`docker.event`**: something changed in a profile's Docker engine. The backend follows the engine's own event stream for every running Docker profile and sends only this minimal shape. Treat it as a hint to refetch the matching list (containers, images, volumes or networks), not as state.

```json
{
  "profile": "default",
  "type": "container",
  "action": "die",
  "id": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
  "name": "web",
  "exitCode": 137
}
```

1. `type` is `container`, `image`, `volume` or `network`.
2. `action` is one of an allowlist per type, and an event with any other action is dropped by the server. Container: `create`, `start`, `die`, `stop`, `kill`, `oom`, `pause`, `unpause`, `destroy`, `health_status` (without the health value). Image: `pull`, `delete`, `tag`, `untag`. Volume: `create`, `destroy`. Network: `create`, `destroy`, `connect`, `disconnect`.
3. `id` (the full 64 hex id) and `name` (plain text) appear for a container event only, and `name` is left out when Docker sent none or one that is not a valid name. `exitCode` (0 to 255) appears for a container `die` that has a numeric one. Image, volume and network events carry neither id nor name. No attribute, label, environment value or image name is ever sent.
4. Repeats are merged only for the noisy kinds. `health_status`, and every image, volume and network event, are sent at most once per 250 ms for the same type, action and object (the engine's object id is used on the server to tell two images or volumes apart and is never sent). The container state transitions (`create`, `start`, `die`, `stop`, `kill`, `oom`, `pause`, `unpause`, `destroy`) are never merged, so the last message of a container always shows what really happened last.
5. Events from before the stream opened are not replayed, and events of a profile that is stopped are not sent.

**`docker.events_dropped`**: some `docker.event` messages of the profile may be missing, so refetch every Docker list of that profile (containers, images, volumes and networks). The server sends it in these cases: 1. every time its event stream for the profile opens, the first time too, because events between the VM start (or the last connection) and the open are not replayed; 2. when the server re-opens a healthy stream on its 5 minute schedule (this guards against a silent half-open socket); 3. after the stream was lost and came back; 4. when the server's queue of 256 events for the profile overflowed and dropped the oldest. It is always sent before the `docker.event` messages that were queued with it, so a client never reads a later event before it learns that an earlier one may have been lost. The UI must refetch when it arrives.

```json
{ "profile": "default" }
```

Both events are scoped by `profile` like the others, so a `?profile=` filter works, and they pass a `job` filter. If the engine's events are unavailable (a stopped VM is not an outage) the rest of the API keeps working and the events resume by themselves when the engine is back, with a `docker.events_dropped` first.

The `profile` field appears on every event so one connection can serve all views. Clients ignore event types they do not know.

## 6. What each view needs

| View | Routes |
| --- | --- |
| Dashboard | `GET /api/profiles`, start, stop and restart (3.4), `GET /api/jobs/{id}`, `GET /api/events` |
| Profile detail | `GET /api/profiles/{name}`, start, stop and restart, `GET /api/profiles/{name}/actions`, `GET /api/profiles/{name}/config` |
| Capacity | `GET /api/profiles/{name}/metrics`, `GET /api/profiles/{name}/containers`, `GET /api/events` (`metric`) |
| Create profile dialog | `POST /api/profiles` (3.17), `GET /api/jobs/{id}`, `GET /api/events` (`job.output`, `job.finished`) |
| Configuration editor | `GET` and `PUT /api/profiles/{name}/config`, restart (3.4) |
| Operation log panel | `GET /api/jobs/{id}`, `POST /api/jobs/{id}/cancel`, `GET /api/events` (`job.output`, `job.finished`) |

## 7. Open points

- Finished job output after a backend restart is not kept. Section 3.5 describes the in-memory behaviour.
- Routes 3.10 and 3.11 are defined here and implemented by issues #38 and #39. No earlier issue built them.
