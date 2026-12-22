package contract

import "time"

// The coordinator contract: one host-local coordinated task (Marshal's own
// conversation), the thread it was opened from, and the read-only attention
// summary it may ask about.
//
// A task belongs to exactly one daemon. Host is the serving daemon's own
// identity, not something a client may choose: the same task ID on another
// host names a different task, and Studio routes carry the host they were read
// from so a link never resolves against the wrong one.
//
// Nothing here carries a credential, a path or a project root. A project is
// named by the opaque ID the daemon minted, which is what an access check is
// keyed by.

// CoordinatorThreadRef identifies one source a coordinated task points at: the
// project it belongs to, what kind of thing it is, and its own id.
type CoordinatorThreadRef struct {
	ProjectID string `json:"projectId"`
	// Kind is "agent" (a fleet thread), "intake" (an unconfirmed submission),
	// "pull" (a pull request) or "review" (a pull request ready to review).
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// CoordinatorTaskStatus is where a coordinated task stands.
type CoordinatorTaskStatus string

// The task states.
const (
	// CoordinatorTaskOpen means the task may still dispatch work: it is open
	// and nothing has asked it to stop.
	CoordinatorTaskOpen CoordinatorTaskStatus = "open"
	// CoordinatorTaskStopping means a stop is durable and not yet confirmed:
	// no new assignment may be dispatched for the task, its owned pending intake
	// is being withdrawn, and the workers the task created are being cancelled.
	// It is the state a screen shows as pending until the daemon answers that
	// the stop took. A bridge that dies while stopping resumes it from this
	// record rather than from a cancellation that may never have been sent.
	CoordinatorTaskStopping CoordinatorTaskStatus = "stopping"
	// CoordinatorTaskStopped means the stop settled: every worker the task
	// created is cancelled or gone, every owned submission is withdrawn, and
	// the work a linked thread or a failed assignment represents keeps its own
	// outcome. A stopped task dispatches nothing.
	CoordinatorTaskStopped CoordinatorTaskStatus = "stopped"
)

// CoordinatorScopeEntry is one project a task's scope names, together with the
// daemon instance that owns it: the qualified form of a scope.
//
// An entry that names no host is the daemon serving the request — the legacy
// reading of a scope — and never "every enrolled host". A remote destination is
// therefore always named explicitly, and a task whose scope is empty stays
// host-local: it expands to the projects the serving daemon registered, and to
// nothing else.
type CoordinatorScopeEntry struct {
	// Host is the owning daemon's instance identity (DaemonInfo.InstanceID).
	// Empty means the daemon serving the request.
	Host string `json:"host,omitempty"`
	// ProjectID is the opaque project ID that daemon minted. A path is never a
	// project identity: two daemons can hold the same path.
	ProjectID string `json:"projectId"`
}

// CoordinatorTask is one host-local coordinated task: a durable task ID, the
// coordinator conversation's session, an optional source thread, a title, a
// status and a revision.
type CoordinatorTask struct {
	ID string `json:"id"`
	// SessionID is the coordinator conversation's ACP session, minted by the
	// daemon and persisted here so the conversation outlives a browser.
	SessionID string                `json:"sessionId"`
	Title     string                `json:"title,omitempty"`
	Status    CoordinatorTaskStatus `json:"status"`
	Revision  uint64                `json:"revision"`
	Source    *CoordinatorThreadRef `json:"source,omitempty"`
	// Projects are the opaque project IDs this task may read. An empty list is
	// the host-local scope: every project registered on the serving daemon,
	// checked per read.
	Projects []string `json:"projects"`
	// Scope is the explicit, qualified scope: one entry per project together
	// with the daemon that owns it. It is what a task that delegates to another
	// host says; a task that states none keeps the host-local reading of
	// Projects, and an empty scope never expands to an enrolled remote host.
	Scope []CoordinatorScopeEntry `json:"scope,omitempty"`
	// Host is the serving daemon's identity (its socket path), so a client can
	// tell this task apart from one with the same ID on another host.
	Host string `json:"host,omitempty"`
	// FactoryCursor is where this conversation's factory catch-up last read to
	// (factory-manager design D9). It is opaque, it is the bridge's to write —
	// factory_changes stores the cursor it answers when a session bound to this
	// task asks without one — and it is absent from a task that has never read.
	FactoryCursor string `json:"factoryCursor,omitempty"`
	// Primary is the host's one Marshal conversation: the task the daemon runs
	// its coordinator agent under. No other task carries it.
	Primary   bool      `json:"primary,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// CoordinatorTaskList is GET /api/coordinator/tasks.
type CoordinatorTaskList struct {
	Tasks []CoordinatorTask `json:"tasks"`
	Host  string            `json:"host,omitempty"`
}

// CoordinatorCreateRequest is POST /api/coordinator/tasks: the first send of a
// coordinator destination. RequestID is the client's idempotency key, reused
// for retries of the same content.
type CoordinatorCreateRequest struct {
	RequestID string                `json:"requestId"`
	Title     string                `json:"title,omitempty"`
	Source    *CoordinatorThreadRef `json:"source,omitempty"`
	Projects  []string              `json:"projects,omitempty"`
	// Scope is the qualified scope: the projects this task may act on, each with
	// the daemon instance that owns it. A destination on another host is named
	// here explicitly; naming none is the host-local scope and stays one.
	Scope []CoordinatorScopeEntry `json:"scope,omitempty"`
}

// CoordinatorCreateResult is POST /api/coordinator/tasks's answer. Created is
// false when the request ID replayed an existing task, which is what tells a
// retry from a fresh destination.
type CoordinatorCreateResult struct {
	Task    CoordinatorTask `json:"task"`
	Created bool            `json:"created"`
}

// CoordinatorAssignmentRelationship is what an assignment's target is: a worker
// the coordinated task created, or a thread that already existed and is linked.
type CoordinatorAssignmentRelationship string

// The relationship kinds.
const (
	// CoordinatorAssignmentWorker means the assignment created a worker: a
	// project agent of its own, started under the assignment's identity.
	CoordinatorAssignmentWorker CoordinatorAssignmentRelationship = "worker"
	// CoordinatorAssignmentThread means the assignment linked a thread that was
	// already running in the target project. A linked thread is observed by
	// default; its instruction reaches it only when a person explicitly directed
	// that thread, which the bridge verifies rather than the caller.
	CoordinatorAssignmentThread CoordinatorAssignmentRelationship = "thread"
)

// CoordinatorAssignmentState is where one assignment stands.
type CoordinatorAssignmentState string

// The assignment states.
const (
	// CoordinatorAssignmentDispatching means the intent and its dispatch
	// identity are durable and the dispatch has not resolved yet: the worker
	// has not acknowledged, or an unconfirmed submission is not yet stored. It
	// survives a restart, which is what lets the next dispatch resume the
	// assignment instead of starting a second worker.
	CoordinatorAssignmentDispatching CoordinatorAssignmentState = "dispatching"
	// CoordinatorAssignmentPending means the assignment is intake awaiting a
	// person's confirmation. It is not running, and nothing has been started.
	CoordinatorAssignmentPending CoordinatorAssignmentState = "pending"
	// CoordinatorAssignmentRunning means a worker acknowledged the assignment:
	// its session exists and its instruction reached it.
	CoordinatorAssignmentRunning CoordinatorAssignmentState = "running"
	// CoordinatorAssignmentLinked means an existing thread is linked. Nothing
	// was started; the thread is observed and, only under explicit user
	// direction, receives the assignment's instruction.
	CoordinatorAssignmentLinked CoordinatorAssignmentState = "linked"
	// CoordinatorAssignmentFailed means this target could not be dispatched.
	// Its siblings are unaffected.
	CoordinatorAssignmentFailed CoordinatorAssignmentState = "failed"
	// CoordinatorAssignmentExpired means an unconfirmed submission lapsed
	// before a person confirmed it.
	CoordinatorAssignmentExpired CoordinatorAssignmentState = "expired"
	// CoordinatorAssignmentStopped is where the task stop scope moves an
	// assignment. Nothing in this phase writes it.
	CoordinatorAssignmentStopped CoordinatorAssignmentState = "stopped"
)

// CoordinatorAssignmentFailure is the machine-readable reason an assignment
// failed. It is empty for every other state.
const (
	// CoordinatorFailureUnknownProject names a project ID this daemon did not
	// mint, or one outside the task's scope.
	CoordinatorFailureUnknownProject = "unknown_project"
	// CoordinatorFailureUnknownThread names a thread the target project does not
	// hold: a link never widens to another project's agent.
	CoordinatorFailureUnknownThread = "unknown_thread"
	// CoordinatorFailureUnauthorized means the task's effective access on the
	// target project does not hold the capability dispatching needs.
	CoordinatorFailureUnauthorized = "unauthorized"
	// CoordinatorFailureUnavailable means the dispatch could not be attempted:
	// the store, the access policy or the target project is unreadable.
	CoordinatorFailureUnavailable = "unavailable"
	// CoordinatorFailureUserDirectionRequired means the target asked to steer an
	// existing thread and no person's direction for that thread was verified.
	CoordinatorFailureUserDirectionRequired = "user_direction_required"
	// CoordinatorFailureWithdrawn means the assignment's unconfirmed submission
	// was withdrawn or denied before a person confirmed it: nothing was
	// started, and the ask it named is gone.
	CoordinatorFailureWithdrawn = "withdrawn"
)

// CoordinatorWorkerRef names the worker an assignment created.
type CoordinatorWorkerRef struct {
	AgentID string `json:"agentId"`
	// SessionID is the worker's ACP session. It is empty until the worker
	// acknowledges, which is when its assignment becomes running.
	SessionID string `json:"sessionId,omitempty"`
}

// CoordinatorAssignment is one coordinated task's assignment to one target
// project: what it asked for, what that became, and how far it got.
//
// The assignment ID is the assignment's dispatch identity, not just a label:
// it is minted and persisted before any side effect and is the identity the
// pending submission, the spawn claim and the worker's own record all carry, so
// a retry, a confirmation, a reconnect and a daemon restart all resolve to one
// outcome.
type CoordinatorAssignment struct {
	ID     string `json:"id"`
	TaskID string `json:"taskId"`
	// Host is the instance identity of the daemon that owns the target project:
	// where this assignment's work runs. It is empty when that daemon is the one
	// serving the read — the host-local case — and names another instance when
	// the assignment was submitted there over the peer interface.
	Host string `json:"host,omitempty"`
	// ProjectID is the target project's canonical daemon ID, never a display
	// name or a path.
	ProjectID string `json:"projectId"`
	// ProjectName is what the daemon calls that project: the last segment of its
	// root, which is what a person says. It is display text, filled on every read
	// rather than stored, so a renamed project reads under its new name.
	ProjectName string `json:"projectName,omitempty"`
	// Instruction is what the task asked this project to do, as the task wrote
	// it. It is display text in the caller's own words, never markup.
	Instruction  string                            `json:"instruction,omitempty"`
	Relationship CoordinatorAssignmentRelationship `json:"relationship"`
	State        CoordinatorAssignmentState        `json:"state"`
	// IntakeID is the pending submission an unconfirmed assignment awaits. It is
	// the assignment's own identity in the intake queue.
	IntakeID string `json:"intakeId,omitempty"`
	// Worker is the agent this assignment created, once one exists.
	Worker *CoordinatorWorkerRef `json:"worker,omitempty"`
	// Thread is the existing thread a linked assignment observes.
	Thread *CoordinatorThreadRef `json:"thread,omitempty"`
	// ResultRevision is the newest revision of this assignment's observed
	// result. Zero means nothing has been observed yet; it advances only when an
	// observation sees a different result, so a client can tell a quiet worker
	// from a stale record.
	ResultRevision uint64 `json:"resultRevision"`
	// Failure is the machine-readable reason when the state is failed.
	Failure string `json:"failure,omitempty"`
	// Reason explains a failed, expired or not-yet-resolved assignment in words
	// meant for a person.
	Reason    string    `json:"reason,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// CoordinatorAssignTarget is one target of a dispatch: the canonical project it
// names, what that project should do, and — optionally — an existing thread to
// link instead of starting a worker.
type CoordinatorAssignTarget struct {
	// Host is the instance identity of the daemon that owns the project. Empty
	// means the daemon serving the request — the legacy reading — and never
	// "every joined host": a target on another daemon names it explicitly, and
	// that daemon makes its own decision about the assignment.
	Host string `json:"host,omitempty"`
	// ProjectID is the project's canonical daemon ID.
	ProjectID   string `json:"projectId"`
	Instruction string `json:"instruction,omitempty"`
	// ThreadID links an existing thread in the target project rather than
	// starting a worker. It must belong to that project.
	ThreadID string `json:"threadId,omitempty"`
	// Steer asks that the linked thread be given the instruction. It is admitted
	// only when a person's direction for that thread is verified; without one the
	// dispatch is refused before anything is recorded.
	Steer bool `json:"steer,omitempty"`
}

// CoordinatorAssignRequest is one task-scoped dispatch. RequestID is the
// caller's idempotency key: every retry of the same targets carries it, so a
// second press, a lost answer or a restart resolves to the assignments the first
// request recorded instead of dispatching again.
type CoordinatorAssignRequest struct {
	RequestID string                    `json:"requestId"`
	Targets   []CoordinatorAssignTarget `json:"targets"`
}

// CoordinatorAssignResult is one dispatch's answer: one entry per target, in
// request order. A target that failed carries its own failure, and its eligible
// siblings still progress.
type CoordinatorAssignResult struct {
	TaskID       string                  `json:"taskId"`
	TaskRevision uint64                  `json:"taskRevision,omitempty"`
	Assignments  []CoordinatorAssignment `json:"assignments"`
}

// CoordinatorStopResult is POST /api/coordinator/tasks/{id}/stop's answer: the
// task as the stop left it, what each of its assignments settled to, and the
// result reported back into the source thread.
//
// Stopping is one request and one answer, so a screen shows the stop as pending
// until this arrives: Task.Status is stopping when the daemon recorded the
// intent but could not confirm the cancellation of every worker it created, and
// stopped when it did. Both answers carry the same fields, so a repeat after a
// reconnect reads the settled state rather than inventing one.
type CoordinatorStopResult struct {
	Task        CoordinatorTask         `json:"task"`
	Assignments []CoordinatorAssignment `json:"assignments"`
	Delivery    *CoordinatorDelivery    `json:"delivery,omitempty"`
}

// CoordinatorAssignmentList is one task's assignments, as a read reports them.
//
// Delivery is the newest informational update this task posted back to its
// source thread. It is carried by the read rather than pushed only, so a
// source whose viewer was not attached when the result was ready still shows
// it: the record is durable and the next read is what draws it.
type CoordinatorAssignmentList struct {
	TaskID      string                  `json:"taskId"`
	Host        string                  `json:"host,omitempty"`
	Assignments []CoordinatorAssignment `json:"assignments"`
	Delivery    *CoordinatorDelivery    `json:"delivery,omitempty"`
}

// CoordinatorDelivery is one coordinated task's informational update to the
// source thread it was handed off from.
//
// It is not an agent turn: nothing is prompted and no session is started, so a
// delivery reaches a thread that has no viewer attached and one whose agent is
// idle alike. EventID is stable for the task, which is what makes a retry, a
// reconnect or a second observation update the one delivered result instead of
// posting a duplicate summary.
type CoordinatorDelivery struct {
	TaskID string                `json:"taskId"`
	Source *CoordinatorThreadRef `json:"source,omitempty"`
	// EventID is the delivery's stable identity. A second attempt with the same
	// EventID replaces the record rather than appending another result.
	EventID string `json:"eventId"`
	// Text is display text: what the task's assignments did, in the daemon's
	// own words. It is never markup, and it names no host path.
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

// CoordinatorSourceView is one source thread's handoff as a thread screen reads
// it: the coordinated task opened from that thread (when there is one), its
// assignments, and the newest delivered result.
//
// Task is absent for a thread nothing was handed off from, which is a valid
// answer — the screen then draws no handoff rather than an error.
type CoordinatorSourceView struct {
	Host        string                  `json:"host,omitempty"`
	Task        *CoordinatorTask        `json:"task,omitempty"`
	Assignments []CoordinatorAssignment `json:"assignments"`
	Delivery    *CoordinatorDelivery    `json:"delivery,omitempty"`
}

// CoordinatorTargetCandidate is one project a handoff target could have meant:
// the canonical id to name it by, and the display name a person reads.
type CoordinatorTargetCandidate struct {
	ProjectID string `json:"projectId"`
	Name      string `json:"name"`
}

// CoordinatorHandoffTarget is one target a handoff names. It is a canonical
// project id, or the project's display name as the person said it ("the CLI");
// the bridge resolves a name against the projects this host registered and
// asks one question when it cannot.
type CoordinatorHandoffTarget struct {
	ProjectID string `json:"projectId,omitempty"`
	// Project is the display name a person used. It is resolved here, never
	// passed through as a path.
	Project     string `json:"project,omitempty"`
	Instruction string `json:"instruction"`
	// ThreadID links an existing thread in the target project instead of
	// starting a worker, and Steer asks that it be given the instruction —
	// admitted only with the person's verified direction.
	ThreadID string `json:"threadId,omitempty"`
	Steer    bool   `json:"steer,omitempty"`
}

// CoordinatorHandoffRequest is the handoff tool's arguments: what the source
// session asks for, the projects it asks, and the findings they need.
//
// The source is never here. It is the session the transport authenticated, so
// a caller cannot hand work off from a thread it does not hold.
type CoordinatorHandoffRequest struct {
	RequestID string `json:"requestId"`
	// Outcome is what the handoff asks for, in the source's words. It names the
	// task and is the instruction of a target that states none of its own.
	Outcome string `json:"outcome"`
	// Findings is what the target projects need to know to act: the evidence
	// the source gathered. It travels with every target's instruction.
	Findings string                     `json:"findings,omitempty"`
	Targets  []CoordinatorHandoffTarget `json:"targets"`
}

// CoordinatorClarification is the one question a handoff asks before it
// dispatches to a target it could not resolve to exactly one project.
//
// Nothing is dispatched while it stands: an ambiguous name is answered with the
// projects it could mean, and the person's answer is a target that names one.
type CoordinatorClarification struct {
	// Name is the target as the handoff wrote it, quoted in the question.
	Name string `json:"name"`
	// Question is the whole question, in words meant for a person.
	Question   string                       `json:"question"`
	Candidates []CoordinatorTargetCandidate `json:"candidates"`
}

// CoordinatorHandoffResult is the handoff tool's answer: the task the source is
// linked to, the assignments each target resolved to, and either the one
// clarifying question that held the dispatch back or the delivery that
// reported it.
type CoordinatorHandoffResult struct {
	TaskID string                `json:"taskId,omitempty"`
	Host   string                `json:"host,omitempty"`
	Source *CoordinatorThreadRef `json:"source,omitempty"`
	// Assignments is empty when a clarification held the dispatch back.
	Assignments   []CoordinatorAssignment   `json:"assignments"`
	Clarification *CoordinatorClarification `json:"clarification,omitempty"`
	Delivery      *CoordinatorDelivery      `json:"delivery,omitempty"`
}

// DeltaCoordinator announces a coordinated task's assignments, or the delivery
// it posted to its source, on the fleet stream.
//
// It is a fleet delta like any other, so a Studio already following the fleet
// receives it without a second subscription, and a client that reconnects reads
// the snapshot (CoordinatorAssignmentList, CoordinatorSourceView) rather than
// replaying. SessionID is the source thread's agent id when the task has one.
const DeltaCoordinator DeltaKind = "coordinator"

// CoordinatorDelta is a "coordinator" fleet delta: one task's assignments and
// its newest source delivery.
//
// It carries whole assignment rows rather than a count, so a live client
// updates the same fields a snapshot would give it and the two cannot disagree.
type CoordinatorDelta struct {
	Kind        DeltaKind               `json:"kind"`
	SessionID   string                  `json:"sessionId,omitempty"`
	TaskID      string                  `json:"taskId"`
	Host        string                  `json:"host,omitempty"`
	Source      *CoordinatorThreadRef   `json:"source,omitempty"`
	Assignments []CoordinatorAssignment `json:"assignments"`
	Delivery    *CoordinatorDelivery    `json:"delivery,omitempty"`
}

// CoordinatorAttentionKind is what an attention entry is: an ask that needs a
// decision, or a review that is ready.
type CoordinatorAttentionKind string

// The attention entry kinds.
const (
	CoordinatorAttentionAsk    CoordinatorAttentionKind = "ask"
	CoordinatorAttentionReview CoordinatorAttentionKind = "review"
	// CoordinatorAttentionDecision is a factory work item whose next move is
	// the person's: an item stopped on a decision, which the factory's own
	// status reports as waiting on "person" (factory-manager design D1). Its
	// text is the item's title and the decision's own words; its destination
	// opens the item.
	CoordinatorAttentionDecision CoordinatorAttentionKind = "decision"
)

// CoordinatorAttentionEntry is one read-only thing Marshal found: the source it
// came from, what kind it is, the text to show, how long it has waited and
// where it opens.
type CoordinatorAttentionEntry struct {
	Source CoordinatorThreadRef     `json:"source"`
	Kind   CoordinatorAttentionKind `json:"kind"`
	// Text is display text, never markup.
	Text string `json:"text"`
	// AgeSeconds is how long the entry has waited, floored at zero.
	AgeSeconds int64 `json:"ageSeconds"`
	// Destination is the Studio path that opens the entry at its source. It is
	// absent when the source is not one this build can link to.
	Destination string `json:"destination,omitempty"`
}

// CoordinatorSourceState is how much one source contributed to a read. A
// source that is not fresh is never part of an all-clear.
type CoordinatorSourceState string

// The per-source freshness states.
const (
	// CoordinatorSourceFresh means the read reached the project and what it
	// holds was observed recently enough to act on.
	CoordinatorSourceFresh CoordinatorSourceState = "fresh"
	// CoordinatorSourceStale means the read reached the project but its
	// evidence is older than the freshness window: a quiet answer from stale
	// evidence is not an all-clear.
	CoordinatorSourceStale CoordinatorSourceState = "stale"
	// CoordinatorSourceUnavailable means the source could not be read at all.
	CoordinatorSourceUnavailable CoordinatorSourceState = "unavailable"
	// CoordinatorSourceUnauthorized means the read was refused: the task's
	// access to that project is revoked or was never granted.
	CoordinatorSourceUnauthorized CoordinatorSourceState = "unauthorized"
	// CoordinatorSourceRemote means the project is owned by another daemon.
	// This read cannot see that daemon's decisions — they stay with the host
	// that owns them — so the source reports the last evidence this home
	// observed there instead of a verdict. It is never fresh, so a disconnected
	// host can never contribute a current all-clear.
	CoordinatorSourceRemote CoordinatorSourceState = "remote"
)

// CoordinatorSource is one project's contribution to an attention read, with
// the reason when it is not fresh.
type CoordinatorSource struct {
	ProjectID string                 `json:"projectId"`
	State     CoordinatorSourceState `json:"state"`
	Reason    string                 `json:"reason,omitempty"`
	// Host is the instance identity of the daemon that owns the project. It is
	// empty when that daemon is the one serving the read, and names the owning
	// host for a project this task delegated to. It is what makes two projects
	// with one ID on two daemons two sources rather than one.
	Host string `json:"host,omitempty"`
	// ObservedAt is the newest evidence this source contributed, in Unix
	// millis. Zero when it contributed none.
	ObservedAt int64 `json:"observedAt,omitempty"`
}

// CoordinatorAttention is the read-only attention summary for one task:
// entries to show plus per-source freshness. AllClear is true only when every
// source was read fresh and nothing needs a decision; a stale, unavailable or
// unauthorized source can never produce it.
type CoordinatorAttention struct {
	TaskID   string                      `json:"taskId"`
	Host     string                      `json:"host,omitempty"`
	Entries  []CoordinatorAttentionEntry `json:"entries"`
	Sources  []CoordinatorSource         `json:"sources"`
	AllClear bool                        `json:"allClear"`
	// Partial is true when some source was not fresh, so the caller knows the
	// answer covers less than the task's scope.
	Partial    bool      `json:"partial"`
	ObservedAt time.Time `json:"observedAt"`
}

// The daemon-to-daemon assignment interface: one origin daemon's work handed to
// one destination daemon, which owns the receipt, the policy, the runtime, the
// checkout and the approvals for it.
//
// Nothing here is on the browser's surface. These routes are served on the
// daemon's own socket, which is what a tunnel terminates at, so a browser
// forwarding surface refuses them and a containerized agent's viewer never
// reaches them (contract.ContainerViewerMethods).
const (
	// CapabilityCoordinatorPeers is advertised by a daemon that serves the peer
	// assignment interface, so an origin submits to a destination that has it
	// and reports an unavailable target where it does not.
	CapabilityCoordinatorPeers = "coordinatorPeers"
	// CoordinatorPeerTokenHeader carries the destination-issued grant a peer
	// request presents. It is a credential: it never travels in a URL, and a
	// claimed origin in a request body carries no authority by itself.
	CoordinatorPeerTokenHeader = "X-Marshal-Coordinator-Grant"
)

// CoordinatorPeerAssignment is one origin daemon's request that a destination
// daemon own exactly one assignment. It is keyed by (Origin, TaskID,
// AssignmentID): the same key with the same payload is one assignment however
// many times it is sent, and the same key with different content is a conflict.
//
// Origin is a claim, not a grant. The destination authenticates the request by
// the grant its own owner issued for that origin and project; a body that names
// an origin the grant does not cover is refused, whatever it says.
type CoordinatorPeerAssignment struct {
	// Origin is the origin daemon's instance identity.
	Origin string `json:"origin"`
	// Host is the destination daemon's instance identity, as the origin believes
	// it. A destination that is not that instance refuses the request rather
	// than taking work meant for another daemon.
	Host string `json:"host"`
	// TaskID and AssignmentID are the origin's own identities for the task and
	// the assignment. Two origins may reuse both: the receipt is keyed by the
	// origin as well.
	TaskID       string `json:"taskId"`
	AssignmentID string `json:"assignmentId"`
	// ProjectID is the target project's ID on the destination daemon.
	ProjectID   string `json:"projectId"`
	Instruction string `json:"instruction,omitempty"`
	// Relationship is what the assignment asks for: a worker the destination
	// starts, or an existing thread it links instead. The three authorities a
	// grant can carry — create a worker, link a thread, direct a thread — are
	// checked separately, and the destination's own approval decision is what
	// decides whether a worker starts now or waits for its operator.
	Relationship CoordinatorAssignmentRelationship `json:"relationship"`
	// ThreadID is the existing thread a linked assignment names; it must belong
	// to the named project on this daemon.
	ThreadID string `json:"threadId,omitempty"`
	// Steer asks that a linked thread be given the instruction. It is admitted
	// only when the grant carries the steering authority; without it the
	// request is refused rather than observed.
	Steer bool `json:"steer,omitempty"`
}

// CoordinatorPeerReceipt is the destination daemon's durable answer for one
// owned assignment: what it decided, what that became, and where it stands.
//
// The receipt is written before the assignment has any side effect, so a
// repeated request answers with the receipt the first one wrote — the same
// status and the same worker — instead of starting a second one. It carries the
// origin's own identities back, so an origin resolves the answer to the
// assignment it owns.
type CoordinatorPeerReceipt struct {
	// Origin and Host are the two instances the receipt binds: the origin the
	// grant was issued to, and the destination that answered.
	Origin string `json:"origin"`
	Host   string `json:"host"`
	// TaskID and AssignmentID are the origin's identities, echoed so a receipt
	// is resolvable without a second request.
	TaskID       string `json:"taskId"`
	AssignmentID string `json:"assignmentId"`
	ProjectID    string `json:"projectId"`
	// ProjectName is the destination's display name for the project.
	ProjectName  string                            `json:"projectName,omitempty"`
	Relationship CoordinatorAssignmentRelationship `json:"relationship"`
	State        CoordinatorAssignmentState        `json:"state"`
	// IntakeID is the destination's own pending submission an unconfirmed
	// assignment awaits. It names a decision the destination's operator makes;
	// the origin cannot confirm it.
	IntakeID string `json:"intakeId,omitempty"`
	// Worker is the agent and session the destination started, once one exists.
	Worker *CoordinatorWorkerRef `json:"worker,omitempty"`
	// Thread is the existing thread a link observes.
	Thread *CoordinatorThreadRef `json:"thread,omitempty"`
	// ResultRevision advances when the destination observes a different result.
	ResultRevision uint64 `json:"resultRevision,omitempty"`
	// Failure is the machine-readable reason when the state is failed.
	Failure string `json:"failure,omitempty"`
	// Reason explains a failed, expired or stopped receipt in words meant for a
	// person.
	Reason    string    `json:"reason,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// CoordinatorPeerStop is POST .../stop's body: the origin asks the destination
// to settle one assignment it owns.
//
// The destination decides what that means. A worker it created for this
// assignment is cancelled; a submission this assignment stored is withdrawn; a
// linked thread keeps its own Stop, because the assignment did not start it.
type CoordinatorPeerStop struct {
	// Reason is display text the destination keeps on the receipt.
	Reason string `json:"reason,omitempty"`
}

// CoordinatorPeerGrant is one destination-issued grant: the authority an origin
// daemon holds over one project on the destination.
//
// The grant is bound to one origin instance and one project, is issued by the
// destination's owner over the owner-managed enrollment path, and is stored
// privately. Its capabilities are separate on purpose: creating a worker, linking
// an existing thread and directing a thread are three authorities, and a grant
// that carries one does not carry another.
type CoordinatorPeerGrant struct {
	ID string `json:"id"`
	// Host is the issuing daemon's instance identity; Origin is the instance the
	// grant is bound to.
	Host   string `json:"host"`
	Origin string `json:"origin"`
	// ProjectID is the one project this grant covers.
	ProjectID string `json:"projectId"`
	// CreateWorker admits a worker the destination starts.
	CreateWorker bool `json:"createWorker,omitempty"`
	// LinkThread admits linking an existing thread for observation.
	LinkThread bool `json:"linkThread,omitempty"`
	// SteerThread admits giving a linked thread the assignment's instruction.
	SteerThread bool `json:"steerThread,omitempty"`
	// FactoryWorker admits the factory family (multi-host factory design H4):
	// the origin's factory runs its workers and checkouts on this daemon for
	// the one project this grant covers. It is independent of the other three:
	// a grant that carries it admits the factory family and nothing else.
	FactoryWorker bool `json:"factoryWorker,omitempty"`
	// ApprovalAuthority is whether the destination starts an authorised worker
	// at once ("standing") or stores it for its own operator ("user_directed",
	// "none"). It is the destination's decision, not the origin's.
	ApprovalAuthority ApprovalAuthority `json:"approvalAuthority"`
	// TokenHash is the SHA-256 of the credential; the credential itself is
	// shown once, when the grant is issued.
	TokenHash string    `json:"tokenHash,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	// Revoked is set once the destination's owner revokes the grant: no new
	// dispatch and no detail read is admitted for it afterwards.
	Revoked bool `json:"revoked,omitempty"`
}

// CoordinatorPeerGrantRequest is POST /api/coordinator/peers/grants's body: the
// authority the destination's owner issues to one origin over one project.
type CoordinatorPeerGrantRequest struct {
	Origin       string `json:"origin"`
	ProjectID    string `json:"projectId"`
	CreateWorker bool   `json:"createWorker,omitempty"`
	LinkThread   bool   `json:"linkThread,omitempty"`
	SteerThread  bool   `json:"steerThread,omitempty"`
	// FactoryWorker issues the fourth authority, independent of the other
	// three: the factory family runs the origin's workers on this daemon.
	FactoryWorker     bool              `json:"factoryWorker,omitempty"`
	ApprovalAuthority ApprovalAuthority `json:"approvalAuthority"`
}

// CoordinatorPeerGrantIssued is the answer to issuing a grant: the grant and the
// credential, which is shown once and stored privately by the origin.
type CoordinatorPeerGrantIssued struct {
	Grant CoordinatorPeerGrant `json:"grant"`
	Token string               `json:"token"`
}

// CoordinatorPeerGrantList is GET /api/coordinator/peers/grants's answer: the
// grants this daemon issued, without their credentials.
type CoordinatorPeerGrantList struct {
	Grants []CoordinatorPeerGrant `json:"grants"`
	// Capabilities are the additive operations this daemon serves, so a caller
	// uses one only where it is listed.
	Capabilities []string `json:"capabilities,omitempty"`
}

// CoordinatorPeerHello is GET /api/coordinator/peers's answer: the daemon
// instance that serves the peer assignment interface, and the additive
// operations it supports.
//
// It is what an origin reads before it submits anything to a destination, so a
// daemon that predates the interface — or one that serves it only partly — is an
// unavailable target rather than a submission whose refusal the person has to
// interpret. It carries no credential and no grant: it names the instance and
// what it can be asked for, which is what enrollment already learns.
type CoordinatorPeerHello struct {
	// Host is the answering daemon's instance identity. An origin that believed
	// it was calling another daemon sees the difference here rather than in a
	// receipt for work that was never meant for it.
	Host string `json:"host"`
	// Capabilities are the operations this daemon serves; CapabilityCoordinatorPeers
	// is what makes it a valid destination at all.
	Capabilities []string `json:"capabilities"`
}

// CoordinatorPeerCredential is one credential this daemon holds as an origin for
// a destination: the grant's identity and where it points, never the credential
// itself.
type CoordinatorPeerCredential struct {
	// Host is the destination daemon's instance identity and ProjectID the
	// project on it the grant covers.
	Host      string `json:"host"`
	ProjectID string `json:"projectId"`
	// CreatedAt is when this origin first recorded a credential for the pair, in
	// words a screen can show: the grant may have been re-copied since.
	CreatedAt time.Time `json:"createdAt"`
}

// CoordinatorPeerCredentialRequest is POST /api/coordinator/peers/credentials's
// body: the credential a destination issued to this daemon, recorded privately so
// a dispatch to that destination can present it.
type CoordinatorPeerCredentialRequest struct {
	Host      string `json:"host"`
	ProjectID string `json:"projectId"`
	Token     string `json:"token"`
}

// CoordinatorPeerCredentialList is GET /api/coordinator/peers/credentials's
// answer: the credentials this daemon holds, without them.
type CoordinatorPeerCredentialList struct {
	Credentials []CoordinatorPeerCredential `json:"credentials"`
}
