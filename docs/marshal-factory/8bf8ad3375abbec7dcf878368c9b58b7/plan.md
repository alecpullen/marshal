# Agent state tail — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Key** `agent-state-tail`
**Needs** None.
**Authored against** `main` at `b2e138722`. Re-find each anchor on your base.
**Executed as** one commit per task, `agent-state-tail: task N — <title>`.
**Skill:** `marshal-writing-plans`

## Goal

Marshal's per-request status notes stop looking like a new user request, and a turn that has
stopped making changes is told so.

## Non-goals

The Anthropic encoder, thinking levels, reasoning replay, and stored transcripts.

## Assumptions (verified at the base)

- `Runner.withWorkingState` (`internal/agent/route.go:633`) appends the tail as messages with
  `Volatile: true` and `Role: user`. `chatOnceAttempt` (`internal/agent/chat.go:889`) is the single
  dispatch point that sends it.
- `schema.ChatMessage.Volatile` (`internal/llm/schema/chat.go:29`) marks exactly those messages.
- The encoders that loop over `req.Messages`:
  - `buildChatRequestBody` (`openai_compatible.go:460`, loop at 468);
  - the Ollama body builder (`ollama_native.go`, loop at 201);
  - the function that builds `[]responsesInputItem` (`openai_compatible_responses.go`, whose
    `schema.RoleTool` case is at 343). The Codex provider uses it too.
- A tool message's images on the chat-completions path ride a synthetic user message after it.
  That stays: it carries real content.
- `appendAnthropicUserBlock` already merges the tail into the tool result's user message.
- `volatileHeader` is in `internal/contextpack/render.go:63`.
- `intentNudgeSent` (`internal/agent/runner.go`, set at 1988 and used at 2405) is the model for a
  nudge: it adds overhead to the budget, records the message in the state, and appends a system
  message.
- `registry.ToolResult` reports `FilesChanged` through the audit record
  (`internal/tools/registry/types.go:776`, `audit.go:84`).

## Contracts

```go
// internal/llm/schema/volatile.go (new)

// FoldVolatileTail returns msgs with its trailing Volatile messages moved into the
// tool result they follow, inside one <session-state> block. When the last stable message
// is not a tool result, or there is no tail, it returns msgs unchanged. It never
// modifies its input.
func FoldVolatileTail(msgs []ChatMessage) []ChatMessage
```

The folded content is exactly:

```
<the tool result's content>

<session-state>
<tail message 1>

<tail message 2>
</session-state>
```

## Task 1: the fold

**Files:** `internal/llm/schema/volatile.go`, `internal/llm/schema/volatile_test.go` (both new).

**Steps:**
1. Count trailing messages with `Volatile` set. Return the input when there are none, when nothing
   precedes them, or when the message before them is not `RoleTool`.
2. Copy the slice up to and including that tool message. Copy the message, and append the block to
   the copy's `Content`. Keep its `ToolCallID`, `Images` and `CacheAnchor`.
3. A tail message that carries images is not folded: return the input unchanged.

**Tests:** `TestFoldVolatileTailIntoToolResult`, `TestFoldLeavesUserEnding`,
`TestFoldLeavesNudgeEnding`, `TestFoldNoTail`, `TestFoldDoesNotMutateInput`,
`TestFoldKeepsParallelToolResults` (only the last of several results changes).

**Verify:** `go test ./internal/llm/schema -run Fold -count=1`

## Task 2: use it in the encoders, and reword the header

**Files:** `internal/llm/provider/openai_compatible.go`, `openai_compatible_responses.go`,
`ollama_native.go`, `internal/contextpack/render.go`, and their tests.

**Steps:**
1. In `internal/llm/provider`, add
   `func wireMessages(msgs []schema.ChatMessage) []schema.ChatMessage`. It returns
   `schema.FoldVolatileTail(msgs)`, or `msgs` when the environment variable
   `MARSHAL_STATE_TAIL` is `messages`. Read the variable on each call, so a test can set it.
2. Make each of the three loops in the assumptions range over `wireMessages(...)`. Leave the scan at
   `openai_compatible.go:414` alone, since it only inspects.
3. Do not call it in the Anthropic encoder.
4. Set `volatileHeader` to
   `Current working state (status only, not a request; continue the work in progress):`, and update
   its comment. Update the tests that quote the old words.
5. Document `MARSHAL_STATE_TAIL` beside the other `MARSHAL_*` variables in the docs, and add a
   paragraph to `docs/prompt-caching/design.md` on where the tail now sits.

**Tests**, one per encoder: `TestChatBodyFoldsStateIntoToolResult`,
`TestResponsesBodyFoldsState`, `TestOllamaBodyFoldsState`. Each asserts that the last wire
message is the tool result, that the state is in it, and that no agent-made user message follows.
Also `TestStateTailSwitchRestoresMessages`, and
`TestAnthropicBodyUnchangedByFold`.

**Verify:** `go test ./internal/llm/... ./internal/contextpack ./internal/agent -count=1`.
`TestPromptPrefixStableAcrossSteps` must pass without being edited.

## Task 3: the no-change nudge

**Files:** `internal/agent/runner.go`, `internal/agent/progress_nudge.go` (new),
`internal/agent/metrics.go`, `internal/db/turnmetrics.go` with its migration if the metrics table
needs a column, and `internal/agent/progress_nudge_test.go` (new).

**Steps:**
1. Add a small counter type in `progress_nudge.go`:
   - `step(changed bool) bool` counts model steps that called tools. It resets on a change, and
     returns true when 20 steps have passed since the last change or nudge, at most 3 times a turn;
   - "changed" means a tool result in that step reported a changed file, or a todo's status moved to
     completed. A shell command that edits files must count too: compare a cheap
     `git status --porcelain` digest on the 20th step before nudging, and treat a different digest
     as a change.
2. Use it in the turn loop only when the session's role is `implementer` and the mode allows
   editing. Ask mode, reviewers and ordinary conversations never see it.
3. The words: "You have taken 20 steps without changing a file. You have already read what you
   need. Make the next change in the plan now. If something blocks you, say exactly what it is and
   finish the turn."
4. Send it the way the intent nudge is sent, and count it in a `ProgressNudges` metric.

**Tests:** `TestProgressNudgeAfterTwentySteps`, `TestProgressNudgeResetsOnEdit`,
`TestProgressNudgeSeesShellEdits`, `TestProgressNudgeAtMostThree`,
`TestProgressNudgeImplementerOnly`.

**Verify:** `go test ./internal/agent -run ProgressNudge -count=1`

## Final verification

```bash
gofmt -l internal | (! grep .)
go vet ./...
scripts/test.sh
```

## After it lands (the maintainer's comparison, not a task)

Run one plan twice, with and without `MARSHAL_STATE_TAIL=messages`. Compare steps, reasoning
tokens and time to the first edit from `turn_metrics`.
