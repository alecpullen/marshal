package routing

import "testing"

// The marshal slot is Marshal's own conversation's model: RoleCoordinator
// resolves through [models] marshall before falling back to the default slot,
// and no other role reads it.

// TestCoordinatorUsesMarshalSlot pins that RoleCoordinator takes the marshal
// slot when it is set, rather than the default or the implementer slot.
func TestCoordinatorUsesMarshalSlot(t *testing.T) {
	r := directRouter(Config{
		DefaultModel: "ollama/big",
		MarshalModel: "ollama/marshal",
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
	if !ValidSlot(string(SlotMarshal)) {
		t.Fatal("SlotMarshal must be a valid chat slot")
	}
	route, bound := r.ResolveRoleIfBound(RoleCoordinator)
	if !bound || route.Preset.Model != "marshal" {
		t.Fatalf("ResolveRoleIfBound(RoleCoordinator) = %q bound=%v, want the bound marshal slot",
			route.Preset.Model, bound)
	}
	// The coordinator role is not a user-editable role in AllRoles: the
	// marshal slot is not a row settings lists.
	for _, role := range AllRoles {
		if role == RoleCoordinator {
			t.Fatal("RoleCoordinator must not appear in AllRoles")
		}
	}
}

// TestCoordinatorFallsBackToDefault pins that an unset marshal slot resolves
// the default model, exactly as the reviewer and fast slots fall back.
func TestCoordinatorFallsBackToDefault(t *testing.T) {
	r := directRouter(Config{DefaultModel: "ollama/big"})
	route, err := r.ResolveRole(RoleCoordinator)
	if err != nil {
		t.Fatalf("ResolveRole(RoleCoordinator): %v", err)
	}
	if route.Preset.Provider != "ollama" || route.Preset.Model != "big" {
		t.Fatalf("coordinator route = %s/%s, want the default ollama/big",
			route.Preset.Provider, route.Preset.Model)
	}
	// A role whose own slot is empty is not explicitly bound to a model.
	if _, bound := r.ResolveRoleIfBound(RoleCoordinator); bound {
		t.Fatal("ResolveRoleIfBound bound a coordinator whose marshal slot is empty")
	}
}

// TestMarshalSlotLeavesOtherRoles pins that setting the marshal slot changes
// no other role: fast roles keep the fast slot, reviewer roles keep the
// reviewer slot, and every other chat role keeps the default one.
func TestMarshalSlotLeavesOtherRoles(t *testing.T) {
	r := directRouter(Config{
		DefaultModel:  "ollama/big",
		FastModel:     "ollama/small",
		ReviewerModel: "ollama/critic",
		MarshalModel:  "ollama/marshal",
	})
	for _, role := range []AgentRole{RoleTitle, RoleRepoScout, RoleRouter, RoleSummarizer} {
		route, err := r.ResolveRole(role)
		if err != nil {
			t.Fatalf("ResolveRole(%s): %v", role, err)
		}
		if route.Preset.Model != "small" {
			t.Fatalf("%s model = %q, want small (fast slot)", role, route.Preset.Model)
		}
	}
	for _, role := range []AgentRole{RoleReviewer, RoleSDDReviewer, RoleSecurityReviewer, RoleSDDBranchReviewer} {
		route, err := r.ResolveRole(role)
		if err != nil {
			t.Fatalf("ResolveRole(%s): %v", role, err)
		}
		if route.Preset.Model != "critic" {
			t.Fatalf("%s model = %q, want critic (reviewer slot)", role, route.Preset.Model)
		}
	}
	for _, role := range []AgentRole{RoleImplementer, RolePlanner, RoleTester, RoleSubtask, RoleKnowledge, RoleSDDImplementer} {
		route, err := r.ResolveRole(role)
		if err != nil {
			t.Fatalf("ResolveRole(%s): %v", role, err)
		}
		if route.Preset.Model != "big" {
			t.Fatalf("%s model = %q, want big (default slot)", role, route.Preset.Model)
		}
		if slot := RoleSlot(role); slot != SlotDefault {
			t.Fatalf("RoleSlot(%s) = %q, want %q", role, slot, SlotDefault)
		}
	}
	// A per-run pin still outranks the marshal slot.
	pinned := directRouter(Config{
		DefaultModel:     "ollama/big",
		MarshalModel:     "ollama/marshal",
		RunRoleOverrides: map[AgentRole]string{RoleCoordinator: "ollama/pinned"},
	})
	route, err := pinned.ResolveRole(RoleCoordinator)
	if err != nil {
		t.Fatalf("ResolveRole with a per-run pin: %v", err)
	}
	if route.Preset.Model != "pinned" {
		t.Fatalf("the per-run pin was outranked by the marshal slot: %q", route.Preset.Model)
	}
}
