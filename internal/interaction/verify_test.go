package interaction

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestVerifyRoundTripsThroughJSON pins the stored form: the grant is a real
// field when set, and its absence from a state written before it existed is
// preserved — an older stored state must not acquire the grant on reload.
func TestVerifyRoundTripsThroughJSON(t *testing.T) {
	t.Run("granted survives a round trip", func(t *testing.T) {
		in := State{Mode: ModeAsk, Verify: true, Revision: 4}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if !strings.Contains(string(raw), `"verify":true`) {
			t.Fatalf("marshalled state %s does not carry the verify grant", raw)
		}
		var out State
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out != in {
			t.Fatalf("round trip = %+v, want %+v", out, in)
		}
	})

	t.Run("omitted when false", func(t *testing.T) {
		raw, err := json.Marshal(State{Mode: ModeAsk, Revision: 4})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if strings.Contains(string(raw), "verify") {
			t.Fatalf("state without the grant marshalled %s; want no verify key", raw)
		}
	})

	t.Run("a state stored before the grant reads as ungranted", func(t *testing.T) {
		var out State
		if err := json.Unmarshal([]byte(`{"mode":"ask","auto":false,"system_access":false,"access_revision":2}`), &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out.Verify {
			t.Fatalf("a stored state without a verify key read back as granted: %+v", out)
		}
	})
}

// TestVerifyPatchOnAskAndAct pins D1: verify widens Ask and changes nothing
// for an Act session, which already runs what it admits.
func TestVerifyPatchOnAskAndAct(t *testing.T) {
	t.Run("granted on an ask session", func(t *testing.T) {
		start := State{Mode: ModeAsk, Revision: 3}
		got, err := Apply(start, Patch{Verify: boolPtr(true)})
		if err != nil {
			t.Fatalf("Apply: %v", err)
		}
		want := State{Mode: ModeAsk, Verify: true, Revision: 3}
		if got != want {
			t.Fatalf("Apply = %+v, want %+v", got, want)
		}
	})

	t.Run("accepted on act and changes nothing about it", func(t *testing.T) {
		start := State{Mode: ModeAct, Auto: true, System: true, Revision: 3}
		got, err := Apply(start, Patch{Verify: boolPtr(true)})
		if err != nil {
			t.Fatalf("Apply: %v", err)
		}
		want := State{Mode: ModeAct, Auto: true, System: true, Verify: true, Revision: 3}
		if got != want {
			t.Fatalf("Apply = %+v, want %+v", got, want)
		}
		if got.Mode != ModeAct || !got.Auto || !got.System {
			t.Fatalf("granting verify disturbed the act tuple: %+v", got)
		}
	})

	t.Run("a patch naming only verify is not empty", func(t *testing.T) {
		if _, err := Apply(State{Mode: ModeAsk, Revision: 1}, Patch{Verify: boolPtr(false)}); err != nil {
			t.Fatalf("Apply(verify only) returned %v; want the patch accepted", err)
		}
	})

	t.Run("switching mode does not clear it", func(t *testing.T) {
		start := State{Mode: ModeAsk, Verify: true, Revision: 2}
		got, err := Apply(start, Patch{Mode: modePtr(ModeAct)})
		if err != nil {
			t.Fatalf("Apply: %v", err)
		}
		if !got.Verify {
			t.Fatalf("a mode patch dropped the verify grant: %+v", got)
		}
	})
}

// TestVerifyCeilingRefusal pins the ceiling half: a ceiling that forbids verify
// strips it, and a ceiling that cannot act keeps the session in Ask with the
// grant intact.
func TestVerifyCeilingRefusal(t *testing.T) {
	granted := State{Mode: ModeAsk, Verify: true, Revision: 5}

	refused := Bound(granted, Ceiling{Act: true})
	if refused.Verify {
		t.Fatalf("a ceiling without verify left the grant on: %+v", refused)
	}
	if refused.Mode != ModeAsk {
		t.Fatalf("refusing verify changed the mode to %q", refused.Mode)
	}

	allowed := Bound(granted, Ceiling{Act: true, Verify: true})
	if !allowed.Verify {
		t.Fatalf("a ceiling that carries verify stripped it: %+v", allowed)
	}

	noAct := Bound(granted, Ceiling{Verify: true})
	if noAct.Mode != ModeAsk || !noAct.Verify {
		t.Fatalf("Bound with no Act = %+v, want Ask with verify", noAct)
	}

	if got := Intersect(Ceiling{Verify: true}, Ceiling{}); got.Verify {
		t.Fatalf("intersecting an empty ceiling kept verify: %+v", got)
	}
	if got := Intersect(Ceiling{Verify: true}, Ceiling{Verify: true}); !got.Verify {
		t.Fatalf("intersecting two verifying ceilings dropped verify: %+v", got)
	}
}
