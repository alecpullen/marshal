# Self-resolving stops 4: workers ask only what a person must decide

**Goal**: the implementer's prompt gains standing rules for the questions a person should not get:
- steps needing access the worker does not have;
- CI failures in code the branch does not touch;
- whether to ship;
- a question with no recommended choice.

The steps a worker could not do become a *left for a person* list. It is carried on the item, written into the pull request's body, and shown on the item in the Studio.

**Base**: current `origin/main`. **Design**: [The factory settles its own stops](../design.md), D4.

**Scope and assumptions**:

- **Code:**
  - `web/bridge/factory_prompts.go`: the implementer prompt's rules around `needs_input`, the line beginning "Return needs_input only for a decision only the person can make";
  - the worker's report contract: a `leftForPerson` list;
  - `web/bridge/factory_prbody.go`;
  - the item view in `app/lib/src/model/`, and the item panel in `app/lib/src/ui/`;
  - tests.
- **What is already there:** the factory answers a question with the worker's marked recommendation (`answerRecommendedQuestion`, on unless a project turns off `autoAnswerRecommendation`). This plan makes workers use that, rather than adding a second mechanism.
- **The questions from strix that motivate each rule:**
  - push access for a measurement;
  - a Gitea token;
  - Fedora and Arch machines;
  - "ship as-is?";
  - `TestWatcherCoalescesBurst`;
  - a Go module proxy error.
- **The prompt stays cache-stable.** The rules are fixed text.
- **Design system:** read `docs/studio-flutter/design-system.md` before touching the Studio.

## Task 1: the rules

- [ ] Write the failing tests first: the implementer prompt states each rule in fixed text.
  - **Access:** do everything else, list each step you could not do and what it needs as *left for a person*, and complete.
  - **CI:** a failure in code this branch does not touch is reported as unrelated, not asked about.
  - **Shipping:** never ask whether to ship. A round with nothing to repair reports complete.
  - **Asking:** mark a recommended choice unless the question is about product intent or scope.
- [ ] Rewrite the `needs_input` guidance to carry them.

## Task 2: the list

- [ ] Write the failing tests first:
  - a report's `leftForPerson` entries are kept on the item across rounds. One with the same text is not duplicated, and a later round can drop one it did;
  - the pull request's body has a *Left for a person* section when the list is not empty;
  - a `complete` report with a list is complete, not a question.
- [ ] Add the field to the report contract and the item. Regenerate the Dart contract, and pin the tag.

## Task 3: the Studio shows it

- [ ] Write the failing tests first: the item panel shows the list under its own heading, and a Ready to merge row says how many steps are left for a person. Add fixtures for an empty list and a list of three.
- [ ] Build it from the kit, with fixtures in `app/test/support/screens.dart`.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/`, `TestWebIsStdlibOnly` and the Dart contract currency test.
- Run `flutter analyze` and `flutter test --exclude-tags=chrome` in `app/`.
- Include `scripts/ui-shots.sh` renders of the item panel in the pull request.
- Commit each task separately.
