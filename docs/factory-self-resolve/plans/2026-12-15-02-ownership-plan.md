# Self-resolving stops 2: heads that moved forward are adopted

**Goal**:
- **Adopted automatically:** a delivery pull request whose head moved forward from the head the factory recorded.
- **Still the person's:** a rewritten head.
- **Accepted:** the forge's own retarget onto the target branch.
- **No second stop:** an adopted head is not stopped again as "changed after review".
- **What `conflict` means:** a change of ownership only. Other refusals say what they are, and a missing narration is written by the factory.

**Base**: current `origin/main`. **Design**: [The factory settles its own stops](../design.md), D2.

**Scope and assumptions**:

- **Code:**
  - `web/bridge/factory_controller.go`: the two ownership checks that raise `conflict`, "PR identity, branch, base, or remote head changed outside factory ownership" and "PR revision changed after review";
  - the `adopt_head` command and its evidence (`adoptHeadEvidence`, `factoryApplyAdoptHead`);
  - the refusals before dispatch that are reported as `conflict`;
  - `web/bridge/factory_prbody.go` (`carries no narration`);
  - tests.
- **Proving a head moved forward:** the bridge's own git proves the observed head descends from the recorded head, the same way it proves a base advanced (`pr_base_advanced`).

## Task 1: adopt a forward head

- [ ] Write the failing tests first:
  - an observed head that descends from the recorded head is adopted by the factory, with a `pr_head_adopted` entry the factory attributes to itself. Checks start, then a review of the new head;
  - a head that does not descend from the recorded head (a force-push or a reset) raises `conflict` as today;
  - if the bridge cannot prove descent, for example because the commit cannot be fetched, the item raises `conflict` as today.
- [ ] Call the adoption the person's command runs, from the observation, when descent is proved.

## Task 2: the forge's retarget

- [ ] Write the failing test first: a pull request the forge retargeted onto the item's target branch, after the need it was stacked on merged and that branch was deleted, is accepted. The item continues on the target, and no conflict is raised.
- [ ] Accept it where `pr_retargeted` is recorded.

## Task 3: no second stop after an adoption

- [ ] Write the failing test first: after any adoption, the person's or the factory's, the ready path does not raise "PR revision changed after review" for the adopted head. The head's checks and its review run first.
- [ ] Make the ready path's comparison read the adopted head as the round's head.

## Task 4: `conflict` means ownership

- [ ] Write the failing tests first:
  - a refusal before dispatch that is not about the pull request's identity, branch, base or head is raised under its own decision kind, with its message;
  - a round with no narration gets one written from its report, and the step goes on.
- [ ] Find each refusal that is reported as `conflict` today, and give each its own kind.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/` and `TestWebIsStdlibOnly`.
- Commit each task separately.
