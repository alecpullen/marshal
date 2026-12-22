# Factory stop escalation — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Factory key** `factory-stop-escalation`
**Needs** `factory-retry-guidance`, `factory-finding-dialogue`.
**Not alongside** `factory-auto-settle`.
**Authored against** `main` at `816af761b`. Re-find the anchors on your base.
**Skill:** `marshal-writing-plans`

## Goal

Before an item stops as `not_converging` or `exhausted`, the factory spends an
optional, configured budget:
1. one guided round, with the retry brief as its reason;
2. then one round on a fallback implementer route, which is switched back
   afterwards;
3. only then does it stop, and the stop's reason lists what was tried.

Repeated stalls at the same point take the same ladder.

## Non-goals

- Changing `factoryReviewsNotConverging` or the round caps themselves.
- A Studio settings form: the budget is set with `PUT /api/projects/settings`.
- `finding_dispute` and person-only kinds: they always go straight to the
  person.

## Assumptions

- Effects are derived purely in `deriveFactoryEffect(view, item, observed, now, stepGate)`
  (`factory_controller.go`). It raises
  `factoryDecision(&i, "not_converging", factoryNotConvergingReason(i, reviews), now)`
  and, a few lines further on, `factoryDecision(&i, "exhausted", reason, now)`.
- Approved configuration is `contract.FactoryConfig`. Project defaults are
  `FactoryDefaults`, merged into a config in `factory_defaults.go`: field by
  field, as with `if c.MaxRounds == 0 { c.MaxRounds = d.MaxRounds }`, and listed
  in the source table, as with
  `{"maxRounds", func(c FactoryConfig) bool { … }}`. They are validated in
  `factoryValidateDefaults`.
- Grants are `contract.FactoryGrant{ID, Reason, AdditionalRounds, AdditionalMerges, At}`
  on `FactoryItem.Grants`. A retry appends one.
- A route change is journalled by
  `factoryAppendRouteOnlyApproval(i *FactoryItem, c FactoryCommand, routeOnly bool, now)`
  (`factory_routing.go`), which writes a `route_changed` event. Routes are
  validated by `factoryValidateRoutes`.
- `factoryRetryBrief(i)` comes from `factory-retry-guidance`, and
  `FactoryEvent.Auto` comes from `factory-auto-settle`. If auto-settle is not on
  your base, add the `Auto` field here exactly as specified there:
  `Auto bool json:"auto,omitempty"`, appended last.

## Contracts

```go
// web/bridge/contract/factory.go

// FactoryEscalation is the budget the factory spends before a convergence or
// allowance stop reaches a person.
type FactoryEscalation struct {
	// Rounds is how many guided rounds to grant, each carrying the retry brief.
	Rounds int `json:"rounds,omitempty"`
	// ImplementerFallback is the implementer route to try once the guided
	// rounds are spent; empty means no fallback.
	ImplementerFallback json.RawMessage `json:"implementerFallback,omitempty"`
	// FallbackRounds is how many rounds the fallback route gets (default 1
	// when a fallback is set).
	FallbackRounds int `json:"fallbackRounds,omitempty"`
}

// Appended to FactoryConfig and FactoryDefaults:
Escalation *FactoryEscalation `json:"escalation,omitempty"`

// web/bridge/factory_escalation.go (new)
const (
	factoryEscalationGrantKind    = "escalation_grant"
	factoryEscalationFallbackKind = "escalation_fallback"
	factoryEscalationRestoreKind  = "escalation_restore"
)

// factoryEscalate applies the next rung of the ladder in place of a stop of
// kind ("not_converging" or "exhausted"). It reports whether it acted; when
// it did not, tried lists what was already spent, for the stop's reason.
func factoryEscalate(i *FactoryItem, kind string, now time.Time) (acted bool, tried []string, err error)

// factoryEscalationRestoreDue reports whether a fallback route's rounds are
// spent and the previous implementer route must be restored.
func factoryEscalationRestoreDue(i FactoryItem) bool
```

## Task 1: configuration

**Goal:** `escalation` exists in defaults and config, is inherited and
validated, and `factory_defaults` reports it.

**Files:**
- `web/bridge/contract/factory.go`
- `web/bridge/contract/projectsettings.go`
- `web/bridge/factory_defaults.go`
- `web/bridge/factory_escalation_test.go` (new)
- `app/lib/src/client/contract.g.dart` (regenerated)

**Steps:**
1. Add the type and the two fields from Contracts.
2. Merge it into config: `if c.Escalation == nil && d.Escalation != nil { e := *d.Escalation; c.Escalation = &e }`.
   Add `{"escalation", func(c FactoryConfig) bool { return c.Escalation != nil }}`
   to the source table.
3. In `factoryValidateDefaults`, refuse negative `Rounds` or `FallbackRounds`.
   When `ImplementerFallback` is set, unmarshal it the way
   `ImplementerRouting` is checked in the same function, and refuse a value
   that doesn't parse.
4. Regenerate Dart:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests:**
- `TestEscalationInheritedFromDefaults`;
- `TestEscalationValidation`, covering negative counts and a bad route;
- `TestFactoryDefaultsReportsEscalationSource`.

**Verify:** `go test ./web/bridge -run 'Escalation' -count=1` passes, and
`go test ./web/bridge/contract/dartgen -count=1` passes.

## Task 2: the ladder

**Goal:** a stop that would happen spends the budget first, and switches the
fallback back afterwards.

**Files:**
- `web/bridge/factory_escalation.go` (new)
- `web/bridge/factory_controller.go`
- `web/bridge/factory_escalation_test.go`

**Steps:**
1. `factoryEscalate(i, kind, now)`:
   - Read `cfg := i.Approvals[len(i.Approvals)-1].Config.Escalation`. If it is
     nil, return false.
   - Count the `factoryEscalationGrantKind` and `factoryEscalationFallbackKind`
     events journalled since the latest approval's `ApprovedAt`, so the budget
     is per approval revision.
   - **Guided rung**, if the grants so far are fewer than `cfg.Rounds`: append
     `FactoryGrant{ID: <next id, in the format the retry path uses>, Reason: factoryRetryBrief(*i), AdditionalRounds: 1, At: now}`,
     then append the event
     `FactoryEvent{At: now, Kind: factoryEscalationGrantKind, Message: "guided round granted instead of " + kind, Auto: true}`.
     If `factoryRetryBrief` is empty, use the stop reason as the grant reason.
     Return true.
   - **Fallback rung**, if `len(cfg.ImplementerFallback) > 0` and no fallback
     event exists yet for this revision: call
     `factoryAppendRouteOnlyApproval(i, FactoryCommand{Kind: "set_route", ImplementerRouting: cfg.ImplementerFallback, Reason: "escalation fallback"}, true, now)`.
     Then append a grant of `max(cfg.FallbackRounds, 1)` rounds whose reason is
     the brief, and the event `factoryEscalationFallbackKind` with `Auto: true`.
     The event's message names the route moved from and to. Return true.
   - Otherwise return false, with `tried` listing what was spent, for example
     `"1 guided round"` or `"1 round on <route>"`.
2. `factoryEscalationRestoreDue(i)` is true when:
   - a fallback event exists with no later `factoryEscalationRestoreKind`; and
   - the rounds completed since that event reach `FallbackRounds`.

   Restoring calls `factoryAppendRouteOnlyApproval` with the implementer route
   recorded on the approval before the fallback, which is the approval whose
   `ApprovedAt` precedes the fallback event, and journals the restore event.
3. In `deriveFactoryEffect`:
   - immediately before
     `factoryDecision(&i, "not_converging", …)`, call
     `if acted, tried, err := factoryEscalate(&i, "not_converging", now); err != nil { return item, nil, err } else if acted { return i, nil, nil } else if len(tried) > 0 { reason += "; already tried: " + strings.Join(tried, ", ") }`.
     Compute the reason into a variable first.
   - do the same before `factoryDecision(&i, "exhausted", reason, now)`.
   - at the top of the implement-round path, if
     `factoryEscalationRestoreDue(i)`, restore first.

   Returning with no effect lets the next tick derive the granted round, which
   is the same way a retry's grant is picked up.
4. The grants count toward the existing allowance arithmetic unchanged, so the
   caps hold: escalation can add at most `Rounds + FallbackRounds` rounds per
   revision.

**Tests:**
- `TestEscalationGuidedRoundBeforeNotConverging`: with `Rounds: 1`, the first
  would-be stop journals a grant with the brief and no decision.
- `TestEscalationFallbackAfterGuided`: the second would-be stop switches the
  implementer route, and grants the fallback rounds.
- `TestEscalationRestoresRouteAfterFallbackRounds`.
- `TestEscalationExhaustedListsTried`: the third would-be stop raises the
  decision, with "already tried: 1 guided round, 1 round on <route>".
- `TestNoEscalationConfiguredStopsAsBefore`: the decision is identical to
  today's.
- `TestEscalationBudgetPerRevision`: a new approval revision resets the budget.

**Verify:** `go test ./web/bridge -run 'Escalation' -count=1` passes.

## Task 3: repeated stalls take the ladder

**Goal:** a step whose stall retries are spent on the same step escalates
instead of stopping as `worker_failed`.

**Files:**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_escalation_test.go`

**Steps:** in `settleStreamStalled`, where the retry budget
(`factoryStallRetryLimit`) is exceeded and the effect is about to become a
`worker_failed` decision, call `factoryEscalate(&dst, "exhausted", now)` inside
the same update function first. If it acted, return without raising the
decision.

**Tests:** `TestStallBudgetSpentEscalates`.

**Verify:** `go test ./web/bridge -run 'StallBudgetSpentEscalates' -count=1`
passes.

## Final verification

```bash
gofmt -l web/ | (! grep .)
go vet ./web/...
go test ./web/bridge/... -count=1
```
