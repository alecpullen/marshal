package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// studioSeeds is what the live suite may expect to find: the ids the fixture
// created, written to a JSON file the Dart side reads.
//
// A live test asserts against these rather than against a value it made up, so
// a read that decodes but answers a different project than the one seeded —
// the PR 216 fault, grants listed for projects the bridge no longer held —
// fails instead of passing.
type studioSeeds struct {
	Project string `json:"project"`
	Repo    string `json:"repo"`
	// Credential is the PAT credential the fixture registered, on the RFC 2606
	// reserved example.invalid host.
	Credential string `json:"credential"`
	// Agent is the scripted agent seeded on the project, and Session the id
	// every session route of that agent answers to. The bridge resolves a
	// session by agent id too (sessions.go:51), so the two are the same value
	// here and the Dart side may use either.
	Agent       string `json:"agent"`
	Session     string `json:"session"`
	FactoryItem string `json:"factoryItem"`
	// Extra holds per-area ids, named by the area's own task.
	Extra map[string]string `json:"extra"`
}

const (
	// studioSeedsName is the file beside the socket the seeds are written to.
	studioSeedsName = "seeds.json"
	// studioAckName is the file the Dart suite writes once it has opened the
	// bridge. A green `flutter test` that never reached the bridge therefore
	// leaves no ack, and the Go test fails instead of passing vacuously.
	studioAckName = "ack"
	// studioAgentCallsPath is the fixture's own read of what reached the
	// scripted agent. It is served by the fixture's mux, never by NewServer,
	// so the routes a person reaches are unchanged.
	studioAgentCallsPath = "/test/agent-calls"
	// Every automation id is 16 hex characters (automation.go autoIDRe), so
	// the seeded review draft and CI history entry have ids of that shape.
	studioReviewDraftID = "0123456789abcdef"
	studioCIHistoryID   = "fedcba9876543210"
)

// serveStudioFixture builds a seeded server and serves it on a unix socket
// under a short temporary directory, answering the socket path and the seeds.
// It stops the server and removes the directory when the test ends.
//
// The socket lives in os.MkdirTemp("", …) rather than t.TempDir() because a
// unix socket path is capped at 103 bytes on macOS and t.TempDir()'s name is
// long enough to overflow it. Everything behind the bridge is the same
// in-process fake the offline tests use: only the agent is scripted, and the
// client under test is the app's own BridgeClient over its own unix transport.
func serveStudioFixture(t *testing.T) (socket string, seeds studioSeeds) {
	t.Helper()
	f := studioFactoryFixture(t)

	// The daemon's project list offers only git checkouts (isGitProjectRoot),
	// so the seeded project is one: a project the bridge holds but never
	// lists is exactly what a naive seed gets wrong.
	initStudioCheckout(t, f.root)

	// The project's factory defaults, which a draft that leaves a field blank
	// follows at conversion: without a target branch a conversion is refused
	// ("target branch required"), and that refusal is the project's, not the
	// draft's.
	//
	// The subagent overrides are what make an approval freeze settings at all:
	// a project default that states one demands enforcement, so the approval
	// stores the resolved pair instead of the zero value the journal omits for
	// an approval that froze nothing.
	yes, testModel, two := true, "test/model", 2
	f.putSettings(t, f.root, ProjectSettings{
		Intake: ProjectIntake{RepoID: "alpha"},
		FactoryDefaults: &FactoryDefaults{
			TargetBranch: "main",
			MaxRounds:    3,
			ImplementerSubagents: &FactorySubagentOverrides{
				Enabled: &yes, Model: &testModel, Concurrency: &two,
			},
			ReviewerSubagents: &FactorySubagentOverrides{
				Enabled: &yes, Model: &testModel, Concurrency: &two,
			},
		},
	})

	// One scripted agent behind the seeded project's child: the fleet, the
	// thread and the roster are read from it, and every write the Studio sends
	// is checked against what it received (the fixture's own
	// /test/agent-calls route below).
	child := newFakeAgent()
	child.results["session/status"] = map[string]any{}
	child.results["session/stack"] = studioLiveStack()
	// The roster is proxied from session/agents_roster, not session/roster
	// (registry.go:891): a fixture that answered the guessed method would leave
	// the route answering an empty envelope, which is exactly the class of
	// mistake this suite exists to catch.
	child.results["session/agents_roster"] = studioLiveRoster()
	child.results["session/access_state"] = studioLiveAccess()
	// The inspector's reads proxy to the agent; these are the answers a
	// session with one uncommitted change gives.
	child.results["session/diff"] = map[string]any{
		"files": []any{},
		"diff":  "diff --git a/README.md b/README.md\n",
	}
	child.results["session/files"] = map[string]any{"root": f.root, "path": "", "entries": []any{}}
	child.results["session/file"] = map[string]any{
		"path": "README.md", "size": 8, "binary": false, "truncated": false,
		"content": "one\ntwo\n",
	}
	child.results["session/commit_draft"] = map[string]any{"message": "Update README"}
	child.results["session/stack_node"] = map[string]any{
		"node":   map[string]any{"id": "s1", "kind": "step"},
		"detail": map[string]any{},
	}
	child.results["session/last_request"] = map[string]any{}
	child.results["session/step_diffs"] = map[string]any{"steps": []any{}}
	// The gate is proxied to the agent (exit.go verifySession), so the scripted
	// answer is what the Studio's verify reads back.
	child.results["session/verify"] = map[string]any{"ok": true, "skipped": false}
	// A turn emits one update, which is what a session's event stream carries.
	// The events log keeps a frame by the sessionId it names (events.go keeps),
	// so the notification names the session the prompt went to, not a literal.
	child.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method != "session/prompt" {
			return nil, nil, false
		}
		var req struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(params, &req)
		child.notify("session/update", map[string]any{
			"sessionId": req.SessionID,
			"update":    map[string]any{"kind": "status", "text": "live-marker"},
		})
		return map[string]any{}, nil, true
	}
	f.fleet.newProjectChild = func(root, socket string) (*Child, error) {
		return &Child{Transport: child}, nil
	}
	f.fleet.newRuntime = func(a Agent) (*Child, error) {
		return &Child{Transport: child}, nil
	}
	// The control agent the daemon's own config routes go to. It answers a
	// complete provider — the client's view requires baseUrl and toolCalling —
	// and keeps the budgets a write states, so a save is a real round trip
	// rather than a route that accepts one.
	var cfgMu sync.Mutex
	// A complete budgets record: the client's view requires both amounts, so
	// an empty object would fail to decode before a save ever reached it.
	budgets := map[string]any{
		"dailyUsd": 0, "perAgentUsd": 0, "onDailyCap": "", "onAgentCap": "",
	}
	config := func() map[string]any {
		cfgMu.Lock()
		defer cfgMu.Unlock()
		return map[string]any{
			"providers": map[string]any{"test": map[string]any{
				"type":        "openai_compatible",
				"baseUrl":     "http://example.invalid/v1",
				"toolCalling": true,
				"hasKey":      true,
				"keySource":   "config",
			}},
			"models":  map[string]any{"default": "test/model", "fast": "test/model", "reviewer": "test/model"},
			"budgets": budgets,
		}
	}
	f.agent.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		switch method {
		case "config/get":
			return config(), nil, true
		case "config/set_budgets":
			var req struct {
				Budgets map[string]any `json:"budgets"`
			}
			_ = json.Unmarshal(params, &req)
			cfgMu.Lock()
			budgets = req.Budgets
			cfgMu.Unlock()
			return config(), nil, true
		case "session/watch_start":
			// A Studio watch is started on the control session, and the id it
			// answers is the client's handle on it.
			return map[string]any{"id": "watch-live", "name": "live-watch"}, nil, true
		}
		return nil, nil, false
	}
	// The session's own view of its subagent settings, which is what an
	// approval freezes (factory_http.go factoryFreezeSubagents): a control
	// whose settings cannot be enforced refuses an approval that states an
	// override, so the scripted session reports that it can.
	f.agent.results["session/status"] = map[string]any{
		"subagentControls": map[string]any{"settings": true},
		"subagentDefaults": map[string]any{
			"settings": map[string]any{"enabled": true, "model": "test/model", "concurrency": 2},
			"digest":   "studio-live-digest",
		},
	}
	agent, err := f.fleet.Spawn(context.Background(), f.root, SpawnOptions{Name: "studio-live"})
	if err != nil {
		t.Fatalf("spawn the live fixture's agent: %v", err)
	}

	seeds = studioSeeds{
		Project:    f.root,
		Repo:       "alpha",
		Credential: "test-pat",
		Agent:      agent,
		Session:    agent,
		Extra:      map[string]string{},
	}
	// A client session on the seeded project, which is what the Studio's
	// openSession opens: an agent's own session needs a cwd the client does not
	// send, and a project session is answered from the child's log tail.
	rt, err := f.fleet.runtimeForRoot(f.root)
	if err != nil {
		t.Fatalf("start the seeded project's child: %v", err)
	}
	clientSession, err := rt.reg.New(context.Background(), AgentPath(f.root), "")
	if err != nil {
		t.Fatalf("open a client session on the seeded project: %v", err)
	}
	seeds.Extra["clientSession"] = clientSession

	// A parked permission and a parked question, which are what the Studio's
	// Needs-you answers resolve. The agent issues them itself (fakeAgent.request
	// writes a request frame with an id), the bridge parks them on this
	// session, and the decision travels back to the agent as the reply to that
	// id — recorded there, so a live test asserts the decision that arrived and
	// not the status the bridge answered with.
	child.request("agent-permission-1", "session/request_permission", map[string]any{
		"sessionId":  clientSession,
		"toolCallId": "tool-live-1",
		"toolName":   "shell",
		"input":      map[string]any{"command": "ls"},
	})
	child.request("agent-question-1", "session/request_question", map[string]any{
		"sessionId":  clientSession,
		"questionId": "question-live-1",
		"question":   "Which branch should this change land on?",
	})
	seeds.Extra["permission"] = "tool-live-1"
	seeds.Extra["question"] = "question-live-1"
	seeds.Extra["reviewDraft"] = studioReviewDraftID
	seeds.Extra["ciHistory"] = studioCIHistoryID
	// The parking is asynchronous: the bridge registers the request on its own
	// goroutine. Waiting here means a suite failure names the fixture rather
	// than leaving a decision to race a request that never arrived.
	waitFor(t, 2*time.Second, "the fixture's parked permission", func() bool {
		rt.reg.permMu.Lock()
		defer rt.reg.permMu.Unlock()
		_, ok := rt.reg.permissions["tool-live-1"]
		return ok
	})
	waitFor(t, 2*time.Second, "the fixture's parked question", func() bool {
		rt.reg.quesMu.Lock()
		defer rt.reg.quesMu.Unlock()
		_, ok := rt.reg.questions["question-live-1"]
		return ok
	})

	// The automations and the Library, seeded in the fixture's own stores: a
	// held review draft, a CI history entry, a pull request and a factory
	// draft. Their ids are 16 hex characters, which every automation id is.
	seedStudioAutomations(t, f)

	// A factory draft of the shape the Studio posts, created through the
	// fixture's own route so the item a read finds is a real one.
	seeds.FactoryItem = seedStudioFactoryItem(t, f)

	dir, err := os.MkdirTemp("", "msl")
	if err != nil {
		t.Fatalf("make the live fixture's directory: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	socket = filepath.Join(dir, "studio.sock")
	// A bridge NewServer did not build answers 404 for GET /api/daemon
	// ("not a daemon"). What this test needs is a server that says what it is,
	// so the daemon route is answered the way webbridge answers it.
	f.srv.SetDaemonInfo(DaemonInfo{
		Version:   "0.0.0-live",
		Profile:   "local",
		PID:       os.Getpid(),
		StartedAt: time.Now().UnixMilli(),
		Socket:    socket,
	})

	writeStudioSeeds(t, filepath.Join(dir, studioSeedsName), seeds)

	// A local secrets backend, so a secret write is a real round trip rather
	// than a route that accepts one: the key is 32 bytes at 0600 and lives
	// outside the state directory, which is what the provider requires.
	keyFile := filepath.Join(dir, "secrets.key")
	if err := os.WriteFile(keyFile, bytes.Repeat([]byte{7}, 32), 0o600); err != nil {
		t.Fatalf("write the live fixture's secrets key: %v", err)
	}
	secrets, err := NewLocalProvider(filepath.Join(dir, "state"), keyFile)
	if err != nil {
		t.Fatalf("open the live fixture's secrets backend: %v", err)
	}
	f.fleet.SetSecrets(secrets)

	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatalf("listen on %s: %v", socket, err)
	}
	// The fixture's own mux in front of the bridge: one read of what the
	// scripted agents received, for the tests that assert a write landed.
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+studioAgentCallsPath, func(w http.ResponseWriter, r *http.Request) {
		// Two agents are scripted: the project child the fleet and the thread
		// run on, and the control agent the daemon's config routes go to.
		writeJSON(w, http.StatusOK, studioAgentCallsAnswer{
			Calls:          studioAgentCalls(child),
			Control:        studioAgentCalls(f.agent),
			Answers:        child.answersSeen(),
			ControlAnswers: f.agent.answersSeen(),
			Frames:         studioAgentCalls(child),
			Generations:    child.generations(),
		})
	})
	mux.Handle("/", f.srv)
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { server.Close() })
	return socket, seeds
}

// studioLiveStack is the transcript the scripted agent answers session/stack
// with: the two turns a thread shows, in the wire shape the app decodes.
func studioLiveStack() map[string]any {
	return map[string]any{
		"sessionId": "studio-live",
		"rev":       1,
		"roots":     []string{"t1"},
		"nodes": []any{
			map[string]any{"id": "t1", "kind": "turn"},
			map[string]any{"id": "s1", "kind": "step", "step": map[string]any{"headline": "Reading the config"}},
			map[string]any{"id": "m1", "kind": "final", "message": map[string]any{"role": "assistant", "content": "Done."}},
			map[string]any{"id": "t2", "kind": "turn"},
			map[string]any{"id": "s2", "kind": "step", "step": map[string]any{"headline": "Running the tests"}},
		},
	}
}

// studioLiveRoster is the role binding the scripted agent answers
// session/roster with, so a roster read that decoded an empty envelope fails.
func studioLiveRoster() map[string]any {
	return map[string]any{
		"roles": []any{
			map[string]any{"role": "implementer", "provider": "test", "model": "test/model", "localOnly": false},
		},
		"swarmBudget": map[string]any{"maxFixRounds": 2, "maxTotalTokens": 100000},
		"sddBudget":   map[string]any{"maxFixRounds": 3, "maxTotalTokens": 200000},
	}
}

// studioLiveAccess is the committed tuple the scripted agent reports, so an
// access read that answered an empty envelope fails.
func studioLiveAccess() map[string]any {
	return map[string]any{"mode": "ask", "auto": false, "system_access": false, "access_revision": 1}
}

// studioAgentCall is one frame the scripted agent received.
type studioAgentCall struct {
	Method string `json:"method"`
	Params string `json:"params"`
}

// studioAgentCallsAnswer is the fixture's read of both scripted agents: the
// project child the fleet and the thread run on, and the control agent the
// daemon's own config routes go to.
//
// Answers is what each agent received back for a request it issued itself — a
// parked permission or question — so a decision a person made is asserted at
// the agent, not by the status the bridge answered with.
type studioAgentCallsAnswer struct {
	Calls          []studioAgentCall `json:"calls"`
	Control        []studioAgentCall `json:"control"`
	Answers        []capturedAnswer  `json:"answers"`
	ControlAnswers []capturedAnswer  `json:"controlAnswers"`
	// Frames and Generations are diagnostics: when a reply a test expects is
	// missing, the failure can say which generation the bridge wrote to.
	Frames      []studioAgentCall `json:"frames"`
	Generations int               `json:"generations"`
}

// seedStudioAutomations seeds what the automations and the Library read: a
// held review draft, a CI history entry and a recorded pull request, all in
// the fixture's own stores, plus the answers the Library's reads get from the
// scripted control agent (skills, plugins and memory are proxied to it). The
// routes stay the bridge's own: only the data behind them is seeded.
func seedStudioAutomations(t *testing.T, f *factoryDefaultsFixture) {
	t.Helper()
	// Every automation id is 16 hex characters (automation.go autoIDRe).
	reviewID := studioReviewDraftID
	if err := f.fleet.reviewDrafts().put(reviewID, ReviewDraft{
		ID:      reviewID,
		RepoID:  "alpha",
		Number:  7,
		Title:   "Tidy the alpha handler",
		PRURL:   "https://example.invalid/alpha/pull/7",
		HeadRef: "feature/alpha",
		HeadSHA: "head-live",
		Project: f.root,
		Status:  draftStatusDraft,
		Summary: "One finding on #7",
		Findings: []DraftFinding{{
			ID: "finding-1",
			ReviewFinding: contract.ReviewFinding{
				Severity: "minor", Path: "main.go", Line: 12, Title: "Unused parameter",
			},
		}},
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("seed the live fixture's review draft: %v", err)
	}

	ciID := "fedcba9876543210"
	if err := f.fleet.ciHistory().put(ciID, CIHistoryEntry{
		ID: ciID, RepoID: "alpha", Branch: "feature/alpha", SHA: "head-live",
		Check: "build", Status: "failing", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("seed the live fixture's CI history: %v", err)
	}

	// A pull request is keyed by <repoId>#<number>, and recordPull derives its
	// id and its state from that.
	if err := f.fleet.recordPull(contract.PullRecord{
		RepoID:      "alpha",
		ProjectRoot: f.root,
		Number:      7,
		URL:         "https://example.invalid/alpha/pull/7",
		Title:       "Tidy the alpha handler",
		HeadRef:     "feature/alpha",
		BaseRef:     "main",
		HeadSHA:     "head-live",
		Origin:      contract.PullOriginAgent,
	}); err != nil {
		t.Fatalf("seed the live fixture's pull request: %v", err)
	}

	f.agent.results["session/skills_list"] = map[string]any{
		"skills": []any{map[string]any{
			"name": "live-skill", "description": "a seeded skill", "risk": "low", "scope": "global",
		}},
	}
	f.agent.results["session/plugins_list"] = map[string]any{
		"plugins": []any{map[string]any{
			"name": "live-plugin", "source": "https://example.invalid/plugin.git",
			"commit": "abc123", "contentHash": "sha256:live",
			"installedAt": "2026-12-01T00:00:00Z", "scope": "global",
		}},
	}
	f.agent.results["session/memory_list"] = map[string]any{
		"entries": []any{map[string]any{
			"id": 7, "kind": "note", "content": "the alpha service answers /health",
			"confidence": "high", "createdAt": "2026-12-01T00:00:00Z",
			"updatedAt": "2026-12-01T00:00:00Z", "scope": "project",
		}},
	}
	f.agent.results["session/memory_suggestions"] = map[string]any{
		"suggestions": []any{map[string]any{
			"memoryId": 7, "matchProjectRoot": "/tmp/another-project", "suggestedScope": "global",
		}},
	}
	f.agent.results["session/skills_install_preview"] = map[string]any{
		"stagingToken": "stage-live-1", "name": "live-skill",
		"description": "a staged skill", "risk": "low",
		"source": "https://example.invalid/skill.md",
	}
	f.agent.results["session/skills_install_discard"] = map[string]any{}
	f.agent.results["session/memory_promote"] = map[string]any{}
}

// seedStudioFactoryItem creates one factory draft through the fixture's own
// route, using the request the Studio posts
// (testdata/studio_factory_create.json), so a read of it reads a stored item
// rather than a value the test made up.
func seedStudioFactoryItem(t *testing.T, f *factoryDefaultsFixture) string {
	t.Helper()
	rec := doReq(t, f.srv, http.MethodPost, "/api/factory/items", studioFactoryCreateBody(t, f.root), f.headers())
	if rec.Code != http.StatusCreated {
		t.Fatalf("seed the live fixture's factory item: status %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Item FactoryItem `json:"item"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode the seeded factory item: %v", err)
	}
	return body.Item.ID
}


// studioAgentCalls reads what the scripted agent received, in arrival order.
func studioAgentCalls(child *fakeAgent) []studioAgentCall {
	out := []studioAgentCall{}
	for _, rec := range child.record() {
		out = append(out, studioAgentCall{Method: rec.frame.method, Params: rec.frame.params})
	}
	return out
}

// initStudioCheckout makes root the top of a git checkout, which is the only
// shape the daemon offers as a project.
func initStudioCheckout(t *testing.T, root string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatalf("the live fixture seeds a git checkout; install git and put it on PATH: %v", err)
	}
	cmd := exec.Command("git", "-C", root, "init", "-q")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init %s: %v\n%s", root, err, out)
	}
}

// writeStudioSeeds writes the seeds where the Dart side reads them.
func writeStudioSeeds(t *testing.T, path string, seeds studioSeeds) {
	t.Helper()
	raw, err := json.Marshal(seeds)
	if err != nil {
		t.Fatalf("encode the live fixture's seeds: %v", err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write the live fixture's seeds: %v", err)
	}
}

// TestStudioAgainstTheBridge runs the Studio's live client suite against a
// seeded bridge this test owns.
//
// It is opt-in locally (MARSHAL_STUDIO_LIVE=1) and required in CI, where the
// app job sets it. Without the variable it skips rather than failing, so a
// plain `go test ./...` on a machine with no Flutter stays green.
func TestStudioAgainstTheBridge(t *testing.T) {
	if os.Getenv("MARSHAL_STUDIO_LIVE") != "1" {
		t.Skip("set MARSHAL_STUDIO_LIVE=1 to run the Studio's client against a real bridge")
	}
	flutter, err := exec.LookPath("flutter")
	if err != nil {
		t.Fatalf("the live Studio suite runs `flutter test`; install Flutter and put it on PATH: %v", err)
	}

	socket, _ := serveStudioFixture(t)
	dir := filepath.Dir(socket)
	seedsPath := filepath.Join(dir, studioSeedsName)
	ackPath := filepath.Join(dir, studioAckName)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, flutter, "test", "test/live",
		"--dart-define=MARSHAL_LIVE_SOCKET="+socket,
		"--dart-define=MARSHAL_LIVE_SEEDS="+seedsPath,
		"--dart-define=MARSHAL_LIVE_ACK="+ackPath,
	)
	cmd.Dir = filepath.Join("..", "..", "app")
	// The timeout must take the whole suite, not only the `flutter` wrapper:
	// the tester runs as a child of it, and a child left behind keeps the
	// pipe open and the test waiting.
	studioRunInOwnGroup(cmd)
	out := &studioOutput{t: t}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("the Studio's live suite failed (%s):\n%s", exit.String(), out.String())
		}
		t.Fatalf("run the Studio's live suite: %v\n%s", err, out.String())
	}
	// A green `flutter test` proves nothing on its own: every live test skips
	// when it finds no bridge, and a renamed --dart-define is exactly that. The
	// suite writes this file once it has opened one, so its absence is the
	// difference between "all live tests passed" and "all live tests skipped".
	if _, err := os.Stat(ackPath); err != nil {
		t.Fatalf("the live suite exited 0 without reaching the bridge (%s missing): it ran no live test, or skipped every one\n%s", ackPath, out.String())
	}
	t.Logf("the live suite ran against %s", socket)
}

// studioOutput streams the Dart suite's output into the Go test's log as it
// arrives, so a green `-v` run is auditable and a failing live test reads like
// any other failing test rather than as one opaque exit code.
type studioOutput struct {
	t   *testing.T
	mu  sync.Mutex
	buf strings.Builder
}

func (o *studioOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.buf.Write(p)
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if strings.TrimSpace(line) != "" {
			o.t.Log(line)
		}
	}
	return len(p), nil
}

// String returns everything the suite printed.
func (o *studioOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}
