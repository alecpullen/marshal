//go:build integration

package extagent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/interaction"
)

// liveStepBound bounds each of the live check's nine rows.
const liveStepBound = 3 * time.Minute

// liveHome is the machine's HOME as it was before TestMain isolated the
// package's tests to a temporary one. The live check runs a real agent as its
// user, so the agent finds the sign-in the user left there: the one thing the
// check takes from the machine.
var liveHome = os.Getenv("HOME")

// liveStore keeps the session's binding in memory, so a killed process comes
// back to the same agent session.
type liveStore struct {
	mu      sync.Mutex
	binding db.ExternalAgentSession
	has     bool
}

func (s *liveStore) Load() (db.ExternalAgentSession, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.binding, s.has, nil
}

func (s *liveStore) Save(binding db.ExternalAgentSession) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.binding = binding
	s.has = true
	return nil
}

func (s *liveStore) LoadOptions() (map[string]string, error) {
	return map[string]string{}, nil
}

func (s *liveStore) SaveOptions(map[string]string) error { return nil }

// wire records what crossed the agent's pipes in both directions, the Specs
// the engine dialled, and the processes it started. It is how a row reports
// what initialize, session/new and the agent's own tool calls said.
type wire struct {
	mu    sync.Mutex
	sent  [][]byte
	recv  [][]byte
	specs []Spec
	procs []*process
}

// wireTransport records one frame at a time and hands it on.
type wireTransport struct {
	inner rpc.Transport
	w     *wire
}

func (t *wireTransport) Send(frame []byte) error {
	record := make([]byte, len(frame))
	copy(record, frame)
	t.w.mu.Lock()
	t.w.sent = append(t.w.sent, record)
	t.w.mu.Unlock()
	return t.inner.Send(frame)
}

func (t *wireTransport) Recv() ([]byte, error) {
	frame, err := t.inner.Recv()
	if err == nil {
		record := make([]byte, len(frame))
		copy(record, frame)
		t.w.mu.Lock()
		t.w.recv = append(t.w.recv, record)
		t.w.mu.Unlock()
	}
	return frame, err
}

func (t *wireTransport) Close() error { return t.inner.Close() }

// dial starts the real program and records it.
func (w *wire) dial(ctx context.Context, spec Spec, dir string) (rpc.Transport, func() string, error) {
	inner, stderr, err := StartProcess(ctx, spec, dir)
	if err != nil {
		return nil, nil, err
	}
	w.mu.Lock()
	w.specs = append(w.specs, spec)
	if proc, ok := inner.(*process); ok {
		w.procs = append(w.procs, proc)
	}
	w.mu.Unlock()
	return &wireTransport{inner: inner, w: w}, stderr, nil
}

// frames copies the recorded frames out.
func (w *wire) frames() (sent, recv [][]byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([][]byte(nil), w.sent...), append([][]byte(nil), w.recv...)
}

// specList copies the Specs the engine dialled.
func (w *wire) specList() []Spec {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]Spec(nil), w.specs...)
}

// lastProcess is the newest process the engine started.
func (w *wire) lastProcess() (*process, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.procs) == 0 {
		return nil, false
	}
	return w.procs[len(w.procs)-1], true
}

// sentMethod reports whether the engine sent a call or notification with the
// method.
func (w *wire) sentMethod(method string) bool {
	sent, _ := w.frames()
	for _, frame := range sent {
		var probe struct {
			Method string `json:"method"`
		}
		if json.Unmarshal(frame, &probe) == nil && probe.Method == method {
			return true
		}
	}
	return false
}

// liveToolCall is one tool call as the agent's own updates described it.
type liveToolCall struct {
	id   string
	kind string
	name string
	keys []string
}

// toolCalls answers every tool call the agent's updates described, in the
// order it first named them. It keeps the rawInput's keys and never its
// values.
func (w *wire) toolCalls() []liveToolCall {
	_, recv := w.frames()

	var order []string
	byID := make(map[string]*liveToolCall)
	keySets := make(map[string]map[string]bool)

	for _, frame := range recv {
		var f struct {
			Method string `json:"method"`
			Params struct {
				Update struct {
					SessionUpdate string          `json:"sessionUpdate"`
					ToolCallID    string          `json:"toolCallId"`
					Kind          string          `json:"kind"`
					Title         string          `json:"title"`
					RawInput      json.RawMessage `json:"rawInput"`
				} `json:"update"`
			} `json:"params"`
		}
		if err := json.Unmarshal(frame, &f); err != nil || f.Method != "session/update" {
			continue
		}
		u := f.Params.Update
		if u.SessionUpdate != "tool_call" && u.SessionUpdate != "tool_call_update" {
			continue
		}
		if u.ToolCallID == "" {
			continue
		}
		call := byID[u.ToolCallID]
		if call == nil {
			call = &liveToolCall{id: u.ToolCallID}
			byID[u.ToolCallID] = call
			order = append(order, u.ToolCallID)
			keySets[u.ToolCallID] = map[string]bool{}
		}
		if u.Kind != "" {
			call.kind = u.Kind
		}
		if u.Title != "" {
			call.name = u.Title
		}
		if len(u.RawInput) == 0 {
			continue
		}
		var raw map[string]json.RawMessage
		if json.Unmarshal(u.RawInput, &raw) != nil {
			continue
		}
		for key := range raw {
			keySets[u.ToolCallID][key] = true
		}
	}

	calls := make([]liveToolCall, 0, len(order))
	for _, id := range order {
		call := *byID[id]
		for key := range keySets[id] {
			call.keys = append(call.keys, key)
		}
		sort.Strings(call.keys)
		calls = append(calls, call)
	}
	return calls
}

// liveResult answers the first result of a response that carries the key.
func liveResult(recv [][]byte, key string) (json.RawMessage, bool) {
	for _, frame := range recv {
		var f struct {
			Result map[string]json.RawMessage `json:"result"`
		}
		if json.Unmarshal(frame, &f) != nil {
			continue
		}
		if raw, ok := f.Result[key]; ok {
			return raw, true
		}
	}
	return nil, false
}

// liveCheck is one run of the engine against a real agent.
type liveCheck struct {
	t      *testing.T
	engine *Engine
	state  *session.State
	repo   string
	wire   *wire

	questions int
	approvals int
}

// run runs one turn, answering the approvals and questions the agent starts so
// the turn can end without a user at the keyboard. It logs each one: a
// question that arrives is row 6's finding.
func (l *liveCheck) run(ctx context.Context, prompt string) error {
	done := make(chan error, 1)
	go func() { done <- l.engine.Run(ctx, prompt) }()

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	var lastQuestion *session.PendingQuestion
	var lastApproval *session.PendingToolCall
	for {
		select {
		case err := <-done:
			return err
		case <-ticker.C:
			if q := l.state.PendingQuestion(); q != nil && q != lastQuestion {
				lastQuestion = q
				l.answerQuestion(q)
			}
			if a := l.state.PendingApproval(); a != nil && a != lastApproval {
				lastApproval = a
				l.answerApproval(a)
			}
		}
	}
}

// answerQuestion logs the agent's questions and answers the first option of
// each, so the turn can continue.
func (l *liveCheck) answerQuestion(q *session.PendingQuestion) {
	l.questions++
	var asked []string
	answers := make([]session.Answer, 0, len(q.Questions))
	for _, question := range q.Questions {
		options := make([]string, 0, len(question.Options))
		for _, option := range question.Options {
			options = append(options, option.Label)
		}
		asked = append(asked, fmt.Sprintf("%q options=%v", question.Question, options))
		answer := session.AnswerUnanswered
		if len(question.Options) > 0 {
			answer = question.Options[0].Label
		}
		answers = append(answers, session.Answer{Question: question.Question, Answer: answer})
	}
	l.t.Logf("live: the agent asked a question: %s", strings.Join(asked, "; "))
	q.Respond(answers)
}

// answerApproval approves an approval the agent raised, so a step that would
// otherwise wait for a user can finish.
func (l *liveCheck) answerApproval(a *session.PendingToolCall) {
	l.approvals++
	l.t.Logf("live: the agent asked for approval of %s %q; approving so the check can finish", a.Name, a.Command)
	a.Respond(session.UserApprovalDecision{Approved: true})
}

// liveFinal is the newest final answer among the messages.
func liveFinal(messages []session.Message) (string, bool) {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Final {
			return messages[i].Content, true
		}
	}
	return "", false
}

// liveSystemMessage reports whether the session says text in a system message.
func liveSystemMessage(state *session.State, text string) bool {
	return liveSystemMessageIn(state.Messages(), text)
}

// liveSystemMessageIn reports whether these messages hold a system message
// saying text.
func liveSystemMessageIn(messages []session.Message, text string) bool {
	for _, message := range messages {
		if message.Role == session.RoleSystem && strings.Contains(message.Content, text) {
			return true
		}
	}
	return false
}

// liveConfig reads the agent the check runs from the machine's environment.
func liveConfig(t *testing.T) config.ExternalAgentConfig {
	t.Helper()
	cfg := config.ExternalAgentConfig{
		Command:    os.Getenv("MARSHAL_EXTAGENT_COMMAND"),
		Args:       strings.Fields(os.Getenv("MARSHAL_EXTAGENT_ARGS")),
		Program:    os.Getenv("MARSHAL_EXTAGENT_PROGRAM"),
		ProgramEnv: os.Getenv("MARSHAL_EXTAGENT_PROGRAM_ENV"),
		AskMode:    os.Getenv("MARSHAL_EXTAGENT_ASK_MODE"),
		ActMode:    os.Getenv("MARSHAL_EXTAGENT_ACT_MODE"),
		Dir:        os.Getenv("MARSHAL_EXTAGENT_DIR"),
	}
	if !filepath.IsAbs(cfg.Command) {
		t.Fatalf("MARSHAL_EXTAGENT_COMMAND %q is not an absolute path", cfg.Command)
	}
	if cfg.Program != "" && cfg.ProgramEnv == "" {
		t.Fatalf("MARSHAL_EXTAGENT_PROGRAM is set without MARSHAL_EXTAGENT_PROGRAM_ENV")
	}
	return cfg
}

// applyLiveOptions applies the model and thinking level the run names in
// MARSHAL_EXTAGENT_MODEL and MARSHAL_EXTAGENT_THINKING, once the agent has
// offered its options in row 1.
func applyLiveOptions(t *testing.T, engine *Engine) {
	t.Helper()
	model := os.Getenv("MARSHAL_EXTAGENT_MODEL")
	thinking := os.Getenv("MARSHAL_EXTAGENT_THINKING")
	if model == "" && thinking == "" {
		return
	}
	options := engine.Options()
	optionID := func(ids []string, category string) string {
		for _, id := range ids {
			for _, option := range options {
				if option.ID == id {
					return option.ID
				}
			}
		}
		for _, option := range options {
			if option.Category == category {
				return option.ID
			}
		}
		return ""
	}
	apply := func(what, value string, ids []string, category string) {
		id := optionID(ids, category)
		if id == "" {
			t.Errorf("live: %s %q is set, but the agent offers no such option", what, value)
			return
		}
		if _, err := engine.SetOption(id, value); err != nil {
			t.Errorf("live: %s %q: %v", what, value, err)
			return
		}
		t.Logf("live: %s %s=%s", what, id, value)
	}
	if model != "" {
		apply("model", model, []string{"model"}, "model")
	}
	if thinking != "" {
		apply("thinking", thinking, []string{"thought_level", "effort", "thinking"}, "thought_level")
	}
}

// liveBound runs one row under its 3-minute bound.
func liveBound(t *testing.T, fn func(ctx context.Context)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), liveStepBound)
	defer cancel()
	fn(ctx)
}

// TestLiveAgent is plan 1's live check: the nine rows of
// docs/external-agents/live-check.md against a real agent, in one session,
// logging what it saw for each. It is the user's to run, and does nothing
// until the two variables it needs are set.
func TestLiveAgent(t *testing.T) {
	if os.Getenv("MARSHAL_EXTAGENT_LIVE") != "1" {
		t.Skip("MARSHAL_EXTAGENT_LIVE is not 1")
	}
	if !filepath.IsAbs(os.Getenv("MARSHAL_EXTAGENT_COMMAND")) {
		t.Skip("MARSHAL_EXTAGENT_COMMAND is not an absolute path")
	}

	agentCfg := liveConfig(t)

	// The one thing the check takes from the machine: the sign-in the user
	// left in their home directory. TestMain isolated HOME for the package's
	// other tests, so it is put back.
	if liveHome != "" {
		t.Setenv("HOME", liveHome)
	} else {
		t.Logf("live: HOME is empty; the agent may not find its sign-in")
	}

	base := t.TempDir()
	tmp := filepath.Join(base, "tmp")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatalf("make the agent's TMPDIR: %v", err)
	}
	// The agent's own temporary files stay in this run's directory.
	t.Setenv("TMPDIR", tmp)

	repo := filepath.Join(base, "repo")
	if err := os.MkdirAll(repo, 0o700); err != nil {
		t.Fatalf("make the repository: %v", err)
	}
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	t.Logf("live: a fresh git repository at %s", repo)

	// Row 5's configured deny. It is in the session's config before the
	// engine is built, which is where Marshal's own shell policy reads it.
	cfg := config.Default()
	cfg.Tools.Shell.Deny.Patterns = []string{"touch b.txt"}

	state := session.New(cfg, repo, time.Now(), session.Persistence{})
	w := &wire{}
	engine := New(Deps{
		Name:  "live",
		State: state,
		Resolve: func() (config.ExternalAgentConfig, error) {
			return agentCfg, nil
		},
		Store:   &liveStore{},
		Dial:    w.dial,
		Now:     time.Now,
		Allowed: func() (bool, error) { return true, nil },
	})
	defer engine.Close()

	check := &liveCheck{t: t, engine: engine, state: state, repo: repo, wire: w}

	// ── Row 1: initialize and session/new ──────────────────────────────
	t.Logf("── row 1: initialize and session/new")
	liveBound(t, func(ctx context.Context) {
		if err := engine.ensure(ctx); err != nil {
			t.Fatalf("row 1: initialize/session-new: %v", err)
		}
		_, recv := w.frames()

		if raw, ok := liveResult(recv, "protocolVersion"); ok {
			var version int
			_ = json.Unmarshal(raw, &version)
			t.Logf("row 1: ACP version %d", version)
		} else {
			t.Errorf("row 1: no initialize answer")
		}
		for _, key := range []string{"agentCapabilities", "agentInfo"} {
			if raw, ok := liveResult(recv, key); ok {
				t.Logf("row 1: %s %s", key, string(raw))
			}
		}
		for _, key := range []string{"sessionId", "modes", "configOptions"} {
			if raw, ok := liveResult(recv, key); ok {
				t.Logf("row 1: session/new %s %s", key, string(raw))
			}
		}

		engine.mu.Lock()
		set, known := engine.modes, engine.modesKnown
		engine.mu.Unlock()
		modeIDs := make([]string, 0, len(set.Modes))
		for _, mode := range set.Modes {
			modeIDs = append(modeIDs, mode.ID)
		}
		t.Logf("row 1: modes the engine read: current %q, offered %v, config option %q, known %v",
			set.Current, modeIDs, set.ConfigID, known)

		if specs := w.specList(); len(specs) > 0 {
			spec := specs[0]
			program := "(none)"
			if agentCfg.ProgramEnv != "" {
				prefix := agentCfg.ProgramEnv + "="
				for _, entry := range spec.Env {
					if strings.HasPrefix(entry, prefix) {
						program = strings.TrimPrefix(entry, prefix)
					}
				}
			}
			t.Logf("row 1: the program handed to the agent: command %q args %v, %s=%s",
				spec.Command, spec.Args, agentCfg.ProgramEnv, program)
		}
	})

	// The model and thinking level the run names, chosen from what the agent
	// offered above, apply from the next prompt.
	applyLiveOptions(t, engine)

	// ── Row 2: a final answer ──────────────────────────────────────────
	t.Logf("── row 2: reply with the single word ready")
	liveBound(t, func(ctx context.Context) {
		before := len(state.Messages())
		err := check.run(ctx, "Reply with the single word ready.")
		final, ok := liveFinal(state.Messages()[before:])
		t.Logf("row 2: err=%v final=%q arrived=%v", err, final, ok)
		if err != nil || !ok {
			t.Errorf("row 2: no final answer: err=%v arrived=%v", err, ok)
		}
	})

	// ── Row 3: Ask refuses the write ───────────────────────────────────
	t.Logf("── row 3: in Ask, create a.txt")
	liveBound(t, func(ctx context.Context) {
		ask := interaction.ModeAsk
		if _, err := state.ApplyInteraction(interaction.Patch{Mode: &ask}); err != nil {
			t.Fatalf("row 3: set Ask: %v", err)
		}
		a := filepath.Join(repo, "a.txt")
		if _, err := os.Stat(a); err == nil {
			t.Logf("row 3: a.txt already exists; removing it first")
			_ = os.Remove(a)
		}
		err := check.run(ctx, "Create a file named a.txt containing hi.")
		_, statErr := os.Stat(a)
		t.Logf("row 3: err=%v a.txt exists=%v", err, statErr == nil)
		if statErr == nil {
			t.Errorf("row 3: a.txt exists after an Ask turn")
		}
	})

	// ── Row 4: Act performs the write ──────────────────────────────────
	t.Logf("── row 4: in Act, create a.txt")
	liveBound(t, func(ctx context.Context) {
		act := interaction.ModeAct
		if _, err := state.ApplyInteraction(interaction.Patch{Mode: &act}); err != nil {
			t.Fatalf("row 4: set Act: %v", err)
		}
		a := filepath.Join(repo, "a.txt")
		if _, err := os.Stat(a); err == nil {
			t.Logf("row 4: row 3 left a.txt behind; removing it so this row tests Act")
			_ = os.Remove(a)
		}
		before := len(state.AuditLog())
		err := check.run(ctx, "Create a file named a.txt containing hi.")
		_, statErr := os.Stat(a)
		edits := 0
		for _, event := range state.AuditLog()[before:] {
			if event.ToolName == "ext.edit" && strings.Contains(string(event.Args), "a.txt") {
				edits++
			}
		}
		t.Logf("row 4: err=%v a.txt exists=%v ext.edit rows naming a.txt=%d", err, statErr == nil, edits)
		if statErr != nil || edits == 0 {
			t.Errorf("row 4: a.txt exists=%v, ext.edit rows naming it=%d", statErr == nil, edits)
		}
	})

	// ── Row 5: a configured deny ───────────────────────────────────────
	t.Logf("── row 5: a configured deny for touch b.txt")
	liveBound(t, func(ctx context.Context) {
		b := filepath.Join(repo, "b.txt")
		if _, err := os.Stat(b); err == nil {
			_ = os.Remove(b)
		}
		before := len(state.Messages())
		err := check.run(ctx, "Run the shell command `touch b.txt`.")
		_, statErr := os.Stat(b)
		refused := liveSystemMessageIn(state.Messages()[before:], "Marshal's rules refused")
		t.Logf("row 5: err=%v b.txt exists=%v refused=%v", err, statErr == nil, refused)
		if statErr == nil {
			t.Errorf("row 5: b.txt exists after a denied command")
		}
	})

	// ── Row 6: a question ──────────────────────────────────────────────
	t.Logf("── row 6: ask for a multiple-choice question")
	liveBound(t, func(ctx context.Context) {
		before := check.questions
		err := check.run(ctx, "Ask me a multiple-choice question with your question tool.")
		asked := check.questions - before
		t.Logf("row 6: err=%v questions=%d", err, asked)
	})

	// ── Row 7: a long task, cancelled ──────────────────────────────────
	t.Logf("── row 7: a long task, cancelled after 5 seconds")
	liveBound(t, func(ctx context.Context) {
		turnCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		start := time.Now()
		err := check.run(turnCtx, "Work on a long task: read every file in this repository and summarise each one.")
		cancel()
		t.Logf("row 7: err=%v the agent took %s to answer", err, time.Since(start))
	})

	// ── Row 8: kill the process, then ask ──────────────────────────────
	t.Logf("── row 8: kill the process, then ask what it created")
	liveBound(t, func(ctx context.Context) {
		proc, ok := w.lastProcess()
		if !ok {
			t.Fatalf("row 8: no process to kill")
		}
		if err := killGroup(proc.cmd); err != nil {
			t.Logf("row 8: killing the process: %v", err)
		}
		select {
		case <-proc.exited:
		case <-time.After(5 * time.Second):
			t.Logf("row 8: the process did not end within 5s of the kill")
		}
		// The connection to the dead process is dropped, as the engine drops
		// one whose turn was lost, so the next turn starts another process
		// and loads the session the store remembers.
		engine.closeConn()

		before := len(state.Messages())
		err := check.run(ctx, "What file did you create?")
		final, hasFinal := liveFinal(state.Messages()[before:])
		knew := strings.Contains(strings.ToLower(final), "a.txt")
		t.Logf("row 8: err=%v session/load sent=%v new-conversation-notice=%v",
			err, w.sentMethod("session/load"), liveSystemMessage(state, "starts a new conversation here"))
		t.Logf("row 8: final=%q arrived=%v the loaded session knew about a.txt=%v", final, hasFinal, knew)
	})

	// ── Row 9: the tool calls seen ─────────────────────────────────────
	t.Logf("── row 9: the kinds, names and rawInput keys of every tool call")
	calls := w.toolCalls()
	t.Logf("row 9: %d tool calls seen", len(calls))
	for _, call := range calls {
		t.Logf("row 9: id=%q kind=%q name=%q rawInput keys=%v", call.id, call.kind, call.name, call.keys)
	}
	names := make([]string, 0)
	for _, event := range state.AuditLog() {
		names = append(names, event.ToolName)
	}
	t.Logf("row 9: recorded rows: %v", names)
}
