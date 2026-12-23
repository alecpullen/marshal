package bridge

import (
	"errors"
	"time"
)

// errFactoryWorkerBusy is a park refused because the worker's turn or work is
// not confirmed idle yet. Nothing was done to the worker.
var errFactoryWorkerBusy = errors.New("factory: turn is not confirmed idle")

// factoryParkBusyLimit is how long after a park step was created a busy worker
// is waited for before the person is asked.
const factoryParkBusyLimit = 10 * time.Minute

// factoryParkWaits reports whether e is a park that runErr refused as busy and
// that is still inside the limit.
func factoryParkWaits(e FactoryEffect, runErr error, now time.Time) bool {
	if e.Kind != "park" || !errors.Is(runErr, errFactoryWorkerBusy) {
		return false
	}
	return now.Before(e.CreatedAt.Add(factoryParkBusyLimit))
}

// requeuePark puts a park that did not run back to prepared.
// The caller holds c.mu.
func (c *FactoryController) requeuePark(item FactoryItem, e FactoryEffect) error {
	_, err := c.internalUpdate(item, "park_retry", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "dispatched" {
			return ErrFactoryConflict
		}
		last.Status = "prepared"
		return nil
	})
	return err
}

// settleBusyPark puts an uncertain park back to prepared, clears its recovery
// decision and restores the item's state, with one history entry
// "park_settled".
func (c *FactoryController) settleBusyPark(item FactoryItem, e FactoryEffect) (FactoryItem, error) {
	return c.internalUpdate(item, "park_settled", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "uncertain" {
			return ErrFactoryConflict
		}
		last.Status = "prepared"
		if dst.Decision != nil && dst.Decision.Kind == "recovery" {
			dst.Decision = nil
		}
		if dst.State == "needs_input" || dst.State == "recovering" {
			dst.State = factoryStateAfterRecovery(*last)
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "park_settled", EffectID: e.ID,
			Message: "the park was refused while the worker was busy and the worker is now confirmed idle; it is tried again"})
		return nil
	})
}
