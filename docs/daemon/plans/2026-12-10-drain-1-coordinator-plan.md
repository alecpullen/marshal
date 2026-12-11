# Durable intent and the admission coordinator implementation plan

> For agentic workers, use superpowers:subagent-driven-development or superpowers:executing-plans to implement one checked task at a time.

**Goal** — Make restart intent survive disconnects and serialize activation against new work.

**Architecture** — Store one versioned operation per daemon instance. The bridge owns the in-memory admission decision and delegates durable transitions to a small stdlib-only package also readable by the launcher and offline CLI.

**Tech stack** — Go, JSON, existing workspace persistence and Go-to-Dart contract fixtures.

**Spec** — [Restarting a busy daemon](../durable-restart-drain.md). Foundation for plans 2–7. Keep public capabilities off until plan 5.

## Global Constraints

Read the approved design at `docs/daemon/durable-restart-drain.md` and follow the numbered implementation order in its plan index. Use the daemon instance’s private state directory. Persist no prompts, credentials or transient ownership proof. Use injected clocks, IDs and isolated directories. Never acknowledge a transition the store could not commit.

## Review Focus

Exercise a duplicate request after disconnect, equal version strings with different bytes, uncertain storage writes, stale owner acknowledgements and cancellation racing activation.

### Task 1: Persist a versioned operation

**Files** — Create `web/bridge/drainstate/store.go` and `store_test.go`. Use `web/bridge/workspace.go` for the existing atomic-write pattern.

**Interfaces** — `drainstate.Record` carries schema version, revision, instance ID, request and predecessor IDs, source boot ID, target pair ID, target version/digests, prior active pair, timestamps, phase, launch-attempt flag, suppressed target and error. `(*Store).Load() (Record,error)` and `CompareAndSave(previous uint64, next Record) error` operate per instance.

- [ ] Add `TestDrainStoreTransitions` with reopen, two competing writers at one revision, file-sync/rename/directory-sync failure, truncated JSON, unknown schema and separate named instances. Assert exactly one writer advances a revision; only genuine absence means no record.
- [ ] Run `scripts/test.sh full ./web/bridge/drainstate -run TestDrainStoreTransitions` and observe the new assertion or missing interface fail.
- [ ] Serialize compare-and-replace across processes using a private dedicated lock file. Write 0600 in the same private directory, sync file, rename and sync directory. For an indeterminate post-rename error keep admission closed and reconcile the committed revision before responding. Treat an unreadable journal as a recovery error.
- [ ] Repeat the focused command. After reopening, a reader sees a complete old or new record. A failed write never produces an acceptance receipt.
- [ ] Commit the tested slice as `feat: persist daemon drain transitions`.

### Task 2: Define status once for CLI and Studio

**Files** — Modify `web/bridge/contract/daemon.go`, contract fixtures and `app/lib/src/client/contract.g.dart`. Add `web/bridge/contract/drain_test.go`.

**Interfaces** — Add optional `DaemonInfo.Drain *DrainStatus`. Expose the stable instance, running and staged pair identities, latest operation ID, observed journal revision, target, phase, observed time, reason, action, and structured `DrainBlocker` values with owner generation and optional `WorkRef`. Keep legacy `restart` independently decodable.

- [ ] Add `TestDrainStatusCompatibility` with a legacy payload, staged-only status, two named project blockers with zero running agents, a failed operation and two same-version builds with different pair IDs. Assert old JSON remains readable and no private paths or prompts are serialized.
- [ ] Run `scripts/test.sh full ./web/bridge/contract/... -run 'DrainStatus|DartContract'` and observe the new assertion or missing interface fail.
- [ ] Define operation phases `installing`, `draining`, `target_changed`, `withdrawing`, `withdrawn`, `activating`, `active`, `failed`, `overridden`. Target staging is a separate fact. Regenerate via `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update` and update `test/contract/daemon-status.json` and the Go/Dart round-trip fixture registrations.
- [ ] Repeat the focused command. Verify the generated Dart currency test and legacy fixture both pass.
- [ ] Commit the tested slice as `feat: describe daemon drain operations in the shared contract`.

### Task 3: Serialize reservations, acknowledgements and withdrawal

**Files** — Create `web/bridge/drain.go` and `drain_test.go`.

**Interfaces** — New `drainCoordinator` owns `Start(instanceID,targetID string, observedRevision uint64)`, `Withdraw(instanceID,drainID string)`, `ReserveRoot`, `ReserveTransfer`, `AcknowledgeOwner`, and `TryActivate`; mutations return a status or a typed refusal. Reservations have opaque IDs, owner generations and idempotent completion.

- [ ] Write `TestDrainCoordinator` with deterministic channels: identical start returns the existing ID; different target conflicts; a delayed start bearing a pre-withdrawal revision cannot reopen the drain; delayed acknowledgements from a prior drain, process or owner epoch are ignored; a transfer invalidates an empty acknowledgement; cancel and activate yield exactly one committed outcome. Include a write failure after every state transition.
- [ ] Run `scripts/test.sh full -race ./web/bridge -run TestDrainCoordinator` and observe the new assertion or missing interface fail.
- [ ] Hold one mutex around intent, owner membership, transfers and the final decision; perform owner RPCs outside it and revalidate epochs on return. Track child creation before spawn. Move to activating only for the exact target with all owners sealed and zero reservations. During withdrawal require acknowledged thaw or verified exit; keep unresolved thaw visible, suppress withdrawn/refused targets across reboot and link explicit retries. Rebuild membership on startup.
- [ ] Repeat the focused command. Race-detector run passes with zero sleeps in the race assertions. No endpoint or sweep advertises the unfinished coordinator.
- [ ] Commit the tested slice as `feat: serialize daemon drain admission and activation`.
