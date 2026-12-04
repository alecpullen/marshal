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
