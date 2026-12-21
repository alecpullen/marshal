package rpc

import (
	"context"
	"testing"

	"marshal/internal/acpwire"
)

func TestReflectSendsTheMethodAndDecodesTheResult(t *testing.T) {
	host, a := dialScripted(t, DialOptions{})
	session := attachScripted(t, host, a, "s1", acpwire.SessionStatus{WorkingDir: "B"})

	out := startCall(func() (acpwire.ReflectResult, error) {
		return session.Reflect(context.Background())
	})
	req := nextMethod(t, a, acpwire.MethodReflect)
	want := acpwire.ControlParams{SessionID: "s1"}
	if got := decodeCall[acpwire.ControlParams](t, req); got != want {
		t.Fatalf("reflect params = %+v, want %+v", got, want)
	}
	reply := "Reflection · Turn 1\nAdvisory only. No knowledge changed."
	a.answer(t, req, acpwire.ReflectResult{Text: reply})
	got := awaitValue(t, out)
	if got.err != nil {
		t.Fatalf("Reflect: %v", got.err)
	}
	if got.value.Text != reply {
		t.Fatalf("Reflect = %+v, want %q", got.value, reply)
	}
}
