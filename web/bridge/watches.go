package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

// studioOwner owns watches started on the control agent, and tags their
// fleet deltas where an agent id would otherwise go.
const studioOwner = "studio"

// watchListTimeout bounds each source of GET /api/watches, so one slow
// agent cannot hold the whole page.
const watchListTimeout = 3 * time.Second

// ErrUnknownReroute is returned for a reroute id the bridge does not hold.
var ErrUnknownReroute = errors.New("bridge: unknown reroute")

// errRerouteConflict is returned when a reroute cannot be undone cleanly:
// it was already undone, or the binding changed since.
var errRerouteConflict = errors.New("bridge: reroute cannot be undone")

// Reroute records one automatic rebinding so it can be undone. Slot names the
// model slot it switched, and From and To are the model references it held
// before and after: a canonical "<provider>/<model>", or "" for a slot that was
// unset — which the engine reads as falling back to the default slot.
type Reroute struct {
	ID      string    `json:"id"`
	WatchID string    `json:"watchId"`
	Watch   string    `json:"watch"`
	Slot    string    `json:"slot"`
	From    string    `json:"from"`
	To      string    `json:"to"`
	At      time.Time `json:"at"`
	Undone  bool      `json:"undone,omitempty"`
}

// rerouteLog holds reroutes in memory: an undo after a bridge restart is
// not offered, because the binding may have been edited since.
type rerouteLog struct {
	mu   sync.Mutex
	byID map[string]*Reroute
}

func (l *rerouteLog) put(r *Reroute) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byID == nil {
		l.byID = map[string]*Reroute{}
	}
	l.byID[r.ID] = r
}

func (l *rerouteLog) get(id string) (Reroute, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.byID[id]
	if !ok {
		return Reroute{}, false
	}
	return *r, true
}

// claimUndo atomically marks a reroute undone and returns it, so two
// concurrent undos cannot both proceed. releaseUndo reverts the claim when
// the undo then fails.
func (l *rerouteLog) claimUndo(id string) (Reroute, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r, ok := l.byID[id]
	if !ok {
		return Reroute{}, fmt.Errorf("%w: %s", ErrUnknownReroute, id)
	}
	if r.Undone {
		return Reroute{}, fmt.Errorf("%w: already undone", errRerouteConflict)
	}
	r.Undone = true
	return *r, nil
}

func (l *rerouteLog) releaseUndo(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if r := l.byID[id]; r != nil {
		r.Undone = false
	}
}

// lastForWatch returns the most recent reroute a watch made that can still be
// undone, so its list row can offer the undo. An undone reroute is skipped:
// undoing it again would only be refused.
func (l *rerouteLog) lastForWatch(watchID string) (Reroute, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var last Reroute
	found := false
	for _, r := range l.byID {
		if r.WatchID != watchID || r.Undone {
			continue
		}
		if !found || r.At.After(last.At) {
			last, found = *r, true
		}
	}
	return last, found
}

// watchRuleKey is the workspace key for a watch's rule. Watch ids are only
// unique within one owner, so agent watches are namespaced; Studio watches
// keep the bare id.
func watchRuleKey(owner, id string) string {
	if owner == studioOwner {
		return id
	}
	return owner + "/" + id
}

// onControlNotification forwards the control agent's watch events to the
// fleet stream, tagged "studio", and runs a fired watch's reroute rule.
func (f *Fleet) onControlNotification(method string, params json.RawMessage) {
	d, ok := classifyNotification(method, params)
	if !ok || d.Kind != "watch" {
		return
	}
	d.SessionID, d.AgentID = studioOwner, studioOwner
	f.emit(d)
	var ev struct {
		WatchID string `json:"watchId"`
		Name    string `json:"name"`
		State   string `json:"state"`
	}
	if json.Unmarshal(d.Watch, &ev) != nil || ev.State != "fired" || ev.WatchID == "" {
		return
	}
	if rule, ok := f.ws.WatchRule(ev.WatchID); ok && rule.Reroute != nil {
		// Off the read goroutine: applying needs round trips to the same
		// control agent this callback is running on.
		go f.applyReroute(ev.WatchID, ev.Name, *rule.Reroute)
	}
}

// routingSnapshot is the slice of config/get a reroute needs: the flat
// direct-model slots and the providers a model reference must name.
type routingSnapshot struct {
	Providers map[string]struct {
		Type string `json:"type"`
	} `json:"providers"`
	Models struct {
		Default  string `json:"default"`
		Fast     string `json:"fast"`
		Reviewer string `json:"reviewer"`
	} `json:"models"`
}

// slot returns the model reference one slot holds, or "" when it is unset.
func (s routingSnapshot) slot(slot string) string {
	switch slot {
	case rerouteSlotDefault:
		return s.Models.Default
	case rerouteSlotFast:
		return s.Models.Fast
	case rerouteSlotReviewer:
		return s.Models.Reviewer
	default:
		return ""
	}
}

func (f *Fleet) routingSnapshot(ctx context.Context) (routingSnapshot, error) {
	raw, err := f.controlCall(ctx, "config/get", nil, false)
	if err != nil {
		return routingSnapshot{}, err
	}
	var snap routingSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return routingSnapshot{}, fmt.Errorf("decode config/get: %w", err)
	}
	if snap.Providers == nil {
		snap.Providers = map[string]struct {
			Type string `json:"type"`
		}{}
	}
	return snap, nil
}

// setSlot writes one direct-model slot and saves it. Every other slot is left
// alone: config/set_routing patches the slots it is given and keeps the rest,
// so a reroute of one slot never disturbs another.
func (f *Fleet) setSlot(ctx context.Context, slot, model string) error {
	_, err := f.controlCall(ctx, "config/set_routing", map[string]any{slot: model}, false)
	return err
}

// applyReroute switches a model slot after its watch fired, records how to
// undo it, and tells the fleet. It runs at most once per watch: the rule is
// dropped first, so a repeated event cannot reroute twice.
func (f *Fleet) applyReroute(watchID, watchName string, rule RerouteRule) {
	// Claim the reroute atomically: of two concurrent fire events only one
	// sees the rule and reroutes. The rest of the rule is kept, so the watch
	// still lists the notify and resume it was started with.
	claimed, ok, err := f.ws.SpendWatchReroute(watchID)
	if err != nil {
		slog.Default().Warn("webbridge: drop watch rule failed", "watch", watchID, "err", err)
	}
	if !ok {
		return
	}
	if err := f.rerouteSlot(watchID, watchName, claimed); err != nil {
		slog.Default().Warn("webbridge: reroute failed", "watch", watchName, "err", err)
		// The rule was spent but nothing changed: put it back so the watch
		// can still act the next time it fires, and leave a record.
		if perr := f.ws.RestoreWatchReroute(watchID, claimed); perr != nil {
			slog.Default().Warn("webbridge: restore watch rule failed", "watch", watchID, "err", perr)
		}
		f.auditf(AuditEvent{Event: AuditRerouteFailed, OwnerID: DefaultOwnerID,
			Detail: sectionRouting + ":" + claimed.Slot, Reason: "watch:" + watchName})
	}
}

func (f *Fleet) rerouteSlot(watchID, watchName string, rule RerouteRule) error {
	parent, stop := f.autoContext()
	defer stop()
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	f.routingMu.Lock()
	defer f.routingMu.Unlock()
	snap, err := f.routingSnapshot(ctx)
	if err != nil {
		return err
	}
	if _, known := snap.Providers[modelProviderOf(rule.Model)]; !known {
		return fmt.Errorf("unknown provider %q", modelProviderOf(rule.Model))
	}
	from := snap.slot(rule.Slot)
	if err := f.setSlot(ctx, rule.Slot, rule.Model); err != nil {
		return err
	}
	rr := &Reroute{
		ID: newAgentID(), WatchID: watchID, Watch: watchName, Slot: rule.Slot,
		From: from, To: rule.Model, At: f.now(),
	}
	f.reroutes.put(rr)
	f.auditf(AuditEvent{Event: AuditModelsChanged, OwnerID: DefaultOwnerID,
		Detail: sectionRouting + ":" + rule.Slot, Reason: "watch:" + watchName})
	f.emitReroute(rr)
	return nil
}

// modelProviderOf is the provider half of a canonical model reference, or ""
// when the reference is not canonical.
func modelProviderOf(model string) string {
	provider, _, _ := parseBridgeModelRef(model)
	return provider
}

// rerouteDelta is a "reroute" fleet delta. Its fields are flat, as the spec
// lists them, with from and to as model references rather than raw bindings.
type rerouteDelta struct {
	Kind      string `json:"kind"`
	SessionID string `json:"sessionId"`
	AgentID   string `json:"agentId"`
	ID        string `json:"id"`
	WatchID   string `json:"watchId"`
	Watch     string `json:"watch"`
	Slot      string `json:"slot"`
	From      string `json:"from"`
	To        string `json:"to"`
	At        int64  `json:"at"`
}

func (f *Fleet) emitReroute(rr *Reroute) {
	f.emit(rerouteDelta{
		Kind: "reroute", SessionID: studioOwner, AgentID: studioOwner,
		ID: rr.ID, WatchID: rr.WatchID, Watch: rr.Watch, Slot: rr.Slot,
		From: rr.From, To: rr.To, At: rr.At.UnixMilli(),
	})
}

// UndoReroute restores a role's earlier binding. It refuses when the
// binding is no longer the one the reroute set, so an undo never
// overwrites an edit made since.
func (f *Fleet) UndoReroute(ctx context.Context, id string) (Reroute, error) {
	rr, err := f.reroutes.claimUndo(id)
	if err != nil {
		return Reroute{}, err
	}
	f.routingMu.Lock()
	defer f.routingMu.Unlock()
	snap, err := f.routingSnapshot(ctx)
	if err != nil {
		f.reroutes.releaseUndo(id)
		return Reroute{}, err
	}
	// The slot must still hold exactly what the reroute put there: an undo
	// never overwrites an edit made since.
	if snap.slot(rr.Slot) != rr.To {
		f.reroutes.releaseUndo(id)
		return Reroute{}, fmt.Errorf("%w: the %s slot changed since", errRerouteConflict, rr.Slot)
	}
	if err := f.setSlot(ctx, rr.Slot, rr.From); err != nil {
		f.reroutes.releaseUndo(id)
		return Reroute{}, err
	}
	f.auditf(AuditEvent{Event: AuditModelsChanged, OwnerID: DefaultOwnerID,
		Detail: sectionRouting + ":" + rr.Slot, Reason: "undo-watch:" + rr.Watch})
	return rr, nil
}

// watchSource is one place watches live: an agent's session or the
// control session.
type watchSource struct {
	owner string // agent id, or studioOwner
	list  func(ctx context.Context) (json.RawMessage, error)
}

// hasCap reports whether the agent advertised a capability at initialize.
func (rt *agentRuntime) hasCap(name string) bool { return rt.caps[name] }

// watchSources lists every source GET /api/watches should ask: the control
// session, and each running agent that advertises watchAccess.
func (f *Fleet) watchSources() []watchSource {
	srcs := []watchSource{{owner: studioOwner, list: func(ctx context.Context) (json.RawMessage, error) {
		return f.controlCall(ctx, "session/watch_list", nil, true)
	}}}
	f.mu.Lock()
	rts := make([]*agentRuntime, 0, len(f.runtimes))
	for _, rt := range f.runtimes {
		if rt.spawnErr == nil && rt.hasCap("watchAccess") && rt.sessionID != "" {
			rts = append(rts, rt)
		}
	}
	f.mu.Unlock()
	sort.Slice(rts, func(i, j int) bool { return rts[i].id < rts[j].id })
	for _, rt := range rts {
		rt := rt
		srcs = append(srcs, watchSource{owner: rt.id, list: func(ctx context.Context) (json.RawMessage, error) {
			return rt.reg.call(ctx, f.sessionIDFor(rt), "session/watch_list", "watch_list", nil)
		}})
	}
	return srcs
}

// mergeWatchRule adds what the bridge holds about a watch to its list row:
// the trip actions it was started with, and the reroute its last trip made so
// a client can undo it. A watch with no stored rule (one started outside the
// bridge) is left as the engine reported it, apart from that reroute — only a
// Studio watch can reroute, and its id is the engine's.
func (f *Fleet) mergeWatchRule(row map[string]json.RawMessage, owner string) {
	var id string
	if json.Unmarshal(row["id"], &id) != nil || id == "" {
		return
	}
	if rr, ok := f.reroutes.lastForWatch(id); ok {
		row["lastReroute"], _ = json.Marshal(contract.LastReroute{ID: rr.ID, At: rr.At.UnixMilli()})
	}
	rule, ok := f.ws.WatchRule(watchRuleKey(owner, id))
	if !ok {
		return
	}
	notify := rule.Notify == nil || *rule.Notify
	onTrip := map[string]any{"notify": notify, "resume": rule.Resume}
	if rule.Reroute != nil {
		onTrip["reroute"] = rule.Reroute
	}
	row["notify"], _ = json.Marshal(notify)
	row["resume"], _ = json.Marshal(rule.Resume)
	row["onTrip"], _ = json.Marshal(onTrip)
}

// ListWatches merges every source's watches, each tagged with its owner.
// Sources are asked in parallel under a short timeout; one that fails or
// does not support watches contributes nothing rather than failing the
// page.
func (f *Fleet) ListWatches(ctx context.Context) []json.RawMessage {
	srcs := f.watchSources()
	results := make([][]json.RawMessage, len(srcs))
	var wg sync.WaitGroup
	for i, src := range srcs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, watchListTimeout)
			defer cancel()
			raw, err := src.list(cctx)
			if err != nil {
				var un ErrUnsupported
				if !errors.As(err, &un) {
					slog.Default().Debug("webbridge: watch list failed", "owner", src.owner, "err", err)
				}
				return
			}
			var res struct {
				Watches []map[string]json.RawMessage `json:"watches"`
			}
			if json.Unmarshal(raw, &res) != nil {
				return
			}
			owner, _ := json.Marshal(src.owner)
			for _, w := range res.Watches {
				w["agentId"] = owner
				f.mergeWatchRule(w, src.owner)
				if b, err := json.Marshal(w); err == nil {
					results[i] = append(results[i], b)
				}
			}
		}()
	}
	wg.Wait()
	out := make([]json.RawMessage, 0)
	for _, r := range results {
		out = append(out, r...)
	}
	return out
}

func (s *Server) listWatches(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.fleet.ListWatches(r.Context()))
}

// startWatch starts a watch on an agent's session, or on the control
// session when no agent is named. A reroute rule is held by the bridge and
// is allowed only on Studio watches: it rewrites user-global config, which
// no single agent's watch should be able to do.
func (s *Server) startWatch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AgentID string          `json:"agentId"`
		Spec    json.RawMessage `json:"spec"`
		OnTrip  *struct {
			Reroute *RerouteRule `json:"reroute"`
		} `json:"onTrip"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if len(body.Spec) == 0 || string(body.Spec) == "null" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "spec is required"})
		return
	}
	var rule *RerouteRule
	if body.OnTrip != nil && body.OnTrip.Reroute != nil {
		rule = body.OnTrip.Reroute
		if body.AgentID != "" && body.AgentID != studioOwner {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "onTrip.reroute is allowed only on Studio watches"})
			return
		}
		if rule.Slot == "" || rule.Model == "" {
			// A client written before direct models names a role and a preset;
			// it is migrated here, so the rule is refused only when it states
			// neither form.
			normalizeRerouteRule(rule)
		}
		if rule.Slot == "" || rule.Model == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "onTrip.reroute needs a slot and a model"})
			return
		}
		if err := s.fleet.validateReroute(r.Context(), *rule); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}

	owner := body.AgentID
	var raw json.RawMessage
	var err error
	if owner == "" || owner == studioOwner {
		owner = studioOwner
		raw, err = s.fleet.controlCall(r.Context(), "session/watch_start", map[string]any{"spec": body.Spec}, true)
	} else {
		var rt *agentRuntime
		if rt, err = s.fleet.runtimeForAgent(owner); err == nil {
			raw, err = rt.reg.call(r.Context(), s.fleet.sessionIDFor(rt), "session/watch_start", "watch_start",
				map[string]any{"spec": body.Spec})
		}
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	var res map[string]json.RawMessage
	if json.Unmarshal(raw, &res) != nil || res == nil {
		res = map[string]json.RawMessage{}
	}
	var id, name string
	_ = json.Unmarshal(res["id"], &id)
	_ = json.Unmarshal(res["name"], &name)
	if id != "" {
		wr := WatchRule{Reroute: rule}
		var spec struct {
			Notify *bool `json:"notify"`
			Resume bool  `json:"resume"`
		}
		_ = json.Unmarshal(body.Spec, &spec)
		wr.Notify, wr.Resume = spec.Notify, spec.Resume
		if err := s.fleet.ws.PutWatchRule(watchRuleKey(owner, id), wr); err != nil {
			writeErr(w, err)
			return
		}
	}
	s.fleet.auditf(AuditEvent{Event: AuditWatchStarted, OwnerID: DefaultOwnerID,
		AgentID: agentIfOwner(owner), Detail: owner + ":" + id})
	ownerJSON, _ := json.Marshal(owner)
	res["agentId"] = ownerJSON
	writeJSON(w, http.StatusOK, res)
}

// agentIfOwner is the audit AgentID for a watch owner: empty for Studio.
func agentIfOwner(owner string) string {
	if owner == studioOwner {
		return ""
	}
	return owner
}

// validateReroute checks a rule against the stored config so a typo fails at
// creation rather than silently never rerouting. A config the bridge cannot
// read does not block creation.
//
// A rule that still names a role and a preset — a client written before direct
// models — is migrated first, so a mixed-version operator is never refused for
// using the form this version reads on load.
func (f *Fleet) validateReroute(ctx context.Context, rule RerouteRule) error {
	normalizeRerouteRule(&rule)
	switch rule.Slot {
	case rerouteSlotDefault, rerouteSlotFast, rerouteSlotReviewer:
	default:
		return fmt.Errorf("unknown slot %q", rule.Slot)
	}
	if _, _, ok := parseBridgeModelRef(rule.Model); !ok {
		return fmt.Errorf("%q is not a canonical \"<provider>/<model>\" reference", rule.Model)
	}
	snap, err := f.routingSnapshot(ctx)
	if err != nil {
		return nil
	}
	if _, known := snap.Providers[modelProviderOf(rule.Model)]; !known {
		return fmt.Errorf("unknown provider %q", modelProviderOf(rule.Model))
	}
	return nil
}

func (s *Server) stopWatch(w http.ResponseWriter, r *http.Request) {
	owner, id := r.PathValue("owner"), r.PathValue("id")
	var err error
	if owner == studioOwner {
		_, err = s.fleet.controlCall(r.Context(), "session/watch_stop", map[string]any{"id": id}, true)
	} else {
		var rt *agentRuntime
		if rt, err = s.fleet.runtimeForAgent(owner); err == nil {
			_, err = rt.reg.call(r.Context(), s.fleet.sessionIDFor(rt), "session/watch_stop", "watch_stop",
				map[string]any{"id": id})
		}
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	_ = s.fleet.ws.DeleteWatchRule(watchRuleKey(owner, id))
	s.fleet.auditf(AuditEvent{Event: AuditWatchStopped, OwnerID: DefaultOwnerID,
		AgentID: agentIfOwner(owner), Detail: owner + ":" + id})
	writeJSON(w, http.StatusOK, map[string]string{"status": "stopped"})
}

func (s *Server) undoReroute(w http.ResponseWriter, r *http.Request) {
	rr, err := s.fleet.UndoReroute(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rr)
}

func (s *Server) watchRoutes() {
	s.mux.HandleFunc("GET /api/watches", s.listWatches)
	s.mux.HandleFunc("POST /api/watches", s.startWatch)
	s.mux.HandleFunc("DELETE /api/watches/{owner}/{id}", s.stopWatch)
	s.mux.HandleFunc("POST /api/reroutes/{id}/undo", s.undoReroute)
}
