package hooks

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"marshal/internal/app/config"
)

func TestPayloadAccess(t *testing.T) {
	pre := Entry{
		Key:  Key{Source: "project", ID: "check"},
		Meta: Metadata{Event: EventPostToolUse},
		Definition: config.HookDefinition{
			ID:         "check",
			Event:      EventPostToolUse,
			Command:    "echo ok",
			DataAccess: "summary",
		},
	}
	full := pre
	full.Definition.DataAccess = "full"

	secret := "sk-abcdefghijklmnopqrstuvwx"
	args := json.RawMessage(`{"path":"src/a.go","command":"echo ` + secret + `","content":"BODY_TEXT"}`)
	code := 1
	dur := int64(12)
	in := Input{
		Event:     EventPostToolUse,
		SessionID: "s1",
		WorkDir:   "/project",
		ToolName:  "file.edit",
		Args:      args,
		Result: &Result{
			Success:       false,
			DurationMS:    &dur,
			ExitCode:      &code,
			Error:         "failed with " + secret,
			Output:        "OUTPUT_BODY",
			ModifiedFiles: []string{"src/a.go"},
		},
	}

	rawSummary, err := payload(pre, in)
	if err != nil {
		t.Fatalf("payload summary: %v", err)
	}
	var summary map[string]any
	if err := json.Unmarshal(rawSummary, &summary); err != nil {
		t.Fatal(err)
	}
	summaryText := string(rawSummary)
	if strings.Contains(summaryText, "BODY_TEXT") {
		t.Fatalf("summary leaked the argument body: %s", summaryText)
	}
	if strings.Contains(summaryText, "OUTPUT_BODY") {
		t.Fatalf("summary leaked tool output: %s", summaryText)
	}
	if strings.Contains(summaryText, secret) {
		t.Fatalf("summary leaked a secret: %s", summaryText)
	}
	argsMap, ok := summary["args"].(map[string]any)
	if !ok || argsMap["path"] != "src/a.go" {
		t.Fatalf("summary args = %#v, want path retained", summary["args"])
	}
	if _, ok := argsMap["content"]; ok {
		t.Fatalf("summary args carried body key: %#v", argsMap)
	}
	resultMap, ok := summary["result"].(map[string]any)
	if !ok || resultMap["success"] != false {
		t.Fatalf("summary result = %#v", summary["result"])
	}
	if _, ok := resultMap["output"]; ok {
		t.Fatalf("summary result carried output: %#v", resultMap)
	}

	rawFull, err := payload(full, in)
	if err != nil {
		t.Fatalf("payload full: %v", err)
	}
	var fullMap map[string]any
	if err := json.Unmarshal(rawFull, &fullMap); err != nil {
		t.Fatal(err)
	}
	fullArgs, ok := fullMap["args"].(map[string]any)
	if !ok || fullArgs["content"] != "BODY_TEXT" {
		t.Fatalf("full args = %#v, want body", fullMap["args"])
	}
	fullResult, ok := fullMap["result"].(map[string]any)
	if !ok || fullResult["output"] != "OUTPUT_BODY" {
		t.Fatalf("full result = %#v, want output", fullMap["result"])
	}

	// Completion: summary omits the draft; full includes it; legacy completion
	// entries get only the old context fields plus version.
	turnSummary := Entry{
		Key:  Key{Source: "project", ID: "contract"},
		Meta: Metadata{Event: EventTurnEnd},
		Definition: config.HookDefinition{
			ID: "contract", Event: EventTurnEnd, Command: "echo ok", DataAccess: "summary",
		},
	}
	turnFull := turnSummary
	turnFull.Definition.DataAccess = "full"
	turnIn := Input{
		Event:            EventTurnEnd,
		SessionID:        "s1",
		WorkDir:          "/project",
		ProposedResponse: "DRAFT_ANSWER",
		Changes:          &Changes{ModifiedFiles: []string{"a.go"}, LastStep: intp(4)},
		Verification:     &Verification{Status: "passed"},
		Continuation:     &Continuation{Used: 0, Limit: 1},
	}
	rawTurnSummary, err := payload(turnSummary, turnIn)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawTurnSummary), "DRAFT_ANSWER") {
		t.Fatalf("summary turn_end leaked the draft: %s", rawTurnSummary)
	}
	if !strings.Contains(string(rawTurnSummary), `"changes"`) || !strings.Contains(string(rawTurnSummary), `"verification"`) {
		t.Fatalf("summary turn_end missing fields: %s", rawTurnSummary)
	}
	rawTurnFull, err := payload(turnFull, turnIn)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawTurnFull), "DRAFT_ANSWER") {
		t.Fatalf("full turn_end missing draft: %s", rawTurnFull)
	}

	legacyTurn := Entry{
		Key:    Key{Source: "project", ID: "legacy"},
		Legacy: true,
		Meta:   Metadata{Event: EventTurnEnd},
		Definition: config.HookDefinition{
			Event: EventTurnEnd, Command: "echo legacy", DataAccess: "summary",
		},
	}
	rawLegacy, err := payload(legacyTurn, turnIn)
	if err != nil {
		t.Fatal(err)
	}
	var legacyMap map[string]any
	if err := json.Unmarshal(rawLegacy, &legacyMap); err != nil {
		t.Fatal(err)
	}
	if legacyMap["version"] != float64(1) || legacyMap["event"] != EventTurnEnd || legacyMap["session_id"] != "s1" {
		t.Fatalf("legacy completion payload = %#v", legacyMap)
	}
	for _, forbidden := range []string{"proposed_response", "changes", "verification", "continuation"} {
		if _, ok := legacyMap[forbidden]; ok {
			t.Fatalf("legacy completion payload carried %q: %#v", forbidden, legacyMap)
		}
	}
}

func TestHookStreams(t *testing.T) {
	script := writeHookScript(t, `#!/bin/sh
i=0
while [ $i -lt 3000 ]; do printf 'oooooooooooooooooooooooooooooooo\n'; i=$((i+1)); done
i=0
while [ $i -lt 3000 ]; do printf 'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee\n' >&2; i=$((i+1)); done
exit 0
`)
	res, err := runProcess(context.Background(), "", script, nil)
	if err != nil {
		t.Fatalf("runProcess flooding both pipes: %v", err)
	}
	if !res.StdoutOverflow || !res.StderrOverflow {
		t.Fatalf("overflow flags = stdout:%v stderr:%v, want both true", res.StdoutOverflow, res.StderrOverflow)
	}
	if len(res.Stdout) != 65536 || len(res.Stderr) != 65536 {
		t.Fatalf("captured sizes = stdout:%d stderr:%d, want 65536 each", len(res.Stdout), len(res.Stderr))
	}
}

func TestDecodeStrictness(t *testing.T) {
	entry := Entry{
		Key:  Key{Source: "project", ID: "check"},
		Meta: Metadata{Event: EventPreToolUse},
		Definition: config.HookDefinition{
			Event: EventPreToolUse, Command: "echo ok", DataAccess: "full",
		},
	}
	// Empty and {} pass.
	if out, err := decode(entry, nil); err != nil || out.Decision != DecisionAllow {
		t.Fatalf("empty decode = %+v, %v", out, err)
	}
	if out, err := decode(entry, []byte("  {}  ")); err != nil || out.Decision != DecisionAllow {
		t.Fatalf("{} decode = %+v, %v", out, err)
	}
	// Valid block with reason.
	if out, err := decode(entry, []byte(`{"decision":"block","reason":"no"}`)); err != nil || out.Decision != DecisionBlock || out.Reason != "no" {
		t.Fatalf("block decode = %+v, %v", out, err)
	}
	bad := []string{
		`null`,
		`[]`,
		`{"decision":"block"}`,
		`{"decision":"nope"}`,
		`{"decision":"allow","decision":"block"}`,
		`{"continue":true}`,
		`{"continue":true,"message":"x"}`,
		`{"decision":"block","reason":"x"}{"message":"trailing"}`,
		`{"rewrite":"nope"}`,
		`{"decision":"block","reason":"x","rewrite":{}}`,
		"{\"message\":\"bad utf8 \xff\"}",
		`{"continue":"yes"}`,
	}
	for _, s := range bad {
		if out, err := decode(entry, []byte(s)); err == nil {
			t.Fatalf("decode(%q) = %+v, want error", s, out)
		}
	}
}

func FuzzHookResponse(f *testing.F) {
	seeds := [][]byte{
		[]byte(`null`),
		[]byte(``),
		[]byte(`{}`),
		[]byte(`{"decision":"allow"}`),
		[]byte(`{"decision":"allow","decision":"block"}`),
		[]byte(`{"decision":"block","reason":"stop"}`),
		[]byte(`{"continue":true,"message":"check tests"}`),
		[]byte(`{"message":"feedback"}`),
		[]byte(`{"rewrite":"not-an-object"}`),
		[]byte(`{"rewrite":{"a":1},"decision":"block","reason":"x"}`),
		[]byte(`{"decision":"block","reason":"x"}{"continue":true,"message":"y"}`),
		[]byte(`{"message":"` + strings.Repeat("a", 70000) + `"}`),
		[]byte(`{"decision":"block","reason":"` + strings.Repeat("é", 30000) + `"}`),
	}
	for _, s := range seeds {
		f.Add(s)
	}
	pre := Entry{
		Key:  Key{Source: "project", ID: "check"},
		Meta: Metadata{Event: EventPreToolUse},
		Definition: config.HookDefinition{
			Event: EventPreToolUse, Command: "echo ok", DataAccess: "full",
		},
	}
	turn := Entry{
		Key:  Key{Source: "project", ID: "turn"},
		Meta: Metadata{Event: EventTurnEnd},
		Definition: config.HookDefinition{
			Event: EventTurnEnd, Command: "echo ok", DataAccess: "summary",
		},
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<16 {
			return
		}
		_, _ = decode(pre, data)
		_, _ = decode(turn, data)
	})
}
