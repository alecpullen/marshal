# Reviewers leave the factory's own files alone: plan

**Goal:** no review reports the plan and spec files the factory itself commits as a problem of the change.
**Spec:** `docs/factory-review-seed-files/feature-spec.md`
**Factory key:** `factory-review-seed-files`
**Needs:** none
**Base commit:** `788d434059963886323be1f7bdbf199576a44de0`
**Non-goals:** no filter on findings; no change to severities, to the description rule, to what the seed commits, or to a builder's prompt.

**Assumptions, verified at the base:**

- `BuildFactoryPrompt` in `web/bridge/factory_prompts.go` writes a review's prompt in the `effect.Kind == "review"` branch, where
  `factoryReviewerScopePrompt` is written for every reviewer, Marshal's own and external.
- `factorySeedFilePath` in `web/bridge/factory_git.go` puts the plan and the spec in `docs/marshal-factory/<item ID>/`, and
  `factorySeedInputPath` puts recorded inputs in `inputs/` under it.
- `reviewPromptWithoutRepair` in `web/bridge/factory_prompts_test.go` writes the first review's prompt out byte for byte.

`web/` is standard library only.

## Contracts

```go
// web/bridge/factory_prompts.go

// factoryReviewerSeedFilesPrompt tells a reviewer that the item's own folder
// is the factory's: the plan, the spec and the approved inputs its first
// commit wrote are in every diff, and no builder can take them out. It agrees
// with factoryUnplannedPaths, which leaves the same folder out.
func factoryReviewerSeedFilesPrompt(itemID string) string
```

It returns exactly this, with the item's ID in place of `<item ID>`, and ends in a newline:

> The factory's own first commit on this branch added docs/marshal-factory/<item ID>/ (the approved plan, the spec and their inputs), so those files are in the diff. That is expected. Do not report them as out of scope, leave them out when the plan says how many or which files change, and do not expect the pull request description to mention them. A later commit that changes one of them is still a finding.

## Task 1: Tell every reviewer whose files they are

**Goal:** S1 to S5.

**Files:** `web/bridge/factory_prompts.go`, `web/bridge/factory_prompts_test.go`, `web/bridge/factory_reviewer_prompt_test.go`

**Steps:**

1. Add `factoryReviewerSeedFilesPrompt` beside `factoryReviewerScopePrompt`.
2. In `BuildFactoryPrompt`, write it with `item.ID` directly after `factoryReviewerScopePrompt`, in the review branch only.
3. Add it at the same place in `reviewPromptWithoutRepair`. If another test writes a review prompt out whole, add it there too; change no
   other expectation.

**Tests** in `factory_reviewer_prompt_test.go`, built as `TestFactoryReviewPromptIsTheFactoryReviewProcedure` is:

- `TestFactoryReviewPromptNamesTheFactorysOwnFiles`: a first review's prompt holds the paragraph once, with the item's own ID.
- `TestFactoryRepairReviewPromptNamesTheFactorysOwnFiles`: so does a repair review's.
- `TestExternalReviewPromptNamesTheFactorysOwnFiles`: so does the prompt of a reviewer on an external agent, set up as
  `TestAnExternalReviewersPrompt` in `web/bridge/factory_agent_worker_test.go` does.
- `TestFactoryBuilderPromptLeavesTheFactorysOwnFilesUnsaid`: an implement prompt and a describe prompt do not hold it.

**Verify:** `go test ./web/bridge -run 'Prompt' -count=1` passes.

Commit with the subject `factory-review-seed-files: task 1 — Tell every reviewer whose files they are` and the trailer `Plan-step: 1`.

## Final verification

- `gofmt -l web/bridge` prints nothing.
- `go vet ./web/...`
- `go test ./web/bridge -count=1`

**Integration:** the wording reaches reviews that start after the daemon runs the new build.
