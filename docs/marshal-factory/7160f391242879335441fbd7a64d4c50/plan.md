# Provider daily share 1: spread a plan over its days

**Goal:** the factory uses at most a day's share of a provider's week or month, unless a person or urgent work goes over it.
**Spec:** `docs/provider-daily-share/feature-spec.md`, S1 to S16
**Factory key:** `provider-daily-share-1`
**Needs:** nothing
**Base commit:** `de7e584476f143829c4d64d685dbfcdf81bcce10`
**Non-goals:** any screen (`provider-daily-share-2`); holding threads or conversations; stopping a turn that runs; request or token counts of Marshal's own.

**Assumptions, verified at the base:**

- `planUsageHolder` (`web/bridge/planusage.go`) keeps the newest reading of each provider in memory only. `Fleet.askPlanUsage` is where every agent's answer is recorded.
- A reading's windows are labelled by the provider: `5 hours`, `week` and `month` are the ones seen. `Used` is a fraction from 0 to 1.
- `modelsUsage` (`web/bridge/models.go`) relays the control agent's answer unchanged and does not use the holder.
- A full plan already holds factory turns. These read it, each with its own call of `factoryProviderWindow`: `providerHeld`, `poolProviderHeld`, `providerHolds`, `factoryPoolCapacityFor` and `poolProviderWait`. All of them do nothing when `providerLimitPercent` is 100, and `planHoldPossible` says so first.
- `factoryMaySpill` is the rule of the share kept for high priority. It looks at every window.
- A held item keeps no lane, and nothing asks for a new reading while no turn runs. After ten minutes its reading is no longer fresh, and the hold ends. That is right for a plan near its limit and wrong here (S11).
- Readings use the same provider names as `factoryPoolRouteProfile` and `factoryRouteProvider`, `agent:claude` included.

Commit each task with the subject `provider-daily-share-1: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/contract/providerusage.go

// ProviderUsage gains:
	// Day is how the plan's week or month is spread over its days. The bridge
	// sets it. It is absent for a provider that reports neither.
	Day *ProviderDay `json:"day,omitempty"`

// ProviderDay is one plan window spread over its days. Every amount is a
// fraction of the window, 0 to 1.
type ProviderDay struct {
	// Window is the window's own label, "week" or "month".
	Window string `json:"window"`
	// On says the host holds the factory to the share.
	On bool `json:"on"`
	// Share is one day's share, Room what may be used today with what a person
	// added, and Today what was used so far.
	Share float64 `json:"share"`
	Room  float64 `json:"room"`
	Today float64 `json:"today"`
	// Later is about what each later day has when today's room is all used, 0 on
	// the last day.
	Later float64 `json:"later"`
	// DaysLeft counts today.
	DaysLeft int `json:"daysLeft"`
	// Past is what each earlier day of this window used, the oldest first.
	Past []ProviderDayUse `json:"past,omitempty"`
	// Added is how many more days' shares a person added for today.
	Added int `json:"added,omitempty"`
	// Ignored says a person dropped the share until the reset.
	Ignored bool `json:"ignored,omitempty"`
	// Used says today's room is used, so ordinary factory work does not start
	// here. It is false when On is.
	Used bool `json:"used"`
	// Until is when Used ends by itself: the next midnight, or the reset when
	// that is sooner.
	Until time.Time `json:"until"`
}

// ProviderDayUse is what one day used of a window.
type ProviderDayUse struct {
	Date string  `json:"date"` // 2026-12-29, in the host's own time
	Used float64 `json:"used"`
}

// The values of ProviderShareRequest.Action.
const (
	ProviderShareMore   = "more"   // one more day's share, for today
	ProviderShareIgnore = "ignore" // no share until the reset
	ProviderShareBack   = "back"   // undo both
)

// ProviderShareRequest is POST /api/models/usage/share.
type ProviderShareRequest struct {
	Provider string `json:"provider"`
	Action   string `json:"action"`
}

// web/bridge/contract/factory.go

// FactoryProviderBudget gains:
	// DailyShare holds the factory to a day's share of this provider's week or
	// month.
	DailyShare bool `json:"dailyShare,omitempty"`

// FactoryHostSettings gains, after ProviderSpillPercent:
	// UrgentKeepsShare holds urgent work to the daily share too. Absent (false)
	// lets it go over.
	UrgentKeepsShare bool `json:"urgentKeepsShare,omitempty"`

// web/bridge/contract/factory_status.go

// FactoryHold gains:
	// Share says a provider_limit hold is today's share, not a full window.
	Share bool `json:"share,omitempty"`

// A pool row's state, beside FactoryPoolKept:
	FactoryPoolShare = "share" // today's share of its plan is used

// web/bridge/plan_days.go (new)

// planDaysFile is the ledger's name in the daemon's state directory.
const planDaysFile = "plan-days.json"

// planDayMinReset is how much of the reset's own day has to come before the
// reset for that day to count.
const planDayMinReset = 6 * time.Hour

// planDayWindow is what the ledger keeps of one window of one provider.
type planDayWindow struct {
	Label   string    `json:"label"`
	ResetAt time.Time `json:"resetAt"`
	Date    string    `json:"date"`  // the day Start belongs to
	Start   float64   `json:"start"` // used when that day began
	Used    float64   `json:"used"`  // the newest figure
	Past    []contract.ProviderDayUse `json:"past,omitempty"`
}

// planDayProvider is a provider's windows and a person's choices.
type planDayProvider struct {
	Windows map[string]planDayWindow `json:"windows,omitempty"`
	// AddedOn is the day Added counts for.
	AddedOn string `json:"addedOn,omitempty"`
	Added   int    `json:"added,omitempty"`
	// IgnoredUntil is the reset the share is ignored until.
	IgnoredUntil time.Time `json:"ignoredUntil,omitzero"`
}

// planDays is the ledger. Its methods may be called from any goroutine. A
// ledger with no path keeps everything in memory, which is what tests use.
type planDays struct {
	path string
	loc  *time.Location
	mu   sync.Mutex
	recs map[string]planDayProvider
}

// openPlanDays reads the ledger in stateDir. A missing file is an empty one. A
// file it cannot read is moved aside with the suffix .damaged and logged.
func openPlanDays(stateDir string, loc *time.Location) *planDays

// observe takes a new reading's figures.
func (d *planDays) observe(usage contract.ProviderUsage, now time.Time)

// day answers how the provider's plan is spread now, with On and Used false.
// When it has both a week and a month, it answers the one with less room.
func (d *planDays) day(provider string, now time.Time) (contract.ProviderDay, bool)

// choose applies a person's action. It is false for a provider with no window.
func (d *planDays) choose(provider, action string, now time.Time) bool

// planDaysLeft counts the days from now's own day to the reset, today included,
// and at least 1.
func planDaysLeft(now, reset time.Time, loc *time.Location) int

// planDayOf fills in the amounts of one window for now.
func planDayOf(w planDayWindow, p planDayProvider, now time.Time, loc *time.Location) contract.ProviderDay

// web/bridge/factory_provider_usage.go

// factoryPlanUsage gains:
	// day answers how a provider's plan is spread over its days.
	day func(provider string) (contract.ProviderDay, bool)

// factoryProviderHold gains:
	share bool // today's share is used, rather than a window

// providerStop is why no new turn may start on provider now: a window of a fresh
// reading at the host's limit, or today's share, used. The limit comes first.
// tier is asked only when the share is used, because it reads every item.
func (c *FactoryController) providerStop(settings FactoryHostSettings, provider string, tier func() string, now time.Time) (factoryProviderHold, bool)

// itemTier answers the tier of the item's turns when it is asked.
func (c *FactoryController) itemTier(i FactoryItem) func() string
```

In Dart, `BridgeClient` gains `Future<ProviderUsageAnswer> chooseProviderShare(ProviderShareRequest request)`.

## Task 1: The contract and the client

**Goal:** the wire types and the client method exist.
**Files:** `web/bridge/contract/providerusage.go`, `web/bridge/contract/factory.go`, `web/bridge/contract/factory_status.go`, `web/bridge/contract/factory_tags_test.go`, `test/contract/providerusage.json`, `app/lib/src/client/contract.g.dart`, `app/lib/src/client/bridge_client.dart`, `app/test/client/client_calls.dart`, `web/bridge/testdata/studio_requests.json`.

**Steps:**

1. Add the types and fields. In the file comment of `providerusage.go`, say that `Day` is the bridge's own. Pin the new factory tags.
2. Give one provider in the fixture a `day`.
3. Regenerate: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
4. Add the client method and its entry in `client_calls.dart`, and write the requests file with the command `requests_test.dart` prints. The route comes in Task 4.

**Verify:** `go test ./web/bridge/contract/... && cd app && flutter test test/client && flutter analyze`

## Task 2: The ledger

**Goal:** each window's use is known by day, also after a restart.
**Files:** `web/bridge/plan_days.go`, `web/bridge/plan_days_test.go`.

**Steps:**

1. `observe` keeps the windows whose label, in lower case, is `week` or `month` and whose reset is a time after now. It ignores a provider with none.
2. The window is a new one when none is held, when the held reset has passed, or when the reset moved later by more than 12 hours. A new one starts with today's date, no past days, and `Start` at 0 when an earlier one was held, or at the reading's figure when none was: use from before the first reading belongs to no day.
3. In the same window, a new date first adds the earlier day to `Past` with `Used - Start`, and then sets `Start` to the reading's figure. Days nothing was read on are left out of `Past`. A figure below `Start` moves `Start` down to it.
4. Write the file with `coordinatorWriteAtomic`, and only when something changed. A failed write is logged once and does not stop the caller.
5. `planDaysLeft` counts the midnights in `loc` after `now` and no later than `reset` less `planDayMinReset`, and adds 1. Use `time.Date` for each midnight, so a change of the clocks does no harm.
6. `planDayOf`: when the record's date is not today, `Start` counts as `Used`, so nothing was used today yet. With `left = 1 - Start`, `Share = left / DaysLeft`, `Room` is the smaller of `left` and `Share * (1 + Added)`, `Today = Used - Start`, and `Later = (left - Room) / (DaysLeft - 1)`, 0 on the last day. `Added` counts only on `AddedOn`. `Ignored` holds while `IgnoredUntil` is after now. `Until` is the next midnight, or the reset when that is sooner.
7. `more` adds 1 for today. `ignore` sets the reset of the window `day` answers. `back` clears both.

**Tests**, in `Australia/Sydney` unless a case says otherwise:

- `TestPlanDaysLeft`, with a table: a reset at 11:00 and at 05:00 on the last date, a reset at midnight, today being the last day, the day the clocks change.
- `TestPlanDayShareFollowsUse`: 15% then 10% used leaves a 15% share on the third of seven days.
- `TestPlanDayMore`: added twice today, gone tomorrow.
- `TestPlanDayIgnoreEndsAtTheReset`.
- `TestPlanDayNewWindow`: a passed reset, a moved reset, and a reset that shifts by a minute.
- `TestPlanDayFirstReading`: 40% used at the first reading leaves today at 0.
- `TestPlanDayPicksTheTighterWindow`.
- `TestPlanDaysSurviveARestart`, and `TestPlanDaysDamagedFile`.

**Verify:** `go test ./web/bridge/ -run TestPlanDay`

## Task 3: The hold

**Goal:** the factory keeps to the share everywhere it already keeps to a plan's limit.
**Files:** `web/bridge/factory_provider_usage.go`, `web/bridge/factory_provider_pool_schedule.go`, `web/bridge/factory_provider_limits.go`, `web/bridge/factory_provider_choice.go`, `web/bridge/factory_pool_choices.go`, `web/bridge/factory_pool_agent.go`, `web/bridge/factory_provider_pools.go`, `web/bridge/factory_status.go`, `web/bridge/fleet.go`, `web/bridge/planusage.go`, `web/bridge/provider_share_test.go` (new).

**Steps:**

1. `providerStop` first makes the check the callers make today, when the limit is under 100 and the reading is fresh. Then it asks `day` when the provider's budget has `DailyShare`. The share stops the turn when it is not ignored, `DaysLeft` is above 1, `Today` is at least `Room` less 0.0005, and the tier is not urgent or `UrgentKeepsShare` is set. It does not ask whether the reading is fresh. Its hold has `share`, the window's label and `Until`.
2. Use it in `providerHeld`, `poolProviderHeld`, `factoryPoolCapacityFor` and `poolProviderWait` in place of their own calls of `factoryProviderWindow`. Remove their early returns for a limit of 100. A provider it does not stop has room, as one without a fresh reading has today.
3. `factoryPoolCapacityFor` gets the parameter `tier func() string` after `settings`. `factoryPoolCapacity` gets `Share bool`, set from the hold. `poolChoices` asks for the capacity once for each tier. `poolProviderWait` gets the item, for its tier.
4. `planHoldPossible` is also true when the seam has `day` and any budget has `DailyShare`.
5. `factoryMaySpill` leaves out the window `day` names, for a provider with `DailyShare` whose share is not ignored. It still tests the others, and still wants a fresh reading.
6. `providerHolds` adds each provider whose share is used, with the reason `today's share of its week is used`, or `month`. A provider whose window is full is listed once, for the window.
7. `poolChoiceRows` answers `FactoryPoolShare` before `FactoryPoolPaused` when the capacity says so, with `Until`.
8. `providerHold` in `factory_status.go` sets `Share`.
9. `factoryValidateProviderBudgets` refuses `DailyShare` on an unlimited provider: `host settings provider budget %q has a daily share and no usage limit`.
10. The fleet opens the ledger in its state directory with `time.Local`, calls `observe` for each reading right after `planUsage.record`, and gives the seam its `day`.

**Tests:**

- `TestProviderShareMovesWorkToTheNextProvider`: with a pool, a normal turn takes the second route.
- `TestProviderShareHoldsAChosenModel`: the item waits, takes no lane, and its status names the provider, the share and midnight.
- `TestProviderShareStaysWithoutAFreshReading`: an hour with no reading keeps the hold, and midnight ends it.
- `TestProviderShareUrgent`: urgent goes over, and not with `UrgentKeepsShare`.
- `TestProviderShareLastDay` and `TestProviderShareIgnored`: no hold.
- `TestProviderShareReplacesTheKeptShare`: at 85% of the week with room today, a normal turn may use the provider; at 85% of its five hours it may not.
- `TestProviderShareWithTheLimitTurnedOff`: a limit of 100 still keeps the share.
- `TestProviderShareNeverStopsARunningTurn`.
- `TestProviderShareOffChangesNothing`: no budget has it, and the item starts as before.
- `TestProviderShareUnlimitedRefused`.

**Verify:** `go test ./web/bridge/ -run 'TestProviderShare|TestPlanDay|Provider|Pool|PlanUsage|MarshalLane'`

## Task 4: The answer and the person's choices

**Goal:** a client reads the day and can go over it.
**Files:** `web/bridge/models.go`, `web/bridge/planusage.go`, `web/bridge/audit_fragments.go`, `web/bridge/models_test.go`, `web/bridge/provider_share_test.go`.

**Steps:**

1. Have `modelsUsage` decode the agent's answer, `record` it in the holder under `planUsageControl`, `observe` each reading, and answer it with each provider's `Day`. `On` comes from the host settings and `Used` from the rule of Task 3 for an ordinary turn. An answer that cannot be decoded is relayed as it is today.
2. Add `POST /api/models/usage/share` beside it. Refuse an agent's credential as `threadReadyRefusesAgent` does. An unknown action, a provider with no window, and one without `DailyShare` answer 400, each with a sentence. Otherwise apply the action and answer the held readings with their days.
3. Add its audit fragment, `changed today's share of a provider`.

Work that waited is looked at again on the controller's next pass, so nothing has to be woken.

**Tests:**

- `TestModelsUsageCarriesTheDay`.
- `TestModelsUsageRelaysWhatItCannotRead`.
- `TestProviderShareRoute`: `more` lets a held item start, `back` holds the next one again.
- `TestProviderShareRouteRefusals`, with a table, an agent included.

**Verify:** `go test ./web/bridge/ -run 'TestModels|TestProviderShare|TestEveryRecordedRoute|StudioRequests'`

## Final verification

```bash
gofmt -l web/bridge
go vet ./...
go test ./web/...
cd app && flutter analyze && flutter test test/client test/model
```

**Integration note:** nothing changes until a budget has `dailyShare`. The ledger fills from the first reading, so a share turned on later already knows this week's days.
