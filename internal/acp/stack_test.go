package acp

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/contextpack"
	"marshal/internal/db"
	"marshal/internal/progress"
	"marshal/internal/pubsub"
	"marshal/internal/tools/registry"
	"marshal/internal/viewmodel"
	"marshal/internal/watch"
)

type stackNotice struct {
	method string
	params SessionUpdateParams
}

func newStackTestManager(t *testing.T) (*TurnManager, *session.State, *[]stackNotice) {
	t.Helper()
	st := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	notices := []stackNotice{}
	m := NewTurnManager(TurnManagerConfig{
		Lookup: func(id string) (*TurnRuntime, bool) { return &TurnRuntime{State: st}, id == "s1" },
		Notify: func(method string, params any) error {
			notices = append(notices, stackNotice{method, params.(SessionUpdateParams)})
			return nil
		},
	})
	return m, st, &notices
}

func takeStack(t *testing.T, m *TurnManager) acpwire.StackSnapshot {
	t.Helper()
	v, err := m.Stack(context.Background(), json.RawMessage(`{"sessionId":"s1"}`))
	if err != nil {
		t.Fatal(err)
	}
	return v.(acpwire.StackSnapshot)
}

func stackPatchFromNotice(t *testing.T, n stackNotice) acpwire.StackPatch {
	t.Helper()
	if n.method != "session/update" {
		t.Fatalf("method = %s", n.method)
	}
	data, err := json.Marshal(n.params)
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope.SessionID != "s1" {
		t.Fatalf("sessionId = %q", envelope.SessionID)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(envelope.Update, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"kind", "rev", "baseRev", "roots"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("missing JSON key %s: %s", key, data)
		}
	}
	for key := range fields {
		switch key {
		case "kind", "rev", "baseRev", "roots", "upsert", "remove", "subagentId":
		default:
			t.Fatalf("unexpected JSON key %s", key)
		}
	}
	var p acpwire.StackPatch
	if err := json.Unmarshal(envelope.Update, &p); err != nil {
		t.Fatal(err)
	}
	if p.Kind != acpwire.UpdateStackPatch {
		t.Fatalf("kind = %q", p.Kind)
	}
	return p
}

func TestStackSnapshotForKnownSession(t *testing.T) {
	m, st, notices := newStackTestManager(t)
	st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
	snap := takeStack(t, m)
	if snap.SessionID != "s1" || snap.Rev != 1 || len(snap.Roots) != 1 || !strings.HasPrefix(snap.Roots[0], "turn:") {
		t.Fatalf("snapshot = %+v", snap)
	}
	if len(*notices) != 0 {
		t.Fatalf("notifications = %v", *notices)
	}
}

// The band travels as an extra node with a fixed ID. It is not in roots, so a
// transcript walk ignores it, but it must reach the client the same way.
func TestStackSnapshotCarriesTheBand(t *testing.T) {
	m, st, _ := newStackTestManager(t)
	st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
	snap := takeStack(t, m)
	var band *acpwire.WireNode
	for i := range snap.Nodes {
		if snap.Nodes[i].Kind == "band" {
			band = &snap.Nodes[i]
		}
	}
	if band == nil || band.ID != "band" || band.Band == nil {
		t.Fatalf("no band node in %+v", snap.Nodes)
	}
	for _, r := range snap.Roots {
		if r == "band" {
			t.Fatal("the band must not be a root: it is not part of the transcript")
		}
	}
}

// legacyBand is a client's band from before the supervision evidence: it
// decodes the same payload and ignores the fields it does not know.
type legacyBand struct {
	Todos    bool                     `json:"todos,omitempty"`
	Done     int                      `json:"done"`
	Total    int                      `json:"total"`
	Active   string                   `json:"active,omitempty"`
	Stale    bool                     `json:"stale,omitempty"`
	Next     []string                 `json:"next,omitempty"`
	Tasks    []acpwire.WireTask       `json:"tasks,omitempty"`
	Entities []acpwire.WireBandEntity `json:"entities,omitempty"`
}

// stackPatches returns every stack_patch update seen, in order.
func stackPatches(t *testing.T, notices []stackNotice) []acpwire.StackPatch {
	t.Helper()
	var out []acpwire.StackPatch
	for _, n := range notices {
		if n.params.Update["kind"] == acpwire.UpdateStackPatch {
			out = append(out, stackPatchFromNotice(t, n))
		}
	}
	return out
}

// TestStackSessionEvidence pins the band's optional supervision evidence on
// the initial read and through a patch, for a parent, a drilled child, a
// confirmed empty roster, an unknown route and capacity, and an unchanged
// revision. The child evidence comes from the selected source state alone.
func TestStackSessionEvidence(t *testing.T) {
	t.Run("parent", func(t *testing.T) {
		m, st, _ := newStackTestManager(t)
		st.AddMessage(session.RoleUser, "parent prompt", session.ContentTypePlain)
		child := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
		child.AddMessage(session.RoleUser, "child prompt", session.ContentTypePlain)
		child.AddMessage(session.RoleAssistant, "Reading the config. Then the tests.", session.ContentTypeNarration)
		v := st.RegisterSubagentWithMeta("scout", child, session.SubagentMeta{Provider: "ollama", Model: "qwen3-coder"})
		st.SetActiveRoute(session.RouteInfo{Preset: "default", Provider: "ollama", Model: "qwen3-coder"})
		st.SetContextPack(contextpack.Pack{TokenUsage: contextpack.TokenUsage{EstimatedTokens: 3400, MaxTokens: 12000}})

		snap := takeStack(t, m)
		band := bandNode(t, snap).Band
		if band == nil {
			t.Fatal("no band payload")
		}
		if band.Children == nil || len(*band.Children) != 1 {
			t.Fatalf("children = %v, want one summary", band.Children)
		}
		c := (*band.Children)[0]
		if c.ID != v.ID || c.Status != acpwire.SubagentRunning || c.Label != "scout" {
			t.Fatalf("child summary = %+v, want the running %d/scout", c, v.ID)
		}
		if c.Headline != "Reading the config." || c.Model != "qwen3-coder" || c.Provider != "ollama" || !c.Drillable {
			t.Fatalf("child summary = %+v, want headline, route and drill", c)
		}
		if band.Model != "qwen3-coder" || band.Provider != "ollama" {
			t.Fatalf("band route = %q/%q, want qwen3-coder/ollama", band.Model, band.Provider)
		}
		if band.EstimatedTokens == nil || *band.EstimatedTokens != 3400 ||
			band.MaxTokens == nil || *band.MaxTokens != 12000 {
			t.Fatalf("band capacity = %v/%v, want 3400/12000", band.EstimatedTokens, band.MaxTokens)
		}
	})

	t.Run("child", func(t *testing.T) {
		m, st, _ := newStackTestManager(t)
		st.AddMessage(session.RoleUser, "parent prompt", session.ContentTypePlain)
		st.SetActiveRoute(session.RouteInfo{Provider: "parent-provider", Model: "parent-model"})
		st.SetContextPack(contextpack.Pack{TokenUsage: contextpack.TokenUsage{EstimatedTokens: 1, MaxTokens: 2}})
		child := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
		child.AddMessage(session.RoleUser, "child prompt", session.ContentTypePlain)
		child.SetActiveRoute(session.RouteInfo{Provider: "child-provider", Model: "child-model"})
		child.SetContextPack(contextpack.Pack{TokenUsage: contextpack.TokenUsage{EstimatedTokens: 300, MaxTokens: 600}})
		grandchild := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
		grandchild.AddMessage(session.RoleUser, "grandchild prompt", session.ContentTypePlain)
		grand := child.RegisterSubagent("grand", grandchild)
		v := st.RegisterSubagent("scout", child)

		params, _ := json.Marshal(StackParams{SessionID: "s1", SubagentID: v.ID})
		got, err := m.Stack(context.Background(), params)
		if err != nil {
			t.Fatal(err)
		}
		band := bandNode(t, got.(acpwire.StackSnapshot)).Band
		if band == nil {
			t.Fatal("no band payload")
		}
		if band.Model != "child-model" || band.Provider != "child-provider" {
			t.Fatalf("band route = %q/%q, want the child's", band.Model, band.Provider)
		}
		if band.EstimatedTokens == nil || *band.EstimatedTokens != 300 ||
			band.MaxTokens == nil || *band.MaxTokens != 600 {
			t.Fatalf("band capacity = %v/%v, want the child's 300/600", band.EstimatedTokens, band.MaxTokens)
		}
		if band.Children == nil || len(*band.Children) != 1 || (*band.Children)[0].ID != grand.ID {
			t.Fatalf("band children = %v, want the child's own child %d", band.Children, grand.ID)
		}
	})

	t.Run("cleared children", func(t *testing.T) {
		m, st, _ := newStackTestManager(t)
		st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
		snap := takeStack(t, m)
		band := bandNode(t, snap).Band
		if band.Children == nil || len(*band.Children) != 0 {
			t.Fatalf("children = %v, want a confirmed empty roster", band.Children)
		}
		data, err := json.Marshal(snap)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), `"children":[]`) {
			t.Fatalf("snapshot %s carries no explicit empty roster", data)
		}
	})

	t.Run("unknown capacity", func(t *testing.T) {
		m, st, _ := newStackTestManager(t)
		st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
		snap := takeStack(t, m)
		band := bandNode(t, snap).Band
		if band.Model != "" || band.Provider != "" || band.EstimatedTokens != nil || band.MaxTokens != nil {
			t.Fatalf("band evidence = %+v, want the unknown route and capacity omitted", band)
		}
		data, err := json.Marshal(band)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{`"model"`, `"provider"`, `"estimatedTokens"`, `"maxTokens"`} {
			if strings.Contains(string(data), key) {
				t.Fatalf("band JSON %s carries unknown %s", data, key)
			}
		}
	})

	t.Run("unchanged revision", func(t *testing.T) {
		m, st, notices := newStackTestManager(t)
		st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
		child := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
		child.AddMessage(session.RoleUser, "child", session.ContentTypePlain)
		st.RegisterSubagent("scout", child)
		st.SetActiveRoute(session.RouteInfo{Provider: "ollama", Model: "qwen3-coder"})
		st.SetContextPack(contextpack.Pack{TokenUsage: contextpack.TokenUsage{EstimatedTokens: 10, MaxTokens: 20}})

		first := takeStack(t, m)
		m.flushStack("s1", st, false)
		if len(*notices) != 0 {
			t.Fatalf("an unchanged revision sent %d updates", len(*notices))
		}
		second := takeStack(t, m)
		if second.Rev != first.Rev {
			t.Fatalf("revision = %d, want the unchanged %d", second.Rev, first.Rev)
		}
		if !reflect.DeepEqual(bandNode(t, first).Band, bandNode(t, second).Band) {
			t.Fatalf("band evidence changed across an unchanged revision: %+v then %+v",
				bandNode(t, first).Band, bandNode(t, second).Band)
		}
	})

	t.Run("legacy decoder", func(t *testing.T) {
		m, st, _ := newStackTestManager(t)
		st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
		if err := st.SetTodos([]db.TodoItem{
			{ID: "1", Content: "read", Status: "completed"},
			{ID: "2", Content: "write", Status: "in_progress"},
		}); err != nil {
			t.Fatal(err)
		}
		child := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
		child.AddMessage(session.RoleUser, "child", session.ContentTypePlain)
		st.RegisterSubagent("scout", child)
		st.SetActiveRoute(session.RouteInfo{Provider: "ollama", Model: "qwen3-coder"})
		st.SetContextPack(contextpack.Pack{TokenUsage: contextpack.TokenUsage{EstimatedTokens: 50, MaxTokens: 100}})

		band := bandNode(t, takeStack(t, m)).Band
		data, err := json.Marshal(band)
		if err != nil {
			t.Fatal(err)
		}
		var legacy legacyBand
		if err := json.Unmarshal(data, &legacy); err != nil {
			t.Fatalf("a legacy decoder rejects the band %s: %v", data, err)
		}
		if legacy.Done != band.Done || legacy.Total != band.Total || legacy.Active != band.Active || legacy.Todos != band.Todos {
			t.Fatalf("legacy decoded %+v, want the band's old fields", legacy)
		}
		if len(legacy.Tasks) != len(band.Tasks) || len(legacy.Entities) != len(band.Entities) {
			t.Fatalf("legacy decoded %d tasks and %d entities, want %d and %d",
				len(legacy.Tasks), len(legacy.Entities), len(band.Tasks), len(band.Entities))
		}
		if band.EstimatedTokens == nil || band.Children == nil || len(*band.Children) != 1 {
			t.Fatalf("fixture lacks the added evidence: %+v", band)
		}
	})
}

// TestStackBandFollowsAChildHeadlineChange pins that sendSubagents marks
// the parent stack dirty on an actual summary change, outside the list lock:
// with a quiet parent transcript, a headline-only change sends one patch that
// upserts only the band, a release sends one for the finished child, and a
// repeated flush sends neither again.
func TestStackBandFollowsAChildHeadlineChange(t *testing.T) {
	m, st, notices := newStackTestManager(t)
	st.AddMessage(session.RoleUser, "parent prompt", session.ContentTypePlain)
	child := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	child.AddMessage(session.RoleUser, "child prompt", session.ContentTypePlain)
	v := st.RegisterSubagent("scout", child)
	takeStack(t, m)
	fwd := m.newTurnForwarder(context.Background(), "s1", &TurnRuntime{SessionID: "s1", State: st}, forwarderOptions{})

	child.AddMessage(session.RoleAssistant, "Reading the config.", session.ContentTypeNarration)
	fwd.sendSubagents()
	m.flushDirtyStack("s1", st)
	patches := stackPatches(t, *notices)
	if len(patches) != 1 {
		t.Fatalf("headline change sent %d patches, want 1", len(patches))
	}
	if len(patches[0].Upsert) != 1 || patches[0].Upsert[0].Band == nil {
		t.Fatalf("headline change upsert = %+v, want the band alone", patches[0].Upsert)
	}
	band := patches[0].Upsert[0].Band
	if band.Children == nil || len(*band.Children) != 1 || (*band.Children)[0].Headline != "Reading the config." {
		t.Fatalf("band children = %v, want the child's new headline", band.Children)
	}
	m.flushDirtyStack("s1", st)
	if got := stackPatches(t, *notices); len(got) != 1 {
		t.Fatalf("a repeated flush sent %d patches, want none", len(got)-1)
	}

	// A release changes the summary once: one patch for the finished
	// child, then no repeated patch.
	st.FinishSubagent(v.ID, "done", nil)
	fwd.sendSubagents()
	m.flushDirtyStack("s1", st)
	patches = stackPatches(t, *notices)
	if len(patches) != 2 {
		t.Fatalf("the release sent %d patches, want 2 total", len(patches))
	}
	var releaseBand *acpwire.WireBand
	for i := range patches[1].Upsert {
		if n := &patches[1].Upsert[i]; n.Band != nil {
			releaseBand = n.Band
		}
	}
	if releaseBand == nil {
		t.Fatalf("release upsert = %+v, want the band", patches[1].Upsert)
	}
	band = releaseBand
	if band.Children == nil || len(*band.Children) != 1 || (*band.Children)[0].Status != acpwire.SubagentDone {
		t.Fatalf("released band children = %v, want the finished child", band.Children)
	}
	m.flushDirtyStack("s1", st)
	if got := stackPatches(t, *notices); len(got) != 2 {
		t.Fatalf("a flush after the release sent %d patches, want none", len(got)-2)
	}
}

// TestStackBandTokensFollowTelemetryRefresh pins that a token-only change
// reaches the client through the existing dirty path: a telemetry refresh
// marks the stack dirty and one dirty flush carries the new tokens, while an
// idle dirty flush marks and sends nothing.
func TestStackBandTokensFollowTelemetryRefresh(t *testing.T) {
	m, st, notices := newStackTestManager(t)
	st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
	takeStack(t, m)
	rt := &TurnRuntime{SessionID: "s1", State: st}

	st.SetContextPack(contextpack.Pack{TokenUsage: contextpack.TokenUsage{EstimatedTokens: 120, MaxTokens: 2000}})
	m.flushDirtyStack("s1", st)
	if got := stackPatches(t, *notices); len(got) != 0 {
		t.Fatalf("a dirty flush before the refresh sent %d patches, want none", len(got))
	}

	m.sendTelemetry("s1", rt)
	m.flushDirtyStack("s1", st)
	patches := stackPatches(t, *notices)
	if len(patches) != 1 {
		t.Fatalf("the refresh sent %d patches, want 1", len(patches))
	}
	if len(patches[0].Upsert) != 1 || patches[0].Upsert[0].Band == nil {
		t.Fatalf("refresh upsert = %+v, want the band alone", patches[0].Upsert)
	}
	band := patches[0].Upsert[0].Band
	if band.EstimatedTokens == nil || *band.EstimatedTokens != 120 ||
		band.MaxTokens == nil || *band.MaxTokens != 2000 {
		t.Fatalf("band tokens = %v/%v, want 120/2000", band.EstimatedTokens, band.MaxTokens)
	}

	m.flushDirtyStack("s1", st)
	if got := stackPatches(t, *notices); len(got) != 1 {
		t.Fatalf("a flush after the refresh sent %d patches, want none", len(got)-1)
	}
}

func TestStackUnknownSession(t *testing.T) {
	m, _, _ := newStackTestManager(t)
	for _, id := range []string{"missing", "s1"} {
		if id == "s1" {
			m.lookup = func(string) (*TurnRuntime, bool) { return &TurnRuntime{}, true }
		}
		_, err := m.Stack(context.Background(), json.RawMessage(`{"sessionId":"`+id+`"}`))
		if err == nil || !strings.Contains(err.Error(), "unknown session") {
			t.Fatalf("error = %v", err)
		}
	}
}

func TestStackFlushEmitsPatchAfterChange(t *testing.T) {
	m, st, notices := newStackTestManager(t)
	st.AddMessage(session.RoleUser, "first turn", session.ContentTypePlain)
	takeStack(t, m)
	st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
	m.flushStack("s1", st, false)
	if len(*notices) != 1 {
		t.Fatalf("notifications = %d", len(*notices))
	}
	p := stackPatchFromNotice(t, (*notices)[0])
	if p.BaseRev != 1 || p.Rev != 2 || len(p.Roots) != 2 {
		t.Fatalf("patch = %+v", p)
	}
	var turn, message bool
	for _, n := range p.Upsert {
		turn = turn || n.Kind == "turn"
		message = message || (n.Message != nil && n.Message.Content == "hello")
	}
	if !turn || !message {
		t.Fatalf("upsert = %+v", p.Upsert)
	}
	data, _ := json.Marshal((*notices)[0].params)
	if strings.Contains(string(data), `"remove"`) {
		t.Fatalf("empty remove must be omitted: %s", data)
	}
}

// TestStackPatchDecodesAsTheWireType pins the bytes a client receives: a
// flushed patch's envelope decodes as acpwire.SessionUpdate, and its update as
// acpwire.StackPatch, field for field as the projector's diff made it.
func TestStackPatchDecodesAsTheWireType(t *testing.T) {
	m, st, notices := newStackTestManager(t)
	st.AddMessage(session.RoleUser, "first turn", session.ContentTypePlain)
	takeStack(t, m)

	// Copy the projector as it stands, so the expected patch is the one the
	// flush's own diff produces.
	p := m.stackFor("s1")
	p.mu.Lock()
	before := &stackProjector{rev: p.rev, sent: make(map[string][]byte, len(p.sent)), sentOrder: append([]string(nil), p.sentOrder...)}
	for id, encoded := range p.sent {
		before.sent[id] = encoded
	}
	p.mu.Unlock()

	st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
	tree := viewmodel.ProjectState(st, false, time.Now()).Tree
	applyBandEvidence(&tree, bandEvidenceOf(st))
	want, changed := before.diff(tree)
	if !changed {
		t.Fatal("the change produced no patch")
	}
	m.flushStack("s1", st, false)
	if len(*notices) != 1 {
		t.Fatalf("notifications = %d", len(*notices))
	}

	raw, err := json.Marshal((*notices)[0].params)
	if err != nil {
		t.Fatal(err)
	}
	var envelope acpwire.SessionUpdate
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("decode envelope %s: %v", raw, err)
	}
	if envelope.SessionID != "s1" {
		t.Fatalf("sessionId = %q", envelope.SessionID)
	}
	var got acpwire.StackPatch
	if err := json.Unmarshal(envelope.Update, &got); err != nil {
		t.Fatalf("decode update %s: %v", envelope.Update, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded patch = %+v, want %+v", got, want)
	}
}

func TestStackFlushWithoutChangeIsSilent(t *testing.T) {
	m, st, notices := newStackTestManager(t)
	takeStack(t, m)
	m.flushStack("s1", st, false)
	m.flushStack("s1", st, false)
	if len(*notices) != 0 {
		t.Fatalf("notifications = %v", *notices)
	}
}

func TestStackFlushBeforeActivationIsSilent(t *testing.T) {
	m, st, notices := newStackTestManager(t)
	st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
	m.markStackDirty("s1")
	m.flushStack("s1", st, false)
	if len(*notices) != 0 {
		t.Fatalf("notifications = %v", *notices)
	}
}

func TestStackRemoveListsVanishedNodes(t *testing.T) {
	m, st, notices := newStackTestManager(t)
	st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
	st.SetActiveToolCall(session.ActiveToolCall{Name: "file.read", ToolCallID: "c1", StartedAt: time.Now()})
	snap := takeStack(t, m)
	var runningID string
	for _, n := range snap.Nodes {
		if n.Tool != nil && n.Tool.Running != nil {
			runningID = n.ID
		}
	}
	if runningID == "" {
		t.Fatal("no running row in snapshot")
	}
	st.ClearActiveToolCallID("c1")
	m.flushStack("s1", st, false)
	if len(*notices) != 1 {
		t.Fatalf("notifications = %d", len(*notices))
	}
	p := stackPatchFromNotice(t, (*notices)[0])
	for _, id := range p.Remove {
		if id == runningID {
			return
		}
	}
	t.Fatalf("remove = %v, want %s", p.Remove, runningID)
}

func TestStackSnapshotJSONEmptyArrays(t *testing.T) {
	data, err := json.Marshal(acpwire.StackSnapshot{SessionID: "s1", Rev: 1, Roots: []string{}, Nodes: []acpwire.WireNode{}})
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"sessionId":"s1","rev":1,"roots":[],"nodes":[]}` {
		t.Fatalf("snapshot JSON = %s", data)
	}
}

// The stack patch is the transport a live client actually sees, so the new
// detail must survive it: a client that receives the card through a patch can
// still ask for the node's typed execution evidence and get the same record a
// snapshot returns.
func TestStackPatchAndDetailAgreeOnExecutionEvidence(t *testing.T) {
	m, st, notices := newStackTestManager(t)
	st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
	// Activate the session first, so the call below arrives as a patch rather
	// than being folded into the initial snapshot.
	takeStack(t, m)

	step := st.BeginStep(session.Actor{})
	st.LogToolCall(registry.AuditEvent{
		ToolName: "shell.run", StepID: int64(step), ToolCallID: "c1",
		Args: json.RawMessage(`{"command":"sleep 600","timeout_seconds":10}`),
		Notice: registry.NewCommandExecutionNotice(registry.CommandExecution{
			ExecutionID: "exec-patch", DisplayID: "job-1", ConversationID: "conv-1",
			State: "running", Attachment: registry.ExecutionAttachmentBackground,
			Wait: "10s", DetachReason: "wait expired",
		}),
	})
	m.flushStack("s1", st, false)
	if len(*notices) == 0 {
		t.Fatal("no patch was emitted")
	}
	patch := stackPatchFromNotice(t, (*notices)[len(*notices)-1])
	if len(patch.Upsert) == 0 {
		t.Fatalf("patch = %+v, want upserts", patch)
	}

	// The patch itself carries the launch row; the detail endpoint carries the
	// evidence for the same node.
	var toolID string
	for _, n := range patch.Upsert {
		if n.Tool != nil && n.Tool.Name == "shell.run" {
			toolID = n.ID
			if n.Tool.WorkKey == "" {
				t.Fatalf("patch row = %+v, want the execution work key", n.Tool)
			}
		}
	}
	if toolID == "" {
		t.Fatalf("no shell.run row in the patch: %+v", patch.Upsert)
	}

	got, err := callNodeID(t, m, toolID)
	if err != nil {
		t.Fatal(err)
	}
	ex := got.Detail.Calls[0].Execution
	if ex == nil || ex.ExecutionID != "exec-patch" {
		t.Fatalf("detail execution = %+v, want the same identity the patch carried", ex)
	}
	if ex.Attachment != "background" || ex.Wait != "10s" {
		t.Fatalf("detail execution = %+v", ex)
	}
}

// callNodeID is callNode for an already-resolved node ID rather than a tool key.
func callNodeID(t *testing.T, m *TurnManager, nodeID string) (acpwire.StackNodeResult, error) {
	t.Helper()
	params, _ := json.Marshal(StackNodeParams{SessionID: "s1", NodeID: nodeID})
	v, err := m.StackNode(context.Background(), params)
	if err != nil {
		return acpwire.StackNodeResult{}, err
	}
	return v.(acpwire.StackNodeResult), nil
}

func TestStackSnapshotFlushesThenAnswers(t *testing.T) {
	m, st, notices := newStackTestManager(t)
	first := takeStack(t, m)
	st.AddMessage(session.RoleUser, "new turn", session.ContentTypePlain)
	snap := takeStack(t, m)
	if len(*notices) != 1 {
		t.Fatalf("notifications = %d", len(*notices))
	}
	p := stackPatchFromNotice(t, (*notices)[0])
	if p.BaseRev != 1 || p.Rev != snap.Rev || snap.Rev != 2 {
		t.Fatalf("patch = %+v, snapshot = %+v", p, snap)
	}
	// The patch carries what changed; the snapshot is the union of that and
	// what the client already held. (The band rides along unchanged at this
	// rev, so an upsert-only comparison would be wrong.)
	have := map[string]bool{}
	for _, n := range first.Nodes {
		have[n.ID] = true
	}
	for _, n := range p.Upsert {
		have[n.ID] = true
	}
	for _, id := range p.Remove {
		delete(have, id)
	}
	if len(have) != len(snap.Nodes) {
		t.Fatalf("patch and snapshot disagree: patch reaches %d nodes, snapshot has %d (%+v)",
			len(have), len(snap.Nodes), snap.Nodes)
	}
	for _, n := range snap.Nodes {
		if !have[n.ID] {
			t.Fatalf("node %s is in the snapshot but neither held nor patched", n.ID)
		}
	}
	takeStack(t, m)
	if len(*notices) != 1 {
		t.Fatal("unchanged snapshot notified")
	}
}

// runStackTestTurn holds the runner open until a live patch arrives, so a
// finish-only flush cannot satisfy the during-turn assertion.
func runStackTestTurn(t *testing.T) ([]stackNotice, bool) {
	t.Helper()
	st := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	broker := pubsub.NewBroker[session.Event]()
	st.SetEventBroker(broker)
	livePatch := make(chan struct{})
	var liveOnce sync.Once
	var mu sync.Mutex
	var notices []stackNotice
	rt := &TurnRuntime{SessionID: "s1", State: st, Events: broker, BeginWork: identityBeginWork}
	rt.Run = RunnerFunc(func(ctx context.Context, prompt string) error {
		st.AddMessage(session.RoleUser, prompt, session.ContentTypePlain)
		step := st.BeginStep(session.Actor{})
		st.AddMessage(session.RoleAssistant, "Reading the config loader.", session.ContentTypeNarration)
		st.LogToolCall(registry.AuditEvent{ToolName: "file.read", StepID: step, ToolCallID: "c1", ResultContent: "config"})
		select {
		case <-livePatch:
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
		st.EndStep(step)
		st.AddMessageFinal(session.RoleAssistant, "done", session.ContentTypePlain)
		return nil
	})
	m := NewTurnManager(TurnManagerConfig{
		Lookup: func(id string) (*TurnRuntime, bool) { return rt, id == "s1" },
		Notify: func(method string, params any) error {
			p := params.(SessionUpdateParams)
			mu.Lock()
			notices = append(notices, stackNotice{method, p})
			mu.Unlock()
			if p.Update["kind"] == "stack_patch" {
				for _, n := range p.Update["upsert"].([]acpwire.WireNode) {
					if n.Live {
						liveOnce.Do(func() { close(livePatch) })
					}
				}
			}
			return nil
		},
	})
	takeStack(t, m)
	if _, err := m.PromptTurn(context.Background(), json.RawMessage(`{"sessionId":"s1","prompt":[{"type":"text","text":"hello"}]}`)); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	select {
	case <-livePatch:
		return append([]stackNotice(nil), notices...), true
	default:
		return append([]stackNotice(nil), notices...), false
	}
}

func TestTurnFlushesStackPatches(t *testing.T) {
	notices, live := runStackTestTurn(t)
	if !live {
		t.Fatal("no stack patch arrived while the runner was live")
	}
	var patchSeen bool
	for _, n := range notices {
		switch n.params.Update["kind"] {
		case "stack_patch":
			stackPatchFromNotice(t, n)
			patchSeen = true
		case "session_telemetry":
			if !patchSeen {
				t.Fatal("telemetry arrived before a stack patch")
			}
			return
		}
	}
	t.Fatal("no session telemetry update")
}

func TestFinishTurnFlushSettlesLiveRows(t *testing.T) {
	notices, _ := runStackTestTurn(t)
	var last *acpwire.StackPatch
	var telemetry bool
	for _, n := range notices {
		if n.params.Update["kind"] == "stack_patch" {
			p := stackPatchFromNotice(t, n)
			last = &p
		}
		if n.params.Update["kind"] == "session_telemetry" {
			telemetry = true
			break
		}
	}
	if !telemetry || last == nil {
		t.Fatal("no final stack patch before telemetry")
	}
	var receipt bool
	for _, n := range last.Upsert {
		if n.Live {
			t.Fatalf("final patch upserts live node %s", n.ID)
		}
		receipt = receipt || strings.HasPrefix(n.ID, "receipt:")
	}
	if !receipt {
		t.Fatalf("final patch has no receipt: %+v", last)
	}
}

func TestStackAfterTelemetryBeforeSlotReleaseStaysSettled(t *testing.T) {
	st := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	broker := pubsub.NewBroker[session.Event]()
	st.SetEventBroker(broker)
	telemetry := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	defer func() {
		close(release)
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("prompt did not finish")
		}
	}()
	rt := &TurnRuntime{State: st, Events: broker, BeginWork: identityBeginWork}
	rt.Run = RunnerFunc(func(context.Context, string) error {
		st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
		step := st.BeginStep(session.Actor{})
		st.AddMessage(session.RoleAssistant, "working", session.ContentTypeNarration)
		st.EndStep(step)
		st.AddMessageFinal(session.RoleAssistant, "done", session.ContentTypePlain)
		return nil
	})
	m := NewTurnManager(TurnManagerConfig{
		Lookup: func(id string) (*TurnRuntime, bool) { return rt, id == "s1" },
		Notify: func(_ string, params any) error {
			if params.(SessionUpdateParams).Update["kind"] == "session_telemetry" {
				close(telemetry)
				<-release
			}
			return nil
		},
	})
	takeStack(t, m)
	go func() {
		_, err := m.PromptTurn(context.Background(), json.RawMessage(`{"sessionId":"s1","prompt":[{"type":"text","text":"hello"}]}`))
		done <- err
	}()
	select {
	case <-telemetry:
	case <-time.After(3 * time.Second):
		t.Fatal("no telemetry")
	}
	if !m.HasActiveTurn("s1") {
		t.Fatal("slot released before telemetry returned")
	}
	if _, err := m.PromptTurn(context.Background(), json.RawMessage(`{"sessionId":"s1","prompt":[{"type":"text","text":"duplicate"}]}`)); err == nil {
		t.Fatal("duplicate prompt accepted while slot reserved")
	}
	snap := takeStack(t, m)
	var receipt bool
	for _, n := range snap.Nodes {
		if n.Live {
			t.Errorf("settled snapshot revived live node %s", n.ID)
		}
		receipt = receipt || n.Receipt != nil
	}
	if !receipt {
		t.Error("settled snapshot lost receipt")
	}
}

func TestStackRequiresSessionID(t *testing.T) {
	m, _, _ := newStackTestManager(t)
	_, err := m.Stack(context.Background(), json.RawMessage(`{}`))
	if err == nil || err.Error() != "acp: session/stack requires sessionId" {
		t.Fatalf("error = %v", err)
	}
}

func TestStackSubagentSnapshotAndPatch(t *testing.T) {
	s := newSyncStack(t)
	s.st.AddMessage(session.RoleUser, "parent", session.ContentTypePlain)
	child := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	child.AddMessage(session.RoleUser, "child prompt", session.ContentTypePlain)
	v := s.st.RegisterSubagent("worker", child)

	params, _ := json.Marshal(StackParams{SessionID: "s1", SubagentID: v.ID})
	got, err := s.Stack(context.Background(), params)
	if err != nil {
		t.Fatal(err)
	}
	snap := got.(acpwire.StackSnapshot)
	found := false
	for _, n := range snap.Nodes {
		found = found || (n.Message != nil && n.Message.Content == "child prompt")
	}
	if !found || snap.SubagentID != v.ID {
		t.Fatalf("snapshot = %+v", snap)
	}

	child.AddMessage(session.RoleUser, "second", session.ContentTypePlain)
	s.flushChildStacks("s1", s.st)
	ns := s.notices()
	if len(ns) != 1 {
		t.Fatalf("notices = %d", len(ns))
	}
	if patch := stackPatchFromNotice(t, ns[0]); patch.SubagentID != v.ID {
		t.Fatalf("patch subagentId = %d, want %d", patch.SubagentID, v.ID)
	}
}

func TestStackSubagentErrors(t *testing.T) {
	s := newSyncStack(t)
	s.st.RegisterSubagent("detached", nil)
	var id int64
	s.st.RegisterSubagent("x", nil)
	for _, sv := range s.st.Subagents() {
		id = sv.ID
	}
	for _, c := range []struct {
		id   int64
		want string
	}{{999999, "unknown subagent"}, {id, "no separate transcript"}} {
		params, _ := json.Marshal(StackParams{SessionID: "s1", SubagentID: c.id})
		if _, err := s.Stack(context.Background(), params); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("subagent %d: error = %v, want %q", c.id, err, c.want)
		}
	}
}

func TestMarshalClientsGetTheFastStackCadence(t *testing.T) {
	marshalCapable := func() bool { return true }
	plain := func() bool { return false }
	for _, c := range []struct {
		name     string
		marshal  func() bool
		wantTurn time.Duration
		wantIdle time.Duration
	}{
		{"marshal client", marshalCapable, 50 * time.Millisecond, 50 * time.Millisecond},
		{"plain client", plain, 200 * time.Millisecond, 500 * time.Millisecond},
		{"no capability seam", nil, 200 * time.Millisecond, 500 * time.Millisecond},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := NewTurnManager(TurnManagerConfig{
				Lookup:  func(string) (*TurnRuntime, bool) { return nil, false },
				Notify:  func(string, any) error { return nil },
				Marshal: c.marshal,
			})
			turn, idle := m.stackIntervals()
			if turn != c.wantTurn || idle != c.wantIdle {
				t.Fatalf("intervals = %v, %v; want %v, %v", turn, idle, c.wantTurn, c.wantIdle)
			}
		})
	}
}

func TestStackUnsubscribeStopsASubagentsPatches(t *testing.T) {
	s := newSyncStack(t)
	s.st.AddMessage(session.RoleUser, "parent", session.ContentTypePlain)
	child := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	child.AddMessage(session.RoleUser, "child prompt", session.ContentTypePlain)
	v := s.st.RegisterSubagent("worker", child)

	params, _ := json.Marshal(StackParams{SessionID: "s1", SubagentID: v.ID})
	if _, err := s.Stack(context.Background(), params); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StackUnsubscribe(context.Background(), params); err != nil {
		t.Fatal(err)
	}

	child.AddMessage(session.RoleUser, "second", session.ContentTypePlain)
	s.flushChildStacks("s1", s.st)
	if ns := s.notices(); len(ns) != 0 {
		t.Fatalf("unsubscribed subagent still patched: %+v", ns)
	}

	got, err := s.Stack(context.Background(), params)
	if err != nil {
		t.Fatal(err)
	}
	snap := got.(acpwire.StackSnapshot)
	if snap.Rev != 1 {
		t.Fatalf("re-read rev = %d, want 1", snap.Rev)
	}
	fresh := false
	for _, n := range snap.Nodes {
		fresh = fresh || (n.Message != nil && n.Message.Content == "second")
	}
	if !fresh {
		t.Fatalf("re-read snapshot is stale: %+v", snap)
	}

	child.AddMessage(session.RoleUser, "third", session.ContentTypePlain)
	s.flushChildStacks("s1", s.st)
	ns := s.notices()
	if len(ns) != 1 {
		t.Fatalf("notices after re-read = %d, want 1", len(ns))
	}
	if patch := stackPatchFromNotice(t, ns[0]); patch.SubagentID != v.ID {
		t.Fatalf("patch subagentId = %d, want %d", patch.SubagentID, v.ID)
	}
}

func TestStackUnsubscribeRefusesTheMainTranscript(t *testing.T) {
	s := newSyncStack(t)
	main, _ := json.Marshal(StackParams{SessionID: "s1"})
	if _, err := s.StackUnsubscribe(context.Background(), main); err == nil ||
		err.Error() != "session/stack_unsubscribe requires subagentId" {
		t.Fatalf("subagent 0: error = %v", err)
	}
	if _, err := s.StackUnsubscribe(context.Background(), json.RawMessage(`{}`)); err == nil ||
		err.Error() != "session/stack_unsubscribe requires sessionId" {
		t.Fatalf("missing session: error = %v", err)
	}

	unknown, _ := json.Marshal(StackParams{SessionID: "s1", SubagentID: 999999})
	v, err := s.StackUnsubscribe(context.Background(), unknown)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(v)
	if err != nil || string(raw) != "{}" {
		t.Fatalf("unknown subagent = %s, %v; want {}", raw, err)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestStackIdleFlushWithoutTurn(t *testing.T) {
	s := newSyncStack(t)
	s.st.AddMessage(session.RoleUser, "first", session.ContentTypePlain)
	if _, err := s.Stack(context.Background(), json.RawMessage(`{"sessionId":"s1"}`)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.dropStacks("s1") })
	s.st.AddMessage(session.RoleUser, "second", session.ContentTypePlain)
	s.broker.Publish(session.EventActivityChanged, session.Event{})
	waitFor(t, "idle stack_patch", func() bool { return len(s.notices()) > 0 })
	p := stackPatchFromNotice(t, s.notices()[0])
	if p.Kind != "stack_patch" {
		t.Fatalf("patch = %+v", p)
	}
}

func TestStackIdleStopsWhenSessionGone(t *testing.T) {
	s := newSyncStack(t)
	if _, err := s.Stack(context.Background(), json.RawMessage(`{"sessionId":"s1"}`)); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.gone = true
	s.mu.Unlock()
	waitFor(t, "projectors removed", func() bool {
		s.stacksMu.Lock()
		defer s.stacksMu.Unlock()
		return len(s.stacks) == 0
	})
}

func TestStackIdleStartsFromSubagentActivation(t *testing.T) {
	s := newSyncStack(t)
	child := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	child.AddMessage(session.RoleUser, "one", session.ContentTypePlain)
	v := s.st.RegisterSubagent("worker", child)
	params, _ := json.Marshal(StackParams{SessionID: "s1", SubagentID: v.ID})
	if _, err := s.Stack(context.Background(), params); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.dropStacks("s1") })
	child.AddMessage(session.RoleUser, "two", session.ContentTypePlain)
	waitFor(t, "idle child patch", func() bool { return len(s.notices()) > 0 })
	if p := stackPatchFromNotice(t, s.notices()[0]); p.SubagentID != v.ID {
		t.Fatalf("patch = %+v", p)
	}
}

// The band's stale tag can appear on elapsed time alone, with no session
// event to mark the projector dirty; a dirty-only flush must still run once
// the band's wake time passes.
func TestStackDirtyFlushRunsWhenBandWakeIsDue(t *testing.T) {
	m, st, notices := newStackTestManager(t)
	takeStack(t, m)
	st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain) // no broker: nothing marks dirty
	m.flushDirtyStack("s1", st)
	if len(*notices) != 0 {
		t.Fatalf("not dirty and no wake due: notifications = %d", len(*notices))
	}
	p := m.stackFor("s1")
	p.mu.Lock()
	p.wakeAt = time.Now().Add(-time.Second)
	p.mu.Unlock()
	m.flushDirtyStack("s1", st)
	if len(*notices) != 1 {
		t.Fatalf("wake due: notifications = %d, want 1", len(*notices))
	}
}

// --- Task 22: legacy compatibility and work-hash independence ---------------

// kindRecorder records the update kind of every notification it sees, for both
// the map-shaped SessionUpdateParams (stack/watch) and the typed
// workStateEnvelope (work_state), so one connection sink can host all three.
type kindRecorder struct {
	mu    sync.Mutex
	kinds map[string]int
}

func (r *kindRecorder) notify(_ string, params any) error {
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	var env struct {
		Update struct {
			Kind string `json:"kind"`
		} `json:"update"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return err
	}
	r.mu.Lock()
	if env.Update.Kind != "" {
		if r.kinds == nil {
			r.kinds = map[string]int{}
		}
		r.kinds[env.Update.Kind]++
	}
	r.mu.Unlock()
	return nil
}

func (r *kindRecorder) has(kind string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.kinds[kind] > 0
}

// runningJobSession builds a session whose latest call started a background job
// that is still running: the legacy stack projection carries it as a job card
// and the band lists it as a running entity.
func runningJobSession(t *testing.T) *session.State {
	t.Helper()
	st := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	st.AddMessage(session.RoleUser, "hello", session.ContentTypePlain)
	step := st.BeginStep(session.Actor{})
	st.LogToolCall(registry.AuditEvent{
		ToolName: "shell.run", StepID: int64(step), ToolCallID: "c1",
		Args: json.RawMessage(`{"command":"sleep 600"}`),
		Notice: registry.NewCommandExecutionNotice(registry.CommandExecution{
			ExecutionID: "exec-1", DisplayID: "job-1", ConversationID: "conv-1",
			State: "running", Attachment: registry.ExecutionAttachmentBackground,
		}),
	})
	return st
}

func bandNode(t *testing.T, snap acpwire.StackSnapshot) acpwire.WireNode {
	t.Helper()
	for _, n := range snap.Nodes {
		if n.Kind == "band" {
			return n
		}
	}
	t.Fatalf("no band node in %+v", snap.Nodes)
	return acpwire.WireNode{}
}

// stackFingerprint is the tuple a client's incremental render depends on: the
// root ordering and, per node, the hash of its wire bytes.
func stackFingerprint(t *testing.T, snap acpwire.StackSnapshot) ([]string, map[string][32]byte) {
	t.Helper()
	hashes := map[string][32]byte{}
	for _, n := range snap.Nodes {
		b, err := json.Marshal(n)
		if err != nil {
			t.Fatal(err)
		}
		hashes[n.ID] = sha256.Sum256(b)
	}
	return append([]string(nil), snap.Roots...), hashes
}

func newWorkStackTurnManager(t *testing.T, st *session.State, rec *kindRecorder) *TurnManager {
	t.Helper()
	return NewTurnManager(TurnManagerConfig{
		Lookup: func(id string) (*TurnRuntime, bool) { return &TurnRuntime{State: st}, id == "s1" },
		Notify: rec.notify,
	})
}

// TestWorkACPStackAndWatchRemainCompatible is the compatibility contract for
// unmodified clients: opting into the work stream does not switch the ACP stack
// projection, so the band keeps its running-card entity listings, and a watch
// stream on the same connection still forwards.
func TestWorkACPStackAndWatchRemainCompatible(t *testing.T) {
	st := runningJobSession(t)
	rec := &kindRecorder{}
	tm := newWorkStackTurnManager(t, st, rec)

	first := takeStack(t, tm)
	if len(bandNode(t, first).Band.Entities) == 0 {
		t.Fatalf("legacy band lost its entity listing: %+v", bandNode(t, first).Band)
	}
	legacyRoots := append([]string(nil), first.Roots...)

	svc := newScriptedWorkService("e1")
	works := NewWorkManagerACP(func(id string) (viewmodel.WorkService, bool) {
		if id != "s1" {
			return nil, false
		}
		return svc, true
	}, rec.notify)
	t.Cleanup(works.Close)
	t.Cleanup(svc.broker.Close)

	// A work-aware client opts in through work_list; a work_state update and a
	// legacy watch update both reach the same connection sink.
	if _, err := works.List(context.Background(), json.RawMessage(`{"sessionId":"s1"}`)); err != nil {
		t.Fatal(err)
	}
	svc.publish(viewmodel.WorkSnapshot{ConversationID: "s1", RuntimeEpoch: "e1", Revision: 1})
	waitFor(t, "a work_state update", func() bool { return rec.has("work_state") })

	second := takeStack(t, tm)
	if len(bandNode(t, second).Band.Entities) == 0 {
		t.Fatal("opting into work changed the legacy stack band")
	}
	if strings.Join(second.Roots, ",") != strings.Join(legacyRoots, ",") {
		t.Fatalf("root ordering changed: %v -> %v", legacyRoots, second.Roots)
	}

	broker := pubsub.NewBroker[watch.Event]()
	wm := watch.NewManager(context.Background(), watch.Deps{
		OnEvent: func(ev watch.Event) { broker.Publish("watch", ev) },
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = wm.Close(ctx)
		broker.Close()
	})
	watches := NewWatchManagerACP(func(id string) (*watch.Manager, *pubsub.Broker[watch.Event], bool) {
		return wm, broker, id == "s1"
	}, rec.notify)
	target := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	spec, _ := json.Marshal(map[string]any{
		"sessionId": "s1",
		"spec": map[string]any{
			"name": "w", "kind": "file", "path": target,
			"condition": "exit_code 0", "mode": "repeat", "intervalMs": 100,
		},
	})
	if _, err := watches.Start(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	waitForWithin(t, 8*time.Second, "a watch update beside the work stream", func() bool { return rec.has("watch") })
}

// TestWorkACPProgressDoesNotChurnStackHashes pins the cross-stream invariant: a
// work snapshot whose only change is progress/observation time neither emits a
// stack patch nor changes the stack's root ordering or node hashes.
func TestWorkACPProgressDoesNotChurnStackHashes(t *testing.T) {
	st := runningJobSession(t)
	rec := &kindRecorder{}
	tm := newWorkStackTurnManager(t, st, rec)
	first := takeStack(t, tm)
	roots, hashes := stackFingerprint(t, first)

	svc := newScriptedWorkService("e1")
	works := NewWorkManagerACP(func(id string) (viewmodel.WorkService, bool) {
		if id != "s1" {
			return nil, false
		}
		return svc, true
	}, rec.notify)
	t.Cleanup(works.Close)
	t.Cleanup(svc.broker.Close)

	if _, err := works.List(context.Background(), json.RawMessage(`{"sessionId":"s1"}`)); err != nil {
		t.Fatal(err)
	}
	svc.publish(viewmodel.WorkSnapshot{
		ConversationID: "s1", RuntimeEpoch: "e1", Revision: 5, ObservedAt: time.Now(),
		Items: []viewmodel.WorkItem{{
			TaskKey: "work:cmd:1", ConversationID: "s1", RuntimeEpoch: "e1", Kind: "command",
			Progress: &progress.Snapshot{Frame: progress.Frame{Version: 1, Sequence: 9}},
		}},
	})
	waitFor(t, "the work_state update", func() bool { return rec.has("work_state") })
	if rec.has("stack_patch") {
		t.Fatal("a progress-only work snapshot produced a stack patch")
	}

	second := takeStack(t, tm)
	roots2, hashes2 := stackFingerprint(t, second)
	if strings.Join(roots, ",") != strings.Join(roots2, ",") {
		t.Fatalf("root ordering changed: %v -> %v", roots, roots2)
	}
	for id, h := range hashes {
		if hashes2[id] != h {
			t.Fatalf("node %s hash changed on a progress-only tick", id)
		}
	}
}

// TestWaitingMessageReachesASubscribedClient pins that a message a person
// steered while the turn is blocked reaches a subscribed page as a stack
// patch carrying it in the band — and that nothing else in the transcript
// changed with it.
func TestWaitingMessageReachesASubscribedClient(t *testing.T) {
	const steered = "Also check the phone"
	st := session.New(config.Default(), t.TempDir(), time.Now(), session.Persistence{})
	broker := pubsub.NewBroker[session.Event]()
	st.SetEventBroker(broker)

	approval := &session.PendingToolCall{
		ID:           "call-1",
		Name:         "shell.run",
		Command:      "rm -rf build",
		ResponseChan: make(chan session.UserApprovalDecision, 1),
	}
	turnBlocked := make(chan struct{})
	releaseTurn := make(chan struct{})
	var mu sync.Mutex
	var notices []stackNotice
	waiting := make(chan acpwire.StackPatch, 4)

	rt := &TurnRuntime{SessionID: "s1", State: st, Events: broker, BeginWork: identityBeginWork}
	rt.Run = RunnerFunc(func(ctx context.Context, prompt string) error {
		st.AddMessage(session.RoleUser, prompt, session.ContentTypePlain)
		// The turn stops here, waiting for the person to answer an approval.
		broker.Publish(session.EventPendingApprovalChanged, session.Event{PendingApproval: approval})
		close(turnBlocked)
		select {
		case <-releaseTurn:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	})
	m := NewTurnManager(TurnManagerConfig{
		Lookup: func(id string) (*TurnRuntime, bool) { return rt, id == "s1" },
		Notify: func(method string, params any) error {
			p := params.(SessionUpdateParams)
			mu.Lock()
			notices = append(notices, stackNotice{method, p})
			mu.Unlock()
			if p.Update["kind"] != acpwire.UpdateStackPatch {
				return nil
			}
			upsert, _ := p.Update["upsert"].([]acpwire.WireNode)
			for _, n := range upsert {
				if n.ID != acpwire.BandID || n.Band == nil {
					continue
				}
				for _, w := range n.Band.Waiting {
					if w == steered {
						select {
						case waiting <- acpwire.StackPatch{Upsert: upsert}:
						default:
						}
					}
				}
			}
			return nil
		},
	})
	turnDone := make(chan struct{})
	t.Cleanup(func() {
		close(releaseTurn)
		select {
		case <-turnDone:
		case <-time.After(5 * time.Second):
		}
		_, _ = m.Cancel(context.Background(), json.RawMessage(`{"sessionId":"s1"}`))
	})
	takeStack(t, m)
	go func() {
		defer close(turnDone)
		_, _ = m.PromptTurn(context.Background(), json.RawMessage(`{"sessionId":"s1","prompt":[{"type":"text","text":"hello"}]}`))
	}()
	select {
	case <-turnBlocked:
	case <-time.After(5 * time.Second):
		t.Fatal("the turn never reached the approval")
	}

	st.PushSteering(steered)

	select {
	case patch := <-waiting:
		// The message reached the page in the band, not as a transcript row:
		// it has not been read by the model yet, so no message node carries it.
		for _, n := range patch.Upsert {
			if n.Message != nil && strings.Contains(n.Message.Content, steered) {
				t.Fatalf("the patch carried the waiting message as a transcript row: %+v", n)
			}
		}
	case <-time.After(5 * time.Second):
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("no stack patch carried the waiting message; notices = %d", len(notices))
	}
}
