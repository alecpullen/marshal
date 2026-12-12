package bridge

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
)

// The run controls' capability (factory-manager design D4, decision 4).
//
// It is a capability of its own with an authority of its own, so a grant or a
// session that may approve work is not thereby allowed to restart or stop it.

// operateGrant is a grant carrying the run controls and one authority.
func operateGrant(authority string) MCPFactoryProjectGrant {
	g := fullGrant()
	g.Operate = true
	g.OperateAuthority = authority
	return g
}

// TestOperateIsItsOwnCapability proves the two grants stay apart: a standing
// approval grant approves without a confirmation and still admits no run
// control, and the run controls need their own flag and their own authority.
func TestOperateIsItsOwnCapability(t *testing.T) {
	fx := newFactoryAuthFixture(t)
	fx.addClient("c1", MCPClient{Name: "claude"})

	// Standing approval: every approval runs unconfirmed, and no run control
	// does.
	standing := fullGrant()
	standing.ApprovalAuthority = factoryAuthorityStanding
	fx.setGrant("c1", standing)
	if err := fx.s.factoryAuth.AuthorizeCapability("c1", fx.projectID, "app", factoryCapabilityApproveAndQueue); err != nil {
		t.Fatalf("a standing approval grant was refused approval: %v", err)
	}
	if err := fx.s.factoryAuth.AuthorizeCapability("c1", fx.projectID, "app", factoryCapabilityOperate); err == nil {
		t.Fatal("a standing approval grant admitted a run control")
	}

	// The run controls, granted on their own.
	state := fx.setGrant("c1", operateGrant(factoryAuthorityUserDirected))
	if !fx.s.factoryAuth.grantAllows(state.Grant, factoryCapabilityOperate) {
		t.Fatal("a grant that carries operate and its authority admitted nothing")
	}
	if err := fx.s.factoryAuth.AuthorizeCapability("c1", fx.projectID, "app", factoryCapabilityOperate); err != nil {
		t.Fatalf("a grant carrying operate was refused it: %v", err)
	}
}

// TestOperateNeedsItsOwnAuthority proves the flag alone is not authority: a
// management write refuses it, and a hand-edited file that carries it anyway
// grants nothing.
func TestOperateNeedsItsOwnAuthority(t *testing.T) {
	fx := newFactoryAuthFixture(t)
	fx.addClient("c1", MCPClient{Name: "claude"})

	// An editor that switches the run controls on and names no authority has
	// asked for a contradiction, exactly as it would for approval.
	grant := fx.scoped(fullGrant())
	grant.Operate = true
	rec := doReq(t, fx.s, http.MethodPut, fx.grantPath("c1"),
		map[string]any{"grant": grant, "version": fx.readGrant("c1").Version}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a grant turning operate on with no authority answered %d %s", rec.Code, rec.Body)
	}

	// An unknown authority is refused rather than stored, and one written into
	// the file by hand fails closed.
	unknown := fx.scoped(operateGrant("sometimes"))
	rec = doReq(t, fx.s, http.MethodPut, fx.grantPath("c1"),
		map[string]any{"grant": unknown, "version": fx.readGrant("c1").Version}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a grant naming an unknown operate authority answered %d %s", rec.Code, rec.Body)
	}
	handEdited := fx.scoped(operateGrant(""))
	fx.forceGrant("c1", handEdited)
	if fx.s.factoryAuth.grantAllows(handEdited, factoryCapabilityOperate) {
		t.Fatal("a hand-edited grant with no operate authority granted it")
	}
}

// TestOldGrantsRoundTrip proves the fields are additive: a grant written before
// the run controls existed is stored, versioned and read back with exactly the
// bytes it always had, and still admits no run control.
func TestOldGrantsRoundTrip(t *testing.T) {
	fx := newFactoryAuthFixture(t)
	fx.addClient("c1", MCPClient{Name: "claude"})

	// The body an editor that knows nothing of operate sends.
	body := map[string]any{"grant": map[string]any{
		"projectId": fx.projectID, "read": true, "createDraft": true,
		"editDraft": true, "answerQuestion": true, "approveAndQueue": true,
		"approvalAuthority": factoryAuthorityUserDirected,
	}, "version": fx.readGrant("c1").Version}
	rec := doReq(t, fx.s, http.MethodPut, fx.grantPath("c1"), body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT grant: %d %s", rec.Code, rec.Body)
	}
	state := fx.readGrant("c1")
	if state.Version != factoryGrantVersion(state.Grant) {
		t.Fatalf("the stored version names another grant: %q", state.Version)
	}
	raw, err := json.Marshal(state.Grant)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("operate")) {
		t.Fatalf("a grant holding no run controls marshalled them anyway: %s", raw)
	}
	if fx.s.factoryAuth.grantAllows(state.Grant, factoryCapabilityOperate) {
		t.Fatal("a grant written without the run controls admitted them")
	}
}

// TestMarshalAccessServesOperate proves the built-in surface carries the run
// controls and their authority through the routes as they stand: a project
// default stores them, the effective access resolves them, and a contradictory
// layer is refused.
func TestMarshalAccessServesOperate(t *testing.T) {
	fx := newStudioAccessFixture(t)
	fx.agent("a1", "s1", fx.rootA, "")

	view := fx.putDefault(MarshalFactoryAccess{
		Read:             boolPtr(true),
		Operate:          boolPtr(true),
		OperateAuthority: strPtr(factoryAuthorityUserDirected),
	})
	if !boolValue(view.Effective.Operate) {
		t.Fatal("a stored run-controls grant did not reach the effective access")
	}
	if view.Effective.OperateAuthority == nil || *view.Effective.OperateAuthority != factoryAuthorityUserDirected {
		t.Fatalf("effective operate authority = %v", view.Effective.OperateAuthority)
	}
	// The session inherits it, and the capability is admitted against it.
	status, err := fx.s.factoryAuth.marshalStatus(MarshalSessionBinding{
		InstanceID: "4242:1700000000000", ProjectID: fx.projectA, SessionID: "s1",
		Generation: "4242:1700000000000",
	})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !marshalAccessAllows(status.Access, factoryCapabilityOperate) {
		t.Fatal("the effective access does not carry the run controls it stored")
	}
	// Approval's authority is untouched by it: the two are separate choices.
	if marshalAccessAllows(status.Access, factoryCapabilityApproveAndQueue) {
		t.Fatal("granting the run controls granted approval as well")
	}

	// A layer that turns the run controls on and leaves the authority unset
	// inherits it, exactly as approval does: the editors save one field at a
	// time, so the toggle may be stored before its authority is chosen. The
	// grant is real but grants nothing until an authority names who may use it.
	current := fx.get("?projectId=" + fx.projectA).Default
	rec := doReq(t, fx.s, http.MethodPut, "/api/marshal/access/default", map[string]any{
		"projectId": fx.projectA,
		"access":    MarshalFactoryAccess{Operate: boolPtr(true)},
		"version":   current.Version,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("a layer turning operate on with an inherited authority answered %d %s", rec.Code, rec.Body)
	}
	inherited := fx.get("?projectId=" + fx.projectA)
	if boolValue(inherited.Default.Access.Operate) != true {
		t.Fatalf("the stored default does not carry the run controls: %+v", inherited.Default.Access)
	}
	if marshalAccessAllows(inherited.Effective, factoryCapabilityOperate) {
		t.Fatal("the run controls were admitted with no authority naming who may use them")
	}

	// An explicit `none` beside the flag is the contradiction worth refusing.
	current = inherited.Default
	rec = doReq(t, fx.s, http.MethodPut, "/api/marshal/access/default", map[string]any{
		"projectId": fx.projectA,
		"access": MarshalFactoryAccess{
			Operate: boolPtr(true), OperateAuthority: strPtr(factoryAuthorityNone),
		},
		"version": current.Version,
	}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a layer turning operate on with authority none answered %d %s", rec.Code, rec.Body)
	}
}
