# Factory CI blocked auto-clear — implementation plan

**Factory key** `factory-ci-blocked-autoclear`
**Needs** None.
**Spec** [feature-spec.md](feature-spec.md).
**Authored against** `origin/main` at `bc79ac9cf`.
**Executed as** one commit per task, `factory-ci-blocked-autoclear: task N — <title>`.

**Goal** A `ci_unavailable` stop raised with `factoryChecksBlockedReason`
(`"CI evidence unavailable or blocked"`) automatically clears when a subsequent
observation shows the round head's required checks are now running (`waiting`),
`passed`, or definitely `failed`.

## Review focus

- Reuses `EvaluateFactoryCI` and `factoryChecksBlockedReason` (no parallel CI
  status parser).
- Never clears when `r.CI` is nil, for a stale `HeadSHA`, or still `"blocked"`.
- Re-checks the decision inside `c.internalUpdate` so concurrent operator
  actions win cleanly (`ErrFactoryConflict`).
- No wire or journal-schema change; `web/` stays stdlib-only.

## Task 1 — Auto-clear `factoryChecksBlockedReason` in `observeOK`

**Files**
- `web/bridge/factory_controller.go`
- `web/bridge/factory_ci_blocked_autoclear_test.go` (new)

- [ ] Add failing tests covering:
  - `TestCIBlockedAutoClearsWhenChecksWaiting`
  - `TestCIBlockedAutoClearsWhenChecksPassed`
  - `TestCIBlockedAutoClearsWhenChecksFailed`
  - `TestCIBlockedStaysWhenStillBlockedOrStaleHead`
- [ ] Add a small helper `factoryCIBlockedDecision(d *FactoryDecision) bool`
  matching `d != nil && d.Kind == "ci_unavailable" && d.Reason == factoryChecksBlockedReason`.
- [ ] In `observeOK` (`factory_controller.go:6267-6288`), beside
  `factoryTransientDecision`, if `factoryCIBlockedDecision(i.Decision)` and
  `len(i.Rounds) > 0 && len(i.Approvals) > 0 && r.CI != nil &&
  r.CI.HeadSHA == i.Rounds[len(i.Rounds)-1].HeadSHA`, evaluate with
  `EvaluateFactoryCI(*r.CI, conf.ExpectedChecks, conf.NoRequiredCIAcknowledged)`.
  When the result is `"waiting"`, `"passed"`, or `"failed"`, run
  `c.internalUpdate(i, "observe_recovered", ...)` to re-check
  `factoryCIBlockedDecision(dst.Decision)`, clear `dst.Decision`, set
  `dst.State = "checking"`, and append `ci_unavailable_cleared` +
  `factoryEventChecksStarted`.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestCIBlocked|TestFactoryForgeResilience|TestFactoryJournalBytesStable|TestWebIsStdlibOnly'`
