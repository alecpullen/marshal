package app

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/extagent/extagenttest"
	"marshal/internal/interaction"
	"marshal/internal/preferences"
)

// socketCallTool calls one tool on the tool server without touching *testing.T,
// so a call can run on its own goroutine while the test answers its approval.
func socketCallTool(path, name string, args map[string]any) error {
	conn, err := net.Dial("unix", path)
	if err != nil {
		return err
	}
	defer conn.Close()
	r := bufio.NewReader(conn)
	write := func(message map[string]any) error {
		line, err := json.Marshal(message)
		if err != nil {
			return err
		}
		_, err = conn.Write(append(line, '\n'))
		return err
	}
	if err := write(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": "2024-11-05"}}); err != nil {
		return err
	}
	if _, err := r.ReadBytes('\n'); err != nil {
		return err
	}
	if err := write(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args}}); err != nil {
		return err
	}
	answer, err := r.ReadBytes('\n')
	if err != nil {
		return err
	}
	var out struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(answer, &out); err != nil {
		return err
	}
	if out.Error != nil {
		return errors.New(out.Error.Message)
	}
	if out.Result.IsError {
		text := ""
		if len(out.Result.Content) > 0 {
			text = out.Result.Content[0].Text
		}
		return errors.New(text)
	}
	return nil
}

// externalToolsNoProviderConfig is the proved Claude adapter with no model
// provider configured: the build has no runner, yet the external agent runs.
const externalToolsNoProviderConfig = `
[external_agents.claude]
label = "Claude Code"
command = "claude-agent-acp"
`

// externalFactoryNames are the thirteen factory tools an external session is
// given, as the daemon lists them.
var externalFactoryNames = []string{
	"factory_projects", "factory_defaults", "factory_list", "factory_get",
	"factory_status", "factory_health", "factory_queue", "factory_activity",
	"factory_transcript", "factory_timeline", "factory_create_draft",
	"factory_submit_plans", "factory_update_draft",
}

var externalProjectTools = []string{"project_history", "project_history_read", "project_lessons"}

func writeHomeConfig(t *testing.T, home, body string) {
	t.Helper()
	path := config.UserConfigPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create config dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write user config: %v", err)
	}
}

// externalToolsFixture is one runtime on the scripted agent, its daemon stub,
// and the tool server it serves.
type externalToolsFixture struct {
	t      *testing.T
	daemon *studioAttachFixture
	rt     *Runtime
	agent  *extagenttest.Agent
	dial   *recordedDial
}

func newExternalToolsFixture(t *testing.T, body string, daemonTools []string, mode string) *externalToolsFixture {
	t.Helper()
	d := newStudioAttachFixture(t, mode)
	d.mu.Lock()
	d.tools = daemonTools
	d.mu.Unlock()
	d.serve(0)
	writeHomeConfig(t, d.home, body)
	work := t.TempDir()
	agent := &extagenttest.Agent{Version: "0.119.2"}
	dial := newRecordedDial(agent)
	rt, err := StartRuntime(context.Background(),
		WithWorkingDir(work),
		WithHomeDir(d.home),
		WithExternalAgentDial(dial.Dial),
		WithExternalAgent("claude"),
		trustedProject(t, work),
	)
	if err != nil {
		t.Fatalf("StartRuntime: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	// The agent lists the server's tools while its session is being made,
	// which is what satisfies the engine's short wait for it.
	agent.OnSession = func(method string, _ json.RawMessage) error {
		c := openMCPClient(t, rt.externalTools.srv.Path())
		defer c.close()
		c.listTools(t)
		return nil
	}
	return &externalToolsFixture{t: t, daemon: d, rt: rt, agent: agent, dial: dial}
}

func (fx *externalToolsFixture) socket(t *testing.T) *mcpClient {
	t.Helper()
	if fx.rt.externalTools == nil || fx.rt.externalTools.srv == nil {
		t.Fatal("the tool server is not running")
	}
	return openMCPClient(t, fx.rt.externalTools.srv.Path())
}

func (fx *externalToolsFixture) list(t *testing.T) []string {
	t.Helper()
	c := fx.socket(t)
	defer c.close()
	names := c.listTools(t)
	sort.Strings(names)
	return names
}

func (fx *externalToolsFixture) call(t *testing.T, name string, args map[string]any) (string, bool) {
	t.Helper()
	c := fx.socket(t)
	defer c.close()
	c.call(t, "initialize", map[string]any{"protocolVersion": "2024-11-05"})
	return c.callToolResult(t, name, args)
}

// callToolResult calls one tool and answers its text and whether it was an
// error, instead of failing the test on a refusal.
func (c *mcpClient) callToolResult(t *testing.T, name string, args map[string]any) (string, bool) {
	t.Helper()
	result := c.call(t, "tools/call", map[string]any{"name": name, "arguments": args})
	var text string
	if content, _ := result["content"].([]any); len(content) > 0 {
		block, _ := content[0].(map[string]any)
		text, _ = block["text"].(string)
	}
	isErr, _ := result["isError"].(bool)
	return text, isErr
}

func TestExternalToolsAreExact(t *testing.T) {
	daemonTools := append([]string{}, externalFactoryNames...)
	daemonTools = append(daemonTools, "spawn", "factory_discard", "mystery_tool")
	fx := newExternalToolsFixture(t, threadAgentConfig, daemonTools, studioFixtureConnected)
	if sentence := fx.rt.externalTools.prepare(context.Background()); sentence != "" {
		t.Fatalf("prepare said %q, want the tools ready", sentence)
	}
	listed := fx.list(t)
	want := append(append([]string{}, externalFactoryNames...), externalProjectTools...)
	sort.Strings(want)
	if len(listed) != len(want) {
		t.Fatalf("tools/list offered %v, want exactly %v", listed, want)
	}
	for i := range want {
		if listed[i] != want[i] {
			t.Fatalf("tools/list offered %v, want exactly %v", listed, want)
		}
	}
}

func TestExternalToolsWithoutAProvider(t *testing.T) {
	fx := newExternalToolsFixture(t, externalToolsNoProviderConfig, externalFactoryNames, studioFixtureConnected)
	if sentence := fx.rt.externalTools.prepare(context.Background()); sentence != "" {
		t.Fatalf("prepare said %q, want the tools ready", sentence)
	}
	listed := fx.list(t)
	seen := map[string]bool{}
	for _, name := range listed {
		seen[name] = true
	}
	if !seen["project_lessons"] || !seen["factory_projects"] {
		t.Fatalf("tools/list = %v, want the project and factory tools", listed)
	}
	text, isErr := fx.call(t, "project_lessons", map[string]any{})
	if isErr {
		t.Fatalf("project_lessons failed: %s", text)
	}
	if !strings.Contains(text, "Nothing is saved yet.") {
		t.Fatalf("project_lessons = %q, want nothing saved", text)
	}
	text, isErr = fx.call(t, "factory_projects", map[string]any{})
	if isErr {
		t.Fatalf("factory_projects failed: %s", text)
	}
}

func TestExternalToolsHistory(t *testing.T) {
	fx := newExternalToolsFixture(t, threadAgentConfig, externalFactoryNames, studioFixtureConnected)
	database, ok := fx.rt.DB.(*db.DB)
	if !ok {
		t.Fatal("the runtime holds no database")
	}
	now := time.Now().UTC()
	if err := database.CreateSession("earlier", fx.rt.ProjectID, "earlier", now); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := database.SaveMessage("earlier", "user", "we chose the zebra decision for the parser", "plain", now, "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage: %v", err)
	}
	otherProject, err := database.GetOrCreateProject("/other-project", "other-project")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	if err := database.CreateSession("elsewhere", otherProject, "elsewhere", now); err != nil {
		t.Fatalf("CreateSession other: %v", err)
	}
	if _, err := database.SaveMessage("elsewhere", "user", "the other project zebra decision", "plain", now, "", 0, false, 0); err != nil {
		t.Fatalf("SaveMessage other: %v", err)
	}

	text, isErr := fx.call(t, "project_history", map[string]any{"query": "zebra decision"})
	if isErr {
		t.Fatalf("project_history failed: %s", text)
	}
	var found struct {
		Hits []struct {
			Ref json.RawMessage `json:"ref"`
		} `json:"hits"`
		Total int `json:"total"`
	}
	if err := json.Unmarshal([]byte(text), &found); err != nil {
		t.Fatalf("decode project_history: %v (%s)", err, text)
	}
	if found.Total == 0 || len(found.Hits) == 0 {
		t.Fatalf("project_history found nothing: %s", text)
	}
	opened, isErr := fx.call(t, "project_history_read", map[string]any{"ref": found.Hits[0].Ref})
	if isErr {
		t.Fatalf("project_history_read failed: %s", opened)
	}
	if !strings.Contains(opened, "zebra decision") {
		t.Fatalf("project_history_read = %q, want the earlier turn", opened)
	}

	// Another project's conversation is not this project's history.
	text, isErr = fx.call(t, "project_history", map[string]any{"query": "other project zebra decision"})
	if isErr {
		t.Fatalf("project_history for another project failed: %s", text)
	}
	var none struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal([]byte(text), &none); err != nil {
		t.Fatalf("decode project_history: %v (%s)", err, text)
	}
	if none.Total != 0 {
		t.Fatalf("project_history found another project's turn: %s", text)
	}

	// A ref into another project is refused.
	foreignRef := map[string]any{
		"sessionId": "elsewhere",
		"turnSeq":   1,
		"role":      "user",
		"createdAt": now.Format(time.RFC3339),
	}
	text, isErr = fx.call(t, "project_history_read", map[string]any{"ref": foreignRef})
	if !isErr {
		t.Fatalf("project_history_read of another project's ref = %q, want a refusal", text)
	}
}

func TestExternalToolsLessons(t *testing.T) {
	fx := newExternalToolsFixture(t, threadAgentConfig, externalFactoryNames, studioFixtureConnected)
	database, ok := fx.rt.DB.(*db.DB)
	if !ok {
		t.Fatal("the runtime holds no database")
	}
	now := time.Now().UTC()
	if err := database.SaveMemory(fx.rt.ProjectID, "fact", "The parser is generated from the grammar", "", now); err != nil {
		t.Fatalf("SaveMemory: %v", err)
	}
	// A tentative memory is not shown.
	if err := database.SaveMemory(fx.rt.ProjectID, "fact", "A tentative guess about the build", "", now.Add(time.Second)); err != nil {
		t.Fatalf("SaveMemory tentative: %v", err)
	}
	saved, err := database.GetMemories(fx.rt.ProjectID)
	if err != nil || len(saved) != 2 {
		t.Fatalf("GetMemories = (%v, %v), want two", saved, err)
	}
	confirmedID, tentativeID := saved[0].ID, saved[1].ID
	if err := database.SetMemoryConfidence(confirmedID, db.MemoryConfidenceConfirmed, now); err != nil {
		t.Fatalf("SetMemoryConfidence: %v", err)
	}

	ledger := &stubAppPreferenceLedger{records: []preferences.Record{
		{ID: "a1", State: preferences.StateActive, Text: "Prefer terse answers"},
	}}
	fx.rt.mu.Lock()
	fx.rt.preferencesLedger = ledger
	fx.rt.mu.Unlock()

	text, isErr := fx.call(t, "project_lessons", map[string]any{})
	if isErr {
		t.Fatalf("project_lessons failed: %s", text)
	}
	if !strings.Contains(text, "What people have asked for:\n- Prefer terse answers") {
		t.Fatalf("project_lessons = %q, want the preference part", text)
	}
	if !strings.Contains(text, "About this project:\n- The parser is generated from the grammar") {
		t.Fatalf("project_lessons = %q, want the memory part", text)
	}
	if strings.Contains(text, "tentative guess") {
		t.Fatalf("project_lessons showed a tentative memory: %q", text)
	}

	// One part only.
	ledger.records = nil
	text, isErr = fx.call(t, "project_lessons", map[string]any{})
	if isErr {
		t.Fatalf("project_lessons failed: %s", text)
	}
	if strings.Contains(text, "What people have asked for:") || !strings.Contains(text, "About this project:") {
		t.Fatalf("project_lessons = %q, want only the project part", text)
	}

	// Nothing saved.
	if err := database.DeleteMemory(confirmedID); err != nil {
		t.Fatalf("DeleteMemory: %v", err)
	}
	if err := database.DeleteMemory(tentativeID); err != nil {
		t.Fatalf("DeleteMemory: %v", err)
	}
	text, isErr = fx.call(t, "project_lessons", map[string]any{})
	if isErr {
		t.Fatalf("project_lessons failed: %s", text)
	}
	if text != "Nothing is saved yet." {
		t.Fatalf("project_lessons = %q, want nothing saved", text)
	}

	// The ledger cannot be read: the other part is still answered.
	if err := database.SaveMemory(fx.rt.ProjectID, "fact", "The parser is generated from the grammar", "", now); err != nil {
		t.Fatalf("SaveMemory: %v", err)
	}
	again, err := database.GetMemories(fx.rt.ProjectID)
	if err != nil || len(again) != 1 {
		t.Fatalf("GetMemories = (%v, %v), want one", again, err)
	}
	if err := database.SetMemoryConfidence(again[0].ID, db.MemoryConfidenceConfirmed, now); err != nil {
		t.Fatalf("SetMemoryConfidence: %v", err)
	}
	ledger.err = context.DeadlineExceeded
	text, isErr = fx.call(t, "project_lessons", map[string]any{})
	if isErr {
		t.Fatalf("project_lessons failed: %s", text)
	}
	if !strings.Contains(text, "About this project:") || !strings.Contains(text, "Some lessons could not be read.") {
		t.Fatalf("project_lessons = %q, want the memory part and the unreadable note", text)
	}
}

func awaitSessionApproval(t *testing.T, state *session.State) *session.PendingToolCall {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if pending := state.PendingApproval(); pending != nil {
			return pending
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("no approval card appeared")
	return nil
}

func TestExternalToolsAskBeforeADraft(t *testing.T) {
	fx := newExternalToolsFixture(t, threadAgentConfig, externalFactoryNames, studioFixtureConnected)
	if sentence := fx.rt.externalTools.prepare(context.Background()); sentence != "" {
		t.Fatalf("prepare said %q", sentence)
	}
	args := map[string]any{"projectId": "p", "requestId": "r", "title": "Add the thing", "plan": "p", "spec": "s", "config": map[string]any{}}
	dryArgs := map[string]any{"projectId": "p", "requestId": "r2", "title": "Dry", "plan": "p", "spec": "s", "config": map[string]any{}, "dryRun": true}

	var editCreate, editDry, askCreate, askDry error
	atAsk := make(chan struct{})
	switchToAsk := make(chan struct{})
	fx.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		path := fx.rt.externalTools.srv.Path()
		// In Edit nothing reaches the daemon before the answer.
		editCreate = socketCallTool(path, "factory_create_draft", args)
		// A dry run reaches the daemon without a card.
		editDry = socketCallTool(path, "factory_create_draft", dryArgs)
		close(atAsk)
		<-switchToAsk
		// In Ask nothing reaches the daemon at all.
		askCreate = socketCallTool(path, "factory_create_draft", args)
		askDry = socketCallTool(path, "factory_create_draft", dryArgs)
		return "end_turn", nil
	}
	turnDone := make(chan error, 1)
	go func() { turnDone <- runTurn(t, fx.rt, "go") }()

	pending := awaitSessionApproval(t, fx.rt.State)
	if got := fx.daemon.callCount(); got != 0 {
		t.Fatalf("%d factory calls reached the daemon before the answer", got)
	}
	pending.Respond(session.UserApprovalDecision{Approved: true})

	<-atAsk
	if editCreate != nil {
		t.Fatalf("create after approval failed: %v", editCreate)
	}
	if editDry != nil {
		t.Fatalf("a dry run was refused in Edit: %v", editDry)
	}
	if got := fx.daemon.callCount(); got != 2 {
		t.Fatalf("%d factory calls reached the daemon in Edit, want 2", got)
	}

	ask := interaction.ModeAsk
	if _, err := fx.rt.State.ApplyInteraction(interaction.Patch{Mode: &ask}); err != nil {
		t.Fatalf("set Ask: %v", err)
	}
	close(switchToAsk)
	select {
	case err := <-turnDone:
		if err != nil {
			t.Fatalf("turn: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the turn did not finish")
	}
	if askCreate == nil {
		t.Fatal("create in Ask succeeded")
	}
	if askDry != nil {
		t.Fatalf("a dry run was refused in Ask: %v", askDry)
	}
	if got := fx.daemon.callCount(); got != 3 {
		t.Fatalf("%d factory calls reached the daemon after Ask, want 3", got)
	}
}

func TestExternalToolsWithoutADaemon(t *testing.T) {
	// A home with no daemon listening at all.
	home := externalHomeWith(t, threadAgentConfig)
	work := t.TempDir()
	agent := &extagenttest.Agent{Version: "0.119.2"}
	dial := newRecordedDial(agent)
	agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}
	rt, err := StartRuntime(context.Background(),
		WithWorkingDir(work),
		WithHomeDir(home),
		WithExternalAgentDial(dial.Dial),
		WithExternalAgent("claude"),
		trustedProject(t, work),
	)
	if err != nil {
		t.Fatalf("StartRuntime: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close(context.Background()) })

	sentence := rt.externalTools.prepare(context.Background())
	if !strings.Contains(sentence, "Marshal's factory tools are not available:") {
		t.Fatalf("prepare = %q, want the unavailable sentence", sentence)
	}
	// The three project tools still work.
	c := openMCPClient(t, rt.externalTools.srv.Path())
	defer c.close()
	c.call(t, "initialize", map[string]any{"protocolVersion": "2024-11-05"})
	names := c.listTools(t)
	if len(names) != len(externalProjectTools) {
		t.Fatalf("tools/list without a daemon = %v, want the three project tools", names)
	}
	text, isErr := c.callToolResult(t, "project_lessons", map[string]any{})
	if isErr {
		t.Fatalf("project_lessons failed: %s", text)
	}

	// The notice is written once for the engine's process.
	if err := runTurn(t, rt, "hi"); err != nil {
		t.Fatalf("turn: %v", err)
	}
	notice := "Marshal's factory tools are not available:"
	count := 0
	for _, message := range rt.State.Messages() {
		if strings.Contains(message.Content, notice) {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("the unavailable notice appeared %d times, want 1", count)
	}
}

func TestExternalToolsKeepTheName(t *testing.T) {
	fx := newExternalToolsFixture(t, threadAgentConfig, externalFactoryNames, studioFixtureConnected)
	// Make the tool server's folder impossible to make.
	missing := filepath.Join(t.TempDir(), "missing")
	t.Setenv("TMPDIR", missing)
	// The fixture's server already started; a fresh runtime in an impossible
	// temp folder keeps the name.
	home := externalHomeWith(t, threadAgentConfig)
	work := t.TempDir()
	agent := &extagenttest.Agent{Version: "0.119.2"}
	agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}
	dial := newRecordedDial(agent)
	rt, err := StartRuntime(context.Background(),
		WithWorkingDir(work),
		WithHomeDir(home),
		WithExternalAgentDial(dial.Dial),
		WithExternalAgent("claude"),
		trustedProject(t, work),
	)
	if err != nil {
		t.Fatalf("StartRuntime: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	if err := runTurn(t, rt, "hi"); err != nil {
		t.Fatalf("turn: %v", err)
	}
	var found json.RawMessage
	for _, call := range agent.Calls() {
		if call.Method == "session/new" {
			found = call.Params
			break
		}
	}
	if len(found) == 0 {
		t.Fatal("session/new was never called")
	}
	var params struct {
		McpServers []map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(found, &params); err != nil {
		t.Fatalf("decode session/new params: %v", err)
	}
	if len(params.McpServers) != 1 || params.McpServers[0]["name"] != "marshal" {
		t.Fatalf("session/new mcpServers = %v, want Marshal's one server", params.McpServers)
	}
	_ = fx
}

func TestExternalToolsRefuseAnOlderDaemon(t *testing.T) {
	fx := newExternalToolsFixture(t, threadAgentConfig, externalFactoryNames, studioFixtureNoExternal)
	sentence := fx.rt.externalTools.prepare(context.Background())
	if !strings.Contains(sentence, "Marshal's factory tools are not available: unsupported.") {
		t.Fatalf("prepare = %q, want the older daemon refused", sentence)
	}
	listed := fx.list(t)
	for _, name := range listed {
		if strings.HasPrefix(name, "factory_") {
			t.Fatalf("an older daemon's factory tool %s was attached: %v", name, listed)
		}
	}
}

func TestExternalToolsFollowANewSession(t *testing.T) {
	fx := newExternalToolsFixture(t, threadAgentConfig, externalFactoryNames, studioFixtureConnected)
	if sentence := fx.rt.externalTools.prepare(context.Background()); sentence != "" {
		t.Fatalf("prepare said %q", sentence)
	}
	next, err := fx.rt.NewSession("second")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	args := map[string]any{"projectId": "p", "requestId": "r", "title": "Add the thing", "plan": "p", "spec": "s", "config": map[string]any{}}
	var createErr error
	fx.agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		createErr = socketCallTool(fx.rt.externalTools.srv.Path(), "factory_create_draft", args)
		return "end_turn", nil
	}
	turnDone := make(chan error, 1)
	go func() { turnDone <- runTurn(t, fx.rt, "go") }()
	pending := awaitSessionApproval(t, next)
	pending.Respond(session.UserApprovalDecision{Approved: true})
	select {
	case err := <-turnDone:
		if err != nil {
			t.Fatalf("turn: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the turn did not finish")
	}
	if createErr != nil {
		t.Fatalf("the create after the new session failed: %v", createErr)
	}
	if got := fx.daemon.callCount(); got != 1 {
		t.Fatalf("%d factory calls reached the daemon, want 1", got)
	}
}

func TestExternalThreadKeepsItsOwnTools(t *testing.T) {
	project := initGitRepo(t)
	home := externalHomeWith(t, threadAgentConfig)
	work := t.TempDir()
	agent := &extagenttest.Agent{Version: "0.119.2"}
	dial := newRecordedDial(agent)
	sock := &threadSocketVar{}
	var listed []string
	agent.OnSession = func(method string, _ json.RawMessage) error {
		c := sock.client(t)
		defer c.close()
		listed = c.listTools(t)
		return nil
	}
	agent.Turn = func(turn *extagenttest.Turn, text string) (string, error) {
		turn.Text("ok")
		return "end_turn", nil
	}
	rt := startExternal(t, home, work, dial,
		WithThreadRole(),
		WithAdditionalDirectories([]string{project}),
		WithExternalAgent("claude"),
		untrustedProject(),
	)
	sock.path = rt.toolServer.Path()
	allowThreadProject(t, rt, project)
	if rt.externalTools != nil {
		t.Fatal("a thread runtime built the ordinary session's tools")
	}
	if err := runTurn(t, rt, "plan it"); err != nil {
		t.Fatalf("turn: %v", err)
	}
	for _, name := range listed {
		if name == "project_history" || name == "project_lessons" || name == "factory_get" {
			t.Fatalf("a thread was offered the ordinary session's tool %s: %v", name, listed)
		}
	}
}

func TestExternalFallbackSocketIsPrivateAndUnique(t *testing.T) {
	// A server that did not start names a socket in the private folder it made,
	// not a shared fixed path.
	dir := t.TempDir()
	failed := &externalTools{dir: dir}
	if got, want := failed.socketPath(), filepath.Join(dir, "tools.sock"); got != want {
		t.Fatalf("socketPath = %q, want %q", got, want)
	}
	// When even that folder could not be made, the path is unique per call and
	// never the fixed shared one another local user could pre-create.
	first := (&externalTools{}).socketPath()
	second := (&externalTools{}).socketPath()
	if first == second {
		t.Fatalf("fallback socket path repeated: %q", first)
	}
	if first == filepath.Join(os.TempDir(), "marshal-tools", "tools.sock") {
		t.Fatalf("fallback socket path is the fixed shared one: %q", first)
	}
}
