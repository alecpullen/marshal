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
	// WaitingOn is who has the item's next move, from a closed vocabulary:
	// person, worker, checks, forge, need, lane, disk, none.
	WaitingOn string `json:"waitingOn,omitempty"`
	// WaitingSince is when the item began waiting on WaitingOn, or zero when
	// it is not known.
	WaitingSince time.Time `json:"waitingSince"`
	// Actions is the command kinds this item admits now, in a fixed order
	// (factory-manager design D4). It is derived by probing each kind against
	// the same rules the controller refuses by, so an action offered here is
	// never refused for the item's state, and an action absent here is one the
	// item does not take. The vocabulary is closed and shared with the
	// controller: retry, stop, reconcile, drop_need, adopt_head, recover,
	// discard, approve, answer, accept.
	Actions []string `json:"actions,omitempty"`
}

// Who has a factory item's next move (floor attention spec D2). The vocabulary
// is closed so a client switches on it and never parses the bridge's prose.
const (
	FactoryWaitingPerson = "person"
	FactoryWaitingWorker = "worker"
	FactoryWaitingChecks = "checks"
	FactoryWaitingForge  = "forge"
	FactoryWaitingNeed   = "need"
	FactoryWaitingLane   = "lane"
	// FactoryWaitingDisk is a factory spawn the host's free space held back:
	// the state directory's filesystem is below the host's disk floor, so no
	// new checkout is made until it is above it again.
	FactoryWaitingDisk = "disk"
	FactoryWaitingNone = "none"
)

// FactoryHoldDaemonUpdate is the hold a deploy puts on an item: the daemon is
// draining toward a staged build and admits no new step until it restarts.
const FactoryHoldDaemonUpdate = "daemon_update"

// FactoryHoldProviderLimit is the hold a model provider's plan puts on an item:
// a fresh reading of the provider the item's next worker turn would run on has
// a window at or above the host's threshold, so the turn does not start until
// that window resets or a newer reading drops below it (subscription usage
// design U6, plan 4 decision 2). The item holds no lane while it waits.
const FactoryHoldProviderLimit = "provider_limit"

// FactoryHold says why a factory item's next step has not started.
type FactoryHold struct {
	// Reason is a closed vocabulary: FactoryHoldDaemonUpdate or
	// FactoryHoldProviderLimit.
	Reason string `json:"reason"`
	// Step is the kind of the journalled effect that waits (publish, implement,
	// review, spawn, ...), or "continuation" for a delegated turn's next prompt.
	Step string `json:"step"`
	// DrainID names the drain that holds admission, empty when it is not known.
	DrainID string `json:"drainId,omitempty"`
	// Provider names the model provider whose plan window holds the step. Empty
	// for every reason but FactoryHoldProviderLimit.
	Provider string `json:"provider,omitempty"`
	// Until is when the hold lifts: the reset of the window that is full for
	// FactoryHoldProviderLimit, and zero for a reason that names no time.
	Until time.Time `json:"until"`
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

// FactoryProviderPause is one model provider the factory has paused.
type FactoryProviderPause struct {
	// Provider is the provider's name as the agent's configuration has it.
	Provider string `json:"provider"`
	// Until is when the pause lifts and the turns it held are sent again.
	Until time.Time `json:"until"`
	// Reason is the provider's own words for the limit, clipped to a line.
	Reason string `json:"reason,omitempty"`
}

// FactoryProviderHold is one model provider a fresh plan reading holds the
// factory off: a window of its subscription is at or above the host's threshold,
// so no worker turn starts on it until that window resets (subscription usage
// design U6, plan 4 decisions 2 and 7). It is the provider's own reading, not a
// turn that failed: a provider a limit already paused is a
// FactoryProviderPause instead.
type FactoryProviderHold struct {
	// Provider is the provider's name as the agent's configuration has it.
	Provider string `json:"provider"`
	// Reason says which window of the plan is full, in words: "its week window
	// is 96% used".
	Reason string `json:"reason,omitempty"`
	// Until is when that window resets and the factory starts turns on it
	// again, or zero when the reading named no reset.
	Until time.Time `json:"until"`
}

// FactoryHealth is GET /api/factory/health: how the factory's own machinery
// is doing, as opposed to any one item.
//
// It is the scheduler's health and the daemon's, read from memory on request:
// the route makes no forge call, so a Studio poll never spends GitHub quota.
type FactoryHealth struct {
	// Scheduler is "waiting" (start-up recovery has not admitted it),
	// "running" or "stopped".
	Scheduler string `json:"scheduler"`
	// LastPassAt is when a pass last completed without failing, or zero when
	// none has. It is the last good pass and not the last attempt, so an
	// outage does not make a stale pass look current.
	LastPassAt time.Time `json:"lastPassAt"`
	// Failures is the run of consecutive passes that failed, or 0 when the
	// last pass was good.
	Failures int `json:"failures"`
	// LastError is what the most recent failed pass reported, or empty when
	// none has failed since the last good pass.
	LastError string `json:"lastError,omitempty"`
	// LastErrorAt is when that failure happened, or zero when none has.
	LastErrorAt time.Time `json:"lastErrorAt"`
	// ForgePausedTil is when a forge rate limit lifts, or zero when the forge
	// is not paused. It is only ever in the future: a pause that has lifted is
	// served as no pause at all.
	ForgePausedTil time.Time `json:"forgePausedUntil"`
	// ProviderPauses are the model providers the factory has paused because
	// one refused a worker's turn with a rate, usage or quota limit, the one
	// lifting last first. A pause holds the turns on that provider, not the
	// items: their workers are parked and give their lanes back, and the turn
	// is sent again when the pause lifts. Only pauses still in force are
	// served, and none at all is omitted.
	ProviderPauses []FactoryProviderPause `json:"providerPauses,omitempty"`
	// ProviderHolds are the model providers a fresh plan reading holds the
	// factory off before any turn fails: a window of their subscription is at
	// or above the host's threshold, so no worker turn starts on them until it
	// resets. It lists only providers that report usage, and a stale reading
	// holds nothing. None at all is omitted.
	ProviderHolds []FactoryProviderHold `json:"providerHolds,omitempty"`
	// FailingItems is how many items are in a run of consecutive failed
	// observations: items the factory cannot read right now but keeps trying.
	FailingItems int `json:"failingItems"`
	// Restart is the daemon's own pending restart — a new build waiting to
	// load — or nil when none waits.
	Restart *DaemonRestart `json:"restart,omitempty"`
}
