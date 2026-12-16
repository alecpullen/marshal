# Marshal

**A local-friendly coding agent that lives in your terminal — and, when you
want it, in your browser.**

Marshal reads your repository, edits files, runs commands and tests, and
remembers what it learned. It is built for models running on your own machine,
and treats hosted providers as something you opt into rather than something
you must sign up for.

> **Status: alpha (v0.0.4-alpha).** Usable day to day, but interfaces, config
> keys, and on-disk formats may change without a migration path before 0.1.0.

![The Marshal TUI explaining a small Go project, with a background test job and a subagent in the framed tray above the input](docs/ui/tui-session.svg)

---

## Why Marshal

Most coding agents assume a hosted model, a flat permission model, and a single
session. Marshal was built the other way around, and four things fall out of
that:

- **Local models are first-class.** The default config ships no providers at
  all. Point Marshal at Ollama, LM Studio, llama.cpp or vLLM and you have a
  fully offline agent. Hosted providers are opt-in, not the baseline.
- **Every shell command is classified before it runs.** Marshal labels the
  risk, shows you why, and asks. Approved commands run under a sandbox by
  default. You choose how much friction you want, per session.
- **Project knowledge lives where you can read it.** Durable guidance goes in
  your repo's AGENTS.md. Memories you confirm or promote (in the web memory
  library) come back automatically in later sessions; nothing is learned
  behind your back.
- **It is a server as well as a CLI.** `webbridge` hosts many agents across
  many projects in one browser UI, with worktree isolation, an egress proxy,
  and automations that watch your repos.

## Install

```bash
# macOS
brew install alecpullen/tap/marshal

# Linux, or macOS without Homebrew
curl -fsSL https://raw.githubusercontent.com/alecpullen/marshal/main/scripts/install.sh | sh
```

Both install `marshal` and `webbridge` and run `marshal daemon install`,
which starts the background daemon. Add `--no-daemon` to install only the
binaries, and `--uninstall` to remove them (your data is kept).

## Quickstart

```bash
# Build from source (Go 1.26+ and a C toolchain)
CGO_ENABLED=1 go build ./cmd/marshal
```

Run `marshal` and the first launch walks you through connecting a provider.
Nothing is configured for you — Marshal has no built-in accounts and phones
home to nothing.

Marshal starts in **Act** mode: the agent can read, search and make routine
workspace changes, and every destructive or publishing action still asks for
approval. `/ask` makes it read-only, and `/auto` preauthorizes destructive
workspace commands. Local endpoints connect without ceremony; a non-local base
URL asks you to enable remote providers first.

```bash
marshal              # start the TUI
marshal --version    # build info
marshal acp          # headless ACP server over stdio
```

## Connect a model

The connect flow covers local and hosted providers alike:

| Local | Hosted |
|---|---|
| Ollama, LM Studio, llama.cpp, vLLM | OpenRouter, Anthropic, OpenAI, Google Gemini, DeepSeek, Groq, Mistral, Together, Fireworks, xAI, Cerebras, Kimi, OpenCode Zen, OpenAI (ChatGPT subscription) |

Any OpenAI-compatible endpoint works too — the "Custom" template takes a base
URL and nothing else.

Config merges in order, later wins: built-in defaults → `~/.config/marshal/config.toml`
→ `.marshal/config.toml` (per-project). Providers and model presets are
user-global only; a project config that carries them is hoisted into your user
config on load.

```toml
[providers.ollama]
type = "ollama"                          # native API; "openai_compatible" also works
base_url = "http://localhost:11434"

[models.presets.coder]
provider = "ollama"
model = "qwen2.5-coder:14b"
context_window = 32768
local_only = true          # required for a localhost endpoint; see note below

[profile]
default = "coder"
```

> **`local_only` is not optional for a local preset.** Remote providers are
> gated off by default, and that gate keys on this flag rather than on the
> base URL. Omit it and marshal reports `remote provider blocked` for your own
> machine. (Presets created through `/connect` set it for you.)

Different roles can use different models — a small local model for search and
summarisation, a frontier model for patches. See `/profiles` and `/agents`.

## What it does

### Repository intelligence

Marshal indexes your repository into SQLite: file hashes and languages, then
symbols, then optionally embeddings. Symbol extraction uses a language server
when one is found on your `PATH`, and falls back to tree-sitter grammars (Go,
TypeScript/JavaScript, Python, Rust) when it is not. From that index come the
repo map, per-file summaries, and the `symbols` and `codebase_search` tools.
`symbols` answers `find`, `definition`, `references` and `hover` through the
language server, querying at the identifier's real position, and falls back to
the index with a note when no server is available. After each edit the tool
result reports the errors that edit caused, in any file.

### Context that fits the window

The context pack builder assembles prompt context against a token budget.
Inspect usage at `/context`, and the exact request last sent to the model at
`/context request`. Long sessions can roll over instead of dying — `rollover`
summarises and archives older generations, and `/history` searches them. It is
on by default for local models with a small context window, and available to
enable explicitly for any other route.

### Knowledge and memory

Marshal injects only curated memories: ones confirmed in `/memory` or the web
memory library, or promoted to workspace or global scope. It no longer runs a
background knowledge pass. Put standing project guidance in AGENTS.md.

### Safe, sandboxed tools

Shell commands are classified, labelled with a risk level, and approval-gated.
Three sandbox backends: `restricted` (the default — environment filtering,
working-directory confinement, and process-group kill on timeout), `container`
(per-command container execution, the only backend that isolates the network),
and `passthrough`. Resource caps on memory, CPU, file size and process count
are deliberately opt-in — a cap that kills legitimate builds just teaches
people to disable the sandbox.

Guardrails fail closed. `mkfs`, `shutdown`, `reboot` and recursive deletes of
the filesystem root or home are denied outright. Destructive workspace
operations require exact approval (or Auto), and a destructive operation
outside the workspace and its scratch space additionally requires System. The
scratch space is the session's own temporary directory — not the host's shared
`/tmp` — and, from inside a worktree, Marshal's worktree area: ordinary staging
space, not privileged space. The home directory, the checkout of an active
worktree and any root declared read-only are never part of it, and a child
agent inherits none of it. `git push` sits behind its own non-bypassable floor.

### Two modes, plus Auto

| Mode | Behaviour |
|---|---|
| **Ask** | Read-only; the agent investigates and discusses without admitting new mutations |
| **Act** | Carries out the request; destructive and publishing actions still ask for approval |
| **Act + Auto** | Preauthorizes destructive workspace commands; publishing, environment changes and uncertainty still ask |

`/ask` and `/act` switch modes, `/auto` toggles the Auto modifier, and `/mode`
picks either mode. Planning is a skill workflow, not a separate mode. `/system`
grants a separate modifier — full-filesystem read/write for the file tools —
without changing mode friction.

### Review and shipping

`/review` dispatches a reviewer subagent over the working tree, a `--base` ref,
or an explicit range. Work can be isolated per session in a git worktree
(`workspace.worktree`), then verified, committed and merged
(`workspace.finish`). Snapshots are git-backed, and `/undo` and `/redo` use
them to restore the working tree to a known point; `/rollback` reverts the
last patch from an in-session backup.

### Multi-agent work

`/swarm <goal>` runs a planner → parallel repo scouts → repeated implementer
and tester rounds → reviewer pipeline with budget caps. `/sdd` is the more
elaborate path: Marshal authors an executable plan from a goal, you review it,
and it then executes task-by-task with implementer and reviewer subagents, a
build-and-test gate, and controller-owned commits and fix rounds.

### Skills and plugins

Skills are loadable instruction sets — the agent can reach for one mid-session
when it matches the task. Eleven ship built in, covering brainstorming, plan
authoring, execution, debugging, TDD and verification. Plugins extend Marshal
with MCP servers and hooks; `/plugins` and `/mcp` manage them, and MCP servers
configured with `auth = "oauth"` get a browser login flow.

### The TUI

Marshal's terminal UI is a single-column stack designed for terminals covering
half a screen or less. The transcript reads as beats: each tool call hangs off
the narration that explains it, as one row naming what it did and what came of
it, and the beat that starts a todo carries its number. Nothing folds: `Enter`
or a click opens a row, `Ctrl+G` opens everything, and a keyboard browse mode
(`Esc`) and a full inspector (`i`) give detail on demand.

The step in progress streams at the end of the transcript. A tray above the
input pins everything running in the background (subagents, jobs, downloads and
tests with their progress bars), the work that finished until your next prompt,
and the plan. The tray, any docked panel, the input and the status line are
drawn as one framed outline: prompts are coloured sections of it (an approval
or the access panel amber, a question violet), the status line closes its
bottom edge, and a subagent you drill into is framed in coral. The status line
shows the turn's clock. `/work` lists all work.

During a normal conversation turn, `Enter` queues steering and `Alt+Enter`
sends it now. Send now interrupts the current operation: it stops attached
foreground commands, ends waits without stopping their targets, and cancels
unanswered prompts without granting permission. Background jobs and independent
subagents continue. Use `/send-now` as the command alternative. SDD/swarm
controller steering is not supported.

Ownership is visible: each step shows who did it — orchestrator, a named
subagent, or a pipeline role — and approvals show the requesting step's
narration as their reason.

### Web Studio

`webbridge` turns Marshal into a self-hosted studio: one place to run many
agents across many projects and repos.

```bash
webbridge --project /path/to/repo --web-listen 127.0.0.1:7700
```

![The Web Studio fleet dashboard](docs/ui/web-fleet.png)

It supervises one `marshal acp` child per agent and serves the Studio. Both
clients render the same turn → task → step → tool-call hierarchy, because the
agent serves that model over ACP and each client draws it its own way. The
browser side adds what a terminal cannot do well:

- **Fleet view** — an inbox of agents that need you, are ready to ship, or are
  running, plus a live wall.
- **Review and ship** — diffs by step, commit → verify → push → PR.
- **Workspaces** — reusable, versioned bundles of toolchains, mounts, secrets,
  network rules and a setup script, for containerized agents.
- **Egress proxy** — one shared proxy enforces per-agent network policy,
  injects credentials the agent never sees, and logs every connection.
- **Automations** — a PR review bot, a CI fixer, recipe-driven runs on cron
  schedules, and watch monitors.
- **Terminal and preview** — typing in a terminal pauses the agent; handing
  control back resumes it.

The whole `web/` tree is Go standard library only by design — it shares no code
with the agent, only a JSON contract over ACP. The Studio's files are served
from `share/marshal/studio` beside the binary, not embedded, and TLS belongs to
the proxy in front of the daemon.

### Persistent sessions

Everything lands in SQLite: projects, sessions, messages, tool calls, steps,
memories and file summaries. `/sessions` resumes a past session, `/timeline`
navigates turns, branches and restore points, `/rewind` branches the
conversation from an earlier point, and `/export` writes a self-contained HTML
transcript.

### ACP headless mode

`marshal acp` speaks ACP v1 over stdio (or a Unix socket) — the integration
point for editors, IDEs, and the Web Studio bridge.

## Slash commands

| | |
|---|---|
| **Session** | `/new` `/save` `/sessions` `/resume` `/rename` `/export` `/quit` |
| **Model & routing** | `/connect` `/models` `/options` `/profiles` `/route` `/agents` |
| **Config** | `/settings` `/set` `/config` `/doctor` `/trust` |
| **Modes** | `/ask` `/act` `/auto` `/mode` `/system` |
| **Plans & multi-agent** | `/swarm` `/sdd` `/run` `/review` |
| **Changes & history** | `/diff` `/undo` `/redo` `/rollback` `/rewind` `/branches` `/timeline` `/history` `/postmortem` |
| **Knowledge & tools** | `/memory` `/skills` `/plugins` `/mcp` `/tools` `/context` `/worktrees` `/log` |
| **Other** | `/help` `/stop` `/clear` |

## Design principles

- **Local-friendly** — works offline with Ollama, LM Studio or llama.cpp, and
  never blocks remote providers when you want them.
- **Provider-flexible** — swap providers or model presets without rewriting
  workflows; the model layer is swappable without TUI changes.
- **Tool-safe** — shell execution is classified and approval-gated by default.
- **Transparent** — the status line and transcript show active model, route,
  context usage and tool progress at all times.

The TUI's job is rendering and input. Routing, policy and prompt construction
belong to the layers underneath it, which is what lets the Web Studio client
drive the same agent without the terminal.

## Development

Requires Go 1.26+ and a C toolchain — tree-sitter needs cgo.

```bash
CGO_ENABLED=1 go build ./cmd/marshal   # build
go run ./cmd/marshal                   # run
go test ./...                          # all Go tests (cached when unchanged)
go test -short ./internal/app/tui       # faster TUI feedback; reduced coverage
gofmt -w .                             # format
go vet ./...                           # vet
```

The Studio is the Flutter app in `app/`. The bridge binary serves it from
`share/marshal/studio`, found beside or above `webbridge`, or from
`--studio-dir`; it is a directory of files, not an embed, so rebuilding the
Studio needs no relink. A checkout builds it there with `flutter build web --wasm --web-content-hash
--base-href / --no-web-resources-cdn --output ../share/marshal/studio` from
`app/`, and `scripts/dev-daemon.sh --studio` does exactly that before its Go
build. Releases, Homebrew, `install.sh` and the app bundles ship those files; a
daemon without them serves a page saying where it looked. F8's cutover retired
the Svelte Studio and its Node toolchain.

```bash
go test ./test/usability/... -run TestScripted -v   # synthetic-user scenarios
```

To run the local daemon and the Web Studio it serves from a working tree —
rebuilt and restarted on your own commits instead of a release — use
`scripts/dev-daemon.sh`, with `--studio` for the Studio; see
[docs/dev-loop.md](docs/dev-loop.md) for setup, the daily loop, and the agent
image it needs.

Architecture, the package map, and the data flow of a single turn live in
[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

How skills are discovered, ranked and preferred: [docs/skills.md](docs/skills.md).

## Requirements

- Go 1.26+ (building from source)
- A C toolchain: `gcc`, `clang`, or Xcode CLT on macOS
- Linux or macOS. Windows is not supported.

## Project status

Marshal is in **alpha**. The agent loop, repository intelligence, tool safety,
swarm and SDD pipelines, the MCP/plugin ecosystem, sandboxed execution, the
single-stack TUI and the Web Studio are all implemented and working. Expect
rough edges, and expect breaking changes to config keys and on-disk formats
before 0.1.0. See [CHANGELOG.md](CHANGELOG.md) for what landed.

## Releasing

GoReleaser builds the Linux and macOS archives with cgo enabled, running inside
the `goreleaser-cross` image. The workflow currently ships binaries only —
container image builds are configured but skipped until registry publishing is
wired up.

1. Move the `Unreleased` section of [CHANGELOG.md](CHANGELOG.md) under the new
   version heading and commit it.
2. Tag and push:

```bash
git tag -a v0.0.4-alpha -m "Release v0.0.4-alpha"
git push origin v0.0.4-alpha
```

Pull requests and main run Go, scripted usability, and web UI checks. Tagged
releases run the same checks before building binaries, creating a draft release
and attaching archives and checksums. See [the testing audit](docs/testing-ci-audit.md)
for local test choices and CI details. Review the draft, then publish. Release notes
are curated in `CHANGELOG.md`; GoReleaser's generated changelog is disabled
deliberately, since the commit log is too granular to be useful.

## License

MIT
