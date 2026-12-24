package routing

import "testing"

// The thread slot is the model threads a person opens start on: RoleThread
// resolves through [models] thread, then [models] marshal, then the default
// slot, and the always-on Marshal thread never reads the thread slot.

// TestThreadSlotFallsBack pins the thread slot, then marshal, then default
// fallback chain, and that a thread is bound when either its own slot or the
// marshal slot is set.
func TestThreadSlotFallsBack(t *testing.T) {
	own := directRouter(Config{
		DefaultModel: "ollama/big",
		MarshalModel: "ollama/marshal",
		ThreadModel:  "ollama/thread",
	})
	route, err := own.ResolveRole(RoleThread)
	if err != nil {
		t.Fatalf("ResolveRole(RoleThread): %v", err)
	}
	if route.Preset.Provider != "ollama" || route.Preset.Model != "thread" {
		t.Fatalf("thread route = %s/%s, want ollama/thread",
			route.Preset.Provider, route.Preset.Model)
	}
	if slot := RoleSlot(RoleThread); slot != SlotThread {
		t.Fatalf("RoleSlot(RoleThread) = %q, want %q", slot, SlotThread)
	}
	if !ValidSlot(string(SlotThread)) {
		t.Fatal("SlotThread must be a valid chat slot")
	}
	if route, bound := own.ResolveRoleIfBound(RoleThread); !bound || route.Preset.Model != "thread" {
		t.Fatalf("ResolveRoleIfBound(RoleThread) = %q bound=%v, want the bound thread slot",
			route.Preset.Model, bound)
	}

	viaMarshal := directRouter(Config{
		DefaultModel: "ollama/big",
		MarshalModel: "ollama/marshal",
	})
	route, err = viaMarshal.ResolveRole(RoleThread)
	if err != nil {
		t.Fatalf("ResolveRole(RoleThread) without a thread slot: %v", err)
	}
	if route.Preset.Model != "marshal" {
		t.Fatalf("thread route = %q, want the marshal slot ollama/marshal", route.Preset.Model)
	}
	if route, bound := viaMarshal.ResolveRoleIfBound(RoleThread); !bound || route.Preset.Model != "marshal" {
		t.Fatalf("ResolveRoleIfBound(RoleThread) = %q bound=%v, want the bound marshal slot",
			route.Preset.Model, bound)
	}

	fallback := directRouter(Config{DefaultModel: "ollama/big"})
	route, err = fallback.ResolveRole(RoleThread)
	if err != nil {
		t.Fatalf("ResolveRole(RoleThread) without either slot: %v", err)
	}
	if route.Preset.Model != "big" {
		t.Fatalf("thread route = %q, want the default ollama/big", route.Preset.Model)
	}
	if _, bound := fallback.ResolveRoleIfBound(RoleThread); bound {
		t.Fatal("ResolveRoleIfBound bound a thread whose thread and marshal slots are empty")
	}
}

// TestTheAlwaysOnThreadIgnoresTheThreadSlot pins that RoleCoordinator keeps
// the marshal slot, falling back to default, even when the thread slot is set.
func TestTheAlwaysOnThreadIgnoresTheThreadSlot(t *testing.T) {
	r := directRouter(Config{
		DefaultModel: "ollama/big",
		MarshalModel: "ollama/marshal",
		ThreadModel:  "ollama/thread",
	})
	route, err := r.ResolveRole(RoleCoordinator)
	if err != nil {
		t.Fatalf("ResolveRole(RoleCoordinator): %v", err)
	}
	if route.Preset.Provider != "ollama" || route.Preset.Model != "marshal" {
		t.Fatalf("coordinator route = %s/%s, want ollama/marshal",
			route.Preset.Provider, route.Preset.Model)
	}
	if slot := RoleSlot(RoleCoordinator); slot != SlotMarshal {
		t.Fatalf("RoleSlot(RoleCoordinator) = %q, want %q", slot, SlotMarshal)
	}

	// An unset marshal slot falls back to default, not to the thread slot.
	defaultOnly := directRouter(Config{
		DefaultModel: "ollama/big",
		ThreadModel:  "ollama/thread",
	})
	route, err = defaultOnly.ResolveRole(RoleCoordinator)
	if err != nil {
		t.Fatalf("ResolveRole(RoleCoordinator) without a marshal slot: %v", err)
	}
	if route.Preset.Model != "big" {
		t.Fatalf("coordinator route = %q, want the default ollama/big", route.Preset.Model)
	}
	if _, bound := defaultOnly.ResolveRoleIfBound(RoleCoordinator); bound {
		t.Fatal("ResolveRoleIfBound bound a coordinator whose marshal slot is empty")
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
