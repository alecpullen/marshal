package bridge

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// memSecrets is an in-memory SecretProvider.
type memSecrets struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (s *memSecrets) Name() string { return "mem" }
func (s *memSecrets) Get(_ context.Context, _, ref string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.m[ref]; ok {
		return v, nil
	}
	return nil, ErrSecretNotFound
}
func (s *memSecrets) Put(_ context.Context, _, ref string, v []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string][]byte{}
	}
	s.m[ref] = v
	return nil
}
func (s *memSecrets) Delete(context.Context, string, string) error           { return nil }
func (s *memSecrets) List(context.Context, string, string) ([]string, error) { return nil, nil }

type received struct {
	body notification
	sig  string
	raw  []byte
}

type receiver struct {
	srv  *httptest.Server
	mu   sync.Mutex
	got  []received
	hits atomic.Int32
	// status, when set, answers the nth hit (1-based).
	status func(hit int) int
}

func newReceiver(t *testing.T) *receiver {
	t.Helper()
	r := &receiver{}
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		hit := int(r.hits.Add(1))
		raw, _ := io.ReadAll(req.Body)
		if r.status != nil {
			if code := r.status(hit); code != http.StatusOK {
				w.WriteHeader(code)
				return
			}
		}
		var n notification
		_ = json.Unmarshal(raw, &n)
		r.mu.Lock()
		r.got = append(r.got, received{body: n, sig: req.Header.Get("X-Marshal-Signature"), raw: raw})
		r.mu.Unlock()
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *receiver) events() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, g := range r.got {
		out = append(out, g.body.Event)
	}
	return out
}

func (r *receiver) wait(t *testing.T, n int) []received {
	t.Helper()
	waitFor(t, 5*time.Second, "webhook deliveries", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.got) >= n
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]received(nil), r.got...)
}

// fastBackoff shortens the retry waits of f's notifier. Call it before any
// event is emitted.
func fastBackoff(f *Fleet) {
	f.notify.backoff = []time.Duration{5 * time.Millisecond, 5 * time.Millisecond, 5 * time.Millisecond}
}

func notifyFleet(t *testing.T, hooks ...Webhook) *Fleet {
	t.Helper()
	f := testFleet(t)
	if err := f.ws.SetNotifications(NotifyConfig{Webhooks: hooks}); err != nil {
		t.Fatal(err)
	}
	f.SetPublicURLBase("https://studio.example/")
	fastBackoff(f)
	return f
}

func allEvents() []string {
	return []string{NotifyNeedsYou, NotifyRunFinished, NotifyBudget, NotifyAutomation, NotifyWatchFired, NotifyNetworkBlock}
}

func TestNotifyMapsEachDeltaKind(t *testing.T) {
	rc := newReceiver(t)
	f := notifyFleet(t, Webhook{ID: "w1", URL: rc.srv.URL, Events: allEvents()})
	_ = f.ws.PutAgent(Agent{ID: "a1", Name: "builder", Project: "/p", CreatedAt: time.Now(), OwnerID: DefaultOwnerID, Origin: OriginUI})

	deltas := []struct {
		name  string
		delta any
		want  string
	}{
		{"pending", fleetDelta{FleetDelta: contract.FleetDelta{Kind: "pending", SessionID: "a1", PendingKind: "approval"}}, NotifyNeedsYou},
		{"run finished", fleetDelta{FleetDelta: contract.FleetDelta{Kind: "run", SessionID: "a1", AgentID: "a1",
			Run: json.RawMessage(`{"kind":"sdd","sdd":{"finished":true,"succeeded":true,"planName":"p","endedAt":9}}`)}}, NotifyRunFinished},
		{"budget", budgetDelta{Kind: "budget", SessionID: "a1", Scope: "agent", AgentID: "a1", SpentUSD: 2, CapUSD: 1, Action: "pause"}, NotifyBudget},
		{"automation", map[string]any{"kind": "automation", "title": "Reviewed PR 7"}, NotifyAutomation},
		{"watch fired", fleetDelta{FleetDelta: contract.FleetDelta{Kind: "watch", SessionID: studioOwner, AgentID: studioOwner,
			Watch: json.RawMessage(`{"watchId":"w","name":"cost","state":"fired"}`)}}, NotifyWatchFired},
		{"network block", networkBlockDelta{Kind: "network_block", SessionID: "a1", AgentID: "a1", Host: "evil.example"}, NotifyNetworkBlock},
	}
	for _, d := range deltas {
		f.emit(d.delta)
	}
	got := rc.wait(t, len(deltas))
	byEvent := map[string]notification{}
	for _, g := range got {
		byEvent[g.body.Event] = g.body
	}
	for _, d := range deltas {
		n, ok := byEvent[d.want]
		if !ok {
			t.Errorf("%s: no %s notification (got %v)", d.name, d.want, rc.events())
			continue
		}
		if n.Title == "" || n.Text == "" || n.At == 0 {
			t.Errorf("%s: incomplete %+v", d.name, n)
		}
	}
	if n := byEvent[NotifyNeedsYou]; n.AgentID != "a1" || n.URL != "https://studio.example/#chat/a1" || !strings.Contains(n.Title, "builder") {
		t.Errorf("needs_you = %+v", n)
	}
	if n := byEvent[NotifyWatchFired]; n.AgentID != "" || n.URL != "https://studio.example/" {
		t.Errorf("a Studio watch is not an agent: %+v", n)
	}
	if n := byEvent[NotifyNetworkBlock]; !strings.Contains(n.Text, "evil.example") {
		t.Errorf("network_block = %+v", n)
	}
}

func TestNotifyIgnoresDeltasThatAreNotEvents(t *testing.T) {
	rc := newReceiver(t)
	f := notifyFleet(t, Webhook{ID: "w1", URL: rc.srv.URL, Events: allEvents()})
	for _, d := range []any{
		fleetDelta{FleetDelta: contract.FleetDelta{Kind: "activity", SessionID: "a1", Activity: "read"}},
		fleetDelta{FleetDelta: contract.FleetDelta{Kind: "telemetry", SessionID: "a1"}},
		fleetDelta{FleetDelta: contract.FleetDelta{Kind: "run", SessionID: "a1", Run: json.RawMessage(`{"kind":"sdd","sdd":{"finished":false}}`)}},
		fleetDelta{FleetDelta: contract.FleetDelta{Kind: "watch", SessionID: studioOwner, Watch: json.RawMessage(`{"name":"x","state":"armed"}`)}},
		map[string]any{"kind": "project_removed"},
	} {
		f.emit(d)
	}
	// A finished run is notified once, however often its digest repeats.
	fin := fleetDelta{FleetDelta: contract.FleetDelta{Kind: "run", SessionID: "a1", AgentID: "a1", Run: json.RawMessage(`{"kind":"sdd","sdd":{"finished":true,"planName":"p","endedAt":5}}`)}}
	f.emit(fin)
	f.emit(fin)
	rc.wait(t, 1)
	time.Sleep(100 * time.Millisecond)
	if got := rc.events(); len(got) != 1 || got[0] != NotifyRunFinished {
		t.Fatalf("events = %v", got)
	}
}

func TestNotifyOnlyDeliversSelectedEvents(t *testing.T) {
	only := newReceiver(t)
	all := newReceiver(t)
	f := notifyFleet(t,
		Webhook{ID: "w1", URL: only.srv.URL, Events: []string{NotifyBudget}},
		Webhook{ID: "w2", URL: all.srv.URL, Events: allEvents()})
	f.emit(fleetDelta{FleetDelta: contract.FleetDelta{Kind: "pending", SessionID: "a1", PendingKind: "question"}})
	f.emit(budgetDelta{Kind: "budget", Scope: "daily", Action: "warn"})
	all.wait(t, 2)
	only.wait(t, 1)
	time.Sleep(100 * time.Millisecond)
	if got := only.events(); len(got) != 1 || got[0] != NotifyBudget {
		t.Errorf("selective webhook got %v", got)
	}
}

func TestNotifySignatureVerifies(t *testing.T) {
	rc := newReceiver(t)
	f := notifyFleet(t,
		Webhook{ID: "w1", URL: rc.srv.URL, SecretRef: "vault:hooks/w1", Events: allEvents()})
	secrets := &memSecrets{}
	_ = secrets.Put(t.Context(), DefaultOwnerID, "hooks/w1", []byte("s3cret"))
	f.SetSecrets(secrets)
	f.emit(budgetDelta{Kind: "budget", Scope: "daily", Action: "warn"})
	got := rc.wait(t, 1)[0]
	mac := hmac.New(sha256.New, []byte("s3cret"))
	mac.Write(got.raw)
	if want := "sha256=" + hex.EncodeToString(mac.Sum(nil)); got.sig != want {
		t.Fatalf("signature = %q, want %q", got.sig, want)
	}
}

func TestNotifyUnsignedWithoutASecretAndUnsentWhenTheSecretIsGone(t *testing.T) {
	plain := newReceiver(t)
	broken := newReceiver(t)
	f := notifyFleet(t,
		Webhook{ID: "w1", URL: plain.srv.URL, Events: allEvents()},
		Webhook{ID: "w2", URL: broken.srv.URL, SecretRef: "vault:hooks/gone", Events: allEvents()})
	f.SetSecrets(&memSecrets{})
	f.emit(budgetDelta{Kind: "budget", Scope: "daily", Action: "warn"})
	if got := plain.wait(t, 1)[0]; got.sig != "" {
		t.Errorf("unsigned webhook carried a signature %q", got.sig)
	}
	time.Sleep(100 * time.Millisecond)
	if n := broken.hits.Load(); n != 0 {
		t.Errorf("a webhook whose secret is missing was sent %d unsigned requests", n)
	}
}

func TestNotifyRetriesAfterAServerError(t *testing.T) {
	rc := newReceiver(t)
	rc.status = func(hit int) int {
		if hit <= 2 {
			return http.StatusInternalServerError
		}
		return http.StatusOK
	}
	f := notifyFleet(t, Webhook{ID: "w1", URL: rc.srv.URL, Events: allEvents()})
	f.emit(budgetDelta{Kind: "budget", Scope: "daily", Action: "warn"})
	rc.wait(t, 1)
	if n := rc.hits.Load(); n != 3 {
		t.Errorf("hits = %d, want 3 (two failures, one success)", n)
	}
}

func TestNotifyGivesUpAfterThreeRetries(t *testing.T) {
	rc := newReceiver(t)
	rc.status = func(int) int { return http.StatusBadGateway }
	f := notifyFleet(t, Webhook{ID: "w1", URL: rc.srv.URL, Events: allEvents()})
	f.emit(budgetDelta{Kind: "budget", Scope: "daily", Action: "warn"})
	waitFor(t, 5*time.Second, "four attempts", func() bool { return rc.hits.Load() >= 4 })
	time.Sleep(100 * time.Millisecond)
	if n := rc.hits.Load(); n != 4 {
		t.Errorf("hits = %d, want 4 (one try, three retries)", n)
	}
}

func TestNotifyEmitNeverBlocksOnAHangingReceiver(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(func() { close(release); srv.Close() })
	f := notifyFleet(t, Webhook{ID: "w1", URL: srv.URL, Events: allEvents()})
	start := time.Now()
	for i := 0; i < notifyQueueSize+notifyMaxInFlight+100; i++ {
		f.emit(budgetDelta{Kind: "budget", Scope: "daily", Action: "warn"})
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("emit blocked for %v behind a hung receiver", d)
	}
}

func TestNotifyRoutes(t *testing.T) {
	rc := newReceiver(t)
	f := testFleet(t)
	fastBackoff(f)
	f.audit = NewAuditLog(t.TempDir())
	s := NewServer(f, "https://studio.example")

	put := func(body any) int { return doReq(t, s, http.MethodPut, "/api/notifications", body, nil).Code }
	good := map[string]any{"webhooks": []map[string]any{{"id": "w1", "url": rc.srv.URL, "events": []string{NotifyBudget}}}}
	for name, body := range map[string]any{
		"ftp url":       map[string]any{"webhooks": []map[string]any{{"id": "w", "url": "ftp://x/y", "events": []string{}}}},
		"no host":       map[string]any{"webhooks": []map[string]any{{"id": "w", "url": "http://", "events": []string{}}}},
		"unknown event": map[string]any{"webhooks": []map[string]any{{"id": "w", "url": rc.srv.URL, "events": []string{"nope"}}}},
		"bad secretRef": map[string]any{"webhooks": []map[string]any{{"id": "w", "url": rc.srv.URL, "secretRef": "../x", "events": []string{}}}},
		"duplicate id":  map[string]any{"webhooks": []map[string]any{{"id": "w", "url": rc.srv.URL}, {"id": "w", "url": rc.srv.URL}}},
	} {
		if code := put(body); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
	if code := put(good); code != http.StatusOK {
		t.Fatalf("put = %d", code)
	}
	if findEvent(auditTail(t, f), AuditNotificationsSaved) == nil {
		t.Error("save not audited")
	}
	var cfg NotifyConfig
	decodeBody(t, doReq(t, s, http.MethodGet, "/api/notifications", nil, nil), &cfg)
	if len(cfg.Webhooks) != 1 || cfg.Webhooks[0].ID != "w1" {
		t.Fatalf("get = %+v", cfg)
	}

	// The test event goes out whatever the webhook subscribed to.
	rec := doReq(t, s, http.MethodPost, "/api/notifications/test", nil, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("test = %d", rec.Code)
	}
	got := rc.wait(t, 1)[0].body
	if got.Event != "test" || got.URL != "https://studio.example/" {
		t.Errorf("test notification = %+v", got)
	}
}

// TestNotifyRejectsReservedCASecretRef: the bridge keeps the workspace CA private
// keys under "ca/". A webhook secret is fed to an HMAC and handed to a receiver,
// so pointing one at the CA would let that receiver derive a MAC from the key
// that mints every agent's certificate.
func TestNotifyRejectsReservedCASecretRef(t *testing.T) {
	f := testFleet(t)
	f.audit = NewAuditLog(t.TempDir())
	s := NewServer(f, "https://studio.example")
	body := map[string]any{"webhooks": []map[string]any{{
		"id": "w1", "url": "https://example.com/hook", "secretRef": "vault:ca/default",
		"events": []string{NotifyBudget},
	}}}
	if rec := doReq(t, s, http.MethodPut, "/api/notifications", body, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT with a CA secretRef = %d %s, want 400", rec.Code, rec.Body)
	}
	// The signing path refuses it too, for a webhook stored before this rule.
	n := &notifier{f: f}
	if _, err := n.sign("vault:ca/default", []byte("x")); err == nil {
		t.Fatal("sign accepted a CA secretRef")
	}
}

func TestNotifyEmptyConfigIsAnEmptyList(t *testing.T) {
	f := testFleet(t)
	rec := doReq(t, NewServer(f), http.MethodGet, "/api/notifications", nil, nil)
	if strings.TrimSpace(rec.Body.String()) != `{"webhooks":[]}` {
		t.Errorf("body = %s", rec.Body.String())
	}
}

func TestNotifyDoesNotFollowRedirects(t *testing.T) {
	var internalHits atomic.Int32
	internal := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { internalHits.Add(1) }))
	t.Cleanup(internal.Close)
	var hooks atomic.Int32
	bouncer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hooks.Add(1)
		http.Redirect(w, r, internal.URL, http.StatusTemporaryRedirect) // 307 keeps the POST
	}))
	t.Cleanup(bouncer.Close)
	f := notifyFleet(t, Webhook{ID: "w1", URL: bouncer.URL, Events: allEvents()})
	f.emit(budgetDelta{Kind: "budget", Scope: "daily", Action: "warn"})
	waitFor(t, 5*time.Second, "delivery attempts", func() bool { return hooks.Load() >= 4 })
	time.Sleep(100 * time.Millisecond)
	if n := internalHits.Load(); n != 0 {
		t.Fatalf("the redirect target was contacted %d times", n)
	}
}

// deadURL is a loopback address nothing listens on: a connection there is
// refused at once, which is the transport failure a test must survive. It is
// never a real host — the suite must fail rather than reach one.
func deadURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()
	return url
}

// notifyServer is a Server over f, for the notification routes.
func notifyServer(t *testing.T, f *Fleet) *Server {
	t.Helper()
	f.audit = NewAuditLog(t.TempDir())
	return NewServer(f, "https://studio.example")
}

// settleTest reads a test run until every target has left "queued", and
// answers it. A test that never settles fails the suite.
func settleTest(t *testing.T, s *Server, id string) notifyTestResult {
	t.Helper()
	var run notifyTestResult
	waitFor(t, 5*time.Second, "the test to settle", func() bool {
		rec := doReq(t, s, http.MethodGet, "/api/notifications/tests/"+id, nil, nil)
		if rec.Code != http.StatusOK {
			return false
		}
		run = notifyTestResult{}
		decodeBody(t, rec, &run)
		for _, target := range run.Targets {
			if target.State == notifyTestQueued {
				return false
			}
		}
		return true
	})
	return run
}

func TestNotifyTestRecordsACCEPTEDReceiverAsAccepted(t *testing.T) {
	rc := newReceiver(t)
	f := notifyFleet(t, Webhook{ID: "w1", URL: rc.srv.URL, Events: allEvents()})
	s := notifyServer(t, f)

	rec := doReq(t, s, http.MethodPost, "/api/notifications/test", nil, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("test = %d: %s", rec.Code, rec.Body.String())
	}
	var posted notifyTestResult
	decodeBody(t, rec, &posted)
	if posted.ID == "" || posted.Sent != 1 || len(posted.Targets) != 1 {
		t.Fatalf("answer = %+v", posted)
	}
	if posted.Targets[0].WebhookID != "w1" {
		t.Fatalf("target = %+v", posted.Targets[0])
	}

	run := settleTest(t, s, posted.ID)
	if got := run.Targets[0].State; got != notifyTestAccepted {
		t.Fatalf("state = %q, want %q (%+v)", got, notifyTestAccepted, run.Targets[0])
	}
	if rc.hits.Load() != 1 {
		t.Errorf("the receiver was sent %d times, want 1", rc.hits.Load())
	}
}

func TestNotifyTestRecordsATransportFailureAsFailed(t *testing.T) {
	// Nothing listens at this loopback port: the delivery cannot connect.
	f := notifyFleet(t, Webhook{ID: "w1", URL: deadURL(t), Events: allEvents()})
	s := notifyServer(t, f)

	var posted notifyTestResult
	decodeBody(t, doReq(t, s, http.MethodPost, "/api/notifications/test", nil, nil), &posted)
	run := settleTest(t, s, posted.ID)
	target := run.Targets[0]
	if target.State != notifyTestFailed {
		t.Fatalf("a target that could not be reached reads %q, want %q", target.State, notifyTestFailed)
	}
	if target.State == notifyTestAccepted {
		t.Fatal("a failed target must never read as accepted or delivered")
	}
	if !strings.Contains(target.Detail, "could not be reached") {
		t.Errorf("detail = %q, want the bridge's own words for an unreachable receiver", target.Detail)
	}
}

func TestNotifyTestRecordsANonTwoHundredAsFailedWithoutItsBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":"the receiver's own words about a token abc123"}`))
	}))
	t.Cleanup(srv.Close)
	f := notifyFleet(t, Webhook{ID: "w1", URL: srv.URL, Events: allEvents()})
	s := notifyServer(t, f)

	var posted notifyTestResult
	decodeBody(t, doReq(t, s, http.MethodPost, "/api/notifications/test", nil, nil), &posted)
	run := settleTest(t, s, posted.ID)
	target := run.Targets[0]
	if target.State != notifyTestFailed {
		t.Fatalf("state = %q, want %q", target.State, notifyTestFailed)
	}
	if !strings.Contains(target.Detail, "502") {
		t.Errorf("detail = %q, want the receiver's status", target.Detail)
	}
	// The receiver's own text is not the bridge's to keep, and a response body
	// can carry anything — a token included.
	if strings.Contains(target.Detail, "abc123") || strings.Contains(target.Detail, "error") {
		t.Errorf("the record carried the receiver's body: %q", target.Detail)
	}
}

func TestNotifyTestRecordsAMissingSecretAsFailedNotQueued(t *testing.T) {
	rc := newReceiver(t)
	f := notifyFleet(t, Webhook{ID: "w1", URL: rc.srv.URL, SecretRef: "vault:hooks/gone", Events: allEvents()})
	f.SetSecrets(&memSecrets{})
	s := notifyServer(t, f)

	var posted notifyTestResult
	decodeBody(t, doReq(t, s, http.MethodPost, "/api/notifications/test", nil, nil), &posted)
	run := settleTest(t, s, posted.ID)
	target := run.Targets[0]
	if target.State != notifyTestFailed {
		t.Fatalf("state = %q, want %q", target.State, notifyTestFailed)
	}
	if n := rc.hits.Load(); n != 0 {
		t.Errorf("an unsigned delivery was attempted %d times", n)
	}
	if strings.Contains(target.Detail, "hooks/gone") || strings.Contains(target.Detail, "vault:") {
		t.Errorf("the record names the secret's reference: %q", target.Detail)
	}
}

func TestNotifyTestRecordIsBoundedAndSanitized(t *testing.T) {
	long := strings.Repeat("x", notifyDetailMax*4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(long))
	}))
	t.Cleanup(srv.Close)
	f := notifyFleet(t, Webhook{ID: "w1", URL: srv.URL, Events: allEvents()})
	s := notifyServer(t, f)

	var posted notifyTestResult
	decodeBody(t, doReq(t, s, http.MethodPost, "/api/notifications/test", nil, nil), &posted)
	target := settleTest(t, s, posted.ID).Targets[0]
	if n := len([]rune(target.Detail)); n > notifyDetailMax+1 {
		t.Fatalf("detail is %d runes, want at most %d", n, notifyDetailMax+1)
	}
	if strings.ContainsAny(target.Detail, "\n\r\t") {
		t.Errorf("detail is not one line: %q", target.Detail)
	}

	// The runs kept are bounded too: the oldest ages out rather than the map
	// growing with every test ever sent.
	for i := 0; i < notifyTestRuns+1; i++ {
		var run notifyTestResult
		decodeBody(t, doReq(t, s, http.MethodPost, "/api/notifications/test", nil, nil), &run)
		settleTest(t, s, run.ID)
		if i == 0 {
			posted = run
		}
	}
	if rec := doReq(t, s, http.MethodGet, "/api/notifications/tests/"+posted.ID, nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("an aged-out run answered %d, want 404", rec.Code)
	}
}

func TestNotifyTestCanBeSentToOneDestination(t *testing.T) {
	one := newReceiver(t)
	two := newReceiver(t)
	f := notifyFleet(t,
		Webhook{ID: "w1", URL: one.srv.URL, Events: allEvents()},
		Webhook{ID: "w2", URL: two.srv.URL, Events: []string{NotifyBudget}})
	s := notifyServer(t, f)

	var posted notifyTestResult
	decodeBody(t, doReq(t, s, http.MethodPost, "/api/notifications/test",
		map[string]string{"webhookId": "w2"}, nil), &posted)
	if posted.Sent != 1 || len(posted.Targets) != 1 || posted.Targets[0].WebhookID != "w2" {
		t.Fatalf("answer = %+v", posted)
	}
	settleTest(t, s, posted.ID)
	two.wait(t, 1)
	time.Sleep(100 * time.Millisecond)
	if n := one.hits.Load(); n != 0 {
		t.Errorf("the other destination was sent %d times", n)
	}

	if rec := doReq(t, s, http.MethodPost, "/api/notifications/test",
		map[string]string{"webhookId": "gone"}, nil); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown destination answered %d, want 400", rec.Code)
	}
}

func TestNotifyTestOfNoDestinationQueuesNothing(t *testing.T) {
	f := notifyFleet(t)
	s := notifyServer(t, f)
	var posted notifyTestResult
	rec := doReq(t, s, http.MethodPost, "/api/notifications/test", nil, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("test = %d", rec.Code)
	}
	decodeBody(t, rec, &posted)
	if posted.Sent != 0 || len(posted.Targets) != 0 {
		t.Errorf("answer = %+v, want nothing queued", posted)
	}
}

func TestNotifySaveWithoutARevisionStaysUnconditional(t *testing.T) {
	rc := newReceiver(t)
	f := notifyFleet(t)
	s := notifyServer(t, f)

	// The write every caller made before revisions existed: no revision, and
	// it lands whatever the bridge holds.
	for i := 0; i < 2; i++ {
		body := map[string]any{"webhooks": []map[string]any{
			{"id": "w1", "url": rc.srv.URL, "events": []string{NotifyBudget}},
		}}
		if code := doReq(t, s, http.MethodPut, "/api/notifications", body, nil).Code; code != http.StatusOK {
			t.Fatalf("unconditional save %d answered %d", i+1, code)
		}
	}
	var cfg NotifyConfig
	decodeBody(t, doReq(t, s, http.MethodGet, "/api/notifications", nil, nil), &cfg)
	if cfg.Revision == 0 {
		t.Fatal("a save left the revision at 0, so a screen could not name what it read")
	}
}

func TestNotifyStaleSaveIsAConflict(t *testing.T) {
	rc := newReceiver(t)
	f := notifyFleet(t)
	s := notifyServer(t, f)

	// A list nothing has saved yet reads revision 0, which is the wire's "no
	// revision stated": there is no history to conflict with, so the first
	// write lands whatever it names (TestNotifySaveWithoutARevisionStaysUnconditional).
	var first NotifyConfig
	decodeBody(t, doReq(t, s, http.MethodGet, "/api/notifications", nil, nil), &first)

	// Two screens read the same list; the first saves.
	body := func(url string, revision int) map[string]any {
		return map[string]any{
			"webhooks": []map[string]any{
				{"id": "w1", "url": url, "events": []string{NotifyBudget}},
			},
			"revision": revision,
		}
	}
	if code := doReq(t, s, http.MethodPut, "/api/notifications", body(rc.srv.URL, first.Revision), nil).Code; code != http.StatusOK {
		t.Fatalf("the first save answered %d", code)
	}
	var second NotifyConfig
	decodeBody(t, doReq(t, s, http.MethodGet, "/api/notifications", nil, nil), &second)
	if second.Revision == first.Revision || second.Revision == 0 {
		t.Fatalf("a save did not move the revision on: %d", second.Revision)
	}

	// The second screen saves against the revision it read: that is stale now,
	// and the save must not overwrite what landed in between.
	rec := doReq(t, s, http.MethodPut, "/api/notifications",
		body("https://elsewhere.example/hook", first.Revision), nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("a stale save answered %d, want 409", rec.Code)
	}
	var after NotifyConfig
	decodeBody(t, doReq(t, s, http.MethodGet, "/api/notifications", nil, nil), &after)
	if len(after.Webhooks) != 1 || after.Webhooks[0].URL != rc.srv.URL {
		t.Fatalf("a stale save changed the list: %+v", after)
	}

	// Saving against what the list holds now lands.
	if code := doReq(t, s, http.MethodPut, "/api/notifications",
		body("https://elsewhere.example/hook", second.Revision), nil).Code; code != http.StatusOK {
		t.Fatalf("a save against the current revision answered %d", code)
	}
}

func TestNotifySecretsNeverLeaveTheBridge(t *testing.T) {
	rc := newReceiver(t)
	secrets := &memSecrets{}
	if err := secrets.Put(t.Context(), DefaultOwnerID, "hooks/w1", []byte("hunter2")); err != nil {
		t.Fatal(err)
	}
	f := notifyFleet(t, Webhook{ID: "w1", URL: rc.srv.URL, SecretRef: "vault:hooks/w1", Events: allEvents()})
	f.SetSecrets(secrets)
	s := notifyServer(t, f)

	for _, rec := range []*httptest.ResponseRecorder{
		doReq(t, s, http.MethodGet, "/api/notifications", nil, nil),
		doReq(t, s, http.MethodPost, "/api/notifications/test", nil, nil),
	} {
		if strings.Contains(rec.Body.String(), "hunter2") {
			t.Errorf("%s answered the signing secret itself", rec.Body.String())
		}
	}
	var posted notifyTestResult
	decodeBody(t, doReq(t, s, http.MethodPost, "/api/notifications/test", nil, nil), &posted)
	settleTest(t, s, posted.ID)
	rec := doReq(t, s, http.MethodGet, "/api/notifications/tests/"+posted.ID, nil, nil)
	if strings.Contains(rec.Body.String(), "hunter2") {
		t.Errorf("a test's record answered the signing secret itself: %s", rec.Body.String())
	}
}
