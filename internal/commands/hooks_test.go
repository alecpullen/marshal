package commands

import (
	"testing"

	"marshal/internal/tools/registry"
)

func TestHooksCommand(t *testing.T) {
	reg := New()
	if err := RegisterAll(reg, registry.New()); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	cmd, ok := reg.Lookup("hooks")
	if !ok {
		t.Fatal("/hooks not registered")
	}
	if !cmd.TUIOnly {
		t.Error("/hooks should be TUIOnly")
	}
	if cmd.Handler != nil {
		t.Error("/hooks should carry no headless handler")
	}
	if cmd.PromptBody != "" {
		t.Errorf("/hooks PromptBody = %q, want empty (no headless dispatch)", cmd.PromptBody)
	}
	if cmd.Group != "Settings & info" {
		t.Errorf("/hooks Group = %q, want Settings & info", cmd.Group)
	}
	if cmd.Description != "Manage hooks and review activity" {
		t.Errorf("/hooks Description = %q, want %q", cmd.Description, "Manage hooks and review activity")
	}
	if cmd.Hidden {
		t.Error("/hooks should be visible in help")
	}
}
