package bridge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// sentParams decodes the params of every call the fake child saw for method, in
// order, so a test asserts what reached the agent rather than how it was
// spelled.
func sentParams(t *testing.T, agent *fakeAgent, method string) []map[string]any {
	t.Helper()
	raw := agent.calls(method)
	out := make([]map[string]any, 0, len(raw))
	for _, r := range raw {
		var params map[string]any
		if err := json.Unmarshal([]byte(r), &params); err != nil {
			t.Fatalf("params of %s = %q: %v", method, r, err)
		}
		out = append(out, params)
	}
	return out
}

func TestExternalAgentsPassThrough(t *testing.T) {
	s, f, agent := libraryServer(t)
	root := t.TempDir()
	if err := f.ws.AddProject(root); err != nil {
		t.Fatal(err)
	}
	agent.results["config/external_agents"] = map[string]any{
		"agents": map[string]any{"claude": map[string]any{
			"command": "claude", "title": "Claude Code", "keys": []string{"ANTHROPIC_API_KEY"},
		}},
		"detected": []map[string]any{{
			"id": "claude", "title": "Claude Code", "command": "claude", "installed": true,
		}},
		"projects": []string{root},
		"keyStore": "keychain",
		"allowed":  true,
	}

	rec := doReq(t, s, http.MethodGet, "/api/external-agents?root="+url.QueryEscape(root), nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get: %d %s", rec.Code, rec.Body.String())
	}
	var got contract.ExternalAgents
	decodeBody(t, rec, &got)
	if entry, ok := got.Agents["claude"]; !ok || entry.Command != "claude" || entry.Title != "Claude Code" {
		t.Fatalf("the entry did not survive the contract: %+v", got.Agents)
	}
	if len(got.Detected) != 1 || !got.Detected[0].Installed || got.Detected[0].ID != "claude" {
		t.Fatalf("detected = %+v", got.Detected)
	}
	if got.KeyStore != "keychain" || !got.Allowed || len(got.Projects) != 1 || got.Projects[0] != root {
		t.Fatalf("answer = %+v", got)
	}
	sent := sentParams(t, agent, "config/external_agents")
	if len(sent) != 1 || sent[0]["root"] != root {
		t.Fatalf("get params = %v", sent)
	}

	rec = doReq(t, s, http.MethodPut, "/api/external-agents", map[string]any{
		"agents": map[string]any{
			"claude": map[string]any{"label": "Claude", "command": "claude", "args": []string{"--acp"}},
			"old":    nil,
		},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	sent = sentParams(t, agent, "config/set_external_agents")
	if len(sent) != 1 {
		t.Fatalf("set_external_agents sent %d times", len(sent))
	}
	agents, _ := sent[0]["agents"].(map[string]any)
	claude, _ := agents["claude"].(map[string]any)
	if claude["command"] != "claude" || claude["label"] != "Claude" {
		t.Fatalf("the entry did not pass through: %v", sent[0])
	}
	if removed, ok := agents["old"]; !ok || removed != nil {
		t.Fatalf("a null removes an entry, and must pass through as one: %v", agents)
	}
	if e := findEvent(auditTail(t, f), AuditExternalAgentsChanged); e == nil {
		t.Fatal("the change was not audited")
	}

	for _, allowed := range []bool{true, false} {
		rec = doReq(t, s, http.MethodPut, "/api/external-agents/projects",
			map[string]any{"root": root, "allowed": allowed}, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("allow %v: %d %s", allowed, rec.Code, rec.Body.String())
		}
	}
	sent = sentParams(t, agent, "config/allow_external_agents")
	if len(sent) != 2 || sent[0]["root"] != root || sent[0]["allowed"] != true || sent[1]["allowed"] != false {
		t.Fatalf("allow params = %v", sent)
	}
	events := auditTail(t, f)
	if e := findEvent(events, AuditExternalAgentsAllowed); e == nil || e.Detail != root {
		t.Fatalf("allowed audit = %+v", e)
	}
	if e := findEvent(events, AuditExternalAgentsRevoked); e == nil || e.Detail != root {
		t.Fatalf("revoked audit = %+v", e)
	}
}

func TestAnOlderChildAnswers501(t *testing.T) {
	s, f, agent := libraryServer(t)
	// An older child still initializes and answers the methods it has; it is
	// the five config methods it does not know.
	agent.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if strings.HasPrefix(method, "config/") {
			return nil, &rpcError{Code: -32601, Message: "method not found"}, true
		}
		return nil, nil, false
	}
	// The allow route checks the project is registered before it calls the
	// child, so its older-child answer is reachable only for a known project.
	root := t.TempDir()
	if err := f.ws.AddProject(root); err != nil {
		t.Fatalf("register project: %v", err)
	}
	for _, tc := range []struct {
		method, path, want string
		body               any
	}{
		{http.MethodGet, "/api/external-agents", "external_agents_unsupported", nil},
		{http.MethodPut, "/api/external-agents", "set_external_agents_unsupported", map[string]any{"agents": map[string]any{}}},
		{http.MethodPost, "/api/external-agents/probe", "probe_external_agent_unsupported", map[string]any{}},
		{http.MethodPut, "/api/external-agents/projects", "allow_external_agents_unsupported", map[string]any{"root": root, "allowed": true}},
		{http.MethodPut, "/api/external-agents/x/secrets/KEY", "set_external_agent_secret_unsupported", map[string]any{"value": "v"}},
		{http.MethodDelete, "/api/external-agents/x/secrets/KEY", "set_external_agent_secret_unsupported", nil},
	} {
		rec := doReq(t, s, tc.method, tc.path, tc.body, nil)
		if rec.Code != http.StatusNotImplemented || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s %s = %d %s, want 501 %s", tc.method, tc.path, rec.Code, rec.Body.String(), tc.want)
		}
	}
}

func TestAllowingAnUnknownProjectIsRefused(t *testing.T) {
	s, _, agent := libraryServer(t)
	unknown := t.TempDir() // a real directory nobody added as a project
	rec := doReq(t, s, http.MethodPut, "/api/external-agents/projects",
		map[string]any{"root": unknown, "allowed": true}, nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not a registered project") {
		t.Fatalf("unknown root = %d %s", rec.Code, rec.Body.String())
	}
	if sent := agent.calls("config/allow_external_agents"); len(sent) != 0 {
		t.Fatalf("a refused root reached the child: %v", sent)
	}
}

func TestTheAuditHoldsNoCommand(t *testing.T) {
	s, f, _ := libraryServer(t)
	const command = "claude --token sk-command-line-secret"
	rec := doReq(t, s, http.MethodPut, "/api/external-agents", map[string]any{
		"agents": map[string]any{"mine": map[string]any{"label": "Mine", "command": command}},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	events := auditTail(t, f)
	raw, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "sk-command-line-secret") || strings.Contains(string(raw), "claude") {
		t.Fatalf("the command line reached the audit log: %s", raw)
	}
	e := findEvent(events, AuditExternalAgentsChanged)
	if e == nil || e.Detail != "" || e.Reason != "" {
		t.Fatalf("the change audit carries something: %+v", e)
	}
}

func TestASecretIsNeverAnsweredOrAudited(t *testing.T) {
	s, f, agent := libraryServer(t)
	const value = "sk-ant-very-secret-value"
	rec := doReq(t, s, http.MethodPut, "/api/external-agents/claude/secrets/ANTHROPIC_API_KEY",
		map[string]any{"value": value}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("put secret: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), value) {
		t.Fatalf("the answer repeats the value: %s", rec.Body.String())
	}
	sent := sentParams(t, agent, "config/set_external_agent_secret")
	if len(sent) != 1 || sent[0]["value"] != value ||
		sent[0]["name"] != "claude" || sent[0]["variable"] != "ANTHROPIC_API_KEY" {
		t.Fatalf("secret params = %v", sent)
	}

	rec = doReq(t, s, http.MethodDelete, "/api/external-agents/claude/secrets/ANTHROPIC_API_KEY", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete secret: %d %s", rec.Code, rec.Body.String())
	}
	sent = sentParams(t, agent, "config/set_external_agent_secret")
	if len(sent) != 2 || sent[1]["value"] != "" || sent[1]["variable"] != "ANTHROPIC_API_KEY" {
		t.Fatalf("delete sends an empty value for the same variable: %v", sent)
	}

	events := auditTail(t, f)
	raw, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), value) {
		t.Fatalf("the value reached the audit log: %s", raw)
	}
	if e := findEvent(events, AuditExternalAgentSecretSet); e == nil || e.Detail != "claude:ANTHROPIC_API_KEY" {
		t.Fatalf("set audit = %+v", e)
	}
	if e := findEvent(events, AuditExternalAgentSecretDeleted); e == nil || e.Detail != "claude:ANTHROPIC_API_KEY" {
		t.Fatalf("deleted audit = %+v", e)
	}
}

func TestAProbeDoesNotHoldTheRoutingLock(t *testing.T) {
	s, f, agent := libraryServer(t)
	agent.results["config/probe_external_agent"] = map[string]any{
		"name": "claude", "version": "1.2.3", "modes": []map[string]any{{"id": "ask"}},
	}

	// A routing edit holds the lock; a probe runs a program, so it must not
	// wait for that edit to finish.
	s.fleet.routingMu.Lock()
	req := testJSONRequest(http.MethodPost, "/api/external-agents/probe", `{"name":"claude"}`)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		s.ServeHTTP(rec, req)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		f.routingMu.Unlock()
		t.Fatal("the probe waited for the routing lock")
	}
	f.routingMu.Unlock()

	if rec.Code != http.StatusOK {
		t.Fatalf("probe: %d %s", rec.Code, rec.Body.String())
	}
	var probe contract.AgentProbe
	decodeBody(t, rec, &probe)
	if probe.Name != "claude" || probe.Version != "1.2.3" || len(probe.Modes) != 1 || probe.Modes[0].ID != "ask" {
		t.Fatalf("probe answer = %+v", probe)
	}
	if sent := sentParams(t, agent, "config/probe_external_agent"); len(sent) != 1 || sent[0]["name"] != "claude" {
		t.Fatalf("probe params = %v", sent)
	}
}

// claudeEntry is one configured agent as config/external_agents reports it.
func claudeEntry() map[string]any {
	return map[string]any{"command": "claude", "args": []string{"--acp"}, "title": "Claude Code"}
}

// externalAgentsAnswer is config/external_agents' answer for root: the entries
// Marshal holds, and whether that root may run one.
func externalAgentsAnswer(allowed bool, agents map[string]any) map[string]any {
	if agents == nil {
		agents = map[string]any{}
	}
	return map[string]any{
		"agents":   agents,
		"detected": []any{},
		"projects": []any{},
		"keyStore": "keychain",
		"allowed":  allowed,
	}
}

// answerConfig replaces one method's answer on a fake that is already serving.
func answerConfig(a *fakeAgent, method string, res any) {
	a.mu.Lock()
	a.results[method] = res
	a.mu.Unlock()
}

// spawnAgentEnv is a bridge over a registered project whose children can run an
// external agent, with the control agent answering config/external_agents with
// answer. A nil answer leaves the method to the fake child's default.
func spawnAgentEnv(t *testing.T, answer map[string]any) (*Fleet, *Server, string, *fakeAgent, func(string) *fakeAgent) {
	t.Helper()
	f, ctl, agentFor := agentFleetWith(t, func(fa *fakeAgent) {
		// A project child that can start an external agent says so in its
		// handshake, which is the capability the spawn itself checks.
		fa.caps = map[string]any{
			"externalAgents": map[string]any{},
			"configAccess":   map[string]any{},
		}
	})
	if answer != nil {
		ctl.results["config/external_agents"] = answer
	}
	root := t.TempDir()
	if err := f.ws.AddProject(root); err != nil {
		t.Fatal(err)
	}
	return f, NewServer(f), root, ctl, agentFor
}

// spawnRefusal posts a start and answers the bridge's refusal: its status, the
// words, and the code beside them.
func spawnRefusal(t *testing.T, s *Server, body map[string]any) (int, string, string) {
	t.Helper()
	rec := doReq(t, s, http.MethodPost, "/api/agents", body, nil)
	var out struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	decodeBody(t, rec, &out)
	return rec.Code, out.Error, out.Code
}

// TestASpawnNamesItsAgent: a person's start runs on the agent the request
// names, and the record keeps both the name and the title it had.
func TestASpawnNamesItsAgent(t *testing.T) {
	f, s, root, _, agentFor := spawnAgentEnv(t, externalAgentsAnswer(true,
		map[string]any{"claude": claudeEntry()}))
	// A routing default is Marshal's own model selection; it must not follow
	// the start onto an agent that answers with its own.
	if err := f.PutProjectSettings(root, ProjectSettings{Routing: json.RawMessage(`{"profile":"cheap"}`)}); err != nil {
		t.Fatal(err)
	}

	code, id := postSpawn(t, s, map[string]any{
		"project": root, "agent": "claude", "prompt": "Fix the login redirect",
	})
	if code != http.StatusCreated || id == "" {
		t.Fatalf("spawn on an agent = %d %q", code, id)
	}
	sent := sentParams(t, agentFor(id), "session/new")
	if len(sent) != 1 || sent[0]["externalAgent"] != "claude" {
		t.Fatalf("session/new = %v, want externalAgent claude", sent)
	}
	if _, has := sent[0]["routing"]; has {
		t.Fatalf("session/new = %v, want no routing for an external agent", sent[0])
	}
	a, ok := f.ws.Agent(id)
	if !ok {
		t.Fatalf("agent %s was not recorded", id)
	}
	if a.ExternalAgent != "claude" || a.ExternalAgentTitle != "Claude Code" {
		t.Fatalf("agent = %+v, want the agent and its title recorded", a)
	}
}

// TestASpawnTakesTheProjectsAgent: a request that names none runs on the
// project's default.
func TestASpawnTakesTheProjectsAgent(t *testing.T) {
	f, s, root, _, agentFor := spawnAgentEnv(t, externalAgentsAnswer(true,
		map[string]any{"claude": claudeEntry()}))
	if err := f.PutProjectSettings(root, ProjectSettings{Agent: "claude"}); err != nil {
		t.Fatal(err)
	}

	code, id := postSpawn(t, s, map[string]any{"project": root, "prompt": "Fix the login redirect"})
	if code != http.StatusCreated || id == "" {
		t.Fatalf("spawn = %d %q", code, id)
	}
	sent := sentParams(t, agentFor(id), "session/new")
	if len(sent) != 1 || sent[0]["externalAgent"] != "claude" {
		t.Fatalf("session/new = %v, want the project's agent claude", sent)
	}
}

// TestMarshalOverridesTheProjectsAgent: naming Marshal runs on Marshal's own
// agent whatever the project's default says.
func TestMarshalOverridesTheProjectsAgent(t *testing.T) {
	f, s, root, ctl, agentFor := spawnAgentEnv(t, externalAgentsAnswer(true,
		map[string]any{"claude": claudeEntry()}))
	if err := f.PutProjectSettings(root, ProjectSettings{Agent: "claude"}); err != nil {
		t.Fatal(err)
	}

	code, id := postSpawn(t, s, map[string]any{
		"project": root, "agent": contract.MarshalAgent, "prompt": "Fix the login redirect",
	})
	if code != http.StatusCreated || id == "" {
		t.Fatalf("spawn on Marshal = %d %q", code, id)
	}
	sent := sentParams(t, agentFor(id), "session/new")
	if len(sent) != 1 {
		t.Fatalf("session/new = %v, want one", sent)
	}
	if _, has := sent[0]["externalAgent"]; has {
		t.Fatalf("session/new = %v, want no externalAgent for Marshal's own", sent[0])
	}
	if ctl.calls("config/external_agents") != nil {
		t.Fatal("a Marshal start asked about external agents")
	}
	a, _ := f.ws.Agent(id)
	if a.ExternalAgent != "" || a.ExternalAgentTitle != "" {
		t.Fatalf("agent = %+v, want Marshal's own recorded as none", a)
	}
}

// TestASpawnIsRefusedForWorkspace: an external agent runs on this machine, so a
// project that runs its agents in a container cannot run one.
func TestASpawnIsRefusedForWorkspace(t *testing.T) {
	f, s, root, _, _ := spawnAgentEnv(t, externalAgentsAnswer(true,
		map[string]any{"claude": claudeEntry()}))
	if err := f.PutProjectSettings(root, ProjectSettings{Workspace: "dev@1"}); err != nil {
		t.Fatal(err)
	}

	code, msg, got := spawnRefusal(t, s, map[string]any{"project": root, "agent": "claude"})
	if code != http.StatusConflict || got != contract.SpawnAgentWorkspace {
		t.Fatalf("workspace refusal = %d %q %q", code, got, msg)
	}
	want := "Claude Code runs on this machine only. This project's agents run in a workspace."
	if msg != want {
		t.Fatalf("message = %q, want %q", msg, want)
	}
	if n := len(agentsOf(f, root)); n != 0 {
		t.Fatalf("%d agents started for a refused spawn", n)
	}
}

// TestASpawnIsRefusedForAnOldChild: a daemon whose marshal does not know the
// method cannot run an external agent, and says so rather than running its own.
func TestASpawnIsRefusedForAnOldChild(t *testing.T) {
	f, s, root, ctl, _ := spawnAgentEnv(t, nil)
	ctl.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "config/external_agents" {
			return nil, &rpcError{Code: -32601, Message: "method not found"}, true
		}
		return nil, nil, false
	}

	code, msg, got := spawnRefusal(t, s, map[string]any{"project": root, "agent": "claude"})
	if code != http.StatusConflict || got != contract.SpawnAgentUnsupported {
		t.Fatalf("old child refusal = %d %q %q", code, got, msg)
	}
	if want := "This daemon's marshal cannot run external agents yet."; msg != want {
		t.Fatalf("message = %q, want %q", msg, want)
	}
	if n := len(agentsOf(f, root)); n != 0 {
		t.Fatalf("%d agents started for a refused spawn", n)
	}
}

// TestASpawnIsRefusedForAnUnknownAgent: a name the config does not hold starts
// nothing, and the refusal names it.
func TestASpawnIsRefusedForAnUnknownAgent(t *testing.T) {
	_, s, root, _, _ := spawnAgentEnv(t, externalAgentsAnswer(true, nil))

	code, msg, got := spawnRefusal(t, s, map[string]any{"project": root, "agent": "claude"})
	if code != http.StatusConflict || got != contract.SpawnAgentUnknown {
		t.Fatalf("unknown agent refusal = %d %q %q", code, got, msg)
	}
	if want := "claude is not configured."; msg != want {
		t.Fatalf("message = %q, want %q", msg, want)
	}
}

// TestASpawnIsRefusedForAMissingProgram: an entry whose program is not on this
// machine is unusable, and the bridge answers with the agent's own words.
func TestASpawnIsRefusedForAMissingProgram(t *testing.T) {
	const problem = "the program `claude` was not found on this machine"
	entry := claudeEntry()
	entry["problem"] = problem
	_, s, root, _, _ := spawnAgentEnv(t, externalAgentsAnswer(true, map[string]any{"claude": entry}))

	code, msg, got := spawnRefusal(t, s, map[string]any{"project": root, "agent": "claude"})
	if code != http.StatusConflict || got != contract.SpawnAgentUnknown {
		t.Fatalf("missing program refusal = %d %q %q", code, got, msg)
	}
	if msg != problem {
		t.Fatalf("message = %q, want the agent's own problem %q", msg, problem)
	}
}

// TestASpawnIsRefusedForAMissingPermission: a project has to allow external
// agents, and the refusal names the agent by its title.
func TestASpawnIsRefusedForAMissingPermission(t *testing.T) {
	f, s, root, _, _ := spawnAgentEnv(t, externalAgentsAnswer(false,
		map[string]any{"claude": claudeEntry()}))

	code, msg, got := spawnRefusal(t, s, map[string]any{"project": root, "agent": "claude"})
	if code != http.StatusConflict || got != contract.SpawnAgentNotAllowed {
		t.Fatalf("permission refusal = %d %q %q", code, got, msg)
	}
	want := "Claude Code may not run in " + filepath.Base(root) + " yet."
	if msg != want {
		t.Fatalf("message = %q, want %q", msg, want)
	}
	if n := len(agentsOf(f, root)); n != 0 {
		t.Fatalf("%d agents started for a refused spawn", n)
	}
}

// TestARefusedSpawnClaimsNothing: the check runs before the claim, so a refusal
// leaves the request id free and the store untouched.
func TestARefusedSpawnClaimsNothing(t *testing.T) {
	f, s, root, _, _ := spawnAgentEnv(t, externalAgentsAnswer(false,
		map[string]any{"claude": claudeEntry()}))

	code, _, got := spawnRefusal(t, s, map[string]any{
		"project": root, "requestId": "req-refused", "agent": "claude",
	})
	if code != http.StatusConflict || got != contract.SpawnAgentNotAllowed {
		t.Fatalf("refusal = %d %q", code, got)
	}
	if _, claimed := f.ws.SpawnClaim(spawnRequestScope(OriginUI, root), "req-refused"); claimed {
		t.Fatal("a refused spawn claimed its request; the retry would be refused as a conflict")
	}
	if n := len(agentsOf(f, root)); n != 0 {
		t.Fatalf("%d agents started for a refused spawn", n)
	}
}

// TestARetryAfterAllowingStarts: the same request id starts the agent once the
// permission is given, because the refusal claimed nothing.
func TestARetryAfterAllowingStarts(t *testing.T) {
	f, s, root, ctl, _ := spawnAgentEnv(t, externalAgentsAnswer(false,
		map[string]any{"claude": claudeEntry()}))
	body := map[string]any{"project": root, "requestId": "req-allowed", "agent": "claude",
		"prompt": "Fix the login redirect"}

	if code, _, got := spawnRefusal(t, s, body); code != http.StatusConflict || got != contract.SpawnAgentNotAllowed {
		t.Fatalf("refusal = %d %q", code, got)
	}
	answerConfig(ctl, "config/external_agents",
		externalAgentsAnswer(true, map[string]any{"claude": claudeEntry()}))

	code, id := postSpawn(t, s, body)
	if code != http.StatusCreated || id == "" {
		t.Fatalf("retry after allowing = %d %q", code, id)
	}
	if n := len(agentsOf(f, root)); n != 1 {
		t.Fatalf("agents = %d, want 1", n)
	}
}

// TestAReplayIsNotRefused: a request that already claimed its agent resolves to
// it even after the permission is withdrawn, because the agent it started is
// the answer.
func TestAReplayIsNotRefused(t *testing.T) {
	f, s, root, ctl, _ := spawnAgentEnv(t, externalAgentsAnswer(true,
		map[string]any{"claude": claudeEntry()}))
	body := map[string]any{"project": root, "requestId": "req-replay", "agent": "claude",
		"prompt": "Fix the login redirect"}

	code, first := postSpawn(t, s, body)
	if code != http.StatusCreated || first == "" {
		t.Fatalf("first send = %d %q", code, first)
	}
	answerConfig(ctl, "config/external_agents", externalAgentsAnswer(false, nil))

	code, replay := postSpawn(t, s, body)
	if code != http.StatusCreated || replay != first {
		t.Fatalf("replay = %d %q, want the first send's %q", code, replay, first)
	}
	if n := len(agentsOf(f, root)); n != 1 {
		t.Fatalf("agents = %d, want 1", n)
	}
}

// TestASpawnWithNoAgentKeepsItsDigest: a request that names no agent is the
// same request it was before the field existed, pinned against the digest this
// payload has always had.
func TestASpawnWithNoAgentKeepsItsDigest(t *testing.T) {
	const want = "33e29da32fb981e971af3e61ed59aa5338aabaeca688448e6f54de473c9d57cd"
	if got := spawnRequestDigest("/p", SpawnOptions{Prompt: "x"}); got != want {
		t.Fatalf("digest = %q, want %q", got, want)
	}
	if got := spawnRequestDigest("/p", SpawnOptions{Prompt: "x", Agent: "claude"}); got == want {
		t.Fatal("a request naming an agent must be a different request from one that names none")
	}
}

// TestAutomationsIgnoreTheProjectsAgent: a recipe, an intake submission and an
// MCP submission run on Marshal's own agent however the project's default is
// set, because an automation is not a person choosing where its work happens.
func TestAutomationsIgnoreTheProjectsAgent(t *testing.T) {
	f, agentOf := recipeFleet(t, nil)
	root := t.TempDir()
	if err := f.ws.AddProject(root); err != nil {
		t.Fatal(err)
	}
	if err := f.PutProjectSettings(root, ProjectSettings{Agent: "claude"}); err != nil {
		t.Fatal(err)
	}
	if err := f.ws.PutClient(MCPClient{ID: "c1", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	if err := f.ws.PutClient(MCPClient{ID: "c2", OwnerID: DefaultOwnerID, Autonomous: true}); err != nil {
		t.Fatal(err)
	}
	registerGitRepo(t, f, "r1")
	ctx := t.Context()

	// A recipe, on the project whose default names an agent.
	done := make(chan RecipeResult, 1)
	recipeID, err := f.RunRecipe(ctx, "summarize-changes", RecipeRunRequest{
		Project: root, Inputs: map[string]string{"since": "v1"},
		OnDone: func(r RecipeResult) { done <- r },
	})
	if err != nil {
		t.Fatalf("RunRecipe: %v", err)
	}
	waitResult(t, done)

	// An intake submission, confirmed by an operator.
	pending, err := f.Submit(ctx, SpawnRequest{
		Origin: OriginMCP, ClientID: "c1", RepoID: "r1", Title: "add a flag", Prompt: "do it",
	})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if pending.Status != "pending" {
		t.Fatalf("submission = %+v, want it queued for confirmation", pending)
	}
	intakeID, err := f.Approve(ctx, pending.PendingID)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}

	// An autonomous MCP submission, started by the client itself.
	submitted, err := f.Submit(ctx, SpawnRequest{
		Origin: OriginMCP, ClientID: "c2", RepoID: "r1", Title: "x", Prompt: "y",
	})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if submitted.Status != "running" || submitted.AgentID == "" {
		t.Fatalf("submission = %+v, want a started agent", submitted)
	}

	for _, id := range []string{recipeID, intakeID, submitted.AgentID} {
		a, ok := f.ws.Agent(id)
		if !ok {
			t.Fatalf("agent %s was not recorded", id)
		}
		if a.ExternalAgent != "" || a.ExternalAgentTitle != "" {
			t.Fatalf("agent %s = %+v, want Marshal's own", id, a)
		}
		sent := sentParams(t, agentOf(id), "session/new")
		if len(sent) != 1 {
			t.Fatalf("%s's session/new = %v, want one", id, sent)
		}
		if _, has := sent[0]["externalAgent"]; has {
			t.Fatalf("%s's session/new = %v, want no externalAgent", id, sent[0])
		}
	}
}

// TestTheFleetNamesTheAgent: the fleet reports the title the agent had, not its
// config name, so the screen says what the person chose.
func TestTheFleetNamesTheAgent(t *testing.T) {
	f, s, root, _, _ := spawnAgentEnv(t, externalAgentsAnswer(true,
		map[string]any{"claude": claudeEntry()}))
	code, id := postSpawn(t, s, map[string]any{"project": root, "agent": "claude"})
	if code != http.StatusCreated || id == "" {
		t.Fatalf("spawn = %d %q", code, id)
	}

	var found bool
	for _, st := range f.Snapshot() {
		if st.ID != id {
			continue
		}
		found = true
		if st.ExternalAgent != "Claude Code" {
			t.Fatalf("fleet names %q, want the agent's title %q", st.ExternalAgent, "Claude Code")
		}
	}
	if !found {
		t.Fatalf("the fleet does not list %s", id)
	}
}

// TestTheSessionIndexNamesTheAgent: a session that runs on an external agent
// says so in its row, closed or open, from the listing's own _meta.
func TestTheSessionIndexNamesTheAgent(t *testing.T) {
	root := t.TempDir()
	var clientID string
	f, fakeFor, _ := controlFleet(t, func(string) (any, *rpcError) {
		if clientID == "" {
			return listing(), nil
		}
		return listing(
			map[string]any{"sessionId": clientID, "title": "live on an agent",
				"_meta": map[string]any{"externalAgent": "Claude Code"}},
			map[string]any{"sessionId": "closed-1", "title": "finished on an agent",
				"_meta": map[string]any{"externalAgent": "Claude Code"}},
		), nil
	})
	ctx := ctlContext(t)
	if err := f.ws.AddProject(root); err != nil {
		t.Fatalf("AddProject: %v", err)
	}
	pc, err := f.projectChildFor(ctx, root)
	if err != nil {
		t.Fatalf("projectChildFor: %v", err)
	}
	fake := fakeFor(pc.root)
	fake.fakeAgent.mu.Lock()
	fake.results["session/new"] = map[string]any{"sessionId": "client-1"}
	fake.fakeAgent.mu.Unlock()
	clientID, err = pc.reg.New(ctx, AgentPath(pc.root), "")
	if err != nil {
		t.Fatalf("session/new: %v", err)
	}
	if !pc.reg.attachViewer(clientID) {
		t.Fatalf("attachViewer(%s) = false", clientID)
	}

	group := groupOfRoot(t, f.SessionIndex(ctx, ""), root)
	for _, id := range []string{clientID, "closed-1"} {
		if got := rowOfSession(t, group, id).ExternalAgent; got != "Claude Code" {
			t.Fatalf("row %s names %q, want %q", id, got, "Claude Code")
		}
	}
}

func TestTheWebGuardCoversExternalAgents(t *testing.T) {
	s := newWebListener(t)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/external-agents", `{"agents":{}}`},
		{http.MethodPut, "/api/external-agents/projects", `{"root":"/srv/app","allowed":true}`},
		{http.MethodDelete, "/api/external-agents/claude/secrets/ANTHROPIC_API_KEY", ""},
	} {
		headers := map[string]string{"Sec-Fetch-Site": "cross-site"}
		if tc.body != "" {
			headers["Content-Type"] = "application/json"
		}
		rec := webRequest(t, s, tc.method, tc.path, tc.body, "studio.example.com", headers)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), crossSiteRefused) {
			t.Fatalf("%s %s from another site = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

// registryListing is config/agent_registry's answer: one installable entry, a
// skipped one, and the install this process most recently ran.
func registryListing() map[string]any {
	return map[string]any{
		"source":    "https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json",
		"fetchedAt": 1767225600000,
		"platform":  "linux-x86_64",
		"agents": []map[string]any{{
			"id": "goose", "name": "goose", "version": "1.2.3",
			"description": "an agent that runs", "authors": []string{"Block"},
			"repository": "https://github.com/block/goose",
			"license":    "Apache-2.0", "licenseUrl": "https://example.test/apache",
			"state":    "installable",
			"archive":  "https://example.test/goose-1.2.3.tar.gz",
			"sha256":   strings.Repeat("ab", 32),
			"command":  "",
			"previous": "",
			"agent":    "",
		}},
		"skipped": 2,
		"install": map[string]any{
			"id": "goose", "version": "1.2.3", "state": "downloading",
			"received": 1024, "total": 4096,
		},
	}
}

// installBody is POST …/registry/install's body: the one thing a person
// confirmed.
func installBody() map[string]any {
	return map[string]any{
		"id": "goose", "version": "1.2.3",
		"archive": "https://example.test/goose-1.2.3.tar.gz",
		"sha256":  strings.Repeat("ab", 32),
	}
}

// TestRegistryRoutesPassThrough: every registry route forwards its body to the
// method it names and answers that method's answer unchanged, so the browser
// reads one contract and the child owns the rules.
func TestRegistryRoutesPassThrough(t *testing.T) {
	s, _, agent := libraryServer(t)
	agent.results["config/agent_registry"] = registryListing()
	agent.results["config/install_external_agent"] = map[string]any{
		"id": "goose", "version": "1.2.3", "state": "downloading",
		"received": 1024, "total": 4096,
	}
	agent.results["config/agent_install"] = map[string]any{
		"id": "goose", "version": "1.2.3", "state": "downloading",
		"received": 1024, "total": 4096, "agent": "goose",
	}
	agent.results["config/cancel_agent_install"] = map[string]any{}
	agent.results["config/rollback_external_agent"] = map[string]any{}

	// The list, as the cache has it: no fetch was asked for.
	rec := doReq(t, s, http.MethodGet, "/api/external-agents/registry", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	var list contract.AgentRegistry
	decodeBody(t, rec, &list)
	if list.Platform != "linux-x86_64" || list.FetchedAt != 1767225600000 || list.Skipped != 2 {
		t.Fatalf("list = %+v", list)
	}
	if len(list.Agents) != 1 {
		t.Fatalf("agents = %+v", list.Agents)
	}
	goose := list.Agents[0]
	if goose.ID != "goose" || goose.Version != "1.2.3" || goose.State != contract.RegistryState("installable") {
		t.Fatalf("agent = %+v", goose)
	}
	if goose.SHA256 != strings.Repeat("ab", 32) || goose.LicenseURL != "https://example.test/apache" ||
		len(goose.Authors) != 1 || goose.Repository != "https://github.com/block/goose" {
		t.Fatalf("agent = %+v", goose)
	}
	if list.Install == nil || list.Install.State != "downloading" || list.Install.Total != 4096 {
		t.Fatalf("install = %+v", list.Install)
	}
	if sent := sentParams(t, agent, "config/agent_registry"); len(sent) != 1 || sent[0]["fetch"] != nil {
		t.Fatalf("the list asked for a fetch: %v", sent)
	}

	// A fetch is the same method, told to go and get one.
	rec = doReq(t, s, http.MethodPost, "/api/external-agents/registry/fetch", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("fetch: %d %s", rec.Code, rec.Body.String())
	}
	decodeBody(t, rec, &list)
	if sent := sentParams(t, agent, "config/agent_registry"); len(sent) != 2 || sent[1]["fetch"] != true {
		t.Fatalf("fetch params = %v", sent)
	}

	// One confirmed entry, forwarded as it was sent.
	rec = doReq(t, s, http.MethodPost, "/api/external-agents/registry/install", installBody(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rec.Code, rec.Body.String())
	}
	var install contract.AgentInstall
	decodeBody(t, rec, &install)
	if install.ID != "goose" || install.State != "downloading" || install.Received != 1024 {
		t.Fatalf("install answer = %+v", install)
	}
	sent := sentParams(t, agent, "config/install_external_agent")
	if len(sent) != 1 {
		t.Fatalf("install sent %d times", len(sent))
	}
	for key, want := range installBody() {
		if sent[0][key] != want {
			t.Fatalf("install params = %v, want %s %v", sent[0], key, want)
		}
	}

	// The install as the child follows it, which may be null.
	rec = doReq(t, s, http.MethodGet, "/api/external-agents/registry/install", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("install status: %d %s", rec.Code, rec.Body.String())
	}
	decodeBody(t, rec, &install)
	if install.Agent != "goose" || install.Total != 4096 {
		t.Fatalf("install status = %+v", install)
	}

	rec = doReq(t, s, http.MethodDelete, "/api/external-agents/registry/install", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel: %d %s", rec.Code, rec.Body.String())
	}
	if sent := sentParams(t, agent, "config/cancel_agent_install"); len(sent) != 1 {
		t.Fatalf("cancel sent %d times", len(sent))
	}

	rec = doReq(t, s, http.MethodPost, "/api/external-agents/registry/rollback",
		map[string]any{"agent": "goose"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("rollback: %d %s", rec.Code, rec.Body.String())
	}
	if sent := sentParams(t, agent, "config/rollback_external_agent"); len(sent) != 1 || sent[0]["agent"] != "goose" {
		t.Fatalf("rollback params = %v", sent)
	}
}

// TestRegistryRefusalsAre409: the child names its two registry refusals by code
// in the error's data, and the bridge answers them as 409 with that code — the
// prose it carries is not what a client branches on.
func TestRegistryRefusalsAre409(t *testing.T) {
	s, _, agent := libraryServer(t)
	for _, tc := range []struct{ code, words string }{
		{codeRegistryChanged, "The registry changed since it was shown. Look again before installing."},
		{codeInstallRunning, "Another agent is being installed on this machine."},
	} {
		data, err := json.Marshal(map[string]string{"code": tc.code, "message": tc.words})
		if err != nil {
			t.Fatal(err)
		}
		agent.mu.Lock()
		agent.refusals = map[string]*childError{"config/install_external_agent": {
			Code: rpcInvalidParams, Message: tc.words, Data: data,
		}}
		agent.mu.Unlock()

		rec := doReq(t, s, http.MethodPost, "/api/external-agents/registry/install", installBody(), nil)
		var out struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		decodeBody(t, rec, &out)
		if rec.Code != http.StatusConflict || out.Code != tc.code || out.Error != tc.words {
			t.Fatalf("%s = %d %+v, want 409 %s", tc.code, rec.Code, out, tc.code)
		}
	}

	// A refusal with no code is the child's own invalid input, answered as
	// every other route answers one: the code, not the sentence, decides.
	agent.mu.Lock()
	agent.refusals = map[string]*childError{"config/install_external_agent": {
		Code: rpcInvalidParams, Message: "the archive is not https",
	}}
	agent.mu.Unlock()
	rec := doReq(t, s, http.MethodPost, "/api/external-agents/registry/install", installBody(), nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "the archive is not https") {
		t.Fatalf("an uncoded refusal = %d %s", rec.Code, rec.Body.String())
	}
}

// TestACrossSiteFetchIsRefused: every registry write is a state change another
// site's page could make through the browser, so the web guard refuses it. The
// fetch is the one that reaches the network, and it is covered like the rest.
func TestACrossSiteFetchIsRefused(t *testing.T) {
	s := newWebListener(t)
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/external-agents/registry/fetch", ""},
		{http.MethodPost, "/api/external-agents/registry/install", `{"id":"goose"}`},
		{http.MethodDelete, "/api/external-agents/registry/install", ""},
		{http.MethodPost, "/api/external-agents/registry/rollback", `{"agent":"goose"}`},
	} {
		headers := map[string]string{"Sec-Fetch-Site": "cross-site"}
		if tc.body != "" {
			headers["Content-Type"] = "application/json"
		}
		rec := webRequest(t, s, tc.method, tc.path, tc.body, "studio.example.com", headers)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), crossSiteRefused) {
			t.Fatalf("%s %s from another site = %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

// TestAnInstallIsAudited: an install is audited when the status route first
// sees it done — the entry, its version and the start of the checksum that was
// confirmed — and not when the child merely accepted it. The audit carries no
// whole checksum and no archive address.
func TestAnInstallIsAudited(t *testing.T) {
	s, f, agent := libraryServer(t)
	sum := strings.Repeat("ab", 32)
	agent.results["config/install_external_agent"] = map[string]any{
		"id": "goose", "version": "1.2.3", "state": "downloading",
		"received": 1024, "total": 4096,
	}
	agent.results["config/rollback_external_agent"] = map[string]any{}

	rec := doReq(t, s, http.MethodPost, "/api/external-agents/registry/install", installBody(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rec.Code, rec.Body.String())
	}
	if e := findEvent(auditTail(t, f), AuditExternalAgentInstalled); e != nil {
		t.Fatalf("an install still running was audited: %+v", e)
	}

	// The status route is what sees it done, and the audit is written then.
	agent.results["config/agent_install"] = map[string]any{
		"id": "goose", "version": "1.2.3", "state": "done",
		"received": 4096, "total": 4096, "agent": "goose",
	}
	rec = doReq(t, s, http.MethodGet, "/api/external-agents/registry/install", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("install status: %d %s", rec.Code, rec.Body.String())
	}
	events := auditTail(t, f)
	e := findEvent(events, AuditExternalAgentInstalled)
	if e == nil {
		t.Fatal("the finished install was not audited")
	}
	if want := "goose 1.2.3 " + sum[:12]; e.Detail != want {
		t.Fatalf("install audit = %q, want %q", e.Detail, want)
	}
	// It is audited once, not on every later read of the status.
	doReq(t, s, http.MethodGet, "/api/external-agents/registry/install", nil, nil)
	audits := 0
	for _, event := range auditTail(t, f) {
		if event.Event == AuditExternalAgentInstalled {
			audits++
		}
	}
	if audits != 1 {
		t.Fatalf("the install was audited %d times, want once", audits)
	}

	rec = doReq(t, s, http.MethodPost, "/api/external-agents/registry/rollback",
		map[string]any{"agent": "goose"}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("rollback: %d %s", rec.Code, rec.Body.String())
	}
	events = auditTail(t, f)
	if e := findEvent(events, AuditExternalAgentRolledBack); e == nil || e.Detail != "goose" {
		t.Fatalf("rollback audit = %+v", e)
	}

	raw, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), sum) {
		t.Fatalf("the whole checksum reached the audit log: %s", raw)
	}
	for _, forbidden := range []string{"goose-1.2.3.tar.gz", "example.test"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("%q reached the audit log: %s", forbidden, raw)
		}
	}
}

// TestAFailedInstallIsNotAudited: an install that fails, or is cancelled, never
// becomes the installed agent the audit names — and a later done report for the
// same entry is not it either, because the record went with the failure.
func TestAFailedInstallIsNotAudited(t *testing.T) {
	s, f, agent := libraryServer(t)
	agent.results["config/install_external_agent"] = map[string]any{
		"id": "goose", "version": "1.2.3", "state": "downloading",
		"received": 1024, "total": 4096,
	}
	agent.results["config/agent_install"] = map[string]any{
		"id": "goose", "version": "1.2.3", "state": "failed",
		"received": 1024, "total": 4096, "error": "the download was cut off",
	}

	rec := doReq(t, s, http.MethodPost, "/api/external-agents/registry/install", installBody(), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("install: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(t, s, http.MethodGet, "/api/external-agents/registry/install", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("install status: %d %s", rec.Code, rec.Body.String())
	}
	if e := findEvent(auditTail(t, f), AuditExternalAgentInstalled); e != nil {
		t.Fatalf("a failed install was audited as installed: %+v", e)
	}

	agent.results["config/agent_install"] = map[string]any{
		"id": "goose", "version": "1.2.3", "state": "done",
		"received": 4096, "total": 4096, "agent": "goose",
	}
	doReq(t, s, http.MethodGet, "/api/external-agents/registry/install", nil, nil)
	if e := findEvent(auditTail(t, f), AuditExternalAgentInstalled); e != nil {
		t.Fatalf("the failed install's record survived and was audited: %+v", e)
	}
}

// TestASpawnPassesAgentOptions: a start on an external agent carries its
// options to session/new, and a replay with another choice is a different
// request.
func TestASpawnPassesAgentOptions(t *testing.T) {
	f, s, root, _, agentFor := spawnAgentEnv(t, externalAgentsAnswer(true,
		map[string]any{"claude": claudeEntry()}))

	code, id := postSpawn(t, s, map[string]any{
		"project": root, "agent": "claude", "prompt": "go",
		"requestId": "req-options-1", "agentOptions": map[string]string{"model": "sonnet"},
	})
	if code != http.StatusCreated || id == "" {
		t.Fatalf("spawn with options = %d %q", code, id)
	}
	sent := sentParams(t, agentFor(id), "session/new")
	if len(sent) != 1 {
		t.Fatalf("session/new = %v, want one call", sent)
	}
	opts, ok := sent[0]["externalAgentOptions"].(map[string]any)
	if !ok || opts["model"] != "sonnet" {
		t.Fatalf("session/new externalAgentOptions = %v, want model sonnet", sent[0]["externalAgentOptions"])
	}

	// The same request resolves to the same agent.
	code, replay := postSpawn(t, s, map[string]any{
		"project": root, "agent": "claude", "prompt": "go",
		"requestId": "req-options-1", "agentOptions": map[string]string{"model": "sonnet"},
	})
	if code != http.StatusCreated || replay != id {
		t.Fatalf("replay = %d %q, want the first agent %q", code, replay, id)
	}
	// Another choice under the same id is a different request.
	code, msg, conflict := spawnRefusal(t, s, map[string]any{
		"project": root, "agent": "claude", "prompt": "go",
		"requestId": "req-options-1", "agentOptions": map[string]string{"model": "opus"},
	})
	if code != http.StatusConflict || conflict != "spawn_request_conflict" {
		t.Fatalf("changed options replay = %d %q %q", code, msg, conflict)
	}
	if got := len(agentsOf(f, root)); got != 1 {
		t.Fatalf("%d agents exist, want one", got)
	}
}

// TestAgentOptionsOnMarshalStartRefused: options name an external agent's
// choice; a start on Marshal's own agent has none.
func TestAgentOptionsOnMarshalStartRefused(t *testing.T) {
	_, s, root, _, _ := spawnAgentEnv(t, externalAgentsAnswer(true,
		map[string]any{"claude": claudeEntry()}))
	for _, agent := range []string{"", contract.MarshalAgent} {
		code, msg, _ := spawnRefusal(t, s, map[string]any{
			"project": root, "agent": agent, "prompt": "go",
			"agentOptions": map[string]string{"model": "sonnet"},
		})
		if code != http.StatusBadRequest || !strings.Contains(msg, "external agent") {
			t.Fatalf("agent %q with options = %d %q, want 400", agent, code, msg)
		}
	}
}

// personalAgentsAnswer is the external agents answer for a host with
// Antigravity detected as personal and Claude Agent as open.
func personalAgentsAnswer() map[string]any {
	return map[string]any{
		"agents": map[string]any{
			"claude": map[string]any{"command": "claude-agent-acp", "title": "Claude Agent", "personal": false},
		},
		"detected": []map[string]any{
			{"id": "antigravity", "title": "Antigravity", "command": "agy", "personal": true, "installed": true},
			{"id": "codex", "title": "Codex", "command": "codex-acp", "personal": false, "installed": true},
		},
		"projects": []any{},
		"keyStore": "keychain",
	}
}

func TestAddingAPersonalAgentLimitsItToWhoAddedIt(t *testing.T) {
	s, _, agent := libraryServer(t)
	s.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Auth-User"})
	agent.results["config/external_agents"] = personalAgentsAnswer()

	rec := doReq(t, s, http.MethodPut, "/api/external-agents", map[string]any{
		"agents": map[string]any{
			"antigravity": map[string]any{"label": "Antigravity", "command": "agy"},
		},
		"owners": map[string]any{"antigravity": "mallory@example.com"},
	}, map[string]string{"X-Auth-User": "sam@example.com"})
	if rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	sent := sentParams(t, agent, "config/set_external_agents")
	if len(sent) != 1 {
		t.Fatalf("set_external_agents sent %d times", len(sent))
	}
	owners, _ := sent[0]["owners"].(map[string]any)
	if owners["antigravity"] != "sam@example.com" {
		t.Errorf("owners = %v, want antigravity owned by sam@example.com (not the client's value)", sent[0]["owners"])
	}
}

func TestAddingItWithNobodyKnownHasNoLimit(t *testing.T) {
	s, _, agent := libraryServer(t)
	s.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Auth-User"})
	agent.results["config/external_agents"] = personalAgentsAnswer()

	rec := doReq(t, s, http.MethodPut, "/api/external-agents", map[string]any{
		"agents": map[string]any{
			"antigravity": map[string]any{"label": "Antigravity", "command": "agy"},
		},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	sent := sentParams(t, agent, "config/set_external_agents")
	if len(sent) != 1 {
		t.Fatalf("set_external_agents sent %d times", len(sent))
	}
	if _, ok := sent[0]["owners"]; ok {
		t.Errorf("owners = %v, want none when nobody is known", sent[0]["owners"])
	}
}

func TestClaudeAgentIsStillOpen(t *testing.T) {
	s, _, agent := libraryServer(t)
	s.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Auth-User"})
	agent.results["config/external_agents"] = personalAgentsAnswer()

	rec := doReq(t, s, http.MethodPut, "/api/external-agents", map[string]any{
		"agents": map[string]any{
			"claude": map[string]any{"label": "Claude", "command": "claude-agent-acp"},
		},
	}, map[string]string{"X-Auth-User": "sam@example.com"})
	if rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	sent := sentParams(t, agent, "config/set_external_agents")
	if len(sent) != 1 {
		t.Fatalf("set_external_agents sent %d times", len(sent))
	}
	if _, ok := sent[0]["owners"]; ok {
		t.Errorf("owners = %v, want Claude Agent to stay open", sent[0]["owners"])
	}
}

// TestChangingAnEntryToAPersonalAgentLimitsIt: an existing entry whose command
// becomes agy is limited to the person who asked, while an entry already
// personal keeps the ownership its owner set (including a limit turned off).
func TestChangingAnEntryToAPersonalAgentLimitsIt(t *testing.T) {
	s, _, agent := libraryServer(t)
	s.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Auth-User"})
	answer := personalAgentsAnswer()
	answer["agents"].(map[string]any)["mine"] = map[string]any{
		"command": "codex-acp", "title": "Mine", "personal": false,
	}
	answer["agents"].(map[string]any)["already"] = map[string]any{
		"command": "agy", "title": "Antigravity", "personal": true,
		"person": "sam@example.com", "ownerOnly": false,
	}
	agent.results["config/external_agents"] = answer

	rec := doReq(t, s, http.MethodPut, "/api/external-agents", map[string]any{
		"agents": map[string]any{
			"mine":    map[string]any{"label": "Mine", "command": "agy"},
			"already": map[string]any{"label": "Antigravity", "command": "agy", "args": []string{"acp", "--verbose"}},
		},
	}, map[string]string{"X-Auth-User": "sam@example.com"})
	if rec.Code != http.StatusOK {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	sent := sentParams(t, agent, "config/set_external_agents")
	if len(sent) != 1 {
		t.Fatalf("set_external_agents sent %d times", len(sent))
	}
	owners, _ := sent[0]["owners"].(map[string]any)
	if owners["mine"] != "sam@example.com" {
		t.Errorf("owners = %v, want mine owned by sam@example.com", sent[0]["owners"])
	}
	if _, ok := owners["already"]; ok {
		t.Errorf("owners = %v, want an entry already personal left as it was", sent[0]["owners"])
	}
}

// TestAddingAPersonalAgentRefusesAnUnreadableList: when the current entries
// cannot be read the write fails instead of adding a personal entry unowned.
func TestAddingAPersonalAgentRefusesAnUnreadableList(t *testing.T) {
	s, _, agent := libraryServer(t)
	s.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Auth-User"})
	agent.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "config/external_agents" {
			return nil, &rpcError{Code: -32603, Message: "coordinator down"}, true
		}
		return nil, nil, false
	}

	rec := doReq(t, s, http.MethodPut, "/api/external-agents", map[string]any{
		"agents": map[string]any{
			"antigravity": map[string]any{"label": "Antigravity", "command": "agy"},
		},
	}, map[string]string{"X-Auth-User": "sam@example.com"})
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("put = %d %s, want 503", rec.Code, rec.Body.String())
	}
	if n := len(agent.calls("config/set_external_agents")); n != 0 {
		t.Fatalf("set_external_agents sent %d times, want the write refused", n)
	}
}
