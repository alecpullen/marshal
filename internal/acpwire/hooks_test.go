package acpwire

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestHooksJSON(t *testing.T) {
	disabled := false
	req := HooksParams{
		SessionID: "s1",
		Request: HooksRequest{
			Action:    "save",
			Source:    "project",
			Scope:     "project",
			Revision:  "rev-1",
			EventJSON: `{"version":1,"event":"post_tool_use"}`,
			Definition: &HookDefinition{
				ID: "fmt", Event: "post_tool_use", Command: "x.sh",
				Paths: []string{"**/*.go"}, Enabled: &disabled,
			},
			HookSelections: []HookSelection{{Source: "project", ID: "fmt", Fingerprint: "fp", Decision: "approve"}},
		},
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var back HooksParams
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(req, back) {
		t.Fatalf("round trip = %#v, want %#v\n%s", back, req, raw)
	}
	// Disabled false must survive; the event document travels as text.
	if back.Request.Definition.Enabled == nil || *back.Request.Definition.Enabled {
		t.Fatalf("enabled = %v, want known false", back.Request.Definition.Enabled)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(back.Request.EventJSON), &doc); err != nil {
		t.Fatalf("eventJson is not a JSON document: %v", err)
	}
	if back.Request.HookSelections[0].Fingerprint != "fp" {
		t.Fatalf("selection fingerprint lost: %+v", back.Request.HookSelections)
	}

	zero := 0
	reply := HooksReply{
		Enabled: true, MaxContinuations: 1,
		Result: &HookResult{Matched: true, ExitCode: &zero},
	}
	out, err := json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(out, &obj); err != nil {
		t.Fatal(err)
	}
	result := obj["result"].(map[string]any)
	if result["exitCode"].(float64) != 0 {
		t.Fatalf("zero exit collapsed: %s", out)
	}
	if _, present := result["durationMs"]; present {
		t.Fatalf("absent duration must stay absent: %s", out)
	}
	if _, present := result["reason"]; present {
		t.Fatalf("empty optional field was emitted: %s", out)
	}
	var replyBack HooksReply
	if err := json.Unmarshal(out, &replyBack); err != nil {
		t.Fatal(err)
	}
	if replyBack.Result.ExitCode == nil || *replyBack.Result.ExitCode != 0 || replyBack.Result.DurationMS != nil {
		t.Fatalf("reply round trip = %+v", replyBack.Result)
	}
}

func TestHookLegacyJSON(t *testing.T) {
	prompt, err := json.Marshal(TrustPromptResult{Dir: "/p", InPlace: true})
	if err != nil {
		t.Fatal(err)
	}
	if string(prompt) != `{"dir":"/p","inPlace":true}` {
		t.Fatalf("trust prompt extension changed legacy JSON: %s", prompt)
	}
	status, err := json.Marshal(TrustStatus{Root: "/p", HasConfig: true})
	if err != nil {
		t.Fatal(err)
	}
	if string(status) != `{"root":"/p","hasConfig":true,"trusted":false}` {
		t.Fatalf("trust status extension changed legacy JSON: %s", status)
	}
	decide, err := json.Marshal(TrustDecideParams{SessionID: "s", Dir: "/p", Decision: TrustPermanent})
	if err != nil {
		t.Fatal(err)
	}
	if string(decide) != `{"sessionId":"s","dir":"/p","decision":"trust_permanent"}` {
		t.Fatalf("trust decide extension changed legacy JSON: %s", decide)
	}
	accept, err := json.Marshal(TrustAcceptParams{SessionID: "s", Fingerprint: "fp", Decision: TrustPermanent})
	if err != nil {
		t.Fatal(err)
	}
	if string(accept) != `{"sessionId":"s","fingerprint":"fp","decision":"trust_permanent"}` {
		t.Fatalf("trust accept extension changed legacy JSON: %s", accept)
	}
	projectAccept, err := json.Marshal(ProjectTrustAcceptParams{Fingerprint: "fp", Decision: TrustDecline})
	if err != nil {
		t.Fatal(err)
	}
	if string(projectAccept) != `{"fingerprint":"fp","decision":"dont_trust"}` {
		t.Fatalf("project trust accept extension changed legacy JSON: %s", projectAccept)
	}
	node, err := json.Marshal(WireNode{ID: "turn:1", Kind: "turn", Version: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	if string(node) != `{"id":"turn:1","kind":"turn","version":"abc"}` {
		t.Fatalf("turn node extension changed legacy JSON: %s", node)
	}
	step, err := json.Marshal(WireNode{ID: "n", Kind: "step", Step: &WireStep{Headline: "h"}})
	if err != nil {
		t.Fatal(err)
	}
	if string(step) != `{"id":"n","kind":"step","step":{"headline":"h"}}` {
		t.Fatalf("step node changed: %s", step)
	}
}
