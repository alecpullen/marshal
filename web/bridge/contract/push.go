package contract

// The push routes (web/bridge/push.go): the browsers this daemon reaches with
// Web Push, and the application server key they subscribe with.
//
// A subscription's endpoint and its two keys are credentials: they arrive here
// once, are kept in the daemon's secret store, and never appear in an answer.
// A row holds only the opaque destination ID, the name the person gave the
// device, and what it hears about.

// PushConfig is GET /api/push: whether this daemon can deliver Web Push, the
// key a browser subscribes with, and the devices it holds.
type PushConfig struct {
	// Available is false when this daemon cannot deliver at all: it has no
	// Web Push sender, or its secret store cannot keep the application key.
	// The Studio then offers no enable action, and says why.
	Available bool `json:"available"`
	// Reason says why not, in the bridge's own words, when Available is false.
	Reason string `json:"reason,omitempty"`
	// ApplicationServerKey is the base64url, uncompressed P-256 public key a
	// browser passes to pushManager.subscribe. It is public by definition;
	// its private half never leaves the daemon. Empty when unavailable.
	ApplicationServerKey string `json:"applicationServerKey,omitempty"`
	// Devices are the subscriptions this daemon holds.
	Devices []PushDevice `json:"devices"`
	// Revision moves on with every change, so a save can be conditional and
	// two people editing the list cannot silently overwrite one another.
	Revision int `json:"revision,omitempty"`
}

// PushDevice is one browser's subscription as this daemon holds it: an opaque
// destination ID, the name the person gave it, and the events it hears.
type PushDevice struct {
	// ID is opaque and stable: it names the destination and nothing about the
	// endpoint. Disabling one removes only that subscription.
	ID string `json:"id"`
	// Name is what the person called this device ("phone", "office laptop").
	Name string `json:"name"`
	// Events are the notification kinds this device hears, in the same
	// vocabulary a webhook uses. Empty subscribes to none.
	Events []string `json:"events"`
	// NeedsRenewal is true when the application server key rotated after this
	// subscription was made: RFC 8292 §4.2 restricts a subscription to the key
	// it was created with, so the device must subscribe again before it can
	// receive anything.
	NeedsRenewal bool `json:"needsRenewal,omitempty"`
	// CreatedAt is when the subscription was registered, in milliseconds.
	CreatedAt int64 `json:"createdAt,omitempty"`
}

// PushSubscription is a browser's PushSubscription.toJSON(): the push resource
// whose URL is the subscription's credential, and the two keys a sender needs.
type PushSubscription struct {
	Endpoint string `json:"endpoint"`
	// ExpirationTime is the browser's own expiry for the subscription, in
	// milliseconds, or null when it has none.
	ExpirationTime int64   `json:"expirationTime,omitempty"`
	Keys           PushKey `json:"keys"`
}

// PushKey is a subscription's key material.
type PushKey struct {
	// P256DH is the subscription's public key: base64url, uncompressed P-256.
	P256DH string `json:"p256dh"`
	// Auth is the 16-octet authentication secret, base64url.
	Auth string `json:"auth"`
}

// PushRegistration is POST /api/push/subscriptions' body: the subscription a
// browser just made, and what to call this device.
type PushRegistration struct {
	// ID is the opaque destination the browser is renewing, when it holds one.
	// Empty registers a new device. A renewal updates that device in place, so
	// re-subscribing after a key rotation does not leave a second row behind.
	ID           string           `json:"id,omitempty"`
	Subscription PushSubscription `json:"subscription"`
	// Name is the person's name for this device. Empty answers a default.
	Name string `json:"name"`
	// Events are the filters the device starts with. Empty subscribes none.
	Events []string `json:"events"`
}

// PushDeviceEdit is PUT /api/push/subscriptions/{id}'s body: the fields a
// person may change. The endpoint and its keys are not among them: those only
// ever arrive from a browser's subscribe.
type PushDeviceEdit struct {
	Name   string   `json:"name"`
	Events []string `json:"events"`
}
