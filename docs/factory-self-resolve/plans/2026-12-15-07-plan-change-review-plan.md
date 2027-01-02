# Self-resolving stops 7: a plan change waiting for you is shown, and you can authorize it

**Goal**: a proposed plan change that waits for the person:
- shows in the Floor's *Waiting on you*;
- opens to a comparison of the approved plan and the proposed one;
- can be authorized, rejected or withdrawn from the Studio.

Today the Studio can only send a proposal. Nothing shows one that waits, and nothing authorizes it, so a change proposed in the Studio sits unseen. The plan-revisions spec (`docs/studio-fleet-factory/factory-plan-revisions-spec.md`) already requires this. The Flutter Studio carried over only the *Propose a change* sheet.

**Base**: current `origin/main`. **Design**: [The factory settles its own stops](../design.md), D6: what stays the person's must be visible as the person's.

**Scope and assumptions**:

- **Bridge:** `web/bridge/factory_queue_context.go` (the item status's `waitingOn`), and the revision commands that already exist: `revision_authorize`, `revision_reject`, `revision_supersede`.
- **Studio:**
  - `app/lib/src/model/revision_model.dart`, `app/lib/src/model/floor_list_model.dart` and `app/lib/src/model/factory_store.dart`;
  - `app/lib/src/ui/factory/revision_sheet.dart`, and the item panel that opens it (`shell.dart`, around the `showRevisionSheet` call);
  - fixtures in `app/test/support/screens.dart`.
- **No assessment:** no plan-revision planner is wired in the shipped daemon (`unavailableRevisionPlanner`), so every proposal's assessment ends `unavailable`. The person then chooses the routing and the strategy explicitly, as the bridge already requires. Wiring a planner is out of scope.
- **From strix, 15 December:** proposals on *Factory forges 4* and *Native apps 5* could only be authorized by a command sent to the daemon's socket. The person never saw that one was waiting.
- **Design system:** read `docs/studio-flutter/design-system.md` before touching `app/lib/src/ui/`. Build from the kit, and reuse `AskCard` for the waiting row.

## Task 1: the bridge says the person has the move

- [ ] Write the failing tests first:
  - an item with a proposal whose status is `proposed` or `awaiting_authorization`, and whose assessment is not pending or running, reports `waitingOn: person` with the time the proposal was saved, whatever its work is doing;
  - its status names the proposal's id, so a client can open it;
  - a proposal that is authorized, rejected, superseded or activated does not.
- [ ] Add the case where the item status's `waitingOn` is derived, and a `pendingRevision` field to the item status. Regenerate the Dart contract and pin the tag.

## Task 2: the Floor and the item show it

- [ ] Write the failing tests first:
  - the Floor's *Waiting on you* lists the item, with the line "Plan change waiting for you" and an *Open* action;
  - the item panel shows a *Plan change* card with:
    - the approved and proposed plans compared, as changed lines;
    - the assessment's state, with "not assessed" when it is unavailable;
    - who proposed it, and when.
- [ ] Add fixtures for proposed, unassessed, assessed and authorized-pending-activation, and register the screen's states in `app/test/support/screens.dart`.

## Task 3: authorize, reject, withdraw

- [ ] Write the failing tests first:
  - *Authorize* sends `revision_authorize` with the proposal's id, version, base and candidate hash, and the routing and strategy the person chose;
  - **Defaults:** `amend` and `wait_safe`, or the assessment's recommendation when there is one. The person can change both, and each choice says what it does in a sentence;
  - *Reject* and *Withdraw* send `revision_reject` and `revision_supersede`;
  - **A stale proposal:** a conflict saying the item moved to a newer revision says so, and offers to propose the same change again against the newer revision;
  - **A stopped item:** after an authorization, an item stopped on a decision says the change applies at its next step, and offers *Retry* beside it.
- [ ] Build it on the revision model, and use the store's existing command path.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/`, `TestWebIsStdlibOnly` and the Dart contract currency test.
- Run `flutter analyze` and `flutter test --exclude-tags=chrome` in `app/`.
- Include `scripts/ui-shots.sh` renders of the Floor row and the *Plan change* card in the pull request.
- Commit each task separately.
