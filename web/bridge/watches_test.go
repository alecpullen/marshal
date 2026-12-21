package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClassifyWatchEvent(t *testing.T) {
	params := json.RawMessage(`{"sessionId":"s-1","update":{"kind":"watch","event":{"watchId":"w1","state":"fired"}}}`)
	d, ok := classifyNotification("session/update", params)
	if !ok || d.Kind != "watch" || !strings.Contains(string(d.Watch), `"watchId":"w1"`) {
		t.Fatalf("delta = %+v ok=%v", d, ok)
	}
	if _, ok := classifyNotification("session/update",
		json.RawMessage(`{"sessionId":"s-1","update":{"kind":"watch"}}`)); ok {
		t.Fatal("a watch update with no event was classified")
	}
}

func TestWatchesListMergesStudioAndAgents(t *testing.T) {
	ctl := newFakeAgent()
	f := ctlFleet(t, ctl)
	var mu sync.Mutex
	byRoot := map[string]*fakeAgent{}
	n := 0
	// A plain local agent runs on its project's child (P4 D10 decision 2), so
	// the fake that answers an agent is that child — one per project root.
	f.newProjectChild = func(root, socket string) (*Child, error) {
		fa := newFakeAgent()
		mu.Lock()
		n++
		if n == 2 {
			fa.caps = map[string]any{} // an agent with no watchAccess
		}
		byRoot[filepath.Clean(root)] = fa
		mu.Unlock()
		return &Child{Transport: fa}, nil
	}
	// agentOf resolves an agent to the child its runtime runs on.
	agentOf := func(t *testing.T, id string) *fakeAgent {
		t.Helper()
		a, ok := f.ws.Agent(id)
		if !ok {
			t.Fatalf("agent %s is not recorded", id)
		}
		mu.Lock()
		defer mu.Unlock()
		return byRoot[filepath.Clean(a.Project)]
	}
	ctl.results["session/watch_list"] = map[string]any{"watches": []map[string]any{{"id": "w1", "name": "disk"}}}
	withWatch, err := f.Spawn(t.Context(), t.TempDir(), SpawnOptions{})
	if err != nil {
		t.Fatal(err)
	}
	withoutCap, err := f.Spawn(t.Context(), t.TempDir(), SpawnOptions{})
	if err != nil {
		t.Fatal(err)
	}
	agentOf(t, withWatch).results["session/watch_list"] = map[string]any{"watches": []map[string]any{{"id": "w9", "name": "ci"}}}
	agentOf(t, withoutCap).results["session/watch_list"] = map[string]any{"watches": []map[string]any{{"id": "w5", "name": "never"}}}

	rec := doReq(t, NewServer(f), http.MethodGet, "/api/watches", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	var got []map[string]any
	decodeBody(t, rec, &got)
	owners := map[string]string{}
	for _, w := range got {
		owners[w["id"].(string)] = w["agentId"].(string)
	}
	if len(got) != 2 || owners["w1"] != "studio" || owners["w9"] != withWatch {
		t.Fatalf("merged list = %s", rec.Body.String())
	}
	if n := len(agentOf(t, withoutCap).calls("session/watch_list")); n != 0 {
		t.Fatal("an agent without watchAccess was asked for its watches")
	}
}

func TestWatchesListToleratesAnUnsupportedControlAgent(t *testing.T) {
	ctl := newFakeAgent()
	ctl.handler = func(m string, _ json.RawMessage) (any, *rpcError, bool) {
		if m == "session/watch_list" {
			return nil, &rpcError{Code: -32601, Message: "method not found"}, true
		}
		return nil, nil, false
	}
	f := ctlFleet(t, ctl)
	rec := doReq(t, NewServer(f), http.MethodGet, "/api/watches", nil, nil)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("response = %d %s", rec.Code, rec.Body.String())
	}
}

func TestWatchesStartAndStopProxy(t *testing.T) {
	ctl := newFakeAgent()
	f := ctlFleet(t, ctl)
	ctl.results["session/watch_start"] = map[string]any{"id": "w1", "name": "disk"}
	s := NewServer(f)

	rec := doReq(t, s, http.MethodPost, "/api/watches", map[string]any{
		"spec": map[string]any{"name": "disk", "kind": "command", "command": "df"},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start = %d %s", rec.Code, rec.Body.String())
	}
	var res map[string]any
	decodeBody(t, rec, &res)
	if res["id"] != "w1" || res["agentId"] != "studio" {
		t.Fatalf("start result = %v", res)
	}
	got := ctl.calls("session/watch_start")
	if len(got) != 1 || !strings.Contains(got[0], `"sessionId":"s-1"`) || !strings.Contains(got[0], `"command":"df"`) {
		t.Fatalf("watch_start = %v", got)
	}
	if rec := doReq(t, s, http.MethodDelete, "/api/watches/studio/w1", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("stop = %d %s", rec.Code, rec.Body.String())
	}
	if got := ctl.calls("session/watch_stop"); len(got) != 1 || !strings.Contains(got[0], `"id":"w1"`) {
		t.Fatalf("watch_stop = %v", got)
	}
	events := auditTail(t, f)
	if findEvent(events, AuditWatchStarted) == nil || findEvent(events, AuditWatchStopped) == nil {
		t.Fatalf("watch lifecycle not audited: %+v", events)
	}
	if rec := doReq(t, s, http.MethodPost, "/api/watches", map[string]any{}, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("start without spec = %d", rec.Code)
	}
}

func TestWatchesStartOnAnAgentRoutesToItsSession(t *testing.T) {
	f, _, agentOf := agentFleet(t)
	id, err := f.Spawn(t.Context(), t.TempDir(), SpawnOptions{})
	if err != nil {
		t.Fatal(err)
	}
	agentOf(id).results["session/watch_start"] = map[string]any{"id": "w3"}
	s := NewServer(f)
	rec := doReq(t, s, http.MethodPost, "/api/watches", map[string]any{
		"agentId": id, "spec": map[string]any{"name": "x"},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start = %d %s", rec.Code, rec.Body.String())
	}
	if got := agentOf(id).calls("session/watch_start"); len(got) != 1 || !strings.Contains(got[0], `"sessionId":"s-1"`) {
		t.Fatalf("agent watch_start = %v", got)
	}
	if rec := doReq(t, s, http.MethodDelete, "/api/watches/"+id+"/w3", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("stop = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(t, s, http.MethodDelete, "/api/watches/nope/w3", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("stop on an unknown agent = %d", rec.Code)
	}
}

func TestWatchesRerouteIsAllowedOnlyOnStudioWatches(t *testing.T) {
	f, _, _ := agentFleet(t)
	id, _ := f.Spawn(t.Context(), t.TempDir(), SpawnOptions{})
	rec := doReq(t, NewServer(f), http.MethodPost, "/api/watches", map[string]any{
		"agentId": id, "spec": map[string]any{"name": "x"},
		"onTrip": map[string]any{"reroute": map[string]any{"role": "implementer", "preset": "fast"}},
	}, nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Studio") {
		t.Fatalf("response = %d %s", rec.Code, rec.Body.String())
	}
}

// routingHarness is a control agent whose config behaves like the engine's
// routing section: set_routing stores what it is given.
type routingHarness struct {
	t   *testing.T
	f   *Fleet
	s   *Server
	ctl *fakeAgent
	mu  sync.Mutex
	// models is the stored routing, slot -> "<provider>/<model>".
	models map[string]string
	// providers is the configured provider set config/get reports.
	providers map[string]any
}

func newRoutingHarness(t *testing.T) *routingHarness {
	t.Helper()
	ctl := newFakeAgent()
	f := ctlFleet(t, ctl)
	h := &routingHarness{
		t: t, f: f, ctl: ctl, s: NewServer(f),
		models: map[string]string{"default": "test/slow", "fast": "test/slow", "reviewer": "test/slow"},
		providers: map[string]any{
			"test": map[string]any{"type": "openai_compatible", "hasKey": true},
		},
	}
	ctl.results["session/watch_start"] = map[string]any{"id": "w1", "name": "disk"}
	ctl.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		h.mu.Lock()
		defer h.mu.Unlock()
		switch method {
		case "config/get":
			return map[string]any{
				"providers": h.providers,
				"models":    h.models,
				"budgets":   Budgets{},
			}, nil, true
		case "config/set_routing":
			var p struct {
				Default  *string `json:"default"`
				Fast     *string `json:"fast"`
				Reviewer *string `json:"reviewer"`
			}
			_ = json.Unmarshal(params, &p)
			for slot, v := range map[string]*string{"default": p.Default, "fast": p.Fast, "reviewer": p.Reviewer} {
				if v != nil {
					h.models[slot] = *v
				}
			}
			return map[string]any{}, nil, true
		}
		return nil, nil, false
	}
	return h
}

func (h *routingHarness) slot(name string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.models[name]
}

func (h *routingHarness) startRerouteWatch() {
	h.t.Helper()
	rec := doReq(h.t, h.s, http.MethodPost, "/api/watches", map[string]any{
		"spec":   map[string]any{"name": "disk"},
		"onTrip": map[string]any{"reroute": map[string]any{"slot": "fast", "model": "test/fast"}},
	}, nil)
	if rec.Code != http.StatusOK {
		h.t.Fatalf("start = %d %s", rec.Code, rec.Body.String())
	}
}

func (h *routingHarness) fire(state string) {
	h.ctl.notify("session/update", map[string]any{"sessionId": "s-1", "update": map[string]any{
		"kind": "watch", "event": map[string]any{"watchId": "w1", "name": "disk", "state": state},
	}})
}

func rerouteDeltas(f *Fleet) []rerouteDelta {
	var out []rerouteDelta
	for _, e := range f.fleetLog.Tail(fleetStreamKey) {
		var d rerouteDelta
		if json.Unmarshal(e.Data, &d) == nil && d.Kind == "reroute" {
			out = append(out, d)
		}
	}
	return out
}

func TestRerouteAppliesOnFireAndUndoRestores(t *testing.T) {
	h := newRoutingHarness(t)
	h.startRerouteWatch()
	if _, ok := h.f.ws.WatchRule("w1"); !ok {
		t.Fatal("the reroute rule was not stored")
	}

	h.fire("watching")
	time.Sleep(50 * time.Millisecond)
	if h.slot("fast") != "test/slow" {
		t.Fatal("a watch that has not fired rerouted anyway")
	}

	h.fire("fired")
	waitFor(t, 5*time.Second, "reroute applied", func() bool { return h.slot("fast") == "test/fast" })
	if h.slot("reviewer") != "test/slow" {
		t.Fatal("a reroute disturbed another slot")
	}
	var deltas []rerouteDelta
	waitFor(t, 5*time.Second, "reroute delta", func() bool {
		deltas = rerouteDeltas(h.f)
		return len(deltas) == 1
	})
	d := deltas[0]
	if d.Slot != "fast" || d.Watch != "disk" || d.From != "test/slow" || d.To != "test/fast" || d.ID == "" || d.At == 0 {
		t.Fatalf("delta = %+v", d)
	}
	e := findEvent(auditTail(t, h.f), AuditModelsChanged)
	if e == nil || e.Reason != "watch:disk" {
		t.Fatalf("reroute not audited with its reason: %+v", e)
	}
	if rule, ok := h.f.ws.WatchRule("w1"); ok && rule.Reroute != nil {
		t.Fatal("the reroute outlived its firing")
	}
	// The watch event itself reaches the fleet stream, tagged studio.
	var sawWatch bool
	for _, ev := range h.f.fleetLog.Tail(fleetStreamKey) {
		var fd fleetDelta
		if json.Unmarshal(ev.Data, &fd) == nil && fd.Kind == "watch" && fd.AgentID == "studio" && fd.SessionID == "studio" {
			sawWatch = true
		}
	}
	if !sawWatch {
		t.Fatal("no studio watch delta on the fleet stream")
	}

	// A repeated fired event must not reroute again.
	h.fire("fired")
	time.Sleep(50 * time.Millisecond)
	if n := len(h.ctl.calls("config/set_routing")); n != 1 {
		t.Fatalf("set_routing sent %d times, want 1", n)
	}

	rec := doReq(t, h.s, http.MethodPost, "/api/reroutes/"+d.ID+"/undo", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("undo = %d %s", rec.Code, rec.Body.String())
	}
	if h.slot("fast") != "test/slow" {
		t.Fatalf("undo left %s", h.slot("fast"))
	}
	if rec := doReq(t, h.s, http.MethodPost, "/api/reroutes/"+d.ID+"/undo", nil, nil); rec.Code != http.StatusConflict {
		t.Fatalf("second undo = %d, want 409", rec.Code)
	}
	if rec := doReq(t, h.s, http.MethodPost, "/api/reroutes/nope/undo", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown undo = %d, want 404", rec.Code)
	}
}

func TestWatchesListCarriesTheRerouteItsUndoNeeds(t *testing.T) {
	h := newRoutingHarness(t)
	h.ctl.results["session/watch_list"] = map[string]any{"watches": []map[string]any{
		{"id": "w1", "name": "disk", "state": "fired"},
	}}
	h.startRerouteWatch()
	// A watch that has not tripped has nothing to undo.
	if _, ok := listedWatch(t, h.s, "w1")["lastReroute"]; ok {
		t.Fatal("a watch that has not tripped carries a reroute")
	}

	h.fire("fired")
	waitFor(t, 5*time.Second, "reroute applied", func() bool { return len(rerouteDeltas(h.f)) == 1 })
	want := rerouteDeltas(h.f)[0].ID

	var last struct {
		ID string `json:"id"`
		At int64  `json:"at"`
	}
	row := listedWatch(t, h.s, "w1")
	if err := json.Unmarshal(row["lastReroute"], &last); err != nil {
		t.Fatalf("lastReroute = %s: %v", row["lastReroute"], err)
	}
	if last.ID != want || last.At == 0 {
		t.Fatalf("lastReroute = %+v, want the trip record %s", last, want)
	}
	// The row's id is the one the undo route takes.
	if rec := doReq(t, h.s, http.MethodPost, "/api/reroutes/"+last.ID+"/undo", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("undo = %d %s", rec.Code, rec.Body.String())
	}
	// An undone reroute is not offered again: the route would refuse it.
	if row := listedWatch(t, h.s, "w1"); row["lastReroute"] != nil {
		t.Fatalf("an undone reroute is still on the row: %v", row)
	}
}

func TestRerouteUndoRefusesToOverwriteALaterEdit(t *testing.T) {
	h := newRoutingHarness(t)
	h.startRerouteWatch()
	h.fire("fired")
	waitFor(t, 5*time.Second, "reroute applied", func() bool { return len(rerouteDeltas(h.f)) == 1 })
	id := rerouteDeltas(h.f)[0].ID

	h.mu.Lock()
	h.models["fast"] = "test/someone-elses-choice"
	h.mu.Unlock()

	rec := doReq(t, h.s, http.MethodPost, "/api/reroutes/"+id+"/undo", nil, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("undo = %d %s, want 409", rec.Code, rec.Body.String())
	}
	if h.slot("fast") != "test/someone-elses-choice" {
		t.Fatal("undo overwrote a later edit")
	}
}

func TestRerouteRuleIsValidatedAtCreation(t *testing.T) {
	h := newRoutingHarness(t)
	for name, rule := range map[string]map[string]any{
		"unknown provider": {"slot": "fast", "model": "ghost/model"},
		"unknown slot":     {"slot": "wizard", "model": "test/fast"},
		"missing slot":     {"model": "test/fast"},
		"missing model":    {"slot": "fast"},
		"uncanonical":      {"slot": "fast", "model": "noslash"},
	} {
		rec := doReq(t, h.s, http.MethodPost, "/api/watches", map[string]any{
			"spec": map[string]any{"name": "x"}, "onTrip": map[string]any{"reroute": rule},
		}, nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400 (%s)", name, rec.Code, rec.Body.String())
		}
	}
	if n := len(h.ctl.calls("session/watch_start")); n != 0 {
		t.Fatalf("an invalid rule still started a watch")
	}
}

func TestStoppingAWatchDropsItsRule(t *testing.T) {
	h := newRoutingHarness(t)
	h.startRerouteWatch()
	if rec := doReq(t, h.s, http.MethodDelete, "/api/watches/studio/w1", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("stop = %d", rec.Code)
	}
	if _, ok := h.f.ws.WatchRule("w1"); ok {
		t.Fatal("a stopped watch kept its reroute rule")
	}
}

func TestWorkspaceV7MigratesAndKeepsWatchRules(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fleet.json")
	v7 := `{"version":7,"projects":["/p"],"agents":[{"id":"a1","project":"/p","ownerId":"local","origin":"ui"}]}`
	if err := os.WriteFile(path, []byte(v7), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := NewWorkspace(path)
	if backup, err := ws.Load(); err != nil || backup != "" {
		t.Fatalf("a v7 file was quarantined: %q, %v", backup, err)
	}
	if _, ok := ws.Agent("a1"); !ok {
		t.Fatal("v7 agent lost in migration")
	}
	rule := WatchRule{Reroute: &RerouteRule{Slot: "fast", Model: "test/fast"}}
	if err := ws.PutWatchRule("w1", rule); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	var onDisk struct {
		Version    int                  `json:"version"`
		WatchRules map[string]WatchRule `json:"watchRules"`
	}
	if err := json.Unmarshal(data, &onDisk); err != nil || onDisk.Version != workspaceVersion {
		t.Fatalf("on disk: version %d, %v", onDisk.Version, err)
	}
	reloaded := NewWorkspace(path)
	if _, err := reloaded.Load(); err != nil {
		t.Fatal(err)
	}
	got, ok := reloaded.WatchRule("w1")
	if !ok || got.Reroute == nil || got.Reroute.Model != "test/fast" || got.Reroute.Slot != "fast" {
		t.Fatalf("rule after reload = %+v ok=%v", got, ok)
	}
	if err := reloaded.DeleteWatchRule("w1"); err != nil {
		t.Fatal(err)
	}
	if err := reloaded.DeleteWatchRule("never-existed"); err != nil {
		t.Fatalf("deleting an absent rule: %v", err)
	}
	if _, ok := reloaded.WatchRule("w1"); ok {
		t.Fatal("rule survived deletion")
	}
}

// listedWatch fetches GET /api/watches and returns the row with the id.
func listedWatch(t *testing.T, s *Server, id string) map[string]json.RawMessage {
	t.Helper()
	var rows []map[string]json.RawMessage
	decodeBody(t, doReq(t, s, http.MethodGet, "/api/watches", nil, nil), &rows)
	for _, r := range rows {
		if string(r["id"]) == `"`+id+`"` {
			return r
		}
	}
	t.Fatalf("watch %s not listed: %v", id, rows)
	return nil
}

func TestApplyRerouteConcurrentFireRunsOnce(t *testing.T) {
	h := newRoutingHarness(t)
	h.startRerouteWatch()

	const fires = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < fires; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			h.f.applyReroute("w1", "disk", RerouteRule{Slot: "fast", Model: "test/fast"})
		}()
	}
	close(start)
	wg.Wait()

	if n := len(h.ctl.calls("config/set_routing")); n != 1 {
		t.Fatalf("set_routing sent %d times, want 1", n)
	}
	if n := len(rerouteDeltas(h.f)); n != 1 {
		t.Fatalf("recorded %d reroutes, want 1", n)
	}
}

func TestRestoreWatchRerouteDoesNotResurrectDeletedRule(t *testing.T) {
	h := newRoutingHarness(t)
	h.startRerouteWatch()
	claimed, ok, err := h.f.ws.SpendWatchReroute("w1")
	if err != nil || !ok {
		t.Fatalf("SpendWatchReroute = ok %v, err %v", ok, err)
	}
	if err := h.f.ws.DeleteWatchRule("w1"); err != nil {
		t.Fatal(err)
	}
	if err := h.f.ws.RestoreWatchReroute("w1", claimed); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.f.ws.WatchRule("w1"); ok {
		t.Fatal("RestoreWatchReroute resurrected a deleted watch rule")
	}
}

func TestRerouteSlotCancelsOnFleetClose(t *testing.T) {
	h := newRoutingHarness(t)
	h.startRerouteWatch()

	blocked := make(chan struct{})
	release := make(chan struct{})
	h.mu.Lock()
	h.ctl.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "config/get" {
			close(blocked)
			<-release
		}
		return nil, nil, false
	}
	h.mu.Unlock()

	errs := make(chan error, 1)
	go func() {
		errs <- h.f.rerouteSlot("w1", "disk", RerouteRule{Slot: "fast", Model: "test/fast"})
	}()
	select {
	case <-blocked:
	case <-time.After(2 * time.Second):
		t.Fatal("rerouteSlot never sent config/get")
	}

	closed := make(chan struct{})
	go func() {
		h.f.Close()
		close(closed)
	}()
	select {
	case err := <-errs:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("rerouteSlot err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("rerouteSlot did not cancel on fleet close")
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("fleet close did not finish")
	}
}

func TestWatchesListMergesTheStoredTripActions(t *testing.T) {
	h := newRoutingHarness(t)
	h.ctl.results["session/watch_list"] = map[string]any{"watches": []map[string]any{
		{"id": "w1", "name": "disk", "state": "watching"},
		{"id": "w9", "name": "other", "state": "watching"},
	}}
	rec := doReq(t, h.s, http.MethodPost, "/api/watches", map[string]any{
		"spec":   map[string]any{"name": "disk", "notify": false, "resume": true},
		"onTrip": map[string]any{"reroute": map[string]any{"slot": "fast", "model": "test/fast"}},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start = %d %s", rec.Code, rec.Body.String())
	}

	row := listedWatch(t, h.s, "w1")
	if string(row["notify"]) != "false" || string(row["resume"]) != "true" {
		t.Fatalf("notify/resume = %s/%s", row["notify"], row["resume"])
	}
	var onTrip struct {
		Notify  bool         `json:"notify"`
		Resume  bool         `json:"resume"`
		Reroute *RerouteRule `json:"reroute"`
	}
	if err := json.Unmarshal(row["onTrip"], &onTrip); err != nil {
		t.Fatal(err)
	}
	if onTrip.Notify || !onTrip.Resume || onTrip.Reroute == nil ||
		onTrip.Reroute.Slot != "fast" || onTrip.Reroute.Model != "test/fast" {
		t.Fatalf("onTrip = %s", row["onTrip"])
	}
	// A watch the bridge never stored a rule for is left as the engine sent it.
	other := listedWatch(t, h.s, "w9")
	if _, ok := other["onTrip"]; ok {
		t.Fatalf("an unknown watch gained onTrip: %v", other)
	}

	// Once the reroute has fired, notify and resume stay listed; the spent
	// reroute does not.
	h.fire("fired")
	waitFor(t, 5*time.Second, "reroute applied", func() bool { return h.slot("fast") == "test/fast" })
	row = listedWatch(t, h.s, "w1")
	if string(row["resume"]) != "true" || strings.Contains(string(row["onTrip"]), "reroute") {
		t.Fatalf("after firing: %v", row)
	}
}

func TestWatchesListDefaultsNotifyToTrue(t *testing.T) {
	h := newRoutingHarness(t)
	h.ctl.results["session/watch_list"] = map[string]any{"watches": []map[string]any{{"id": "w1", "name": "disk"}}}
	if rec := doReq(t, h.s, http.MethodPost, "/api/watches", map[string]any{"spec": map[string]any{"name": "disk"}}, nil); rec.Code != http.StatusOK {
		t.Fatalf("start = %d", rec.Code)
	}
	row := listedWatch(t, h.s, "w1")
	if string(row["notify"]) != "true" || string(row["resume"]) != "false" {
		t.Fatalf("notify/resume = %s/%s", row["notify"], row["resume"])
	}
}
