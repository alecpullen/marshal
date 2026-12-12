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
	if body["error"] != commandBusyMessage {
		t.Fatalf("error = %q, want %q", body["error"], commandBusyMessage)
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
