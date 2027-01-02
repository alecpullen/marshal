package bridge

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// factoryMergeStrategies are the reviewed merge strategies a batch step may
// carry. A strategy outside them is not something a forge could apply, so it is
// refused as input rather than stored and rejected by the forge later.
var factoryMergeStrategies = map[string]bool{"merge": true, "squash": true, "rebase": true}

// factoryApplyMergeCommand journals the ordered batch a user confirmed.
//
// The command is the person's own decision about pull requests they reviewed,
// so it runs only under the merge capability: a principal admitted for
// anything else is refused here, and admission itself — the receipt for this
// exact item and head, or a standing grant the bridge recorded — is checked by
// the authorizer under the policy lock (factory-manager design D6). Every gate
// below is the factory's own and is unchanged.
//
// Everything the batch will rely on later is checked here against the journal
// alone: the item's version (the store's own expected-version check), the order
// of the reviewed pull requests, the strategy, and the exact head and base each
// review named. A review that no longer describes the linked pull request is
// refused with a conflict rather than adapted, because adapting it would merge
// something the user did not review.
//
// Nothing external happens in this mutation. The batch it stores is the
// authorization every later step is driven under.
func factoryApplyMergeCommand(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error {
	if p.authorized() && p.Action != factoryCapabilityMerge {
		return fmt.Errorf("%w: %s is not an action an MCP client may take", ErrFactoryConflict, c.Kind)
	}
	cmd := c.Completion
	if cmd == nil {
		return fmt.Errorf("%w: %s requires the reviewed pull requests it merges", errFactoryInput, c.Kind)
	}
	// The kind decides the intent. A command that names the other one is
	// refused rather than corrected: completing the item is a separate
	// decision, and silently taking the command's word for it would let a
	// merge-only request complete an item.
	completeAfter := c.Kind == "merge_and_complete"
	if cmd.CompleteAfter != completeAfter {
		return fmt.Errorf("%w: %s cannot carry a different completion intent", errFactoryInput, c.Kind)
	}
	// A dependent's delivery pull request merges into the branch of the need it
	// is built on, not the target branch, so merging it now would land its work
	// in that need rather than the target (spec §4.5). The refusal names the
	// merges that come first, and it lives here so every surface is refused
	// alike.
	if err := factoryMergeOrderRefusal(*i); err != nil {
		return err
	}
	// The one central acceptance gate: a required criterion without an exact
	// current pass prevents the merge and completion path from using the item
	// as verified (design D4). A manual merge observed on the forge follows
	// its own observation path and is not this authorization.
	if reason := factoryCriteriaBlockReason(*i); reason != "" {
		return fmt.Errorf("%w: the item is not verified: %s", ErrFactoryConflict, reason)
	}
	completion := factoryCompletionOf(*i)
	if completion.Batch != nil && completion.Batch.State == "active" {
		return fmt.Errorf("%w: merge batch %s is still active", ErrFactoryConflict, completion.Batch.ID)
	}
	repoID := factoryConfiguredRepoID(*i)
	if repoID == "" {
		return fmt.Errorf("%w: the work item names no repository to merge pull requests in", errFactoryConfig)
	}
	steps, err := factoryMergeSteps(*i, completion, cmd, repoID)
	if err != nil {
		return err
	}
	runChoice, err := factoryMergeRunChoice(*i, cmd.RunChoice)
	if err != nil {
		return err
	}
	completion.Batch = &FactoryMergeBatch{
		ID:            "batch-" + i.ID + "-" + c.RequestID,
		RequestID:     c.RequestID,
		State:         "active",
		CompleteAfter: completeAfter,
		RunChoice:     runChoice,
		Steps:         steps,
	}
	i.Completion = &completion
	i.History = append(i.History, factoryBusinessOutcomeEvent(p, "completion_batch_authorized", factoryBatchAuthorization(steps, cmd.Strategy), now))
	return nil
}

// factoryBusinessOutcomeEvent is the history entry a merge or a completion
// writes: the attribution the principal carries and, under standing merge
// authority, the grant it ran on.
//
// A standing merge is a different event from a confirmed one, and the journal
// is where that difference has to survive (factory-manager design D6). Naming
// the record also names who turned standing on and when, which is what a person
// reading the history afterwards needs to check it.
func factoryBusinessOutcomeEvent(p *factoryPrincipal, kind, message string, now time.Time) FactoryEvent {
	if p != nil && p.Authority == factoryAuthorityStanding && p.MergeStanding != nil {
		message += fmt.Sprintf(" on standing merge authority granted %s via %s",
			p.MergeStanding.GrantedAt, p.MergeStanding.GrantedBy)
	}
	return p.event(kind, message, "", now)
}

// factoryMergeOrderRefusal refuses a merge of an item whose delivery pull
// request does not merge into the target branch. A dependent's pull request
// merges into the branch of the need it was built on, so merging it now would
// land its work in that need rather than in the target, ahead of the need it was
// built on (spec §4.5). The reason names the merges that come first, and it is
// the journal's own answer, so every surface is refused alike.
func factoryMergeOrderRefusal(i FactoryItem) error {
	base, target := factoryPRBase(i), factoryTargetBranch(i)
	if base == "" || target == "" || base == target {
		return nil
	}
	// The needs the stack was made from and that have not merged yet are the
	// merges that come first. A base that is not the target branch while none of
	// them is left is a pull request waiting for the retarget of spec §4.5, and
	// the refusal says so rather than naming a merge already made.
	var needs []string
	for _, entry := range i.Stack.Needs {
		if !entry.Merged {
			needs = append(needs, entry.ItemID)
		}
	}
	if len(needs) == 0 {
		return fmt.Errorf("%w: the delivery pull request merges into %s, not %s; retarget it before merging", ErrFactoryConflict, base, target)
	}
	return fmt.Errorf("%w: the delivery pull request merges into %s, not %s; merge %s first", ErrFactoryConflict, base, target, strings.Join(needs, ", "))
}

// factoryMergeSteps turns the reviewed pull requests into the ordered steps the
// batch drives, in the order the user named them.
func factoryMergeSteps(i FactoryItem, completion FactoryCompletion, cmd *FactoryCompletionCommand, repoID string) ([]FactoryMergeStep, error) {
	if !factoryMergeStrategies[strings.TrimSpace(cmd.Strategy)] {
		return nil, fmt.Errorf("%w: the merge strategy must be merge, squash or rebase", errFactoryInput)
	}
	if len(cmd.PRs) == 0 {
		return nil, fmt.Errorf("%w: a merge batch names the reviewed pull requests in order", errFactoryInput)
	}
	seen := make(map[string]bool, len(cmd.PRs))
	steps := make([]FactoryMergeStep, 0, len(cmd.PRs))
	for _, pr := range cmd.PRs {
		// The reviewed identity is the forge's own id, never a field only one
		// forge has. A command from a client built before ForgeID existed names
		// the node id, which is the same identity on the forge that gave it.
		id := factoryCompletionPRID(pr)
		if pr.Number <= 0 || id == "" || strings.TrimSpace(pr.HeadSHA) == "" || strings.TrimSpace(pr.BaseRef) == "" {
			return nil, fmt.Errorf("%w: every reviewed pull request names its number, identity, head and base", errFactoryInput)
		}
		if seen[id] {
			return nil, fmt.Errorf("%w: pull request %s is reviewed twice", errFactoryInput, id)
		}
		seen[id] = true
		// The review has to describe a linked pull request of the configured
		// repository, at exactly the head and base the user reviewed. A
		// mismatch is the evidence having moved on, not bad input: the surface
		// refreshes the review and asks again.
		if pr.RepoID != repoID {
			return nil, fmt.Errorf("%w: pull request #%d is not the configured repository's; refresh the review", ErrFactoryConflict, pr.Number)
		}
		n, ok := factoryLinkIndex(completion.Links, pr.RepoID, id)
		if !ok {
			return nil, fmt.Errorf("%w: pull request #%d is not linked with its reviewed identity; refresh the review", ErrFactoryConflict, pr.Number)
		}
		link := completion.Links[n].PR
		if link.Number != pr.Number || link.HeadSHA != pr.HeadSHA || link.BaseRef != pr.BaseRef {
			return nil, fmt.Errorf("%w: pull request #%d changed since it was reviewed; refresh the review", ErrFactoryConflict, pr.Number)
		}
		if link.Mergeable == "conflicting" {
			// The forge said so the last time it was asked: a merge sent now
			// would be refused, so the batch is not authorized at all.
			return nil, fmt.Errorf("%w: pull request #%d conflicts with %s; it has to be repaired before it can merge", ErrFactoryConflict, pr.Number, link.BaseRef)
		}
		steps = append(steps, FactoryMergeStep{
			RepoID:   pr.RepoID,
			Number:   pr.Number,
			NodeID:   pr.NodeID,
			ForgeID:  id,
			HeadSHA:  pr.HeadSHA,
			BaseRef:  pr.BaseRef,
			Strategy: cmd.Strategy,
			State:    "unattempted",
		})
	}
	return steps, nil
}

// factoryMergeRunChoice validates the decision the batch records about the run
// that follows it. While the item's own run is active — or its state cannot be
// established from the journal — the user has to say what happens to it, so a
// silent batch can never cancel or race a turn it did not account for.
func factoryMergeRunChoice(i FactoryItem, choice string) (string, error) {
	choice = strings.TrimSpace(choice)
	if choice != "" && choice != "continue" && choice != "request_stop" {
		return "", fmt.Errorf("%w: the run choice must be continue or request_stop", errFactoryInput)
	}
	if choice == "" && factoryBatchRunActive(i) {
		return "", fmt.Errorf("%w: choose continue or request_stop for the work item's active run", ErrFactoryConflict)
	}
	return choice, nil
}

// factoryTurnEffectKinds are the steps that start or continue a worker's turn:
// the work the bridge hands to an agent, and the only thing a merge has to
// account for.
//
// Every other step the journal holds — park, set_ready, set_draft, publish,
// seed, create_pr, restack, update, stack — moves the item between turns or
// tidies its pull request. One of those in flight is not a run anybody is in,
// which is why a merge of a reviewed item, whose park and set_ready steps are
// routinely prepared when the person presses Merge, records no run choice
// (factory reliability, finding 3).
var factoryTurnEffectKinds = map[string]bool{"spawn": true, "resume": true, "implement": true, "describe": true, "review": true}

// factoryBatchRunActive reports whether the item's own run is active, judged
// from the journal alone: work the factory still owns with a worker in a turn,
// which is a step that starts or continues that turn, dispatched. A step
// merely prepared waits for the scheduler and is nobody's turn yet. An item
// that is draft, closed or stopped owns no run, and an unknown state does own
// one.
//
// It is the same rule the Studio judges a run by (app/lib/src/model/
// merge_target.dart), so the run choice the app sends is the one this refuses
// without.
func factoryBatchRunActive(i FactoryItem) bool {
	if !factoryOwnsState(i.State) {
		return false
	}
	for _, e := range i.Effects {
		if e.Status == "dispatched" && factoryTurnEffectKinds[e.Kind] {
			return true
		}
	}
	return false
}

// factoryBatchAuthorization renders the journalled statement of what was
// authorized: the order the pull requests will merge in and the strategy.
func factoryBatchAuthorization(steps []FactoryMergeStep, strategy string) string {
	numbers := make([]string, 0, len(steps))
	for _, s := range steps {
		numbers = append(numbers, fmt.Sprintf("#%d", s.Number))
	}
	return fmt.Sprintf("%s merge of %s", strategy, strings.Join(numbers, ", "))
}

// factoryBatchNextStep returns the first entry that is not confirmed, which is
// the only entry the batch may act on.
func factoryBatchNextStep(b *FactoryMergeBatch) (int, bool) {
	if b == nil {
		return 0, false
	}
	for n := range b.Steps {
		if b.Steps[n].State != "confirmed" {
			return n, true
		}
	}
	return 0, false
}

// factoryMergeStepMerged reports whether pr proves the step's reviewed pull
// request merged at exactly the reviewed identity. A closed or re-headed pull
// request proves nothing of the kind. The identity is the forge's own id, so a
// step written before ForgeID existed is compared the same way.
func factoryMergeStepMerged(pr FactoryPR, step FactoryMergeStep) bool {
	return factoryForgeID(pr) == factoryMergeStepID(step) && pr.HeadSHA == step.HeadSHA && pr.BaseRef == step.BaseRef && pr.State == "merged"
}

// factoryCompletionMergeForge opens the item's forge for a merge batch: the
// capability the reconcile reads pull requests with, plus the base forge the
// merge capability is looked up on. A value without the unexported forge
// method — a test double, or no effects at all — has no forge, and the batch
// states that instead of guessing at what a pull request is.
func (c *FactoryController) completionMergeForge(ctx context.Context, item FactoryItem) (Repo, FactoryForge, Forge, Credential, error) {
	opener, ok := c.effects.(factoryForgeOpener)
	if !ok {
		return Repo{}, nil, nil, Credential{}, fmt.Errorf("%w: no forge is available to merge reviewed pull requests", errFactoryConfig)
	}
	repo, base, forge, cred, err := opener.forge(ctx, item)
	if err != nil {
		return Repo{}, nil, nil, Credential{}, err
	}
	if forge == nil {
		return Repo{}, nil, nil, Credential{}, fmt.Errorf("%w: no forge is available to merge reviewed pull requests", errFactoryConfig)
	}
	return repo, forge, base, cred, nil
}

// factoryRetarget is one dependent's move onto the branch a merge left it
// standing on: the pull request, the stack to journal, the branch it leaves and
// the integration branch that move retires (spec §4.5).
type factoryRetarget struct {
	item   FactoryItem
	plan   FactoryStack
	number int
	from   string
	to     string
	// delete names the integration branch the stack no longer stands on, once
	// its last need has merged.
	delete string
}

// factoryRetargetPlan answers the retarget a dependent owes once a need it was
// built on has merged, or false when nothing moves.
//
// A dependent's delivery pull request merges into the branch of the need it was
// built on, so it cannot be merged, and its work cannot land, until that need
// has merged and the pull request stands on the branch the need merged into.
// The stack plan is what decides the new base: it names the target branch once
// every need has merged, a surviving need's branch while one is still unmerged,
// and those are exactly the cases the base moves in.
func factoryRetargetPlan(view factoryItemView, i FactoryItem) (factoryRetarget, bool) {
	if i.Stack == nil || len(i.PRs) == 0 {
		return factoryRetarget{}, false
	}
	// A stack still being made has no pull request base to move, and a restack
	// already due is the base this plan names, so both states answer here.
	if i.Stack.State != factoryStackStacked && i.Stack.State != factoryStackRestacking {
		return factoryRetarget{}, false
	}
	// A stack onto the target branch normally has no base to move, but a need
	// that goes back into progress takes that base with it: the plan names the
	// need's branch again and the pull request has to move back onto it, so the
	// item rebuilds on the need rather than standing on a main without it
	// (spec §4.3). The branch comparison below decides both directions, so an
	// unchanged plan moves nothing.
	if !factoryOwnsState(i.State) || i.Decision != nil || factoryEffectInFlight(i) {
		return factoryRetarget{}, false
	}
	pr := i.PRs[len(i.PRs)-1]
	if pr.Number <= 0 || pr.State != "open" {
		return factoryRetarget{}, false
	}
	plan, _, err := factoryStackPlan(view, i)
	if err != nil {
		// A need that is not met is the needs gate's question, not a retarget:
		// the plan cannot name a base until the needs are met again.
		return factoryRetarget{}, false
	}
	if plan.BaseBranch == "" || plan.BaseBranch == i.Stack.BaseBranch {
		return factoryRetarget{}, false
	}
	out := factoryRetarget{item: i, plan: plan, number: pr.Number, from: i.Stack.BaseBranch, to: plan.BaseBranch}
	// An integration base is retired by the first merge that takes the
	// dependent off it: nothing stands on that branch once the plan names
	// another, and a stack whose last need merged names the target (spec §4.5).
	if r := factoryIntegrationBranch(i.ID); out.from == r && plan.BaseBranch != r {
		out.delete = r
	}
	return out, true
}

// retargetMergedNeeds moves every dependent whose need merged onto the branch
// the merge leaves it standing on, then lets its restack follow (spec §4.5).
//
// It is a controller pass rather than an effect because it is the merge's own
// consequence: the retarget belongs to the same tick that reads the merge, and
// the restack that follows it is the ordinary boundary derivation. The journal
// write is what makes the move real, so a lost write simply asks again.
func (c *FactoryController) retargetMergedNeeds(ctx context.Context) error {
	if c == nil || c.store == nil {
		return nil
	}
	view := c.factoryNeedView()
	for _, item := range c.store.List() {
		if factoryHeld(item) {
			continue
		}
		r, ok := factoryRetargetPlan(view, item)
		if !ok {
			continue
		}
		if err := c.retargetDependent(ctx, r); err != nil {
			if errors.Is(err, ErrFactoryConflict) {
				continue
			}
			return err
		}
	}
	return nil
}

// retargetDependent moves one delivery pull request onto its new base and
// journals the stack that follows from it. Nothing is retried from here: a
// write the forge refused leaves the journal naming the old base, and the next
// pass asks again.
func (c *FactoryController) retargetDependent(ctx context.Context, r factoryRetarget) error {
	repo, base, cred, err := c.retargetForge(ctx, r.item)
	if err != nil {
		// The forge that would move it cannot be opened: nothing changed, and
		// the next pass tries again. A question here would ask the person to
		// answer for a network nobody has.
		return nil
	}
	setter, err := FactoryPRBaseFor(base)
	if err != nil {
		return c.askRetargetUnavailable(r, err)
	}
	if err := setter.SetFactoryPRBase(ctx, repo, r.number, r.to, cred); err != nil {
		// The pull request was not moved, so the journal must keep naming the
		// base it still stands on; the next pass asks the forge again.
		return nil
	}
	now := c.now()
	saved, err := c.internalUpdate(r.item, "retarget", func(dst *FactoryItem) error {
		if dst.Stack == nil || dst.Stack.BaseBranch != r.from {
			return ErrFactoryConflict
		}
		plan := r.plan
		plan.State = factoryStackRestacking
		dst.Stack = &plan
		if len(dst.PRs) > 0 {
			dst.PRs[len(dst.PRs)-1].BaseRef = r.to
		}
		dst.History = append(dst.History, FactoryEvent{At: now, Kind: "pr_retargeted", Message: fmt.Sprintf("pull request #%d moved from %s to %s", r.number, r.from, r.to)})
		return nil
	})
	if err != nil {
		return err
	}
	if r.delete == "" {
		return nil
	}
	return c.deleteRetiredBaseBranch(ctx, saved, base, repo, cred, r.delete)
}

// deleteRetiredBaseBranch removes the integration branch a stack no longer
// stands on, once its last need has merged (spec §4.5). It is best effort: a
// forge that cannot remove one leaves a stale branch behind, which is journalled
// and never blocks the dependent's work.
func (c *FactoryController) deleteRetiredBaseBranch(ctx context.Context, item FactoryItem, forge Forge, repo Repo, cred Credential, branch string) error {
	event := FactoryEvent{At: c.now(), Kind: "integration_branch_deleted", Message: branch}
	deleter, ok := forge.(FactoryBranchDeleter)
	switch {
	case !ok:
		event.Kind, event.Message = "integration_branch_kept", branch+": the forge cannot delete a branch"
	default:
		if err := deleter.DeleteFactoryBranch(ctx, repo, branch, cred); err != nil {
			event.Kind, event.Message = "integration_branch_kept", branch+": "+err.Error()
		}
	}
	_, err := c.internalUpdate(item, "integration_branch", func(dst *FactoryItem) error {
		dst.History = append(dst.History, event)
		return nil
	})
	if errors.Is(err, ErrFactoryConflict) {
		return nil
	}
	return err
}

// askRetargetUnavailable records the question a forge without retargeting asks:
// the dependent's pull request has to move and the forge cannot move it.
func (c *FactoryController) askRetargetUnavailable(r factoryRetarget, cause error) error {
	now := c.now()
	reason := fmt.Sprintf("need merged into %s, and pull request #%d has to move there from %s: %s; move it by hand, then retry, or stop this item",
		r.to, r.number, r.from, cause)
	_, err := c.internalUpdate(r.item, "retarget_unavailable", func(dst *FactoryItem) error {
		if dst.Decision != nil {
			return ErrFactoryConflict
		}
		factoryDecision(dst, "retarget_unavailable", reason, now)
		return nil
	})
	if errors.Is(err, ErrFactoryConflict) {
		return nil
	}
	return err
}

// retargetForge opens the forge the retargeting needs: the repository, the base
// forge the optional capabilities are looked up on, and the credential.
func (c *FactoryController) retargetForge(ctx context.Context, item FactoryItem) (Repo, Forge, Credential, error) {
	opener, ok := c.effects.(factoryForgeOpener)
	if !ok {
		return Repo{}, nil, Credential{}, fmt.Errorf("%w: no forge is available to retarget a pull request", errFactoryConfig)
	}
	repo, base, _, cred, err := opener.forge(ctx, item)
	if err != nil {
		return Repo{}, nil, Credential{}, err
	}
	if base == nil {
		return Repo{}, nil, Credential{}, fmt.Errorf("%w: no forge is available to retarget a pull request", errFactoryConfig)
	}
	return repo, base, cred, nil
}

// advanceCompletionBatches drives the active merge batches forward.
//
// One batch mutates per pass, so at most one reviewed merge is sent per tick
// and an entry that could not be proven holds every later entry of its own
// batch until a later pass reads the forge again. A pass that changed nothing —
// a forge that will not open, a pull request the forge will not describe — sent
// nothing and dispatched nothing, so it must not hold the next item's batch
// back: that is what keeps one broken repository from stalling every other
// item's merges. Whether a batch moved is read from the journal rather than
// assumed, because the journal write is what authorizes every merge.
//
// Batches are served in queue rank order. Each merge is conditional on its
// own reviewed head, even when a preceding merge just advanced the base.
func (c *FactoryController) advanceCompletionBatches(ctx context.Context) error {
	if c == nil || c.store == nil {
		return nil
	}
	items := c.store.List()
	sort.SliceStable(items, func(a, b int) bool { return factoryRankLess(items[a], items[b]) })
	for _, item := range items {
		if factoryHeld(item) {
			continue
		}
		completion := factoryCompletionOf(item)
		if completion.Batch == nil || completion.Batch.State != "active" {
			continue
		}
		if err := c.advanceCompletionBatch(ctx, item); err != nil {
			return err
		}
		if after, err := c.store.Get(item.ID); err != nil || after.Version != item.Version {
			// The batch moved, so this pass already spent its one mutation and
			// may have sent a merge: nothing else may go out beside it. The
			// next entry is one pass away, not one poll delay away, so the
			// loop is told to take it at once.
			c.completionProgress.Store(true)
			return nil
		}
	}
	return nil
}

// advanceCompletionBatch advances the item's active batch by one step.
func (c *FactoryController) advanceCompletionBatch(ctx context.Context, item FactoryItem) error {
	completion := factoryCompletionOf(item)
	batch := completion.Batch
	if batch == nil || batch.State != "active" || len(batch.Steps) == 0 {
		return nil
	}
	n, pending := factoryBatchNextStep(batch)
	if !pending {
		// Every entry confirmed: this is the recovery of the window between
		// the final merge and its completion, and the deterministic record
		// identity is what makes the completion appear exactly once.
		return c.finalizeCompletionBatch(item.ID)
	}
	if state := batch.Steps[n].State; state == "dispatched" || state == "uncertain" {
		return c.reconcileCompletionStep(ctx, item, n)
	}
	return c.runCompletionStep(ctx, item, n)
}

// reconcileCompletionStep settles an entry a previous pass dispatched by
// reading the authoritative pull request state and head. Only a merge proven at
// the reviewed identity confirms it; everything else stops the batch with the
// uncertainty recorded, because a merge that may have landed must never be
// sent again.
func (c *FactoryController) reconcileCompletionStep(ctx context.Context, item FactoryItem, n int) error {
	repo, forge, _, cred, err := c.completionMergeForge(ctx, item)
	if err != nil {
		// An earlier pass dispatched this entry, so its outcome is genuine
		// uncertainty: the forge that would prove the merge cannot be reached.
		// Recording that and stopping is what the design requires — waiting
		// silently would leave the batch active for good, hold every later
		// merge, and never tell the user why.
		return c.stopCompletionStep(item.ID, n, "uncertain", "the merge could not be observed: "+err.Error())
	}
	step := item.Completion.Batch.Steps[n]
	pr, readErr := forge.GetFactoryPR(ctx, repo, step.Number, cred)
	if readErr == nil && factoryMergeStepMerged(pr, step) {
		return c.confirmCompletionStep(item.ID, n, pr, "merged")
	}
	reason := "the reviewed pull request is not merged at its reviewed head"
	switch {
	case readErr != nil:
		reason = "the merge could not be observed: " + readErr.Error()
	case pr.State == "closed":
		reason = "pull request #" + fmt.Sprint(step.Number) + " is closed without merging"
	case factoryForgeID(pr) != factoryMergeStepID(step) || pr.HeadSHA != step.HeadSHA || pr.BaseRef != step.BaseRef:
		reason = "pull request #" + fmt.Sprint(step.Number) + " no longer matches its reviewed identity"
	}
	return c.stopCompletionStep(item.ID, n, "uncertain", reason)
}

// readyMergeDraft takes the item's own delivery pull request out of draft for a
// merge a person authorized, and answers the pull request as it reads
// afterwards. A pull request that is not a draft is answered unchanged and
// nothing is sent. The reason is empty when the merge may go on, and otherwise
// says why it may not (spec D1, D3, D5).
func (c *FactoryController) readyMergeDraft(ctx context.Context, item FactoryItem, step FactoryMergeStep, forge FactoryForge, repo Repo, pr FactoryPR, cred Credential) (FactoryPR, string) {
	if !pr.Draft {
		return pr, ""
	}
	if !factoryDeliveryStep(item, step) {
		return pr, fmt.Sprintf("pull request #%d is still a draft; mark it ready on the forge, then merge again", step.Number)
	}
	if err := forge.SetFactoryDraft(ctx, repo, pr, false, cred); err != nil {
		return pr, fmt.Sprintf("pull request #%d could not be taken out of draft: %v", step.Number, err)
	}
	after, err := forge.GetFactoryPR(ctx, repo, step.Number, cred)
	if err != nil {
		return pr, fmt.Sprintf("pull request #%d could not be read after it was taken out of draft: %v", step.Number, err)
	}
	if factoryForgeID(after) != factoryMergeStepID(step) || after.HeadSHA != step.HeadSHA || after.BaseRef != step.BaseRef || after.State != "open" || after.Draft {
		return after, fmt.Sprintf("pull request #%d changed while it was taken out of draft; refresh the review", step.Number)
	}
	return after, ""
}

// restoreMergeDraft puts the item's own delivery pull request back in draft
// after the forge refused its merge, when the journal still holds it as one,
// because the ready step only accepts a draft (spec D4). It answers the text to
// add to the refusal when the draft could not be restored, and "" otherwise.
func (c *FactoryController) restoreMergeDraft(ctx context.Context, item FactoryItem, step FactoryMergeStep, forge FactoryForge, repo Repo, pr FactoryPR, cred Credential) string {
	if !factoryDeliveryStep(item, step) || !item.PRs[len(item.PRs)-1].Draft || pr.State != "open" || pr.Draft {
		return ""
	}
	if err := forge.SetFactoryDraft(ctx, repo, pr, true, cred); err != nil {
		return fmt.Sprintf("; the pull request could not be put back in draft: %v", err)
	}
	return ""
}

// runCompletionStep prepares and dispatches one reviewed merge.
//
// The fresh read comes first: a pull request that moved, closed or already
// merged since the review is settled from that observation alone, and never by
// sending a merge. Only a reviewed pull request that is still open at its
// reviewed head is prepared, dispatched and merged, in that order, so a crash
// anywhere leaves a journal a later pass can reconcile.
func (c *FactoryController) runCompletionStep(ctx context.Context, item FactoryItem, n int) error {
	repo, forge, base, cred, err := c.completionMergeForge(ctx, item)
	if err != nil {
		// Nothing was dispatched: the batch never got as far as sending a
		// merge, so this entry failed rather than became uncertain, and the
		// batch stops with the reason the surface renders. Retrying a forge
		// that will not open would wedge the batch and every later merge
		// behind an active batch nobody can clear.
		return c.stopCompletionStep(item.ID, n, "failed", err.Error())
	}
	step := item.Completion.Batch.Steps[n]
	pr, readErr := forge.GetFactoryPR(ctx, repo, step.Number, cred)
	if readErr != nil {
		// A read repeats safely, and nothing was dispatched: the entry stays
		// exactly as it is until the forge answers again.
		return nil
	}
	if factoryForgeID(pr) != factoryMergeStepID(step) || pr.HeadSHA != step.HeadSHA || pr.BaseRef != step.BaseRef {
		return c.stopCompletionStep(item.ID, n, "failed", fmt.Sprintf("pull request #%d no longer matches its reviewed identity", step.Number))
	}
	if pr.State == "closed" {
		return c.stopCompletionStep(item.ID, n, "failed", fmt.Sprintf("pull request #%d is closed without merging", step.Number))
	}
	if pr.State == "merged" {
		// A merge that already happened at the reviewed identity is confirmed
		// with external provenance, and no merge is sent for it. An independent
		// external merge observation stays outside the acceptance gate.
		return c.confirmCompletionStep(item.ID, n, pr, "external merge")
	}
	// The central acceptance gate is rechecked at the actual effect boundary:
	// the item's verified candidate must hold every required criterion's exact
	// current pass before a merge is sent (design D4).
	if reason := factoryCriteriaBlockReason(item); reason != "" {
		return c.stopCompletionStep(item.ID, n, "failed", "the item is not verified: "+reason)
	}
	if factoryDeliveryStep(item, step) {
		// Check the reviewed head, leaving conflicts and up-to-date branch
		// requirements to the forge. Advancing the base alone costs no round.
		ci, err := forge.ObserveFactoryCI(ctx, repo, step.HeadSHA, cred)
		if err != nil {
			class, _ := classifyObservationFailure(ctx, err, c.now())
			if class != observePermanent {
				// Nothing was dispatched and a read repeats safely: the entry stays
				// as it is, as it does for a failed read of the pull request.
				return nil
			}
			return c.stopCompletionStep(item.ID, n, "failed", fmt.Sprintf("cannot read the checks for pull request #%d at %s: %v", step.Number, factorySeedShortSHA(step.HeadSHA), err))
		}
		if ci.HeadSHA != step.HeadSHA || len(item.Approvals) == 0 {
			return c.stopCompletionStep(item.ID, n, "failed", fmt.Sprintf("cannot verify checks for pull request #%d at %s", step.Number, factorySeedShortSHA(step.HeadSHA)))
		}
		expected, acknowledged := factoryRequiredChecks(item)
		c.markChecks(item, &ci)
		if state, _ := EvaluateFactoryCI(ci, expected, acknowledged); state != "passed" {
			return c.stopCompletionStep(item.ID, n, "failed", fmt.Sprintf("checks for pull request #%d at %s are %s", step.Number, factorySeedShortSHA(step.HeadSHA), state))
		}
	}
	pr, draftReason := c.readyMergeDraft(ctx, item, step, forge, repo, pr, cred)
	if draftReason != "" {
		return c.stopCompletionStep(item.ID, n, "failed", draftReason)
	}
	if wrote, err := c.setCompletionStepState(item.ID, n, "prepared", ""); err != nil || !wrote {
		return err
	}
	if wrote, err := c.setCompletionStepState(item.ID, n, "dispatched", ""); err != nil || !wrote {
		return err
	}
	merger, mergerErr := FactoryPRMergerFor(base)
	if mergerErr != nil {
		return c.stopCompletionStep(item.ID, n, "failed", mergerErr.Error())
	}
	mergeErr := merger.MergeFactoryPR(ctx, repo, FactoryPRMergeRequest{
		Number:   step.Number,
		NodeID:   step.NodeID,
		ForgeID:  factoryMergeStepID(step),
		HeadSHA:  step.HeadSHA,
		BaseRef:  step.BaseRef,
		Strategy: step.Strategy,
	}, cred)
	// The outcome is read, never assumed: the merge call's own result is only
	// evidence of what the pull request now says.
	after, afterErr := forge.GetFactoryPR(ctx, repo, step.Number, cred)
	if afterErr == nil && factoryMergeStepMerged(after, step) {
		return c.confirmCompletionStep(item.ID, n, after, "merged")
	}
	if errors.Is(mergeErr, ErrFactoryMergeRejected) {
		restore := ""
		if afterErr == nil {
			restore = c.restoreMergeDraft(ctx, item, step, forge, repo, after, cred)
		}
		if factoryMergeRefusedForConflict(mergeErr) {
			// The forge refused because the pull request conflicts with its base:
			// the batch stops with that said, and the conflict is journalled as a
			// detection, so the item is repaired instead of left looking ready.
			reason := fmt.Sprintf("pull request #%d conflicts with %s, so the forge refused the merge (%s); the factory is sending the implementer to resolve the conflict, and the merge can be tried again once the item is ready", step.Number, step.BaseRef, mergeErr.Error()) + restore
			return c.stopCompletionStepConflict(item.ID, n, "failed", reason)
		}
		return c.stopCompletionStep(item.ID, n, "failed", mergeErr.Error()+restore)
	}
	reason := fmt.Sprintf("the merge of #%d is not proven", step.Number)
	if afterErr != nil {
		reason = "the merge of #" + fmt.Sprint(step.Number) + " could not be observed after dispatch: " + afterErr.Error()
	} else if mergeErr != nil {
		reason = "the merge of #" + fmt.Sprint(step.Number) + " is unproven: " + mergeErr.Error()
	}
	return c.stopCompletionStep(item.ID, n, "uncertain", reason)
}

// setCompletionStepState journals one step transition. The journal write is
// what authorizes the step, so a write the journal refused reports that it did
// not happen and the caller makes no forge call: reported says whether the
// mutation was appended, and a conflict is reported as "not written" rather
// than as an error, because the next pass re-reads the entry the winner wrote.
func (c *FactoryController) setCompletionStepState(itemID string, n int, state, result string) (bool, error) {
	current, err := c.store.Get(itemID)
	if err != nil {
		return false, nil
	}
	now := c.now()
	_, err = c.internalUpdate(current, "completion_step_"+state, func(dst *FactoryItem) error {
		completion := factoryCompletionOf(*dst)
		batch := completion.Batch
		if batch == nil || batch.State != "active" || n >= len(batch.Steps) || !factoryMergeStepOpen(batch.Steps[n].State) {
			return ErrFactoryConflict
		}
		batch.Steps[n].State = state
		if result != "" {
			batch.Steps[n].Result = result
		}
		completion.Batch = batch
		dst.Completion = &completion
		if state == "dispatched" {
			dst.History = append(dst.History, FactoryEvent{At: now, Kind: "completion_merge_dispatched", Message: fmt.Sprintf("%s merge of #%d", batch.Steps[n].Strategy, batch.Steps[n].Number)})
		}
		return nil
	})
	if errors.Is(err, ErrFactoryConflict) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// factoryMergeStepOpen reports whether a step is still waiting to be driven.
// A confirmed, failed or uncertain entry is settled history.
func factoryMergeStepOpen(state string) bool {
	return state == "unattempted" || state == "prepared"
}

// confirmCompletionStep journals one confirmed merge. The pull request's fresh
// observation moves with the confirmation, so the link the surface renders and
// the step the batch drove are never out of step, and an all-confirmed batch
// is finalized in the same mutation.
func (c *FactoryController) confirmCompletionStep(itemID string, n int, pr FactoryPR, result string) error {
	current, err := c.store.Get(itemID)
	if err != nil {
		return nil
	}
	now := c.now()
	_, err = c.internalUpdate(current, "completion_step_confirmed", func(dst *FactoryItem) error {
		completion := factoryCompletionOf(*dst)
		batch := completion.Batch
		if batch == nil || batch.State != "active" || n >= len(batch.Steps) || batch.Steps[n].State == "confirmed" {
			return ErrFactoryConflict
		}
		step := batch.Steps[n]
		step.State = "confirmed"
		step.Result = result
		batch.Steps[n] = step
		completion.Batch = batch
		if idx, ok := factoryLinkIndex(completion.Links, step.RepoID, factoryMergeStepID(step)); ok {
			completion.Links[idx].PR = pr
			completion.Links[idx].ObservedAt = now
			completion.Links[idx].Fresh = true
		}
		if _, pending := factoryBatchNextStep(batch); !pending {
			completion = factoryCompleteBatch(dst, completion, now)
		}
		dst.Completion = &completion
		dst.History = append(dst.History, FactoryEvent{At: now, Kind: "completion_merge_confirmed", Message: fmt.Sprintf("#%d %s", step.Number, result)})
		return nil
	})
	if errors.Is(err, ErrFactoryConflict) {
		return nil
	}
	return err
}

// stopCompletionStep journals a failed or uncertain entry and stops the batch.
// Every later entry stays unattempted: a stopped batch needs a new explicit
// user decision and fresh evidence, and nothing resumes it on its own.
func (c *FactoryController) stopCompletionStep(itemID string, n int, state, reason string) error {
	return c.stopCompletionStepWith(itemID, n, state, reason, false)
}

// stopCompletionStepConflict is stopCompletionStep for a merge the forge refused
// because the pull request conflicts with its base. Beside the stopped batch it
// journals the conflict as a detection, and the link the person reviewed stops
// saying the pull request is clean.
func (c *FactoryController) stopCompletionStepConflict(itemID string, n int, state, reason string) error {
	return c.stopCompletionStepWith(itemID, n, state, reason, true)
}

func (c *FactoryController) stopCompletionStepWith(itemID string, n int, state, reason string, conflict bool) error {
	current, err := c.store.Get(itemID)
	if err != nil {
		return nil
	}
	now := c.now()
	_, err = c.internalUpdate(current, "completion_step_"+state, func(dst *FactoryItem) error {
		completion := factoryCompletionOf(*dst)
		batch := completion.Batch
		if batch == nil || batch.State != "active" || n >= len(batch.Steps) || batch.Steps[n].State == "confirmed" {
			return ErrFactoryConflict
		}
		step := batch.Steps[n]
		step.State = state
		step.Result = reason
		batch.Steps[n] = step
		batch.State = "stopped"
		completion.Batch = batch
		dst.Completion = &completion
		dst.History = append(dst.History, FactoryEvent{At: now, Kind: "completion_batch_stopped", Message: fmt.Sprintf("#%d %s: %s", step.Number, state, reason)})
		if conflict {
			if idx, ok := factoryLinkIndex(completion.Links, step.RepoID, factoryMergeStepID(step)); ok {
				completion.Links[idx].PR.Mergeable = "conflicting"
				completion.Links[idx].ObservedAt = now
				completion.Links[idx].Fresh = true
				dst.Completion = &completion
			}
			dst.History = append(dst.History, FactoryEvent{At: now, Kind: factoryEventMergeConflict, Message: fmt.Sprintf("pull request #%d conflicts with %s: the forge refused its merge", step.Number, step.BaseRef)})
		}
		return nil
	})
	if errors.Is(err, ErrFactoryConflict) {
		return nil
	}
	return err
}

// finalizeCompletionBatch records an all-confirmed batch's already-authorized
// completion. It runs on the recovery path — a crash between the final merge
// and the completion, or a batch whose last confirmation landed without it —
// and the deterministic record identity is what makes it appear exactly once.
func (c *FactoryController) finalizeCompletionBatch(itemID string) error {
	current, err := c.store.Get(itemID)
	if err != nil {
		return nil
	}
	now := c.now()
	_, err = c.internalUpdate(current, "completion_batch_finalize", func(dst *FactoryItem) error {
		completion := factoryCompletionOf(*dst)
		if completion.Batch == nil || completion.Batch.State != "active" {
			return ErrFactoryConflict
		}
		if _, pending := factoryBatchNextStep(completion.Batch); pending {
			return ErrFactoryConflict
		}
		completion = factoryCompleteBatch(dst, completion, now)
		dst.Completion = &completion
		return nil
	})
	if errors.Is(err, ErrFactoryConflict) {
		return nil
	}
	return err
}

// factoryCompleteBatch marks an all-confirmed batch complete and, when the batch
// was authorized to complete the item, appends the completion it already
// authorized. The record names the batch, so a recovery can prove the
// completion exists before writing a second one, and a reopen that landed after
// the merges keeps its decision: the record is append-only and is never the
// second copy of itself.
func factoryCompleteBatch(dst *FactoryItem, completion FactoryCompletion, now time.Time) FactoryCompletion {
	batch := completion.Batch
	if batch == nil || batch.State == "complete" {
		return completion
	}
	batch.State = "complete"
	id := "completion-" + batch.ID
	if batch.CompleteAfter && factoryCompletionStatus(*dst) == "open" && !factoryCompletionRecorded(completion, id) {
		criteria := ""
		if n := len(dst.Approvals); n > 0 {
			criteria = dst.Approvals[n-1].Spec
		}
		completion.Records = append(completion.Records, FactoryCompletionRecord{
			ID:         id,
			At:         now,
			Actor:      factoryStudioRevisionActor,
			Goal:       dst.Title,
			Criteria:   criteria,
			Assessment: factoryCloneAssessment(completion.Assessment),
			Links:      factoryCopy(completion.Links),
			RunChoice:  batch.RunChoice,
		})
		completion.Status = "complete"
	}
	dst.History = append(dst.History, FactoryEvent{At: now, Kind: "completion_batch_completed", Message: fmt.Sprintf("merge batch %s completed", batch.ID)})
	return completion
}

// factoryCompletionRecorded reports whether a completion record with this
// identity is already journalled.
func factoryCompletionRecorded(completion FactoryCompletion, id string) bool {
	for _, r := range completion.Records {
		if r.ID == id {
			return true
		}
	}
	return false
}
