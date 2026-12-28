# A broken tool call is not an answer: plan

**Goal:** a message that is only damaged tool-call markup makes the agent ask for the call again instead of ending the turn.
**Spec:** `docs/agent-broken-tool-markup/feature-spec.md`
**Factory key:** `agent-broken-tool-markup`
**Needs:** none
**Base commit:** `aa7b774f028fa94ee58f5bac9971bfb38ddef918`
**Non-goals:** no parsing of DeepSeek markup into calls; no change to `salvageTextToolCalls`, envelope mode, providers or settings.

**Assumptions, verified at the base:**

- In `RunTask`'s loop (`internal/agent/runner.go`), under `if r.NativeTools`, `salvageTextToolCalls` runs first when a response has no tool call. Then, under `if len(res.ToolCalls) == 0`, come the empty-response branch, the grounding nudge, the intent nudge and the verification gate, and then `task.Status = TaskStatusCompleted`.
- The intent nudge shows the pattern: a per-turn flag, `budget.overhead++`, `countIterations()`, a system message in the transcript, the assistant's text and the nudge appended to `messages`, then `continue`.
- `isLengthFinish(res.FinishReason)` marks a truncated response, which a later guard handles.
- Nothing under `internal/` mentions `DSML` at the base.
- DeepSeek writes the marker with the full-width bar `｜` (U+FF5C), as in `<｜DSML｜ invoke name="read">`. A damaged one may lose its opening lines, as in the spec.

Commit each task with the subject `agent-broken-tool-markup: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// internal/agent/salvage.go, or the file that holds salvageTextToolCalls

// brokenToolMarkupMessage is what a model is told when its message was only a
// damaged tool call.
const brokenToolMarkupMessage = "Your last message was a tool call written as text, and it was damaged, so nothing ran. Call the tool again through the tool interface, or give your final answer in plain words."

// maxBrokenToolMarkupNudges bounds how often one turn is asked again.
const maxBrokenToolMarkupNudges = 2

// isBrokenToolMarkup reports whether text is nothing but a model's tool-call
// markup: it holds at least one marker tag, and nothing a reader would call an
// answer is left once every tag, and the text between an opening tag and its
// closing one, is removed.
func isBrokenToolMarkup(text string) bool
```

## Task 1: Recognise a message that is only tool-call markup

**Goal:** one function that answers yes for damaged markup and no for every answer.
**Files:** the file under `internal/agent/` that declares `salvageTextToolCalls`, and `internal/agent/salvage_test.go`

**Steps:**

1. Add the constants and `isBrokenToolMarkup`.
2. A marker tag is one of these, opening or closing, with any attributes: a tag whose name starts with `｜DSML｜`, also with plain `|` bars and with spaces after the bars; `<tool_call>`; `<tool_calls>`; `<function_calls>`; `<invoke …>` and `<parameter …>` when one of the others, or another `invoke` or `parameter` tag, is also in the text.
3. Text between an opening `parameter` or `invoke` tag and the next closing tag is a value, not words. The closing tag need not have the same name, because the damaged example closes `invoke` with `parameter`.
4. Answer true only when a marker was found and nothing but whitespace remains outside tags and values. Text inside a Markdown code fence is words: a message with a fence is never broken markup.

**Tests** (in `salvage_test.go`):

- `TestBrokenToolMarkupIsRecognised`: a table with the spec's example, a lone `</｜DSML｜ calls>`, the plain-bar form, and an unclosed `<tool_call>` with its JSON cut short.
- `TestAnAnswerIsNotBrokenToolMarkup`: a table with plain prose, prose that names `<｜DSML｜ invoke>` in a sentence, a fenced example alone, an HTML answer with no marker, and an empty string.

**Verify:** `go test ./internal/agent -run 'BrokenToolMarkup|Salvage'`

## Task 2: Ask for the call again

**Goal:** the turn goes on after damaged markup, twice at most.
**Files:** `internal/agent/runner.go`, new `internal/agent/broken_markup_test.go`

**Steps:**

1. Add a counter beside `intentNudgeSent` in the same turn scope.
2. Under `if len(res.ToolCalls) == 0`, after the empty-response branch and before the grounding nudge, add a branch taken when `isBrokenToolMarkup(res.Text)` is true, `isLengthFinish(res.FinishReason)` is false and the counter is below `maxBrokenToolMarkupNudges`.
3. The branch follows the intent nudge's pattern, with three differences: it does not depend on `r.IntentNudge`; it does not add the damaged text to the transcript as narration; and it logs a warning with `truncateForLog(res.Text)`. It appends the assistant's text and `brokenToolMarkupMessage` to `messages`, and shows `brokenToolMarkupMessage` as a system message.
4. Append after the existing history only, so the prompt prefix stays stable.

**Tests** (in `broken_markup_test.go`, with the package's scripted provider):

- `TestBrokenToolMarkupAsksForTheCallAgain`: markup, then a real call, then an answer. The tool runs once and the turn completes with the answer.
- `TestBrokenToolMarkupIsAskedTwiceAtMost`: three such messages in a row end the turn as today, after two requests.
- `TestBrokenToolMarkupAfterTheLengthLimit`: with a length finish reason, this request is not made.

**Verify:** `go test ./internal/agent -run 'BrokenToolMarkup|Salvage|Intent|PromptPrefix'`

## Final verification

- `gofmt -l internal` prints nothing; `go vet ./internal/agent` is clean.
- `go test ./internal/agent/...`

## Integration note

The hooks runtime item changes the same loop in `runner.go`. Whichever merges second keeps both branches; this one stays before the grounding nudge.
