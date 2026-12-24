# External agents in the factory, four gaps: implementation plan

**Goal.** A Claude worker's running command, waiting time, tokens and build settings are all right.

**Spec.** `docs/external-agent-gaps/feature-spec.md` (G1 to G5).

**Base commit.** `5d8b6c395` on `main`.

**Non-goals.** Pricing, plan usage, account limits, any change to Marshal's own workers' behaviour.

**Assumptions.**

- `RunningSubject` in `internal/viewmodel/rows.go` answers a live call's path, else the first line of `Args`. An external
  agent's `Args` are the engine's own JSON object with `title`, `path` and `command` (`callState.argsJSON` in
  `internal/extagent/transcript.go`), so the JSON itself is shown. `wireActive` in `internal/viewmodel/wire.go` falls back
  to `a.Args` for `Target` in the same way.
- `ToolTarget` in `internal/viewmodel/describe.go` already names a finished call properly.
- Claude's adapter opens a shell call with the title `Terminal` while its input is still streaming, and sends the command
  as the title and in `rawInput` once it is complete. `transcript.toolUpdate` already passes that on.
- `factoryWorkersAsking` in `web/bridge/factory_worker_ask.go` reads the requests an item's live workers are parked on.
- `factoryTimelineDecisions` in `web/bridge/factory_timeline.go` builds the person spans, and `factoryTimeline` cuts them
  out of the work beneath.
- Claude's adapter answers `session/prompt` with
  `{"stopReason": …, "usage": {inputTokens, outputTokens, cachedReadTokens, cachedWriteTokens, totalTokens},
  "_meta": {"quota": {"model_usage": [{"model": …, "token_count": {inputTokens, cachedInputTokens, cachedWriteTokens,
  outputTokens, …}}]}}}`. The counts are for that turn. `inputTokens` leaves the cached tokens out, while Marshal's
  `PromptTokens` includes them. The rows in `model_usage` include subagents, so they are the fuller total.
- `newUsageRows` in `internal/acp/turn.go` sends every new `turn_metrics` row to the bridge at the end of a turn, so a row
  written before `Engine.Run` returns reaches the ledger with no further change.
- `Environment` in `internal/extagent/process.go` passes only `inheritedEnv` and what the person's configuration names.
  `workerTmpEnv` (`web/bridge/worker_tmp.go`) and `factoryWorkerEnv` (`web/bridge/worker_env.go`) set a worker process's
  variables. Item "short temporary folder" changes the folder's path only.

## Contracts

```go
// internal/extagent/engine.go — Deps gains, last:

// Report receives what each turn used, once, before Run returns. nil keeps
// nothing.
Report func(TurnReport)
```

```go
// internal/extagent/usage.go — a new file:

// TurnReport is one turn's use of the agent, for the session's metrics.
type TurnReport struct {
	StartedAt time.Time
	Duration  time.Duration
	// Model is the model that used the most tokens, as the agent names it, or
	// the session's model option when the agent named none.
	Model string
	// PromptTokens counts the whole prompt, cached tokens included, as
	// Marshal's own turns count it.
	PromptTokens, CompletionTokens, CacheReadTokens, CacheWriteTokens int
	// Known is false when the agent reported no counts for the turn.
	Known bool
	// Outcome is "answered", "cancelled" or "failed".
	Outcome string
	// Driver is the factory step the turn ran for, zero for a person's turn.
	Driver acpwire.UsageDriver
}
```

```go
// internal/extagent/process.go:

// agentEnvVar names the variables a worker's environment carries for its
// agent, separated by commas. The bridge sets it (web/bridge/worker_env.go,
// which cannot import this package); an ordinary session has none.
const agentEnvVar = "MARSHAL_AGENT_ENV"
```

```go
// web/bridge/worker_env.go:

// workerAgentEnvVar is internal/extagent's agentEnvVar: the names of the
// variables an external agent is given beside its ordinary ones.
const workerAgentEnvVar = "MARSHAL_AGENT_ENV"
```

```go
// web/bridge/factory_worker_ask.go:

// The history kinds a worker's wait for a permission is journalled under. Both
// carry the step's effect id.
const (
	factoryEventWorkerPermission        = "worker_permission"
	factoryEventWorkerPermissionSettled = "worker_permission_settled"
)

// recordWorkerPermissions journals, for every item the factory owns, a
// permission its worker started or stopped waiting for since the last pass.
func (c *FactoryController) recordWorkerPermissions(ctx context.Context) error
```

## Task 1 — A running call is named properly

**Goal.** G1.

**Files.** `internal/viewmodel/rows.go`, `internal/viewmodel/wire.go`, `internal/viewmodel/rows_test.go`,
`internal/viewmodel/wire_test.go`.

**Steps.**

1. In `RunningSubject`, before the arguments' first line is read: when the call's name starts with `ext.`, decode `Args`
   as an object and answer the first of `command`, `path` and `title` that is a non-empty string, its first line only. For
   `ext.execute`, skip `title`. When none is left, or `Args` does not decode, answer an empty string. An empty subject is
   right there: the row's verb already says a command is running.
2. In `wireActive`, a call whose name starts with `ext.` and that has no path takes `RunningSubject`'s answer as its
   `Target`. Every other call is unchanged.

**Tests.** `TestRunningSubject` gains the cases below. `TestARunningExternalCallHasNoRawTarget` checks `wireActive`'s
`Target`.

- an external command shows its command
- an external command that has only a title shows nothing
- an external search shows its title
- arguments that do not decode show nothing

**Verify.** `go test ./internal/viewmodel/... ./internal/app/tui/... -count=1`

**Commit.** `External agent gaps: Task 1 — a running call's name`, ending with the line `Plan-step: 1`

## Task 2 — Waiting for a permission is a person's time

**Goal.** G2.

**Files.** `web/bridge/factory_worker_ask.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_timeline.go`,
`web/bridge/factory_worker_permission_test.go` (new), `web/bridge/factory_timeline_test.go`,
`app/lib/src/model/work_item_model.dart`, `app/test/model/work_item_model_test.dart`.

**Steps.**

1. Write `recordWorkerPermissions`. It visits items as `refuseWorkerRequests` does: skip a state `factoryOwnsState`
   refuses, carry on past `ErrFactoryConflict`, log any other item error. For one item, a wait is *open* when the newest
   history entry of either kind is `worker_permission`.
   - Not open, and a worker holds a request of kind `contract.PendingApproval`, and the last effect is `dispatched` with
     that worker: append `worker_permission` with the effect's id and the request's `Text` as the message.
   - Open, and no worker holds an approval, or the last effect is no longer the one the entry names: append
     `worker_permission_settled` with the same effect id.
   Each entry's `At` is `c.now()`. At most one entry per item and pass.
2. Call it as a pass step named `recordWorkerPermissions`, directly after the `refuseWorkerRequests` step and before the
   journal is listed, so a request the factory answers itself is never recorded.
3. In `factoryTimelineDecisions`, before its spans are sorted, add one `person` span per `worker_permission` entry, with
   the entry's effect id. It ends at the next `worker_permission_settled` for that effect, or where the effect ended
   (`factoryTimelineCompleted`), whichever is first. With neither, it is open while the effect is dispatched, and is left
   out otherwise.
4. In `work_item_model.dart`, beside `provider_limited`: `worker_permission` reads
   `The worker asked for your permission: <message>` (without the colon and message when it is empty), and
   `worker_permission_settled` reads `The worker's permission request was answered`.

**Tests.**

- `TestAPermissionWaitIsJournalledOnce`: three passes while the request is parked write one entry.
- `TestAnAnsweredPermissionSettlesTheWait`
- `TestARequestTheFactoryAnswersIsNotAWait`: a reviewer's `mode.request`.
- `TestAQuestionIsNotAPermissionWait`
- `TestTimelinePermissionWaitIsAPersons`: a 30-minute step with a 10-minute wait is 20 minutes working, 10 person.
- `TestTimelineAnOpenPermissionWaitEndsWithItsStep`
- a Dart test for the two sentences.

**Verify.** `go test -race ./web/bridge -run 'Permission|Timeline|WorkerAsk|WorkerRequest' -count=1`, and in `app/` the
work item model's tests.

**Commit.** `External agent gaps: Task 2 — permission waits`, ending with the line `Plan-step: 2`

## Task 3 — Each turn records its tokens

**Goal.** G3 and G4.

**Files.** `internal/extagent/usage.go` (new), `internal/extagent/usage_test.go` (new), `internal/extagent/conn.go`,
`internal/extagent/engine.go`, `internal/extagent/extagenttest/agent.go`, `internal/app/external.go`,
`internal/app/runtime.go`, `internal/app/external_test.go`, `app/lib/src/model/provider_words.dart`,
`app/test/model/provider_words_test.dart` (new).

**Steps.**

1. `conn.prompt` decodes `usage` and `_meta.quota.model_usage` beside `stopReason` and answers them with it. A part that
   is missing or does not decode is treated as not reported and never fails the turn.
2. Turn them into counts in `usage.go`. Sum the `model_usage` rows when there are any, and otherwise use `usage`.
   `PromptTokens` is input plus cache reads plus cache writes. `Known` is false when both are missing.
3. In `Engine.turn`, call `deps.Report` once for a prompt that was sent, before `turn` returns. That includes a cancelled
   turn whose answer arrived in time, and a turn that failed. A turn refused before the prompt reports nothing. The
   outcome is `answered` for a turn that ended, `cancelled`, or `failed`. The driver comes from
   `acpwire.UsageDriverFromContext(ctx)`.
4. Give `newExternalEngine` the project id, which both callers in `runtime.go` have. Its `Report` writes one
   `db.TurnMetricsRow` with `database.InsertTurnMetrics`: `Provider` is `agent:` and the agent's configured name,
   `Requests` and `RequestsKnown` stay zero, `Priced` stays false, and `UsageGaps` is 1 when `Known` is false. A failed
   write is logged and never fails the turn, as in `metricsRecorder`. With no database there is no `Report`.
5. `extagenttest.Turn` gains a way for a scripted turn to set the usage its answer carries.
6. `providerDisplayName('agent:claude')` answers `Claude agent`. Other names are unchanged.

**Tests.**

- `TestATurnReportsItsTokens`: cached tokens are counted in the prompt.
- `TestATurnWithSubagentsReportsTheirTokens`: two `model_usage` rows are summed, and the larger one names the model.
- `TestATurnWithNoCountsSaysSo`
- `TestACancelledTurnReportsOnce`
- `TestARefusedTurnReportsNothing`
- `TestAnExternalTurnIsStoredWithItsDriver` in `internal/app`: the stored row names the item, effect and phase.
- a Dart test for the name.

**Verify.** `go test -race ./internal/extagent/... -count=1`,
`go test ./internal/app ./internal/acp -run 'External|Usage|Telemetry' -count=1`

**Commit.** `External agent gaps: Task 3 — tokens`, ending with the line `Plan-step: 3`

## Task 4 — The worker's environment reaches its agent

**Goal.** G5.

**Files.** `internal/extagent/process.go`, `internal/extagent/process_test.go`, `web/bridge/worker_env.go`,
`web/bridge/worker_tmp.go`, `web/bridge/worker_env_test.go`.

**Steps.**

1. `workerTmpEnv` also appends `MARSHAL_AGENT_ENV=GOTMPDIR`. `factoryWorkerEnv`, when the host sets variables, appends
   the variable last with those names and `GOTMPDIR`, sorted and joined by commas. `TMPDIR` is already passed.
2. `Environment` inherits each name `agentEnvVar` lists, after `inheritedEnv` and before `EnvPass`, so the person's own
   configuration still wins. Skip an empty name and one that starts with `MARSHAL_`. The variable itself is not passed.
3. A factory worker runs this repository's tests with the variable set. `TestEnvironmentPassesOnlyTheList` therefore
   clears it with `t.Setenv(agentEnvVar, "")` first.

**Tests.**

- `TestEnvironmentPassesWhatTheWorkerWasGiven`: `GOFLAGS` and `GOTMPDIR` are passed, and a listed `MARSHAL_DATA_DIR` is not.
- `TestTheAgentsOwnSettingsBeatTheWorkers`
- `TestFactoryWorkerChildGetsHostEnv` also checks the list is `GOFLAGS,GOTMPDIR`.
- `TestOrdinaryAgentChildIgnoresWorkerEnv` still passes unchanged.

**Verify.** `go test ./internal/extagent ./web/bridge -run 'Env|Tmp|Temp' -count=1`

**Commit.** `External agent gaps: Task 4 — the worker's environment`, ending with the line `Plan-step: 4`

## Final verification

- `go vet ./...`, `gofmt -l internal web cmd`
- `go test ./internal/extagent/... ./internal/viewmodel/... ./internal/app/... ./internal/acp/... ./web/...`
- in `app/`: `dart format lib test`, `flutter analyze` and the app's tests
- `git diff --check`

**Integration note.** No setting and no wire type changes. Items already running keep the environment they started with.
Permission waits before this change are not added to old items' timelines.
