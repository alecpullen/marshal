package contract

// The notification routes (web/bridge/notify.go): where Marshal reaches the
// user, and the test that proves it can.

// NotifyWebhook is one outbound notification target. Its signing secret is a
// reference: the secret itself is never returned.
type NotifyWebhook struct {
	ID        string   `json:"id"`
	URL       string   `json:"url"`
	SecretRef string   `json:"secretRef,omitempty"`
	Events    []string `json:"events"`
}

// NotifyConfig is GET and PUT /api/notifications' body: the webhooks, and the
// revision a save is conditional on.
type NotifyConfig struct {
	Webhooks []NotifyWebhook `json:"webhooks"`
	// Revision is the version of the list the caller read. A save that omits
	// it is unconditional, as every save was before it existed; a save that
	// sends a revision the bridge no longer holds is refused with 409, so two
	// people editing the list cannot silently overwrite one another.
	Revision int `json:"revision,omitempty"`
}

// NotifyEvent is one kind of event a destination can subscribe to: what the
// Studio's filter list is built from, and what the bridge validates.
type NotifyEvent string

const (
	NotifyEventNeedsYou     NotifyEvent = "needs_you"
	NotifyEventRunFinished  NotifyEvent = "run_finished"
	NotifyEventBudget       NotifyEvent = "budget"
	NotifyEventAutomation   NotifyEvent = "automation"
	NotifyEventWatchFired   NotifyEvent = "watch_fired"
	NotifyEventNetworkBlock NotifyEvent = "network_block"
)

// NotifyTestState is where one target's test delivery got to.
type NotifyTestState string

const (
	// NotifyTestQueued is a target the bridge accepted for sending and has no
	// answer from yet. It is not delivered, and never reads as such.
	NotifyTestQueued NotifyTestState = "queued"

	// NotifyTestAccepted is a receiver that answered the test with a 2xx: it
	// took the delivery. The bridge knows nothing beyond that — a 2xx is not a
	// person reading it — so the Studio words it "accepted by the receiver".
	NotifyTestAccepted NotifyTestState = "accepted"

	// NotifyTestFailed is a receiver that answered something other than a
	// 2xx, did not answer at all, or could not be sent to.
	NotifyTestFailed NotifyTestState = "failed"
)

// NotifyTestTarget is one target's outcome in a test delivery: which webhook
// or device, where it got to, and — when it failed — the bridge's own bounded
// words. It carries no address, header, response body or secret.
type NotifyTestTarget struct {
	WebhookID string          `json:"webhookId,omitempty"`
	DeviceID  string          `json:"deviceId,omitempty"`
	State     NotifyTestState `json:"state"`
	Detail    string          `json:"detail,omitempty"`
}

// NotifyTestResult is POST /api/notifications/test's answer and
// GET /api/notifications/tests/{id}'s: one test run, target by target.
//
// Sent is how many targets the test was queued for, which is all this route
// answered before it recorded outcomes; a caller written against that keeps
// working.
type NotifyTestResult struct {
	Sent    int                `json:"sent"`
	ID      string             `json:"id,omitempty"`
	At      int64              `json:"at,omitempty"`
	Targets []NotifyTestTarget `json:"targets,omitempty"`
}

// The occurrence ledger (web/bridge/occurrences.go): the exact pending
// decision, delivered once to each destination that hears it, and read back by
// the link a notification carries.

// NotifyOccurrenceRef is what one occurrence is tracked by: the daemon instance
// that owns the ask, the kind of request, and the request's own ID.
//
// It is the identity half of the WorkRef plans 3 and 4 use — an instance, not a
// host alias, a public URL or a socket, so a relabeled host or a new origin
// keeps naming the same ask, and a replacement daemon at the same alias names a
// different one. Kind is the request kind: "approval", "question", "intake",
// "pull", "factory" — a work item stopped on a decision, whose ID is the
// decision's — or "marshal" — a question Marshal asks on its watch, whose ID is
// the decision's too (marshal-always-on D25). ID is the request's own
// identifier, which is also its generation: a new request on the same thread is
// a new occurrence.
type NotifyOccurrenceRef struct {
	InstanceID string `json:"instanceId"`
	Kind       string `json:"kind"`
	ID         string `json:"id"`
}

// NotifyDeliveryState is where one destination's delivery of one occurrence has
// got to.
type NotifyDeliveryState string

// The delivery states. A destination is only ever "delivered" when the
// destination answered — a receiver's 2xx, or a push service that took the
// message. The bridge never claims a person saw it.
const (
	// NotifyDeliveryPending is a destination the bridge will send to, and has
	// not sent to yet.
	NotifyDeliveryPending NotifyDeliveryState = "pending"

	// NotifyDeliveryDelivering is a delivery in flight, or one interrupted by a
	// restart: an outcome nobody confirmed. It is retried at most
	// occurrenceMaxAttempts times, and the occurrence ID lets a receiver
	// deduplicate the repeats.
	NotifyDeliveryDelivering NotifyDeliveryState = "delivering"

	// NotifyDeliveryDelivered is a destination that answered: a receiver a 2xx,
	// or a push service that took the message for the device.
	NotifyDeliveryDelivered NotifyDeliveryState = "delivered"

	// NotifyDeliveryUnconfirmed is a delivery whose outcome could not be
	// established: the connection failed or timed out after the message may
	// have arrived. Retries are exhausted, and the occurrence ID is what lets
	// the receiver tell a repeat from a second ask.
	NotifyDeliveryUnconfirmed NotifyDeliveryState = "unconfirmed"

	// NotifyDeliveryFailed is a destination that refused the delivery, or could
	// not be reached, after every bounded retry. It carries the bridge's own
	// words and nothing from the receiver.
	NotifyDeliveryFailed NotifyDeliveryState = "failed"

	// NotifyDeliverySuppressed is a delivery that never went out because the
	// ask was answered before it could be sent. A resolved ask is never
	// delivered.
	NotifyDeliverySuppressed NotifyDeliveryState = "suppressed"
)

// The destination channels one occurrence is delivered to.
const (
	// NotifyChannelWebhook is a configured webhook (plan 5 task 1).
	NotifyChannelWebhook = "webhook"
	// NotifyChannelDevice is a Web Push subscription (plan 5 task 2).
	NotifyChannelDevice = "device"
)

// NotifyOccurrenceTarget is one destination's delivery of one occurrence: where
// it got to, how many attempts it took, when the receipt was recorded, and —
// when it failed — the bridge's own bounded words. It carries no endpoint, no
// key and no response body.
type NotifyOccurrenceTarget struct {
	// Channel is "webhook" or "device".
	Channel string `json:"channel"`
	// ID is the webhook's or device's opaque ID.
	ID string `json:"id"`
	// Name is the person's name for a device, or empty for a webhook.
	Name  string              `json:"name,omitempty"`
	State NotifyDeliveryState `json:"state"`
	// Attempts is how many times the bridge tried to deliver to this target.
	Attempts int `json:"attempts"`
	// ReceiptAt is when the destination answered, in Unix milliseconds.
	ReceiptAt int64  `json:"receiptAt,omitempty"`
	Detail    string `json:"detail,omitempty"`
}

// NotifyOccurrence is one pending decision the home daemon tracks for a person
// who may have no Studio open: the ask in its own words, the host that owns it,
// the link that opens it, and where each destination's delivery stands.
//
// Resolved is what a link checks after sign-in: an ask answered on another
// device reads resolved with its receipt time rather than being delivered
// again. Source says how much this daemon can vouch for what it read — an
// unresolvable host is never an all-clear.
type NotifyOccurrence struct {
	// ID is the occurrence's stable identity: the same ask on the same
	// instance is the same ID across a restart, a relabeled host and a second
	// daemon's webhook. An external receiver deduplicates on it.
	ID  string              `json:"id"`
	Ref NotifyOccurrenceRef `json:"ref"`
	// Host is the host the ask belongs to, as the Studio names it: the host
	// alias, or "local" for this daemon.
	Host string `json:"host"`
	// ProjectID is the owning project's opaque ID, when this daemon can name
	// it. A remote host's project IDs are that host's, so it is empty there.
	ProjectID string `json:"projectId,omitempty"`
	// Ask is the pending decision in the ask's own words: the command an
	// approval is about, the question asked, the submission's title.
	Ask string `json:"ask"`
	// Thread is the thread the ask is answered in; empty for an ask that has
	// none (a submission before it starts, a pull request).
	Thread string `json:"thread,omitempty"`
	// URL is the link that opens the ask, at this daemon's public origin.
	URL string `json:"url"`
	// FirstSeenAt and UpdatedAt are Unix milliseconds.
	FirstSeenAt int64 `json:"firstSeenAt"`
	UpdatedAt   int64 `json:"updatedAt"`
	// Resolved is true when the source inbox no longer carries the ask: it was
	// answered, cancelled or discarded, here or on another device.
	Resolved   bool  `json:"resolved,omitempty"`
	ResolvedAt int64 `json:"resolvedAt,omitempty"`
	// Source is the freshness of the read this occurrence was last observed
	// in. A source that is not fresh is labelled as such and never read as an
	// all-clear.
	Source CoordinatorSourceState `json:"source"`
	// SourceObservedAt is when that read happened, Unix milliseconds, and
	// SourceReason says why it is not current.
	SourceObservedAt int64  `json:"sourceObservedAt,omitempty"`
	SourceReason     string `json:"sourceReason,omitempty"`
	// Targets is one entry per destination that hears needs_you, whether or
	// not it has been delivered to yet.
	Targets []NotifyOccurrenceTarget `json:"targets"`
}

// NotifyOccurrenceSource is one source's contribution to an occurrence read:
// where this daemon looked, what it last heard, and why it has no current
// evidence from there.
type NotifyOccurrenceSource struct {
	Host       string                 `json:"host"`
	InstanceID string                 `json:"instanceId,omitempty"`
	State      CoordinatorSourceState `json:"state"`
	ObservedAt int64                  `json:"observedAt,omitempty"`
	Reason     string                 `json:"reason,omitempty"`
}

// NotifyOccurrenceList is GET /api/notifications/occurrences' answer: every
// occurrence this daemon is tracking, oldest first, and the sources it read.
//
// Partial is true when a source could not be read fresh, so a caller never
// reads the list as "nothing needs you".
type NotifyOccurrenceList struct {
	Occurrences []NotifyOccurrence       `json:"occurrences"`
	Sources     []NotifyOccurrenceSource `json:"sources"`
	Partial     bool                     `json:"partial,omitempty"`
	ObservedAt  int64                    `json:"observedAt"`
}
