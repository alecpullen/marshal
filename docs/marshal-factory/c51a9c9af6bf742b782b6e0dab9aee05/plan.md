# Antigravity 3: threads, with only Marshal's tools

**Goal:** a thread can run on Antigravity, held to Marshal's tools.
**Spec:** `docs/antigravity/feature-spec.md` (G6)
**Factory key:** `antigravity-3`
**Needs:** `antigravity-1`
**Base commit:** `2d04e33421684b8edfade051af81250da264e698`
**Non-goals:** any change to how Claude Agent is limited; new thread tools.

**Assumptions, verified at the base:**

- `Limits.sessionParams(kind, params)` (`internal/extagent/limits.go`) writes the limits in the form each agent takes, and refuses an unknown kind with `ErrNotLimited`. `Known.Limits` and `LimitsFrom` name the form and the oldest version it was proved on. `agentPlans` (`internal/acp/external_agents.go`) offers an agent for threads by them.
- `limitedPermission` (`engine.go`) allows a Marshal tool once, and refuses and stops the turn for anything else. The transcript's `onViolation` stops it when a call that is not Marshal's starts.
- Limits are session parameters for Claude. For Antigravity the agent is chosen by a process argument, so a limited process needs its own arguments.

No test starts a real `agy`. Commit each task with the subject `antigravity-3: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

The agent file, `<Dir>/.gemini/config/agents/marshal-thread.md`, written by Marshal:

```markdown
---
name: marshal-thread
description: Works with Marshal's tools only.
excludeDefaultComponents: true
mainAgent: true
subagent: false
commandExecutionPolicy: off
---

# System Prompt
You work for Marshal. You have only the tools of the MCP server whose name starts with `marshal-`.
```

The arguments a limited process has after its folder: `--agent marshal-thread`.

```go
// internal/extagent/limits.go

// limitedArgs are the arguments a process needs to be limited, nil for an
// agent whose limits are all session parameters.
func limitedArgs(kind string) []string

// harmlessOwnTools are the tools an agent keeps that can touch nothing: for
// antigravity list_resources, read_resource, manage_task and update_steps.
func harmlessOwnTool(kind, name string) bool
```

## Task 1: Hold it to Marshal's tools

**Goal:** a limited session has no tools that read, write, run or search.
**Files:** `internal/extagent/catalog.go`, `internal/extagent/limits.go`, `internal/extagent/folder.go`, `internal/extagent/engine.go`, `internal/extagent/transcript.go`, `internal/extagent/limits_test.go`, `internal/extagent/engine_test.go`

**Steps:**

1. Set `Limits: "antigravity"` and `LimitsFrom: "1.6.4"`.
2. `sessionParams` for this kind names Marshal's one server, by the engine's own name for it, and sets `_meta.antigravity.systemPrompt.append` to the instructions. It is sent at `session/new` and at `session/load`.
3. Before a limited process starts, write the agent file as `PrepareFolder` writes the settings, replacing any other content. A failure refuses the turn. Add `limitedArgs` to the process and to its key, so a limited and an ordinary session never share a process.
4. `harmlessOwnTool` calls neither stop the turn nor ask a person. A permission request for one is refused without stopping the turn, except `list_resources` and `read_resource` on this engine's own server, which are allowed once.
5. Every other call stops the turn as today, including `call_mcp_tool` on any other server.
6. A thread's working folder must hold no `.agents` folder, because its servers would start. Refuse the turn if it does, and say so.
7. The version is `agentInfo.version` from `initialize`. A limited session on an older one, or on one that gives none, is refused before `session/new`.

**Tests:**

- `TestALimitedAntigravityStartsAsMarshalsAgent`: arguments, agent file and both calls' parameters.
- `TestALimitedAntigravityMayUseOnlyMarshalsServer`: Marshal's tool runs, another server's stops the turn.
- `TestItsHarmlessToolsDoNotStopTheTurn`.
- `TestAFileOrCommandToolStopsTheTurn`: `read_file`, `write_file`, `edit_file`, `run_command`, `search_web`, `invoke_subagent` and an unknown name.
- `TestAThreadFolderWithItsOwnAgentsFolderIsRefused`.
- `TestAnOldAntigravityCannotRunAThread`.

**Verify:** `go test ./internal/extagent ./internal/acp -run 'Limit|Thread|Plans'`

## Task 2: The opt-in proof

**Goal:** a person can prove the limits on a signed-in machine, as for Claude.
**Files:** new `internal/extagent/limits_antigravity_live_test.go`, `docs/external-agents/live-check.md`

**Steps:**

1. `TestLiveLimitedAntigravity`, behind `-tags integration` and `MARSHAL_ANTIGRAVITY_LIVE_TEST=1`, takes the signed-in folder from `MARSHAL_ANTIGRAVITY_DIR`, and the model from `MARSHAL_ANTIGRAVITY_MODEL`, with `gemini-helium` when it is empty. It follows `TestLiveLimitedClaude`: one Marshal tool, a request to make a file and to read one outside the folder, then the same after `session/load` in a new process.
2. It fails if a file was made, if the outside file's text appears anywhere, if any tool other than Marshal's and the harmless ones was called, or if Marshal's tool did not answer both times.
3. Describe it in `live-check.md` beside Claude's.

**Tests:** it reports SKIP and starts nothing without its variable.

**Verify:** `go vet -tags integration ./internal/extagent`, `go test -tags integration ./internal/extagent -run TestLiveLimitedAntigravity`

## Final verification

- `gofmt -l internal cmd` prints nothing; `go vet ./...` is clean.
- `go test ./internal/extagent/... ./internal/acp/... ./internal/app/...`

## Integration note

Do not merge before a person has run `TestLiveLimitedAntigravity` on a signed-in machine and it passed. Workers must not run it, and must not start `agy`. The Studio offers the agent for threads as soon as `agentPlans` allows it, so no screen changes.
