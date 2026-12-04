package bridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// fakePush is a Web Push sender a test writes the answers for. It never dials,
// so no test needs a push service; the bridge's outbound policy still runs,
// because it validates every destination before handing a message over.
type fakePush struct {
	mu sync.Mutex
	// sent is what the bridge asked to deliver, in order.
	sent []PushMessage
	// answers are returned by Send in order; running out means success.
	answers []error
	// calls counts Send calls, which says whether a retry happened.
	calls int
}

func (p *fakePush) GenerateKeys() (private, public []byte, err error) {
	private = make([]byte, 32)
	for i := range private {
		private[i] = byte(i + 1)
	}
	return private, testPublicKey(), nil
}

func (p *fakePush) PublicKey(private []byte) ([]byte, error) {
	if len(private) != 32 {
		return nil, errors.New("fake: bad private key")
	}
	return testPublicKey(), nil
}

// testPublicKey is 65 octets in the uncompressed form a browser subscribes with.
func testPublicKey() []byte {
	out := make([]byte, 65)
	out[0] = 0x04
	for i := 1; i < 65; i++ {
		out[i] = byte(i)
	}
	return out
}

func (p *fakePush) Send(_ context.Context, msg PushMessage) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	p.sent = append(p.sent, msg)
	if len(p.answers) == 0 {
		return nil
	}
	next := p.answers[0]
	p.answers = p.answers[1:]
	return next
}

func (p *fakePush) Retryable(err error) bool {
	var status *fakePushStatus
	if errors.As(err, &status) {
		return status.code >= 500
	}
	return err != nil
}

func (p *fakePush) Expired(err error) bool {
	var status *fakePushStatus
	if errors.As(err, &status) {
		return status.code == http.StatusNotFound || status.code == http.StatusGone
	}
	return false
}

// fakePushStatus is a push service's answer, with its status code.
type fakePushStatus struct{ code int }

func (e *fakePushStatus) Error() string   { return fmt.Sprintf("push: answered %d", e.code) }
func (e *fakePushStatus) PushStatus() int { return e.code }

// pushFleet builds a fleet with a writable secret store and a fake sender.
func pushFleet(t *testing.T) (*Fleet, *fakePush) {
	t.Helper()
	f := testFleet(t)
	f.SetSecrets(&memSecrets{m: map[string][]byte{}})
	sender := &fakePush{}
	f.SetPushSender(sender)
	fastBackoff(f)
	f.SetPublicURLBase("https://studio.example/")
	return f, sender
}

// pushRegistration builds a browser's registration.
func pushRegistration(t *testing.T, name string, events ...string) contract.PushRegistration {
	t.Helper()
	if len(events) == 0 {
		events = []string{NotifyNeedsYou}
	}
	return contract.PushRegistration{
		Subscription: contract.PushSubscription{
			Endpoint: "https://push.example.net/send/" + strings.ReplaceAll(name, " ", "-"),
			Keys: contract.PushKey{
				P256DH: base64.RawURLEncoding.EncodeToString(testPublicKey()),
				Auth:   base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
			},
		},
		Name:   name,
		Events: events,
	}
}

// findForTest answers a device row by id.
func (p *pushStore) findForTest(id string) *pushDevice {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return nil
	}
	return p.findLocked(id)
}

// TestPushHoldsTwoDevices covers GET /api/push: two subscriptions are held, and
// the answer names each by an opaque ID and the person's own name. The endpoint
// and the keys appear nowhere in it.
func TestPushHoldsTwoDevices(t *testing.T) {
	f, _ := pushFleet(t)
	store := f.notify.push
	ctx := context.Background()

	first, err := store.register(ctx, pushRegistration(t, "phone"))
	if err != nil {
		t.Fatalf("register the first device: %v", err)
	}
	second, err := store.register(ctx, pushRegistration(t, "office laptop"))
	if err != nil {
		t.Fatalf("register the second device: %v", err)
	}
	if first.ID == "" || second.ID == "" || first.ID == second.ID {
		t.Fatalf("the device IDs are %q and %q, want two distinct opaque ids", first.ID, second.ID)
	}

	cfg, err := store.config(ctx)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if !cfg.Available {
		t.Fatalf("push is unavailable: %s", cfg.Reason)
	}
	if cfg.ApplicationServerKey == "" {
		t.Error("no application server key was offered to the browser")
	}
	if len(cfg.Devices) != 2 {
		t.Fatalf("config holds %d devices, want 2", len(cfg.Devices))
	}
	if cfg.Devices[0].Name != "phone" || cfg.Devices[1].Name != "office laptop" {
		t.Errorf("device names are %q and %q", cfg.Devices[0].Name, cfg.Devices[1].Name)
	}

	// The answer is walked as JSON, so a leaked credential would be caught even
	// inside a field this test does not know about.
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal the config: %v", err)
	}
	for _, leak := range []string{"push.example.net", "p256dh", "send/phone"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("GET /api/push carries %q: %s", leak, raw)
		}
	}
}

// TestPushRenewalUpdatesTheDeviceInPlace covers renewal: a browser that holds
// its opaque ID and subscribes again updates that device, not a second row.
func TestPushRenewalUpdatesTheDeviceInPlace(t *testing.T) {
	f, sender := pushFleet(t)
	store := f.notify.push
	ctx := context.Background()

	first, err := store.register(ctx, pushRegistration(t, "phone"))
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	renewed := pushRegistration(t, "phone")
	renewed.ID = first.ID
	renewed.Subscription.Endpoint = "https://push.example.net/send/phone-renewed"

	got, err := store.register(ctx, renewed)
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	if got.ID != first.ID {
		t.Errorf("renewal made a new device %q, want %q", got.ID, first.ID)
	}
	cfg, err := store.config(ctx)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if len(cfg.Devices) != 1 {
		t.Fatalf("renewal left %d devices, want 1", len(cfg.Devices))
	}
	if _, _, _, err := store.credentials(ctx, first.ID); err != nil {
		t.Fatalf("the renewed credential cannot be read: %v", err)
	}
	if sender.calls != 0 {
		t.Errorf("registering a device sent %d messages, want 0", sender.calls)
	}
}

// TestPushDisableRemovesOnlyThatDevice covers unsubscribing.
func TestPushDisableRemovesOnlyThatDevice(t *testing.T) {
	f, _ := pushFleet(t)
	store := f.notify.push
	ctx := context.Background()

	first, err := store.register(ctx, pushRegistration(t, "phone"))
	if err != nil {
		t.Fatalf("register the first device: %v", err)
	}
	second, err := store.register(ctx, pushRegistration(t, "laptop"))
	if err != nil {
		t.Fatalf("register the second device: %v", err)
	}
	if err := store.remove(ctx, first.ID); err != nil {
		t.Fatalf("remove: %v", err)
	}
	cfg, err := store.config(ctx)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if len(cfg.Devices) != 1 || cfg.Devices[0].ID != second.ID {
		t.Fatalf("after removing one device the list is %+v, want only %q", cfg.Devices, second.ID)
	}
	if _, _, _, err := store.credentials(ctx, second.ID); err != nil {
		t.Fatalf("the remaining device lost its credential: %v", err)
	}
	if err := store.remove(ctx, first.ID); !errors.Is(err, ErrPushDeviceNotFound) {
		t.Errorf("removing a device twice = %v, want ErrPushDeviceNotFound", err)
	}
}

// TestPushExpiredSubscriptionIsRemoved covers the terminal answer: a push
// service that answers 404 or 410 has forgotten the subscription, so it is
// removed rather than retried.
func TestPushExpiredSubscriptionIsRemoved(t *testing.T) {
	f, sender := pushFleet(t)
	store := f.notify.push
	ctx := context.Background()

	device, err := store.register(ctx, pushRegistration(t, "phone"))
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	stored := store.findForTest(device.ID)
	sender.answers = []error{&fakePushStatus{code: http.StatusGone}}

	store.deliverPush(f.notify, notifyJob{
		device: stored,
		body:   notification{Event: NotifyNeedsYou, Title: "x", Text: "y"},
	})

	if sender.calls != 1 {
		t.Errorf("the delivery was attempted %d times, want 1: a gone subscription is not retried", sender.calls)
	}
	cfg, err := store.config(ctx)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if len(cfg.Devices) != 0 {
		t.Errorf("the expired subscription was kept: %+v", cfg.Devices)
	}
}

// TestPushTransientFailureRetries covers the other half: a server fault is
// retried, and the message lands once the push service recovers.
func TestPushTransientFailureRetries(t *testing.T) {
	f, sender := pushFleet(t)
	store := f.notify.push
	ctx := context.Background()

	device, err := store.register(ctx, pushRegistration(t, "phone"))
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	stored := store.findForTest(device.ID)
	sender.answers = []error{
		&fakePushStatus{code: http.StatusServiceUnavailable},
		&fakePushStatus{code: http.StatusInternalServerError},
		nil,
	}

	store.deliverPush(f.notify, notifyJob{
		device: stored,
		body:   notification{Event: NotifyNeedsYou, Title: "x", Text: "y"},
	})

	if sender.calls != 3 {
		t.Fatalf("the delivery was attempted %d times, want 3 (two faults then success)", sender.calls)
	}
	cfg, err := store.config(ctx)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if len(cfg.Devices) != 1 {
		t.Errorf("a transient failure removed the device: %+v", cfg.Devices)
	}
	var payload pushPayload
	if err := json.Unmarshal(sender.sent[0].Payload, &payload); err != nil {
		t.Fatalf("decode the payload: %v", err)
	}
	if payload.Title != "x" || payload.Body != "y" {
		t.Errorf("payload = %+v, want the notification's words", payload)
	}
}

// TestPushEventReachesEverySubscribedDevice covers the fan-out: two devices
// that hear the event each get one message, and a device that does not gets
// none.
func TestPushEventReachesEverySubscribedDevice(t *testing.T) {
	f, sender := pushFleet(t)
	store := f.notify.push
	ctx := context.Background()

	if _, err := store.register(ctx, pushRegistration(t, "phone", NotifyNeedsYou)); err != nil {
		t.Fatalf("register the first device: %v", err)
	}
	if _, err := store.register(ctx, pushRegistration(t, "laptop", NotifyNeedsYou)); err != nil {
		t.Fatalf("register the second device: %v", err)
	}
	if _, err := store.register(ctx, pushRegistration(t, "watch", NotifyBudget)); err != nil {
		t.Fatalf("register the third device: %v", err)
	}

	f.emit(fleetDelta{FleetDelta: contract.FleetDelta{Kind: "pending", SessionID: "a1", PendingKind: "approval"}})
	waitFor(t, 5*time.Second, "push deliveries", func() bool {
		sender.mu.Lock()
		defer sender.mu.Unlock()
		return len(sender.sent) >= 2
	})

	sender.mu.Lock()
	defer sender.mu.Unlock()
	if len(sender.sent) != 2 {
		t.Fatalf("the event reached %d devices, want 2", len(sender.sent))
	}
	for i, msg := range sender.sent {
		if msg.Endpoint == "" || len(msg.Private) != 32 {
			t.Errorf("message %d is missing its endpoint or key: %+v", i, msg)
		}
	}
}

// TestPushOutboundPolicyRefusesBadDestinations covers the documented policy.
func TestPushOutboundPolicyRefusesBadDestinations(t *testing.T) {
	refused := []string{
		"http://push.example.net/send/abc",
		"https://127.0.0.1/send/abc",
		"https://[::1]/send/abc",
		"https://localhost/send/abc",
		"https://push.local/send/abc",
		"https://push.internal/send/abc",
		"https://push/send/abc",
		"https://user@push.example.net/send/abc",
		"https://push.example.net:8443/send/abc",
		"https://push.example.net/send/abc#fragment",
		"not a URL",
		"",
	}
	for _, endpoint := range refused {
		if _, err := validatePushEndpoint(endpoint); err == nil {
			t.Errorf("the policy accepted %q", endpoint)
		}
	}
	for _, endpoint := range []string{
		"https://push.example.net/send/abc",
		"https://push.example.net:443/send/abc",
		"https://fcm.googleapis.com/wp/abc",
	} {
		if _, err := validatePushEndpoint(endpoint); err != nil {
			t.Errorf("the policy refused %q: %v", endpoint, err)
		}
	}

	// Registering one with a refused endpoint fails before anything is stored.
	f, _ := pushFleet(t)
	bad := pushRegistration(t, "phone")
	bad.Subscription.Endpoint = "http://push.example.net/send/abc"
	if _, err := f.notify.push.register(context.Background(), bad); err == nil {
		t.Fatal("a registration with an http endpoint was accepted")
	}
}

// TestPushRotationMarksEveryDevice covers key rotation: RFC 8292 §4.2 restricts
// a subscription to the key it was made with, so every device must subscribe
// again, and nothing is delivered to one that has not.
func TestPushRotationMarksEveryDevice(t *testing.T) {
	f, sender := pushFleet(t)
	store := f.notify.push
	ctx := context.Background()

	device, err := store.register(ctx, pushRegistration(t, "phone"))
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := store.rotate(ctx); err != nil {
		t.Fatalf("rotate: %v", err)
	}
	cfg, err := store.config(ctx)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if len(cfg.Devices) != 1 || !cfg.Devices[0].NeedsRenewal {
		t.Fatalf("after a rotation the device reads %+v, want NeedsRenewal", cfg.Devices)
	}

	stored := store.findForTest(device.ID)
	store.deliverPush(f.notify, notifyJob{
		device: stored,
		body:   notification{Event: NotifyNeedsYou, Title: "x", Text: "y"},
	})
	if sender.calls != 0 {
		t.Errorf("a delivery to an un-renewed device was attempted %d times", sender.calls)
	}

	renewed := pushRegistration(t, "phone")
	renewed.ID = device.ID
	if _, err := store.register(ctx, renewed); err != nil {
		t.Fatalf("renew: %v", err)
	}
	cfg, err = store.config(ctx)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if cfg.Devices[0].NeedsRenewal {
		t.Error("a renewed device still reads NeedsRenewal")
	}
}

// TestPushDeviceTestRecordsAnOutcome covers the device-specific test: it is
// sent once, and a failure is recorded in the bridge's own bounded words —
// never called delivered.
func TestPushDeviceTestRecordsAnOutcome(t *testing.T) {
	f, sender := pushFleet(t)
	store := f.notify.push
	ctx := context.Background()

	device, err := store.register(ctx, pushRegistration(t, "phone"))
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	stored := store.findForTest(device.ID)

	sender.answers = []error{&fakePushStatus{code: http.StatusServiceUnavailable}}
	run := f.notify.startDeviceTest(stored, notification{Event: notifyTest, Title: "Test"})
	waitFor(t, 5*time.Second, "the device test to settle", func() bool {
		got, ok := f.notify.testRun(run.ID)
		return ok && len(got.Targets) == 1 && got.Targets[0].State != notifyTestQueued
	})
	settled, _ := f.notify.testRun(run.ID)
	if settled.Targets[0].State != notifyTestFailed {
		t.Fatalf("the test reads %q, want failed", settled.Targets[0].State)
	}
	if !strings.Contains(settled.Targets[0].Detail, "503") {
		t.Errorf("the detail is %q, want the status code", settled.Targets[0].Detail)
	}
	if settled.Targets[0].DeviceID != device.ID {
		t.Errorf("the target names %q, want the device %q", settled.Targets[0].DeviceID, device.ID)
	}

	sender.answers = nil
	run = f.notify.startDeviceTest(stored, notification{Event: notifyTest, Title: "Test"})
	waitFor(t, 5*time.Second, "the device test to settle", func() bool {
		got, ok := f.notify.testRun(run.ID)
		return ok && len(got.Targets) == 1 && got.Targets[0].State != notifyTestQueued
	})
	settled, _ = f.notify.testRun(run.ID)
	if settled.Targets[0].State != notifyTestAccepted {
		t.Fatalf("the test reads %q, want accepted", settled.Targets[0].State)
	}
}

// TestPushRoutes covers the HTTP surface: register, list, remove.
func TestPushRoutes(t *testing.T) {
	f, _ := pushFleet(t)
	srv := NewServer(f)

	registered := pushDo(t, srv, http.MethodPost, "/api/push/subscriptions", pushRegistration(t, "phone"))
	if registered.Code != http.StatusOK {
		t.Fatalf("register answered %d: %s", registered.Code, registered.Body.String())
	}
	var device contract.PushDevice
	if err := json.Unmarshal(registered.Body.Bytes(), &device); err != nil {
		t.Fatalf("decode the device: %v", err)
	}
	if device.ID == "" || device.Name != "phone" {
		t.Fatalf("registered device = %+v", device)
	}

	config := pushDo(t, srv, http.MethodGet, "/api/push", nil)
	if config.Code != http.StatusOK {
		t.Fatalf("config answered %d: %s", config.Code, config.Body.String())
	}
	var cfg contract.PushConfig
	if err := json.Unmarshal(config.Body.Bytes(), &cfg); err != nil {
		t.Fatalf("decode the config: %v", err)
	}
	if !cfg.Available || len(cfg.Devices) != 1 {
		t.Fatalf("config = %+v", cfg)
	}

	removed := pushDo(t, srv, http.MethodDelete, "/api/push/subscriptions/"+device.ID, nil)
	if removed.Code != http.StatusNoContent {
		t.Fatalf("remove answered %d: %s", removed.Code, removed.Body.String())
	}
	gone := pushDo(t, srv, http.MethodGet, "/api/push", nil)
	var after contract.PushConfig
	if err := json.Unmarshal(gone.Body.Bytes(), &after); err != nil {
		t.Fatalf("decode the config: %v", err)
	}
	if len(after.Devices) != 0 {
		t.Errorf("the removed device is still listed: %+v", after.Devices)
	}
}

// TestPushUnavailableWithoutASender covers the capability: a daemon built with
// no sender reports why, rather than accepting a subscription it cannot deliver
// to.
func TestPushUnavailableWithoutASender(t *testing.T) {
	f := testFleet(t)
	f.SetSecrets(&memSecrets{m: map[string][]byte{}})
	cfg, err := f.notify.push.config(context.Background())
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if cfg.Available {
		t.Fatal("push reads available with no sender")
	}
	if cfg.Reason == "" {
		t.Error("push is unavailable but says no reason")
	}
	if _, err := f.notify.push.register(context.Background(), pushRegistration(t, "phone")); err == nil {
		t.Fatal("a registration was accepted with no sender")
	}
}

// doJSON performs one request against a server and returns the recorder.
func pushDo(t *testing.T, srv *Server, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	payload := ""
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("encode %s %s: %v", method, path, err)
		}
		payload = string(data)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(payload))
	// The web guard refuses a Host this daemon does not answer to (D13), and
	// httptest's default is example.com.
	req.Host = "localhost"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}
