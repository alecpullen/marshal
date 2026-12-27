# ChatGPT requests reuse their cache: implementation plan

**Goal:** send the session header ChatGPT uses to find a conversation's cache.
**Spec:** `docs/chatgpt-cache/feature-spec.md` (rules K1–K6)
**Factory key:** `chatgpt-cache`
**Needs:** none
**Base commit:** `34e1bcc6690e23f4c76a7171c7622baff805d83d`

**Non-goals:** the turn-state token; prompt changes; other providers; the model
catalog and usage requests.

**Assumptions verified at the base commit**
- `(*OpenAICodex).post` in `internal/llm/provider/openai_codex.go` builds every
  chat request, including the retries after a 401, a rejected cache key and a
  rejected reasoning item.
- `promptCacheKey(sessionID)` in `internal/llm/provider/prompt_cache_key.go`
  returns a stable hashed key, or "" with no session.
- `NewFromConfigWithBudgets` passes the runtime's session id into
  `CodexOptions.SessionID`.
- `internal/llm/provider/prompt_cache_key_test.go` already builds codex
  providers with a session against a test server.

## Contracts

```go
// internal/llm/provider/openai_codex.go
// codexSessionHeader names the conversation. ChatGPT picks the machine that
// holds a conversation's cache from it (OpenAI's Codex client,
// codex-rs/core/src/client.rs), so without it a session's requests keep
// landing on cold ones.
const codexSessionHeader = "session-id"
```

## Task 1: Send the session header

**Goal:** K1–K6.

**Files:** `internal/llm/provider/openai_codex.go`,
`internal/llm/provider/prompt_cache_key_test.go`,
`docs/codex-spike-findings-2026-09-14.md`.

**Steps**
1. Add `codexSessionHeader` beside the other codex header names.
2. In `post`, after the account id header, set it to
   `promptCacheKey(p.sessionID)` when that is not empty. Do not make it depend
   on `cacheKeyRejected`.
3. In section 3 of the findings document, add a dated note: the header, the
   source file that explains it, and the four measured cache shares from the
   spec. Say that the effect has not been measured yet.

**Tests** (`prompt_cache_key_test.go`)
- `TestCodexSendsTheSessionHeader`: the header equals the body's
  `prompt_cache_key` and does not contain the session id.
- `TestCodexSessionHeaderIsStableAcrossRequests`: two requests from one provider
  carry the same value; a provider with another session carries another.
- `TestCodexSessionHeaderSurvivesARejectedCacheKey`: after a 400 naming
  `prompt_cache_key`, the retry has the header and no body key.
- `TestCodexWithoutASessionSendsNoSessionHeader`.
- `TestOpenAICompatibleSendsNoSessionHeader`: an `openai_compatible` provider
  with a session sends none.

**Verify:** `go test ./internal/llm/provider/`
**Commit:** `Send ChatGPT the session header its cache follows` with the trailer
`Plan-step: 1`

## Final verification

```bash
gofmt -l internal/llm/provider
go vet ./internal/llm/provider/
go test ./internal/llm/provider/
```

Do not call the real endpoint, and do not read a stored sign-in from the machine.

## Integration note

After the deploy, compare a GPT review's `cache_read_tokens` with its
`prompt_tokens` in the worker's turn metrics. The four turns before this change
reused between 2% and 22%. If the share does not rise, the cause is elsewhere
and this header can stay: OpenAI's own client sends it.
