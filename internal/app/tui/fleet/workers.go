package fleet

// The Floor's workers section (Floor design D1, plan 4 task 1): the factory's
// own workers, the fleet's own sessions beside them, the host's lanes and the
// parked workers of the items still in flight, under the attention list and
// collapsed to one summary line by default.
//
// This is a port of the Studio's `app/lib/src/model/rack_model.dart`, and of the
// parts of `floor_model.dart` that its queue projection and its health rows are
// written from, copied rather than redesigned (D3, D4): the facts the summary
// line says, the order the slots are drawn in and the way parked sessions are
// folded away are the Studio's. Nothing here decides anything the bridge
// decides (D2): a worker's state is what its own record and the fleet's report
// of its agent say, and a lane is what the queue says.

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// floorRackSlot is one row of the workers section: a live worker, a lane of the
// host's queue, or a parked worker of an item still in flight (the Studio's
// `RackSlot`).
type floorRackSlot struct {
	// Lane marks a lane of the host's queue rather than a worker, and Free one
	// no order holds.
	Lane   bool
	Free   bool
	Number int

	Host string
	// Role is what the worker is, in the Studio's words: "Implementer",
	// "Reviewer", "Planner", "Agent".
	Role    string
	AgentID string
	ItemID  string
	Title   string
	// ProjectRoot is the item's project, so ⏎ opens the worker's session in the
	// right one.
	ProjectRoot string

	Status floorThreadStatus
	Parked bool

	// Summary is one line about what the worker is doing now — its live
	// activity, or the last thing it did while it is idle. Empty when the agent
	// has not been heard from: an agent that said nothing has no summary rather
	// than a guess.
	Summary string
	// RanFor is how long the worker has run, in the design system's words ("8m",
	// "2h 15m"), or empty when neither its spawn record nor its agent says when
	// it started.
	RanFor string

	// ItemNeedsYou is whether the worker's item waits on the person. It is what
	// puts a parked worker ahead of the others, as it does in the Studio's rack.
	ItemNeedsYou bool

	// lastActive is what a parked slot is ordered by; it is not drawn, because a
	// parked worker is not changing.
	lastActive time.Time
	hasActive  bool
}

// floorRackSlots is the workers section's slots in the Studio's order: the live
// workers first, then the lanes of the host's queue, then the parked workers
// (buildWorkerRack's `all` and `_projectQueue`'s lanes).
//
// orders is the Floor's own list — every open item and today's merges — so a
// worker of an item that ended is not drawn, exactly as the Studio skips a
// historical item (isHistoricalItem). agents is the fleet's own report of every
// session on host, and claimed names the agents the factory's items hold: what
// the items do not claim is a session of the person's own, and the Studio's rack
// lists the running and waiting ones beside the workers rather than leaving them
// out (buildWorkerRack's independentAgents).
func floorRackSlots(host string, orders []floorOrder, agents []contract.AgentStatus, claimed map[string]bool, queue *contract.FactoryQueueStatus, now time.Time) []floorRackSlot {
	byAgent := make(map[string]contract.AgentStatus, len(agents))
	for _, a := range agents {
		byAgent[a.ID] = a
	}
	// Every agent an item has ever held is a worker, not the person's own: a
	// historical worker started again by hand is still the factory's
	// (factory_store.dart's workerAgentIds).
	seenAgentIDs := make(map[string]bool, len(claimed))
	for id := range claimed {
		seenAgentIDs[id] = true
	}

	var live []floorRackSlot
	var parked []floorRackSlot
	liveAgents := make(map[string]bool)
	parkedAgents := make(map[string]bool)
	for _, order := range orders {
		item := order.Item
		for _, worker := range item.Workers {
			if worker.AgentID == "" {
				continue
			}
			seenAgentIDs[worker.AgentID] = true
			if worker.Parked {
				if parkedAgents[worker.AgentID] {
					continue
				}
				parkedAgents[worker.AgentID] = true
				parked = append(parked, floorParkedSlot(order, worker, byAgent[worker.AgentID], now))
				continue
			}
			if liveAgents[worker.AgentID] {
				continue
			}
			liveAgents[worker.AgentID] = true
			live = append(live, floorLiveSlot(order, worker, byAgent, now))
		}
	}

	// A worker is parked on one item at a time; one that is live elsewhere is
	// not listed again as resting.
	kept := parked[:0]
	for _, slot := range parked {
		if liveAgents[slot.AgentID] {
			continue
		}
		kept = append(kept, slot)
	}
	parked = kept

	// The fleet's own sessions, which no item holds: a running or waiting one
	// is a worker of the floor too, and the Studio's rack lists it in the live
	// group as "Planner" or "Agent" (buildWorkerRack's independentAgents). The
	// rack keeps the agents statusOfAgent reports running or needs-you, and
	// needs-you covers a pending request as well as either awaiting state.
	for _, agent := range agents {
		if agent.ID == "" || seenAgentIDs[agent.ID] {
			continue
		}
		if agent.Status != contract.AgentRunning && !floorAgentNeedsYou(agent) {
			continue
		}
		seenAgentIDs[agent.ID] = true
		liveAgents[agent.ID] = true
		live = append(live, floorIndependentSlot(host, agent, now))
	}

	sort.SliceStable(live, func(i, j int) bool {
		if a, b := floorStatusRank(live[i].Status), floorStatusRank(live[j].Status); a != b {
			return a < b
		}
		if live[i].Host != live[j].Host {
			return live[i].Host < live[j].Host
		}
		return live[i].AgentID < live[j].AgentID
	})
	// The most relevant parked workers come first: the ones whose item waits on
	// the person, then the most recently active, with the host, the item and the
	// agent as the tie-break so the order never shuffles.
	sort.SliceStable(parked, func(i, j int) bool {
		a, b := parked[i], parked[j]
		if a.ItemNeedsYou != b.ItemNeedsYou {
			return a.ItemNeedsYou
		}
		if a.hasActive && b.hasActive && !a.lastActive.Equal(b.lastActive) {
			return a.lastActive.After(b.lastActive)
		}
		if a.hasActive != b.hasActive {
			return a.hasActive
		}
		if a.Host != b.Host {
			return a.Host < b.Host
		}
		if a.ItemID != b.ItemID {
			return a.ItemID < b.ItemID
		}
		return a.AgentID < b.AgentID
	})

	slots := make([]floorRackSlot, 0, len(live)+len(parked)+2)
	slots = append(slots, live...)
	slots = append(slots, floorLaneSlots(queue, orders)...)
	slots = append(slots, parked...)
	return slots
}

// floorLiveSlot is one running worker's slot: the item it works for, the role it
// holds, what it is doing and how long it has run.
func floorLiveSlot(order floorOrder, worker contract.FactoryWorker, byAgent map[string]contract.AgentStatus, now time.Time) floorRackSlot {
	agent, heard := byAgent[worker.AgentID]
	var agentPtr *contract.AgentStatus
	if heard {
		agentPtr = &agent
	}
	slot := floorRackSlot{
		Host:        order.Host,
		Role:        floorRoleLabel(worker.Role),
		AgentID:     worker.AgentID,
		ItemID:      order.Item.ID,
		Title:       floorTitleOf(order),
		ProjectRoot: order.Item.ProjectRoot,
		Status:      floorWorkerSlotStatus(order, worker, agentPtr),
		Summary:     floorWorkerSummary(agentPtr),
	}
	// A busy worker's age is how long it has run, timed from its spawn record. A
	// worker that is not busy has stopped running: its age is when it last
	// changed, as the Studio's card ages a worker that has gone quiet.
	if agentPtr != nil && !floorAgentBusy(*agentPtr) {
		if at, ok := floorAgentActiveAt(*agentPtr); ok {
			slot.RanFor = floorDurationLabel(now.Sub(at))
			return slot
		}
	}
	if started, ok := floorWorkerStartedAt(order.Item, worker, agentPtr); ok {
		slot.RanFor = floorDurationLabel(now.Sub(started))
	}
	return slot
}

// floorParkedSlot is one parked worker's slot: its runtime is stopped and its
// session saved, and its item resumes it when it needs it. It is shown so its
// work stays reachable, and it is not running.
func floorParkedSlot(order floorOrder, worker contract.FactoryWorker, agent contract.AgentStatus, now time.Time) floorRackSlot {
	slot := floorRackSlot{
		Host:        order.Host,
		Role:        floorRoleLabel(worker.Role),
		AgentID:     worker.AgentID,
		ItemID:      order.Item.ID,
		Title:       floorTitleOf(order),
		ProjectRoot: order.Item.ProjectRoot,
		Status:      floorIdle,
		Parked:      true,
		Summary:     floorParkedWords,
		// A parked worker is the person's move only when its item waits on them,
		// which the item's own status says.
		ItemNeedsYou: order.Status == floorNeedsYou,
	}
	// A parked worker is not changing, so it shows no age: when it was last
	// active is only what the group is ordered by.
	if at, ok := floorAgentActiveAt(agent); ok {
		slot.lastActive, slot.hasActive = at, true
	} else if at := order.Item.UpdatedAt; at.Year() > 2000 {
		slot.lastActive, slot.hasActive = at, true
	}
	return slot
}

// floorParkedWords is what a parked worker says instead of an activity: it is
// resting, and its conversation is kept.
const floorParkedWords = "Parked · session saved"

// floorIndependentSlot is one of the fleet's own sessions, which no item holds
// (buildWorkerRack's independentAgents): the Studio draws it in the live group
// with its planning role, its item-less row and what it is doing. The fleet's
// report is all there is to go on, so its state is its own status — running or
// waiting on a person — and its age is when it last changed, because a session
// the factory did not spawn has no spawn record to time it from.
func floorIndependentSlot(host string, agent contract.AgentStatus, now time.Time) floorRackSlot {
	role := "Agent"
	if agent.Planning {
		role = "Planner"
	}
	status := floorRunning
	if floorAgentNeedsYou(agent) {
		status = floorNeedsYou
	}
	slot := floorRackSlot{
		Host:        host,
		Role:        role,
		AgentID:     agent.ID,
		ProjectRoot: agent.Project,
		Status:      status,
		Summary:     floorWorkerSummary(&agent),
	}
	if at, ok := floorAgentActiveAt(agent); ok {
		slot.RanFor = floorDurationLabel(now.Sub(at))
	}
	return slot
}

// floorLaneSlots is one slot per lane the host's queue runs, filled or free, in
// lane order (the Studio's `_projectQueue`).
func floorLaneSlots(queue *contract.FactoryQueueStatus, orders []floorOrder) []floorRackSlot {
	if queue == nil || queue.Lanes <= 0 {
		return nil
	}
	titleOf := make(map[string]string, len(orders))
	rootOf := make(map[string]string, len(orders))
	for _, order := range orders {
		titleOf[order.Item.ID] = floorTitleOf(order)
		rootOf[order.Item.ID] = order.Item.ProjectRoot
	}
	var holding []contract.FactoryQueueEntry
	for _, entry := range queue.Items {
		if entry.Lane {
			holding = append(holding, entry)
		}
	}
	slots := make([]floorRackSlot, 0, queue.Lanes)
	for i := 0; i < queue.Lanes; i++ {
		if i >= len(holding) {
			slots = append(slots, floorRackSlot{Lane: true, Free: true, Number: i + 1, Host: ""})
			continue
		}
		entry := holding[i]
		slots = append(slots, floorRackSlot{
			Lane:        true,
			Number:      i + 1,
			ItemID:      entry.ItemID,
			Title:       titleOf[entry.ItemID],
			ProjectRoot: rootOf[entry.ItemID],
		})
	}
	return slots
}

// floorWorkerSlotStatus is a worker's state as the section draws it (the
// Studio's `_workerSlotStatus`): a decision on the worker's own step is the
// person's, else what the item's record says of the worker.
//
// The item's record cannot see a turn end: a reviewing item whose reviewer
// reported and went idle still reads as reviewing. The agent's own status is the
// truth about whether it is running, so an agent the fleet reports idle is never
// drawn as running.
func floorWorkerSlotStatus(order floorOrder, worker contract.FactoryWorker, agent *contract.AgentStatus) floorThreadStatus {
	if decision := order.Item.Decision; decision != nil {
		if decision.EffectID == worker.SpawnEffectID || worker.AgentID == floorSummaryWorkerIDOf(order.Item) {
			return floorNeedsYou
		}
	}
	recorded := floorStatusOfWorkerState(floorWorkerStateOf(order.Item, worker), order.Status)
	if recorded == floorRunning && agent != nil && !floorAgentBusy(*agent) {
		return floorIdle
	}
	return recorded
}

// floorWorkerState is what a worker's own record, from the item's effects, says
// it is doing (work_item_model.dart's WorkerState).
type floorWorkerState int

const (
	floorWorkerUnknown floorWorkerState = iota
	floorWorkerWorking
	floorWorkerFinished
	floorWorkerFailedState
	floorWorkerParkedState
)

// floorWorkerStateOf is the state worker's own record supports, from the item's
// effects: the bridge journals prepared, dispatched, completed and uncertain.
func floorWorkerStateOf(item contract.FactoryItemSummary, worker contract.FactoryWorker) floorWorkerState {
	if worker.Parked {
		return floorWorkerParkedState
	}
	for _, effect := range item.Effects {
		if effect.ID != worker.SpawnEffectID {
			continue
		}
		switch effect.Status {
		case "done", "completed":
			// A failure normally arrives as the outcome's error, so the report
			// check is defensive.
			if effect.Outcome != nil {
				if strings.TrimSpace(effect.Outcome.Error) != "" {
					return floorWorkerFailedState
				}
				if effect.Outcome.Report != nil && effect.Outcome.Report.Outcome == "failed" {
					return floorWorkerFailedState
				}
			}
			return floorWorkerFinished
		case "dispatched":
			return floorWorkerWorking
		}
		return floorWorkerUnknown
	}
	return floorWorkerUnknown
}

// floorStatusOfWorkerState is a worker state as the row's thread status, with
// unknown falling back to what the item's own status says.
func floorStatusOfWorkerState(state floorWorkerState, item floorThreadStatus) floorThreadStatus {
	switch state {
	case floorWorkerWorking:
		return floorRunning
	case floorWorkerFailedState:
		return floorFailed
	case floorWorkerFinished:
		return floorReady
	case floorWorkerParkedState:
		return floorIdle
	}
	return item
}

// floorSummaryWorkerIDOf is the agent an attestation on item names, from the
// slimmer record the list carries: the worker its last effect names while that
// effect is still dispatched or uncertain, and the item's latest worker
// otherwise (work_item_model.dart's workerIDOf, over the summary;
// floorWorkerIDOf reads the same field from the full one).
func floorSummaryWorkerIDOf(item contract.FactoryItemSummary) string {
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

// floorAgentNeedsYou reports whether the fleet reports the agent parked on a
// request for a person (thread_ref.dart's statusOfAgent): a pending request wins
// over everything, and either awaiting state is enough on its own — including
// awaiting-question, whose payload may not have reached the client yet.
func floorAgentNeedsYou(a contract.AgentStatus) bool {
	if a.Pending != nil {
		return true
	}
	return a.Status == contract.AgentAwaitingApproval || a.Status == contract.AgentAwaitingQuestion
}

// floorAgentBusy reports whether the fleet reports the agent as busy: running a
// turn, or parked on a request for a person (rack_model.dart's agentIsBusy,
// whose ThreadRef status is statusOfAgent's).
func floorAgentBusy(a contract.AgentStatus) bool {
	return a.Status == contract.AgentRunning || floorAgentNeedsYou(a)
}

// floorWorkerSummary is what a worker's slot says beyond its role and item (the
// Studio's `_extraOf`): its live activity, what it waits on, or the last thing
// it did. Empty for an agent that has not been heard from, rather than a guess.
func floorWorkerSummary(agent *contract.AgentStatus) string {
	if agent == nil {
		return ""
	}
	activity := strings.TrimSpace(agent.Activity)
	// A tool the agent reported is what it did last. While it runs, that is what
	// it is doing; once it is idle, it is only the last thing it did.
	if !floorAgentBusy(*agent) && activity != "" {
		return floorLastActivityWords + " " + activity
	}
	if title := strings.TrimSpace(agent.Title); title != "" {
		return title
	}
	switch {
	case floorAgentNeedsYou(*agent):
		return "Waiting for you"
	case agent.Status == contract.AgentRunning:
		return "Working"
	case agent.Status == contract.AgentIdle:
		if strings.TrimSpace(agent.Activity) == "" {
			return "Idle"
		}
	}
	return ""
}

// floorLastActivityWords is the words before the last thing an idle agent did,
// as the Studio's card writes them.
const floorLastActivityWords = "Last:"

// floorWorkerStartedAt is when a worker began: its spawn effect's record, which
// the item keeps, else when its agent last changed. Neither is guessed: an
// absent record is no run time at all.
func floorWorkerStartedAt(item contract.FactoryItemSummary, worker contract.FactoryWorker, agent *contract.AgentStatus) (time.Time, bool) {
	for _, effect := range item.Effects {
		if effect.ID != worker.SpawnEffectID {
			continue
		}
		if effect.CreatedAt.Year() > 2000 {
			return effect.CreatedAt, true
		}
		break
	}
	if agent != nil {
		return floorAgentActiveAt(*agent)
	}
	return time.Time{}, false
}

// floorAgentActiveAt is when the fleet says the agent last changed, or false
// when it never reported one: an update time the agent never reported is the
// epoch (or year 1), and it says nothing about when it last changed.
func floorAgentActiveAt(a contract.AgentStatus) (time.Time, bool) {
	if a.UpdatedAt.Year() <= 2000 {
		return time.Time{}, false
	}
	return a.UpdatedAt, true
}

// floorRoleLabel is a worker's role in words, capitalised as the Studio writes
// it: "Implementer", or "Worker" for a record that named none.
func floorRoleLabel(role string) string {
	trimmed := strings.TrimSpace(role)
	if trimmed == "" {
		return "Worker"
	}
	runes := []rune(strings.ToLower(trimmed))
	return strings.ToUpper(string(runes[0])) + string(runes[1:])
}

// floorStatusRank orders the live workers the way the Studio's rack does: what
// needs a person first, then what failed, what runs, what is ready and what is
// idle.
func floorStatusRank(status floorThreadStatus) int {
	switch status {
	case floorNeedsYou:
		return 0
	case floorFailed:
		return 1
	case floorRunning:
		return 2
	case floorReady:
		return 3
	}
	return 4
}

// floorRackSummaryFacts is the workers section's summary line (the Studio's
// RackSummary): the facts a person wants without opening it, most urgent first,
// with a count of zero left out.
type floorRackSummaryFacts struct {
	lanes     int
	lanesBusy int
	needsYou  int
	failed    int
	running   int
	idle      int
	parked    int
}

// floorSummarizeRack counts the slots and their lanes into the summary's facts.
func floorSummarizeRack(slots []floorRackSlot) floorRackSummaryFacts {
	var s floorRackSummaryFacts
	for _, slot := range slots {
		if slot.Lane {
			s.lanes++
			if !slot.Free {
				s.lanesBusy++
			}
			continue
		}
		if slot.Parked {
			s.parked++
			continue
		}
		switch slot.Status {
		case floorNeedsYou:
			s.needsYou++
		case floorFailed:
			s.failed++
		case floorRunning:
			s.running++
		default:
			s.idle++
		}
	}
	return s
}

// facts is the summary's counts as words: "8 of 8 lanes busy", "1 needs you",
// "5 running", "31 parked".
func (s floorRackSummaryFacts) facts() []string {
	var out []string
	if s.lanes > 0 {
		out = append(out, fmt.Sprintf("%d of %d lanes busy", s.lanesBusy, s.lanes))
	}
	if s.needsYou > 0 {
		noun := "need"
		if s.needsYou == 1 {
			noun = "needs"
		}
		out = append(out, fmt.Sprintf("%d %s you", s.needsYou, noun))
	}
	if s.failed > 0 {
		out = append(out, fmt.Sprintf("%d failed", s.failed))
	}
	if s.running > 0 {
		out = append(out, fmt.Sprintf("%d running", s.running))
	}
	if s.idle > 0 {
		out = append(out, fmt.Sprintf("%d idle", s.idle))
	}
	if s.parked > 0 {
		out = append(out, fmt.Sprintf("%d parked", s.parked))
	}
	return out
}

// line is the summary as the line after the section's label: the facts joined,
// or "none running" when there are none to give.
func (s floorRackSummaryFacts) line() string {
	facts := s.facts()
	if len(facts) == 0 {
		return "none running"
	}
	return strings.Join(facts, " · ")
}

// floorDurationLabel is a duration in the design system's words: "45m",
// "8h 23m", "2d 3h" (the Studio's `_durationLabel`).
func floorDurationLabel(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	minutes := int(d/time.Minute) % 60
	if days := int(d / (24 * time.Hour)); days > 0 {
		hours := int(d/time.Hour) % 24
		if hours == 0 {
			return fmt.Sprintf("%dd", days)
		}
		return fmt.Sprintf("%dd %dh", days, hours)
	}
	if hours := int(d / time.Hour); hours > 0 {
		if minutes == 0 {
			return fmt.Sprintf("%dh", hours)
		}
		return fmt.Sprintf("%dh %dm", hours, minutes)
	}
	return fmt.Sprintf("%dm", int(d/time.Minute))
}
