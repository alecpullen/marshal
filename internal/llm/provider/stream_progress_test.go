package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"marshal/internal/llm/schema"
)

// collectEvents reads every event until the channel closes, bounded by recvEvent's
// timeout, so a channel or goroutine bug fails the test instead of hanging.
func collectEvents(t *testing.T, events <-chan schema.ChatEvent) []schema.ChatEvent {
	t.Helper()
	var out []schema.ChatEvent
	for {
		ev, ok := recvEvent(t, events)
		if !ok {
			return out
		}
		out = append(out, ev)
	}
}

// recvNonProgress reads the next event that is not a progress event. Progress
// events ride alongside argument pieces and heartbeats and carry no content, so
// tests asserting event sequences skip them.
func recvNonProgress(t *testing.T, events <-chan schema.ChatEvent) (schema.ChatEvent, bool) {
	t.Helper()
	for {
		ev, ok := recvEvent(t, events)
		if !ok || ev.Type != schema.ChatEventProgress {
			return ev, ok
		}
	}
}

func TestOpenAICompatibleEmitsProgressForToolArgs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"file.write","arguments":"{\"path\":"}}]}}]}` + "\n\n" +
				`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"a.go\","}}]}}]}` + "\n\n" +
				`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"content\":\"x\"}"}}]}}]}` + "\n\n" +
				"data: [DONE]\n\n",
		))
	}))
	defer server.Close()

	p := newTestProvider(t, server.URL)
	events, err := p.Chat(t.Context(), chatReq(true))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	got := collectEvents(t, events)

	var progress []schema.ChatEvent
	for _, ev := range got {
		if ev.Type == schema.ChatEventProgress {
			progress = append(progress, ev)
		}
	}
	if len(progress) != 3 {
		t.Fatalf("progress events = %d, want 3: %+v", len(progress), got)
	}
	prev := 0
	for i, ev := range progress {
		if ev.ToolName != "file.write" {
			t.Errorf("progress[%d].ToolName = %q, want file.write", i, ev.ToolName)
		}
		if ev.ToolArgBytes <= prev {
			t.Errorf("progress[%d].ToolArgBytes = %d, want growing past %d", i, ev.ToolArgBytes, prev)
		}
		prev = ev.ToolArgBytes
	}

	last := got[len(got)-1]
	if last.Type != schema.ChatEventDone {
		t.Fatalf("last event = %+v, want done", last)
	}
	if len(last.ToolCalls) != 1 || last.ToolCalls[0].Name != "file.write" {
		t.Fatalf("ToolCalls = %+v, want one file.write call", last.ToolCalls)
	}
	if string(last.ToolCalls[0].Args) != `{"path":"a.go","content":"x"}` {
		t.Errorf("Args = %s, want the complete argument JSON", last.ToolCalls[0].Args)
	}
}

func TestOpenAICompatibleEmitsProgressForHeartbeat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			": keepalive\n\n" +
				`data: {"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}` + "\n\n" +
				"data: [DONE]\n\n",
		))
	}))
	defer server.Close()

	p := newTestProvider(t, server.URL)
	events, err := p.Chat(t.Context(), chatReq(true))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	got := collectEvents(t, events)

	var progress int
	for _, ev := range got {
		if ev.Type == schema.ChatEventProgress {
			progress++
		}
	}
	if progress != 2 {
		t.Fatalf("progress events = %d, want 2 (keepalive + usage-only chunk): %+v", progress, got)
	}
}

func TestAnthropicEmitsProgressForInputJSONAndPing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"event: message_start\n" +
				`data: {"type":"message_start","message":{"usage":{"input_tokens":1}}}` + "\n\n" +
				"event: content_block_start\n" +
				`data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"file.write"}}` + "\n\n" +
				"event: content_block_delta\n" +
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"path\":"}}` + "\n\n" +
				"event: ping\n" +
				`data: {"type":"ping"}` + "\n\n" +
				"event: content_block_delta\n" +
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"\"a.go\"}"}}` + "\n\n" +
				"event: content_block_stop\n" +
				`data: {"type":"content_block_stop","index":0}` + "\n\n" +
				"event: message_delta\n" +
				`data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":1}}` + "\n\n" +
				"event: message_stop\n" +
				`data: {"type":"message_stop"}` + "\n\n",
		))
	}))
	defer server.Close()

	p := newTestAnthropic(t, server.URL)
	events, err := p.Chat(t.Context(), chatReq(true))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	got := collectEvents(t, events)

	var argProgress, pings []schema.ChatEvent
	for _, ev := range got {
		if ev.Type != schema.ChatEventProgress {
			continue
		}
		if ev.ToolName == "" {
			pings = append(pings, ev)
		} else {
			argProgress = append(argProgress, ev)
		}
	}
	if len(argProgress) != 2 {
		t.Fatalf("argument progress events = %d, want 2: %+v", len(argProgress), got)
	}
	for i, ev := range argProgress {
		if ev.ToolName != "file.write" {
			t.Errorf("argProgress[%d].ToolName = %q, want file.write", i, ev.ToolName)
		}
	}
	if argProgress[0].ToolArgBytes >= argProgress[1].ToolArgBytes {
		t.Errorf("ToolArgBytes did not grow: %d then %d", argProgress[0].ToolArgBytes, argProgress[1].ToolArgBytes)
	}
	if len(pings) != 1 {
		t.Fatalf("heartbeat progress events = %d, want 1 from ping", len(pings))
	}
	if pings[0].ToolArgBytes != 0 {
		t.Errorf("ping ToolArgBytes = %d, want 0", pings[0].ToolArgBytes)
	}
}

func TestResponsesEmitsProgressForArgumentDeltas(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`event: response.output_item.added
data: {"type":"response.output_item.added","output_index":1,"item":{"type":"function_call","call_id":"call_1","name":"file.write"}}

event: response.function_call_arguments.delta
data: {"type":"response.function_call_arguments.delta","output_index":1,"delta":"{\"path\":"}

event: response.function_call_arguments.delta
data: {"type":"response.function_call_arguments.delta","output_index":1,"delta":"\"a.go\"}"}

event: response.completed
data: {"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}

`))
	}))
	defer server.Close()

	p, err := NewOpenAICompatible(Options{Name: "opencode-go", BaseURL: server.URL})
	if err != nil {
		t.Fatalf("NewOpenAICompatible returned error: %v", err)
	}
	req := chatReq(true)
	req.Model = "grok-4.7"
	events, err := p.responsesChat(t.Context(), req)
	if err != nil {
		t.Fatalf("responsesChat returned error: %v", err)
	}
	got := collectEvents(t, events)

	var progress []schema.ChatEvent
	for _, ev := range got {
		if ev.Type == schema.ChatEventProgress {
			progress = append(progress, ev)
		}
	}
	if len(progress) != 2 {
		t.Fatalf("progress events = %d, want 2: %+v", len(progress), got)
	}
	for i, ev := range progress {
		if ev.ToolName != "file.write" {
			t.Errorf("progress[%d].ToolName = %q, want file.write", i, ev.ToolName)
		}
		if ev.ToolArgBytes == 0 {
			t.Errorf("progress[%d].ToolArgBytes = 0, want the cumulative argument bytes", i)
		}
	}
	if progress[0].ToolArgBytes >= progress[1].ToolArgBytes {
		t.Errorf("ToolArgBytes did not grow: %d then %d", progress[0].ToolArgBytes, progress[1].ToolArgBytes)
	}
}

func TestChatTextIgnoresProgress(t *testing.T) {
	p := &scriptedStub{events: []schema.ChatEvent{
		{Type: schema.ChatEventProgress, ToolName: "file.write", ToolArgBytes: 4},
		{Type: schema.ChatEventDelta, Delta: "hel"},
		{Type: schema.ChatEventProgress, ToolName: "file.write", ToolArgBytes: 9},
		{Type: schema.ChatEventDelta, Delta: "lo"},
		{Type: schema.ChatEventProgress},
		{Type: schema.ChatEventDone},
	}}
	got, err := ChatText(context.Background(), p, schema.ChatRequest{Model: "m"})
	if err != nil || got != "hello" {
		t.Fatalf("ChatText = %q, %v", got, err)
	}
}

func TestOllamaNativeEmitsProgressForToolArgs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(
			`{"message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"file.write","arguments":{"path":"a.go"}}}]},"done":false}` + "\n" +
				`{"message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"file.write","arguments":{"path":"a.go","content":"x"}}}]},"done":false}` + "\n" +
				`{"message":{"role":"assistant","content":"","tool_calls":[{"function":{"name":"file.write","arguments":{"path":"a.go","content":"xyz"}}}]},"done":false}` + "\n" +
				`{"message":{"role":"assistant","content":""},"done":true,"done_reason":"stop","prompt_eval_count":1,"eval_count":1}` + "\n",
		))
	}))
	defer server.Close()

	p := newTestOllama(t, server.URL)
	events, err := p.Chat(t.Context(), chatReq(true))
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	got := collectEvents(t, events)

	var progress []schema.ChatEvent
	for _, ev := range got {
		if ev.Type == schema.ChatEventProgress {
			progress = append(progress, ev)
		}
	}
	if len(progress) != 3 {
		t.Fatalf("progress events = %d, want 3 (one per cumulative snapshot): %+v", len(progress), got)
	}
	prev := 0
	for i, ev := range progress {
		if ev.ToolName != "file.write" {
			t.Errorf("progress[%d].ToolName = %q, want file.write", i, ev.ToolName)
		}
		if ev.ToolArgBytes <= prev {
			t.Errorf("progress[%d].ToolArgBytes = %d, want growing past %d", i, ev.ToolArgBytes, prev)
		}
		prev = ev.ToolArgBytes
	}

	last := got[len(got)-1]
	if last.Type != schema.ChatEventDone {
		t.Fatalf("last event = %+v, want done", last)
	}
	if len(last.ToolCalls) != 1 || last.ToolCalls[0].Name != "file.write" {
		t.Fatalf("ToolCalls = %+v, want one file.write call", last.ToolCalls)
	}
}
