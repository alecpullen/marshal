package bridge

import (
	"context"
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
// capacity answer.
type factoryHostCapacityReport struct {
	capacity  FactoryHostCapacity
	at        time.Time
	reachable bool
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

// factoryHostNames lists the hosts the home knows in a stable order: the local
// host first, then the peer hosts by name. The order the operator listed them
// in is kept where the hosts were registered; this is the deterministic
// fallback for an answer no order was recorded with.
func (c *FactoryController) factoryHostNames() []string {
	names := make([]string, 0, len(c.hosts)+1)
	seen := map[string]bool{}
	for name := range c.hosts {
		names = append(names, name)
		seen[name] = true
	}
	if !seen[factoryHostLocal] {
		names = append(names, factoryHostLocal)
	}
	sort.Slice(names, func(a, b int) bool {
		if names[a] == factoryHostLocal {
			return true
		}
		if names[b] == factoryHostLocal {
			return false
		}
		return names[a] < names[b]
	})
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
func (c *FactoryController) refreshCapacities(ctx context.Context) error {
	if c == nil || !c.factoryMultiHost() {
		return nil
	}
	now := c.now()
	for _, hostID := range c.factoryHostNames() {
		c.capacityMu.Lock()
		last, seen := c.capacities[hostID]
		due := !seen || now.Sub(last.at) >= factoryCapacityPollEvery
		c.capacityMu.Unlock()
		if !due {
			continue
		}
		cap, err := c.readHostCapacity(ctx, hostID, FactoryItem{})
		c.capacityMu.Lock()
		if err != nil {
			// A failed read is a reachable host with unknown capacity: it
			// is remembered as unreachable so nothing new is placed there
			// until a later read answers, and the cadence does not retry it
			// on every pass.
			c.capacities[hostID] = factoryHostCapacityReport{at: now, reachable: false}
		} else {
			if cap.ObservedAt.IsZero() {
				cap.ObservedAt = now
			}
			c.capacities[hostID] = factoryHostCapacityReport{capacity: cap, at: now, reachable: true}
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
	c.capacities[hostID] = factoryHostCapacityReport{capacity: cap, at: now, reachable: true}
}

// forgetHostCapacity records that a host's capacity read failed: the host is
// reachable with unknown capacity until a later read answers.
func (c *FactoryController) forgetHostCapacity(hostID string) {
	c.capacityMu.Lock()
	defer c.capacityMu.Unlock()
	delete(c.capacities, hostID)
}
