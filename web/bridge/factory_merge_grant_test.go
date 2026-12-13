package bridge

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// The merge capability and the record a standing grant is made of
// (factory-manager design D6, plan 6 task 1).

// TestMergeIsImpliedByNothing is decision 3: every other capability and
// authority at its most permissive still grants no merge. A person who granted
// standing approval and standing run control did not thereby allow Marshal to
// merge or complete work.
func TestMergeIsImpliedByNothing(t *testing.T) {
	record := &MergeStandingGrant{GrantedAt: time.Unix(1_800_000_000, 0).UTC(), GrantedBy: "studio"}
	// Every other capability, every authority, on and standing.
	grant := MCPFactoryProjectGrant{
		ProjectID:              "p1",
		Read:                   true,
		CreateDraft:            true,
		EditDraft:              true,
		AnswerQuestion:         true,
		ApproveAndQueue:        true,
		AssessPlanChanges:      true,
		ApproveRoutineRevision: true,
		Backlog:                true,
		Operate:                true,
		ApprovalAuthority:      factoryAuthorityStanding,
		OperateAuthority:       factoryAuthorityStanding,
		// A standing merge value without the flag: the flag is the grant, and
		// nothing else stands in for it.
		MergeAuthority: factoryAuthorityStanding,
		MergeStanding:  record,
	}
	if (&factoryMCPAuthorizer{}).grantAllows(grant, factoryCapabilityMerge) {
		t.Fatal("every other capability at its most permissive granted merge")
	}

	yes, standing := true, factoryAuthorityStanding
	access := MarshalFactoryAccess{
		Read:              &yes,
		CreateDraft:       &yes,
		EditDraft:         &yes,
		AnswerQuestion:    &yes,
		ApproveAndQueue:   &yes,
		Operate:           &yes,
		ApprovalAuthority: &standing,
		OperateAuthority:  &standing,
		MergeAuthority:    &standing,
		MergeStanding:     record,
	}
	if marshalAccessAllows(access, factoryCapabilityMerge) {
		t.Fatal("every other capability at its most permissive granted merge to a built-in session")
	}

	// And the merge capability itself grants nothing else: an item merge is
	// not read, edit, approval or run control.
	onlyMerge := MCPFactoryProjectGrant{
		ProjectID:      "p1",
		Merge:          true,
		MergeAuthority: factoryAuthorityUserDirected,
	}
	for _, capability := range []string{
		factoryCapabilityRead, factoryCapabilityCreateDraft, factoryCapabilityEditDraft,
		factoryCapabilityAnswerQuestion, factoryCapabilityApproveAndQueue,
		factoryCapabilityAssessPlanChanges, factoryCapabilityBacklog, factoryCapabilityOperate,
	} {
		if (&factoryMCPAuthorizer{}).grantAllows(onlyMerge, capability) {
			t.Fatalf("merge alone granted %s", capability)
		}
	}
}

// TestStandingWithoutARecordIsUserDirected is decision 2: standing merge
// authority is the record, so a stored `standing` without one is
// user_directed — a hand-edited file cannot create unattended merging.
func TestStandingWithoutARecordIsUserDirected(t *testing.T) {
	if got := factoryMergeAuthority(factoryAuthorityStanding, nil); got != factoryAuthorityUserDirected {
		t.Fatalf("standing without a record is %q, want user_directed", got)
	}
	if got := factoryMergeAuthority(factoryAuthorityStanding, &MergeStandingGrant{GrantedBy: "studio"}); got != factoryAuthorityUserDirected {
		t.Fatalf("standing with an undated record is %q, want user_directed", got)
	}
	if got := factoryMergeAuthority(factoryAuthorityStanding, &MergeStandingGrant{GrantedAt: time.Unix(1, 0), GrantedBy: "hand-edit"}); got != factoryAuthorityUserDirected {
		t.Fatalf("standing with an unknown surface is %q, want user_directed", got)
	}
	record := &MergeStandingGrant{GrantedAt: time.Unix(1, 0), GrantedBy: "tui"}
	if got := factoryMergeAuthority(factoryAuthorityStanding, record); got != factoryAuthorityStanding {
		t.Fatalf("standing with a record is %q, want standing", got)
	}
	if got := factoryMergeAuthority(factoryAuthorityUserDirected, record); got != factoryAuthorityUserDirected {
		t.Fatalf("user_directed with a record is %q, want user_directed", got)
	}
	if got := factoryMergeAuthority("", nil); got != factoryAuthorityNone {
		t.Fatalf("no authority is %q, want none", got)
	}

	// A grant that says yes and standing without a record still admits a
	// merge, but only on the person's direction for that exact operation.
	grant := MCPFactoryProjectGrant{ProjectID: "p1", Merge: true, MergeAuthority: factoryAuthorityStanding}
	auth := &factoryMCPAuthorizer{}
	if !auth.grantAllows(grant, factoryCapabilityMerge) {
		t.Fatal("a grant that names merge and an authority admits nothing")
	}
	if got := factoryMergeAuthority(grant.MergeAuthority, grant.MergeStanding); got != factoryAuthorityUserDirected {
		t.Fatalf("the grant's authority is %q, want user_directed", got)
	}

	// The same rule for a built-in session's resolved access.
	authority := factoryAuthorityStanding
	yes := true
	access := MarshalFactoryAccess{Merge: &yes, MergeAuthority: &authority}
	if !marshalAccessAllows(access, factoryCapabilityMerge) {
		t.Fatal("an access that names merge and standing without a record admits nothing")
	}
	if got := factoryMergeAuthority(*access.MergeAuthority, access.MergeStanding); got != factoryAuthorityUserDirected {
		t.Fatalf("the access's authority is %q, want user_directed", got)
	}
}

// TestLeavingStandingClearsTheRecord is decision 2's other half: the surface
// that chooses standing records who did it and when, an unrelated edit keeps
// that record, and choosing any other authority clears it.
func TestLeavingStandingClearsTheRecord(t *testing.T) {
	fx := newMarshalAccessFixture(t)
	standing := factoryAuthorityStanding
	userDirected := factoryAuthorityUserDirected
	yes := true

	state := fx.setDefaultOn(t, MarshalFactoryAccess{
		Merge: &yes, MergeAuthority: &standing,
	}, "tui")
	if state.Access.MergeStanding == nil {
		t.Fatal("choosing standing stored no record")
	}
	if state.Access.MergeStanding.GrantedBy != "tui" {
		t.Fatalf("the record names %q, want tui", state.Access.MergeStanding.GrantedBy)
	}
	if state.Access.MergeStanding.GrantedAt.IsZero() {
		t.Fatal("the record carries no time")
	}
	grantedAt := state.Access.MergeStanding.GrantedAt

	// An unrelated edit that echoes standing keeps the record: the date a
	// person chose standing does not move because they later changed read.
	state = fx.setDefaultOn(t, MarshalFactoryAccess{
		Read: &yes, Merge: &yes, MergeAuthority: &standing,
	}, "studio")
	if state.Access.MergeStanding == nil || !state.Access.MergeStanding.GrantedAt.Equal(grantedAt) {
		t.Fatalf("an unrelated edit re-stamped the record: %+v", state.Access.MergeStanding)
	}
	if state.Access.MergeStanding.GrantedBy != "tui" {
		t.Fatalf("an unrelated edit changed the record's surface to %q", state.Access.MergeStanding.GrantedBy)
	}

	// Choosing user_directed clears it: the layer records "no grant" rather
	// than keeping the evidence that once made one.
	state = fx.setDefaultOn(t, MarshalFactoryAccess{
		Read: &yes, Merge: &yes, MergeAuthority: &userDirected,
	}, "studio")
	if state.Access.MergeStanding != nil && !state.Access.MergeStanding.GrantedAt.IsZero() {
		t.Fatalf("leaving standing kept the record: %+v", state.Access.MergeStanding)
	}
	if factoryMergeAuthority(userDirected, state.Access.MergeStanding) == factoryAuthorityStanding {
		t.Fatal("leaving standing still reads as standing")
	}

	// A hand-written standing value with no record is not stamped by the next
	// edit: only choosing standing makes a grant.
	handEdited := MarshalFactoryAccess{Read: &yes, Merge: &yes, MergeAuthority: &standing}
	current := fx.projectState(t)
	if wrote, _, err := fx.s.fleet.ws.putMarshalAccessDefaultIfMatch(fx.projectID, handEdited, current.Version); err != nil || !wrote {
		t.Fatalf("hand write: wrote %v, err %v", wrote, err)
	}
	state = fx.setDefaultOn(t, MarshalFactoryAccess{
		Read: &yes, Merge: &yes, MergeAuthority: &standing,
	}, "studio")
	if state.Access.MergeStanding != nil {
		t.Fatalf("a hand-edited standing value was stamped into a grant: %+v", state.Access.MergeStanding)
	}

	// And choosing standing from there is the choice that makes one.
	state = fx.setDefaultOn(t, MarshalFactoryAccess{
		Read: &yes, Merge: &yes, MergeAuthority: &userDirected,
	}, "studio")
	state = fx.setDefaultOn(t, MarshalFactoryAccess{
		Read: &yes, Merge: &yes, MergeAuthority: &standing,
	}, "studio")
	if state.Access.MergeStanding == nil || state.Access.MergeStanding.GrantedBy != "studio" {
		t.Fatalf("choosing standing made no record: %+v", state.Access.MergeStanding)
	}
}

// setDefaultOn is setDefault with the surface the change was made on.
func (fx *marshalAccessFixture) setDefaultOn(t *testing.T, access MarshalFactoryAccess, surface string) marshalFactoryAccessState {
	t.Helper()
	current := fx.projectState(t)
	wrote, state, err := fx.s.factoryAuth.putMarshalAccessDefault(fx.projectID, access, current.Version, surface)
	if err != nil || !wrote {
		t.Fatalf("put default from %s: wrote %v, err %v", surface, wrote, err)
	}
	return state
}

// TestOldGrantsRoundTripWithMerge is decision 1's storage promise: a grant and an access
// written before merge existed marshal exactly as they did, read back with the
// new fields unset, and resolve to no merge authority.
func TestOldGrantsRoundTripWithMerge(t *testing.T) {
	oldGrant := `{"projectId":"p1","read":true,"createDraft":true,"editDraft":false,"answerQuestion":false,"approveAndQueue":true,"approvalAuthority":"standing","operate":true,"operateAuthority":"standing"}`
	var grant MCPFactoryProjectGrant
	if err := json.Unmarshal([]byte(oldGrant), &grant); err != nil {
		t.Fatal(err)
	}
	if grant.Merge || grant.MergeAuthority != "" || grant.MergeStanding != nil {
		t.Fatalf("an old grant read merge fields: %+v", grant)
	}
	if (&factoryMCPAuthorizer{}).grantAllows(grant, factoryCapabilityMerge) {
		t.Fatal("an old grant granted merge")
	}
	data, err := json.Marshal(grant)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "merge") {
		t.Fatalf("an old grant marshalled new fields: %s", data)
	}
	if string(data) != oldGrant {
		t.Fatalf("an old grant changed bytes:\n got %s\nwant %s", data, oldGrant)
	}

	// The built-in access shape, resolved the way a stored layer is.
	oldAccess := `{"read":true,"approveAndQueue":true,"approvalAuthority":"user_directed","operate":true,"operateAuthority":"standing"}`
	var layer MarshalFactoryAccess
	if err := json.Unmarshal([]byte(oldAccess), &layer); err != nil {
		t.Fatal(err)
	}
	effective := resolveMarshalFactoryAccess(layer)
	if effective.Merge != nil && *effective.Merge {
		t.Fatal("an old access layer resolved merge on")
	}
	if marshalAccessAllows(effective, factoryCapabilityMerge) {
		t.Fatal("an old access resolved to merge authority")
	}
	data, err = json.Marshal(layer)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != oldAccess {
		t.Fatalf("an old access changed bytes:\n got %s\nwant %s", data, oldAccess)
	}

	// A stored grant written by this bridge with standing keeps its record
	// through a save and a reload, so a restart does not demote it.
	record := &MergeStandingGrant{GrantedAt: time.Unix(1_800_000_000, 0).UTC(), GrantedBy: "studio"}
	fresh := MCPFactoryProjectGrant{ProjectID: "p1", Merge: true, MergeAuthority: factoryAuthorityStanding, MergeStanding: record}
	data, err = json.Marshal(fresh)
	if err != nil {
		t.Fatal(err)
	}
	var read MCPFactoryProjectGrant
	if err := json.Unmarshal(data, &read); err != nil {
		t.Fatal(err)
	}
	if factoryMergeAuthority(read.MergeAuthority, read.MergeStanding) != factoryAuthorityStanding {
		t.Fatalf("a stored standing grant did not round trip: %+v", read)
	}
}
