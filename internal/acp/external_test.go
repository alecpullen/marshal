package acp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/app"
	"marshal/internal/app/config"
	"marshal/internal/extagent/extagenttest"
	"marshal/internal/trust"
)

// These tests serve a real connection over a pipe to a real child, whose
// sessions run on a scripted external agent (extagenttest) and on no provider
// at all: an external session's turns are the agent's own.

// externalAgentName is the agent every test's user config declares, as the
// [external_agents.<name>] key and the session/new param name it.
const externalAgentName = "scripted"

// externalAgentLabel is the name the same agent is shown as: the status names
// the label, not the key, so a Studio lists it as a person sees it.
const externalAgentLabel = "Scripted Agent"

// externalUserConfig declares the scripted agent and nothing else: an external
// session must need no provider.
const externalUserConfig = `
[external_agents.` + externalAgentName + `]
label = "` + externalAgentLabel + `"
command = "scripted-agent"
`

// externalTestHome writes the user config that declares the scripted agent.
func externalTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	path := config.UserConfigPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create config dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(externalUserConfig), 0o644); err != nil {
		t.Fatalf("write user config: %v", err)
	}
	return home
}

// externalTestProject makes work a project whose trust answer applies: a
// project with no config needs no decision, and the agent runs only in a
// trusted one.
func externalTestProject(t *testing.T, work string) {
	t.Helper()
	dir := filepath.Join(work, ".marshal")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create .marshal: %v", err)
	}
	body := "[project]\nname = \"external-test\"\n"
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(body), 0o644); err != nil {
		t.Fatalf("write project config: %v", err)
	}
}

// externalProject is one project several servers run over: the user config that
// declares the scripted agent, the working directory, and the scripted agent
// itself, whose own sessions outlive a server as a real agent's do.
type externalProject struct {
	home  string
	work  string
	agent *extagenttest.Agent
}

// newExternalProject builds a project in fresh temporary directories.
func newExternalProject(t *testing.T) *externalProject {
	t.Helper()
	work := t.TempDir()
	externalTestProject(t, work)
	return &externalProject{home: externalTestHome(t), work: work, agent: &extagenttest.Agent{}}
}

// externalFrame is one frame the client received: a notification, or a request
// the child sent it.
type externalFrame struct {
	method string
	params json.RawMessage
}

// externalHarness is one child serving a client over a pipe, with the full
// handler wiring and real runtimes behind it.
type externalHarness struct {
	t     *testing.T
	host  *agentHost
	agent *extagenttest.Agent
	work  string

	conn   *rpc.Conn
	client rpc.Transport
	cancel context.CancelFunc
	stop   func()
	served chan struct{}
	// handshake is the initialize result, as the child answered it.
	handshake json.RawMessage

	// mu guards frames and answer. frames is every frame the client received,
	// in arrival order; answer is what the client replies to a request.
	mu     sync.Mutex
	frames []externalFrame
	answer func(ctx context.Context, method string, params json.RawMessage) (any, error)

	closeOnce sync.Once
}

// serve starts a child over the project and serves one client connection to
// it. marshal makes the client declare the marshal capability, as the TUI and
// the Studio do.
func (p *externalProject) serve(t *testing.T, marshal bool) *externalHarness {
	t.Helper()
	h := &externalHarness{t: t, agent: p.agent, work: p.work}

	startRuntime := func(ctx context.Context, opts ...app.Option) (*app.Runtime, error) {
		opts = append(opts,
			app.WithHomeDir(p.home),
			app.WithTrustResolver(&fakeTrustResolver{decision: trust.DecisionTrustPermanent}),
			app.WithExternalAgentDial(p.agent.Dial),
		)
		return app.StartRuntime(ctx, opts...)
	}
	host, err := newAgentHost(runConfig{
		startRuntime: startRuntime,
		logger:       discardLogger(),
	})
	if err != nil {
		t.Fatalf("newAgentHost: %v", err)
	}
	h.host = host

	client, agentSide := rpc.Pipe()
	srv := NewServer(agentSide, agentSide, WithLogger(discardLogger()))
	srv.MaxLineBytes = rpc.MaxFrameBytes

	var alive atomic.Bool
	alive.Store(true)
	h.stop = host.registerHandlers(srv, &alive, srv.Notify, false)

	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel
	h.served = make(chan struct{})
	go func() {
		defer close(h.served)
		_ = srv.Serve(ctx)
	}()

	h.client = client
	h.conn = rpc.NewConn(client, rpc.Handlers{Notify: h.notify, Request: h.request})
	t.Cleanup(h.close)

	h.initialize(t, marshal)
	return h
}

// close ends the connection and then the child, so a test can start a second
// server over the same project. It is safe to call twice.
func (h *externalHarness) close() {
	h.closeOnce.Do(func() {
		_ = h.conn.Close()
		h.cancel()
		h.stop()
		_ = h.client.Close()
		select {
		case <-h.served:
		case <-time.After(5 * time.Second):
			h.t.Error("the connection did not stop")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := h.host.close(ctx); err != nil {
			h.t.Errorf("close the child: %v", err)
		}
	})
}

// notify records one notification.
func (h *externalHarness) notify(method string, params json.RawMessage) {
	h.mu.Lock()
	h.frames = append(h.frames, externalFrame{method: method, params: append(json.RawMessage(nil), params...)})
	h.mu.Unlock()
}

// request records one request and answers it with what the test set.
func (h *externalHarness) request(ctx context.Context, method string, params json.RawMessage) (any, error) {
	h.notify(method, params)
	h.mu.Lock()
	answer := h.answer
	h.mu.Unlock()
	if answer == nil {
		return nil, &rpc.Error{Code: -32601, Message: "method not found: " + method}
	}
	return answer(ctx, method, params)
}

// onRequest sets what the client answers the child's requests with.
func (h *externalHarness) onRequest(answer func(ctx context.Context, method string, params json.RawMessage) (any, error)) {
	h.mu.Lock()
	h.answer = answer
	h.mu.Unlock()
}

// saw reports the first frame of that method whose params carry text.
func (h *externalHarness) saw(method, text string) (json.RawMessage, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, f := range h.frames {
		if f.method == method && strings.Contains(string(f.params), text) {
			return f.params, true
		}
	}
	return nil, false
}

// waitFrame waits for a frame of that method carrying text.
func (h *externalHarness) waitFrame(t *testing.T, method, text string) json.RawMessage {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if params, ok := h.saw(method, text); ok {
			return params
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	got := make([]string, 0, len(h.frames))
	for _, f := range h.frames {
		got = append(got, f.method)
	}
	t.Fatalf("no %s frame carrying %q arrived; the client received %v", method, text, got)
	return nil
}

// callErr issues one request under a bounded context.
func (h *externalHarness) callErr(ctx context.Context, method string, params, out any) error {
	return h.conn.Call(ctx, method, params, out)
}

// call issues one request, failing the test when it is refused.
func (h *externalHarness) call(t *testing.T, method string, params, out any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := h.conn.Call(ctx, method, params, out); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
}

// initialize runs the handshake, declaring the marshal capability when asked.
func (h *externalHarness) initialize(t *testing.T, marshal bool) {
	t.Helper()
	params := map[string]any{"protocolVersion": 1}
	if marshal {
		params["clientCapabilities"] = map[string]any{
			"marshal": map[string]any{"protocolVersion": acpwire.MarshalProtocolVersion},
		}
	}
	var res json.RawMessage
	h.call(t, "initialize", params, &res)
	h.handshake = res
	if got := h.host.manager.All(); len(got) != 0 {
		t.Fatalf("the handshake started %d session(s)", len(got))
	}
}

// agentCapabilities is the capability names the child advertised at initialize
// under agentCapabilities, which is the map a bridge records (checkAgentVersion)
// and so the one an older child is told apart by.
func (h *externalHarness) agentCapabilities(t *testing.T) map[string]json.RawMessage {
	t.Helper()
	var res struct {
		AgentCapabilities map[string]json.RawMessage `json:"agentCapabilities"`
	}
	if err := json.Unmarshal(h.handshake, &res); err != nil {
		t.Fatalf("decode the initialize result: %v", err)
	}
	return res.AgentCapabilities
}

// sessionParams is one session/new's params over this project.
func (h *externalHarness) sessionParams(extra map[string]any) map[string]any {
	params := map[string]any{"cwd": h.work, "mcpServers": []any{}}
	for k, v := range extra {
		params[k] = v
	}
	return params
}

// createSession issues session/new and answers its error unchanged.
func (h *externalHarness) createSession(t *testing.T, extra map[string]any) (SessionResponse, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var res SessionResponse
	err := h.callErr(ctx, "session/new", h.sessionParams(extra), &res)
	return res, err
}

// newSession issues session/new, failing the test when it is refused.
func (h *externalHarness) newSession(t *testing.T, extra map[string]any) SessionResponse {
	t.Helper()
	res, err := h.createSession(t, extra)
	if err != nil {
		t.Fatalf("session/new: %v", err)
	}
	if res.SessionID == "" {
		t.Fatal("session/new answered no session id")
	}
	return res
}

// externalSession is the extra params a session on the scripted agent asks for.
func externalSession() map[string]any {
	return map[string]any{"externalAgent": externalAgentName}
}

// promptErr runs one turn and answers its result and error unchanged.
func (h *externalHarness) promptErr(ctx context.Context, sessionID, text string) (PromptTurnResult, error) {
	var res PromptTurnResult
	err := h.callErr(ctx, "session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    []any{map[string]any{"type": "text", "text": text}},
	}, &res)
	return res, err
}

// prompt runs one turn, failing the test when it is refused.
func (h *externalHarness) prompt(t *testing.T, sessionID, text string) PromptTurnResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := h.promptErr(ctx, sessionID, text)
	if err != nil {
		t.Fatalf("session/prompt: %v", err)
	}
	return res
}

// status reads one session's status.
func (h *externalHarness) status(t *testing.T, sessionID string) acpwire.SessionStatus {
	t.Helper()
	var status acpwire.SessionStatus
	h.call(t, acpwire.MethodStatus, map[string]any{"sessionId": sessionID}, &status)
	return status
}

// stack reads one session's stack.
func (h *externalHarness) stack(t *testing.T, sessionID string) acpwire.StackSnapshot {
	t.Helper()
	var snap acpwire.StackSnapshot
	h.call(t, acpwire.MethodStack, map[string]any{"sessionId": sessionID}, &snap)
	return snap
}

// diff reads one session's diff.
func (h *externalHarness) diff(t *testing.T, sessionID string) DiffResult {
	t.Helper()
	var res DiffResult
	h.call(t, "session/diff", map[string]any{"sessionId": sessionID}, &res)
	return res
}

// resume reopens one session in this server.
func (h *externalHarness) resume(t *testing.T, sessionID string) {
	t.Helper()
	var res json.RawMessage
	h.call(t, "session/resume", h.sessionParams(map[string]any{"sessionId": sessionID}), &res)
}

// agentCalls is the params of the agent's calls of one method, in order.
func agentCalls(agent *extagenttest.Agent, method string) []json.RawMessage {
	var out []json.RawMessage
	for _, call := range agent.Calls() {
		if call.Method == method {
			out = append(out, call.Params)
		}
	}
	return out
}

// TestSessionNewStartsAnExternalAgent: session/new names the agent, and the
// session that comes back runs its turns on it with no provider configured.
func TestSessionNewStartsAnExternalAgent(t *testing.T) {
	p := newExternalProject(t)
	// A client without the marshal capability takes the ordinary ACP turn path
	// (newTurnManagerFor), which is the path an external agent must not lose.
	h := p.serve(t, false)

	res := h.newSession(t, externalSession())
	status := h.status(t, res.SessionID)
	if !status.AgentReady {
		t.Fatal("the session reports no agent, though its turns run on one")
	}
	if status.ExternalAgent != externalAgentLabel {
		t.Fatalf("status.ExternalAgent = %q, want the agent's label %q", status.ExternalAgent, externalAgentLabel)
	}

	// A turn actually runs on the agent: this exercises the turn manager's
	// lookup, so a regression to rt.Runner would fail here and not only on a
	// session that never prompts.
	turn := h.prompt(t, res.SessionID, "say hello")
	if turn.StopReason != "end_turn" {
		t.Fatalf("stopReason = %q, want end_turn", turn.StopReason)
	}

	// The child advertises the capability a bridge reads before it sends the
	// field at all.
	if _, ok := h.agentCapabilities(t)["externalAgents"]; !ok {
		t.Fatal("initialize does not advertise externalAgents")
	}
}

// TestSessionNewRefusesAnUnknownExternalAgent: a name the config does not
// offer is invalid params, before any session exists. The wire carries the code
// and the opaque sentence F-SEC-37 gives an invalid-params refusal; the
// runtime's own sentence is in the server's log.
func TestSessionNewRefusesAnUnknownExternalAgent(t *testing.T) {
	p := newExternalProject(t)
	h := p.serve(t, false)

	_, err := h.createSession(t, map[string]any{"externalAgent": "nope"})
	var coded *rpc.Error
	if !errors.As(err, &coded) {
		t.Fatalf("session/new error = %v, want a coded refusal", err)
	}
	if coded.Code != invalidParams {
		t.Fatalf("session/new error code = %d, want %d (invalid params); error = %v", coded.Code, invalidParams, err)
	}
	if got := h.host.manager.All(); len(got) != 0 {
		t.Fatalf("a refused session/new left %d session(s) running", len(got))
	}
}

func TestSessionNewRefusesAnAgentProjectWithoutAnAgent(t *testing.T) {
	p := newExternalProject(t)
	h := p.serve(t, false)

	_, err := h.createSession(t, map[string]any{"externalAgentProject": p.work})
	var coded *rpc.Error
	if !errors.As(err, &coded) {
		t.Fatalf("session/new error = %v, want a coded refusal", err)
	}
	if coded.Code != invalidParams {
		t.Fatalf("session/new error code = %d, want %d (invalid params); error = %v", coded.Code, invalidParams, err)
	}
	if got := h.host.manager.All(); len(got) != 0 {
		t.Fatalf("a refused session/new left %d session(s) running", len(got))
	}
}

func TestSessionNewRefusesARelativeAgentProject(t *testing.T) {
	p := newExternalProject(t)
	h := p.serve(t, false)

	params := externalSession()
	params["externalAgentProject"] = "relative/project"
	_, err := h.createSession(t, params)
	var coded *rpc.Error
	if !errors.As(err, &coded) {
		t.Fatalf("session/new error = %v, want a coded refusal", err)
	}
	if coded.Code != invalidParams {
		t.Fatalf("session/new error code = %d, want %d (invalid params); error = %v", coded.Code, invalidParams, err)
	}
	if got := h.host.manager.All(); len(got) != 0 {
		t.Fatalf("a refused session/new left %d session(s) running", len(got))
	}
}

// TestAnExternalTurnStreamsToTheClient: an ordinary client sees the agent's
// own text in the turn's session/update frames.
func TestAnExternalTurnStreamsToTheClient(t *testing.T) {
	p := newExternalProject(t)
	p.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("hello from the scripted agent")
		return "end_turn", nil
	}
	h := p.serve(t, false)

	res := h.newSession(t, externalSession())
	turn := h.prompt(t, res.SessionID, "say hello")
	if turn.StopReason != "end_turn" {
		t.Fatalf("stopReason = %q, want end_turn", turn.StopReason)
	}
	h.waitFrame(t, "session/update", "hello from the scripted agent")
}

// TestAnExternalTurnEndsInAFinalNode: the turn's text is the last final node
// of the session's stack, which is what a factory reads.
func TestAnExternalTurnEndsInAFinalNode(t *testing.T) {
	p := newExternalProject(t)
	p.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("the agent's last word")
		return "end_turn", nil
	}
	h := p.serve(t, false)

	res := h.newSession(t, externalSession())
	h.prompt(t, res.SessionID, "finish")

	snap := h.stack(t, res.SessionID)
	var final *acpwire.WireNode
	for i := range snap.Nodes {
		node := &snap.Nodes[i]
		if node.Kind == acpwire.KindFinal && node.Message != nil {
			final = node
		}
	}
	if final == nil {
		t.Fatalf("the stack holds no final node; it has %d node(s)", len(snap.Nodes))
	}
	if !strings.Contains(final.Message.Content, "the agent's last word") {
		t.Fatalf("the last final node = %q, want the agent's text", final.Message.Content)
	}
}

// TestAnExternalPermissionReachesTheClient: the agent's own request arrives as
// session/request_permission, and the client's answer decides the call.
func TestAnExternalPermissionReachesTheClient(t *testing.T) {
	p := newExternalProject(t)
	asked := make(chan string, 2)
	p.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		raw, err := turn.Ask("session/request_permission", map[string]any{
			"sessionId": "s1",
			"toolCall": map[string]any{
				"toolCallId": "call-1",
				"kind":       "execute",
				"title":      "Run the migration",
			},
			"options": []any{
				map[string]any{"optionId": "allow-once", "name": "Allow once", "kind": "allow_once"},
				map[string]any{"optionId": "reject-once", "name": "Reject", "kind": "reject_once"},
			},
		})
		if err != nil {
			return "", err
		}
		var answer struct {
			Outcome struct {
				Outcome  string `json:"outcome"`
				OptionID string `json:"optionId"`
			} `json:"outcome"`
		}
		if err := json.Unmarshal(raw, &answer); err != nil {
			return "", fmt.Errorf("decode the permission answer: %w", err)
		}
		asked <- answer.Outcome.Outcome + " " + answer.Outcome.OptionID
		return "end_turn", nil
	}

	var approve atomic.Bool
	h := p.serve(t, false)
	h.onRequest(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		if method != "session/request_permission" {
			return nil, &rpc.Error{Code: -32601, Message: "method not found: " + method}
		}
		return map[string]any{"approved": approve.Load()}, nil
	})

	res := h.newSession(t, externalSession())

	approve.Store(true)
	h.prompt(t, res.SessionID, "run it")
	h.waitFrame(t, "session/request_permission", "Run the migration")
	if got := <-asked; got != "selected allow-once" {
		t.Fatalf("the approved call was answered %q, want the allow-once option", got)
	}

	approve.Store(false)
	h.prompt(t, res.SessionID, "run it again")
	if got := <-asked; got != "selected reject-once" {
		t.Fatalf("the refused call was answered %q, want the reject option", got)
	}
}

// TestAnExternalQuestionReachesTheClient: the agent's form question arrives as
// session/request_question, and the answer goes back to the agent as content.
func TestAnExternalQuestionReachesTheClient(t *testing.T) {
	p := newExternalProject(t)
	asked := make(chan string, 1)
	p.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		raw, err := turn.Ask("elicitation/create", map[string]any{
			"mode":    "form",
			"message": "Which release channel?",
			"requestedSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"channel": map[string]any{
						"type":  "string",
						"title": "Channel",
						"enum":  []any{"stable", "beta"},
					},
				},
				"required": []any{"channel"},
			},
		})
		if err != nil {
			return "", err
		}
		var answer struct {
			Action  string         `json:"action"`
			Content map[string]any `json:"content"`
		}
		if err := json.Unmarshal(raw, &answer); err != nil {
			return "", fmt.Errorf("decode the elicitation answer: %w", err)
		}
		asked <- fmt.Sprintf("%s %v", answer.Action, answer.Content["channel"])
		return "end_turn", nil
	}

	h := p.serve(t, false)
	h.onRequest(func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		if method != "session/request_question" {
			return nil, &rpc.Error{Code: -32601, Message: "method not found: " + method}
		}
		var req QuestionRequest
		if err := json.Unmarshal(params, &req); err != nil {
			return nil, err
		}
		answers := make([]map[string]any, 0, len(req.Questions))
		for _, q := range req.Questions {
			answers = append(answers, map[string]any{"question": q.Question, "answer": "beta"})
		}
		return map[string]any{"answers": answers}, nil
	})

	res := h.newSession(t, externalSession())
	h.prompt(t, res.SessionID, "pick a channel")
	h.waitFrame(t, "session/request_question", "Which release channel?")
	if got := <-asked; got != "accept beta" {
		t.Fatalf("the agent was answered %q, want the user's choice", got)
	}
}

// TestCancelEndsAnExternalTurn: session/cancel stops the agent's turn, and the
// prompt answers cancelled.
func TestCancelEndsAnExternalTurn(t *testing.T) {
	p := newExternalProject(t)
	started := make(chan struct{})
	p.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		close(started)
		<-turn.Cancelled()
		return "cancelled", nil
	}
	h := p.serve(t, false)
	res := h.newSession(t, externalSession())

	type outcome struct {
		res PromptTurnResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		got, err := h.promptErr(ctx, res.SessionID, "keep going")
		done <- outcome{res: got, err: err}
	}()

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("the agent's turn never started")
	}
	if err := h.conn.Notify("session/cancel", map[string]any{"sessionId": res.SessionID}); err != nil {
		t.Fatalf("session/cancel: %v", err)
	}

	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("session/prompt: %v", got.err)
		}
		if got.res.StopReason != "cancelled" {
			t.Fatalf("stopReason = %q, want cancelled", got.res.StopReason)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the cancelled turn never answered")
	}
}

// externalGit runs git in dir, with the identity a commit needs.
func externalGit(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@e",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@e",
	)
	return cmd.CombinedOutput()
}

// TestAnExternalSessionRunsInItsWorktree: with isolation the agent's own
// session opens in the worktree, and session/diff shows what it wrote there.
func TestAnExternalSessionRunsInItsWorktree(t *testing.T) {
	repo := initTestRepo(t)
	externalTestProject(t, repo)
	p := &externalProject{
		home:  externalTestHome(t),
		work:  repo,
		agent: &extagenttest.Agent{},
	}

	var worktree string
	p.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		if worktree == "" {
			return "", errors.New("the agent's session opened in no worktree")
		}
		if err := os.WriteFile(filepath.Join(worktree, "agent-note.txt"), []byte("written by the agent\n"), 0o600); err != nil {
			return "", err
		}
		// Committed, so the branch carries the file and the session's diff
		// reports it against its base.
		if out, err := externalGit(worktree, "add", "-A"); err != nil {
			return "", fmt.Errorf("git add: %v: %s", err, out)
		}
		if out, err := externalGit(worktree, "commit", "-m", "the agent's work"); err != nil {
			return "", fmt.Errorf("git commit: %v: %s", err, out)
		}
		turn.Text("wrote agent-note.txt")
		return "end_turn", nil
	}
	h := p.serve(t, false)

	res := h.newSession(t, map[string]any{
		"externalAgent": externalAgentName,
		"isolation":     map[string]any{},
	})
	if res.Workspace == nil || res.Workspace.ActiveRoot == "" {
		t.Fatal("session/new isolated nothing")
	}
	if res.Workspace.ActiveRoot == repo {
		t.Fatal("the session was not isolated in a worktree")
	}
	worktree = res.Workspace.ActiveRoot

	h.prompt(t, res.SessionID, "write a note")

	// The agent's own session was opened in the worktree, not the project.
	opened := agentCalls(p.agent, "session/new")
	if len(opened) != 1 {
		t.Fatalf("the agent opened %d session(s), want 1", len(opened))
	}
	var params struct {
		Cwd string `json:"cwd"`
	}
	if err := json.Unmarshal(opened[0], &params); err != nil {
		t.Fatalf("decode the agent's session/new: %v", err)
	}
	if params.Cwd != worktree {
		t.Fatalf("the agent's session opened in %q, want the worktree %q", params.Cwd, worktree)
	}

	diff := h.diff(t, res.SessionID)
	paths := make([]string, 0, len(diff.Files))
	for _, file := range diff.Files {
		paths = append(paths, file.Path)
	}
	if !strings.Contains(strings.Join(paths, ","), "agent-note.txt") {
		t.Fatalf("session/diff files = %v, want the file the agent wrote", paths)
	}
}

// TestStatusNamesTheExternalAgent: the status names the agent a session runs
// on, and names none for another session on Marshal's own.
func TestStatusNamesTheExternalAgent(t *testing.T) {
	p := newExternalProject(t)
	h := p.serve(t, true)

	external := h.newSession(t, externalSession())
	if got := h.status(t, external.SessionID).ExternalAgent; got != externalAgentLabel {
		t.Fatalf("the external session's status names %q, want the agent's label %q", got, externalAgentLabel)
	}

	// Another session, on Marshal's own agent, names none.
	own := h.newSession(t, nil)
	if got := h.status(t, own.SessionID).ExternalAgent; got != "" {
		t.Fatalf("the ordinary session's status names %q, want none", got)
	}
}

// TestTheStatusNamesTheAgentsLabel: the status names the agent as a person
// sees it — its configured label — and not the [external_agents.<name>] key a
// config is keyed by, so a Studio lists "Scripted Agent" rather than
// "scripted".
func TestTheStatusNamesTheAgentsLabel(t *testing.T) {
	p := newExternalProject(t)
	h := p.serve(t, true)

	res := h.newSession(t, externalSession())
	status := h.status(t, res.SessionID)
	if status.ExternalAgent != externalAgentLabel {
		t.Fatalf("status.ExternalAgent = %q, want the agent's label %q", status.ExternalAgent, externalAgentLabel)
	}
	if status.ExternalAgent == externalAgentName {
		t.Fatalf("the status names the config key %q, not the agent's label", status.ExternalAgent)
	}
}

// TestResumeContinuesAnExternalSession: a second server reopens the session and
// loads the agent's own session rather than starting a new conversation.
func TestResumeContinuesAnExternalSession(t *testing.T) {
	p := newExternalProject(t)
	p.agent.LoadSession = true
	first := p.serve(t, false)

	res := first.newSession(t, externalSession())
	first.prompt(t, res.SessionID, "before the restart")
	created := agentCalls(p.agent, "session/new")
	if len(created) != 1 {
		t.Fatalf("the agent opened %d session(s), want 1", len(created))
	}
	first.close()

	second := p.serve(t, false)
	second.resume(t, res.SessionID)
	if turn := second.prompt(t, res.SessionID, "after the restart"); turn.StopReason != "end_turn" {
		t.Fatalf("stopReason after the resume = %q, want end_turn", turn.StopReason)
	}

	// The second server loaded the agent's session rather than opening one.
	loaded := agentCalls(p.agent, "session/load")
	if len(loaded) != 1 {
		t.Fatalf("the second server loaded %d agent session(s), want 1", len(loaded))
	}
	if !strings.Contains(string(loaded[0]), "s1") {
		t.Fatalf("the loaded agent session = %s, want the one the first turn opened", loaded[0])
	}
}
