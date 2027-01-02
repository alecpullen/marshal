# Self-resolving stops 1: restart casualties recover themselves

**Goal**: after a daemon restart that did not drain, the factory recovers each effect left in flight, without asking the person, when it has proof that the restart took the worker:
- a review is re-run;
- an implement resumes in the same checkout with the worker recorded stopped by the factory, at no allowance;
- a publish, push or merge is reconciled from the forge once.

**Base**: current `origin/main`. **Design**: [The factory settles its own stops](../design.md), D1.

**Scope and assumptions**:

- **Code:**
  - `web/bridge/factory_recovery.go`: the recovery pass that raises `recovery`, and the two places that raise `worker_failed` "retry requires additional allowance";
  - `web/bridge/factory_restart_worker.go`: the existing path for a worker that was idle when the restart came;
  - `web/bridge/factory_ownership.go`: the attested fresh resume;
  - the controller's reconcile (`c.reconcile`);
  - tests.
- **The proof both conditions need:**
  - **The boot:** the effect was dispatched by an earlier daemon boot. The activation's boot id is already journalled with a deployment; record it on each dispatched effect if it is not there.
  - **The runtime:** the observation lists the worker in `AbsentWorkers`, and the fleet can say so (`RuntimeKnown`).
- **Contention:** the *Fast restart* plans change the same files. Read what has merged, and build on it.

## Task 1: the proof

- [ ] Write the failing tests first:
  - an effect dispatched under one boot and uncertain under another, whose worker is absent, is recoverable by the factory;
  - the same boot, an unknown runtime, or a worker that is present is not, and raises `recovery` as today.
- [ ] Record the dispatching boot on effects, if it is not already recorded, and derive the proof in one function.

## Task 2: each kind of effect

- [ ] Write the failing tests first:
  - **A review:** with the proof, the review is prepared again for the same head, and no decision is raised.
  - **An implement:** with the proof, the journal gains a `factory_attestation` naming the worker and the boot. The worker resumes in its checkout with a prompt saying its previous turn was cut off by a restart. No `worker_failed` decision is raised, and no allowance is spent.
  - **A publish, push or merge:** with the proof, one reconcile runs and settles the effect from the forge.
  - **A second time:** an effect the factory already recovered once that is uncertain again raises `recovery` for the person.
- [ ] Implement each in the recovery pass. Journal the factory's attestation as its own kind, so the history shows who decided.

## Task 3: the person sees what happened

- [ ] Write the failing test first: the item's timeline shows "recovered after a restart" for each kind, with the boot it happened in, and the Floor's waiting-on reads worker, not person, while it happens.
- [ ] Add the timeline wording beside `operator_attestation`.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/` and `TestWebIsStdlibOnly`.
- On a local daemon with a test factory item mid-implement, show in the pull request a hard restart (`systemctl --user restart`, or killing the process) and the item carrying on by itself.
- Commit each task separately.
