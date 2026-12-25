package fleet

// The Floor's attention list (Floor design D1, D3, D5): every work item the
// Floor lists, grouped by who has the next move rather than by stage, with the
// time each has waited and one line about what the factory is doing.
//
// This is a port of the Studio's `app/lib/src/model/floor_list_model.dart` and
// the parts of `floor_model.dart`/`work_item_model.dart` it reads, copied
// rather than redesigned (Floor D3). The grouping and ordering rules are held
// to the Studio's by the shared cases in `testdata/floor-groups/`, read by this
// package's floor_test.go and by the Studio's
// app/test/model/floor_groups_cases_test.dart: a rule changed on one side and
// not the other fails CI.
//
// The TUI renders and decides nothing here (design D2): who has an item's next
// move is what the bridge said (`FactoryItemStatus.WaitingOn`), and an item the
// bridge said nothing about falls back to the item's own record.

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// floorGrouping is how the Floor's attention list is grouped (D4).
type floorGrouping int

const (
	groupWaitingOn floorGrouping = iota // the default: who has the next move
	groupProgramme                      // by submission
	groupStage                          // the old assembly line

	floorGroupingCount
)

// String is the grouping's name, as the cases and the footer spell it.
func (g floorGrouping) String() string {
	switch g {
	case groupProgramme:
		return "programme"
	case groupStage:
		return "stage"
	default:
		return "waitingOn"
	}
}

// next is the grouping `g` cycles to.
func (g floorGrouping) next() floorGrouping {
	return (g + 1) % floorGroupingCount
}

// title is the grouping's name on screen.
func (g floorGrouping) title() string {
	switch g {
	case groupProgramme:
		return "Programme"
	case groupStage:
		return "Stage"
	default:
		return "Waiting on"
	}
}

// floorWaitGroup is who has an item's next move, as a group of the attention
// list (D3).
//
// floorWaitReady is an item whose pull request is reviewed and green and only
// waits for the person to merge it: the person's move, but one with no decision
// to answer, so it is its own group above floorWaitYou.
type floorWaitGroup int

const (
	floorWaitReady floorWaitGroup = iota
	floorWaitYou
	floorWaitWorking
	floorWaitChecks
	floorWaitQueued
	floorWaitMerged
)

// The keys the Waiting on grouping gives its groups, and the prefix a
// programme's key carries. They are the Studio's own strings, so a folded
// group is folded in both clients.
const (
	floorReadyGroupKey   = "ready"
	floorYouGroupKey     = "you"
	floorWorkingGroupKey = "working"
	floorChecksGroupKey  = "checks"
	floorQueuedGroupKey  = "queued"
	floorMergedGroupKey  = "merged"

	floorProgrammeKeyPrefix = "programme:"
	floorOtherWorkGroupKey  = "other"
	floorStageKeyPrefix     = "stage:"

	floorStageQueuedGroupKey = "stage:queued"
	floorStageMergedGroupKey = "stage:merged"
)

// floorStage is the five stages a work item is drawn on (work_item_model.dart's
// Stage), in order.
type floorStage int

const (
	floorStagePlan floorStage = iota
	floorStageImplement
	floorStageChecks
	floorStageReview
	floorStageReady
)

// name is the stage's key suffix and wire word: "plan", "implement", …
func (s floorStage) name() string {
	switch s {
	case floorStageImplement:
		return "implement"
	case floorStageChecks:
		return "checks"
	case floorStageReview:
		return "review"
	case floorStageReady:
		return "ready"
	default:
		return "plan"
	}
}

// title is the stage's heading in the Stage grouping.
func (s floorStage) title() string {
	switch s {
	case floorStageImplement:
		return "Implement"
	case floorStageChecks:
		return "Checks"
	case floorStageReview:
		return "Review"
	case floorStageReady:
		return "Ready"
	default:
		return "Plan"
	}
}

// floorThreadStatus is what a work item's thread dot says (work_item_model.dart's
// ThreadStatus), which the list's no-status fallback and its health line read.
type floorThreadStatus int

const (
	floorNeedsYou floorThreadStatus = iota
	floorRunning
	floorReady
	floorFailed
	floorIdle
)

// floorOrder is one work item as the attention list reads it: the item and its
// host, plus the four things the Studio's card derives for it. The list rules
// read the derived values as given, so a case pins them (and they are what the
// shared cases supply).
type floorOrder struct {
	Host   string
	Item   contract.FactoryItemSummary
	Stage  floorStage
	Status floorThreadStatus
	// Summary is the card's one line about what the item is doing now, e.g.
	// "Implementing", "Merging", "Waiting for checks to start".
	Summary string
	// WorkerAsk is the request the item's worker agent is parked on when the
	// queue says the item waits on a person and the item holds no decision.
	WorkerAsk *contract.FactoryWorkerAsk
	// MergeWaits says the item's merge is behind another one; floorRows
	// derives it from the list's own orders.
	MergeWaits bool
}

// floorRow is one row of the attention list: a work item, the group it belongs
// to, and the three lines the row draws.
type floorRow struct {
	Order floorOrder
	Group floorWaitGroup
	// ForLabel is how long the item has waited on Group, e.g. "8h 23m", or a
	// merge time. Empty when the bridge served no time: an age is never guessed.
	ForLabel string
	// NowLine is what the item is doing now, in one line.
	NowLine string
	// ProgrammeLine is "<programme> · <n of m> · #<pr>", parts left out when
	// unknown.
	ProgrammeLine string
	// Action is the row's primary action, only for items waiting on the person
	// or ready to merge: "Answer", "Review plans", "Retry", "Complete"…
	Action string

	// Since is when the item began waiting on Group, when the bridge said.
	Since time.Time
	// HasSince says Since is known. Zero is never "just now".
	HasSince bool
}

// floorListGroup is one group of the attention list: its heading, its rows, and
// — for a programme — what the submission as a whole is doing.
type floorListGroup struct {
	// Key is a stable key for folding: "you", "queued", "programme:<id>",
	// "stage:plan" and so on.
	Key   string
	Title string
	Rows  []floorRow
	// BlockerLine is a programme's "Blocked on you: …", when it is.
	BlockerLine string
	// Progress is who each member waits on, in position order, so a progress
	// strip colours by the party with the next move (D4).
	Progress []floorWaitGroup
	// MergedLine is a programme's "{merged} of {size} merged".
	MergedLine string
}

// Count is how many items the group holds.
func (g floorListGroup) Count() int { return len(g.Rows) }

// floorListGroups groups the Floor's orders the way the Studio's attention list
// does.
//
// statuses is what the bridge derived, by item id; an item it does not name
// falls back to the thread's own status and carries no age. now is what an age
// is measured against.
func floorListGroups(orders []floorOrder, statuses map[string]contract.FactoryItemStatus, grouping floorGrouping, now time.Time) []floorListGroup {
	rows := floorRows(orders, statuses, now)
	switch grouping {
	case groupProgramme:
		return floorByProgramme(rows)
	case groupStage:
		return floorByStage(rows)
	default:
		return floorByWaitingOn(rows)
	}
}

// floorRows is every row the list can draw, in the order the Floor gave them.
func floorRows(orders []floorOrder, statuses map[string]contract.FactoryItemStatus, now time.Time) []floorRow {
	titles := make(map[string]string, len(orders))
	for _, order := range orders {
		titles[order.Item.ID] = floorTitleOf(order)
	}
	rows := make([]floorRow, 0, len(orders))
	for _, order := range orders {
		order.MergeWaits = floorMergeWaits(order, orders)
		status, known := statuses[order.Item.ID]
		var statusPtr *contract.FactoryItemStatus
		if known {
			statusPtr = &status
		}
		merged := floorIsMerged(order.Item)
		var mergedAt time.Time
		if merged {
			mergedAt = floorMergedAt(order.Item)
		}
		mergedToday := merged && floorIsToday(mergedAt, now)
		group, ok := floorWaitGroupOf(order, statusPtr, merged, mergedToday, false)
		// An item the bridge has nothing to say about, that is not merged today,
		// is left out: the list says who has the next move, and it does not know.
		if !ok {
			continue
		}
		var since time.Time
		hasSince := false
		if group == floorWaitMerged {
			// The Studio's merge time is never null: an item with no record
			// falls back to when it last changed.
			since, hasSince = mergedAt, true
		} else {
			since, hasSince = floorSinceOf(statusPtr)
		}
		// A ready row keeps the time it has waited, and so its place, while
		// its status has moved on to the merge.
		waitsOnPerson := statusPtr != nil && strings.TrimSpace(statusPtr.WaitingOn) == contract.FactoryWaitingPerson
		if group == floorWaitReady && !waitsOnPerson && (floorMergeHolds(order) || floorWaitsOnAMerge(statusPtr)) {
			since, hasSince = floorReadySince(order.Item)
		}
		rows = append(rows, floorRow{
			Order:         order,
			Group:         group,
			ForLabel:      floorForLabel(group, since, hasSince, now),
			NowLine:       floorNowLine(order, statusPtr, group, titles),
			ProgrammeLine: floorProgrammeLine(order),
			Action:        floorActionOf(order, group),
			Since:         since,
			HasSince:      hasSince,
		})
	}
	return rows
}

// floorTitleOf is the item's title, or its id when it has none.
func floorTitleOf(order floorOrder) string {
	if title := strings.TrimSpace(order.Item.Title); title != "" {
		return title
	}
	return order.Item.ID
}

// floorWaitGroupOf is who has order's next move, as a group, or false when the
// list leaves it out.
func floorWaitGroupOf(order floorOrder, status *contract.FactoryItemStatus, merged, mergedToday, includeEarlierMerges bool) (floorWaitGroup, bool) {
	finishedRow := func() bool { return mergedToday || includeEarlierMerges }
	waiting := ""
	if status != nil {
		waiting = strings.TrimSpace(status.WaitingOn)
	}
	// A merge asked for leaves the item where it was until it has landed.
	if floorMergeHolds(order) {
		return floorWaitReady, true
	}
	if floorMergeLanded(order.Item) {
		return floorWaitMerged, finishedRow()
	}
	if floorMergeFailed(order.Item) {
		return floorWaitYou, true
	}
	if !merged && floorWaitsOnAMerge(status) && order.WorkerAsk == nil && floorReadyToMerge(order.Item) {
		return floorWaitReady, true
	}
	if waiting == "" {
		// No status: the thread's own status says who has the move, and the row
		// carries no time — the bridge never said when it started.
		if merged {
			if finishedRow() {
				return floorWaitMerged, true
			}
			return 0, false
		}
		switch order.Status {
		case floorNeedsYou:
			return floorWaitYou, true
		case floorRunning:
			return floorWaitWorking, true
		case floorReady:
			if floorReadyToMerge(order.Item) && order.WorkerAsk == nil {
				return floorWaitReady, true
			}
		}
		return floorWaitQueued, true
	}
	if waiting == contract.FactoryWaitingNone {
		// Merged, closed or draft: the list shows today's merges and nothing else.
		if merged && finishedRow() {
			return floorWaitMerged, true
		}
		return 0, false
	}
	switch waiting {
	// A ready item the bridge says waits on the person has no decision to
	// answer, only the finish ask; one that holds a decision, such as a failed
	// merge, is answered before it is merged, so it stays in Waiting on you.
	//
	// A worker parked on a request is the person's move of another kind: the
	// request is answered before anything is merged, so such an item stays in
	// Waiting on you however its pull request reads.
	case contract.FactoryWaitingPerson:
		if floorReadyToMerge(order.Item) && order.WorkerAsk == nil {
			return floorWaitReady, true
		}
		return floorWaitYou, true
	case contract.FactoryWaitingWorker:
		return floorWaitWorking, true
	// D3 puts a forge the factory cannot read in Waiting on checks: the item is
	// waiting on the forge's answer like it waits on CI's.
	case contract.FactoryWaitingChecks, contract.FactoryWaitingForge:
		return floorWaitChecks, true
	case contract.FactoryWaitingNeed, contract.FactoryWaitingLane:
		return floorWaitQueued, true
	}
	// A party a newer bridge named is shown as waiting on the scheduler rather
	// than dropped: an item that vanished would be work nobody can see.
	if merged && finishedRow() {
		return floorWaitMerged, true
	}
	return floorWaitQueued, true
}

// floorReadyToMerge reports whether item is ready and nothing but the person's
// merge is left: no decision to answer, no merge already running and none that
// failed.
func floorReadyToMerge(item contract.FactoryItemSummary) bool {
	return item.State == "ready" && item.Decision == nil && floorActiveMerge(item) == nil && !floorMergeFailed(item)
}

// floorWaitsOnAMerge reports whether status is what the bridge says of a ready
// item whose merge it has begun or finished, when the item itself has not yet
// said so.
func floorWaitsOnAMerge(status *contract.FactoryItemStatus) bool {
	if status == nil {
		return false
	}
	waiting := strings.TrimSpace(status.WaitingOn)
	return waiting == contract.FactoryWaitingWorker || waiting == contract.FactoryWaitingNone
}

// floorActiveMerge is the merge batch the bridge is driving, or nil.
func floorActiveMerge(item contract.FactoryItemSummary) *contract.FactoryMergeBatch {
	if item.Completion == nil || item.Completion.Batch == nil {
		return nil
	}
	if item.Completion.Batch.State != "active" {
		return nil
	}
	return item.Completion.Batch
}

// floorSinceOf is when status says the item began waiting on its party, or
// false when it said nothing: the bridge's zero time and an unreadable one are
// both "not known", never "just now".
func floorSinceOf(status *contract.FactoryItemStatus) (time.Time, bool) {
	if status == nil || status.WaitingSince.IsZero() {
		return time.Time{}, false
	}
	at := status.WaitingSince
	if at.Year() <= 1 {
		return time.Time{}, false
	}
	return at, true
}

// floorIsMerged reports whether item is merged: its merge batch completed, its
// pull request merged, or its receipt says so.
func floorIsMerged(item contract.FactoryItemSummary) bool {
	if receipt, ok := floorCompletionReceipt(item); ok {
		return receipt.Merged
	}
	for _, pr := range item.PRs {
		if pr.State == "merged" {
			return true
		}
	}
	return false
}

// floorMergedAt is when item merged, as far as its record says: the
// completion's own time, else when the item last changed.
func floorMergedAt(item contract.FactoryItemSummary) time.Time {
	var latest time.Time
	if item.Completion != nil {
		for _, record := range item.Completion.Records {
			if record.At.IsZero() {
				continue
			}
			if latest.IsZero() || record.At.After(latest) {
				latest = record.At
			}
		}
	}
	if latest.IsZero() {
		return item.UpdatedAt
	}
	return latest
}

// floorIsToday reports whether at is on now's own day: "today" is midnight in
// the clock the screen is drawn against, so a test that pins the clock pins the
// window.
func floorIsToday(at, now time.Time) bool {
	if at.IsZero() {
		return false
	}
	zone := at.UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if now.Location() != time.UTC {
		zone = at.Local()
		midnight = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	}
	return !zone.Before(midnight)
}

// floorForLabel is how long the item has waited, in the design system's words:
// "45m", "8h 23m", and "2d" once it is past two days.
func floorForLabel(group floorWaitGroup, since time.Time, hasSince bool, now time.Time) string {
	if group == floorWaitMerged {
		if !hasSince {
			return ""
		}
		return floorClockLabel(since)
	}
	if !hasSince {
		return ""
	}
	waited := now.Sub(since)
	if waited < 0 {
		waited = 0
	}
	switch {
	case waited < time.Minute:
		return "now"
	case waited < time.Hour:
		return fmt.Sprintf("%dm", int(waited/time.Minute))
	case waited < 48*time.Hour:
		hours := int(waited / time.Hour)
		minutes := int(waited/time.Minute) % 60
		if minutes == 0 {
			return fmt.Sprintf("%dh", hours)
		}
		return fmt.Sprintf("%dh %dm", hours, minutes)
	default:
		return fmt.Sprintf("%dd", int(waited/(24*time.Hour)))
	}
}

// floorClockLabel is the wall clock of at, "HH:mm", as the item's own record
// states it.
func floorClockLabel(at time.Time) string {
	return at.Format("15:04")
}

// floorNowLine is one line about what the item is doing now (D3).
func floorNowLine(order floorOrder, status *contract.FactoryItemStatus, group floorWaitGroup, titles map[string]string) string {
	item := order.Item
	switch group {
	case floorWaitReady:
		if floorMergeHolds(order) {
			if order.MergeWaits {
				return "Waiting its turn to merge"
			}
			return "Merging…"
		}
		need, ok := floorUnmergedNeedOf(item)
		if !ok {
			return "Ready to merge"
		}
		// The need is named by its short id as well as its title, so the row is
		// the same name the item's own finish gives it and sorts below it
		// (factory reliability 10). Shared with the Studio's port through
		// testdata/floor-groups.
		short := shortID(need.ItemID)
		title, known := titles[need.ItemID]
		if !known {
			return "Ready to merge after " + short
		}
		return "Ready to merge after " + floorQuoted(title) + " (" + short + ")"
	case floorWaitYou:
		if step, ok := floorStoppedStep(item); ok && floorMergeFailed(item) {
			return floorStoppedWords(step)
		}
		if decision := item.Decision; decision != nil {
			if question := floorFirstLine(decision.Question); question != "" {
				return question
			}
			if reason := floorFirstLine(decision.Reason); reason != "" {
				return reason
			}
		}
		// An item with no decision waits on its worker agent's own request when
		// the bridge's queue says so: the row says what is asked, in the words
		// the queue's reason uses.
		if order.WorkerAsk != nil && strings.TrimSpace(order.WorkerAsk.Text) != "" {
			return floorWorkerAskReason(order.WorkerAsk)
		}
		return "Waits for you"
	case floorWaitWorking:
		// The worker's last activity, as the card already words it.
		if summary := floorFirstLine(order.Summary); summary != "" {
			return summary
		}
		return "A worker is running"
	case floorWaitQueued:
		return floorQueuedNowLine(order, status, titles)
	case floorWaitChecks:
		// A forge the factory cannot read says so, and says it in D3's words:
		// "GitHub unreachable" is the item's Now, not an empty checks line.
		if floorForgeCannotRead(status) {
			return "GitHub can't be read; the factory retries"
		}
		if words := floorFirstLine(order.Summary); words != "" {
			return words
		}
		return "Waits for checks"
	case floorWaitMerged:
		if receipt, ok := floorCompletionReceipt(item); ok {
			return receipt.Title
		}
		for i := len(item.PRs) - 1; i >= 0; i-- {
			if item.PRs[i].State == "merged" {
				return fmt.Sprintf("Merged #%d", item.PRs[i].Number)
			}
		}
		return "Merged"
	}
	return ""
}

// floorUnmergedNeedOf is the first need item is stacked on that has not merged,
// and whether it has one: the branch it has to wait for before it can merge.
func floorUnmergedNeedOf(item contract.FactoryItemSummary) (contract.FactoryStackNeed, bool) {
	if item.Stack == nil {
		return contract.FactoryStackNeed{}, false
	}
	for _, need := range item.Stack.Needs {
		if !need.Merged {
			return need, true
		}
	}
	return contract.FactoryStackNeed{}, false
}

// floorQueuedNowLine is what a queued item waits for, in the bridge's own words
// (D3).
//
// The line follows waitingOn rather than the item's needs list: "Waits for a
// free lane" is said only when the bridge says the scheduler is holding a lane.
// A need the Floor cannot name — another project's item, or a not-alongside
// partner it does not list — is named as a need, so the row never claims a lane
// the item is not waiting for.
func floorQueuedNowLine(order floorOrder, status *contract.FactoryItemStatus, titles map[string]string) string {
	if order.Item.State == "draft" {
		return "Waits for its plan approval"
	}
	needs := order.Item.Needs
	waiting := ""
	if status != nil {
		waiting = strings.TrimSpace(status.WaitingOn)
	}
	switch waiting {
	case "lane":
		return "Waits for a free lane"
	case "disk":
		return "Waits for disk"
	case "provider":
		return "Waits for its model provider"
	case "need":
		title, known := floorNeededTitle(status, needs, titles)
		if !known {
			return "Waits for a need"
		}
		return "Waits for " + floorQuoted(title)
	}
	// No status, or a party a newer bridge named: the item's own needs are the
	// only evidence there is, and an absent one is not a free lane.
	id, named := floorNeededID(nil, needs)
	if !named {
		return "Waits for its turn"
	}
	if title, known := titles[id]; known {
		return "Waits for " + floorQuoted(title)
	}
	return "Waits for a need"
}

// floorNeededID is the id of the item a need wait names: the first of the
// status's WaitingItems, else the first of needs. ok is false when neither
// names one.
func floorNeededID(status *contract.FactoryItemStatus, needs []string) (string, bool) {
	switch {
	case status != nil && len(status.WaitingItems) > 0:
		return status.WaitingItems[0], true
	case len(needs) > 0:
		return needs[0], true
	default:
		return "", false
	}
}

// floorNeededTitle is the title of the item a need wait names: the first of the
// status's WaitingItems, else the first of needs. ok is false when neither names
// one, or when titles does not hold it.
func floorNeededTitle(status *contract.FactoryItemStatus, needs []string, titles map[string]string) (string, bool) {
	id, named := floorNeededID(status, needs)
	if !named {
		return "", false
	}
	title, known := titles[id]
	return title, known
}

// floorForgeCannotRead reports whether the factory cannot read the forge, so its
// row says so rather than claiming the checks are pending. Only the bridge's own
// status says it; the row never infers an outage from prose.
func floorForgeCannotRead(status *contract.FactoryItemStatus) bool {
	return status != nil && strings.TrimSpace(status.WaitingOn) == contract.FactoryWaitingForge
}

// floorWorkerAskReason is what a worker's parked request says in a row, in the
// queue's own words.
func floorWorkerAskReason(ask *contract.FactoryWorkerAsk) string {
	text := strings.TrimSpace(ask.Text)
	if text == "" {
		return "Waiting for you"
	}
	return "Waiting for you: " + text
}

// floorFirstLine is the first non-empty line of text, trimmed.
func floorFirstLine(text string) string {
	for _, line := range strings.Split(text, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// floorQuoted writes a title inside a sentence, as written and in quotes:
// "Waits for “Claude's plan usage”".
func floorQuoted(title string) string {
	return "\u201C" + title + "\u201D"
}

// floorProgrammeLine is "<programme> · <n of m> · #<pr>", parts left out when
// unknown.
func floorProgrammeLine(order floorOrder) string {
	var parts []string
	if submission := order.Item.Submission; submission != nil {
		if title := strings.TrimSpace(submission.Title); title != "" {
			parts = append(parts, title)
		}
		if submission.Size > 0 {
			parts = append(parts, fmt.Sprintf("%d of %d", submission.Position, submission.Size))
		}
	}
	if prs := order.Item.PRs; len(prs) > 0 {
		parts = append(parts, fmt.Sprintf("#%d", prs[len(prs)-1].Number))
	}
	return strings.Join(parts, " · ")
}

// floorCompleteLabel is what a ready item's row offers: the row only opens the
// item at its ask.
const floorCompleteLabel = "Complete"

// floorActionOf is the row's one primary action (D3).
func floorActionOf(order floorOrder, group floorWaitGroup) string {
	switch group {
	case floorWaitReady:
		if floorMergeHolds(order) {
			return ""
		}
		return floorCompleteLabel
	case floorWaitYou:
		item := order.Item
		if item.State == "draft" {
			return "Review plans"
		}
		if item.Decision == nil {
			if order.WorkerAsk == nil {
				return "Open"
			}
			return "Answer"
		}
		if item.Decision.Kind == "question" {
			return "Answer"
		}
		if floorRetryable(item.Decision.Kind) {
			return "Retry"
		}
		return "Open"
	}
	return ""
}

// floorRetryable reports whether a stop of kind is answered by a retry: a
// question is answered, a delivery choice cannot be answered by this build, a
// wait is waited on, a recovery is read again, and a need is dropped.
func floorRetryable(kind string) bool {
	switch kind {
	case "question", "ci_wait", "delivery_decision", "recovery":
		return false
	}
	return !floorIsNeedDecision(kind)
}

// floorIsNeedDecision reports whether kind is resolved by dropping a need.
func floorIsNeedDecision(kind string) bool {
	switch kind {
	case "need_failed", "need_conflict", "retarget_unavailable":
		return true
	}
	return false
}

// floorByWaitingOn is the Waiting on grouping (D3): ready to merge, you, agents
// working, checks, queued, merged.
func floorByWaitingOn(rows []floorRow) []floorListGroup {
	headings := []struct {
		group floorWaitGroup
		key   string
		title string
	}{
		{floorWaitReady, floorReadyGroupKey, "Ready to merge"},
		{floorWaitYou, floorYouGroupKey, "Needs you"},
		{floorWaitWorking, floorWorkingGroupKey, "Running"},
		{floorWaitChecks, floorChecksGroupKey, "Waiting on checks"},
		{floorWaitQueued, floorQueuedGroupKey, "Queued"},
		{floorWaitMerged, floorMergedGroupKey, "Merged today"},
	}
	var groups []floorListGroup
	for _, heading := range headings {
		var members []floorRow
		for _, row := range rows {
			if row.Group == heading.group {
				members = append(members, row)
			}
		}
		ordered := floorOrdered(members)
		if len(ordered) == 0 {
			continue
		}
		groups = append(groups, floorListGroup{Key: heading.key, Title: heading.title, Rows: ordered})
	}
	return groups
}

// floorOrdered is the rows of one group, in the order its kind is read in: the
// oldest wait first, the queue's own rank for a queued item, and the newest
// merge first.
func floorOrdered(rows []floorRow) []floorRow {
	list := append([]floorRow(nil), rows...)
	if len(list) == 0 {
		return list
	}
	switch list[0].Group {
	case floorWaitReady:
		sort.SliceStable(list, func(i, j int) bool { return floorByOldestWait(list[i], list[j]) < 0 })
		return floorAfterNeeds(list)
	case floorWaitQueued:
		sort.SliceStable(list, func(i, j int) bool { return floorByQueueRank(list[i], list[j]) < 0 })
	case floorWaitMerged:
		sort.SliceStable(list, func(i, j int) bool { return floorByNewestMerge(list[i], list[j]) < 0 })
	default:
		sort.SliceStable(list, func(i, j int) bool { return floorByOldestWait(list[i], list[j]) < 0 })
	}
	return list
}

// floorByOldestWait puts the longest wait first. An item with no time cannot be
// said to be the longest wait: it goes after the ones that can.
func floorByOldestWait(a, b floorRow) int {
	switch {
	case a.HasSince && b.HasSince && !a.Since.Equal(b.Since):
		return a.Since.Compare(b.Since)
	case !a.HasSince && b.HasSince:
		return 1
	case a.HasSince && !b.HasSince:
		return -1
	}
	return strings.Compare(a.Order.Item.ID, b.Order.Item.ID)
}

// floorByNewestMerge puts the newest merge first.
func floorByNewestMerge(a, b floorRow) int {
	switch {
	case a.HasSince && b.HasSince && !a.Since.Equal(b.Since):
		return b.Since.Compare(a.Since)
	case !a.HasSince && b.HasSince:
		return 1
	case a.HasSince && !b.HasSince:
		return -1
	}
	return strings.Compare(a.Order.Item.ID, b.Order.Item.ID)
}

// floorByQueueRank puts the queue's own order first.
func floorByQueueRank(a, b floorRow) int {
	if byRank := floorCompareQueueRank(a.Order, b.Order); byRank != 0 {
		return byRank
	}
	return strings.Compare(a.Order.Item.ID, b.Order.Item.ID)
}

// floorAfterNeeds is rows, already oldest first, with each stacked item moved
// after the unmerged need it stands on when that need is in the list too: the
// need has to merge first, so it comes first even when it became ready later.
func floorAfterNeeds(rows []floorRow) []floorRow {
	byKey := make(map[string]floorRow, len(rows))
	for _, row := range rows {
		byKey[row.Order.Host+"\x00"+row.Order.Item.ID] = row
	}
	placed := make([]floorRow, 0, len(rows))
	seen := make(map[string]bool, len(rows))
	var place func(row floorRow)
	place = func(row floorRow) {
		key := row.Order.Host + "\x00" + row.Order.Item.ID
		// A row seen is placed or being placed, so a cycle of needs ends here.
		if seen[key] {
			return
		}
		seen[key] = true
		if row.Order.Item.Stack != nil {
			for _, need := range row.Order.Item.Stack.Needs {
				before, ok := byKey[row.Order.Host+"\x00"+need.ItemID]
				// A need whose merge the list is still showing is still ahead.
				if ok && (!need.Merged || floorMergeHolds(before.Order)) {
					place(before)
				}
			}
		}
		placed = append(placed, row)
	}
	for _, row := range rows {
		place(row)
	}
	return placed
}

// floorCompareQueueRank is the queue's own order between two items: the rank the
// scheduler holds, and — for an item without one — approved time and id, exactly
// as the contract documents.
func floorCompareQueueRank(a, b floorOrder) int {
	ar, br := a.Item.Rank, b.Item.Rank
	switch {
	case ar != "" && br != "":
		if byRank := strings.Compare(ar, br); byRank != 0 {
			return byRank
		}
	case ar != "":
		return -1
	case br != "":
		return 1
	}
	if byApproved := a.Item.ApprovedAt.Compare(b.Item.ApprovedAt); byApproved != 0 {
		return byApproved
	}
	return strings.Compare(a.Item.ID, b.Item.ID)
}

// floorByProgramme is the Programme grouping (D4): one group per submission,
// named by its title, in the order the queue ranks each one's first open item;
// items with no submission last, in "Other work items".
func floorByProgramme(rows []floorRow) []floorListGroup {
	members := make(map[string][]floorRow)
	var submissionOrder []string
	var other []floorRow
	for _, row := range rows {
		submission := row.Order.Item.Submission
		if submission == nil {
			other = append(other, row)
			continue
		}
		if _, seen := members[submission.ID]; !seen {
			submissionOrder = append(submissionOrder, submission.ID)
		}
		members[submission.ID] = append(members[submission.ID], row)
	}

	type programme struct {
		first floorOrder
		group floorListGroup
	}
	programmes := make([]programme, 0, len(submissionOrder))
	for _, id := range submissionOrder {
		ordered := append([]floorRow(nil), members[id]...)
		sort.SliceStable(ordered, func(i, j int) bool {
			ap, bp := ordered[i].Order.Item.Submission.Position, ordered[j].Order.Item.Submission.Position
			if ap != bp {
				return ap < bp
			}
			return ordered[i].Order.Item.ID < ordered[j].Order.Item.ID
		})
		first := ordered[0]
		submission := first.Order.Item.Submission
		merged := 0
		for _, row := range ordered {
			if floorIsMerged(row.Order.Item) {
				merged++
			}
		}
		// D4 ranks a programme by its first *open* item: a submission whose head
		// item has merged is ranked by the next one still moving.
		rankFirst := first
		for _, row := range ordered {
			if !floorIsMerged(row.Order.Item) {
				rankFirst = row
				break
			}
		}
		progress := make([]floorWaitGroup, 0, len(ordered))
		for _, row := range ordered {
			progress = append(progress, row.Group)
		}
		title := strings.TrimSpace(submission.Title)
		if title == "" {
			title = "A programme"
		}
		programmes = append(programmes, programme{
			first: rankFirst.Order,
			group: floorListGroup{
				Key:         floorProgrammeKeyPrefix + id,
				Title:       title,
				Rows:        ordered,
				BlockerLine: floorBlockerLineOf(ordered),
				Progress:    progress,
				MergedLine:  fmt.Sprintf("%d of %d merged", merged, len(ordered)),
			},
		})
	}
	sort.SliceStable(programmes, func(i, j int) bool {
		if byRank := floorCompareQueueRank(programmes[i].first, programmes[j].first); byRank != 0 {
			return byRank < 0
		}
		return programmes[i].group.Title < programmes[j].group.Title
	})

	groups := make([]floorListGroup, 0, len(programmes)+1)
	for _, entry := range programmes {
		groups = append(groups, entry.group)
	}
	if otherGroup, ok := floorOtherWork(other); ok {
		groups = append(groups, otherGroup)
	}
	return groups
}

// floorOtherWork is the items with no submission, as the last group of the
// Programme grouping.
func floorOtherWork(rows []floorRow) (floorListGroup, bool) {
	ordered := append([]floorRow(nil), rows...)
	if len(ordered) == 0 {
		return floorListGroup{}, false
	}
	sort.SliceStable(ordered, func(i, j int) bool { return floorByQueueRank(ordered[i], ordered[j]) < 0 })
	return floorListGroup{Key: floorOtherWorkGroupKey, Title: "Other work items", Rows: ordered}, true
}

// floorBlockerLineOf is "Blocked on you: <title> holds <n> more", when a member
// of the programme waits on a person and other members need it (D4).
func floorBlockerLineOf(members []floorRow) string {
	for _, row := range members {
		if row.Group != floorWaitYou {
			continue
		}
		id := row.Order.Item.ID
		held := 0
		for _, other := range members {
			if other.Order.Item.ID == id {
				continue
			}
			for _, need := range other.Order.Item.Needs {
				if need == id {
					held++
					break
				}
			}
		}
		if held == 0 {
			continue
		}
		title := floorTitleOf(row.Order)
		if held == 1 {
			return fmt.Sprintf("Blocked on you: %s holds 1 more", title)
		}
		return fmt.Sprintf("Blocked on you: %s holds %d more", title, held)
	}
	return ""
}

// floorByStage is the Stage grouping (D4): the old assembly line as groups, then
// the queue and today's merges.
func floorByStage(rows []floorRow) []floorListGroup {
	var groups []floorListGroup
	for stage := floorStagePlan; stage <= floorStageReady; stage++ {
		var members []floorRow
		for _, row := range rows {
			if row.Group == floorWaitQueued || row.Group == floorWaitMerged {
				continue
			}
			if row.Order.Stage == stage {
				members = append(members, row)
			}
		}
		ordered := floorOrdered(members)
		if len(ordered) == 0 {
			continue
		}
		groups = append(groups, floorListGroup{
			Key:   floorStageKeyPrefix + stage.name(),
			Title: stage.title(),
			Rows:  ordered,
		})
	}
	tails := []struct {
		key   string
		title string
		group floorWaitGroup
	}{
		{floorStageQueuedGroupKey, "Queued", floorWaitQueued},
		{floorStageMergedGroupKey, "Merged today", floorWaitMerged},
	}
	for _, tail := range tails {
		var members []floorRow
		for _, row := range rows {
			if row.Group == tail.group {
				members = append(members, row)
			}
		}
		ordered := floorOrdered(members)
		if len(ordered) == 0 {
			continue
		}
		groups = append(groups, floorListGroup{Key: tail.key, Title: tail.title, Rows: ordered})
	}
	return groups
}

// floorAttentionLine is the Floor header's attention line (factory-legibility
// D10): counts that are not zero, joined with " · ", or "Nothing on the floor"
// when all are.
//
// It answers "what needs me?" rather than "how many are there?": an order that
// needs the person, one waiting on checks and one running are each counted once,
// and a running order whose item is `checking` is counted as waiting on checks
// (its turn is over until the checks answer). Queued is the exception: it counts
// every item the host has queued whether or not it also needs the person,
// because how deep the queue is and what needs answering now are different
// questions.
func floorAttentionLine(orders []floorOrder) string {
	needsYou, waiting, running, queued := 0, 0, 0, 0
	for _, order := range orders {
		checking := order.Item.State == "checking"
		switch {
		case order.Status == floorNeedsYou:
			needsYou++
		case checking:
			waiting++
		}
		if order.Status == floorRunning && !checking {
			running++
		}
		if order.Item.State == "queued" {
			queued++
		}
	}
	var parts []string
	if needsYou > 0 {
		parts = append(parts, fmt.Sprintf("%d need you", needsYou))
	}
	if waiting > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting on checks", waiting))
	}
	if running > 0 {
		parts = append(parts, fmt.Sprintf("%d running", running))
	}
	if queued > 0 {
		parts = append(parts, fmt.Sprintf("%d queued", queued))
	}
	if len(parts) == 0 {
		return "Nothing on the floor"
	}
	return strings.Join(parts, " · ")
}

// floorOrders reads the items the bridge served as the list's orders: each
// item's stage, thread status and one-line summary are the Studio's own
// derivations, copied here so a row says what the Floor says.
func floorOrders(host string, items []contract.FactoryItemSummary, statuses map[string]contract.FactoryItemStatus, queue *contract.FactoryQueueStatus) []floorOrder {
	waiting := make(map[string]string, len(items))
	asks := make(map[string]*contract.FactoryWorkerAsk, len(items))
	if queue != nil {
		for _, entry := range queue.Items {
			if floorWaitsOnScheduler(entry.Waiting) ||
				(floorWaitsOnPerson(entry.Waiting) && entry.Ask != nil) {
				waiting[entry.ItemID] = entry.Waiting
				if entry.Ask != nil {
					asks[entry.ItemID] = entry.Ask
				}
			}
		}
	}
	titles := make(map[string]string, len(items))
	for _, item := range items {
		titles[item.ID] = item.Title
	}
	orders := make([]floorOrder, 0, len(items))
	for _, item := range items {
		status, known := statuses[item.ID]
		held := known && status.Held != nil
		reason := waiting[item.ID]
		stage := floorStageOf(item)
		threadStatus := floorThreadStatusOf(item, held, reason)
		order := floorOrder{
			Host:    host,
			Item:    item,
			Stage:   stage,
			Status:  threadStatus,
			Summary: floorSummaryLabel(item, stage, threadStatus, held, floorQueueReason(waiting, items, item.ID)),
		}
		if floorWaitsOnPerson(reason) {
			order.WorkerAsk = asks[item.ID]
		}
		orders = append(orders, order)
	}
	return orders
}

// floorStageOf is the stage item is at (work_item_model.dart's stageOf).
func floorStageOf(item contract.FactoryItemSummary) floorStage {
	switch item.State {
	case "draft", "queued", "preparing":
		return floorStagePlan
	case "implementing", "repairing":
		return floorStageImplement
	case "checking":
		return floorStageChecks
	case "reviewing":
		return floorStageReview
	case "ready":
		return floorStageReady
	case "needs_input", "recovering":
		return floorInterruptedStage(item)
	case "stopping", "stopped", "closed", "discarded":
		return floorEndStage(item)
	}
	// A state this build does not know is shown under Plan rather than hidden,
	// because an item that vanished from every stage would be work nobody can
	// see.
	return floorStagePlan
}

// floorInterruptedStage is the stage an interrupting state kept: the one the
// bridge recorded, or the one an item with a round was necessarily at.
func floorInterruptedStage(item contract.FactoryItemSummary) floorStage {
	switch item.Stage {
	case "plan":
		return floorStagePlan
	case "checks":
		return floorStageChecks
	case "review":
		return floorStageReview
	case "ready":
		return floorStageReady
	case "implement":
		return floorStageImplement
	}
	// An interrupting state is past planning by definition: the item was
	// approved and a worker was running when it was interrupted.
	return floorStageImplement
}

// floorEndStage is the stage an ending item is drawn at: the one the bridge
// recorded, or the first one when it recorded none.
func floorEndStage(item contract.FactoryItemSummary) floorStage {
	switch item.Stage {
	case "implement":
		return floorStageImplement
	case "checks":
		return floorStageChecks
	case "review":
		return floorStageReview
	case "ready":
		return floorStageReady
	}
	return floorStagePlan
}

// floorThreadStatusOf is what the item's thread dot says (work_item_model.dart's
// statusOfItem). held says a daemon update holds the item's next step; waiting
// is the queue's reason it waits. Either way nothing runs for it then.
func floorThreadStatusOf(item contract.FactoryItemSummary, held bool, waiting string) floorThreadStatus {
	stopped := item.State == "stopped"
	paused := held || floorWaitsOnScheduler(waiting)
	// A merge asked for or just landed changes nothing until the item closes,
	// whatever a status read before it says of a person or a worker.
	if item.Hold == nil && item.State == "ready" && item.Decision == nil &&
		(floorActiveMerge(item) != nil || floorMergeLanded(item)) {
		return floorReady
	}
	if floorMergeFailed(item) {
		return floorNeedsYou
	}
	if floorWaitsForChecksItself(item) {
		if paused {
			return floorIdle
		}
		return floorRunning
	}
	if item.Decision != nil || floorWaitsOnPerson(waiting) || item.State == "draft" || item.State == "needs_input" {
		return floorNeedsYou
	}
	if item.State == "ready" {
		return floorReady
	}
	if stopped && item.Completion != nil && item.Completion.StopState == "failed" {
		return floorFailed
	}
	if item.State == "closed" || item.State == "discarded" || stopped || paused {
		return floorIdle
	}
	return floorRunning
}

// floorWaitsForChecksItself reports whether the item only waits for its checks,
// which the factory keeps reading itself: a wait is never a question for the
// person.
func floorWaitsForChecksItself(item contract.FactoryItemSummary) bool {
	return item.Decision != nil && item.Decision.Kind == "ci_wait" && item.State != "stopping"
}

// floorWaitsOnPerson reports whether a queue reason says the item waits on a
// person.
func floorWaitsOnPerson(waiting string) bool {
	return strings.TrimSpace(waiting) == contract.FactoryWaitingPerson
}

// floorWaitsOnScheduler reports whether a queue reason means the item's next
// step waits on the scheduler rather than on a worker.
func floorWaitsOnScheduler(waiting string) bool {
	switch strings.TrimSpace(waiting) {
	case "lane", "need", "not_alongside", "disk", "provider", "slot":
		return true
	}
	return false
}

// floorQueueReason is why a waiting item waits, in the queue's words, for the
// summary line's sake: nil when the queue names no reason for it.
func floorQueueReason(waiting map[string]string, items []contract.FactoryItemSummary, id string) string {
	reason, ok := waiting[id]
	if !ok {
		return ""
	}
	switch strings.TrimSpace(reason) {
	case "lane":
		return "Waiting for a lane"
	case "need":
		return "Waiting for a need"
	case "disk":
		return "Waiting for disk"
	case "slot":
		return "Waiting for an agent slot"
	case "provider":
		return "Waiting for a model provider"
	}
	return ""
}

// floorSummaryLabel is the card's one line about what the item is doing now
// (floor_model.dart's _summaryLabel), which the Working and Checks rows show.
func floorSummaryLabel(item contract.FactoryItemSummary, stage floorStage, status floorThreadStatus, held bool, waitWords string) string {
	if decision := item.Decision; decision != nil {
		if question := strings.TrimSpace(decision.Question); question != "" {
			return question
		}
		if reason := strings.TrimSpace(decision.Reason); reason != "" {
			return reason
		}
		return "Decision needed"
	}
	// What the item is doing about a conflict, or that its merge failed, is the
	// most useful thing the card can say: the stage's own words would say the
	// checks are pending, or that the work is ready, and neither is true.
	if floorConflictRepairing(item) {
		return "Resolving a conflict with the base branch"
	}
	if stage == floorStageReady && floorActiveMerge(item) != nil {
		return "Merging"
	}
	if stage == floorStageReady && floorStoppedMergeOf(item) {
		return "Merge failed"
	}
	if stage == floorStageReady {
		if receipt, ok := floorCompletionReceipt(item); ok {
			if receipt.Merged {
				return "Merged"
			}
			return "Complete"
		}
	}
	if held {
		return floorHeldForUpdateWords
	}
	// An order the scheduler holds back says why, not the stage it is at:
	// "Reviewing" on an order whose reviewer has finished and whose implementer
	// waits for a partner's lane reads as work in progress.
	if waitWords != "" && (status == floorIdle || status == floorNeedsYou) {
		return waitWords
	}
	if item.State == "repairing" || status == floorFailed {
		rounds := len(item.Rounds)
		maxRounds := item.Draft.Config.MaxRounds
		if len(item.Approvals) > 0 {
			maxRounds = item.Approvals[len(item.Approvals)-1].Config.MaxRounds
		}
		return fmt.Sprintf("Repair %d/%d", rounds, maxRounds)
	}
	switch stage {
	case floorStagePlan:
		if item.State == "draft" {
			return "Draft"
		}
		return "Planning"
	case floorStageImplement:
		return "Implementing"
	case floorStageChecks:
		if floorChecksWaitIsLong(item) {
			return floorChecksWaitLongWords
		}
		return floorChecksWords(item)
	// The reviewer starts when the factory pushes, so the checks of the head it
	// reads may still be running: the card says both (design C3, decision 5).
	case floorStageReview:
		if floorChecksRunBesideReview(item) {
			return floorReviewingWithChecksWords
		}
		return "Reviewing"
	default:
		return "Ready"
	}
}

// floorHeldForUpdateWords is what an item says while the daemon is being
// updated and its next step, which the factory has recorded, has not started.
const floorHeldForUpdateWords = "Waiting for the daemon update"

// floorReviewingWithChecksWords is what a reviewing item is called when the
// forge is still running the checks of the head being reviewed.
const floorReviewingWithChecksWords = "Reviewing · checks running"

// floorChecksWaitLongWords is what a wait that outlasted its allowance says:
// still the factory's, and not the person's.
const floorChecksWaitLongWords = "Checks are taking a while; still waiting"

// floorChecksWords is how far an item's latest round's checks have got, in the
// design system's words.
func floorChecksWords(item contract.FactoryItemSummary) string {
	total, passed, failed := floorChecksProgress(item)
	if total == 0 {
		return "Waiting for checks to start"
	}
	noun := "checks"
	if total == 1 {
		noun = "check"
	}
	base := fmt.Sprintf("%d of %d %s passed", passed, total, noun)
	if failed > 0 {
		return fmt.Sprintf("%s · %d failed", base, failed)
	}
	return base
}

// floorChecksProgress is how far the checks of an item's latest round have got:
// its total, how many passed and how many failed.
func floorChecksProgress(item contract.FactoryItemSummary) (total, passed, failed int) {
	if len(item.Rounds) == 0 {
		return 0, 0, 0
	}
	round := item.Rounds[len(item.Rounds)-1]
	if round.CI == nil || len(round.CI.Checks) == 0 {
		return 0, 0, 0
	}
	for _, check := range round.CI.Checks {
		total++
		switch floorCheckStateOf(check) {
		case "passed":
			passed++
		case "failed":
			failed++
		}
	}
	return total, passed, failed
}

// floorCheckStateOf classifies one wire check: only a finished conclusion can
// pass or fail, and anything else is still on its way.
func floorCheckStateOf(check contract.FactoryCheck) string {
	switch check.Conclusion {
	case "success", "neutral", "skipped":
		return "passed"
	case "":
		if check.Status == "in_progress" || check.Status == "queued" {
			return "running"
		}
		return "pending"
	}
	return "failed"
}

// floorChecksRunBesideReview reports whether the item's reviewer is reading the
// head while the forge still runs that head's checks (design C3, decision 5).
func floorChecksRunBesideReview(item contract.FactoryItemSummary) bool {
	if item.State != "reviewing" || len(item.Rounds) == 0 {
		return false
	}
	round := item.Rounds[len(item.Rounds)-1]
	if round.CI == nil {
		return false
	}
	for _, check := range round.CI.Checks {
		switch floorCheckStateOf(check) {
		case "running", "pending":
			return true
		}
	}
	return false
}

// floorChecksWaitIsLong reports whether the checks of the head the item last
// pushed have been pending longer than the item's wait allowance, as the
// bridge's journal says it once (`ci_wait`). The wait goes on by itself; this
// only says it is long.
func floorChecksWaitIsLong(item contract.FactoryItemSummary) bool {
	found := -1
	for i, event := range item.History {
		if event.Kind == "ci_wait" {
			found = i
		}
	}
	if found < 0 || item.State != "checking" {
		return false
	}
	for _, event := range item.History[found+1:] {
		if event.Kind == "effect_completed" &&
			(event.Message == "publish" || event.Message == "restack" || event.Message == "update") {
			return false
		}
	}
	return true
}

// floorConflictRepairing reports whether the factory is resolving a conflict
// with the base itself, so the item asks nothing (work_item_model.dart's
// conflictOfItem).
func floorConflictRepairing(item contract.FactoryItemSummary) bool {
	found := -1
	for i, event := range item.History {
		if floorConflictEvent(event.Kind) {
			found = i
		}
	}
	if found < 0 {
		return false
	}
	switch item.State {
	case "draft", "stopped", "stopping", "closed", "discarded":
		return false
	case "ready":
		merge, drafted := -1, -1
		for i, event := range item.History {
			if event.Kind == "completion_merge_conflict" {
				merge = i
			}
			if event.Kind == "ready_conflicting" {
				drafted = i
			}
		}
		if merge < 0 || merge < drafted {
			return false
		}
	}
	// A conflict is over once the repair published its head: checks and review
	// follow as they do after any round.
	for _, event := range item.History[found+1:] {
		if event.Kind == "effect_completed" && event.Message == "publish" {
			return false
		}
	}
	return item.Decision == nil
}

// floorConflictEvent reports whether kind records a conflict being found.
func floorConflictEvent(kind string) bool {
	switch kind {
	case "pr_conflicting", "restack_conflict", "ready_conflicting", "completion_merge_conflict":
		return true
	}
	return false
}

// floorStoppedMergeOf reports whether a merge batch stopped on a failed or
// uncertain step: the person pressed a merge and nothing landed.
func floorStoppedMergeOf(item contract.FactoryItemSummary) bool {
	if item.Completion == nil || item.Completion.Batch == nil {
		return false
	}
	batch := item.Completion.Batch
	if batch.State != "stopped" {
		return false
	}
	for _, step := range batch.Steps {
		if step.State == "failed" || step.State == "uncertain" {
			return true
		}
	}
	return false
}

// floorReceipt is a finished completion or merge batch on an item: what landed,
// so a row acknowledges the merge rather than saying the work is still going.
type floorReceipt struct {
	Title  string
	Merged bool
}

// floorCompletionReceipt is the completion or merge outcome item reached, and
// false while open with no completed merge batch (work_item_model.dart's
// completionReceiptOf).
func floorCompletionReceipt(item contract.FactoryItemSummary) (floorReceipt, bool) {
	completion := item.Completion
	if completion == nil {
		return floorReceipt{}, false
	}
	complete := completion.Status == "complete"
	batch := completion.Batch
	batchComplete := batch != nil && batch.State == "complete"
	if !complete && !batchComplete {
		return floorReceipt{}, false
	}

	var mergedNumbers []int
	if batchComplete {
		for _, step := range batch.Steps {
			if step.State == "confirmed" {
				mergedNumbers = append(mergedNumbers, step.Number)
			}
		}
	}
	merged := batchComplete
	if !merged {
		for _, pr := range item.PRs {
			if pr.State == "merged" {
				merged = true
				break
			}
		}
	}
	if !merged && completion != nil {
		for _, link := range completion.Links {
			if link.PR.State == "merged" {
				merged = true
				break
			}
		}
	}

	prs := "pull request"
	if len(mergedNumbers) > 0 {
		numbers := make([]string, 0, len(mergedNumbers))
		for _, number := range mergedNumbers {
			numbers = append(numbers, fmt.Sprintf("#%d", number))
		}
		prs = strings.Join(numbers, ", ")
	}
	var title string
	switch {
	case batchComplete && complete:
		title = fmt.Sprintf("Merged %s and completed", prs)
	case batchComplete:
		title = fmt.Sprintf("Merged %s", prs)
	case merged:
		title = "Merged and completed"
	default:
		title = "Completed"
	}
	return floorReceipt{Title: title, Merged: merged}, true
}
