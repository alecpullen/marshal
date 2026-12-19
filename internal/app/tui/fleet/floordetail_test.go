package fleet

// The Floor item panel's tests (Floor plan 3, task 3): a golden-text frame for
// each kind of item the Studio's modal draws differently — a question, a stop
// card with a retry, a ready item's finish ask, a stacked ready item and a
// draft — and the actions, against the fake fleet.

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"marshal/internal/acpclient"
	"marshal/web/bridge/contract"
)

// floorItemCase is one item the panel is drawn over: the list's summary, the
// record the panel reads in full, and the status the bridge derived for it.
type floorItemCase struct {
	name string
	item contract.FactoryItemSummary
	full contract.FactoryItem
	// status is what the bridge said about the item; its zero value is a status
	// the bridge served nothing for.
	status contract.FactoryItemStatus
	// others are the list's other items, which a need is named from.
	others []contract.FactoryItemSummary
}

// floorItemModel builds a Floor screen with one item selected, its full record
// read, and the item panel zoomed over the whole width (D5) so the golden pins
// the panel itself.
func floorItemModel(t *testing.T, c floorItemCase, width, height int) (Model, *fakeFleet) {
	t.Helper()
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TERM", "xterm-256color")

	f := newFakeFleet()
	state := fleetSceneState()
	state.Factory = acpclient.FactoryState{
		Loaded:   true,
		Items:    append([]contract.FactoryItemSummary{c.item}, c.others...),
		Statuses: map[string]contract.FactoryItemStatus{c.item.ID: c.status},
	}
	f.state = state
	f.factoryItemByID = map[string]acpclient.FactoryItemView{c.item.ID: {Item: c.full}}
	m := New(f, WithNow(func() time.Time { return fleetNow }))
	m = deliver(t, m)
	m, _ = press(t, m, tea.KeyPressMsg{Code: 'F', Text: "F"})
	m.floorSelected = c.item.ID
	m.reconcileFloor()
	m = readFloorItem(t, m)
	m.focus = focusRight
	m.zoom = true
	next, _ := m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return next.(Model), f
}

// floorAskedHistory is the journal every case carries, so the panel's History
// section is drawn from something.
func floorAskedHistory() []contract.FactoryEvent {
	at := func(d time.Duration) time.Time { return fleetNow.Add(-d) }
	return []contract.FactoryEvent{
		{At: at(6 * time.Hour), Kind: "created", Message: "Draft created"},
		{At: at(5 * time.Hour), Kind: "approved", Message: "Approved and queued"},
		{At: at(2 * time.Hour), Kind: "effect_completed", Message: "publish"},
	}
}

// floorQuestionCase is a worker's question: two choices, one recommended, and
// the free reply after them (factory-question-choices C6).
func floorQuestionCase() floorItemCase {
	item := contract.FactoryItemSummary{
		ID:        "item-question",
		Title:     "Choose the queue layout",
		State:     "needs_input",
		Stage:     "implement",
		Version:   7,
		CreatedAt: fleetNow.Add(-8 * time.Hour),
		UpdatedAt: fleetNow.Add(-2 * time.Hour),
		History:   floorAskedHistory(),
	}
	full := floorItemOfSummary(item)
	full.Decision = &contract.FactoryDecision{
		ID:       "dec-question",
		Kind:     "question",
		Question: "Which layout should the queue use?",
		Reason:   "The plan names two and the worker cannot pick.",
		Choices: []contract.FactoryChoice{
			{Label: "A grouped list", Detail: "One heading per group", Recommended: true},
			{Label: "A flat list"},
		},
		CreatedAt: fleetNow.Add(-3 * time.Hour),
	}
	return floorItemCase{
		name: "floor-item-question",
		item: item,
		full: full,
		status: contract.FactoryItemStatus{
			ItemID:       item.ID,
			WaitingOn:    contract.FactoryWaitingPerson,
			WaitingSince: fleetNow.Add(-3 * time.Hour),
			ObservedAt:   fleetNow,
		},
	}
}

// floorStopCase is a stop card with a retry: the rounds are spent, and the
// bridge admits a retry and a stop.
func floorStopCase() floorItemCase {
	item := contract.FactoryItemSummary{
		ID:        "item-stop",
		Title:     "Land the queue view",
		State:     "needs_input",
		Stage:     "implement",
		Version:   12,
		CreatedAt: fleetNow.Add(-10 * time.Hour),
		UpdatedAt: fleetNow.Add(-90 * time.Minute),
		History:   floorAskedHistory(),
	}
	full := floorItemOfSummary(item)
	full.Decision = &contract.FactoryDecision{
		ID:        "dec-stop",
		Kind:      "exhausted",
		Reason:    "Rounds 1 and 2 both ended on a blocking finding in the queue view.",
		CreatedAt: fleetNow.Add(-90 * time.Minute),
	}
	full.Effects = []contract.FactoryEffect{{
		ID: "effect-9", Kind: "implement", Status: "completed",
		WorkerRole: "implementer", CreatedAt: fleetNow.Add(-100 * time.Minute),
	}}
	return floorItemCase{
		name: "floor-item-stop",
		item: item,
		full: full,
		status: contract.FactoryItemStatus{
			ItemID:       item.ID,
			WaitingOn:    contract.FactoryWaitingPerson,
			WaitingSince: fleetNow.Add(-90 * time.Minute),
			Next:         "implement",
			NextRound:    3,
			Actions:      []string{"retry", "stop"},
			ObservedAt:   fleetNow,
		},
	}
}

// floorReadyCase is a ready item: its finish ask, its Now, and its pull
// request's checks.
func floorReadyCase() floorItemCase {
	item := contract.FactoryItemSummary{
		ID:        "item-ready",
		Title:     "Merge the queue view",
		State:     "ready",
		Stage:     "ready",
		Version:   21,
		CreatedAt: fleetNow.Add(-30 * time.Hour),
		UpdatedAt: fleetNow.Add(-40 * time.Minute),
		PRs: []contract.FactoryPR{{
			Number:  412,
			State:   "open",
			NodeID:  "node-412",
			HeadRef: "factory/item-ready",
			BaseRef: "main",
			HeadSHA: "head-412",
		}},
		History: floorAskedHistory(),
	}
	full := floorItemOfSummary(item)
	full.Effects = []contract.FactoryEffect{{
		ID: "effect-12", Kind: "publish", Status: "completed",
		WorkerRole: "implementer", CreatedAt: fleetNow.Add(-40 * time.Minute),
	}}
	full.Rounds = []contract.FactoryRound{{
		Number: 2,
		CI: &contract.FactoryCI{Checks: []contract.FactoryCheck{
			{Key: contract.FactoryCheckKey{Name: "build"}, Conclusion: "success"},
			{Key: contract.FactoryCheckKey{Name: "unit"}, Conclusion: "success"},
			{Key: contract.FactoryCheckKey{Name: "lint"}, Status: "in_progress"},
		}},
	}}
	return floorItemCase{
		name: "floor-item-ready",
		item: item,
		full: full,
		status: contract.FactoryItemStatus{
			ItemID:        item.ID,
			WaitingOn:     contract.FactoryWaitingPerson,
			WaitingSince:  fleetNow.Add(-45 * time.Minute),
			Next:          "set_ready",
			Worker:        &contract.FactoryWorkerStatus{AgentID: "agent-1", Role: "implementer", State: "parked"},
			Unpushed:      1,
			UnpushedKnown: true,
			ObservedAt:    fleetNow,
		},
	}
}

// floorStackedCase is a ready item whose merge waits on a need that has not
// merged: the finish ask says which need merges first.
func floorStackedCase() floorItemCase {
	base := contract.FactoryItemSummary{
		ID:    "item-base",
		Title: "Draw the queue view",
		State: "ready",
		Stage: "ready",
	}
	item := contract.FactoryItemSummary{
		ID:        "item-stacked",
		Title:     "Land the queue view",
		State:     "ready",
		Stage:     "ready",
		Version:   18,
		CreatedAt: fleetNow.Add(-20 * time.Hour),
		UpdatedAt: fleetNow.Add(-20 * time.Minute),
		PRs: []contract.FactoryPR{{
			Number: 413, State: "open", NodeID: "node-413",
			HeadRef: "factory/item-stacked", BaseRef: "factory/item-base", HeadSHA: "head-413",
		}},
		Stack:   &contract.FactoryStack{Needs: []contract.FactoryStackNeed{{ItemID: base.ID}}},
		History: floorAskedHistory(),
	}
	full := floorItemOfSummary(item)
	return floorItemCase{
		name:   "floor-item-stacked",
		item:   item,
		full:   full,
		others: []contract.FactoryItemSummary{base},
		status: contract.FactoryItemStatus{
			ItemID:       item.ID,
			WaitingOn:    contract.FactoryWaitingPerson,
			WaitingSince: fleetNow.Add(-20 * time.Minute),
			ObservedAt:   fleetNow,
		},
	}
}

// floorDraftCase is a draft: its approval ask carries the plan's own summary.
func floorDraftCase() floorItemCase {
	item := contract.FactoryItemSummary{
		ID:        "item-draft",
		Title:     "Draft the queue view",
		State:     "draft",
		Stage:     "plan",
		Version:   3,
		CreatedAt: fleetNow.Add(-2 * time.Hour),
		UpdatedAt: fleetNow.Add(-2 * time.Hour),
		History:   floorAskedHistory(),
	}
	full := floorItemOfSummary(item)
	full.Draft.Plan = "## Task 1\n\nDraw the queue view.\n\n## Task 2\n\nLand it.\n"
	return floorItemCase{
		name: "floor-item-draft",
		item: item,
		full: full,
		status: contract.FactoryItemStatus{
			ItemID:       item.ID,
			WaitingOn:    contract.FactoryWaitingPerson,
			WaitingSince: fleetNow.Add(-2 * time.Hour),
			ObservedAt:   fleetNow,
		},
	}
}

// floorItemCases is the five kinds the plan asks to pin.
func floorItemCases() []floorItemCase {
	return []floorItemCase{
		floorQuestionCase(),
		floorStopCase(),
		floorReadyCase(),
		floorStackedCase(),
		floorDraftCase(),
	}
}

// TestTheItemPanelMatchesItsGoldens pins the panel for each kind of item, at a
// wide frame, and checks that none of them overflows its terminal.
func TestTheItemPanelMatchesItsGoldens(t *testing.T) {
	const width, height = 100, 40
	for _, c := range floorItemCases() {
		t.Run(c.name, func(t *testing.T) {
			once, _ := floorItemModel(t, c, width, height)
			got := once.View().Content
			twice, _ := floorItemModel(t, c, width, height)
			second := twice.View().Content
			if got != second {
				t.Fatalf("frame %s is not deterministic", c.name)
			}
			for i, line := range strings.Split(got, "\n") {
				if n := ansi.StringWidth(line); n > width {
					t.Errorf("line %d is %d cells, wider than the terminal's %d: %q", i+1, n, width, ansi.Strip(line))
				}
			}
			checkGolden(t, c.name, got)
		})
	}
}

// pressKey presses one printable key.
func pressKey(t *testing.T, m Model, key string) (Model, tea.Cmd) {
	t.Helper()
	return press(t, m, tea.KeyPressMsg{Code: rune(key[0]), Text: key})
}

// TestTheAskActionsAreNumbered pins task 2: the ask's actions sit on their
// number keys, the first press asks for a confirmation, and the second sends
// the command with the item's own kind and version.
func TestTheAskActionsAreNumbered(t *testing.T) {
	m, f := floorItemModel(t, floorDraftCase(), 100, 40)

	m, cmd := pressKey(t, m, "1")
	if cmd != nil || len(f.factoryCommands) != 0 {
		t.Fatalf("the first press sent a command; a changing action asks first")
	}
	if status := m.statusText(); !strings.Contains(status, "press 1 again") {
		t.Errorf("the confirmation is not in the status line: %q", status)
	}

	m, cmd = pressKey(t, m, "1")
	m = runCmd(t, m, cmd)
	if len(f.factoryCommands) != 1 {
		t.Fatalf("the second press sent %d commands, want 1", len(f.factoryCommands))
	}
	call := f.factoryCommands[0]
	if call.id != "item-draft" {
		t.Errorf("the command named item %q, want item-draft", call.id)
	}
	if call.cmd.Kind != "approve" {
		t.Errorf("the command kind is %q, want approve", call.cmd.Kind)
	}
	if call.cmd.ExpectedVersion != 3 {
		t.Errorf("the command carries version %d, want the item's 3", call.cmd.ExpectedVersion)
	}
	if call.cmd.Completion != nil || call.cmd.ConfirmPreviousWorkerStopped {
		t.Errorf("an approval carried more than its own decision: %+v", call.cmd)
	}
}

// TestAQuestionChoiceAnswersWithItsLabel pins the choice actions: pressing one
// answers the decision with that choice's label, through the same command the
// free reply uses.
func TestAQuestionChoiceAnswersWithItsLabel(t *testing.T) {
	m, f := floorItemModel(t, floorQuestionCase(), 100, 40)

	m, _ = pressKey(t, m, "1")
	m, cmd := pressKey(t, m, "1")
	m = runCmd(t, m, cmd)
	if len(f.factoryCommands) != 1 {
		t.Fatalf("the choice sent %d commands, want 1", len(f.factoryCommands))
	}
	sent := f.factoryCommands[0].cmd
	if sent.Kind != "answer" || sent.Answer != "A grouped list" {
		t.Errorf("the choice sent kind %q answer %q, want answer/A grouped list", sent.Kind, sent.Answer)
	}
	if sent.DecisionID != "dec-question" {
		t.Errorf("the answer names decision %q, want dec-question", sent.DecisionID)
	}
	if sent.ExpectedVersion != 7 {
		t.Errorf("the answer carries version %d, want 7", sent.ExpectedVersion)
	}
}

// TestTheAnswerInputPreselectsTheRecommendedChoice pins task 2: the reply opens
// the fleet's answer input with the worker's recommended choice in it, and
// enter sends what it holds.
func TestTheAnswerInputPreselectsTheRecommendedChoice(t *testing.T) {
	m, f := floorItemModel(t, floorQuestionCase(), 100, 40)

	// The question's last action is the free reply.
	m, _ = pressKey(t, m, "3")
	if m.answerFor.item != "item-question" {
		t.Fatalf("the reply action did not open the answer input")
	}
	if got := m.answerFor.field.Value(); got != "A grouped list" {
		t.Errorf("the input holds %q, want the recommended choice", got)
	}
	next, cmd := press(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m = runCmd(t, next, cmd)
	if len(f.factoryCommands) != 1 {
		t.Fatalf("enter sent %d commands, want 1", len(f.factoryCommands))
	}
	sent := f.factoryCommands[0].cmd
	if sent.Kind != "answer" || sent.Answer != "A grouped list" {
		t.Errorf("enter sent kind %q answer %q", sent.Kind, sent.Answer)
	}
	if m.answerFor.item != "" {
		t.Errorf("the answer input stayed open after sending")
	}
}

// TestARetirementSendsTheBridgesOwnKinds pins the stop card: a retry names the
// decision and the item's version, and a stop is the bridge's own kind.
func TestARetirementSendsTheBridgesOwnKinds(t *testing.T) {
	m, f := floorItemModel(t, floorStopCase(), 100, 40)

	m, _ = pressKey(t, m, "1")
	m, cmd := pressKey(t, m, "1")
	m = runCmd(t, m, cmd)
	if len(f.factoryCommands) != 1 {
		t.Fatalf("the retry sent %d commands, want 1", len(f.factoryCommands))
	}
	retry := f.factoryCommands[0].cmd
	if retry.Kind != "retry" || retry.DecisionID != "dec-stop" || retry.ExpectedVersion != 12 {
		t.Errorf("the retry was %+v, want retry of dec-stop at version 12", retry)
	}
}

// TestAFinishAskSendsTheReviewedPullRequest pins the ready item's merge: the
// command names the pull request the item's own record holds, and completes the
// item after it (F6 decision 5).
func TestAFinishAskSendsTheReviewedPullRequest(t *testing.T) {
	m, f := floorItemModel(t, floorReadyCase(), 100, 40)

	// The finish ask's actions are Complete, Merge and complete, Reopen.
	m, _ = pressKey(t, m, "2")
	m, cmd := pressKey(t, m, "2")
	m = runCmd(t, m, cmd)
	if len(f.factoryCommands) != 1 {
		t.Fatalf("the merge sent %d commands, want 1", len(f.factoryCommands))
	}
	sent := f.factoryCommands[0].cmd
	if sent.Kind != "merge_and_complete" || sent.ExpectedVersion != 21 {
		t.Fatalf("the merge was %+v, want merge_and_complete at version 21", sent)
	}
	if sent.Completion == nil || len(sent.Completion.PRs) != 1 {
		t.Fatalf("the merge named no reviewed pull request: %+v", sent.Completion)
	}
	pr := sent.Completion.PRs[0]
	if pr.Number != 412 || pr.NodeID != "node-412" || pr.HeadSHA != "head-412" || pr.BaseRef != "main" {
		t.Errorf("the reviewed pull request is %+v, want the item's own #412", pr)
	}
	if !sent.Completion.CompleteAfter {
		t.Errorf("the merge does not complete the item after it")
	}
}

// TestARefusalStaysInTheStatusLine pins task 2: the bridge's refusal is shown in
// its own words, and the next key clears it.
func TestARefusalStaysInTheStatusLine(t *testing.T) {
	m, f := floorItemModel(t, floorReadyCase(), 100, 40)
	f.factoryErr = &acpclient.FleetError{Status: 409, Message: "a merge is already in progress"}

	m, _ = pressKey(t, m, "1")
	m, cmd := pressKey(t, m, "1")
	m = runCmd(t, m, cmd)
	status := m.statusText()
	if !strings.Contains(status, "a merge is already in progress") {
		t.Errorf("the refusal is not in the status line: %q", status)
	}
	if !m.status.sticky {
		t.Errorf("the refusal does not outlive the ordinary status timeout")
	}
	// The panel and the list are read again at once (task 2).
	if len(f.factoryItems) < 2 {
		t.Errorf("the panel did not read the item again after the refusal: %d reads", len(f.factoryItems))
	}

	m, _ = pressKey(t, m, "j")
	if status := m.statusText(); status != "" {
		t.Errorf("the next key left the refusal in the status line: %q", status)
	}
}

// TestAnApprovalRefusedForChecksPointsAtTheStudio pins task 2: an approval
// sends no expected checks of its own, and the one refusal it can get points at
// where they are set.
func TestAnApprovalRefusedForChecksPointsAtTheStudio(t *testing.T) {
	m, f := floorItemModel(t, floorDraftCase(), 100, 40)
	f.factoryErr = &acpclient.FleetError{
		Status:  400,
		Message: "select expected CI checks or acknowledge none are required",
	}
	m, _ = pressKey(t, m, "1")
	m, cmd := pressKey(t, m, "1")
	m = runCmd(t, m, cmd)
	status := m.statusText()
	if !strings.Contains(status, "select expected CI checks") {
		t.Errorf("the bridge's refusal is missing: %q", status)
	}
	if !strings.Contains(status, "Studio") {
		t.Errorf("the refusal does not point at the Studio: %q", status)
	}
}

// TestThePanelReadsTheItemOnceAndAgainWhenItMoves pins task 1: the selected
// item is read in full once, and again only when its summary moved.
func TestThePanelReadsTheItemOnceAndAgainWhenItMoves(t *testing.T) {
	c := floorReadyCase()
	m, f := floorItemModel(t, c, 100, 40)
	if got := len(f.factoryItems); got != 1 {
		t.Fatalf("the panel read the item %d times, want 1", got)
	}
	// A state that says nothing new reads nothing.
	m = readFloorItem(t, m)
	if got := len(f.factoryItems); got != 1 {
		t.Errorf("an unchanged summary read the item again: %d reads", got)
	}
	// A summary that moved is read again.
	c.item.Version++
	f.state.Factory.Items = []contract.FactoryItemSummary{c.item}
	m = deliver(t, m)
	m = readFloorItem(t, m)
	if got := len(f.factoryItems); got != 2 {
		t.Errorf("a moved summary read the item %d times, want 2", got)
	}
}

// TestTheFloorHelpNamesTheNumberKeys pins task 2: the footer and the help
// overlay say what the number keys mean in each layout.
func TestTheFloorHelpNamesTheNumberKeys(t *testing.T) {
	m, _ := floorItemModel(t, floorReadyCase(), 100, 40)
	footer := ansi.Strip(m.floorFooter())
	if !strings.Contains(footer, "1-3 act") {
		t.Errorf("the Floor footer does not name the ask's action keys: %q", footer)
	}
	help := ansi.Strip(m.helpScreen())
	if !strings.Contains(help, "the ask's actions") {
		t.Errorf("the help overlay does not name the ask's action keys:\n%s", help)
	}

	// The agents layout keeps 1, 2 and 3 as the right panel's tabs.
	agents, _ := press(t, m, tea.KeyPressMsg{Code: 'F', Text: "F"})
	if agents.layout != layoutAgents {
		t.Fatalf("F did not return to the agents layout")
	}
	if !strings.Contains(ansi.Strip(agents.footer(nil)), "1/3 tab") {
		t.Errorf("the agents footer stopped naming the tab keys")
	}
}

// floorRecoveryCase is a stop whose outcome nobody can observe: the card's two
// answers are a re-read of the item and a person's word that the worker
// stopped. The served actions are the bridge's own order.
func floorRecoveryCase(served ...string) floorItemCase {
	item := contract.FactoryItemSummary{
		ID:        "item-recovery",
		Title:     "Land the queue view",
		State:     "needs_input",
		Stage:     "implement",
		Version:   14,
		CreatedAt: fleetNow.Add(-10 * time.Hour),
		UpdatedAt: fleetNow.Add(-30 * time.Minute),
		History:   floorAskedHistory(),
	}
	full := floorItemOfSummary(item)
	full.Decision = &contract.FactoryDecision{
		ID:        "dec-recovery",
		Kind:      "recovery",
		Reason:    "the last turn did not report an outcome",
		CreatedAt: fleetNow.Add(-30 * time.Minute),
	}
	full.Workers = []contract.FactoryWorker{{AgentID: "agent-77", Role: "implementer"}}
	full.Effects = []contract.FactoryEffect{{
		ID: "effect-14", Kind: "publish", Status: "uncertain",
		WorkerRole: "implementer", CreatedAt: fleetNow.Add(-40 * time.Minute),
	}}
	return floorItemCase{
		name: "floor-item-recovery",
		item: item,
		full: full,
		status: contract.FactoryItemStatus{
			ItemID:       item.ID,
			WaitingOn:    contract.FactoryWaitingPerson,
			WaitingSince: fleetNow.Add(-30 * time.Minute),
			Actions:      served,
			ObservedAt:   fleetNow,
		},
	}
}

// TestTheRecoverNamesTheWorkerTheEffectNames pins the Floor's recover reason
// and the worker it names to the worker the unconfirmed effect names, not the
// item's last worker once a reviewer has been spawned after it
// (factory-polish R4).
func TestTheRecoverNamesTheWorkerTheEffectNames(t *testing.T) {
	implementer := contract.FactoryWorker{AgentID: "agent-impl", Role: "implementer"}
	reviewer := contract.FactoryWorker{AgentID: "agent-rev", Role: "reviewer"}
	item := contract.FactoryItem{
		Decision: &contract.FactoryDecision{ID: "dec-1", Kind: "recovery"},
		Workers:  []contract.FactoryWorker{implementer, reviewer},
		Effects:  []contract.FactoryEffect{{ID: "effect-1", Kind: "implement", Status: "uncertain", Worker: &implementer}},
	}
	if got := floorWorkerIDOf(item); got != implementer.AgentID {
		t.Fatalf("floorWorkerIDOf = %q, want the worker the effect names %q", got, implementer.AgentID)
	}
	cmd := floorCommandOf(item, floorAskAction{Label: floorWorkerStoppedLabel, Kind: "recover"}, "", item.Decision.ID)
	if cmd == nil || !cmd.ConfirmPreviousWorkerStopped {
		t.Fatalf("the recover command = %+v, want an attestation", cmd)
	}
	if !strings.Contains(cmd.Reason, implementer.AgentID) || strings.Contains(cmd.Reason, reviewer.AgentID) {
		t.Fatalf("the recover reason names the wrong worker: %q", cmd.Reason)
	}
}

// TestARecoveryCardsAnswersAreDistinct pins the repair of a card that drew two
// identical "Check again" actions: a reconcile reads the item again, and the
// attestation is its own action with its own command.
func TestARecoveryCardsAnswersAreDistinct(t *testing.T) {
	c := floorRecoveryCase("reconcile", "recover")
	m, f := floorItemModel(t, c, 100, 40)
	row, ok := m.selectedFloorRow()
	if !ok {
		t.Fatalf("no item selected")
	}
	ask, ok := m.floorAskFor(row)
	if !ok {
		t.Fatalf("the recovery item raised no ask")
	}
	if len(ask.Actions) != 2 {
		t.Fatalf("the card offers %d actions, want 2: %+v", len(ask.Actions), ask.Actions)
	}
	if ask.Actions[0].Label != "Check again" || ask.Actions[0].Kind != "reconcile" {
		t.Errorf("the first action is %+v, want Check again/reconcile", ask.Actions[0])
	}
	if ask.Actions[1].Label != "The worker has stopped" || ask.Actions[1].Kind != "recover" {
		t.Errorf("the second action is %+v, want The worker has stopped/recover", ask.Actions[1])
	}
	if ask.Actions[0].Label == ask.Actions[1].Label {
		t.Errorf("the card still draws the same label twice: %q", ask.Actions[0].Label)
	}

	// The attestation sends its own kind, with the worker it names and the
	// word that settles the decision.
	m, _ = pressKey(t, m, "2")
	m, cmd := pressKey(t, m, "2")
	m = runCmd(t, m, cmd)
	if len(f.factoryCommands) != 1 {
		t.Fatalf("the attestation sent %d commands, want 1", len(f.factoryCommands))
	}
	sent := f.factoryCommands[0].cmd
	if sent.Kind != "recover" {
		t.Errorf("the second action sent kind %q, want recover", sent.Kind)
	}
	if !sent.ConfirmPreviousWorkerStopped {
		t.Errorf("the attestation does not confirm the previous worker stopped")
	}
	if !strings.Contains(sent.Reason, "agent-77") {
		t.Errorf("the attestation's reason does not name the worker: %q", sent.Reason)
	}
	if sent.ExpectedVersion != 14 {
		t.Errorf("the attestation carries version %d, want 14", sent.ExpectedVersion)
	}
}

// TestARecoveryCardDrawsTheStopTheBridgeAdmits pins the bridge's own rule: while
// a runtime is live the bare attestation would be refused, so the card draws the
// stop that records it — one of the two, never both.
func TestARecoveryCardDrawsTheStopTheBridgeAdmits(t *testing.T) {
	c := floorRecoveryCase("reconcile", "recover", "stop_worker")
	m, f := floorItemModel(t, c, 100, 40)
	row, _ := m.selectedFloorRow()
	ask, ok := m.floorAskFor(row)
	if !ok {
		t.Fatalf("the recovery item raised no ask")
	}
	var labels []string
	for _, action := range ask.Actions {
		labels = append(labels, action.Label)
	}
	if strings.Contains(strings.Join(labels, "|"), "The worker has stopped") {
		t.Errorf("the card draws the attestation beside the stop that replaces it: %v", labels)
	}
	if !strings.Contains(strings.Join(labels, "|"), "Stop the worker and confirm") {
		t.Errorf("the card does not draw the stop the bridge admits: %v", labels)
	}

	m, _ = pressKey(t, m, "2")
	m, cmd := pressKey(t, m, "2")
	m = runCmd(t, m, cmd)
	if len(f.factoryCommands) != 1 {
		t.Fatalf("the stop sent %d commands, want 1", len(f.factoryCommands))
	}
	sent := f.factoryCommands[0].cmd
	if sent.Kind != "stop_worker" || sent.DecisionID != "dec-recovery" {
		t.Errorf("the stop was %+v, want stop_worker of dec-recovery", sent)
	}
}

// TestAConfirmationDoesNotOutliveItsAsk pins the repair of an armed
// confirmation that survived the ask it was armed from: a reshaped ask makes the
// next press a new request, and never sends whatever now sits at that number.
func TestAConfirmationDoesNotOutliveItsAsk(t *testing.T) {
	c := floorStopCase()
	m, f := floorItemModel(t, c, 100, 40)

	// The stop card's first action is the retry.
	m, _ = pressKey(t, m, "1")
	if !strings.Contains(m.statusText(), "press 1 again to retry") {
		t.Fatalf("the confirmation does not name the retry: %q", m.statusText())
	}

	// The bridge now serves the two kinds the other way round, at the same
	// version: the number now names a stop.
	f.state.Factory.Statuses[c.item.ID] = contract.FactoryItemStatus{
		ItemID:     c.item.ID,
		WaitingOn:  contract.FactoryWaitingPerson,
		Actions:    []string{"stop", "retry"},
		ObservedAt: fleetNow,
	}
	m = deliver(t, m)
	m = readFloorItem(t, m)

	m, cmd := pressKey(t, m, "1")
	if cmd != nil || len(f.factoryCommands) != 0 {
		t.Fatalf("the key after the ask moved sent a command")
	}
	if status := m.statusText(); !strings.Contains(status, "press 1 again to stop") {
		t.Errorf("the confirmation does not name the action the number now holds: %q", status)
	}

	// A summary that moved clears it outright.
	before := m
	c.item.Version++
	f.state.Factory.Items = []contract.FactoryItemSummary{c.item}
	m = deliver(t, m)
	if m.confirm.item != "" {
		t.Errorf("a moved summary left the confirmation armed: %+v", m.confirm)
	}
	_ = before
}

// TestTheStopCopyKeepsTheStudiosWords pins the wording the Studio's stopCopyOf
// and StoppedMerge.words carry: the step a failure happened in, the role that
// reported it, the caution on the attestation, and the bridge's own merge
// result.
func TestTheStopCopyKeepsTheStudiosWords(t *testing.T) {
	title, body := floorStopCopy("implement", "step_failed", "implementer", "publish", "agent-1")
	if title != "Publishing the work failed" {
		t.Errorf("the step failure's title is %q, want the step's own words", title)
	}
	if body != "The factory could not finish publishing the work." {
		t.Errorf("the step failure's body is %q", body)
	}

	title, body = floorStopCopy("implement", "report_rejected", "reviewer", "", "")
	if title != "The worker's report couldn't be read" {
		t.Errorf("the rejected report's title is %q", title)
	}
	if !strings.HasPrefix(body, "The reviewer finished its turn") {
		t.Errorf("the rejected report's body does not name the role: %q", body)
	}

	title, body = floorStopCopy("recovery", "", "reviewer", "review", "agent-7")
	if title != "The factory can't confirm whether the review finished" {
		t.Errorf("the recovery's title is %q", title)
	}
	if !strings.Contains(body, "agent-7 is still running") {
		t.Errorf("the recovery does not name the worker it cannot see: %q", body)
	}
	if !strings.Contains(body, "say it has stopped only if you know it isn't running.") {
		t.Errorf("the recovery dropped the Studio's caution: %q", body)
	}
	if !strings.Contains(body, "Check again") {
		t.Errorf("the recovery does not explain the safe check-again action: %q", body)
	}

	title, body = floorStopCopy("recovery", "review_checkout_changed", "", "", "")
	if title != floorStaleReviewTitle {
		t.Errorf("the stale-checkout title is %q", title)
	}
	if !strings.Contains(body, "replacing it") {
		t.Errorf("the stale checkout does not say the factory replaces it: %q", body)
	}

	title, body = floorStopCopy("recovery", "outcome_unconfirmed", "implementer", "restack", "agent-7")
	if title != "The factory can't confirm whether moving the work onto its new base finished" {
		t.Errorf("the unconfirmed outcome's title is %q", title)
	}
	if !strings.Contains(body, "No worker is involved") || !strings.Contains(body, "retrying") {
		t.Errorf("the unconfirmed outcome is not the step's own words: %q", body)
	}
	if strings.Contains(strings.ToLower(title+body), "lost track") {
		t.Errorf("the recovery copy still says it lost track: %q %q", title, body)
	}

	title, body = floorStopCopy("recovery", "outcome_unconfirmed", "implementer", "describe", "agent-7")
	if title != "The factory can't confirm whether the description finished" {
		t.Errorf("the description outcome's title is %q", title)
	}
	if !strings.Contains(body, "agent-7 is still running") ||
		!strings.Contains(body, "say it has stopped only if you know it isn't running.") {
		t.Errorf("the description outcome does not keep the Studio's caution: %q", body)
	}
	if strings.Contains(body, "No worker is involved") || strings.Contains(body, "retrying") {
		t.Errorf("the description outcome reads as a bridge step: %q", body)
	}

	item := floorItemOfSummary(contract.FactoryItemSummary{ID: "item-merge"})
	item.Completion = &contract.FactoryCompletion{Batch: &contract.FactoryMergeBatch{
		State: "stopped",
		Steps: []contract.FactoryMergeStep{{
			Number: 412, State: "failed", Result: "base branch is protected",
		}},
	}}
	if got := floorStoppedMergeWords(item); got != "The merge of #412 failed: base branch is protected" {
		t.Errorf("the stopped merge says %q, want the bridge's own result", got)
	}
	item.Completion.Batch.Steps[0].State = "uncertain"
	if got := floorStoppedMergeWords(item); got != "The merge of #412 may not have finished: base branch is protected" {
		t.Errorf("the uncertain merge says %q", got)
	}
}
