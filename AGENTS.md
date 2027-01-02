# AGENTS.md

Guidance for AI coding agents (Claude Code, Kimi Code, Codex, …) working in
this repository. Marshal loads the first of `AGENTS.md` / `CLAUDE.md` /
`GEMINI.md` / `.cursorrules` as repo-level instructions
(`internal/app/instructions.go`), so this file is part of the prompt.

## Project

**Marshal** is a local-friendly TUI coding agent: it understands a repository,
edits files, runs shell commands and tests, and keeps project context across
sessions — with local models as first-class citizens and any
OpenAI-compatible, Anthropic, or Ollama-native endpoint as a supported
backend. Go + Bubble Tea, cgo (tree-sitter), SQLite. Binary: `marshal`.

A separate fleet control plane (`cmd/webbridge` + `web/`) drives many agent
sessions over ACP from a browser.

## Commands

```bash
# Build. CGO_ENABLED=1 is required: tree-sitter (internal/repo/symbols.go)
# links a C library, so a C toolchain must be present.
CGO_ENABLED=1 go build ./cmd/marshal

go run ./cmd/marshal          # run the TUI
scripts/test.sh               # the packages your diff can affect, uncached
scripts/test.sh quick         # whole suite with -short, heavy scenarios skipped
scripts/test.sh full          # whole suite, uncached
go test ./internal/app/...    # one package (prefer the narrowest scope)
go vet ./...
gofmt -w .
(cd app && dart format lib test)   # format the Studio's Dart code; CI fails on unformatted code
scripts/dev-daemon.sh         # rebuild this tree, restart the local daemon, print status
scripts/dev-daemon.sh --studio  # also rebuild the browser Studio into share/marshal/studio
                              #   --dev-image also refreshes the agent container image from ./marshal
```

`scripts/test.sh` is the entry point for test runs; its modes, and what each one
keeps, are documented in `docs/testing-ci-audit.md`. Everything after the mode
that is not `--base`/`--go-only` is passed through to `go test`, so
`scripts/test.sh quick ./internal/acp -run TestStack` works.

`scripts/dev-daemon.sh` keeps a development box's daemon — and the Studio it
serves — running this checkout's build without cutting a release. Setup, the
rebuild-and-restart loop, the agent image, and how to recreate the service from
scratch are documented in [`docs/dev-loop.md`](docs/dev-loop.md).

`marshal` also dispatches subcommands: `acp` (headless JSON-RPC server),
`attach` (reattach to a daemon session), `daemon` (install, drive and restart
the local daemon), `fleet` (the fleet screen on the local daemon), `history`,
`mcp` (a stdio relay to `/mcp` over the socket; `marshal mcp setup claude-code|antigravity` connects an outside agent and installs the marshal-factory skill), `plugin`, `snapshots`,
`transcript <session>` (a stored session as a `session/stack` snapshot, read
from the project database read-only; the bridge runs it for a parked factory
worker's transcript), `look` (reads one `picturelook.Request` as JSON on
standard input and prints one `picturelook.Answer` as JSON; the bridge runs it
to look at a picture), `decide` (reads one `picturelook.FirstRequest` as JSON on
standard input and prints one `picturelook.FirstAnswer` as JSON; the bridge runs
it asking a decision model the picture review's four questions; `decide nit`
reads one `quickdecide.NitRequest` and prints one `quickdecide.NitAnswer`),
`calibrate-tokens`. Top-level flags are `--trust`,
`--embedded` (run in this process, without the daemon) and `--version`.

### Web control plane

```bash
cd app && flutter build web --wasm --web-content-hash --base-href / --no-web-resources-cdn --output ../share/marshal/studio
go build ./cmd/webbridge
```

The Studio is the Flutter app in `app/` (`docs/studio-flutter/`), and `/`
serves it: F8's cutover retired the Svelte Studio and its Node toolchain, so
there is no `web/ui`, no `npm` step, and no second client to keep in step.
`webbridge` serves the Studio from `share/marshal/studio`, found beside or above
its binary, or from `--studio-dir`; a checkout builds it there with the command
above. Releases, Homebrew, `install.sh` and the app bundles ship it. A daemon
without it serves a page that says where it looked (one-daemon D12). An old
`/next/…` link redirects permanently to the same place at `/`.

`--no-web-resources-cdn` is not optional: without it the build fetches the
CanvasKit engine from gstatic, and a private network that cannot reach that CDN
never starts the Studio. CI and the e2e suite check the served build for a CDN
URL.

`web/bridge/contract` holds the fleet loop's wire types and generates the app's
Dart module, `app/lib/src/client/contract.g.dart`: regenerate with
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
That currency test fails on a contract change that is not regenerated.

`[daemon] web_listen` (`unix`, an absolute socket path, or a loopback address)
opens the daemon's web listener: the Studio and the API, with no authentication
of its own, behind the operator's proxy, which authenticates the browser
(one-daemon D10, D13). `GET /api/hosts` and `/api/hosts/<name>/…` forward to
each host's tunnel, and the socket-only routes — the project and agent attach,
pin, restart, the hosts report and enrollment — are not served there. The
listener answers only `localhost`, the loopback addresses and `web_url`'s host,
and refuses a cross-site state-changing request and a non-JSON `/api/` body
(`web/bridge/webguard.go`). `POST /api/hosts` and `DELETE /api/hosts/<name>`
run `marshal fleet add` and `remove` on the daemon's machine, so the Studio
adds hosts in either build. `[daemon] preview_url` may be a template,
`https://p{token}.<domain>`, for a proxy that serves wildcard hostnames, and a
proxied browser's previews of forwarded hosts are relayed by this daemon's
preview listener over each host's tunnel.

`webbridge` is the user's daemon (P4; one-daemon D1): a unix socket, and agents
as host processes unless they have a workspace, which runs them in a container
(a rootless runtime on Linux, or Docker Desktop). Each project runs its own
`marshal acp --viewers` child, started on the first attach and stopped 30s
after its last session closes; `POST /api/projects/attach` upgrades a marshal
client onto that child's viewer socket, relaying its frames unchanged. A
project child whose `marshal` binary or config changed is restarted by the
daemon at its next idle moment, and its screens reconnect. A replaced
`webbridge` re-executes itself at its next idle moment, keeping its process
ID, and `marshal daemon restart [--now]` asks for that restart at once. Plain
`marshal` starts its session on that daemon when one answers, the quit key and
`/detach` leave it running, and `marshal attach [id]` comes back to it.
A session screen whose connection closes reconnects to its session for up to a
minute, keeping its draft. A watch a client started that fires while no screen is attached
resumes its session itself, and the next screen to attach sees the run.
The Studio lists every session a daemon's projects hold, the TUI's included,
and opens any of them on its project's child; the bridge follows each one, so a
turn typed in the terminal shows in the Studio (P7).
The Studio's plus beside *Projects* adds a project to a host — an empty
repository, a clone made with the host's own git setup, or a folder already
there — under `[daemon] projects_dir` (`~/projects` by default;
`docs/studio-flutter/new-project.md`). Settings › External agents configures external
agents on that host, and a person's own start for a project may run on one
(`docs/external-agents/README.md`).
`marshal fleet` opens an agent's or a daemon
session's screen with `⏎`, and `/fleet` returns to the fleet from any daemon
session. A
daemon session on an untrusted project asks its TUI, as embedded mode does,
and a trust there applies to the running session without restarting the
program. `marshal daemon pin [dir]` keeps a project's child running with no
session, with its index watched, until `marshal daemon unpin`. A fleet agent
the local daemon starts on a local project runs on that project's child,
beside the TUI's sessions. The bridge follows each fleet agent's session, so a
turn started from its session screen shows in the fleet and its requests reach
the bridge. An agent with a child of its own — a git agent, or a workspace agent —
starts that child with a viewer
socket of its own (`<state>/v/a-<hash>.sock`) and opens with `⏎` too. A
containerized agent serves viewers inside its container on `viewers.sock`,
beside its control socket, and the bridge's attach dials it on the host side;
its viewers are kept to the session screen's methods
(`contract.ContainerViewerMethods`), and every other call — a host call, a
config write, a sign-in — is refused with "<method> is not available for a
containerized agent". A daemon session screen shows
`needs you N` in its status line — the fleet queue's items apart from the
shown agent's own — and opening the fleet turns on the bell and the desktop
notification (`internal/app/notify`, never imported by the TUI).

`marshal fleet --host NAME` runs that same screen on another machine's daemon,
reached over SSH (one-daemon D6–D9). The hosts live in `fleet.toml` in the
user's config directory (`~/.config/marshal/fleet.toml` by default), which must
be private — `0600`, owned by the user. Each `[hosts.<name>]` table names an
`ssh` destination as `ssh` takes it, and may set `marshal` (the remote binary's
path) and `notify`; `[local] notify` turns notifications off for the local
daemon. `marshal fleet add NAME DEST` and `marshal fleet remove NAME` write the
file, keeping its comments. A daemon run with `--tunnels` (as `marshal daemon
install` writes it) runs `marshal daemon tunnels`, which keeps one `ssh -N` per
host forwarding `<daemon dir>/hosts/<name>.sock` to that host's socket, and
reports each tunnel in `GET /api/daemon`'s `hosts`. The same `ssh` forwards the
host's preview listener to a free loopback port, reported as `previewPort`, and
a preview requested through the tunnel names it in `X-Marshal-Preview-Origin`,
so the link opens on this machine. `internal/fleetprofile` owns that file, and
`internal/tunnels` the tunnels.

### End-to-end and usability suites

```bash
python3 scripts/e2e/run_e2e.py --base unix:<daemon dir>/web.sock ...   # see scripts/e2e/README.md
python3 scripts/e2e/run_e2e.py --base http://127.0.0.1:PORT ...       # no token either way
go test ./test/usability/... -run TestScripted -v -timeout 5m
```

The usability harness execs a real binary: build `./marshal` at the repo root
first, or point `USABILITY_MARSHAL_BINARY` at one.

## Where things live

`docs/ARCHITECTURE.md` is the canonical narrative — high-level flow, project
identity, and the full layer table. Read it before this map. Below is the
short version, grouped by concern.

```
Runtime & orchestration
  internal/agent/          single-agent loop (runner, tools, protocol, budget)
  internal/agent/swarm/    multi-agent orchestration, lock, verdict
  internal/pipeline/       plan execution: implementer/reviewer subagents, build+test gate
  internal/acp/            ACP v1 transport (sessions, prompts, permissions, status, sheet, requests, settings, controls, browsers, end flow, embedding)
  internal/acp/service/    the agent side of the client seam: Host/Session over a runtime
  internal/acp/acptest/    the test agent: a test state served over a pipe, for TUI tests
  internal/extagent/       runs a session's turns on an external ACP agent: process, client, transcript, permissions (docs/external-agents/)
  internal/agentregistry/  the ACP registry: fetch and cache it when asked, install one confirmed entry under <data dir>/agents/<id>/<version>, versions, rollback (docs/external-agents/)
  internal/viewmodel/      transcript tree (turn → step → row) + JSON projection, shared with ACP
  internal/worker/         lifecycle contract for supervised background workers
  internal/pubsub/         in-process typed event broker
  internal/watch/          background watches (command/job/file sources)
  internal/worktree/       agent and pipeline worktrees: seed, list, finish
  internal/postmortem/     per-session harness-friction report

App shell & config
  internal/acpwire/        wire types and error codes for the TUI client seam (stdlib only)
  internal/acpclient/      the TUI's Host/Session/Fleet interfaces (fleet.go declares the fleet screen's seam); rpc/ is the JSON-RPC client the TUI runs on
  internal/launch/         embedded mode's composition root: the run loop, the agent host on a pipe, the TUI over its client
  internal/daemon/         the local daemon's paths, service units and commands, and its socket's client, attach handshake included
  internal/fleetclient/    the fleet client over the daemon's socket: the fleet screen's read of a bridge
  internal/fleetprofile/   fleet.toml: the hosts the daemon reaches over SSH, and `[local]`
  internal/tunnels/        `marshal daemon tunnels`: one ssh forward per fleet.toml host, reported to the daemon
  internal/app/            Embedded() and ServiceDeps(): runtimes, dependency wiring, repo instructions
  internal/app/notify/     the desktop notifier launch gives the fleet's watch (osascript / notify-send)
  internal/app/config/     TOML loading, defaults, merge rules
  internal/app/session/    shared mutable state between TUI and agent
  internal/buildinfo/      a binary's version: the release stamp when there is one, else dev+<12 hex of the commit>, with +dirty for a modified tree
  internal/trust/          folder-trust store, resolver, project-config hashing
  internal/credentials/    OS-keychain secret store
  internal/credentials/keyfile/  credentials.Store in one private 0600 file (0700 dir)
  internal/credentials/signins/  where a subscription's sign-in is kept: the OS
                           keyring, or a private file on Linux ([credentials] sign_ins)
  internal/oauth/          OAuth 2.1 + PKCE client (loopback, DCR)
  internal/workspacecfg/   sandbox workspace TOML: parse, validate, patch, render
  internal/testenv/        test helpers immune to ambient XDG_*/home env
  internal/pathutil/       path resolution helpers

TUI (rendering only)
  internal/app/tui/        Bubble Tea model; model.go is the hub
  internal/app/tui/reconnect/  the waiting screen a lost connection shows while
                           the loop dials its session again
  internal/app/tui/{dock,sessionsheet,inspector,docpanel,listpanel,chrome,layout,picker,fuzzy,glyph,theme,help}
                           shared panel host, session sheet, browse inspector, list engine, dressing
  internal/app/tui/{settings,connect,agents,memory,skills,plugins,mcpauth,modeloptions,probe,doctorpanel}
                           interactive surfaces for config, providers, roles, MCP, models
  internal/app/tui/fleet/   the fleet screen: the agents list, needs you, events,
                           an agent's Activity, Diff or Info and its actions —
                           answering, spawn, cancel, intake and finishing it:
                           the gate, exit, merge and discard
  internal/app/tui/{sddreview,castlist,gatepanel,postmortempanel,trustpanel,liveregion,textfield}

Models
  internal/llm/            provider abstraction (OpenAI-compatible, Anthropic, Ollama-native, Codex)
  internal/llm/provider/{modelcache,oauthworker}   model-list cache, token refresh
  internal/llm/routing/    route resolver: direct model slots, sparse overrides,
                           role defaults, default limits
  internal/llm/{schema,streaming,embedding,pricing}

Repo intelligence
  internal/repo/           scanner, hashing, gitignore, repo map/card, tree-sitter symbols
  internal/repo/{gitinfo,changedfiles}   git branch/worktree info, changed files against a base ref
  internal/index/          chunking, embedding indexer, file watcher
  internal/retrieval/      semantic retrieval over embeddings
  internal/lsp/            LSP client/manager with symbol, query, diagnostics adapters
  internal/diagnostics/    configurable per-language checkers

Context & knowledge
  internal/contextpack/    context pack builder and budget logic
  internal/rollover/       context-window rollover for long sessions
  internal/skills/         skill-based instruction sets (builtin/ ships the defaults)
  internal/agentskill/     the marshal-factory skill an outside agent follows, embedded; nothing in Marshal loads it
  internal/agentsetup/     connects an outside agent to the factory: its client, its server entry and the marshal-factory skill
  internal/commands/       slash commands (/plan, /sdd, /swarm, /settings, …)
  internal/history/        generation listing, transcript dump, archived-turn search
  internal/picturelook/    one model call about one picture: a first look and a second look
  internal/quickdecide/    the machine's quick decisions model: the ordered ask loop, and one nit question
  internal/{export,redact,diffview}   HTML export, secret masking, styled unified diffs

SDD plan authoring
  internal/sddauthor/      converts an approved design into one reviewed executable plan
  internal/sddplans/       discovers plan files a /sdd run can execute

Persistence
  internal/db/             SQLite project/session persistence (migrations.go owns the schema)
  internal/snapshot/       git-backed workspace snapshots, bounded storage, rollback
  internal/filetrack/      per-session file read/write timestamps

Tools & safety
  internal/tools/registry/  tool registration and dispatch
  internal/tools/native/    file, search, shell, git, symbols, todos, transcript,
                           diagnostics, config, workspace, agents
  internal/tools/native/sudo.go   the one privileged-execution path: password on stdin,
                           never argv or env, and no PTY
  internal/tools/{patch,policy,mcp,desktop}
  internal/toolserver/      the MCP server a limited external agent reaches a
                           thread's registry over, on a private unix socket
  internal/capture/         display detection and the grim/screencapture backends
                           behind `image.capture`; the image producers are
                           `image.view`, `image.capture` and `browser.screenshot`
  internal/permissions/     tool permission rules, approval-pattern derivation
  internal/{hooks,plugins}/ user hooks and third-party plugin loading
  internal/sandbox/         restricted, container, and passthrough execution backends
  internal/{jsonextract,strutil}

Web control plane
  cmd/webbridge/           HTTP + SSE server supervising `marshal acp` children
  web/bridge/              bridge subsystems (see the boundary rule below)

Native app
  app/                     Flutter app (3.50; Material and Cupertino from the
                           material_ui / cupertino_ui packages): the tray
                           screen — a menu-bar item whose menu reports the
                           daemon's state and runs its commands — and the
                           Studio, which is the SPA webbridge serves. lib/src
                           has four lanes:
                           daemon/ + menu/ (the tray), client/ (the only code
                           that opens a socket), model/ (stores and view models) and ui/
                           (widgets). `dart:io` only in daemon/cli.dart and
                           client/*_io.dart; browser APIs only in
                           client/*_web.dart; model/ imports only
                           `package:flutter/foundation.dart` from Flutter, and
                           no `dart:io` or browser API; ui/ never imports
                           client/; Material and Cupertino only in ui/kit/,
                           ui/tokens.dart and the tray's files.
                           `app/test/boundary_test.dart` enforces it. The tray
                           still reaches Marshal only by running
                           `marshal daemon status --json` and the commands in
                           its menu, and never opens the daemon's socket, never
                           reads `fleet.json`, the state directory or the
                           config, and embeds no agent-side Go type.
                           The app also hands it finished lines about each
                           host, from what the Studio in the same process
                           holds; the tray opens nothing for them.
                           The release workflow copies `marshal` and
                           `webbridge` into the bundle; the app does not
                           contain them.
```

This tree is complete: several subsystems that sound like they still need
writing already exist (the docked-panel host, the session sheet, the provider
connect flow, the plan-execution pipeline, worktree isolation). Check the map
and `docs/ARCHITECTURE.md` before building one.

## Design constraints

These are load-bearing; code comments and tests point back at them.

- **`web/` is standard library only.** Everything under `web/` is an external
  ACP client: it must not import `marshal/internal/...` or any third-party
  module. A package under `web/` may import another package under `web/`: the
  wire types live in `web/bridge/contract`. `TestWebIsStdlibOnly`
  (`web/bridge/boundary_test.go`) enforces this in CI. If it fails, do not add
  an exception — either the code belongs on the agent side of ACP, or the data
  belongs in the JSON contract. Extend `web/bridge/contract`; do not share a Go
  type.
- **The TUI renders only.** No routing, policy, or prompt logic in
  `internal/app/tui/`. It reaches the agent side through `internal/acpclient`
  (daemon P2).
  `TestTUIStaysOnTheClientSeam` (`internal/app/tui/boundary_test.go`) fails
  on any new direct use. As with `TestWebIsStdlibOnly`, the fix is to move
  the call behind the interface; there is no allowlist.
- **Tool-safe.** Shell execution is risk-classified and approval-gated; file
  writes prefer `file.write` / `file.edit` because they alone give diff
  review, backups, and rollback. (`file.write_patch` still exists, but as an
  internal tool reached only by envelope-mode patch actions.)
- **Reviewer throwaway sandbox.** In Ask with the verify grant (a factory
  reviewer), a shell command Marshal cannot admit — one it cannot analyse, or
  one that writes, deletes or restores files — runs in a throwaway bubblewrap
  sandbox on Linux with bubblewrap 0.11 or newer when the configured runner
  can contain it: read-only disk, no network, other processes hidden, the
  checkout and home folder discarded after the command, Marshal's data/config
  folders and local sockets hidden, and the session's scratch folders plus an
  ignored `.marshal/ui-shots` kept. Without bubblewrap today's refusal stands;
  a contained command never falls back to an uncontained run. Publishing,
  environment changes, `sudo`, catastrophic commands and deny/confirm rules
  stay refused; external agents are unchanged. See
  `docs/reviewer-sandbox/feature-spec.md`.
- **Local-friendly.** Defaults assume no built-in providers; remote providers
  are opt-in and must be configured explicitly. Never assume a hosted model.
- **Provider-flexible.** The model layer is swappable without TUI changes.
- **Cache-stable prompt prefix.** Anything that changes within a turn
  (todos, retrieval snippets, tool output, per-turn hints) goes after the
  history: in the working-state tail (`contextpack.IsVolatile`) or
  directly before the goal. Never insert or rewrite a message ahead of
  the transcript mid-turn; `TestPromptPrefixStableAcrossSteps` fails if
  you do.

## The Studio's UI (`app/lib/src/ui/`)

Before changing anything under `app/lib/src/ui/`, read
`docs/studio-flutter/design-system.md`; it is normative there, and
`.marshal/skills/marshal-building-screens.md` gives the order of work and the
faults to look for. In short:

- Build screens only from the kit (`app/lib/src/ui/kit/kit.dart`). A screen
  imports nothing from Material or Cupertino.
- Every colour, text role, spacing, radius and size comes from
  `app/lib/src/ui/tokens.dart`. Write no other number or colour.
- Reuse `AskCard`, `PrCard`, `ThreadRow` and `StateMessage` wherever their
  subject appears; never draw a second version.
- Give every unlabelled control a tooltip, and handle loading, empty,
  stale, error and unavailable on every screen that shows data. Register a
  new screen, with fixture data for each state, in
  `app/test/support/screens.dart`.
- If the kit lacks a piece, extend the design system first (its §10): the
  document, the kit, the gallery and the goldens together. Never a one-off
  in a screen.
- Run `dart format lib test` in `app/` before you commit a Dart change, generated files and tests
  included. CI runs the same command and fails when it would change anything.

These tests hold the line, in `app/test/` (`cd app && flutter test`):
`design_rules_test.dart`, `tooltips_test.dart`, `states_test.dart`,
`overflow_test.dart`, `gallery_test.dart`, `contrast_test.dart`,
`fonts_test.dart`, `boundary_test.dart` and one `kit/<component>_test.dart`
per component. The gallery goldens are pinned to Linux — the host CI's `app`
job runs on (`ubuntu-latest`) — because the test engine rasterizes the bundled
Geist fonts through the host's text stack and macOS gives different pixels;
elsewhere the golden tests are skipped and say why. Each gallery section has
its own light and dark picture under `app/test/goldens/gallery/`; regenerate on
Linux with `flutter test --update-goldens test/gallery_test.dart`. As with
`TestWebIsStdlibOnly`, a failure is fixed by using the kit or extending the
system, never by an exception in the test.

## Config

Merged in order, later wins:

1. Built-in defaults (`config.Default()`)
2. `~/.config/marshal/config.toml`
3. `.marshal/config.toml` (project-local)

`[providers]` and `[models]` (the flat slots and `[models.overrides]`) are
**user-global only**. Project configs never carry them; every editing surface
saves them to the user config, and a trusted project file that still has them
is hoisted on load (a conflicting entry stays project-local with a deprecation
diagnostic). A config file written before direct models still carries
`[profile]`, `[agent_profiles]` and `[models.presets]`; those are read-only
migration sources, folded onto the slots at load and never written back. `[external_agents]` is
user-global only too: a project file's table is ignored, not hoisted — it stays
on disk, with a diagnostic, because a repository must not choose a program that
runs on the user's machine (`docs/external-agents/`).

`MARSHAL_CONFIG_DIR` / `XDG_CONFIG_HOME` relocate the config dir;
`MARSHAL_DATA_DIR` / `XDG_DATA_HOME` relocate the data dir (trust store, model
cache, logs). Project-scoped state anchors at the **git repository root**, not
the launch directory, so launching from a subdirectory lands in the same
project.

## Testing notes

- Most packages need cgo, so run the suite with a C toolchain available.
- `launch.Run()` takes functional options (`internal/launch/launch.go`) so tests
  inject fakes instead of starting a real TUI: `launch.WithProgramRunner`, and
  `launch.WithApp` wrapping `app`'s runtime options (`WithConfigLoader`,
  `WithNow`, and ten others). `internal/launch/launch_test.go` uses this pattern
  exclusively; prefer it over driving a real program.
- `internal/testenv.Run(m)` is the package entry point: it points `HOME`,
  `USERPROFILE`, the Marshal/XDG config and data dirs and the provider API-key
  variables at a temporary directory, and restores them on return. Use it in
  `TestMain` instead of `os.Exit(m.Run())`. `SanitizeXDG` still exists for
  tests that only need the path overrides blanked. Any new test that injects a
  temp home into config resolution must live in a package that calls one of
  them, or GitHub runners will silently redirect it.
- Tests that need a specific context window must inject it through the
  production path (a scripted `routing.RouteResolver`); `RunTask` overwrites
  the window from the resolved route.

### Test isolation and credentials

The default suite must not read the developer's config, credentials or running
services. `docs/test-isolation/feature-spec.md` is the contract; these are the
seams that implement it.

- **Isolate the environment.** `testenv.Run` in `TestMain` covers the package
  default. Tests that assert database, logging or unrelated runtime behavior
  pass explicit fixtures (`WithWorkingDir`, `WithHomeDir`, `WithConfigLoader`)
  rather than relying on the ambient environment. A TUI test that checks a
  config file the seam writes must set `service.Deps.HomeDir` or
  `UserConfigPath` too: the TUI's own `WithHomeDir` does not reach the session.
- **Inject auth explicitly.** `provider.AuthResolver` is the credential/OAuth
  dependency. `app.WithAuthResolver` pins it for a runtime; it reaches provider
  construction, the OAuth refresh workers, the MCP managers, and the session's
  service, which builds the probes and sign-ins the TUI asks for.
  `provider.NewAuthResolver(open)` builds an isolated one
  over in-memory stores. An explicitly nil resolver is rejected; an *omitted*
  one in the internal builders fails closed rather than selecting the real
  keychain, so a missed thread surfaces as a test failure.
- **Never mutate a package-global factory** for a path that can run
  concurrently — pass the dependency instead. `mcp.WithCredentialFactory` and
  `acp.CommandRuntime.OpenStore` are the instance-scoped forms.
- **Own your endpoints.** Networked tests use `httptest` servers or in-process
  transports. A loopback service the developer happens to be running is not a
  fixture, and a real-shaped URL in a construction-only fixture must never be
  requested.
- **Live tests are opt-in and explicit.** `MARSHAL_CREDENTIALS_LIVE_TEST=1`
  (exactly `1`) enables the real keyring round trip in
  `internal/credentials`; it uses a dedicated service and key and cleans up
  only its own entry. Provider integration tests carry the `integration` build
  tag and are excluded from ordinary builds. Do not enable either to make a
  unit test pass.
- CI runs the Go suite (excluding named laptop latency budgets), scripted
  usability, and web UI tests and build on pull requests and main. Tag releases run the same checks before creating a
  draft. See `docs/testing-ci-audit.md` for local commands and tradeoffs.

## Specs and plans

Feature design docs and phase specs live in the public tree under
`docs/<feature>/` (for example `docs/single-stack/` and `docs/web-studio/`).
Commit them with the work they describe and keep them current when decisions
change — reviewers should not flag them as violations.

Historical specs, scratch execution plans, and drafts that are not meant to be
published go in `.docs-archive/` (gitignored).

When asked to review code or completed work in this repository, dispatch a
reviewer subagent with `agent.run` instead of reviewing inline, unless the
change is trivially small. `.marshal/skills/marshal-reviewing-work.md` is the
procedure for it: one reviewer per area with disjoint paths, then a visual
pass over the PNGs `scripts/ui-shots.sh` renders. Subagents cannot see images,
so the lead does that lane. The procedure is for a review a person asks for: a
factory reviewer follows its own review prompt instead.
