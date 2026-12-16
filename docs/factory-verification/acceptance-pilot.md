# Factory acceptance criteria pilot

This note documents the isolated, opt-in pilot for Factory verification
acceptance criteria (design D4 and D5). It shows what was proved, what the
scripted run checks, how the observations are recorded in Checks, how to
compare times and requests with Plan 2's usage reporting, and what this pilot
does not claim.

## What is proved

The pilot has an offline Go half and an opt-in scripted HTTP half.

- **Offline half: `TestFactoryCriteriaRestartPilot`**
  (`web/bridge/factory_criteria_restart_pilot_test.go`). It opens a
  disposable Factory journal with a queued dependent that needs one
  predecessor, using the existing in-process scheduling and recovery seams and
  a scripted verifier. It proves that:
  - before a restart, the unmet need keeps the dependent queued and no
    effect runs for it;
  - after a restart (a recovery pass and a fresh scheduling pass), it still
    runs no effect for the dependent;
  - after the predecessor becomes `ready` on its published head, the
    dependent becomes eligible and starts on that head (the `stack` effect
    completes, the stack records the need's branch and the item's base is the
    need's published head, and the next pass derives its `spawn`);
  - the same assertions fail on a deliberately incorrect fixture that starts
    the dependent while its need still waits;
  - the pilot's approved criterion starts in **observe** mode: a failed
    observe criterion is recorded as evidence and never blocks readiness.

  Run it with:

  ```bash
  scripts/test.sh quick ./web/bridge -run TestFactoryCriteriaRestartPilot
  ```

- **Scripted HTTP half: `scripts/e2e/factory_criteria_pilot.py`**, registered
  as the opt-in check "factory acceptance criteria pilot (opt-in)" in group D
  (`scripts/e2e/checks_ops.py`). It reuses the existing scripted E2E driver
  and is off unless `E2E_FACTORY_CRITERIA_PILOT=1` is set, so an ordinary
  run skips it. It sends no mutation, uses no live credentials and calls no
  model:
  - it reads `GET /api/factory/items` (the same surface the Studio reads)
    and checks every reported acceptance evidence record names its criterion
    and verdict, a recorded verifier identity, and only safe artifact
    references (no leading `/`, no `..`, no scheme, no whitespace, bounded);
  - it checks that an item is never `ready` while a required criterion's
    current exact evidence (same approval revision, candidate head and tree,
    profile digest and case) is not `passed`;
  - where Plan 2's `GET /api/factory/items/{id}/usage` route answers, it
    reads the item's `requests` and timing totals beside the recorded
    evidence; a daemon without that route (404/501) is accepted as
    unavailable rather than failed;
  - with no acceptance criteria evidence in the environment, it skips and
    says to start the pilot in observe mode and retry.

  ```bash
  E2E_FACTORY_CRITERIA_PILOT=1 python3 scripts/e2e/run_e2e.py \
      --base unix:/run/user/1000/marshal/daemon/web.sock ... --groups D
  ```

## Showing the recorded evidence in Checks

The Studio's Checks tab draws the acceptance evidence in its own **Acceptance**
section, separate from the forge's CI **Checks** and the reviewer's **Review**
findings. It shows each criterion's assertion, its mode (`Required` or
`Observe`), its result (`Passed`, `Failed`, `Unavailable`, `Timed out`,
`Interrupted`) and marks a result that is not the exact current pass as
`stale result`. When a criterion did not pass, the bounded exit reason and
diagnostic are shown, with the safe artifact references (`Artifacts: …`) and,
for a `verification_failed` decision, the decision's reason naming the
expected behaviour, the actual outcome and the next actions (retry
verification, resume a repair under the existing allowance, or revise the
criteria through approval). The acceptance evidence is also acted on by the
existing decision and retry controls; the Checks tab draws no second control.

The focused Studio test is
`app/test/ui/factory/criteria_checks_test.dart`:

```bash
cd app && flutter test test/ui/factory/criteria_checks_test.dart
```

## Comparing times and requests with Plan 2

Plan 2's per-item usage view is the comparison source where it is available.
For one pilot item, read:

```bash
curl --unix-socket /run/user/1000/marshal/daemon/web.sock \
     http://localhost/api/factory/items/<id>/usage
```

Compare the item's `requests` (including `requestsPartial`), `turns`, token
totals and the journal-time measures (`ciWaitSeconds`, `prePushMillis`,
`prePushFailures`, `repairs`, `repairCauses`) before and after the acceptance
criteria run. Treat a route that answers 404 or 501 as unavailable, never as
zero. Do not compare dollar savings: the pilot measures requests and times, and
its cost figures are micro-USD estimates, not billed spend. Keep stopped and
exhausted items in the totals; report provider-attribution gaps
(`unattributedTurns`, `unknownRequestTurns`, `missingUsageRequests`,
`staleTurns`) rather than presenting a partial total as complete. No model is
called for reporting.

## Verification recorded for this change

- `scripts/test.sh quick ./web/bridge -run TestFactoryCriteriaRestartPilot`
  passed, including the incorrect-fixture negative control.
- `scripts/test.sh quick ./web/bridge -run TestFactoryCriteriaGate` and
  `TestFactoryCriteriaExecution` passed.
- The Studio tests are:
  `cd app && flutter test test/ui/factory/criteria_checks_test.dart` and
  `test/ui/project/backlog_tab_test.dart`, both passed.
- `scripts/test.sh quick ./internal/verification ./internal/acp` passed.
- The Dart contract was regenerated and `go test ./web/bridge/contract/...`
  passed.

## Limits and left for a person

- The Go pilot uses a disposable journal and a scripted verifier (the
  `loopEffects` seam), so it proves the scheduling, restart and readiness
  behaviour without a live agent process or a real verification profile. A live
  pilot needs a host with the sandbox backend that provides
  `isolated-checkout` (restricted or container) and a user-global verification
  profile allowed on the pilot project; it is not required for the offline
  test and was not run here.
- The scripted HTTP pilot is read-only and opt-in. It proves API answers, not a
  browser rendering; the Studio rendering is covered by the focused Flutter
  test. It sends no mutation and needs no credentials.
- An observe-mode criterion never blocks readiness and is never a dollar-savings
  measure. Do not report savings until a live pilot with a real verifier has
  measured requests and times; this pilot reports provider-attribution gaps
  and stopped runs as recorded, not assumed.
- The scripted check's usage comparison reads whichever Plan 2 route the daemon
  offers; an older daemon without that route is reported as unavailable, not
  failed.
