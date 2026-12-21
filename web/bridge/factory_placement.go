package bridge

import (
	"fmt"
	"time"
)

// factoryLegacyHostID is the value the legacy HostID field carries for a
// config hostId (multi-host factory design H5, decision 4): "any" keeps
// "local" so a journal and existing tests read the same value as before,
// while the preference itself lives in the approval's configuration.
func factoryLegacyHostID(host string) string {
	if host == "" || host == factoryHostAny {
		return factoryHostLocal
	}
	return host
}

// validateHostKnown refuses a config hostId that names no host the home knows
// (multi-host factory design H5, decision 4). "any" and "local" are always
// known; a peer host is known when a grant covers it. The caller holds no
// store lock the resolver needs.
func (s *FactoryStore) validateHostKnown(host string) error {
	if host == "" || host == factoryHostAny || host == factoryHostLocal {
		return nil
	}
	if s.hostKnown != nil && s.hostKnown(host) {
		return nil
	}
	return fmt.Errorf("%w: config.hostId names unknown host %q; the factory accepts local host, any, or a host a grant covers", errFactoryInput, host)
}

// factoryHostPreference is the hostId an item's approval in force (or draft,
// before approval) names: "any", "local" or a host name. A legacy item with
// no config preference falls back to its recorded HostID.
func factoryHostPreference(i FactoryItem) string {
	conf := factoryItemConfig(i)
	if conf.HostID != "" {
		return conf.HostID
	}
	return i.HostID
}

// factoryPinnedHost is the host an approval pins an item to, or empty when the
// approval prefers "any" and lets placement choose (multi-host factory design
// H5, decision 4). "local" and a host name are both pins.
func factoryPinnedHost(i FactoryItem) string {
	pref := factoryHostPreference(i)
	if pref == "" || pref == factoryHostAny {
		return ""
	}
	return pref
}

// factoryItemHost is the host an item's effects and workers run on: its
// placement, a pinned approval host, else the local host fallback for a legacy
// item or a single-host factory (design H5, decision 6).
func factoryItemHost(i FactoryItem) string {
	if i.Placement != nil && i.Placement.Name != "" {
		return i.Placement.Name
	}
	if pin := factoryPinnedHost(i); pin != "" {
		return pin
	}
	return factoryHostLocal
}

// factoryHostFreeLanes is host's effective lanes less the lanes items placed
// there hold now, excluding the item asking.
func (c *FactoryController) factoryHostFreeLanes(host, excludeID string) int {
	settings := c.factoryHostSettingsNow()
	lanes := c.hostEffectiveLanes(host, settings)
	held := 0
	if c.store != nil {
		for _, other := range c.store.List() {
			if other.ID == excludeID {
				continue
			}
			if factoryHoldsLane(other) && factoryLaneHost(other) == host {
				held++
			}
		}
	}
	free := lanes - held
	if free < 0 {
		return 0
	}
	return free
}

// factoryHostHoldsCheckout reports whether host already holds the item's or a
// need's checkout (design H5, choice order 1): a worker of the item or of one
// of its needs recorded there, or a need placed there.
func (c *FactoryController) factoryHostHoldsCheckout(i FactoryItem, host string) bool {
	for _, w := range i.Workers {
		if factoryWorkerHost(w) == host {
			return true
		}
	}
	if c == nil || c.store == nil {
		return false
	}
	for _, id := range i.Needs {
		need, err := c.store.Get(id)
		if err != nil {
			continue
		}
		if need.Placement != nil && need.Placement.Name == host {
			return true
		}
		for _, w := range need.Workers {
			if factoryWorkerHost(w) == host {
				return true
			}
		}
	}
	return false
}

func factoryHostLackName(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

// factoryHostLacks names what host lacks for item: its project is not
// registered, no grant covers it, its approved workspace is unavailable, its
// capacity report is stale or unknown, or the host is below its disk or memory
// floor or has no free lane (multi-host factory design H5, decisions 1-3).
//
// A stale or failed report is unknown capacity, so the host admits nothing
// new; the lacks the home can still state beside "capacity" are the project
// and workspace the host's last answer named, and the grant where the home
// can state it statically: a peer host registered under no grant lacks it,
// while one registered under a grant that has never answered names only
// "capacity" (design H5, decision 3).
func (c *FactoryController) factoryHostLacks(i FactoryItem, host string) []string {
	if _, unreachable := c.hostUnreachable(host); unreachable {
		// A host the home cannot reach admits nothing new: its items keep
		// their placement and wait, and no effect is sent to it
		// (multi-host factory design H7, decision 1).
		return []string{"unreachable"}
	}
	cap, ok := c.hostCapacity(host)
	known := ok
	if !known {
		cap, known = c.hostCapacityLast(host)
	}
	var lacks []string
	if known {
		foundProject := false
		for _, project := range cap.Projects {
			if project == i.ProjectRoot {
				foundProject = true
			}
		}
		if i.ProjectRoot != "" {
			if !foundProject {
				lacks = append(lacks, "project")
			}
		} else if len(cap.Projects) == 0 {
			lacks = append(lacks, "project")
		}
	}
	if host != factoryHostLocal {
		if !c.factoryHostGrantCovers(host, i.ProjectRoot) {
			lacks = append(lacks, "grant")
		}
	}
	conf := factoryItemConfig(i)
	if known && !conf.Native && conf.Workspace != "" {
		found := false
		for _, workspace := range cap.Workspaces {
			if workspace == conf.Workspace {
				found = true
			}
		}
		if !found {
			lacks = append(lacks, "workspace")
		}
	}
	if !ok {
		return append(lacks, "capacity")
	}
	if cap.DiskKnown && cap.FreeDisk < 0 {
		lacks = append(lacks, "disk")
	}
	floor := c.factoryHostSettingsNow().MemoryFloor
	if floor <= 0 {
		floor = factoryDefaultMemoryFloor
	}
	if cap.MemoryAvailable != nil && *cap.MemoryAvailable < floor {
		lacks = append(lacks, "memory")
	}
	if !factoryHostLackName(lacks, "disk") && !factoryHostLackName(lacks, "memory") &&
		c.factoryHostFreeLanes(host, i.ID) <= 0 {
		lacks = append(lacks, "lanes")
	}
	return lacks
}

// factoryHostGrantCovers reports whether a grant covers an item's project on
// host (multi-host factory design H4, H5): the seam a test injects when it
// states one, else the grant the adapter registered the host under.
//
// A peer host is registered under one grant — the one project its owner
// granted, which the host's own capacity report names for the home — so an
// item of another project has no grant covering it. A host the home registered
// itself (the adapter's own host, and the tests' hosts) is admitted as before.
func (c *FactoryController) factoryHostGrantCovers(host, projectRoot string) bool {
	if c.hostGranted != nil {
		return c.hostGranted(host, projectRoot)
	}
	h := c.hosts[host]
	if h == nil {
		return false
	}
	peer, isPeer := h.(*factoryPeerHost)
	if !isPeer {
		return true
	}
	if cap, heard := c.hostCapacityLast(host); heard {
		for _, project := range cap.Projects {
			if project == projectRoot {
				return true
			}
		}
		return false
	}
	// The host never answered, so the home cannot yet name the project root
	// its registered grant is for: the grant itself is statically there
	// (SetPeerHost registers a peer host under the grant its owner issued),
	// so the wait names the host's unknown capacity and only a host
	// registered under no grant lacks the grant (design H5, decision 3).
	return peer.projectID != ""
}

// factoryPlacedHostLacks names what an item's placed host lacks now: its
// project, a grant, the workspace, its capacity report, or its disk or memory
// floor (multi-host factory design H5, decisions 1-3). A free lane is left
// out: a placed item waits for a lane on its own host, never for a host
// (design H6).
//
// With one local host and one lanes setting, nothing is read and lanes behave
// exactly as before (design H5, decision 6): no capacity report is ever read,
// so a placed item there waits for its lane, never for its host.
func (c *FactoryController) factoryPlacedHostLacks(i FactoryItem) []string {
	if c == nil || !c.factoryLanesPerHost() {
		return nil
	}
	host := factoryPlacedHost(i)
	if host == "" {
		return nil
	}
	var lacks []string
	for _, lack := range c.factoryHostLacks(i, host) {
		if lack == "lanes" {
			continue
		}
		lacks = append(lacks, lack)
	}
	return lacks
}

// factoryPlaceBefore reports whether a is chosen ahead of b among eligible
// hosts, in the design's order (design H5): a host already holding the item's
// or a need's checkout, then a host where the item can take a lane now (free
// lanes no higher-priority waiter claims), then the most free lanes, then the
// host the operator listed first.
func (c *FactoryController) factoryPlaceBefore(q *factoryQueueContext, i FactoryItem, a, b string) bool {
	ca, cb := c.factoryHostHoldsCheckout(i, a), c.factoryHostHoldsCheckout(i, b)
	if ca != cb {
		return ca
	}
	la, lb := q.hostLaneFree(i.ID, a), q.hostLaneFree(i.ID, b)
	if la != lb {
		return la
	}
	fa, fb := c.factoryHostFreeLanes(a, i.ID), c.factoryHostFreeLanes(b, i.ID)
	if fa != fb {
		return fa > fb
	}
	for _, host := range c.factoryHostNames() {
		if host == a {
			return true
		}
		if host == b {
			return false
		}
	}
	return a < b
}

// factoryPlaceHost picks the host for an item's first spawn (design H5,
// decision 3): a pinned approval only considers its pinned host, and an
// unpinned one considers every known host. It answers the chosen host, the
// host's instance identity, and what each host lacked when none was eligible.
func (c *FactoryController) factoryPlaceHost(i FactoryItem) (string, string, map[string][]string, bool) {
	hosts := c.factoryHostNames()
	if pin := factoryPinnedHost(i); pin != "" {
		hosts = []string{pin}
	}
	lacks := map[string][]string{}
	var eligible []string
	for _, host := range hosts {
		if host != factoryHostLocal && c.hosts[host] == nil {
			lacks[host] = []string{"grant"}
			continue
		}
		if l := c.factoryHostLacks(i, host); len(l) > 0 {
			lacks[host] = l
			continue
		}
		eligible = append(eligible, host)
	}
	if len(eligible) == 0 {
		return "", "", lacks, false
	}
	best := eligible[0]
	q := c.newQueueContext()
	for _, host := range eligible[1:] {
		if c.factoryPlaceBefore(q, i, host, best) {
			best = host
		}
	}
	instanceID := ""
	if cap, ok := c.hostCapacity(best); ok {
		instanceID = cap.InstanceID
	}
	if instanceID == "" {
		instanceID = best
	}
	return best, instanceID, lacks, true
}

// factoryHostLaneFree reports whether item may take a lane on host now, with
// the host's per-host lanes and priority waiters.
func (c *FactoryController) factoryHostLaneFree(itemID, host string) bool {
	return c.newQueueContext().hostLaneFree(itemID, host)
}

// placeItem journals the item's placement at its first spawn (design H5,
// decision 3): the host's instance identity, the host name, and a `place`
// record in the history.
func (c *FactoryController) placeItem(i FactoryItem, host, instanceID string, now time.Time) (FactoryItem, error) {
	return c.internalUpdate(i, "place", func(dst *FactoryItem) error {
		if dst.Placement != nil {
			return ErrFactoryConflict
		}
		dst.Placement = &FactoryPlacement{InstanceID: instanceID, Name: host, At: now}
		dst.History = append(dst.History, FactoryEvent{At: now, Kind: "place", Message: fmt.Sprintf("host %s (%s)", host, instanceID)})
		return nil
	})
}

// factoryWaitHost is the queue reason of an item placed on no host: its first
// spawn found no eligible host and the entry's Lacks names what each host
// lacks (design H5, decision 3).
const factoryWaitHost = "host"

// factoryHostWait is one item's remembered no-eligible-host wait. It is the
// lane want's twin: memory, not journal, and it stands only while the item is
// unplaced, in the same state, with no decision and nothing in flight.
type factoryHostWait struct {
	state string
	at    time.Time
	lacks map[string][]string
}

func (c *FactoryController) noteHostWait(i, next FactoryItem, lacks map[string][]string) {
	state := i.State
	if factoryLaneStarted(i) {
		state = next.State
	}
	now := c.now()
	copied := map[string][]string{}
	for host, l := range lacks {
		copied[host] = append([]string(nil), l...)
	}
	c.hostWaitsMu.Lock()
	defer c.hostWaitsMu.Unlock()
	if c.hostWaits == nil {
		c.hostWaits = map[string]factoryHostWait{}
	}
	c.hostWaits[i.ID] = factoryHostWait{state: state, at: now, lacks: copied}
}

func (c *FactoryController) clearHostWait(id string) {
	c.hostWaitsMu.Lock()
	defer c.hostWaitsMu.Unlock()
	delete(c.hostWaits, id)
}

func (c *FactoryController) factoryHostWaitsSnapshot() map[string]factoryHostWait {
	out := map[string]factoryHostWait{}
	if c == nil {
		return out
	}
	c.hostWaitsMu.Lock()
	defer c.hostWaitsMu.Unlock()
	for id, w := range c.hostWaits {
		copied := map[string][]string{}
		for host, l := range w.lacks {
			copied[host] = append([]string(nil), l...)
		}
		out[id] = factoryHostWait{state: w.state, at: w.at, lacks: copied}
	}
	return out
}

func (c *FactoryController) factoryHostWantStands(w factoryHostWait, i FactoryItem, now time.Time, pauseUntil time.Time) bool {
	if i.Placement != nil || !factoryOwnsState(i.State) || i.Decision != nil || i.State != w.state {
		return false
	}
	if factoryHoldsLane(i) || factoryEffectInFlight(i) {
		return false
	}
	last := w.at
	if pauseUntil.After(last) {
		last = pauseUntil
	}
	return now.Before(last.Add(c.factoryLaneWantTTL(i)))
}
