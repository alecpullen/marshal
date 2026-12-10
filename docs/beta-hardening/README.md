# Core Agent & TUI Beta Hardening — Implementation Plans

Seven independent, self-contained implementation plans that fix the verified P0/P1/P2 bugs from the alpha-to-beta core agent (38 findings) and TUI/client-seam (28 non-M4 findings) stability audits (`6f933be06`).

Each plan follows `internal/skills/builtin/marshal-writing-plans.md` and can be executed sequentially or submitted in parallel to Marshal's Factory loops (one commit per task as `<plan-slug>: task N — <title>`).

- **Specification:** [`spec.md`](spec.md)
- **Base commit:** `6f933be06`

## Delivery order & parallelism

| # | Plan | Slug | Parallel-safe with | Primary packages | Key P0/P1 issues resolved |
|---|---|---|---|---|---|
| 1 | [B1 — Rollover, session resume & live reload integrity](plans/2026-12-10-b1-rollover-reload-integrity-plan.md) | `bh-1` | B2, B4 | `internal/rollover`, `internal/app`, `internal/app/session`, `internal/agent/rollover.go` | History wipes on reload & resume; `Runner.CopyFrom` race; rollover cursor & `turnsInGen` bugs; message ID collision; `newSessionLocked` shutdown order. |
| 2 | [B2 — Security, sandbox, MCP, file & snapshot safety](plans/2026-12-10-b2-sandbox-permissions-mcp-plan.md) | `bh-2` | B1, B3, B4, B5 | `internal/sandbox`, `internal/permissions`, `internal/tools/mcp`, `internal/tools/native`, `internal/snapshot` | `clampUlimit` `RLIMIT_NOFILE` bug; `shell.run` deny bypass & `file.write` `*`; MCP zombies/deadlock; orphaned containers; `WaitDelay`; backup wipe & CRLF/symlink safety; snapshot pre-validation. |
| 3 | [B3 — Agent loop, cancellation & recovery robustness](plans/2026-12-10-b3-agent-loop-recovery-plan.md) | `bh-3` | B2, B4 | `internal/agent` (`runner.go`, `execute.go`, `chat.go`, `finalize.go`) | Remote-route infinite loops; mid-batch Esc cancellation; `finalize` error/empty-message bugs; `errRequestCeiling` retry; mid-turn vision 400 spam; empty `ToolCall.ID`; mid-turn `@file` cache bust. |
| 4 | [B4 — LLM providers, streaming & OAuth hardening](plans/2026-12-10-b4-llm-streaming-oauth-plan.md) | `bh-4` | B1, B2, B3, B5 | `internal/llm/provider`, `internal/llm/streaming`, `internal/llm/schema`, `internal/oauth` | Anthropic extended thinking + tool-use replay; first-event peek goroutine/body leaks; cross-process OAuth `invalid_grant` token wipe & endpoint pinning; OpenAI tool-call index collision; 1 MiB line cap. |
| 5 | [B5 — Subagents, Swarm, SDD pipeline, worktrees & watches](plans/2026-12-10-b5-subagents-pipeline-watches-plan.md) | `bh-5` | B2, B4, B6, B7 | `internal/pipeline`, `internal/agent/swarm`, `internal/agent/subagent.go`, `internal/worktree`, `internal/watch`, `internal/index`, `internal/app/app.go` | SDD token double-counting & child guardrail wipe; `agent.run` lease race & zombie view; unrecovered panics; worktree canonicalization & squash cleanup; watch races & `index.Watcher` shutdown. |
| 6 | [B6 — TUI core, modals & panels hardening](plans/2026-12-10-b6-tui-core-panels-plan.md) | `bh-6` | B1, B2, B3, B4, B5 | `internal/app/tui`, `internal/app/tui/{sessionsheet,connect,settings,agents,listpanel,skills,mcpauth}`, `internal/app/config` | P0 `sessionsheet` Rules slice panic; `/connect` OAuth cancel/port leak; `settings` baseline & user-config write lock; active-work exit deadlock; steering-composer dock corruption; empty `QuestionRequest` panic; async browse/verify races. *(Assumes Direct Models M4 lands first.)* |
| 7 | [B7 — Daemon launch, reconnect, RPC sheet & `/fleet` hardening](plans/2026-12-10-b7-daemon-launch-fleet-rpc-plan.md) | `bh-7` | B1, B2, B3, B4, B5 | `internal/launch`, `internal/acpclient/rpc`, `internal/app/tui/fleet`, `internal/app/tui/pump.go` | Stale `sessionID` after `/new`; 60s reconnect exit hang; `pumpFleetChanged` goroutine leak; `rpc.Session.Sheet`/`RefreshSheet` race; `/fleet` duplicate final answer, approval `Pending.ID`, stale finish modal, help key capture & Diff retry. |

> **Parallelism note:** B1 and B3 both touch `internal/agent/runner.go` and `internal/agent/rollover.go`; B1 and B5 both touch `internal/app/app.go`; B6 and B7 both touch `internal/app/tui/model.go` (B7 adds only the 4-line `SessionID()` getter). Run **B2** and **B4** in parallel with anything; sequence **B1 → B3**, **B1 → B5**, and **B6 → B7** (or rebase cleanly between them).

## Shared implementation constraints

- **Every task is independently verifiable with `-race`** where concurrency is touched (`CGO_ENABLED=1 go test -race ...`).
- **Keep `TestPromptPrefixStableAcrossSteps` green** (`internal/agent/cacheprefix_test.go`) and **keep `internal/testenv.Run(m)` / `t.TempDir()` isolation** in every new test.
- **No `web/` or `app/` edits** in B1–B7; `TestWebIsStdlibOnly` and `TestTUIStaysOnTheClientSeam` remain untouched and green.
