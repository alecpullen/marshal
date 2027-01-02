# Subscription usage 1: the agent reads plan usage

Factory: `key: subscription-usage-1`, `needs: []`, `notAlongside: []`.

The agent gets one provider-neutral usage reading. Codex fills it from the
headers it already reads, Ollama Cloud from its balance endpoint, and a new
host call, `config/provider_usage`, returns the readings. Nothing outside the
agent changes yet, and the TUI keeps what it shows today.

- **Design:** [design.md](../design.md), U1–U3.
- **Authored against:** `main` at `91c3eb2d4`.
- **Executed as:** one commit per task,
  `subscription-usage-1: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **Codex headers.** `internal/llm/provider/quota.go` defines the
   `X-Codex-*` header names and `quotaFromHeaders`, which builds a
   `schema.QuotaInfo`. Presence is tracked apart from value, because a 0%
   reading is real. `openai_codex.go` calls it on each response (around line
   269) and attaches it to the stream.
2. **The wire.** `acpwire.Quota` (`internal/acpwire/status.go`) mirrors
   `QuotaInfo` on the session's status, converted by `quotaOf`
   (`internal/acp/service/service.go`, around line 692). The TUI reads it
   (`internal/app/tui/status.go`, `internal/app/tui/agents/panel.go`), and
   `internal/app/app.go` flattens it into `turn_metrics`.
3. **Host calls.** Provider host calls follow one pattern: a method name in
   `internal/acpwire/settings.go` (for example `MethodProbeProvider`,
   `config/probe_provider`), params with a session ID, and a handler on the
   settings or config manager (`ConfigManager.ProbeProvider` in
   `internal/acp/config.go`, around line 585) that resolves the host from the
   session and the provider by name.
4. **Credentials.** A provider's key is resolved through
   `provider.AuthResolver` (`internal/llm/provider/auth.go`). Tests inject an
   isolated resolver (`provider.NewAuthResolver`), and an omitted one fails
   closed (AGENTS.md, test isolation).
5. **Ollama Cloud.** The `ollama-cloud` template
   (`internal/llm/provider/templates.go`) is type `ollama`, base URL
   `https://ollama.com`, key `OLLAMA_API_KEY`. Its balance endpoint is
   described in the design's findings 5, 7 and 9.

## Decisions

1. **The reading type lives in `schema`,** beside `QuotaInfo`: a usage
   reading with the provider name, plan, windows, balances, observed time and
   source (design U1). Fractions are used, from 0 to 1. A missing value is
   absent: use pointers or presence flags, never zero.
2. **Codex converts, it does not change.** A helper turns a `QuotaInfo` into
   a reading. Primary and secondary become windows, labelled from their
   lengths ("5 hours", "week"; otherwise "N minutes"), with the reset as an
   absolute time (observed time plus reset-after). `QuotaInfo`, the status's
   `Quota` and `turn_metrics` stay as they are.
3. **The agent keeps the newest response reading per provider,** in memory,
   for the process's lifetime. Each Codex response updates it.
4. **Ollama Cloud is polled.** A reader for an `ollama`-type provider whose
   base URL's host is exactly `ollama.com` calls `GET /api/balance` with the
   provider's key:
   - the current shape: an `included` balance (with its allowance, and
     the period's end as the reset), which is also a "month" window (used = 1
     − balance ÷ allowance), when the allowance is positive;
   - the legacy shape: "5 hours" from `session` and "week" from `weekly`, used
     = 1 − remaining_percent ÷ 100, each with its `resets_at`;
   - `purchased.balance_usd` as a "purchased" balance.

   Unknown or malformed fields make that part absent. A non-2xx answer is an
   error for the call, not a reading.
5. **Polling is cached and bounded:** at most one request a minute per
   provider, answered from the cache inside that minute. A 429 moves the next
   allowed poll to `Retry-After` seconds (at least 60). The HTTP client has a
   short timeout (10 s) and is injectable for tests.
6. **`config/provider_usage`** takes a session ID and an optional provider
   name. It answers, for each configured provider (or the named one), the
   newest of its response reading and its polled reading. Asking polls a
   polled provider unless the cache is fresh. A provider with no reader is
   left out. A failed poll is reported per provider as an error sentence,
   beside the last good reading if there is one.

## Non-goals

- Ollama's `/api/usage` history.
- Readers for any other provider.
- Changing the TUI's display, beyond keeping it working.
- Any change under `web/` or `app/` (plan 2 onwards).

## Contracts

- `schema` gains the usage reading, its window and its balance types.
- `acpwire` gains `MethodProviderUsage = "config/provider_usage"`, its params
  (session ID, optional provider) and its answer: a list of per-provider
  entries, each with the reading (mirrored with times in RFC 3339 and
  fractions as numbers) or an error sentence, or both.

## Tasks

### Task 1: The reading, and Codex's conversion

1. Add the types (Decision 1) and the `QuotaInfo` conversion (Decision 2).
2. Keep the newest Codex reading per provider where the Codex provider
   already holds its quota, or in a small store the provider package owns,
   and expose it to the agent side.
3. Tests: a full header set converts to two labelled windows with absolute
   resets; a 0% window is present; missing headers give no reading; a
   window of unusual length gets an "N minutes" label.

**Verify.** `go test ./internal/llm/... -count=1`

### Task 2: The Ollama Cloud reader

1. Write the reader (Decisions 4 and 5) with an injectable HTTP client and
   clock.
2. Tests against an `httptest` server:
   - the current shape gives a balance and a month window;
   - the legacy shape gives two windows with their resets;
   - `purchased` alone gives one balance;
   - a missing or wrong-typed field leaves that part absent;
   - a second call inside a minute does not reach the server;
   - a 429 with `Retry-After: 120` holds the next poll for 120 s;
   - a non-2xx is an error;
   - the key is sent as `Authorization: Bearer` and never logged.
3. The reader is chosen only for the host `ollama.com` (a test with another
   host gets none).

**Verify.** `go test ./internal/llm/... -count=1`

### Task 3: `config/provider_usage`

1. Add the method, params and answer (Contracts), and a handler next to
   `ProbeProvider` that resolves the host and its providers and returns
   Decision 6's answer. The key comes from the host's `AuthResolver`.
2. Register it wherever host calls are registered and allowed (check the
   method lists that gate a containerized agent's viewers,
   `contract.ContainerViewerMethods`, and leave it out there: a container
   agent does not hold the user's keys).
3. Tests in `internal/acp`: two providers, one Codex with a response reading
   and one Ollama Cloud polled through a fake server, answer both; a named
   provider answers one; a provider with no reader is left out; a failing
   poll returns its error beside the last good reading.

**Verify.** `go test ./internal/acp/... ./internal/acpwire/... -count=1`

## Verification

1. `go vet ./... && CGO_ENABLED=1 go build ./...`
2. `scripts/test.sh`
3. Revert each of these alone and watch a named test fail: the 0% presence
   rule; the one-a-minute cache; the `Retry-After` hold; the host check for
   `ollama.com`.
4. No test reaches the network or the developer's keychain: the suite runs
   with `testenv.Run` and an isolated resolver.
