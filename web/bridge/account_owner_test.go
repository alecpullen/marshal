package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

func ownerAgentEntry(title, person string, ownerOnly bool) map[string]any {
	return map[string]any{
		"command": "claude-agent-acp", "title": title,
		"person": person, "ownerOnly": ownerOnly, "plans": true,
	}
}

func ownerExternalAgents(agents map[string]any) map[string]any {
	return map[string]any{
		"agents": agents, "detected": []any{}, "projects": []any{}, "allowed": true, "keyStore": "keychain",
	}
}

// ownerSendFixture is a thread on claude@sam, limited to sam@example.com, with
// one promptable session and one fleet agent record on the same account.
type ownerSendFixture struct {
	*threadFixture
	thread  threadRecord
	session string
	agentID string
}

func newOwnerSendFixture(t *testing.T) *ownerSendFixture {
	t.Helper()
	fx := newOwnerThreadFixture(t)
	fx.ctl.results["config/external_agents"] = ownerExternalAgents(map[string]any{
		"claude":     ownerAgentEntry("Claude Agent", "sam@example.com", false),
		"claude@sam": ownerAgentEntry("Claude Agent (Sam)", "sam@example.com", true),
	})
	fx.srv.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Auth-User"})

	rec, created, err := fx.store().Create(contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Runner:    "claude@sam",
		Message:   contract.PromptRequest{RequestID: "req-1", Text: "start"},
	}, &contract.Actor{Kind: ActorPerson, Name: "bob"})
	if err != nil || !created {
		t.Fatalf("create thread = (%+v, %v, %v)", rec, created, err)
	}
	_, session, _ := deliverThread(t, fx, rec)

	agentID := "agent-owner-1"
	if err := fx.ws.PutAgent(Agent{
		ID: agentID, Project: fx.rootA, ExternalAgent: "claude@sam",
	}); err != nil {
		t.Fatalf("put agent: %v", err)
	}
	return &ownerSendFixture{threadFixture: fx, thread: rec, session: session, agentID: agentID}
}

// newOwnerThreadFixture is newThreadFixture whose project child advertises
// external agents, so a thread can run on an account.
func newOwnerThreadFixture(t *testing.T) *threadFixture {
	t.Helper()
	fx := newThreadFixture(t)
	fx.f.newProjectChild = func(root, socket string) (*Child, error) {
		fake := newFakeProjectChild(socket)
		fake.caps = map[string]any{"externalAgents": map[string]any{}}
		fx.mu.Lock()
		fx.children[filepath.Clean(root)] = fake
		fx.mu.Unlock()
		return &Child{Transport: fake, Dir: root}, nil
	}
	return fx
}

func (fx *ownerSendFixture) person(name string) map[string]string {
	return map[string]string{"X-Auth-User": name}
}

func (fx *ownerSendFixture) socketPrompt(t *testing.T, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	data, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(data)))
	req.Host = "localhost"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	fx.srv.SocketHandler().ServeHTTP(rec, req)
	return rec
}

func TestOnlyTheOwnerPromptsTheirAccount(t *testing.T) {
	fx := newOwnerSendFixture(t)
	path := "/api/sessions/" + fx.session + "/prompt"

	rec := doReq(t, fx.srv, http.MethodPost, path,
		map[string]string{"text": "hello", "requestId": "req-owner-1"}, fx.person("bob"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("another person's prompt = %d %s, want 403", rec.Code, rec.Body.String())
	}
	var refusal map[string]string
	decodeBody(t, rec, &refusal)
	if refusal["code"] != "account_owner" {
		t.Errorf("code = %q, want account_owner", refusal["code"])
	}
	if refusal["error"] != "Only sam@example.com can send messages on Claude Agent (Sam)." {
		t.Errorf("error = %q", refusal["error"])
	}

	rec = doReq(t, fx.srv, http.MethodPost, path,
		map[string]string{"text": "nobody", "requestId": "req-owner-4"}, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("unidentified prompt = %d %s, want 403", rec.Code, rec.Body.String())
	}

	fx2 := newOwnerSendFixture(t)
	rec = doReq(t, fx2.srv, http.MethodPost, "/api/sessions/"+fx2.session+"/prompt",
		map[string]string{"text": "hello", "requestId": "req-owner-2"}, fx2.person("sam@example.com"))
	if rec.Code != http.StatusAccepted && rec.Code != http.StatusOK {
		t.Fatalf("owner's prompt = %d %s, want accepted", rec.Code, rec.Body.String())
	}

	fx3 := newOwnerSendFixture(t)
	rec = fx3.socketPrompt(t, "/api/sessions/"+fx3.session+"/prompt",
		map[string]string{"text": "from the socket", "requestId": "req-owner-3"})
	if rec.Code != http.StatusAccepted && rec.Code != http.StatusOK {
		t.Fatalf("ActorOwner prompt = %d %s, want accepted", rec.Code, rec.Body.String())
	}
}

func TestOwnerIsMatchedWithoutCase(t *testing.T) {
	if !samePerson(&Actor{Kind: ActorPerson, Name: "Sam@Example.COM"}, "sam@example.com") {
		t.Fatal("samePerson did not match without case")
	}
	if samePerson(&Actor{Kind: ActorClient, Name: "sam@example.com"}, "sam@example.com") {
		t.Fatal("samePerson matched a caller that is not a person")
	}
	if samePerson(&Actor{Kind: ActorPerson, Name: "sam@example.com"}, "") {
		t.Fatal("samePerson matched an empty login")
	}

	fx := newOwnerSendFixture(t)
	rec := doReq(t, fx.srv, http.MethodPost, "/api/sessions/"+fx.session+"/prompt",
		map[string]string{"text": "hello", "requestId": "req-case"}, fx.person("SAM@EXAMPLE.COM"))
	if rec.Code != http.StatusAccepted && rec.Code != http.StatusOK {
		t.Fatalf("uppercase person's prompt = %d %s, want accepted", rec.Code, rec.Body.String())
	}
}

func TestEverySendRouteAsksTheOwner(t *testing.T) {
	fx := newOwnerSendFixture(t)
	refused := fx.person("bob")

	routes := []struct {
		name string
		path string
		body any
	}{
		{"prompt", "/api/sessions/" + fx.session + "/prompt",
			map[string]string{"text": "hi", "requestId": "req-route-prompt"}},
		{"steer", "/api/sessions/" + fx.session + "/steer",
			map[string]string{"text": "hi"}},
		{"subagent steer", "/api/sessions/" + fx.session + "/subagents/1/steer",
			map[string]string{"requestId": "req-sub", "message": "hi"}},
		{"command", "/api/sessions/" + fx.session + "/commands/help", map[string]any{}},
		{"review comment", "/api/agents/" + fx.agentID + "/review/comments",
			map[string]any{"path": "a.go", "line": 1, "side": "new", "body": "note"}},
		{"thread message", "/api/threads/" + fx.thread.ID + "/messages",
			map[string]string{"requestId": "req-thread-msg", "text": "hi"}},
	}
	for _, tc := range routes {
		rec := doReq(t, fx.srv, http.MethodPost, tc.path, tc.body, refused)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s as another person = %d %s, want 403", tc.name, rec.Code, rec.Body.String())
			continue
		}
		var body map[string]string
		decodeBody(t, rec, &body)
		if body["code"] != "account_owner" || body["error"] != "Only sam@example.com can send messages on Claude Agent (Sam)." {
			t.Errorf("%s refusal = %v", tc.name, body)
		}
	}
}

func TestRefusedThreadMessageIsNotStored(t *testing.T) {
	fx := newOwnerSendFixture(t)
	rec := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+fx.thread.ID+"/messages",
		map[string]string{"requestId": "req-refused", "text": "not stored"}, fx.person("bob"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("refused thread message = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if _, ok, err := fx.store().Pending(fx.thread.ID); err != nil || ok {
		t.Fatalf("a refused message was stored: ok=%v err=%v", ok, err)
	}
}

func TestOnlyTheOwnerStartsAThreadOnTheirAccount(t *testing.T) {
	fx := newOwnerSendFixture(t)
	before := len(fx.store().List())
	body := map[string]any{
		"projectId": fx.projectA, "runner": "claude@sam",
		"message": map[string]string{"requestId": "req-start", "text": "first message"},
	}
	rec := doReq(t, fx.srv, http.MethodPost, "/api/threads", body, fx.person("bob"))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "account_owner") {
		t.Fatalf("another person's thread = %d %s, want 403 account_owner", rec.Code, rec.Body.String())
	}
	if after := len(fx.store().List()); after != before {
		t.Fatalf("a refused start stored a thread: %d threads, want %d", after, before)
	}
	rec = doReq(t, fx.srv, http.MethodPost, "/api/threads", body, fx.person("sam@example.com"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("owner's thread = %d %s, want 201", rec.Code, rec.Body.String())
	}
}

func TestOnlyTheOwnerStartsAConversationOnTheirAccount(t *testing.T) {
	f, srv, root, ctl, _ := spawnAgentEnv(t, nil)
	answer := ownerExternalAgents(map[string]any{
		"claude@sam": ownerAgentEntry("Claude Agent (Sam)", "sam@example.com", true),
	})
	answer["allowed"] = true
	answerConfig(ctl, "config/external_agents", answer)
	srv.SetWebIdentity(WebIdentity{Network: "unix", Header: "X-Auth-User"})
	start := func(person string) *httptest.ResponseRecorder {
		return doReq(t, srv, http.MethodPost, "/api/agents",
			map[string]any{"project": root, "agent": "claude@sam", "prompt": "first message"},
			map[string]string{"X-Auth-User": person})
	}
	rec := start("bob")
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "account_owner") {
		t.Fatalf("another person's start = %d %s, want 403 account_owner", rec.Code, rec.Body.String())
	}
	if n := len(f.ws.Agents()); n != 0 {
		t.Fatalf("a refused start made %d agents, want none", n)
	}
	if rec = start("sam@example.com"); rec.Code != http.StatusCreated {
		t.Fatalf("owner's start = %d %s, want 201", rec.Code, rec.Body.String())
	}
}

func TestRefusedPromptLeavesNoReceipt(t *testing.T) {
	fx := newOwnerSendFixture(t)
	const requestID = "req-refused"
	rec := doReq(t, fx.srv, http.MethodPost, "/api/sessions/"+fx.session+"/prompt",
		map[string]string{"requestId": requestID, "text": "refused"}, fx.person("bob"))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("refused prompt = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if _, ok := fx.srv.receiptStore().lookup(fx.session, contract.SendOperationPrompt, requestID); ok {
		t.Fatal("a refused prompt left a receipt")
	}
}

func TestStopAndAnswersStayOpen(t *testing.T) {
	fx := newOwnerSendFixture(t)
	bob := fx.person("bob")

	rec := doReq(t, fx.srv, http.MethodPost, "/api/sessions/"+fx.session+"/cancel", nil, bob)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel as another person = %d %s, want 200", rec.Code, rec.Body.String())
	}
	for _, path := range []string{
		"/api/sessions/" + fx.session,
		"/api/permissions/unknown-call",
		"/api/questions/unknown-question",
	} {
		method := http.MethodGet
		var body any
		if strings.HasPrefix(path, "/api/permissions/") || strings.HasPrefix(path, "/api/questions/") {
			method = http.MethodPost
			body = map[string]any{"optionId": "allow"}
		}
		rec := doReq(t, fx.srv, method, path, body, bob)
		if rec.Code == http.StatusForbidden {
			t.Errorf("%s %s as another person = 403 %s, want it left open", method, path, rec.Body.String())
		}
	}
}

func TestMCPSendAsksTheOwner(t *testing.T) {
	s, f, ctl := libraryServer(t)
	ctl.results["config/external_agents"] = ownerExternalAgents(map[string]any{
		"claude@sam": ownerAgentEntry("Claude Agent (Sam)", "sam@example.com", true),
	})
	plain, hash, err := NewClientToken()
	if err != nil {
		t.Fatal(err)
	}
	client := MCPClient{ID: "c1", OwnerID: DefaultOwnerID, TokenHash: hash}
	if err := f.ws.PutClient(client); err != nil {
		t.Fatalf("put client: %v", err)
	}
	const agentID = "agent-mcp-1"
	if err := f.ws.PutAgent(Agent{
		ID: agentID, Origin: OriginMCP, ClientID: client.ID, ExternalAgent: "claude@sam",
		Project: t.TempDir(),
	}); err != nil {
		t.Fatalf("put agent: %v", err)
	}
	f.mu.Lock()
	f.runtimes[agentID] = &agentRuntime{id: agentID, sessionID: "sess-mcp"}
	f.mu.Unlock()

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"send","arguments":{"agentId":"` +
		agentID + `","text":"hi"}}}`
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+plain)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("mcp send status = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body)
	}
	if out.Error == nil || out.Error.Code != rpcInvalidParams {
		t.Fatalf("mcp send refusal = %+v, want invalid params", out.Error)
	}
	if out.Error.Message != "Only sam@example.com can send messages on Claude Agent (Sam)." {
		t.Fatalf("mcp send message = %q", out.Error.Message)
	}
}

func TestMarshalsOwnAgentReadsNoAccounts(t *testing.T) {
	_, f, ctl := libraryServer(t)
	ctx := context.Background()

	if err := f.checkAccountOwner(ctx, "marshal", &Actor{Kind: ActorPerson, Name: "bob"}); err != nil {
		t.Fatalf("Marshal's own agent = %v, want nil", err)
	}
	if err := f.checkAccountOwner(ctx, "", &Actor{Kind: ActorPerson, Name: "bob"}); err != nil {
		t.Fatalf("an empty agent = %v, want nil", err)
	}
	if err := f.checkAccountOwner(ctx, "claude@sam", &Actor{Kind: ActorOwner}); err != nil {
		t.Fatalf("ActorOwner = %v, want nil", err)
	}
	if calls := ctl.calls("config/external_agents"); len(calls) != 0 {
		t.Fatalf("Marshal's own agent and ActorOwner read accounts: %v", calls)
	}
}

// TestSessionOwnerFailsClosedWhenThreadStoreIsUnavailable: when the thread
// store cannot answer, the owner limit must not be dropped for a session that
// may belong to a thread; the send is refused as unavailable.
func TestSessionOwnerFailsClosedWhenThreadStoreIsUnavailable(t *testing.T) {
	fx := newOwnerSendFixture(t)
	fx.srv.threads.openErr = errors.New("thread store unreadable")
	rec := doReq(t, fx.srv, http.MethodPost, "/api/sessions/"+fx.session+"/prompt",
		map[string]string{"text": "hello", "requestId": "req-owner-open"}, fx.person("bob"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("prompt with an unreadable thread store = %d %s, want 503", rec.Code, rec.Body.String())
	}
	var body map[string]string
	decodeBody(t, rec, &body)
	if body["code"] != "unavailable" {
		t.Errorf("code = %q, want unavailable", body["code"])
	}
}

// TestThreadMessageAccountsReadFailureIsNotInvalidInput: a control agent that
// cannot be read leaves a thread message unavailable, not the caller's bad
// input.
func TestThreadMessageAccountsReadFailureIsNotInvalidInput(t *testing.T) {
	fx := newOwnerSendFixture(t)
	fx.ctl.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "config/external_agents" {
			return nil, &rpcError{Code: -32000, Message: "control agent down"}, true
		}
		return nil, nil, false
	}
	rec := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+fx.thread.ID+"/messages",
		map[string]string{"requestId": "req-down", "text": "hello"}, fx.person("bob"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("thread message with unreadable accounts = %d %s, want 503", rec.Code, rec.Body.String())
	}
	var body map[string]string
	decodeBody(t, rec, &body)
	if body["error"] != "unavailable" {
		t.Errorf("error = %q, want unavailable", body["error"])
	}
}

// TestThreadMessageUnsupportedAccountsIsARunnerRefusal: an older marshal that
// cannot answer the owner list is reported as unsupported, not invalid input.
func TestThreadMessageUnsupportedAccountsIsARunnerRefusal(t *testing.T) {
	fx := newOwnerSendFixture(t)
	fx.ctl.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "config/external_agents" {
			return nil, &rpcError{Code: -32601, Message: "method not found"}, true
		}
		return nil, nil, false
	}
	rec := doReq(t, fx.srv, http.MethodPost, "/api/threads/"+fx.thread.ID+"/messages",
		map[string]string{"requestId": "req-old", "text": "hello"}, fx.person("bob"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("thread message against an older marshal = %d %s, want 400", rec.Code, rec.Body.String())
	}
	var body map[string]string
	decodeBody(t, rec, &body)
	if body["error"] != "unsupported_runner" || !strings.Contains(body["message"], "cannot run external agents") {
		t.Errorf("refusal = %v, want an unsupported_runner message", body)
	}
}

// TestAnUnrelatedUnsupportedErrorIsNotARunnerRefusal: only the unsupported
// external agents list reads as an unsupported runner; another feature's
// unsupported error keeps its own answer.
func TestAnUnrelatedUnsupportedErrorIsNotARunnerRefusal(t *testing.T) {
	rec := httptest.NewRecorder()
	writeThreadError(rec, ErrUnsupported{Feature: "hold"})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unrelated unsupported = %d %s, want 400", rec.Code, rec.Body.String())
	}
	var body map[string]string
	decodeBody(t, rec, &body)
	if body["error"] != "invalid_input" || body["message"] != "" {
		t.Fatalf("unrelated unsupported body = %v, want invalid_input with no runner message", body)
	}
}

// TestMCPSendReadFailureIsNotInvalidParams: a control agent that cannot be
// read is the daemon's fault, not the MCP client's arguments.
func TestMCPSendReadFailureIsNotInvalidParams(t *testing.T) {
	s, f, ctl := libraryServer(t)
	ctl.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method == "config/external_agents" {
			return nil, &rpcError{Code: -32000, Message: "control agent down"}, true
		}
		return nil, nil, false
	}
	plain, hash, err := NewClientToken()
	if err != nil {
		t.Fatal(err)
	}
	client := MCPClient{ID: "c1", OwnerID: DefaultOwnerID, TokenHash: hash}
	if err := f.ws.PutClient(client); err != nil {
		t.Fatalf("put client: %v", err)
	}
	const agentID = "agent-mcp-down"
	if err := f.ws.PutAgent(Agent{
		ID: agentID, Origin: OriginMCP, ClientID: client.ID, ExternalAgent: "claude@sam",
		Project: t.TempDir(),
	}); err != nil {
		t.Fatalf("put agent: %v", err)
	}
	f.mu.Lock()
	f.runtimes[agentID] = &agentRuntime{id: agentID, sessionID: "sess-mcp-down"}
	f.mu.Unlock()

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"send","arguments":{"agentId":"` +
		agentID + `","text":"hi"}}}`
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+plain)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	var out struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body)
	}
	if out.Error == nil || out.Error.Code != rpcInternalError {
		t.Fatalf("mcp send read failure = %+v, want an internal error", out.Error)
	}
}

func TestFactoryTurnsIgnoreTheOwnerLimit(t *testing.T) {
	// Marshal's own delivery of a stored thread message is not a person's send:
	// it carries on even where only another person may send.
	fx := newOwnerThreadFixture(t)
	fx.ctl.results["config/external_agents"] = ownerExternalAgents(map[string]any{
		"claude@sam": ownerAgentEntry("Claude Agent (Sam)", "sam@example.com", true),
	})
	rec, created, err := fx.store().Create(contract.ThreadCreateRequest{
		ProjectID: fx.projectA,
		Runner:    "claude@sam",
		Message:   contract.PromptRequest{RequestID: "req-own-turn", Text: "start"},
	}, &contract.Actor{Kind: ActorPerson, Name: "bob"})
	if err != nil || !created {
		t.Fatalf("create thread = (%+v, %v, %v)", rec, created, err)
	}
	deliverThread(t, fx, rec)
}
