package bridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

// Web Push delivery (docs/remote-studio/plans/05-notifications.md, task 2): the
// device subscriptions this daemon holds, and the seam through which it sends
// to them.
//
// Everything under web/ is standard-library-only and may not import
// marshal/internal/... (AGENTS.md, TestWebIsStdlibOnly), so RFC 8291's
// encryption and RFC 8292's VAPID signing live in internal/push, behind
// PushSender. cmd/webbridge wires the real sender in with Fleet.SetPushSender;
// a bridge with none reports push unavailable and delivers nothing. That seam
// is the same shape the bridge's other optional capabilities use.
//
// What is where:
//
//   - the private application key, and each subscription's endpoint, p256dh and
//     auth secret, are credentials: they are written to the secrets backend
//     (Fleet.secrets) and no route returns them;
//   - <stateDir>/push.json holds only what a screen shows — the opaque device
//     ID, the person's name for it, its event filters, and when it subscribed.
//     A backup of the state directory therefore carries no credential.

const (
	// pushFileVersion is the on-disk format of push.json.
	pushFileVersion = 1

	// pushVAPIDPath is the secrets path of the private application key. It sits
	// under "push/", not the reserved "ca/" tree, and a credential reference
	// may only name "git/" or "env/" (parseCredentialRef), so it cannot be
	// pointed at a provider key.
	pushVAPIDPath = "push/vapid"

	// pushDevicePrefix is where one subscription's credential lives, by
	// destination ID.
	pushDevicePrefix = "push/devices/"

	// pushMaxDevices bounds the list: a person has a handful of browsers, and
	// an unbounded list is a state file and a delivery loop nobody reviewed.
	pushMaxDevices = 32

	// pushNameMax bounds the person's name for a device: one row shows it.
	pushNameMax = 64

	// pushFileMode is push.json's mode. It holds no credential, but the names
	// and filters a person chose are theirs.
	pushFileMode = 0o600

	// pushP256DHSize and pushAuthSize are RFC 8291's key sizes: an uncompressed
	// P-256 point, and a 16-octet authentication secret.
	pushP256DHSize = 65
	pushAuthSize   = 16
)

// ErrPushUnavailable is Web Push on a daemon that cannot deliver it: no sender
// is wired in, or the secret store cannot keep the application key.
var ErrPushUnavailable = errors.New("bridge: Web Push is not available on this daemon")

// ErrPushDeviceNotFound is a device ID this daemon does not hold.
var ErrPushDeviceNotFound = errors.New("bridge: no such device")

// PushMessage is one delivery the bridge asks its sender to make. It is the
// seam's own type so the sender can live outside web/ and web/ keeps its
// standard-library-only rule.
type PushMessage struct {
	// Endpoint is the subscription's push resource, already revalidated
	// against the outbound policy.
	Endpoint string
	// P256DH and Auth are the subscription's key material.
	P256DH []byte
	Auth   []byte
	// Payload is the plaintext; the sender encrypts it (RFC 8291).
	Payload []byte
	// Private is the application server's VAPID signing key and Subject its
	// contact URI (RFC 8292). Subject may be empty.
	Private []byte
	Subject string
}

// PushSender delivers one Web Push message. internal/push's *Sender implements
// it (through cmd/webbridge's adapter); the bridge never imports it.
type PushSender interface {
	// GenerateKeys mints a VAPID key pair: the private scalar and the
	// uncompressed P-256 public key.
	GenerateKeys() (private, public []byte, err error)
	// PublicKey derives the public key of a stored private key.
	PublicKey(private []byte) ([]byte, error)
	// Send encrypts and delivers one message.
	Send(ctx context.Context, msg PushMessage) error
	// Retryable reports whether a failed delivery is worth another attempt.
	Retryable(err error) bool
	// Expired reports whether the push service has forgotten the subscription:
	// a 404 or 410, which removes it rather than retrying.
	Expired(err error) bool
}

// pushStatus is an error that carries the push service's status code, so a
// test's record can say what it answered without repeating its body.
type pushStatus interface{ PushStatus() int }

// SetPushSender wires the Web Push sender into this fleet. It must be called
// before anything serves; a fleet with none reports push unavailable.
func (f *Fleet) SetPushSender(sender PushSender) { f.notify.push.setSender(sender) }

// pushDevice is one subscription's metadata: everything a screen shows, and
// nothing that is a credential.
type pushDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Events are the notification kinds this device hears, in the webhook
	// vocabulary. Empty subscribes to none.
	Events []string `json:"events"`
	// CreatedAt is when the subscription was first registered, in ms.
	CreatedAt int64 `json:"createdAt,omitempty"`
	// NeedsRenewal is true when the application server key rotated after this
	// subscription was made: RFC 8292 §4.2 restricts a subscription to the key
	// it was created with, so the device must subscribe again.
	NeedsRenewal bool `json:"needsRenewal,omitempty"`
}

// pushCredentials is one subscription's credential, kept in the secret store:
// the push resource URL and the two keys a sender needs. It never leaves the
// daemon.
type pushCredentials struct {
	Endpoint string `json:"endpoint"`
	P256DH   string `json:"p256dh"`
	Auth     string `json:"auth"`
	// ExpirationTime is the browser's own expiry, in ms, or 0.
	ExpirationTime int64 `json:"expirationTime,omitempty"`
}

// pushFile is push.json's body.
type pushFile struct {
	Version  int           `json:"version"`
	Revision int           `json:"revision,omitempty"`
	Devices  []*pushDevice `json:"devices"`
}

// pushStore holds the subscriptions and the sender seam. It is reached through
// the notifier (notify.push), so delivery and the routes share one list.
type pushStore struct {
	f *Fleet

	mu       sync.Mutex
	sender   PushSender
	devices  []*pushDevice
	revision int
	loaded   bool
	loadErr  error
}

// newPushStore builds the store a fleet's notifier carries. It reads nothing
// yet: a daemon that never serves a push route never touches push.json.
func newPushStore(f *Fleet) *pushStore { return &pushStore{f: f} }

// setSender installs the sender. It is a setter, not a constructor argument,
// because cmd/webbridge builds the fleet before it wires the sender in.
func (p *pushStore) setSender(sender PushSender) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sender = sender
}

// path is where this fleet's push.json lives.
func (p *pushStore) path() string { return filepath.Join(p.f.stateDir, "push.json") }

// available answers the sender, or why there is none. It never reports the
// application key itself.
func (p *pushStore) available() (PushSender, error) {
	p.mu.Lock()
	sender := p.sender
	p.mu.Unlock()
	if sender == nil {
		return nil, fmt.Errorf("%w: this daemon has no Web Push sender", ErrPushUnavailable)
	}
	return sender, nil
}

// loadLocked reads push.json once. A missing file is an empty list; a file the
// daemon cannot read is an error the routes report rather than silently
// overwriting with an empty list.
func (p *pushStore) loadLocked() error {
	if p.loaded {
		return p.loadErr
	}
	p.loaded = true
	data, err := os.ReadFile(p.path())
	if errors.Is(err, os.ErrNotExist) {
		p.devices = nil
		return nil
	}
	if err != nil {
		p.loadErr = fmt.Errorf("bridge: read %s: %w", p.path(), err)
		return p.loadErr
	}
	var file pushFile
	if err := json.Unmarshal(data, &file); err != nil {
		p.loadErr = fmt.Errorf("bridge: parse %s: %w", p.path(), err)
		return p.loadErr
	}
	p.devices = file.Devices
	p.revision = file.Revision
	return nil
}

// saveLocked writes push.json atomically, 0600. It holds no credential, so an
// operator's backup of the state directory carries device names only.
func (p *pushStore) saveLocked() error {
	if p.f.stateDir == "" {
		return errors.New("bridge: this fleet has no state directory")
	}
	file := pushFile{Version: pushFileVersion, Revision: p.revision, Devices: p.devices}
	if file.Devices == nil {
		file.Devices = []*pushDevice{}
	}
	data, err := json.Marshal(file)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(p.f.stateDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(p.f.stateDir, "push-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Chmod(name, pushFileMode); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, p.path())
}

// findLocked answers the device with id.
func (p *pushStore) findLocked(id string) *pushDevice {
	for _, d := range p.devices {
		if d.ID == id {
			return d
		}
	}
	return nil
}

// config answers GET /api/push: whether push is available, the key a browser
// subscribes with, and the devices.
func (p *pushStore) config(ctx context.Context) (contract.PushConfig, error) {
	out := contract.PushConfig{Devices: []contract.PushDevice{}}
	sender, err := p.available()
	if err != nil {
		out.Reason = "this daemon has no Web Push sender, so a device cannot be notified."
		return out, nil
	}
	_, public, err := p.ensureVAPID(ctx, sender)
	if err != nil {
		// A read-only secret store cannot keep the application key, which is
		// what makes push impossible rather than merely unconfigured.
		out.Reason = "the secret store cannot keep the Web Push application key; configure a writable one (--secrets local|openbao)."
		if errors.Is(err, ErrSecretsReadOnly) || errors.Is(err, ErrInjectionUnavailable) {
			return out, nil
		}
		return contract.PushConfig{}, err
	}
	out.Available = true
	out.ApplicationServerKey = base64.RawURLEncoding.EncodeToString(public)

	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return contract.PushConfig{}, err
	}
	out.Revision = p.revision
	for _, d := range p.devices {
		out.Devices = append(out.Devices, pushDeviceWire(d))
	}
	return out, nil
}

// pushDeviceWire projects one device for the wire. The endpoint is not in the
// struct, so it cannot be returned by accident.
func pushDeviceWire(d *pushDevice) contract.PushDevice {
	return contract.PushDevice{
		ID: d.ID, Name: d.Name, Events: append([]string{}, d.Events...),
		NeedsRenewal: d.NeedsRenewal, CreatedAt: d.CreatedAt,
	}
}

// ensureVAPID answers the private application key, generating and storing one
// on first use. The key lives only in the secret store; the public half is
// derived, so nothing else has to be kept.
func (p *pushStore) ensureVAPID(ctx context.Context, sender PushSender) (private, public []byte, err error) {
	ctx, cancel := context.WithTimeout(ctx, notifySecretTimeout)
	defer cancel()
	held, err := p.f.secrets.Get(ctx, DefaultOwnerID, pushVAPIDPath)
	switch {
	case err == nil && len(held) > 0:
		public, err = sender.PublicKey(held)
		if err != nil {
			return nil, nil, err
		}
		return held, public, nil
	case err != nil && !errors.Is(err, ErrSecretNotFound):
		return nil, nil, err
	}
	private, public, err = sender.GenerateKeys()
	if err != nil {
		return nil, nil, err
	}
	if err := p.f.secrets.Put(ctx, DefaultOwnerID, pushVAPIDPath, private); err != nil {
		return nil, nil, err
	}
	return private, public, nil
}

// subject is the VAPID contact URI (RFC 8292 §2.1): the daemon's own public
// origin when it has one, which is a real https contact. Empty is allowed.
func (p *pushStore) subject() string {
	p.f.notifyMu.Lock()
	base := p.f.publicURLBase
	p.f.notifyMu.Unlock()
	if strings.HasPrefix(base, "https://") {
		return base
	}
	return ""
}

// validatePushEndpoint applies the documented outbound policy
// (docs/DEPLOYMENT.md, "Outbound Web Push policy"). It runs when a subscription
// is registered and again on every send: a record changed on disk must never
// make the daemon post to an address the policy would refuse.
func validatePushEndpoint(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("the endpoint is not a URL")
	}
	if u.Scheme != "https" {
		return "", errors.New("the endpoint must be https")
	}
	if u.Host == "" {
		return "", errors.New("the endpoint names no host")
	}
	if u.User != nil {
		return "", errors.New("the endpoint must not carry a user name")
	}
	if u.Fragment != "" || u.RawFragment != "" {
		return "", errors.New("the endpoint must not carry a fragment")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", errors.New("the endpoint names no host")
	}
	if ip := net.ParseIP(host); ip != nil {
		// A push service is reached by name. An address literal would let a
		// subscription point the daemon at anything on its own network.
		return "", errors.New("the endpoint must name a host, not an address")
	}
	if !strings.Contains(host, ".") {
		return "", errors.New("the endpoint must name a public host")
	}
	for _, suffix := range []string{".local", ".internal", ".localhost", ".invalid", ".example", ".test"} {
		if strings.HasSuffix(host, suffix) {
			return "", errors.New("the endpoint must name a public host")
		}
	}
	switch u.Port() {
	case "", "443":
	default:
		// Every push service (Apple, Mozilla, Google, Microsoft) serves on 443.
		return "", errors.New("the endpoint must use the default port")
	}
	return u.String(), nil
}

// decodePushKey decodes a base64url subscription key of an exact length.
func decodePushKey(value string, size int, what string) ([]byte, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return nil, fmt.Errorf("the subscription's %s is not base64url", what)
	}
	if len(raw) != size {
		return nil, fmt.Errorf("the subscription's %s must be %d octets", what, size)
	}
	return raw, nil
}

// register adds or renews one subscription: POST /api/push/subscriptions.
//
// A browser that holds an opaque destination ID sends it, and this updates that
// device in place — a renewal after the application key rotated, or after the
// browser replaced its subscription. Without an ID, a new device is added.
func (p *pushStore) register(ctx context.Context, body contract.PushRegistration) (contract.PushDevice, error) {
	sender, err := p.available()
	if err != nil {
		return contract.PushDevice{}, err
	}
	if _, _, err := p.ensureVAPID(ctx, sender); err != nil {
		return contract.PushDevice{}, err
	}
	endpoint, err := validatePushEndpoint(body.Subscription.Endpoint)
	if err != nil {
		return contract.PushDevice{}, err
	}
	p256dh, err := decodePushKey(body.Subscription.Keys.P256DH, pushP256DHSize, "p256dh key")
	if err != nil {
		return contract.PushDevice{}, err
	}
	auth, err := decodePushKey(body.Subscription.Keys.Auth, pushAuthSize, "auth secret")
	if err != nil {
		return contract.PushDevice{}, err
	}
	events := body.Events
	if events == nil {
		events = []string{}
	}
	for _, e := range events {
		if !notifyEvents[e] {
			return contract.PushDevice{}, fmt.Errorf("%w: unknown event %q", errInvalidNotify, e)
		}
	}
	name := pushDeviceName(body.Name)

	credentials, err := json.Marshal(pushCredentials{
		Endpoint:       endpoint,
		P256DH:         base64.RawURLEncoding.EncodeToString(p256dh),
		Auth:           base64.RawURLEncoding.EncodeToString(auth),
		ExpirationTime: body.Subscription.ExpirationTime,
	})
	if err != nil {
		return contract.PushDevice{}, err
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return contract.PushDevice{}, err
	}
	device := p.findLocked(body.ID)
	adding := device == nil
	if adding {
		if len(p.devices) >= pushMaxDevices {
			return contract.PushDevice{}, fmt.Errorf("%w: this daemon already holds %d devices", errInvalidNotify, pushMaxDevices)
		}
		device = &pushDevice{ID: newAgentID(), CreatedAt: p.f.now().UnixMilli()}
	}
	// The credential is written first: a row naming no credential is one
	// delivery cannot find, and a failed write must leave the list as it was.
	if err := p.f.secrets.Put(ctx, DefaultOwnerID, pushDevicePrefix+device.ID, credentials); err != nil {
		return contract.PushDevice{}, err
	}
	if adding {
		p.devices = append(p.devices, device)
	}
	device.Name = name
	device.Events = append([]string{}, events...)
	// A subscription made now carries the current key, so it is deliverable
	// again even if the last one was made before a rotation.
	device.NeedsRenewal = false
	p.revision++
	if err := p.saveLocked(); err != nil {
		return contract.PushDevice{}, err
	}
	return pushDeviceWire(device), nil
}

// pushDeviceName bounds and tidies a person's name for a device.
func pushDeviceName(name string) string {
	name = strings.TrimSpace(boundedDetail(name))
	if name == "" {
		return "This device"
	}
	if runes := []rune(name); len(runes) > pushNameMax {
		return string(runes[:pushNameMax]) + "…"
	}
	return name
}

// edit changes the fields a person may change:
// PUT /api/push/subscriptions/{id}.
func (p *pushStore) edit(id string, body contract.PushDeviceEdit) (contract.PushDevice, error) {
	events := body.Events
	if events == nil {
		events = []string{}
	}
	for _, e := range events {
		if !notifyEvents[e] {
			return contract.PushDevice{}, fmt.Errorf("%w: unknown event %q", errInvalidNotify, e)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return contract.PushDevice{}, err
	}
	device := p.findLocked(id)
	if device == nil {
		return contract.PushDevice{}, ErrPushDeviceNotFound
	}
	device.Name = pushDeviceName(body.Name)
	device.Events = append([]string{}, events...)
	p.revision++
	if err := p.saveLocked(); err != nil {
		return contract.PushDevice{}, err
	}
	return pushDeviceWire(device), nil
}

// remove disables one subscription: DELETE /api/push/subscriptions/{id}. Only
// that device goes — its row, its credential, and nothing else.
func (p *pushStore) remove(ctx context.Context, id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return err
	}
	index := -1
	for i, d := range p.devices {
		if d.ID == id {
			index = i
			break
		}
	}
	if index < 0 {
		return ErrPushDeviceNotFound
	}
	p.devices = append(p.devices[:index], p.devices[index+1:]...)
	p.revision++
	if err := p.saveLocked(); err != nil {
		return err
	}
	// The credential goes with the row. A failed delete leaves a secret nothing
	// names, which is recoverable; leaving the row would not be.
	if err := p.f.secrets.Delete(ctx, DefaultOwnerID, pushDevicePrefix+id); err != nil && !errors.Is(err, ErrSecretNotFound) {
		return err
	}
	return nil
}

// rotate replaces the application server key. Every device then has to
// subscribe again (RFC 8292 §4.2), so all of them are marked, and a delivery to
// one is refused until it does.
func (p *pushStore) rotate(ctx context.Context) error {
	sender, err := p.available()
	if err != nil {
		return err
	}
	private, _, err := sender.GenerateKeys()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, notifySecretTimeout)
	defer cancel()
	if err := p.f.secrets.Put(ctx, DefaultOwnerID, pushVAPIDPath, private); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return err
	}
	for _, d := range p.devices {
		d.NeedsRenewal = true
	}
	p.revision++
	return p.saveLocked()
}

// subscribedLocked answers the devices that hear event.
func (p *pushStore) subscribedLocked(event string) []*pushDevice {
	var out []*pushDevice
	for _, d := range p.devices {
		if d.NeedsRenewal || !containsString(d.Events, event) {
			continue
		}
		out = append(out, d)
	}
	return out
}

// anySubscribers reports whether delivery has anywhere to go, so the notifier
// does no work when nobody subscribed.
func (p *pushStore) anySubscribers() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sender == nil || p.loadLocked() != nil {
		return false
	}
	for _, d := range p.devices {
		if !d.NeedsRenewal && len(d.Events) > 0 {
			return true
		}
	}
	return false
}

// needsYouDevices answers the devices that hear a pending decision: the
// destinations the occurrence ledger delivers to (occurrences.go). A device that
// must renew its subscription is left out, because a delivery to it cannot be
// made (RFC 8292 §4.2).
func (p *pushStore) needsYouDevices() []*pushDevice {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sender == nil || p.loadLocked() != nil {
		return nil
	}
	return append([]*pushDevice(nil), p.subscribedLocked(NotifyNeedsYou)...)
}

// pushPayload is what the service worker receives: the words a notification
// shows, the place it opens, the tag it replaces, and the choice labels a
// notification may show as buttons. It carries no request and no token, so a
// notification can never answer anything: the app answers under its own
// sign-in.
type pushPayload struct {
	Title   string   `json:"title"`
	Body    string   `json:"body"`
	URL     string   `json:"url"`
	Tag     string   `json:"tag"`
	Actions []string `json:"actions,omitempty"`
}

// consider queues one event for every device that hears it. It never blocks:
// the notifier's queue is bounded and a full one drops, as a webhook's does.
func (p *pushStore) consider(msg notification, n *notifier) {
	p.mu.Lock()
	if p.sender == nil || p.loadLocked() != nil {
		p.mu.Unlock()
		return
	}
	copied := append([]*pushDevice(nil), p.subscribedLocked(msg.Event)...)
	p.mu.Unlock()
	// The lock is released before the loop so a slow queue never blocks a
	// route; a device row is immutable for the length of a delivery.
	for _, device := range copied {
		if n.enqueueJob(notifyJob{device: device, body: msg}) {
			continue
		}
		if dropped := n.dropped.Add(1); dropped%100 == 1 {
			// The device is named by its opaque ID, never its endpoint.
			slog.Default().Warn("webbridge: notification queue full, dropping", "event", msg.Event, "device", device.ID, "dropped", dropped)
		}
	}
}

// deliverPush sends one event to one device, retrying a transient failure and
// removing a subscription the push service has forgotten.
//
// When the job carries an occurrence (occurrences.go) the outcome is recorded
// per destination: a message the push service took is "delivered", a terminal
// removal or a refusal is "failed", and a connection that failed after the
// service may have taken it is "unconfirmed", with the occurrence ID as the
// payload's tag so a repeat replaces the notification instead of stacking one.
func (p *pushStore) deliverPush(n *notifier, job notifyJob) {
	// A device made with an older application key cannot be delivered to
	// (RFC 8292 §4.2): the push service would reject the message. It must
	// enable notifications again first, which is what the Studio prompts for.
	if job.device.NeedsRenewal {
		n.settleOccurrence(job, contract.NotifyDeliveryFailed,
			"the application key changed, so this device must enable notifications again")
		return
	}
	sender, err := p.available()
	if err != nil {
		n.settleOccurrence(job, contract.NotifyDeliveryFailed, "this daemon cannot deliver Web Push")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), notifyPostTimeout)
	defer cancel()
	key, err := p.applicationKey(ctx, sender)
	if err != nil {
		slog.Default().Warn("webbridge: push not sent, the application key could not be read", "device", job.device.ID)
		n.settleOccurrence(job, contract.NotifyDeliveryFailed, "the application key could not be read")
		return
	}
	endpoint, p256dh, auth, err := p.credentials(ctx, job.device.ID)
	if err != nil {
		// The credential is gone while the row remains: nothing can be sent, so
		// the row is removed rather than retried forever.
		slog.Default().Warn("webbridge: push not sent, the subscription's credential could not be read", "device", job.device.ID)
		_ = p.remove(context.Background(), job.device.ID)
		n.settleOccurrence(job, contract.NotifyDeliveryFailed,
			"the subscription's endpoint could not be read, so it was removed")
		return
	}
	// The tag is the occurrence ID when there is one: it is stable across a
	// retry, a restart and a second try from the other channel, so the browser
	// replaces its notification rather than showing the same ask twice.
	tag := job.body.Event
	if job.body.Occurrence != "" {
		tag = job.body.Occurrence
	}
	payload, err := json.Marshal(pushPayload{
		Title: job.body.Title, Body: job.body.Text, URL: job.body.URL, Tag: tag,
		Actions: job.body.Actions,
	})
	if err != nil {
		n.settleOccurrence(job, contract.NotifyDeliveryFailed, "the notification could not be encoded")
		return
	}
	msg := PushMessage{
		Endpoint: endpoint, P256DH: p256dh, Auth: auth, Payload: payload,
		Private: key, Subject: p.subject(),
	}

	var last error
	for attempt := 0; ; attempt++ {
		last = sender.Send(ctx, msg)
		if last == nil {
			n.settleOccurrence(job, contract.NotifyDeliveryDelivered, "")
			return
		}
		if sender.Expired(last) {
			// 404 or 410: the push service forgot this subscription. It is
			// terminal, so the endpoint is removed rather than retried.
			slog.Default().Warn("webbridge: push subscription expired, removing it", "device", job.device.ID)
			_ = p.remove(context.Background(), job.device.ID)
			p.f.auditf(AuditEvent{Event: AuditNotificationsSaved, OwnerID: DefaultOwnerID,
				Detail: "a push subscription expired and was removed"})
			n.settleOccurrence(job, contract.NotifyDeliveryFailed,
				"the push service no longer knows this subscription, so it was removed")
			return
		}
		if !sender.Retryable(last) || attempt >= len(n.backoff) {
			break
		}
		select {
		case <-time.After(n.backoff[attempt]):
		case <-p.f.done:
			// Interrupted: the entry stays "delivering", and the next start
			// retries it under the same occurrence ID.
			return
		}
	}
	// The error's words are the sender's; the endpoint is never logged.
	slog.Default().Warn("webbridge: push delivery failed", "device", job.device.ID, "event", job.body.Event, "err", last)
	state, detail := pushDeliveryOutcome(last)
	n.settleOccurrence(job, state, detail)
}

// pushDeliveryOutcome words a failed push delivery for a receipt. The status
// code is the bridge's to record; the push service's own text and body are its
// own. A failure that is not an answer leaves the outcome unconfirmed: the
// service may have taken the message.
func pushDeliveryOutcome(err error) (contract.NotifyDeliveryState, string) {
	var answered pushStatus
	switch {
	case errors.As(err, &answered):
		return contract.NotifyDeliveryFailed, fmt.Sprintf("the push service answered %d", answered.PushStatus())
	case errors.Is(err, context.DeadlineExceeded):
		return contract.NotifyDeliveryUnconfirmed, "the push service did not answer in time, so it may have taken it"
	default:
		return contract.NotifyDeliveryUnconfirmed, "the push service could not be reached, so it may have taken it"
	}
}

// credentials reads one subscription's endpoint and keys from the secret store.
func (p *pushStore) credentials(ctx context.Context, id string) (endpoint string, p256dh, auth []byte, err error) {
	raw, err := p.f.secrets.Get(ctx, DefaultOwnerID, pushDevicePrefix+id)
	if err != nil {
		return "", nil, nil, err
	}
	var held pushCredentials
	if err := json.Unmarshal(raw, &held); err != nil {
		return "", nil, nil, err
	}
	// Revalidate on every send, never only when the subscription was stored.
	endpoint, err = validatePushEndpoint(held.Endpoint)
	if err != nil {
		return "", nil, nil, err
	}
	p256dh, err = decodePushKey(held.P256DH, pushP256DHSize, "p256dh key")
	if err != nil {
		return "", nil, nil, err
	}
	auth, err = decodePushKey(held.Auth, pushAuthSize, "auth secret")
	if err != nil {
		return "", nil, nil, err
	}
	return endpoint, p256dh, auth, nil
}

// applicationKey answers the private application key for a delivery.
func (p *pushStore) applicationKey(ctx context.Context, sender PushSender) ([]byte, error) {
	private, _, err := p.ensureVAPID(ctx, sender)
	return private, err
}

// startDeviceTest records a test run for one device and queues it. Like a
// webhook's test it is sent once: the person who pressed the button wants the
// answer now.
func (n *notifier) startDeviceTest(device *pushDevice, msg notification) notifyTestResult {
	run := &notifyTestRun{ID: newAgentID(), At: n.f.now().UnixMilli(), sent: 1}
	run.targets = append(run.targets, notifyTestTarget{DeviceID: device.ID, State: notifyTestQueued})
	n.mu.Lock()
	n.tests[run.ID] = run
	n.testOrder = append(n.testOrder, run.ID)
	for len(n.testOrder) > notifyTestRuns {
		delete(n.tests, n.testOrder[0])
		n.testOrder = n.testOrder[1:]
	}
	n.mu.Unlock()

	if !n.enqueueJob(notifyJob{device: device, body: msg, test: run}) {
		n.settleDeviceTest(run, device.ID, notifyTestFailed, "the bridge was too busy to send it")
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.resultLocked(run)
}

// settleDeviceTest records where one device's test got to, in the bridge's own
// bounded words.
func (n *notifier) settleDeviceTest(run *notifyTestRun, deviceID, state, detail string) {
	if run == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if held, ok := n.tests[run.ID]; !ok || held != run {
		return
	}
	for i := range run.targets {
		if run.targets[i].DeviceID != deviceID {
			continue
		}
		run.targets[i].State = state
		run.targets[i].Detail = boundedDetail(detail)
		return
	}
}

// deliverDeviceTest sends one test to one device, once, and records where it
// got to. A failure reads failed with the bridge's own bounded words.
func (p *pushStore) deliverDeviceTest(n *notifier, job notifyJob) {
	device := job.device
	sender, err := p.available()
	if err != nil {
		n.settleDeviceTest(job.test, device.ID, notifyTestFailed, "this daemon cannot deliver Web Push")
		return
	}
	if device.NeedsRenewal {
		n.settleDeviceTest(job.test, device.ID, notifyTestFailed,
			"the application key changed, so this device must enable notifications again")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), notifyPostTimeout)
	defer cancel()
	key, err := p.applicationKey(ctx, sender)
	if err != nil {
		n.settleDeviceTest(job.test, device.ID, notifyTestFailed, "the application key could not be read")
		return
	}
	endpoint, p256dh, auth, err := p.credentials(ctx, device.ID)
	if err != nil {
		n.settleDeviceTest(job.test, device.ID, notifyTestFailed, "the subscription's endpoint could not be read")
		return
	}
	payload, err := json.Marshal(pushPayload{
		Title: job.body.Title, Body: job.body.Text, URL: job.body.URL, Tag: "test",
	})
	if err != nil {
		n.settleDeviceTest(job.test, device.ID, notifyTestFailed, "the notification could not be encoded")
		return
	}
	if err := sender.Send(ctx, PushMessage{
		Endpoint: endpoint, P256DH: p256dh, Auth: auth, Payload: payload,
		Private: key, Subject: p.subject(),
	}); err != nil {
		if sender.Expired(err) {
			_ = p.remove(context.Background(), device.ID)
			n.settleDeviceTest(job.test, device.ID, notifyTestFailed,
				"the push service no longer knows this subscription, so it was removed")
			return
		}
		n.settleDeviceTest(job.test, device.ID, notifyTestFailed, pushFailureDetail(err))
		return
	}
	n.settleDeviceTest(job.test, device.ID, notifyTestAccepted, "")
}

// pushFailureDetail words a failure for a test's record. The status code is the
// bridge's to record; the push service's own text and body are its own.
func pushFailureDetail(err error) string {
	var answered pushStatus
	if errors.As(err, &answered) {
		return fmt.Sprintf("the push service answered %d", answered.PushStatus())
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "the push service did not answer in time"
	}
	return "the push service could not be reached"
}

// The push routes. They sit beside the webhook routes (notificationRoutes)
// because they are the same section of the Studio.

func (s *Server) pushGet(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.fleet.notify.push.config(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// pushSubscribe registers this device: POST /api/push/subscriptions. The
// body's subscription is a credential and is never echoed back.
func (s *Server) pushSubscribe(w http.ResponseWriter, r *http.Request) {
	var body contract.PushRegistration
	if !decodeJSON(w, r, &body) {
		return
	}
	device, err := s.fleet.notify.push.register(r.Context(), body)
	if err != nil {
		s.writePushErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditNotificationsSaved, OwnerID: DefaultOwnerID,
		Detail: "a push device was registered"})
	writeJSON(w, http.StatusOK, device)
}

// pushEdit renames a device or changes its filters.
func (s *Server) pushEdit(w http.ResponseWriter, r *http.Request) {
	var body contract.PushDeviceEdit
	if !decodeJSON(w, r, &body) {
		return
	}
	device, err := s.fleet.notify.push.edit(r.PathValue("id"), body)
	if err != nil {
		s.writePushErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, device)
}

// pushRemove disables exactly one subscription.
func (s *Server) pushRemove(w http.ResponseWriter, r *http.Request) {
	if err := s.fleet.notify.push.remove(r.Context(), r.PathValue("id")); err != nil {
		s.writePushErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditNotificationsSaved, OwnerID: DefaultOwnerID,
		Detail: "a push device was removed"})
	w.WriteHeader(http.StatusNoContent)
}

// pushTest sends a test to one device and answers the run it recorded.
func (s *Server) pushTest(w http.ResponseWriter, r *http.Request) {
	store := s.fleet.notify.push
	id := r.PathValue("id")
	store.mu.Lock()
	err := store.loadLocked()
	device := store.findLocked(id)
	store.mu.Unlock()
	if err != nil {
		writeErr(w, err)
		return
	}
	if device == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such device"})
		return
	}
	msg := notification{Event: notifyTest, At: s.fleet.now().UnixMilli(), Title: "Test notification",
		Text: "This is a test from the Marshal Studio.", URL: s.fleet.notifyURL("")}
	writeJSON(w, http.StatusAccepted, s.fleet.notify.startDeviceTest(device, msg))
}

// pushRotate replaces the application server key. Every device must then
// subscribe again; the answer says which ones have not.
func (s *Server) pushRotate(w http.ResponseWriter, r *http.Request) {
	if err := s.fleet.notify.push.rotate(r.Context()); err != nil {
		s.writePushErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditNotificationsSaved, OwnerID: DefaultOwnerID,
		Detail: "the Web Push application key was rotated"})
	s.pushGet(w, r)
}

// writePushErr maps a push failure onto a status: unavailable is 501, an
// unknown device 404, a bad endpoint or filter 400.
func (s *Server) writePushErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrPushDeviceNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such device"})
	case errors.Is(err, ErrPushUnavailable), errors.Is(err, ErrSecretsReadOnly), errors.Is(err, ErrInjectionUnavailable):
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": err.Error()})
	case errors.Is(err, errInvalidNotify):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
	default:
		writeErr(w, err)
	}
}

// pushRoutes registers the push routes. A subscription's endpoint and keys
// travel in the request body and never come back out.
func (s *Server) pushRoutes() {
	s.mux.HandleFunc("GET /api/push", s.pushGet)
	s.mux.HandleFunc("POST /api/push/subscriptions", s.pushSubscribe)
	s.mux.HandleFunc("PUT /api/push/subscriptions/{id}", s.pushEdit)
	s.mux.HandleFunc("DELETE /api/push/subscriptions/{id}", s.pushRemove)
	s.mux.HandleFunc("POST /api/push/subscriptions/{id}/test", s.pushTest)
	s.mux.HandleFunc("POST /api/push/key/rotate", s.pushRotate)
}
