# Architecture

Marshal is a terminal-native coding agent built in Go. It wires together a Bubble Tea TUI, an agent loop, a provider-flexible LLM layer, safe native tools, repository intelligence, and SQLite persistence.

## High-level flow

1. `cmd/marshal/main.go` calls `internal/launch.Run()`.
2. `launch.Run()` builds an `app.Embedded` (which loads merged config and builds the runtimes), serves each runtime with the ACP agent host on an in-memory pipe, and runs the TUI over the client.
3. The TUI (`internal/app/tui/`) collects input and dispatches it to the agent runtime.
4. The agent (`internal/agent/`) runs a loop: build prompt → call LLM → parse tool calls → execute tools → render results.
5. Tools (`internal/tools/`) operate on the working tree under policy and approval.
6. State and history are persisted in SQLite (`internal/db/`).

## Project identity and config layers

Marshal anchors everything project-scoped at the **git repository root**,
not the launch directory. `resolveWorkingDir` (internal/app) walks up from
the working directory with `repo.FindRoot` until it finds a `.git` entry;
non-git directories are used as-is. The resolved root decides where
`.marshal/` lives, which session database opens (`db.Path` re-derives the
same root, so a subdirectory launch shares one project), and which
project config loads. Launching from a subdirectory therefore lands in
the same project — same config, database, and history — as launching
from the root.

**Trust key.** Trust records are keyed by `trust.Canonicalize(workingDir)`:
the symlink-resolved absolute path of the repository root. This makes
symlinked checkouts and macOS `/var` vs `/private/var` one identity, so a
record written by one launch style is found by every other. The record
also stores the SHA-256 hash of `.marshal/config.toml` at trust time;
`trust.Evaluate` revalidates it on every launch and re-prompts when the
file changed outside a trusted session. Interactive project-config saves
(`/settings`, `/set`, `/agents`) advance the stored hash via
`RefreshConfigHash`, so a user's own edit does not force a re-prompt. A
daemon session records a permanent trust exactly as embedded mode does, and
applies it to the running session without a restart.

**Committable project config.** `.marshal/config.toml` is a shared,
often-committed file: it travels with the clone so commands, diagnostics,
and sandbox policy reproduce on other machines, gated by the trust hash
above. Three mechanisms keep machine-local state out of it:

- Providers and model configuration are user-global only. `[providers]` and
  `[models]` (the flat slots and the sparse `[models.overrides]` table) live
  exclusively in the user config
  (`~/.config/marshal/config.toml`, mode 0600) — `SaveProjectConfig` never
  writes them, and every editing surface (connect, `/settings`, `/options`,
  `/models`, the `config.providers.*`/`config.models.*` tools) saves them
  globally. A model is named directly as `<provider>/<model>`; nothing has to
  be registered first. On load, a trusted project file that still carries either
  section is hoisted into the user config and stripped; an entry that
  conflicts with an existing user-global one is kept project-local with a
  deprecation diagnostic rather than overwriting user state.
- `SaveProjectConfig` is layer-aware. It receives the load-time
  `config.Layers` snapshot and drops any section whose merged value equals
  the user-layer value, so user-global profiles and settings are never
  baked into the project file. Callers without a snapshot (zero `Layers`)
  keep the historical write-everything behaviour.
- A generated `.marshal/.gitignore` excludes machine-local state
  (`marshal.db`, logs, tool results, pipeline scratch) even when the
  config itself is committed. The top-level `.gitignore` is only appended
  while no project config exists.

**Environment overrides.** `MARSHAL_CONFIG_DIR` (or
`$XDG_CONFIG_HOME/marshal`) relocates the user config directory;
`MARSHAL_DATA_DIR` (or `$XDG_DATA_HOME/marshal`) relocates the data
directory holding the trust store, model cache, and logs. Defaults remain
`~/.config/marshal` and `~/.local/share/marshal`. `MARSHAL_STATE_TAIL=messages`
sends the per-request working-state tail as its own messages instead of folding
it into the last tool result (see `docs/prompt-caching/design.md`).

## SDD plan workflow

Feature exploration may use the normal brainstorming workflow. An approved
design can become a Marshal executable plan through `/sdd new <goal>` or
`/sdd new --from-last-plan`. Marshal writes the candidate under the effective
`sdd.plans_dir`, inspects it before execution, and requires review before
`/sdd` starts. Executable blocks use adaptive execution by default; prose-only
plans retain the legacy agent strategy.

## Key layers

| Layer | Packages | Responsibility |
|-------|----------|----------------|
| Entrypoint | `cmd/marshal/`, `internal/launch/`, `internal/fleetprofile/` | Thin main that delegates to `internal/launch`, embedded mode's composition root: the run loop, the agent host on a pipe, and the TUI over its client. `marshal daemon` installs and drives the user's local daemon through `internal/daemon`. `marshal fleet` runs the fleet screen on that local daemon, and `marshal fleet --host NAME` runs it on another machine's daemon, reached over SSH (one-daemon D6–D9). `internal/fleetprofile` owns `fleet.toml`: the hosts it names, each `ssh` destination with its optional `marshal` path and `notify`, and `[local] notify`. |
| App shell | `internal/app/`, `internal/app/session/` | Dependency wiring, config, logging, shared session state: `app.Embedded` owns the runtimes and the host registry, and `(*Runtime).ServiceDeps` builds what the client seam's service needs. It imports no TUI. |
| Credentials | `internal/credentials/`, `internal/credentials/keyfile/`, `internal/credentials/signins/` | `credentials` is the OS-keychain store; `keyfile` is a `credentials.Store` in one private `0600` JSON file in a `0700` directory (refusing a file or directory other users can read), used by external agents' keys and subscription sign-ins; `signins` is the store a subscription's OAuth engine uses: the OS keyring when it reliably saves and reads back within the wait, or a private file on Linux, chosen by `[credentials] sign_ins` (`auto`, `keychain`, `file`), with one renewal lock file per sign-in so processes never spend the same refresh token twice. |
| TUI | `internal/app/tui/` | Bubble Tea model, panels, settings, chrome, themes, help footer. |
| Client seam | `internal/acpwire/`, `internal/acpclient/`, `internal/acp/service/`, `internal/acpclient/rpc/` | The TUI's only path to the agent side: the wire types and error codes, the `Host` and `Session` interfaces, their implementation in `internal/acp/service/`, and `rpc`, the JSON-RPC client the TUI runs on; `internal/acp/acptest` is the test agent. A session's turns are filled for it by `service.Runner`, whose only required method is `Run(ctx, goal)`: `internal/agent`'s loop, or `internal/extagent`'s engine when the session runs on an external agent. `TestTUIStaysOnTheClientSeam` enforces it with no allowlist. `acpclient.Fleet` and `internal/fleetclient` are the fleet screen's read of a bridge: one consistent state, kept live from the fleet stream. |
| Agent | `internal/agent/`, `internal/agent/swarm/` | Single-agent loop and multi-agent swarm orchestration. `agent.run` dispatch (`internal/agent/subagent_workspace.go`) allocates one owned workspace per logical call before any provider work: isolated by default (the child's own branch and worktree from the parent's committed HEAD, which the child commits to) or explicit `"workspace": "shared"` (the captured parent checkout, which the parent commits). The receipt, card and completion report name one task key, mode, root, branch, starting commit and integration target; integrating a retained candidate is the parent's explicit git step, taken with `agent.integrate` (exact candidate, `--no-ff`) or abandoned with `agent.discard` (`internal/agent/subagent_lifecycle.go`). Those receipts and the subagent card carry the same typed lifecycle evidence — task key, candidate, execution, integration and cleanup states — so a client reads them without parsing prose. Report synthesis (`internal/agent/report_synth.go`) transcribes a finished factory turn into one JSON report through the role's strict schema: a reviewer's report counts its standing findings by severity before it lists them and is refused when the list is short of them, and an empty list the review's own words contradict is asked about once (`internal/agent/report_findings.go`). |
| External agents | `internal/extagent/` | A second `service.Runner`: a session's turns run on an external ACP agent (`claude-agent-acp`, Antigravity's `agy`, Gemini CLI, OpenCode, any command). `process.go` starts the program in the active root with the environment D7 chooses, `conn.go` speaks ACP v1 to it, `transcript.go` writes its updates into `session.State` as `ext.<kind>` rows, and `permit.go` answers its permission requests and questions from the session's policy and the user. `folder.go` prepares an agent's own folder and strict settings (Antigravity). `limits.go` holds a thread's session to Marshal's own tools over one MCP server, sent on each `session/new` and `session/load`. A project is allowed with `marshal agents allow` (`internal/trust/agents.go`). Design: [`docs/external-agents/`](external-agents/README.md). |
| Thread tool server | `internal/toolserver/` | Serves one `registry.Registry`'s tools over MCP to one local program on a private unix socket: `tools/list`, `tools/call`, `ping`, at most eight calls at once, cancelled when the client disconnects. `cmd/marshal/mcp.go`'s `--thread-socket` relays stdio to it. A thread's runtime starts one over its current registry and gives the agent `marshal mcp --thread-socket <path>` as its only server. |
| Agent registry | `internal/agentregistry/` | The ACP registry: `registry.go` fetches `https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json` only when a person asks and caches it in `<data dir>/agents/registry.json`, `platform.go` says whether an entry can be installed on this machine and why not, `install.go` and `download.go` take one confirmed version through an exclusive lock and a `.staging` directory, `unpack.go` writes it through one `os.Root`, and `versions.go` finds, checks, rolls back to and removes installed versions. An install lives in `<data dir>/agents/<id>/<version>/`, recorded by `marshal-install.json`. The Claude entry, and any archive carrying its own `claude`, are refused (D8). Methods: `internal/acp/agent_registry.go`; routes: `web/bridge/externalagents.go`. Design: [`docs/external-agents/`](external-agents/README.md). |
| Pipeline | `internal/pipeline/` | Plan execution with implementer/reviewer subagents. |
| LLM | `internal/llm/`, `internal/llm/routing/` | Provider abstraction, direct model slots, role-based routing. Assistant messages carry provider-bound reasoning (`schema.ChatMessage.Reasoning`) that each adapter replays in its own wire format. |
| Tools | `internal/tools/registry/`, `internal/tools/native/`, `internal/tools/patch/`, `internal/tools/policy/`, `internal/tools/mcp/` | Tool registration, file/search/shell/git tools, patch apply, risk policy, MCP clients. The model-facing surface is documented family-by-family in [`docs/tools/`](tools/README.md). |
| Capture | `internal/capture/` | Display-session detection and the helper-command backends behind `image.capture`: `swaymsg`+`grim` on sway, `hyprctl`+`grim` on Hyprland, `screencapture` on macOS, where refused Screen Recording maps to `ErrPermission`. |
| Repo intelligence | `internal/repo/`, `internal/index/`, `internal/retrieval/`, `internal/lsp/` | Repo scanning, tree-sitter symbol extraction, embeddings, semantic retrieval, LSP integration. |
| Knowledge | `internal/contextpack/`, `internal/rollover/`, `internal/skills/`, `internal/agentskill/`, `internal/agentsetup/` | Curated memory injection, context budget, long-session rollover, skill-based instruction sets (`internal/skills/`, which ships the defaults in `builtin/`), `internal/agentskill/`: the marshal-factory skill an outside agent follows, embedded; nothing in Marshal loads it, and `internal/agentsetup/`: connects an outside agent to the factory: its client, its server entry and the marshal-factory skill. |
| Work projection | `internal/progress/`, `internal/viewmodel/` (work projection), `internal/app/runtime.go` | Bounded progress values and the conversation work projection: one pinned gutter-card surface over the existing command, watch and subagent owners, which stay the sole lifecycle owners. `internal/progress` owns decoding, display safety and estimation only; it never owns execution. |
| Persistence | `internal/db/`, `internal/snapshot/`, `internal/filetrack/`, `internal/subagentwork/` | SQLite schema, workspace snapshots, file access tracking, and the owner-scoped durable records of dispatched subagent workspaces (`subagentwork.Service` over the DB store adapter; one instance per conversation, borrowed by every config reload). |
| ACP | `internal/acp/` | Headless JSON-RPC server for editor/IDE integration. `--viewers` serves the daemon's concurrent marshal connections: stdio for the bridge's own connection, a unix socket for every attached client, over one project host. `project/hold` and `project/release` keep a project host open with no session, served on the bridge's own connection only, as P6's `project/state` and `project/note` are. `config/sign_in` runs a ChatGPT subscription's code sign-in: start answers with a code, status follows it, and cancel or sign_out ends it; an approved one leaves the provider configured (`internal/acp/signin.go`, `provider.AuthorizeCodexDevice`). |
| Web bridge | `web/bridge/`, `cmd/webbridge/` | Fleet control plane: supervises one `marshal acp` child per project, brokers approvals, serves the REST API and SSE streams, and drives per-agent worktree isolation, diff, merge and discard entirely over ACP. Each project's child is a `marshal acp --viewers` process on its own socket, started on the first attach and stopped 30s after its last session closes. A host agent and a project child serve ACP on a control socket of their own (`<state>/c/`), recorded privately in `<state>/agents/` with the process ID and an identity token, so a daemon that re-executes reattaches to the processes it left running instead of restarting them (`docs/daemon/durable-restart-drain.md`, *Agents that outlive the daemon process*); `[daemon] agent_transport = "pipe"` keeps the stdio pipes of before. It has one shape, the user's daemon (one-daemon D1): a user service on a unix socket, where an agent runs as a host process unless it has a workspace, which runs it in a container. `POST /api/projects/attach` upgrades a marshal client onto that project's child and relays its frames unchanged, and `POST /api/agents/{id}/attach`, which the socket alone serves, does the same onto one agent's session. Using a project's folder in a terminal lists it, unless a person removed it: a removed project stays off every list, with its finished work and threads, until it is added back, when it returns with the same id and settings (`docs/remove-project/`). Plain `marshal` prefers that daemon (P4 D5): `launch` probes it once, attaches over the relay and runs the TUI on the attached stream, so a session and its run outlive the terminal; the quit key and `/detach` leave them running and `marshal attach [id]` returns to them. A local answer alone is required, and anything else runs embedded, as `--embedded` always does. A daemon session on an untrusted project asks its attached client for the trust decision, as embedded mode asks its TUI, and applies the answer to the running session in place. `marshal daemon pin [dir]` keeps a project's child running with no session, with its index watched, until `marshal daemon unpin`. A fleet agent the local daemon starts on a local project runs on that project's child, beside the TUI's sessions; git-sourced, workspace and containerized agents keep a child each. `web/bridge/contract/` is the standard-library-only source for the fleet loop's wire types, and `app/lib/src/client/contract.g.dart` is generated from it. The bridge also computes the fleet's grouping and needs-you queue: `GET /api/inbox` answers them and the fleet stream's `inbox` delta carries them as they change, so the browser groups nothing itself. External agents are configured over `GET`/`PUT /api/external-agents`, `POST /api/external-agents/probe`, `PUT /api/external-agents/projects`, and `PUT`/`DELETE /api/external-agents/{name}/secrets/{variable}`; every one hangs off `/api/`, so `/mcp` never reaches one, and no route answers a secret's value back. A planning thread is an ordinary agent spawned with `plan`: it starts in Ask, in its own worktree when the project can have one, and carries the worktree's root and starting commit so its files are read from where they began. `POST /api/agents/{id}/plan/snapshots` freezes the plan its person edited with the files they selected (`web/bridge/plan_snapshot.go`), and `POST /api/agents/{id}/plan/snapshots/{snapshotId}/handoff` makes the factory draft — with no snapshot at all when no files were chosen, and refused at once, `plan_base_moved`, when the target branch has moved past the files' base. The records, snapshots and blobs of the planner this replaced stay under the state directory's `planners/`, and a prune keeps the working trees of those whose record does not say `ended`. |
| Web UI (the Studio) | `app/lib/src/{client,model,ui}/` | Flutter Studio: fleet dashboard, spawn composer, per-agent chat and diff, planning threads and their handoff, factory, runs, automations and settings. `client/` is the only code that opens a socket and `ui/` renders what `model/` holds; its web build is served by `webbridge` from `share/marshal/studio`. |

## Data flow of a single turn

```
User input
    ↓
TUI → session.State
    ↓
Agent loop builds context pack and prompt
    ↓
LLM layer routes to configured provider/model
    ↓
Streaming response parsed for text and tool calls
    ↓
Tool calls classified, approved, and executed
    ↓
Results streamed back to TUI transcript
    ↓
State persisted to SQLite
```

Send now is a runtime operation beneath the active conversation turn. Session
state owns ordered steering, operation identities, canonical human-request
settlement and receipts. The existing command service arbitrates interruption
against completion/detachment; it does not close future turn admission.
Complete tool results precede interruption context and steering in the
append-only model history. TUI and ACP use the same runtime facade; transports
do not implement process/policy control.

## Prompt layout and caching

Every request is laid out so that provider prompt caches can reuse
everything except what changed since the previous request:

```
[0] system prompt               stable within a session (rebuilt only when skills,
                                loaded tools or system access change; the agent
                                roster's discovered models are snapshotted per session)
[1] context pack (stable part)  curated memories, plan, pins
    skill bodies
    replayed history            ← CacheAnchor: end of the cross-turn stable region
    goal, then the turn's tool loop (append-only)
[n] working state (Volatile)    todos, semantic snippets, tool output; rebuilt
                                for every request, never stored
```

The working state is appended in `chatOnceAttempt`, the single dispatch
point. Everything up to the `CacheAnchor` opens the next turn's first
request unchanged (`TestCrossTurnStableRegionIsAppendOnly`; not on plan-first
turns: the refreshed plan rewrites the stable pack); within a turn
the prefix only grows (`TestPromptPrefixStableAcrossSteps`). Anthropic
places cache breakpoints on the tools, the system prompt, the anchor and
the last non-`Volatile` block. OpenAI and Codex requests carry a
session-derived `prompt_cache_key`. In native-tools mode, tools-disabled
calls (finalize, handoff summary, plan) keep the tool definitions with
`tool_choice: none`. On automatic-prefix providers they then share the
loop's whole prefix; on Anthropic, changing `tool_choice` invalidates the
cached messages, so they reuse the tools and system prompt only. A provider
that rejects `none` (or whose model calls a tool anyway) is switched to
tool-less calls for the session. Loading a deferred tool with `tools.select` costs
one cache miss, because tools head every provider's prefix. Design:
`docs/prompt-caching/design.md`, `docs/prompt-caching/followups-design.md`.

## Web UI dependency rules

- `web/bridge/` and `cmd/webbridge/` are pure Go, and the Studio is not
  embedded in them: the Go module graph does not depend on Node, and `go build
  ./cmd/webbridge` needs no Studio build. The one embed that stays is
  `web/bridge/status.go`'s `status_page.html`, the page the bridge answers with
  where the Studio build is missing.
- The Studio is the Flutter app in `app/`: `ui/` renders, `client/` is the only
  code that opens a socket, and `model/` holds the stores. `webbridge` serves
  its files from `share/marshal/studio`, found beside or above its binary, or
  from `--studio-dir`; the build is written there by `flutter build web --wasm --web-content-hash
  --base-href / --no-web-resources-cdn --output ../share/marshal/studio` from
  `app/`. Flutter's compiled entrypoints, fonts and other content-hashed assets
  are cacheable for a year. The bootstrap and local engine files revalidate on
  use, so browsers discover rebuilt files on the next visit. The directory is
  read on each request, so a rebuilt Studio needs no restart. Releases,
  Homebrew, `install.sh` and the app bundles ship it.
- There is no Svelte, TypeScript or Node in the repository: F8's cutover removed
  `web/ui/`, `tsgen` and the second client, and CI fails on a tracked
  `*.svelte` file or a Node project under `web/`.
- A daemon that finds no Studio files still serves its API: the Studio's routes
  answer 503 with a page naming every directory it looked in, and the one
  command that builds them (one-daemon D12). Nothing has to be rebuilt or
  restarted once they are there.

## Background command execution

`shell.run` (and every ordinary shell-capable tool) launches through the
**conversation-owned command service** (`internal/tools/native`'s `JobManager`,
built by `internal/app` and installed on the session with
`State.SetTurnStopService`). One service per conversation owns process
lifetime; the tool call only *waits* for it. Design:
`docs/background-execution/feature-spec.md`.

- **Wait-only arguments.** `timeout_seconds` bounds how long the call waits,
  never how long the command may run. Omitted or zero uses
  `tools.shell.foreground_wait_seconds` (default 10); a positive value is
  honoured exactly; a negative value is rejected before anything launches.
  Elapsed wall-clock time never terminates a process.
- **Attachment, not two implementations.** A foreground command that outlives
  its wait transitions to background attachment on the same process, PID and
  execution identity — no relaunch, no second approval, no working-directory
  change. `background: true` is the immediate-return form of the same launch.
- **Deprecated config key.** `tools.shell.default_timeout_seconds` still loads
  and saves for compatibility but drives nothing: it cannot override the
  foreground wait and is not an editable `/settings` row.
- **Broadened capacity.** `tools.shell.max_background_jobs` now means max
  concurrent *running commands*, counting foreground-attached and detached
  alike (`/settings` labels it `Max running commands`). Capacity is reserved at
  admission, so a handoff never needs a new slot and a lowered limit never
  evicts a running command.
- **Stop ownership.** An explicit stop names a *group*: an
  `agent`/TUI/ACP parent operation registers one with
  `State.BeginTurnStop`, and every command it launches records that turn as its
  `TurnID`. Stopping it is `State.RequestTurnStop(cause)`, which asks the
  service to stop the still-attached commands **before** the agent's waits and
  provider calls are cancelled. A command that already detached is
  conversation-owned and survives. Ordinary cleanup
  (`State.EndTurnStop(token)`) only unregisters, and only its own token.
  ACP applies the same rules headlessly: `session/cancel` stops the turn
  (`turn stop requested`), close/close-all/replacement stop the conversation
  (`conversation ended`), a request deadline ends only the wait, and no headless
  path consults a prompt.
- **Evidence.** The service writes a versioned `registry.CommandExecution`
  record into the tool notice: execution identity, conversation/actor/turn/call,
  cwd and config generation, PID, state vs attachment, effective wait, detach
  reason, accepted stop cause, optional exit code (nil means never observed —
  never success) and truncation. Detached completions are stored as
  `session.JobExit` records and persisted before their completion is announced,
  so a resume shows the outcome rather than a card that runs forever; a job
  whose owner is gone is shown *lost*, not running or completed. The record
  reaches clients through the ACP stack-detail (`CallDetail.execution`) and wire
  (`WireJob`) projections, and the postmortem report's additive
  `execution_evidence` section.
- **Exit phases.** Ending a conversation is a state machine on the session
  (`ExitPhase`: `open` → `stopping_work` → `postmortem` → `closing` →
  `closed`) with the runtime exposing `ActiveWork()`, `AcceptEnd`,
  `WaitForEnd` and `EndPhase()`. Accepting an end freezes ordinary admission at
  the work gate and the command service, then stops and joins exactly the
  membership the user was shown while the database is still open. Stopping work
  and tearing down infrastructure are separate steps, so the optional
  postmortem pass can still run — and it cannot reopen ordinary work. The
  noninteractive path (`Runtime.Quiesce`/`Close`) runs the same stop/join pass
  with `RequireDisplayed:false`, so a headless shutdown prompts nobody.

## Reviewer throwaway sandbox

A factory reviewer runs in Ask with the verify grant. A shell command Marshal
cannot admit — one it cannot analyse, or one that writes, deletes or restores
files — runs in a throwaway sandbox instead of being refused (B1,
`docs/reviewer-sandbox/feature-spec.md`).

- **The sandbox.** The restricted runner runs bubblewrap (Linux, version 0.11
  or newer) with a read-only root, a throwaway overlay over the checkout and
  the home folder, and a private network, PID and IPC namespace. Changes to
  the checkout and home are discarded; the session's scratch folders (and
  `.marshal/ui-shots` when the repository ignores it) are bound through.
  Marshal's data/config folders, SSH, GnuPG and GitHub credentials, keyrings
  and every existing local socket are hidden.
- **Never faked.** Whether bubblewrap can contain is tried once on the
  workspace and remembered for the life of the runner. Off Linux, or without
  bubblewrap, today's verify refusals stand, and a command meant for the
  sandbox answers `ErrCannotContain` rather than running outside it. Publishing,
  environment changes, `sudo`, catastrophe and deny/confirm rules are never
  contained.
- **What the reader sees.** A contained result and a settled background job
  say they ran in a throwaway sandbox with no network and discarded changes.
  The verify prompt tells the reviewer that, so it combines work that must
  happen together into one command.
- **Packages and external agents.** The factory writes the newest implementer's
  checkout path of the same approval into `marshal-packages` in the reviewer
  checkout's git directory; the sandbox mounts its installed `node_modules`
  when the lockfiles match. An external agent or a workspace agent is skipped:
  external agents run their own commands and are unchanged (B8, B9).

## Design principles

- **Local-friendly** — defaults assume no built-in providers; remote providers are opt-in.
- **Provider-flexible** — the LLM layer is swappable without TUI changes.
- **Tool-safe** — shell execution is risk-classified and approval-gated.
- **Transparent** — status bar and transcript show active model, route, context usage, and tool progress.
