package fleet

// floordetail.go is the Floor's item panel (Floor plan 3, D2, D5): the selected
// item as the Studio's item modal draws it — its ask, its Now, its stage, its
// pull request and its recent history — with the ask's actions on their number
// keys.
//
// The full record is read through the seam once per selection, and again when
// the list's summary of it moves: the summary is bounded and the detail is not
// (contract.FactoryItemSummary). Nothing here decides what an item allows. The
// ask is read from the item and the bridge's own status, and a refusal is the
// bridge's sentence (D2).

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"marshal/internal/acpclient"
	"marshal/web/bridge/contract"
)

const (
	// floorHistoryRows is how much of the item's journal the panel draws: the
	// last ten entries, newest first (plan 3, task 1).
	floorHistoryRows = 10

	// floorRecommendedSuffix marks a question's recommended choice in words, as
	// the Studio's card does (factory-question-choices C6), so a preferred
	// choice is never colour alone.
	floorRecommendedSuffix = " (recommended)"
)

// The asks an item raises, in the Studio's own words (work_item_model.dart).
const (
	floorApproveAskTitle    = "Approve the plan"
	floorQuestionAskTitle   = "The worker needs a decision"
	floorRecoveryAskTitle   = "The work needs a recovery"
	floorCompleteAskTitle   = "The work is ready to finish"
	floorMergingAskTitle    = "Merging pull request"
	floorMergeFailedTitle   = "The merge did not go through"
	floorNeedFailedTitle    = "The work this builds on has stopped"
	floorNeedConflictTitle  = "The work this builds on has moved"
	floorRetargetAskTitle   = "The pull request has to move to another base"
	floorKeepWaitingTitle   = "The checks are taking a long time"
	floorConflictStopTitle  = "The pull request changed outside the factory"
	floorExhaustedTitle     = "The repair rounds are used up"
	floorNoProgressTitle    = "The last repair changed nothing"
	floorRepeatedFailTitle  = "Failing repeatedly"
	floorStaleReviewTitle   = "The review was on an older checkout"
	floorFailedAskTitle     = "The work stopped"
	floorDeliveryAskTitle   = "A change waits for a delivery choice"
	floorConflictAskTitle   = "A conflict needs you"
	floorWorkerStoppedTitle = "Ready to start again"
)

// The recovery card's two answers, in the Studio's own words (work_item_model.go's
// checkAgainLabel and workerStoppedLabel). One re-reads the item; the other is a
// person's word that the worker the unconfirmed effect names stopped
// (floorWorkerIDOf), which is the only action that settles an outcome nobody can
// observe.
const (
	floorCheckAgainLabel    = "Check again"
	floorWorkerStoppedLabel = "The worker has stopped"
	floorStopWorkerLabel    = "Stop the worker and confirm"
)

// floorItemMsg is a full item read's answer, for the item and the summary
// version it was asked for.
type floorItemMsg struct {
	id      string
	version uint64
	view    acpclient.FactoryItemView
	err     error
}

// floorDetail is the panel's read of the selected item.
type floorDetail struct {
	// id is the item the panel draws.
	id string
	// version is the summary version the panel wants, and answered the one the
	// view or err was read for. A summary that moved past answered is read
	// again, so a read landing on an older version cannot leave the panel
	// showing a record the list has moved on from.
	version  uint64
	answered uint64
	view     *acpclient.FactoryItemView
	// err is the read's failure, in its own words. A read that failed is not
	// retried for the same summary: the panel says why until the item moves.
	err     string
	reading bool
	// readingVersion is the version the read in flight was asked for.
	readingVersion uint64
	// stale says a command's answer has moved the item beyond the summary this
	// read was for, so the panel reads it again rather than waiting for the
	// list's next poll to say the same thing.
	stale bool
}

// syncFloorDetail reads the selected item in full when the panel has nothing
// for it, or when the list's summary of it has moved (plan 3, task 1). It
// returns no command while the Floor is off screen or nothing is selected.
func (m *Model) syncFloorDetail() tea.Cmd {
	if m.layout != layoutFloor || m.fleet == nil {
		return nil
	}
	row, ok := m.selectedFloorRow()
	if !ok {
		m.detail = floorDetail{}
		return nil
	}
	id, version := row.Order.Item.ID, row.Order.Item.Version
	if m.detail.id != id {
		// Another item: the panel says nothing about the one before it while
		// the new read is out.
		m.detail = floorDetail{id: id, version: version}
	}
	if m.confirm.item != "" && (m.confirm.item != id || m.confirm.version != version) {
		// An armed confirmation belongs to the ask it was armed from: once the
		// item or its record has moved, the second press would send something
		// the status line never named (plan 3, task 2).
		m.confirm = floorConfirmation{}
	}
	m.detail.version = version
	if !m.detail.stale && m.detail.answered == version && (m.detail.view != nil || m.detail.err != "") {
		return nil
	}
	if m.detail.reading && m.detail.readingVersion == version {
		return nil
	}
	m.detail.reading, m.detail.readingVersion, m.detail.stale = true, version, false
	return m.floorItemCmd(id, version)
}

// floorItemCmd reads one item in full through the seam, bounded by actionTimeout.
func (m Model) floorItemCmd(id string, version uint64) tea.Cmd {
	f := m.fleet
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		view, err := f.FactoryItem(ctx, id)
		return floorItemMsg{id: id, version: version, view: view, err: err}
	}
}

// floorItemDone applies a read's answer. An answer for an item the panel has
// since moved off is dropped: it describes a record nobody asked for any more.
// An answer for a summary that has moved on since is kept and read again, so
// the panel never settles on an older record than the list it sits beside.
func (m Model) floorItemDone(msg floorItemMsg) (tea.Model, tea.Cmd) {
	if msg.id != m.detail.id {
		return m, nil
	}
	m.detail.reading = false
	if msg.err != nil {
		m.detail.view, m.detail.err = nil, msg.err.Error()
	} else {
		view := msg.view
		m.detail.view, m.detail.err = &view, ""
	}
	m.detail.answered = msg.version
	return m, m.syncFloorDetail()
}

// floorDetailItem is the record the panel draws: the full item when its read
// has landed, else the list's own summary, which carries the fields a row
// reads.
func (m Model) floorDetailItem(row floorRow) (contract.FactoryItem, bool) {
	if m.detail.view != nil && m.detail.view.Item.ID == row.Order.Item.ID {
		return m.detail.view.Item, true
	}
	return floorItemOfSummary(row.Order.Item), false
}

// floorItemOfSummary is a summary in the full record's shape, for the sections
// the list's own fields can fill: the panel says what it knows before the read
// lands rather than an empty frame.
func floorItemOfSummary(item contract.FactoryItemSummary) contract.FactoryItem {
	return contract.FactoryItem{
		ID:           item.ID,
		Title:        item.Title,
		State:        item.State,
		Stage:        item.Stage,
		RepoID:       item.RepoID,
		ProjectRoot:  item.ProjectRoot,
		Branch:       item.Branch,
		BaseSHA:      item.BaseSHA,
		Version:      item.Version,
		Draft:        item.Draft,
		Approvals:    item.Approvals,
		Grants:       item.Grants,
		Rounds:       item.Rounds,
		Workers:      item.Workers,
		PRs:          item.PRs,
		Effects:      item.Effects,
		Decision:     item.Decision,
		History:      item.History,
		Completion:   item.Completion,
		Delivery:     item.Delivery,
		CreatedAt:    item.CreatedAt,
		ApprovedAt:   item.ApprovedAt,
		UpdatedAt:    item.UpdatedAt,
		Rank:         item.Rank,
		Needs:        item.Needs,
		NotAlongside: item.NotAlongside,
		Submission:   item.Submission,
		Stack:        item.Stack,
	}
}

// floorDetailStatus is the bridge's derived status for an item, or nil when it
// served none.
func (m Model) floorDetailStatus(id string) *contract.FactoryItemStatus {
	status, ok := m.state.Factory.Statuses[id]
	if !ok {
		return nil
	}
	return &status
}

// panelFloorDetail draws the right panel: the factory's health while h has it
// open, else the selected item as the Studio's item modal draws it (D5), or the
// panel's own state before a read lands.
func (m Model) panelFloorDetail(outer, h int) string {
	if m.healthOpen {
		return m.panelFloorHealth(outer, h)
	}
	focused := m.focus == focusRight
	f := m.state.Factory
	switch {
	case f.Absent:
		return m.frame("Item", "", []string{m.plain("this host has no factory")}, outer, h, focused)
	case !f.Loaded:
		return m.frame("Item", "", []string{m.connecting()}, outer, h, focused)
	}
	row, ok := m.selectedFloorRow()
	if !ok {
		return m.frame("Item", "", []string{m.plain("no item selected")}, outer, h, focused)
	}
	inner := max(outer-4, 1)
	body := m.floorDetailLines(row, inner, max(h-2, 0))
	return m.frame("Item", "", body, outer, h, focused)
}

// floorDetailLines is the whole detail, in the Studio modal's order (D5): the
// header, the ask, Now, the stage, the pull request, and the last ten history
// entries. rows bounds the history, so a short panel shows what it can of it
// rather than dropping the sections above.
func (m Model) floorDetailLines(row floorRow, inner, rows int) []string {
	item, full := m.floorDetailItem(row)
	status := m.floorDetailStatus(row.Order.Item.ID)

	body := m.floorDetailHead(row, inner)
	if ask, ok := m.floorAskFor(row); ok {
		body = append(body, m.floorAskLines(ask, inner)...)
	}
	body = append(body, m.floorNowSection(item, status, inner)...)
	body = append(body, m.floorStageSection(row.Order.Stage, inner)...)
	body = append(body, m.floorPRSection(item, inner)...)
	room := rows - len(body) - 1
	if room > 0 {
		body = append(body, m.floorHistorySection(item, inner, room)...)
	}
	if !full {
		// The summary carried the sections: the panel says the record is on its
		// way rather than claiming the list is the item.
		body = append(body, m.mutedText(m.connectingWords()))
	}
	return body
}

// connectingWords is the panel's line while its full read is out.
func (m Model) connectingWords() string { return "reading the item…" }

// floorDetailHead is the Studio header's three lines: who has the item's next
// move, its title, and the programme it belongs to.
func (m Model) floorDetailHead(row floorRow, inner int) []string {
	wait := floorWaitWords(row.Group)
	head := m.plain(wait)
	if row.Group == floorWaitYou {
		head = m.warn(wait)
	}
	body := []string{padTo(cut(head, inner), inner)}
	for _, ln := range wrapText(floorTitleOf(row.Order), inner) {
		body = append(body, m.plain(ln))
	}
	if line := row.ProgrammeLine; line != "" {
		for _, ln := range wrapText(line, inner) {
			body = append(body, m.mutedText(ln))
		}
	}
	return append(body, "")
}

// floorWaitWords is who has an item's next move, in words (D2's closed
// vocabulary), as the Studio's waitWord spells it.
func floorWaitWords(group floorWaitGroup) string {
	switch group {
	case floorWaitReady:
		return "Ready to merge"
	case floorWaitYou:
		return "Needs you"
	case floorWaitWorking:
		return "Running"
	case floorWaitChecks:
		return "Waiting on checks"
	case floorWaitQueued:
		return "Queued"
	case floorWaitMerged:
		return "Merged"
	}
	return ""
}

// floorAsk is what an item waits on a person for, as the panel draws it: a
// title, its body and the actions on their number keys (plan 3, task 1).
type floorAsk struct {
	Title   string
	Body    []string
	Actions []floorAskAction
}

// floorAskAction is one action of an ask. It carries the command kind it sends
// and nothing the item states: the version and the decision it names are read
// from the item at the moment it is sent, so a stale panel cannot send them
// wrong (D2).
type floorAskAction struct {
	// Label is what the key offers, in the Studio's words.
	Label string
	// Kind is the bridge command kind. It is "answer" for a choice, and empty
	// for the reply that opens the answer input.
	Kind string
	// Reply opens the fleet's answer input instead of sending a command.
	Reply bool
	// Choice is what a question's choice or a delivery choice sends.
	Choice string
	// Note is the line under the action, in the Studio's own words.
	Note string
}

// floorAskFor is what the selected item waits on the person for, as the Studio's
// asksOf derives it: a draft's approval, a decision, a failed need, a recovery,
// or a ready item's finish. It answers false for an item that asks nothing.
func (m Model) floorAskFor(row floorRow) (floorAsk, bool) {
	item, _ := m.floorDetailItem(row)
	status := m.floorDetailStatus(item.ID)
	decision := item.Decision
	if decision != nil && floorChecksWaitOfItem(item) {
		// The factory's own wait for checks is never a question for the person.
		decision = nil
	}
	switch {
	case item.State == "draft":
		return floorApprovalAsk(item), true
	case decision != nil && decision.Kind == "question":
		return floorQuestionAsk(*decision), true
	case decision != nil && floorIsNeedDecision(decision.Kind):
		return floorNeedAsk(*decision), true
	case decision != nil && item.State != "stopping":
		return m.floorStopAsk(item, *decision, status), true
	case item.State == "needs_input" && decision == nil:
		return floorRecoveryOf(item), true
	}
	if item.State == "ready" && floorCompletionOpenOf(item) {
		return m.floorFinishAsk(item), true
	}
	return floorAsk{}, false
}

// floorChecksWaitOfItem reports whether the item's only decision is the
// factory's own wait for its checks.
func floorChecksWaitOfItem(item contract.FactoryItem) bool {
	return item.Decision != nil && item.Decision.Kind == "ci_wait" && item.State != "stopping"
}

// floorCompletionOpenOf reports whether the item's business completion is still
// open: nothing has been called done yet.
func floorCompletionOpenOf(item contract.FactoryItem) bool {
	if item.Completion == nil {
		return true
	}
	return item.Completion.Status != "complete"
}

// floorApprovalAsk is a draft's approval (work_item_model.dart's approvalDraft
// ask): what approving authorises, and the one action that does it.
//
// The Studio's ask carries a second action, "Propose a change", which opens a
// reply and sends a structured revision proposal — a plan and a spec against a
// base revision and hash (FactoryRevisionCommand). Authoring is out of this
// design's scope: creating, editing and submitting drafts stays in the Studio
// and the MCP tools (docs/specs/2026-12-15-factory-floor.md, "Out of scope").
// A one-line terminal field could not put that payload together, so the card
// draws the approval alone rather than an action this build would send empty.
func floorApprovalAsk(item contract.FactoryItem) floorAsk {
	return floorAsk{
		Title:   floorApproveAskTitle,
		Body:    []string{floorPlanSummary(item.Draft.Plan)},
		Actions: []floorAskAction{{Label: "Approve and start", Kind: "approve"}},
	}
}

// floorPlanSummary is a plan in one line: its task count and its first line of
// prose (work_item_model.dart's planSummary).
func floorPlanSummary(plan string) string {
	text := strings.TrimSpace(plan)
	if text == "" {
		return "No plan text"
	}
	tasks, first := 0, ""
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "## Task ") || strings.HasPrefix(trimmed, "### Task ") {
			tasks++
			continue
		}
		if first == "" && !strings.HasPrefix(trimmed, "#") {
			first = trimmed
		}
	}
	count := "plan"
	switch tasks {
	case 1:
		count = "1 task"
	default:
		if tasks > 1 {
			count = fmt.Sprintf("%d tasks", tasks)
		}
	}
	if first == "" {
		return count
	}
	return count + " · " + first
}

// floorQuestionAsk is a worker's question: its own choices first, each one
// press, then the free reply (factory-question-choices C6).
func floorQuestionAsk(d contract.FactoryDecision) floorAsk {
	title := strings.TrimSpace(d.Question)
	if title == "" {
		title = floorQuestionAskTitle
	}
	var body []string
	if reason := strings.TrimSpace(d.Reason); reason != "" {
		body = append(body, reason)
	}
	for _, choice := range d.Choices {
		if detail := strings.TrimSpace(choice.Detail); detail != "" {
			body = append(body, choice.Label+": "+detail)
		}
	}
	actions := make([]floorAskAction, 0, len(d.Choices)+1)
	for _, choice := range d.Choices {
		label := choice.Label
		if choice.Recommended {
			label += floorRecommendedSuffix
		}
		actions = append(actions, floorAskAction{Label: label, Kind: "answer", Choice: choice.Label})
	}
	actions = append(actions, floorAskAction{Label: "Answer", Kind: "answer", Reply: true})
	return floorAsk{Title: title, Body: body, Actions: actions}
}

// floorNeedAsk is a need the item can no longer wait for (factory-queue
// decision 3): the bridge's own sentence names the need and says what the two
// choices are, so nothing is re-worded here.
func floorNeedAsk(d contract.FactoryDecision) floorAsk {
	title := floorRetargetAskTitle
	switch d.Kind {
	case "need_failed":
		title = floorNeedFailedTitle
	case "need_conflict":
		title = floorNeedConflictTitle
	}
	return floorAsk{
		Title: title,
		Body:  []string{strings.TrimSpace(d.Reason)},
		Actions: []floorAskAction{
			{Label: "Drop this need", Kind: "drop_need"},
			{Label: "Stop", Kind: "stop"},
		},
	}
}

// floorStopAsk is a stop card: the words for the stop, the bridge's own reason,
// and the actions the bridge says the item admits now (factory-manager D4).
func (m Model) floorStopAsk(item contract.FactoryItem, d contract.FactoryDecision, status *contract.FactoryItemStatus) floorAsk {
	cause := ""
	var served []string
	if status != nil {
		cause, served = status.Cause, status.Actions
	}
	// The last effect names the role and the step a stop happened in
	// (factory-legibility D2, D3), and the last worker is the one an
	// attestation names: all three refine the card's words.
	role, step := "", ""
	if n := len(item.Effects); n > 0 {
		role, step = item.Effects[n-1].WorkerRole, item.Effects[n-1].Kind
	}
	title, explanation := floorStopCopy(d.Kind, cause, role, step, floorWorkerIDOf(item))
	reason := strings.TrimSpace(d.Reason)
	var body []string
	if d.Kind == "delivery_decision" {
		// A delivery choice is the bridge's own sentence alone: what merged,
		// and that the run waits for the person.
		body = append(body, reason)
	} else {
		if explanation != "" {
			body = append(body, explanation)
		}
		if reason != "" {
			if explanation == "" {
				body = append(body, reason)
			} else {
				body = append(body, "The factory said: "+reason)
			}
		}
	}
	note := floorNextStepNote(status)
	actions := floorServedActions(d.Kind, served, note)
	if len(actions) == 0 {
		// A bridge that serves no actions — an older one, or a stop it holds no
		// status for — leaves the local choice, which reads the kind.
		actions = floorKindActions(item, d.Kind, note)
	}
	if len(actions) == 0 {
		return floorAsk{}
	}
	return floorAsk{Title: title, Body: body, Actions: actions}
}

// floorServedActions is the ask's actions from what the bridge says the item
// admits now (factory-manager D4), in its order and filtered to the kinds this
// panel sends: a card never offers a control the bridge would refuse, and this
// build leaves out the ones that need a form the terminal does not take — an
// adoption's reason, a route change, the stop that records a live runtime
// stopped (stop_worker). The attestation needs no form, so it is drawn.
func floorServedActions(kind string, served []string, note string) []floorAskAction {
	if len(served) == 0 {
		return nil
	}
	if kind == "delivery_decision" {
		// One kind, three answers: the bridge offers the capability and the
		// card names the choices (work_item_model.dart's delivery decision).
		for _, name := range served {
			if name == "delivery_choice" {
				return floorDeliveryActions()
			}
		}
		return nil
	}
	if kind == "recovery" && containsID(served, "stop_worker") {
		// The bridge offers the stop that records a live runtime stopped
		// because the bare attestation would be refused for one; the card
		// draws one of the two, never both (work_item_model.dart's
		// askActionsFromServed). This build does not draw the stop itself, so
		// the attestation is dropped rather than shown as a twin.
		served = withoutID(served, "recover")
	}
	card := floorCardKinds(kind)
	var out []floorAskAction
	for _, name := range served {
		if !containsID(card, name) {
			continue
		}
		if action, ok := floorActionOfKind(name, note); ok {
			out = append(out, action)
		}
	}
	return out
}

// floorCardKinds is the kinds one stop card draws (work_item_model.dart's
// _cardKinds): a recovery card its recovery answers, a delivery card its
// delivery answers, and every other card the controls that settle a stop.
func floorCardKinds(kind string) []string {
	switch kind {
	case "recovery":
		return []string{"reconcile", "recover", "stop_worker"}
	case "delivery_decision":
		return []string{"delivery_choice"}
	}
	return []string{"retry", "stop", "drop_need"}
}

// floorActionOfKind is one command kind as the card's action, in the Studio's
// words, or false for a kind this build does not send.
func floorActionOfKind(kind, note string) (floorAskAction, bool) {
	switch kind {
	case "retry":
		return floorAskAction{Label: "Retry", Kind: "retry", Note: note}, true
	case "stop":
		return floorAskAction{Label: "Stop", Kind: "stop"}, true
	case "reconcile":
		// One command, one name: the bridge serves a reconciliation for any
		// item holding a decision and words it "Check again on", so the card
		// says that too (work_item_model.dart's askActionsFromServed).
		return floorAskAction{Label: floorCheckAgainLabel, Kind: "reconcile"}, true
	case "recover":
		// The attestation is its own action with its own command: it says the
		// worker stopped, where a reconcile reads the item again.
		return floorAskAction{Label: floorWorkerStoppedLabel, Kind: "recover"}, true
	case "stop_worker":
		// The bridge offers this instead of the attestation while a runtime is
		// live, because the bare word would be refused: the factory ends the
		// runtime and records it stopped (web/bridge/factory_stop_worker.go).
		return floorAskAction{Label: floorStopWorkerLabel, Kind: "stop_worker"}, true
	case "drop_need":
		return floorAskAction{Label: "Drop this need", Kind: "drop_need"}, true
	case "complete":
		return floorAskAction{Label: floorCompleteLabel, Kind: "complete"}, true
	case "reopen":
		return floorAskAction{Label: "Reopen", Kind: "reopen"}, true
	case "merge_and_complete":
		return floorAskAction{Label: "Merge and complete", Kind: "merge_and_complete"}, true
	}
	return floorAskAction{}, false
}

// floorKindActions is the local choice, read from the decision's kind, for a
// bridge whose status serves no action list.
func floorKindActions(item contract.FactoryItem, kind, note string) []floorAskAction {
	switch kind {
	case "recovery":
		// The same two answers the card draws, the attestation only when the
		// item has a worker whose stop it could record.
		actions := []floorAskAction{{Label: floorCheckAgainLabel, Kind: "reconcile"}}
		if floorWorkerIDOf(item) != "" {
			actions = append(actions, floorAskAction{Label: floorWorkerStoppedLabel, Kind: "recover"})
		}
		return actions
	case "delivery_decision":
		return floorDeliveryActions()
	case "ci_wait":
		return nil
	}
	return []floorAskAction{{Label: "Retry", Kind: "retry", Note: note}}
}

// floorWorkerIDOf is the worker an attestation on item names, or "": the worker
// its last effect names while that effect is still dispatched or uncertain,
// and the item's last worker otherwise (work_item_model.dart's workerIDOf;
// web/bridge/factory_recovery.go's factoryAttestationWorker, factory-polish
// R4).
func floorWorkerIDOf(item contract.FactoryItem) string {
	if n := len(item.Effects); n > 0 {
		if last := item.Effects[n-1]; (last.Status == "dispatched" || last.Status == "uncertain") && last.Worker != nil {
			return last.Worker.AgentID
		}
	}
	if len(item.Workers) == 0 {
		return ""
	}
	return item.Workers[len(item.Workers)-1].AgentID
}

// floorDeliveryActions is what a continued run does next, in the order its card
// draws them (web/bridge/factory_controller.go).
func floorDeliveryActions() []floorAskAction {
	return []floorAskAction{
		{Label: "Finish here", Kind: "delivery_choice", Choice: "finish"},
		{Label: "Keep going in a new pull request", Kind: "delivery_choice", Choice: "new_pr"},
		{Label: "Hand over to a new item", Kind: "delivery_choice", Choice: "hand_over"},
	}
}

// floorRecoveryOf is what an item that woke up needing a recovery says: the last
// round's own words, and the one command its state takes.
func floorRecoveryOf(item contract.FactoryItem) floorAsk {
	body := ""
	if n := len(item.Rounds); n > 0 {
		if review := item.Rounds[n-1].Review; review != nil {
			body = strings.TrimSpace(review.Summary)
			if body == "" {
				body = strings.TrimSpace(review.Reason)
			}
		}
	}
	ask := floorAsk{
		Title:   floorRecoveryAskTitle,
		Actions: []floorAskAction{{Label: "Continue", Kind: "reconcile"}},
	}
	if body != "" {
		ask.Body = []string{body}
	}
	return ask
}

// floorFinishAsk is a ready item's finish ask (work_item_model.dart's
// completion ask): what is left to merge, and the three things a person can say
// about it.
func (m Model) floorFinishAsk(item contract.FactoryItem) floorAsk {
	title := floorCompleteAskTitle
	switch {
	case floorActiveMergeOf(item) != nil:
		title = floorMergingAskTitle
	case floorStoppedMergeWords(item) != "":
		title = floorMergeFailedTitle
	}
	var body []string
	if words := floorCompletionDetail(item); words != "" {
		body = append(body, words)
	}
	// A stacked item says which need merges first, as its row does: the merge
	// order is the bridge's, and the panel repeats what the row said.
	if need, ok := floorUnmergedNeedOfItem(item); ok {
		body = append(body, "Ready to merge after "+m.floorItemTitle(need))
	}
	return floorAsk{
		Title: title,
		Body:  body,
		Actions: []floorAskAction{
			{Label: floorCompleteLabel, Kind: "complete"},
			{Label: "Merge and complete", Kind: "merge_and_complete"},
			{Label: "Reopen", Kind: "reopen"},
		},
	}
}

// floorUnmergedNeedOfItem is the first need the item is stacked on that has not
// merged: the id of the branch it has to wait for before it can merge.
func floorUnmergedNeedOfItem(item contract.FactoryItem) (string, bool) {
	if item.Stack == nil {
		return "", false
	}
	for _, need := range item.Stack.Needs {
		if !need.Merged {
			return need.ItemID, true
		}
	}
	return "", false
}

// floorItemTitle is a work item's title from the host's list, quoted as it is
// written to read inside a sentence, or a phrase when the list does not hold
// it.
func (m Model) floorItemTitle(id string) string {
	for _, item := range m.state.Factory.Items {
		if item.ID != id {
			continue
		}
		if title := strings.TrimSpace(item.Title); title != "" {
			return floorQuoted(title)
		}
	}
	return "a need of this item"
}

// floorCompletionDetail is what a ready item has left, in the Studio's order:
// a merge in flight, a merge that failed, the completion's assessment, then the
// pull requests and checks themselves.
func floorCompletionDetail(item contract.FactoryItem) string {
	if merge := floorActiveMergeOf(item); merge != nil {
		return floorMergeWords(merge)
	}
	if words := floorStoppedMergeWords(item); words != "" {
		return words
	}
	if item.Completion != nil && item.Completion.Assessment != nil {
		if summary := strings.TrimSpace(item.Completion.Assessment.Summary); summary != "" {
			return summary
		}
	}
	var parts []string
	if n := len(item.PRs); n > 0 {
		noun := "pull requests"
		if n == 1 {
			noun = "pull request"
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, noun))
	}
	if n := floorChecksTotalOf(item); n > 0 {
		noun := "checks"
		if n == 1 {
			noun = "check"
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, noun))
	}
	return strings.Join(parts, " · ")
}

// floorMergeWords is a merge batch in one line: what it is merging, its
// strategy, and whether it completes the item after.
func floorMergeWords(batch *contract.FactoryMergeBatch) string {
	var numbers []string
	complete := false
	strategy := ""
	for i, step := range batch.Steps {
		numbers = append(numbers, fmt.Sprintf("#%d", step.Number))
		if i == 0 {
			strategy = strings.TrimSpace(step.Strategy)
		}
	}
	complete = batch.CompleteAfter
	target := "the pull request"
	if len(numbers) > 0 {
		target = strings.Join(numbers, ", ")
	}
	action := "Merging " + target
	if complete {
		action = "Merging " + target + " and completing"
	}
	if strategy == "" {
		return action + "…"
	}
	return action + " (" + strategy + ")…"
}

// floorActiveMergeOf is the merge batch the bridge is driving, or nil.
func floorActiveMergeOf(item contract.FactoryItem) *contract.FactoryMergeBatch {
	if item.Completion == nil || item.Completion.Batch == nil {
		return nil
	}
	if item.Completion.Batch.State != "active" {
		return nil
	}
	return item.Completion.Batch
}

// floorStoppedMergeWords is what a merge batch that did not land says, in the
// Studio's words, or "" when nothing stopped.
func floorStoppedMergeWords(item contract.FactoryItem) string {
	if item.Completion == nil || item.Completion.Batch == nil {
		return ""
	}
	batch := item.Completion.Batch
	if batch.State != "stopped" {
		return ""
	}
	for _, step := range batch.Steps {
		if step.State != "failed" && step.State != "uncertain" {
			continue
		}
		// The Studio's StoppedMerge.words: what happened to the pull request
		// and the bridge's own result, never a summary that drops it.
		head := fmt.Sprintf("The merge of #%d failed", step.Number)
		if step.State == "uncertain" {
			head = fmt.Sprintf("The merge of #%d may not have finished", step.Number)
		}
		if result := strings.TrimSpace(step.Result); result != "" {
			return head + ": " + result
		}
		return head
	}
	return ""
}

// floorChecksTotalOf is how many checks the item's latest round ran.
func floorChecksTotalOf(item contract.FactoryItem) int {
	if len(item.Rounds) == 0 {
		return 0
	}
	round := item.Rounds[len(item.Rounds)-1]
	if round.CI == nil {
		return 0
	}
	return len(round.CI.Checks)
}

// floorNextStepNote is what a retry continues into, as its action's note, or ""
// when the bridge named no step (factory-legibility D3).
func floorNextStepNote(status *contract.FactoryItemStatus) string {
	if status == nil {
		return ""
	}
	switch strings.TrimSpace(status.Next) {
	case "publish":
		return "Pushes the kept work, then waits for checks"
	case "implement":
		if status.NextRound > 0 {
			return fmt.Sprintf("Starts implementation round %d", status.NextRound)
		}
		return "Starts another implementation round"
	case "resume":
		return "Reopens the implementer's session"
	case "spawn":
		return "Starts a new worker"
	case "seed":
		return "Prepares the checkout"
	case "create_pr":
		return "Opens the pull request"
	case "park":
		return "Waits for checks"
	case "review":
		return "Starts the review"
	case "set_ready":
		return "Marks the pull request ready"
	case "set_draft":
		return "Returns the pull request to draft"
	case "restack":
		return "Moves the work onto its new base"
	case "update":
		return "Brings the work up to date with its target branch"
	}
	return ""
}

// floorStopCopy is the words for a stop, from its decision kind and the bridge's
// cause (factory-legibility D2, D3): a cause refines the kind where one kind
// covers more than one situation, and everything the table does not name keeps
// the plain stop title. role, step and agent are the last effect's worker role
// and kind and the last worker's id, which the Studio's stopCopyOf reads for the
// same three cases.
func floorStopCopy(kind, cause, role, step, agent string) (title, explanation string) {
	who := "the worker"
	if words := floorRoleWords(strings.TrimSpace(role)); words != "" {
		who = strings.ToLower(words)
	}
	switch cause {
	case "report_rejected":
		return "The worker's report couldn't be read",
			floorCapitalise(who) + " finished its turn, but its final report was rejected. Its work is kept in the checkout."
	case "worker_stopped":
		return floorWorkerStoppedTitle,
			"You said the previous worker stopped. Retry starts a fresh session on the same checkout."
	case "step_failed":
		// The step's own words name what failed, so the card says which step
		// rather than "a step" the person has to find (factory-legibility D3).
		words := floorStepWords(step)
		return floorCapitalise(words) + " failed", "The factory could not finish " + words + "."
	case "forge_retrying":
		return "The forge has been unreachable for a while",
			"The factory keeps trying and carries on by itself when the forge answers."
	case "forge_unreachable":
		return "The forge can't be reached",
			"The factory couldn't read the pull request or its checks."
	case "checks_blocked":
		return "The checks can't pass as they are",
			"A required check was cancelled, skipped or timed out, or needs approval on the forge."
	case "review_checkout_changed":
		// A review on an older checkout: the factory replaces it with a review
		// of the current head, so nothing asks the person to attest a stop
		// (factory stop recovery F2, R4).
		return floorStaleReviewTitle,
			"The Factory is replacing it with a review of the current head."
	case "outcome_unconfirmed":
		return floorUnconfirmedCopy(step, agent)
	}
	switch kind {
	case "ci_wait":
		return floorKeepWaitingTitle, "Required checks are still pending."
	case "conflict":
		return floorConflictStopTitle, "Its branch, base or head moved without the factory."
	case "exhausted":
		return floorExhaustedTitle, "Every allowed round finished without a clean review."
	case "no_progress":
		return floorNoProgressTitle, "The repair left the code exactly as the review saw it."
	case "repeated_failure":
		return floorRepeatedFailTitle, ""
	case "recovery":
		return floorUnconfirmedCopy(step, agent)
	case "delivery_decision":
		return floorDeliveryAskTitle, ""
	case "restack_conflict":
		return floorConflictAskTitle, ""
	}
	return floorFailedAskTitle, ""
}

// floorUnconfirmedCopy is what a recovery stop whose outcome the bridge could
// not confirm says: it names the step the effect ran, explains the safe
// check-again action, and keeps the warning not to attest that a worker
// stopped unless the person knows it is not running (factory stop recovery R4).
func floorUnconfirmedCopy(step, agent string) (title, explanation string) {
	// implement, describe and review are worker turns (factory stop recovery
	// R4): only those can leave a worker running.
	if step == "implement" || step == "describe" || step == "review" {
		name := strings.TrimSpace(agent)
		if name == "" {
			name = "the worker"
		}
		return "The factory can't confirm whether " + floorStepWords(step) + " finished",
			"It can't tell whether " + name + " is still running. Check again, and say it has stopped only if you know it isn't running."
	}
	words := floorStepWords(step)
	if words == "" || words == step {
		words = "a step"
	}
	return "The factory can't confirm whether " + words + " finished",
		"Check again to read whether it finished. No worker is involved, and retrying runs the step again."
}

// floorAskLines draws the ask: its title, its body and its actions on their
// number keys — the fleet's form of the Studio's AskCard (D5). While the answer
// input is open on this item, the actions yield to the field (task 2).
func (m Model) floorAskLines(ask floorAsk, inner int) []string {
	lines := []string{m.warn(cut(ask.Title, inner))}
	for _, para := range ask.Body {
		for _, ln := range wrapText(para, inner) {
			lines = append(lines, m.plain(ln))
		}
	}
	open := m.answerFor.item != ""
	if open {
		m.answerFor.field.SetWidth(clamp(inner-len("answer: ")-1, 8, floorAnswerWidth))
		lines = append(lines, m.plain("answer: ")+m.answerFor.field.View())
		return append(lines, "", m.mutedText("enter answer · esc close"), "")
	}
	for i, action := range ask.Actions {
		label := fmt.Sprintf("[%d] %s", i+1, action.Label)
		lines = append(lines, m.plain(cut(label, inner)))
		if action.Note != "" {
			for _, ln := range wrapText(action.Note, max(inner-4, 8)) {
				lines = append(lines, m.mutedText("    "+ln))
			}
		}
	}
	return append(lines, "")
}

// floorAnswerItem is the item whose question the answer input is open on.
func (m Model) floorAnswerItem() string { return m.answerFor.item }

// floorNowSection is what the item is doing now (factory-legibility D6), as the
// Studio's Now block draws it: the step it is on, what it continues into, how
// much plan work is left, work the worker holds that the pull request does not,
// and the worker itself. A row with nothing to say is left out.
func (m Model) floorNowSection(item contract.FactoryItem, status *contract.FactoryItemStatus, inner int) []string {
	rows := floorNowRows(item, status, m.now())
	if len(rows) == 0 {
		return nil
	}
	lines := []string{m.sectionHead("Now", inner)}
	for _, row := range rows {
		lines = append(lines, m.detailValueLines(row[0], row[1], inner)...)
	}
	return append(lines, "")
}

// floorNowRows is the Now block's rows, in the Studio's order.
func floorNowRows(item contract.FactoryItem, status *contract.FactoryItemStatus, now time.Time) [][2]string {
	var rows [][2]string
	if n := len(item.Effects); n > 0 {
		effect := item.Effects[n-1]
		value := floorEffectStateWords(effect.Status)
		if age := floorAgeWords(effect.CreatedAt, now); age != "" {
			value += " · " + age
		}
		rows = append(rows, [2]string{"step", floorCapitalise(floorStepWords(effect.Kind)) + " · " + value})
	}
	if item.Decision != nil {
		rows = append(rows, [2]string{"next", "Nothing until you answer"})
	} else if status != nil && strings.TrimSpace(status.Next) != "" {
		if note := floorNextStepNote(status); note != "" {
			rows = append(rows, [2]string{"next", note})
		}
	}
	if status != nil && status.Continuing > 0 {
		noun := "items"
		if status.Continuing == 1 {
			noun = "item"
		}
		rows = append(rows, [2]string{"continuing", fmt.Sprintf("%d %s left", status.Continuing, noun)})
	}
	if status != nil && status.UnpushedKnown && status.Unpushed > 0 {
		noun := "commits"
		if status.Unpushed == 1 {
			noun = "commit"
		}
		rows = append(rows, [2]string{"unpushed", fmt.Sprintf("%d %s on the worker, not on the pull request", status.Unpushed, noun)})
	}
	if status != nil && status.Worker != nil {
		value := floorWorkerStateWords(status.Worker.State)
		if role := floorRoleWords(status.Worker.Role); role != "" {
			value = role + " · " + value
		}
		rows = append(rows, [2]string{"worker", value})
	}
	return rows
}

// floorEffectStateWords is an effect's status in the words a person reads.
func floorEffectStateWords(status string) string {
	switch status {
	case "prepared":
		return "queued"
	case "dispatched":
		return "running"
	case "completed":
		return "done"
	case "uncertain":
		return "outcome unknown"
	}
	return status
}

// floorWorkerStateWords is a worker's state as the Now block writes it.
func floorWorkerStateWords(state string) string {
	switch state {
	case "live":
		return "runtime up"
	case "parked":
		return "parked"
	case "stopped":
		return "not running"
	}
	return state
}

// floorRoleWords is a worker role in the design system's words.
func floorRoleWords(role string) string {
	switch role {
	case "planner":
		return "The planner"
	case "implementer":
		return "The implementer"
	case "reviewer":
		return "The reviewer"
	}
	if role == "" {
		return ""
	}
	return "The " + strings.ToLower(role)
}

// floorStepWords is a step kind's words inside a sentence
// (factory-legibility D3).
func floorStepWords(kind string) string {
	switch kind {
	case "publish":
		return "publishing the work"
	case "implement":
		return "the implementation"
	case "resume":
		return "reopening the implementer"
	case "spawn":
		return "starting a worker"
	case "seed":
		return "preparing the checkout"
	case "create_pr":
		return "opening the pull request"
	case "park":
		return "parking the worker"
	case "review":
		return "the review"
	case "describe":
		return "the description"
	case "set_ready":
		return "marking the pull request ready"
	case "set_draft":
		return "returning the pull request to draft"
	case "restack":
		return "moving the work onto its new base"
	case "update":
		return "bringing the work up to date with its target branch"
	case "stack":
		return "making the base"
	}
	return kind
}

// floorCapitalise capitalises the first letter, for the start of a sentence.
func floorCapitalise(words string) string {
	if words == "" {
		return words
	}
	runes := []rune(words)
	return strings.ToUpper(string(runes[0])) + string(runes[1:])
}

// floorAgeWords is a relative age as the design system words one: "now", "45m",
// "8h 23m", "2d".
func floorAgeWords(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	d := now.Sub(at)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		hours := int(d / time.Hour)
		minutes := int(d/time.Minute) % 60
		if minutes == 0 {
			return fmt.Sprintf("%dh", hours)
		}
		return fmt.Sprintf("%dh %dm", hours, minutes)
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

// floorStageSection is where the item is, as the Studio draws it: the five-cell
// strip and the stage it reached.
func (m Model) floorStageSection(stage floorStage, inner int) []string {
	return []string{
		m.sectionHead("Stage", inner),
		padTo(m.floorStrip(stage)+" "+m.plain(stage.title()), inner),
		"",
	}
}

// floorPRSection is the pull request as a fact: its number, its state and how
// far its checks have got (D5).
func (m Model) floorPRSection(item contract.FactoryItem, inner int) []string {
	if len(item.PRs) == 0 {
		return nil
	}
	pr := item.PRs[0]
	next := 1
	for i := 1; i < len(item.PRs); i++ {
		// The newest delivery is the one the person reads.
		if item.PRs[i].Number > item.PRs[next-1].Number {
			next = i + 1
		}
	}
	pr = item.PRs[next-1]
	lines := []string{m.sectionHead("Pull request", inner)}
	state := pr.State
	if state == "" {
		state = "open"
	}
	if pr.Draft && state == "open" {
		state = "draft"
	}
	lines = append(lines, padTo(m.plain(cut(fmt.Sprintf("#%d %s", pr.Number, state), inner)), inner))
	if words := floorChecksWordsOf(item); words != "" {
		lines = append(lines, padTo(m.plain(cut(words, inner)), inner))
	}
	return append(lines, "")
}

// floorChecksWordsOf is how far the latest round's checks have got, as the Now
// block words them, or "" when the item has run no round with checks.
func floorChecksWordsOf(item contract.FactoryItem) string {
	if len(item.Rounds) == 0 {
		return ""
	}
	round := item.Rounds[len(item.Rounds)-1]
	if round.CI == nil || len(round.CI.Checks) == 0 {
		return ""
	}
	total, passed, failed := 0, 0, 0
	for _, check := range round.CI.Checks {
		total++
		switch floorCheckStateOf(check) {
		case "passed":
			passed++
		case "failed":
			failed++
		}
	}
	noun := "checks"
	if total == 1 {
		noun = "check"
	}
	words := fmt.Sprintf("%d of %d %s passed", passed, total, noun)
	if failed > 0 {
		words += fmt.Sprintf(" · %d failed", failed)
	}
	return words
}

// floorHistorySection is the item's journal, newest first: the last ten entries
// with their times (plan 3, task 1).
func (m Model) floorHistorySection(item contract.FactoryItem, inner, room int) []string {
	if len(item.History) == 0 {
		return nil
	}
	limit := min(len(item.History), floorHistoryRows)
	// The panel keeps a row for the header, and one more so the section is not
	// drawn with nothing under it.
	if room < 2 {
		return nil
	}
	limit = min(limit, room-1)
	lines := []string{m.sectionHead("History", inner)}
	for i := 0; i < limit; i++ {
		event := item.History[len(item.History)-1-i]
		lines = append(lines, padTo(m.plain(cut(floorHistoryLine(event), inner)), inner))
	}
	return lines
}

// floorHistoryLine is one journal entry: its time and what the bridge wrote of
// it, in the bridge's own words.
func floorHistoryLine(event contract.FactoryEvent) string {
	stamp := "–"
	if !event.At.IsZero() {
		stamp = event.At.UTC().Format("15:04")
	}
	text := strings.TrimSpace(event.Message)
	if text == "" {
		text = strings.TrimSpace(event.Kind)
	}
	return stamp + "  " + text
}

// sectionHead is a section's heading, muted like every other unselectable line.
func (m Model) sectionHead(title string, inner int) string {
	return padTo(m.mutedText(cut(title, inner)), inner)
}

// detailValueLines is one key/value row of the detail, wrapped to the panel with
// its continuations indented under the value.
func (m Model) detailValueLines(label, value string, inner int) []string {
	lines := wrapText(value, max(inner-labelWidth, 8))
	if len(lines) == 0 {
		return []string{m.kv(label, "")}
	}
	out := make([]string, 0, len(lines))
	out = append(out, m.kv(label, lines[0]))
	for _, ln := range lines[1:] {
		out = append(out, strings.Repeat(" ", labelWidth)+m.plain(ln))
	}
	return out
}

// mutedText is text in the muted colour, dimmed further while the fleet is
// disconnected like every other value.
func (m Model) mutedText(s string) string {
	if m.dimmed {
		return m.plain(s)
	}
	return lipgloss.NewStyle().Foreground(m.th.FGMuted).Render(s)
}
