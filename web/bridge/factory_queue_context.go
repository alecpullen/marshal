package bridge

import (
	"sort"
	"strconv"
	"time"

	"marshal/web/bridge/contract"
)

// factoryQueueContext is what the queue's reasons derive from the journal and the
// scheduler, read once for a whole read rather than once per item (fast statuses
// spec D3).
//
// Every question factoryQueueWaiting asks is answered from state that does not
// change within one read: the journal's items, the lanes the host may run, the
// disk and slot gates, and the waits the scheduler remembers. Reading them per
// item made a full statuses read over a busy host quadratic — each item's entry
// re-listed the journal, re-read the host's settings and re-measured the disk.
// One context per read says the same thing once.
//
// The expensive parts are lazy, so a caller that asks one question of one item —
// the scheduler dispatching an effect, say — pays only for what it asks. A
// context is built and used by one goroutine, so none of this needs a lock.
type factoryQueueContext struct {
	c   *FactoryController
	now time.Time

	// items is the journal as this read sees it, and byID indexes it: a need,
	// a not-alongside partner and the admitted actions are all read from this
	// one snapshot.
	items  []FactoryItem
	byID   map[string]FactoryItem
	lanesH map[string]bool

	lanesTaken bool
	lanes      int

	hostSettingsTaken bool
	hostSettingsValue FactoryHostSettings

	hostLanesTaken bool
	lanesByHost    map[string]int
	heldByHost     map[string]int

	diskTaken  bool
	diskAllows bool

	slotTaken  bool
	slotIsFree bool

	obsTaken     bool
	laneWants    map[string]factoryLaneWant
	partnerWaits map[string]factoryLaneWant
	poolWants    map[string]factoryLaneWant
	hostWants    map[string]factoryHostWait
	pauseUntil   time.Time

	effTaken bool
	eff      map[string]factoryEffectivePriority

	claimTaken bool
	claimants  []factoryLaneClaimant

	blockedTaken bool
	blockedCount map[string]int
	blockedIDs   map[string][]string
}

// newQueueContext builds the context for a read of the journal as it stands now.
func (c *FactoryController) newQueueContext() *factoryQueueContext {
	if c == nil {
		return &factoryQueueContext{}
	}
	items := []FactoryItem(nil)
	if c.store != nil {
		items = c.store.List()
	}
	return c.queueContextFor(items)
}

// queueContextFor builds the context for a read whose journal snapshot the
// caller already holds, so a route that listed the journal does not list it
// again.
func (c *FactoryController) queueContextFor(items []FactoryItem) *factoryQueueContext {
	q := &factoryQueueContext{c: c, items: items}
	if c != nil && c.now != nil {
		q.now = c.now()
	}
	if c != nil && c.queueContextHook != nil {
		// The seam a test counts one read's context by.
		c.queueContextHook()
	}
	q.byID = make(map[string]FactoryItem, len(items))
	q.lanesH = make(map[string]bool, len(items))
	for _, i := range items {
		q.byID[i.ID] = i
		if factoryHoldsLane(i) {
			q.lanesH[i.ID] = true
		}
	}
	return q
}

// item answers one item from the read's snapshot, and falls back to the store
// for an archived item the hot snapshot leaves out: a need on an item that
// merged and closed long ago still resolves (spec D3).
func (q *factoryQueueContext) item(id string) (FactoryItem, bool) {
	if q == nil {
		return FactoryItem{}, false
	}
	if i, ok := q.byID[id]; ok {
		return i, true
	}
	if q.c == nil || q.c.store == nil {
		return FactoryItem{}, false
	}
	i, err := q.c.store.Get(id)
	if err != nil {
		return FactoryItem{}, false
	}
	return i, true
}

// factoryBlockedQueuedIDCap bounds the ids a status names beside the count:
// the count is always the whole number, and a client that wants the whole list of
// a very wide subtree reads the queue itself.
const factoryBlockedQueuedIDCap = 200

// blockedQueued answers how many distinct queued items transitively need id and
// the ids themselves, sorted and bounded (blast radius design D1). The count is
// derived once per read from the journal snapshot, and it walks only queued
// dependents: a closed or non-queued item is never counted and never carries
// the walk past itself.
func (q *factoryQueueContext) blockedQueued(id string) (int, []string) {
	if q == nil {
		return 0, nil
	}
	if !q.blockedTaken {
		q.blockedTaken = true
		q.blockedCount, q.blockedIDs = factoryBlockedQueuedCounts(q.items)
	}
	return q.blockedCount[id], q.blockedIDs[id]
}

// factoryBlockedQueuedCounts derives each item's queued dependents from the
// needs graph: the items whose transitive needs include it, counted and named
// over queued items alone. The walk is cycle-safe and never counts closed or
// stopped items.
func factoryBlockedQueuedCounts(items []FactoryItem) (map[string]int, map[string][]string) {
	byID := make(map[string]FactoryItem, len(items))
	dependents := make(map[string][]string, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}
	for _, item := range items {
		for _, need := range item.Needs {
			dependents[need] = append(dependents[need], item.ID)
		}
	}
	counts := make(map[string]int, len(items))
	ids := make(map[string][]string, len(items))
	for _, root := range items {
		seen := map[string]bool{root.ID: true}
		queue := []string{root.ID}
		var blocked []string
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, depID := range dependents[cur] {
				if seen[depID] {
					continue
				}
				seen[depID] = true
				dep, ok := byID[depID]
				if !ok || dep.State != "queued" {
					// A closed, stopped or otherwise non-queued dependent is
					// never counted and never carries the walk past itself.
					continue
				}
				blocked = append(blocked, depID)
				queue = append(queue, depID)
			}
		}
		if len(blocked) == 0 {
			continue
		}
		sort.Strings(blocked)
		counts[root.ID] = len(blocked)
		if len(blocked) > factoryBlockedQueuedIDCap {
			blocked = blocked[:factoryBlockedQueuedIDCap]
		}
		ids[root.ID] = blocked
	}
	return counts, ids
}

// itemsFunc is the journal view the admitted actions are probed against: the
// same snapshot every other question of this read is answered from.
func (q *factoryQueueContext) itemsFunc() factoryItems {
	return func() []FactoryItem {
		if q == nil {
			return nil
		}
		return q.items
	}
}

// needView reads a need from the read's snapshot, as factoryNeedView reads it
// from the store.
func (q *factoryQueueContext) needView() factoryItemView {
	return func(id string) (FactoryItem, bool) { return q.item(id) }
}

// lanesNow is how many lanes the host may run, read once per read.
func (q *factoryQueueContext) lanesNow() int {
	if !q.lanesTaken {
		q.lanesTaken = true
		q.lanes = q.c.factoryLanesNow()
	}
	return q.lanes
}

// hostSettings is the host settings the read's early-start gate uses, read
// once per read and defaulting when the read has no controller. It is a store
// read and a JSON decode, so a read with many queued items asks it once, the
// way lanesNow asks the host's lanes once.
func (q *factoryQueueContext) hostSettings() FactoryHostSettings {
	if q == nil {
		return factoryDefaultHostSettings
	}
	if !q.hostSettingsTaken {
		q.hostSettingsTaken = true
		q.hostSettingsValue = factoryDefaultHostSettings
		if q.c != nil {
			q.hostSettingsValue = q.c.factoryHostSettingsNow()
		}
	}
	return q.hostSettingsValue
}

// diskAllowsSpawn is the host's disk gate, measured once per read: it is a
// filesystem call, and asking it per item measured the same disk 250 times.
func (q *factoryQueueContext) diskAllowsSpawn() bool {
	if !q.diskTaken {
		q.diskTaken = true
		q.diskAllows = true
		if q.c != nil {
			q.diskAllows = q.c.factoryDiskAllowsSpawn()
		}
	}
	return q.diskAllows
}

// slotFree is the host's agent-slot gate, asked once per read.
func (q *factoryQueueContext) slotFree() bool {
	if !q.slotTaken {
		q.slotTaken = true
		q.slotIsFree = true
		if q.c != nil {
			q.slotIsFree = q.c.factorySlotFree()
		}
	}
	return q.slotIsFree
}

// snapshotObs copies the waits and pauses the scheduler remembers, once per
// read. Copying them under the lock once is what lets the per-item questions read
// them without taking it again, and it is why one read cannot see a want
// arrive between two of its items.
func (q *factoryQueueContext) snapshotObs() *factoryQueueContext {
	if q.obsTaken {
		return q
	}
	q.obsTaken = true
	if q.c == nil {
		return q
	}
	factoryLocked(&q.c.obsMu, func() {
		q.laneWants = make(map[string]factoryLaneWant, len(q.c.obs.laneWants))
		for id, w := range q.c.obs.laneWants {
			q.laneWants[id] = w
		}
		q.partnerWaits = make(map[string]factoryLaneWant, len(q.c.obs.partnerWaits))
		for id, w := range q.c.obs.partnerWaits {
			q.partnerWaits[id] = w
		}
		q.poolWants = make(map[string]factoryLaneWant, len(q.c.obs.poolWants))
		for id, w := range q.c.obs.poolWants {
			q.poolWants[id] = w
		}
		q.pauseUntil = q.c.obs.pauseUntil
	})
	q.hostWants = q.c.factoryHostWaitsSnapshot()
	return q
}

// wantReason answers why the item's step is remembered as gated, or "" when no
// want stands.
func (q *factoryQueueContext) wantReason(i FactoryItem) string {
	if q == nil || q.c == nil {
		return ""
	}
	q.snapshotObs()
	w, ok := q.laneWants[i.ID]
	if !ok || !q.c.factoryLaneWantStands(w, i, q.now, q.pauseUntil) {
		return ""
	}
	switch w.reason {
	case factoryWaitDisk, factoryWaitSlot, factoryWaitPool:
		return w.reason
	}
	return factoryWaitLane
}

// laneWanted reports whether the item is known to be waiting for a lane.
func (q *factoryQueueContext) laneWanted(i FactoryItem) bool {
	return q.wantReason(i) == factoryWaitLane
}

// diskWanted reports whether the item is known to be waiting on the host's disk
// floor.
func (q *factoryQueueContext) diskWanted(i FactoryItem) bool {
	return q.wantReason(i) == factoryWaitDisk
}

// slotWanted reports whether the item is known to be waiting for an agent slot.
func (q *factoryQueueContext) slotWanted(i FactoryItem) bool {
	return q.wantReason(i) == factoryWaitSlot
}

// poolWanted reports whether the item's implementer turn found no route of its
// approved provider pool free.
func (q *factoryQueueContext) poolWanted(i FactoryItem) bool {
	if q == nil || q.c == nil {
		return false
	}
	q.snapshotObs()
	w, ok := q.poolWants[i.ID]
	if !ok || !q.c.factoryPoolWantStands(w, i, q.now, q.pauseUntil) {
		return false
	}
	return true
}

// poolBlocked reports whether the item is known to be waiting for a route of
// its approved provider pool.
func (q *factoryQueueContext) poolBlocked(i FactoryItem) bool {
	return q.poolWanted(i)
}

// hostWant answers the item's remembered no-eligible-host wait when one stands.
func (q *factoryQueueContext) hostWant(i FactoryItem) (factoryHostWait, bool) {
	if q == nil || q.c == nil {
		return factoryHostWait{}, false
	}
	q.snapshotObs()
	w, ok := q.hostWants[i.ID]
	if !ok || !q.c.factoryHostWantStands(w, i, q.now, q.pauseUntil) {
		return factoryHostWait{}, false
	}
	return w, true
}

// factoryItemPlaced reports whether the item was placed on a host (design H5,
// decision 3): a placement names the host.
func factoryItemPlaced(i FactoryItem) bool {
	return i.Placement != nil && i.Placement.Name != ""
}

// hostBlocked reports whether the item waits on a host rather than a lane: an
// item placed on no host whose first spawn found no eligible host, or an item
// placed on a host that no longer admits it — its project gone from the host's
// answer, no grant covering it, its workspace unavailable, its report stale or
// unknown, or the host below a floor (multi-host factory design H5,
// decision 3). A placed host with no free lane leaves the item waiting for a
// lane there, never for a host (design H6).
func (q *factoryQueueContext) hostBlocked(i FactoryItem) bool {
	if factoryItemPlaced(i) {
		return len(q.placedHostLacks(i)) > 0
	}
	_, ok := q.hostWant(i)
	return ok
}

// placedHostLacks names what the item's placed host lacks now, or nil when it
// admits the item.
func (q *factoryQueueContext) placedHostLacks(i FactoryItem) []string {
	if q == nil || q.c == nil {
		return nil
	}
	return q.c.factoryPlacedHostLacks(i)
}

// hostReach answers the placed host's reachability when the home cannot reach
// it, or nil when it is reachable or the item is placed on no host
// (multi-host factory design H7, decision 1).
func (q *factoryQueueContext) hostReach(i FactoryItem) *FactoryHostReach {
	if q == nil || q.c == nil {
		return nil
	}
	host := factoryPlacedHost(i)
	if host == "" {
		return nil
	}
	if since, unreachable := q.c.hostUnreachable(host); unreachable {
		return &FactoryHostReach{Host: host, Since: since}
	}
	return nil
}

// placedHostUnreachable reports whether the item's placed host is unreachable
// now.
func (q *factoryQueueContext) placedHostUnreachable(i FactoryItem) bool {
	return q.hostReach(i) != nil
}

// hostLacks names what each host lacks: the lacks of the host the item is
// placed on, or what each host lacked when the item placed on no host found
// no eligible host.
func (q *factoryQueueContext) hostLacks(i FactoryItem) map[string][]string {
	if factoryItemPlaced(i) {
		lacks := q.placedHostLacks(i)
		if len(lacks) == 0 {
			return nil
		}
		return map[string][]string{factoryPlacedHost(i): lacks}
	}
	w, ok := q.hostWant(i)
	if !ok {
		return nil
	}
	out := map[string][]string{}
	for host, lacks := range w.lacks {
		out[host] = append([]string(nil), lacks...)
	}
	return out
}

// partnerWaited reports whether the item is known to be waiting for a
// not-alongside partner to give back its lane.
func (q *factoryQueueContext) partnerWaited(i FactoryItem) bool {
	if q == nil || q.c == nil {
		return false
	}
	q.snapshotObs()
	w, ok := q.partnerWaits[i.ID]
	return ok && q.c.factoryLaneWantStands(w, i, q.now, q.pauseUntil)
}

// hostLanes is each host's effective lanes and the lanes the items hold on
// each host, derived once per read. An item placed on a host holds its lane
// there; one that is not placed yet holds none there, and a lane it holds
// before placement is counted on the local host.
func (q *factoryQueueContext) hostLanes() map[string]int {
	if !q.hostLanesTaken {
		q.hostLanesTaken = true
		q.lanesByHost = map[string]int{}
		q.heldByHost = map[string]int{}
		if q.c != nil {
			for host, lanes := range q.c.factoryHostLanesNow() {
				q.lanesByHost[host] = lanes
			}
		}
		for _, i := range q.items {
			if !q.lanesH[i.ID] {
				continue
			}
			q.heldByHost[factoryLaneHost(i)]++
		}
	}
	return q.lanesByHost
}

// eligibleFor reports whether item may be placed on host.
func (q *factoryQueueContext) eligibleFor(i FactoryItem, host string) bool {
	if q.c == nil {
		return host == factoryHostLocal
	}
	return q.c.factoryHostEligible(i, host)
}

// hostLaneFree reports whether item may take a lane on host now: the host's
// effective lanes less the lanes items placed there hold leave room for it, and
// for every item placed there or eligible for it with higher priority.
func (q *factoryQueueContext) hostLaneFree(itemID, host string) bool {
	lanes := q.hostLanes()
	held := q.heldByHost[host]
	self, found := q.item(itemID)
	if found && q.lanesH[itemID] {
		// The item asking is left out of the count, exactly as the single
		// pool always left it: it is the spawn or resume it waits to
		// dispatch that would otherwise be counted against itself.
		if factoryLaneHost(self) == host {
			held--
		}
	}
	free := lanes[host] - held
	if free <= 0 {
		return false
	}
	if !found || q.lanesH[itemID] {
		return true
	}
	return free > q.laneWaitersAheadHost(self, host)
}

// laneWaitersAheadHost counts the items that hold no lane, are eligible for
// host, wait for a lane there and have priority over self — by the lane gate's
// own comparator, so the count and the order it hands lanes out in agree.
func (q *factoryQueueContext) laneWaitersAheadHost(self FactoryItem, host string) int {
	eff := q.priorities()
	ahead := 0
	for _, claim := range q.laneClaimants() {
		if claim.item.ID == self.ID {
			continue
		}
		if !q.eligibleFor(claim.item, host) {
			continue
		}
		if factoryLaneBefore(claim.item, self, eff) {
			ahead++
		}
	}
	return ahead
}

// laneFree reports whether the item may take a lane now: on its placed host,
// the lanes every other item there holds leave room for it, and for every item
// placed there or eligible for it with higher priority that is waiting for one
// too (spec §3.1; multi-host factory design H5, decision 2). An item not
// placed yet may take a lane on any eligible host that has room for it.
//
// With one local host and one lanes setting this is exactly the single pool
// decision 6 keeps unchanged.
func (q *factoryQueueContext) laneFree(itemID string) bool {
	if q == nil || q.c == nil || q.c.store == nil {
		return 0 < q.lanesNow()
	}
	self, found := q.item(itemID)
	if found {
		if host := factoryPlacedHost(self); host != "" {
			return q.hostLaneFree(itemID, host)
		}
	}
	if !q.c.factoryLanesPerHost() {
		return q.hostLaneFree(itemID, factoryHostLocal)
	}
	for host, lanes := range q.hostLanes() {
		if lanes <= 0 {
			continue
		}
		if found && !q.eligibleFor(self, host) {
			continue
		}
		if q.hostLaneFree(itemID, host) {
			return true
		}
	}
	return false
}

// priorities is every item's own and effective tier, derived once per read from
// the snapshot the read already holds. The lane gate and the status lines order
// by it, so one read's answers about who is next cannot disagree with each other
// (priority design D3).
func (q *factoryQueueContext) priorities() map[string]factoryEffectivePriority {
	if !q.effTaken {
		q.effTaken = true
		q.eff = factoryEffectivePriorities(q.items)
	}
	return q.eff
}

// factoryLaneClaimant is one item that would take a freed lane and the step it
// would run there: the item and the step's name, kind and worker role.
type factoryLaneClaimant struct {
	item FactoryItem
	// step is the step's name in the words a client maps: the effect kind and
	// the worker role, e.g. spawn_implementer or resume_reviewer.
	step string
	// kind and role are the effect kind and the worker role the step runs on.
	kind string
	role string
}

// laneClaimants answers the items that would take the next freed lanes, in the
// order the lane gate hands one out: the items the scheduler's step gate
// considers for a lane, with every gate it applies before a lane already
// answered.
//
// An item is a claimant when it is owned, holds no lane, is not waiting on the
// person and has a lane step to run — a started item's remembered want for one,
// or the spawn a fresh queued item starts with. The gates the step gate applies
// before a lane are applied here too: a queued item's needs must be met, no
// not-alongside partner may hold a lane, no paused provider may hold its step,
// and a spawn needs room on the host's disk. A resume reloads a checkout that
// already exists and ignores the disk floor.
//
// It is the one definition of who is next: the lane gate counts the claimants
// ahead of the item asking (laneWaitersAhead), and the queue route reports them
// as Next, so what a person reads as next and what the scheduler starts cannot
// disagree (factory queue page design D1).
func (q *factoryQueueContext) laneClaimants() []factoryLaneClaimant {
	if q == nil {
		return nil
	}
	if q.claimTaken {
		return q.claimants
	}
	q.claimTaken = true
	eff := q.priorities()
	for _, i := range q.items {
		if claim, ok := q.laneClaimant(i); ok {
			q.claimants = append(q.claimants, claim)
		}
	}
	sort.SliceStable(q.claimants, func(a, b int) bool {
		return factoryLaneBefore(q.claimants[a].item, q.claimants[b].item, eff)
	})
	return q.claimants
}

// laneClaimant answers whether the item is one a freed lane would go to now,
// and names the step it would run there. It applies the gates the scheduler's
// step gate applies before a lane, in the order it applies them; the lane count
// itself is left to the caller.
func (q *factoryQueueContext) laneClaimant(i FactoryItem) (factoryLaneClaimant, bool) {
	if !factoryOwnsState(i.State) || factoryWorkPaused(i) || q.lanesH[i.ID] || factoryEffectInFlight(i) {
		return factoryLaneClaimant{}, false
	}
	// A decision, and a worker parked on a request only a person answers, are
	// the person's move and never a lane's.
	if i.Decision != nil || (q.c != nil && q.c.factoryWorkerAsking(i) != nil) {
		return factoryLaneClaimant{}, false
	}
	kind, role, ok := q.laneStep(i)
	if !ok {
		return factoryLaneClaimant{}, false
	}
	// A queued item starts only when every need may start it (stacked early
	// start D1): merged, or published Round 1 cleanly unless the item opted out.
	if i.State == "queued" && len(i.Needs) > 0 {
		if met, failed, _ := factoryNeedsStart(q.hostSettings(), q.needView(), i); !met {
			// A soft-started item may start on its need's published head
			// while the need is unmerged; a failed need still blocks it,
			// exactly as the scheduler's queued gate reads it.
			if len(failed) > 0 || !factorySoftStarted(i) {
				return factoryLaneClaimant{}, false
			}
		}
	}
	// Not-alongside items never hold lanes together (spec §4.2): a partner
	// holding one is why this item could not use a freed lane.
	if q.notAlongsideLaneHeld(i.ID) != "" {
		return factoryLaneClaimant{}, false
	}
	// A step a provider holds back is refused before the lane is taken: a
	// paused provider's worker would only wait (factory_provider_limits.go),
	// and a plan window at or above the host's threshold stops the turn from
	// starting at all (factory_provider_usage.go, plan 4 decision 2). Both are
	// the checks the scheduler makes before it derives a lane step.
	if q.c != nil {
		if _, _, held := q.c.factoryProviderHold(i); held {
			return factoryLaneClaimant{}, false
		}
		if _, held := q.c.providerHeld(i, kind, role); held {
			return factoryLaneClaimant{}, false
		}
	}
	// The host's disk floor refuses a spawn, which makes a checkout, and never
	// a resume, which reloads one that already exists (design H8).
	if kind == "spawn" && !q.diskAllowsSpawn() {
		return factoryLaneClaimant{}, false
	}
	return factoryLaneClaimant{item: i, step: factoryLaneStep(kind, role), kind: kind, role: role}, true
}

// laneStep names the lane step the item would run: the kind and worker role of
// a prepared lane effect, of the step a standing want remembers, or the spawn a
// fresh queued item starts with.
func (q *factoryQueueContext) laneStep(i FactoryItem) (kind, role string, ok bool) {
	if e := factoryLastEffect(i); e != nil && e.Status == "prepared" && factoryLaneEffects[e.Kind] {
		return e.Kind, e.WorkerRole, true
	}
	if w, found := q.standingLaneWant(i); found {
		if w.kind == "" {
			if factoryLaneStarted(i) {
				// A started item's want always names the step it waits for; an
				// empty kind here names no step a lane could run, so it is not
				// a claimant rather than a claimant with an empty step.
				return "", "", false
			}
			// A fresh item's want names no step: it starts by spawning an
			// implementer.
			return "spawn", "implementer", true
		}
		return w.kind, w.role, true
	}
	if !factoryLaneStarted(i) {
		return "spawn", "implementer", true
	}
	return "", "", false
}

// standingLaneWant answers the item's remembered wait for a lane when one
// stands, and false when none does or the want is a disk or slot wait.
func (q *factoryQueueContext) standingLaneWant(i FactoryItem) (factoryLaneWant, bool) {
	if q.wantReason(i) != factoryWaitLane {
		return factoryLaneWant{}, false
	}
	q.snapshotObs()
	return q.laneWants[i.ID], true
}

// laneWaitersAhead counts the items that hold no lane, are waiting for one, and
// have priority over self — by the same comparator the scheduler visits items
// in, so a lane gate and a visit order can never disagree about who is next.
//
// A waiter is a lane claimant (laneClaimants): an item whose not-alongside
// partner holds a lane could not use a free lane, so it does not hold one back.
// So does a fresh queued item that gained an unmet need after it recorded its
// want, or an item a paused provider or the disk floor holds: they will be
// refused by their own gate, and must not hold a lane back from anyone.
func (q *factoryQueueContext) laneWaitersAhead(self FactoryItem) int {
	eff := q.priorities()
	claimants := q.laneClaimants()
	return sort.Search(len(claimants), func(k int) bool {
		return !factoryLaneBefore(claimants[k].item, self, eff)
	})
}

// factoryNotAlongsideStates are the states in which an item is actively mutating
// or executing a worker turn, so holds its not-alongside lane (spec D1).
var factoryNotAlongsideStates = map[string]bool{
	"preparing": true, "implementing": true, "repairing": true, "reviewing": true,
}

// factoryNotAlongsideEffectKinds are the effect kinds that mutate or execute a
// worker turn: in flight, they keep the not-alongside lane held even from a
// wait-only state (spec D1). resume starts or continues a worker turn, so it is
// here with the lane and turn effects that start one.
var factoryNotAlongsideEffectKinds = map[string]bool{
	"spawn": true, "resume": true, "seed": true, "implement": true,
	"restack": true, "publish": true, "review": true, "describe": true,
}

// factoryNotAlongsideEffectStatuses are the statuses that mean an effect is
// still in flight.
var factoryNotAlongsideEffectStatuses = map[string]bool{
	"prepared": true, "dispatched": true, "uncertain": true,
}

// factoryHoldsNotAlongsideLane reports whether the item holds its not-alongside
// lane: only while it is actively mutating or executing a worker turn, or while
// a mutating effect is in flight (spec D1). A wait-only state — checking,
// ready, needs_input, stopped or closed — releases the lane when no mutating
// effect is in flight, so a peer may start and run beside it.
func factoryHoldsNotAlongsideLane(i FactoryItem) bool {
	if factoryNotAlongsideStates[i.State] {
		return true
	}
	for _, e := range i.Effects {
		if factoryNotAlongsideEffectKinds[e.Kind] && factoryNotAlongsideEffectStatuses[e.Status] {
			return true
		}
	}
	return false
}

// notAlongsideLaneHeld is the item joined to itemID by a not-alongside edge that
// holds its not-alongside lane now, or "" when none does.
func (q *factoryQueueContext) notAlongsideLaneHeld(itemID string) string {
	self, found := q.item(itemID)
	if !found {
		return ""
	}
	for _, other := range q.items {
		if other.ID == itemID || !factoryNotAlongsidePartner(self, other) {
			continue
		}
		if !factoryHoldsNotAlongsideLane(other) {
			continue
		}
		if factoryPathLeasesConflict(self, other) {
			return other.ID
		}
	}
	return ""
}

// notAlongsideLaneHolders is every item joined to itemID by a not-alongside edge
// that holds its not-alongside lane now and whose path leases overlap this
// item's, in the journal's order, or nil when none does.
func (q *factoryQueueContext) notAlongsideLaneHolders(itemID string) []string {
	self, found := q.item(itemID)
	if !found {
		return nil
	}
	var held []string
	for _, other := range q.items {
		if other.ID != itemID && factoryNotAlongsidePartner(self, other) && factoryHoldsNotAlongsideLane(other) && factoryPathLeasesConflict(self, other) {
			held = append(held, other.ID)
		}
	}
	return held
}

// notAlongsidePaths names the path patterns the item's not-alongside wait
// conflicts on, from both sides, sorted; or nil when it waits on none, falls
// back to item-level serialization, or shares no pattern with a holder.
func (q *factoryQueueContext) notAlongsidePaths(i FactoryItem) []string {
	self, found := q.item(i.ID)
	if !found {
		return nil
	}
	leases := factoryItemPathLeases(self)
	if len(leases) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var paths []string
	for _, id := range q.notAlongsideBlocked(self) {
		other, ok := q.item(id)
		if !ok {
			continue
		}
		for _, p := range factoryPathConflicts(leases, factoryItemPathLeases(other)) {
			if seen[p] {
				continue
			}
			seen[p] = true
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	return paths
}

// notAlongsideBlocked names the items whose lane keeps this item's spawn or
// resume prepared because the two are joined by not-alongside.
func (q *factoryQueueContext) notAlongsideBlocked(i FactoryItem) []string {
	next := i.State == "queued"
	if e := factoryLastEffect(i); e != nil {
		next = e.Status == "prepared" && factoryLaneEffects[e.Kind]
	}
	if !next {
		if q.partnerWaited(i) {
			return q.notAlongsideLaneHolders(i.ID)
		}
		return nil
	}
	if id := q.notAlongsideLaneHeld(i.ID); id != "" {
		return []string{id}
	}
	return nil
}

// backfillEligible reports whether the item is one the backfill pass may start
// while higher-priority work is blocked and capacity sits idle (idle-slot
// backfill spec D1): an approved item sitting in the queue — never a draft — with
// every need met, no not-alongside holder, no paused provider and a provider
// that is not held. A draft is never approved by this pass, and a paused item or
// one whose provider is held is left for the scheduler's own gates.
func (q *factoryQueueContext) backfillEligible(i FactoryItem) bool {
	if q == nil || i.State != "queued" || factoryWorkPaused(i) || factoryEffectInFlight(i) {
		return false
	}
	if len(i.Needs) > 0 {
		if met, _, _ := factoryNeedsMet(q.needView(), i); !met {
			return false
		}
	}
	if q.notAlongsideLaneHeld(i.ID) != "" {
		return false
	}
	if q.c != nil {
		if _, _, held := q.c.factoryProviderHold(i); held {
			return false
		}
		if kind, role, ok := q.laneStep(i); ok {
			if _, held := q.c.providerHeld(i, kind, role); held {
				return false
			}
		}
	}
	return true
}

// backfillCandidates answers the approved independent queued items a pass may
// take on idle capacity, in the order the scheduler starts them: the lane gate's
// own comparator over the read's snapshot, so the backfill pass and the normal
// pass agree about who is next.
func (q *factoryQueueContext) backfillCandidates() []FactoryItem {
	if q == nil {
		return nil
	}
	eff := q.priorities()
	var out []FactoryItem
	for _, i := range q.items {
		if q.backfillEligible(i) {
			out = append(out, i)
		}
	}
	sort.SliceStable(out, func(a, b int) bool {
		return factoryLaneBefore(out[a], out[b], eff)
	})
	return out
}

// freeLanes is how many lanes the host has free now: the lanes it may run less
// the lanes the items hold, never below zero. It is the capacity the backfill
// pass starts approved work on.
func (q *factoryQueueContext) freeLanes() int {
	if q == nil || q.c == nil {
		return 0
	}
	held := 0
	for _, i := range q.items {
		if q.lanesH[i.ID] {
			held++
		}
	}
	free := q.lanesNow() - held
	if free < 0 {
		return 0
	}
	return free
}

// slotBlocked reports whether the item's next step is a spawn or a resume that
// stays prepared because every agent slot is taken.
func (q *factoryQueueContext) slotBlocked(i FactoryItem) bool {
	if e := factoryLastEffect(i); e != nil {
		if e.Status == "prepared" && factoryLaneEffects[e.Kind] {
			return q.laneFree(i.ID) && !q.slotFree()
		}
		return q.slotWanted(i)
	}
	if i.State != "queued" {
		return false
	}
	return q.laneFree(i.ID) && !q.slotFree()
}

// laneBlocked reports whether the item's next step is a spawn or a resume that
// stays prepared because every lane is held.
func (q *factoryQueueContext) laneBlocked(i FactoryItem) bool {
	if e := factoryLastEffect(i); e != nil {
		if e.Status == "prepared" && factoryLaneEffects[e.Kind] {
			return !q.laneFree(i.ID)
		}
		return q.laneWanted(i)
	}
	if i.State != "queued" {
		return false
	}
	return !q.laneFree(i.ID)
}

// diskBlocked reports whether the item's next step is a spawn the host's disk
// floor holds back.
func (q *factoryQueueContext) diskBlocked(i FactoryItem) bool {
	if e := factoryLastEffect(i); e != nil {
		if e.Status == "prepared" && factoryLaneEffects[e.Kind] {
			return e.Kind == "spawn" && !q.diskAllowsSpawn()
		}
		return q.diskWanted(i)
	}
	if i.State != "queued" {
		return false
	}
	return !q.diskAllowsSpawn()
}

// waiting names the first reason an owned item waits, and the items that reason
// names, in the order spec §7.1 reads them: a decision for the person, the needs
// it was approved against, an item it is not alongside, then CI, then a lane.
//
// An item that waits for none of them answers nothing: it is running, or it is
// ready for the person to merge without a decision of its own, which is not a
// wait the factory controls.
func (q *factoryQueueContext) waiting(i FactoryItem) (string, []string) {
	if i.Decision != nil {
		return "person", nil
	}
	// A worker parked on a request only a person answers — a subagent's
	// model-cost consent, an approval, a question — is waiting for the person
	// although the item's own record says its turn is running. The item holds
	// its lane meanwhile (factory_worker_ask.go).
	if q.c != nil && q.c.factoryWorkerAsking(i) != nil {
		return "person", nil
	}
	// A queued item starts only when every need may start it, which is the
	// gate the scheduler itself applies before it derives anything (stacked
	// early start D1). The needs still waiting are the ones named: a failed
	// one is a question for the person, which the decision above reports.
	if i.State == "queued" && len(i.Needs) > 0 {
		if met, failed, waiting := factoryNeedsStart(q.hostSettings(), q.needView(), i); !met {
			// A soft-started item may start on its need's published head
			// while the need is unmerged; a failed need still blocks it,
			// exactly as the scheduler's queued gate reads it.
			if len(failed) > 0 || !factorySoftStarted(i) {
				if len(waiting) == 0 {
					// Nothing is still on its way, so the needs the person answers
					// are the failed ones, and they are named: the queue never
					// reports `need` without saying which (spec §7.1).
					return "need", failed
				}
				return "need", waiting
			}
		}
	}
	if on := q.notAlongsideBlocked(i); len(on) > 0 {
		return "not_alongside", on
	}
	if q.placedHostUnreachable(i) {
		// The placed host is unreachable: the item keeps its placement and
		// waits, and no effect is sent to it (multi-host factory design
		// H7, decision 1).
		return factoryWaitUnreachable, nil
	}
	// An item whose failed check also fails on the target branch's current head
	// waits on the target, as it waits on a need, and starts no round (design
	// D6).
	if _, waiting := factoryRoundTargetWait(i); waiting {
		return "target", nil
	}
	// An item the scheduler holds back for a paused model provider is waiting
	// for the pause to lift, which nobody has to do. It gives its lane back, so
	// it is neither waiting for a lane nor running (factory_provider_limits.go).
	if q.c != nil {
		if _, _, ok := q.c.factoryProviderHold(i); ok {
			return "provider", nil
		}
	}
	// A spawn the host's disk floor holds back is waiting for room, not for a
	// lane: the scheduler records which gate refused it (factory_disk.go).
	if q.diskBlocked(i) {
		return "disk", nil
	}
	// An implementer turn whose approved provider pool has no route free is
	// waiting for a route to settle or its temporary capacity wait to lift,
	// which nobody has to do: it is not the person's question and not a lane
	// or slot wait (factory provider pools design).
	if q.poolBlocked(i) {
		return "pool", nil
	}
	// A step that needs an agent slot and finds none waits for the host's slots,
	// never for a lane and never for a person: its lane is free behind the
	// question, and a slot comes back when a worker finishes (factory
	// reliability finding 2).
	if q.slotBlocked(i) {
		return "slot", nil
	}
	// An item placed on no host waits for a lane, saying why: its first
	// spawn found no eligible host (design H5, decision 3).
	if q.hostBlocked(i) {
		return factoryWaitHost, nil
	}
	// A item that holds a lane is running, so it is not waiting for CI even
	// while it is checking: spec §3.1 has a waiting item hold no lane.
	//
	// A checking item whose checks have finished and which waits for a lane to
	// start its reviewer or its repair is waiting for the lane, not for CI: the
	// scheduler's remembered want says so (factory_lanes.go).
	if i.State == "checking" && !factoryHoldsLane(i) && !q.laneWanted(i) {
		return "ci", nil
	}
	if q.laneBlocked(i) {
		return "lane", nil
	}
	return "", nil
}

// waitingOn answers who has the item's next move and since when, in the closed
// vocabulary a client switches on (floor attention spec D2).
//
// It is the queue's own rule read in the order a person reads the item, and it
// asks the read's context rather than the live controller, so one read answers
// every item from one journal.
func (q *factoryQueueContext) waitingOn(i FactoryItem, now time.Time) (string, time.Time) {
	c := q.c
	// A held item waits on its hold, never on the person: the owner has the
	// next move, and what the item might otherwise be asking waits. This comes
	// before the state check, because a held draft or paused item is still
	// held; a closed or discarded item has no hold, and a stale one is not a
	// wait.
	if factoryHeld(i) && i.State != "closed" && i.State != "discarded" && !(factoryNeedMerged(i) && i.Decision == nil) {
		since := i.Hold.Since
		if since.IsZero() {
			since = i.UpdatedAt
		}
		return contract.FactoryWaitingHeld, since
	}
	// A merged delivery pull request is over as far as the factory is
	// concerned, exactly as a closed one is. An item whose own run choice
	// continued it is the exception: it holds the decision asking what the
	// continued run does next, which is the person's move, not nobody's.
	if !factoryOwnsState(i.State) || factoryNeedMerged(i) && i.Decision == nil {
		return contract.FactoryWaitingNone, time.Time{}
	}
	if i.Decision != nil {
		return contract.FactoryWaitingPerson, i.Decision.CreatedAt
	}
	if c != nil {
		if rec, ok := c.forgeWaitRecord(i.ID); ok {
			return contract.FactoryWaitingForge, rec.since
		}
	}
	// A plan change waiting for its authorization is the person's move
	// whatever the item's work is doing: the workers keep the revision they
	// were started under until it is authorized, so no step of theirs waits on
	// this and none of them can answer it (plan change review plan, task 1).
	// The time is when the proposal was saved, because that is when the person
	// began having something to answer.
	if p, ok := factoryRevisionAwaitingPerson(i); ok {
		return contract.FactoryWaitingPerson, p.CreatedAt
	}
	// A worker parked on a request a person answers has the next move taken
	// from the worker: it is the person's, since the worker asked.
	if c != nil {
		if ask := c.factoryWorkerAsking(i); ask != nil {
			since := ask.Since
			if since.IsZero() {
				since = i.UpdatedAt
			}
			return contract.FactoryWaitingPerson, since
		}
		// The repository's saved token was refused: the item waits on the
		// forge whatever step it was about to take, so its status names the
		// token rather than a check it is no longer reading. This comes after
		// the person's question and the worker's ask, both of which need a
		// person whatever the token is doing.
		if factoryUsesForge(i) {
			if ref, ok := c.tokenRefusal(i.RepoID); ok {
				return contract.FactoryWaitingForge, ref.since
			}
		}
		since, failing := func() (time.Time, bool) {
			c.obsMu.Lock()
			defer c.obsMu.Unlock()
			f := c.obs.failing[i.ID]
			if f == nil {
				return time.Time{}, false
			}
			return f.since, true
		}()
		if failing {
			return contract.FactoryWaitingForge, since
		}
	}
	since := factoryWaitingSince(i)
	// A step the scheduler holds for a paused provider is not the worker's to
	// run even while its prepared effect still holds the lane: nothing is sent
	// until the pause lifts.
	if c != nil {
		if _, _, held := c.factoryProviderHold(i); held {
			return contract.FactoryWaitingProvider, since
		}
	}
	// The queue's own reason, read once so this answer and the list's cannot
	// disagree: it applies the scheduler's gates in the order they are read
	// (need, not-alongside, target, provider, disk, slot, ci, lane).
	waiting := ""
	if c != nil {
		waiting, _ = q.waiting(i)
	}
	// A step the scheduler has gated is the scheduler's move even while its
	// prepared effect still holds the item's lane: nothing runs until the gate
	// opens, so the worker cannot move on it (factory reliability finding 2).
	// The queue's order picks the gate, so a spawn the disk floor refuses is
	// named as the disk and never as the slot wait behind it. A remembered want
	// cannot stand against an effect that is in flight or holds a lane
	// (factoryLaneWantStands), so this reads only a step that is not running.
	switch waiting {
	case "need":
		return contract.FactoryWaitingNeed, since
	case "not_alongside":
		return contract.FactoryWaitingNotAlongside, since
	case "target":
		if w, ok := factoryRoundTargetWait(i); ok && !w.Since.IsZero() {
			return contract.FactoryWaitingTarget, w.Since
		}
		return contract.FactoryWaitingTarget, since
	case "provider":
		// A hold is answered above, before the queue is asked, so this case is
		// here to keep the mapping whole rather than because it is reached: it
		// would answer the same way if the queue ever named a hold the check
		// above did not.
		return contract.FactoryWaitingProvider, since
	case "disk":
		return contract.FactoryWaitingDisk, since
	case "slot":
		return contract.FactoryWaitingSlot, since
	case "host":
		return contract.FactoryWaitingHost, since
	case factoryWaitUnreachable:
		// The host and since when the home has seen it unreachable
		// (multi-host factory design H7, decision 1).
		if reach := q.hostReach(i); reach != nil {
			return contract.FactoryWaitingUnreachable, reach.Since
		}
		return contract.FactoryWaitingUnreachable, since
	case "lane":
		return contract.FactoryWaitingLane, since
	}
	if e := factoryLastEffect(i); e != nil {
		// A dispatched effect is the worker's, and so is a prepared lane effect
		// with no gate in its way: it holds the lane from the moment it is
		// prepared, so the worker has the next move then too. A prepared effect
		// with no lane is waiting for the scheduler, below.
		if e.Status == "dispatched" || e.Status == "prepared" && factoryHoldsLane(i) {
			return contract.FactoryWaitingWorker, e.CreatedAt
		}
	}
	// A ready item has nothing left for a worker to do: the pull request is
	// reviewed and green and the finish ask is the person's. It has waited
	// since its newest set_ready completed, which the journal records as the
	// effect_completed event naming that kind.
	// A ready item whose merge batch is active has had its finish ask answered:
	// the person pressed Complete and merge, and the factory is merging it. It
	// is the factory's move until the batch ends, dated to the authorization.
	if i.State == "ready" && i.Completion != nil && i.Completion.Batch != nil && i.Completion.Batch.State == "active" {
		for n := len(i.History) - 1; n >= 0; n-- {
			if i.History[n].Kind == "completion_batch_authorized" {
				return contract.FactoryWaitingWorker, i.History[n].At
			}
		}
		return contract.FactoryWaitingWorker, since
	}
	if i.State == "ready" {
		for n := len(i.History) - 1; n >= 0; n-- {
			if h := i.History[n]; h.Kind == "effect_completed" && h.Message == "set_ready" {
				return contract.FactoryWaitingPerson, h.At
			}
		}
		return contract.FactoryWaitingPerson, since
	}
	// Checks are read after the worker answer, not with the gates above: an item
	// whose effect is running is the worker's, and only one with nothing running
	// waits on its checks.
	//
	// A checking item whose checks have finished on the head it pushed and
	// whose derivation makes no step is not waiting on checks: they have
	// answered, and nothing else names a reason, so the scheduler is about to
	// derive the item's next step and the item is the worker's (design D6).
	if waiting == "ci" || i.State == "checking" {
		if check, ok := q.awaitedCheck(i); ok {
			if check.StartedAt != nil && !check.StartedAt.IsZero() {
				return contract.FactoryWaitingPerson, *check.StartedAt
			}
			return contract.FactoryWaitingPerson, since
		}
		if q.checksAnswered(i, since, now) {
			if len(q.readyNeeds(i)) > 0 {
				// Its own work is done: the needs it builds on are what keep
				// it from ready, so the need is what holds it (W1).
				return contract.FactoryWaitingNeed, since
			}
			return contract.FactoryWaitingWorker, since
		}
		return contract.FactoryWaitingChecks, since
	}
	return contract.FactoryWaitingWorker, since
}

// factoryWaitingSince is when an item began waiting for the scheduler's next
// move: the moment its newest effect completed, or its approval when none has.
func factoryWaitingSince(i FactoryItem) time.Time {
	for n := len(i.History) - 1; n >= 0; n-- {
		if i.History[n].Kind == "effect_completed" {
			return i.History[n].At
		}
	}
	return i.ApprovedAt
}

// checksAnswered reports whether an item in checking has nothing left to wait
// for on its checks: they finished on the head it pushed, it has waited longer
// than the ready poll interval, and its derivation makes no step. It is the
// scheduler's move then, and never a wait on checks that have already answered.
func (q *factoryQueueContext) checksAnswered(i FactoryItem, since, now time.Time) bool {
	if q == nil || q.c == nil || i.State != "checking" || len(i.Rounds) == 0 {
		return false
	}
	// Nothing is in flight or prepared: the derivation returns no step while an
	// effect is not completed, which is not the scheduler owing the item its
	// next step — a running review or a provider-held continuation is the
	// worker's move or a gate's, and never checks that have answered.
	for _, e := range i.Effects {
		if e.Status != "completed" {
			return false
		}
	}
	r := i.Rounds[len(i.Rounds)-1]
	head := r.HeadSHA
	if head == "" {
		return false
	}
	obs, _, ok := q.c.LastObservation(i.ID)
	if !ok {
		obs = FactoryObservation{}
	}
	ci := r.CI
	if obs.CI != nil && obs.CI.HeadSHA == head {
		ci = obs.CI
	}
	if ci == nil || !ci.Complete || ci.HeadSHA != head {
		return false
	}
	if len(i.Approvals) == 0 {
		return false
	}
	expected, acknowledged := factoryRequiredChecks(i)
	if state, _ := EvaluateFactoryCI(*ci, expected, acknowledged); state == "waiting" {
		return false
	}
	if now.Sub(since) <= q.c.readyPollInterval(i) {
		return false
	}
	_, e, err := advanceFactory(q.needView(), i, obs, now)
	return err == nil && e == nil
}

// awaitedCheck is factoryAwaitedCheck over the controller's last observation of i, or the
// round's own evidence when there is none for its head. It answers false for an item that is
// not in checking.
func (q *factoryQueueContext) awaitedCheck(i FactoryItem) (FactoryCheck, bool) {
	if q == nil || q.c == nil || i.State != "checking" || len(i.Rounds) == 0 {
		return FactoryCheck{}, false
	}
	r := i.Rounds[len(i.Rounds)-1]
	head := r.HeadSHA
	obs, _, ok := q.c.LastObservation(i.ID)
	if !ok {
		obs = FactoryObservation{}
	}
	ci := r.CI
	if obs.CI != nil && obs.CI.HeadSHA == head {
		ci = obs.CI
	}
	return factoryAwaitedCheck(i, ci)
}

// readyNeeds is the needs that keep a finished item from ready: the ones
// factoryNeedsMet reports as still waiting, then the failed ones, when i is in
// checking and factoryReadyNeedsMet refuses it. It answers nil for an item in
// any other state, one with no needs, and one whose needs are all met. It does
// not look at the item's own checks: the caller asks checksAnswered first.
func (q *factoryQueueContext) readyNeeds(i FactoryItem) []string {
	if q == nil || i.State != "checking" || len(i.Needs) == 0 {
		return nil
	}
	view := q.needView()
	if factoryReadyNeedsMet(view, i) {
		return nil
	}
	_, failed, waiting := factoryNeedsMet(view, i)
	ids := make([]string, 0, len(waiting)+len(failed))
	ids = append(ids, waiting...)
	ids = append(ids, failed...)
	if len(ids) == 0 {
		return nil
	}
	return ids
}

// readyNeedsReason says, in words, that an item has finished its own work and
// which need it waits for: the first of ids by its factoryNeedLabel, and how
// many more there are. ids must not be empty.
func readyNeedsReason(view factoryItemView, ids []string) string {
	label := factoryNeedLabel(view, ids[0])
	if len(ids) == 1 {
		return "its own work is done; it can be marked ready once " + label + " is ready"
	}
	return "its own work is done; it can be marked ready once " + label + " and " + strconv.Itoa(len(ids)-1) + " more are ready"
}

// optionalCheck is factoryOptionalCheck over the controller's last observation of i, or
// the round's own evidence when there is none for its head. It answers false for an item
// that is not in checking.
func (q *factoryQueueContext) optionalCheck(i FactoryItem) (FactoryCheck, bool) {
	if q == nil || q.c == nil || i.State != "checking" || len(i.Rounds) == 0 {
		return FactoryCheck{}, false
	}
	r := i.Rounds[len(i.Rounds)-1]
	head := r.HeadSHA
	obs, _, ok := q.c.LastObservation(i.ID)
	if !ok {
		obs = FactoryObservation{}
	}
	ci := r.CI
	if obs.CI != nil && obs.CI.HeadSHA == head {
		ci = obs.CI
	}
	return factoryOptionalCheck(i, ci)
}

// checksAnsweredReason says, in words, what the scheduler is about to do for an
// item whose checks have finished on the head it pushed and whose derivation
// makes no step.
func checksAnsweredReason(i FactoryItem) string {
	head := ""
	if len(i.Rounds) > 0 {
		head = i.Rounds[len(i.Rounds)-1].HeadSHA
	}
	return "the scheduler is about to derive this item's next step: its checks finished on " + factorySeedShortSHA(head) + " and nothing else is running"
}
