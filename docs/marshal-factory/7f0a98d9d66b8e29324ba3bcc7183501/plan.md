# A refused token pauses the repository's work

**Goal:** a token the forge refuses holds that repository's items where they are, says so once, and lets them go on when a new token is saved.
**Spec:** `docs/factory-refused-token/feature-spec.md`
**Factory key:** `factory-refused-token`
**Needs:** `factory-forge-allowance` (item `d6dd1aac0d870f81bd6ee5cccf96b772`, PR #941)
**Base commit:** `8da24c8d32730b50be8aeb481932dd4013261cdf`, the head of PR #941. Start from `main` once it has merged.
**Non-goals:** 403 and 404 answers, token expiry warnings, rate limits, a token field on the health row.

**Assumptions, verified at the base:**

- `forgeAPIError` (`web/bridge/forge_github.go`) carries `statusCode` for every forge. `classifyObservationFailure` (`factory_forge_errors.go`) is the only place a failed observation is sorted.
- `observeFor` calls `noteObserveOutcomeLocked`, and `observationHeldLocked` decides whether an observation is made at all. `observationHeldLocked` runs with `c.obsMu` held.
- `monitorReadyOnce` skips every class except `observeOK` and `observePermanent`, so a new class never reaches `advanceFactory` from there. The switch on `r.class` in the item's step returns nil for `observeCancelled, observeRateLimited`.
- `reconcile` asks `forgeFailureWait` (`factory_recovery.go`) whether a failure is a wait. `reconcileForgeWaiters` retries the waiting items, and `recordForgeWaiting` keeps the words their status shows through `forgeWaitReason`.
- `autoSettleRecoveries` checks an old rate-limit recovery again every five minutes when `factoryOldForgeLimitDecision` recognises its reason. The reasons seen for a 401 are `forge API returned 401: Bad credentials`, and the same sentence after `set_draft outcome or worker ownership unconfirmed: ` or after `Checked again automatically at <time>: ` and that.
- `PUT /api/secrets/{ref...}` is `putSecret` (`secrets_http.go`) and `POST /api/repos` is `registerRepo`. The controller is `s.fleet.factory`, which can be nil.

`web/` is standard library only. Commit each task with the subject `factory-refused-token: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/factory_forge_errors.go

// observeUnauthorized: the forge refused the saved token (401). It is a fact
// about the repository's token and never about the item.
// Declared as the last entry of the existing factoryObserveClass iota block,
// after observeCancelled, as the bare name.
//	observeUnauthorized

// factoryTokenRecheckEvery is how often a repository whose token was refused is
// tried again when nobody has saved a new one.
const factoryTokenRecheckEvery = 5 * time.Minute

// factoryForgeUnauthorized reports whether failure is the forge's 401. False
// for nil, a 403, a 404 and every error that is not a forgeAPIError.
func factoryForgeUnauthorized(failure error) bool

// factoryTokenRefusal is one repository whose saved token the forge refused.
type factoryTokenRefusal struct {
	forge string    // the forge's display name
	since time.Time // the first refusal of this run
	next  time.Time // when one observation may try again
}

// New field of factoryObserveState, keyed by repository id. It is memory: a
// restart finds the refusal again with its first read.
//	refused map[string]factoryTokenRefusal

// noteTokenRefusalLocked records a refusal for the item's repository, keeping
// the first since, and sets next to now plus factoryTokenRecheckEvery. It logs
// one warning when the repository was not already refused. c.obsMu must be held.
// forge is read before the lock is taken.
func (c *FactoryController) noteTokenRefusalLocked(repoID, forge string, now time.Time)

// tokenRefusal answers the repository's refusal, or false when there is none.
func (c *FactoryController) tokenRefusal(repoID string) (factoryTokenRefusal, bool)

// tokenRefusals answers every refusal for the health answer, sorted by
// repository id. Nil when there is none.
func (c *FactoryController) tokenRefusals() []contract.FactoryTokenRefusal

// RetryRefusedTokens forgets every refusal and wakes the scheduler, so the next
// pass tries the forge again. It is safe on a nil controller and does nothing
// when there is no refusal.
func (c *FactoryController) RetryRefusedTokens()

// tokenRefusedReason is the sentence a waiting item's status shows.
func tokenRefusedReason(forge string) string

// web/bridge/factory_recovery.go

// New field of factoryForgeWait: the forge refused the token.
//	Refused bool

// web/bridge/contract/factory_status.go

// FactoryTokenRefusal is one repository whose saved token the forge refuses.
// Its items wait where they are until a token is accepted.
type FactoryTokenRefusal struct {
	RepoID string    `json:"repoId"`
	Forge  string    `json:"forge"`
	Since  time.Time `json:"since"`
}

// New field of FactoryHealth, after ForgePausedTil:
//	TokenRefusals []FactoryTokenRefusal `json:"tokenRefusals,omitempty"`
```

## Task 1: A 401 holds the repository's items

**Goal:** a refused token changes no item, and one read every five minutes tries it again.

**Files:** `web/bridge/factory_forge_errors.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_token_refusal_test.go` (new)

**Steps:**

1. Add the constants, `factoryForgeUnauthorized`, `factoryTokenRefusal`, the `refused` map and the functions declared above, except `tokenRefusals`, to `factory_forge_errors.go`. `tokenRefusedReason` returns exactly `<forge> does not accept the saved token for this repository. Save a new one in Settings › Connections.`
2. In `classifyObservationFailure`, answer `observeUnauthorized` for `factoryForgeUnauthorized(failure)` directly after the `ctx.Err()` check and before the rate-limit check.
3. In `observeFor`, read `c.forgeDisplayName(i)` before `c.obsMu` is taken. Under the lock, a result of class `observeUnauthorized` calls `noteTokenRefusalLocked(i.RepoID, …)`. A result of class `observeOK` with a nil error, for an item that uses the forge, deletes `c.obs.refused[i.RepoID]`. `noteObserveOutcomeLocked` deletes the item's entry in `failing` for the new class.
4. In `observationHeldLocked`, directly after the `factoryUsesForge` check, return true when `c.obs.refused[i.RepoID]` exists and `now.Before(ref.next)`. It changes nothing, because its second caller only asks.
   In `observeFor`, in the same critical section and directly after its `observationHeldLocked` call answered false, move the time on before the lock is released, so that one item makes the read and the others stay held:

   ```go
   if ref, ok := c.obs.refused[i.RepoID]; ok && factoryUsesForge(i) {
   	ref.next = now.Add(factoryTokenRecheckEvery)
   	c.obs.refused[i.RepoID] = ref
   }
   ```

5. In the item's step, add `observeUnauthorized` to the case `observeCancelled, observeRateLimited`, which returns nil.

**Tests** (reuse the fixture of `TestFactoryRateLimitPausesObservationUntilReset` in `factory_forge_resilience_test.go`):

- `TestARefusedTokenLeavesAReadyItemReady`: a ready item whose observation answers 401 keeps its state, its version and a nil decision after a pass and after `monitorReadyOnce`.
- `TestARefusedTokenIsTriedOncePerFiveMinutes`: with three items of one repository, one read is made at five minutes, not three.
- `TestARefusedTokenHoldsOnlyItsRepository`: an item of a second repository is still read.
- `TestAnAcceptedTokenEndsTheRefusal`: a good read removes the refusal and the other items are read on the next pass.
- `TestARefusalIsOnlyA401`: 403 and 404 still classify as `observePermanent`.

**Verify:** `CGO_ENABLED=1 go test ./web/bridge -run 'RefusedToken|AcceptedToken|ARefusalIs|ForgeRateLimit|FactoryRateLimit' -count=1` passes.

## Task 2: Recovery waits for the token and old questions clear

**Goal:** a restart, *Check again* and the old 401 questions all treat a refusal as a wait.

**Files:** `web/bridge/factory_recovery.go`, `web/bridge/factory_auto_settle.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_token_refusal_test.go`

**Steps:**

1. Add `Refused` to `factoryForgeWait`. Its `Error` answers `forge refused the saved token: <cause>` when it is set.
2. In `forgeFailureWait`, the case `observeUnauthorized` notes the refusal for the item's repository under `c.obsMu` and returns `&factoryForgeWait{Refused: true, Cause: failure}`. It never expires.
3. `forgeWaitMessage` and `recordForgeWaiting` use `tokenRefusedReason` when `wait.Refused` is set, and `forgeWaitReason` otherwise.
4. `reconcileForgeWaiters` skips an item whose repository is refused while `now` is before the refusal's `next`.
5. Change `factoryOldForgeLimitDecision` to find `forge API returned ` anywhere in the reason instead of only at its start, using `strings.Cut`, and to accept status 401 as well. Update its comment to name the 401 and the two sentences that can stand before it.
6. `oldRateLimitAutoSettleDue` answers false while the item's repository is refused and `now` is before `next`.
7. Add `RetryRefusedTokens`. It clears the `refused` map under `c.obsMu`, releases the lock, and then calls `c.Wake()`. An item with an old 401 question is checked on that pass: in `oldRateLimitAutoSettleDue`, skip the five-minute limit when the newest `auto_reconcile` entry is older than `c.obs.tokensSavedAt`, a new `time.Time` field that `RetryRefusedTokens` sets to `c.now()` whether or not a refusal was recorded.

**Tests:**

- `TestARefusedTokenDuringRecoveryRaisesNoQuestion`: `Recover` with a 401 leaves the item's state, and its status reason is the sentence of `tokenRefusedReason`.
- `TestCheckAgainWithARefusedTokenSaysWhatToDo`: a person's `reconcile` answers a conflict with that sentence and changes nothing.
- `TestAnOldRefusedTokenRecoveryClearsItself`, a table over the three reasons in the assumptions: each is checked again once the forge answers, and a ready pull request's item leaves `recovering`.
- `TestSavingATokenChecksOldRecoveriesAtOnce`: an item checked one minute ago is checked again on the pass after `RetryRefusedTokens`.
- `TestAnOldRateLimitRecoveryClearsItself` still passes unchanged.

**Verify:** `CGO_ENABLED=1 go test ./web/bridge -run 'RefusedToken|SavingAToken|OldRateLimit|CheckAgainDuring|ARateLimitDuring' -count=1` passes.

## Task 3: Saving a token tries again at once

**Goal:** a new token is used on the next pass, without a restart.

**Files:** `web/bridge/secrets_http.go`, `web/bridge/repos_http.go`, `web/bridge/factory_token_refusal_test.go`

**Steps:**

1. In `putSecret`, call `s.fleet.factory.RetryRefusedTokens()` after the audit entry and before `w.WriteHeader`.
2. In `registerRepo`, call it after the repository is stored and before the answer is written.

**Tests:**

- `TestSavingASecretRetriesTheForge`: with a recorded refusal, `PUT /api/secrets/{ref}` answers 204 and `tokenRefusal` then answers false.
- `TestRegisteringARepositoryRetriesTheForge`: the same for `POST /api/repos`.

**Verify:** `CGO_ENABLED=1 go test ./web/bridge -run 'RetriesTheForge|Secret' -count=1` passes.

## Task 4: A merge waits out a failed read of the checks

**Goal:** one failed read no longer stops a merge, and a stop says why.

**Files:** `web/bridge/factory_completion_batch.go`, `web/bridge/factory_completion_batch_test.go`

**Steps:**

1. In `runCompletionStep`, split the condition after `forge.ObserveFactoryCI`. The order matters, because an error also leaves `ci.HeadSHA` empty:

   ```go
   if err != nil {
   	class, _ := classifyObservationFailure(ctx, err, c.now())
   	if class != observePermanent {
   		// Nothing was dispatched and a read repeats safely: the entry stays
   		// as it is, as it does for a failed read of the pull request.
   		return nil
   	}
   	return c.stopCompletionStep(item.ID, n, "failed", fmt.Sprintf("cannot read the checks for pull request #%d at %s: %v", step.Number, factorySeedShortSHA(step.HeadSHA), err))
   }
   ```

   Keep the existing stop and its text for `ci.HeadSHA != step.HeadSHA || len(item.Approvals) == 0`.

**Tests** (extend `batchForge` with an error its `ObserveFactoryCI` returns once):

- `TestCompletionBatchWaitsOutAFailedCheckRead`, a table over a 502, a 429 and a 401: the step is unchanged after one pass and merges on the next.
- `TestCompletionBatchNamesWhyChecksCouldNotBeRead`: a 404 stops the step, and its result contains `404`.

**Verify:** `CGO_ENABLED=1 go test ./web/bridge -run 'CompletionBatch' -count=1` passes.

## Task 5: Health reports the refusal

**Goal:** `GET /api/factory/health` names each repository whose token is refused.

**Files:** `web/bridge/contract/factory_status.go`, `web/bridge/contract/fixture_test.go`, `app/lib/src/client/contract.g.dart` (generated), `app/test/client/contract_fixture_test.dart`, `web/bridge/factory_forge_errors.go`, `web/bridge/factory_health.go`, `web/bridge/factory_health_test.go`

**Steps:**

1. Add `FactoryTokenRefusal` and the `TokenRefusals` field. Register the type beside `FactoryProviderHold` in `fixture_test.go` and in `contract_fixture_test.dart`.
2. Regenerate the Dart module with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`, and any contract fixture that `go test ./web/bridge/contract/...` names.
3. Add `tokenRefusals`. In `factory_health.go`, set `out.TokenRefusals = c.tokenRefusals()` directly after `out.FailingItems = failing`, outside `c.obsMu`.

**Tests:**

- `TestFactoryHealthReportsARefusedToken`: one refusal is served with its repository, forge and first time, and none after a good read.

**Verify:** `CGO_ENABLED=1 go test ./web/bridge/contract/... -count=1` and `CGO_ENABLED=1 go test ./web/bridge -run FactoryHealth -count=1` pass.

## Task 6: The Studio says it once

**Goal:** the factory health list has one warning row for each refused repository.

**Files:** `app/lib/src/model/floor_model.dart`, `app/test/model/floor_model_test.dart`, `app/test/support/screens.dart`

**Steps:**

1. In the function that builds the `HealthRow` list, add a row for each entry of `health.tokenRefusals` before the loop over `health.signals`, with `tone: HealthTone.warning`. The title is `<forge> refuses the saved token`. The detail is `Work on <repoId> waits. Save a new token in Settings › Connections, and it goes on by itself.`
2. In `app/test/support/screens.dart`, add one refusal to `_floorHostSignal`, the fixture that already shows a health warning on the Work page, so `scripts/ui-shots.sh` draws the row.

**Tests** in `floor_model_test.dart`: one refusal gives one warning row with that title and detail; two repositories give two rows; an absent field gives none.

**Verify:** in `app/`, the tests in `test/model/floor_model_test.dart`, `test/states_test.dart` and `test/words_test.dart` pass, and the analyzer reports nothing.

## Final verification

- `gofmt -l web` prints nothing, `go vet ./...` passes, and `CGO_ENABLED=1 go test ./web/... -count=1` passes.
- In `app/`, the full test suite passes except tests tagged `browser`.
- Look at the health row in the picture `scripts/ui-shots.sh` makes, at 390 and 1440 pixels.

## Integration note

The health field is optional, so an older Studio ignores it and a new Studio draws nothing for an older daemon. The refusal is kept in memory only, and no journal format changes.
