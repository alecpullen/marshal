# Self-resolving stops 10: a pull request describes the whole change, whichever round wrote it last

**Goal**:
- **The whole change:** a factory pull request's description always describes the whole change its branch carries against its base: the feature as approved, how it works, and how it was verified. A repair round updates that description; it never replaces it with an account of the repair.
- **Round history:** what each repair round did (a merge with main, a review fix, a CI repair) is still recorded, in a section the bridge assembles itself, so no model can drop it by forgetting.
- **Existing items heal:** an open item whose description was written by a repair round under the old prompt gets a correct description before it reaches *Ready to merge*, with no person involved.
- **Checked:** a description that does not match the diff is a review finding.

**Base**: current `origin/main`. **Design**: [The factory settles its own stops](../design.md), D7: the pull request a person merges says what it does.

**Scope and assumptions**:

- **Code:**
  - `web/bridge/factory_prompts.go`, the implementer's prompt: the sentence that asks for "a clear plain-markdown engineering report for the pull request description", and the round-greater-than-one block after it;
  - the implementer report's wire shape and `validateFactoryNarration`, in the same file;
  - `FactoryNarration` in `web/bridge/contract/factory.go`, and the Dart contract it generates;
  - `web/bridge/factory_narrated_round.go` (`factoryNarratedRound`) and `web/bridge/factory_prbody.go` (`composeFactoryPRBody`);
  - the effect that writes the body (`web/bridge/factory_effects.go`, around the `composeFactoryPRBody` call) and the ready step's evidence in `web/bridge/factory_controller.go`;
  - the reviewer's prompt, around `factoryRepairReviewSection`;
  - tests.
- **What happens today.** Every implementer round gets the same instruction to write the report "for the pull request description", repair rounds included. A repair round is never shown the description already there, and nothing tells it that its report replaces it. The bridge renders the body from the newest narrated round alone. So after a merge-conflict round or a review fix, the Issue and Approach sections describe that round only.
- **From strix, 16 December.**
  - 6 of the 11 open factory pull requests with a description had it written by a repair round.
  - Some of those workers restated the whole change anyway (#483, #489).
  - Others describe only their last round:
    - #414 (*Subscription usage 4*): its Issue is the merge conflict with main, and nothing says what the plan-usage holds are;
    - #392 (round 16) and #472 (round 16);
    - #497 and #498.
- **Not affected.** Merged items' squash commits carry their per-task commit messages, so main's history is intact. Only the pull request pages read wrong.
- **Related.** e7770203b chose which round's narration describes a head. This plan does not change that choice; it changes what that narration must cover.

## Task 1: a repair round owns the whole description

- [ ] Write the failing tests first:
  - **Round 1:** an implementer prompt for round 1 asks for a description of the whole change, as today.
  - **Later rounds:** a prompt for a later round contains the current description, that is, the narration `factoryNarratedRound` would render now. It says plainly that the report replaces the pull request's description, must describe the whole change against its base as approved, keeps what is still true, and updates what this round changed.
  - **This round's note:** the later-round prompt asks separately for this round's own note: a sentence or two on what the round did and why.
  - **The report:** a report from a later round without that note is refused, with the reason, as a missing issue is refused today. A round-1 report needs none.
- [ ] Add a round-note field beside the narration in the report and the contract (`roundNote`, omitted when empty), and regenerate the Dart contract. Bound it as the narration's sections are bounded.
- [ ] Change the prompt. The current description is shown under its own heading, as text from a previous round, not as instructions.

## Task 2: the bridge keeps the round history

- [ ] Write the failing tests first:
  - a body composed for an item with three narrated rounds renders the newest whole-change narration, then a *Rounds* section listing each later round's number and note, oldest first;
  - an item with one round renders no *Rounds* section;
  - a round whose report predates the note renders its number with "no note recorded", so the list never silently skips a round.
- [ ] Give `composeFactoryPRBody` the item's rounds, not one round. Keep its other sections and their order.

## Task 3: an item described under the old prompt is described again before ready

- [ ] Write the failing tests first:
  - **Re-described:** an item whose newest narration came from a round greater than 1, with no round note, derives a describe step before `set_ready`;
  - **The describe step:** an implementer turn whose prompt holds the approved plan and spec, the full diff against the item's base, and the current description. It asks only for a whole-change narration. It makes no commits, and a head that moves during it is refused as an edit;
  - **The result:** its narration is recorded on the newest round as that round's replacement description, and the body is written again;
  - **Round 1 alone:** an item whose only narrated round is round 1 derives no describe step;
  - **Rounds unchanged:** the describe step does not spend the item's round allowance and does not count as a repair (*Rounds that count* plan 2).
- [ ] Add the step to the derivation and the effect. It runs once per item: a narration it recorded is never asked for again.

## Task 4: the reviewer reads the description

- [ ] Write the failing test first: the reviewer's prompt contains the description the pull request will carry, with an instruction that a description which does not describe the diff (a missing feature, a stale approach, or an account of only one round) is a should-fix finding named *description*.
- [ ] Add it to the reviewer's prompt, beside the repair review section.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/`, `TestWebIsStdlibOnly`, and the Dart contract's currency test.
- In `app/`, run `flutter test test/client`.
- Commit each task separately.
