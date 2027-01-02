# The factory waits out GitHub's limit, and spends less of it

**Goal:** unchanged GitHub answers cost nothing, and a rate limit met during a restart is waited out.
**Spec:** `docs/factory-forge-allowance/feature-spec.md`
**Factory key:** `factory-forge-allowance`
**Needs:** none
**Base commit:** `a5ae88d7e0fca2397e134eaf65e0005b44c26cbc`
**Non-goals:** changing any poll interval; webhooks; caching for Gitea or Forgejo; Studio screens.

**Assumptions, verified at the base:**

- Every forge call goes through `forgeHTTPClient` (`web/bridge/forge.go`), whose `Transport` is `forgeTransport(...)`. `doJSON` (`forge_github.go`) and `factoryPage` (`forge_github_factory.go`) both read the status, the body and the `Link` header.
- `classifyObservationFailure` (`factory_forge_errors.go`) sorts a failure as permanent, transient, rate limited or cancelled, and gives the time a rate limit lifts. `observeFor` (`factory_controller.go`) keeps that time in `c.obs.pauseUntil`.
- `reconcile` (`factory_recovery.go`) calls `c.effects.Observe` itself, keeps only the error's text in `obs.Error`, and ends in `observe_unknown`, `recovering` or `worker_unknown`. `Recover` calls it for every unfinished item at a start, and a person's `reconcile` and `recover` commands call it too.
- `c.executing(effectID)` says that this process is running the step now. `collectWorkerEffect` answers false for such a step, because nothing is there to collect, and `reconcile` then falls through to `recovering`. A review is in this state while its automated pass runs, before the reviewer's turn starts. On 29 December a *Check again* called three such reviews unconfirmed.
- `autoSettleRecoveries` (`factory_auto_settle.go`) runs one check for a recovery decision in the state `needs_input` only.

`web/` is standard library only. Commit each task with the subject `factory-forge-allowance: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/forge_conditional.go (new)

// forgeConditional is a RoundTripper that asks GitHub for a resource only when
// it changed. It remembers the last 200 answer to each GET that carried an
// ETag, sends that ETag, and answers a 304 with the remembered body as a 200.
type forgeConditional struct {
	next http.RoundTripper
	// mu guards what is remembered. It is never held during a request.
	mu sync.Mutex
	// entries and order are the remembered answers, the least used last.
}

// The bounds on what is remembered. An answer over the first is not kept.
const (
	forgeConditionalMaxBody    = 1 << 20
	forgeConditionalMaxTotal   = 32 << 20
	forgeConditionalMaxEntries = 1024
)

func newForgeConditional(next http.RoundTripper) *forgeConditional
```

```go
// web/bridge/factory_recovery.go

// factoryForgeWait is a forge failure that waiting can cure, met while an item
// was reconciled. Until is when a rate limit lifts, or zero.
type factoryForgeWait struct {
	Until time.Time
	Cause error
}

func (e *factoryForgeWait) Error() string
func (e *factoryForgeWait) Unwrap() error
```

## Task 1: Ask only for what changed

**Goal:** an unchanged answer does not use the allowance.
**Files:** new `web/bridge/forge_conditional.go`, new `web/bridge/forge_conditional_test.go`, `web/bridge/forge.go`

**Steps:**

1. `RoundTrip` handles a `GET` with no body to the host `api.github.com`, or to a path under `/api/v3` for GitHub Enterprise. Everything else goes to `next` untouched. So does a request that already has `If-None-Match` or `Range`.
2. The key is the full URL, the `Accept` header and a SHA-256 of the `Authorization` header. The credential itself is never stored or logged. One account is never served another's answer.
3. Remember a 200 with an `ETag` when its body is within the bound, reading the body in full first. Drop the least used entries to stay within the totals. A body over the bound is passed on whole and not remembered.
4. On a 304, answer a 200 with the remembered body. Its headers are the remembered ones, with those the 304 carries put over them, so `Link` stays and the rate limit headers are current. Each caller gets its own body reader.
5. Any other status passes through and leaves the entry alone, except 401, 403, 404 and 410, which drop it. A 403 for a rate limit (`X-RateLimit-Remaining: 0`, or `Retry-After`) keeps it.
6. Do not change the caller's request: clone it before adding the header.
7. Wrap `forgeHTTPClient`'s transport with it. The log downloads that follow a redirect to another host are not touched, by step 1.

**Tests**, each on an `httptest` server through a transport that sends the GitHub host to it:

- `TestAnUnchangedAnswerIsServedFromMemory`: the second call sends the ETag, and the body and `Link` are the same.
- `TestAChangedAnswerReplacesTheOld`.
- `TestAnotherCredentialIsNotServedTheAnswer`.
- `TestARefusalForgetsTheAnswer`, and that a rate limit keeps it.
- `TestALargeAnswerIsNotRemembered`, and that the caller still reads all of it.
- `TestTheTotalsAreHeld`.
- `TestAPostIsNotTouched`, and a GET to another host.
- `TestConcurrentReadsHaveTheirOwnBodies`, under `-race`.

**Verify:** `go test -race ./web/bridge -run 'Unchanged|Changed|Credential|Refusal|LargeAnswer|Totals|NotTouched|ConcurrentReads'`

## Task 2: Wait after a restart

**Goal:** `reconcile` raises no question for a failure that waiting cures.
**Files:** `web/bridge/factory_recovery.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_auto_settle.go`, new `web/bridge/factory_forge_wait_test.go`

**Steps:**

1. In `reconcile`, keep the failure as `factoryObservationFailure` gives it and sort it with `classifyObservationFailure`. For a rate limit, raise `c.obs.pauseUntil` as `observeFor` does. Move that part of `observeFor` into one function both call.
2. The branches that settle an effect from local evidence run as they do today, including the one that collects a finished turn from its worker. Only where `reconcile` would write `observe_unknown`, `recovering` or `worker_unknown`, and the failure is transient, rate limited or cancelled, does it instead return the item unchanged with a `*factoryForgeWait`.
3. When the last effect is `dispatched` and `c.executing` says this process is running it, `reconcile` raises nothing: the step settles by itself. It clears a `recovery` decision the item already has, puts the item in the state the step runs in, and returns. An item in the state `stopping` is left to the branches it has today.
4. An item in the state `stopping` is treated as in step 2: it stays `stopping`, and is checked again.
5. `Recover` treats a `*factoryForgeWait` as neither an error nor a conflict: it records the item as waiting and goes on. Once the pause is known, it does not read the forge for the items after it. They are recorded as waiting too, after their workers are reattached.
6. The tick reconciles the items recorded as waiting before it derives steps, once the pause has lifted, and takes each off the list when `reconcile` returns anything else. Until then no step is derived for them. A transient failure backs off as `observeFor`'s does, and becomes the recovery decision only after `factoryTransientWindow`. A rate limit never does.
7. The list is kept in memory. A restart builds it again, because `Recover` visits every unfinished item.
8. For a person's `reconcile` or `recover` command, answer 409 with `GitHub is limiting requests until <time>. Marshal checks again by itself after that.`, using the forge's own name. The decision stays as it was. For another transient failure: `<Forge> did not answer. Try again in a minute.`
9. While an item waits this way, its status has `waitingOn` `forge` and a reason in the same words, if the item has no decision. Use the value the status already has for a forge pause.

**Tests:**

- `TestARateLimitDuringRecoveryRaisesNoQuestion`, for a settled item, one with a dispatched review, and one whose worker is still live.
- `TestRecoverStopsReadingOnceLimited`: with five items, the forge is read once.
- `TestCheckAgainOnARunningStepRaisesNothing`: a review whose automated pass is running, and one whose turn is running, with and without an old recovery decision.
- `TestAWaitingItemIsReconciledWhenThePauseLifts`, on the test clock.
- `TestAFinishedTurnIsCollectedDuringARateLimit`.
- `TestAnOutageBecomesAQuestionOnlyAfterTheWindow`.
- `TestAPermanentFailureStillAsksAtOnce`: a rejected credential.
- `TestCheckAgainDuringARateLimitSaysWhen`: 409, the words, and the item's version unchanged.

**Verify:** `go test ./web/bridge -run 'RateLimit|Limited|Waiting|RunningStep|Collected|Outage|Permanent|Recover|Reconcile'`

## Task 3: Clear what is already stuck

**Goal:** items stopped by an older version clear themselves.
**Files:** `web/bridge/factory_auto_settle.go`, `web/bridge/factory_auto_settle_test.go`

**Steps:**

1. `factoryAutoSettleDue` also accepts the state `recovering` when the decision's reason starts with `forge API returned ` and the status after it is 403 with the words `rate limit`, or 429, or 5xx. The words are matched without case.
2. These are not limited to one check for each effect, and do not need an effect. They are due when no pause is in force, and at most once in five minutes for one item.
3. A decision with any other reason, or in any other state, is judged as today.

**Tests:** `TestAnOldRateLimitRecoveryClearsItself`, `TestItIsNotCheckedWhilePaused`, `TestItIsCheckedAtMostOnceInFiveMinutes`, `TestAnOrdinary403IsLeftForAPerson`.

**Verify:** `go test ./web/bridge -run 'AutoSettle|OldRateLimit|WhilePaused|FiveMinutes|Ordinary403'`

## Final verification

- `gofmt -l web` prints nothing; `go vet ./...` is clean.
- `go test ./web/...`, and `go test -race ./web/bridge -run 'Recover|Reconcile|Observe|Conditional|Unchanged'`.
- Add to `docs/marshal-factory`'s operator notes, or the closest existing page about the forge, that unchanged answers are free and that a limit is waited out.

## Integration note

No screen and no stored format changes. After it is live, `gh api rate_limit` does not show the factory's own use when the two sign in differently: read the daemon's log for `forge rate limit` instead.
