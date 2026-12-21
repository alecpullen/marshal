# opencode-go usage reading — design

Date: 2026-12-20
Status: Approved (brainstorming), pending user review
Scope: one polled reader for opencode-go beside Ollama Cloud's, and the
`limited` flag on a window. The TUI, `/usage` and Studio surfaces are in
[`usage-ui-design.md`](usage-ui-design.md).

## Context

Subscription usage design U1–U3 already reads one provider's plan usage in one
`schema.UsageReading` and hands it out through `config/provider_usage`
(`internal/acp/service/providers.go`, `Host.ProviderUsage`). Two readers exist:
Codex, from its response headers (`usageFromQuota`), and Ollama Cloud, polled
from `GET https://ollama.com/api/balance` (`usage_ollama.go`). A third provider
is a new reader and nothing else.

**opencode-go as configured today.** The `opencode-go` template
(`internal/llm/provider/templates.go`) is an `openai_compatible` provider at
`https://opencode.ai/zen/go/v1` with the key in `OPENCODE_API_KEY`. It is the
OpenCode Go subscription tier: a rolling window, a weekly window and a monthly
allowance.

**What the provider exposes.** `GET https://opencode.ai/inference/go/v1/usage`
(documented at `opencode.ai/docs/console/go/`, §Usage) takes the same
`Authorization: Bearer` subscriber key as inference and no parameters. The path
under the configured base URL answers identically, so the endpoint is the base
URL plus `/usage`:

```json
{"usage":{
  "rolling":{"status":"ok","percent":5,"resetsAt":"2026-12-20T10:55:45.000Z"},
  "weekly":{"status":"ok","percent":74,"resetsAt":"2026-12-21T00:00:00.000Z"},
  "monthly":{"status":"ok","percent":61,"resetsAt":"2026-12-26T09:22:30.000Z"}}}
```

`status` is `ok` or `rate-limited` (the limit is used up); `percent` is how
much of the limit is used, 0–100; `resetsAt` is RFC 3339. The docs name no
request-rate limit for this endpoint. It fails `401` (`AuthError`) for a bad key
and `403` (`EntitlementError`, "OpenCode Go subscription required") for a key
whose workspace has no Go subscription; plain Zen (`/zen/v1/usage`) answers `404`
— this endpoint is Go, Go Plus and Go Teams only. The answer names no plan and
no balance.

## Design

### 1. A reader table

`PollsUsage` answers two questions today — does this provider publish a polled
reading, and where is it read from — and `fetch` answers the second with
hardcoded Ollama names (`ollamaBalancePath`, `ollamaReading`). A third provider
would add a third branch to both.

The polled readers become one table, so a reader is the only place a provider's
path and its body shape live:

```go
// usageReader reads one provider's polled usage: it recognises the configured
// provider and reads its endpoint's answer.
type usageReader struct {
	// polls reports whether pc is this reader's provider.
	polls func(pc config.ProviderConfig) bool
	// path is the endpoint's path, appended to the base URL.
	path string
	// read turns one 2xx body into a reading, or nil when it named nothing
	// this build can read.
	read func(name string, body io.Reader, observedAt time.Time) (*schema.UsageReading, error)
}
```

`usageReaders` lists Ollama Cloud's reader, then opencode-go's.
`usageReaderFor(pc)` returns the first reader whose `polls` accepts `pc`, and
`PollsUsage(pc)` is `usageReaderFor(pc) != nil`, so "publishes a reading" and
"is read from here" cannot disagree. `fetch` builds `base + reader.path` and
calls `reader.read`. Caching, the one-minute hold, the 429 `Retry-After` hold,
the key handling, the 10-second timeout and the newest-reading-or-error return
are unchanged and shared.

The file split:

| File | Holds |
| --- | --- |
| `internal/llm/provider/usage_poll.go` | `UsagePoller`, `Poll`, `fetch`, `retryAfterOf`, `httpClient`, `now`, `usagePollInterval`, `usagePollTimeout`, `usageCurrency`, the shared labels (`usageLabelSession`, `usageLabelWeek`, `usageLabelMonth`, `usageLabelIncluded`, `usageLabelPurchased`), `usageReader`, `usageReaderFor`, `PollsUsage` |
| `internal/llm/provider/usage_ollama.go` | `ollamaCloudHost`, `ollamaBalancePath`, `ollamaReading` and the JSON field helpers (`objectField`, `numberField`, `optionalNumber`, `timeField`), moved unchanged |
| `internal/llm/provider/usage_opencode.go` | new: `opencodeGoHost`, `opencodeGoUsagePath`, `opencodeGoReading`, and `stringField` (one field decoded as a string, reporting whether it was one — the shape `status` needs) |

No behaviour of the Ollama Cloud reader changes.

### 2. The opencode-go reader

- **Recognition** is by base URL, never by provider name — the same rule as
  Ollama Cloud's, because the connect flow lets a person rename a provider and
  point it anywhere. It matches an `openai_compatible` provider whose base URL's
  host is `opencode.ai` (or a subdomain, as `OpenAICompatible.isOpencode`
  matches) and whose path holds `/go/` — the template's `/zen/go/` or the
  documented `/inference/go/`. Plain Zen (`/zen/v1`) is excluded because it
  answers `404`, and `openscale.so` is a different provider.
- **Path** is `/usage`, appended to the configured base URL, so
  `https://opencode.ai/zen/go/v1/usage`.
- **Request** is `GET` with `Authorization: Bearer <provider key>` and
  `Accept: application/json`. The key is resolved by the existing
  `ResolveAPIKey`, travels in the header only, and enters no error sentence,
  URL or log line.
- **Reading:** `usage.rolling`, `usage.weekly`, `usage.monthly`, in that order,
  each read on its own. A part that is absent, not an object, or carries a field
  of the wrong type is that part absent, never the whole answer an error.

  | Field | Reading |
  | --- | --- |
  | `percent` | `UsageWindow.Used = clampUsed(percent / 100)` |
  | `resetsAt` | `UsageWindow.ResetsAt`, parsed as RFC 3339 (fractional seconds included) |
  | `status` | `UsageWindow.Limited`, see §3 |
- **Labels** are the provider's own lengths in words, as U1 requires:
  `rolling` → `5 hours`, `weekly` → `week`, `monthly` → `month`, reusing the
  existing `usageLabelSession`, `usageLabelWeek` and `usageLabelMonth`.
- **No window at all** that this build can read is a `nil` reading, which the
  poller turns into its "carried no window" error.
- The answer names no plan and no balance, so the reading carries neither.

### 3. `limited` on a window

opencode-go can report a window as `rate-limited` before `percent` reaches 100,
and no other provider reports a status at all. A window gains the provider's own
status:

- `schema.UsageWindow.Limited *bool`.
- `acpwire.UsageWindow.Limited *bool`, `json:"limited,omitempty"`, copied by
  `usageWindowsWire`.
- `status` is `rate-limited` → `true`; `ok` → `false`; absent or a string this
  build does not know → `nil`.

`nil` is the absent case, per the schema's own rule that a field the provider did
not report is absent rather than zero: it reads as "not limited", and no reader
derives `Limited` from `Used == 1`. Codex's and Ollama Cloud's windows leave it
`nil`. The bridge contract and the Studio's model are the UI design's work
(`usage-ui-design.md` §3), because no bridge route carries a reading today.

### 4. Error sentences

`403` is an error sentence like any other failure, and is no special state: a key
with no Go subscription reads as `opencode-go: usage endpoint answered 403
Forbidden`, beside the provider, for the ordinary minute. `401` reads the same
way. The two sentences in `fetch` and `Poll` that hardcode "balance endpoint"
and "balance answer carried no balance or window" become provider-neutral: "usage
endpoint answered …" and "usage answer carried no window". A `429` still holds
the next poll for its `Retry-After`, floored at the ordinary minute.

## Decisions & trade-offs

1. **A reader table over a second branch in `fetch`** — one place per provider
   holds its path and body shape, and U2's "adding one later is a new reader and
   nothing else" stays true. The cost is moving the Ollama names out of the
   shared file.
2. **`limited` as a pointer on the window** — the reading must keep "the provider
   did not report this" apart from "the provider said not limited", which a plain
   bool cannot. Only opencode-go sets it, so today the field is unused, and its
   first consumer is the UI design.
3. **`403` as an error sentence** — a provider that answers 403 fails its poll
   like any other, so no new poller state and no new client-facing state; the
   price is that a key that will never have usage reads as a broken poll.
4. **Recognition by base URL, not name** — a renamed provider still works and a
   provider pointed at another host is not polled. The cost is that a reverse
   proxy in front of opencode.ai gets no reading.
5. **A `5 hours` label for `rolling`** — the provider's docs define `rolling` as
   the 5-hour window, so the label is the provider's length in words rather than
   a Marshal name.

## Assumptions

- `https://opencode.ai/zen/go/v1/usage` and
  `https://opencode.ai/inference/go/v1/usage` answer the same body: both were
  read live and matched.
- `percent` is the fraction used, not remaining: the docs say so and two probes
  minutes apart read 4 then 5 on `rolling`.
- The one-minute hold is a safe cadence: the docs state no rate limit for this
  endpoint, so the hold that Ollama's 10-a-minute limit justified is used
  unchanged.
- A `resetsAt` before the 5-hour window starts (the docs report one five hours
  out) is shown as given, not suppressed.
- `Rolling` means a 5-hour window even though the provider calls it "rolling";
  the docs define it as the 5-hour limit.

## Non-goals

- Any TUI, `/usage` or Studio surface, and the bridge's route: the UI design.
- The factory's provider pause and near-limit refusal (U6): unchanged.
- A plan name (Go from Go Plus from Go Teams), balances, or the `/api/usage`
  spend history.
- `turn_metrics`, and readings from inference responses (the provider documents
  no usage headers).
- Readers for other providers.
- A per-key rate limit of this endpoint.

## Acceptance

1. With opencode-go configured, `config/provider_usage` for it answers three
   windows — `5 hours`, `week`, `month` — with used fractions and reset times,
   and `limited` only when the endpoint says `rate-limited`.
2. `PollsUsage` is true for `https://opencode.ai/zen/go/v1` and
   `https://opencode.ai/inference/go/v1`, and false for
   `https://opencode.ai/zen/v1`, `https://openscale.so/...` and a local Ollama
   daemon.
3. `go test ./internal/llm/provider/... ./internal/acp/...` passes, including
   `usage_opencode_test.go` and the `limited` round trip through
   `usageWindowsWire`.

## Open questions

None.
