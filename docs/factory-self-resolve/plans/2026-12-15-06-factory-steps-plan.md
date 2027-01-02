# Self-resolving stops 6: a worker never waits on the factory's own steps

**Goal**:
- **The factory's steps:** a step only the factory can take once a worker completes is never left for the worker. Pushing the branch, the pull request's CI and its review are such steps. A worker whose plan asks it to read the first CI run of a job it added reports complete, and the factory's CI gate reads that run.
- **A retry's reason:** the person's reason for a retry reaches the worker's prompt, as an answer to a question already does.

**Base**: current `origin/main`. **Design**: [The factory settles its own stops](../design.md), D4.

**Scope and assumptions**:

- **Code:**
  - `web/bridge/factory_prompts.go`: the implementer prompt's rules on completing and handing back; `factoryContinuationSection`; `factoryAnsweredQuestionSection`, as the pattern for a person's words reaching the step they unblock;
  - the `retry` command, which journals the grant and its reason;
  - tests.
- **From strix, *Factory forges 4* (98d9e98f, PR #476), 15 December:**
  - The worker committed all five plan tasks, 27 commits, but nothing was pushed.
  - It handed back eleven rounds in a row. One remaining step was "once the factory publishes `8900614a2`, read the Forge conformance job's first CI run". The factory publishes only after a worker completes, so neither side could move.
  - The other remaining step needed a token the worker must not have. Self-resolving stops 4 covers that case.
  - The item ended on `no_progress`.
  - A retry would not have helped: its reason is journalled but never shown to the worker, so the next continuation repeats the same hand-back.
- **Contention:** Self-resolving stops 4 changes the same prompt rules. Read what has merged, and build on it.
- **The prompt stays cache-stable:** the rule is fixed text, and the reason is per-item text at the prompt's end.

## Task 1: the factory's own steps

- [ ] Write the failing tests first:
  - the implementer prompt states in fixed text that pushing, the pull request's CI and its review are the factory's steps after the worker completes. A plan step that reads them is finished by completing, and the worker names it in its report so the review can check it;
  - a continuation round whose previous hand-back lists only such steps tells the worker to complete.
- [ ] Add the rule to the implementer prompt, and the line to the continuation section.

## Task 2: a retry's reason reaches the worker

- [ ] Write the failing tests first:
  - the first implement or review effect after a retry that carries a reason is shown it, under a heading saying it is the person's instruction for this step;
  - a second dispatch of the same effect is shown it again;
  - a later round is not;
  - a prompt for an item with no retry reason is byte for byte what it was.
- [ ] Add a section beside `factoryAnsweredQuestionSection` that reads the retry's journal entry.

## Verify

- Run `go test ./web/bridge/...`, `go vet ./web/bridge/` and `TestWebIsStdlibOnly`, plus `TestPromptPrefixStableAcrossSteps` if the change reaches the agent side.
- Commit each task separately.
