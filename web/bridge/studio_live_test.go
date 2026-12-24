package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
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
	// the seeded review draft, CI history entry and schedule have ids of that
	// shape.
	studioReviewDraftID = "0123456789abcdef"
	studioCIHistoryID   = "fedcba9876543210"
	studioScheduleID    = "1111222233334444"
	// studioRecipeName is the stored recipe the fixture seeds, so the recipes
	// list answers a record of its own beside the built-ins.
	studioRecipeName = "live-seeded"
	// studioClientID and studioIssuesRepoID name the pair a factory grant is
	// about, and the repository whose issues the fixture's forge stub answers.
	studioClientID     = "studio-live-client"
	studioIssuesRepoID = "issues-live"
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
	// lists is exactly what a naive seed gets wrong. It carries one committed
	// change and one uncommitted one, and the inspector's scripted answers are
	// shaped from it rather than written beside it.
	worktree := initStudioCheckout(t, f.root)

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
	// The inspector's reads proxy to the agent; these are the answers the
	// seeded checkout actually supports, so a read that decodes but answers a
	// different tree than the fixture committed fails instead of passing.
	child.results["session/diff"] = worktree.diffAnswer()
	child.results["session/files"] = worktree.filesAnswer(f.root)
	child.results["session/file"] = worktree.fileAnswer()
	child.results["session/commit_draft"] = map[string]any{"message": worktree.CommitMessage}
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
	threadChild := studioThreadAgent(t)
	f.fleet.newProjectChild = func(root, socket string) (*Child, error) {
		// A thread with Marshal runs in a folder of its own, on its own child.
		if svc, err := f.srv.threadAvailable(); err == nil {
			if _, ok := svc.store.ByWorkDir(root); ok {
				return &Child{Transport: threadChild}, nil
			}
		}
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
	// watchesMu guards the control agent's watch row:
	// the list answers only a watch the start created.
	var watchesMu sync.Mutex
	watchStarted := false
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
			"models": map[string]any{
				"default": "test/model", "fast": "test/model", "reviewer": "test/model",
				"marshal": "test/marshal-model",
			},
			"budgets": budgets,
		}
	}
	f.agent.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		switch method {
		case "config/get":
			return config(), nil, true
		case "session/watch_list":
			// The list reports the watch the start created, and nothing before
			// it: a static row would pass a test that never proved the start
			// reached the agent at all.
			watchesMu.Lock()
			defer watchesMu.Unlock()
			if !watchStarted {
				return map[string]any{"watches": []any{}}, nil, true
			}
			return map[string]any{"watches": []any{map[string]any{
				"id": "watch-live", "name": "live-watch", "kind": "command",
				"state": "watching", "mode": "notify", "intervalMs": 60000,
				"fireCount": 0, "createdAt": time.Now().UnixMilli(),
				"samples": []any{},
			}}}, nil, true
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
			// answers is the client's handle on it. The list below reports it
			// only once this has run.
			watchesMu.Lock()
			watchStarted = true
			watchesMu.Unlock()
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
	// No static session/watch_list result: the handler above answers it, and a
	// fixed row would report a watch nothing started — the vacuous pass the
	// handler's `watchStarted` gate exists to close.
	// The agent's provider catalog, which GET /api/models/templates proxies:
	// the control agent answers one template so a read asserts the entry the
	// agent holds rather than an empty list every reply would produce.
	f.agent.results["config/provider_templates"] = []map[string]any{{
		"id": "live-template", "label": "Live template", "type": "openai_compatible",
		"baseUrl": "http://example.invalid/v1",
	}}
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
	// The project's minted id, which is what the marshal access routes take:
	// they resolve a project by the id this store minted, never by a path.
	if projectID, ok := f.fleet.ws.ProjectID(f.root); ok {
		seeds.Extra["projectID"] = projectID
	}
	// A project's session list is answered by its own child
	// (listSessions proxies session/list), so the scripted agent reports the
	// session this fixture opened. A missing method answers {} and the list
	// route decodes that as an empty envelope, which would pass a test that
	// never proved the list reached the agent at all.
	child.results["session/list"] = map[string]any{
		"sessions": []any{map[string]any{"sessionId": clientSession}},
	}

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
	// A parked request is keyed by the session that issued it and the id the
	// agent gave it (requestKey), so the wait names both.
	permissionKey := requestKey{Session: clientSession, ID: "tool-live-1"}
	questionKey := requestKey{Session: clientSession, ID: "question-live-1"}
	waitFor(t, 2*time.Second, "the fixture's parked permission", func() bool {
		rt.reg.permMu.Lock()
		defer rt.reg.permMu.Unlock()
		_, ok := rt.reg.permissions[permissionKey]
		return ok
	})
	waitFor(t, 2*time.Second, "the fixture's parked question", func() bool {
		rt.reg.quesMu.Lock()
		defer rt.reg.quesMu.Unlock()
		_, ok := rt.reg.questions[questionKey]
		return ok
	})

	// The automations and the Library, seeded in the fixture's own stores: a
	// held review draft, a CI history entry, a pull request and a factory
	// draft. Their ids are 16 hex characters, which every automation id is.
	seedStudioAutomations(t, f, seeds.Extra)
	seedStudioGrants(t, f, seeds.Extra)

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

	// Threads with documents and their plans ready, one for each press the
	// suite makes. Enrolling them needs the daemon's identity, set above.
	seedStudioReadyThreads(t, f, seeds.Extra)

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
			Calls:          append(studioAgentCalls(child), studioAgentCalls(threadChild)...),
			Control:        studioAgentCalls(f.agent),
			Answers:        append(child.answersSeen(), threadChild.answersSeen()...),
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

// studioThreadQuestion is the id of the question the thread's agent asks.
const studioThreadQuestion = "thread-question-live"

// studioThreadAgent is the agent behind the threads the live suite starts. A
// message saying "ask me" gets a question back, and its turn stays running
// until the person's answer arrives, as a real agent's does.
func studioThreadAgent(t *testing.T) *fakeAgent {
	t.Helper()
	agent := newFakeAgent()
	// Session ids apart from the other scripted agent's, which counts from one.
	agent.sessions = 100
	agent.results["session/list"] = map[string]any{"sessions": []any{}}
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	agent.hold = func(method string, params json.RawMessage) <-chan struct{} {
		if method != "session/prompt" || !strings.Contains(string(params), "ask me") {
			return nil
		}
		var req struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(params, &req)
		release := make(chan struct{})
		go func() {
			defer close(release)
			agent.request(studioThreadQuestion, "session/request_question", map[string]any{
				"sessionId":  req.SessionID,
				"questionId": studioThreadQuestion,
				"questions": []map[string]any{{
					"question": "Which columns should it have?",
					"options": []map[string]any{
						{"label": "All of them", "description": ""},
						{"label": "Only the totals", "description": ""},
					},
				}},
			})
			for {
				for _, answer := range agent.answersSeen() {
					if answer.ID == studioThreadQuestion {
						return
					}
				}
				select {
				case <-done:
					return
				case <-time.After(20 * time.Millisecond):
				}
			}
		}()
		return release
	}
	return agent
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
// held review draft, a CI history entry, a recorded pull request, one schedule
// and one recipe, all in the fixture's own stores, plus the answers the
// Library's reads get from the scripted control agent (skills, plugins and
// memory are proxied to it). The routes stay the bridge's own: only the data
// behind them is seeded.
//
// A list that answers an empty envelope cannot tell a correct query key from
// one the bridge ignores, which is why each of these seeds is read back.
func seedStudioAutomations(t *testing.T, f *factoryDefaultsFixture, extra map[string]string) {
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

	// One schedule and one recipe, so the two lists answer a stored record
	// rather than an empty envelope: the save/delete round trips below then
	// have something beside them to leave alone.
	if err := f.fleet.recipes.Put(Recipe{
		Name:   studioRecipeName,
		Kind:   RecipePrompt,
		Mode:   "act",
		Prompt: "Say the seeded line.",
	}); err != nil {
		t.Fatalf("seed the live fixture's recipe: %v", err)
	}
	extra["recipe"] = studioRecipeName
	if err := f.fleet.ws.PutSchedule(Schedule{
		ID:      studioScheduleID,
		Name:    "live seeded schedule",
		Recipe:  "fix-ci",
		Project: f.root,
		Inputs:  map[string]string{"check": "build"},
		Cron:    "0 4 * * *",
		Enabled: true,
		OwnerID: DefaultOwnerID,
	}); err != nil {
		t.Fatalf("seed the live fixture's schedule: %v", err)
	}
	extra["schedule"] = studioScheduleID
}

// seedStudioGrants seeds the two things a factory grant names — a registered
// client and a registered project — and a repository whose issues list comes
// from the fixture's own forge stub.
//
// A grant is per client and per project, and the management routes refuse a
// pair the store does not hold, so a fixture without both can only ever
// exercise the refusal. The issue route reads a repo's forge, so it needs a
// forge to read: the scripted answer is a GitHub-shaped list, which is what
// the route's own client decodes.
func seedStudioGrants(t *testing.T, f *factoryDefaultsFixture, extra map[string]string) {
	t.Helper()
	if err := f.fleet.ws.PutClient(MCPClient{
		ID:        studioClientID,
		Name:      "Studio live",
		OwnerID:   DefaultOwnerID,
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("seed the live fixture's client: %v", err)
	}
	projectID, ok := f.fleet.ws.ProjectID(f.root)
	if !ok {
		t.Fatalf("the seeded project has no id, so no grant can name it")
	}
	extra["client"] = studioClientID
	extra["projectID"] = projectID

	// The issues route reads a repo's forge, and the route's client decodes the
	// GitHub shape — labels are objects with a name, not bare strings — so the
	// stub answers the API's own form rather than the bridge's internal one.
	issues := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/repos/you/issues-live/issues" {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, []any{map[string]any{
			"number":   3,
			"title":    "The live issue",
			"body":     "It fails on a cold start.",
			"html_url": "https://example.invalid/you/issues-live/issues/3",
			"labels":   []any{map[string]any{"name": "bug"}},
		}})
	}))
	t.Cleanup(issues.Close)

	// A repository is reached through its forge, so the registration names the
	// stub's own API base. Its credential is the harness's PAT, which the
	// fixture registered and put on the environment.
	if err := f.fleet.ws.PutRepo(Repo{
		ID:      studioIssuesRepoID,
		URL:     "https://github.com/you/issues-live.git",
		Branch:  "main",
		OwnerID: DefaultOwnerID,
		Forge:   "github",
		CredRef: "test-pat",
		APIBase: issues.URL,
	}); err != nil {
		t.Fatalf("seed the live fixture's issues repository: %v", err)
	}
	extra["issuesRepo"] = studioIssuesRepoID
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

// studioWorktree is the checkout the fixture seeds: one committed change and
// one uncommitted one, with the inspector's answers shaped from it.
//
// The answers are the agent's own, because the bridge proxies the inspector's
// reads to it; deriving them from a real tree is what lets a test assert the
// content a person sees rather than a constant agreeing with itself. A wrong
// path or ref sent into a proxy still cannot be caught this way — the scripted
// agent ignores its params — but the committed half and the content are real.
type studioWorktree struct {
	// Root is the checkout's top.
	Root string
	// Path is the file both changes touch, and Content its working-tree bytes.
	Path    string
	Content string
	// Diff is `git diff`: the uncommitted change, as git writes it.
	Diff string
	// CommitMessage is what the agent proposes committing.
	CommitMessage string
}

// diffAnswer is the session/diff result for the seeded checkout.
func (w studioWorktree) diffAnswer() map[string]any {
	added, removed := 0, 0
	for _, line := range strings.Split(w.Diff, "\n") {
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
			// The hunk headers name the files; they are not changed lines.
		case strings.HasPrefix(line, "+"):
			added++
		case strings.HasPrefix(line, "-"):
			removed++
		}
	}
	return map[string]any{
		"files": []any{map[string]any{"path": w.Path, "added": added, "removed": removed}},
		"diff":  w.Diff,
	}
}

// filesAnswer is the session/files result for the checkout's top.
func (w studioWorktree) filesAnswer(root string) map[string]any {
	entries := []any{}
	dirents, err := os.ReadDir(root)
	if err != nil {
		return map[string]any{"root": root, "path": "", "entries": entries}
	}
	for _, e := range dirents {
		// A leading dot is git's own bookkeeping, not a file a person opens.
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		entries = append(entries, map[string]any{
			"name": e.Name(), "dir": e.IsDir(), "size": info.Size(),
		})
	}
	return map[string]any{"root": root, "path": "", "entries": entries}
}

// fileAnswer is the session/file result for the changed file.
func (w studioWorktree) fileAnswer() map[string]any {
	return map[string]any{
		"path": w.Path, "size": len(w.Content), "binary": false, "truncated": false,
		"content": w.Content,
	}
}

// initStudioCheckout makes root the top of a git checkout with one committed
// change and one uncommitted one, and answers what the tree holds. A checkout
// is the only shape the daemon offers as a project.
func initStudioCheckout(t *testing.T, root string) studioWorktree {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatalf("the live fixture seeds a git checkout; install git and put it on PATH: %v", err)
	}
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		// An explicit identity keeps the commit off the developer's own git
		// configuration, which a test must not depend on.
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=live", "GIT_AUTHOR_EMAIL=live@example.invalid",
			"GIT_COMMITTER_NAME=live", "GIT_COMMITTER_EMAIL=live@example.invalid",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}

	// The committed change: the file the uncommitted change is against, so a
	// diff has a base and the "before" side is a real blob.
	const path = "README.md"
	const committed = "one\n"
	const working = "one\ntwo\n"
	if err := os.WriteFile(filepath.Join(root, path), []byte(committed), 0o600); err != nil {
		t.Fatalf("write the seeded checkout's file: %v", err)
	}
	git("init", "-q")
	git("add", path)
	git("commit", "-q", "-m", "Add a README")

	// The uncommitted change: the working tree's edit of the same file, which
	// is what the inspector's diff and file reads show.
	if err := os.WriteFile(filepath.Join(root, path), []byte(working), 0o600); err != nil {
		t.Fatalf("edit the seeded checkout's file: %v", err)
	}

	return studioWorktree{
		Root:          root,
		Path:          path,
		Content:       working,
		Diff:          git("diff"),
		CommitMessage: "Update " + path,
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
