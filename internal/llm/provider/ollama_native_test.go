package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/internal/llm/schema"
)

func newTestOllama(t *testing.T, baseURL string) *OllamaNative {
	t.Helper()
	// ToolCalling=true matches what the factory passes for a tool-capable
	// config; per-model /api/show probing (Task 5) can still override it.
	caps := DefaultCapabilities()
	caps.ToolCalling = true
	p, err := NewOllamaNative(Options{Name: "test-ollama", BaseURL: baseURL, KeepAlive: "30m", Capabilities: &caps})
	if err != nil {
		t.Fatalf("NewOllamaNative: %v", err)
	}
	return p
}

// TestNewOllamaNativeDefaultsDisclaimStructuredOutput pins the capability
// honesty contract: without an explicit capability override, the native
// backend must not claim JSONMode/StructuredOutput. ollama.com cloud
// silently ignores both format constraints (verified 2026-09-03: schema
// format and format:"json" both came back as freeform markdown), and
// /api/show offers no signal that distinguishes enforcing endpoints, so
// the backend may not advertise structured output it cannot verify.
func TestNewOllamaNativeDefaultsDisclaimStructuredOutput(t *testing.T) {
	p, err := NewOllamaNative(Options{Name: "test-ollama", BaseURL: "http://localhost:11434"})
	if err != nil {
		t.Fatalf("NewOllamaNative: %v", err)
	}
	caps := p.Capabilities(t.Context())
	if caps.JSONMode || caps.StructuredOutput {
		t.Fatalf("JSONMode=%v StructuredOutput=%v, want both false: native backend must not claim format enforcement it cannot verify", caps.JSONMode, caps.StructuredOutput)
	}
}

func TestOllamaChatRequestBody(t *testing.T) {
	var got map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			// Capability probe (wired in Task 5): advertise tool support.
			_, _ = w.Write([]byte(`{"capabilities":["completion","tools"]}`))
			return
		}
		if r.URL.Path != "/api/chat" {
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"ok"},"done":true,"done_reason":"stop","prompt_eval_count":5,"eval_count":2}`))
	}))
	defer server.Close()

	temp := 0.2
	maxTok := 128
	numCtx := 32768
	p := newTestOllama(t, server.URL)
	events, err := p.Chat(t.Context(), schema.ChatRequest{
		Model: "qwen2.5-coder:7b",
		Messages: []schema.ChatMessage{
			{Role: schema.RoleSystem, Content: "be terse"},
			{Role: schema.RoleUser, Content: "hi"},
		},
		Temperature:   &temp,
		MaxTokens:     &maxTok,
		ContextWindow: &numCtx,
		Tools: []schema.ToolDefinition{{
			Name:        "read_file",
			Description: "read a file",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`),
		}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	for range events {
	}

	if got["keep_alive"] != "30m" {
		t.Fatalf("keep_alive = %v, want %q", got["keep_alive"], "30m")
	}
	if got["stream"] != false {
		t.Fatalf("stream = %v, want false", got["stream"])
	}
	opts, ok := got["options"].(map[string]any)
	if !ok {
		t.Fatalf("options missing or wrong type: %v", got["options"])
	}
	if opts["temperature"] != 0.2 {
		t.Fatalf("options.temperature = %v, want 0.2", opts["temperature"])
	}
	if opts["num_predict"] != float64(128) {
		t.Fatalf("options.num_predict = %v, want 128", opts["num_predict"])
	}
	if opts["num_ctx"] != float64(32768) {
		t.Fatalf("options.num_ctx = %v, want 32768", opts["num_ctx"])
	}
	msgs, ok := got["messages"].([]any)
	if !ok || len(msgs) != 2 {
		t.Fatalf("messages = %v, want 2 entries", got["messages"])
	}
	if msgs[0].(map[string]any)["role"] != "system" {
		t.Fatalf("messages[0].role = %v, want system", msgs[0])
	}
	tools, ok := got["tools"].([]any)
	if !ok || len(tools) != 1 {
		t.Fatalf("tools = %v, want 1 entry", got["tools"])
	}
	fn := tools[0].(map[string]any)["function"].(map[string]any)
	if fn["name"] != "read_file" {
		t.Fatalf("tools[0].function.name = %v, want read_file", fn["name"])
	}
}

func TestOllamaChatNonStreamingEvents(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"hello","tool_calls":[{"function":{"name":"read_file","arguments":{"path":"a.go"}}}]},"done":true,"done_reason":"stop","prompt_eval_count":10,"eval_count":4}`))
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	events, err := p.Chat(t.Context(), chatReq(false))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	ev1, ok := recvEvent(t, events)
	if !ok || ev1.Type != schema.ChatEventDelta || ev1.Delta != "hello" {
		t.Fatalf("event 1 = %+v ok=%v, want Delta %q", ev1, ok, "hello")
	}
	ev2, ok := recvEvent(t, events)
	if !ok || ev2.Type != schema.ChatEventDone {
		t.Fatalf("event 2 = %+v ok=%v, want Done", ev2, ok)
	}
	if ev2.FinishReason != "stop" {
		t.Fatalf("FinishReason = %q, want %q", ev2.FinishReason, "stop")
	}
	if ev2.Usage == nil || ev2.Usage.PromptTokens != 10 || ev2.Usage.CompletionTokens != 4 || ev2.Usage.TotalTokens != 14 {
		t.Fatalf("Usage = %+v, want prompt=10 completion=4 total=14", ev2.Usage)
	}
	if len(ev2.ToolCalls) != 1 || ev2.ToolCalls[0].Name != "read_file" {
		t.Fatalf("ToolCalls = %+v, want one read_file call", ev2.ToolCalls)
	}
	if string(ev2.ToolCalls[0].Args) != `{"path":"a.go"}` {
		t.Fatalf("ToolCalls[0].Args = %s", ev2.ToolCalls[0].Args)
	}
	assertChannelClosed(t, events)
}

func TestOllamaChatStreaming(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(
			`{"message":{"role":"assistant","content":"hel"},"done":false}` + "\n" +
				`{"message":{"role":"assistant","content":"lo"},"done":false}` + "\n" +
				`{"message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":7,"eval_count":3}` + "\n",
		))
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	events, err := p.Chat(t.Context(), chatReq(true))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	ev1, _ := recvEvent(t, events)
	if ev1.Type != schema.ChatEventDelta || ev1.Delta != "hel" {
		t.Fatalf("event 1 = %+v, want Delta %q", ev1, "hel")
	}
	ev2, _ := recvEvent(t, events)
	if ev2.Type != schema.ChatEventDelta || ev2.Delta != "lo" {
		t.Fatalf("event 2 = %+v, want Delta %q", ev2, "lo")
	}
	ev3, _ := recvEvent(t, events)
	if ev3.Type != schema.ChatEventDone || ev3.FinishReason != "stop" {
		t.Fatalf("event 3 = %+v, want Done stop", ev3)
	}
	if ev3.Usage == nil || ev3.Usage.PromptTokens != 7 || ev3.Usage.CompletionTokens != 3 {
		t.Fatalf("Usage = %+v, want prompt=7 completion=3", ev3.Usage)
	}
	assertChannelClosed(t, events)
}

// Older Ollama servers omit done_reason. "done":true is the protocol's
// terminal marker, so the stream is a clean completion with an empty finish
// reason (AUD-08 §5.3) — done_reason is not the marker.
func TestOllamaChatStreamingDoneWithoutReasonCompletes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(
			`{"message":{"role":"assistant","content":"hi"},"done":false}` + "\n" +
				`{"message":{"role":"assistant","content":""},"done":true}` + "\n",
		))
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	events, err := p.Chat(t.Context(), chatReq(true))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	ev1, _ := recvEvent(t, events)
	if ev1.Type != schema.ChatEventDelta || ev1.Delta != "hi" {
		t.Fatalf("event 1 = %+v, want Delta hi", ev1)
	}
	ev2, ok := recvEvent(t, events)
	if !ok || ev2.Type != schema.ChatEventDone {
		t.Fatalf("event 2 = %+v ok=%v, want Done (done:true needs no done_reason)", ev2, ok)
	}
	if ev2.FinishReason != "" {
		t.Errorf("FinishReason = %q, want empty", ev2.FinishReason)
	}
	assertChannelClosed(t, events)
}

func TestOllamaChatStreamingBareEOFIsInterrupted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(
			`{"message":{"role":"assistant","content":"hi"},"done":false}` + "\n",
		))
		// Stream ends with no chunk carrying done:true.
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	events, err := p.Chat(t.Context(), chatReq(true))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	ev1, _ := recvEvent(t, events)
	if ev1.Type != schema.ChatEventDelta || ev1.Delta != "hi" {
		t.Fatalf("event 1 = %+v, want Delta hi", ev1)
	}
	ev2, ok := recvEvent(t, events)
	if !ok || ev2.Type != schema.ChatEventInterrupted {
		t.Fatalf("event 2 = %+v ok=%v, want Interrupted", ev2, ok)
	}
	if ev2.Err == nil {
		t.Fatal("interrupted event carries no error")
	}
	assertChannelClosed(t, events)
}

func TestOllamaChatStreamingEOFDuringToolCallIsInterrupted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(
			`{"message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"read_file","arguments":{"path":"b.go"}}}]},"done":false}` + "\n",
		))
		// Stream ends before the terminating done:true chunk.
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	events, err := p.Chat(t.Context(), chatReq(true))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	ev, ok := recvNonProgress(t, events)
	if !ok || ev.Type != schema.ChatEventInterrupted {
		t.Fatalf("event = %+v ok=%v, want Interrupted", ev, ok)
	}
	if ev.Err == nil {
		t.Fatal("interrupted event carries no error")
	}
	if len(ev.ToolCalls) != 0 {
		t.Fatalf("truncated tool call reached the event: %+v", ev.ToolCalls)
	}
	assertChannelClosed(t, events)
}

func TestOllamaChatStreamingTransportErrorIsError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		breakStream(t, w, "application/x-ndjson",
			`{"message":{"role":"assistant","content":"hi"},"done":false}`+"\n")
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	events, err := p.Chat(t.Context(), chatReq(true))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	ev1, _ := recvEvent(t, events)
	if ev1.Type != schema.ChatEventDelta || ev1.Delta != "hi" {
		t.Fatalf("event 1 = %+v, want Delta hi", ev1)
	}
	ev2, ok := recvEvent(t, events)
	if !ok || ev2.Type != schema.ChatEventError {
		t.Fatalf("event 2 = %+v ok=%v, want Error (a read failure is not an interruption)", ev2, ok)
	}
	if ev2.Err == nil || !strings.Contains(ev2.Err.Error(), "read stream:") {
		t.Fatalf("error = %v, want a read stream failure", ev2.Err)
	}
	assertChannelClosed(t, events)
}

func TestOllamaChatStreamingThinkingAndToolCall(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(
			`{"message":{"role":"assistant","thinking":"hmm"},"done":false}` + "\n" +
				`{"message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"read_file","arguments":{"path":"b.go"}}}]},"done":false}` + "\n" +
				`{"message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":1,"eval_count":1}` + "\n",
		))
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	events, err := p.Chat(t.Context(), chatReq(true))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	ev1, _ := recvEvent(t, events)
	if ev1.Type != schema.ChatEventDelta || ev1.Kind != schema.DeltaThinking || ev1.Delta != "hmm" {
		t.Fatalf("event 1 = %+v, want thinking Delta %q", ev1, "hmm")
	}
	ev2, _ := recvNonProgress(t, events)
	if ev2.Type != schema.ChatEventDone {
		t.Fatalf("event 2 = %+v, want Done", ev2)
	}
	if len(ev2.ToolCalls) != 1 || ev2.ToolCalls[0].Name != "read_file" {
		t.Fatalf("ToolCalls = %+v, want one read_file call", ev2.ToolCalls)
	}
	assertChannelClosed(t, events)
}

func TestOllamaChatStreamingErrorLine(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(`{"error":"model requires more system memory"}` + "\n"))
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	events, err := p.Chat(t.Context(), chatReq(true))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	ev, _ := recvEvent(t, events)
	if ev.Type != schema.ChatEventError || ev.Err == nil {
		t.Fatalf("event = %+v, want Error", ev)
	}
	assertChannelClosed(t, events)
}

func TestOllamaChatHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"model 'nope' not found"}`))
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	_, err := p.Chat(t.Context(), chatReq(false))
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var pe *ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("error = %v (%T), want *ProviderError", err, err)
	}
	if pe.StatusCode != http.StatusNotFound {
		t.Fatalf("StatusCode = %d, want 404", pe.StatusCode)
	}
}

func TestOllamaCapabilityProbeStripsTools(t *testing.T) {
	var chatBodies []map[string]any
	var showCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/show":
			showCalls++
			// Model without "tools" in its capabilities array.
			_, _ = w.Write([]byte(`{"capabilities":["completion"]}`))
		case "/api/chat":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatalf("decode chat body: %v", err)
			}
			chatBodies = append(chatBodies, body)
			_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"ok"},"done":true,"done_reason":"stop"}`))
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	req := chatReq(false)
	req.Tools = []schema.ToolDefinition{{Name: "read_file", Parameters: json.RawMessage(`{}`)}}

	for i := 0; i < 2; i++ {
		events, err := p.Chat(t.Context(), req)
		if err != nil {
			t.Fatalf("Chat %d: %v", i, err)
		}
		for range events {
		}
	}

	if len(chatBodies) != 2 {
		t.Fatalf("got %d chat requests, want 2", len(chatBodies))
	}
	for i, body := range chatBodies {
		if _, present := body["tools"]; present {
			t.Fatalf("chat request %d still contains tools after caps probe", i)
		}
	}
	if showCalls != 1 {
		t.Fatalf("/api/show called %d times, want 1 (result must be cached)", showCalls)
	}
}

func TestOllamaCapabilityProbeKeepsToolsWhenSupported(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/show":
			_, _ = w.Write([]byte(`{"capabilities":["completion","tools"]}`))
		case "/api/chat":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if _, present := body["tools"]; !present {
				t.Fatal("tools stripped despite model advertising tools capability")
			}
			_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"ok"},"done":true}`))
		}
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	req := chatReq(false)
	req.Tools = []schema.ToolDefinition{{Name: "read_file", Parameters: json.RawMessage(`{}`)}}
	events, err := p.Chat(t.Context(), req)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	for range events {
	}
}

func TestOllamaModels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/show" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path != "/api/tags" {
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"models":[{"name":"qwen2.5-coder:7b","model":"qwen2.5-coder:7b","size":4683071232,"details":{"family":"qwen2","parameter_size":"7.6B"}},{"name":"llama3.1:8b","model":"llama3.1:8b","size":4661211424,"details":{"family":"llama","parameter_size":"8.0B"}}]}`))
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	models, err := p.Models(t.Context())
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("got %d models, want 2", len(models))
	}
	if models[0].ID != "qwen2.5-coder:7b" || models[0].OwnedBy != "ollama" {
		t.Fatalf("models[0] = %+v", models[0])
	}
	if models[1].ID != "llama3.1:8b" {
		t.Fatalf("models[1] = %+v", models[1])
	}
}

func TestOllamaCapabilityProbeFallbackOnOldServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/show":
			// Old Ollama: no capabilities field at all.
			_, _ = w.Write([]byte(`{"modelfile":"FROM llama3.1"}`))
		case "/api/chat":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			// ProviderConfig.ToolCalling=true (set below) is the fallback.
			if _, present := body["tools"]; !present {
				t.Fatal("tools stripped; expected config fallback to keep them")
			}
			_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"ok"},"done":true}`))
		}
	}))
	defer server.Close()

	caps := DefaultCapabilities()
	caps.ToolCalling = true
	p, err := NewOllamaNative(Options{Name: "test-ollama", BaseURL: server.URL, Capabilities: &caps})
	if err != nil {
		t.Fatalf("NewOllamaNative: %v", err)
	}
	req := chatReq(false)
	req.Tools = []schema.ToolDefinition{{Name: "read_file", Parameters: json.RawMessage(`{}`)}}
	events, err := p.Chat(t.Context(), req)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	for range events {
	}
}

func TestOllamaProbeCapabilitiesParsesToolsAndContextLength(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/show" {
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"capabilities":["completion","tools"],"model_info":{"general.architecture":"qwen3","qwen3.context_length":40960}}`))
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	got := p.ProbeCapabilities(t.Context(), "qwen3-coder:30b")
	if got.ToolCalling == nil || !*got.ToolCalling {
		t.Errorf("ToolCalling = %v, want true", got.ToolCalling)
	}
	if got.ContextWindow != 40960 {
		t.Errorf("ContextWindow = %d, want 40960", got.ContextWindow)
	}
}

func TestOllamaProbeCapabilitiesCachesPerModel(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"capabilities":["tools"],"model_info":{"llama.context_length":128000}}`))
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	p.ProbeCapabilities(t.Context(), "llama3.1:8b")
	p.ProbeCapabilities(t.Context(), "llama3.1:8b")
	if calls != 1 {
		t.Errorf("/api/show called %d times, want 1 (cached)", calls)
	}
}

func TestOllamaProbeCapabilitiesOldServerReportsUnknown(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"modelfile":"FROM llama3.1"}`))
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	got := p.ProbeCapabilities(t.Context(), "llama3.1:8b")
	if got.ToolCalling != nil {
		t.Errorf("ToolCalling = %v, want nil for old server with no capabilities field", got.ToolCalling)
	}
	if got.ContextWindow != 0 {
		t.Errorf("ContextWindow = %d, want 0", got.ContextWindow)
	}
}

func TestOllamaImplementsCapabilityProber(t *testing.T) {
	var _ CapabilityProber = (*OllamaNative)(nil)
}

func TestOllamaStreamingToolCallNotDuplicated(t *testing.T) {
	// Ollama sends cumulative tool call state per chunk, not deltas.
	// Chunk 1 has tool call A with partial args; chunk 2 (done) has
	// tool call A with complete args. The final ToolCalls should have
	// exactly one call with the complete args, not two calls.
	body := strings.Join([]string{
		`{"message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"get_weather","arguments":{"city":"S"}}}]},"done":false}`,
		`{"message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"get_weather","arguments":{"city":"SF"}}}]},"done":true,"done_reason":"stop","prompt_eval_count":10,"eval_count":5}`,
	}, "\n")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	p, err := NewOllamaNative(Options{Name: "test-ollama", BaseURL: server.URL})
	if err != nil {
		t.Fatalf("NewOllamaNative: %v", err)
	}
	events, err := p.Chat(t.Context(), schema.ChatRequest{
		Model:    "test-model",
		Stream:   true,
		Messages: []schema.ChatMessage{{Role: schema.RoleUser, Content: "weather?"}},
		Tools: []schema.ToolDefinition{{
			Name:       "get_weather",
			Parameters: json.RawMessage(`{"type":"object"}`),
		}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	var toolCalls []schema.ToolCall
	for ev := range events {
		if ev.Type == schema.ChatEventDone {
			toolCalls = ev.ToolCalls
		}
	}
	if len(toolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %d: %+v", len(toolCalls), toolCalls)
	}
	if toolCalls[0].Name != "get_weather" {
		t.Errorf("tool call name = %q, want get_weather", toolCalls[0].Name)
	}
	wantArgs := `{"city":"SF"}`
	if string(toolCalls[0].Args) != wantArgs {
		t.Errorf("tool call args = %q, want %q", string(toolCalls[0].Args), wantArgs)
	}
}

func TestOllamaWireCaptureMarksEmptyChunks(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MARSHAL_WIRE_CAPTURE", dir)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprint(w, "{\"message\":{\"role\":\"assistant\",\"content\":\"hi\"},\"done\":false}\n")
		fmt.Fprint(w, "{\"message\":{\"role\":\"assistant\"},\"done\":false}\n")
		fmt.Fprint(w, "{\"message\":{\"role\":\"assistant\"},\"done\":true,\"done_reason\":\"stop\"}\n")
	}))
	defer server.Close()

	p, err := NewOllamaNative(Options{Name: "wiretest-ollama", BaseURL: server.URL})
	if err != nil {
		t.Fatalf("NewOllamaNative: %v", err)
	}
	events, err := p.Chat(context.Background(), schema.ChatRequest{
		Model:    "m",
		Messages: []schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}},
		Stream:   true,
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	var sb strings.Builder
	for ev := range events {
		if ev.Type == schema.ChatEventError {
			t.Fatalf("stream error: %v", ev.Err)
		}
		sb.WriteString(ev.Delta)
	}
	if sb.String() != "hi" {
		t.Fatalf("streamed content = %q, want %q", sb.String(), "hi")
	}

	matches, err := filepath.Glob(filepath.Join(dir, "wiretest-ollama-*.stream"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected one capture file, got %v (err=%v)", matches, err)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatalf("read capture: %v", err)
	}
	if !strings.Contains(string(data), "[unrecognized-chunk] {\"message\":{\"role\":\"assistant\"},\"done\":false}") {
		t.Fatalf("capture missing marker for empty chunk:\n%s", data)
	}
	if strings.Contains(string(data), "[unrecognized-chunk] {\"message\":{\"role\":\"assistant\"},\"done\":true") {
		t.Fatalf("terminal done chunk wrongly flagged:\n%s", data)
	}
}

func TestOllamaProbeCapabilitiesReasoning(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"capabilities":["tools","thinking"],"model_info":{}}`)
	}))
	defer server.Close()

	p, err := NewOllamaNative(Options{Name: "probe-test", BaseURL: server.URL})
	if err != nil {
		t.Fatalf("NewOllamaNative: %v", err)
	}
	caps := p.ProbeCapabilities(context.Background(), "m")
	if caps.Reasoning == nil || !*caps.Reasoning {
		t.Fatalf("Reasoning = %v, want true for a thinking-capable model", caps.Reasoning)
	}
	if caps.ToolCalling == nil || !*caps.ToolCalling {
		t.Fatalf("ToolCalling = %v, want true", caps.ToolCalling)
	}
}

// A server whose chat template demands the system message first (stock
// qwen3 templates on Ollama) rejects marshal's mid-wire system messages
// with a 500. Chat must retry once with trailing system messages demoted
// to user, transparently — the same contract the OpenAI-compatible
// backend implements.
func TestOllamaChatRetriesWithDemotedSystemMessagesOnStrictTemplate(t *testing.T) {
	type seenMsg struct {
		Role string `json:"role"`
	}
	var requests [][]seenMsg
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []seenMsg `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		requests = append(requests, body.Messages)
		strict := false
		for i, m := range body.Messages {
			if i > 0 && m.Role == "system" {
				strict = true
			}
		}
		if strict {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"Error: Jinja Exception: System message must be at the beginning."}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"ok"},"done":true,"done_reason":"stop"}`))
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	req := chatReq(false)
	req.Messages = []schema.ChatMessage{
		{Role: schema.RoleSystem, Content: "you are an agent"},
		{Role: schema.RoleUser, Content: "hi"},
		{Role: schema.RoleSystem, Content: "call a tool or answer"},
	}
	events, err := p.Chat(t.Context(), req)
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	ev, ok := recvEvent(t, events)
	if !ok || ev.Type != schema.ChatEventDelta || ev.Delta != "ok" {
		t.Fatalf("first event = %+v ok=%v, want delta %q", ev, ok, "ok")
	}

	if len(requests) != 2 {
		t.Fatalf("server saw %d requests, want 2 (original + demoted retry)", len(requests))
	}
	if requests[0][2].Role != "system" {
		t.Fatalf("first attempt should be sent unmodified, got role %q", requests[0][2].Role)
	}
	if requests[1][2].Role != "user" {
		t.Fatalf("retry should demote trailing system to user, got role %q", requests[1][2].Role)
	}
	if requests[1][0].Role != "system" {
		t.Fatalf("leading system message must stay system, got role %q", requests[1][0].Role)
	}
}

// No trailing system message means no retry — the 500 surfaces as-is.
func TestOllamaChatDoesNotRetryStrictTemplateWhenNoTrailingSystem(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"Error: Jinja Exception: System message must be at the beginning."}`))
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	_, err := p.Chat(t.Context(), chatReq(false))
	if err == nil {
		t.Fatal("Chat() err = nil, want the provider error")
	}
	if calls != 1 {
		t.Fatalf("server saw %d requests, want 1 (no retry without trailing system)", calls)
	}
}

// Ollama can also surface the strict-template rejection inside an
// HTTP-200 NDJSON stream (an {"error":...} line) rather than as a status
// code. The demote-and-retry path must trigger on embedded stream errors
// too.
func TestOllamaChatRetriesOnEmbeddedStrictTemplateError(t *testing.T) {
	type seenMsg struct {
		Role string `json:"role"`
	}
	var requests [][]seenMsg
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []seenMsg `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		requests = append(requests, body.Messages)
		w.Header().Set("Content-Type", "application/x-ndjson")
		for i, m := range body.Messages {
			if i > 0 && m.Role == "system" {
				_, _ = w.Write([]byte(`{"error":"Error: Jinja Exception: System message must be at the beginning."}` + "\n"))
				return
			}
		}
		_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"ok"},"done":false}` + "\n"))
		_, _ = w.Write([]byte(`{"message":{"role":"assistant"},"done":true,"done_reason":"stop"}` + "\n"))
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	req := chatReq(true)
	req.Messages = []schema.ChatMessage{
		{Role: schema.RoleSystem, Content: "you are an agent"},
		{Role: schema.RoleUser, Content: "hi"},
		{Role: schema.RoleSystem, Content: "call a tool or answer"},
	}
	events, err := p.Chat(t.Context(), req)
	if err != nil {
		t.Fatalf("Chat returned error: %v", err)
	}
	ev, ok := recvEvent(t, events)
	if !ok || ev.Type != schema.ChatEventDelta || ev.Delta != "ok" {
		t.Fatalf("first event = %+v ok=%v, want delta %q", ev, ok, "ok")
	}

	if len(requests) != 2 {
		t.Fatalf("server saw %d requests, want 2 (original + demoted retry)", len(requests))
	}
	if requests[1][2].Role != "user" {
		t.Fatalf("retry should demote trailing system to user, got role %q", requests[1][2].Role)
	}
	if requests[1][0].Role != "system" {
		t.Fatalf("leading system message must stay system, got role %q", requests[1][0].Role)
	}
}

func TestOllamaNativeReplaysThinking(t *testing.T) {
	p, err := NewOllamaNative(Options{Name: "test-ollama", BaseURL: "http://localhost:11434"})
	if err != nil {
		t.Fatalf("NewOllamaNative: %v", err)
	}
	body, err := p.buildChatRequestBody(t.Context(), schema.ChatRequest{
		Model: "qwen3:8b",
		Messages: []schema.ChatMessage{
			{Role: schema.RoleUser, Content: "hi"},
			{Role: schema.RoleAssistant, Content: "answer", Reasoning: &schema.Reasoning{Text: "because"}},
			{Role: schema.RoleTool, Content: "result", Reasoning: &schema.Reasoning{Text: "ignored"}},
		},
	})
	if err != nil {
		t.Fatalf("buildChatRequestBody: %v", err)
	}
	var req struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(req.Messages) != 3 {
		t.Fatalf("messages = %d, want 3", len(req.Messages))
	}
	if got := req.Messages[1]["thinking"]; got != "because" {
		t.Fatalf("assistant thinking = %v, want %q", got, "because")
	}
	if _, present := req.Messages[0]["thinking"]; present {
		t.Fatalf("user message carries thinking: %v", req.Messages[0])
	}
	if _, present := req.Messages[2]["thinking"]; present {
		t.Fatalf("tool message carries thinking: %v", req.Messages[2])
	}
}

func TestOllamaNativeNoThinkingWhenOff(t *testing.T) {
	p, err := NewOllamaNative(Options{Name: "test-ollama", BaseURL: "http://localhost:11434", ReasoningField: ReasoningFieldOff})
	if err != nil {
		t.Fatalf("NewOllamaNative: %v", err)
	}
	body, err := p.buildChatRequestBody(t.Context(), schema.ChatRequest{
		Model: "qwen3:8b",
		Messages: []schema.ChatMessage{
			{Role: schema.RoleAssistant, Content: "answer", Reasoning: &schema.Reasoning{Text: "because"}},
		},
	})
	if err != nil {
		t.Fatalf("buildChatRequestBody: %v", err)
	}
	var req struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if _, present := req.Messages[0]["thinking"]; present {
		t.Fatalf("thinking replayed despite reasoning_field=off: %v", req.Messages[0])
	}
}

// TestOllamaModelsReportsProbedToolCalling pins that /api/tags results carry
// the per-model tool verdict the /api/show probe already fetched. The deleted
// limits table used to supply this; without it a new preset saved
// tool_calling = "" and the runner fell back to JSON-envelope decoding.
func TestOllamaModelsReportsProbedToolCalling(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/show":
			_, _ = w.Write([]byte(`{"capabilities":["completion","tools"]}`))
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"qwen2.5-coder:7b"}]}`))
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	models, err := p.Models(t.Context())
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if len(models) != 1 {
		t.Fatalf("got %d models, want 1", len(models))
	}
	if models[0].ToolCalling == nil || !*models[0].ToolCalling {
		t.Fatalf("ToolCalling = %v, want true from the probe", models[0].ToolCalling)
	}
}

// TestOllamaModelsReportsProbedNoToolCalling is the negative half: a pulled
// model whose file lacks the tools capability must report false, so the preset
// records tool_calling = "none" instead of silently claiming native tools.
func TestOllamaModelsReportsProbedNoToolCalling(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/show":
			_, _ = w.Write([]byte(`{"capabilities":["completion"]}`))
		case "/api/tags":
			_, _ = w.Write([]byte(`{"models":[{"name":"llama3.1:8b"}]}`))
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	models, err := p.Models(t.Context())
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	if len(models) != 1 || models[0].ToolCalling == nil || *models[0].ToolCalling {
		t.Fatalf("ToolCalling = %v, want false from the probe", models[0].ToolCalling)
	}
}

// A first-event peek cancelled before any event arrives must not strand the
// NDJSON producer goroutine with the HTTP body open.
func TestOllamaFirstEventCancelDoesNotLeakGoroutineOrBody(t *testing.T) {
	gate := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-gate:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(gate)

	transport := &trackingTransport{base: http.DefaultTransport}
	p, err := NewOllamaNative(Options{
		Name:       "leak-ollama",
		BaseURL:    server.URL,
		HTTPClient: &http.Client{Transport: transport},
	})
	if err != nil {
		t.Fatalf("NewOllamaNative: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := p.Chat(ctx, schema.ChatRequest{
			Model:    "test-model",
			Stream:   true,
			Messages: []schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}},
		})
		done <- err
	}()

	transport.waitBody(t)
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Chat error = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Chat did not return after the context was cancelled")
	}
	transport.waitBodyClosed(t)
}

// bufio.Scanner's 1 MiB cap failed an NDJSON stream whose single chunk — a
// large tool call, or a model echoing a big blob — exceeded it.
func TestOllamaStreamReadsLineOver1MiB(t *testing.T) {
	big := strings.Repeat("y", 2*1024*1024)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		writeLine := func(v any) {
			raw, err := json.Marshal(v)
			if err != nil {
				t.Errorf("marshal chunk: %v", err)
				return
			}
			_, _ = w.Write(append(raw, '\n'))
		}
		writeLine(map[string]any{"message": map[string]any{"content": big}, "done": false})
		writeLine(map[string]any{"done": true, "done_reason": "stop"})
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	events, err := p.Chat(t.Context(), schema.ChatRequest{
		Model:    "test-model",
		Stream:   true,
		Messages: []schema.ChatMessage{{Role: schema.RoleUser, Content: "hi"}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}

	var answer string
	var done schema.ChatEvent
	for {
		ev, ok := recvEvent(t, events)
		if !ok {
			t.Fatal("channel closed before a Done event")
		}
		if ev.Type == schema.ChatEventError {
			t.Fatalf("unexpected error event: %v", ev.Err)
		}
		if ev.Type == schema.ChatEventDelta && ev.Kind == schema.DeltaAnswer {
			answer += ev.Delta
		}
		if ev.Type == schema.ChatEventDone {
			done = ev
			break
		}
	}
	if len(answer) != len(big) {
		t.Fatalf("answer length = %d, want %d (truncated or errored)", len(answer), len(big))
	}
	if done.FinishReason != "stop" {
		t.Errorf("FinishReason = %q, want stop", done.FinishReason)
	}
}
