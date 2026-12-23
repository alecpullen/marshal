package bridge

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"marshal/web/bridge/contract"
)

// Notification event kinds a webhook can subscribe to.
const (
	NotifyNeedsYou     = "needs_you"
	NotifyRunFinished  = "run_finished"
	NotifyBudget       = "budget"
	NotifyAutomation   = "automation"
	NotifyWatchFired   = "watch_fired"
	NotifyNetworkBlock = "network_block"
	// notifyTest is sent by POST /api/notifications/test, to every webhook.
	notifyTest = "test"
)

var notifyEvents = map[string]bool{
	NotifyNeedsYou: true, NotifyRunFinished: true, NotifyBudget: true,
	NotifyAutomation: true, NotifyWatchFired: true, NotifyNetworkBlock: true,
}

const (
	notifyQueueSize     = 256
	notifyMaxInFlight   = 64
	notifyPostTimeout   = 10 * time.Second
	notifySecretTimeout = 5 * time.Second

	// notifyTestRuns and notifyTestTargets bound what a test's record can
	// grow to: the newest runs, and the first targets of each.
	notifyTestRuns    = 16
	notifyTestTargets = 64

	// notifyDetailMax bounds one target's recorded words: a test's outcome is
	// read on a screen, not paged through.
	notifyDetailMax = 160
)

// Where one target of a test delivery has got to (contract.NotifyTestState).
const (
	notifyTestQueued   = "queued"
	notifyTestAccepted = "accepted"
	notifyTestFailed   = "failed"
)

// defaultNotifyBackoff is the wait before each retry of a delivery.
var defaultNotifyBackoff = []time.Duration{2 * time.Second, 8 * time.Second, 30 * time.Second}

var errInvalidNotify = errors.New("bridge: invalid notification config")

// Webhook is one outbound notification target.
type Webhook struct {
	ID  string `json:"id"`
	URL string `json:"url"`
	// SecretRef is a vault: reference to the HMAC signing secret. The
	// secret itself is never stored here or returned.
	SecretRef string   `json:"secretRef,omitempty"`
	Events    []string `json:"events"`
}

// NotifyConfig is the notifications section of fleet.json.
type NotifyConfig struct {
	Webhooks []Webhook `json:"webhooks"`
	// Revision moves on with every save, so a screen that read one list can
	// say which version it edited (contract.NotifyConfig.Revision).
	Revision int `json:"revision,omitempty"`
}

func (c NotifyConfig) clone() NotifyConfig {
	out := NotifyConfig{Revision: c.Revision}
	for _, w := range c.Webhooks {
		w.Events = append([]string(nil), w.Events...)
		out.Webhooks = append(out.Webhooks, w)
	}
	return out
}

// Validate checks urls, events and secret refs.
func (c NotifyConfig) Validate() error {
	seen := map[string]bool{}
	for i, w := range c.Webhooks {
		bad := func(format string, a ...any) error {
			return fmt.Errorf("%w: webhook %d: "+format, append([]any{errInvalidNotify, i + 1}, a...)...)
		}
		u, err := url.Parse(w.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return bad("url must be an http or https URL")
		}
		if w.ID == "" || seen[w.ID] {
			return bad("id must be set and unique")
		}
		seen[w.ID] = true
		if w.SecretRef != "" {
			path, err := ParseSecretRef(w.SecretRef)
			if err != nil {
				return bad("secretRef: %v", err)
			}
			if isReservedSecretPath(path) {
				// The bridge's workspace CA private keys live under this
				// prefix. A webhook secret is handed to an HMAC, so naming a
				// CA path here would let a receiver derive a MAC from the key
				// that mints every agent's TLS certificate.
				return bad("secretRef %q: the bridge's own CA material is not a webhook secret", w.SecretRef)
			}
		}
		for _, e := range w.Events {
			if !notifyEvents[e] {
				return bad("unknown event %q", e)
			}
		}
	}
	return nil
}

// ErrNotifyStale is a save that named a revision the bridge no longer holds:
// someone else changed the list after this caller read it.
var ErrNotifyStale = errors.New("bridge: the notification list changed")

// Notifications returns the webhook configuration, its revision included.
func (w *Workspace) Notifications() NotifyConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.notifications.clone()
}

// SetNotifications replaces the webhook configuration, whatever it held
// before: a caller that names no revision wants today's behaviour.
func (w *Workspace) SetNotifications(c NotifyConfig) error {
	return w.SetNotificationsAt(c, 0)
}

// SetNotificationsAt replaces the webhook configuration when revision is 0 —
// a caller that does not track revisions, which is every save made before
// they existed — or is the revision the workspace holds. Any other revision
// is ErrNotifyStale, and nothing is written. A save moves the revision on.
func (w *Workspace) SetNotificationsAt(c NotifyConfig, revision int) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if revision != 0 && revision != w.notifications.Revision {
		return ErrNotifyStale
	}
	next := c.clone()
	next.Revision = w.notifications.Revision + 1
	w.notifications = next
	return w.save()
}

// notification is the JSON body a webhook receives. `text` also suits a
// Slack-compatible incoming webhook.
type notification struct {
	Event   string `json:"event"`
	At      int64  `json:"at"`
	AgentID string `json:"agentId,omitempty"`
	Title   string `json:"title"`
	Text    string `json:"text"`
	URL     string `json:"url"`

	// Occurrence is the stable ID of the pending decision this notification is
	// about (occurrences.go): the owner instance, the request kind and the
	// request's own ID (contract.NotifyOccurrenceRef). It is the same on every
	// retry and across a restart, and an external receiver deduplicates on it.
	// It is empty for an event that is not an occurrence — a test, a run
	// finishing, a budget cap.
	Occurrence string `json:"occurrenceId,omitempty"`
	// Owner is the daemon instance that owns the ask, and Host the name a
	// person reads for it ("local", or an enrolled host's alias).
	Owner string `json:"ownerInstance,omitempty"`
	Host  string `json:"host,omitempty"`
	// Ask is the pending decision in the ask's own words, unclipped by the
	// title: a receiver shows its own line.
	Ask string `json:"ask,omitempty"`
	// Actions are the choice labels a device may show as buttons (T10). They
	// never reach a webhook's body: only a push payload carries them.
	Actions []string `json:"-"`
}

type notifier struct {
	f     *Fleet
	queue chan notifyJob
	sem   chan struct{}
	once  sync.Once
	// wg joins the dispatcher and every delivery it started, so a caller that
	// has stopped the fleet can reclaim the directory a delivery settles into
	// without racing an attempt already in flight.
	wg sync.WaitGroup
	// dropped counts notifications refused by a full queue.
	dropped atomic.Int64
	// client posts deliveries; nil means a plain client with the timeout.
	client *http.Client
	// backoff is the wait before each retry; tests shorten it.
	backoff []time.Duration

	mu       sync.Mutex
	finished map[string]bool // run_finished dedupe

	// tests are the newest test runs, by id, and their order (oldest first):
	// bounded, so a client can read back a test it started without the bridge
	// holding every one it ever ran.
	tests     map[string]*notifyTestRun
	testOrder []string

	// push is the device channel (webpush.go): the subscriptions this daemon
	// holds and the sender seam they are delivered through. It shares this
	// queue and backoff, so a device delivery retries exactly as a webhook's
	// does.
	push *pushStore

	// occurrences is the occurrence ledger (occurrences.go), when this daemon
	// keeps one. It is set by the server that opened it, and while it is set it
	// owns the delivery of a pending decision: a delta-derived needs_you event
	// would be a second notification for the same ask. Atomic because emit
	// reads it from any goroutine while a server is being built.
	occurrences atomic.Pointer[occurrenceLedger]
}

// notifyTestTarget is one target of a test run: the webhook or device it went
// to, where it got to, and — when it failed — the bridge's own bounded words.
// It never carries an address, a response body or a secret.
type notifyTestTarget struct {
	WebhookID string `json:"webhookId,omitempty"`
	DeviceID  string `json:"deviceId,omitempty"`
	State     string `json:"state"`
	Detail    string `json:"detail,omitempty"`
}

// notifyTestRun is one POST /api/notifications/test, recorded by its id.
type notifyTestRun struct {
	ID      string
	At      int64
	targets []notifyTestTarget // guarded by the notifier's mu

	// sent is how many targets the test was queued for, which can exceed the
	// targets kept when a config holds more than notifyTestTargets webhooks.
	sent int
}

// result projects a run for the wire (contract.NotifyTestResult).
func (m *notifier) result(r *notifyTestRun) notifyTestResult {
	out := notifyTestResult{Sent: r.sent, ID: r.ID, At: r.At}
	for _, t := range r.targets {
		out.Targets = append(out.Targets, t)
	}
	return out
}

// notifyTestResult is the answer to a test and to reading one back.
type notifyTestResult struct {
	Sent    int                `json:"sent"`
	ID      string             `json:"id,omitempty"`
	At      int64              `json:"at,omitempty"`
	Targets []notifyTestTarget `json:"targets,omitempty"`
}

// notifyJob is one delivery, queued.
type notifyJob struct {
	hook Webhook
	// device is the push subscription this job is for, when it is a device
	// delivery; hook is zero then.
	device *pushDevice
	body   notification
	// test is the run this job settles, when it is a test delivery. A test is
	// sent once and its outcome recorded, where an event retries until it
	// lands.
	test *notifyTestRun
	// occurrence is the ledger entry this job settles (occurrences.go), when it
	// is an occurrence delivery rather than an event: the destination's receipt
	// is recorded where it got to.
	occurrence *occurrenceDelivery
}

func newNotifier(f *Fleet) *notifier {
	n := &notifier{f: f, queue: make(chan notifyJob, notifyQueueSize),
		sem: make(chan struct{}, notifyMaxInFlight), finished: map[string]bool{},
		backoff: defaultNotifyBackoff, tests: map[string]*notifyTestRun{}}
	n.push = newPushStore(f)
	return n
}

// SetPublicURLBase sets the externally reachable base URL used for the
// links in notifications. Empty yields relative links.
func (f *Fleet) SetPublicURLBase(base string) {
	f.notifyMu.Lock()
	f.publicURLBase = strings.TrimRight(base, "/")
	f.notifyMu.Unlock()
}

func (f *Fleet) notifyURL(agentID string) string {
	f.notifyMu.Lock()
	base := f.publicURLBase
	f.notifyMu.Unlock()
	if agentID == "" {
		return base + "/"
	}
	return base + "/#chat/" + url.PathEscape(agentID)
}

// emit appends a delta to the fleet log and offers it to the webhooks.
// Every site that appends to the fleet stream goes through here.
func (f *Fleet) emit(d any) {
	_, _ = f.fleetLog.Append(fleetStreamKey, d)
	// Wake the inbox loop, unless this is the loop's own delta: feeding it
	// back would make the loop wake itself. The send never blocks; one
	// buffered signal is all a burst needs.
	if _, own := d.(inboxDelta); !own {
		select {
		case f.inboxWake <- struct{}{}:
		default:
		}
	}
	f.notify.consider(d)
}

// consider maps a fleet delta to a notification event and queues it for
// each webhook subscribed to it. It never blocks.
func (n *notifier) consider(d any) {
	// A pending decision is the occurrence ledger's business once this daemon
	// keeps one (occurrences.go): the ledger records the ask by identity and
	// delivers it once per destination, so a delta-derived needs_you event
	// here would be a second notification for the same ask. The delta is a
	// nudge to read the inbox now rather than at the next tick.
	ledger := n.occurrences.Load()
	if ledger != nil {
		ledger.nudge()
	}
	cfg := n.f.ws.Notifications()
	// A daemon with no webhooks can still have devices (webpush.go): the two
	// channels carry the same attention record and must be consulted together.
	devices := n.push.anySubscribers()
	if len(cfg.Webhooks) == 0 && !devices {
		return
	}
	msg, ok := n.fromDelta(d)
	if !ok {
		return
	}
	if msg.Event == NotifyNeedsYou && ledger != nil {
		return
	}
	for _, h := range cfg.Webhooks {
		if !containsString(h.Events, msg.Event) {
			continue
		}
		n.enqueue(h, msg)
	}
	if devices {
		n.push.consider(msg, n)
	}
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// enqueueJob offers one job to the queue, starting the dispatcher on first
// use. It never blocks, and answers whether the queue took the job.
func (n *notifier) enqueueJob(job notifyJob) bool {
	n.once.Do(func() {
		n.wg.Add(1)
		go func() {
			defer n.wg.Done()
			n.dispatch()
		}()
	})
	select {
	case n.queue <- job:
		return true
	default:
		return false
	}
}

func (n *notifier) enqueue(h Webhook, msg notification) {
	if n.enqueueJob(notifyJob{hook: h, body: msg}) {
		return
	}
	// Log the first drop of a burst and every hundredth after, so a stalled
	// receiver cannot flood the log as well as the queue.
	if n := n.dropped.Add(1); n%100 == 1 {
		slog.Default().Warn("webbridge: notification queue full, dropping", "event", msg.Event, "webhook", h.ID, "dropped", n)
	}
}

// startTest records a test run and queues one delivery per target. A target
// the queue cannot take is recorded failed at once, so no target is left
// reading "queued" with nothing to settle it.
func (n *notifier) startTest(hooks []Webhook, msg notification) notifyTestResult {
	run := &notifyTestRun{ID: newAgentID(), At: n.f.now().UnixMilli(), sent: len(hooks)}
	for _, h := range hooks {
		if len(run.targets) >= notifyTestTargets {
			break
		}
		run.targets = append(run.targets, notifyTestTarget{WebhookID: h.ID, State: notifyTestQueued})
	}
	n.mu.Lock()
	n.tests[run.ID] = run
	n.testOrder = append(n.testOrder, run.ID)
	for len(n.testOrder) > notifyTestRuns {
		delete(n.tests, n.testOrder[0])
		n.testOrder = n.testOrder[1:]
	}
	n.mu.Unlock()

	for _, h := range hooks {
		if !n.enqueueJob(notifyJob{hook: h, body: msg, test: run}) {
			n.settleTest(run, h.ID, notifyTestFailed, "the bridge was too busy to send it")
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.resultLocked(run)
}

// testRun answers one recorded run by id, or false once it has aged out.
func (n *notifier) testRun(id string) (notifyTestResult, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	run, ok := n.tests[id]
	if !ok {
		return notifyTestResult{}, false
	}
	return n.resultLocked(run), true
}

func (n *notifier) resultLocked(run *notifyTestRun) notifyTestResult {
	out := notifyTestResult{Sent: run.sent, ID: run.ID, At: run.At}
	out.Targets = append(out.Targets, run.targets...)
	return out
}

// settleTest records where one target of a test got to, in the bridge's own
// bounded words. Nothing a receiver sent is kept — no body, no header — and
// nothing about a secret beyond whether one could be read.
func (n *notifier) settleTest(run *notifyTestRun, webhookID, state, detail string) {
	if run == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	// A run evicted while its delivery was in flight settles nothing: the
	// client can no longer read it.
	if held, ok := n.tests[run.ID]; !ok || held != run {
		return
	}
	for i := range run.targets {
		if run.targets[i].WebhookID != webhookID {
			continue
		}
		run.targets[i].State = state
		run.targets[i].Detail = boundedDetail(detail)
		return
	}
}

// boundedDetail clips one target's recorded words to what a screen shows: one
// line, no control characters, and notifyDetailMax runes at most.
func boundedDetail(detail string) string {
	detail = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, detail)
	detail = strings.TrimSpace(detail)
	runes := []rune(detail)
	if len(runes) > notifyDetailMax {
		return string(runes[:notifyDetailMax]) + "…"
	}
	return detail
}

// deliver posts one notification, retrying on failure. A test delivery is the
// exception: it is sent once and its outcome recorded, because a person who
// just pressed "Send a test" needs the answer now.
func (n *notifier) deliver(job notifyJob) {
	if job.device != nil {
		// A device delivery goes through the push seam (webpush.go). A test is
		// sent once; an event retries and removes a subscription the push
		// service has forgotten.
		if job.test != nil {
			n.push.deliverDeviceTest(n, job)
			return
		}
		n.push.deliverPush(n, job)
		return
	}
	if job.test != nil {
		n.deliverTest(job)
		return
	}
	if job.occurrence != nil {
		n.deliverOccurrence(job)
		return
	}
	body, err := json.Marshal(job.body)
	if err != nil {
		return
	}
	var sig string
	if job.hook.SecretRef != "" {
		s, err := n.sign(job.hook.SecretRef, body)
		if err != nil {
			slog.Default().Warn("webbridge: notification not signed, not sent", "webhook", job.hook.ID, "err", err)
			return
		}
		sig = s
	}
	var last error
	for attempt := 0; ; attempt++ {
		if last = n.post(job.hook.URL, body, sig); last == nil {
			return
		}
		if attempt >= len(n.backoff) {
			break
		}
		select {
		case <-time.After(n.backoff[attempt]):
		case <-n.f.done:
			return
		}
	}
	slog.Default().Warn("webbridge: notification delivery failed", "webhook", job.hook.ID, "event", job.body.Event, "err", last)
}

// deliverTest sends one test delivery, once, and records where it got to. A
// target that cannot be sent to reads failed — never queued, and never
// accepted.
func (n *notifier) deliverTest(job notifyJob) {
	body, err := json.Marshal(job.body)
	if err != nil {
		n.settleTest(job.test, job.hook.ID, notifyTestFailed, "the notification could not be encoded")
		return
	}
	var sig string
	if job.hook.SecretRef != "" {
		s, err := n.sign(job.hook.SecretRef, body)
		if err != nil {
			// The secret's own words are not repeated: a reference is not a
			// value, but a vault error can name the path it looked at.
			n.settleTest(job.test, job.hook.ID, notifyTestFailed, "the signing secret could not be read, so nothing was sent")
			slog.Default().Warn("webbridge: test notification not signed, not sent", "webhook", job.hook.ID)
			return
		}
		sig = s
	}
	if err := n.post(job.hook.URL, body, sig); err != nil {
		n.settleTest(job.test, job.hook.ID, notifyTestFailed, testFailureDetail(err))
		return
	}
	n.settleTest(job.test, job.hook.ID, notifyTestAccepted, "")
}

// testFailureDetail words a failure for a test's record: the receiver's status
// code, or that it did not answer. The receiver's own reason phrase and body
// are its text, not the bridge's, so neither is repeated.
func testFailureDetail(err error) string {
	var answered notifyStatus
	if errors.As(err, &answered) {
		return fmt.Sprintf("the receiver answered %d", answered.code)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "the receiver did not answer in time"
	}
	return "the receiver could not be reached"
}

// deliverOccurrence posts one pending decision to one webhook, retrying a
// transient failure, and settles the ledger entry when the attempt is over
// (occurrences.go). Unlike an event it records how it ended, in the bridge's own
// words: delivered, refused, or unconfirmed because the receiver may have taken
// a message the bridge never got an answer for.
func (n *notifier) deliverOccurrence(job notifyJob) {
	body, err := json.Marshal(job.body)
	if err != nil {
		n.settleOccurrence(job, contract.NotifyDeliveryFailed, "the notification could not be encoded")
		return
	}
	var sig string
	if job.hook.SecretRef != "" {
		s, err := n.sign(job.hook.SecretRef, body)
		if err != nil {
			// A reference is not a value, but a vault error can name the path
			// it looked at: neither is repeated.
			n.settleOccurrence(job, contract.NotifyDeliveryFailed, "the signing secret could not be read, so nothing was sent")
			return
		}
		sig = s
	}
	var last error
	for attempt := 0; ; attempt++ {
		if last = n.post(job.hook.URL, body, sig); last == nil {
			n.settleOccurrence(job, contract.NotifyDeliveryDelivered, "")
			return
		}
		if attempt >= len(n.backoff) {
			break
		}
		select {
		case <-time.After(n.backoff[attempt]):
		case <-n.f.done:
			// Interrupted: the entry stays "delivering", and the next start
			// retries it under the same occurrence ID.
			return
		}
	}
	state, detail := occurrenceReceiptDetail(last)
	n.settleOccurrence(job, state, detail)
	slog.Default().Warn("webbridge: occurrence delivery failed",
		"webhook", job.hook.ID, "occurrence", job.body.Occurrence, "err", last)
}

// settleOccurrence records one destination's outcome on the ledger entry the
// job carries, and does nothing for a job that settles no entry.
func (n *notifier) settleOccurrence(job notifyJob, state contract.NotifyDeliveryState, detail string) {
	if job.occurrence == nil || job.occurrence.ledger == nil {
		return
	}
	job.occurrence.ledger.settle(job.occurrence, state, detail)
}

// dispatch hands each queued job to its own goroutine, bounded by sem.
func (n *notifier) dispatch() {
	for {
		select {
		case <-n.f.done:
			return
		case job := <-n.queue:
			select {
			case n.sem <- struct{}{}:
			case <-n.f.done:
				return
			}
			n.wg.Add(1)
			go func() {
				defer n.wg.Done()
				defer func() { <-n.sem }()
				n.deliver(job)
			}()
		}
	}
}

// wait blocks until the dispatcher and every delivery it started have returned,
// for a caller that has stopped the fleet and is about to reclaim the directory
// a delivery settles into. An attempt in flight outlives Close: the receipt it
// writes is the last thing a notifier does. A notifier that never queued
// anything returns at once.
func (n *notifier) wait() {
	if n == nil {
		return
	}
	n.wg.Wait()
}

func (n *notifier) fromDelta(d any) (notification, bool) {
	raw, err := json.Marshal(d)
	if err != nil {
		return notification{}, false
	}
	var p struct {
		Kind        string          `json:"kind"`
		SessionID   string          `json:"sessionId"`
		AgentID     string          `json:"agentId"`
		PendingKind string          `json:"pendingKind"`
		Run         json.RawMessage `json:"run"`
		Event       json.RawMessage `json:"event"`
		Scope       string          `json:"scope"`
		Action      string          `json:"action"`
		SpentUSD    float64         `json:"spentUsd"`
		CapUSD      float64         `json:"capUsd"`
		Host        string          `json:"host"`
		Title       string          `json:"title"`
		Text        string          `json:"text"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return notification{}, false
	}
	agent := p.AgentID
	if agent == "" {
		agent = p.SessionID
	}
	if agent == studioOwner {
		agent = ""
	}
	name := agent
	if a, ok := n.f.ws.Agent(agent); ok && a.Name != "" {
		name = a.Name
	}
	msg := notification{At: n.f.now().UnixMilli(), AgentID: agent, URL: n.f.notifyURL(agent)}
	switch p.Kind {
	case "pending":
		msg.Event = NotifyNeedsYou
		msg.Title = name + " needs you"
		what := "a decision"
		switch p.PendingKind {
		case "approval":
			what = "an approval"
		case "question":
			what = "an answer"
		}
		msg.Text = name + " is waiting for " + what + "."
	case "run":
		var digest struct {
			SDD struct {
				Finished  bool   `json:"finished"`
				Succeeded bool   `json:"succeeded"`
				PlanName  string `json:"planName"`
				EndedAt   int64  `json:"endedAt"`
			} `json:"sdd"`
		}
		if json.Unmarshal(p.Run, &digest) != nil || !digest.SDD.Finished {
			return notification{}, false
		}
		key := fmt.Sprintf("%s|%s|%d", agent, digest.SDD.PlanName, digest.SDD.EndedAt)
		n.mu.Lock()
		dup := n.finished[key]
		n.finished[key] = true
		if len(n.finished) > 1024 {
			n.finished = map[string]bool{key: true}
		}
		n.mu.Unlock()
		if dup {
			return notification{}, false
		}
		msg.Event = NotifyRunFinished
		outcome := "failed"
		if digest.SDD.Succeeded {
			outcome = "succeeded"
		}
		msg.Title = name + " run " + outcome
		msg.Text = "The run on " + name + " " + outcome + "."
	case "budget":
		msg.Event = NotifyBudget
		msg.Title = "Budget cap reached"
		msg.Text = fmt.Sprintf("The %s budget reached $%.2f of its $%.2f cap (%s).", p.Scope, p.SpentUSD, p.CapUSD, p.Action)
	case "automation":
		msg.Event = NotifyAutomation
		msg.Title, msg.Text = p.Title, p.Text
		if msg.Title == "" {
			msg.Title = "Automation ran"
		}
		if msg.Text == "" {
			msg.Text = msg.Title
		}
	case "watch":
		var ev struct {
			Name  string `json:"name"`
			State string `json:"state"`
		}
		if json.Unmarshal(p.Event, &ev) != nil || ev.State != "fired" {
			return notification{}, false
		}
		msg.Event = NotifyWatchFired
		msg.Title = "Watch fired"
		msg.Text = "The watch " + ev.Name + " fired."
	case "network_block":
		msg.Event = NotifyNetworkBlock
		msg.Title = "Network request blocked"
		msg.Text = name + " tried to reach " + p.Host + ", which its policy blocks."
	default:
		return notification{}, false
	}
	return msg, true
}

// notifyStatus is a receiver that answered something other than a 2xx. Its
// code is the bridge's to record; its reason phrase is the receiver's text.
type notifyStatus struct{ code int }

func (e notifyStatus) Error() string { return fmt.Sprintf("webhook answered %d", e.code) }

func (n *notifier) sign(ref string, body []byte) (string, error) {
	path, err := ParseSecretRef(ref)
	if err != nil {
		return "", err
	}
	if isReservedSecretPath(path) {
		// Validate refuses this too; the check is here as well so a webhook
		// stored before that rule existed can never MAC its payload with the
		// bridge's own CA key.
		return "", fmt.Errorf("webhook secretRef %q: the bridge's own CA material is not a webhook secret", ref)
	}
	ctx, cancel := context.WithTimeout(context.Background(), notifySecretTimeout)
	defer cancel()
	key, err := n.f.secrets.Get(ctx, DefaultOwnerID, path)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil)), nil
}

func (n *notifier) post(target string, body []byte, sig string) error {
	ctx, cancel := context.WithTimeout(context.Background(), notifyPostTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "marshal-webbridge")
	if sig != "" {
		req.Header.Set("X-Marshal-Signature", sig)
	}
	client := n.client
	if client == nil {
		// Redirects are not followed: a receiver must not be able to bounce
		// the bridge's POST to an address it was never configured with.
		client = &http.Client{Timeout: notifyPostTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return notifyStatus{code: resp.StatusCode}
	}
	return nil
}

func (s *Server) notificationsGet(w http.ResponseWriter, r *http.Request) {
	cfg := s.fleet.ws.Notifications()
	if cfg.Webhooks == nil {
		cfg.Webhooks = []Webhook{}
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) notificationsPut(w http.ResponseWriter, r *http.Request) {
	var cfg NotifyConfig
	if !decodeJSON(w, r, &cfg) {
		return
	}
	revision := cfg.Revision
	for i := range cfg.Webhooks {
		if cfg.Webhooks[i].ID == "" {
			cfg.Webhooks[i].ID = newAgentID()
		}
		if cfg.Webhooks[i].Events == nil {
			cfg.Webhooks[i].Events = []string{}
		}
	}
	if err := cfg.Validate(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	// A save that names no revision is the unconditional write it always was;
	// one that names an older revision is a conflict the screen reloads from.
	if err := s.fleet.ws.SetNotificationsAt(cfg, revision); err != nil {
		if errors.Is(err, ErrNotifyStale) {
			writeJSON(w, http.StatusConflict, map[string]string{
				"error": "the notification list changed since it was read; reload it and apply the edit again",
			})
			return
		}
		writeErr(w, err)
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditNotificationsSaved, OwnerID: DefaultOwnerID,
		Detail: fmt.Sprintf("%d webhooks", len(cfg.Webhooks))})
	s.notificationsGet(w, r)
}

// notificationsTest sends a test event to every webhook, or to the one the
// body names, whatever events it subscribed to, and answers the run it
// recorded: what was queued, and — for the deliveries that have landed
// already — where each target got to. A caller reads the rest with
// GET /api/notifications/tests/{id}.
func (s *Server) notificationsTest(w http.ResponseWriter, r *http.Request) {
	cfg := s.fleet.ws.Notifications()
	hooks := cfg.Webhooks
	if r.ContentLength != 0 {
		var body struct {
			WebhookID string `json:"webhookId"`
		}
		if !decodeJSON(w, r, &body) {
			return
		}
		if body.WebhookID != "" {
			hooks = nil
			for _, h := range cfg.Webhooks {
				if h.ID == body.WebhookID {
					hooks = append(hooks, h)
				}
			}
			if len(hooks) == 0 {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no webhook with that id"})
				return
			}
		}
	}
	msg := notification{Event: notifyTest, At: s.fleet.now().UnixMilli(), Title: "Test notification",
		Text: "This is a test from the Marshal Studio.", URL: s.fleet.notifyURL("")}
	writeJSON(w, http.StatusAccepted, s.fleet.notify.startTest(hooks, msg))
}

// notificationsTestRun answers one recorded test by id: every target's state,
// and the bridge's own bounded words for a target that failed. A run that has
// aged out of the record is 404, so a screen says the answer is gone rather
// than reading it as queued.
func (s *Server) notificationsTestRun(w http.ResponseWriter, r *http.Request) {
	res, ok := s.fleet.notify.testRun(r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such test"})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) notificationRoutes() {
	s.mux.HandleFunc("GET /api/notifications", s.notificationsGet)
	s.mux.HandleFunc("PUT /api/notifications", s.notificationsPut)
	s.mux.HandleFunc("POST /api/notifications/test", s.notificationsTest)
	// A test is queued, so its outcome is read back: the signing-secret
	// picker's references come from GET /api/secrets, which already answers
	// only references.
	s.mux.HandleFunc("GET /api/notifications/tests/{id}", s.notificationsTestRun)
}
