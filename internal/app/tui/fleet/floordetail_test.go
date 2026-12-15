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
