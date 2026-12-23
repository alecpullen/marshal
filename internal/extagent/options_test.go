package extagent

import (
	"encoding/json"
	"testing"

	"marshal/internal/acpwire"
)

// TestOptionsOfReadsModelAndEffortOnly: the captured Claude shape has a mode,
// a model, an effort and an agent option; only model and effort are agent
// options, in the agent's order.
func TestOptionsOfReadsModelAndEffortOnly(t *testing.T) {
	raw := `[
		{"id":"mode","name":"Mode","category":"mode","type":"select","currentValue":"default",
		 "options":[{"value":"default","name":"Default"},{"value":"acceptEdits","name":"Accept edits"}]},
		{"id":"model","name":"Model","category":"model","type":"select","currentValue":"claude-opus-4-1",
		 "options":[{"value":"claude-opus-4-1","name":"Opus"},{"value":"claude-sonnet-4-1","name":"Sonnet"}]},
		{"id":"thought_level","name":"Effort","category":"thought_level","type":"select","currentValue":"high",
		 "options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]},
		{"id":"agent","name":"Agent","category":"agent","type":"select","currentValue":"build",
		 "options":[{"value":"build","name":"Build"}]}
	]`
	var options []configOption
	if err := json.Unmarshal([]byte(raw), &options); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	got := optionsOf(options)
	if len(got) != 2 {
		t.Fatalf("optionsOf = %+v, want model and effort only", got)
	}
	if got[0].ID != "model" || got[0].Category != "model" || got[0].Name != "Model" || got[0].Current != "claude-opus-4-1" {
		t.Errorf("first option = %+v, want the model", got[0])
	}
	if len(got[0].Values) != 2 || got[0].Values[0].Value != "claude-opus-4-1" || got[0].Values[0].Name != "Opus" {
		t.Errorf("model values = %+v", got[0].Values)
	}
	if got[1].ID != "thought_level" || got[1].Category != "thought_level" || got[1].Current != "high" {
		t.Errorf("second option = %+v, want the effort", got[1])
	}
}

// TestOptionsOfFlattensGroupsAndKeepsDescriptions: a grouped select is
// flattened, its values' descriptions kept.
func TestOptionsOfFlattensGroupsAndKeepsDescriptions(t *testing.T) {
	raw := `[
		{"id":"model","name":"Model","category":"model","type":"select","currentValue":"opus",
		 "options":[
		   {"group":"frontier","name":"Frontier","options":[
		     {"value":"opus","name":"Opus","description":"Most capable"},
		     {"value":"sonnet","name":"Sonnet","description":"Fast"}
		   ]}
		 ]}
	]`
	var options []configOption
	if err := json.Unmarshal([]byte(raw), &options); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	got := optionsOf(options)
	if len(got) != 1 {
		t.Fatalf("optionsOf = %+v, want one option", got)
	}
	want := []acpwire.AgentOptionValue{
		{Value: "opus", Name: "Opus", Description: "Most capable"},
		{Value: "sonnet", Name: "Sonnet", Description: "Fast"},
	}
	if len(got[0].Values) != len(want) {
		t.Fatalf("values = %+v, want %+v", got[0].Values, want)
	}
	for i := range want {
		if got[0].Values[i] != want[i] {
			t.Errorf("value %d = %+v, want %+v", i, got[0].Values[i], want[i])
		}
	}
}

// TestOptionsOfSkipsModeAndEmptySelects: the mode option is never an agent
// option even when it claims the model category, and a select with no values
// is not one either.
func TestOptionsOfSkipsModeAndEmptySelects(t *testing.T) {
	options := []configOption{
		{ID: "mode", Category: "model", Options: []configOptionValue{{Value: "x", Name: "X"}}},
		{ID: "model", Category: "model"},
		{ID: "thought_level", Category: "thought_level", Options: []configOptionValue{{Value: "high", Name: "High"}}},
	}
	got := optionsOf(options)
	if len(got) != 1 || got[0].ID != "thought_level" {
		t.Fatalf("optionsOf = %+v, want only thought_level", got)
	}
}
