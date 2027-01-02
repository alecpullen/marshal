package contract

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestHookWire pins the hook management contract: the same public shapes
// internal/acpwire/hooks.go encodes, including known false, zero versus
// unknown exit, the event document as text, fingerprint decisions and
// structured action errors.
func TestHookWire(t *testing.T) {
	disabled := false
	req := HooksRequest{
		Action:    "save",
		Source:    "project",
		ID:        "fmt",
		Scope:     "personal_project",
		Revision:  "rev-1",
		TurnID:    "turn-4",
		EventJSON: `{"version":1,"event":"post_tool_use","tool_name":"file.edit"}`,
		Definition: &HookDefinition{
			ID:          "fmt",
			Name:        "Format Go files",
			Description: "Format after edits.",
			Event:       "post_tool_use",
			Matcher:     "file.edit|file.write",
			Command:     ".marshal/hooks/format.sh",
			DataAccess:  "summary",
			OnError:     "warn",
			Paths:       []string{"**/*.go"},
			Exclude:     []string{"vendor/**"},
			TimeoutMS:   intPtr(3000),
			Enabled:     &disabled,
		},
		Enabled:          &disabled,
		Visibility:       "normal",
		MaxContinuations: intPtr(1),
		HookSelections: []HookSelection{
			{Source: "project", ID: "fmt", Fingerprint: "fp-1", Decision: "approve"},
			{Source: "global", ID: "lint", Fingerprint: "fp-2", Decision: "decline"},
		},
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var back HooksRequest
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(req, back) {
		t.Fatalf("round trip = %#v, want %#v\n%s", back, req, raw)
	}
	if back.Definition.Enabled == nil || *back.Definition.Enabled {
		t.Fatalf("enabled = %v, want known false", back.Definition.Enabled)
	}
	if back.Enabled == nil || *back.Enabled {
		t.Fatalf("request enabled = %v, want known false", back.Enabled)
	}
	if back.HookSelections[0].Fingerprint != "fp-1" || back.HookSelections[0].Decision != "approve" ||
		back.HookSelections[1].Decision != "decline" {
		t.Fatalf("selections lost: %+v", back.HookSelections)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(back.EventJSON), &doc); err != nil {
		t.Fatalf("eventJson is not a JSON document: %v", err)
	}
	if doc["event"] != "post_tool_use" {
		t.Fatalf("eventJson = %v", doc)
	}

	zero := 0
	unknown := HooksReply{
		Enabled:          true,
		MaxContinuations: 1,
		ErrorCode:        "denied",
		Reason:           "a containerized agent cannot manage hooks",
		Result:           &HookResult{Matched: true, ExitCode: &zero},
	}
	out, err := json.Marshal(unknown)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(out, &obj); err != nil {
		t.Fatal(err)
	}
	if obj["errorCode"] != "denied" || obj["reason"] == "" {
		t.Fatalf("structured error lost: %s", out)
	}
	result := obj["result"].(map[string]any)
	if result["exitCode"].(float64) != 0 {
		t.Fatalf("zero exit collapsed: %s", out)
	}
	if _, present := result["durationMs"]; present {
		t.Fatalf("unknown duration must stay absent: %s", out)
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

	// HookInfo carries source-qualified identity and the reviewable fields.
	info := HookInfo{
		Source: "project", ID: "fmt", State: "needs_approval", Approval: "pending",
		Fingerprint: "fp-1", Configured: true, Effective: false,
		Settings:   []string{"enabled"},
		Definition: HookDefinition{ID: "fmt", Event: "post_tool_use", Command: "./fmt.sh"},
		Previous:   &HookDefinition{ID: "fmt", Event: "post_tool_use", Command: "./old.sh"},
		LastResult: &HookResult{Matched: true, Decision: "allow"},
	}
	infoRaw, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var infoBack HookInfo
	if err := json.Unmarshal(infoRaw, &infoBack); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(info, infoBack) {
		t.Fatalf("HookInfo round trip = %#v", infoBack)
	}
}

// TestHookTurnWire pins the three turn-root extensions in a stack snapshot
// and a patch upsert, and proves an old turn without them still encodes and
// decodes unchanged.
func TestHookTurnWire(t *testing.T) {
	zero := 0
	one := 1
	evidence := &HookEvidence{
		Summary:   "failed",
		Freshness: "stale",
		Checks: []HookCheck{{
			Tool: "shell.run", Identity: "check-1", DisplayCommand: "go test ./...",
			Directory: "/projects/app", Outcome: "failed", Step: 14,
			DurationMS: intPtr(120), ExitCode: &one, Superseded: false,
			Paths: []string{"internal/a.go"}, PathsKnown: true,
		}, {
			Tool: "test.run", Identity: "check-2", Outcome: "passed", Step: 16,
			ExitCode: &zero, Superseded: true, PathsKnown: true,
		}},
		ChangesSince: []string{"internal/b.go"},
		ChangesKnown: true,
	}
	activity := []HookActivity{{
		TurnID: "turn:4", ID: "unresolved-verification-failures", Source: "builtin",
		Event: "turn_end", Time: "2026-12-29T10:00:00.5Z", Category: "corrective",
		Reason: "a failed check is outstanding", Intervention: true, Step: 14,
		DurationMS: 3, Used: 1, Limit: 1,
	}}
	blocked := &BlockedCompletion{
		TurnID: "turn:4", Cause: "hook blocked completion",
		Draft: "All done.", Freshness: "stale",
		Failed:           []HookSelection{{Source: "project", ID: "fmt", Fingerprint: "fp-1", Decision: "approve"}},
		PreservedChanges: []string{"internal/a.go"},
		ChangesKnown:     true, CanRetry: true,
	}
	turn := WireNode{
		ID: "turn:4", Kind: "turn", Version: "v4",
		HookEvidence: evidence, HookActivity: activity, BlockedCompletion: blocked,
	}
	snapshot := StackSnapshot{
		SessionID: "s-1", Rev: 4, Roots: []string{"turn:4"}, Nodes: []WireNode{turn},
	}
	snapRaw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	var snapBack StackSnapshot
	if err := json.Unmarshal(snapRaw, &snapBack); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snapshot, snapBack) {
		t.Fatalf("snapshot round trip = %#v\n%s", snapBack, snapRaw)
	}
	if got := snapBack.Nodes[0].HookEvidence.Checks[0]; got.ExitCode == nil || *got.ExitCode != 1 || got.DurationMS == nil {
		t.Fatalf("check fields lost: %+v", got)
	}
	if got := snapBack.Nodes[0].HookEvidence.Checks[1]; got.ExitCode == nil || *got.ExitCode != 0 || !got.Superseded {
		t.Fatalf("zero exit or superseded lost: %+v", got)
	}
	if got := snapBack.Nodes[0].BlockedCompletion; got == nil || got.Draft != "All done." || len(got.Failed) != 1 {
		t.Fatalf("blocked completion lost: %+v", got)
	}

	patch := StackPatch{
		Kind: "stack_patch", Rev: 5, BaseRev: 4,
		Upsert: []WireNode{turn, {ID: "turn:5", Kind: "turn", Version: "v5"}},
	}
	patchRaw, err := json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	var patchBack StackPatch
	if err := json.Unmarshal(patchRaw, &patchBack); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(patch, patchBack) {
		t.Fatalf("upsert round trip = %#v\n%s", patchBack, patchRaw)
	}

	// An old turn node with none of the extensions keeps its exact JSON.
	old := WireNode{ID: "turn:1", Kind: "turn", Version: "abc"}
	oldRaw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if string(oldRaw) != `{"id":"turn:1","kind":"turn","version":"abc"}` {
		t.Fatalf("old turn changed: %s", oldRaw)
	}
	var oldBack WireNode
	if err := json.Unmarshal([]byte(`{"id":"turn:1","kind":"turn","version":"abc"}`), &oldBack); err != nil {
		t.Fatal(err)
	}
	if oldBack.HookEvidence != nil || oldBack.HookActivity != nil || oldBack.BlockedCompletion != nil {
		t.Fatalf("absent extensions decoded as present: %+v", oldBack)
	}
}

func intPtr(v int) *int { return &v }
