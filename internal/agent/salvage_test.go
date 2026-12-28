package agent

import (
	"context"
	"testing"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

func newSalvageRunner(t *testing.T, p *agenttest.ScriptedProvider, executed *[]string) *Runner {
	t.Helper()
	reg := registry.New()
	reg.Register(registry.Tool{
		Name: "noop.tool", Description: "does nothing", Risk: registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			*executed = append(*executed, "noop.tool")
			return registry.ToolResult{Summary: "ok"}, nil
		},
	})
	r := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), newTestState(t), "test-model")
	r.NativeTools = true
	r.SetForceClass(string(ClassQuestion))
	return r
}

// A weak model that writes its tool call as OpenAI-style prose JSON must have
// the call executed, not shown to the user as the final answer.
func TestSalvageProseToolCallFlatShape(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"name": "noop.tool", "arguments": {}}`,
			"all done",
		},
		FinishReasons: []string{"stop", "stop"},
	}
	var executed []string
	r := newSalvageRunner(t, p, &executed)

	if err := r.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(executed) != 1 {
		t.Fatalf("tool executed %d times, want 1 (prose tool call was not salvaged)", len(executed))
	}
}

// The marshal envelope shape emitted as text must salvage too.
func TestSalvageProseToolCallEnvelopeShape(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`{"action": {"type": "tool_call", "tool": "noop.tool", "args": {}}}`,
			"all done",
		},
		FinishReasons: []string{"stop", "stop"},
	}
	var executed []string
	r := newSalvageRunner(t, p, &executed)

	if err := r.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(executed) != 1 {
		t.Fatalf("tool executed %d times, want 1 (envelope tool call was not salvaged)", len(executed))
	}
}

// A model emitting Hermes-style XML (the live qwen3.8/LM Studio failure)
// must have the call executed, not shown to the user as markup.
func TestSalvageProseToolCallXMLShape(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses: []string{
			`<tool_call><function=noop.tool><parameter=path>src/hello.go</parameter></function></tool_call>`,
			"all done",
		},
		FinishReasons: []string{"stop", "stop"},
	}
	var executed []string
	r := newSalvageRunner(t, p, &executed)

	if err := r.Run(context.Background(), "do the thing"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(executed) != 1 {
		t.Fatalf("tool executed %d times, want 1 (XML tool call was not salvaged)", len(executed))
	}
}

// Prose without a tool call must keep the existing accept-as-answer path.
func TestSalvageLeavesPlainProseAlone(t *testing.T) {
	p := &agenttest.ScriptedProvider{
		Responses:     []string{"the answer is 42"},
		FinishReasons: []string{"stop"},
	}
	var executed []string
	r := newSalvageRunner(t, p, &executed)

	if err := r.Run(context.Background(), "what is the answer"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(executed) != 0 {
		t.Fatalf("plain prose triggered %d tool executions, want 0", len(executed))
	}
}

func TestSalvageTextToolCallsUnit(t *testing.T) {
	reg := registry.New()
	reg.Register(registry.Tool{
		Name: "noop.tool", Description: "does nothing", Risk: registry.RiskReadOnly,
		Handler: func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
			return registry.ToolResult{Summary: "ok"}, nil
		},
	})
	r := NewRunner(nil, reg, policy.NewEngine(&config.Config{}, nil), newTestState(t), "m")

	cases := []struct {
		name     string
		text     string
		wantCall bool
		wantArgs string
	}{
		{"flat shape", `{"name": "noop.tool", "arguments": {"a": 1}}`, true, `{"a": 1}`},
		{"qwen tool_name shape", `<tool_call>` + "\n" + `{"tool_name": "noop.tool", "arguments": {"a": 1}}]` + "\n" + `</parameter>` + "\n" + `</function>` + "\n" + `</tool_call>`, true, `{"a": 1}`},
		{"nested function shape", `{"function": {"name": "noop.tool", "arguments": {"a": 2}}}`, true, `{"a": 2}`},
		{"arguments as JSON string", `{"name": "noop.tool", "arguments": "{\"a\": 3}"}`, true, `{"a": 3}`},
		{"tool_calls wrapper", `{"tool_calls": [{"name": "noop.tool", "arguments": {}}]}`, true, `{}`},
		{"tool/args shape", `{"tool": "noop.tool", "args": {"a": 4}}`, true, `{"a": 4}`},
		{"prose around the JSON", "Let me check.\n" + `{"name": "noop.tool", "arguments": {}}`, true, `{}`},
		{"hermes XML in tool_call block", `<tool_call><function=noop.tool><parameter=path>src/hello.go</parameter></function></tool_call>`, true, `{"path":"src/hello.go"}`},
		{"hermes XML without tool_call wrapper", `<function=noop.tool><parameter=path>src/hello.go</parameter></function>`, true, `{"path":"src/hello.go"}`},
		{"hermes XML zero parameters", `<tool_call><function=noop.tool></function></tool_call>`, true, `{}`},
		{"hermes XML unterminated parameter", `<tool_call> <function=noop.tool> <parameter=path> src/hello.go   </tool_call>`, true, `{"path":"src/hello.go"}`},
		{"hermes XML keeps JSON value types", `<function=noop.tool><parameter=count>5</parameter></function>`, true, `{"count":5}`},
		{"mangled = separator", `<tool_call><function=noop=tool><parameter=path>src/hello.go</parameter></function></tool_call>`, true, `{"path":"src/hello.go"}`},
		{"mangled / separator", `<tool_call><function=noop/tool><parameter=path>src/hello.go</parameter></function></tool_call>`, true, `{"path":"src/hello.go"}`},
		{"bare argument tags", `<tool_call><function=noop.tool><path>src/big.go</path></function></tool_call>`, true, `{"path":"src/big.go"}`},
		{"tool-name-keyed JSON", `<tool_call>` + "\n" + `{"noop.tool": {"path": "DIAG.txt"}}` + "\n" + `</tool_call>`, true, `{"path": "DIAG.txt"}`},
		{"JSON body inside function tags", `<tool_call><function=noop.tool>{"path": "src/big.go"}</function></tool_call>`, true, `{"path": "src/big.go"}`},
		{"unknown tool is not salvaged", `{"name": "does.not.exist", "arguments": {}}`, false, ""},
		{"unknown XML tool is not salvaged", `<function=does.not.exist><parameter=a>1</parameter></function>`, false, ""},
		{"plain prose", "no JSON here at all", false, ""},
		{"JSON but not a tool call", `{"answer": "42"}`, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls, ok := r.salvageTextToolCalls(tc.text)
			if ok != tc.wantCall {
				t.Fatalf("salvageTextToolCalls ok = %v, want %v (calls: %+v)", ok, tc.wantCall, calls)
			}
			if !ok {
				return
			}
			if len(calls) != 1 || calls[0].Name != "noop.tool" {
				t.Fatalf("calls = %+v, want one noop.tool call", calls)
			}
			if calls[0].ID == "" {
				t.Fatal("salvaged call needs a synthesized ID for the tool-result message")
			}
			if string(calls[0].Args) != tc.wantArgs {
				t.Fatalf("args = %s, want %s", calls[0].Args, tc.wantArgs)
			}
		})
	}
}

// closeTag builds a closing markup tag; the tests spell the example out
// without embedding the tags literally.
func closeTag(name string) string { return "\x3c/" + name + ">" }

func TestBrokenToolMarkupIsRecognised(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{
			"spec example",
			"<｜DSML｜ invoke name=\"read\" string=\"true\">/home/user/ff95c75b6acbdd41" +
				closeTag("｜DSML｜ parameter") + "\n" +
				closeTag("｜DSML｜ invoke") + "\n" +
				closeTag("｜DSML｜ calls"),
		},
		{"lone closing calls", closeTag("｜DSML｜ calls")},
		{
			"plain bar form",
			"<|DSML| invoke name=\"read\" string=\"true\">/home/user/ff95c75b6acbdd41" +
				closeTag("|DSML| parameter") + "\n" +
				closeTag("|DSML| invoke") + "\n" +
				closeTag("|DSML| calls"),
		},
		{"unclosed tool_call with cut JSON", "<tool_call>\n{\"name\": \"file.read\", \"arguments\": {\"path\": \"src/"},
		{"function_calls only block", "<function_calls>\n" + closeTag("function_calls")},
		{"lone closing function_calls", closeTag("function_calls")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if !isBrokenToolMarkup(tc.text) {
				t.Errorf("isBrokenToolMarkup(%q) = false, want true", tc.text)
			}
		})
	}
}

func TestAnAnswerIsNotBrokenToolMarkup(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{"plain prose", "The parse fix is in salvage.go and the tests pass."},
		{"prose naming a DSML tag", "The provider sent a message shaped like <｜DSML｜ invoke name=\"read\"> in the middle of an answer."},
		{
			"fenced example alone",
			"```\n<｜DSML｜ invoke name=\"read\">/home/user/x" +
				closeTag("｜DSML｜ parameter") + "\n" +
				closeTag("｜DSML｜ calls") + "\n```",
		},
		{"HTML answer with no marker", "<div class=\"note\">Everything checks out.</div>"},
		{
			"answer after a closed function_calls block",
			"<function_calls>\n" + closeTag("function_calls") + "\nThe fix is in runner.go.",
		},
		{
			"answer after a closed tool_call block",
			"<tool_call>x" + closeTag("tool_call") + " and then the answer is 42.",
		},
		{
			"prose before markup",
			"Here is my note.\n<function_calls>\n" + closeTag("function_calls"),
		},
		{
			"prose after a closed DSML block",
			"<｜DSML｜ invoke name=\"read\">/home/user/x" + closeTag("｜DSML｜ invoke") +
				" the fix is in runner.go",
		},
		{"empty string", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if isBrokenToolMarkup(tc.text) {
				t.Errorf("isBrokenToolMarkup(%q) = true, want false", tc.text)
			}
		})
	}
}
