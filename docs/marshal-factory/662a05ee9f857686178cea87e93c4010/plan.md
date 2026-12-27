# ChatGPT plan usage: implementation plan

**Goal:** the control agent asks ChatGPT for the subscription's usage once a
minute, so the Studio and the factory see it beside Ollama Cloud and OpenCode Go.
**Spec:** `docs/chatgpt-usage/feature-spec.md` (rules C1–C8)
**Factory key:** `chatgpt-usage`
**Needs:** none
**Base commit:** `34e1bcc6690e23f4c76a7171c7622baff805d83d`

**Non-goals:** collecting readings from factory workers' processes; credits,
spend controls and `additional_rate_limits`; any change under `web/`, to the
wire types, or to a limit or spill setting; any new screen.

**Assumptions verified at the base commit**
- `internal/llm/provider/usage_poll.go` holds `usageReader{polls, path, read}`,
  the `usageReaders` list and `UsagePoller{Client, Now}`. `fetch` always uses
  `ResolveAPIKey(pc)` as the bearer.
- `internal/llm/provider/usage.go` has `usageWindowLabel(minutes int) string`
  and `clampUsed`; `usage_ollama.go` has `objectField` and `numberField`.
- `internal/llm/provider/openai_codex.go` has `codexOriginatorHeader`,
  `codexOriginator`, `codexAccountIDHeader` and `accountIDFromAccessToken`,
  which registers the account id for redaction.
- `AuthResolver.CodexOAuthEngine(name)` returns the `*oauth.Engine`;
  `Engine.TokenSource(ctx)` returns a valid token, renewing an expired one, and
  answers `*oauth.ErrAuthRequired` when signed out.
- `service.New` builds `&provider.UsagePoller{}` when `Deps.UsagePoller` is nil,
  and `(*Host).AuthResolver()` is never nil. No production caller sets
  `Deps.UsagePoller`.
- `(*Host).providerUsage` already keeps the newer of the response reading and
  the polled one, and puts a poll error in the entry's `Error`.
- `web/bridge/planusage.go` already carries any provider the control agent
  answers for, so nothing there changes.

## Contracts

```go
// internal/llm/provider/usage_poll.go
type usageReader struct {
	polls func(pc config.ProviderConfig) bool
	path  string
	read  func(name string, body io.Reader, observedAt time.Time) (*schema.UsageReading, error)
	// credential resolves the bearer this reader sends. Nil means the
	// provider's configured key (ResolveAPIKey).
	credential func(ctx context.Context, name string, auth AuthResolver) (string, error)
	// prepare adds the headers the endpoint needs beyond the bearer. Nil adds
	// none.
	prepare func(req *http.Request, credential string)
}

type UsagePoller struct {
	Client *http.Client
	Now    func() time.Time
	// Auth resolves the sign-in of a provider that has one instead of a key.
	// Nil makes such a provider's poll an error, sent nowhere.
	Auth AuthResolver
	// ... the unexported fields are unchanged
}

// internal/llm/provider/usage_codex.go
const (
	codexUsageHost = "chatgpt.com"
	codexUsagePath = "/wham/usage"
)

var codexUsageReader = usageReader{
	polls: pollsCodex, path: codexUsagePath, read: codexUsageReading,
	credential: codexUsageCredential, prepare: prepareCodexUsage,
}
```

The answer, as OpenAI's Codex client declares it:

```json
{
  "plan_type": "plus",
  "rate_limit": {
    "allowed": true,
    "limit_reached": false,
    "primary_window":   {"used_percent": 42, "limit_window_seconds": 18000,  "reset_after_seconds": 3600,   "reset_at": 1798423200},
    "secondary_window": {"used_percent": 7,  "limit_window_seconds": 604800, "reset_after_seconds": 500000, "reset_at": 1798919600}
  }
}
```

`rate_limit` and each window may be absent or null.

## Task 1: Read ChatGPT's usage answer

**Goal:** the poller can ask ChatGPT with the stored sign-in and turn the answer
into a reading (C1, C2, C3, C5, C6, C8).

**Files:** `internal/llm/provider/usage_poll.go`,
`internal/llm/provider/usage_codex.go` (new),
`internal/llm/provider/usage_codex_test.go` (new).

**Steps**
1. Add `credential` and `prepare` to `usageReader` and `Auth` to `UsagePoller`,
   as declared above. In `fetch`, call `reader.credential(ctx, name, p.Auth)`
   when it is set and `ResolveAPIKey(pc)` when it is not. Call `prepare` after
   the bearer is set. The Ollama Cloud and OpenCode Go readers do not change.
2. Give the poller's own shared client a `CheckRedirect` that refuses a redirect
   to a different host and allows at most ten to the same host. Go drops
   `Authorization` on such a redirect, but not the account id header.
3. `pollsCodex`: true only when `pc.Type` is `openai_codex`, the base URL's
   scheme is `https`, and its host is exactly `chatgpt.com`.
4. `codexUsageCredential`: return an error when `auth` is nil. Otherwise get the
   engine and call `TokenSource(context.WithoutCancel(ctx))`: cancelling a
   renewal half way can lose a refresh token the server has already replaced.
   The engine's own request and lock limits bound the call. For
   `*oauth.ErrAuthRequired` (use `errors.As`) return the fixed sentence
   `sign in again to read its usage`. Never call `ForceRefresh` or
   `ForceRefreshAfterRejection` here.
5. `prepareCodexUsage`: set `originator`, and `ChatGPT-Account-ID` when the
   token carries an account id, as `fetchCodexCatalog` does.
6. `codexUsageReading`: decode as `opencodeGoReading` does, so one malformed
   part is that part absent. Primary first, then secondary. For each window:
   - `used_percent` must be a number and `limit_window_seconds` above zero, or
     the window is left out;
   - the label is `usageWindowLabel` of the seconds rounded up to whole minutes;
   - `Used` is `clampUsed(percent / 100)`;
   - the reset is `reset_at` in Unix seconds when above zero, else the observed
     time plus `reset_after_seconds` when above zero, else absent;
   - `Limited` stays nil: `limit_reached` does not say which window.
   `Plan` is `plan_type`. `Source` is `schema.UsageSourcePoll`. No window at all
   is a nil reading, which the poller already reports.
7. Add `codexUsageReader` to `usageReaders`.

**Tests** (`usage_codex_test.go`; reuse `newUsageTestPoller`, `codexTestToken`
and `codexTestEngine`, with a small resolver that returns that engine)
- `TestCodexUsageReadsBothWindows`: the body above gives plan `plus`, "5 hours"
  at 0.42, "week" at 0.07, and both resets.
- `TestCodexUsageLeavesOutAMalformedWindow`: a null primary window leaves the
  week alone, with no error.
- `TestCodexUsageFallsBackToResetAfter`: no `reset_at` gives the observed time
  plus the seconds.
- `TestCodexUsageWithoutWindowsIsAnError`: `{"plan_type":"plus"}`.
- `TestCodexUsageSendsTheSignIn`: the path is `/backend-api/wham/usage`, and the
  bearer, `originator` and account id headers are right.
- `TestCodexUsageErrorsNameNoSecret`: a 401 and a 500 whose bodies repeat the
  token give errors holding neither the token nor the account id, and the
  stored sign-in is still there.
- `TestCodexUsageSignedOutSendsNothing`: an empty store gives the fixed sentence
  and no request.
- `TestCodexUsageWithoutAResolverSendsNothing`: nil `Auth`, an error, no request.
- `TestCodexUsageOnlyCoversChatGPT`: table for `PollsUsage`: the template's
  provider is true; `http`, `chatgpt.com.evil.example`, `api.chatgpt.com`,
  another type at that host, and an empty base URL are false.
- `TestCodexUsageRenewalSurvivesACancelledCaller`: the context given to the
  resolver's engine is not cancelled when the caller's is. Use an expired token
  and an engine `Renewing` hook that records its context's error; set no real
  token URL.
- `TestUsagePollerRefusesACrossHostRedirect`: call the shared client's
  `CheckRedirect` with requests to two hosts, then to one host.

**Verify:** `go test ./internal/llm/provider/ -run 'Usage|Codex'`
**Commit:** `Read ChatGPT plan usage from its usage endpoint` with the trailer
`Plan-step: 1`

## Task 2: Give the agent's poller the sign-in

**Goal:** `config/provider_usage` answers for ChatGPT with no response seen first
(C4, C6, C8).

**Files:** `internal/acp/service/service.go`,
`internal/acp/provider_usage_test.go`.

**Steps**
1. In `service.New`, build the default poller with
   `&provider.UsagePoller{Auth: h.AuthResolver()}`. `h.deps` is already set
   there. Leave a poller the caller supplied as it is.
2. Update the comment on `Deps.UsagePoller`: it now polls ChatGPT too, and a
   caller's own poller brings its own resolver.
3. In `TestProviderUsageServesTheDaemon`, correct the comment that says no
   provider there polls: codex does, and its poller has no resolver, so nothing
   is sent. Its assertions stay as they are.

**Tests**
- `TestProviderUsagePollsChatGPT`: a session whose resolver holds a codex
  sign-in and whose store is empty answers the codex entry with source `poll`
  and both windows. Serve it with `httptest` through `pollerOver`, with `Auth`
  set to the session's resolver.
- `TestProviderUsageKeepsANewerChatGPTResponse`: a store reading observed after
  the poll is the one answered.
- `TestProviderUsageChatGPTFailureLeavesTheOthers`: codex signed out gives its
  entry an error, and Ollama Cloud's reading is still there without one.
- `TestDefaultUsagePollerUsesTheSessionsResolver`: `service.New` with no poller
  and a resolver whose store is empty answers the signed-out sentence for codex,
  which proves the resolver arrived. Nothing is sent.

**Verify:** `go test ./internal/acp/ ./internal/acp/service/ -run 'Usage'`
**Commit:** `Poll ChatGPT usage with the session's sign-in` with the trailer
`Plan-step: 2`

## Task 3: Name it ChatGPT in the Studio

**Goal:** the provider reads "ChatGPT", not "Openai Codex" (C7).

**Files:** `app/lib/src/model/provider_words.dart`,
`app/test/model/provider_words_test.dart`.

**Steps**
1. Read `docs/studio-flutter/design-system.md`. No widget changes here.
2. Move the word-splitting end of `providerDisplayName` into a private helper.
   The external agent branch calls that helper for the agent's name, so an agent
   someone named `openai-codex` is not renamed.
3. After the agent branch, return `ChatGPT` for exactly `openai-codex`.
   Everything else goes to the helper.
4. Update the function's comment.

**Tests** (`provider_words_test.dart`)
- `the ChatGPT subscription is called ChatGPT`: `openai-codex` is `ChatGPT`.
- `a provider named by a person keeps its name`: `codex-sub` is `Codex Sub`, and
  `agent:openai-codex` is `Openai Codex agent`.
- The existing cases still pass unchanged.

**Verify:** run `test/model/provider_words_test.dart`,
`test/model/floor_model_test.dart` and `test/boundary_test.dart` from `app/`.
No golden should change; if one does, stop and say which.
**Commit:** `Call the ChatGPT subscription ChatGPT` with the trailer
`Plan-step: 3`

## Final verification

```bash
gofmt -l internal/llm/provider internal/acp
go vet ./internal/llm/provider/ ./internal/acp/...
go test ./internal/llm/provider/ ./internal/acp/... ./internal/oauth/
```

Then the app's analysis and the three test files of Task 3.

Do not call the real endpoint, and do not read a stored sign-in from the machine.

## Integration note

After the deploy, a person with ChatGPT signed in opens the Studio's Inference
panel and compares the "5 hours" and "week" meters with ChatGPT's own usage
page. The endpoint is not a published API. If its answer has changed, ChatGPT's
row shows an error sentence and the other providers are unaffected.
