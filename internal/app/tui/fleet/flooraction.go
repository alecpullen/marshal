package fleet

// flooraction.go is what the Floor's item panel does (Floor plan 3, task 2):
// the ask's actions on their number keys, the confirmation a changing action
// asks for, the fleet's answer input for a question, and the bridge's own
// refusal in the status line.
//
// Every action is one item command through plan 1's seam. The bridge applies
// every rule — the merge order of a stacked item included — and its refusal is
// shown in its own words: the TUI checks nothing the bridge checks (D2).

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/app/tui/textfield"
	"marshal/web/bridge/contract"
)

// floorConfirmation is one ask action waiting for its second press: an action
// that changes something asks first, in the status line, as the fleet's merge
// and discard do.
//
// It is keyed on the action's own identity — the item, the version the ask was
// read at, the command kind, the choice and the label — rather than on its
// index. The ask is re-derived from the item and the bridge's served actions on
// every read, so a poll that reshapes it between the two presses must not let
// the second press send whatever now sits at that index: an action whose
// identity has moved is a new request, and says so again.
type floorConfirmation struct {
	item    string
	version uint64
	kind    string
	choice  string
	label   string
}

// floorConfirmationOf is the confirmation an action on an item would arm.
func floorConfirmationOf(item contract.FactoryItem, action floorAskAction) floorConfirmation {
	return floorConfirmation{
		item:    item.ID,
		version: item.Version,
		kind:    action.Kind,
		choice:  action.Choice,
		label:   action.Label,
	}
}

// floorAnswer is the fleet's answer input open on an item's question: the item
// and the decision it answers, and the field the person types in.
type floorAnswer struct {
	item     string
	decision string
	field    textfield.Model
}

// floorCommandDoneMsg is one item command's answer: the item, the action's
// label, and the bridge's own sentence when it refused.
type floorCommandDoneMsg struct {
	item  string
	label string
	kind  string
	err   error
	seq   uint64
}

// floorAskActionCount is how many actions the selected item's ask offers, or 0
// when it asks nothing: the footer names the number keys' range from it.
func (m Model) floorAskActionCount() int {
	row, ok := m.selectedFloorRow()
	if !ok {
		return 0
	}
	ask, ok := m.floorAskFor(row)
	if !ok {
		return 0
	}
	return len(ask.Actions)
}

// floorActionKeysHint is the footer's hint for the ask's action keys: the range
// the ask's actions are on.
func floorActionKeysHint(n int) string {
	if n == 1 {
		return "1 act"
	}
	return fmt.Sprintf("1-%d act", n)
}

// floorActionKey runs the ask action on its number key (plan 3, task 2). The
// first press of an action that changes something asks for its confirmation;
// the second sends it. A reply opens the answer input instead, because typing
// the words is already deliberate.
func (m Model) floorActionKey(n int) (tea.Model, tea.Cmd) {
	row, ok := m.selectedFloorRow()
	if !ok {
		return m, nil
	}
	ask, ok := m.floorAskFor(row)
	if !ok || n < 1 || n > len(ask.Actions) {
		return m, nil
	}
	action := ask.Actions[n-1]
	item, _ := m.floorDetailItem(row)
	if action.Reply {
		return m.openFloorAnswer(item, ask)
	}
	if action.Kind == "" {
		return m, nil
	}
	if armed, want := m.confirm, floorConfirmationOf(item, action); armed != want {
		// The first press, and any press whose action is not the one armed:
		// the ask moved under it, so the status line names the action it now
		// asks about rather than sending what sits at that number.
		m.confirm = want
		m.setStatus(fmt.Sprintf("press %d again to %s", n, strings.ToLower(action.Label)))
		return m, nil
	}
	m.confirm = floorConfirmation{}
	if m.refusedWhileDown() {
		return m, nil
	}
	return m, m.floorCommandCmd(item, action, action.Choice)
}

// openFloorAnswer opens the fleet's answer input on the item's question, with
// the worker's recommended choice already in it when the ask named one.
func (m Model) openFloorAnswer(item contract.FactoryItem, ask floorAsk) (tea.Model, tea.Cmd) {
	if m.refusedWhileDown() {
		return m, nil
	}
	field := textfield.New()
	field.Prompt = ""
	field.SetWidth(floorAnswerWidth)
	if choice := floorRecommendedChoice(item); choice != "" {
		// The recommended choice is preselected rather than submitted: the
		// person reads it and presses enter, which is the same two steps the
		// Studio's card asks for.
		field.SetValue(choice)
		field.CursorEnd()
	}
	field.Focus()
	m.answerFor = floorAnswer{item: item.ID, decision: floorDecisionIDOf(item), field: field}
	return m, nil
}

// floorAnswerWidth is the typed answer's field width in cells.
const floorAnswerWidth = 40

// floorRecommendedChoice is the label of the question's recommended choice, or
// "" when it named none.
func floorRecommendedChoice(item contract.FactoryItem) string {
	if item.Decision == nil {
		return ""
	}
	for _, choice := range item.Decision.Choices {
		if choice.Recommended {
			return choice.Label
		}
	}
	return ""
}

// floorAnswerKey applies one key while the answer input is open: enter sends it,
// esc closes it, and every other key goes to the field, so a typed answer can
// carry any letter.
func (m Model) floorAnswerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.Code {
	case tea.KeyEsc:
		m.answerFor = floorAnswer{}
		return m, nil
	case tea.KeyEnter:
		answer := strings.TrimSpace(m.answerFor.field.Value())
		item, decision := m.answerFor.item, m.answerFor.decision
		m.answerFor = floorAnswer{}
		if answer == "" {
			return m, nil
		}
		if m.refusedWhileDown() {
			return m, nil
		}
		action := floorAskAction{Label: "Answer", Kind: "answer"}
		row, ok := m.selectedFloorRow()
		if !ok || row.Order.Item.ID != item {
			return m, nil
		}
		full, _ := m.floorDetailItem(row)
		return m, m.floorCommandCmdFor(full, action, answer, decision)
	}
	field, cmd := m.answerFor.field.Update(msg)
	m.answerFor.field = field
	return m, cmd
}

// floorCommandCmd sends one action's command through the seam, bounded by
// actionTimeout.
func (m Model) floorCommandCmd(item contract.FactoryItem, action floorAskAction, answer string) tea.Cmd {
	return m.floorCommandCmdFor(item, action, answer, floorDecisionIDOf(item))
}

// floorCommandCmdFor is floorCommandCmd for an answer whose decision was read
// when the input opened, so a poll that moved the item cannot change what the
// words answer.
func (m Model) floorCommandCmdFor(item contract.FactoryItem, action floorAskAction, answer, decision string) tea.Cmd {
	cmd := floorCommandOf(item, action, answer, decision)
	if cmd == nil {
		// An action this build cannot put together a command for sends nothing
		// and says so, rather than sending a command the bridge would refuse
		// for a field the person never saw.
		m.setStatus("this panel cannot send that action")
		return nil
	}
	f, id, label, kind := m.fleet, item.ID, action.Label, action.Kind
	seq := m.nextActionSeq()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), actionTimeout)
		defer cancel()
		_, err := f.FactoryCommand(ctx, id, *cmd)
		return floorCommandDoneMsg{item: id, label: label, kind: kind, err: err, seq: seq}
	}
}

// floorCommandOf is the command one action sends, or nil when the item does not
// carry what the kind needs. The version and the decision are the item's own,
// read at the moment the key was pressed.
func floorCommandOf(item contract.FactoryItem, action floorAskAction, answer, decision string) *contract.FactoryCommand {
	cmd := &contract.FactoryCommand{Kind: action.Kind, ExpectedVersion: item.Version}
	switch action.Kind {
	case "approve":
		// An approval sends nothing else: no expected checks and no
		// acknowledgement of its own. A draft with neither is the bridge's to
		// refuse, and its sentence points at the Studio to set them.
	case "answer":
		if decision == "" {
			return nil
		}
		cmd.DecisionID, cmd.Answer = decision, answer
	case "retry":
		cmd.DecisionID = decision
		cmd.Reason = "Retried from the Floor"
	case "stop":
		cmd.Reason = "Stopped from the Floor"
	case "reconcile":
		// The fleet's own words for a reconcile, as the Studio's is: the bridge
		// reads what happened rather than trusting the record.
		cmd.Reason = "Continue"
	case "recover":
		// The attestation: a person's word that the worker whose turn or step
		// is unconfirmed stopped. The bridge checks that the reason names that
		// worker, so it is written from the item's own record: the worker the
		// unconfirmed effect names, otherwise the last one
		// (web/bridge/factory_recovery.go's factoryAttestationWorker).
		worker := floorWorkerIDOf(item)
		if worker == "" {
			return nil
		}
		cmd.ConfirmPreviousWorkerStopped = true
		cmd.Reason = "The worker " + worker + " has stopped"
	case "stop_worker":
		// Stopping the runtime answers the recovery decision the card showed,
		// so the command names it; the bridge writes the reason it records.
		if decision == "" {
			return nil
		}
		cmd.DecisionID = decision
		cmd.Reason = "Stopped from the Floor"
	case "drop_need":
		need := floorNeedIDOf(item)
		if need == "" {
			return nil
		}
		cmd.Queue = &contract.FactoryQueueCommand{ItemID: need}
	case "delivery_choice":
		if decision == "" || action.Choice == "" {
			return nil
		}
		cmd.DecisionID = decision
		cmd.Delivery = &contract.FactoryDeliveryChoice{Choice: action.Choice}
	case "merge_and_complete":
		target, ok := floorMergeTargetOf(item)
		if !ok {
			return nil
		}
		cmd.Completion = &contract.FactoryCompletionCommand{
			PRs:           []contract.FactoryCompletionPR{target},
			Strategy:      "squash",
			CompleteAfter: true,
		}
	case "complete", "reopen":
	default:
		return nil
	}
	return cmd
}

// floorDecisionIDOf is the decision the item holds now, or "".
func floorDecisionIDOf(item contract.FactoryItem) string {
	if item.Decision == nil {
		return ""
	}
	return item.Decision.ID
}

// floorNeedIDOf is the need a need-decision is about: the structured field the
// bridge serves, else the last need the item still lists unmerged.
func floorNeedIDOf(item contract.FactoryItem) string {
	if item.Decision != nil && strings.TrimSpace(item.Decision.NeedID) != "" {
		return item.Decision.NeedID
	}
	for i := len(item.Needs) - 1; i >= 0; i-- {
		if strings.TrimSpace(item.Needs[i]) != "" {
			return item.Needs[i]
		}
	}
	return ""
}

// floorMergeTargetOf is the reviewed pull request the item's own record names
// (F6 decision 5): the identity the person was shown, never one this panel
// assembled.
func floorMergeTargetOf(item contract.FactoryItem) (contract.FactoryCompletionPR, bool) {
	for i := len(item.PRs) - 1; i >= 0; i-- {
		pr := item.PRs[i]
		if pr.State == "merged" || pr.State == "closed" {
			continue
		}
		identity := pr.ForgeID
		if identity == "" {
			identity = pr.NodeID
		}
		if identity == "" || pr.HeadSHA == "" {
			continue
		}
		return contract.FactoryCompletionPR{
			RepoID:  item.RepoID,
			Number:  pr.Number,
			NodeID:  pr.NodeID,
			ForgeID: pr.ForgeID,
			HeadSHA: pr.HeadSHA,
			BaseRef: pr.BaseRef,
		}, true
	}
	return contract.FactoryCompletionPR{}, false
}

// floorCommandDone applies one command's answer: a success clears the status
// line and reads the item again at once, and a refusal keeps the bridge's own
// sentence in the status line until the next key (plan 3, task 2), with the
// item read again because a refusal usually means this panel had moved on.
func (m Model) floorCommandDone(msg floorCommandDoneMsg) (tea.Model, tea.Cmd) {
	if m.staleAction(msg.seq) {
		return m, nil
	}
	// Whatever the answer, the record the panel drew the action from is read
	// again: plan 1's immediate poll moves the list, and this moves the panel.
	m.detail.stale = true
	if msg.err == nil {
		m.status = statusLine{}
		return m, m.syncFloorDetail()
	}
	text := msg.err.Error()
	if msg.kind == "approve" && floorMentionsChecks(msg.err) {
		// The one refusal the panel can point somewhere: a draft no check list
		// and no acknowledgement is the Studio's to fix, because this build
		// edits neither.
		text += " — set the expected checks in the Studio"
	}
	m.setStatusSticky(msg.label + " refused: " + text)
	m.addEvent(msg.label + " on " + msg.item + " refused: " + msg.err.Error())
	return m, m.syncFloorDetail()
}

// floorMentionsChecks reports whether a refusal is the bridge asking for
// expected checks.
func floorMentionsChecks(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "check") && (strings.Contains(text, "expected") || strings.Contains(text, "acknowledge"))
}
