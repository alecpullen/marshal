package agent

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestRecordReturnsRepeatCountForIdenticalSignature(t *testing.T) {
	tr := newProgressTracker()
	h := hashToolResult("same output")
	if got := tr.record("file.read", `{"path":"a.go"}`, h, true); got != 1 {
		t.Fatalf("first record count = %d, want 1", got)
	}
	if got := tr.record("file.read", `{"path":"a.go"}`, h, true); got != 2 {
		t.Fatalf("second record count = %d, want 2", got)
	}
	if got := tr.record("file.read", `{"path":"a.go"}`, h, true); got != 3 {
		t.Fatalf("third record count = %d, want 3", got)
	}
}

func TestDifferentOutputIsNotARepeat(t *testing.T) {
	tr := newProgressTracker()
	tr.record("shell.run", `{"command":"go test"}`, hashToolResult("FAIL: TestX"), true)
	got := tr.record("shell.run", `{"command":"go test"}`, hashToolResult("ok"), true)
	if got != 1 {
		t.Fatalf("same call with different output counted as repeat: count = %d, want 1", got)
	}
}

func TestFailedRepeatsIgnoreResultHash(t *testing.T) {
	tr := newProgressTracker()
	args := `{"patch":"p"}`
	// Same args, different error detail each time (e.g. a differing
	// nearest-region hint): a failure ignores the result hash, so these are
	// one repeated futile call, not three distinct ones.
	for i, out := range []string{"error A", "error B", "error C"} {
		got := tr.record("file.write_patch", args, hashToolResult(out), false)
		if want := i + 1; got != want {
			t.Fatalf("failure record %d count = %d, want %d", i+1, got, want)
		}
		if streak := tr.failedStreak("file.write_patch", args); streak != i+1 {
			t.Fatalf("failedStreak after %d failures = %d, want %d", i+1, streak, i+1)
		}
	}
}

func TestSuccessStillKeysOnResultHash(t *testing.T) {
	tr := newProgressTracker()
	tr.record("shell.run", `{"command":"go test"}`, hashToolResult("FAIL: TestX"), true)
	got := tr.record("shell.run", `{"command":"go test"}`, hashToolResult("ok"), true)
	if got != 1 {
		t.Fatalf("same call with different output counted as repeat: count = %d, want 1", got)
	}
}

func TestFailedStreakResets(t *testing.T) {
	tr := newProgressTracker()
	args := `{"patch":"p"}`
	tr.record("file.write_patch", args, hashToolResult("error A"), false)
	tr.record("file.write_patch", args, hashToolResult("error B"), false)
	if streak := tr.failedStreak("file.write_patch", args); streak != 2 {
		t.Fatalf("failedStreak before success = %d, want 2", streak)
	}
	tr.record("file.write_patch", args, hashToolResult("applied"), true)
	if streak := tr.failedStreak("file.write_patch", args); streak != 0 {
		t.Fatalf("failedStreak after success = %d, want 0", streak)
	}
}

func TestMutatingCallResetsRepeatCounts(t *testing.T) {
	tr := newProgressTracker()
	h := hashToolResult("x")
	tr.record("file.read", `{"path":"a.go"}`, h, true)
	tr.record("file.read", `{"path":"a.go"}`, h, true)
	tr.record("file.write_patch", `{"patch":"p"}`, hashToolResult("applied"), true)
	if got := tr.record("file.read", `{"path":"a.go"}`, h, true); got != 1 {
		t.Fatalf("count after mutating call = %d, want 1 (state changed, re-read is fresh)", got)
	}
}

func TestAssessHardStallOnlyAtThreshold(t *testing.T) {
	tr := newProgressTracker()
	h := hashToolResult("out")
	for i := 0; i < repeatHardStall-1; i++ {
		tr.record("repo.search", `{"query":"q"}`, h, true)
		if a := tr.assess(); a != assessProgressing {
			t.Fatalf("assess after %d repeats = %v, want assessProgressing", i+1, a)
		}
	}
	tr.record("repo.search", `{"query":"q"}`, h, true)
	if a := tr.assess(); a != assessHardStall {
		t.Fatalf("assess at %d repeats = %v, want assessHardStall", repeatHardStall, a)
	}
}

func TestResetCountsClearsStreakButKeepsIdleHistory(t *testing.T) {
	tr := newProgressTracker()
	h := hashToolResult("out")
	for i := 0; i < repeatHardStall; i++ {
		tr.record("repo.search", `{"query":"q"}`, h, true)
	}
	tr.resetCounts()
	if a := tr.assess(); a != assessProgressing {
		t.Fatalf("assess after resetCounts = %v, want assessProgressing", a)
	}
	if got := tr.record("repo.search", `{"query":"q"}`, h, true); got != 1 {
		t.Fatalf("count after resetCounts = %d, want 1", got)
	}
}

func TestConsecutiveIdleStillHardStalls(t *testing.T) {
	tr := newProgressTracker()
	tr.recordIdle("empty")
	tr.recordIdle("empty")
	if a := tr.assess(); a == assessHardStall {
		t.Fatal("2 idles should not hard stall")
	}
	tr.recordIdle("empty")
	if a := tr.assess(); a != assessHardStall {
		t.Fatalf("assess after 3 idles = %v, want assessHardStall", a)
	}
}

func TestToolCallBreaksIdleRun(t *testing.T) {
	tr := newProgressTracker()
	tr.recordIdle("empty")
	tr.recordIdle("empty")
	tr.record("file.read", `{"path":"a.go"}`, hashToolResult("x"), true)
	tr.recordIdle("empty")
	if a := tr.assess(); a == assessHardStall {
		t.Fatal("idle run interrupted by a tool call must not hard stall")
	}
}

func TestFailedRepeatTierThresholds(t *testing.T) {
	args := `{"patch":"p"}`
	streaks := []struct {
		failures int
		wantTier int
	}{
		{0, 0},
		{1, 0},
		{failedRepeatNudge - 1, 0},
		{failedRepeatNudge, failedRepeatNudge},
		{failedRepeatInject - 1, failedRepeatNudge},
		{failedRepeatInject, failedRepeatInject},
		{failedRepeatStall - 1, failedRepeatInject},
		{failedRepeatStall, failedRepeatStall},
		{failedRepeatStall + 5, failedRepeatStall},
	}
	for _, tc := range streaks {
		tr := newProgressTracker()
		for i := 0; i < tc.failures; i++ {
			tr.record("file.write_patch", args, hashToolResult("error"), false)
		}
		if got := tr.failedRepeatTier("file.write_patch", args); got != tc.wantTier {
			t.Fatalf("failedRepeatTier after %d failures = %d, want %d", tc.failures, got, tc.wantTier)
		}
	}
	// A different (name, args) pair has its own independent streak.
	tr := newProgressTracker()
	for i := 0; i < failedRepeatStall; i++ {
		tr.record("file.write_patch", args, hashToolResult("error"), false)
	}
	if got := tr.failedRepeatTier("shell.run", `{"command":"go test"}`); got != 0 {
		t.Fatalf("unrelated pair tier = %d, want 0", got)
	}
}

func TestFailedRepeatStallArmsAssessEarly(t *testing.T) {
	tr := newProgressTracker()
	args := `{"patch":"p"}`
	for i := 0; i < failedRepeatStall-1; i++ {
		tr.record("file.write_patch", args, hashToolResult("error"), false)
	}
	if a := tr.assess(); a != assessProgressing {
		t.Fatalf("assess below failedRepeatStall = %v, want assessProgressing", a)
	}
	tr.record("file.write_patch", args, hashToolResult("error"), false)
	tr.noteFailedRepeatStall()
	if a := tr.assess(); a != assessHardStall {
		t.Fatalf("assess after arming failed-repeat stall = %v, want assessHardStall", a)
	}
	// The arming is not the success-side ladder: repeats never reached
	// repeatHardStall, so the flag is what tripped it.
	if tr.lastRepeat >= repeatHardStall {
		t.Fatalf("test precondition broken: lastRepeat = %d", tr.lastRepeat)
	}
}

func TestFailedRepeatStallClearsOnSuccessAndReset(t *testing.T) {
	args := `{"patch":"p"}`
	clearers := map[string]func(*progressTracker){
		"success": func(tr *progressTracker) {
			tr.record("file.write_patch", args, hashToolResult("applied"), true)
		},
		"resetCounts": func(tr *progressTracker) {
			tr.resetCounts()
		},
		"known mutation": func(tr *progressTracker) {
			tr.record("file.write", `{"path":"new.go","content":"x"}`, hashToolResult("ok"), true)
		},
	}
	for name, clear := range clearers {
		tr := newProgressTracker()
		for i := 0; i < failedRepeatStall; i++ {
			tr.record("file.write_patch", args, hashToolResult("error"), false)
		}
		tr.noteFailedRepeatStall()
		clear(tr)
		if a := tr.assess(); a != assessProgressing {
			t.Fatalf("assess after %s cleared the stall = %v, want assessProgressing", name, a)
		}
	}
}

func TestRepeatReminderLadder(t *testing.T) {
	if got := repeatReminder(1, "file.read", "{}"); got != "" {
		t.Fatalf("reminder at count 1 = %q, want empty", got)
	}
	if got := repeatReminder(2, "file.read", "{}"); got != "" {
		t.Fatalf("reminder at count 2 = %q, want empty", got)
	}
	gentle := repeatReminder(3, "file.read", "{}")
	if !strings.Contains(gentle, "repeating the exact same tool call") {
		t.Fatalf("gentle reminder missing expected text: %q", gentle)
	}
	strong := repeatReminder(5, "file.read", `{"path":"a.go"}`)
	if !strings.Contains(strong, "repeated_times: 5") || !strings.Contains(strong, `{"path":"a.go"}`) {
		t.Fatalf("strong reminder missing count/args: %q", strong)
	}
	stop := repeatReminder(8, "file.read", "{}")
	if !strings.Contains(stop, "Stop all tool calls") {
		t.Fatalf("stop reminder missing expected text: %q", stop)
	}
	if got := repeatReminder(9, "file.read", "{}"); !strings.Contains(got, "Stop all tool calls") {
		t.Fatalf("counts above 8 keep the stop reminder, got %q", got)
	}
}

func TestLastCallReportsMostRecent(t *testing.T) {
	tr := newProgressTracker()
	if _, _, ok := tr.lastCall(); ok {
		t.Fatal("lastCall on empty tracker reported ok")
	}
	tr.record("repo.search", `{"query":"q"}`, hashToolResult("x"), true)
	name, args, ok := tr.lastCall()
	if !ok || name != "repo.search" || args != `{"query":"q"}` {
		t.Fatalf("lastCall = (%q, %q, %v)", name, args, ok)
	}
}

// TestRepeatNeverReadEditInjectsReadFirstHint pins the coaching that ends the
// production retry loop: an edit refused because the file was never read this
// session repeats, and the model re-sends the same edit instead of reading. From
// the second identical failure the message names the file.read call to make.
func TestRepeatNeverReadEditInjectsReadFirstHint(t *testing.T) {
	tr := newProgressTracker()
	const args = `{"path":"internal/app/app.go","old_string":"a","new_string":"b"}`
	execErr := errors.New(`file internal/app/app.go was never read this session; call file.read on internal/app/app.go first, then retry the edit`)

	// The FIRST failure gets no extra hint: the tool's own error already names
	// the read, and the ladder only starts coaching from the nudge threshold.
	count := tr.record("file.edit", args, hashToolResult(execErr.Error()), false)
	if count != 1 {
		t.Fatalf("first failure count = %d, want 1", count)
	}
	if tier := tr.failedRepeatTier("file.edit", args); tier != 0 {
		t.Fatalf("first failure tier = %d, want 0 (below the nudge threshold)", tier)
	}
	if hint := neverReadEditHint("file.edit", json.RawMessage(args), execErr, 0); hint != "" {
		t.Fatalf("the first failure already carried a hint: %q", hint)
	}

	// The identical retry is the loop the hint exists to break.
	tr.record("file.edit", args, hashToolResult(execErr.Error()+" (retry)"), false)
	tier := tr.failedRepeatTier("file.edit", args)
	if tier < failedRepeatNudge {
		t.Fatalf("repeated unread-file failure tier = %d, want at least %d", tier, failedRepeatNudge)
	}
	hint := neverReadEditHint("file.edit", json.RawMessage(args), execErr, tier)
	if hint == "" {
		t.Fatal("a repeated unread-file edit failure produced no read-first hint")
	}
	if !strings.Contains(hint, "file.read internal/app/app.go") {
		t.Fatalf("hint does not name the exact file.read to make: %q", hint)
	}
	if !strings.Contains(hint, "file.edit") || !strings.Contains(hint, neverReadMarker) {
		t.Fatalf("hint does not tie the failure to the tool that must be retried: %q", hint)
	}

	// Unrelated write failures, non-write tools, and below-threshold repeats
	// never receive the directive: it is additive coaching, not a blanket note.
	stale := errors.New("file internal/app/app.go changed on disk; the current region is shown below")
	if hint := neverReadEditHint("file.edit", json.RawMessage(args), stale, tier); hint != "" {
		t.Fatalf("a stale-file failure was coached as an unread file: %q", hint)
	}
	if hint := neverReadEditHint("shell.run", json.RawMessage(args), execErr, tier); hint != "" {
		t.Fatalf("a non-write tool was coached to read: %q", hint)
	}
	if hint := neverReadEditHint("file.edit", json.RawMessage(args), execErr, failedRepeatNudge-1); hint != "" {
		t.Fatalf("a below-threshold repeat was coached: %q", hint)
	}
	// file.write_patch carries its target inside the patch text, so the hint
	// falls back to naming the tool rather than inventing a path.
	patchHint := neverReadEditHint("file.write_patch", json.RawMessage(`{"patch":"x"}`), execErr, tier)
	if !strings.Contains(patchHint, "file.write_patch") || strings.Contains(patchHint, "file.read  now") {
		t.Fatalf("patch hint = %q, want it to name the tool without a blank path", patchHint)
	}
}
