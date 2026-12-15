# Reviewer verify 2: factory reviewers run with verify

**Goal**: factory reviewers start in Ask with the verify grant. Their children run only on the approved model. Their prompt tells them they may run targeted checks and render screens, but cannot edit. Their requests for Act are refused by the factory rather than parked on a person. After each review the factory checks the reviewer's checkout, records any change it finds, and resets it.

**Base**: current `origin/main`, after [plan 1](2026-12-15-01-verify-grant-plan.md). **Design**: [Reviewers may run commands, never edit](../design.md), D3 to D7.

**Scope and assumptions**:

- **Code:**
  - `web/bridge/factory_workers.go` (`SpawnFactoryWorker`) and `web/bridge/factory_ownership.go` (the recovery resume's policy);
  - `web/bridge/factory_prompts.go` (the review prompt: the "Use ask mode; do not edit files" sentence and the reviewer sections);
  - where a review effect completes and the reviewer is parked (`finishEffect` and the park path);
  - where a factory worker's pending request is read (`factoryWorkerAsking`) and answered;
  - tests.
- **Constraint:** the review prompt still carries no CI state (design C3: the reviewer starts before the checks finish). The prompt is a cache-stable prefix for the reviewer's session, so the new wording is fixed text, not per-turn.

## Task 1: reviewers start with verify

- [ ] Write the failing test first: a reviewer spawn and a reviewer recovery resume both send Ask with verify and auto off. An implementer spawn is unchanged (Act).
- [ ] Pass verify for the reviewer role in both places.

## Task 2: the review prompt

- [ ] Write the failing test first: the review prompt says the reviewer may run commands but cannot change the code; says the required checks run the full suites separately, so targeted checks are what it should run; and, for a visible change, points at `scripts/ui-shots.sh` and `image.view`. It contains no CI state and no "Use ask mode; do not edit files".
- [ ] Rewrite that sentence and add the guidance once, in the reviewer's section. Keep it short. The reviewer instructions an approval carries still follow it.

## Task 3: a request for Act is answered by the factory

- [ ] Write the failing test first: a factory reviewer's pending `mode.request` is refused by the factory within one pass, with the reason "a reviewer cannot edit; run checks with your verify grant". The item does not report waiting on the person, and the refusal is in its history.
- [ ] A reviewer's question to the person, and an implementer's mode request, are not touched.
- [ ] Answer it through the same path the person's answer takes, so the agent sees an ordinary refusal.

## Task 4: the checkout after a review

- [ ] Write the failing tests first:
  - a review completes in a clean checkout, and nothing is recorded;
  - a review completes with a tracked file modified and an untracked file added, so:
    - a `reviewer_checkout_dirty` history event names both paths;
    - the review's summary carries a line saying its checks ran on a modified checkout;
    - the checkout is back at the reviewed head before the reviewer is parked;
  - an ignored build directory, left behind, is not reported.
- [ ] Run the check where the review effect completes, before the park. Use git's own porcelain status in the reviewer's checkout, whether it is on the host or in a container. Reset with git, to the reviewed head, and remove untracked, non-ignored files.
- [ ] Word the event in `activitySentence` in the Studio if the timeline would otherwise show its kind raw. Read how the timeline words unknown kinds first.

## Task 5: children on the approved model

- [ ] Write the failing tests first:
  - a factory worker's subagent model-cost consent for a model other than the one its approval allows is refused by the factory within one pass, with the allowed model named in the reason, and the item does not wait on the person;
  - a child on the allowed model raises no consent at all;
  - with `FactorySubagentSettings.Model` empty, the allowed model is the worker's own route;
  - a person's own session still gets the consent prompt as today.
- [ ] Find where the consent is raised (`internal/agent/subagent.go`, the `model-cost-consent` risk) and where the factory reads a worker's pending request. Answer the consent where Task 3 answers a mode request, by the same path.
- [ ] Tell the worker in its delegation section which model its children run on, so it does not ask for another.

## Task 6: the review skill's scope

- [ ] The skill's description and the AGENTS.md paragraph already say the procedure is for a review a person asks for (they changed with this design). Read them, and keep the prompt's sentence consistent with them.
- [ ] Add one sentence to the review prompt saying the same, and test that it is there.
- [ ] Check with the skill index's own tests that the skill still loads and its description still parses.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/`, and `TestWebIsStdlibOnly`.
- If the Studio changed, also run `flutter analyze` and `flutter test` in `app/`.
- On a local daemon with a test factory item, show a reviewer running `go test -run` without a prompt to the person, and a planted `mode.request` being refused, in the pull request.
- Commit each task separately.
