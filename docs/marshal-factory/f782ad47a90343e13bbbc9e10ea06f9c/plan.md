# A resumed factory worker keeps its approved mode: plan

- **Goal:** a factory worker's session is loaded and resumed in the mode its approval gives its role.
- **Spec:** `docs/factory-resume-keeps-mode/feature-spec.md` (M1–M5)
- **Base commit:** `85422604d` on `main`. Every anchor below was checked there.
- **Non-goals:** what Auto allows; storing a session's mode in the project database; other things a load does not restore.
- **Assumptions:** the bridge and the agent it starts are the same release; an older agent ignores the policy on a load, as it does now. A person who changed a live worker's mode by hand sees the approved mode again after the worker is parked and brought back.

## Contracts

In `web/bridge/factory_ownership.go`:

```go
// factorySessionPolicy is the starting policy of a factory worker's session, as
// session/new, session/load and session/resume take it: what the approval's
// config gives the role. A reviewer runs in Ask with the build-and-test grant;
// an implementer runs in Act, with Auto as approved, and carries no verify key.
func factorySessionPolicy(conf FactoryConfig, role string) *sessionPolicy

// factoryRestorePolicy is the policy a factory worker's saved session is loaded
// with: its item's latest approval, for the worker's role. It is nil for an
// agent that is not a factory worker, and for one whose item or approval cannot
// be read.
func (f *Fleet) factoryRestorePolicy(a Agent) *sessionPolicy
```

In `web/bridge/registry.go`:

```go
// sessionPolicy is the mode a session starts or is restored in. A nil field is
// left out, and the agent's own default stands for it.
type sessionPolicy struct {
	Mode   string `json:"mode,omitempty"`
	Auto   *bool  `json:"auto,omitempty"`
	Verify *bool  `json:"verify,omitempty"`
}
```

`sessionParams` gains, and `sessionInfo` gains the same value as `policy`:

```go
// Policy is the mode a factory worker's session is restored in, re-sent on
// load and resume because the agent keeps no mode with a stored session. Nil
// omits it for every other session.
Policy *sessionPolicy `json:"policy,omitempty"`
```

## Task 1: The agent applies a policy on load and resume

**Goal:** `session/load` and `session/resume` honour `policy` as `session/new` does.

**Files:** `internal/acp/session.go`, `internal/acp/session_test.go`

**Steps:**

1. In `SessionManager.Load` and `SessionManager.Resume`, validate `p.Policy` with `PolicyParams.validate` straight after `decodeLifecycleParams`, before anything is adopted or replaced, as `session/new` validates before it starts a runtime.
2. After `startRuntime` succeeds and before `publishReplacement`, call `applyPolicy`. When it fails, close the new runtime with `closeRuntimeOnce` under `shutdownCtx`, as `session/new` does, and return the error. The session is then not published.
3. Leave the two adoption branches (`m.listening` with a live runtime) alone: they change no mode.
4. Correct the comment on the `Policy` field of `sessionParams`: it is honoured by `session/new`, `session/load` and `session/resume`, and a live session that is adopted keeps its own mode.

**Tests**, in `session_test.go`, with `policyTestRuntime` and `policyTestManager`; name the session as `TestSessionLoadUsesExistingSessionOption` does:

- `TestSessionLoadAppliesPolicy`: `{"mode":"act","auto":true}` leaves the runtime in Act with Auto.
- `TestSessionResumeAppliesPolicy`: `{"mode":"ask","auto":false,"verify":true}` leaves it in Ask with verify.
- `TestSessionLoadRejectsInvalidPolicyBeforeReplacing`: `{"mode":"ask","auto":true}` is refused, and the runtime already held for the session is not closed.
- `TestSessionLoadWithoutPolicyChangesNothing`: a load with no policy leaves the configured mode.
- `TestAnAdoptedSessionKeepsItsMode`: with a listening manager and a live runtime in Act, a load carrying Ask leaves it in Act.

**Verify:** `CGO_ENABLED=1 go test ./internal/acp -count=1` passes.

**Commit:** `factory-resume-keeps-mode: task 1 — a load and a resume apply a policy`, with the trailer `Plan-step: 1`.

## Task 2: The bridge sends a factory worker's mode with every restore

**Goal:** M1, M3 and M5 on the bridge.

**Files:** `web/bridge/registry.go`, `web/bridge/factory_ownership.go`, `web/bridge/fleet.go`, `web/bridge/factory_worker_routing_test.go`, `web/bridge/factory_ocr_test.go`

**Steps:**

1. Add `sessionPolicy` and the `Policy` field to `sessionParams` in `registry.go`, and a `policy *sessionPolicy` to `sessionInfo`.
2. Add `factorySessionPolicy` and `factoryRestorePolicy` beside `factoryRestoreRoute`, which reads the item and its latest approval the same way. Use `factorySessionPolicy` in `ResumeFactoryWorkerFresh` in place of the mode, auto and verify it works out itself, so one function says what each role's mode is. What that call sends does not change.
3. Give `LoadRoutedOCR` and `LoadFleetRoutedOCR` a last parameter `policy *sessionPolicy`. Each sends it on `session/load` and, once the session is tracked, records it with a new `setPolicy(id string, policy *sessionPolicy)` written like `setOCRWorker`. `LoadRouted` and `LoadFleetRouted` pass nil.
4. In `restoreSession` in `fleet.go`, pass `f.factoryRestorePolicy(a)` in both branches. It covers a parked resume, a restart's restore and a reattach, which all go through it.
5. A worker that was spawned, or freshly resumed, is recorded too, so that a restart of its process restores it: call `setPolicy` beside the two other `setOCRWorker` calls, one in the spawn in `fleet.go` and one in `ResumeFactoryWorkerFresh`. The spawn's agent record holds the item and role before this point; pass `f.factoryRestorePolicy(a)`.
6. In `resumeAll`, read each session's policy in the same locked loop that reads `ocrWorker`, and send it with `session/resume`.

**Tests**, in `factory_worker_routing_test.go`, with `routedParkedWorker` and `captureTransport`; add `sentPolicy` beside `sentRouting`:

- `TestFactoryResumeRestoresTheApprovedMode`: an item approved with `ImplementerAuto` sends `{"mode":"act","auto":true}` on `session/load`, with no `verify` key.
- `TestFactoryResumeRestoresAReviewerInAsk`: a parked reviewer sends `{"mode":"ask","auto":false,"verify":true}`.
- `TestFactoryResumeKeepsAutoOff`: an approval without Auto sends `"auto":false`, not an absent key.
- `TestARestoredOrdinaryAgentSendsNoPolicy`: an agent with no factory item sends no `policy` key.
- `TestAFreshResumeSendsTheSameMode`: `ResumeFactoryWorkerFresh` sends the same policy on `session/new` for each role.
- `TestAProcessRestartRestoresTheMode`: after a load, `resumeAll` sends the same policy on `session/resume`, and none for a session that has none. Follow the test in `factory_ocr_test.go` that restarts a child to check the OCR binding.

**Verify:** `go test ./web/bridge -run 'Factory|Resume|Restore|OCR|Registry' -count=1` passes.

**Commit:** `factory-resume-keeps-mode: task 2 — every restore sends the approved mode`, with the trailer `Plan-step: 2`.

## Final verification

```bash
gofmt -l internal web
go vet ./internal/acp/... ./web/...
CGO_ENABLED=1 go test ./internal/acp/... -count=1
go test ./web/... -count=1
```

`gofmt` prints nothing and the rest pass.

## Integration note

`Provider lists 1` (pull request 843) also changes how a worker is brought back.
If it has merged, keep both changes: the worker's new route and its mode travel
together. After the deploy, check a worker approved with Auto in a later round by
what it does: it asks nobody. Its `access` in `GET /api/agents` is not proof on its
own, because `setAccess` in `fleetevents.go` keeps the value it holds when a
restored session reports a lower revision.
