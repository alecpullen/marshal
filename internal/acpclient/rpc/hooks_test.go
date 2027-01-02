package rpc

import (
	"context"
	"reflect"
	"testing"

	"marshal/internal/acpwire"
)

func TestHooksClient(t *testing.T) {
	host, a := dialScripted(t, DialOptions{})
	session := attachScripted(t, host, a, "s-hooks", acpwire.SessionStatus{WorkingDir: "B"})
	ctx := context.Background()

	// Session.Hooks binds the session ID and carries structured failures in
	// the reply rather than as a Go error.
	req := acpwire.HooksRequest{Action: "inspect", ID: "project:fmt"}
	out := startCall(func() (acpwire.HooksReply, error) {
		return session.Hooks(ctx, req)
	})
	frame := nextMethod(t, a, acpwire.MethodHooks)
	var params acpwire.HooksParams
	decodeParams(t, frame, &params)
	if params.SessionID != "s-hooks" || !reflect.DeepEqual(params.Request, req) {
		t.Fatalf("hooks params = %+v, want bound s-hooks and %+v", params, req)
	}
	wantReply := acpwire.HooksReply{ErrorCode: "changed", Reason: "stale", Revision: "r2"}
	a.answer(t, frame, wantReply)
	res := awaitValue(t, out)
	if res.err != nil {
		t.Fatalf("Hooks: %v", res.err)
	}
	if !reflect.DeepEqual(res.value, wantReply) {
		t.Fatalf("Hooks reply = %+v, want %+v", res.value, wantReply)
	}

	// DecideTrustWithHooks sends the explicit selections on trust/decide.
	sel := []acpwire.HookSelection{{Source: "project", ID: "fmt", Fingerprint: "fp", Decision: "approve"}}
	outTrust := startCall(func() (struct{}, error) {
		return struct{}{}, host.DecideTrustWithHooks(ctx, "/dir", acpwire.TrustPermanent, sel)
	})
	frame = nextMethod(t, a, acpwire.MethodTrustDecide)
	var decide acpwire.TrustDecideParams
	decodeParams(t, frame, &decide)
	if decide.SessionID != "s-hooks" || decide.Dir != "/dir" || decide.Decision != acpwire.TrustPermanent || !reflect.DeepEqual(decide.HookSelections, sel) {
		t.Fatalf("trust decide params = %+v", decide)
	}
	a.answer(t, frame, struct{}{})
	if res := awaitValue(t, outTrust); res.err != nil {
		t.Fatalf("DecideTrustWithHooks: %v", res.err)
	}

	// The old caller still sends no selections.
	outLegacy := startCall(func() (struct{}, error) {
		return struct{}{}, host.DecideTrust(ctx, "/dir", acpwire.TrustSession)
	})
	frame = nextMethod(t, a, acpwire.MethodTrustDecide)
	var legacy acpwire.TrustDecideParams
	decodeParams(t, frame, &legacy)
	if legacy.SessionID != "s-hooks" || len(legacy.HookSelections) != 0 {
		t.Fatalf("legacy trust decide params = %+v", legacy)
	}
	a.answer(t, frame, struct{}{})
	if res := awaitValue(t, outLegacy); res.err != nil {
		t.Fatalf("DecideTrust: %v", res.err)
	}
}
