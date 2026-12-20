package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/commands"
)

func TestHeadlessLearnCommandReportsAndRuns(t *testing.T) {
	reg := commands.New()
	if err := reg.Register(commands.Command{
		Name:        "learn",
		Description: "Propose project skills from this session, and review them",
		TUIOnly:     true,
	}); err != nil {
		t.Fatalf("register learn: %v", err)
	}

	var got acpwire.LearnParams
	mgr := NewCommandManager(CommandManagerConfig{
		Lookup: func(string) (*CommandRuntime, bool) {
			return &CommandRuntime{
				State:    &session.State{},
				Registry: reg,
				Learn: func(_ context.Context, params acpwire.LearnParams) (acpwire.LearnResult, error) {
					got = params
					return acpwire.LearnResult{Drafts: []acpwire.SkillDraft{{
						ID: 7, Kind: "new", TypeLabel: "Troubleshooting", Status: "pending",
					}}}, nil
				},
			}, true
		},
		HasActive: func(string) bool { return false },
	})
	if !mgr.supportsHeadless("learn") {
		t.Fatal("supportsHeadless(learn) = false, want true")
	}

	listRaw, err := json.Marshal(map[string]any{"sessionId": "sess_1"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := mgr.CommandList(context.Background(), listRaw)
	if err != nil {
		t.Fatalf("CommandList: %v", err)
	}
	list, ok := res.(acpwire.CommandListResult)
	if !ok {
		t.Fatalf("CommandList result type = %T, want CommandListResult", res)
	}
	found := false
	for _, c := range list.Commands {
		if c.Name != "learn" {
			continue
		}
		found = true
		if c.Kind != "headless" {
			t.Errorf(`learn kind = %q, want "headless"`, c.Kind)
		}
	}
	if !found {
		t.Fatal("CommandList did not report learn")
	}

	cmdRaw, err := json.Marshal(map[string]any{
		"sessionId": "sess_1", "name": "learn", "args": []string{"skill", "types"},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := mgr.Command(context.Background(), cmdRaw)
	if err != nil {
		t.Fatalf("Command: %v", err)
	}
	result, ok := out.(acpwire.CommandResult)
	if !ok {
		t.Fatalf("Command result type = %T, want CommandResult", out)
	}
	if !strings.Contains(result.Text, "Draft 7") {
		t.Fatalf("command result = %q, want the draft summary", result.Text)
	}
	if got.SessionID != "sess_1" || got.Topic != "skill types" {
		t.Fatalf("learn params = %+v, want sessionId and the joined topic", got)
	}
}
