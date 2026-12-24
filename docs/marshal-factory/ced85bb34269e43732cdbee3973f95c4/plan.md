# When an external agent's account reaches its limit: implementation plan

**Goal.** A Claude account at its limit pauses the work on it until the limit resets, and nobody has to step in.

**Spec.** `docs/external-agent-limits/feature-spec.md` (A1 to A8).

**Base commit.** `5d8b6c395` on `main`, with "External agents in the factory: four gaps" and "Priority routing 2" merged.

**Non-goals.** Routing lists for external agents, plan usage readings, per-person accounts.

**Assumptions.**

- ACP's code for a used-up quota is `-32003`. Claude's adapter answers `session/prompt` with it when the account rejected
  the request, with data
  `{"poolId": "plan", "meterId": "five_hour", "resetsAt": "2026-12-24T23:00:00.000Z", "errorKind": "rate_limit",
  "rateLimit": {…}}`. `resetsAt` and `poolId` may be missing. A single model's weekly limit has the `poolId`
  `seven_day_opus`, `seven_day_sonnet` or `seven_day_<model>`; the account's own are `plan` and `extra_usage`.
- Its other failures are `-32603`, with `errorKind` in the data. `rate_limit` there is a burst, and `overloaded` is the
  service being full.
- `decodeResponseError` in `internal/acpclient/rpc/conn.go` drops an error's data unless it is an `*acpwire.Error`.
  Marshal's own errors go through the same function.
- `resultOrError` in `internal/acp/turn.go` turns a failed run into code `-32000` with
  `server error: turn failed: <text>`. `jsonRPCError.Data` is copied into the response.
- The bridge keeps that data: `childError.Data` in `web/bridge/child.go`.
- `dispatch` settles a turn `factoryProviderLimitOf` recognises with `settleProviderLimited`, which already parks the
  worker, frees the lane and resumes the same step. `pauseProvider` caps a named wait at one hour.
- `factoryRouteProvider` answers "" for a route that names an agent.
- The gaps plan makes `providerDisplayName('agent:claude')` read `Claude agent`, and records usage under `agent:claude`.

## Contracts

```go
// internal/acpclient/rpc/conn.go — Error gains, last:

// Data is the error's structured payload, or nil when it carried none.
Data json.RawMessage

// DataError is Errorf with a structured payload, for a handler's answer.
func DataError(code int, message string, data json.RawMessage) error
```

```go
// internal/acpwire/agentlimit.go — a new file:

// AgentLimit says a turn failed because an external agent's account or service
// refused it for now. It travels as {"agentLimit": …} in the data of
// session/prompt's error. web/bridge decodes the same shape.
type AgentLimit struct {
	// Agent is the agent's configured name.
	Agent string `json:"agent"`
	// Model is set when only that model is limited: the value of the session's
	// model option.
	Model string `json:"model,omitempty"`
	// Exhausted is true for a used-up account, false for a short refusal.
	Exhausted bool `json:"exhausted,omitempty"`
	// ResetsAt is when the account can run again, or nil when the agent did not
	// say.
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
}
```

```go
// internal/extagent/limit.go — a new file:

// LimitError is a turn the agent's account or service refused for now.
type LimitError struct {
	Limit acpwire.AgentLimit
	// Title names the agent and Message is its own sentence.
	Title, Message string
}

// Error is "<Title> has reached its usage limit: <Message>", or "<Title>
// cannot take more work right now: <Message>" for a short refusal.
func (e *LimitError) Error() string
```

```go
// web/bridge/factory_provider_limits.go — FactoryProviderLimitedError gains,
// directly after RetryAfter:

// Until is when an external agent's account can run again, or zero. It is the
// account's own time, so it is not held to factoryProviderPauseMax.
Until time.Time

// factoryAgentProvider is the name an external agent is paused under:
// "agent:claude", or "agent:claude/opus" for one model of it. No provider's
// configured name holds a colon.
func factoryAgentProvider(agent, model string) string

// factoryRoutePauses are the names a pause of any of which stops the role's
// route: its provider, or its agent and its agent's model.
func factoryRoutePauses(i FactoryItem, role string) []string
```

## Task 1 — The engine recognises a limit

**Goal.** A6 and A7, up to the end of the agent process.

**Files.** `internal/acpclient/rpc/conn.go`, `internal/acpclient/rpc/conn_test.go`, `internal/acpwire/agentlimit.go`
(new), `internal/extagent/limit.go` (new), `internal/extagent/limit_test.go` (new), `internal/extagent/engine.go`,
`internal/acp/turn.go`, `internal/acp/turn_test.go`.

**Steps.**

1. Add `Error.Data` and fill it in `decodeResponseError`. Add `DataError`, and have `answerError` send its data. An
   `*acpwire.Error` still travels and decodes as today.
2. In `limit.go`, read an `*rpc.Error` into a `LimitError`:
   - code `-32003`: `Exhausted` is true;
   - code `-32603` whose data has `errorKind` `rate_limit` or `overloaded`: `Exhausted` is false and there is no reset time;
   - anything else is not a limit. The message's text is never read.
   `ResetsAt` is `resetsAt` parsed as RFC 3339, and dropped when it does not parse or is not after the engine's clock.
   `Model` is the session's `model` option when `Exhausted` and `poolId` starts with `seven_day_`, and empty when that
   option is not known.
3. In `lostTurn`, directly after the sign-in check, answer that `LimitError`. The connection stays open and the turn is
   not uncertain. Redact the message with `redact.Secrets`.
4. In `resultOrError`, before the general failure: a `*extagent.LimitError` anywhere in the chain gives the same
   `serverErrorf("turn failed: %v", …)` error with `Data` set to `{"agentLimit": …}`. If `internal/acp` must not import
   `internal/extagent`, declare the error type in `acpwire` instead and keep its name.

**Tests.**

- `TestAnErrorsDataIsKept` and `TestAHandlersDataIsAnswered` in `rpc`.
- `TestAUsedUpAccountIsALimit`: the agent, the reset time and the sentence.
- `TestAModelsOwnLimitNamesTheModel`: `seven_day_opus` with the model option `opus`; `plan` names none.
- `TestABurstIsAShortRefusal`: `rate_limit` and `overloaded` under `-32603`.
- `TestAnotherErrorIsNotALimit`: `-32603` with no data and a message that says "usage limit".
- `TestAPastResetTimeIsDropped`
- `TestALimitKeepsTheConnection`: the next turn does not dial again.
- `TestResultOrErrorCarriesAnAgentLimit`

**Verify.** `go test -race ./internal/extagent/... ./internal/acpclient/... -count=1`,
`go test ./internal/acp -run 'ResultOrError|External' -count=1`

**Commit.** `External agent limits: Task 1 — the engine`, ending with the line `Plan-step: 1`

## Task 2 — The factory pauses the agent

**Goal.** A1 to A5 and A8.

**Files.** `web/bridge/factory_provider_limits.go`, `web/bridge/factory_provider_limits_test.go`,
`web/bridge/factory_agent_limits_test.go` (new), `app/lib/src/model/provider_words.dart`,
`app/test/model/provider_words_test.dart`.

**Steps.**

1. `factoryProviderLimitOf` first looks for a `*childError` with code `-32000` whose data holds an `agentLimit` with an
   `agent`. It answers `Provider: factoryAgentProvider(agent, model)`, `Until` from `resetsAt`, and the error as `Cause`.
   Everything after that is unchanged, so a message alone is still read only for providers.
2. In `pauseProvider`, a non-zero `Until` sets the pause to one minute after it, whether or not the agent is already
   paused, but never shortens a pause. It is held to eight days from now. Strikes count as today. With no `Until`, the
   existing backoff applies.
3. `factoryProviderReason` gives the agent's sentence without the `jsonrpc error -32000: server error: turn failed: `
   prefix.
4. `factoryRoutePauses` reads the approved route with `factoryAgentRouteOf` when it names an agent. It answers the agent's
   name and, when the route sets a `model` option, the agent's name with that model.
5. In `providerWait`, where a queued item's provider is looked up, test each name `factoryRoutePauses` gives for the
   implementer, and answer the one that ends last. Leave `factoryRouteProvider` as it is: its other callers read plan
   usage and must not get an agent's name.
6. Do not hold a started item for its reviewer's agent. Its review turn is refused once, and then waits for the pause as
   any limited turn does.
7. `providerDisplayName('agent:claude/opus')` answers `Claude agent (opus)`.

**Tests.** Use `newRefusalWorld` and `limitedItem` as the tests beside them do.

- `TestAnAgentLimitPausesTheAgentUntilItResets`: a reset three hours away, the worker parked, no round kept, no decision.
- `TestAWeeklyResetIsNotCutToAnHour`
- `TestAnAgentLimitWithNoTimeBacksOff`
- `TestALaterResetLengthensAPauseAndAnEarlierOneDoesNot`
- `TestAQueuedItemOnAPausedAgentWaits`, with items on another agent and on a model that do not.
- `TestAModelsLimitLeavesTheAgentsOtherModels`
- `TestAReviewersAgentLimitWaits`: the review runs again on the same head after the pause.
- `TestAFailedTurnWithNoLimitDataStaysUncertain`
- a Dart test for the name.

**Verify.** `go test -race ./web/bridge -run 'Limit|Provider|Pause|Agent' -count=1`, and in `app/` the provider words'
tests.

**Commit.** `External agent limits: Task 2 — the pause`, ending with the line `Plan-step: 2`

## Final verification

- `go vet ./...`, `gofmt -l internal web cmd`
- `go test ./internal/extagent/... ./internal/acpclient/... ./internal/acp/... ./web/...`
- in `app/`: `dart format lib test`, `flutter analyze` and the app's tests
- `git diff --check`

**Integration note.** Pauses are kept in memory, as they are for providers. After a daemon restart one turn is refused
again and sets the pause again. No setting and no contract type changes.
