package bridge

import (
	"context"
	"fmt"
	"sort"
	"time"
)

// factoryCapacityPollEvery is how often the home reads each host's capacity
// report (multi-host factory design H5, decision 1). It is the scheduling
// cadence: a read on every pass would call every peer's family for a report
// that says the same thing.
const factoryCapacityPollEvery = 10 * time.Second

// factoryCapacityTTL is how long a capacity report stands. A report not read
// again within it is stale, and the home treats the host as reachable with
// unknown capacity: it places nothing new there.
const factoryCapacityTTL = 30 * time.Second

// factoryHostCapacityReport is what the home remembers of one host's last
// capacity answer. heard records that the host answered at least once, so a
// stale or failed read still lets the home name what its last answer said it
// can run (design H5, decision 3).
type factoryHostCapacityReport struct {
	capacity  FactoryHostCapacity
	at        time.Time
	reachable bool
	heard     bool
}

// factoryHostOrderAppend adds hostID to a recorded listing order, once. The
// local host is always listed first, so it is not recorded twice.
func factoryHostOrderAppend(order []string, hostID string) []string {
	if hostID == "" || hostID == factoryHostLocal {
		return order
	}
	for _, id := range order {
		if id == hostID {
			return order
		}
	}
	return append(order, hostID)
}

// factoryMemoryAvailable reads the host's available memory through the
// controller's seam (factory_memory.go). A controller built without a seam uses
// the platform probe.
func (c *FactoryController) factoryMemoryAvailable() (int64, bool) {
	probe := c.memoryAvailable
	if probe == nil {
		probe = factoryMemoryAvailable
	}
	return probe()
}

// factoryHostNames lists the hosts the home knows in the order placement
// reads them (multi-host factory design H5, choice order 3): the local host
// first, then the peer hosts in the order the operator listed them where the
// adapter recorded that order (factoryHostOrder, as SetPeerHost registers
// them), then any remaining host by name. A host map registered with no
// recorded order is read local first and then by name: that deterministic
// fallback is all a Go map can say.
func (c *FactoryController) factoryHostNames() []string {
	names := make([]string, 0, len(c.hosts)+1)
	seen := map[string]bool{}
	add := func(name string) {
		if seen[name] || (name != factoryHostLocal && c.hosts[name] == nil) {
			return
		}
		names = append(names, name)
		seen[name] = true
	}
	add(factoryHostLocal)
	for _, name := range c.hostOrder {
		add(name)
	}
	rest := make([]string, 0, len(c.hosts))
	for name := range c.hosts {
		if !seen[name] {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	for _, name := range rest {
		add(name)
	}
	return names
}

// factoryMultiHost reports whether placement among hosts applies: more than one
// host is configured. With only the local host, placement always chooses the
// local host and lanes behave exactly as before (multi-host factory design H5,
// decision 6).
func (c *FactoryController) factoryMultiHost() bool {
	if c == nil {
		return false
	}
	return len(c.hosts) > 1
}

// readHostCapacity asks one host for its capacity report: the injected seam
// when a test states one, otherwise the host seam's Capacity call.
func (c *FactoryController) readHostCapacity(ctx context.Context, hostID string, item FactoryItem) (FactoryHostCapacity, error) {
	if c.capacitySource != nil {
		return c.capacitySource(ctx, hostID, item)
	}
	host, err := c.hostFor(hostID)
	if err != nil {
		return FactoryHostCapacity{}, err
	}
	cap, err := host.Capacity(ctx, item)
	if err != nil {
		return FactoryHostCapacity{}, err
	}
	if cap.Host == "" {
		cap.Host = hostID
	}
	return cap, nil
}

// refreshCapacities reads each known host's capacity report that is due on the
// home's scheduling cadence. A host whose read fails is remembered as
// reachable with unknown capacity, so the home places nothing new there until a
// later read answers. Nothing is returned for a host's refusal: a read that
// failed is the host's capacity answer of unknown, not the pass's failure.
//
// Lanes per host includes a one-host factory whose settings name hostLanes: its
// local host is read here too, because a host's effective lanes are the
// smaller of its setting and its free slots (design H6). With only one host and
// one lanes setting, nothing is read and lanes behave as before (decision 6).
func (c *FactoryController) refreshCapacities(ctx context.Context) error {
	if c == nil || !c.factoryLanesPerHost() {
		return nil
	}
	now := c.now()
	for _, hostID := range c.factoryHostNames() {
		c.capacityMu.Lock()
		last, seen := c.capacities[hostID]
		due := !seen || now.Sub(last.at) >= factoryCapacityPollEvery
		c.capacityMu.Unlock()
		if !due {
			// A host the home cannot reach is read on every pass until it
			// answers: its capacity call is what says it is back (design H7,
			// decisions 1 and 2).
			if _, unreachable := c.hostUnreachable(hostID); !unreachable {
				continue
			}
		}
		cap, err := c.readHostCapacity(ctx, hostID, FactoryItem{})
		if err != nil {
			// Two consecutive failed capacity reads make the host
			// unreachable (design H7, decision 1); a single failure still
			// leaves a reachable host with unknown capacity (design H5,
			// decision 3).
			c.noteHostCapacityFailure(hostID, now)
		} else {
			// The host answered: its consecutive failures are cleared and a
			// host that could not be reached answers again (design H7,
			// decisions 1 and 2).
			c.noteHostCapacityAnswer(hostID)
		}
		c.capacityMu.Lock()
		if err != nil {
			// A failed read is a reachable host with unknown capacity: it
			// is remembered as unreachable so nothing new is placed there
			// until a later read answers, and the cadence does not retry it
			// on every pass. The last answer it gave is kept, so a wait can
			// still name what the home knows of it (design H5, decision 3).
			c.capacities[hostID] = factoryHostCapacityReport{capacity: last.capacity, at: now, reachable: false, heard: last.heard}
		} else {
			if cap.ObservedAt.IsZero() {
				cap.ObservedAt = now
			}
			c.capacities[hostID] = factoryHostCapacityReport{capacity: cap, at: now, reachable: true, heard: true}
		}
		c.capacityMu.Unlock()
	}
	return nil
}

// hostCapacity answers one host's fresh capacity report, or false when none
// stands: a host never read, a stale report (not read within factoryCapacityTTL)
// or a read that failed is a reachable host with unknown capacity, and the
// home places nothing new there.
func (c *FactoryController) hostCapacity(hostID string) (FactoryHostCapacity, bool) {
	if c == nil {
		return FactoryHostCapacity{}, false
	}
	now := c.now()
	c.capacityMu.Lock()
	defer c.capacityMu.Unlock()
	report, ok := c.capacities[hostID]
	if !ok || !report.reachable || now.Sub(report.at) > factoryCapacityTTL {
		return FactoryHostCapacity{}, false
	}
	return report.capacity, true
}

// hostCapacityLast answers the last capacity report the home holds for one host,
// fresh or stale, or false when the host never answered. A stale or failed
// read is still unknown capacity, and this only lets a wait name what the
// host's last answer said it can run (design H5, decision 3).
func (c *FactoryController) hostCapacityLast(hostID string) (FactoryHostCapacity, bool) {
	if c == nil {
		return FactoryHostCapacity{}, false
	}
	c.capacityMu.Lock()
	defer c.capacityMu.Unlock()
	report, ok := c.capacities[hostID]
	if !ok || !report.heard {
		return FactoryHostCapacity{}, false
	}
	return report.capacity, true
}

// noteHostCapacity records one host's capacity report at now. It is the seam a
// test uses to state a host's capacity without calling its family.
func (c *FactoryController) noteHostCapacity(hostID string, cap FactoryHostCapacity, now time.Time) {
	c.capacityMu.Lock()
	defer c.capacityMu.Unlock()
	if c.capacities == nil {
		c.capacities = map[string]factoryHostCapacityReport{}
	}
	if cap.Host == "" {
		cap.Host = hostID
	}
	if cap.ObservedAt.IsZero() {
		cap.ObservedAt = now
	}
	c.capacities[hostID] = factoryHostCapacityReport{capacity: cap, at: now, reachable: true, heard: true}
	c.noteHostCapacityAnswer(hostID)
}

// forgetHostCapacity records that a host's capacity read failed: the host is
// reachable with unknown capacity until a later read answers.
func (c *FactoryController) forgetHostCapacity(hostID string) {
	c.capacityMu.Lock()
	defer c.capacityMu.Unlock()
	delete(c.capacities, hostID)
}

// factoryDefaultMemoryFloor is the least memory a host must leave available to
// run lanes when host settings name none: one gibibyte (multi-host factory
// design H5, decision 2).
const factoryDefaultMemoryFloor = int64(1 << 30)

// factoryHostSettingsNow reads the host settings stored beside the journal, or
// the documented default when they cannot be read.
func (c *FactoryController) factoryHostSettingsNow() FactoryHostSettings {
	if c != nil && c.store != nil {
		if stored, _, err := c.store.HostSettings(); err == nil {
			return stored
		}
	}
	return factoryDefaultHostSettings
}

// factoryHostLaneSetting is the lanes value stored for one host: its own entry
// in hostLanes when it has one, the legacy single lanes value for the local
// host when hostLanes names none, and zero for a host no setting names.
func factoryHostLaneSetting(settings FactoryHostSettings, hostID string) int {
	if lanes, ok := settings.HostLanes[hostID]; ok {
		return lanes
	}
	if hostID == factoryHostLocal {
		return settings.Lanes
	}
	return 0
}

// factoryLanesPerHost reports whether lanes are counted per host: host settings
// state per-host lanes, or more than one host is configured. With only the
// local host and one lanes setting, lanes behave exactly as before (multi-host
// factory design H5, decision 6).
func (c *FactoryController) factoryLanesPerHost() bool {
	if c == nil {
		return false
	}
	if c.factoryMultiHost() {
		return true
	}
	return len(c.factoryHostSettingsNow().HostLanes) > 0
}

// hostEffectiveLanes is one host's effective lanes (multi-host factory design
// H6, decision 2): the smaller of its stored setting, its free slots from a
// fresh capacity report and the host's slot ceiling — a lane can hold two
// workers at once, so a host with four slots runs at most two lanes — and zero
// while the report is stale or unknown, while it is below its disk floor, or
// while it is under its memory floor.
//
// The local host's slot ceiling is the controller's own slot limit, which is
// the ceiling the host-settings state reports as LaneCeiling; a peer host's is
// the slot limit its capacity report names.
func (c *FactoryController) hostEffectiveLanes(hostID string, settings FactoryHostSettings) int {
	setting := factoryHostLaneSetting(settings, hostID)
	if setting <= 0 {
		return 0
	}
	cap, ok := c.hostCapacity(hostID)
	if !ok {
		// Stale or unknown capacity: the home places nothing new there.
		return 0
	}
	slots := cap.SlotLimit
	if hostID == factoryHostLocal || slots < 1 {
		slots = c.slotLimitNow()
	}
	lanes := setting
	if ceiling := factoryLanesCeiling(slots); lanes > ceiling {
		lanes = ceiling
	}
	if cap.FreeSlots < lanes {
		lanes = cap.FreeSlots
	}
	if lanes <= 0 {
		return 0
	}
	// FreeDisk is the free disk above the host's floor, negative below it.
	if cap.DiskKnown && cap.FreeDisk < 0 {
		return 0
	}
	floor := settings.MemoryFloor
	if floor <= 0 {
		floor = factoryDefaultMemoryFloor
	}
	if cap.MemoryAvailable != nil && *cap.MemoryAvailable < floor {
		return 0
	}
	return lanes
}

// factoryHostLanesCapReason says why the local host's effective lanes are
// fewer than the lanes its setting names when lanes are counted per host: the
// slot cap's own sentence when its slots capped it, else its capacity report's
// free slots, its disk floor or its memory floor (multi-host factory design
// H6). It is "" when nothing capped the count.
func (c *FactoryController) factoryHostLanesCapReason(settings FactoryHostSettings, host string, stored, effective, slots int) string {
	if effective >= stored {
		return ""
	}
	if ceiling := factoryLanesCeiling(slots); ceiling < stored && effective == ceiling {
		return factoryLanesCapReason(stored, effective, slots)
	}
	lanes := "lanes"
	if effective == 1 {
		lanes = "lane"
	}
	cap, ok := c.hostCapacity(host)
	if !ok {
		return fmt.Sprintf("This host runs %d %s because its capacity report is stale or unknown, so the home places nothing new there until it answers. The %d lanes you stored are kept and run again when it has room.",
			effective, lanes, stored)
	}
	floor := settings.MemoryFloor
	if floor <= 0 {
		floor = factoryDefaultMemoryFloor
	}
	switch {
	case cap.DiskKnown && cap.FreeDisk < 0:
		return fmt.Sprintf("This host runs %d %s because it is below its disk floor. The %d lanes you stored are kept and run again when it has room above the floor.",
			effective, lanes, stored)
	case cap.MemoryAvailable != nil && *cap.MemoryAvailable < floor:
		return fmt.Sprintf("This host runs %d %s because it is under its memory floor. The %d lanes you stored are kept and run again when it has more memory available.",
			effective, lanes, stored)
	default:
		return fmt.Sprintf("This host runs %d %s because its capacity report has %d free agent slots now. The %d lanes you stored are kept and run again when it has more free slots.",
			effective, lanes, cap.FreeSlots, stored)
	}
}

// factoryHostLanesNow is each known host's effective lanes: with one local
// host and no per-host settings it is the one lanes setting capped at the
// host's agent slots, exactly as before; otherwise every host's own effective
// lanes.
func (c *FactoryController) factoryHostLanesNow() map[string]int {
	settings := c.factoryHostSettingsNow()
	if !c.factoryLanesPerHost() {
		return map[string]int{factoryHostLocal: c.effectiveLanes(settings.Lanes)}
	}
	out := map[string]int{}
	for _, host := range c.factoryHostNames() {
		out[host] = c.hostEffectiveLanes(host, settings)
	}
	return out
}

// HostCapacities answers each host's last capacity report the home holds, in
// the order placement reads the hosts (multi-host factory design H5): the
// local host first, then the peer hosts in the order the operator listed
// them. A host that never answered is left out, and one whose last read
// failed keeps the answer it last gave, because the report is the host's own
// and the home never reads a missing answer as a host with no room
// (multi-host factory design H5, decision 1).
//
// It is the Floor's read (multi-host factory design H9): each host's group is
// headed by what its host said it can run, never by a number this daemon
// measured for it.
func (c *FactoryController) HostCapacities() []FactoryHostCapacity {
	if c == nil {
		return nil
	}
	names := c.factoryHostNames()
	out := make([]FactoryHostCapacity, 0, len(names))
	for _, hostID := range names {
		cap, ok := c.hostCapacityLast(hostID)
		if !ok {
			continue
		}
		if cap.Host == "" {
			cap.Host = hostID
		}
		out = append(out, cap)
	}
	return out
}

// factoryItemConfig is the configuration an item's approval in force (or its
// draft, before approval) names.
func factoryItemConfig(i FactoryItem) FactoryConfig {
	if len(i.Approvals) > 0 {
		return i.Approvals[len(i.Approvals)-1].Config
	}
	return i.Draft.Config
}

// factoryHostEligible reports whether item may be placed on host (multi-host
// factory design H5, decision 3): a placed item only on its own host, and an
// unplaced item where its project is registered, a grant covers it, its
// approved workspace or native mode is available, and the host's capacity
// report admits one more lane.
func (c *FactoryController) factoryHostEligible(i FactoryItem, host string) bool {
	if !c.factoryMultiHost() {
		// One local host is unchanged (design H5, decision 6): placement
		// always chooses the local host and lanes behave as before, so no
		// capacity report is consulted.
		return host == factoryHostLocal
	}
	if _, unreachable := c.hostUnreachable(host); unreachable {
		return false
	}
	if placed := factoryPlacedHost(i); placed != "" {
		return placed == host
	}
	return len(c.factoryHostLacks(i, host)) == 0
}
