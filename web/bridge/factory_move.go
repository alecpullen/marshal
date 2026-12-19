package bridge

import (
	"context"
	"fmt"
	"strings"
)

// factoryPublishedHead is the head the item's latest round published, or
// empty when the latest round has not been published (multi-host factory
// design H5, decision 5). A round's HeadSHA is set by its publish effect, so
// a round with no head has nothing yet to start fresh from.
func factoryPublishedHead(i FactoryItem) string {
	if len(i.Rounds) == 0 {
		return ""
	}
	return strings.TrimSpace(i.Rounds[len(i.Rounds)-1].HeadSHA)
}

// factoryMoveBlockedByWorker reports whether a worker of the item is running
// or a step is in flight: a move is admitted only when no worker is running
// (design H5, decision 5). A parked worker stopped its runtime and holds no
// lane; an effect prepared, dispatched or uncertain has not settled.
func factoryMoveBlockedByWorker(i FactoryItem) bool {
	for _, e := range i.Effects {
		if e.Status == "prepared" || e.Status == "dispatched" || e.Status == "uncertain" {
			return true
		}
	}
	for _, w := range i.Workers {
		if !w.Parked {
			return true
		}
	}
	return false
}

// moveItem is the operator's `move` command (multi-host factory design H5,
// decision 5). It is admitted only when the item is placed, its latest round
// is published and no worker is running. It records the new placement,
// removes the old host's workers so the next spawn starts fresh from the
// published head, and asks the old host to release its checkouts.
func (c *FactoryController) moveItem(ctx context.Context, itemID string, cmd FactoryCommand, p *factoryPrincipal) (FactoryItem, error) {
	if cmd.Move == nil || strings.TrimSpace(cmd.Move.Host) == "" {
		return FactoryItem{}, fmt.Errorf("%w: a move names the host to move to", errFactoryInput)
	}
	target := strings.TrimSpace(cmd.Move.Host)
	if target == factoryHostAny {
		return FactoryItem{}, fmt.Errorf("%w: a move names a host, not any", errFactoryInput)
	}
	current, err := c.store.Get(itemID)
	if err != nil {
		return FactoryItem{}, err
	}
	if current.Placement == nil || current.Placement.Name == "" {
		return FactoryItem{}, fmt.Errorf("%w: the item is not placed yet, so there is no host to move it from", ErrFactoryConflict)
	}
	if target != factoryHostLocal && c.hosts[target] == nil {
		return FactoryItem{}, fmt.Errorf("%w: move target %q is not a host the home knows", ErrFactoryConflict, target)
	}
	if err := c.store.validateHostKnown(target); err != nil {
		return FactoryItem{}, err
	}
	if factoryPublishedHead(current) == "" {
		return FactoryItem{}, fmt.Errorf("%w: the latest round is not published yet, so the item cannot be moved", ErrFactoryConflict)
	}
	if factoryMoveBlockedByWorker(current) {
		return FactoryItem{}, fmt.Errorf("%w: a worker is running, so the item cannot be moved", ErrFactoryConflict)
	}
	if c.factoryMultiHost() {
		// The target must admit the item (design H5): the project registered
		// there, a grant covering it, the approved workspace available and a
		// capacity report that names it. A target that lacks only a free lane
		// is eligible and busy: the item is placed there and waits for a lane
		// on its new host.
		var lacks []string
		for _, lack := range c.factoryHostLacks(current, target) {
			if lack == "lanes" {
				continue
			}
			lacks = append(lacks, lack)
		}
		if len(lacks) > 0 {
			return FactoryItem{}, fmt.Errorf("%w: move target %q does not admit the item: it lacks %s", ErrFactoryConflict, target, strings.Join(lacks, ", "))
		}
	}
	oldHost := current.Placement.Name
	oldWorkers := append([]FactoryWorker(nil), current.Workers...)
	instanceID := target
	if cap, ok := c.hostCapacity(target); ok && cap.InstanceID != "" {
		instanceID = cap.InstanceID
	}
	raw, err := factoryCommandJournal(cmd, p)
	if err != nil {
		return FactoryItem{}, err
	}
	now := c.now()
	saved, err := c.store.Update(itemID, cmd.RequestID, cmd.ExpectedVersion, raw, func(dst *FactoryItem) error {
		if dst.Placement == nil || dst.Placement.Name == "" {
			return fmt.Errorf("%w: the item is not placed yet", ErrFactoryConflict)
		}
		// Record the new placement with the host's instance identity.
		dst.Placement = &FactoryPlacement{InstanceID: instanceID, Name: target, At: now}
		dst.HostID = factoryLegacyHostID(target)
		// The old host's parked workers are released and forgotten here, so
		// the next spawn on the new host starts fresh from the published
		// head rather than resuming an old worker.
		kept := make([]FactoryWorker, 0, len(dst.Workers))
		for _, w := range dst.Workers {
			if factoryWorkerHost(w) == oldHost {
				continue
			}
			kept = append(kept, w)
		}
		dst.Workers = kept
		dst.History = append(dst.History, FactoryEvent{
			At: now, Kind: "move",
			Message: fmt.Sprintf("moved from %s to %s (%s)", oldHost, target, instanceID),
		})
		return nil
	}, now)
	if err != nil {
		return FactoryItem{}, err
	}
	c.noteItem(saved)
	// Ask the old host to release every worker it held for the item.
	if oldHost != "" && len(oldWorkers) > 0 {
		if host, herr := c.hostFor(oldHost); herr == nil {
			for _, w := range oldWorkers {
				if factoryWorkerHost(w) != oldHost {
					continue
				}
				_ = host.Release(ctx, saved, w)
			}
		}
	}
	c.clearHostWait(itemID)
	c.clearLaneWant(itemID)
	c.clearPartnerWait(itemID)
	c.Wake()
	return saved, nil
}
