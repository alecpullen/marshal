# Rounds that count 4: repeat reviews check the repair

**Goal**:
- **What a repeat review reports:** a review after the first says, for each earlier blocking or should-fix finding, whether the repair fixed it. It reviews the repair's own diff for new defects, and labels a finding in code the repair did not touch as outside the repair.
- **What sends the item back:** an earlier finding left unfixed, a finding in the repair's diff, or any blocking finding.
- **The rest:** should-fix findings outside the repair go to the factory backlog, linked to the item.

**Base**: current `origin/main`, after [plan 2](2026-12-15-02-round-causes-plan.md). **Design**: [Rounds that count](../design.md), D5.

**Scope and assumptions**:

- **Code:**
  - `web/bridge/factory_prompts.go`: the "Repair review" section, which today narrows to the delta only when the previous review was clean, and the review report's parsing (the evidence block and its findings);
  - the factory report contract, for a finding's `fixed` answer about an earlier finding and its `outsideRepair` label;
  - the readiness and send-back rule (`factoryRoundReviewClears` and the review-count helpers `not_converging` reads);
  - the backlog add the MCP tool uses (`factoryToolBacklogAdd` and the store beneath it);
  - tests.
- **Why this matters:** on strix, 154 of 161 findings on long-running items were new when raised. In 42 reviews after the first round, the reviewer raised should-fix findings the earlier reviews had not.
- **Contention:** *Reviewer verify 2* also rewrites the review prompt. If it has merged, build on its text. If it is running, do not run alongside it.
- **Unchanged:** the first review of an approval still reads the whole branch.

## Task 1: the report says what was fixed

- [ ] Write the failing tests first:
  - a repeat review's prompt lists the earlier review's blocking and should-fix findings, with their ids, and asks for each whether the repair fixed it;
  - the report's parser reads those answers, and a finding with `outsideRepair`;
  - a report missing an answer for an earlier finding is incomplete, in the same way a review missing its evidence is today.
- [ ] Extend the prompt and the parser. The prompt's text is fixed per round: the earlier findings are evidence placed after the instructions, as the findings list is today.

## Task 2: what sends an item back

- [ ] Write the failing tests first:
  - a repeat review with only should-fix findings outside the repair, every earlier finding fixed, and no blocking finding clears the round;
  - an unfixed earlier finding, a should-fix inside the repair's diff, or any blocking finding sends it back;
  - `not_converging` counts only the findings that send an item back.
- [ ] Change the clear rule, and the counts the convergence rule reads.

## Task 3: the rest goes to the backlog

- [ ] Write the failing tests first: each should-fix outside the repair becomes one backlog entry in the item's project, naming the item, the file and the finding. A later review that raises the same finding again does not add a second entry.
- [ ] Add the entries when the review clears, through the backlog store, not the MCP tool.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/` and `TestWebIsStdlibOnly`.
- If the contract changed, regenerate the Dart contract and run `flutter analyze` in `app/`.
- Commit each task separately.
