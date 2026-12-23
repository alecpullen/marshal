package routing

import "testing"

// TestThreadRoleTakesTheMarshalSlot pins that a thread's role takes the marshal
// slot like RoleCoordinator, and falls back to the default slot when it is empty.
func TestThreadRoleTakesTheMarshalSlot(t *testing.T) {
	r := directRouter(Config{
		DefaultModel: "ollama/big",
		MarshalModel: "ollama/marshal",
	})
	route, err := r.ResolveRole(RoleThread)
	if err != nil {
		t.Fatalf("ResolveRole(RoleThread): %v", err)
	}
	if route.Preset.Provider != "ollama" || route.Preset.Model != "marshal" {
		t.Fatalf("thread route = %s/%s, want ollama/marshal",
			route.Preset.Provider, route.Preset.Model)
	}
	if slot := RoleSlot(RoleThread); slot != SlotMarshal {
		t.Fatalf("RoleSlot(RoleThread) = %q, want %q", slot, SlotMarshal)
	}
	if route, bound := r.ResolveRoleIfBound(RoleThread); !bound || route.Preset.Model != "marshal" {
		t.Fatalf("ResolveRoleIfBound(RoleThread) = %q bound=%v, want the bound marshal slot",
			route.Preset.Model, bound)
	}

	fallback := directRouter(Config{DefaultModel: "ollama/big"})
	route, err = fallback.ResolveRole(RoleThread)
	if err != nil {
		t.Fatalf("ResolveRole(RoleThread) without a marshal slot: %v", err)
	}
	if route.Preset.Model != "big" {
		t.Fatalf("thread route = %q, want the default ollama/big", route.Preset.Model)
	}
	if _, bound := fallback.ResolveRoleIfBound(RoleThread); bound {
		t.Fatal("ResolveRoleIfBound bound a thread whose marshal slot is empty")
	}
}

// TestThreadRoleIsNotUserEditable pins that the thread role is not a role a
// settings surface lists.
func TestThreadRoleIsNotUserEditable(t *testing.T) {
	for _, role := range AllRoles {
		if role == RoleThread {
			t.Fatal("RoleThread must not appear in AllRoles")
		}
	}
	if RoleThread == "" {
		t.Fatal("RoleThread has no name")
	}
}
