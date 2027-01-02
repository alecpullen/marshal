# Rounds that count 1: a round says why it exists

**Goal**: a repair round's prompt names every reason the round was started, whatever started it: a grant, a resume or a retry. A round with no reason it can state is never sent. This ends the loop where a round granted for a conflict changed nothing.

**Base**: current `origin/main`. **Design**: [Rounds that count](../design.md), D4.

**Scope and assumptions**:

- **Code:**
  - `web/bridge/factory_prompts.go`: the repair section of the implementer prompt, `factoryConflictRepairTarget` and `factoryRestackConflict` as the prompt calls them;
  - `web/bridge/factory_ready_conflict.go`, and wherever the journal records that the delivery pull request conflicts (`pr_conflicting`);
  - the controller path that starts an implement after a grant or a resume (`factory_controller.go`, near the allowance check);
  - tests.
- **The failure, from strix:** on *CI speed 2* (6e82b0c1), the loop ran four times on 14 and 15 December:
  1. `pr_conflicting` asked for an implementer to merge main;
  2. `exhausted` stopped for a round;
  3. the person granted one;
  4. `resumed_after_waiting` started the implement;
  5. the implementer reported "no findings and no failed check" and changed nothing;
  6. the pull request still conflicted.

## Task 1: reproduce

- [ ] Write the failing test first: an item whose pull request conflicts with its target while its allowance is spent stops `exhausted` with the conflict reason. After a grant, the implement that follows has a prompt carrying the merge instruction, with the target's head.
- [ ] The same, for a restack conflict.
- [ ] Find why the conflict is not found for the granted implement. The prompt reads it from the implement effect. It should read it from the journal's newest unanswered conflict, which stays owed until a merge that answers it is published.

## Task 2: the prompt names every cause

- [ ] Write the failing tests first. A round's prompt names each cause that applies, and a round with several causes names all of them:
  - an owed conflict;
  - findings;
  - failed checks;
  - an answered question;
  - an interrupted implement;
  - a hand-back.
- [ ] Derive the causes in one place, from the journal, and use that in the prompt. Plan 2 records the same derivation on the round.

## Task 3: never a round with nothing to do

- [ ] Write the failing test first: when the factory would start an implement whose prompt has no cause to state, it raises a decision instead. The decision says the round had nothing to repair and offers to check the item again.
- [ ] Add the guard before the implement is prepared, beside `no_progress`.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/` and `TestWebIsStdlibOnly`.
- In the pull request, give the prompt text the Task 1 test produces for the granted implement.
- Commit each task separately.
