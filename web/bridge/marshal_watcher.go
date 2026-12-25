package bridge

// The watcher's pure half (docs/marshal-always-on D5, D6, D7, MA-3 task 1):
// what in one factory read is worth telling, and whether an update is due now.
//
// It is pure so tests can pin it exactly: no store, no clock of its own, no
// reach into the factory. The pass that calls it owns the durable state, in
// watch.json, and the impure half of the work.

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// The pacing rules, the only constants a caller of the pure half needs (D6,
// D7).
const (
	// marshalCheckInterval is how often a check counts as one quiet check. A
	// check itself is every coordinator pass, and most of them find nothing,
	// so counting each would say "quiet" a hundred and forty-one times an
	// hour; counting one every five minutes is the line D18 draws.
	marshalCheckInterval = 5 * time.Minute
	// marshalGather is how long changes gather before they are told at all
	// (D6). An urgent skip below needs no gather: a stopped factory is worth
	// a second of silence, not sixty.
	marshalGather = 60 * time.Second
	// marshalUpdateGap is how long at least passes between two updates (D6).
	marshalUpdateGap = 5 * time.Minute
	// marshalPersonQuiet is how long the person must have said nothing before
	// an update may start (D7). A change that arrives while they are
	// mid-conversation waits for the quiet that follows.
	marshalPersonQuiet = 10 * time.Minute
	// marshalRoutineWait is the longest a routine change waits for something
	// worth waking the model for before it is told on its own (W3).
	marshalRoutineWait = time.Hour
)

// marshalWakes is the states entering which starts an update (W1).
var marshalWakes = map[string]bool{
	"needs_input": true,
	"recovering":  true,
	"stopped":     true,
	"ready":       true,
}

// marshalUpdateRequestPrefix opens the request id the bridge sends an update
// under, so its own sends are told apart from a person's words at the one
// place the receipt is written.
const marshalUpdateRequestPrefix = "upd-"

// marshalNotableMax is how many changes one update names in full. The rest are
// counted rather than listed, so a busy hour is one readable turn, not a
// journal dump.
const marshalNotableMax = 20

// marshalNotable is one change worth telling Marshal about, in the bridge's
// own words. ItemID and Title name the work; From and To are the states the
// change moved it through, both empty when it was made rather than moved;
// Detail is why this is notable, the bridge's words. Urgent marks the two
// that skip the wait: the scheduler stopping, and a pass stuck.
type marshalNotable struct {
	ItemID string
	Title  string
	From   string
	To     string
	Detail string
	Urgent bool
	// Quiet marks a change the person made themselves. It is held and told with the
	// next update, and does not start one.
	Quiet bool
	// Routine marks a step of the work itself. It is held and told with the
	// next update, and starts one only after marshalRoutineWait.
	Routine bool
}

// marshalNotableEnter is the closed set of states entering which is worth a
// sentence (D5); a non-committed item moving between every other state is the
// factory working, and does not wake the model.
var marshalNotableEnter = map[string]bool{
	"needs_input": true,
	"recovering":  true,
	"stopped":     true,
	"ready":       true,
	"closed":      true,
}

// marshalPace is the state the pacing rules read. FirstHeldAt is when the
// oldest change Marshal has not yet spoken was held, and RoutineHeldAt when
// the oldest routine hold began (W3); Busy is a turn of the conversation in
// flight; Paused is the person's pause of the watch (D9).
type marshalPace struct {
	FirstHeldAt, LastUpdateAt, LastPersonAt time.Time
	RoutineHeldAt                           time.Time
	Busy, Paused                            bool
}

// marshalNotableChanges compares one factory read with what was read before,
// and answers what in it is worth telling (D5).
//
// prev is the last state read per item; items is what the journal says moved
// since; committed names the items an open commitment watches. Entering a
// notable state is notable; any state change of a committed item is; the
// scheduler stopping or a pass being stuck is one urgent notable. An item read
// back at the state it was last read at came back within the window and is
// dropped; an item whose latest change was Marshal's own is not notable unless
// it is committed, because it does not need to hear about itself.
func marshalNotableChanges(prev map[string]string, items []FactoryItem, committed map[string]bool, health contract.FactoryHealth) []marshalNotable {
	out := []marshalNotable{}
	for _, item := range items {
		id := item.ID
		if strings.TrimSpace(id) == "" {
			continue
		}
		was := prev[id]
		now := item.State
		if now == was {
			// Read back where it was: a flap inside the window is not a story.
			continue
		}
		var n marshalNotable
		switch {
		case committed[id]:
			// Anything at all an open commitment watches is worth the person
			// knowing the model had it.
			n = marshalItemNotable(item, was)
		case marshalNotableEnter[now] && !marshalOwnChange(item):
			n = marshalItemNotable(item, was)
		default:
			continue
		}
		out = append(out, n)
	}
	if urgent, ok := marshalSchedulerNotable(health); ok {
		out = append(out, urgent)
	}
	return out
}

// marshalItemNotable words one item's change.
func marshalItemNotable(item FactoryItem, was string) marshalNotable {
	return marshalNotable{
		ItemID: item.ID,
		Title:  strings.TrimSpace(item.Title),
		From:   was,
		To:     item.State,
		Detail: marshalChangeWords(item.State, was),
	}
}

// marshalChangeWords is what the bridge says one state change is for, in its
// own words rather than the item's history.
func marshalChangeWords(to, was string) string {
	switch to {
	case "needs_input":
		return "it needs input from the person"
	case "recovering":
		return "the factory is recovering it"
	case "stopped":
		return "the work stopped"
	case "ready":
		return "its pull request is ready for review"
	case "closed":
		return "its work is closed"
	}
	if was == "" {
		return "it is " + to
	}
	return "it moved from " + was + " to " + to
}

// marshalOwnChange reports whether the item's latest change was Marshal's own
// act, and so needs no telling (D5): an operation the bridge's own limits
// admitted, with no person behind it, or a press of a card Marshal itself
// raised. Only the newest entry in the item's history is the one that made
// this read — an older entry's provenance says what moved it before, not what
// moved it now — and a newest entry with no provenance at all is not
// Marshal's own.
func marshalOwnChange(item FactoryItem) bool {
	if len(item.History) == 0 {
		return false
	}
	return marshalOwnProvenance(item.History[len(item.History)-1].Provenance)
}

// marshalPersonChange reports whether the item's latest change was the person's own
// act: its pull request was merged or closed, or they approved, paused, closed or
// answered it.
func marshalPersonChange(item FactoryItem) bool {
	if len(item.History) == 0 {
		return false
	}
	ev := item.History[len(item.History)-1]
	if marshalOwnProvenance(ev.Provenance) {
		return false
	}
	if item.State == "closed" {
		return true
	}
	switch ev.Kind {
	case "approve", "answer", "accept", "retry", "closed_by_person":
		return true
	case "stop_requested", "stopped":
		return !ev.Auto
	}
	return false
}

// marshalFinishesCommitment reports whether itemID is in an open commitment whose
// items are now all closed.
func marshalFinishesCommitment(itemID string, open [][]string, states map[string]string) bool {
	for _, items := range open {
		named := false
		for _, id := range items {
			if id == itemID {
				named = true
				break
			}
		}
		if !named {
			continue
		}
		allClosed := true
		for _, id := range items {
			if states[id] != "closed" {
				allClosed = false
				break
			}
		}
		if allClosed {
			return true
		}
	}
	return false
}

// marshalRoutine reports whether an item now in state to is routine news.
// finishes is whether its change closed the last item of an open commitment.
func marshalRoutine(to string, finishes bool) bool {
	return !finishes && !marshalWakes[to]
}

// marshalLoud counts the held changes that may start an update: those that
// are neither Quiet nor Routine.
func marshalLoud(held []marshalNotable) int {
	n := 0
	for _, h := range held {
		if !h.Quiet && !h.Routine {
			n++
		}
	}
	return n
}

// marshalSchedulerNotable is the one urgent notable a health read makes (D5,
// D6): the scheduler stopped, or a pass is stuck. A scheduler that is paused
// is a person's own halt of it and waiting is a start-up moment between the
// two, so neither wakes the model.
func marshalSchedulerNotable(health contract.FactoryHealth) (marshalNotable, bool) {
	switch health.Scheduler {
	case factorySchedulerStopped:
		return marshalNotable{
			Title:  "the factory scheduler",
			Detail: "the factory scheduler stopped: nothing moves until the daemon restarts",
			Urgent: true,
		}, true
	case factorySchedulerStuck:
		return marshalNotable{
			Title:  "the factory scheduler",
			Detail: "a factory pass is stuck and a person must look",
			Urgent: true,
		}, true
	}
	return marshalNotable{}, false
}

// marshalSchedulerClears reports whether one health read says the urgent
// scheduler condition is over, so its mention may be told again the next time
// it recurs.
func marshalSchedulerClears(health contract.FactoryHealth) bool {
	switch health.Scheduler {
	case factorySchedulerStopped, factorySchedulerStuck, "":
		return false
	}
	return true
}

// marshalUpdateDue answers whether an update should start now (D6, D7).
//
// Paused says no. Busy — a turn in flight — says no, urgently included: the
// changes are held and delivered together afterwards. The rest are due when
// the oldest change has waited out the gather, the last update is far enough
// in the past, and the person has been quiet long enough. An urgent change
// skips the wait, never the person.
func marshalUpdateDue(st marshalPace, held []marshalNotable, now time.Time) bool {
	if st.Paused || len(held) == 0 {
		return false
	}
	routineDue := !st.RoutineHeldAt.IsZero() && now.Sub(st.RoutineHeldAt) >= marshalRoutineWait
	if marshalLoud(held) == 0 && !routineDue {
		return false
	}
	if st.Busy {
		return false
	}
	for _, n := range held {
		if n.Urgent {
			if !personQuietSince(st.LastPersonAt, now) {
				return false
			}
			return true
		}
	}
	if !routineDue && (st.FirstHeldAt.IsZero() || now.Sub(st.FirstHeldAt) < marshalGather) {
		return false
	}
	if !st.LastUpdateAt.IsZero() && now.Sub(st.LastUpdateAt) < marshalUpdateGap {
		return false
	}
	return personQuietSince(st.LastPersonAt, now)
}

// personQuietSince reports whether the person's last word to the conversation
// is far enough behind now (D7). A person unknown to the conversation yet is
// quiet by definition.
func personQuietSince(lastPersonAt, now time.Time) bool {
	if lastPersonAt.IsZero() {
		return true
	}
	return now.Sub(lastPersonAt) >= marshalPersonQuiet
}

// coordinatorConversation is the primary conversation's session and its child's
// registry, as one pass or one send reaches them. A conversation with no task,
// no session yet or no live child resolves to none, and everything the caller
// would have done with it waits for it to run.
type coordinatorConversation struct {
	Task    contract.CoordinatorTask
	Session string
	Reg     *Registry
}

// coordinatorPrimaryConversation resolves the host's one Marshal conversation:
// the primary task, the session stored on it, and the registry of the live
// child its work directory holds.
func (s *Server) coordinatorPrimaryConversation(svc *coordinatorService) (coordinatorConversation, bool) {
	if s == nil || svc == nil {
		return coordinatorConversation{}, false
	}
	if s.fleet == nil {
		return coordinatorConversation{}, false
	}
	tasks, err := svc.store.List()
	if err != nil {
		return coordinatorConversation{}, false
	}
	var primary contract.CoordinatorTask
	found := false
	for _, task := range tasks {
		if task.Primary {
			primary, found = task, true
			break
		}
	}
	if !found || strings.TrimSpace(primary.SessionID) == "" {
		return coordinatorConversation{}, false
	}
	workDir, err := svc.store.WorkDir(primary.ID)
	if err != nil {
		return coordinatorConversation{}, false
	}
	pc := s.fleet.projectChild(workDir)
	if pc == nil {
		return coordinatorConversation{}, false
	}
	pc.mu.Lock()
	ready, reg := pc.ready, pc.reg
	pc.mu.Unlock()
	if !ready || reg == nil {
		return coordinatorConversation{}, false
	}
	// A turn starting or ending on the primary session changes whether the
	// always-on Marshal thread holds a provider lane (priority routing R7).
	reg.SetTurnObserver(func(string, bool) { s.refreshMarshalTurn() })
	return coordinatorConversation{Task: primary, Session: strings.TrimSpace(primary.SessionID), Reg: reg}, true
}

// marshalSlotRefreshInterval bounds how often the host's model configuration is
// read to learn the provider of the Marshal thread's model slot (priority
// routing R7).
const marshalSlotRefreshInterval = time.Minute

// marshalLaneSetup installs the factory's Marshal-turn seam and refreshes the
// provider the always-on Marshal thread is running on. It runs where the server
// has both the fleet and the coordinator.
func (s *Server) marshalLaneSetup(fleet *Fleet) {
	if s == nil || fleet == nil {
		return
	}
	controller := fleet.factory
	if controller == nil {
		if api, ok := s.factory.(*factoryAPI); ok {
			controller = api.controller
		}
	}
	if controller != nil {
		controller.SetMarshalTurn(s.marshalTurnNow)
	}
	s.refreshMarshalTurn()
}

// marshalTurnNow is the factory's seam: it reads only the atomic answer, never
// the coordinator store or a registry, because the controller calls it under
// its own lock.
func (s *Server) marshalTurnNow() string {
	if s == nil {
		return ""
	}
	p := s.marshalTurnProvider.Load()
	if p == nil {
		return ""
	}
	return *p
}

// marshalLanePass runs beside the watch pass: it refreshes whether the Marshal
// thread holds a lane now, and starts a model configuration read when one is
// due.
func (s *Server) marshalLanePass() {
	if s == nil {
		return
	}
	s.refreshMarshalTurn()
	s.marshalSlotPass()
}

// refreshMarshalTurn answers whether the always-on Marshal thread has a turn
// running and, if so, the provider of its model slot, and stores the answer for
// the factory's seam. The coordinator's store and the registry's lock are read
// here, never in the seam.
func (s *Server) refreshMarshalTurn() {
	if s == nil {
		return
	}
	provider := ""
	if svc, err := s.coordinatorAvailable(); err == nil {
		if conversation, ok := s.coordinatorPrimaryConversation(svc); ok && registrySessionBusy(conversation.Reg, conversation.Session) {
			if p := s.marshalSlotProvider.Load(); p != nil {
				provider = *p
			}
		}
	}
	s.marshalTurnProvider.Store(&provider)
}

// marshalThreadExists reports whether the coordinator holds a primary
// conversation with a session: only then can the always-on Marshal thread be
// running a turn.
func (s *Server) marshalThreadExists() bool {
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return false
	}
	tasks, err := svc.store.List()
	if err != nil {
		return false
	}
	for _, task := range tasks {
		if task.Primary && strings.TrimSpace(task.SessionID) != "" {
			return true
		}
	}
	return false
}

// marshalSlotPass reads the host's model configuration at most once a minute,
// on its own goroutine, one read at a time, keeping the last answer when a read
// fails. It keeps the provider of the marshal slot, or of the default when that
// is empty.
func (s *Server) marshalSlotPass() {
	if s == nil || s.fleet == nil {
		return
	}
	// The read outlives the pass that started it, so it runs on the fleet's
	// background context (which ends when the fleet closes), never on a pass's
	// own timeout: the pass returns and cancels its context at once.
	base := s.fleet.backgroundContext()
	if base == nil {
		return
	}
	if !s.marshalThreadExists() {
		// No always-on Marshal conversation exists, so no turn can hold a
		// lane: reading the model configuration would start the control
		// agent for an answer nothing can use.
		return
	}
	now := s.coordinatorNow()
	s.marshalSlotMu.Lock()
	if s.marshalSlotReading || (!s.marshalSlotReadAt.IsZero() && now.Sub(s.marshalSlotReadAt) < marshalSlotRefreshInterval) {
		s.marshalSlotMu.Unlock()
		return
	}
	s.marshalSlotReading = true
	s.marshalSlotMu.Unlock()
	go func() {
		defer func() {
			s.marshalSlotMu.Lock()
			s.marshalSlotReading = false
			s.marshalSlotReadAt = s.coordinatorNow()
			s.marshalSlotMu.Unlock()
		}()
		readCtx, cancel := context.WithTimeout(base, factoryEffectiveRoutingTimeout)
		defer cancel()
		raw, err := s.fleet.controlCall(readCtx, "config/get", nil, false)
		if err != nil {
			// Keep the last answer when a read fails.
			return
		}
		var cfg factoryModelConfig
		if json.Unmarshal(raw, &cfg) != nil {
			return
		}
		ref := strings.TrimSpace(cfg.Models.Marshal)
		if ref == "" {
			ref = strings.TrimSpace(cfg.Models.Default)
		}
		provider := ""
		if p, _, ok := parseBridgeModelRef(ref); ok {
			provider = p
		}
		s.marshalSlotProvider.Store(&provider)
		s.refreshMarshalTurn()
	}()
}

// registrySessionBusy reports whether one tracked session has a turn in
// flight (D7). The registry's own record is read under its lock; nothing
// outside the registry needed the flag before the watch did.
func registrySessionBusy(reg *Registry, id string) bool {
	if reg == nil || strings.TrimSpace(id) == "" {
		return false
	}
	reg.mu.Lock()
	defer reg.mu.Unlock()
	info, ok := reg.sessions[id]
	return ok && info.Busy
}

// coordinatorWatchPass is the watch's one pass (MA-3 task 2): read the
// factory's changes since the watcher's own cursor, decide what is notable,
// and hold what is worth telling until an update says it.
//
// The pass runs beside the coordinator worker's, after decisions are lapsed
// (MA-2), and uses no model: a check that finds nothing is one quiet check
// (D5). A pass with no change writes nothing except a check time, at most
// once per check interval. The first pass ever records the current state of
// everything and tells nothing, so what Marshal speaks first is a change,
// not the journal — whatever the factory held then, even nothing at all.
//
// The pass reads, advances and writes the watch's state in one section under
// the store's mutex: a pause the person makes (D9) or a word they send (D7)
// while it computes is serialised with it, not clobbered by its write, and
// the due decision reads the state as it stands that close. The send itself
// is not this section's work — it owns further writes — so it runs after the
// write is durable, on the hold the pass left behind.
func (s *Server) coordinatorWatchPass(now time.Time) {
	if s == nil {
		return
	}
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return
	}
	store, err := s.marshalWatchAvailable()
	if err != nil {
		return
	}
	reader, ok := any(s.factory).(factoryHealthReader)
	if !ok {
		return
	}
	changes, ok := any(s.factory).(factoryChangesReader)
	if !ok {
		return
	}
	health := reader.Health()
	handBacks := s.threadHandBacks()

	var sendHeld []marshalNotable
	firstPass := false
	kept := false
	handedBack := false
	if _, err := store.WatcherApply(func(w *marshalWatcherEdit) (wrote, visible bool) {
		firstPass = !w.Watcher.FirstPassDone
		sendHeld, kept, handedBack, visible = s.coordinatorWatchAdvance(store, changes, health, handBacks, now, w)
		return kept, visible
	}); err != nil {
		// The state the pass advanced was not kept: whatever it decided to
		// hold stands as it was, and a send on it would tell a state the
		// record does not carry.
		slog.Default().Warn("webbridge: the watcher's state was not kept", "err", err)
		return
	}
	if !firstPass && handedBack {
		// The hand-back is recorded once the state that carries it is durable,
		// whether this pass wrote it or the document on disk already held it.
		// A failed write returns above and records nothing.
		s.threadMarkHandedBack(handBacks)
	}
	if len(sendHeld) == 0 {
		return
	}
	if conversation, ok := s.coordinatorPrimaryConversation(svc); ok {
		s.marshalSendUpdate(svc, store, conversation, sendHeld, now)
	}
}

// coordinatorWatchAdvance is the pass's computation, run under the store's
// mutex with the edit it may write. It answers what an update due right now
// would carry, so the caller sends it only after the write is on disk; a nil
// answer with a true wrote is a pass that kept its state and told nothing.
func (s *Server) coordinatorWatchAdvance(store *marshalWatchStore, changes factoryChangesReader, health contract.FactoryHealth, handBacks []threadHandBack, now time.Time, w *marshalWatcherEdit) (sendHeld []marshalNotable, wrote, handedBack, visibleChanged bool) {
	state := copyWatcherState(*w.Watcher)
	visible := *w.Watching

	first := !state.FirstPassDone

	startSeq := uint64(0)
	if state.Cursor != "" {
		var err error
		if startSeq, _, err = factoryCursorDecode(state.Cursor); err != nil {
			// A cursor this bridge cannot decode keeps nothing told: it is
			// never a reason to read the whole journal and retell it.
			return nil, false, false, false
		}
	}
	items, seq, at := changes.ChangedSince(startSeq)

	// What the last pass read is what this read's changes are judged against
	// (D5); what this read saw is what the next pass judges against. The two
	// are separate maps: the pass reads one and writes the other, and a merge
	// into the state it read from would judge every change against itself.
	prev := state.States
	nextStates := make(map[string]string, len(prev)+len(items))
	for id, st := range prev {
		nextStates[id] = st
	}
	// The states the read carries are what a flap is read against: the read
	// an item back at the state it was read at is one that came back.
	current := make(map[string]string, len(items))
	for _, item := range items {
		if item.ID == "" {
			continue
		}
		current[item.ID] = item.State
		nextStates[item.ID] = item.State
	}
	state.States = nextStates

	// The notables this read makes: none at all on the first pass ever, where
	// the states are only recorded (D5).
	committed := store.openCommitmentItemsLocked()
	notables := marshalNotableChanges(prev, items, committed, health)
	// A change the person made is held and told with the next update, and
	// does not start one, unless it finishes an open commitment (M15). The
	// same read decides whether an existing hold's item was moved by the
	// person, so a hold that only turns quiet still says the latest change.
	itemByID := make(map[string]FactoryItem, len(items))
	for _, item := range items {
		if item.ID != "" {
			itemByID[item.ID] = item
		}
	}
	// One owner each (T32): Factory watch leaves out what a thread is already
	// reporting, unless the person asked Factory watch about that item.
	if len(notables) > 0 {
		kept := make([]marshalNotable, 0, len(notables))
		for _, n := range notables {
			id := strings.TrimSpace(n.ItemID)
			if id != "" && !committed[id] {
				if item, ok := itemByID[id]; ok && s.threadReports(item) {
					continue
				}
			}
			kept = append(kept, n)
		}
		notables = kept
	}
	openCommitments := store.openCommitmentItemListsLocked()
	quietItems := make(map[string]bool, len(items))
	finishes := make(map[string]bool, len(items))
	for id, item := range itemByID {
		finishes[id] = marshalFinishesCommitment(id, openCommitments, nextStates)
		if marshalPersonChange(item) && !finishes[id] {
			quietItems[id] = true
		}
	}
	for i := range notables {
		id := strings.TrimSpace(notables[i].ItemID)
		if id == "" {
			continue
		}
		if quietItems[id] {
			notables[i].Quiet = true
		}
		notables[i].Routine = marshalRoutine(notables[i].To, finishes[id])
	}
	if first {
		notables = nil
	} else {
		for _, handBack := range handBacks {
			notables = append(notables, handBack.notable)
		}
	}

	// The scheduler's urgent change is told once until it clears (D5): what
	// was already said is dropped from this read, and a cleared condition
	// falls out of the record.
	wasSaid := state.SchedulerSaid
	said := wasSaid
	for i := 0; i < len(notables); {
		if notables[i].Urgent && notables[i].Detail == said {
			notables = append(notables[:i], notables[i+1:]...)
			continue
		}
		i++
	}
	if urgent, ok := marshalSchedulerNotable(health); ok {
		if said != urgent.Detail {
			// A first stop, or a second after the first cleared: one mention
			// for the episode.
			said = urgent.Detail
		}
	} else if said != "" && marshalSchedulerClears(health) {
		said = ""
	}
	state.SchedulerSaid = said

	heldBefore := len(state.Held)
	loudBefore := marshalLoud(state.Held)
	heldNext := mergeMarshalNotables(state.Held, notables, current, quietItems, finishes)

	// The cursor is encoded from the sequence and journal time the read
	// answered, whatever else the pass decided.
	state.Cursor = factoryCursorEncode(seq, at)
	state.FirstPassDone = true

	// A condition the health read says has cleared drops the hold that
	// carried it, when it was never heard: Marshal is not told a scheduler
	// stopped after it has recovered.
	if wasSaid != "" && said == "" {
		filtered := make([]marshalNotable, 0, len(heldNext))
		for _, h := range heldNext {
			if h.Urgent && h.Detail == wasSaid {
				continue
			}
			filtered = append(filtered, h)
		}
		heldNext = filtered
	}
	state.Held = heldNext
	handedBack = !first && marshalHeldContainsHandBacks(heldNext, handBacks)
	loud := marshalLoud(heldNext)
	if loud == 0 {
		state.FirstHeldAt = time.Time{}
	} else if state.FirstHeldAt.IsZero() {
		// The hold begins when the first change waits, and does not move
		// while a hold stands.
		state.FirstHeldAt = now
	}
	routineHeld := false
	for _, h := range heldNext {
		if h.Routine && !h.Quiet {
			routineHeld = true
			break
		}
	}
	if !routineHeld {
		state.RoutineHeldAt = time.Time{}
	} else if state.RoutineHeldAt.IsZero() {
		state.RoutineHeldAt = now
	}

	// The visible half: a check time at most once per interval, and the
	// quiet streak it counts. Anything the pass holds resets the streak.
	checkDue := visible.LastCheckAt.IsZero() || now.Sub(visible.LastCheckAt) >= marshalCheckInterval
	if checkDue {
		// One quiet check is one that found nothing (D18): with a hold, the
		// streak starts again at zero.
		if loud > 0 {
			visibleChanged = visible.QuietChecks != 0 || visible.QuietSince != nil
			visible.QuietChecks, visible.QuietSince = 0, nil
		} else {
			visibleChanged = true
			visible.QuietChecks++
			if visible.QuietSince == nil {
				since := now
				visible.QuietSince = &since
			}
		}
		visible.LastCheckAt = now
	} else if loud > 0 && (visible.QuietChecks != 0 || visible.QuietSince != nil) {
		visible.QuietChecks, visible.QuietSince = 0, nil
		visibleChanged = true
	}
	if len(heldNext) != heldBefore || loud != loudBefore {
		// The count a client draws is the durable half's, so any change in it
		// is one for the page.
		visibleChanged = true
	}
	visible.Held = loud

	wrote = first || len(items) > 0 || checkDue || said != wasSaid ||
		len(heldNext) != heldBefore || visibleChanged

	*w.Watcher = state
	*w.Watching = visible

	if first {
		// The first pass never speaks, whatever it read (D5).
		return nil, wrote, false, visibleChanged
	}
	if !wrote && state.FirstHeldAt.IsZero() && state.RoutineHeldAt.IsZero() {
		// Nothing was written and nothing is held; there is nothing to say.
		return nil, false, handedBack, false
	}

	// Whether an update is due is answered here, on the state this pass just
	// wrote, so a pause or a person's word in flight decides the very send
	// it belongs to.
	busy := false
	if conversation, ok := s.coordinatorPrimaryConversation(s.coordinator); ok {
		busy = registrySessionBusy(conversation.Reg, conversation.Session)
	}
	if !marshalUpdateDue(marshalPace{
		FirstHeldAt:   state.FirstHeldAt,
		RoutineHeldAt: state.RoutineHeldAt,
		LastUpdateAt:  state.LastUpdateAt,
		LastPersonAt:  state.LastPersonAt,
		Busy:          busy,
		Paused:        visible.Paused,
	}, heldNext, now) {
		return nil, wrote, handedBack, visibleChanged
	}
	return heldNext, wrote, handedBack, visibleChanged
}

// marshalHeldContainsHandBacks reports whether the holds carry every hand-back
// the pass was given, as the state this pass leaves (written or already on
// disk) does.
func marshalHeldContainsHandBacks(held []marshalNotable, handBacks []threadHandBack) bool {
	if len(handBacks) == 0 {
		return false
	}
	for _, handBack := range handBacks {
		found := false
		for _, h := range held {
			if h.ItemID == handBack.notable.ItemID && h.Detail == handBack.notable.Detail {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// mergeMarshalNotables merges what one read made with what was already held:
// at most one hold per item, the read that names it again updates its words,
// and an item read back at the state it started from is dropped — a change
// that came back inside the window is not a story (D5). An item the read saw
// somewhere else than its hold says updates the hold's words to stand now:
// an update that says an item stopped, said of it moved on, would not be true.
func mergeMarshalNotables(held []marshalNotable, notables []marshalNotable, current map[string]string, quietItems map[string]bool, finishes map[string]bool) []marshalNotable {
	out := make([]marshalNotable, 0, len(held)+len(notables))
	for _, h := range held {
		if readState, inRead := current[h.ItemID]; inRead && readState == h.From {
			continue
		}
		out = append(out, h)
	}
	slots := make(map[string]int, len(out))
	for i, h := range out {
		slots[h.ItemID] = i
	}
	for _, n := range notables {
		if i, ok := slots[n.ItemID]; ok {
			// The latest read names the item again: its words stand, the
			// hold's timing does not move.
			out[i].To, out[i].Detail, out[i].Quiet, out[i].Routine = n.To, n.Detail, n.Quiet, n.Routine
			continue
		}
		slots[n.ItemID] = len(out)
		out = append(out, n)
	}
	for i, h := range out {
		if h.Urgent {
			// The scheduler's holds name no item; whatever the read made of
			// that is a hold of its own.
			continue
		}
		if readState, inRead := current[h.ItemID]; inRead && readState != h.To {
			// The item the hold names has moved again, to a state this read
			// did not find notable: the hold's words follow it, so the
			// eventual update says where it stands now, not where it was.
			// Whether that latest change was the person's is the read's to
			// say, so a loud hold the person answered stops waking Marshal.
			out[i].To, out[i].Detail, out[i].Quiet = readState, marshalChangeWords(readState, h.To), quietItems[h.ItemID]
			out[i].Routine = marshalRoutine(readState, finishes[h.ItemID])
		}
	}
	return out
}
