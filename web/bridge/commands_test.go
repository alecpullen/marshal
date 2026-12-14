package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

// newCommandsTestServer wires a capture transport-backed registry through the
// HTTP server, so a test reads exactly what the bridge sent to the agent.
func newCommandsTestServer(t *testing.T, tr *captureTransport) *Server {
	t.Helper()
	r := newStackTestRegistry(t, tr)
	return NewServer(r, NewEventLog())
}

// seenParams returns the params of every frame of one method, in order.
func seenParams(tr *captureTransport, method string) []string {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	var out []string
	for _, f := range tr.seen {
		if f.method == method {
			out = append(out, f.params)
		}
	}
	return out
}

// TestCommandsListLeavesOutTUIOnly pins decision 1's filter: a command whose
// kind is "tui_only" has no headless implementation, so the bridge offers the
// client only the commands it can run.
func TestCommandsListLeavesOutTUIOnly(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/command_list": json.RawMessage(`{"commands":[
			{"name":"help","description":"Show the commands","kind":"headless"},
			{"name":"settings","description":"Open settings","kind":"tui_only"},
			{"name":"review","description":"Review the diff","kind":"prompt","promptBody":"Review it."}
		]}`),
	}}
	s := newCommandsTestServer(t, tr)

	rec := doReq(t, s, http.MethodGet, "/api/sessions/s-1/commands", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var list contract.CommandList
	decodeBody(t, rec, &list)

	var names []string
	for _, c := range list.Commands {
		names = append(names, c.Name)
		if c.Kind == commandKindTUIOnly {
			t.Errorf("the list offered the TUI-only command %q", c.Name)
		}
	}
	if got, want := strings.Join(names, ","), "help,review"; got != want {
		t.Fatalf("commands = %q, want %q", got, want)
	}
	// A prompt command's body is what the composer fills its field with, so it
	// has to survive the relay.
	if list.Commands[1].PromptBody != "Review it." {
		t.Fatalf("promptBody = %q, want %q", list.Commands[1].PromptBody, "Review it.")
	}
}

// TestCommandRunsAndAnswers pins that a command's output reaches the client:
// the text it produced, and the panel's rows.
func TestCommandRunsAndAnswers(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/command": json.RawMessage(`{"doc":{"title":"Commands","rows":[{"header":"Chat"},{"text":"/help","detail":"Show the commands"}]}}`),
	}}
	s := newCommandsTestServer(t, tr)

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/commands/help", contract.CommandRun{Args: []string{"models"}}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var result contract.CommandResult
	decodeBody(t, rec, &result)
	if result.Doc == nil || result.Doc.Title != "Commands" || len(result.Doc.Rows) != 2 {
		t.Fatalf("result = %+v, want the panel's title and two rows", result)
	}
	if result.Doc.Rows[1].Text != "/help" || result.Doc.Rows[1].Detail != "Show the commands" {
		t.Errorf("row = %+v, want /help with its detail", result.Doc.Rows[1])
	}

	// The name and the arguments are what the agent was asked to run.
	params := seenParams(tr, "session/command")
	if len(params) != 1 {
		t.Fatalf("session/command frames = %d, want 1", len(params))
	}
	var sent struct {
		SessionID string   `json:"sessionId"`
		Name      string   `json:"name"`
		Args      []string `json:"args"`
	}
	if err := json.Unmarshal([]byte(params[0]), &sent); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	if sent.Name != "help" || sent.SessionID != "s-1" || len(sent.Args) != 1 || sent.Args[0] != "models" {
		t.Fatalf("params = %s, want /help models on s-1", params[0])
	}
}

// TestCommandDuringATurnIsAConflict pins that the agent's refusal during a turn
// is a 409 with the instruction to wait, not a gateway fault: the caller can
// retry the command once the turn ends.
func TestCommandDuringATurnIsAConflict(t *testing.T) {
	tr := &captureTransport{errs: map[string]*rpcError{
		"session/command": {Code: rpcServerError, Message: "session s-1 already has an active turn"},
	}}
	s := newCommandsTestServer(t, tr)

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/commands/help", contract.CommandRun{}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	decodeBody(t, rec, &body)
	// The literal, not only the constant the handler writes: a reworded
	// instruction is a change to what the caller reads, and it should fail
	// here rather than pass because both sides moved.
	if body["error"] != "Wait for the turn to finish." {
		t.Fatalf("error = %q, want %q", body["error"], commandBusyMessage)
	}
}

// TestCommandRefusalCarriesTheSessionsWords pins that a command the session
// lists but will not run through session/command — here a prompt command — is
// answered with the session's own sentence and a 400. It used to be a 501
// "commands_unsupported", which said the bridge lacked the feature and left the
// caller with nothing to do about it.
func TestCommandRefusalCarriesTheSessionsWords(t *testing.T) {
	const sentence = "that command is a prompt: send its body with session/prompt instead"
	tr := &captureTransport{rawErrs: map[string]json.RawMessage{
		"session/command": json.RawMessage(`{"code":-32004,"message":"` + sentence + `","data":{"reason":"prompt"}}`),
	}}
	s := newCommandsTestServer(t, tr)

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/commands/review", contract.CommandRun{}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	decodeBody(t, rec, &body)
	if body["error"] != sentence {
		t.Fatalf("error = %q, want the session's sentence %q", body["error"], sentence)
	}
	if body["code"] != "command_refused" || body["reason"] != "prompt" {
		t.Fatalf("code/reason = %q/%q, want command_refused/prompt", body["code"], body["reason"])
	}
}

// TestCommandUnknownNameIsNotFound pins that a name the session's registry does
// not hold is a 404: the thing the caller named is not there, and the session
// says so in its own words.
func TestCommandUnknownNameIsNotFound(t *testing.T) {
	const sentence = "no command of that name"
	tr := &captureTransport{rawErrs: map[string]json.RawMessage{
		"session/command": json.RawMessage(`{"code":-32004,"message":"` + sentence + `","data":{"reason":"unknown"}}`),
	}}
	s := newCommandsTestServer(t, tr)

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/commands/nope", contract.CommandRun{}, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: %s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	decodeBody(t, rec, &body)
	if body["error"] != sentence || body["reason"] != "unknown" {
		t.Fatalf("body = %v, want %q with reason unknown", body, sentence)
	}
}

// TestCommandWithoutTheMethodIsUnsupported keeps the two answers apart: an agent
// with no session/command at all is the feature being absent (501), which is the
// one case "commands_unsupported" is right about.
func TestCommandWithoutTheMethodIsUnsupported(t *testing.T) {
	tr := &captureTransport{errs: map[string]*rpcError{
		"session/command": {Code: -32601, Message: "method not found"},
	}}
	s := newCommandsTestServer(t, tr)

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/commands/help", contract.CommandRun{}, nil)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d, want 501: %s", rec.Code, rec.Body.String())
	}
	var body map[string]string
	decodeBody(t, rec, &body)
	if body["error"] != "commands_unsupported" {
		t.Fatalf("error = %q, want commands_unsupported", body["error"])
	}
}

// TestCommandIdleSessionIsNotBusy pins the busy phrase apart from its neighbours:
// a session answering "has no active turn" (a steer's refusal) is idle, so a
// command must not be reported as needing to wait for a turn to finish.
func TestCommandIdleSessionIsNotBusy(t *testing.T) {
	tr := &captureTransport{errs: map[string]*rpcError{
		"session/command": {Code: rpcServerError, Message: "session s-1 has no active turn; send session/prompt instead"},
	}}
	s := newCommandsTestServer(t, tr)

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/commands/help", contract.CommandRun{}, nil)
	if rec.Code == http.StatusConflict {
		t.Fatalf("status = 409 for an idle session: %s", rec.Body.String())
	}
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (the child's own failure): %s", rec.Code, rec.Body.String())
	}
}

// TestPromptSendsLinksAsResourceLinks pins that a mentioned file reaches the
// agent as a resource_link whose URI is anchored at the session's own working
// directory: the agent writes the link into the prompt and opens the file
// itself.
func TestPromptSendsLinksAsResourceLinks(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/prompt": json.RawMessage(`{"stopReason":"end_turn"}`),
	}}
	r := newStackTestRegistry(t, tr) // tracks s-1 at /tmp/work

	if _, err := r.PromptRequest(context.Background(), "s-1", contract.PromptRequest{
		Text:  "explain this file",
		Links: []contract.PromptLink{{Path: "internal/app/session/state.go"}},
	}); err != nil {
		t.Fatalf("PromptRequest: %v", err)
	}

	params := seenParams(tr, "session/prompt")
	if len(params) != 1 {
		t.Fatalf("session/prompt frames = %d, want 1", len(params))
	}
	var sent struct {
		Prompt []map[string]string `json:"prompt"`
	}
	if err := json.Unmarshal([]byte(params[0]), &sent); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	if len(sent.Prompt) != 2 {
		t.Fatalf("blocks = %d, want the text and one link: %s", len(sent.Prompt), params[0])
	}
	if sent.Prompt[0]["type"] != "text" || sent.Prompt[0]["text"] != "explain this file" {
		t.Errorf("block 0 = %v, want the prompt's text", sent.Prompt[0])
	}
	link := sent.Prompt[1]
	if link["type"] != "resource_link" {
		t.Fatalf("block 1 type = %q, want resource_link", link["type"])
	}
	if want := "file:///tmp/work/internal/app/session/state.go"; link["uri"] != want {
		t.Errorf("uri = %q, want %q", link["uri"], want)
	}
	if link["name"] != "state.go" {
		t.Errorf("name = %q, want the base name state.go", link["name"])
	}
}

// TestPromptRefusesAnEscapingLink pins that a mentioned path with no
// representation inside the session's directory is a 400 and sends nothing:
// a link is not a way to hand the agent a path outside its workspace.
func TestPromptRefusesAnEscapingLink(t *testing.T) {
	for _, path := range []string{"../../../etc/passwd", "/etc/passwd", "..", ""} {
		t.Run(path, func(t *testing.T) {
			tr := &captureTransport{results: map[string]json.RawMessage{
				"session/prompt": json.RawMessage(`{"stopReason":"end_turn"}`),
			}}
			s := newCommandsTestServer(t, tr)

			rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt", contract.PromptRequest{
				Text:  "read this",
				Links: []contract.PromptLink{{Path: path}},
			}, nil)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
			}
			if frames := seenParams(tr, "session/prompt"); len(frames) != 0 {
				t.Fatalf("the bridge sent %d prompt frames for a refused link, want none", len(frames))
			}
		})
	}
}

// TestPromptSendsAttachmentsAsText pins that an attached text file travels in
// the turn itself: a text block that names the file and carries its contents,
// so the model needs no tool to read it.
func TestPromptSendsAttachmentsAsText(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/prompt": json.RawMessage(`{"stopReason":"end_turn"}`),
	}}
	r := newStackTestRegistry(t, tr)

	if _, err := r.PromptRequest(context.Background(), "s-1", contract.PromptRequest{
		Text:        "summarise this",
		Attachments: []contract.PromptFile{{Name: "notes.txt", Text: "it only fails on a cold start"}},
	}); err != nil {
		t.Fatalf("PromptRequest: %v", err)
	}

	params := seenParams(tr, "session/prompt")
	if len(params) != 1 {
		t.Fatalf("session/prompt frames = %d, want 1", len(params))
	}
	var sent struct {
		Prompt []map[string]string `json:"prompt"`
	}
	if err := json.Unmarshal([]byte(params[0]), &sent); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	if len(sent.Prompt) != 2 {
		t.Fatalf("blocks = %d, want the text and one attachment: %s", len(sent.Prompt), params[0])
	}
	body := sent.Prompt[1]
	if body["type"] != "text" {
		t.Fatalf("attachment block type = %q, want text", body["type"])
	}
	for _, want := range []string{"Attached file notes.txt:", "it only fails on a cold start", "```"} {
		if !strings.Contains(body["text"], want) {
			t.Errorf("attachment block %q is missing %q", body["text"], want)
		}
	}
}

// promptBlocksOf one prompt's content blocks, decoded from the frame the agent
// received.
func promptBlocksOf(t *testing.T, tr *captureTransport) []map[string]string {
	t.Helper()
	params := seenParams(tr, "session/prompt")
	if len(params) != 1 {
		t.Fatalf("session/prompt frames = %d, want 1", len(params))
	}
	var sent struct {
		Prompt []map[string]string `json:"prompt"`
	}
	if err := json.Unmarshal([]byte(params[0]), &sent); err != nil {
		t.Fatalf("decode params: %v", err)
	}
	return sent.Prompt
}

// TestPromptEscapesReservedNamesInALink pins that an ordinary file name keeps
// its meaning in the link's URI: a space, "#", "?" and "%" are percent-encoded
// rather than left to change what the URI addresses.
func TestPromptEscapesReservedNamesInALink(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/prompt": json.RawMessage(`{"stopReason":"end_turn"}`),
	}}
	r := newStackTestRegistry(t, tr) // tracks s-1 at /tmp/work

	if _, err := r.PromptRequest(context.Background(), "s-1", contract.PromptRequest{
		Text:  "look at this",
		Links: []contract.PromptLink{{Path: "docs/a b#1?.txt%"}},
	}); err != nil {
		t.Fatalf("PromptRequest: %v", err)
	}

	blocks := promptBlocksOf(t, tr)
	if len(blocks) != 2 {
		t.Fatalf("blocks = %d, want the text and one link", len(blocks))
	}
	if want := "file:///tmp/work/docs/a%20b%231%3F.txt%25"; blocks[1]["uri"] != want {
		t.Errorf("uri = %q, want %q", blocks[1]["uri"], want)
	}
	if blocks[1]["name"] != "a b#1?.txt%" {
		t.Errorf("name = %q, want the base name unchanged", blocks[1]["name"])
	}
}

// TestPromptRefusesADotDotSegmentBeforeCleaning pins decision 3's rule at the
// place it can be broken: "a/../b" cleans to "b", so validating after the clean
// would accept a path that climbs out and back in.
func TestPromptRefusesADotDotSegmentBeforeCleaning(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/prompt": json.RawMessage(`{"stopReason":"end_turn"}`),
	}}
	s := newCommandsTestServer(t, tr)

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt", contract.PromptRequest{
		Text:  "read this",
		Links: []contract.PromptLink{{Path: "a/../b"}},
	}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	if frames := seenParams(tr, "session/prompt"); len(frames) != 0 {
		t.Fatalf("the bridge sent %d prompt frames for a climbing link, want none", len(frames))
	}
}

// TestPromptRefusesDotsInsideAName: ".." is refused wherever it appears, not
// only as a whole segment. The agent's own rule is a substring one
// (internal/acp/protocol.go's validateResourceLinkScheme rejects any file: URI
// holding ".."), so a name like "file..txt" would pass here, be acknowledged,
// and then fail inside the session's dispatch — losing the prompt with nothing
// shown to the person who sent it.
func TestPromptRefusesDotsInsideAName(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/prompt": json.RawMessage(`{"stopReason":"end_turn"}`),
	}}
	s := newCommandsTestServer(t, tr)

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt", contract.PromptRequest{
		Text:  "read this",
		Links: []contract.PromptLink{{Path: "file..txt"}},
	}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body.String())
	}
	// The words say what is wrong with this path. ErrPromptLink's would tell
	// the person the file is outside the session's directory, which it is not.
	if body := rec.Body.String(); !strings.Contains(body, "..") {
		t.Fatalf("refusal %q does not name the two dots", body)
	}
	if frames := seenParams(tr, "session/prompt"); len(frames) != 0 {
		t.Fatalf("the bridge sent %d prompt frames for a dotted link, want none", len(frames))
	}
}

// TestPromptAcceptsAFullAttachmentWithinTheClientLimit pins that the prompt
// route's body bound fits the attachment limit the client advertises. One
// mebibyte of newlines is valid text at the client's total limit, and JSON
// escaping doubles it on the wire, so the body is over the bridge's default
// bound but must still be read.
func TestPromptAcceptsAFullAttachmentWithinTheClientLimit(t *testing.T) {
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/prompt": json.RawMessage(`{"stopReason":"end_turn"}`),
	}}
	s := newCommandsTestServer(t, tr)

	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt", contract.PromptRequest{
		Text:        "summarise this",
		Attachments: []contract.PromptFile{{Name: "big.txt", Text: strings.Repeat("\n", 1024*1024)}},
	}, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", rec.Code, rec.Body.String())
	}
}

// TestARequestIDNamesItsWholePayload pins that a receipt's fingerprint covers
// the prompt's links and attachments, not its text alone: reusing an ID with
// the same words and a different mention is a conflict, not a replay that
// silently drops the new file.
func TestARequestIDNamesItsWholePayload(t *testing.T) {
	// In memory: this test reads one admission's fingerprint, not durability,
	// and a durable store writes receipts from the dispatch goroutine — which
	// would race a t.TempDir() cleanup.
	tr := &captureTransport{results: map[string]json.RawMessage{
		"session/prompt": json.RawMessage(`{"stopReason":"end_turn"}`),
	}}
	s, r, _, _ := newTestServer(t, tr)
	s.receipts = newSendReceipts("")
	r.track("s-1", AgentPath("/tmp/work"))

	first := map[string]any{
		"text":      "explain this",
		"requestId": "req-payload",
		"links":     []map[string]string{{"path": "a.go"}},
	}
	rec := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt", first, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("first send: status = %d, want 202 (body %s)", rec.Code, rec.Body.String())
	}

	second := map[string]any{
		"text":      "explain this",
		"requestId": "req-payload",
		"links":     []map[string]string{{"path": "b.go"}},
	}
	again := doReq(t, s, http.MethodPost, "/api/sessions/s-1/prompt", second, nil)
	if again.Code != http.StatusConflict {
		t.Fatalf("second send: status = %d, want 409 (body %s)", again.Code, again.Body.String())
	}
	var body struct {
		Code string `json:"code"`
	}
	decodeBody(t, again, &body)
	if body.Code != sendCodeConflict {
		t.Errorf("code = %q, want %q", body.Code, sendCodeConflict)
	}
}
