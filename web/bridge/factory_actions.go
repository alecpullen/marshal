package bridge

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// What a factory item admits now (factory-manager design D4, decision 1).
//
// The Studio used to decide a stop card's buttons itself, from the served
// cause, and the controller refused the commands it was not supposed to offer.
// That put one rule in two places, and they could disagree. This moves it into
// the bridge: an item's status carries the command kinds the controller would
// accept for it now, the Studio reads them (plan 3), and factory_act refuses
// anything the list does not name.
//
// Nothing here is stored and nothing here writes: the list is derived on
// request, from the item the journal holds, for the same reason the rest of the
// status is (legibility D1).

// factoryRunControls are the command kinds factory_act runs: the run controls
// a stop card offers (design D4). The three beside them — approve, answer and
// accept — are the person's decisions, and each keeps its own tool and its own
// capability. delivery_choice answers the delivery decision a continued run
// raises, and is offered for that decision alone.
var factoryRunControls = []string{
	"retry", "stop", "resume", "close", "reconcile", "drop_need", "adopt_head", "soft_start", "delivery_choice", "recover", "stop_worker", "discard",
	"set_route", "hold", "extend_hold", "release_hold", "take_over",
}

// factoryActionKinds is every kind a status may offer, in the fixed order it
// serves them: the run controls in factoryRunControls' order, then the three
// kinds that keep a tool of their own, then the business outcome's four
// (factory-manager design D6). A client renders them in this order rather than
// rediscovering one.
var factoryActionKinds = []string{
	"retry", "stop", "resume", "close", "reconcile", "drop_need", "adopt_head", "soft_start", "delivery_choice", "recover", "stop_worker", "discard",
	"set_route", "hold", "extend_hold", "release_hold", "take_over", "approve", "answer", "accept",
	"merge_pr", "merge_and_complete", "complete", "reopen",
}

// The arguments a probe sends where the kind demands one. They are never
// journalled: a probe runs on a copy of the item and the copy is thrown away.
const (
	factoryActionProbeText = "probe: does this item admit the action"
)

// factoryIsRunControl reports whether kind is one of the kinds factory_act
// runs, as opposed to one that keeps its own tool.
func factoryIsRunControl(kind string) bool {
	for _, candidate := range factoryRunControls {
		if candidate == kind {
			return true
		}
	}
	return false
}

// factoryIsHostAction reports whether a factory_act action is host-scoped
// rather than item-scoped: it names no item, and it is not in
// factoryActionKinds because that list is what one item admits, offered per
// item by its status. A host-scoped kind therefore never appears there.
func factoryIsHostAction(kind string) bool {
	for _, candidate := range factoryHostActions {
		if candidate == kind {
			return true
		}
	}
	return false
}

// factoryHostActions are the kinds factory_act runs that name no item: a bulk
// route change and the pause switch. They are advertised beside the run
// controls so a client that validates the action enum can offer them, and they
// are deliberately absent from factoryActionKinds, which is what one item
// admits.
var factoryHostActions = []string{"set_routes", "pause", "resume"}

// factoryActActions is every kind factory_act accepts, in the order the tool
// advertises them: the run controls, then the host-scoped kinds that are not
// already one of them.
//
// A kind in both lists is advertised once: `resume` is the host's pause release
// and an item's run control (factory pause and close D1), and a client that
// validates the enum against it must not read the same word twice.
func factoryActActions() []string {
	out := make([]string, 0, len(factoryRunControls)+len(factoryHostActions))
	seen := make(map[string]bool, len(factoryRunControls)+len(factoryHostActions))
	for _, kind := range factoryRunControls {
		out = append(out, kind)
		seen[kind] = true
	}
	for _, kind := range factoryHostActions {
		if seen[kind] {
			continue
		}
		out = append(out, kind)
	}
	return out
}

// factoryActionToolOf names the tool that runs a kind which is not a run
// control, so a refusal can point at it instead of only saying no.
func factoryActionToolOf(kind string) string {
	switch kind {
	case "approve":
		return factoryToolApproveAndQueue
	case "answer":
		return factoryToolAnswerQuestion
	case "accept":
		return factoryToolAccept
	case "merge_pr", "merge_and_complete":
		return factoryToolMerge
	case "complete", "reopen":
		return factoryToolComplete
	}
	return ""
}

// factoryAdmittedActions is the list a status serves: the kinds among
// factoryActionKinds whose command this item admits now, in that order.
//
// Each kind is probed by applying it to a deep copy of the item through the
// function the controller refuses by, so the list and the refusal cannot drift
// apart: a kind that comes back refused is not offered. view and items are the
// journal's other items, which the discard and approve rules read, and now is
// the instant the served `next` was derived at, so a retry is probed against
// the same step the status describes.
func factoryAdmittedActions(i FactoryItem, view factoryItemView, items factoryItems, now time.Time) []string {
	return factoryAdmittedActionsBy(i, view, items, now, nil)
}

// factoryAdmittedActionsBy is factoryAdmittedActions probed as one principal:
// nil reports what anyone else may do, and a principal carrying the hold's
// owner reports what the owner may do.
func factoryAdmittedActionsBy(i FactoryItem, view factoryItemView, items factoryItems, now time.Time, p *factoryPrincipal) []string {
	out := make([]string, 0, len(factoryActionKinds))
	// Every probe applies its command to a deep copy of the item, so a probe
	// that mutates cannot reach the item being served. One encoding of the item
	// answers all of them (fast statuses spec D3): re-encoding the plan and the
	// spec for every kind was most of the status read's cost on a journal of
	// real items, where the text is a page long and an approval duplicates it.
	probeCopy := factoryProbeCopies(i)
	for _, kind := range factoryActionKinds {
		if factoryAdmitsActionBy(kind, i, probeCopy, view, items, now, p) {
			out = append(out, kind)
		}
	}
	return out
}

// factoryProbeCopies answers a fresh deep copy of the item each time it is
// called: the item encoded once, decoded once per probe.
//
// An encoded and decoded value is precisely what factoryCopy answers, so a probe
// still runs against an item of its own that no other probe and no reader can
// see. It simply does not pay the encode again for each kind, which is the half
// of the copy that the served item's text dominates.
func factoryProbeCopies(i FactoryItem) func() FactoryItem {
	encoded, err := json.Marshal(i)
	if err != nil {
		// A value that will not encode is copied the long way, so a probe still
		// never shares the served item.
		return func() FactoryItem { return factoryCopy(i) }
	}
	return func() FactoryItem {
		var probe FactoryItem
		if err := json.Unmarshal(encoded, &probe); err != nil {
			return factoryCopy(i)
		}
		return probe
	}
}

// factoryAdmitsAction reports whether one kind is admitted by this item now,
// probed as no principal.
func factoryAdmitsAction(kind string, i FactoryItem, probeCopy func() FactoryItem, view factoryItemView, items factoryItems, now time.Time) bool {
	return factoryAdmitsActionBy(kind, i, probeCopy, view, items, now, nil)
}

// factoryAdmitsActionBy reports whether one kind is admitted by this item now.
// probeCopy answers the copy the kind is applied to.
func factoryAdmitsActionBy(kind string, i FactoryItem, probeCopy func() FactoryItem, view factoryItemView, items factoryItems, now time.Time, p *factoryPrincipal) bool {
	// A held item admits no kind that changes it to anyone but its owner, and
	// none that would start the factory to the owner: the one gate answers
	// both the kinds handled before the apply and the kinds applied later.
	if err := factoryHoldAdmits(i, FactoryCommand{Kind: kind}, p, now); err != nil {
		return false
	}
	switch kind {
	case "reconcile", "recover", "stop_worker", "adopt_head":
		// These four are settled before the journal's apply — the first two by
		// the controller's recovery pass, the third from a head only the forge
		// can report — so factoryApplyCommandFrom cannot probe them. Their
		// admission is the rule the controller applies before it gets there.
		return factoryActionOutsideApply(kind, i)
	case "release_hold":
		// A release reads the branch before its apply, so the probe asks only
		// who may release: the owner, or anyone after a forgotten hold's day.
		if !factoryHeld(i) {
			return false
		}
		cmd := FactoryCommand{Kind: "release_hold", Hold: &FactoryHoldCommand{HoldID: i.Hold.ID, Mode: contract.FactoryReleaseContinue}}
		return factoryHoldAdmits(i, cmd, p, now) == nil
	}
	cmd, ok := factoryActionProbe(kind, i, now)
	if !ok {
		// The kind needs an argument this item does not supply: a drop names
		// the need its decision is about, and an item that names none has none
		// to offer.
		return false
	}
	probe := probeCopy()
	if factoryApplyCommandFrom(&probe, cmd, p, true, nil, view, items, now) != nil {
		return false
	}
	if kind == "approve" {
		// An approval additionally needs the draft's CI configuration settled:
		// CommandAuthorized refuses one that names no expected checks and
		// acknowledges none required, so offering it there would be offering a
		// refusal (factory-manager design D4).
		return factoryChecksSettled(i.Draft.Config)
	}
	return true
}

// factoryActionProbe is the command one journal-applied kind is probed with:
// the arguments the item itself supplies, and nothing a caller could vary.
func factoryActionProbe(kind string, i FactoryItem, now time.Time) (FactoryCommand, bool) {
	cmd := FactoryCommand{Kind: kind}
	if i.Decision != nil {
		cmd.DecisionID = i.Decision.ID
	}
	switch kind {
	case "retry":
		// The item supplies how many rounds and merges a retry needs: one
		// round when the allowance is spent and none when the step it
		// continues into is already allowed (legibility D4, the same question
		// RetryNeedsRounds answers), and the merges factoryRetryMergesNeeded
		// counts — more than one when the journal is already past the merge
		// cap, which is what the resume simulates. A retry that granted too
		// little would be probed into a refusal and offered to nobody.
		cmd.Reason = factoryActionProbeText
		if factoryRetryNeedsRounds(i, factoryResumeTo(i, now)) {
			cmd.AdditionalRounds = 1
		}
		if factoryRetryNeedsMerges(i, factoryResumeTo(i, now)) {
			cmd.AdditionalMerges = factoryRetryMergesNeeded(i)
		}
	case "drop_need":
		need := factoryDecisionNeed(i)
		if need == "" {
			return FactoryCommand{}, false
		}
		cmd.Queue = &FactoryQueueCommand{ItemID: need}
	case "answer", "accept":
		// Both take the decision they answer and a text the item's own state
		// does not supply: the answer is the person's words, and the acceptance
		// is their reason. The probe only asks whether the item is in a state
		// that takes one, so the placeholder never reaches a journal. A
		// finding_dispute decision accepts only one of its three labels, so the
		// probe names the reviewer's side of it.
		cmd.Answer = factoryActionProbeText
		cmd.Reason = factoryActionProbeText
		if kind == "answer" && i.Decision != nil && i.Decision.Kind == factoryDisputeKind {
			cmd.Answer = factoryDisputeSideReviewer
		}
		if kind == "answer" && i.Decision != nil && i.Decision.Kind == factoryUnreportableKind {
			cmd.Answer = factoryUnreportableGoOn
		}
	case "merge_pr", "merge_and_complete":
		// A merge is probed with the evidence the item's own journal holds: the
		// pull requests it linked, at the heads it recorded. No forge call is
		// made, which is what lets a status offer a merge without one
		// (legibility D1). An item that links nothing has nothing to merge and
		// is offered none.
		prs := factoryMergeProbePRs(i)
		if len(prs) == 0 {
			return FactoryCommand{}, false
		}
		// A closed item, and one whose reviewed pull requests all confirmed
		// their merge, offer no merge: the outcome landed, and offering it
		// again puts a merge on the card of work that is over.
		if factoryMergeSettled(i) {
			return FactoryCommand{}, false
		}
		cmd.Completion = &FactoryCompletionCommand{
			PRs:      prs,
			Strategy: "squash",
			// The kind decides the completion intent, and the run choice is the
			// caller's when the item's run is active; the probe only asks whether
			// the item admits the merge at all.
			CompleteAfter: kind == "merge_and_complete",
			RunChoice:     "continue",
		}
	case "set_route":
		// Whether the item takes a route change does not depend on which model
		// the person will name, so the probe names one of its own. It is never
		// journalled: the probe runs on a copy of the item.
		cmd.ReviewerRouting = json.RawMessage(`{"model":"probe/probe"}`)
		cmd.Reason = factoryActionProbeText
	case "hold":
		cmd.Reason = factoryActionProbeText
	case "take_over", "extend_hold", "release_hold":
		if i.Hold == nil {
			return FactoryCommand{}, false
		}
		cmd.Reason = factoryActionProbeText
		cmd.Hold = &FactoryHoldCommand{HoldID: i.Hold.ID}
		if kind == "extend_hold" {
			until := now.Add(time.Hour)
			cmd.Hold.Until = &until
		}
		if kind == "release_hold" {
			cmd.Hold.Mode = contract.FactoryReleaseContinue
		}
	case "close":
		// A close is the one manual end (factory pause and close D3), and it
		// demands the person's reason: the probe supplies one of its own, as
		// the answer and accept probes do, so a stopped, waiting or ready item
		// is offered Close.
		cmd.Reason = factoryActionProbeText
	case "delivery_choice":
		// The choice is the person's, and the default one is probed: it is the
		// one that asks the forge for nothing, and a status makes no forge call
		// (legibility D1). The apply refuses the probe for any decision but a
		// delivery one, so the list offers the choice for that decision alone.
		cmd.Delivery = &FactoryDeliveryChoice{Choice: "finish"}
	}
	return cmd, true
}

// factoryMergeProbePRs is the reviewed set a merge probe carries: the pull
// requests the item's journal links, at the heads it recorded, in link order.
//
// It is the evidence the bridge already holds rather than a fresh forge read
// (design D6, decision 9), so the served `actions` can report a merge without
// the status making a forge call. A link that names no number, identity, head
// or base is skipped rather than filled in: a probe must not invent what a
// review would check.
func factoryMergeProbePRs(i FactoryItem) []FactoryCompletionPR {
	completion := factoryCompletionOf(i)
	out := make([]FactoryCompletionPR, 0, len(completion.Links))
	for _, link := range completion.Links {
		pr := link.PR
		if pr.Number <= 0 || factoryForgeID(pr) == "" || strings.TrimSpace(pr.HeadSHA) == "" || strings.TrimSpace(pr.BaseRef) == "" {
			continue
		}
		out = append(out, FactoryCompletionPR{
			RepoID: link.RepoID, Number: pr.Number, NodeID: pr.NodeID, ForgeID: pr.ForgeID,
			HeadSHA: pr.HeadSHA, BaseRef: pr.BaseRef,
		})
	}
	return out
}

// factoryMergeSettled reports whether the item's own record says its merge
// already landed, so no merge is offered for it again: it is closed, or its
// merge batch names a confirmed step for every pull request the item links.
//
// The journal is the evidence and nothing here rewrites it: a batch step
// confirmed stays confirmed, its outcome included, and only the offered list
// stops naming the merge. An item that is closed is past the merge whatever
// its journal records, which is the stale case this exists for: the merge
// landed, the item closed, and an offer that read only the batch kept
// offering to merge it.
func factoryMergeSettled(i FactoryItem) bool {
	if i.State == "closed" {
		return true
	}
	completion := factoryCompletionOf(i)
	if completion.Batch == nil {
		return false
	}
	confirmed := make(map[string]bool, len(completion.Batch.Steps))
	for _, step := range completion.Batch.Steps {
		if step.State == "confirmed" {
			confirmed[fmt.Sprintf("%s#%d", step.RepoID, step.Number)] = true
		}
	}
	if len(confirmed) == 0 {
		return false
	}
	// The pull requests a merge would carry are the ones the item links, so
	// every one of them confirmed is the merge having landed for the whole
	// reviewed set. An item that links none is offered no merge anyway.
	prs := factoryMergeProbePRs(i)
	for _, pr := range prs {
		if !confirmed[fmt.Sprintf("%s#%d", pr.RepoID, pr.Number)] {
			return false
		}
	}
	return len(prs) > 0
}

// factoryActionOutsideApply admits the kinds the controller settles before the
// journal's apply. Each rule here is the one that path applies, kept in one
// place so a probed offer and a refused command still agree.
func factoryActionOutsideApply(kind string, i FactoryItem) bool {
	switch kind {
	case "reconcile":
		// Re-reading an item is what the factory does for a stopped one: there
		// is nothing for the person to re-read on an item that is running, and
		// the Studio never offered one (a running item's card offers stop).
		return i.Decision != nil
	case "stop_worker":
		// Stopping the worker's runtime answers the same recovery decision the
		// attestation does, when the attestation is refused for a runtime that
		// is still live. Whether one is live is the fleet's to say, which this
		// pure list cannot read: the served status drops the kind for an item
		// whose workers have no runtime (factoryKeepStopWorker), and the
		// controller refuses it for one that is busy.
		return i.Decision != nil && i.Decision.Kind == "recovery" && !factoryDecisionIsPublish(i) && len(i.Workers) > 0
	case "recover":
		// The attestation is a person's word that the item's last worker
		// stopped, and it settles only what the recovery pass asks about: an
		// uncertain effect or an unconfirmed, non-parked worker. Those are the
		// states the controller parks as a `recovery` decision, so an item
		// stopped on a question or a conflict is not offered it — journaling
		// one there would change nothing.
		return i.Decision != nil && i.Decision.Kind == "recovery" && !factoryDecisionIsPublish(i) && len(i.Workers) > 0
	case "adopt_head":
		// An adoption answers an ownership conflict with the head the forge
		// reports, so it needs the conflict, the pull request the factory
		// opened, and an approval the pull request was made under.
		return factoryAdoptHeadAdmitted(i)
	}
	return false
}

// factoryAdoptHeadAdmitted reports whether the item's own record admits an
// adoption: the same facts factoryApplyAdoptHead checks locally, before the
// forge is asked for the head.
//
// The head itself is deliberately not read here. A status makes no forge call
// (legibility D1), and an adoption of the head the journal already recorded is
// the one case the apply refuses that this cannot see; the person's click reads
// the forge's answer and says so then.
func factoryAdoptHeadAdmitted(i FactoryItem) bool {
	if i.Decision == nil || i.Decision.Kind != "conflict" || len(i.PRs) == 0 || len(i.Approvals) == 0 {
		return false
	}
	saved := i.PRs[len(i.PRs)-1]
	// A pull request the journal records as closed has no head to adopt. An
	// unrecorded state is not read as closed: the forge is the authority on it,
	// and the apply asks.
	if saved.State != "" && saved.State != "open" {
		return false
	}
	return saved.HeadRef == i.Branch && saved.BaseRef == factoryPRBase(i)
}

// factoryDecisionNeed is the need a decision asks the person to drop, or empty
// when it names none. It is the argument a drop_need probe sends, and the item
// supplies it: the structured field first, and the decision's own words as the
// fallback a journal written before the field existed needs.
func factoryDecisionNeed(i FactoryItem) string {
	d := i.Decision
	if d == nil || d.Kind != "need_failed" {
		return ""
	}
	if need := strings.TrimSpace(d.NeedID); need != "" {
		return need
	}
	for _, need := range i.Needs {
		if factoryDecisionNamesNeed(d, need) {
			return need
		}
	}
	return ""
}

// factorySummaryArgs is what a confirmation's sentence needs of the call's own
// arguments, beyond the action and the items.
type factorySummaryArgs struct {
	// Rounds is how many rounds a retry grants.
	Rounds int
	// Merges is how many conflict merges a retry grants.
	Merges int
	// Head is the head an adoption names, when the caller named one.
	Head string
	// Choice is the delivery choice a delivery_choice makes, when the caller
	// named one.
	Choice string
	// Routes says which routes a set_route moves and to what, in the words a
	// person reads: "reviewer ollama-cloud/glm-5.3-flash".
	Routes string
}

// factoryActSummary words one operation for the person who confirms it
// (factory-manager design D5): the action, and the items it acts on by title,
// because a title is what a person knows an item by and an id is not.
//
// The bridge words it, not the session: the session sees the tool's name and
// its arguments as text, and "factory_act items=[{itemId: …}]" tells a person
// nothing about what they are about to do. A sentence built from the operation
// is the same sentence whichever client is showing it.
func factoryActSummary(action string, items []FactoryItem, args factorySummaryArgs) string {
	if len(items) == 0 {
		return ""
	}
	verb, noun := factoryActionWords(action)
	// A delivery choice is said with the choice the person made, because the
	// verb alone does not say whether the run ends, continues or hands over.
	choice := ""
	if action == "delivery_choice" {
		choice = strings.TrimSpace(args.Choice)
	}
	if action == "set_route" {
		choice = strings.TrimSpace(args.Routes)
	}
	if len(items) > 1 {
		names := make([]string, 0, len(items))
		for _, item := range items {
			names = append(names, "*"+item.Title+"*")
		}
		if choice != "" {
			return fmt.Sprintf("%s %d %s (%s): %s", verb, len(items), noun, choice, strings.Join(names, ", "))
		}
		return fmt.Sprintf("%s %d %s: %s", verb, len(items), noun, strings.Join(names, ", "))
	}
	title := "*" + items[0].Title + "*"
	switch action {
	case "retry":
		rounds := ""
		if args.Rounds > 0 {
			noun := "rounds"
			if args.Rounds == 1 {
				noun = "round"
			}
			rounds = fmt.Sprintf("%d more %s", args.Rounds, noun)
		}
		merges := ""
		if args.Merges > 0 {
			noun := "merges"
			if args.Merges == 1 {
				noun = "merge"
			}
			merges = fmt.Sprintf("%d more %s", args.Merges, noun)
		}
		switch {
		case rounds != "" && merges != "":
			return fmt.Sprintf("Retry %s with %s and %s", title, rounds, merges)
		case rounds != "":
			return fmt.Sprintf("Retry %s with %s", title, rounds)
		case merges != "":
			return fmt.Sprintf("Retry %s with %s", title, merges)
		}
		return "Retry " + title
	case "adopt_head":
		if head := strings.TrimSpace(args.Head); head != "" {
			return fmt.Sprintf("Adopt head %s for %s", factorySeedShortSHA(head), title)
		}
		return "Adopt the pull request's head for " + title
	case "delivery_choice", "set_route":
		if choice != "" {
			return fmt.Sprintf("%s %s: %s", verb, title, choice)
		}
	}
	return verb + " " + title
}

// factoryMergeSummary words a merge for the person who confirms it: what
// merges, for which item, and whether the item is called done afterwards. The
// bridge words it, as it words factory_act's (design D5), so the confirmation
// says what it does whichever client shows it.
func factoryMergeSummary(item FactoryItem, complete bool, count int) string {
	prs := "its reviewed pull request"
	if count != 1 {
		prs = fmt.Sprintf("its %d reviewed pull requests", count)
	}
	title := "*" + item.Title + "*"
	if complete {
		return fmt.Sprintf("Merge %s for %s and complete it", prs, title)
	}
	return fmt.Sprintf("Merge %s for %s", prs, title)
}

// factoryCompleteSummary words a completion or a reopening.
func factoryCompleteSummary(item FactoryItem, reopen bool) string {
	if reopen {
		return "Reopen *" + item.Title + "*"
	}
	return "Complete *" + item.Title + "*"
}

// factoryActionWords is how one action is said: the verb a sentence starts
// with, and the noun its items are counted by.
func factoryActionWords(action string) (verb, noun string) {
	switch action {
	case "retry":
		return "Retry", "work items"
	case "stop":
		return "Stop", "work items"
	case "resume":
		return "Resume", "work items"
	case "close":
		return "Close", "work items"
	case "reconcile":
		return "Check again on", "work items"
	case "drop_need":
		return "Drop a need from", "work items"
	case "adopt_head":
		return "Adopt the head for", "work items"
	case "soft_start":
		return "Start on the current head of", "work items"
	case "delivery_choice":
		return "Choose what happens to the delivery for", "work items"
	case "recover":
		return "Record the worker stopped for", "work items"
	case "stop_worker":
		return "Stop the worker's runtime and record it stopped for", "work items"
	case "discard":
		return "Discard", "drafts"
	case "set_route":
		return "Change the model route of", "work items"
	case "hold":
		return "Hold", "work items"
	case "extend_hold":
		return "Extend the hold on", "work items"
	case "release_hold":
		return "Release the hold on", "work items"
	case "take_over":
		return "Take over the hold on", "work items"
	case "approve":
		return "Approve and queue", "drafts"
	case "answer":
		return "Answer the question on", "items"
	case "accept":
		return "Accept the known findings on", "items"
	}
	return "Act on", "items"
}

// factoryKeepStopWorker drops stop_worker from a served action list unless one
// of the item's workers has a runtime the fleet holds now. The kind exists for
// the attestation that is refused because a runtime is live; for an item whose
// runtimes are gone the attestation stands on its own and the Studio offers it.
func factoryKeepStopWorker(actions []string, live bool) []string {
	if live {
		return actions
	}
	out := make([]string, 0, len(actions))
	for _, kind := range actions {
		if kind != "stop_worker" {
			out = append(out, kind)
		}
	}
	return out
}
