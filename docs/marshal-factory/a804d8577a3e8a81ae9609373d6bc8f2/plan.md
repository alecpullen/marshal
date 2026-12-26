# A finished step's report uses the next model — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `factory-report-next-model`
**Needs:** nothing.
**Base commit:** `main` at `aecc946b3` (#862). Anchors were checked there.
**Skill:** `marshal-writing-plans`

## Goal

A finished turn's report is written by the first approved model that can answer (R1–R6).

## Non-goals

A setting for the report's model, reading plan usage before asking, pausing a provider because a report failed, and any
change to `internal/acp/synthesize.go` or to the wire.

## Assumptions (verified at the base)

- `web/bridge/factory_synthesize.go`: `synthesizeTurnReport` asks `synthesizeReportOn` with no override, again
  `factoryResolveReportRetries` (2) times after an `ErrFactoryUncertain`, then once on
  `factoryReviewerSynthesisRoute`. That function reads `Config.ImplementerRouting` and `Config.ReviewerRouting` only, so an
  approval with pools (`ImplementerPoolRoutes`, `ReviewerPoolRoutes`) gets no second route.
- `factorySynthRequest` sets `Routing` with `factoryReportRouteWithPool` (`factory_routing.go`), the first Marshal model of
  the implementer's pool. `factorySynthApprovalOf` answers the effect's own revision.
- `factoryRouteOnlyStepAt(item, n)` (`factory_routing.go`) says whether approval `n` only moved routes from `n-1`.
- The failure's text is `jsonrpc error -32000: server error: report synthesis: report synthesis: provider "NAME" returned
  HTTP 429: BODY`. `factoryProviderLimitOf` does not recognise it: it reads only "turn failed" messages. Its markers and
  `factoryHasMarker` in `factory_provider_limits.go` can be reused.
- `factoryResolvedReport.Route` holds the route that answered.
- `synthesizeRecoveredReport` asks once, on one route.

## Contracts

`web/bridge/factory_report_routes.go` (new):

```go
// factoryReportRoutes are the routes a finished turn's report may be asked
// of, in order: the implementer's approved pool or route, the reviewer's, then
// the follow-up reviewer's. External agents are left out, and a model named
// twice is kept once, at its first place. It is empty when the approval names
// no Marshal model; the host's own default then answers, as before.
func factoryReportRoutes(a FactoryApproval) []json.RawMessage

// factoryReportApprovalOf is the approval whose routes a report uses: the
// effect's own revision, or the newest one reached from it by revisions that
// only moved routes.
func factoryReportApprovalOf(item FactoryItem, effect FactoryEffect) (FactoryApproval, bool)

// factoryReportLimited reports whether a failed report was refused because the
// model's provider had no usage left, was asked too often or was full, and
// which provider said so.
func factoryReportLimited(err error) (provider string, limited bool)

// factoryReportUnreadError is a finished turn whose report no approved model
// could write. It is an ErrFactoryUncertain: the turn stands and is not run
// again. Error is a sentence for a person and holds no provider body.
type factoryReportUnreadError struct {
	Role  string
	Tried []factoryReportTry
	Err   error // the last failure, for the log
}

// factoryReportTry is one model asked for a report and why it gave none.
type factoryReportTry struct {
	Model   string
	Limited bool
}
```

## Task 1: Ask each approved model in turn

**Goal:** R1, R2, R3 and R4 hold for a live turn and for one recovered after a restart.

**Files:** `web/bridge/factory_report_routes.go`, `factory_report_routes_test.go` (new), `web/bridge/factory_synthesize.go`,
`factory_synthesize_test.go`, `web/bridge/factory_routing.go`.

**Steps**
1. Write `factoryReportRoutes`. Build pool routes with `factoryWorkerRouteObject(model, thinking, "implementer")`, as
   `factoryReportRouteWithPool` does, and plain routes with `factoryWorkerRoute`. Make `factoryReportRouteWithPool` answer
   its first entry for the same input, so approval-time validation and the report cannot disagree. Its existing tests stay
   as they are, except that a pool approval's reviewer routes are now later entries.
2. `factorySynthRequest` keeps the plan of the effect's own approval, and takes its route from
   `factoryReportApprovalOf`. Update `factorySynthApprovalOf`'s comment: it is about the plan, not the route.
3. `factoryReportLimited`: an HTTP 429, or a 4xx or 5xx whose body holds a limit marker, or a 5xx with a capacity marker,
   or a stream error with either. Read the provider's name from the message. Share the test on status and body with
   `factoryProviderLimitText` rather than copying it, and do not loosen what a worker turn's limit matches.
4. `synthesizeTurnReport` walks the routes. A limited failure goes to the next route at once. Another uncertain failure is
   asked again on the same route as now, but only for the first route; each later route is asked once. A semantic
   rejection, `ErrUnsupported` and a cancelled context end the walk as they do now.
5. Remove `factoryReviewerSynthesisRoute` once nothing calls it.
6. `synthesizeRecoveredReport` uses the same walk.

**Tests**
- `TestReportRoutesFollowThePoolThenTheReviewer`, `TestReportRoutesLeaveOutAgentsAndRepeats`,
  `TestReportRoutesWithoutAPool`, `TestAFullProviderMovesToTheNextModelAtOnce` (one request to the first model, no wait),
  `TestADroppedConnectionIsAskedAgainFirst`, `TestAnUnusableReportIsNotAskedElsewhere`,
  `TestARouteChangeReachesAWaitingReport`, `TestAnotherApprovalDoesNot`, `TestARecoveredTurnAsksTheNextModel`,
  `TestReportLimitedReadsTheHostsError` (with the exact text above), `TestAWorkerTurnsLimitIsUnchanged`.

**Verify:** `go test -race ./web/bridge/ -run 'Report|Synth|ProviderLimit|Route'`

**Commit:** `Report routes 1: a finished turn's report asks each approved model` · `Plan-step: 1`

## Task 2: Say what happened

**Goal:** R5 and R6.

**Files:** `web/bridge/factory_report_routes.go`, `web/bridge/factory_synthesize.go`, `web/bridge/factory_controller.go`,
`web/bridge/factory_status.go`, `factory_report_routes_test.go`, `factory_collect_transient_test.go`,
`docs/factory-model-routes/` (the paragraph on reports).

**Steps**
1. When every route failed, answer `factoryReportUnreadError`. Its sentence: "The review finished, but no model could write
   its report. MODEL has no usage left; MODEL did not answer." Use "build" for an implementer. The provider's body goes to
   the daemon's log only: it can name an account.
2. Use that sentence for the decision's reason and for the `report_retry` and `turn_collecting_failed` events, wherever
   those now carry the raw error. `errors.Is(err, ErrFactoryUncertain)` stays true, so the turn is never run again because
   of it.
3. Where the status explains an unconfirmed step, a decision made from this error says "The step finished; its report could
   not be written", recommends *Check again*, and names *Change the model* second. Recognise it by a decision field or
   failure code already journalled, never by matching the sentence. If a new failure code is needed, add it where
   `outcome_unconfirmed` is defined, and an older journal without it keeps today's words.
4. When a report came from a route other than the first, add a history event `report_model`: "MODEL wrote this report: MODEL
   has no usage left". One event for each report.

**Tests**
- `TestNoModelLeftSaysSoPlainly`, `TestTheReasonHoldsNoProviderBody`, `TestCheckAgainAsksEveryModelAgain`,
  `TestCheckAgainDoesNotRunTheTurnAgain`, `TestTheHistoryNamesTheSecondModel`,
  `TestTheFirstModelAddsNoEvent`, `TestAnOlderUnconfirmedStopKeepsItsWords`.

**Verify:** `go vet ./web/... && go test ./web/...`

**Commit:** `Report routes 2: an unwritten report says why` · `Plan-step: 2`

## Final verification

```bash
gofmt -l web && go vet ./... && go test -race ./web/bridge/... && scripts/test.sh
```

Replay the failure in a test: an approval whose implementer pool is a full provider then an open one, a reviewer turn that
finished, and one report written by the second model with no stop.

## Integration note

`web/` stays standard library only. No wire type changes, so no Dart step, unless Task 2 needs a new failure code that the
app switches on: then add its words in `app/lib/src/model/` with a test, and regenerate the contract.
