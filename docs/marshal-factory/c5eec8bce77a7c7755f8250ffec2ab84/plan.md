# Agent stream activity and large-write resilience — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `agent-stream-activity`
**Authored against** `main` at `816af761b` (after #668). Re-find the anchors on
your base; line numbers drift.
**Skill:** `marshal-writing-plans`

## Goal

Streamed tool-call arguments and heartbeats count as activity, so a long
`file.write` is never cut off as idle. The person sees write progress. A write
that is still cut off continues in parts instead of being repeated whole.

## Non-goals

- Changing `defaultIdleTimeout`, `defaultRequestCeiling` or
  `defaultReconnectMaxWait`.
- Streaming tool arguments to the transcript, or executing partial tool calls.
- Factory-side retry escalation, which belongs to `factory-stop-escalation`.

## Assumptions

- `schema.ChatEvent` consumers switch on `Type` without a `default`:
  - `internal/agent/chat.go`, the `switch event.Type` in `chatOnceAttempt`;
  - `internal/agent/report_synth.go`, `switch ev.Type`;
  - `internal/agent/runner.go`, two `switch event.Type` blocks;
  - `internal/llm/provider/chat_text.go`, `switch ev.Type`;
  - `internal/llm/provider/openai_codex.go`.

  An unhandled type is therefore ignored. Task 1 adds a test that pins this.
- `sendEvent(ctx, events, ev) bool` (`openai_compatible.go`) is the
  OpenAI-compatible adapter's send helper. The Anthropic stream loop sends with
  `events <- …` directly.

## Contracts

```go
// internal/llm/schema/event.go — appended to the ChatEventType consts.

// ChatEventProgress reports that the provider is still producing output that is
// not yet an event of its own: a tool-call argument piece, a usage-only chunk,
// or a protocol heartbeat. It exists so the agent's idle watchdog sees activity.
// It carries no content: consumers other than the watchdog and the activity
// label ignore it.
ChatEventProgress ChatEventType = "progress"

// internal/llm/schema/event.go — new fields on ChatEvent, appended last.

// ToolName is the tool whose arguments are streaming. Set only on
// ChatEventProgress for an argument piece; empty for a heartbeat.
ToolName string
// ToolArgBytes is the cumulative argument bytes received for that call.
ToolArgBytes int

// internal/agent/chat.go — appended to chatResult.

// PartialTool names a tool call whose arguments were still streaming when the
// attempt ended. It is never executed; it only tells the reconnect path that
// a large write was cut off. nil when no arguments were in flight.
PartialTool *partialToolCall

type partialToolCall struct {
	Name  string
	Bytes int
}

// internal/agent/chat.go
const cutOffWriteNoteMinBytes = 8 << 10 // R4 threshold
const toolProgressLabelInterval = time.Second
```

## Task 1: progress events from every provider

**Goal:** each provider emits `ChatEventProgress` for tool-argument pieces and
heartbeats.

**Files:**
- `internal/llm/schema/event.go`
- `internal/llm/provider/openai_compatible.go`
- `internal/llm/provider/anthropic.go`
- `internal/llm/provider/openai_compatible_responses.go`
- tests: `internal/llm/provider/stream_progress_test.go` (new)

**Steps:**
1. Add the `ChatEventProgress` const and the `ToolName` and `ToolArgBytes`
   fields exactly as in Contracts.
2. `openai_compatible.go`, in the stream loop:
   - In the `for _, call := range choice.Delta.ToolCalls` loop, after
     `buf.append(call)`, send
     `schema.ChatEvent{Type: schema.ChatEventProgress, ToolName: buf.name, ToolArgBytes: buf.argument.Len()}`
     through `sendEvent`, and return if it reports false.
     `streamingToolCallBuffer` has the fields `id`, `name` and
     `argument strings.Builder`.
   - Replace the bare `continue` under `if data == "" {` with sending
     `ChatEvent{Type: ChatEventProgress}` and then `continue`. Return if the
     send fails.
   - In the `if len(chunk.Choices) == 0` branch, when `chunk.Usage != nil`, send
     the same bare progress event before `continue`.
3. `anthropic.go`, in the stream switch:
   - In `case "input_json_delta":`, after `buf.args.WriteString(...)`, send
     `ChatEvent{Type: ChatEventProgress, ToolName: buf.name, ToolArgBytes: buf.args.Len()}`.
   - In `case "ping":`, send a bare progress event.

   Use the same send form the neighbouring cases use (`events <- …`).
4. `openai_compatible_responses.go`, in
   `case "response.function_call_arguments.delta":`, after
   `buf.arguments.WriteString(ev.Delta)`, send a progress event with
   `buf.name` and `buf.arguments.Len()`. These are the fields
   `responsesToolBuffer` has: `callID`, `name` and `arguments`.

**Tests** (new file, `TestMain` already exists in the package):
- `TestOpenAICompatibleEmitsProgressForToolArgs`: SSE with three
  `tool_calls` argument chunks, then `[DONE]`. Expect three progress events with
  growing `ToolArgBytes`, then the done event with the complete call.
- `TestOpenAICompatibleEmitsProgressForHeartbeat`: a `: keepalive` comment
  block, then a usage-only chunk. Expect two progress events.
- `TestAnthropicEmitsProgressForInputJSONAndPing`.
- `TestResponsesEmitsProgressForArgumentDeltas`.
- `TestChatTextIgnoresProgress`: `chat_text.go` collects text unchanged when
  progress events are interleaved.

**Verify:** `go test ./internal/llm/... -run 'Progress' -count=1` passes, then
`go test ./internal/llm/... -count=1` passes.

## Task 2: the agent counts progress and labels it

**Goal:** progress resets the watchdog, and the activity label shows write
progress.

**Files:** `internal/agent/chat.go`, and a new test file
`internal/agent/chat_progress_test.go`.

**Steps:**
1. In `chatOnceAttempt`'s `for event := range events` loop,
   `lastEvent.Store(...)` already runs first for every event. Add a
   `case schema.ChatEventProgress:` to the `switch event.Type`:
   - When `event.ToolName != ""`, set a local
     `partial = &partialToolCall{Name: event.ToolName, Bytes: event.ToolArgBytes}`.
   - If at least `toolProgressLabelInterval` has passed since the last label,
     call
     `r.State.SetActivity(session.Activity{Kind: session.ActivityTool, Label: fmt.Sprintf("writing %s … %d KB", event.ToolName, (event.ToolArgBytes+1023)/1024), StartedAt: started})`.
   - Guard the call with `r.State != nil`, as the other calls are.
2. Set `chatResult.PartialTool = partial` on every return path that follows an
   idle or ceiling cause. These are the `return chatResult{Text: sb.String(), …}`
   at the `errors.Is(cause, errIdleTimeout) || errors.Is(cause, errRequestCeiling)`
   check, and the `ChatEventError` return. Leave it nil when a `ChatEventDone`
   arrived.
3. Fix the comment beside `lastEvent` ("so any delta counts as activity"). It
   should say "any event, including ChatEventProgress for tool-argument pieces
   and heartbeats".

**Tests:**
- `TestIdleWatchdogResetByToolArgProgress`: a fake provider emits a progress
  event every 20ms for 300ms, then done. With `IdleTimeout = 100ms` the call
  succeeds.
- `TestIdleWatchdogStillFiresOnSilence`: the same fake, silent for 300ms, times
  out with `errIdleTimeout`.
- `TestToolProgressSetsActivityLabel`: the label contains `writing file.write`
  and a KB count. With an injected `Now`, it is throttled to one update per
  interval.

Follow the existing fakes in `internal/agent/chat_idle_test.go`.

**Verify:** `go test ./internal/agent -run 'IdleWatchdog|ToolProgress' -count=1`
passes, then `go test ./internal/agent -count=1` passes.

## Task 3: continue a cut-off write in parts

**Goal:** a reconnect after a large cut-off write tells the model to write in
parts.

**Files:** `internal/agent/chat.go`, and the test file
`internal/agent/chat_progress_test.go`.

**Steps:**
1. In `Runner.waitForConnectivity`, before the resend loop, if
   `best != nil && best.PartialTool != nil && best.PartialTool.Bytes >= cutOffWriteNoteMinBytes`,
   build `messages = append(slices.Clone(messages), schema.ChatMessage{Role: schema.RoleUser, Content: cutOffWriteNote(*best.PartialTool)})`
   once, adding `"slices"` to the imports. The note goes after the history, which keeps the prompt prefix cache
   stable, as AGENTS.md requires.
2. Add the helper:
   `func cutOffWriteNote(p partialToolCall) string`. It returns:
   "Your previous response was cut off while streaming the arguments of `<name>`
   (<N> KB). Do not repeat that call whole. Write the file in parts: `file.write`
   with the first part, then `file.edit` calls that each add one more part."
3. Make sure the note is added once per runner step: the loop resends the same
   `messages` slice, so building it before the loop is enough.

**Tests:**
- `TestReconnectAfterCutOffWriteAddsPartsNote`: the first attempt streams 9 KiB
  of `file.write` arguments and then goes silent. The fake captures the resent
  request. Its last message is the note, and it appears exactly once even when
  the resend also fails.
- `TestReconnectWithoutLargePartialAddsNoNote`: 1 KiB partial, no note.

**Verify:** `go test ./internal/agent -run 'CutOffWrite|LargePartial' -count=1`
passes.

## Task 4: pacing guidance on file.write

**Goal:** the tool description steers models away from huge single writes.

**Files:** `internal/tools/native/file.go`, plus any golden or snapshot test
that pins tool descriptions. Run `grep -rn "Prefer this over file.edit" internal`
to find them.

**Steps:** in `fileWriteTool`, append this sentence to `Description`:
`"For a new file longer than about 300 lines, write it in parts: file.write with the first part, then file.edit to add the rest."`
Update any pinned description test.

**Verify:** `go test ./internal/tools/... -count=1` passes.
`TestPromptPrefixStableAcrossSteps` (in `internal/agent`) still passes, because
the description is static.

## Final verification

```bash
gofmt -l internal/ | (! grep .)
go vet ./internal/llm/... ./internal/agent/... ./internal/tools/...
scripts/test.sh
```

## Integration notes

- When this ships, the factory's `factoryStreamStalled` markers
  (`web/bridge/factory_workers.go`) still match the idle text. Nothing changes
  there.
- Report in the PR how many R1-style cut-offs the new test reproduces before
  and after the fix.
