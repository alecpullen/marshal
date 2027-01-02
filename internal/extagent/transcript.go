package extagent

import (
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/redact"
	"marshal/internal/tools/patch"
	"marshal/internal/tools/registry"
)

// turnOutcome is how a turn ended, which decides what becomes of the text and
// calls it left open.
type turnOutcome int

const (
	turnEnded turnOutcome = iota
	turnCancelled
	turnLost
)

// toolCall is one call as the updates so far describe it.
type toolCall struct {
	ID, Kind, Title, Command string
	// Name is the tool's own name, from the adapter's _meta, when it said.
	Name  string
	Paths []string
	Diff  string
	// Server is the MCP server an Antigravity call names in its rawInput, ""
	// when it names none.
	Server string
}

// transcript writes one turn's updates into the session. Its methods run on
// the connection's read goroutine and never call back into the connection.
type transcript struct {
	state  *session.State
	title  string
	now    func() time.Time
	logger *slog.Logger
	// onOptions is told the agent options a config_option_update carries, so a
	// change the agent makes itself is seen. It runs on the read goroutine and
	// must not block on the connection.
	onOptions func([]acpwire.AgentOption)
	// kind is the agent's limits form, used to read its _meta tool name.
	kind string
	// serverName is what this engine calls Marshal's MCP server, used to read
	// an Antigravity MCP call's server name.
	serverName string
	// limited reports that this turn is held to Marshal's tools: a call that is
	// not one of them is reported to onViolation.
	limited     bool
	onViolation func(name string)
	// marshal reports that this session is given Marshal's tool server, so a
	// call of one of its tools is shown under its own name.
	marshal bool

	// mu guards calls, order and the mode fields, which known and agentMode
	// read from another goroutine. update and finish hold it for the whole of
	// their work: they run on the read goroutine, and nothing they call comes
	// back here.
	mu    sync.Mutex
	calls map[string]*callState
	order []string

	// askedModeID is the mode the engine last asked the agent to change to.
	// agentModeID is a mode the agent reported without being asked, kept so
	// the session can follow it.
	askedModeID string
	agentModeID string

	// The open step. Only update and finish touch these, always under mu.
	step     session.StepID
	toolDone bool // a call of the open step has finished
	text     strings.Builder
}

// callState is one tool call as the updates so far describe it, plus what the
// session needs to record it once it finishes.
type callState struct {
	call     toolCall
	rawInput json.RawMessage
	content  string // rendered content blocks
	started  time.Time
	step     session.StepID
	finished bool
}

// newTranscript builds the writer for one turn. now is the clock its durations
// and rows are stamped from; the engine passes the one its Deps were given.
func newTranscript(state *session.State, title string, now func() time.Time) *transcript {
	if now == nil {
		now = time.Now
	}
	return &transcript{
		state:  state,
		title:  title,
		now:    now,
		logger: slog.Default(),
		calls:  map[string]*callState{},
	}
}

// maxToolContent is how much of a call's content the session keeps.
const maxToolContent = 64 << 10

// truncationMarker says the content was cut.
const truncationMarker = "\n[output truncated]"

// extToolNames maps a kind the agent reports to the name its row carries. A
// kind outside the table — switch_mode included, and a missing kind — is
// ext.other.
var extToolNames = map[string]string{
	"read":    "ext.read",
	"edit":    "ext.edit",
	"delete":  "ext.delete",
	"move":    "ext.move",
	"search":  "ext.search",
	"execute": "ext.execute",
	"think":   "ext.think",
	"fetch":   "ext.fetch",
}

// extToolName is the name a call of this kind is recorded under.
func extToolName(kind string) string {
	if name, ok := extToolNames[kind]; ok {
		return name
	}
	return "ext.other"
}

// displayName is the name a call's row carries: a Marshal tool's own name in a
// limited session, else the kind's name.
func (t *transcript) displayName(cs *callState) string {
	if t.marshal && marshalTool(cs.call.Name) {
		return marshalToolName(cs.call.Name)
	}
	return extToolName(cs.call.Kind)
}

// textBlock is a content block carrying text, the only kind the session reads.
type textBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// toolContentBlock is one entry of a tool call's content. A text block carries
// its text in Content; a diff carries its path and its two sides; a block this
// engine cannot render still names its path.
type toolContentBlock struct {
	Type    string          `json:"type"`
	Content json.RawMessage `json:"content"`
	Path    string          `json:"path"`
	OldText *string         `json:"oldText"`
	NewText *string         `json:"newText"`
}

// toolLocation is one place a call acts on.
type toolLocation struct {
	Path string `json:"path"`
}

// toolCallUpdate is a tool_call or tool_call_update notification. Every field
// but the id is optional: one that is absent or null leaves what is known.
type toolCallUpdate struct {
	ToolCallID string             `json:"toolCallId"`
	Title      *string            `json:"title"`
	Kind       *string            `json:"kind"`
	Name       *string            `json:"name"`
	Status     *string            `json:"status"`
	Content    []toolContentBlock `json:"content"`
	Locations  []toolLocation     `json:"locations"`
	RawInput   json.RawMessage    `json:"rawInput"`
	Meta       json.RawMessage    `json:"_meta"`
}

// updateConfigOption is the part of a config option a mode change or an agent
// option change is read from.
type updateConfigOption = configOption

// update writes one session/update notification's value into the session.
// A value that does not decode is dropped: it never fails the turn.
func (t *transcript) update(raw json.RawMessage) {
	var envelope struct {
		SessionUpdate string `json:"sessionUpdate"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.logger.Debug("external agent: dropped an update that did not decode", "error", err)
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	switch envelope.SessionUpdate {
	case "agent_message_chunk":
		var u struct {
			Content textBlock `json:"content"`
		}
		if err := json.Unmarshal(raw, &u); err != nil {
			t.dropped(envelope.SessionUpdate, err)
			return
		}
		if u.Content.Type != "text" || u.Content.Text == "" {
			return
		}
		t.ensureStep()
		t.text.WriteString(u.Content.Text)
	case "agent_thought_chunk":
		var u struct {
			Content textBlock `json:"content"`
		}
		if err := json.Unmarshal(raw, &u); err != nil {
			t.dropped(envelope.SessionUpdate, err)
			return
		}
		if u.Content.Type != "text" || u.Content.Text == "" {
			return
		}
		t.ensureStep()
		t.state.AppendThinking(redact.Secrets(u.Content.Text))
	case "tool_call", "tool_call_update":
		var u toolCallUpdate
		if err := json.Unmarshal(raw, &u); err != nil {
			t.dropped(envelope.SessionUpdate, err)
			return
		}
		t.toolUpdate(u)
	case "plan":
		var u struct {
			Entries []planEntry `json:"entries"`
		}
		if err := json.Unmarshal(raw, &u); err != nil {
			t.dropped(envelope.SessionUpdate, err)
			return
		}
		t.setPlan(u.Entries)
	case "update_steps":
		var u struct {
			Steps []struct {
				Title  string `json:"title"`
				Status string `json:"status"`
			} `json:"steps"`
		}
		if err := json.Unmarshal(raw, &u); err != nil {
			t.dropped(envelope.SessionUpdate, err)
			return
		}
		if u.Steps == nil {
			return
		}
		entries := make([]planEntry, 0, len(u.Steps))
		for _, step := range u.Steps {
			status := step.Status
			if status == "done" {
				status = "completed"
			}
			entries = append(entries, planEntry{Content: step.Title, Status: status})
		}
		t.setPlan(entries)
	case "usage_update":
		var u struct {
			Used int `json:"used"`
			Size int `json:"size"`
		}
		if err := json.Unmarshal(raw, &u); err != nil {
			t.dropped(envelope.SessionUpdate, err)
			return
		}
		if u.Used > 0 {
			t.state.SetTurnUsage(u.Used)
		}
		if u.Size > 0 {
			t.state.SetTurnContextWindow(u.Size)
		}
	case "session_info_update":
		var u struct {
			Title *string `json:"title"`
		}
		if err := json.Unmarshal(raw, &u); err != nil {
			t.dropped(envelope.SessionUpdate, err)
			return
		}
		if u.Title != nil && *u.Title != "" {
			t.state.SetTitleIfNotManual(redact.Secrets(*u.Title))
		}
	case "current_mode_update":
		var u struct {
			CurrentModeID string `json:"currentModeId"`
		}
		if err := json.Unmarshal(raw, &u); err != nil {
			t.dropped(envelope.SessionUpdate, err)
			return
		}
		t.noteMode(u.CurrentModeID)
	case "config_option_update":
		var u struct {
			ConfigOptions []updateConfigOption `json:"configOptions"`
		}
		if err := json.Unmarshal(raw, &u); err != nil {
			t.dropped(envelope.SessionUpdate, err)
			return
		}
		if mode, ok := modeOf(u.ConfigOptions); ok {
			t.noteMode(mode)
		}
		if t.onOptions != nil && len(u.ConfigOptions) > 0 {
			t.onOptions(optionsOf(u.ConfigOptions))
		}
	default:
		// Anything else is not this engine's to show.
	}
}

// dropped logs a value that did not decode. It is a debug log, never a
// failure: an agent's stray update must not end its turn.
func (t *transcript) dropped(kind string, err error) {
	t.logger.Debug("external agent: dropped an update that did not decode", "update", kind, "error", err)
}

// planEntry is one entry of an agent's plan, in either the ACP plan form or
// Antigravity's update_steps form.
type planEntry struct {
	Content string `json:"content"`
	Status  string `json:"status"`
}

// setPlan makes the agent's plan the session's task list: one todo per entry,
// its content, its status passed through when this session knows it, and its
// index as the id.
func (t *transcript) setPlan(entries []planEntry) {
	todos := make([]db.TodoItem, 0, len(entries))
	for i, entry := range entries {
		status := entry.Status
		switch status {
		case "pending", "in_progress", "completed":
		default:
			status = "pending"
		}
		todos = append(todos, db.TodoItem{
			ID:      strconv.Itoa(i),
			Content: redact.Secrets(entry.Content),
			Status:  status,
		})
	}
	if err := t.state.SetTodos(todos); err != nil {
		t.logger.Debug("external agent: could not record the agent's plan", "error", err)
	}
}

// modeOf reads the mode a config option update carries: the option named
// "mode", else the only one of category "mode". Ambiguous options are not
// guessed between.
func modeOf(options []updateConfigOption) (string, bool) {
	for _, o := range options {
		if o.ID == "mode" {
			return o.Current, true
		}
	}
	var found string
	count := 0
	for _, o := range options {
		if o.Category == "mode" {
			found = o.Current
			count++
		}
	}
	if count == 1 {
		return found, true
	}
	return "", false
}

// noteMode keeps a mode the agent chose for itself. The engine reads it with
// agentMode, so the session can follow it. Called with mu held.
func (t *transcript) noteMode(id string) {
	if id == "" || id == t.askedModeID {
		return
	}
	t.agentModeID = id
}

// expectMode records the mode the engine asked the agent to change to, so the
// agent's report of it is not kept as a mode it chose for itself.
func (t *transcript) expectMode(id string) {
	t.mu.Lock()
	t.askedModeID = id
	t.mu.Unlock()
}

// agentMode is the mode the agent reported without being asked, or "" when it
// kept the one the engine set.
func (t *transcript) agentMode() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.agentModeID
}

// ensureStep opens a step when none is open. Text or a thought that arrives
// after a call of the open step has finished belongs to the next response, so
// the open step ends first.
func (t *transcript) ensureStep() session.StepID {
	if t.step != 0 && t.toolDone {
		t.endStep()
	}
	if t.step == 0 {
		t.step = t.state.BeginStep(session.Actor{Label: t.title})
		t.state.BeginStreaming()
		t.toolDone = false
	}
	return t.step
}

// ensureToolStep opens a step for a tool call, which never ends the open one.
func (t *transcript) ensureToolStep() session.StepID {
	if t.step == 0 {
		t.step = t.state.BeginStep(session.Actor{Label: t.title})
		t.state.BeginStreaming()
		t.toolDone = false
	}
	return t.step
}

// endStep closes the open step and everything streaming for it.
func (t *transcript) endStep() {
	if t.step == 0 {
		return
	}
	t.state.EndStreaming()
	t.state.EndStep(t.step)
	t.step = 0
	t.toolDone = false
}

// takeText answers the open text and clears it.
func (t *transcript) takeText() string {
	text := t.text.String()
	t.text.Reset()
	return text
}

// toolUpdate folds one tool_call or tool_call_update into its call.
func (t *transcript) toolUpdate(u toolCallUpdate) {
	cs := t.calls[u.ToolCallID]
	if cs != nil && cs.finished {
		// A call finished twice is written once.
		return
	}
	newCall := cs == nil
	if newCall {
		cs = &callState{started: t.now()}
		t.calls[u.ToolCallID] = cs
		t.order = append(t.order, u.ToolCallID)
	}
	cs.call.ID = u.ToolCallID
	cs.merge(u)
	if u.Meta != nil {
		if named := toolName(t.kind, u.Meta); named != "" {
			cs.call.Name = named
		}
	}
	// Antigravity names its MCP calls itself: read the tool's name from the
	// update, and title a foreign server's call with its server and tool.
	if t.kind == "antigravity" {
		if server := antigravityServer(cs.rawInput); server != "" {
			cs.call.Server = server
		}
		if named, title := antigravityCallName(u, t.serverName, cs.call.Name); named != "" || title != "" {
			if named != "" {
				cs.call.Name = named
			}
			if title != "" {
				cs.call.Title = title
			}
		}
	}

	if newCall {
		if t.limited && t.onViolation != nil && !marshalTool(cs.call.Name) && !harmlessOwnTool(t.kind, cs.call.Name) {
			t.onViolation(cs.call.Name)
		}
		cs.step = t.ensureToolStep()
		// The prose before a call is what the agent said it was about to do.
		if text := t.takeText(); text != "" {
			t.state.AddNarration(cs.step, redact.Secrets(text))
		}
		name := t.displayName(cs)
		t.state.SetActiveToolCall(session.ActiveToolCall{
			Name:       name,
			Args:       cs.argsJSON(),
			Path:       cs.path(),
			StartedAt:  cs.started,
			StepID:     cs.step,
			ToolCallID: cs.call.ID,
		})
		t.state.SetActivity(session.Activity{
			Kind:      session.ActivityTool,
			Label:     activityLabel(name, cs),
			StartedAt: cs.started,
		})
	} else {
		t.state.SetActiveToolCallArgs(cs.call.ID, cs.argsJSON())
	}

	switch {
	case u.Status == nil:
	case *u.Status == "completed":
		t.finishCall(cs, "")
	case *u.Status == "failed":
		t.finishCall(cs, firstLineText(cs.content))
	}
}

// merge folds the fields an update carries into the call. A field absent or
// null leaves what is known.
func (c *callState) merge(u toolCallUpdate) {
	if u.Kind != nil {
		c.call.Kind = *u.Kind
	}
	if u.Title != nil {
		c.call.Title = *u.Title
	}
	if u.Locations != nil {
		paths := make([]string, 0, len(u.Locations))
		for _, l := range u.Locations {
			if l.Path != "" {
				paths = append(paths, l.Path)
			}
		}
		c.call.Paths = paths
	}
	if u.RawInput != nil {
		c.rawInput = u.RawInput
	}
	// The command is the engine's own, taken from rawInput only where it is
	// one a shell call can run.
	c.call.Command = ""
	if c.call.Kind == "execute" {
		c.call.Command = rawInputCommand(c.rawInput)
	}
	if u.Content != nil {
		c.content, c.call.Diff = renderContent(u.Content)
	}
}

// rawInputCommand is rawInput's "command", and its "CommandLine" when the
// adapter names it so (Antigravity). A value that is not a string counts as
// absent; two that disagree answer nothing, so a person is asked.
func rawInputCommand(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return ""
	}
	command, hasCommand := m["command"].(string)
	commandLine, hasCommandLine := m["CommandLine"].(string)
	switch {
	case hasCommand && hasCommandLine:
		if command != commandLine {
			return ""
		}
		return command
	case hasCommand:
		return command
	case hasCommandLine:
		return commandLine
	}
	return ""
}

// path is the call's first location.
func (c *callState) path() string {
	if len(c.call.Paths) > 0 {
		return c.call.Paths[0]
	}
	return ""
}

// argsJSON is the small object of the engine's own that a call's row reads:
// never the agent's rawInput as it is.
func (c *callState) argsJSON() string {
	args := struct {
		Title   string `json:"title,omitempty"`
		Path    string `json:"path,omitempty"`
		Command string `json:"command,omitempty"`
	}{
		Title:   redact.Secrets(c.call.Title),
		Path:    redact.Secrets(c.path()),
		Command: redact.Secrets(c.call.Command),
	}
	encoded, err := json.Marshal(args)
	if err != nil {
		return ""
	}
	return string(encoded)
}

// renderContent turns a call's content blocks into the text the session keeps:
// text blocks joined, diffs as unified diffs, and anything unrenderable as its
// path alone. diff is the diffs alone, which an approval shows.
func renderContent(blocks []toolContentBlock) (content, diff string) {
	var parts, diffs []string
	for _, b := range blocks {
		switch b.Type {
		case "content":
			var block textBlock
			if err := json.Unmarshal(b.Content, &block); err != nil || block.Type != "text" || block.Text == "" {
				continue
			}
			parts = append(parts, block.Text)
		case "diff":
			if d := unifiedDiff(b); d != "" {
				diffs = append(diffs, d)
				parts = append(parts, d)
				continue
			}
			if b.Path != "" {
				parts = append(parts, b.Path)
			}
		default:
			if b.Path != "" {
				parts = append(parts, b.Path)
			}
		}
	}
	return cutContent(strings.Join(parts, "\n")), cutContent(strings.Join(diffs, "\n"))
}

// unifiedDiff renders a diff block as a unified diff headed by its path: a
// one-hunk patch that replaces oldText with newText. A file with no oldText
// adds every line of newText.
func unifiedDiff(b toolContentBlock) string {
	if b.Path == "" {
		return ""
	}
	oldText, newText := "", ""
	if b.OldText != nil {
		oldText = *b.OldText
	}
	if b.NewText != nil {
		newText = *b.NewText
	}
	if oldText == "" && newText == "" {
		return ""
	}
	diff, err := patch.GenerateDiff(b.Path, oldText, patch.FilePatch{
		Path:   b.Path,
		Chunks: []patch.PatchChunk{{Search: oldText, Replace: newText}},
	})
	if err != nil {
		return ""
	}
	return diff
}

// cutContent bounds what the session keeps of a call's content.
func cutContent(s string) string {
	if len(s) <= maxToolContent {
		return s
	}
	cut := maxToolContent
	// Do not leave half a rune at the cut: back up to its first byte, so the
	// recorded content is always valid UTF-8.
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + truncationMarker
}

// finishCall records a finished call once, clears it from the running set and
// notes that the open step's work is done. errText is the failure it is
// recorded with, "" for a call that finished on its own.
func (t *transcript) finishCall(cs *callState, errText string) {
	if cs.finished {
		return
	}
	cs.finished = true
	t.state.ClearActiveToolCallID(cs.call.ID)
	t.state.LogToolCall(registry.AuditEvent{
		Timestamp:     t.now(),
		ToolName:      t.displayName(cs),
		Args:          json.RawMessage(cs.argsJSON()),
		ResultContent: redact.Secrets(cs.content),
		Duration:      t.now().Sub(cs.started),
		StepID:        cs.step,
		ToolCallID:    cs.call.ID,
		FilesChanged:  t.filesChanged(cs.call),
		Error:         redact.Secrets(errText),
	})
	t.toolDone = true
}

// filesChanged is the places an edit, delete or move acted on, relative to the
// active root when they are inside it.
func (t *transcript) filesChanged(c toolCall) []string {
	switch c.Kind {
	case "edit", "delete", "move":
	default:
		return nil
	}
	root := t.state.Workspace().ActiveRoot
	paths := make([]string, 0, len(c.Paths))
	for _, p := range c.Paths {
		paths = append(paths, relativeTo(root, p))
	}
	return paths
}

// relativeTo answers p relative to root when it is inside it, else as it is.
func relativeTo(root, p string) string {
	if root == "" || p == "" || !filepath.IsAbs(p) {
		return p
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return p
	}
	return rel
}

// firstLineText is s up to its first line break.
func firstLineText(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimRight(s[:i], " \t\r")
	}
	return strings.TrimRight(s, " \t\r")
}

// activityLabel is what the session's activity line says a running call is
// doing.
func activityLabel(name string, cs *callState) string {
	subject := cs.path()
	if subject == "" {
		subject = cs.call.Command
	}
	if subject == "" {
		subject = redact.Secrets(cs.call.Title)
	}
	if subject == "" {
		return name
	}
	return name + ": " + firstLineText(redact.Secrets(subject))
}

// known is the call as the updates so far describe it. It is safe from any
// goroutine: permission requests run on their own.
func (t *transcript) known(toolCallID string) (toolCall, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	cs, ok := t.calls[toolCallID]
	if !ok {
		return toolCall{}, false
	}
	call := cs.call
	call.Paths = append([]string(nil), cs.call.Paths...)
	return call, true
}

// finish closes the open step, writes the final answer and returns the DBID of
// the newest message in the session. A call the agent left open is written as
// failed. A turn that did not end has no final answer: its text stands as
// narration, so nothing can read a cancelled or lost turn as a report.
func (t *transcript) finish(outcome turnOutcome) (lastMessageID int64) {
	t.mu.Lock()
	defer t.mu.Unlock()

	stopped := "the agent stopped before this call finished"
	if outcome == turnCancelled {
		stopped = "cancelled"
	}
	for _, id := range t.order {
		if cs := t.calls[id]; cs != nil && !cs.finished {
			t.finishCall(cs, stopped)
		}
	}

	if text := t.takeText(); strings.TrimSpace(text) != "" {
		if outcome == turnEnded {
			t.state.AddMessageFinal(session.RoleAssistant, redact.Secrets(text), session.ContentTypeMarkdown)
		} else if t.step != 0 {
			t.state.AddNarration(t.step, redact.Secrets(text))
		}
	}

	t.endStep()

	messages := t.state.Messages()
	if len(messages) == 0 {
		return 0
	}
	return messages[len(messages)-1].DBID
}
