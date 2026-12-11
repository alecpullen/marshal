package contract

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// decodeDrain decodes one drain status payload, the way a client reads it from
// GET /api/daemon's daemon object.
func decodeDrain(t *testing.T, payload string) DrainStatus {
	t.Helper()
	var status DrainStatus
	if err := json.Unmarshal([]byte(payload), &status); err != nil {
		t.Fatalf("decode drain status: %v\n%s", err, payload)
	}
	return status
}

// TestDrainStatusCompatibility holds the drain status to the two things its
// readers depend on: a document from a daemon older than the field stays
// readable exactly as it was, and what this field does report is identity and
// display only — no path, no prompt, no credential.
func TestDrainStatusCompatibility(t *testing.T) {
	// A daemon older than the field reports a held restart and nothing else.
	// The legacy field stays independently decodable: reading the drain never
	// changes what Restart says, and a document without one is not an error.
	t.Run("a daemon older than the field", func(t *testing.T) {
		const legacy = `{
			"version": "0.9.1",
			"profile": "local",
			"pid": 4321,
			"startedAt": 1763300000000,
			"socket": "daemon.sock",
			"projects": ["p1"],
			"pinned": [],
			"children": [],
			"hosts": [],
			"restart": {"reasons": ["build changed"], "waitingFor": "marshal"}
		}`
		var info DaemonInfo
		if err := json.Unmarshal([]byte(legacy), &info); err != nil {
			t.Fatalf("decode a legacy daemon document: %v", err)
		}
		if info.Drain != nil {
			t.Errorf("Drain = %+v on a document without one, want nil", *info.Drain)
		}
		if info.Restart == nil {
			t.Fatal("Restart = nil, want the legacy restart block")
		}
		if got, want := info.Restart.Reasons, []string{"build changed"}; len(got) != 1 || got[0] != want[0] {
			t.Errorf("Restart.Reasons = %v, want %v", got, want)
		}
		if info.Restart.WaitingFor != "marshal" {
			t.Errorf("Restart.WaitingFor = %q, want %q", info.Restart.WaitingFor, "marshal")
		}

		// Re-encoding a legacy document does not invent a drain.
		out, err := json.Marshal(info)
		if err != nil {
			t.Fatalf("encode the legacy daemon document: %v", err)
		}
		if strings.Contains(string(out), `"drain"`) {
			t.Errorf("a legacy document gained a drain key:\n%s", out)
		}
	})

	// Staging is a separate fact from the request: a deployment can publish a
	// pair with no operation asking for it, and that is a readable status.
	t.Run("a staged pair with no operation", func(t *testing.T) {
		status := decodeDrain(t, `{
			"instanceId": "i-1",
			"revision": 4,
			"phase": "",
			"running": {"id": "pair-run", "version": "0.9.1"},
			"staged": {"id": "pair-next", "version": "0.9.2"},
			"observedAt": 1763300000000
		}`)
		if status.InstanceID != "i-1" {
			t.Errorf("InstanceID = %q, want %q", status.InstanceID, "i-1")
		}
		if status.OperationID != "" {
			t.Errorf("OperationID = %q, want empty with no operation", status.OperationID)
		}
		if status.Phase != "" {
			t.Errorf("Phase = %q, want empty with no operation", status.Phase)
		}
		if status.Staged == nil || status.Staged.ID != "pair-next" || status.Staged.Version != "0.9.2" {
			t.Errorf("Staged = %+v, want the staged pair", status.Staged)
		}
		if status.Target != nil {
			t.Errorf("Target = %+v, want nil: staging is not a request", *status.Target)
		}
		if status.Running == nil || status.Running.ID != "pair-run" {
			t.Errorf("Running = %+v, want the running pair", status.Running)
		}
		if status.Revision != 4 {
			t.Errorf("Revision = %d, want 4", status.Revision)
		}
	})

	// Owners waiting for existing work are named, and the count says how much
	// they still hold. Zero running agents is a fact that must survive as
	// zero: a client cannot read absence as "nothing running".
	t.Run("two named project blockers with no running agents", func(t *testing.T) {
		status := decodeDrain(t, `{
			"instanceId": "i-1",
			"operationId": "op-1",
			"revision": 9,
			"phase": "draining",
			"running": {"id": "pair-run", "version": "0.9.1"},
			"target": {"id": "pair-next", "version": "0.9.2"},
			"observedAt": 1763300000000,
			"reason": "two projects still hold admitted work",
			"action": "Finish or stop the work in marshal and webbridge.",
			"blockers": [
				{
					"owner": "owner-1",
					"name": "marshal",
					"generation": 3,
					"running": 0,
					"waiting": 2,
					"detail": "two terminals are open",
					"work": {"instanceId": "i-1", "kind": "session", "id": "s-1"}
				},
				{
					"owner": "owner-2",
					"name": "webbridge",
					"generation": 5,
					"running": 0,
					"waiting": 1,
					"installing": true,
					"detail": "the gate is not installed yet"
				}
			]
		}`)
		if status.Phase != DrainPhaseDraining {
			t.Errorf("Phase = %q, want %q", status.Phase, DrainPhaseDraining)
		}
		if status.Reason == "" || status.Action == "" {
			t.Errorf("Reason = %q, Action = %q, want both filled while draining", status.Reason, status.Action)
		}
		if len(status.Blockers) != 2 {
			t.Fatalf("Blockers = %+v, want two named projects", status.Blockers)
		}
		first, second := status.Blockers[0], status.Blockers[1]
		if first.Name != "marshal" || second.Name != "webbridge" {
			t.Errorf("blocker names = %q, %q, want marshal, webbridge", first.Name, second.Name)
		}
		if first.Running != 0 || second.Running != 0 {
			t.Errorf("blocker running counts = %d, %d, want zero each", first.Running, second.Running)
		}
		if first.Owner != "owner-1" || first.Generation != 3 {
			t.Errorf("first blocker owner/generation = %q/%d", first.Owner, first.Generation)
		}
		if first.Waiting != 2 {
			t.Errorf("first blocker Waiting = %d, want 2", first.Waiting)
		}
		// An owner still installing its gate is a different fact from one
		// waiting for work.
		if !second.Installing {
			t.Errorf("second blocker Installing = false, want true")
		}
		if first.Work == nil {
			t.Fatal("first blocker Work = nil, want the session it holds")
		}
		if first.Work.Kind != WorkKindSession || first.Work.ID != "s-1" || first.Work.InstanceID != "i-1" {
			t.Errorf("first blocker Work = %+v, want the session s-1 on i-1", *first.Work)
		}
		if second.Work != nil {
			t.Errorf("second blocker Work = %+v, want nil", *second.Work)
		}
	})

	// A failed operation says what went wrong and what the operator does next.
	t.Run("a failed operation", func(t *testing.T) {
		status := decodeDrain(t, `{
			"instanceId": "i-1",
			"operationId": "op-2",
			"revision": 12,
			"phase": "failed",
			"running": {"id": "pair-run", "version": "0.9.1"},
			"target": {"id": "pair-next", "version": "0.9.2"},
			"observedAt": 1763300001000,
			"reason": "the new build answered --version and exited before opening its socket",
			"action": "Select a compatible verified pair with marshal daemon recover."
		}`)
		if status.Phase != DrainPhaseFailed {
			t.Errorf("Phase = %q, want %q", status.Phase, DrainPhaseFailed)
		}
		if !strings.Contains(status.Reason, "exited before opening its socket") {
			t.Errorf("Reason = %q, want the failure kept whole", status.Reason)
		}
		if status.Action == "" {
			t.Error("Action is empty on a failed operation, want the operator's next step")
		}
		if len(status.Blockers) != 0 {
			t.Errorf("Blockers = %+v on a failed operation, want none", status.Blockers)
		}
		// The journal revision is what a client compares a redraw against: it
		// advances past the last draining transition.
		if status.Revision != 12 {
			t.Errorf("Revision = %d, want 12", status.Revision)
		}
	})

	// A pair is identified by its own ID, never by its version: two builds of
	// one version are different pairs, and a status that named the version
	// alone could not tell the running build from the one requested.
	t.Run("two builds of one version are different pairs", func(t *testing.T) {
		status := decodeDrain(t, `{
			"instanceId": "i-1",
			"operationId": "op-3",
			"revision": 6,
			"phase": "activating",
			"running": {"id": "pair-a", "version": "0.9.2"},
			"target": {"id": "pair-b", "version": "0.9.2"},
			"observedAt": 1763300002000
		}`)
		if status.Running == nil || status.Target == nil {
			t.Fatalf("running/target = %+v/%+v, want both", status.Running, status.Target)
		}
		if status.Running.Version != status.Target.Version {
			t.Fatalf("versions = %q and %q, want the same version in this case",
				status.Running.Version, status.Target.Version)
		}
		if status.Running.ID == status.Target.ID {
			t.Errorf("pair IDs = %q and %q, want two different builds", status.Running.ID, status.Target.ID)
		}
		// The two pairs encode apart, so a client that compares statuses sees
		// a different target rather than an equal document.
		encoded, err := json.Marshal(status)
		if err != nil {
			t.Fatalf("encode drain status: %v", err)
		}
		if !strings.Contains(string(encoded), `"id":"pair-a"`) || !strings.Contains(string(encoded), `"id":"pair-b"`) {
			t.Errorf("both pair IDs are not on the wire:\n%s", encoded)
		}
	})

	// The phases are the store's, spelled once here.
	t.Run("the phases the store writes", func(t *testing.T) {
		want := map[DrainPhase]string{
			DrainPhaseInstalling:    "installing",
			DrainPhaseDraining:      "draining",
			DrainPhaseTargetChanged: "target_changed",
			DrainPhaseWithdrawing:   "withdrawing",
			DrainPhaseWithdrawn:     "withdrawn",
			DrainPhaseActivating:    "activating",
			DrainPhaseActive:        "active",
			DrainPhaseFailed:        "failed",
			DrainPhaseOverridden:    "overridden",
		}
		for phase, wire := range want {
			if string(phase) != wire {
				t.Errorf("phase %q says %q on the wire, want %q", phase, string(phase), wire)
			}
			encoded, err := json.Marshal(phase)
			if err != nil {
				t.Fatalf("encode phase %q: %v", phase, err)
			}
			if string(encoded) != `"`+wire+`"` {
				t.Errorf("phase %q encodes as %s, want %q", phase, encoded, wire)
			}
		}
	})

	// A status is a projection, not the journal: nothing private travels with
	// it. A path, a prompt or a credential in the payload is dropped rather
	// than carried back out, and what this build does write names no path.
	t.Run("no private path or prompt is serialized", func(t *testing.T) {
		status := decodeDrain(t, `{
			"instanceId": "i-1",
			"operationId": "op-4",
			"revision": 7,
			"phase": "draining",
			"running": {"id": "pair-a", "version": "0.9.2"},
			"target": {"id": "pair-b", "version": "0.9.3", "path": "/home/u/.local/state/marshal/staged/pair-b"},
			"observedAt": 1763300003000,
			"reason": "waiting for marshal to finish",
			"action": "Finish the turn.",
			"root": "/home/u/src/marshal",
			"prompt": "fix the failing test",
			"token": "s3cret",
			"blockers": [
				{
					"owner": "owner-1",
					"name": "marshal",
					"running": 0,
					"prompt": "please stop",
					"detail": "one turn still running"
				}
			]
		}`)
		encoded, err := json.Marshal(status)
		if err != nil {
			t.Fatalf("encode drain status: %v", err)
		}
		out := string(encoded)
		for _, private := range []string{
			"/home/u",
			"staged/pair-b",
			"fix the failing test",
			"please stop",
			"s3cret",
			`"root"`,
			`"prompt"`,
			`"token"`,
			`"path"`,
		} {
			if strings.Contains(out, private) {
				t.Errorf("the encoded status carries %q:\n%s", private, out)
			}
		}
		if strings.Contains(out, "/") {
			t.Errorf("the encoded status carries a path separator:\n%s", out)
		}
		if strings.Contains(out, "marshal") {
			// The display name is allowed; a path is not, and no field of
			// this status holds one.
			if strings.Contains(out, "/marshal") {
				t.Errorf("a display name became a path:\n%s", out)
			}
		}
	})

	// The tray's document and the Studio's fixture carry the same status.
	t.Run("the shared status document carries a drain", func(t *testing.T) {
		const path = "../../../test/contract/daemon-status.json"
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var document struct {
			Daemon json.RawMessage `json:"daemon"`
		}
		if err := json.Unmarshal(raw, &document); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		var info DaemonInfo
		if err := json.Unmarshal(document.Daemon, &info); err != nil {
			t.Fatalf("decode %s's daemon object: %v", path, err)
		}
		if info.Drain == nil {
			t.Fatalf("%s carries no drain status", path)
		}
		if info.Drain.Phase != DrainPhaseDraining {
			t.Errorf("%s: drain phase = %q, want %q", path, info.Drain.Phase, DrainPhaseDraining)
		}
		if info.Drain.InstanceID == "" || info.Drain.Revision == 0 || info.Drain.ObservedAt == 0 {
			t.Errorf("%s: drain identity is incomplete: %+v", path, *info.Drain)
		}
		if len(info.Drain.Blockers) == 0 {
			t.Errorf("%s: drain carries no blockers, so the fixture shows nothing waiting", path)
		}
		if strings.Contains(string(document.Daemon), "/home/u/.local/state") {
			t.Errorf("%s: the daemon object names a private state path", path)
		}
	})
}
