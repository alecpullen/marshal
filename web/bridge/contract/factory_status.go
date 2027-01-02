package contract

import "time"

// FactoryHostReach is one host's reachability as the home last knew it
// (multi-host factory design H7, decision 1): the host an item is placed on
// when the home cannot reach it, and since when. A host is unreachable when
// its tunnel is down, or its capacity call has failed for two consecutive
// reads.
type FactoryHostReach struct {
	Host  string    `json:"host"`
	Since time.Time `json:"since"`
}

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
	// Continuing is how many pieces of plan work the item's newest hand-back
	// said are still to do, and 0 when the item is not continuing one. It is
	// derived from the round's recorded report, so a status line that reads
	// it never parses the bridge's prose to find what is left.
	Continuing int `json:"continuing,omitempty"`
	// RetryNeedsRounds is true when a retry must grant rounds: the item's
	// round allowance is spent.
	RetryNeedsRounds bool `json:"retryNeedsRounds"`
	// RetryNeedsMerges is true when a retry must grant merges: the item's
	// conflict-merge cap is spent, so a retry that granted none would be
	// refused (design D3, D7). It is omitted when false, so a status a client
	// reads from an older bridge keeps its shape.
	RetryNeedsMerges bool `json:"retryNeedsMerges,omitempty"`
	// RetryBrief is the instruction the bridge suggests for a retry of the
	// item's current decision: the findings that keep it from converging, or
	// the failure that stopped it. Empty when there is none. A client
	// pre-fills its retry reason with it.
	RetryBrief string `json:"retryBrief,omitempty"`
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
	// person, worker, checks, forge, need, not_alongside, target, lane, disk,
	// provider, none.
	WaitingOn string `json:"waitingOn,omitempty"`
	// WaitingSince is when the item began waiting on WaitingOn, or zero when
	// it is not known.
	WaitingSince time.Time `json:"waitingSince"`
	// WaitingItems names the items WaitingOn waits for when WaitingOn is need
	// or not_alongside, and is empty for every other wait. It is derived
	// from the queue's own answer, so a client names the partners without
	// deriving the needs graph itself.
	WaitingItems []string `json:"waitingItems,omitempty"`
	// WaitingReason says, in words, what the item is about to do when the
	// scheduler has its next move and the queue names no gate: an item in
	// checking whose checks have finished on the head it pushed and whose
	// derivation makes no step yet is reported as waiting on the worker, and
	// this names the step it is about to derive, so the item never looks like
	// it is waiting on checks that have already answered. It is empty for every
	// other wait, whose reason is the WaitingOn vocabulary itself.
	WaitingReason string `json:"waitingReason,omitempty"`
	// AwaitedCheck is the check a person has to decide on, when that is all the item
	// waits for. It is nil otherwise.
	AwaitedCheck *FactoryAwaitedCheck `json:"awaitedCheck,omitempty"`
	// OptionalCheck is the pending check this item's plan does not expect, when
	// that is all the item waits for. It is nil otherwise.
	OptionalCheck *FactoryOptionalCheck `json:"optionalCheck,omitempty"`
	// Route is the route the item's implementer turn runs on when its
	// approved implementer pool admitted the turn on one: the canonical model
	// reference and optional effort the effect selected (factory provider
	// pools design). It is absent for a turn outside a pool, a pinned route,
	// and an older effect that selected none, so a Studio screen says which
	// model the turn runs on instead of inferring it.
	Route *FactoryProviderPoolRoute `json:"route,omitempty"`
	// RouteReason is the PoolReason of the turn Route belongs to (background
	// lanes D4), and empty when Route is absent.
	RouteReason string `json:"routeReason,omitempty"`
	// Asks are the requests the item's worker agents are parked on when
	// empty: what each asks, which worker asks it, and the session and id an
	// answer names. More than one is possible — an implementer and a reviewer
	// can both be live on an item — so the page draws a card for each. They are
	// read from the fleet when the status is derived and never journalled, so a
	// card answers where the agent's own request is answered and leaves when
	// the next status read no longer carries it.
	Asks []*FactoryWorkerAsk `json:"asks,omitempty"`
	// PendingRevision names the plan change waiting for the person to
	// authorize, reject or withdraw it, or is nil when none is: a proposal the
	// journal holds as proposed or awaiting_authorization whose assessment has
	// settled. It is what lets a client open the one thing being asked without
	// reading the item's whole proposal history, and it names the proposal and
	// the version an authorization sends (plan revisions spec D6).
	PendingRevision *FactoryPendingPlanChange `json:"pendingRevision,omitempty"`
	// Actions is the command kinds this item admits now, in a fixed order
	// (factory-manager design D4). It is derived by probing each kind against
	// the same rules the controller refuses by, so an action offered here is
	// never refused for the item's state, and an action absent here is one the
	// item does not take. The vocabulary is closed and shared with the
	// controller: retry, stop, reconcile, drop_need, adopt_head,
	// delivery_choice, recover, stop_worker, discard, set_route, approve, answer,
	// accept.
	Actions []string `json:"actions,omitempty"`
	// Handover is what the hold's owner needs to work on the branch: the
	// branch, its head and base, the pull request and one line on how to check
	// it out, or the wait while a step still runs. It is present only while
	// the item is held.
	Handover *FactoryHoldHandover `json:"handover,omitempty"`
	// OwnerActions is what the hold's owner may do now, probed as the owner.
	// It is present only while the item is held, and absent from Actions.
	OwnerActions []string `json:"ownerActions,omitempty"`
	// Priority is the item's own tier, EffectivePriority the tier the scheduler
	// uses — the better of its own and every live item that needs it — and
	// InheritedFrom the item whose priority raised it, or "" when nothing did
	// (factory queue priority design D2). They are derived on read from the same
	// helper the queue uses, so the Floor's List, Queue, Item modal and Marshal
	// can never disagree, and they carry the canonical tier
	// (urgent | high | normal | low) rather than the sparse stored form.
	Priority          string `json:"priority,omitempty"`
	EffectivePriority string `json:"effectivePriority,omitempty"`
	InheritedFrom     string `json:"inheritedFrom,omitempty"`
	// HostReach is the item's placed host when the home cannot reach it
	// (multi-host factory design H7, decision 1): the item keeps its
	// placement and waits, and no effect is sent to it.
	HostReach *FactoryHostReach `json:"hostReach,omitempty"`
	// BlockedQueuedCount is how many distinct queued items transitively
	// need this item: one stop here is freezing an entire subtree (blast
	// radius design D1). Closed and stopped items are never counted.
	BlockedQueuedCount int `json:"blockedQueuedCount,omitempty"`
	// BlockedQueuedIDs names the queued items BlockedQueuedCount counts,
	// sorted and bounded, so a client can say which items one stop holds
	// without deriving the needs graph itself.
	BlockedQueuedIDs []string `json:"blockedQueuedIds,omitempty"`
	// Explain is the stop told plainly (factory decision cards R1): what
	// happened, its cause, what the factory already tried and the action the
	// person should most likely take. It is present only when the item holds a
	// decision, and it is derived on request like the rest of the status.
	Explain *FactoryExplain `json:"explain,omitempty"`
}

// FactoryAwaitedCheck is a check that waits for a person's decision outside Marshal.
type FactoryAwaitedCheck struct {
	Name string `json:"name"`
	// Detail is the check's own words.
	Detail string `json:"detail"`
	// URL is where the person decides, or empty when the check carries no link.
	URL string `json:"url,omitempty"`
}

// FactoryOptionalCheck is a pending check the item's plan does not expect.
type FactoryOptionalCheck struct {
	Key FactoryCheckKey `json:"key"`
	// URL is the check's own page, or empty.
	URL string `json:"url,omitempty"`
	// Until is when the factory stops waiting for it by itself, or absent when
	// it will not.
	Until *time.Time `json:"until,omitempty"`
}

// FactoryExplain is a stop told plainly: what happened, its cause, what the
// factory already did about it, and what to do now (factory decision cards
// R1).
type FactoryExplain struct {
	// What is one plain sentence saying what happened.
	What string `json:"what"`
	// Cause is what kind of cause the stop is, from a closed vocabulary:
	// environment, model, code, plan, external, conflict or unknown.
	Cause string `json:"cause"`
	// Tried is the automatic actions the factory already took about the
	// stop, oldest first, the newest few kept.
	Tried []string `json:"tried,omitempty"`
	// Recommend is the one command the person should most likely send, or
	// nil when there is none or the factory settles the stop itself.
	Recommend *FactoryExplainAction `json:"recommend,omitempty"`
	// Alternatives is every other admitted command, each with a one-line
	// consequence.
	Alternatives []FactoryExplainAction `json:"alternatives,omitempty"`
	// Detail is the decision's raw reason, unchanged, for a client to show
	// behind a disclosure rather than in the card's sentence.
	Detail string `json:"detail"`
	// Waiting is set when the factory will settle the stop itself; Recommend
	// is then nil.
	Waiting string `json:"waiting,omitempty"`
}

// FactoryExplainAction is one command an explain offers: an admitted action
// kind, its label, the one line saying what it does, and the brief a retry is
// pre-filled with when the factory suggested one.
type FactoryExplainAction struct {
	Kind        string `json:"kind"`
	Label       string `json:"label"`
	Consequence string `json:"consequence"`
	Reason      string `json:"reason,omitempty"`
}

// Who has a factory item's next move (floor attention spec D2). The vocabulary
// is closed so a client switches on it and never parses the bridge's prose.
const (
	FactoryWaitingPerson = "person"
	FactoryWaitingWorker = "worker"
	FactoryWaitingChecks = "checks"
	FactoryWaitingForge  = "forge"
	FactoryWaitingNeed   = "need"
	// FactoryWaitingNotAlongside is an item held back by an edge that refuses
	// to dispatch beside another item: it waits on that partner, named in
	// WaitingItems, and starts no step until the partner lets go.
	FactoryWaitingNotAlongside = "not_alongside"
	// FactoryWaitingTarget is an item whose failed check also fails on the
	// target branch's current head: it waits on the target branch, as it waits
	// on a need, and starts no round (design D6).
	FactoryWaitingTarget = "target"
	FactoryWaitingLane   = "lane"
	// FactoryWaitingSlot is a step that needs an agent slot and found every one
	// taken: the lanes were free, but the host's slots were held by this
	// factory's own workers or by agents it did not start. Nobody has to act —
	// a slot comes free when a worker finishes — so it is a scheduler wait, not
	// the person's (factory reliability finding 2).
	FactoryWaitingSlot = "slot"
	// FactoryWaitingDisk is a factory spawn the host's free space held back:
	// the state directory's filesystem is below the host's disk floor, so no
	// new checkout is made until it is above it again.
	FactoryWaitingDisk = "disk"
	// FactoryWaitingHost is an item whose first spawn found no eligible host:
	// it waits for a lane, and the queue entry's Lacks names what each host
	// lacks — its project is not registered, no grant covers it, its approved
	// workspace is unavailable, or its capacity admits no lane (multi-host
	// factory design H5, decision 3).
	FactoryWaitingHost = "host"
	// FactoryWaitingProvider is an item the scheduler holds back because the
	// model provider its next turn runs on is paused after a usage, rate or
	// quota limit. Nobody has to act: the pause lifts by itself.
	FactoryWaitingProvider = "provider"
	// FactoryWaitingUnreachable is an item whose placed host the home cannot
	// reach: it keeps its placement and waits, and no effect is sent to it
	// (multi-host factory design H7, decision 1). HostReach names the host
	// and since when.
	FactoryWaitingUnreachable = "unreachable"
	FactoryWaitingNone        = "none"
	// FactoryWaitingHeld is an item one person or agent holds. It waits on
	// the hold, never on the person.
	FactoryWaitingHeld = "held"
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

// FactoryHoldPaused is the hold a person's pause puts on an item: the host's
// factory is halted and admits no new step until a person resumes it.
const FactoryHoldPaused = "paused"

// FactoryHold says why a factory item's next step has not started.
type FactoryHold struct {
	// Reason is a closed vocabulary: FactoryHoldDaemonUpdate,
	// FactoryHoldProviderLimit or FactoryHoldPaused.
	Reason string `json:"reason"`
	// Detail carries the person's words about a pause. Reason is a closed
	// vocabulary and cannot, so a person's reason and name go here.
	Detail string `json:"detail,omitempty"`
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
	// Share says a provider_limit hold is today's share, not a full window.
	Share bool `json:"share,omitempty"`
}

// FactoryPendingPlanChange names the plan change waiting for the person: the
// proposal whose authorization, rejection or withdrawal is the item's next
// move, and the version a command against it must name.
//
// It is a pointer on the status because most items have none, and it is
// derived on request like the rest of the status, never journalled.
type FactoryPendingPlanChange struct {
	// ID is the proposal's id, which every revision command names.
	ID string `json:"id"`
	// Version is the version the proposal had when the status was derived: a
	// command written from a stale read is refused rather than applied to a
	// proposal that has moved.
	Version uint64 `json:"version"`
	// BaseRevision and BaseHash name the approved revision the candidate was
	// written against, so a client can send an authorization without reading
	// the item's approvals.
	BaseRevision uint64 `json:"baseRevision"`
	BaseHash     string `json:"baseHash"`
	// CandidateHash binds the exact candidate bytes the authorization names.
	CandidateHash string `json:"candidateHash"`
	// CreatedBy says who proposed it, and CreatedAt when.
	CreatedBy string    `json:"createdBy,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// Status is the proposal's own word for where it is: proposed or
	// awaiting_authorization.
	Status string `json:"status"`
	// AssessmentState is how the planner's judgement ended, or not_requested
	// when nothing assessed it. The shipped daemon has no planner, so it is
	// unavailable and the person chooses the routing and the strategy.
	AssessmentState string `json:"assessmentState,omitempty"`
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

// FactoryTokenRefusal is one repository whose saved token the forge refuses.
// Its items wait where they are until a token is accepted.
type FactoryTokenRefusal struct {
	RepoID string    `json:"repoId"`
	Forge  string    `json:"forge"`
	Since  time.Time `json:"since"`
}

// FactoryProviderPoolStatus is one provider profile's factory budget and use:
// the caps the operator set, the implementer turns it has reserved, the
// inference requests now in flight, and when a temporary capacity wait on its
// route lifts (factory provider pools design). It lists each profile the host
// caps, pools, or has work reserved on or in flight; none at all is omitted.
type FactoryProviderPoolStatus struct {
	// Provider is the provider profile's name, as the host settings key it.
	Provider string `json:"provider"`
	// Turns is the implementer-turn cap the operator set, or 0 when the
	// profile is not turn-capped.
	Turns int `json:"turns,omitempty"`
	// Reserved is the implementer turns now holding a reservation of it,
	// derived from the journal's unresolved implement effects.
	Reserved int `json:"reserved"`
	// Requests is the in-flight request cap the operator set, or 0 when the
	// profile is not request-capped.
	Requests int `json:"requests,omitempty"`
	// InFlight is the inference requests now holding one of its slots, read
	// from the shared request-slot lease state rather than inferred from
	// turns.
	InFlight int `json:"inFlight"`
	// InFlightKnown is false when the lease state cannot be read here, so
	// InFlight is not a count of nothing.
	InFlightKnown bool `json:"inFlightKnown"`
	// RetryAt is when a temporary capacity wait on its route lifts, or zero
	// when the route is available now.
	RetryAt time.Time `json:"retryAt,omitempty"`
	// FullSpeedTurns is the budget's own field, 0 when it states none.
	FullSpeedTurns int `json:"fullSpeedTurns,omitempty"`
	// MarshalTurn is true while the always-on Marshal thread runs a turn on this
	// provider, which takes one of its lanes (priority routing R7).
	MarshalTurn bool `json:"marshalTurn,omitempty"`
}

// FactoryHealth is GET /api/factory/health: how the factory's own machinery
// is doing, as opposed to any one item.
//
// It is the scheduler's health and the daemon's, read from memory on request:
// the route makes no forge call, so a Studio poll never spends GitHub quota.
type FactoryHealth struct {
	// Scheduler is "waiting" (start-up recovery has not admitted it),
	// "running", "paused", "stuck" (a pass is stuck past the self-restart
	// cap and a person must look) or "stopped".
	Scheduler string `json:"scheduler"`
	// LastPassAt is when a pass last completed without failing, or zero when
	// none has. It is the last good pass and not the last attempt, so an
	// outage does not make a stale pass look current.
	LastPassAt time.Time `json:"lastPassAt"`
	// PassStartedAt is when the pass now running began, or absent when no pass
	// is running. It is what tells a pass that has not returned from a host
	// that has not finished its first pass: a client compares it against a
	// threshold and says the scheduler is stuck past it (reliability finding
	// 2). Absent rather than zero, so an older client ignores it.
	PassStartedAt *time.Time `json:"passStartedAt,omitempty"`
	// PassWork names the step or item the running pass is on, or empty when a
	// pass is not running. It is what the log's stuck-pass warning says, so a
	// Studio reading health names the same step.
	PassWork string `json:"passWork,omitempty"`
	// StuckDump is the newest stack dump a stuck pass left, or empty when
	// there is none.
	StuckDump string `json:"stuckDump,omitempty"`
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
	// TokenRefusals are the repositories whose saved token the forge refuses
	// with a 401. Their items wait where they are until a token is accepted.
	// None at all is omitted.
	TokenRefusals []FactoryTokenRefusal `json:"tokenRefusals,omitempty"`
	// ProviderPauses are the model providers the factory has paused because
	// one refused a worker's turn with a rate, usage or quota limit, the one
	// lifting last first. A pause holds the turns on that provider, not the
	// items: their workers are parked and give their lanes back, and the turn
	// is sent again when the pause lifts. Only pauses still in force are
	// served, and none at all is omitted.
	ProviderPauses []FactoryProviderPause `json:"providerPauses,omitempty"`
	// Pause is a person's halt of the host's factory, or nil when it is not
	// paused. It carries who set it and why, which the closed Scheduler
	// vocabulary cannot.
	Pause *FactoryPause `json:"pause,omitempty"`
	// ProviderHolds are the model providers a fresh plan reading holds the
	// factory off before any turn fails: a window of their subscription is at
	// or above the host's threshold, so no worker turn starts on them until it
	// resets. It lists only providers that report usage, and a stale reading
	// holds nothing. None at all is omitted.
	ProviderHolds []FactoryProviderHold `json:"providerHolds,omitempty"`
	// ProviderPools are the host's provider profiles that are capped, pooled,
	// have implementer turns reserved, or have inference requests in flight:
	// the caps the operator set, the turns reserved, the requests in flight
	// read from the shared slot lease state, and when a temporary capacity
	// wait lifts. None at all is omitted.
	ProviderPools []FactoryProviderPoolStatus `json:"providerPools,omitempty"`
	// PoolChoices is what each host pool would do with new work now, by
	// priority. Absent when the host defines no pool.
	PoolChoices []FactoryPoolChoice `json:"poolChoices,omitempty"`
	// FailingItems is how many items are in a run of consecutive failed
	// observations: items the factory cannot read right now but keeps trying.
	FailingItems int `json:"failingItems"`
	// IdleItems is how many items should be moving: an item in checking whose
	// checks have finished on the head it pushed and whose derivation makes no
	// step, waiting longer than its ready poll interval. The checks have
	// answered and nothing else is running, so the scheduler owes the item its
	// next step; the Floor reports them as waiting on the worker, never on
	// checks (design D6).
	IdleItems int `json:"idleItems"`
	// Restart is the daemon's own pending restart — a new build waiting to
	// load — or nil when none waits.
	Restart *DaemonRestart `json:"restart,omitempty"`
	// Signals are the host's early warnings: the temp filesystem filling, a
	// model whose turns keep failing, or a reviewer model whose clean reviews
	// fail CI. Computed read-only from the journal plus statfs, cached for 60s.
	Signals []FactorySignal `json:"signals,omitempty"`
}

// The states a provider's row can be in for one priority.
const (
	FactoryPoolOpen   = "open"   // a turn would start on it now
	FactoryPoolSlower = "slower" // it would start beyond its full-speed lanes
	FactoryPoolKept   = "kept"   // its plan is past the share kept for high priority
	FactoryPoolShare  = "share"  // today's share of its plan is used
	FactoryPoolFull   = "full"   // it has no lane free
	FactoryPoolPaused = "paused" // it is limited, or its plan is at the host's threshold
)

// FactoryPoolChoice is what one host pool would do with a new turn of one
// priority now: its rows in the order they are tried.
type FactoryPoolChoice struct {
	Pool string `json:"pool"`
	// Tier is "high", "normal" or "low". Urgent follows high.
	Tier string                 `json:"tier"`
	Rows []FactoryPoolChoiceRow `json:"rows"`
}

// FactoryPoolChoiceRow is one route of a FactoryPoolChoice.
type FactoryPoolChoiceRow struct {
	// Model is the route's reference, as the pool states it.
	Model string `json:"model"`
	State string `json:"state"`
	// Next is true for the one row the next turn would take. No row has it
	// when every one is closed.
	Next bool `json:"next,omitempty"`
	// Until is when a paused row opens again, or absent when that is not known.
	Until *time.Time `json:"until,omitempty"`
	// Shared names the group whose providers this row shares its work with, ""
	// when it stands alone.
	Shared string `json:"shared,omitempty"`
	// Left is how much of today's share is left there, 0 to 1. It is absent for
	// a provider that reports no figure.
	Left *float64 `json:"left,omitempty"`
}
