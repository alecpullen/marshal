package extagent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/viewmodel"
)

// fixture is one turn's transcript over a fresh session whose only message is
// the prompt that opened it.
type fixture struct {
	tr  *transcript
	st  *session.State
	dir string
	clk *clock
}

// clock is the fixture's time, so a test can move it.
type clock struct{ at time.Time }

func (c *clock) now() time.Time { return c.at }

func newFixture(t *testing.T) *fixture {
	t.Helper()
	clk := &clock{at: time.Unix(1000, 0)}
	dir := t.TempDir()
	st := session.New(config.Default(), dir, clk.at, session.Persistence{}, session.WithClock(clk.now))
	st.AddMessage(session.RoleUser, "go", session.ContentTypePlain)
	return &fixture{
		tr:  newTranscript(st, "Claude Code", clk.now),
		st:  st,
		dir: dir,
		clk: clk,
	}
}

// update sends one update value, as the agent's notification would.
func (f *fixture) update(t *testing.T, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal update: %v", err)
	}
	f.tr.update(raw)
}

func (f *fixture) updateRaw(v string) { f.tr.update(json.RawMessage(v)) }

func (f *fixture) text(t *testing.T, s string) {
	t.Helper()
	f.update(t, map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": s}})
}

func (f *fixture) thought(t *testing.T, s string) {
	t.Helper()
	f.update(t, map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": s}})
}

// toolCall opens a call.
func (f *fixture) toolCall(t *testing.T, id, kind, title string, extra map[string]any) {
	t.Helper()
	v := map[string]any{"sessionUpdate": "tool_call", "toolCallId": id, "kind": kind, "title": title}
	for k, val := range extra {
		v[k] = val
	}
	f.update(t, v)
}

// endCall finishes a call with the given status.
func (f *fixture) endCall(t *testing.T, id, status string, extra map[string]any) {
	t.Helper()
	v := map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": id, "status": status}
	for k, val := range extra {
		v[k] = val
	}
	f.update(t, v)
}

// nodes is the projection of the fixture's session.
func (f *fixture) nodes() []*viewmodel.Node {
	return viewmodel.Build(viewmodel.Snapshot{
		Items:       f.st.Transcript(),
		Steps:       f.st.Steps(),
		Todos:       f.st.Todos(),
		ActiveTools: f.st.ActiveToolCalls(),
		InProgress:  f.st.InProgress(),
		Now:         f.clk.now(),
	})
}

// countKind is how many nodes of a kind the projection holds.
func (f *fixture) countKind(kind viewmodel.Kind) int {
	var walk func(nodes []*viewmodel.Node) int
	walk = func(nodes []*viewmodel.Node) int {
		n := 0
		for _, node := range nodes {
			if node.Kind == kind {
				n++
			}
			n += walk(node.Children)
		}
		return n
	}
	return walk(f.nodes())
}

// TestTextBecomesTheFinalAnswer: a turn that ended writes its text as the
// answer, and the projection draws exactly one final node.
func TestTextBecomesTheFinalAnswer(t *testing.T) {
	f := newFixture(t)
	f.text(t, "All done.")
	f.text(t, " The build is green.")

	last := f.tr.finish(turnEnded)

	msgs := f.st.Messages()
	final := msgs[len(msgs)-1]
	if final.Role != session.RoleAssistant || !final.Final {
		t.Fatalf("last message = %+v, want the assistant's final answer", final)
	}
	if final.Content != "All done. The build is green." {
		t.Fatalf("final content = %q", final.Content)
	}
	if last != final.DBID {
		t.Fatalf("finish returned %d, want the newest message's DBID %d", last, final.DBID)
	}
	if got := f.countKind(viewmodel.KindFinal); got != 1 {
		t.Fatalf("projection has %d final nodes, want 1", got)
	}
}

// TestTextBeforeAToolBecomesNarration: what the agent says before a call is
// narration, not the answer.
func TestTextBeforeAToolBecomesNarration(t *testing.T) {
	f := newFixture(t)
	f.text(t, "Reading a.go.")
	f.toolCall(t, "c1", "read", "Read a file", map[string]any{
		"locations": []any{map[string]any{"path": f.dir + "/a.go"}},
	})

	msgs := f.st.Messages()
	last := msgs[len(msgs)-1]
	if last.ContentType != session.ContentTypeNarration {
		t.Fatalf("last message type = %q, want narration", last.ContentType)
	}
	if last.Content != "Reading a.go." {
		t.Fatalf("narration = %q", last.Content)
	}
	if last.StepID == 0 {
		t.Fatal("narration belongs to no step")
	}
}

// TestTextAfterAToolOpensANewStep: prose after a call finished is a new
// response, so it opens a step of its own.
func TestTextAfterAToolOpensANewStep(t *testing.T) {
	f := newFixture(t)
	f.text(t, "Reading a.go.")
	f.toolCall(t, "c1", "read", "Read a file", nil)
	f.endCall(t, "c1", "completed", nil)
	f.text(t, "Now the answer.")

	if got := len(f.st.Steps()); got != 2 {
		t.Fatalf("%d steps, want 2 (the call's, then the answer's)", got)
	}
}

// TestAThoughtStreams: reasoning is the session's in-progress thinking, not
// text of the answer.
func TestAThoughtStreams(t *testing.T) {
	f := newFixture(t)
	f.thought(t, "Let me ")
	f.thought(t, "look first.")

	if got := f.st.InProgress().Reasoning; got != "Let me look first." {
		t.Fatalf("in-progress reasoning = %q", got)
	}
	if got := len(f.st.Steps()); got != 1 {
		t.Fatalf("%d steps, want 1", got)
	}
	for _, m := range f.st.Messages() {
		if strings.Contains(m.Content, "look first") {
			t.Fatalf("reasoning was written as a message: %q", m.Content)
		}
	}
}

// TestAToolCallIsActiveThenRecorded: a call runs as an active call and becomes
// one audit row when it finishes.
func TestAToolCallIsActiveThenRecorded(t *testing.T) {
	f := newFixture(t)
	f.toolCall(t, "c1", "read", "Read a file", map[string]any{
		"locations": []any{map[string]any{"path": f.dir + "/a.go"}},
	})

	active := f.st.ActiveToolCalls()
	if len(active) != 1 {
		t.Fatalf("%d active calls, want 1", len(active))
	}
	if active[0].Name != "ext.read" {
		t.Fatalf("active call name = %q, want ext.read", active[0].Name)
	}
	if !strings.Contains(active[0].Args, `"path":"`+f.dir+`/a.go"`) {
		t.Fatalf("active call args = %q", active[0].Args)
	}

	f.clk.at = f.clk.at.Add(2 * time.Second)
	f.endCall(t, "c1", "completed", map[string]any{
		"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "package a"}}},
	})

	if got := f.st.ActiveToolCalls(); len(got) != 0 {
		t.Fatalf("%d calls still active after finishing", len(got))
	}
	log := f.st.AuditLog()
	if len(log) != 1 {
		t.Fatalf("%d audit rows, want 1", len(log))
	}
	ev := log[0]
	if ev.ToolName != "ext.read" {
		t.Fatalf("tool name = %q, want ext.read", ev.ToolName)
	}
	if ev.ResultContent != "package a" {
		t.Fatalf("content = %q", ev.ResultContent)
	}
	if ev.Duration != 2*time.Second {
		t.Fatalf("duration = %s, want 2s", ev.Duration)
	}
	if ev.StepID == 0 || ev.ToolCallID != "c1" {
		t.Fatalf("row = %+v, want the call's step and id", ev)
	}
	if strings.Contains(string(ev.Args), "package a") {
		t.Fatalf("args hold the content: %s", ev.Args)
	}
}

// TestAToolCallIsRecordedOnce: a second completion writes nothing.
func TestAToolCallIsRecordedOnce(t *testing.T) {
	f := newFixture(t)
	f.toolCall(t, "c1", "read", "Read a file", nil)
	f.endCall(t, "c1", "completed", nil)
	f.endCall(t, "c1", "completed", nil)

	if got := len(f.st.AuditLog()); got != 1 {
		t.Fatalf("%d audit rows, want 1", got)
	}
}

// TestADiffBecomesAUnifiedDiff: a diff block's two sides become a unified
// diff headed by its path.
func TestADiffBecomesAUnifiedDiff(t *testing.T) {
	f := newFixture(t)
	f.toolCall(t, "c1", "edit", "Edit a file", nil)
	f.endCall(t, "c1", "completed", map[string]any{
		"content": []any{map[string]any{
			"type":    "diff",
			"path":    "a.txt",
			"oldText": "one\ntwo",
			"newText": "one\nthree",
		}},
	})

	log := f.st.AuditLog()
	if len(log) != 1 {
		t.Fatalf("%d audit rows, want 1", len(log))
	}
	content := log[0].ResultContent
	for _, want := range []string{"--- a/a.txt", "+++ b/a.txt", "@@", "-two", "+three"} {
		if !strings.Contains(content, want) {
			t.Fatalf("diff does not hold %q:\n%s", want, content)
		}
	}
}

// TestLongContentIsTruncated: a call's content is cut at 64 KiB.
func TestLongContentIsTruncated(t *testing.T) {
	f := newFixture(t)
	f.toolCall(t, "c1", "execute", "Run a command", nil)
	f.endCall(t, "c1", "completed", map[string]any{
		"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": strings.Repeat("x", 70<<10)}}},
	})

	log := f.st.AuditLog()
	if len(log) != 1 {
		t.Fatalf("%d audit rows, want 1", len(log))
	}
	content := log[0].ResultContent
	if !strings.HasSuffix(content, "\n[output truncated]") {
		t.Fatalf("content does not end with the truncation marker")
	}
	if want := (64 << 10) + len("\n[output truncated]"); len(content) != want {
		t.Fatalf("content is %d bytes, want %d", len(content), want)
	}
}

// TestTruncationKeepsRunesWhole: content cut at the 64 KiB bound never ends
// with half a rune, so what the session records is always valid UTF-8.
func TestTruncationKeepsRunesWhole(t *testing.T) {
	f := newFixture(t)
	// The byte at the cut is the second of the two a two-byte rune has, which
	// a cut that trusts the byte offset would split.
	content := strings.Repeat("a", maxToolContent-1) + "é" + strings.Repeat("b", 1<<10)
	f.toolCall(t, "c1", "execute", "Run a command", nil)
	f.endCall(t, "c1", "completed", map[string]any{
		"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": content}}},
	})

	log := f.st.AuditLog()
	if len(log) != 1 {
		t.Fatalf("%d audit rows, want 1", len(log))
	}
	recorded := log[0].ResultContent
	if !utf8.ValidString(recorded) {
		t.Fatalf("the recorded content is not valid UTF-8: the cut split a rune (%q)", recorded[len(recorded)-8:])
	}
	if !strings.HasSuffix(recorded, truncationMarker) {
		t.Fatalf("content does not end with the truncation marker")
	}
	// The cut backs up over the rune's first byte, so one byte less than the
	// bound survives.
	if want := maxToolContent - 1 + len(truncationMarker); len(recorded) != want {
		t.Fatalf("content is %d bytes, want %d: the cut did not back up to the rune's first byte", len(recorded), want)
	}
}

// TestRawInputIsNotCopied: the engine keeps its own arguments, never the
// agent's rawInput as it came.
func TestRawInputIsNotCopied(t *testing.T) {
	f := newFixture(t)
	f.toolCall(t, "c1", "execute", "Run the tests", map[string]any{
		"rawInput": map[string]any{
			"command": "go test ./...",
			"env":     map[string]any{"SECRET": "value"},
			"extra":   "not ours",
		},
	})
	f.endCall(t, "c1", "completed", nil)

	log := f.st.AuditLog()
	if len(log) != 1 {
		t.Fatalf("%d audit rows, want 1", len(log))
	}
	args := string(log[0].Args)
	if !strings.Contains(args, `"command":"go test ./..."`) {
		t.Fatalf("args lost the command: %s", args)
	}
	for _, unwanted := range []string{"extra", "not ours", "SECRET", "rawInput"} {
		if strings.Contains(args, unwanted) {
			t.Fatalf("args hold %q: %s", unwanted, args)
		}
	}
}

// TestRawInputCommandReadsCommandLine: Antigravity names the command
// CommandLine, and the engine reads it as it reads any other.
func TestRawInputCommandReadsCommandLine(t *testing.T) {
	// The exact rawInput the trial saw.
	antigravity := `{"CommandLine": "touch b.txt", "WaitMsBeforeAsync": 5000, "toolSummary": "Run a command"}`
	if got := rawInputCommand(json.RawMessage(antigravity)); got != "touch b.txt" {
		t.Fatalf("rawInputCommand(antigravity) = %q, want touch b.txt", got)
	}
	if got := rawInputCommand(json.RawMessage(`{"command": "go test ./..."}`)); got != "go test ./..." {
		t.Fatalf("rawInputCommand(command) = %q, want go test ./...", got)
	}
	// A value that is not a string counts as absent.
	if got := rawInputCommand(json.RawMessage(`{"CommandLine": 5}`)); got != "" {
		t.Fatalf("rawInputCommand(number) = %q, want empty", got)
	}
	// Two that disagree answer nothing, so a person is asked.
	if got := rawInputCommand(json.RawMessage(`{"command": "ls", "CommandLine": "rm -rf ."}`)); got != "" {
		t.Fatalf("rawInputCommand(disagreeing) = %q, want empty", got)
	}
	// Two that agree are the command.
	if got := rawInputCommand(json.RawMessage(`{"command": "ls", "CommandLine": "ls"}`)); got != "ls" {
		t.Fatalf("rawInputCommand(agreeing) = %q, want ls", got)
	}
}

// TestMarshalsToolIsKnownForAntigravity: an Antigravity MCP call is read from
// the update's own name and rawInput, with the exact body the trial saw.
func TestMarshalsToolIsKnownForAntigravity(t *testing.T) {
	f := newFixture(t)
	f.tr.kind = "antigravity"
	f.tr.serverName = "marshal"
	f.tr.marshal = true
	f.update(t, map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "c1",
		"name":          "call_mcp_tool",
		"kind":          "execute",
		"title":         "Call tool",
		"rawInput": map[string]any{
			"Arguments":  map[string]any{},
			"ServerName": "marshal",
			"ToolName":   "marshal_probe",
		},
	})

	active := f.st.ActiveToolCalls()
	if len(active) != 1 {
		t.Fatalf("%d active calls, want 1", len(active))
	}
	if active[0].Name != "marshal_probe" {
		t.Fatalf("active call name = %q, want marshal_probe", active[0].Name)
	}
	f.endCall(t, "c1", "completed", nil)
	log := f.st.AuditLog()
	if len(log) != 1 || log[0].ToolName != "marshal_probe" {
		t.Fatalf("audit rows = %+v, want one marshal_probe row", log)
	}
}

// TestARepeatedCallMCPToolKeepsTheResolvedName: an update repeating
// call_mcp_tool without rawInput does not undo the name the call resolved to.
func TestARepeatedCallMCPToolKeepsTheResolvedName(t *testing.T) {
	f := newFixture(t)
	f.tr.kind = "antigravity"
	f.tr.serverName = "marshal"
	f.tr.marshal = true
	f.update(t, map[string]any{
		"sessionUpdate": "tool_call",
		"toolCallId":    "c1",
		"name":          "call_mcp_tool",
		"kind":          "execute",
		"title":         "Call tool",
		"rawInput": map[string]any{
			"Arguments":  map[string]any{},
			"ServerName": "marshal",
			"ToolName":   "marshal_probe",
		},
	})
	f.endCall(t, "c1", "completed", map[string]any{"name": "call_mcp_tool"})
	log := f.st.AuditLog()
	if len(log) != 1 || log[0].ToolName != "marshal_probe" {
		t.Fatalf("audit rows = %+v, want one marshal_probe row", log)
	}
}

// TestAntigravityStepsAreThePlan: update_steps carries the agent's own list,
// shown as the session's plan, with done read as completed.
func TestAntigravityStepsAreThePlan(t *testing.T) {
	f := newFixture(t)
	f.tr.kind = "antigravity"
	f.update(t, map[string]any{
		"sessionUpdate": "update_steps",
		"steps": []any{
			map[string]any{"status": "done", "title": "One"},
			map[string]any{"status": "in_progress", "title": "Two"},
			map[string]any{"status": "pending", "title": "Three"},
		},
	})
	want := []struct {
		id, content, status string
	}{
		{"0", "One", "completed"},
		{"1", "Two", "in_progress"},
		{"2", "Three", "pending"},
	}
	todos := f.st.Todos()
	if len(todos) != len(want) {
		t.Fatalf("%d todos, want %d: %+v", len(todos), len(want), todos)
	}
	for i, w := range want {
		if todos[i].ID != w.id || todos[i].Content != w.content || todos[i].Status != w.status {
			t.Errorf("todo %d = %+v, want %+v", i, todos[i], w)
		}
	}
}

// TestAPlanBecomesTodos: the agent's plan is the session's task list.
func TestAPlanBecomesTodos(t *testing.T) {
	f := newFixture(t)
	f.update(t, map[string]any{
		"sessionUpdate": "plan",
		"entries": []any{
			map[string]any{"content": "One", "status": "pending"},
			map[string]any{"content": "Two", "status": "in_progress"},
			map[string]any{"content": "Three", "status": "completed"},
			map[string]any{"content": "Four", "status": "somewhere else"},
		},
	})

	want := []struct {
		id, content, status string
	}{
		{"0", "One", "pending"},
		{"1", "Two", "in_progress"},
		{"2", "Three", "completed"},
		{"3", "Four", "pending"},
	}
	todos := f.st.Todos()
	if len(todos) != len(want) {
		t.Fatalf("%d todos, want %d: %+v", len(todos), len(want), todos)
	}
	for i, w := range want {
		if todos[i].ID != w.id || todos[i].Content != w.content || todos[i].Status != w.status {
			t.Errorf("todo %d = %+v, want %+v", i, todos[i], w)
		}
	}
}

// TestUsageIsShown: a usage update says how much of the window the turn used.
func TestUsageIsShown(t *testing.T) {
	f := newFixture(t)
	f.update(t, map[string]any{"sessionUpdate": "usage_update", "used": 1234, "size": 200000})

	used, window := f.st.TurnUsage()
	if used != 1234 || window != 200000 {
		t.Fatalf("usage = %d of %d, want 1234 of 200000", used, window)
	}

	// A zero leaves what is known.
	f.update(t, map[string]any{"sessionUpdate": "usage_update", "used": 0, "size": 0})
	if used, window := f.st.TurnUsage(); used != 1234 || window != 200000 {
		t.Fatalf("a zero update changed the usage to %d of %d", used, window)
	}
}

// TestACancelledTurnHasNoFinalAnswer: a cancelled turn's prose stands as
// narration, so nothing reads it as a report.
func TestACancelledTurnHasNoFinalAnswer(t *testing.T) {
	f := newFixture(t)
	f.text(t, "Halfway there.")
	f.toolCall(t, "c1", "execute", "Run the tests", map[string]any{"rawInput": map[string]any{"command": "go test ./..."}})

	f.tr.finish(turnCancelled)

	for _, m := range f.st.Messages() {
		if m.Final {
			t.Fatalf("a cancelled turn wrote a final answer: %q", m.Content)
		}
	}
	msgs := f.st.Messages()
	if last := msgs[len(msgs)-1]; last.ContentType != session.ContentTypeNarration || last.Content != "Halfway there." {
		t.Fatalf("last message = %+v, want the prose as narration", last)
	}
	log := f.st.AuditLog()
	if len(log) != 1 || log[0].Error != "cancelled" {
		t.Fatalf("open call = %+v, want one row failed as cancelled", log)
	}
	if got := f.countKind(viewmodel.KindFinal); got != 0 {
		t.Fatalf("projection has %d final nodes, want none", got)
	}

	// The same with prose that no tool call has flushed: this is the case that
	// exercises the guard keeping a cancelled turn's open text as narration
	// rather than writing it with AddMessageFinal.
	open := newFixture(t)
	open.text(t, "Halfway there.")
	open.tr.finish(turnCancelled)
	for _, m := range open.st.Messages() {
		if m.Final {
			t.Fatalf("a cancelled turn wrote a final answer: %q", m.Content)
		}
	}
	opened := open.st.Messages()
	if last := opened[len(opened)-1]; last.ContentType != session.ContentTypeNarration || last.Content != "Halfway there." {
		t.Fatalf("open text = %+v, want the prose as narration", last)
	}
}

// TestALostTurnHasNoFinalAnswer: the same for a turn whose connection died.
func TestALostTurnHasNoFinalAnswer(t *testing.T) {
	f := newFixture(t)
	f.text(t, "Halfway there.")
	f.toolCall(t, "c1", "read", "Read a file", nil)

	f.tr.finish(turnLost)

	for _, m := range f.st.Messages() {
		if m.Final {
			t.Fatalf("a lost turn wrote a final answer: %q", m.Content)
		}
	}
	log := f.st.AuditLog()
	if len(log) != 1 || log[0].Error != "the agent stopped before this call finished" {
		t.Fatalf("open call = %+v, want one row failed as stopped", log)
	}
	if got := f.countKind(viewmodel.KindFinal); got != 0 {
		t.Fatalf("projection has %d final nodes, want none", got)
	}
}

// TestAnUnknownUpdateIsIgnored: an update the engine does not read, and one
// that does not decode, are both dropped without failing the turn.
func TestAnUnknownUpdateIsIgnored(t *testing.T) {
	f := newFixture(t)
	before := len(f.st.Messages())

	f.update(t, map[string]any{"sessionUpdate": "something_new", "text": "hello"})
	f.updateRaw(`{"sessionUpdate":"agent_message_chunk","content":"not a block"}`)
	f.updateRaw(`not json at all`)

	if got := len(f.st.Messages()); got != before {
		t.Fatalf("%d messages, want the %d the turn started with", got, before)
	}
	if got := len(f.st.Steps()); got != 0 {
		t.Fatalf("%d steps, want none", got)
	}
	if got := len(f.st.AuditLog()); got != 0 {
		t.Fatalf("%d audit rows, want none", got)
	}
}

// TestSecretsAreRedacted: nothing written to the session carries a secret.
func TestSecretsAreRedacted(t *testing.T) {
	const secret = "API_KEY=" + testSecret
	f := newFixture(t)
	f.text(t, "I used "+secret+".")
	f.toolCall(t, "c1", "execute", "Run "+secret, map[string]any{"rawInput": map[string]any{"command": "echo " + secret}})
	f.endCall(t, "c1", "completed", map[string]any{
		"content": []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": "printed " + secret}}},
	})

	f.tr.finish(turnEnded)

	for _, m := range f.st.Messages() {
		if strings.Contains(m.Content, testSecret) {
			t.Fatalf("a message carries the secret: %q", m.Content)
		}
	}
	log := f.st.AuditLog()
	if len(log) != 1 {
		t.Fatalf("%d audit rows, want 1", len(log))
	}
	if strings.Contains(string(log[0].Args), testSecret) || strings.Contains(log[0].ResultContent, testSecret) {
		t.Fatalf("the call carries the secret: args %s, content %q", log[0].Args, log[0].ResultContent)
	}
}
