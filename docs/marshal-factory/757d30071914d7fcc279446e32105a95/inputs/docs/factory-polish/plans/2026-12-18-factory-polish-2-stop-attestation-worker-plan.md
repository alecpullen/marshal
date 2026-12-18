# Factory polish 2: a stop attestation names the worker it stopped

Factory: `key: factory-polish-2-stop-attestation-worker`, `needs: []`, `notAlongside: []`.

Make a worker-stop attestation name, park and settle the worker whose turn or
step is unconfirmed — the worker the effect names — instead of always the
item's last worker, which is a reviewer once one has been spawned after the
implementer. One task (R4).

- **Design:** [../feature-spec.md](../feature-spec.md): finding F4, requirement
  R4, decision D4.
- **Authored against:** `main` at `97b0ced89`.
- **Executed as:** one commit per task,
  `factory-polish-2: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move as
other work lands.

---

## Findings

1. **`web/bridge/factory_stop_worker.go`.**
   - `factoryStopWorkerReason(i FactoryItem, stopped []string, said string) string`
     (line 87) names `i.Workers[len(i.Workers)-1].AgentID` (line 88) as the
     worker that stopped.
   - `stopWorker` (line 101) builds the reason at line 166
     (`reason := factoryStopWorkerReason(saved, stopped, cmd.Reason)`), then
     either attests a settled worker — `last := saved.Workers[len(saved.Workers)-1]`
     and `c.attestSettledWorker(saved, last, reason)` (lines 171–176) — or
     settles the in-flight effect through `c.reconcile(ctx, saved, true, reason)`
     (line 179).
2. **`web/bridge/factory_recovery.go`.**
   - The reconcile attestation (lines 1103–1133): `refused =
     factoryAttestationRefusal(item, e, obs, reason)` (1104); on acceptance
     `known := item.Workers[len(item.Workers)-1]` (1110) is the worker
     attested: the effect's `Worker` is overwritten with it (`last.Worker =
     &attested`), the rows with that `AgentID` are parked, and the
     `operator_attestation` event names it (1133).
   - The settled-worker path (lines 1200–1203) passes its own loop worker `w`
     to `factoryWorkerAttestationRefusal(item, obs, reason)` and to
     `attestSettledWorker`.
   - `factoryAttestationRefusal(item, e, obs, reason)` (line 1302) delegates to
     `factoryWorkerAttestationRefusal(item, obs, reason)` (line 1306).
   - `factoryWorkerAttestationRefusal` (line 1312) demands the reason contain
     `item.Workers[len(item.Workers)-1].AgentID` (lines 1318–1322).
   - `factoryAttestable(item, w)` (line 1330) and `attestSettledWorker(item, w,
     reason)` (line 1352) already take a worker.
3. **`web/bridge/factory_controller.go`.** `factoryLastEffect(i FactoryItem)
   *FactoryEffect` (line 771).
4. **`web/bridge/factory_workers.go`.** `FactoryLiveWorkerRuntimes` (line 2028)
   and `StopFactoryWorkerRuntimes` (line 2062) already cover every worker of the
   item that has a live runtime, so the stop itself ends the right process.
   They are unchanged.
5. **Tests.**
   - `web/bridge/factory_stop_worker_test.go`: the `stuckWorker` fixture and
     `newStuckWorker(t, work, effects, role)` build an item with one live
     worker, a `recovery` decision and the effects the call names;
     `stuckTurn(w)` journals an uncertain `implement` whose `Worker` is `w`;
     `sw.stopCommand(requestID, decisionID, version)`, `sw.live()`,
     `sw.assertKept(t)` and `historyHas(item, kind)` are the helpers;
     `TestFactoryStopWorkerAttestsATurnItCannotRead` (line 194) is the
     single-worker case this plan generalises.
   - `web/bridge/factory_recovery_test.go`, `TestFactoryRecoveryAttestationNamesWorker`
     (line 526): the effect carries no worker and the item has one, so the
     fallback to the last worker must keep it passing.
   - `web/bridge/factory_attest_completed_test.go`,
     `TestFactoryAttestationMustNameTheSettledWorker` (line 201) and
     `TestAttestInFlightReviewParksReviewerAndRetryResumesReview` (line 256):
     unchanged behaviour that must keep passing.

## Contracts

New helper in `web/bridge/factory_recovery.go`:

```go
// factoryAttestedWorker is the worker an attestation on item is about: the
// worker the effect e names when it names one, and otherwise the item's last
// worker.
func factoryAttestedWorker(item FactoryItem, e *FactoryEffect) FactoryWorker
```

Two signatures gain the worker the attestation is about:

```go
func factoryWorkerAttestationRefusal(item FactoryItem, w FactoryWorker, obs FactoryObservation, reason string) string

func factoryStopWorkerReason(w FactoryWorker, stopped []string, said string) string
```

No contract change: the wire types and the Studio are untouched.

---

## Task 1: The attestation is about the worker the effect names

**Goal.** `stop_worker` and a person's `recover` attestation name, park and
settle the worker the unconfirmed effect names, falling back to the item's last
worker only when the effect names none.

**Files.** `web/bridge/factory_recovery.go`, `web/bridge/factory_stop_worker.go`,
`web/bridge/factory_stop_worker_test.go`.

**Steps.**

1. In `factory_recovery.go`, add `factoryAttestedWorker` directly above the
   doc comment of `factoryAttestationRefusal`:

   ```go
   // factoryAttestedWorker is the worker an attestation on item is about: the
   // worker the effect e names when it names one, and otherwise the item's last
   // worker. The last worker alone is wrong once a later worker has been spawned
   // — a reviewer after the implementer — because the turn nobody can read still
   // belongs to the earlier worker: it is that worker's runtime the stop ends
   // and that worker the attestation parks (factory-polish R4, D4).
   func factoryAttestedWorker(item FactoryItem, e *FactoryEffect) FactoryWorker {
   	if e != nil && e.Worker != nil {
   		return *e.Worker
   	}
   	if len(item.Workers) == 0 {
   		return FactoryWorker{}
   	}
   	return item.Workers[len(item.Workers)-1]
   }
   ```

2. Change `factoryWorkerAttestationRefusal` to the Contracts signature: the
   parameter `w FactoryWorker` comes after `item`. Replace
   `known := item.Workers[len(item.Workers)-1]` with `known := w`. The two
   checks after it are unchanged: the reason must contain `known.AgentID`, and
   no runtime may be live. Extend the doc comment by one sentence: "The worker
   is the one the attestation is about (factoryAttestedWorker), which is the
   effect's worker when the effect names one."

3. Update the two callers:

   - the settled-worker path (line 1201) passes its loop worker:
     `refused = factoryWorkerAttestationRefusal(item, w, obs, reason)`;
   - `factoryAttestationRefusal` (line 1306) passes the effect's worker:
     `return factoryWorkerAttestationRefusal(item, factoryAttestedWorker(item, &e), obs, reason)`.

4. In the reconcile attestation (line 1110), replace
   `known := item.Workers[len(item.Workers)-1]` with
   `known := factoryAttestedWorker(item, &e)`. Everything after it is
   unchanged: the attestation is recorded against `known`, the effect's
   `Worker` is set to it, the rows with that `AgentID` are parked, and the
   `operator_attestation` event names it.

5. In `factory_stop_worker.go`, change `factoryStopWorkerReason` to the
   Contracts signature: the first parameter is `w FactoryWorker`, and
   `worker := i.Workers[len(i.Workers)-1].AgentID` becomes `worker := w.AgentID`.
   Extend its doc comment by one sentence: "The worker is the one the
   attestation is about, which is not always the item's last
   (factory-polish R4)."

6. In `stopWorker`, replace line 166,
   `reason := factoryStopWorkerReason(saved, stopped, cmd.Reason)`, with:

   ```go
   	// The attestation is about the worker whose effect is unconfirmed when the
   	// last effect names one, and about the item's last worker otherwise — the
   	// worker the settled path below attests (factory-polish R4).
   	named := saved.Workers[len(saved.Workers)-1]
   	if last := factoryLastEffect(saved); last != nil && (last.Status == "dispatched" || last.Status == "uncertain") {
   		named = factoryAttestedWorker(saved, last)
   	}
   	reason := factoryStopWorkerReason(named, stopped, cmd.Reason)
   ```

   The settled path below (lines 171–176) is unchanged: with every effect
   completed, `named` is the item's last worker, which is the worker it
   attests.

7. In `factory_stop_worker_test.go`, add this test after
   `TestFactoryStopWorkerAttestsATurnItCannotRead`:

   ```go
   // TestFactoryStopWorkerAttestsTheWorkerWhoseTurnItCannotRead is the live box's
   // record: the implementer's turn was unconfirmed and a reviewer had been spawned
   // after it, so the item's last worker was the reviewer. stop_worker ended the
   // implementer's runtime — the only one live — and the attestation must name,
   // park and settle that implementer; no record may name the reviewer.
   func TestFactoryStopWorkerAttestsTheWorkerWhoseTurnItCannotRead(t *testing.T) {
   	ctx := context.Background()
   	sw := newStuckWorker(t, json.RawMessage(`{}`), stuckTurn, "implementer")
   	reviewer := FactoryWorker{AgentID: "later-reviewer", SessionID: "review-session", Role: "reviewer", SpawnEffectID: "spawn-reviewer"}
   	updated, err := sw.s.Update(sw.item.ID, "later-reviewer", sw.item.Version, json.RawMessage(`{"kind":"spawn"}`), func(dst *FactoryItem) error {
   		dst.Workers = append(dst.Workers, reviewer)
   		return nil
   	}, time.Now())
   	if err != nil {
   		t.Fatal(err)
   	}
   	sw.item = updated

   	got, err := sw.c.Command(ctx, sw.item.ID, sw.stopCommand("stop", sw.item.Decision.ID, sw.item.Version))
   	if err != nil {
   		t.Fatal(err)
   	}
   	if sw.live() {
   		t.Fatal("the implementer's runtime is still live")
   	}
   	last := got.Effects[len(got.Effects)-1]
   	if !factoryLastAttested(got) || last.Worker == nil || last.Worker.AgentID != sw.w.AgentID {
   		t.Fatalf("the attestation does not settle the implementer's turn: %+v", last)
   	}
   	if !strings.Contains(last.Outcome.Error, sw.w.AgentID) || strings.Contains(last.Outcome.Error, reviewer.AgentID) {
   		t.Fatalf("the attestation names the wrong worker: %q", last.Outcome.Error)
   	}
   	for _, kind := range []string{"worker_runtime_stopped", "operator_attestation"} {
   		for _, h := range got.History {
   			if h.Kind != kind {
   				continue
   			}
   			if !strings.Contains(h.Message, sw.w.AgentID) {
   				t.Fatalf("the %s record does not name the implementer: %q", kind, h.Message)
   			}
   			if strings.Contains(h.Message, reviewer.AgentID) {
   				t.Fatalf("the %s record names the reviewer: %q", kind, h.Message)
   			}
   		}
   	}
   	if len(got.Workers) != 2 || !got.Workers[0].Parked || got.Workers[1].Parked {
   		t.Fatalf("the wrong worker was parked: %+v", got.Workers)
   	}
   	sw.assertKept(t)
   }
   ```

**Verify.**

```bash
go test ./web/bridge -run 'TestFactoryStopWorker|TestFactoryRecoveryAttestationNamesWorker|TestFactoryAttestation|TestAttestInFlightReview|TestFactoryRestartAttestsTheImplementer|TestStopWorkerOnAStaleIdleWorkerSettlesAtOnce|TestAttestationSettlesOnAStaleCachedRunningWorker' -count=1
```

All pass. Before the change the new test fails at the `last.Worker` check: the
attestation rewrote the implementer's turn to the reviewer, parked the
reviewer, and named it in both records.

---

## Final verification

```bash
gofmt -l web/bridge
go vet ./web/bridge/...
go test ./web/bridge/... -count=1
```

`gofmt -l` prints nothing and every test passes.

**Integration notes.**

- No migration and no contract change: journals written before this change
  replay unchanged, and the Studio reads the same records.
- A person's `recover` attestation is held to the same rule: its reason must
  name the worker the unconfirmed effect names. The refusal says which worker
  that is ("the reason does not name worker …"), as it does today.
