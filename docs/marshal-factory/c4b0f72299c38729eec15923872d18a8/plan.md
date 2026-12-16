# Self-resolving stops 9: a ready item that goes back to work returns its pull request to draft

**Goal**:
- **Back to draft:** every path that takes a ready item back to work returns its delivery pull request to draft first. Work here means a restack, an implement, a review, or an update. The conflicting-PR path and the target-moved path already do this.
- **No silent wait:** an item whose pull request is open and not a draft, while the item is not ready, is never left waiting without a word.

**Base**: current `origin/main`. **Design**: [The factory settles its own stops](../design.md), D6: an item that needs nothing from anyone must not look like it is waiting on checks.

**Scope and assumptions**:

- **Code:**
  - `web/bridge/factory_controller.go`:
    - the ready branch of the derivation, around "A ready pull request that now conflicts with its base is repaired, not revoked";
    - `factoryReadyEvidence`, which requires `p.Draft`;
    - the paths that leave `ready`;
  - the completion batch's merge-refused path (`completion_merge_conflict`, `completion_batch_stopped`);
  - the `need_conflict` decision and its answers;
  - tests.
- **From strix, 14–15 December.** Three items were marked ready (`set_ready`) and then went back to work with their pull requests still marked ready:
  - #439 (*Factory queue priority 1*);
  - #395 (*Subscription usage 2*);
  - #392 (*Marshal's factory access*).

  In each, the journal shows one or both of:
  - a batch merge refused because the pull request conflicted with main: `completion_merge_conflict`, then `completion_batch_stopped`;
  - a `need_conflict` decision ("need … is not in this factory") that was answered and resumed.

  After either, a restack and repair rounds ran with no `set_draft`. Each later round passed review and every check. `factoryReadyEvidence` then refused readiness because the pull request was not a draft. The ownership check raises no conflict for an item that is not ready, so each item sat in `checking` for up to 12 hours with nothing to do. The Floor showed it under *Waiting on checks*. Converting each pull request back to draft by hand let the factory continue.

## Task 1: every exit from ready returns the PR to draft

- [ ] Write the failing tests first, one per path:
  - **A refused merge:** a batch merge the forge refused because the pull request conflicts. The item's next step is `set_draft`, before any restack or resume;
  - **An answered need conflict:** an answer to a `need_conflict` decision that resumes work on a ready item. Its next step is `set_draft`;
  - **Any other work:** any other decision answered on a ready item, or a retry, that leads to work. The same rule applies, and a test enumerates the decision kinds;
  - **No change for today's two paths:** the conflicting-PR path and the target-moved path, which already draft, behave as today.
- [ ] Find each path by its journal events, and make the draft the first step of each. Prefer one place in the derivation: "a non-ready item whose newest pull request the journal records as not draft, and whose next step is work, derives `set_draft` first". That rule is preferred over one fix per path.

## Task 2: an item already in this state recovers by itself

- [ ] Write the failing tests first:
  - an item in `checking` whose newest round is reviewed and green, whose pull request is open, not a draft, and at the round's head with the factory's own base, derives `set_draft` and then `set_ready` on the next passes. It is not left without a step;
  - an item in that state whose pull request's head is not the journal's still raises the ownership conflict, as today.
- [ ] Add the case to the derivation. The pull request is the factory's own, so a draft-then-ready cycle is safe, and the person sees one *Ready to merge*.

## Task 3: no silent wait

- [ ] Write the failing test first: an item in `checking` whose derivation produced no step, whose queue context names no reason, and whose checks are all complete on its head for longer than the ready poll interval reports `waitingOn: worker`, with a reason naming what it is about to do, rather than `checks`. Factory health counts it as an item that should be moving.
- [ ] Add the case to the status derivation, and the count to health.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/` and `TestWebIsStdlibOnly`.
- Commit each task separately.
