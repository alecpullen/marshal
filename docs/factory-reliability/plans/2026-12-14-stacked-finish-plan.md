# A stacked item's finish names the merge that comes first

**Goal**: when a ready item's pull request merges into the branch of an item it needs, not into the target branch, the Studio says so before the person presses anything. It names the need by its short ID and title, opens that item in one tap, and does not offer a merge the bridge will refuse. The need's own finish says which items are waiting on it.

**Base**: `6ce434900`. **Design**: [Factory reliability](../README.md), finding 10.

**Scope and assumptions**: the Studio's finish ask, the item page and the attention list. The bridge's rules do not change. `factoryMergeOrderRefusal` in `web/bridge/factory_completion_batch.go` stays the authority. It refuses a merge whose pull request base is not the target branch, naming the unmerged needs, or asking for the retarget once none is left. `factoryRetargetPlan` moves the pull request onto the target branch by itself once the last need merges (spec §4.5). Everything the Studio needs is already on the item: `stack.state`, `stack.baseBranch`, `stack.needs` (each with `itemId` and `merged`), the pull request's `baseRef`, and the draft's target branch. The TUI fleet has no factory merge control, so it is out of scope.

## Background

On December 14, B5 (EF95F8) reached Ready with pull request #388 based on `marshal/factory/8daf8119…`, the branch of B1 (8DAF81), which it needs. B1 was also Ready, with #340 open against main. B5's finish ask showed the usual three actions with Complete as primary. Pressing Merge and complete drew the bridge's refusal in red, naming B1 only by its 32-character ID in a branch name and in a "merge … first" sentence. Nothing linked to B1, and nothing on B1 said that B5 and F945AB were waiting on it. At the time, 33 non-terminal items had needs, so this will recur on most stacked work.

## Task 1: the model knows when a finish waits on another merge

**Files**: `app/lib/src/model/work_item_model.dart` (the completion ask, around the `item.state == 'ready'` branch), `app/lib/src/model/merge_target.dart`, a new small model file if the logic does not fit there, and their tests under `app/test/model/`.

- [ ] Write the failing tests first, with fixture items for these cases:
  - A ready item stacked on one unmerged need.
  - A ready item stacked on two needs, one of them merged.
  - A ready item whose needs have all merged but whose pull request still has the need's branch as its base, which is the retarget window.
  - A ready item with no stack.
- [ ] Add a pure function that answers, for an item and the items the store holds:
  - whether its merge is blocked by order;
  - which needs come first, as their short ID and title (falling back to the short ID when the need is not loaded);
  - whether the item is only waiting for the bridge's retarget.
  
  The function's rule mirrors `factoryMergeOrderRefusal`. The pull request's base differs from the target branch, and the unmerged entries of `stack.needs` are the merges that come first. Its doc comment names that Go function, so a change to one is looked for in the other.
- [ ] When the merge is blocked by order, the completion ask changes as follows:
  - Its title says the work is ready and merges after the named need or needs.
  - Its body explains in one sentence that the pull request moves onto the target branch by itself once those merge.
  - Merge and complete is drawn disabled, with that sentence as its note, the same way `noMergeTargetNote` disables it when there is no pull request to merge.
  - Complete is no longer the primary action, because completing without merging would leave the work unlanded. The primary action opens the first unmerged need.
- [ ] In the retarget window, the title says the pull request is moving onto the target branch, and Merge and complete stays disabled with a note saying why.
- [ ] Add the reverse direction to a need's own completion ask. When other ready or in-progress items are stacked on it, the body lists them by short ID and title, so the person sees what the merge unblocks.

## Task 2: the screens draw it from the kit

**Files**: `app/lib/src/ui/factory/item_asks.dart`, the attention list's row, `app/test/support/screens.dart`, and the affected golden and state tests.

- [ ] Read `docs/studio-flutter/design-system.md` first. Use `AskCard`'s existing disabled-action note and action set, and add no one-off widget. If the card cannot draw an action that opens another item, extend the kit as §10 describes: the document, the component, the gallery and the goldens together.
- [ ] Tapping the need's name, or the primary action, opens that item's page in the same way the attention list does.
- [ ] Where the attention list shows a ready item that waits on another merge, it shows "after" followed by the need's short ID. That item sorts below the need, so the merge that unblocks it is the one seen first.
- [ ] Map the bridge's order refusal to this wording for the rare case where it still arrives, for example a need that unmerged between the read and the press. Show the need's short ID and title rather than the raw branch name, and keep the bridge's text available in the error's details.
- [ ] Give the forge's own merge refusals plain words in the failed-merge ask as well. On December 14, a branch protection that required up-to-date branches made GitHub refuse five green pull requests with "405: 6 of 6 required status checks are expected", and the Studio showed that sentence as it came. Where the bridge's stopped step carries a forge refusal, say what it means in the project's terms: the branch is behind its target and the forge requires it to be up to date, or a required check has not reported on this head. Keep the forge's text in the details. If the bridge does not record enough to tell these apart, add the distinction to the stopped step's record in `web/bridge` and regenerate the contract, rather than matching the forge's prose in the Studio.
- [ ] Register fixtures for the blocked, retarget-window and need-with-dependents states in the screen registry, so the states, overflow and tooltip tests cover them.

## Verify

- Run `flutter analyze` and `flutter test` in `app/`.
- Run the contract currency test, `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent`. It should still pass, because no contract change is expected.
- Render the item page for the three new fixtures with `scripts/ui-shots.sh` and include the shots in the pull request.
- Commit each task separately.
