# B4 — LLM providers, streaming & OAuth hardening

- **Goal:** Fix Anthropic extended thinking + tool-use replay (`thinking`/`redacted_thinking` + `signature`), eliminate goroutine and HTTP body leaks on cancelled first-event peeks, fix OpenAI-compatible streaming tool-call index collisions, raise SSE/NDJSON line limits above 1 MiB, fix Codex `"rs_"` matching, Responses API `FinishReason` gaps, and non-streaming `<think>` extraction, and eliminate cross-process OAuth `invalid_grant` token deletion and `TokenEndpoint` pinning loss.
- **Non-goals:**
  - Do **not** alter provider config TOML schemas or model preset/direct-model routing.
  - Do **not** touch `internal/agent/`, `internal/sandbox/`, or `internal/pipeline/` (owned by B1–B3, B5).
- **Assumptions:** C toolchain available (`CGO_ENABLED=1`). Parallel-safe with B1, B2, B3, and B5.
- **Base commit:** `6f933be06`
- **Spec:** [`../spec.md`](../spec.md) §2 Domain B4

## Contracts

### `internal/llm/schema`

```go
// internal/llm/schema/reasoning.go
// ReasoningKindAnthropic is an Anthropic Messages API thinking or
// redacted_thinking content block (marshaled JSON stored in ReasoningItem.Data:
// {"type":"thinking","thinking":"...","signature":"..."} or
// {"type":"redacted_thinking","data":"..."}).
const ReasoningKindAnthropic = "anthropic.thinking"
```

### `internal/llm/streaming`

```go
// internal/llm/streaming/sse.go
// DefaultMaxLineBytes = 32 * 1024 * 1024 (32 MiB safety ceiling; replaces 1 MiB bufio.Scanner limit)
// Decoder reads lines via bufio.Reader without a 1 MiB scanner ceiling.
```

---

## Task 1: Capture and replay Anthropic `thinking` + `signature` and `redacted_thinking` blocks

- **Goal:** Make multi-step Anthropic extended-thinking tool loops succeed instead of failing on step 2 with HTTP 400 (`Expected thinking or redacted_thinking, but found tool_use`), covering both native Anthropic and Anthropic-Messages-compatible endpoints (`openai_compatible_messages.go`).
- **Files:**
  - `internal/llm/schema/reasoning.go`
  - `internal/llm/provider/anthropic.go`
  - `internal/llm/provider/anthropic_test.go`
- **Steps:**
  1. In `internal/llm/schema/reasoning.go`: add `const ReasoningKindAnthropic = "anthropic.thinking"` alongside `ReasoningKindOpenAI` (`L22`).
  2. In `internal/llm/provider/anthropic.go`:
     - Add `Signature string` (`json:"signature,omitempty"`) and `Data string` (`json:"data,omitempty"`) to `anthropicContentBlock` (`L98-109`), and add `Signature string` (`json:"signature,omitempty"`) to `anthropicStreamDelta` (`L623-629`).
     - In `streamAnthropicChatEvents` (`L671-699`):
       - Track active `thinking` and `redacted_thinking` blocks in `content_block_start` (capturing `data` immediately for `redacted_thinking`).
       - Accumulate `thinking_delta` text AND `signature_delta` signatures in `content_block_delta`.
       - On `content_block_stop`, emit/collect a `schema.ReasoningItem{Provider: p.name, Model: req.Model, Kind: schema.ReasoningKindAnthropic, Data: rawBlockJSON}` (matching how Responses API emits `ReasoningItem`s).
     - In `readAnthropicChatResponse` (`L580-592`): capture `thinking` (text + `signature`) and `redacted_thinking` (`data`) blocks into `schema.ReasoningItem`s as well.
     - In `toAnthropicMessages` (`L279-296`, `schema.RoleAssistant`): when thinking is enabled on the request and `m.Reasoning` holds `schema.ReasoningKindAnthropic` items (filtered via `schema.ReasoningItemsFor`), prepend those exact `thinking`/`redacted_thinking` blocks ahead of `text` and `tool_use` blocks. When thinking is disabled, omit them cleanly.
  3. In `internal/llm/provider/anthropic_test.go`, add tests:
     - `TestAnthropicStreamingCapturesThinkingSignatureAndRedactedBlock`: streams `thinking` + `signature_delta` + `redacted_thinking` + `tool_use` and verifies both opaque `ReasoningItem`s are emitted.
     - `TestAnthropicToMessagesReplaysThinkingBeforeToolUse`: verifies step-2 `toAnthropicMessages` emits `thinking` (with `signature`) and `redacted_thinking` ahead of `tool_use` when thinking is enabled, and omits them when thinking is disabled or for a different provider/model.
     - `TestAnthropicNonStreamingCapturesThinkingSignature`: verifies `readAnthropicChatResponse` preserves `thinking` + `signature` and `redacted_thinking`.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/llm/schema/... ./internal/llm/provider -run 'TestAnthropic'` — all pass.
- **Commit:** `bh-4: task 1 — capture and replay Anthropic thinking signatures and redacted_thinking blocks`

---

## Task 2: Fix first-event peek goroutine/body leaks, tool-call index collisions, 1 MiB line cap, Codex `"rs_"` check, Responses API `FinishReason`, and non-streaming `<think>` parsing

- **Goal:** Eliminate leaked HTTP connections/goroutines on cancelled streams, fix parallel tool-call index collisions, support >1 MiB SSE/NDJSON lines, and fix Codex/Responses/non-streaming edge cases.
- **Files:**
  - `internal/llm/streaming/sse.go`
  - `internal/llm/streaming/sse_test.go`
  - `internal/llm/provider/openai_compatible.go`
  - `internal/llm/provider/openai_compatible_responses.go`
  - `internal/llm/provider/openai_compatible_test.go`
  - `internal/llm/provider/ollama_native.go`
  - `internal/llm/provider/ollama_native_test.go`
  - `internal/llm/provider/openai_codex.go`
  - `internal/llm/provider/openai_codex_test.go`
- **Steps:**
  1. In `internal/llm/provider/openai_compatible.go` (`L247-255, 366-373`) and `internal/llm/provider/ollama_native.go` (`L336-342, 392-399`):
     - Pass `ctx` into `streamChatEvents` and `readChatResponse`, wrap every send to `events` in `select { case events <- ev: case <-ctx.Done(): return }`, and ensure `resp.Body.Close()` is triggered when `ctx` cancels while blocked in `Chat`'s first-event peek so neither the producer goroutine nor the HTTP connection can leak.
  2. In `internal/llm/provider/openai_compatible.go`:
     - In `streamChatEvents` (`L520-536, 678-685`): when `toolBuffers[call.Index]` already has a non-empty `id` and `call.ID != "" && call.ID != buf.id`, allocate a new distinct synthetic index/slot instead of overwriting `buf.id`/`buf.name` and concatenating arguments.
     - In `readChatResponse` (`L760-762`): run `inlineThinkParser` (`feed` + `flush`) over `choice.Message.contentText()` so non-streaming `<think>...</think>` blocks route into `DeltaThinking` identically to streaming.
  3. In `internal/llm/streaming/sse.go` (`L25-30`) and `internal/llm/provider/ollama_native.go` (`L435-436`):
     - Replace `bufio.Scanner` (1 MiB cap) with a `bufio.Reader` line reader enforcing a generous safety ceiling (e.g., 32 MiB) so large Responses API `response.completed` / `output_item.done` lines and large Ollama tool calls do not fail with `bufio.ErrTooLong`.
  4. In `internal/llm/provider/openai_codex.go` (`L278-283`):
     - Tighten `isReasoningItemRejection` so `"rs_"` only matches at a token boundary (`(^|[^a-zA-Z0-9_])rs_[a-zA-Z0-9]+`) rather than raw substring (`strings.Contains(s, "rs_")`).
  5. In `internal/llm/provider/openai_compatible_responses.go` (`L190-200, 615-627, 694-699`):
     - Set `finishReason = "length"` directly on `ev.Type == "response.incomplete"`, and promote `finishReason` to `"tool_calls"` when `(finishReason == "" || finishReason == "stop") && len(toolCalls) > 0`.
  6. Add unit tests:
     - `TestOpenAICompatibleFirstEventCancelDoesNotLeakGoroutineOrBody` (`openai_compatible_test.go`) and `TestOllamaFirstEventCancelDoesNotLeakGoroutineOrBody` (`ollama_native_test.go`).
     - `TestOpenAICompatibleStreamingToolCallIndexCollisionPreservesDistinctCalls` and `TestOpenAICompatibleNonStreamingExtractsThinkTags` (`openai_compatible_test.go`).
     - `TestSSEDecoderReadsLineOver1MiB` (`sse_test.go`) and `TestOllamaStreamReadsLineOver1MiB` (`ollama_native_test.go`).
     - `TestCodexReasoningItemRejectionIgnoresUnrelatedSubstring` (`openai_codex_test.go` — asserts `"invalid parameters_count"` returns `false` while `"item rs_abc123 not found"` returns `true`).
     - `TestResponsesStreamIncompleteAndEmptyOutputFinishReason` (`openai_compatible_test.go`).
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/llm/streaming/... ./internal/llm/provider/...` — all pass.
- **Commit:** `bh-4: task 2 — fix stream peek leaks, tool-call index collisions, 1 MiB line cap, Codex rs_ match, and Responses finish reasons`

---

## Task 3: Fix OAuth `TokenEndpoint` pinning loss and cross-process `invalid_grant` token deletion race

- **Goal:** Preserve `TokenEndpoint` across every OAuth refresh and prevent a losing process in a concurrent refresh race from deleting a newly rotated token from the keyring.
- **Files:**
  - `internal/oauth/oauth.go`
  - `internal/oauth/oauth_test.go`
  - `internal/llm/provider/openai_codex.go`
  - `internal/llm/provider/openai_codex_test.go`
- **Steps:**
  1. In `internal/oauth/oauth.go` (`Engine.refreshLocked`, `L339-404`):
     - Preserve `next.TokenEndpoint = stored.TokenEndpoint` (falling back to `meta.TokenEndpoint` if empty) before calling `persistLocked(next)`.
     - On `invalid_grant` (`L383-387`): re-read `current, err := e.loadLocked()`. If `err == nil && current.RefreshToken != "" && current.RefreshToken != stored.RefreshToken`, another process already rotated the token—update `e.cached` and return `current` without deleting! Only call `e.Store.Delete(key)` when the stored `RefreshToken` still matches the failed `stored.RefreshToken`.
  2. In `internal/llm/provider/openai_codex.go` (`OpenAICodex.Chat`, `L191-214`):
     - Before calling `ForceRefresh` on HTTP 401 (or inside `ForceRefresh` when passed the rejected access token), check if the store already holds a different/newer access token rotated by another process (e.g., `oauthworker`), avoiding unnecessary duplicate refresh calls.
  3. In `internal/oauth/oauth_test.go`, add tests:
     - `TestRefreshPreservesTokenEndpointPinning`: refreshes once, verifies persisted `TokenEndpoint` is still pinned, then asserts a second refresh against a mismatched `meta.TokenEndpoint` is refused.
     - `TestRefreshInvalidGrantDoesNotDeleteConcurrentlyRotatedToken`: simulates Process A rotating `R1 -> (A2, R2)` while Process B's `R1` receives `invalid_grant`; asserts Process B does NOT delete the store entry and returns `(A2, R2)`.
     - `TestRefreshInvalidGrantDeletesWhenTokenUnchanged`: verifies genuine `invalid_grant` (store still holds `R1`) still deletes the dead token and returns an error.
- **Verify:** `CGO_ENABLED=1 go test -race -count=1 ./internal/oauth/... ./internal/llm/provider/oauthworker/... ./internal/llm/provider -run 'TestCodex|TestRefresh'` — all pass.
- **Commit:** `bh-4: task 3 — preserve OAuth TokenEndpoint pinning and guard invalid_grant against cross-process rotation race`

---

## Final Verification

```bash
go vet ./internal/llm/... ./internal/oauth/...
CGO_ENABLED=1 go test -race -short -count=1 ./internal/llm/... ./internal/oauth/...
```

Expected outcome: zero vet warnings, zero data races, and all provider, streaming, schema, and OAuth tests pass.
