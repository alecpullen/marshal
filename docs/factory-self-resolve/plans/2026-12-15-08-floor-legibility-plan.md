# Self-resolving stops 8: the Floor survives an unreadable item, and a recovery stop names its step

**Goal**:
- **An unreadable item:** an item the Studio cannot decode shows as one row that says it cannot be read. It does not empty the whole Floor.
- **A recovery stop:** the stop names the step whose outcome is uncertain. It says the factory lost track of a worker only when that step is a worker's turn.

**Base**: current `origin/main`. **Design**: [The factory settles its own stops](../design.md), D6: what stays the person's must be visible, and must say what it is.

**Scope and assumptions**:

- **Code:**
  - `app/lib/src/client/bridge_client.dart`: `_summaries` and `factoryItems`, which decode the items list in one pass;
  - `app/lib/src/model/factory_store.dart` and `app/lib/src/model/floor_list_model.dart`;
  - `app/lib/src/model/work_item_model.dart`: `stopCopyOf`, whose `recovery` case is always "The factory lost track of the worker";
  - the Floor's row widgets under `app/lib/src/ui/`;
  - fixtures in `app/test/support/screens.dart`;
  - tests.
- **From strix, 15 December:**
  - One item with an approval in the legacy shape (fixed by #505) made `FactoryItem.fromJson` throw. The Floor then showed only "The bridge sent an answer this Studio cannot read".
  - *Fast restart 3*'s uncertain step was a restack, which the bridge's own git runs, with no worker turn in it (fixed by #503). The Studio still titled it "The factory lost track of the worker".
- **What the bridge already gives:** a recovery decision's `reason` names the step ("factory effect outcome uncertain: restack: …"), and the item's newest effect carries its kind and whether it had a worker. Nothing new is needed from the bridge.
- **Design system:** read `docs/studio-flutter/design-system.md` before touching `app/lib/src/ui/`. Build from the kit, and reuse `StateMessage` for the unreadable row's body.

## Task 1: one unreadable item is one unreadable row

- [ ] Write the failing tests first:
  - a list whose second item throws when decoded yields the other items, plus one unreadable entry carrying the item's id, its title if the raw JSON has one, and the decoding error;
  - the Floor shows that entry as a row in *Waiting on you*. The row says "This item can't be read by this Studio", gives the id, and offers *Copy details*, which copies the error. The row is not counted as an item that needs a decision;
  - a list with no bad item is decoded exactly as today.
- [ ] Decode each item on its own in the client. Carry the unreadable ones beside the readable ones through the store, and give the Floor a row for them. Add fixtures for the row.

## Task 2: a recovery stop names its step

- [ ] Write the failing tests first:
  - **A worker's turn** (implement or review) that is uncertain keeps today's copy, naming the worker;
  - **A restack, publish, push, merge or other bridge step** that is uncertain is titled "The factory can't tell whether the <step> finished". The body says no worker is involved, and that retrying runs the step again;
  - **An unknown effect kind** reads "a step", never "the worker".
- [ ] Pass the uncertain effect's kind to `stopCopyOf`, and branch the `recovery` copy on it. Use the same step words as the item's stage strip.

## Verify

- Run `flutter analyze` and `flutter test --exclude-tags=chrome` in `app/`.
- Include `scripts/ui-shots.sh` renders of the unreadable row and of both recovery copies in the pull request.
- Commit each task separately.
