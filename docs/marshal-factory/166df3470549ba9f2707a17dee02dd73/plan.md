# Claude's plan usage in the Studio: implementation plan

**Goal.** Claude Agent's five-hour and weekly use is in the Studio's usage answer and screens.

**Spec.** `docs/external-agent-usage/feature-spec.md` (U1 to U5).

**Base commit.** `fbfffeae4` on `main`, with "External agents: four gaps from the first trial" merged. That plan makes
`providerDisplayName('agent:claude')` read `Claude agent`.

**Non-goals.** Holding factory work on a reading, prices, other agents, accounts for each person.

**Assumptions.**

- `(*Host).providerUsage` in `internal/acp/service/providers.go` builds the answer of `config/provider_usage`. The bridge's
  control agent calls it with `poll` true, and project children with `poll` false.
- `planUsageHolder.record` in `web/bridge/planusage.go` keeps any provider name it is sent, so the bridge needs no change.
- `ResolveProgram` and `Environment` in `internal/extagent/process.go` give the program's path and its whole environment.
- `claude -p --input-format stream-json --output-format stream-json --verbose --setting-sources "" --no-session-persistence`
  reads one JSON object a line. Sent `initialize` and then `get_usage` as control requests, it answers both and starts no turn.
  Observed with 2.1.357. The second answer, shortened:

```json
{"type":"control_response","response":{"subtype":"success","request_id":"2","response":{
  "subscription_type":"pro","rate_limits_available":true,
  "rate_limits":{"five_hour":{"utilization":48,"utilization_precise":48,"resets_at":"2026-12-24T16:20:00+00:00"},
    "seven_day":{"utilization":35,"utilization_precise":34.1,"resets_at":"2026-12-27T13:00:00+00:00"},
    "seven_day_opus":null,"seven_day_sonnet":null}}}}
```

  With no sign-in, `rate_limits_available` is false and `rate_limits` is null.

## Contracts

```go
// internal/extagent/catalog.go — Known gains:

	// Usage is how the agent's own program reports plan usage: "claude" for
	// Claude Code. Empty means it does not.
	Usage string

// internal/extagent/usage.go (new)

// ErrUsage is an agent whose program did not report plan usage in a form
// Marshal knows.
var ErrUsage = errors.New("external agent: plan usage was not reported")

// ReadUsage asks the agent's own program for its account's plan usage. It
// sends no message, runs in dir and ends the program before it returns. It
// answers nil and no error for an agent that reports none and for an account
// without plan limits.
func ReadUsage(ctx context.Context, name string, cfg config.ExternalAgentConfig, dir string) (*schema.UsageReading, error)

// claudeUsage reads the payload of a get_usage answer. It is pure.
func claudeUsage(payload json.RawMessage, now time.Time) (*schema.UsageReading, error)

// internal/acp/service/agent_usage.go (new)

// agentUsageInterval is how long one agent's reading stands before its program
// is asked again, whether or not the last ask worked.
const agentUsageInterval = 5 * time.Minute

// agentUsageName is the name a reading is reported under: "agent:claude".
func agentUsageName(agent string) string

// agentUsages holds each configured agent's newest reading.
type agentUsages struct { /* mu, readings and ask times by agent */ }

// read answers an entry for each configured agent that reports usage, asking
// those whose reading is older than agentUsageInterval. Agents are asked at the
// same time, each for at most ten seconds.
func (u *agentUsages) read(ctx context.Context, cfg config.Config) []acpwire.ProviderUsage
```

## Task 1 — Read it from the program

**Goal.** U2 and U4 for one agent.

**Files.** `internal/extagent/catalog.go`, `internal/extagent/usage.go` (new), `internal/extagent/usage_test.go` (new).

**Steps.**

1. Set `Usage: "claude"` on the claude entry. `ReadUsage` finds the entry by the config's command, as `catalogFor` in
   `internal/acp/external_agents.go` does. Move that lookup into `extagent` if it cannot be called from there, and keep one.
2. Start the resolved program with the arguments above. Its environment is `Environment(cfg, os.LookupEnv)` without the
   variables that start with `CLAUDE_CODE_`, unless the entry sets them. Start it in a process group of its own, as
   `StartProcess` does, so that ending it ends what it started. Reuse that code where it fits.
3. Write the two control requests, the second with `"subtype":"get_usage","skip_behaviors":true`. Read lines until the answer
   with the second request's ID, ignoring other messages. Read at most 1 MiB. Then close its input and end it.
4. `claudeUsage` maps `five_hour`, `seven_day`, `seven_day_opus` and `seven_day_sonnet` to the windows `5 hours`, `week`,
   `week, Opus` and `week, Sonnet`. The use is `utilization_precise`, or `utilization` when that is null, divided by 100. Limited
   is true when `utilization` is 100 or more and otherwise absent. The plan is `subscription_type`, and the source is `poll`.
   A window that is null, or has no utilization, is left out.
5. An error answer, an unknown shape, no windows at all while limits are available, and a program that ends early are
   `ErrUsage`. Log the cause at debug level without the payload.

**Tests.** The fake program is the test binary run again with a marker variable. `TestReadUsageAsksWithoutATurn` checks the
lines it was sent. Also `TestReadUsageEndsTheProgram`, `TestReadUsageStopsAtItsDeadline`,
`TestReadUsageLeavesOutClaudeCodesOwnVariables`, `TestClaudeUsageReadsItsWindows`,
`TestClaudeUsageWithoutPlanLimitsIsNoReading`, `TestClaudeUsageOfAnUnknownShapeIsAnError`.

**Verify.** `go test ./internal/extagent -run 'Usage' -race -count=1`

**Commit.** `external agents: read an account's plan usage`, ending with the line `Plan-step: 1`.

## Task 2 — Report it with the providers

**Goal.** U1, U3 and U4 in the daemon's answer.

**Files.** `internal/acp/service/agent_usage.go` (new), `internal/acp/service/agent_usage_test.go` (new),
`internal/acp/service/providers.go`, `internal/acp/service/service.go`.

**Steps.**

1. The host holds one `agentUsages`, with the read function as a field, so a test starts no program.
2. In `providerUsage`, when `poll` is true and `only` is empty, add its entries after the providers'. With `poll` false no
   program is started and nothing is added. `only` still names a provider.
3. A failed ask gives the last reading with `Claude Agent did not report its plan usage` as its error, naming the agent by its
   title. With no reading yet, no entry is made. An agent that is removed or renamed in the config loses its reading.
4. The lock is not held while a program runs. Two callers at once start one program.

**Tests.** `TestAgentUsageIsListedAfterProviders`, `TestAgentUsageAsksEveryFiveMinutes`,
`TestAgentUsageKeepsItsReadingWhenAnAskFails`, `TestAgentUsageIsNotPolledByAChild`,
`TestAgentUsageAsksOnceForTwoCallers`.

**Verify.** `go test ./internal/acp/... -run 'Usage' -race -count=1`

**Commit.** `usage: report an external agent's plan beside the providers`, ending with the line `Plan-step: 2`.

## Task 3 — Name it in the Studio

**Goal.** U1 on screen.

**Files.** `app/lib/src/ui/shell/plan_usage.dart`, `app/lib/src/ui/settings/usage_section.dart` and
`app/lib/src/model/provider_usage_model.dart` where they name a provider, and their tests under `app/test/`.

**Steps.**

1. Find every place that shows a reading's `provider` as text, and show `providerDisplayName` of it. Keep the raw name as the
   key. If a row already goes through that function, leave it.
2. Check that the small meter in the bar chooses between readings in the same way for an agent's. Change nothing if so.
3. Add an `agent:claude` reading to the fixture the usage popover's tests use.

**Tests.** `the usage popover names Claude agent`, `a failed Claude reading keeps its bars`.

**Verify.** The app's `test/ui/shell` and `test/ui/settings` folders, and `test/design_rules_test.dart`.

**Commit.** `studio: Claude's plan usage`, ending with the line `Plan-step: 3`.

## Final verification

```bash
gofmt -l internal
go vet ./internal/extagent/... ./internal/acp/...
go test ./internal/extagent/... ./internal/acp/... ./web/bridge -run 'Usage|External|Agent' -count=1
cd app && dart format --output=none --set-exit-if-changed lib test && flutter analyze
```

Then the app's whole test suite. No test may start the real `claude`.

**Integration note.** Accounts for each person (`docs/team-accounts/`) come after this. They add names such as
`agent:claude@sam` to what `agentUsages.read` goes through.
