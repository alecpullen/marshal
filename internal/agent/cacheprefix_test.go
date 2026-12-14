package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/contextpack"
	"marshal/internal/db"
	"marshal/internal/interaction"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
	"marshal/internal/skills"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

// stablePrefix drops the trailing Volatile messages: the part of a request
// a provider prompt cache can reuse on the next request.
func stablePrefix(msgs []schema.ChatMessage) []schema.ChatMessage {
	n := len(msgs)
	for n > 0 && msgs[n-1].Volatile {
		n--
	}
	return msgs[:n]
}

func sameMessage(a, b schema.ChatMessage) bool {
	if a.Role != b.Role || a.Content != b.Content || a.ToolCallID != b.ToolCallID || a.Volatile != b.Volatile || len(a.ToolCalls) != len(b.ToolCalls) {
		return false
	}
	for i := range a.ToolCalls {
		x, y := a.ToolCalls[i], b.ToolCalls[i]
		if x.ID != y.ID || x.Name != y.Name || string(x.Args) != string(y.Args) {
			return false
		}
	}
	return true
}

// assertPrefixStable fails when any request rewrites a message that the
// previous request's stable prefix already sent.
func assertPrefixStable(t *testing.T, reqs []schema.ChatRequest) {
	t.Helper()
	for i := 1; i < len(reqs); i++ {
		prev := stablePrefix(reqs[i-1].Messages)
		cur := reqs[i].Messages
		if len(cur) < len(prev) {
			t.Fatalf("request %d has %d messages, fewer than the previous stable prefix (%d)", i, len(cur), len(prev))
		}
		for j := range prev {
			if !sameMessage(prev[j], cur[j]) {
				t.Fatalf("request %d rewrote message %d of the previous request's stable prefix:\nwas: %.300q\nnow: %.300q",
					i, j, prev[j].Content, cur[j].Content)
			}
		}
	}
}

// TestMidTurnSteeringAtFileKeepsPromptPrefixStable pins the cache invariant for a
// mid-turn @file pin. Pinning a file updates the context pack, and the pack
// message sits at index 1 — inside the stable prefix the provider has already
// cached. Re-rendering it mid-turn rewrites every byte after it, so the rendered
// message is frozen for the turn and the pin applies to the next prefix instead.
func TestMidTurnSteeringAtFileKeepsPromptPrefixStable(t *testing.T) {
	state := newTestState(t)
	state.UpdateContextPack(func(pack contextpack.Pack) contextpack.Pack {
		pack.Sections = []contextpack.Section{{Kind: contextpack.SectionRepoCard, Title: "Repo Card", Content: "Project: marshal", EstimatedTokens: 4}}
		pack.TokenUsage = contextpack.TokenUsage{MaxTokens: 12000}
		return pack
	})

	const steerText = "please also apply the same fix to @internal/agent/runner.go"
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"read","action":{"type":"tool_call","tool":"file.read","args":{"path":"a.go"}}}`,
		`{"rationale":"done","action":{"type":"final","content":"Applied."}}`,
	}}
	p.OnChat = func(idx int, req schema.ChatRequest) {
		if idx != 0 {
			return
		}
		// The user's text lands while the first step is in flight, and its
		// @file reference pins a file into the pack — exactly what
		// extractPinnedFiles does for a real workspace index.
		state.PushSteering(steerText)
		state.UpdateContextPack(func(pack contextpack.Pack) contextpack.Pack {
			return contextpack.PinFiles(pack, []contextpack.FileSnippet{
				{Path: "internal/agent/runner.go", StartLine: 1, EndLine: 3, Content: "package agent\n\nfunc x() {}\n"},
			})
		})
	}
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "file.read", Risk: registry.RiskReadOnly,
		Handler: func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "read", Content: "ok"}, nil
		},
	}); err != nil {
		t.Fatalf("register file.read: %v", err)
	}
	r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.SetForceClass(string(ClassEdit))
	r.MaxToolIterations = 5

	if _, err := r.RunTask(context.Background(), "fix it"); err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if len(p.Requests) < 2 {
		t.Fatalf("got %d requests, want at least 2 (the pin must be exercised mid-turn)", len(p.Requests))
	}
	assertPrefixStable(t, p.Requests)

	// The context-pack message itself must be byte-identical across the turn.
	first := p.Requests[0].Messages[1]
	for i, req := range p.Requests[1:] {
		if len(req.Messages) <= 1 {
			t.Fatalf("request %d lost the context-pack message", i+1)
		}
		if !sameMessage(first, req.Messages[1]) {
			t.Fatalf("request %d rewrote the context-pack message mid-turn:\nwas: %.200q\nnow: %.200q",
				i+1, first.Content, req.Messages[1].Content)
		}
	}
	// The user's text still reached the model, in this same turn.
	delivered := 0
	for _, m := range p.Requests[len(p.Requests)-1].Messages {
		if strings.Contains(m.Content, steerText) {
			delivered++
		}
	}
	if delivered != 1 {
		t.Fatalf("steering delivered %d times, want exactly 1", delivered)
	}
}

// TestMidTurnSteeringAtFileWithEmptyPackKeepsPromptPrefixStable is the same
// invariant as above when the turn STARTED with an empty context pack, so no
// pack message ever reached the wire. Nothing is tracked at
// contextPackMsgIndex, and the freeze must not be keyed on that index: a pin
// arriving mid-turn makes the pack non-empty, and inserting it at index 1 now
// shifts every byte after it — the exact mid-turn rewrite the freeze exists to
// prevent (and it would also deliver the pinned content twice, since the
// steering message carries it already).
func TestMidTurnSteeringAtFileWithEmptyPackKeepsPromptPrefixStable(t *testing.T) {
	// A real workspace + file index, because extractPinnedFiles resolves the
	// @path through them. The turn's pack starts EMPTY, so its first request
	// carries no pack message at all.
	dir := t.TempDir()
	const marker = "// MARKER: pinned-by-steering"
	if err := os.WriteFile(filepath.Join(dir, "steered.go"), []byte("package steered\n\n"+marker+"\n"), 0o644); err != nil {
		t.Fatalf("write steered.go: %v", err)
	}
	database := openTestDB(t)
	projectID, err := database.GetOrCreateProject(dir, "test")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	if err := database.SaveFileIndex(projectID, []db.FileIndex{{Path: "steered.go", Language: "go"}}); err != nil {
		t.Fatalf("SaveFileIndex: %v", err)
	}
	state := session.New(config.Default(), dir, time.Unix(100, 0), session.Persistence{DB: database})
	if !state.ContextPack().IsEmpty() {
		t.Fatalf("fixture: the pack must start empty, got %+v", state.ContextPack())
	}

	const steerText = "please also apply the same fix to @steered.go"
	p := &agenttest.ScriptedProvider{Responses: []string{
		`{"rationale":"read","action":{"type":"tool_call","tool":"file.read","args":{"path":"a.go"}}}`,
		`{"rationale":"done","action":{"type":"final","content":"Applied."}}`,
	}}
	p.OnChat = func(idx int, req schema.ChatRequest) {
		if idx == 0 {
			// The user's text lands while the first step is in flight; its
			// @file reference pins a file into the pack mid-turn.
			state.PushSteering(steerText)
		}
	}
	reg := registry.New()
	if err := reg.Register(registry.Tool{
		Name: "file.read", Risk: registry.RiskReadOnly,
		Handler: func(context.Context, registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "read", Content: "ok"}, nil
		},
	}); err != nil {
		t.Fatalf("register file.read: %v", err)
	}
	r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.ProjectID = projectID
	r.SetForceClass(string(ClassEdit))
	r.MaxToolIterations = 5

	if _, err := r.RunTask(context.Background(), "fix it"); err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if len(p.Requests) < 2 {
		t.Fatalf("got %d requests, want at least 2 (the pin must be exercised mid-turn)", len(p.Requests))
	}
	assertPrefixStable(t, p.Requests)

	// The prefix was [system, goal] and must stay that way: no pack message may
	// be inserted at index 1 after the first request went out.
	for i, req := range p.Requests {
		if len(req.Messages) < 2 {
			t.Fatalf("request %d has %d messages, want at least the system prompt and the goal", i, len(req.Messages))
		}
		if req.Messages[1].Role != schema.RoleUser || req.Messages[1].Content != "fix it" {
			t.Fatalf("request %d inserted a %s message at index 1 mid-turn: %.200q (goal should still follow the system prompt)",
				i, req.Messages[1].Role, req.Messages[1].Content)
		}
	}

	// The pinned content must reach the model exactly once: on the steering
	// message, never also carried by a pack message inserted mid-turn.
	carriers := 0
	for _, m := range p.Requests[len(p.Requests)-1].Messages {
		if strings.Contains(m.Content, marker) {
			carriers++
		}
	}
	if carriers != 1 {
		t.Fatalf("pinned file content rode %d messages, want exactly 1", carriers)
	}
	// The user's text itself still reached the model, in this same turn.
	delivered := 0
	for _, m := range p.Requests[len(p.Requests)-1].Messages {
		if strings.Contains(m.Content, steerText) {
			delivered++
		}
	}
	if delivered != 1 {
		t.Fatalf("steering delivered %d times, want exactly 1", delivered)
	}
}

// TestSteeredFileBlocksRendersPinnedContent covers the renderer that carries a
// pin's content on the steering message, since the frozen pack message cannot
// carry it during the turn.
func TestSteeredFileBlocksRendersPinnedContent(t *testing.T) {
	if got := steeredFileBlocks(nil); got != "" {
		t.Fatalf("steeredFileBlocks(nil) = %q, want empty", got)
	}
	got := steeredFileBlocks([]contextpack.FileSnippet{{Path: "a.go", StartLine: 2, EndLine: 4, Content: "line\n"}})
	if !strings.Contains(got, "[file a.go:2-4]") {
		t.Fatalf("block = %q, want the ranged path label", got)
	}
	if !strings.Contains(got, "line") {
		t.Fatalf("block = %q, want the pinned content", got)
	}
}

// TestPromptPrefixStableAcrossSteps is the regression guard for the cache
// prefix (docs/prompt-caching/design.md). Between steps it does what a real
// turn does: the model rewrites its todo list and wall-clock time passes.
// Neither may change any message a previous request already sent; both must
// still reach the model in the working-state tail.
func TestPromptPrefixStableAcrossSteps(t *testing.T) {
	reg := registry.New()
	registerFakeRead(t, reg, false)
	clock := time.Unix(1_000, 0)
	now := func() time.Time { return clock }
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{}, session.WithClock(now))
	// A stable pack so the run exercises stable + volatile sections together.
	state.SetContextPack(contextpack.Pack{
		Sections:   []contextpack.Section{{Kind: contextpack.SectionRepoCard, Title: "Repo Card", Content: "Project: marshal"}},
		TokenUsage: contextpack.TokenUsage{MaxTokens: 12000},
	})
	call := func(id, path string) []schema.ToolCall {
		return []schema.ToolCall{{ID: id, Name: "file.read", Args: json.RawMessage(`{"path":"` + path + `"}`)}}
	}
	statuses := []string{"pending", "in_progress", "completed"}
	p := &agenttest.ScriptedProvider{
		Responses:     []string{"", "", "", "Done."},
		ToolCalls:     [][]schema.ToolCall{call("c1", "a.go"), call("c2", "b.go"), call("c3", "c.go")},
		FinishReasons: []string{"tool_calls", "tool_calls", "tool_calls", "stop"},
		OnChat: func(idx int, _ schema.ChatRequest) {
			clock = clock.Add(2 * time.Minute)
			_ = state.SetTodos([]db.TodoItem{{Content: "read the files", Status: statuses[min(idx, len(statuses)-1)]}})
		},
	}
	r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.NativeTools = true
	r.Now = now
	r.SetForceClass(string(ClassEdit))

	if _, err := r.RunTask(context.Background(), "read three files"); err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if len(p.Requests) < 3 {
		t.Fatalf("got %d requests, want at least 3", len(p.Requests))
	}

	assertPrefixStable(t, p.Requests)

	// Message 1 is the stable pack: byte-identical on every request, with
	// no volatile section in it.
	for i, req := range p.Requests {
		if len(req.Messages) < 2 {
			t.Fatalf("request %d has %d messages, want at least 2", i, len(req.Messages))
		}
		m := req.Messages[1]
		if !strings.Contains(m.Content, "Project context pack:") || !strings.Contains(m.Content, "Project: marshal") {
			t.Fatalf("request %d message 1 is not the stable context pack: %.300q", i, m.Content)
		}
		if strings.Contains(m.Content, "Current Todos") {
			t.Fatalf("request %d stable pack contains the volatile todos: %.300q", i, m.Content)
		}
		if m.Content != p.Requests[0].Messages[1].Content {
			t.Fatalf("request %d message 1 differs from request 0:\nwas: %.300q\nnow: %.300q", i, p.Requests[0].Messages[1].Content, m.Content)
		}
	}

	last := p.Requests[len(p.Requests)-1].Messages
	if len(last) < 3 {
		t.Fatalf("last request has %d messages, want a workspace, a working-state and an interaction tail", len(last))
	}
	interaction := last[len(last)-1]
	if !interaction.Volatile || !strings.Contains(interaction.Content, "Current interaction state:") {
		t.Fatalf("last message must be the volatile interaction tail, got %+v", interaction)
	}
	tail := last[len(last)-2]
	if !tail.Volatile || !strings.Contains(tail.Content, "Current Todos") {
		t.Fatalf("second-to-last message must be the volatile working state with todos, got %+v", tail)
	}
	workspace := last[len(last)-3]
	if !workspace.Volatile || !strings.Contains(workspace.Content, "Current workspace:") {
		t.Fatalf("third-to-last message must be the volatile workspace tail, got %+v", workspace)
	}
	for i, m := range last[:len(last)-3] {
		if m.Volatile || strings.Contains(m.Content, "Current working state") || strings.Contains(m.Content, "Current workspace:") {
			t.Fatalf("message %d is a stale tail copy; exactly one of each tail message is allowed", i)
		}
	}
	// Review focus 2: the tail is wire-only and never reaches the transcript.
	for _, m := range state.Messages() {
		if strings.Contains(m.Content, "Current working state") || strings.Contains(m.Content, "Current interaction state:") || strings.Contains(m.Content, "Current workspace:") {
			t.Fatalf("working-state tail leaked into the session transcript: %q", m.Content)
		}
	}
}

func TestPromptPrefixStableAcrossStepsWithReasoning(t *testing.T) {
	reg := registry.New()
	registerFakeRead(t, reg, false)
	clock := time.Unix(1_000, 0)
	now := func() time.Time { return clock }
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{}, session.WithClock(now))
	// A stable pack so the run exercises stable + volatile sections together.
	state.SetContextPack(contextpack.Pack{
		Sections:   []contextpack.Section{{Kind: contextpack.SectionRepoCard, Title: "Repo Card", Content: "Project: marshal"}},
		TokenUsage: contextpack.TokenUsage{MaxTokens: 12000},
	})
	call := func(id, path string) []schema.ToolCall {
		return []schema.ToolCall{{ID: id, Name: "file.read", Args: json.RawMessage(`{"path":"` + path + `"}`)}}
	}
	statuses := []string{"pending", "in_progress", "completed"}
	p := &agenttest.ScriptedProvider{
		Responses:     []string{"", "", "", "Done."},
		Thinking:      []string{"step one plan", "step two plan", "", ""},
		ToolCalls:     [][]schema.ToolCall{call("c1", "a.go"), call("c2", "b.go"), call("c3", "c.go")},
		FinishReasons: []string{"tool_calls", "tool_calls", "tool_calls", "stop"},
		OnChat: func(idx int, _ schema.ChatRequest) {
			clock = clock.Add(2 * time.Minute)
			_ = state.SetTodos([]db.TodoItem{{Content: "read the files", Status: statuses[min(idx, len(statuses)-1)]}})
		},
	}
	r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.NativeTools = true
	r.Now = now
	r.SetForceClass(string(ClassEdit))

	if _, err := r.RunTask(context.Background(), "read three files"); err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if len(p.Requests) < 3 {
		t.Fatalf("got %d requests, want at least 3", len(p.Requests))
	}

	assertPrefixStable(t, p.Requests)
}

func TestWithWorkingStateDoesNotMutateInput(t *testing.T) {
	state := newTestState(t)
	_ = state.SetTodos([]db.TodoItem{{Content: "x", Status: "pending"}})
	r := NewRunner(&agenttest.ScriptedProvider{}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.mergeTodos(0)

	in := make([]schema.ChatMessage, 1, 4) // spare capacity: append must not write into it
	in[0] = schema.ChatMessage{Role: schema.RoleSystem, Content: "sys"}
	out := r.withWorkingState(in)

	if len(in) != 1 || len(out) != 4 {
		t.Fatalf("len(in)=%d len(out)=%d, want 1 and 4 (workspace + working state + interaction tail)", len(in), len(out))
	}
	if spare := in[:2][1]; spare.Volatile || spare.Content != "" {
		t.Fatalf("withWorkingState wrote into the caller's backing array: %+v", spare)
	}
	for i, msg := range out[1:] {
		if !msg.Volatile {
			t.Fatalf("tail message %d not marked Volatile: %+v", i, msg)
		}
	}
	if !strings.Contains(out[1].Content, "Current workspace:") {
		t.Fatalf("first tail message is not the workspace binding: %+v", out[1])
	}
	if !strings.Contains(out[3].Content, "Current interaction state:") {
		t.Fatalf("last tail message is not the interaction tuple: %+v", out[3])
	}
}

// TestInteractionChangeAppearsOnlyInWorkingTail pins the turn boundary: a
// mid-turn Ask/Act change must show up in the volatile tail while the
// turn-start system prompt and the transcript ahead of the tail stay
// byte-identical.
func TestInteractionChangeAppearsOnlyInWorkingTail(t *testing.T) {
	state := newTestState(t)
	r := NewRunner(&agenttest.ScriptedProvider{}, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.pinPromptAccess()

	messages := []schema.ChatMessage{
		r.systemPromptMessage(),
		{Role: schema.RoleUser, Content: "goal"},
		{Role: schema.RoleAssistant, Content: "first step"},
	}
	beforeSystem := messages[0].Content
	actRequest := r.withWorkingState(messages)

	before, err := state.ApplyInteraction(interaction.Patch{Mode: modePtr(interaction.ModeAsk)})
	if err != nil {
		t.Fatalf("ApplyInteraction(ask): %v", err)
	}
	askRequest := r.withWorkingState(messages)

	if len(messages) != 3 || messages[0].Content != beforeSystem {
		t.Fatalf("withWorkingState mutated the input messages: %+v", messages)
	}
	// The system prompt and every message ahead of the tail are unchanged.
	if len(askRequest) != len(actRequest) {
		t.Fatalf("tail length changed: act=%d ask=%d", len(actRequest), len(askRequest))
	}
	for i := 0; i < len(messages); i++ {
		if !sameMessage(actRequest[i], askRequest[i]) {
			t.Fatalf("message %d changed on a mid-turn interaction patch:\nact: %.300q\nask: %.300q", i, actRequest[i].Content, askRequest[i].Content)
		}
	}
	// The fresh authoritative tuple is the last, volatile message.
	tail := askRequest[len(askRequest)-1]
	if !tail.Volatile || !strings.Contains(tail.Content, "mode=Ask") {
		t.Fatalf("tail does not carry the fresh Ask tuple: %+v", tail)
	}
	if !strings.Contains(tail.Content, "revision="+strconv.FormatUint(before.Revision, 10)) {
		t.Fatalf("tail does not carry the revision %d: %q", before.Revision, tail.Content)
	}
}

// Plan-first rebuilds the wire after the planning call. The rebuilt system
// prompt must be byte-identical to the one the planning call sent: the
// rebuild used BuildSystemPromptWithAddendum, which silently dropped the
// narration addendum and the system-access rules.
func TestPlanFirstRebuildKeepsSystemPrompt(t *testing.T) {
	state := newTestState(t)
	state.SetContextPack(contextpack.Pack{
		Sections:   []contextpack.Section{{Kind: contextpack.SectionRepoCard, Title: "Repo Card", Content: "Project: marshal", EstimatedTokens: 4}},
		TokenUsage: contextpack.TokenUsage{MaxTokens: 12000, EstimatedTokens: 4},
	})
	p := &agenttest.ScriptedProvider{
		Responses:     []string{"1. look\n2. answer", "Done."},
		FinishReasons: []string{"stop", "stop"},
	}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.NativeTools = true
	r.NarrationPrompt = true
	r.PlanFirst = true
	r.SetForceClass(string(ClassEdit))

	if _, err := r.RunTask(context.Background(), "tidy the readme"); err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if len(p.Requests) < 2 {
		t.Fatalf("got %d requests, want plan + execution", len(p.Requests))
	}
	plan, exec := p.Requests[0].Messages[0], p.Requests[1].Messages[0]
	if plan.Content != exec.Content {
		t.Fatalf("system prompt changed between the planning call and execution:\nplan: %.200q\nexec: %.200q", plan.Content, exec.Content)
	}
}

// anchorIndex returns the index of the single CacheAnchor message, failing
// the test when there is not exactly one.
func anchorIndex(t *testing.T, msgs []schema.ChatMessage) int {
	t.Helper()
	idx, n := -1, 0
	for i, m := range msgs {
		if m.CacheAnchor {
			idx, n = i, n+1
		}
	}
	if n != 1 {
		t.Fatalf("want exactly one CacheAnchor message, got %d", n)
	}
	return idx
}

// skillFixture is a small installed-skill roster. It carries no embedder:
// skill hints are gone, so nothing ranks these against the goal.
func skillFixture() []skills.Skill {
	return []skills.Skill{
		{Name: "tdd", Description: "test-driven development workflow"},
		{Name: "cooking", Description: "recipes for dinner"},
		{Name: "lint", Description: "bulk lint fixing"},
	}
}

// No request may carry a per-turn skill suggestion message. Edit-class
// turns used to get TDD/verification suggestions from class defaults even
// without an embedder; this pins that the whole mechanism is gone and the
// goal directly follows the cache anchor.
func TestNoSkillHintMessageOnWire(t *testing.T) {
	idx := skills.NewIndex()
	for _, c := range skillFixture() {
		idx.Set(c.Name, c)
	}
	idx.Set("test-driven-development", skills.Skill{Name: "test-driven-development", Description: "tests first"})
	idx.Set("verification-before-completion", skills.Skill{Name: "verification-before-completion", Description: "verify"})
	p := &agenttest.ScriptedProvider{Responses: []string{"First answer.", "Second answer."}, FinishReasons: []string{"stop", "stop"}}
	state := newTestState(t)
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.NativeTools = true
	r.SkillIndex = idx
	r.SetForceClass(string(ClassEdit))

	const goal = "fix the flaky test"
	for i := 0; i < 2; i++ {
		if err := r.Run(context.Background(), goal); err != nil {
			t.Fatalf("Run %d: %v", i, err)
		}
	}
	for k, req := range p.Requests {
		for _, m := range req.Messages {
			if strings.HasPrefix(m.Content, "Skill suggestions for this request") {
				t.Fatalf("request %d carried a skill hint message", k)
			}
		}
	}
	first := p.Requests[len(p.Requests)-1].Messages
	a := anchorIndex(t, first)
	if a+1 >= len(first) || first[a+1].Role != schema.RoleUser || first[a+1].Content != goal {
		t.Fatalf("goal must directly follow the anchor; got %#v", first[a:])
	}
}

// TestCrossTurnStableRegionIsAppendOnly pins follow-up item 1 (design
// followups-design.md §1). Everything up to and including turn N's
// CacheAnchor (system prompt, stable pack, skill bodies, replayed history)
// must open turn N+1's first request unchanged. That is what lets an
// automatic prefix cache, and Anthropic's anchor breakpoint, reuse a turn's
// history on the next turn.
func TestCrossTurnStableRegionIsAppendOnly(t *testing.T) {
	candidates := skillFixture()
	idx := skills.NewIndex()
	for _, c := range candidates {
		idx.Set(c.Name, c)
	}
	state := newTestState(t)
	state.SetContextPack(contextpack.Pack{
		Sections:   []contextpack.Section{{Kind: contextpack.SectionRepoCard, Title: "Repo Card", Content: "Project: marshal", EstimatedTokens: 4}},
		TokenUsage: contextpack.TokenUsage{MaxTokens: 12000, EstimatedTokens: 4},
	})
	p := &agenttest.ScriptedProvider{
		Responses:     []string{"Answer one.", "Answer two.", "Answer three."},
		FinishReasons: []string{"stop", "stop", "stop"},
	}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.NativeTools = true
	r.SkillIndex = idx
	r.SetForceClass(string(ClassQuestion))

	const goal = "fix the flaky test"
	var firsts []schema.ChatRequest
	for i := 0; i < 3; i++ {
		start := len(p.Requests)
		if err := r.Run(context.Background(), goal); err != nil {
			t.Fatalf("Run %d: %v", i, err)
		}
		firsts = append(firsts, p.Requests[start])
	}

	for k, req := range firsts {
		a := anchorIndex(t, req.Messages)
		if a+1 >= len(req.Messages) || req.Messages[a+1].Content != goal {
			t.Fatalf("turn %d: the goal must directly follow the anchor (index %d)", k+1, a)
		}
	}
	for k := 1; k < len(firsts); k++ {
		prev, cur := firsts[k-1].Messages, firsts[k].Messages
		pa, ca := anchorIndex(t, prev), anchorIndex(t, cur)
		if ca <= pa {
			t.Fatalf("turn %d anchor (index %d) must sit after turn %d's (index %d): the region grows each turn", k+1, ca, k, pa)
		}
		for j := 0; j <= pa; j++ {
			if !sameMessage(prev[j], cur[j]) {
				t.Fatalf("turn %d rewrote message %d of turn %d's stable region:\nwas: %.200q\nnow: %.200q", k+1, j, k, prev[j].Content, cur[j].Content)
			}
		}
		if len(firsts[k].Tools) != len(firsts[k-1].Tools) {
			t.Fatalf("tool definitions changed between turns %d and %d", k, k+1)
		}
		for i := range firsts[k].Tools {
			if firsts[k].Tools[i].Name != firsts[k-1].Tools[i].Name || string(firsts[k].Tools[i].Parameters) != string(firsts[k-1].Tools[i].Parameters) {
				t.Fatalf("tool definition %d changed between turns %d and %d", i, k, k+1)
			}
		}
	}
}

// TestBudgetLineDoesNotBreakPrefixStability is the guard on where the live
// budget numbers live. The line changes every request; if it sat in the
// system prompt it would rewrite the prefix and kill the provider prompt
// cache. Here the used count genuinely differs between requests (each tool
// round trip adds messages) and the prefix must not move.
func TestBudgetLineDoesNotBreakPrefixStability(t *testing.T) {
	reg := registry.New()
	registerFakeRead(t, reg, false)
	state := newTestState(t)
	state.SetContextPack(contextpack.Pack{
		Sections:   []contextpack.Section{{Kind: contextpack.SectionRepoCard, Title: "Repo Card", Content: "Project: marshal", EstimatedTokens: 4}},
		TokenUsage: contextpack.TokenUsage{MaxTokens: 12000},
	})
	// A known window is what makes the line render at all. It comes from the
	// route, not from SetTurnBudget: RunTask recomputes the budget from the
	// resolved route and would overwrite anything set beforehand.
	call := func(id, path string) []schema.ToolCall {
		return []schema.ToolCall{{ID: id, Name: "file.read", Args: json.RawMessage(`{"path":"` + path + `"}`)}}
	}
	p := &agenttest.ScriptedProvider{
		Responses:     []string{"", "", "Done."},
		ToolCalls:     [][]schema.ToolCall{call("c1", "a.go"), call("c2", "b.go")},
		FinishReasons: []string{"tool_calls", "tool_calls", "stop"},
	}
	r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	r.RouteResolver = &staticResolver{route: routing.Route{
		Preset: routing.ModelSpec{Provider: "test", Model: "test-model", ContextWindow: 65536, MaxOutputTokens: 8192},
	}}
	r.NativeTools = true
	r.SetForceClass(string(ClassEdit))

	if _, err := r.RunTask(context.Background(), "read two files"); err != nil {
		t.Fatalf("RunTask: %v", err)
	}
	if len(p.Requests) < 2 {
		t.Fatalf("got %d requests, want at least 2", len(p.Requests))
	}

	assertPrefixStable(t, p.Requests)

	// The line must actually be present and must actually change: a test
	// that passes because the feature is inert proves nothing.
	var lines []string
	for i, req := range p.Requests {
		msgs := req.Messages
		// The volatile tail carries more than one message once the interaction
		// tuple rides along behind the working state, so locate the budget line
		// within the tail instead of assuming it is the final message.
		var budget *schema.ChatMessage
		for j := len(msgs) - 1; j >= 0; j-- {
			if !msgs[j].Volatile {
				break
			}
			if strings.HasPrefix(msgs[j].Content, "Context budget:") {
				budget = &msgs[j]
				break
			}
		}
		if budget == nil {
			t.Fatalf("request %d has no budget line in its volatile tail, got %+v", i, msgs[len(msgs)-1])
		}
		if !strings.Contains(budget.Content, "65536 window") || !strings.Contains(budget.Content, "compaction at 47513") {
			t.Fatalf("request %d budget line carries the wrong window/threshold: %q", i, budget.Content)
		}
		lines = append(lines, strings.SplitN(budget.Content, "\n", 2)[0])
	}
	distinct := map[string]bool{}
	for _, l := range lines {
		distinct[l] = true
	}
	if len(distinct) < 2 {
		t.Fatalf("used count never moved across requests, so the test proves nothing about prefix stability: %v", lines)
	}
}

// Review focus 3: a wire rebuilt by compaction carries exactly one anchor,
// with the goal directly after it.
func TestHandoffWireGoalFollowsAnchor(t *testing.T) {
	idx := skills.NewIndex()
	for _, c := range skillFixture() {
		idx.Set(c.Name, c)
	}
	p := &agenttest.ScriptedProvider{Responses: []string{"progress summary"}}
	r := NewRunner(p, registry.New(), policy.NewEngine(&config.Config{}, nil), newTestState(t), "test-model")
	r.SkillIndex = idx

	old := []schema.ChatMessage{
		{Role: schema.RoleSystem, Content: "sys"},
		{Role: schema.RoleUser, Content: "fix the bug"},
	}
	fresh, err := r.summarizeAndContinue(context.Background(), p, "test-model", old, "fix the bug", nil)
	if err != nil {
		t.Fatalf("summarizeAndContinue: %v", err)
	}
	a := anchorIndex(t, fresh)
	if a+1 >= len(fresh) || fresh[a+1].Content != "fix the bug" {
		t.Fatalf("goal must directly follow the anchor (index %d): %#v", a, fresh[a:])
	}
}

// Review focus 4: replacing the pack keeps its anchor; removing it moves the
// anchor to the previous message.
func TestSetContextPackMessageKeepsAnchor(t *testing.T) {
	r := NewRunner(&agenttest.ScriptedProvider{}, registry.New(), policy.NewEngine(&config.Config{}, nil), newTestState(t), "test-model")
	r.contextPackMsgIndex = -1
	stable := contextpack.Pack{Sections: []contextpack.Section{{Kind: contextpack.SectionRepoCard, Title: "Repo Card", Content: "Project: marshal"}}}

	msgs := r.setContextPackMessage([]schema.ChatMessage{{Role: schema.RoleSystem, Content: "sys"}}, stable)
	markCacheAnchor(msgs)
	if !msgs[1].CacheAnchor {
		t.Fatalf("fixture: anchor should be on the pack message, got %+v", msgs)
	}
	msgs = r.setContextPackMessage(msgs, stable)
	if !msgs[1].CacheAnchor {
		t.Fatal("replacing the pack message dropped the anchor")
	}
	msgs = r.setContextPackMessage(msgs, contextpack.Pack{})
	if len(msgs) != 1 || !msgs[0].CacheAnchor {
		t.Fatalf("removing the anchored pack must move the anchor to the previous message, got %+v", msgs)
	}
}
