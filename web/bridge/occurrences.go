package bridge

// occurrences.go is the occurrence ledger: the exact pending decision, recorded
// once per occurrence and delivered once to each destination that hears it,
// with no Studio open.
//
// The plan is 5 task 3 (docs/remote-studio/plans/05-notifications.md). What it
// adds to the two channels built before it:
//
//   - the bridge reads its own inbox snapshot and each enrolled host's (with no
//     browser attached) on a loop, so an ask is seen with nobody watching;
//   - an occurrence is identified the way plans 3 and 4 identify work: the
//     daemon instance that owns the ask, the request kind, and the request's own
//     ID. A relabeled host, a new public URL and a socket move all keep naming
//     the same ask, and a replacement daemon names a different one;
//   - what was pending, how many attempts were made and what receipt came back
//     are kept per destination in <stateDir>/occurrences.json (0600), so a
//     restart neither forgets a delivery nor makes a second one;
//   - a reconcile suppresses an ask the source no longer carries — an answer on
//     another device — and a resolved ask is never delivered;
//   - an ambiguous delivery (a connection that failed after the message may have
//     arrived) retries a bounded number of times and then reads "unconfirmed",
//     and every notification carries a stable occurrence ID and a stable
//     browser tag, so a receiver can deduplicate it.
//
// Delivery itself is not a second pipeline: an occurrence is a job on the
// notifier's queue (notify.go), through the same webhook poster and the same
// Web Push sender (webpush.go) that an ordinary event uses, and it shares their
// backoff. What the ledger adds is identity, durability and reconciliation.
//
// A bridge with no state directory has no ledger: the delta-derived needs_you
// notification it always sent keeps working, unchanged.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"marshal/web/bridge/contract"
)

const (
	// occurrenceFileVersion is the on-disk format of occurrences.json.
	occurrenceFileVersion = 1

	// occurrenceFileMode is occurrences.json's mode. It holds no credential —
	// no endpoint, no key — but the asks' own words are the operator's, and a
	// person's inbox is private.
	occurrenceFileMode = 0o600

	// occurrenceFileName is the ledger's file in the daemon's state directory.
	occurrenceFileName = "occurrences.json"

	// occurrenceTick is how often the loop reconciles when nothing wakes it.
	// It is short enough to catch an ask on a host nobody is watching and long
	// enough that a fleet of hosts is not polled in a tight loop.
	occurrenceTick = 15 * time.Second

	// occurrenceMaxAttempts bounds how many times one destination is tried for
	// one occurrence. An ambiguous delivery is retried up to it, then recorded
	// as unconfirmed: a receiver that saw it deduplicates on the occurrence ID,
	// and the bridge stops guessing.
	occurrenceMaxAttempts = 3

	// occurrenceMaxRecords bounds the ledger: the newest asks, and enough of
	// their receipts that a link opened after a restart still reads. An older
	// record is dropped only when it is resolved, or when the bound is reached.
	occurrenceMaxRecords = 256

	// occurrenceAskMax bounds the stored ask's words: a notification shows one
	// line, and the record is not an archive of the request.
	occurrenceAskMax = 240

	// occurrenceTitleMax bounds the words a lock screen shows.
	occurrenceTitleMax = 120

	// occurrenceLocalHost is the name this daemon's own host goes by, which is
	// the name the Studio's places use (/thread/local/a-1).
	occurrenceLocalHost = "local"

	// occurrenceResolvedKeep is how long a resolved record is kept, so a link
	// opened after sign-in reads a receipt rather than a 404.
	occurrenceResolvedKeep = 24 * time.Hour
)

// The request kinds an occurrence can name (contract.NotifyOccurrenceRef.Kind).
// They are the request's own kinds, not a display vocabulary: the identity of
// one ask is its instance, this kind and its ID.
const (
	occurrenceKindApproval = "approval"
	occurrenceKindQuestion = "question"
	occurrenceKindIntake   = "intake"
	occurrenceKindPull     = "pull"
	// occurrenceKindFactory is a factory work item stopped on a decision: the
	// item's own ID is the request, and the decision's ID is what a person
	// answers. A factory stop reaches a phone the way an approval does.
	occurrenceKindFactory = "factory"
	// occurrenceKindMarshal is a question Marshal asks the person on its own
	// watch (marshal-always-on D25): the decision's id is the request, and the
	// link is the Marshal page, where the card is.
	occurrenceKindMarshal = "marshal"
)

// occurrenceTarget is one destination's state for one occurrence, as it is kept
// on disk. It is the wire shape (contract.NotifyOccurrenceTarget) plus nothing:
// there is no endpoint and no key here, and there never must be.
type occurrenceTarget struct {
	Channel   string                       `json:"channel"`
	ID        string                       `json:"id"`
	Name      string                       `json:"name,omitempty"`
	State     contract.NotifyDeliveryState `json:"state"`
	Attempts  int                          `json:"attempts"`
	ReceiptAt int64                        `json:"receiptAt,omitempty"`
	Detail    string                       `json:"detail,omitempty"`
}

// occurrenceRecord is one occurrence as it is kept: its identity, the ask's own
// words, where it links to, whether the source still carries it, and where each
// destination's delivery stands.
type occurrenceRecord struct {
	ID string `json:"id"`
	// InstanceID, Kind and RequestID are the host-qualified reference, written
	// out flat so the file is readable and a schema change is visible.
	InstanceID  string `json:"instanceId"`
	Kind        string `json:"kind"`
	RequestID   string `json:"requestId"`
	Host        string `json:"host"`
	ProjectID   string `json:"projectId,omitempty"`
	Ask         string `json:"ask"`
	Thread      string `json:"thread,omitempty"`
	Destination string `json:"destination,omitempty"`
	URL         string `json:"url"`
	// Actions are the choice labels a notification may offer as buttons: the
	// one or two choices of a single question that takes one answer.
	Actions     []string `json:"actions,omitempty"`
	FirstSeenAt int64    `json:"firstSeenAt"`
	UpdatedAt   int64    `json:"updatedAt"`
	Resolved    bool     `json:"resolved,omitempty"`
	ResolvedAt  int64    `json:"resolvedAt,omitempty"`

	Source           contract.CoordinatorSourceState `json:"source,omitempty"`
	SourceObservedAt int64                           `json:"sourceObservedAt,omitempty"`
	SourceReason     string                          `json:"sourceReason,omitempty"`

	Targets []*occurrenceTarget `json:"targets"`
}

// ref is the record's host-qualified identity.
func (r *occurrenceRecord) ref() contract.NotifyOccurrenceRef {
	return contract.NotifyOccurrenceRef{InstanceID: r.InstanceID, Kind: r.Kind, ID: r.RequestID}
}

// target answers the destination's entry, creating it when it is new.
func (r *occurrenceRecord) target(channel, id, name string) *occurrenceTarget {
	for _, t := range r.Targets {
		if t.Channel == channel && t.ID == id {
			return t
		}
	}
	t := &occurrenceTarget{Channel: channel, ID: id, Name: name, State: contract.NotifyDeliveryPending}
	r.Targets = append(r.Targets, t)
	return t
}

// occurrenceFile is occurrences.json's body.
type occurrenceFile struct {
	Version int                 `json:"version"`
	Records []*occurrenceRecord `json:"records"`
}

// occurrenceAsk is one pending decision a source read reported: everything the
// ledger needs to name it and to word a notification about it.
type occurrenceAsk struct {
	Ref         contract.NotifyOccurrenceRef
	Host        string
	ProjectID   string
	Ask         string
	Thread      string
	Destination string
	Actions     []string
}

// occurrenceSource is one source's evidence, as this daemon last read it.
type occurrenceSource struct {
	Host       string
	InstanceID string
	State      contract.CoordinatorSourceState
	ObservedAt time.Time
	Reason     string
}

// occurrenceRead is one source's contribution to a reconcile: what it answered,
// whether that answer is current evidence, and which kinds of ask it covers.
//
// A read is fresh or it is not: an unreachable host contributes no asks and
// never suppresses anything, because "it did not answer" is not evidence that a
// decision was settled.
type occurrenceRead struct {
	Source  occurrenceSource
	Asks    []occurrenceAsk
	Current bool
	Kinds   map[string]bool
}

// occurrenceDelivery is one queued delivery of one occurrence to one
// destination: what the notifier settles when its attempt is over.
type occurrenceDelivery struct {
	ledger   *occurrenceLedger
	id       string
	channel  string
	targetID string
}

// occurrenceRemoteReader reads one enrolled host's fleet snapshot. cmd does not
// wire it: the default dials the host's tunnel socket, and a test replaces it
// so a peer is a fake rather than a second machine.
type occurrenceRemoteReader func(ctx context.Context, host DaemonHost) ([]contract.AgentStatus, error)

// occurrenceLedger is one daemon's occurrence state: the records, the sources it
// last read, and the loop that reconciles them.
type occurrenceLedger struct {
	s    *Server
	path string

	mu      sync.Mutex
	loaded  bool
	loadErr error
	records map[string]*occurrenceRecord
	order   []string
	sources map[string]occurrenceSource

	// remote reads an enrolled host's snapshot; nil uses the tunnel. It is
	// reached through remoteReader/setRemoteReader, so a test may replace it
	// while the loop runs.
	remote   occurrenceRemoteReader
	remoteMu sync.Mutex
	// tick is the reconcile interval, shortened by tests.
	tick time.Duration
	// wake is the coalescing signal a fleet delta sends: one buffered nudge is
	// all a burst needs.
	wake chan struct{}
	// started guards the one loop.
	started bool
	// wg joins the loop, so a caller that has stopped the fleet can reclaim the
	// state directory the loop writes in without racing a pass already in
	// flight.
	wg sync.WaitGroup
}

// newOccurrenceLedger builds a ledger over this server's state directory.
func newOccurrenceLedger(s *Server) *occurrenceLedger {
	l := &occurrenceLedger{
		s:       s,
		records: map[string]*occurrenceRecord{},
		sources: map[string]occurrenceSource{},
		tick:    occurrenceTick,
		wake:    make(chan struct{}, 1),
	}
	if s != nil && s.fleet != nil {
		l.path = filepath.Join(s.fleet.stateDir, occurrenceFileName)
	}
	return l
}

// occurrenceEnabled reports whether this server keeps a ledger at all.
func (s *Server) occurrenceEnabled() bool {
	return s != nil && s.occurrences != nil
}

// occurrenceSetup opens the ledger beside the daemon's other private state and
// registers its routes. Only a daemon that holds a fleet and a state directory
// can keep one; anything else keeps the delta-derived notification it always
// sent, which is why the ledger is attached to the notifier only here.
//
// The loop is not started here. A Server is built by tests and by tools that
// never serve, and a background read of a fleet still under construction is
// neither useful nor safe; a daemon that serves calls StartOccurrences.
func (s *Server) occurrenceSetup(fleet *Fleet) {
	if fleet == nil || fleet.stateDir == "" {
		return
	}
	l := newOccurrenceLedger(s)
	s.occurrences = l
	// The notifier delivers an occurrence through its own queue, and stops
	// queueing the delta-derived needs_you event: the ledger is the one place
	// an ask is recorded and delivered, so one ask is one notification.
	fleet.notify.occurrences.Store(l)
	s.mux.HandleFunc("GET /api/notifications/occurrences", s.occurrencesGet)
	s.mux.HandleFunc("GET /api/notifications/occurrences/{id}", s.occurrenceGet)
}

// StartOccurrences begins the occurrence ledger's loop: the read of this
// daemon's and every enrolled host's inbox that needs no Studio open. It is
// idempotent, and a server that keeps no ledger does nothing.
func (s *Server) StartOccurrences() {
	if s == nil || s.occurrences == nil {
		return
	}
	s.occurrences.start()
}

// start begins the loop. A first pass runs at once, so a daemon that restarts
// with an undelivered occurrence delivers it without waiting for a tick.
func (l *occurrenceLedger) start() {
	l.mu.Lock()
	if l.started || l.s == nil || l.s.fleet == nil {
		l.mu.Unlock()
		return
	}
	l.started = true
	tick := l.tick
	l.mu.Unlock()
	l.wg.Add(1)
	if !l.s.fleet.tryGoBackground(func(ctx context.Context) {
		defer l.wg.Done()
		l.run(ctx, tick)
	}) {
		l.wg.Done()
	}
}

// wait blocks until the loop has returned, for a caller that has stopped the
// fleet and is about to reclaim the state directory the loop writes in. A
// ledger that never started, or was never built, returns at once.
func (l *occurrenceLedger) wait() {
	if l == nil {
		return
	}
	l.wg.Wait()
}

// run reconciles at once, then on every wake and tick, until the daemon stops.
// ctx is the fleet's background context: it ends when the fleet closes, which
// cancels a pass in flight.
func (l *occurrenceLedger) run(ctx context.Context, tick time.Duration) {
	l.reconcile(ctx)
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-l.wake:
			l.reconcile(ctx)
		case <-ticker.C:
			l.reconcile(ctx)
		}
	}
}

// nudge asks for a reconcile without waiting for the next tick. It never blocks:
// one buffered signal is enough for a burst of deltas.
func (l *occurrenceLedger) nudge() {
	if l == nil {
		return
	}
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

// loadLocked reads occurrences.json once.
//
// An entry left "delivering" by a restart was interrupted: nobody confirmed the
// outcome, so it is retried (bounded, from the attempts it already spent) with
// the same occurrence ID, which is what lets a receiver deduplicate the repeat.
func (l *occurrenceLedger) loadLocked() error {
	if l.loaded {
		return l.loadErr
	}
	l.loaded = true
	if l.path == "" {
		l.loadErr = errors.New("bridge: this daemon has no state directory for occurrences")
		return l.loadErr
	}
	data, err := os.ReadFile(l.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		l.loadErr = fmt.Errorf("bridge: read %s: %w", l.path, err)
		return l.loadErr
	}
	var file occurrenceFile
	if err := json.Unmarshal(data, &file); err != nil {
		l.loadErr = fmt.Errorf("bridge: parse %s: %w", l.path, err)
		return l.loadErr
	}
	for _, rec := range file.Records {
		if rec == nil || rec.ID == "" {
			continue
		}
		for _, t := range rec.Targets {
			if t.State == contract.NotifyDeliveryDelivering {
				t.State = contract.NotifyDeliveryPending
			}
		}
		l.records[rec.ID] = rec
		l.order = append(l.order, rec.ID)
	}
	return nil
}

// saveLocked writes occurrences.json atomically, 0600.
func (l *occurrenceLedger) saveLocked() error {
	if l.path == "" {
		return errors.New("bridge: this daemon has no state directory for occurrences")
	}
	file := occurrenceFile{Version: occurrenceFileVersion}
	for _, id := range l.order {
		if rec, ok := l.records[id]; ok {
			file.Records = append(file.Records, rec)
		}
	}
	if file.Records == nil {
		file.Records = []*occurrenceRecord{}
	}
	data, err := json.Marshal(file)
	if err != nil {
		return err
	}
	dir := filepath.Dir(l.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "occurrences-*.tmp")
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
	if err := os.Chmod(name, occurrenceFileMode); err != nil {
		os.Remove(name)
		return err
	}
	return os.Rename(name, l.path)
}

// occurrenceID is the stable identity of one occurrence: the instance that owns
// the ask, the request kind, and the request's own ID. It is what a webhook
// receiver deduplicates on and what a notification's tag is, so it must not
// depend on anything that moves — a host alias, a public URL, a socket, or the
// daemon's clock.
func occurrenceID(ref contract.NotifyOccurrenceRef) string {
	return ref.InstanceID + ":" + ref.Kind + ":" + ref.ID
}

// publicBase is the externally reachable origin links are built at, or "" when
// this daemon has none.
func (l *occurrenceLedger) publicBase() string {
	l.s.fleet.notifyMu.Lock()
	defer l.s.fleet.notifyMu.Unlock()
	return strings.TrimRight(l.s.fleet.publicURLBase, "/")
}

// occurrenceURL builds the link that opens one ask at the home public origin.
//
// The link is composed here, by the home daemon, whatever host owns the ask: a
// host that has no public URL of its own is reached through this origin, which
// is what makes a notification from a remote ask openable at all.
func (l *occurrenceLedger) occurrenceURL(a occurrenceAsk, id string) string {
	path := a.Destination
	if path == "" {
		path = "/inbox"
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return l.publicBase() + path + sep + "ask=" + url.QueryEscape(id)
}

// reconcile reads every source, updates the ledger and queues what is due. It is
// safe to call from the loop and from a test at the same time.
func (l *occurrenceLedger) reconcile(ctx context.Context) {
	if l == nil || l.s == nil || l.s.fleet == nil {
		return
	}
	// A delivery is an independent dispatch, so a drain pauses the pass: no
	// attempt is spent and no target is marked delivered for a notification the
	// gate refused. The records stay as they are and the next pass delivers
	// them once, because a delivery is identified by its occurrence, not by
	// this pass.
	if l.s.fleet.intakeGateClosed() {
		return
	}
	now := l.s.coordinatorNow()
	reads := l.readSources(ctx, now)

	l.mu.Lock()
	if err := l.loadLocked(); err != nil {
		l.mu.Unlock()
		slog.Default().Warn("webbridge: occurrence ledger unavailable", "err", err)
		return
	}
	// The sources' evidence is kept for a resolved ask's receipt and for an
	// unreadable host's label; it is this process's knowledge, not history.
	for _, read := range reads {
		l.sources[read.Source.Host] = read.Source
	}

	// Which occurrences the sources currently carry, by ID.
	current := map[string]occurrenceAsk{}
	for _, read := range reads {
		for _, ask := range read.Asks {
			current[occurrenceID(ask.Ref)] = ask
		}
	}

	changed := false
	for _, id := range append([]string(nil), l.order...) {
		rec := l.records[id]
		if rec == nil || rec.Resolved {
			continue
		}
		read, held := l.readFor(reads, rec.Host)
		if ask, ok := current[id]; ok {
			changed = l.touchLocked(rec, ask, read, now) || changed
			continue
		}
		switch {
		case !held || !read.Current:
			// No current evidence from the ask's host. Its last state stands,
			// labelled: an unreachable host is never an all-clear.
			if l.labelUnreadableLocked(rec, read, held, now) {
				changed = true
			}
		case read.Source.InstanceID != "" && rec.InstanceID != "" && read.Source.InstanceID != rec.InstanceID:
			// The host answers a different instance now: this ask's owner is
			// gone, and the replacement's asks are its own occurrences.
			if l.labelReplacedLocked(rec, read, now) {
				changed = true
			}
		case read.Covers(rec.Kind):
			// The source was read now and does not carry the ask: it was
			// answered, cancelled or discarded — possibly on another device.
			l.resolveLocked(rec, now)
			changed = true
		}
	}

	// Every occurrence the sources carry now: created, updated, and delivered.
	deliveries := l.planLocked(reads, current, now)
	if l.boundLocked(now) {
		changed = true
	}
	if changed {
		if err := l.saveLocked(); err != nil {
			slog.Default().Warn("webbridge: occurrence ledger not saved", "err", err)
		}
	}
	l.mu.Unlock()

	// Delivery is queued outside the lock: the queue is the notifier's, and a
	// settle takes this ledger's lock.
	for _, job := range deliveries {
		l.enqueue(job)
	}
}

// readFor answers the read whose source owns host.
func (l *occurrenceLedger) readFor(reads []occurrenceRead, host string) (occurrenceRead, bool) {
	for _, read := range reads {
		if read.Source.Host == host {
			return read, true
		}
	}
	return occurrenceRead{}, false
}

// Covers reports whether this read can say an ask of kind is gone. A remote read
// covers the agent requests its snapshot carries; it says nothing about a
// submission or a pull ask, which are that host's own stores.
func (r occurrenceRead) Covers(kind string) bool {
	if r.Kinds == nil {
		return false
	}
	return r.Kinds[kind]
}

// touchLocked records that an ask is still pending, with the source's freshness.
func (l *occurrenceLedger) touchLocked(rec *occurrenceRecord, ask occurrenceAsk, read occurrenceRead, now time.Time) bool {
	changed := false
	for _, set := range []struct {
		dst *string
		src string
	}{
		{&rec.Ask, ask.Ask},
		{&rec.Host, ask.Host},
		{&rec.ProjectID, ask.ProjectID},
		{&rec.Destination, ask.Destination},
		{&rec.URL, l.occurrenceURL(ask, rec.ID)},
		{&rec.SourceReason, read.Source.Reason},
	} {
		if set.src != "" && *set.dst != set.src {
			*set.dst = set.src
			changed = true
		}
	}
	if !slices.Equal(rec.Actions, ask.Actions) {
		rec.Actions = ask.Actions
		changed = true
	}
	if rec.Source != read.Source.State {
		rec.Source = read.Source.State
		changed = true
	}
	if at := read.Source.ObservedAt.UnixMilli(); at > 0 && rec.SourceObservedAt != at {
		rec.SourceObservedAt = at
		changed = true
	}
	if rec.UpdatedAt != now.UnixMilli() {
		rec.UpdatedAt = now.UnixMilli()
		changed = true
	}
	return changed
}

// labelUnreadableLocked marks an occurrence whose host did not answer. The
// occurrence is not resolved: an unreachable host's silence is not an answer.
func (l *occurrenceLedger) labelUnreadableLocked(rec *occurrenceRecord, read occurrenceRead, held bool, now time.Time) bool {
	reason := read.Source.Reason
	state := read.Source.State
	if !held || reason == "" {
		state = contract.CoordinatorSourceUnavailable
		reason = "this daemon has not read " + occurrenceHostLabel(rec.Host) + " since it started, so this ask's last state stands"
	}
	if rec.Source == state && rec.SourceReason == reason {
		return false
	}
	rec.Source, rec.SourceReason = state, reason
	if !read.Source.ObservedAt.IsZero() {
		rec.SourceObservedAt = read.Source.ObservedAt.UnixMilli()
	}
	rec.UpdatedAt = now.UnixMilli()
	return true
}

// labelReplacedLocked marks an occurrence whose host now answers a different
// daemon instance: the ask's owner is gone, and the replacement's asks are its
// own occurrences.
func (l *occurrenceLedger) labelReplacedLocked(rec *occurrenceRecord, read occurrenceRead, now time.Time) bool {
	reason := fmt.Sprintf("the daemon at %s now answers a different instance, so this ask's owner is gone",
		occurrenceHostLabel(rec.Host))
	if rec.Source == contract.CoordinatorSourceUnavailable && rec.SourceReason == reason {
		return false
	}
	rec.Source, rec.SourceReason = contract.CoordinatorSourceUnavailable, reason
	rec.SourceObservedAt = read.Source.ObservedAt.UnixMilli()
	rec.UpdatedAt = now.UnixMilli()
	return true
}

// resolveLocked marks an occurrence resolved and suppresses every delivery that
// has not gone out. A resolved ask is never delivered.
func (l *occurrenceLedger) resolveLocked(rec *occurrenceRecord, now time.Time) {
	rec.Resolved = true
	rec.ResolvedAt = now.UnixMilli()
	rec.UpdatedAt = now.UnixMilli()
	rec.Source, rec.SourceReason = "", ""
	for _, t := range rec.Targets {
		switch t.State {
		case contract.NotifyDeliveryPending, contract.NotifyDeliveryDelivering:
			t.State = contract.NotifyDeliverySuppressed
			t.Detail = "the ask was answered before this destination was delivered to"
		}
	}
}

// planLocked creates or updates every occurrence the sources carry and answers
// the deliveries that are due. A delivery is due when its destination has not
// been delivered to, has not been suppressed, and has attempts left.
func (l *occurrenceLedger) planLocked(reads []occurrenceRead, current map[string]occurrenceAsk, now time.Time) []notifyJob {
	targets := l.destinations()
	var jobs []notifyJob
	for _, id := range sortedOccurrenceIDs(current) {
		ask := current[id]
		read, held := l.readFor(reads, ask.Host)
		rec, known := l.records[id]
		if !known {
			rec = &occurrenceRecord{
				ID: id, InstanceID: ask.Ref.InstanceID, Kind: ask.Ref.Kind, RequestID: ask.Ref.ID,
				Host: ask.Host, ProjectID: ask.ProjectID, Ask: occurrenceClip(ask.Ask, occurrenceAskMax),
				Thread: ask.Thread, Destination: ask.Destination, Actions: ask.Actions,
				URL: l.occurrenceURL(ask, id), FirstSeenAt: now.UnixMilli(), UpdatedAt: now.UnixMilli(),
			}
			l.records[id] = rec
			l.order = append(l.order, id)
		}
		// The ask is current, so the record carries where it was just read —
		// an occurrence created here must not read as "no source" until the
		// next pass.
		if held {
			l.touchLocked(rec, ask, read, now)
		}
		if rec.Resolved {
			// A resolved occurrence that the source carries again is a new ask
			// under the same ID only if the request was reissued; the ledger
			// keeps it resolved rather than delivering an answered decision.
			continue
		}
		msg := l.notificationFor(rec)
		for _, dest := range targets {
			t := rec.target(dest.Channel, dest.ID, dest.Name)
			if t.State != contract.NotifyDeliveryPending || t.Attempts >= occurrenceMaxAttempts {
				continue
			}
			t.Attempts++
			t.State = contract.NotifyDeliveryDelivering
			jobs = append(jobs, notifyJob{
				hook:       dest.Hook,
				device:     dest.Device,
				body:       msg,
				occurrence: &occurrenceDelivery{ledger: l, id: rec.ID, channel: dest.Channel, targetID: dest.ID},
			})
		}
	}
	return jobs
}

// boundLocked keeps the ledger bounded: resolved records go first, oldest first,
// and only then the oldest unresolved one.
func (l *occurrenceLedger) boundLocked(now time.Time) bool {
	changed := false
	for _, id := range append([]string(nil), l.order...) {
		rec := l.records[id]
		if rec != nil && rec.Resolved && now.Sub(time.UnixMilli(rec.ResolvedAt)) > occurrenceResolvedKeep {
			l.dropLocked(id)
			changed = true
		}
	}
	for len(l.order) > occurrenceMaxRecords {
		// The oldest resolved record, or the oldest record when none is.
		victim := l.order[0]
		for _, id := range l.order {
			if rec := l.records[id]; rec != nil && rec.Resolved {
				victim = id
				break
			}
		}
		l.dropLocked(victim)
		changed = true
	}
	return changed
}

// dropLocked removes one record and its place in the order.
func (l *occurrenceLedger) dropLocked(id string) {
	delete(l.records, id)
	for i, held := range l.order {
		if held == id {
			l.order = append(l.order[:i], l.order[i+1:]...)
			return
		}
	}
}

// occurrenceDestination is one configured destination that hears needs_you.
type occurrenceDestination struct {
	Channel string
	ID      string
	Name    string
	Hook    Webhook
	Device  *pushDevice
}

// destinations answers every webhook and device that subscribes to needs_you.
func (l *occurrenceLedger) destinations() []occurrenceDestination {
	var out []occurrenceDestination
	for _, h := range l.s.fleet.ws.Notifications().Webhooks {
		if !containsString(h.Events, NotifyNeedsYou) {
			continue
		}
		out = append(out, occurrenceDestination{Channel: contract.NotifyChannelWebhook, ID: h.ID, Hook: h})
	}
	for _, d := range l.s.fleet.notify.push.needsYouDevices() {
		out = append(out, occurrenceDestination{
			Channel: contract.NotifyChannelDevice, ID: d.ID, Name: d.Name, Device: d,
		})
	}
	return out
}

// notificationFor words one occurrence: the ask's own words, the host that owns
// it, the link that opens it, and the occurrence ID a receiver deduplicates on.
func (l *occurrenceLedger) notificationFor(rec *occurrenceRecord) notification {
	ask := occurrenceClip(rec.Ask, occurrenceAskMax)
	host := occurrenceHostLabel(rec.Host)
	return notification{
		Event:      NotifyNeedsYou,
		At:         l.s.fleet.now().UnixMilli(),
		Title:      occurrenceClip(ask, occurrenceTitleMax),
		Text:       host + ": " + ask,
		Ask:        ask,
		Host:       host,
		Owner:      rec.InstanceID,
		Occurrence: rec.ID,
		URL:        rec.URL,
		Actions:    rec.Actions,
	}
}

// enqueue offers one delivery to the notifier's queue, settling the destination
// at once when the queue is full: a destination is never left reading
// "delivering" with nothing to settle it.
func (l *occurrenceLedger) enqueue(job notifyJob) {
	if l.s == nil || l.s.fleet == nil {
		return
	}
	if l.s.fleet.notify.enqueueJob(job) {
		return
	}
	d := job.occurrence
	if d == nil {
		return
	}
	l.settle(d, contract.NotifyDeliveryFailed, "the bridge was too busy to send it")
}

// settle records where one destination's delivery got to, in the bridge's own
// words. A receipt from a delivery already in flight when the ask was answered
// is kept: the bridge is not going to claim a message it sent never arrived.
func (l *occurrenceLedger) settle(d *occurrenceDelivery, state contract.NotifyDeliveryState, detail string) {
	if d == nil {
		return
	}
	now := l.s.fleet.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.loadLocked(); err != nil {
		return
	}
	rec, ok := l.records[d.id]
	if !ok {
		return
	}
	for _, t := range rec.Targets {
		if t.Channel != d.channel || t.ID != d.targetID {
			continue
		}
		if t.State == contract.NotifyDeliverySuppressed {
			// The ask was answered before the delivery was attempted; nothing
			// recorded after that can make it a delivery.
			return
		}
		t.State = state
		t.Detail = boundedDetail(detail)
		switch state {
		case contract.NotifyDeliveryDelivered, contract.NotifyDeliveryFailed, contract.NotifyDeliveryUnconfirmed:
			t.ReceiptAt = now.UnixMilli()
		}
		if err := l.saveLocked(); err != nil {
			slog.Default().Warn("webbridge: occurrence receipt not saved", "err", err)
		}
		return
	}
}

// remoteReader answers the reader this reconcile should use: the sealed seam a
// test installed, or the tunnel to the host's daemon.
func (l *occurrenceLedger) remoteReader() occurrenceRemoteReader {
	l.remoteMu.Lock()
	defer l.remoteMu.Unlock()
	if l.remote != nil {
		return l.remote
	}
	return l.dialHostSnapshot
}

// setRemoteReader replaces the enrolled-host reader. It exists for a test that
// must not dial a second machine, and it is safe to call while the loop runs.
func (l *occurrenceLedger) setRemoteReader(reader occurrenceRemoteReader) {
	l.remoteMu.Lock()
	defer l.remoteMu.Unlock()
	l.remote = reader
}

// readSources reads this daemon's own fleet and every enrolled host.
func (l *occurrenceLedger) readSources(ctx context.Context, now time.Time) []occurrenceRead {
	reads := []occurrenceRead{l.localRead(now)}
	for _, host := range l.remoteHosts(ctx) {
		reads = append(reads, host)
	}
	return reads
}

// localRead is this daemon's own pending decisions: the fleet's parked
// approvals and questions, its unconfirmed submissions, and the fixes that could
// not finish. It is read from the fleet itself, so it is current evidence.
func (l *occurrenceLedger) localRead(now time.Time) occurrenceRead {
	read := occurrenceRead{
		Source: occurrenceSource{
			Host:       occurrenceLocalHost,
			InstanceID: l.s.instanceIdentity(),
			State:      contract.CoordinatorSourceFresh,
			ObservedAt: now,
		},
		Current: true,
		Kinds: map[string]bool{
			occurrenceKindApproval: true, occurrenceKindQuestion: true,
			occurrenceKindIntake: true, occurrenceKindPull: true,
		},
	}
	if l.s.fleet == nil {
		read.Source.State = contract.CoordinatorSourceUnavailable
		read.Source.Reason = "this daemon holds no fleet to read"
		read.Current = false
		return read
	}
	// A daemon with no factory cannot read a factory ask, so it must not claim
	// to cover one: an item's decision the source never saw would otherwise
	// read as answered. The key is added here, past the fleet check, so a
	// daemon that cannot read at all covers nothing at all.
	if l.s.factory != nil {
		read.Kinds[occurrenceKindFactory] = true
	}
	instance := read.Source.InstanceID
	for _, st := range l.s.fleet.Snapshot() {
		if st.Pending == nil || st.Pending.ID == "" {
			continue
		}
		projectID := ""
		if id, ok := l.s.fleet.ws.ProjectID(st.Project); ok {
			projectID = id
		}
		read.Asks = append(read.Asks, occurrenceAsk{
			Ref:         contract.NotifyOccurrenceRef{InstanceID: instance, Kind: string(st.Pending.Kind), ID: st.Pending.ID},
			Host:        occurrenceLocalHost,
			ProjectID:   projectID,
			Ask:         occurrencePendingWords(st),
			Thread:      st.ID,
			Destination: "/thread/" + url.PathEscape(occurrenceLocalHost) + "/" + url.PathEscape(st.ID),
			Actions:     occurrencePendingChoices(st),
		})
	}
	for _, p := range l.s.fleet.ws.Pending() {
		if p.ID == "" {
			continue
		}
		projectID := ""
		if id, ok := l.s.fleet.ws.ProjectID(p.Project); ok {
			projectID = id
		}
		read.Asks = append(read.Asks, occurrenceAsk{
			Ref:         contract.NotifyOccurrenceRef{InstanceID: instance, Kind: occurrenceKindIntake, ID: p.ID},
			Host:        occurrenceLocalHost,
			ProjectID:   projectID,
			Ask:         occurrenceIntakeWords(p.Title),
			Destination: "/inbox",
		})
	}
	for _, ask := range l.s.fleet.ws.PullAsks() {
		rec, ok := l.s.fleet.pull(ask.Pull)
		if !ok {
			continue
		}
		projectID := ""
		if id, ok := l.s.fleet.ws.ProjectID(rec.ProjectRoot); ok {
			projectID = id
		}
		read.Asks = append(read.Asks, occurrenceAsk{
			Ref:         contract.NotifyOccurrenceRef{InstanceID: instance, Kind: occurrenceKindPull, ID: ask.Pull},
			Host:        occurrenceLocalHost,
			ProjectID:   projectID,
			Ask:         coordinatorPullAskText(rec, ask),
			Destination: "/pulls",
		})
	}
	// A factory work item stopped on a decision is one of the things that need
	// the person, so it is one occurrence, keyed by the decision's own ID: a
	// new decision on the same item is a new ask.
	if l.s.factory != nil {
		for _, item := range l.s.factory.List() {
			if item.Decision == nil || item.Decision.ID == "" {
				continue
			}
			// An item that finished is not waiting for anything: its last
			// decision is history, and delivering it would ask for an answer
			// nobody can give — and one that could never resolve, because the
			// item stays in List() for good.
			//
			// These are the item's own terminal states, checked against the
			// states the writers journal: "closed" (factory_controller.go, the
			// ordinary close and the stop pass promoting a stopped item) and
			// "discarded" (factory_discard.go). "complete" is not one of them,
			// although it reads like one: it is a completion-batch state and a
			// completion record's status, and factoryApplyCompletion changes
			// neither State nor any effect.
			switch item.State {
			case "closed", "discarded", "stopped":
				continue
			}
			projectID := ""
			if id, ok := l.s.fleet.ws.ProjectID(item.ProjectRoot); ok {
				projectID = id
			}
			read.Asks = append(read.Asks, occurrenceAsk{
				Ref:         contract.NotifyOccurrenceRef{InstanceID: instance, Kind: occurrenceKindFactory, ID: item.Decision.ID},
				Host:        occurrenceLocalHost,
				ProjectID:   projectID,
				Ask:         occurrenceFactoryWords(item),
				Thread:      item.ID,
				Destination: factoryFloorLink(occurrenceLocalHost, item.ID),
			})
		}
	}
	// A hold asks for itself: an end time that passed asks its owner, and a
	// take over or a release by someone else tells the previous owner for a
	// day (design D12, D13). Each ask is keyed by the hold's id.
	if l.s.factory != nil {
		for _, item := range l.s.factory.List() {
			projectID := ""
			if id, ok := l.s.fleet.ws.ProjectID(item.ProjectRoot); ok {
				projectID = id
			}
			add := func(id, ask string) {
				read.Asks = append(read.Asks, occurrenceAsk{
					Ref:         contract.NotifyOccurrenceRef{InstanceID: instance, Kind: occurrenceKindFactory, ID: id},
					Host:        occurrenceLocalHost,
					ProjectID:   projectID,
					Ask:         occurrenceClip(ask, occurrenceAskMax),
					Thread:      item.ID,
					Destination: factoryFloorLink(occurrenceLocalHost, item.ID),
				})
			}
			if h := item.Hold; h != nil && h.AskedAt != nil && !h.AskedAt.IsZero() {
				add(fmt.Sprintf("%s:%d", h.ID, h.AskedAt.UnixNano()), factoryHoldOverdueWords(item, h))
			}
			var taken *FactoryEvent
			var released *FactoryEvent
			for n := len(item.History) - 1; n >= 0; n-- {
				ev := item.History[n]
				switch ev.Kind {
				case "hold_taken_over":
					if taken == nil && now.Sub(ev.At) <= 24*time.Hour {
						copy := ev
						taken = &copy
					}
				case "hold_released":
					if released == nil && now.Sub(ev.At) <= 24*time.Hour {
						copy := ev
						released = &copy
					}
				}
				if taken != nil && released != nil {
					break
				}
			}
			title := strings.TrimSpace(item.Title)
			if title == "" {
				title = "this item"
			}
			if taken != nil {
				add(factoryHoldEventID(item.ID, *taken), title+": "+taken.Message)
			}
			if released != nil && !strings.HasPrefix(released.Message, "released the hold held by ") {
				add(factoryHoldEventID(item.ID, *released), title+": "+released.Message)
			}
		}
	}
	// A question Marshal raises is one occurrence of its own, keyed by the
	// decision's own id, linking to the page where the card sits (D25). A settled
	// decision is no longer open, so it leaves the read and the ledger suppresses
	// an undelivered one by its own rule. A question whose every item already
	// carries a factory ask in this same read is the ask the ledger is already
	// telling the person about, and is not sent a second time.
	if store, err := l.s.marshalWatchAvailable(); err == nil {
		// The key is added where the store is readable, so a daemon that keeps no
		// watch covers no question of Marshal's.
		read.Kinds[occurrenceKindMarshal] = true
		asked := make(map[string]bool)
		for _, ask := range read.Asks {
			if ask.Ref.Kind == occurrenceKindFactory && ask.Thread != "" {
				asked[ask.Thread] = true
			}
		}
		for _, decision := range store.OpenDecisions() {
			if marshalDecisionAlreadyAsked(decision, asked) {
				continue
			}
			read.Asks = append(read.Asks, occurrenceAsk{
				Ref:         contract.NotifyOccurrenceRef{InstanceID: instance, Kind: occurrenceKindMarshal, ID: decision.ID},
				Host:        occurrenceLocalHost,
				Ask:         decision.Question,
				Destination: "/marshal",
			})
		}
		// The host's factory machinery stopping — the scheduler stopped, or a
		// pass stuck past its bound — is one ask on Marshal's own page too
		// (D25), one per episode and keyed by the stop's own start, so a
		// recovery and a second stop are two occurrences and a steady stop is
		// one. It leaves the read — and so resolves — when the health read
		// says the factory runs.
		if l.s.factory != nil {
			if reader, ok := any(l.s.factory).(factoryHealthReader); ok {
				if key, words := marshalFactoryStopOccurrence(reader.Health()); words != "" {
					read.Asks = append(read.Asks, occurrenceAsk{
						Ref:         contract.NotifyOccurrenceRef{InstanceID: instance, Kind: occurrenceKindMarshal, ID: key},
						Host:        occurrenceLocalHost,
						Ask:         words,
						Destination: "/marshal",
					})
				}
			}
		}
	}
	return read
}

// marshalFactoryStopOccurrence words the factory's machinery stopping as one
// Marshal ask on the ledger (D25), and keys it by the stop's own start: the
// last error a failed pass recorded — the last good pass when it never
// reported — for a scheduler that stopped, and the stuck pass's own start for
// a pass that has not returned. Empty words mean the factory runs, and the
// read carries no such ask.
func marshalFactoryStopOccurrence(health contract.FactoryHealth) (string, string) {
	switch health.Scheduler {
	case factorySchedulerStopped:
		at := health.LastErrorAt
		if at.IsZero() {
			at = health.LastPassAt
		}
		return "factory-stopped-" + occurrenceEpisodeKey(at),
			"The factory's scheduler has stopped; nothing moves until the daemon restarts"
	case factorySchedulerStuck:
		at := time.Time{}
		if health.PassStartedAt != nil {
			at = *health.PassStartedAt
		}
		words := "A factory pass is stuck"
		if work := strings.TrimSpace(health.PassWork); work != "" {
			words += " (" + work + ")"
		}
		return "factory-stuck-" + occurrenceEpisodeKey(at), words + ": a person must look"
	}
	return "", ""
}

// occurrenceEpisodeKey is a stop's start in milliseconds, the part of one
// episode's identity that names when it began rather than what it was.
func occurrenceEpisodeKey(at time.Time) string {
	if at.IsZero() {
		return "0"
	}
	return strconv.FormatInt(at.UnixMilli(), 10)
}

// marshalDecisionAlreadyAsked reports whether every item one question rests on
// already carries a factory ask in the same read: the ledger is already telling
// the person about the work the question is about, so the question is not a
// second notification (marshal-always-on D25).
//
// A question that rests on no item is nobody else's ask, and is always sent.
func marshalDecisionAlreadyAsked(decision contract.MarshalDecision, asked map[string]bool) bool {
	if len(decision.Basis) == 0 || len(asked) == 0 {
		return false
	}
	for _, basis := range decision.Basis {
		if !asked[basis.ItemID] {
			return false
		}
	}
	return true
}

// remoteHosts reads every enrolled host's fleet snapshot. A host that is not
// answering contributes a label and no asks.
func (l *occurrenceLedger) remoteHosts(ctx context.Context) []occurrenceRead {
	if l.s == nil {
		return nil
	}
	hosts := l.s.hostsWithIdentities()
	reads := make([]occurrenceRead, 0, len(hosts))
	for _, host := range hosts {
		if host.Name == occurrenceLocalHost {
			continue
		}
		read := occurrenceRead{
			Source: occurrenceSource{
				Host:       host.Name,
				InstanceID: host.InstanceID,
				ObservedAt: l.s.coordinatorNow(),
			},
			Kinds: map[string]bool{occurrenceKindApproval: true, occurrenceKindQuestion: true},
		}
		if host.State != contract.HostLive {
			read.Source.State = contract.CoordinatorSourceUnavailable
			read.Source.Reason = fmt.Sprintf("%s is %s: its last confirmed evidence is all there is",
				host.Name, host.State)
			if host.LastError != "" {
				read.Source.Reason += " (" + host.LastError + ")"
			}
			reads = append(reads, read)
			continue
		}
		reader := l.remoteReader()
		agents, err := reader(ctx, host)
		if err != nil {
			read.Source.State = contract.CoordinatorSourceUnavailable
			read.Source.Reason = host.Name + " did not answer: " + err.Error()
			reads = append(reads, read)
			continue
		}
		read.Source.State = contract.CoordinatorSourceRemote
		read.Source.Reason = "decisions for this host stay on it; this is what its snapshot held when it last answered"
		read.Current = true
		// A host that answers no identity (an older daemon) is unverified, but
		// its asks are still its own: the occurrence names the empty instance,
		// and the host alias is in the record.
		for _, st := range agents {
			if st.Pending == nil || st.Pending.ID == "" {
				continue
			}
			read.Asks = append(read.Asks, occurrenceAsk{
				Ref:         contract.NotifyOccurrenceRef{InstanceID: host.InstanceID, Kind: string(st.Pending.Kind), ID: st.Pending.ID},
				Host:        host.Name,
				Ask:         occurrencePendingWords(st),
				Thread:      st.ID,
				Destination: "/thread/" + url.PathEscape(host.Name) + "/" + url.PathEscape(st.ID),
				Actions:     occurrencePendingChoices(st),
			})
		}
		reads = append(reads, read)
	}
	return reads
}

// dialHostSnapshot asks one host's daemon for its fleet snapshot over the tunnel
// this daemon reaches it on.
func (l *occurrenceLedger) dialHostSnapshot(ctx context.Context, host DaemonHost) ([]contract.AgentStatus, error) {
	if strings.TrimSpace(host.Socket) == "" {
		return nil, errors.New("this daemon keeps no socket this host is reached on")
	}
	ctx, cancel := context.WithTimeout(ctx, hostProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://daemon/api/agents", nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Transport: l.s.hostTransport(host.Socket)}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("it answered %d", resp.StatusCode)
	}
	var agents []contract.AgentStatus
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&agents); err != nil {
		return nil, errors.New("its answer could not be read")
	}
	return agents, nil
}

// occurrenceHostLabel is the name a person reads for the host that owns an ask.
func occurrenceHostLabel(host string) string {
	if strings.TrimSpace(host) == "" {
		return occurrenceLocalHost
	}
	return host
}

// occurrencePendingWords is a parked request in its own words: the command an
// approval is about, or the question that was asked. It never falls back to
// "you have work": an ask the bridge cannot word says what kind it is.
func occurrencePendingWords(st AgentStatus) string {
	fallback := "Approval required"
	if st.Pending.Kind != contract.PendingApproval {
		fallback = "Answer required"
	}
	var params map[string]any
	if len(st.Pending.Params) > 0 && json.Unmarshal(st.Pending.Params, &params) == nil {
		if st.Pending.Kind == contract.PendingApproval {
			for _, key := range []string{"command", "toolName"} {
				if value, ok := params[key].(string); ok && strings.TrimSpace(value) != "" {
					return strings.TrimSpace(value)
				}
			}
		} else if questions, ok := params["questions"].([]any); ok && len(questions) > 0 {
			if first, ok := questions[0].(map[string]any); ok {
				if text, ok := first["question"].(string); ok && strings.TrimSpace(text) != "" {
					return strings.TrimSpace(text)
				}
			}
		}
	}
	label := firstNonEmpty(st.Title, st.Name, st.ID)
	return label + " — " + fallback
}

// occurrencePendingChoices is the labels a notification may offer as buttons
// for a parked request: the one or two choices of a single question that takes
// one answer. It is nil for everything else, an approval included, because the
// bridge is not told whether an approval's rule is "always ask".
func occurrencePendingChoices(st AgentStatus) []string {
	if st.Pending == nil || st.Pending.Kind != contract.PendingQuestion {
		return nil
	}
	var params map[string]any
	if len(st.Pending.Params) == 0 || json.Unmarshal(st.Pending.Params, &params) != nil {
		return nil
	}
	questions, ok := params["questions"].([]any)
	if !ok || len(questions) != 1 {
		return nil
	}
	question, ok := questions[0].(map[string]any)
	if !ok {
		return nil
	}
	if multi, _ := question["multi"].(bool); multi {
		return nil
	}
	raw, ok := question["options"].([]any)
	if !ok || len(raw) < 1 || len(raw) > 2 {
		return nil
	}
	labels := make([]string, 0, len(raw))
	for _, option := range raw {
		var text string
		switch v := option.(type) {
		case string:
			text = v
		case map[string]any:
			if label, ok := v["label"].(string); ok {
				text = label
			} else if value, ok := v["value"].(string); ok {
				text = value
			}
		}
		text = strings.TrimSpace(text)
		if text == "" || utf8.RuneCountInString(text) > 60 {
			return nil
		}
		if slices.Contains(labels, text) {
			return nil
		}
		labels = append(labels, text)
	}
	return labels
}

// occurrenceIntakeWords is a submission's ask in the operator's own words: the
// title the submitting agent gave it.
func occurrenceIntakeWords(title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return "A submission is waiting for confirmation"
	}
	return fmt.Sprintf("Confirm the submission %q", title)
}

// occurrenceFactoryWords is a factory decision as one line a notification
// carries: the item's title and what stopped it.
//
// The ledger clips every ask with occurrenceClip, so this is not clipped here:
// one place bounds the words, and it is the place that stores them.
func occurrenceFactoryWords(i FactoryItem) string {
	kind := ""
	if i.Decision != nil {
		kind = i.Decision.Kind
	}
	words := "Needs you"
	switch kind {
	case "worker_failed":
		words = "The work stopped"
	case "ci_unavailable":
		words = "GitHub can't be reached"
	case "ci_wait":
		words = "The checks are taking a long time"
	case "conflict":
		words = "The pull request changed outside the factory"
	case "ready_refused":
		words = "The pull request could not be marked ready"
	case "readiness_revoked":
		words = "The pull request left ready"
	case "exhausted":
		words = "The repair rounds are used up"
	case "merge_cap":
		words = "The conflict merges are used up"
	case "no_progress":
		words = "The last repair changed nothing"
	case "nothing_to_repair":
		words = "The round has nothing to repair"
	case factoryStalledKind:
		words = "Nothing is moving this item"
	case "recovery":
		// The effect's own failure code refines a recovery stop where the
		// bridge recorded one: a review on an older checkout is replaced by
		// the factory, and a worker outcome it cannot confirm names the step
		// rather than a catch-all recovery (factory stop recovery R3, R4).
		switch factoryStopCause(i) {
		case factoryCauseReviewCheckoutChanged:
			words = "The review was on an older checkout; the Factory is replacing it"
		default:
			// The outcome the bridge cannot confirm — whether the code names
			// it or a legacy decision carries none — names the step and
			// never claims the Factory lost a worker (R3, R4, D4).
			words = "The Factory can't confirm whether " + occurrenceStepWords(i) + " finished"
		}
	case "question":
		words = "The worker has a question"
	case "delivery_decision":
		words = "Choose what happens to the delivery"
	}
	if factoryDecisionIsPublish(i) {
		words = "The Factory couldn’t publish the changes"
	}
	if title := strings.TrimSpace(i.Title); title != "" {
		return title + ": " + words
	}
	return words
}

// occurrenceStepWords names the step one worker effect ran, in the same words
// the Studio and Floor use, for a recovery stop that could not confirm its
// outcome (factory stop recovery R4). An unknown step reads "a step", never
// "the worker".
func occurrenceStepWords(i FactoryItem) string {
	last := factoryLastNonParkEffect(i)
	if last == nil {
		return "a step"
	}
	switch last.Kind {
	case "publish":
		return "publishing the work"
	case "implement":
		return "the implementation"
	case "resume":
		return "reopening the implementer"
	case "spawn":
		return "starting a worker"
	case "seed":
		return "preparing the checkout"
	case "create_pr":
		return "opening the pull request"
	case "park":
		return "parking the worker"
	case "review":
		return "the review"
	case "describe":
		return "the description"
	case "set_ready":
		return "marking the pull request ready"
	case "set_draft":
		return "returning the pull request to draft"
	case "restack":
		return "moving the work onto its new base"
	case "update":
		return "bringing the work up to date with its target branch"
	case "stack":
		return "making the base"
	}
	return "a step"
}

// occurrenceClip bounds one line of an ask's words: one line, no control
// characters, at most max runes.
func occurrenceClip(s string, max int) string {
	s = boundedDetail(strings.ReplaceAll(s, "\x00", ""))
	runes := []rune(s)
	if len(runes) > max {
		return string(runes[:max]) + "…"
	}
	return s
}

// sortedOccurrenceIDs answers the current occurrence IDs in a stable order, so a
// reconcile plans the same way twice.
func sortedOccurrenceIDs(asks map[string]occurrenceAsk) []string {
	out := make([]string, 0, len(asks))
	for id := range asks {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// wire projects one record for a route.
func (l *occurrenceLedger) wire(rec *occurrenceRecord) contract.NotifyOccurrence {
	out := contract.NotifyOccurrence{
		ID: rec.ID, Ref: rec.ref(), Host: occurrenceHostLabel(rec.Host),
		ProjectID: rec.ProjectID, Ask: rec.Ask, Thread: rec.Thread, URL: rec.URL,
		FirstSeenAt: rec.FirstSeenAt, UpdatedAt: rec.UpdatedAt,
		Resolved: rec.Resolved, ResolvedAt: rec.ResolvedAt,
		Source: rec.Source, SourceObservedAt: rec.SourceObservedAt, SourceReason: rec.SourceReason,
		Targets: []contract.NotifyOccurrenceTarget{},
	}
	for _, t := range rec.Targets {
		out.Targets = append(out.Targets, contract.NotifyOccurrenceTarget{
			Channel: t.Channel, ID: t.ID, Name: t.Name, State: t.State,
			Attempts: t.Attempts, ReceiptAt: t.ReceiptAt, Detail: t.Detail,
		})
	}
	return out
}

// list answers every record the ledger holds, oldest first, and the sources it
// last read. A source that could not be read is listed with its last evidence,
// so the read is never mistaken for an all-clear.
func (l *occurrenceLedger) list() contract.NotifyOccurrenceList {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := contract.NotifyOccurrenceList{
		Occurrences: []contract.NotifyOccurrence{},
		Sources:     []contract.NotifyOccurrenceSource{},
		ObservedAt:  l.s.coordinatorNow().UnixMilli(),
	}
	if err := l.loadLocked(); err != nil {
		out.Partial = true
		return out
	}
	records := make([]*occurrenceRecord, 0, len(l.records))
	for _, rec := range l.records {
		records = append(records, rec)
	}
	sort.SliceStable(records, func(i, j int) bool { return records[i].FirstSeenAt < records[j].FirstSeenAt })
	for _, rec := range records {
		out.Occurrences = append(out.Occurrences, l.wire(rec))
	}
	hosts := make([]string, 0, len(l.sources))
	for host := range l.sources {
		hosts = append(hosts, host)
	}
	sort.Strings(hosts)
	for _, host := range hosts {
		src := l.sources[host]
		out.Sources = append(out.Sources, contract.NotifyOccurrenceSource{
			Host: occurrenceHostLabel(src.Host), InstanceID: src.InstanceID, State: src.State,
			ObservedAt: src.ObservedAt.UnixMilli(), Reason: src.Reason,
		})
		if src.State != contract.CoordinatorSourceFresh && src.State != contract.CoordinatorSourceRemote {
			out.Partial = true
		}
	}
	if len(l.sources) == 0 {
		// Nothing was read, so nothing is clear.
		out.Partial = true
	}
	return out
}

// occurrence answers one record by ID. A record the ledger no longer holds is
// reported as absent, so a link says the answer is gone rather than reading it
// as pending.
func (l *occurrenceLedger) occurrence(id string) (contract.NotifyOccurrence, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.loadLocked(); err != nil {
		return contract.NotifyOccurrence{}, false
	}
	rec, ok := l.records[id]
	if !ok {
		return contract.NotifyOccurrence{}, false
	}
	return l.wire(rec), true
}

// occurrencesGet answers GET /api/notifications/occurrences: every occurrence
// this daemon tracks, and how fresh each source is.
func (s *Server) occurrencesGet(w http.ResponseWriter, r *http.Request) {
	if !s.occurrenceEnabled() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "this daemon keeps no occurrence ledger"})
		return
	}
	writeJSON(w, http.StatusOK, s.occurrences.list())
}

// occurrenceGet answers GET /api/notifications/occurrences/{id}: one occurrence,
// as its delivery stands now. It is what a notification's link rechecks after
// sign-in: resolved is an answered ask, and an unavailable source is labelled as
// such rather than read as an all-clear.
func (s *Server) occurrenceGet(w http.ResponseWriter, r *http.Request) {
	if !s.occurrenceEnabled() {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "this daemon keeps no occurrence ledger"})
		return
	}
	rec, ok := s.occurrences.occurrence(r.PathValue("id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no such occurrence"})
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

// occurrenceReceiptDetail words a failed webhook delivery for the ledger: the
// receiver's status code or the transport's silence, never its body.
func occurrenceReceiptDetail(err error) (contract.NotifyDeliveryState, string) {
	var answered notifyStatus
	switch {
	case errors.As(err, &answered):
		return contract.NotifyDeliveryFailed, fmt.Sprintf("the receiver answered %d", answered.code)
	case errors.Is(err, context.DeadlineExceeded):
		return contract.NotifyDeliveryUnconfirmed, "the receiver did not answer in time, so it may have received it"
	default:
		return contract.NotifyDeliveryUnconfirmed, "the receiver could not be reached, so it may have received it"
	}
}
