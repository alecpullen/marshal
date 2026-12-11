package contract

import "time"

// FactoryItemStatus is what the bridge derives about one factory item when it
// is asked: why it stopped, what it continues into, and what its worker and
// retained checkout hold. It is served beside the journal record, never stored.
// Nothing here is journalled: the bridge computes it on request from the
// item's record, the controller's last observation of that item, and local git
// in the worker's retained checkout, so a Studio poll never reaches the forge
// and never spends quota.
type FactoryItemStatus struct {
	// ItemID is the item this status describes.
	ItemID string `json:"itemId"`
	// Cause is why the item stopped, as a closed vocabulary, or empty when it
	// holds no decision.
	Cause string `json:"cause,omitempty"`
	// Next is the effect kind the item continues into once its decision is
	// cleared, or empty when it derives no step.
	Next string `json:"next,omitempty"`
	// NextRound is the round a Next of "implement" would run, else 0.
	NextRound int `json:"nextRound,omitempty"`
	// RetryNeedsRounds is true when a retry must grant rounds: the item's
	// round allowance is spent.
	RetryNeedsRounds bool `json:"retryNeedsRounds"`
	// Worker is the item's newest worker as the fleet holds it, or nil when
	// the item has none.
	Worker *FactoryWorkerStatus `json:"worker,omitempty"`
	// CheckoutHead is HEAD of the newest implementer's retained checkout, or
	// empty when it cannot be read.
	CheckoutHead string `json:"checkoutHead,omitempty"`
	// Unpushed counts the commits in that checkout the delivery pull request's
	// head does not have; it is meaningful only when UnpushedKnown is true.
	Unpushed      int  `json:"unpushed"`
	UnpushedKnown bool `json:"unpushedKnown"`
	// Mergeable is the forge's last word on merging the pull request, or
	// empty when the controller has never observed it.
	Mergeable string `json:"mergeable,omitempty"`
	// ObservedAt is when the observation behind Mergeable was taken, or zero
	// when the controller has never read the item successfully. It is that
	// read's time and not the item's last attempt, so a failed read during an
	// outage does not make stale evidence look freshly confirmed.
	ObservedAt time.Time `json:"observedAt"`
	// Held is set while the daemon's restart drain is closed to new work and the
	// item's next step is journalled but not started. The item is waiting for
	// the daemon update, not running: the step is dispatched by the new daemon.
	// It is nil when nothing holds the item, which is every item on a daemon
	// with no drain in flight.
	Held *FactoryHold `json:"held,omitempty"`
}

// FactoryHoldDaemonUpdate is the hold a deploy puts on an item: the daemon is
// draining toward a staged build and admits no new step until it restarts.
const FactoryHoldDaemonUpdate = "daemon_update"

// FactoryHold says why a factory item's next step has not started.
type FactoryHold struct {
	// Reason is a closed vocabulary; today only FactoryHoldDaemonUpdate.
	Reason string `json:"reason"`
	// Step is the kind of the journalled effect that waits (publish, implement,
	// review, spawn, ...), or "continuation" for a delegated turn's next prompt.
	Step string `json:"step"`
	// DrainID names the drain that holds admission, empty when it is not known.
	DrainID string `json:"drainId,omitempty"`
}

// FactoryWorkerStatus is the newest worker of an item as the fleet holds it.
type FactoryWorkerStatus struct {
	AgentID string `json:"agentId"`
	Role    string `json:"role"`
	// State is "live" (a runtime is running), "parked" (the item gave it
	// back and its checkout is kept) or "stopped" (neither).
	State string `json:"state"`
}

// FactoryStatuses is GET /api/factory/statuses: one status per item the
// factory holds, keyed by item id.
type FactoryStatuses struct {
	Statuses map[string]FactoryItemStatus `json:"statuses"`
}
