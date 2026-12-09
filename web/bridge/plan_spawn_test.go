package bridge

// These tests pin a planning thread's start (external-agents plan 5, task 2):
// a spawn with plan asks for a plan, starts in Ask with Auto off and in a
// worktree when the project can have one, and is titled by what the person
// typed.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// planEnv is spawnRequestEnv for a project at a chosen root, so a test can
// settle whether the project can host a worktree.
func planEnv(t *testing.T, root string) (*Fleet, *Server, func(string) *fakeAgent) {
	t.Helper()
	f, _, agentFor := agentFleet(t)
	if err := f.ws.AddProject(root); err != nil {
		t.Fatal(err)
	}
	return f, NewServer(f), agentFor
}

// sentPrompt is the text one session/prompt carried.
func sentPrompt(t *testing.T, call string) string {
	t.Helper()
	var params struct {
		Prompt []struct {
			Text string `json:"text"`
		} `json:"prompt"`
	}
	if err := json.Unmarshal([]byte(call), &params); err != nil {
		t.Fatalf("decode session/prompt params %s: %v", call, err)
	}
	if len(params.Prompt) != 1 {
		t.Fatalf("session/prompt carried %d text blocks, want 1: %s", len(params.Prompt), call)
	}
	return params.Prompt[0].Text
}

// TestAPlanStartsInAsk: a planning thread begins in Ask with Auto off, and
// the bridge sends that as one starting policy rather than patching it later.
func TestAPlanStartsInAsk(t *testing.T) {
	f, s, root, agentFor := spawnRequestEnv(t)
	code, id := postSpawn(t, s, map[string]any{
		"project": root, "plan": true, "prompt": "Split the parser into two files",
	})
	if code != http.StatusCreated || id == "" {
		t.Fatalf("plan spawn = %d %q", code, id)
	}
	a, ok := f.ws.Agent(id)
	if !ok {
		t.Fatal("the plan spawn recorded no agent")
	}
	if a.Mode != "ask" || a.Auto == nil || *a.Auto {
		t.Fatalf("agent = %+v, want ask with an explicit auto false", a)
	}
	calls := agentFor(id).calls("session/new")
	if len(calls) != 1 || !strings.Contains(calls[0], `"policy":{"auto":false,"mode":"ask"}`) {
		t.Fatalf("session/new = %v, want ask with an explicit auto false", calls)
	}
	if got := agentFor(id).calls("session/set_mode"); len(got) != 0 {
		t.Fatalf("session/set_mode = %v, want no implicit patch", got)
	}
}

// TestAPlanIgnoresTheProjectsAuto: the project's starting defaults are what
// every other start takes; a plan settles its own tuple over them.
func TestAPlanIgnoresTheProjectsAuto(t *testing.T) {
	f, s, root, agentFor := spawnRequestEnv(t)
	if err := f.PutProjectSettings(root, ProjectSettings{Mode: "act", Auto: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	code, id := postSpawn(t, s, map[string]any{
		"project": root, "plan": true, "prompt": "Check the retry loop",
	})
	if code != http.StatusCreated || id == "" {
		t.Fatalf("plan spawn = %d %q", code, id)
	}
	if calls := agentFor(id).calls("session/new"); len(calls) != 1 ||
		!strings.Contains(calls[0], `"policy":{"auto":false,"mode":"ask"}`) {
		t.Fatalf("session/new = %v, want ask + auto false despite the project's act + auto", calls)
	}
	a, _ := f.ws.Agent(id)
	if a.Mode != "ask" || a.Auto == nil || *a.Auto {
		t.Fatalf("agent = %+v, want ask with an explicit auto false", a)
	}
}

// TestAPlanNeedsAPrompt: there is nothing to plan a plan of, so the request is
// refused before anything is claimed or started.
func TestAPlanNeedsAPrompt(t *testing.T) {
	f, s, root, _ := spawnRequestEnv(t)
	for _, prompt := range []string{"", "   \n\t"} {
		code, msg, _ := spawnRefusal(t, s, map[string]any{
			"project": root, "plan": true, "prompt": prompt, "requestId": "req-no-prompt",
		})
		if code != http.StatusBadRequest || msg != "A plan needs something to plan." {
			t.Fatalf("plan with prompt %q = %d %q, want 400 and the refusal", prompt, code, msg)
		}
	}
	if n := len(agentsOf(f, root)); n != 0 {
		t.Fatalf("agents = %d, want none: a refused plan starts nothing", n)
	}
}

// TestAPlanInActIsRefused: an explicit mode is the person's own, and the one
// mode a planning thread cannot start in is the one that changes files.
func TestAPlanInActIsRefused(t *testing.T) {
	f, s, root, _ := spawnRequestEnv(t)
	code, msg, _ := spawnRefusal(t, s, map[string]any{
		"project": root, "plan": true, "prompt": "Fix the flaky test", "mode": "act",
	})
	if code != http.StatusBadRequest || msg != "A planning thread starts in Ask." {
		t.Fatalf("plan in act = %d %q, want 400 and the refusal", code, msg)
	}
	if n := len(agentsOf(f, root)); n != 0 {
		t.Fatalf("agents = %d, want none: a refused plan starts nothing", n)
	}
}

// TestAPlanIsIsolatedWhenItCan: a project that can host a worktree gives the
// plan one without being asked, because the plan is written against a base
// that does not move.
func TestAPlanIsIsolatedWhenItCan(t *testing.T) {
	root := gitCheckout(t)
	_, s, agentFor := planEnv(t, root)
	code, id := postSpawn(t, s, map[string]any{
		"project": root, "plan": true, "prompt": "Move the flags into their own file",
	})
	if code != http.StatusCreated || id == "" {
		t.Fatalf("plan spawn = %d %q", code, id)
	}
	calls := agentFor(id).calls("session/new")
	if len(calls) != 1 || !strings.Contains(calls[0], `"isolation":{}`) {
		t.Fatalf("session/new = %v, want an isolated session", calls)
	}
}

// TestAPlanWithoutIsolationStarts: a project that cannot host a worktree plans
// in place — in Ask nothing is written, so there is nothing to isolate.
func TestAPlanWithoutIsolationStarts(t *testing.T) {
	f, s, root, agentFor := spawnRequestEnv(t)
	code, id := postSpawn(t, s, map[string]any{
		"project": root, "plan": true, "prompt": "Say what would have to change",
	})
	if code != http.StatusCreated || id == "" {
		t.Fatalf("plan spawn = %d %q", code, id)
	}
	if calls := agentFor(id).calls("session/new"); len(calls) != 1 || strings.Contains(calls[0], `"isolation"`) {
		t.Fatalf("session/new = %v, want no isolation for a project that cannot have one", calls)
	}
	if a, ok := f.ws.Agent(id); !ok || a.Planning != true {
		t.Fatalf("agent = %+v, want the plan recorded", a)
	}
}

// TestAPlanIsTitledByTheRequest: the thread is titled by what the person
// typed, and the agent is asked for a plan of it.
func TestAPlanIsTitledByTheRequest(t *testing.T) {
	const request = "Add a --json flag to the status command."
	f, s, root, agentFor := spawnRequestEnv(t)
	code, id := postSpawn(t, s, map[string]any{"project": root, "plan": true, "prompt": request})
	if code != http.StatusCreated || id == "" {
		t.Fatalf("plan spawn = %d %q", code, id)
	}
	a, _ := f.ws.Agent(id)
	if a.Prompt != request {
		t.Fatalf("agent prompt = %q, want the request %q", a.Prompt, request)
	}
	var title string
	for _, st := range f.Snapshot() {
		if st.ID == id {
			title = st.Title
		}
	}
	if title != request {
		t.Fatalf("title = %q, want the request %q", title, request)
	}
	calls := waitForPrompt(t, agentFor(id), 1)
	if len(calls) != 1 {
		t.Fatalf("session/prompt = %v, want the first prompt", calls)
	}
	if got := sentPrompt(t, calls[0]); got != planningPrompt(request) {
		t.Fatalf("first prompt = %q, want the planning prompt of the request", got)
	}
}

// TestAPlanRunsOnTheChosenAgent: a plan's agent is plan 2's choice, unchanged:
// the request's, or the project's default.
func TestAPlanRunsOnTheChosenAgent(t *testing.T) {
	f, s, root, _, agentFor := spawnAgentEnv(t, externalAgentsAnswer(true,
		map[string]any{"claude": claudeEntry()}))
	code, id := postSpawn(t, s, map[string]any{
		"project": root, "plan": true, "prompt": "Plan the migration", "agent": "claude",
	})
	if code != http.StatusCreated || id == "" {
		t.Fatalf("plan spawn = %d %q", code, id)
	}
	a, _ := f.ws.Agent(id)
	if a.ExternalAgent != "claude" {
		t.Fatalf("agent = %q, want the chosen claude", a.ExternalAgent)
	}
	if calls := agentFor(id).calls("session/new"); len(calls) != 1 ||
		!strings.Contains(calls[0], `"externalAgent":"claude"`) {
		t.Fatalf("session/new = %v, want the chosen agent", calls)
	}
}

// TestAReplayedPlanIsPromptedOnce: a replay of a plan request binds the agent
// it started and asks it for a plan once.
func TestAReplayedPlanIsPromptedOnce(t *testing.T) {
	f, s, root, agentFor := spawnRequestEnv(t)
	body := map[string]any{"project": root, "requestId": "req-plan-replay", "plan": true,
		"prompt": "Plan the parser split"}
	code, first := postSpawn(t, s, body)
	if code != http.StatusCreated || first == "" {
		t.Fatalf("first send = %d %q", code, first)
	}
	if _, replay := postSpawn(t, s, body); replay != first {
		t.Fatalf("replay resolved %q, want the first send's %q", replay, first)
	}
	// The replay's handler answered without dispatching; give a wrong second
	// dispatch the time it would need to reach the fake.
	time.Sleep(100 * time.Millisecond)
	if calls := agentFor(first).calls("session/prompt"); len(calls) != 1 {
		t.Fatalf("session/prompt = %v, want the plan asked for once", calls)
	}
	if n := len(agentsOf(f, root)); n != 1 {
		t.Fatalf("agents = %d, want 1", n)
	}
}

// TestASpawnWithoutAPlanKeepsItsDigest: a request that is not a plan is the
// same request it was before the field existed, pinned against the digest its
// payload has always had.
func TestASpawnWithoutAPlanKeepsItsDigest(t *testing.T) {
	const want = "33e29da32fb981e971af3e61ed59aa5338aabaeca688448e6f54de473c9d57cd"
	if got := spawnRequestDigest("/p", SpawnOptions{Prompt: "x"}); got != want {
		t.Fatalf("digest = %q, want %q", got, want)
	}
	if got := spawnRequestDigest("/p", SpawnOptions{Prompt: "x", Planning: true}); got == want {
		t.Fatal("a planning request must be a different request from one that is not")
	}
}

// TestTheFleetReportsPlanning: the fleet says which threads are planning, so a
// screen can mark one without reading the thread.
func TestTheFleetReportsPlanning(t *testing.T) {
	f, s, root, _ := spawnRequestEnv(t)
	code, planning := postSpawn(t, s, map[string]any{
		"project": root, "plan": true, "prompt": "Plan the split",
	})
	if code != http.StatusCreated || planning == "" {
		t.Fatalf("plan spawn = %d %q", code, planning)
	}
	code, acting := postSpawn(t, s, map[string]any{"project": root, "prompt": "Just do it"})
	if code != http.StatusCreated || acting == "" {
		t.Fatalf("plain spawn = %d %q", code, acting)
	}
	seen := map[string]bool{}
	for _, st := range f.Snapshot() {
		seen[st.ID] = st.Planning
	}
	if !seen[planning] {
		t.Error("the plan's status does not report it as planning")
	}
	if seen[acting] {
		t.Error("a start without plan is reported as planning")
	}
}
