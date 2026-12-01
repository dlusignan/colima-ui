# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project status

Colima UI is a local web interface on top of Colima (VM profiles: start/stop/restart/config, plus visibility into VM capacity vs. actual usage per container). The repo is hosted at github.com/dlusignan/colima-ui. Every backend component and every planned view is built and merged (module `github.com/dlusignan/colima-ui`, entry point `cmd/colima-ui`, one package per C4 backend component under `internal/`, the React app in `web/`). The README's "New features" section lists what is done and what is planned; keep it current whenever a feature merges. The enhanced Docker view (images, volumes, networks, engine facts, richer containers) is tracked as issues #78 to #86, and container logs (#86) wait on an owner decision. `C4_Architecture.md` is the design source of truth (C4 levels 1–3; level 4 intentionally deferred).

## Commands

```sh
make setup                                       # once per clone: npm ci in web/, then make hooks
make check                                       # the local gate (see below); run before every push
make hooks                                       # git config core.hooksPath .githooks (pre-push runs make check)
make c4                                          # browser viewer for C4_Architecture.md with Export PDF (go run ./cmd/c4viewer; flags -file -port -open)
go build ./cmd/... ./internal/...                # build everything
make build                                       # npm ci + frontend build, then bin/colima-ui with the UI embedded
go vet ./cmd/... ./internal/...                  # static checks
gofmt -l $(git ls-files '*.go')                  # must print nothing
go test -race ./cmd/... ./internal/...           # all tests (-race needs cgo on)
go test ./internal/httpapi -run TestHealthz -v   # a single test
go run ./cmd/colima-ui                           # run on 127.0.0.1:8787
go run ./cmd/colima-ui -port 9000                # or set COLIMA_UI_PORT
```

Name Go packages explicitly (`./cmd/... ./internal/...`), never `./...` or `gofmt -l .`: after `npm ci`, `web/node_modules` contains a third-party Go package that the wildcard would pick up.

`make check` is the gate and stops at the first failure: gofmt check, `go vet`, `go test -race`, then in `web/` lint, test and build, then `CGO_ENABLED=0 go build` (the frontend builds before the Go build so the gate stays valid once #25 embeds `web/dist`). It fails with a pointer to `make setup` if `web/node_modules` is missing and never installs anything itself. The `.githooks/pre-push` hook runs it from the worktree being pushed and skips branch-delete pushes. Agents must never push with `--no-verify`.

On start the backend generates a fresh token and prints `http://127.0.0.1:<port>/#token=<token>` to stdout (via `fmt`, never the logger). Every `/api` call must send it as `Authorization: Bearer <token>` (no query-string fallback); `/healthz` needs no token. The embedded UI (`/`, `/assets/*`, `/theme-init.js`, deep links) also needs no token, since the page must load before it reads the `#token` fragment, but still passes the Host and Origin guard. Missing paths with a file extension return 404; extensionless paths get `index.html` only when `Accept` includes `text/html`. A binary built without the frontend (only `web/dist/.gitkeep`) answers `/` with 503 pointing at `make build`. All requests must carry a loopback `Host` (`127.0.0.1:<port>` or `localhost:<port>`) and any `Origin` must be the server's own. API routes are registered per group: each group has its own file and `WithX` option in `internal/httpapi`, wired in `cmd/colima-ui/wire.go` under a sentinel comment per issue.

`C4_Architecture.md` is the design source of truth. Keep it updated when decisions change, and check its "Decisions" table (supported Colima versions, runtimes, history retention, profiles, platform, finished job output) and its "Open Questions" section before assuming an answer.

## Frontend commands

The React app lives in `web/` (Vite, React, TypeScript strict, Tailwind CSS v4, shadcn/ui, TanStack Query, React Router, ESLint flat config, Vitest with React Testing Library and jsdom). The package manager is npm (Node >=22); run everything from `web/`.

- Install: `npm ci` (clean, from the lockfile) or `npm install`
- Dev server: `npm run dev`. It proxies `/api` to the Go backend at `COLIMA_UI_API`, default `http://127.0.0.1:8787` (port convention shared with the Go backend).
- Build: `npm run build` (writes `web/dist`, which `web/embed.go` embeds with `//go:embed all:dist`; the script recreates the tracked empty `web/dist/.gitkeep` afterwards because Vite deletes it)
- Lint: `npm run lint`
- Test: `npm run test` (one-shot `vitest run`); watch mode `npm run test:watch`
- Single test: `npm run test -- src/App.test.tsx -t "test name"`

## Planned architecture

Three C4 "containers": a React SPA, a Go backend (standard library `net/http`, a small hand-written Docker Engine client in `internal/dockerc`), and a SQLite history file (pure-Go `modernc.org/sqlite`, no cgo). The backend embeds the built frontend, so the product ships as one binary running on the developer's machine only.

Invariants that span multiple components:

- **Live state is never read from the database.** Current state comes from Colima, the profile YAML files, and the Docker API, so it cannot drift when the user also runs `colima` in a terminal. SQLite holds only `metric_sample` and `action_log` history.
- **Colima Adapter is the only code that executes the `colima` binary.** Every subcommand is an explicit Go function with typed arguments, never a string built from user input. No endpoint accepts an arbitrary command. Version differences in Colima's output are isolated here.
- **Operation Manager serializes work per profile** (no concurrent start/stop on one VM). Jobs have an ID, status, captured output, and a context that cancels the child process. Output is published to the SSE Event Stream.
- **Config Service treats the YAML files as authority.** It validates values against allowed ranges, reports which changes need a VM restart, and refuses to write while an operation is running on that profile.
- **Metrics Sampler** (ticker) records allocated (config) vs. used (VM and per-container) figures into the History Store (in-memory ring buffer plus SQLite, with retention cleanup) and publishes live values over SSE.
- **HTTP Layer is thin**: routing, auth, static assets; no Colima knowledge.
- Container and image data uses the Docker Engine API (a hand-written client over the Colima-exposed Unix socket), not CLI parsing.
- Frontend: React with a query cache library for REST data and a single SSE connection for live data. Planned views: dashboard, profile detail, capacity charts, config editor, operation log (xterm.js), plus a Cmd+K command palette (cmdk). Styling is Tailwind CSS with shadcn/ui components copied into the repo (not a dependency), a dark terminal-style default, and themes driven by CSS variables (a light theme ships too). Charts use uPlot, with Recharts as fallback. Retro component libraries (NES.css, 98.css) are deliberately avoided. See the C4 doc's "Frontend visual design" section.

## UI design rules

1. Every table column named `Actions` contains exactly one `Actions` menu button built with the shared `web/src/components/MenuButton.tsx`, never inline buttons. Its accessible name is `Actions for <row name>`.
2. The menu lists the row's actions. A destructive action (remove, delete, prune of one item) is last, after a divider, in destructive style. Each item keeps its disabled reason, its confirmation and its request code.
3. A read-only navigation link that has its own column (such as `Logs`) may stay outside the menu.
4. Page toolbars, group header rows (such as the Compose project row), banners, dialogs and the profile page header are not Actions columns and keep their buttons.
5. New tables follow the rule from the start. `web/src/views/actionsColumnRule.test.tsx` fails when a table renders an `Actions` header over inline buttons; add a new table to it.
6. A bulk or prune action (prune, clean up, remove all, start, stop or restart a group) is disabled, with its reason as a hover and focus hint (rule 7), when there is nothing for it to act on, and enabled when something qualifies or the figure is unknown. The shared `Button` shows any disabled button as clearly inactive in every variant. A VM-state or running-job reason wins over the empty reason. New bulk actions follow it.
7. A button never prints its disabled reason as text. The reason is a hint shown on hover (after about 300 ms) and on keyboard focus through the shared `web/src/components/HintTooltip.tsx`, mirrored in a visually hidden element that the button names with `aria-describedby`, and it exists only while the button is disabled: an enabled button has no hint and no description. This covers toolbar buttons, row and group buttons, dialog buttons and disabled `MenuButton` items. New buttons follow it.

## Security requirements

The backend is the security perimeter, since controlling the VM and Docker socket is effectively controlling the machine:

- Bind to `127.0.0.1` only, never all interfaces.
- Require a random per-startup token on every API call.
- Check `Host` and `Origin` headers (DNS rebinding and cross-site request defense).
- Validate config values before they touch disk or a command line.

## Agent toolkit bindings

`.claude/` holds skills, agents and commands vendored from `skyfox675/agents-skills` (upstream commit `6b9d66f`), plus `caveman` (`JuliusBrussee/caveman` `70f4f34`, SKILL.md only, installer and hooks deliberately not used) and `humanizer` (`blader/humanizer` `a32f244`). Vendored files are plain copies: edit them freely, and keep the upstream commits above when re-syncing. They are project-agnostic and refer to the placeholders below.

| Placeholder | Value |
| --- | --- |
| `<repo-slug>` / `<owner>/<repo>` | `dlusignan/colima-ui` (GitHub account `dlusignan`; `gh auth switch -u dlusignan` if another account is active) |
| `<integration-branch>` | `main` (the repo default, so `Closes #N` auto-closes issues) |
| `<merge-strategy>` | `--squash`, one commit per PR. No merge queue, and auto-merge and branch protection are unavailable on this plan, so agents open PRs and the owner merges. |
| `<local-gate>` | `make check` (also run by the `.githooks/pre-push` hook; install with `make hooks`, or `make setup` on a fresh clone). `--no-verify` is forbidden for agents. |
| `<required-checks>` | None. There is no hosted CI and no branch protection, so `make check` is the only gate. |
| `<derived-artifacts>` | `web/dist` (gitignored; rebuilt by `make check`) |
| `<bot-reviewer>`, `<ai-mention-trigger>`, `<per-pr-deploy>`, `<flake-ledger>`, `<failure-catalog>` | None |
| `<force-push-policy>` | `--force-with-lease` on feature branches only, never on `main` |
| `<commit-convention>` | Undecided |
| `<traceability-scheme>`, `<second-tracker>` | None |
| Labels | Control-plane labels created in the repo via `.claude/skills/gh-issue-labels/scripts/bootstrap-labels.sh sonnet opus` (`agent-model:*`, `agent-effort:*`, `agent-claimed`, `do-not-dispatch`, `do-not-rebase`, `ready-to-dispatch`). Upstream descriptions exceeded GitHub's 100-char limit, so two were shortened in the vendored script. Also created by hand: `priority:P0`-`P3`, `security`, `lane:plumbing`, `lane:leaf`, `needs-spec-input`, `blocked`, `groomed`. Type labels are GitHub's defaults (`bug`, `enhancement`). No `subsystem:*` labels yet. |

The PR watcher lanes (`pr-comments`, `pr-checks`, `pr-cleanup`, `pr-dispatcher`) assume CI and PR review; they have nothing to do until those exist. `/gh-issue`, `/gh-issue-groom` and `/gh-issue-recon` work now.

## Model selection policy

Adopted unchanged from agents-skills (vendored as [`MODEL-DEFAULTS.md`](MODEL-DEFAULTS.md), the full task-to-tier matrix and model IDs).

- **Cheap / mechanical**: `ls`/`grep`/`git status`, file lookups, listing, fixed-command runs. Haiku. Offloaded to a cheap-tier subagent that returns a distilled answer, never run in the main session.
- **Workhorse (default)**: the orchestration loop, verification, dev work, filing/grooming/recon. Sonnet.
- **Premium (operator-gated)**: hard, cross-cutting reasoning only, never self-escalated. Opus. Used only on an explicit operator instruction or an `agent-model:opus` label.
- There is deliberately no cheap-tier label: Haiku is never forced onto code-writing.

## Context management

1. Always compact the context when it reaches 65%.
2. Enforcement: the untracked `.claude/settings.local.json` sets `CLAUDE_AUTOCOMPACT_PCT_OVERRIDE` to `65`, so auto-compaction starts at 65%. A session cannot trigger compaction by itself, so where that setting is missing, compact as soon as the context is near 65%.
3. Pipeline state lives on GitHub (labels, PRs, worktrees), so a compaction loses nothing: resume from there.

## Writing style

When you enumerate elements, in chat replies, issue bodies, PR descriptions and docs, always use a numbered list (`1.`, `2.`, `3.`). Never use hyphen or asterisk bullets. This applies to every list: next steps, findings, options, caveats, summaries and acceptance criteria prose.

Checklists are the one exception: acceptance criteria in issue bodies keep the `- [ ]` checkbox form, because GitHub renders that syntax as tickable boxes and the agent skills read it that way.
