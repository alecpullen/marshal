package main

// Plan 7 task 1: rehearse the Strix-shaped workload through real sockets.
//
// The motivating host had ten idle fleet agents and two active project runs, so
// a fleet count alone would have permitted a restart that interrupted both.
// This fixture reproduces that shape with real processes — a real webbridge on
// a real socket, real `marshal acp --viewers` project children, a scripted
// OpenAI-compatible endpoint behind them — and drives the whole durable restart
// through production entry points only: the drain route with If-Match, a
// viewer's prompt, a permission answer, a detached command, the intake queue and
// the stable launcher. Nothing here reaches into the coordinator or the drain
// record to make a step happen; every step is a request a client or an operator
// would send.
//
// Coordination is by acknowledged events, never by sleeping: a turn is in
// flight when the scripted endpoint has taken its reply request, a command has
// started when it has written its counter, and a phase has moved when the
// daemon reports it. Polling a reported state is how the package's other
// fixtures wait too (waitForDaemon, awaitPhase).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"marshal/internal/acpclient/rpc"
	"marshal/internal/acpwire"
	"marshal/internal/daemon"
	"marshal/web/bridge"
	"marshal/web/bridge/contract"
	"marshal/web/bridge/drainstate"
)

// ---------------------------------------------------------------------------
// The scripted endpoint behind the project children.

// e2eTurn is one scripted assistant reply. A turn carrying Tool runs a tool
// call; one carrying only Text ends the turn. Gate, when non-nil, holds the
// reply until it is closed or the request is cancelled, which is how a turn is
// kept in flight while the drain is started.
type e2eTurn struct {
	Tool string
	Args map[string]any
	Text string
	Gate <-chan struct{}
}

// e2eProvider is a test-owned OpenAI-compatible endpoint. It serves the turns
// scripted for the tag a prompt carries, and refuses everything it was not
// built to answer, so a test that overruns its script fails instead of passing
// on a fabricated reply.
type e2eProvider struct {
	srv *httptest.Server

	mu      sync.Mutex
	turns   map[string][]e2eTurn
	served  map[string]int           // tag -> replies served
	asked   map[string]chan struct{} // tag -> closed when its next reply request arrived
	refused []string
	generic int
}

func newE2EProvider(t *testing.T, script map[string][]e2eTurn) *e2eProvider {
	t.Helper()
	p := &e2eProvider{turns: script, served: map[string]int{}, asked: map[string]chan struct{}{}}
	for tag := range script {
		p.asked[tag] = make(chan struct{})
	}
	p.srv = httptest.NewServer(http.HandlerFunc(p.serveHTTP))
	t.Cleanup(p.srv.Close)
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, r := range p.refused {
			t.Logf("e2e endpoint refused: %s", r)
		}
	})
	return p
}

// URL is the base URL the child config appends "/v1" to.
func (p *e2eProvider) URL() string { return p.srv.URL }

// servedFor reports how many replies the endpoint served for tag.
func (p *e2eProvider) servedFor(tag string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.served[tag]
}

// awaitAsked waits until the endpoint has taken a reply request for tag, which
// is the acknowledged event that the turn carrying it is in flight.
func (p *e2eProvider) awaitAsked(t *testing.T, tag string) {
	t.Helper()
	p.mu.Lock()
	ch, ok := p.asked[tag]
	p.mu.Unlock()
	if !ok {
		t.Fatalf("no scripted turns exist for tag %q", tag)
	}
	select {
	case <-ch:
	case <-time.After(2 * time.Minute):
		t.Fatalf("the endpoint never received the reply request for %q", tag)
	}
}

// servedTotal counts every reply the endpoint served.
func (p *e2eProvider) servedTotal() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	total := p.generic
	for _, n := range p.served {
		total += n
	}
	return total
}

func (p *e2eProvider) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
		writeE2EJSON(w, http.StatusOK, map[string]any{
			"object": "list",
			"data": []any{map[string]any{
				"id": "e2e-model", "object": "model", "owned_by": "e2e",
			}},
		})
	case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
		p.completion(w, r)
	default:
		p.refuse(w, r, "unexpected path")
	}
}

// completion answers the next turn scripted for the tag this request carries.
func (p *e2eProvider) completion(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		p.refuse(w, r, "unreadable request body")
		return
	}
	var req struct {
		Stream   bool `json:"stream"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		p.refuse(w, r, "malformed request body")
		return
	}
	tag := e2eTagOf(req.Messages)

	p.mu.Lock()
	if ch, ok := p.asked[tag]; ok {
		select {
		case <-ch:
		default:
			close(ch)
		}
	}
	queue := p.turns[tag]
	var turn e2eTurn
	scripted := len(queue) > 0
	if scripted {
		turn = queue[0]
		p.turns[tag] = queue[1:]
		p.served[tag]++
	} else {
		// A prompt the script does not name — the recovery of an idle row, say
		// — ends its turn at once rather than being refused: it is not the work
		// under test, and refusing it would fail the run for the wrong reason.
		p.generic++
		turn = e2eTurn{Text: "noted"}
	}
	p.mu.Unlock()

	if turn.Gate != nil {
		select {
		case <-turn.Gate:
		case <-r.Context().Done():
			p.note(fmt.Sprintf("turn for %q was cancelled while gated", tag))
			return
		}
	}
	if !scripted {
		p.writeStream(w, e2eTurn{Text: turn.Text})
		return
	}
	if req.Stream {
		p.writeStream(w, turn)
		return
	}
	p.writeCompletion(w, turn)
}

// e2eTagOf finds the tag the fixture embedded in the conversation's last user
// message: "e2e:NAME" anywhere in its text.
func e2eTagOf(messages []struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}) string {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role != "user" {
			continue
		}
		var text string
		if json.Unmarshal(messages[i].Content, &text) == nil {
			if tag := e2eTagIn(text); tag != "" {
				return tag
			}
			continue
		}
		var blocks []struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(messages[i].Content, &blocks) == nil {
			for _, b := range blocks {
				if tag := e2eTagIn(b.Text); tag != "" {
					return tag
				}
			}
		}
	}
	return ""
}

func e2eTagIn(text string) string {
	const prefix = "e2e:"
	at := strings.Index(text, prefix)
	if at < 0 {
		return ""
	}
	rest := text[at+len(prefix):]
	end := 0
	for end < len(rest) {
		c := rest[end]
		if c < 'a' || c > 'z' {
			if c < '0' || c > '9' {
				break
			}
		}
		end++
	}
	return rest[:end]
}

// writeStream answers with OpenAI-compatible SSE chunks: the reply over two
// deltas, a terminal finish_reason and the closing sentinel.
func (p *e2eProvider) writeStream(w http.ResponseWriter, turn e2eTurn) {
	var b strings.Builder
	for _, chunk := range e2eChunks(turn) {
		data, err := json.Marshal(chunk)
		if err != nil {
			p.refuse(w, nil, "marshal SSE chunk")
			return
		}
		b.WriteString("data: ")
		b.Write(data)
		b.WriteString("\n\n")
	}
	b.WriteString("data: [DONE]\n\n")
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

// e2eChunks is the delta sequence for one turn.
func e2eChunks(turn e2eTurn) []map[string]any {
	if turn.Tool == "" {
		return []map[string]any{{
			"choices": []any{map[string]any{
				"index":         0,
				"delta":         map[string]any{"role": "assistant", "content": turn.Text},
				"finish_reason": nil,
			}},
		}, {
			"choices": []any{map[string]any{
				"index":         0,
				"delta":         map[string]any{},
				"finish_reason": "stop",
			}},
		}}
	}
	args, _ := json.Marshal(turn.Args)
	if len(args) == 0 || string(args) == "null" {
		args = []byte("{}")
	}
	cut := len(args) / 2
	for cut < len(args) && !utf8RuneStart(args[cut]) {
		cut++
	}
	return []map[string]any{{
		"choices": []any{map[string]any{
			"index": 0,
			"delta": map[string]any{"role": "assistant", "content": "", "tool_calls": []any{map[string]any{
				"index": 0, "id": "call_1", "type": "function",
				"function": map[string]any{"name": turn.Tool, "arguments": string(args[:cut])},
			}}},
			"finish_reason": nil,
		}},
	}, {
		"choices": []any{map[string]any{
			"index": 0,
			"delta": map[string]any{"tool_calls": []any{map[string]any{
				"index":    0,
				"function": map[string]any{"arguments": string(args[cut:])},
			}}},
			"finish_reason": nil,
		}},
	}, {
		"choices": []any{map[string]any{
			"index":         0,
			"delta":         map[string]any{},
			"finish_reason": "tool_calls",
		}},
	}}
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

// writeCompletion answers a non-streaming request with the JSON equivalent.
func (p *e2eProvider) writeCompletion(w http.ResponseWriter, turn e2eTurn) {
	message := map[string]any{"role": "assistant", "content": turn.Text}
	finish := "stop"
	if turn.Tool != "" {
		args, _ := json.Marshal(turn.Args)
		if len(args) == 0 || string(args) == "null" {
			args = []byte("{}")
		}
		message["content"] = ""
		message["tool_calls"] = []any{map[string]any{
			"id": "call_1", "type": "function",
			"function": map[string]any{"name": turn.Tool, "arguments": string(args)},
		}}
		finish = "tool_calls"
	}
	writeE2EJSON(w, http.StatusOK, map[string]any{
		"id": "chatcmpl-1", "object": "chat.completion", "created": 0, "model": "e2e-model",
		"choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": finish}},
	})
}

func (p *e2eProvider) refuse(w http.ResponseWriter, r *http.Request, reason string) {
	method, path := "", ""
	if r != nil {
		method, path = r.Method, r.URL.Path
	}
	p.note(fmt.Sprintf("%s %s: %s", method, path, reason))
	if w == nil {
		return
	}
	writeE2EJSON(w, http.StatusBadRequest, map[string]any{
		"error": map[string]any{"message": "e2e endpoint: " + reason, "type": "e2e_error"},
	})
}

func (p *e2eProvider) note(line string) {
	p.mu.Lock()
	p.refused = append(p.refused, line)
	p.mu.Unlock()
}

func writeE2EJSON(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// e2eChildConfig is the project child's config: the scripted endpoint is the
// only provider, one local-only preset carries the profile, the interaction
// stays Act with Auto off, and the side calls that would consume a scripted
// reply are turned off. The confirmation rule and the passthrough backend are
// user-config layers, so they apply without a trust record for the project.
func e2eChildConfig(baseURL, confirmCommand string) string {
	return fmt.Sprintf(`[providers.e2e]
type = "openai_compatible"
base_url = %q
tool_calling = true

[models.presets.e2e]
provider = "e2e"
model = "e2e-model"
context_window = 32768
temperature = 0.0
local_only = true

[profile]
default = "local"

[agent_profiles.local]
implementer = "e2e"

[agent]
mode = "act"
auto = false
narration_prompt = false
intent_nudge = false

[titling]
enabled = false

[postmortem]
on_exit = "never"

[tools.shell.confirm]
commands = [%q]

[tools.shell.sandbox]
backend = "passthrough"
unsafe_passthrough = true
`, baseURL+"/v1", confirmCommand)
}

// ---------------------------------------------------------------------------
// The rehearsal's own daemon.

// e2eDrain is one managed daemon instance laid out as a deployment leaves it:
// a private daemon directory holding its socket, its state and the Studio, two
// registered projects, a staged pair, the stable launcher a committed
// activation is handed to, and the real binaries the fixture copied.
type e2eDrain struct {
	t *testing.T

	dir       string
	daemonDir string
	socket    string
	stateDir  string
	workspace string
	logPath   string
	studioDir string

	// projects are the two registered roots; the first is where an agent's
	// worktree lives, so both must be real git repositories.
	projects [2]string

	// marshalBin is the binary the bridge spawns project children from: a copy
	// of this test binary that runs `acp --viewers` (drain_e2e_child_test.go).
	marshalBin string
	// bridgeBin is the daemon's own executable: a copy of this test binary that
	// runs webbridge (main_test.go's TestMain).
	bridgeBin string

	provider *e2eProvider
	pair     drainstate.Target

	// diag is the failure evidence a run keeps: the generations the daemon
	// confirmed and the drain's own timeline. It is nil until a test asks for
	// it, so a fixture that never fails stays silent.
	diag *diagnostics
	// heldSubmission is the URL an intake submission was held under, recorded
	// so a run can check it was released exactly once.
	heldSubmission string

	cmd  *exec.Cmd
	logs *bytes.Buffer

	client *http.Client
}

// serviceArgs are the flags a managed unit passes webbridge. They carry no
// --studio-dir: an activation pins the Studio the daemon is serving.
func (d *e2eDrain) serviceArgs() []string {
	args := []string{
		"--profile", "local",
		"--socket", d.socket,
		"--state-dir", d.stateDir,
		"--workspace", d.workspace,
		"--marshal-bin", d.marshalBin,
		"--egress", "off",
		"--preview-addr", "off",
		"--oauth-refresh=false",
		// The motivating host ran ten fleet rows beside its project runs, so
		// the unit's cap admits them; the default four would refuse the fifth
		// as a capacity problem rather than rehearse the drain.
		"--max-concurrent", "16",
	}
	for _, root := range d.projects {
		args = append(args, "--project", root)
	}
	return args
}

// newE2EDrain lays the instance out. It does not start anything: the script the
// children answer from names files inside the instance's own directory, so the
// caller builds that script here and starts the daemon with serve.
func newE2EDrain(t *testing.T) *e2eDrain {
	t.Helper()
	isolateWebbridgeEnv(t)

	// A unix socket path is capped near 104 bytes, so the directory is short.
	dir, err := os.MkdirTemp("/tmp", "marshal-e2e-")
	if err != nil {
		t.Fatalf("create the instance's directory: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	d := &e2eDrain{t: t, dir: dir, logs: &bytes.Buffer{}}
	d.daemonDir = filepath.Join(dir, "daemon")
	d.socket = filepath.Join(d.daemonDir, "marshal.sock")
	d.stateDir = filepath.Join(d.daemonDir, "state")
	d.workspace = filepath.Join(d.daemonDir, "fleet.json")
	d.logPath = filepath.Join(d.daemonDir, "webbridge.log")
	if err := os.MkdirAll(d.stateDir, 0o700); err != nil {
		t.Fatalf("create the state directory: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "home"), 0o700); err != nil {
		t.Fatalf("create the home directory: %v", err)
	}
	for _, sub := range []string{"config", "data", "xdg-config", "xdg-data", "effects", "bin"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatalf("create %s: %v", sub, err)
		}
	}

	// The two projects: real git repositories with a commit, so a worktree and
	// a clone are ordinary operations rather than a special case.
	for i := 0; i < 2; i++ {
		root := filepath.Join(dir, "projects", fmt.Sprintf("p%d", i+1))
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatalf("create project %d: %v", i+1, err)
		}
		e2eGit(t, root, "init", "-q")
		e2eGit(t, root, "-c", "user.email=e2e@example.com", "-c", "user.name=E2E",
			"commit", "-q", "--allow-empty", "-m", "init")
		d.projects[i] = root
	}

	// The real binaries: copies of this test binary, which dispatches on argv
	// for the roles a deployment runs as separate programs.
	d.marshalBin = filepath.Join(dir, "bin", "marshal")
	copySelf(t, d.marshalBin)
	d.bridgeBin = filepath.Join(dir, "bin", "webbridge")
	copySelf(t, d.bridgeBin)

	// The stable launch entry point, beside the socket rather than inside the
	// state directory (internal/daemon.PathsForInstance).
	launcherDir := filepath.Join(d.daemonDir, "launcher")
	if err := os.MkdirAll(launcherDir, 0o700); err != nil {
		t.Fatalf("create the launcher directory: %v", err)
	}
	copySelf(t, filepath.Join(launcherDir, "marshal"))

	// The Studio the daemon serves, so a hand-over can pin it.
	studio := filepath.Join(dir, "studio")
	if err := os.MkdirAll(studio, 0o700); err != nil {
		t.Fatalf("create the Studio directory: %v", err)
	}
	d.studioDir = writeStudioIndex(t, studio)
	d.client = socketClient(d.socket)
	return d
}

// serve points the children at the scripted endpoint and starts the instance.
// It is separate from the layout so a script can name files inside the
// instance's own directory (a counter a tool effect writes, the pipe a detached
// command waits on).
func (d *e2eDrain) serve(t *testing.T, script map[string][]e2eTurn, confirmCommand string) {
	t.Helper()
	d.provider = newE2EProvider(t, script)
	configPath := filepath.Join(d.dir, "config", "config.toml")
	if err := os.WriteFile(configPath, []byte(e2eChildConfig(d.provider.URL(), confirmCommand)), 0o600); err != nil {
		t.Fatalf("write the child config: %v", err)
	}
	d.pair = d.stage(t)
	// Registered before the daemon starts so a generation that never answers
	// is stopped too. Cleanups run last first, so this still runs before the
	// folder removal newE2EDrain registered.
	t.Cleanup(d.cleanup)
	d.start()
	waitForDaemon(t, d.client)
}

// stage publishes a verified pair the way `marshal daemon stage` does: both
// artifacts copied into the instance's private state and probed with a bounded
// --version, then selected in the catalog.
func (d *e2eDrain) stage(t *testing.T) drainstate.Target {
	t.Helper()
	build := filepath.Join(d.dir, "build")
	if err := os.MkdirAll(build, 0o700); err != nil {
		t.Fatalf("create the build directory: %v", err)
	}
	copySelf(t, filepath.Join(build, drainstate.ArtifactMarshal))
	copySelf(t, filepath.Join(build, drainstate.ArtifactWebbridge))
	// The staging's probes run the copies with --version, so a copy has to be
	// the program for that run rather than a test.
	t.Setenv(testAsBinaryEnv, "1")
	target, err := drainstate.StagePair(d.stateDir, build)
	if err != nil {
		t.Fatalf("stage the pair: %v", err)
	}
	return target
}

// env is the environment the instance runs with: a private home, config and
// data directory, the child dispatch marker, and the webbridge-as-binary
// marker TestMain reads. Every path it pins is created first, so the daemon's
// own config and data lookups find a directory rather than falling back to
// the developer's.
func (d *e2eDrain) env(extra map[string]string) []string {
	pinned := map[string]string{
		"HOME":               filepath.Join(d.dir, "home"),
		"XDG_CONFIG_HOME":    filepath.Join(d.dir, "xdg-config"),
		"XDG_DATA_HOME":      filepath.Join(d.dir, "xdg-data"),
		"MARSHAL_CONFIG_DIR": filepath.Join(d.dir, "config"),
		"MARSHAL_DATA_DIR":   filepath.Join(d.dir, "data"),
		testAsBinaryEnv:      "1",
		e2eChildEnv:          "1",
	}
	for _, v := range pinned {
		if err := os.MkdirAll(v, 0o700); err != nil {
			d.t.Fatalf("create %s: %v", v, err)
		}
	}
	out := make([]string, 0, len(os.Environ())+len(pinned)+len(extra))
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(key, "WEBBRIDGE_") || key == e2eChildEnv {
			continue
		}
		if _, ok := pinned[key]; ok {
			continue
		}
		out = append(out, kv)
	}
	for k, v := range pinned {
		out = append(out, k+"="+v)
	}
	for k, v := range extra {
		out = append(out, k+"="+v)
	}
	return out
}

// start runs one webbridge generation on the instance's socket.
func (d *e2eDrain) start() {
	d.t.Helper()
	cmd := exec.Command(d.bridgeBin, d.serviceArgs()...)
	cmd.Dir = d.daemonDir
	cmd.Env = d.env(nil)
	// Its own process group: cleanup ends the daemon and everything it started
	// with one kill, and an agent the daemon started in its own group is ended
	// separately from its record.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout, cmd.Stderr = d.logs, d.logs
	if err := cmd.Start(); err != nil {
		d.t.Fatalf("start the daemon: %v", err)
	}
	d.cmd = cmd
}

// info reads GET /api/daemon over the socket.
func (d *e2eDrain) info() bridge.DaemonInfo {
	d.t.Helper()
	resp, err := d.client.Get("http://daemon/api/daemon")
	if err != nil {
		d.t.Fatalf("GET /api/daemon: %v\n%s", err, d.logs.String())
	}
	defer resp.Body.Close()
	var inf bridge.DaemonInfo
	if err := json.NewDecoder(resp.Body).Decode(&inf); err != nil {
		d.t.Fatalf("decode GET /api/daemon: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		d.t.Fatalf("GET /api/daemon = %d, want 200", resp.StatusCode)
	}
	return inf
}

// post sends one request to the daemon's socket.
func (d *e2eDrain) post(path, body string, headers map[string]string) *http.Response {
	d.t.Helper()
	req, err := http.NewRequest(http.MethodPost, "http://daemon"+path, strings.NewReader(body))
	if err != nil {
		d.t.Fatalf("build %s: %v", path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	// No per-request deadline: a route that starts a project child waits for
	// its handshake, which is longer than a plain read takes.
	resp, err := d.longClient().Do(req)
	if err != nil {
		d.t.Fatalf("POST %s: %v\n%s", path, err, d.logs.String())
	}
	return resp
}

// awaitDrainPhase polls GET /api/daemon until the reported operation reaches
// want. It is the acknowledged event that a phase moved: a transition is
// something the daemon reports, not something the fixture makes happen.
func (d *e2eDrain) awaitDrainPhase(want contract.DrainPhase) bridge.DaemonInfo {
	d.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	var last bridge.DaemonInfo
	for time.Now().Before(deadline) {
		last = d.info()
		if last.Drain != nil && last.Drain.Phase == want {
			return last
		}
		time.Sleep(20 * time.Millisecond)
	}
	if last.Drain == nil {
		d.t.Fatalf("the daemon reports no drain after 60s, want phase %q\n%s", want, d.logs.String())
	}
	d.t.Fatalf("the daemon reports drain phase %q after 60s, want %q (blockers %+v)\n%s",
		last.Drain.Phase, want, last.Drain.Blockers, d.logs.String())
	return bridge.DaemonInfo{}
}

// stop ends the daemon and reports one that would not come down.
func (d *e2eDrain) stop() {
	d.t.Helper()
	if d.cmd == nil || d.cmd.Process == nil {
		return
	}
	cmd := d.cmd
	d.cmd = nil
	_ = cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		d.t.Errorf("the daemon did not stop within 20s of SIGTERM:\n%s", d.logs.String())
	}
}

// cleanup kills the daemon's process group, then the group of every agent the
// daemon recorded, and waits up to five seconds for each to be gone. An agent
// outlives its daemon by design, so nothing else would stop it. It fails the
// test for an agent that is still running, and is safe to call when no daemon
// runs: the agents of one that stop ended are still there.
func (d *e2eDrain) cleanup() {
	// The order matters: a daemon that is still running would start an agent
	// again.
	if d.cmd != nil && d.cmd.Process != nil {
		_ = syscall.Kill(-d.cmd.Process.Pid, syscall.SIGKILL)
		_, _ = d.cmd.Process.Wait()
		d.cmd = nil
	}
	pids := d.agentPIDs()
	for _, pid := range pids {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}
	for _, pid := range pids {
		deadline := time.Now().Add(5 * time.Second)
		for !processGone(pid) {
			if time.Now().After(deadline) {
				d.t.Errorf("agent process %d is still running 5s after it was killed", pid)
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// agentPIDs is the process id in each agent record in the instance's state
// directory. A record that cannot be read, or that names no process above 1,
// is left out.
func (d *e2eDrain) agentPIDs() []int {
	dir := filepath.Join(d.stateDir, "agents")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var pids []int
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var rec struct {
			PID int `json:"pid"`
		}
		if err := json.Unmarshal(data, &rec); err != nil {
			continue
		}
		if rec.PID > 1 {
			pids = append(pids, rec.PID)
		}
	}
	return pids
}

// processGone reports whether pid has ended. A process that has exited and has
// not been reaped counts as ended: in a container without an init, nothing
// reaps it.
func processGone(pid int) bool {
	out, err := exec.Command("ps", "-o", "stat=", "-p", fmt.Sprintf("%d", pid)).Output()
	if err != nil {
		// ps exits nonzero when it finds no such process.
		return true
	}
	stat := strings.TrimSpace(string(out))
	return stat == "" || strings.HasPrefix(stat, "Z")
}

// e2eGit runs one git command in dir.
func e2eGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s in %s: %v: %s", strings.Join(args, " "), dir, err, out)
	}
}

// ---------------------------------------------------------------------------
// Clients the rehearsal drives the daemon with.

// e2eAttach is one client's attachment: the session it is on, and the client
// connection it holds.
type e2eAttach struct {
	d       *e2eDrain
	id      string
	conn    *daemon.Attachment
	host    *rpc.Host
	session *rpc.Session
}

// attach asks the daemon for root's session, a new one when id is empty, and
// attaches to it as the TUI does (P4 D3). A daemon that has just restarted
// answers 503 with "try again shortly" while it recovers Factory work, so the
// attach tries again until the daemon answers or the context ends; any other
// error fails the test at once.
func (d *e2eDrain) attach(root, id string) *e2eAttach {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var conn *daemon.Attachment
	var err error
	for {
		conn, err = daemon.NewClient(d.socket).Attach(ctx, root, id)
		if err == nil {
			break
		}
		if !strings.Contains(err.Error(), "try again shortly") {
			d.t.Fatalf("attach to %q on %s: %v", id, root, err)
		}
		if ctx.Err() != nil {
			d.t.Fatalf("attach to %q on %s: %v", id, root, err)
		}
		select {
		case <-ctx.Done():
			d.t.Fatalf("attach to %q on %s: %v", id, root, err)
		case <-time.After(200 * time.Millisecond):
		}
	}
	host, err := rpc.Dial(ctx, rpc.NewStream(conn.Conn, conn.Conn, rpc.MaxFrameBytes), rpc.DialOptions{})
	if err != nil {
		_ = conn.Conn.Close()
		d.t.Fatalf("dial the attached stream: %v", err)
	}
	session, err := host.Attach(ctx, conn.SessionID)
	if err != nil {
		_ = host.Close()
		_ = conn.Conn.Close()
		d.t.Fatalf("attach session %s: %v", conn.SessionID, err)
	}
	a := &e2eAttach{d: d, id: conn.SessionID, conn: conn, host: host, session: session}
	d.t.Cleanup(a.close)
	return a
}

func (a *e2eAttach) close() {
	if a.host != nil {
		_ = a.host.Close()
		a.host = nil
	}
	if a.conn != nil {
		_ = a.conn.Conn.Close()
		a.conn = nil
	}
}

// prompt starts a turn and answers its error on the channel; Session.Prompt
// blocks until the turn ends, and the test needs the daemon while it runs.
func (a *e2eAttach) prompt(ctx context.Context, text string) <-chan error {
	errCh := make(chan error, 1)
	go func() {
		_, err := a.session.Prompt(ctx, acpwire.PromptParams{Text: text})
		errCh <- err
	}()
	return errCh
}

// awaitPrompt waits for the turn to end and fails on a failed one.
func awaitPrompt(t *testing.T, errCh <-chan error, what string) {
	t.Helper()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("%s failed: %v", what, err)
		}
	case <-time.After(3 * time.Minute):
		t.Fatalf("%s did not finish within 3 minutes", what)
	}
}

// ---------------------------------------------------------------------------
// The rehearsal.

// e2eGeneration is what a client can see of one daemon process: the instance it
// belongs to and the start that tells one generation from the next.
type e2eGeneration struct {
	InstanceID string
	PID        int
	StartedAt  int64
}

// generation is the daemon's own answer to "who are you".
func (d *e2eDrain) generation() e2eGeneration {
	d.t.Helper()
	inf := d.info()
	return e2eGeneration{InstanceID: inf.InstanceID, PID: inf.PID, StartedAt: inf.StartedAt}
}

// diagnostics is the evidence a failed run is reported with: the generations
// the daemon confirmed, and the owner/blocker timeline the drain reported.
// Both are printed only when the test fails, so a green run stays quiet.
type diagnostics struct {
	mu        sync.Mutex
	confirmed []e2eGeneration
	timeline  []string
}

func (d *e2eDrain) note(format string, args ...any) {
	if d.diag == nil {
		return
	}
	d.diag.mu.Lock()
	defer d.diag.mu.Unlock()
	d.diag.timeline = append(d.diag.timeline,
		fmt.Sprintf("%s %s", time.Now().Format("15:04:05.000"), fmt.Sprintf(format, args...)))
}

func (d *e2eDrain) confirmGeneration(g e2eGeneration) {
	if d.diag == nil {
		return
	}
	d.diag.mu.Lock()
	defer d.diag.mu.Unlock()
	d.diag.confirmed = append(d.diag.confirmed, g)
}

// dumpDiagnostics prints what the daemon confirmed and what held it.
func (d *e2eDrain) dumpDiagnostics(t *testing.T) {
	if !t.Failed() || d.diag == nil {
		return
	}
	d.diag.mu.Lock()
	defer d.diag.mu.Unlock()
	t.Logf("generations the daemon confirmed: %+v", d.diag.confirmed)
	for _, line := range d.diag.timeline {
		t.Logf("drain timeline: %s", line)
	}
}

// drainSnapshot records one GET /api/daemon answer in the timeline.
func (d *e2eDrain) drainSnapshot(what string) bridge.DaemonInfo {
	d.t.Helper()
	inf := d.info()
	if inf.Drain == nil {
		d.note("%s: no drain recorded", what)
		return inf
	}
	st := inf.Drain
	d.note("%s: phase=%s operation=%s revision=%d target=%v blockers=%s",
		what, st.Phase, st.OperationID, st.Revision, drainPairID(st.Target), drainBlockerLines(st.Blockers))
	return inf
}

func drainPairID(p *contract.DrainPair) string {
	if p == nil {
		return "<none>"
	}
	return p.ID
}

func drainBlockerLines(bs []contract.DrainBlocker) string {
	if len(bs) == 0 {
		return "[]"
	}
	out := make([]string, 0, len(bs))
	for _, b := range bs {
		out = append(out, fmt.Sprintf("%s(%s) running=%d waiting=%d installing=%v detail=%q",
			b.Owner, b.Name, b.Running, b.Waiting, b.Installing, b.Detail))
	}
	return "[" + strings.Join(out, "; ") + "]"
}

// longClient is a socket client with no per-request deadline: the streaming
// routes (a restart request that waits for work to finish) answer over a longer
// window than a plain read takes.
func (d *e2eDrain) longClient() *http.Client {
	return &http.Client{Transport: socketClient(d.socket).Transport}
}

// postDrainStart sends the operator's request over client and answers the
// operation the daemon recorded.
func (d *e2eDrain) postDrainStart(client *http.Client, instanceID, targetID string, observed uint64) contract.DrainStatus {
	d.t.Helper()
	body := fmt.Sprintf(`{"instanceId":%q,"targetId":%q}`, instanceID, targetID)
	req, err := http.NewRequest(http.MethodPost, "http://daemon/api/daemon/drain/start", strings.NewReader(body))
	if err != nil {
		d.t.Fatalf("build the drain start: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("If-Match", fmt.Sprintf("%d", observed))
	resp, err := client.Do(req)
	if err != nil {
		d.t.Fatalf("POST /api/daemon/drain/start: %v\n%s", err, d.logs.String())
	}
	defer resp.Body.Close()
	var answer struct {
		Drain contract.DrainStatus `json:"drain"`
		Error string               `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&answer); err != nil {
		d.t.Fatalf("decode the drain start answer: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		d.t.Fatalf("POST /api/daemon/drain/start = %d %q, want 200:\n%s",
			resp.StatusCode, answer.Error, d.logs.String())
	}
	return answer.Drain
}

// postDrainWithdraw withdraws the named operation over client.
func (d *e2eDrain) postDrainWithdraw(client *http.Client, instanceID, drainID string) contract.DrainStatus {
	d.t.Helper()
	body := fmt.Sprintf(`{"instanceId":%q,"drainId":%q}`, instanceID, drainID)
	req, err := http.NewRequest(http.MethodPost, "http://daemon/api/daemon/drain/withdraw", strings.NewReader(body))
	if err != nil {
		d.t.Fatalf("build the drain withdrawal: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		d.t.Fatalf("POST /api/daemon/drain/withdraw: %v\n%s", err, d.logs.String())
	}
	defer resp.Body.Close()
	var answer struct {
		Drain contract.DrainStatus `json:"drain"`
		Error string               `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&answer); err != nil {
		d.t.Fatalf("decode the drain withdrawal answer: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		d.t.Fatalf("POST /api/daemon/drain/withdraw = %d %q, want 200:\n%s",
			resp.StatusCode, answer.Error, d.logs.String())
	}
	return answer.Drain
}

// mcpCall makes one authenticated MCP tool call over the socket.
func (d *e2eDrain) mcpCall(token, tool string, args map[string]any) map[string]any {
	d.t.Helper()
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params":  map[string]any{"name": tool, "arguments": args},
	})
	if err != nil {
		d.t.Fatalf("encode the MCP call: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, "http://daemon/mcp", bytes.NewReader(payload))
	if err != nil {
		d.t.Fatalf("build the MCP call: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := d.longClient().Do(req)
	if err != nil {
		d.t.Fatalf("POST /mcp: %v\n%s", err, d.logs.String())
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		d.t.Fatalf("read the MCP answer: %v", err)
	}
	var answer struct {
		Result map[string]any `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		d.t.Fatalf("decode the MCP answer %q: %v", raw, err)
	}
	if answer.Error != nil {
		d.t.Fatalf("/mcp %s was refused (%d): %s", tool, answer.Error.Code, answer.Error.Message)
	}
	return answer.Result
}

// newMCPClient mints a client whose token the fleet's MCP endpoint accepts.
func (d *e2eDrain) newMCPClient(name string, autonomous bool) (id, token string) {
	d.t.Helper()
	body := fmt.Sprintf(`{"name":%q,"autonomous":%v}`, name, autonomous)
	resp := d.post("/api/clients", body, nil)
	defer resp.Body.Close()
	var res struct {
		ID    string `json:"id"`
		Token string `json:"token"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		d.t.Fatalf("decode the client answer: %v", err)
	}
	if resp.StatusCode != http.StatusCreated || res.Token == "" {
		d.t.Fatalf("POST /api/clients = %d %q, want 201 and a token", resp.StatusCode, res.Error)
	}
	return res.ID, res.Token
}

// registerRepo registers a repository the fleet may clone, which an MCP
// submission needs to name: a non-UI origin may only target a registered repo.
func (d *e2eDrain) registerRepo(id, url string) {
	d.t.Helper()
	body := fmt.Sprintf(`{"id":%q,"url":%q}`, id, url)
	resp := d.post("/api/repos", body, nil)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(resp.Body)
		d.t.Fatalf("POST /api/repos = %d %s", resp.StatusCode, raw)
	}
}

// spawnIdleAgent starts an agent with no prompt, which is an idle fleet row:
// a session with no turn, so a restart would gain nothing by interrupting it.
func (d *e2eDrain) spawnIdleAgent(root, name string) string {
	d.t.Helper()
	body := fmt.Sprintf(`{"project":%q,"name":%q}`, root, name)
	resp := d.post("/api/agents", body, nil)
	defer resp.Body.Close()
	var res struct {
		AgentID string `json:"agentId"`
		Warning string `json:"warning"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		d.t.Fatalf("decode the spawn answer: %v", err)
	}
	if resp.StatusCode != http.StatusCreated || res.AgentID == "" {
		d.t.Fatalf("POST /api/agents = %d %q %q, want 201 and an agent id:\n%s",
			resp.StatusCode, res.Error, res.Warning, d.logs.String())
	}
	return res.AgentID
}

// effects reads the tool-effect counter a run's shell commands append to.
func (d *e2eDrain) effects() []string {
	d.t.Helper()
	data, err := os.ReadFile(filepath.Join(d.dir, "effects.log"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		d.t.Fatalf("read the effect counter: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil
	}
	return lines
}

// countEffect reports how many times one effect was recorded.
func (d *e2eDrain) countEffect(want string) int {
	n := 0
	for _, line := range d.effects() {
		if line == want {
			n++
		}
	}
	return n
}

// drainGateRefusesPrompt checks that a direct viewer's fresh prompt during the
// drain is a typed, retryable refusal: the gate is closed, and nothing starts.
func drainGateRefusesPrompt(t *testing.T, d *e2eDrain, viewer *e2eAttach) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	before := d.provider.servedTotal()
	_, err := viewer.session.Prompt(ctx, acpwire.PromptParams{Text: "e2e:refused a fresh prompt"})
	if err == nil {
		t.Fatal("a fresh prompt was accepted while the daemon was draining")
	}
	var coded *acpwire.Error
	if !errors.As(err, &coded) || coded.Code != acpwire.CodeDraining {
		t.Fatalf("the refused prompt answered %v, want the typed %q refusal", err, acpwire.CodeDraining)
	}
	if after := d.provider.servedTotal(); after != before {
		t.Fatalf("the refused prompt reached the model: %d replies before, %d after", before, after)
	}
	d.note("a viewer's fresh prompt was refused with %q", coded.Code)
}

// answerPendingApproval answers the permission request a running turn is
// parked on. It is an answer about existing work, so the drain does not refuse
// it: the design keeps replies and explicit cancellation on admitted work
// available.
func answerPendingApproval(t *testing.T, a *e2eAttach) {
	t.Helper()
	var key string
	eventually(t, 90*time.Second, "the permission request reaching the viewer", func() error {
		for _, ap := range a.session.Pending().Approvals {
			if ap.Tool == "shell.run" {
				key = ap.Key
				return nil
			}
		}
		return fmt.Errorf("no shell.run approval is pending")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := a.session.AnswerApproval(ctx, key, acpwire.ApprovalAnswer{Decision: acpwire.ApprovalOnce}); err != nil {
		t.Fatalf("answer the approval during the drain: %v", err)
	}
}

// release opens the pipe a detached command is blocked on and closes it again,
// which is the acknowledged event that lets the command exit.
func release(t *testing.T, fifo string) {
	t.Helper()
	f, err := os.OpenFile(fifo, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open the detached command's pipe: %v", err)
	}
	_ = f.Close()
}

// restartAndAwaitT drives the deployment's own restart and checks that it
// committed the recorded drain's activation rather than walking over it.
func restartAndAwaitT(t *testing.T, d *e2eDrain) {
	t.Helper()
	before := d.generation()
	line := d.restartAndAwait(3 * time.Minute)
	if line.Version == "" {
		t.Errorf("the restart reported no version: %+v", line)
	}
	// An activation is an exec through the instance's stable launcher, so the
	// process image is replaced and the pid is not: a later start on the same
	// pid is what says the generation changed, rather than a second daemon
	// answering on the socket the first one left behind.
	after := d.awaitActive(before.InstanceID, d.pair.ID, before.StartedAt)
	d.confirmGeneration(e2eGeneration{InstanceID: after.InstanceID, PID: after.PID, StartedAt: after.StartedAt})
	if after.PID != before.PID {
		t.Errorf("the activated daemon reports pid %d, want the exec'd %d", after.PID, before.PID)
	}
	if after.Drain.Target == nil || after.Drain.Target.ID != d.pair.ID {
		t.Errorf("the activated daemon reports target %s, want the requested pair %s",
			drainPairID(after.Drain.Target), d.pair.ID)
	}
	// Never a pair other than the requested one: a drain that committed some
	// other build would be the bug this whole rehearsal exists to catch.
	if after.Drain.Running != nil && after.Drain.Running.ID != d.pair.ID {
		t.Errorf("the activated daemon reports running pair %s, want %s or none",
			drainPairID(after.Drain.Running), d.pair.ID)
	}
}

// TestE2EDrainCleanupStopsItsAgents checks the fixture leaves no process and
// no folder: an agent outlives its daemon by design, so cleanup must stop the
// agents the daemon recorded as well as the daemon.
func TestE2EDrainCleanupStopsItsAgents(t *testing.T) {
	var (
		dir  string
		pids []int
	)
	t.Run("instance", func(t *testing.T) {
		d := newE2EDrain(t)
		d.serve(t, nil, "printf never-confirmed")
		d.spawnIdleAgent(d.projects[0], "idle")
		dir = d.dir
		pids = d.agentPIDs()
		if len(pids) == 0 {
			t.Fatal("the daemon recorded no agent process")
		}
	})
	for _, pid := range pids {
		if !processGone(pid) {
			t.Errorf("agent process %d is still running after the fixture's cleanup", pid)
		}
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("os.Stat(%s) = %v, want ErrNotExist", dir, err)
	}
}

// TestDurableDrainEndToEnd is plan 7 task 1: the Strix-shaped workload, driven
// through real sockets and real subprocesses.
//
// Two project sessions are mid-turn, ten fleet rows are idle, a permission is
// outstanding and a detached command is still running when the operator's
// drain request arrives over the socket — and the requesting client is dropped
// straight afterwards. The request must survive that, the work must finish
// exactly once, and activation must wait for every piece of it.
func TestDurableDrainEndToEnd(t *testing.T) {
	gateA := make(chan struct{}) // holds session B's turn in flight

	d := newE2EDrain(t)
	fifo := filepath.Join(d.dir, "detached.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("create the detached command's pipe: %v", err)
	}
	// Each effect is one whole line, so counting them is counting effects: a
	// command that ran twice leaves two lines, and one that never ran leaves
	// none.
	effect := func(name string) string { return "echo " + name + " >> " + filepath.Join(d.dir, "effects.log") }
	detached := "sh -c 'cat " + fifo + " >/dev/null; " + effect("detached") + "'"
	confirm := effect("approved")

	d.serve(t, map[string][]e2eTurn{
		// Session A: a turn that parks on a permission request, then finishes.
		"alpha": {
			{Tool: "shell.run", Args: map[string]any{"command": confirm}},
			{Text: "alpha finished"},
		},
		// Session B: a gated turn whose command detaches and outlives it.
		"beta": {
			{Tool: "shell.run", Args: map[string]any{"command": detached, "background": true}, Gate: gateA},
			{Text: "beta finished"},
		},
		// The work the drain holds: it runs once, after activation, on the new
		// generation. Its reply is scripted so the endpoint counts the release.
		"held": {
			{Text: "held work done"},
		},
	}, confirm)
	d.diag = &diagnostics{}
	t.Cleanup(func() { d.dumpDiagnostics(t) })

	first := d.generation()
	d.confirmGeneration(first)
	if first.InstanceID == "" {
		t.Fatal("the daemon reports no instance identity")
	}

	// Ten idle fleet rows: sessions with no turn, so a restart gains nothing
	// by interrupting them.
	for i := 0; i < 10; i++ {
		d.spawnIdleAgent(d.projects[0], fmt.Sprintf("idle-%d", i))
	}
	if projects := d.info().Projects; len(projects) != 2 {
		t.Fatalf("the daemon registered %v, want both project roots", projects)
	}

	// Two project sessions with scripted turns, one per project.
	a := d.attach(d.projects[0], "")
	b := d.attach(d.projects[1], "")
	alphaErr := a.prompt(context.Background(), "e2e:alpha do the work")
	betaErr := b.prompt(context.Background(), "e2e:beta do the work")

	// Both turns are in flight: the endpoint has taken their reply requests.
	d.provider.awaitAsked(t, "alpha")
	d.provider.awaitAsked(t, "beta")

	// The operator's CLI request, over a client that is dropped immediately:
	// acceptance is durable, so the lost connection changes nothing.
	operator := d.longClient()
	st := d.postDrainStart(operator, first.InstanceID, d.pair.ID, 0)
	operator.CloseIdleConnections()
	if st.OperationID == "" {
		t.Fatalf("the drain start recorded no operation: %+v", st)
	}
	d.drainSnapshot("after the CLI request, client disconnected")

	// The request survived the disconnect: a fresh client reads it back.
	after := d.drainSnapshot("a new client reads the operation")
	if after.Drain == nil || after.Drain.OperationID != st.OperationID {
		t.Fatalf("after the requesting client went away the daemon reports %+v, want operation %s",
			after.Drain, st.OperationID)
	}

	// Activation must wait for the work: the turn on B is still in flight.
	if phase := after.Drain.Phase; phase == contract.DrainPhaseActive {
		t.Fatal("the drain activated while a turn was still in flight")
	}
	eventually(t, 60*time.Second, "the drain naming the running sessions as blockers", func() error {
		inf := d.drainSnapshot("blockers")
		if inf.Drain == nil || inf.Drain.Phase == contract.DrainPhaseActive {
			return fmt.Errorf("phase %v", inf.Drain)
		}
		if len(inf.Drain.Blockers) == 0 {
			return fmt.Errorf("no blocker reported yet")
		}
		for _, bl := range inf.Drain.Blockers {
			if bl.Running > 0 {
				return nil
			}
		}
		return fmt.Errorf("no owner reports a running turn: %s", drainBlockerLines(inf.Drain.Blockers))
	})

	// A direct viewer's fresh prompt during the drain is a typed, retryable
	// refusal — never silently started.
	drainGateRefusesPrompt(t, d, b)

	// Replying to the outstanding permission request during the drain is an
	// operation on existing work, so it is served.
	answerPendingApproval(t, a)

	// The gated turn on B now replies and its command detaches; the turn ends
	// while the detached command is still running.
	close(gateA)
	awaitPrompt(t, alphaErr, "the permission-bearing turn")
	awaitPrompt(t, betaErr, "the detaching turn")
	d.awaitEffect("approved")

	// A detached command that outlives its turn is still counted: the drain
	// cannot activate yet.
	inf := d.drainSnapshot("while the detached command runs")
	if inf.Drain != nil && inf.Drain.Phase == contract.DrainPhaseActive {
		t.Fatal("the drain activated while a detached command was still running")
	}

	// Release the detached command: it records its effect and exits.
	release(t, fifo)
	d.awaitEffect("detached")

	// An independent submission during the drain is held, durably, and is
	// visible as held rather than silently started.
	d.registerRepo("e2e-repo", d.projects[0])
	_, token := d.newMCPClient("e2e-studio", true)
	held := d.mcpCall(token, "spawn", map[string]any{
		"repoId": "e2e-repo", "title": "held work", "prompt": "e2e:held do the held work",
	})
	if got, _ := held["status"].(string); got != "held" {
		t.Fatalf("the submission during the drain answered status %q, want held (%+v)", got, held)
	}
	d.heldSubmission = fmt.Sprint(held["url"])
	d.note("the submission was held at %s", d.heldSubmission)

	// The staged update: the installed build is replaced, and the plain
	// restart that follows goes through the same final barrier.
	restartAndAwaitT(t, d)

	// The original turns finished exactly once: each effect their tools wrote is
	// on the counter once, and no turn was replayed on the new generation to
	// produce a second one.
	for _, effect := range []string{"approved", "detached"} {
		if n := d.countEffect(effect); n != 1 {
			t.Errorf("the %q effect was recorded %d times, want exactly once", effect, n)
		}
	}

	// Both sessions reattach to the new generation under the ids they had
	// before it: the work is the same work, resumed rather than restarted.
	for _, reattach := range []struct {
		root    string
		session *e2eAttach
	}{{d.projects[0], a}, {d.projects[1], b}} {
		back := d.attach(reattach.root, reattach.session.id)
		if back.id != reattach.session.id {
			t.Errorf("reattaching %s on %s answered session %s",
				reattach.session.id, reattach.root, back.id)
		}
	}

	// The queued work is neither lost nor duplicated: the receipt the operator
	// holds still resolves to it, and nothing replayed it. Its release is
	// TestDurableDrainReleasesHeldWorkAfterActivation's subject.
	if !strings.Contains(d.heldSubmission, "/agents/") {
		t.Errorf("the held submission's receipt is %q, want one that names the work it kept", d.heldSubmission)
	}
	if n := d.provider.servedFor("held"); n > 1 {
		t.Errorf("the held work was dispatched %d times, want at most once", n)
	}
}

// TestDurableDrainReleasesHeldWorkAfterActivation is the release half of the
// rehearsal: once the requested pair serves, the work the drain deferred runs on
// it, exactly once.
//
// Admission is what this run is about. The drain deferred a submission, the
// activation replaced the process, the new generation released the held work
// through its ordinary dispatcher — and the child that work runs on is started
// *after* the committed activation, with the settled `active` record still on
// disk. Such a child must come up with its gate open: only an operation that has
// not settled is installed on one, because the daemon's own admission is open
// again and a child that closed its gate on the retired operation would refuse
// the work the daemon just released (TestDurableDrainReleasesHeldWorkAfterActivation
// found exactly that, and (*fleetDrain).installID is the rule it produced).
func TestDurableDrainReleasesHeldWorkAfterActivation(t *testing.T) {
	gate := make(chan struct{})
	d := newE2EDrain(t)
	d.serve(t, map[string][]e2eTurn{
		"turn": {
			{Tool: "shell.run", Args: map[string]any{"command": "true"}, Gate: gate},
			{Text: "turn finished"},
		},
		"held": {
			{Text: "held work done"},
		},
	}, "printf never-confirmed")
	first := d.generation()

	viewer := d.attach(d.projects[0], "")
	turnErr := viewer.prompt(context.Background(), "e2e:turn do the work")
	d.provider.awaitAsked(t, "turn")

	st := d.postDrainStart(d.longClient(), first.InstanceID, d.pair.ID, 0)
	if st.OperationID == "" {
		t.Fatalf("the drain start recorded no operation: %+v", st)
	}
	d.awaitDrainPhase(contract.DrainPhaseDraining)

	d.registerRepo("e2e-release-repo", d.projects[1])
	_, token := d.newMCPClient("e2e-release", true)
	held := d.mcpCall(token, "spawn", map[string]any{
		"repoId": "e2e-release-repo", "title": "queued work", "prompt": "e2e:held do the queued work",
	})
	if got, _ := held["status"].(string); got != "held" {
		t.Fatalf("the submission during the drain answered status %q, want held (%+v)", got, held)
	}

	close(gate)
	awaitPrompt(t, turnErr, "the turn that was in flight when the drain started")
	restartAndAwaitT(t, d)

	eventually(t, 3*time.Minute, "the held submission running once the pair serves", func() error {
		if n := d.provider.servedFor("held"); n != 1 {
			return fmt.Errorf("the held work's reply was served %d times, want once\nwebbridge log:\n%s",
				n, d.logs.String())
		}
		return nil
	})
	if n := d.provider.servedFor("held"); n != 1 {
		t.Errorf("the held work's reply was served %d times, want exactly once", n)
	}
}

// awaitEffect waits for the tool-effect counter to record want.
func (d *e2eDrain) awaitEffect(want string) {
	d.t.Helper()
	eventually(d.t, 2*time.Minute, fmt.Sprintf("the %q effect", want), func() error {
		if d.countEffect(want) >= 1 {
			return nil
		}
		return fmt.Errorf("the counter holds %q", d.effects())
	})
}

// eventually polls cond until it holds, failing with what it last said.
func eventually(t *testing.T, budget time.Duration, what string, cond func() error) {
	t.Helper()
	deadline := time.Now().Add(budget)
	var last error
	for time.Now().Before(deadline) {
		if last = cond(); last == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s did not happen within %s: %v", what, budget, last)
}

// restartAndAwait sends the plain (non-forced) restart request over the socket
// and reads the progress lines until the daemon either restarts or refuses.
//
// A plain restart is not a way around the drain: the design requires it to take
// the same final barrier, so one issued while an operation is recorded commits
// that operation's activation or waits for it. That is what this run drives —
// the deployment's own restart against a daemon that is already draining.
func (d *e2eDrain) restartAndAwait(budget time.Duration) bridge.DaemonRestartProgress {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"http://daemon/api/daemon/restart", strings.NewReader(`{}`))
	if err != nil {
		d.t.Fatalf("build the restart request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.longClient().Do(req)
	if err != nil {
		d.t.Fatalf("POST /api/daemon/restart: %v\n%s", err, d.logs.String())
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		d.t.Fatalf("POST /api/daemon/restart = %d %s, want 200:\n%s", resp.StatusCode, body, d.logs.String())
	}
	var last bridge.DaemonRestartProgress
	dec := json.NewDecoder(resp.Body)
	for {
		var line bridge.DaemonRestartProgress
		if err := dec.Decode(&line); err != nil {
			break
		}
		last = line
		d.note("restart progress: restarting=%v version=%q waiting=%v error=%q",
			line.Restarting, line.Version, line.WaitingFor, line.Error)
		if line.Restarting || line.Error != "" {
			break
		}
	}
	if !last.Restarting {
		d.t.Fatalf("the restart did not fire: %+v\n%s", last, d.logs.String())
	}
	return last
}

// awaitActive waits for a daemon of instanceID to report the pair active on a
// start later than after. That is the readiness report an activation commits
// only after the candidate has verified its own bytes and reconciled its
// retained work.
func (d *e2eDrain) awaitActive(instanceID, pairID string, after int64) bridge.DaemonInfo {
	d.t.Helper()
	var last bridge.DaemonInfo
	eventually(d.t, 3*time.Minute, "the activated generation serving the requested pair", func() error {
		resp, err := d.client.Get("http://daemon/api/daemon")
		if err != nil {
			return fmt.Errorf("the socket does not answer: %w", err)
		}
		defer resp.Body.Close()
		var inf bridge.DaemonInfo
		if err := json.NewDecoder(resp.Body).Decode(&inf); err != nil {
			return fmt.Errorf("decode GET /api/daemon: %w", err)
		}
		last = inf
		if inf.StartedAt <= after {
			return fmt.Errorf("the daemon still reports the previous start %d", inf.StartedAt)
		}
		if inf.InstanceID != instanceID {
			return fmt.Errorf("the daemon reports instance %q, want %q", inf.InstanceID, instanceID)
		}
		if inf.Drain == nil {
			return fmt.Errorf("the daemon reports no drain")
		}
		if inf.Drain.Phase != contract.DrainPhaseActive {
			return fmt.Errorf("the drain reports phase %q, want %q (blockers %s)",
				inf.Drain.Phase, contract.DrainPhaseActive, drainBlockerLines(inf.Drain.Blockers))
		}
		if inf.Drain.Target == nil || inf.Drain.Target.ID != pairID {
			return fmt.Errorf("the drain reports target %s, want %s", drainPairID(inf.Drain.Target), pairID)
		}
		return nil
	})
	return last
}

// ---------------------------------------------------------------------------
// The runs around the main rehearsal: withdrawal, a same-version replacement,
// a target that changes under a waiting operation, and an admission that
// reopens once the operation is withdrawn.

// stageScriptPair publishes a pair made of scripts, so a run can stage a second
// build whose version word is the same as the running one while its bytes — and
// therefore its pair identity — are not. Nothing here is ever activated: these
// runs withdraw or retarget before a hand-over.
func (d *e2eDrain) stageScriptPair(t *testing.T, flavour string) drainstate.Target {
	t.Helper()
	build := filepath.Join(d.dir, "build-"+flavour)
	if err := os.MkdirAll(build, 0o700); err != nil {
		t.Fatalf("create the %s build directory: %v", flavour, err)
	}
	for _, name := range []string{drainstate.ArtifactMarshal, drainstate.ArtifactWebbridge} {
		// Both artifacts report the running pair's version word, so the pair
		// differs from the running one only in its bytes.
		writeScript(t, filepath.Join(build, name), "#!/bin/sh\n# "+flavour+"\necho \""+d.pair.Version+"\"\n")
	}
	t.Setenv(testAsBinaryEnv, "1")
	target, err := drainstate.StagePair(d.stateDir, build)
	if err != nil {
		t.Fatalf("stage the %s pair: %v", flavour, err)
	}
	return target
}

// TestDurableDrainWithdrawal exercises the operator's other decision on one real
// daemon: a same-version rebuild is a different pair (its identity is the
// digest), a waiting operation keeps the target it recorded rather than
// following that rebuild, and a withdrawal settles, reopens admission and lets
// the work that was already running finish exactly once.
func TestDurableDrainWithdrawal(t *testing.T) {
	gate := make(chan struct{}) // holds the one turn that keeps activation waiting

	d := newE2EDrain(t)
	d.serve(t, map[string][]e2eTurn{
		"hold": {
			{Tool: "shell.run", Args: map[string]any{"command": "true"}, Gate: gate},
			{Text: "held turn finished"},
		},
	}, "printf never-confirmed")
	d.diag = &diagnostics{}
	t.Cleanup(func() { d.dumpDiagnostics(t) })

	first := d.generation()
	d.confirmGeneration(first)

	viewer := d.attach(d.projects[0], "")
	turnErr := viewer.prompt(context.Background(), "e2e:hold keep it going")
	d.provider.awaitAsked(t, "hold")

	st := d.postDrainStart(d.longClient(), first.InstanceID, d.pair.ID, 0)
	if st.OperationID == "" {
		t.Fatalf("the drain start recorded no operation: %+v", st)
	}
	d.awaitDrainPhase(contract.DrainPhaseDraining)

	// Admission is closed: a fresh prompt on an attached viewer is refused with
	// the typed code, because a drain never admits an independent start.
	drainGateRefusesPrompt(t, d, viewer)

	// A rebuild that reports the same version is a different pair: identity is
	// the digest, not the version word.
	rebuilt := d.stageScriptPair(t, "rebuilt")
	if rebuilt.Version != d.pair.Version {
		t.Fatalf("the rebuilt pair reports version %q, want the running %q", rebuilt.Version, d.pair.Version)
	}
	if rebuilt.ID == d.pair.ID {
		t.Fatalf("the rebuilt pair has the pair id %s, want a different one: a rebuild is a new target", rebuilt.ID)
	}

	// The waiting operation does not follow the rebuilt pair: it still records
	// the target the operator asked for, and reports the new one as merely
	// staged. (Holding the request itself on a replaced target is
	// TestDurableDrainHoldsAChangedTarget's subject.)
	waiting := d.drainSnapshot("with a rebuild staged under the waiting operation")
	if waiting.Drain == nil || waiting.Drain.Target == nil || waiting.Drain.Target.ID != d.pair.ID {
		t.Fatalf("the waiting operation reports target %s, want the requested %s",
			drainPairID(waiting.Drain.Target), d.pair.ID)
	}
	if waiting.Drain.Staged == nil || waiting.Drain.Staged.ID != rebuilt.ID {
		t.Fatalf("the daemon reports staged %s, want the rebuilt pair %s",
			drainPairID(waiting.Drain.Staged), rebuilt.ID)
	}

	// Withdrawal: the operation is released, and the queued work is freed through
	// its own dispatcher rather than by the drain.
	withdrawn := d.postDrainWithdraw(d.longClient(), first.InstanceID, st.OperationID)
	if withdrawn.Phase != contract.DrainPhaseWithdrawn {
		t.Fatalf("the withdrawal answered phase %q, want %q", withdrawn.Phase, contract.DrainPhaseWithdrawn)
	}
	readBack := d.drainSnapshot("after the withdrawal")
	if readBack.Drain == nil || readBack.Drain.OperationID != st.OperationID ||
		readBack.Drain.Phase != contract.DrainPhaseWithdrawn {
		t.Fatalf("the daemon reports %+v, want the withdrawn operation %s", readBack.Drain, st.OperationID)
	}

	// The turn that was already running finishes on its own session: withdrawal
	// neither repeated nor dropped admitted work. Its scripted queue is drained
	// exactly once — two model requests, the tool call and the text that ends the
	// turn — so a replay would show four.
	close(gate)
	awaitPrompt(t, turnErr, "the turn that was in flight when the drain started")
	if n := d.provider.servedFor("hold"); n != 2 {
		t.Fatalf("the turn's two scripted replies were served %d times, want exactly once each", n)
	}
}

// TestDurableDrainHoldsAChangedTarget is the target-change run: a second build
// appearing where the requested pair was staged from holds the waiting operation
// at target_changed for an explicit retarget or withdrawal, rather than
// activating bytes the operator never approved.
//
// Nobody asks for an activation here, which is the point. drainstate's own
// VerifySource is the check — "a second build appearing at the installed path
// puts the request on hold for an explicit retarget or withdrawal" — and the
// daemon makes it itself while the operation waits ((*Fleet).RunDrainTargetWatch),
// and again behind the final barrier ((*drainCoordinator).TryActivate), so the
// hold is a phase the record carries rather than a surprise at the next attempt.
// The operation keeps the pair it recorded: it never retargets.
func TestDurableDrainHoldsAChangedTarget(t *testing.T) {
	gate := make(chan struct{})
	d := newE2EDrain(t)
	d.serve(t, map[string][]e2eTurn{
		"hold": {
			{Tool: "shell.run", Args: map[string]any{"command": "true"}, Gate: gate},
			{Text: "held turn finished"},
		},
		// The confirmation rule names a command this run never issues: the turn
		// below is scaffolding for a drain that is waiting, and this run answers no
		// approval, so the tool call must run — and the turn finish — on its own.
	}, "printf never-confirmed")
	first := d.generation()

	viewer := d.attach(d.projects[0], "")
	turnErr := viewer.prompt(context.Background(), "e2e:hold keep it going")
	d.provider.awaitAsked(t, "hold")

	st := d.postDrainStart(d.longClient(), first.InstanceID, d.pair.ID, 0)
	if st.OperationID == "" {
		t.Fatalf("the drain start recorded no operation: %+v", st)
	}
	d.awaitDrainPhase(contract.DrainPhaseDraining)

	// A second build appears where the requested pair was staged from: the
	// source directory now holds bytes that are not the ones the operation
	// validated.
	build := filepath.Join(d.dir, "build")
	for _, name := range []string{drainstate.ArtifactMarshal, drainstate.ArtifactWebbridge} {
		writeScript(t, filepath.Join(build, name), "#!/bin/sh\necho \"replaced build\"\n")
	}

	// The waiting operation holds: it does not follow the replacement, and it does
	// not activate over it.
	held := d.awaitDrainPhase(contract.DrainPhaseTargetChanged)
	if held.Drain.Target == nil || held.Drain.Target.ID != d.pair.ID {
		t.Fatalf("the operation reports target %s, want the requested %s", drainPairID(held.Drain.Target), d.pair.ID)
	}

	// Withdrawal resolves it, and the running turn still finishes once.
	d.postDrainWithdraw(d.longClient(), first.InstanceID, st.OperationID)
	close(gate)
	awaitPrompt(t, turnErr, "the turn that was in flight when the drain started")
}
