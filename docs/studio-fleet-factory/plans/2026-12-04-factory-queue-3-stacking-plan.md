# Factory queue 3: stacking

Build an item on the ready work of the items it needs, keep it on top of them
as they change, and move it onto the target branch when they merge. The
[specification](../factory-queue-spec.md) §4 is the contract; the
[design](../factory-queue-design.md), decisions 13–20, gives the reasons.

- **Authored against**: `main` at `5d1c29ea`.
- **Executed as**: one commit per task, `factory-queue-3: task N — <title>`.
- **Depends on**: plan 1 (lanes, `resume` before a parked step) and plan 2
  (needs, `factoryNeedsMet`, `UpdateWithView`).

## Findings

All read from `main`; nothing was run.

1. **The base is the target branch's head, read once.** `factoryEffects.Observe`
   (`factory_effects.go:103`) reads `ls-remote` of the approval's target branch
   while `BaseSHA` is empty, and `AdvanceFactory` keeps the first answer.
2. **A worker is spawned at `BaseSHA`, or at the last round's head for a
   repair** (`factory_workers.go:64`). The clone must contain that commit.
3. **The seed requires the checkout at `BaseSHA`** (`factoryGit.Seed`,
   `factory_git.go:87`), and the review base is the round's `BaseSHA`, so the
   reviewer already reviews only what was built on the base.
4. **The delivery PR is created and found against the target branch**
   (`create_pr`, `factory_effects.go:208`, `FindFactoryPR(…, item.Branch,
   conf.TargetBranch, …)`).
5. **A PR whose base is not the target branch is "not ours".**
   `factoryPRMatches` (`factory_controller.go:93`) requires
   `BaseRef == TargetBranch`, and `AdvanceFactory` raises a `conflict`
   decision when the observed PR's `BaseSHA` differs from the saved one (the
   `factoryPRMatches … observed.PR.BaseSHA != p.BaseSHA` check near line 213).
   For a stacked PR both fire as soon as a need moves.
6. **Publishing never rewrites history.** `factoryGit.Publish`
   (`factory_git.go:494`) refuses unless the remote head is the expected one,
   then pushes with `gitRunner.Push` (`push.go:23`), which does not force.
7. **The forge cannot change a PR's base**, nor report whether it conflicts.
   `FactoryForge` (`factory_forge.go:9`) has CI, find, get and draft; the
   GitHub client (`forge_github_factory.go`) adds description and merge, found
   by interface assertion. `FactoryPR` (`contract/factory.go:239`) has no
   mergeable field.
8. **The reviewer's prompt is built from the item alone**
   (`BuildFactoryPrompt`, `factory_prompts.go`); after PR 229 the report fields
   come from `factoryReportFieldsPrompt`.
9. **Merges are per item.** `factoryApplyMergeCommand`
   (`factory_completion_batch.go:31`) merges the item's own linked PRs in the
   order given.

## Decisions

1. **`stack` is journalled on the item** and names the PR base branch, its kind
   and each need's head at stacking (spec §4.2). It is what `factoryPRMatches`
   compares against, instead of the target branch, when present.
2. **The base is fixed by a new synchronous effect, `stack`,** that runs before
   `spawn` for an item with needs. For one need it only records; for several it
   makes and pushes the integration commit. A legacy item never runs it.
3. **A moved need is a restack, not a conflict.** When the observed PR base SHA
   equals a need's current head (or the target branch's, after a merge), the
   controller derives `restack` instead of raising `conflict`. Any other change
   is still a conflict.
4. **`restack` is one effect on the implementer's checkout** (spec §4.3): make
   the new base, rebase the item's own commits, publish with a lease. A
   conflicted rebase is aborted and becomes an `implement` effect whose prompt
   names the paths, and does not consume a round.
5. **Retargeting is an optional forge capability**, `SetFactoryPRBase`, found
   by interface assertion like the merge. Without it the dependent gets a
   `retarget_unavailable` decision.
6. **The merge refusal is in the store's command path**, so the Studio and MCP
   are refused alike.

## Non-goals

- Needs across repositories.
- Automatic merging. The person merges; this plan only orders and retargets.
- Studio surfaces (plan 5).

## Contracts

```go
// web/bridge/contract/factory.go
type FactoryStack struct {
	BaseBranch string             `json:"baseBranch"`
	Kind       string             `json:"kind"` // need | integration | target
	Needs      []FactoryStackNeed `json:"needs"`
	State      string             `json:"state"` // stacked | restacking | waiting
}
type FactoryStackNeed struct {
	ItemID  string `json:"itemId"`
	HeadSHA string `json:"headSha"` // the need's head the base was made from
	Merged  bool   `json:"merged,omitempty"`
}
// FactoryItem gains:  Stack *FactoryStack `json:"stack,omitempty"`
// FactoryPR.Mergeable (clean | conflicting | unknown) comes from PR 231.
// FactoryRound gains: CarriedReviewFrom string `json:"carriedReviewFrom,omitempty"` // the head the carried review saw

// web/bridge/factory_forge.go
type FactoryPRBaseSetter interface {
	SetFactoryPRBase(ctx context.Context, repo Repo, number int, base string, cred Credential) error
}

// web/bridge/factory_stack.go (new)
func factoryPRBase(i FactoryItem) string // stack's base branch, else the target branch
func factoryStackPlan(view factoryItemView, i FactoryItem) (FactoryStack, []string, error) // stack, heads to merge
func factoryRestackNeeded(view factoryItemView, i FactoryItem, observedBase string, merged map[string]bool) bool
func factoryIntegrationBranch(itemID string) string // "marshal/factory/<id>/base"

// web/bridge/factory_git.go
func (g *factoryGit) MakeIntegrationBase(ctx context.Context, item FactoryItem, worker FactoryWorker, heads []string) (sha string, conflict []string, err error)
func (g *factoryGit) Restack(ctx context.Context, item FactoryItem, worker FactoryWorker, oldBase, newBase string) (head, tree string, conflicts []string, err error)
// Publish gains a lease form:
func (g *factoryGit) PublishLease(ctx context.Context, item FactoryItem, worker FactoryWorker, expectedRemote string) (head, tree string, err error)

// web/bridge/factory_prompts.go
type factoryBuiltOn struct{ Title, PRURL string; PR int; Issue, Approach string }
// BuildFactoryPrompt gains a parameter: builtOn []factoryBuiltOn
```

## Task 1: The stack and its base

**Goal.** An item with needs starts from its needs' ready heads, and its PR is
based on its need's branch.

**Files.** `web/bridge/contract/factory.go`, `web/bridge/factory_stack.go`
(new), `web/bridge/factory_stack_test.go` (new),
`web/bridge/factory_controller.go`, `web/bridge/factory_effects.go`,
`web/bridge/factory_git.go`, `web/bridge/factory_git_test.go`,
`web/bridge/factory_workers.go`, `web/bridge/contract/factory_tags_test.go`,
`app/lib/src/client/contract.g.dart` (regenerated)

**Steps.**
1. Write the failing test first, `TestFactoryStackedItemStartsOnItsNeed`, in a
   disposable repository: A reaches ready on branch `marshal/factory/A`; B needs
   A; B's `BaseSHA` is A's head and its PR is created against A's branch.
2. Add the contract types; regenerate.
3. `factoryStackPlan` answers the stack (spec §4.2): one unmerged need, its
   branch; several, the integration branch; all merged, the target. It answers
   the heads an integration merge needs, in rank order.
4. Add the `stack` effect, derived before `spawn` for a queued item with needs
   and no `Stack`. Its outcome journals `Stack` and `BaseSHA`. For an
   integration kind it runs `MakeIntegrationBase` in a scratch worktree of the
   repository clone, pushes the branch, and answers the merge commit; a conflict
   answers the two needs and the controller raises `need_conflict`.
5. `Observe` reads the base from `Stack` when present, never from the target
   branch.
6. The spawn fetches the base commit's branch before checking out the base
   when the clone does not have it (`git cat-file -e`).
7. `create_pr` finds and creates against `factoryPRBase(item)`;
   `factoryPRMatches` compares against it too.
8. Tests: `TestFactoryStackedItemStartsOnItsNeed`,
   `TestFactoryTwoNeedsMakeAnIntegrationBase`,
   `TestFactoryConflictingNeedsAskThePerson`,
   `TestFactoryMergedNeedsStartFromTheTarget`,
   `TestFactoryLegacyItemNeverStacks` (journal bytes unchanged).

**Verify.** `go test ./web/bridge -run 'TestFactoryStack|TestFactoryTwoNeeds|TestFactoryConflictingNeeds|TestFactoryMergedNeeds|TestFactoryLegacyItemNever' -count=1`

## Task 2: The reviewer is told what it builds on

**Goal.** A stacked item's reviewer sees each need's title, PR, issue and
approach.

**Files.** `web/bridge/factory_prompts.go`, `web/bridge/factory_prompts_test.go`,
`web/bridge/factory_workers.go`

**Steps.**
1. `BuildFactoryPrompt` takes `builtOn`. For a `review` effect with a non-empty
   list it adds a "Built on" section after the reviewer instructions: one
   paragraph per need, with its title, PR number and URL, and the issue and
   approach from its last round's implementation narration, each cut to 1,000
   runes with an ellipsis. It ends with: review only the diff from the review
   base; the work it builds on was reviewed separately.
2. The worker execution path looks the needs up through the controller's store
   and passes them. An implementer's prompt never gets the section.
3. Tests: `TestFactoryReviewPromptNamesWhatItBuildsOn`,
   `TestFactoryReviewPromptCutsLongNarration`,
   `TestFactoryImplementerPromptHasNoBuiltOn`.

**Verify.** `go test ./web/bridge -run 'TestFactory.*Prompt' -count=1`

## Task 3: Restacking

**Goal.** When a need moves, the item is rebased onto it at its next boundary,
and a conflict becomes an implementer turn.

**Files.** `web/bridge/factory_stack.go`, `web/bridge/factory_controller.go`,
`web/bridge/factory_effects.go`, `web/bridge/factory_git.go`,
`web/bridge/push.go`, `web/bridge/factory_prompts.go`,
`web/bridge/factory_forge.go`, `web/bridge/forge_github_factory.go`, and their
tests

**Steps.**
1. Write the failing test first, `TestFactoryNeedRepairRestacksItsDependent`:
   A is ready, B stacked and waiting for CI; A takes a repair round and becomes
   ready at a new head; B is rebased onto it and published, with no `conflict`
   decision.
2. `GetFactoryPR` already fills `Mergeable` once PR 231 has merged (`clean`,
   `conflicting`, `unknown` while the forge is computing); if it has not, add it
   as PR 231 does. An item without needs keeps PR 231's merge repair; only a
   stacked item restacks.
3. `factoryRestackNeeded` is true when a need's current head differs from the
   one in `Stack`, a need merged, or the PR is `conflicting`. In
   `AdvanceFactory`, when the observed PR base SHA differs from the saved one
   and `factoryRestackNeeded`, derive `restack` instead of raising `conflict`.
   Any other difference is still `conflict`.
4. `restack` runs only at a boundary: no implement or review in flight. A ready
   item first takes `set_draft`. A parked implementer is resumed first.
5. `Restack` makes the new base as task 1 does, runs `git rebase --onto
   <newBase> <oldBase>` in the implementer's checkout, and on a conflict runs
   `git rebase --abort` and answers the conflicting paths.
6. `PublishLease` pushes with `--force-with-lease=<branch>:<expected>`, then
   verifies the remote head as `Publish` does. Add a `PushLease` beside
   `gitRunner.Push`.
7. A clean restack journals the new `Stack` and `BaseSHA`, and the item waits
   for CI on the new head. When `git patch-id --stable` gives the same ids for
   the old base..old head and the new base..new head, the round records the
   last review as carried (`FactoryRound.CarriedReviewFrom`, the old head), and
   the ready check (`factory_controller.go`, the `r.Review.HeadSHA ==
   r.HeadSHA` condition near line 458) accepts a carried review whose patch ids
   matched. Otherwise a review is derived as for any new head. A conflicted one
   derives an `implement` effect whose prompt names the new base and the paths;
   it does not consume a round, and the round it makes is reviewed.
8. Tests: `TestFactoryNeedRepairRestacksItsDependent`,
   `TestFactoryConflictedRestackBecomesATurn`,
   `TestFactoryReadyDependentReturnsToDraftToRestack`,
   `TestFactoryUnrelatedBaseChangeIsStillAConflict`,
   `TestFactoryRestackPushesWithALease` (a remote moved by someone else is
   refused), `TestFactoryCleanRestackCarriesTheReview`,
   `TestFactoryChangedPatchIsReviewedAgain`.

**Verify.** `go test ./web/bridge -run 'Factory' -count=1`

## Task 4: Ready, merge order and retargeting

**Goal.** A dependent is ready only with its needs, cannot be merged ahead of
them, and moves onto the target branch when they merge.

**Files.** `web/bridge/factory_controller.go`,
`web/bridge/factory_completion_batch.go`, `web/bridge/factory_forge.go`,
`web/bridge/forge_github_factory.go`, and their tests

**Steps.**
1. The step that derives `set_ready` also requires `factoryNeedsMet`. A ready
   item whose need leaves ready derives `set_draft`.
2. `factoryApplyMergeCommand` refuses an item whose `factoryPRBase` is not the
   target branch, with a reason naming the needs to merge first.
3. Implement `SetFactoryPRBase` on the GitHub client (`PATCH` the pull
   request's `base`). When a need merges, the controller retargets each
   dependent stacked on that need's branch to the need's own base branch, then
   restacks it. An integration branch is retargeted to the target branch once
   its last need merges, and deleted. A forge without the capability raises
   `retarget_unavailable`.
4. Tests: `TestFactoryDependentReadyOnlyWithItsNeeds`,
   `TestFactoryEarlyMergeIsRefused`, `TestFactoryMergedNeedRetargets`
   (merge commit), `TestFactorySquashedNeedRestacksOntoTheTarget`,
   `TestFactoryIntegrationBranchIsDeletedAfterTheLastNeed`,
   `TestFactoryRetargetUnavailableAsks`,
   `TestGitHubFactorySetsPRBase` (against the fake GitHub server).

**Verify.** `go test ./web/bridge -run 'Factory|GitHubFactory' -count=1`

## Final verification

1. `gofmt -l web/` prints nothing; `go vet ./...`;
   `CGO_ENABLED=1 go build ./...`.
2. `scripts/test.sh` from the repository root.
3. Mutation: treat every base change as a conflict again and watch
   `TestFactoryNeedRepairRestacksItsDependent` fail; drop the lease and watch
   `TestFactoryRestackPushesWithALease` fail; drop the merge refusal and watch
   `TestFactoryEarlyMergeIsRefused` fail.
4. On a throwaway daemon against a scratch GitHub repository the person names:
   A and B (B needs A), A ready, B stacked; push a commit to A through a repair;
   merge A by squash; record B's PR base and head at each step in the PR
   description.

## Integration notes

- Plan 5 draws stacks; it reads `Stack` and the queue's `need` reason.
- A need's repair round restacks every dependent in turn; a deep stack restacks
  bottom-up because each restack moves the next one's need.
