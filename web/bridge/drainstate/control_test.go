package drainstate

import (
	"path/filepath"
	"testing"
)

// controlScript is one stand-in executable reporting prog at version, on the
// first line, and controlLine on a line of its own — or no second line at all
// when controlLine is empty, which is how a build staged before the levels
// existed answers.
func controlScript(prog, version, controlLine string) string {
	body := "#!/bin/sh\necho \"" + prog + " " + version + " (commit c0ffee, built today)\"\n"
	if controlLine != "" {
		body += "echo \"" + controlLine + "\"\n"
	}
	return body
}

// controlBuildDir is one build directory whose two artifacts name the levels a
// real pair names: the agent its own level, the daemon its level and the oldest
// agent level it drives.
func controlBuildDir(t *testing.T, version, agentLine, daemonLine string) string {
	t.Helper()
	dir := t.TempDir()
	writeExecutable(t, filepath.Join(dir, ArtifactMarshal), controlScript(ArtifactMarshal, version, agentLine))
	writeExecutable(t, filepath.Join(dir, ArtifactWebbridge), controlScript(ArtifactWebbridge, version, daemonLine))
	return dir
}

// TestStagingRecordsControlLevels is fast restart R3's staging half: a pair
// carries the control levels its two copies reported, on the artifacts and on
// the pair, so the hand-over decision a waiting drain makes has them without
// probing anything again.
//
// The last case is the one that keeps an older build honest. A pair staged
// before the levels existed names none, and the record must say so with zeros
// rather than inherit a default: the hand-over decision reads zero as "cannot
// hand over", which is the full drain, which is what that daemon did before.
func TestStagingRecordsControlLevels(t *testing.T) {
	t.Run("a pair that names levels records them", func(t *testing.T) {
		state := t.TempDir()
		src := controlBuildDir(t, "2.0.0", "acp-control 3", "acp-control 3 (accepts 2)")

		target, err := StagePair(state, src)
		if err != nil {
			t.Fatalf("stage the pair: %v", err)
		}
		if got, want := target.Marshal.ControlLevel, 3; got != want {
			t.Fatalf("marshal artifact control level = %d, want %d", got, want)
		}
		if got, want := target.Marshal.AcceptsControlLevel, 0; got != want {
			t.Fatalf("marshal artifact accepted level = %d, want %d: an agent declares only what it speaks", got, want)
		}
		if got, want := target.Bridge.ControlLevel, 3; got != want {
			t.Fatalf("bridge artifact control level = %d, want %d", got, want)
		}
		if got, want := target.Bridge.AcceptsControlLevel, 2; got != want {
			t.Fatalf("bridge artifact accepted level = %d, want %d", got, want)
		}
		// The pair is what a drain record carries, so the decision must be
		// readable from the record alone, by a process that did not stage it.
		if got, want := target.ControlLevel, 3; got != want {
			t.Fatalf("pair control level = %d, want %d", got, want)
		}
		if got, want := target.AcceptsControlLevel, 2; got != want {
			t.Fatalf("pair accepted level = %d, want %d", got, want)
		}

		// And it survives the catalog: a restarted daemon reads the selection,
		// not the staging.
		catalog, err := LoadCatalog(state)
		if err != nil {
			t.Fatalf("load the generation catalog: %v", err)
		}
		if got, want := catalog.Selected.AcceptsControlLevel, 2; got != want {
			t.Fatalf("staged selection accepted level = %d, want %d", got, want)
		}
		if got, want := catalog.Selected.Bridge.ControlLevel, 3; got != want {
			t.Fatalf("staged selection bridge level = %d, want %d", got, want)
		}
	})

	t.Run("a pair staged before the levels names none", func(t *testing.T) {
		state := t.TempDir()
		src := controlBuildDir(t, "1.3.0", "", "")

		target, err := StagePair(state, src)
		if err != nil {
			t.Fatalf("stage the pair: %v", err)
		}
		for _, got := range []struct {
			name  string
			level int
		}{
			{"marshal control level", target.Marshal.ControlLevel},
			{"marshal accepted level", target.Marshal.AcceptsControlLevel},
			{"bridge control level", target.Bridge.ControlLevel},
			{"bridge accepted level", target.Bridge.AcceptsControlLevel},
			{"pair control level", target.ControlLevel},
			{"pair accepted level", target.AcceptsControlLevel},
		} {
			if got.level != 0 {
				t.Fatalf("%s = %d, want 0: a build that names no level records none", got.name, got.level)
			}
		}
	})

	t.Run("an unreadable level is no level at all", func(t *testing.T) {
		state := t.TempDir()
		// A line this build cannot read is not a claim it can compare, and
		// reading it as zero-on-one-side would make a broken banner look like a
		// compatible pair.
		src := controlBuildDir(t, "2.1.0", "acp-control x", "acp-control 2 (accepts y)")

		target, err := StagePair(state, src)
		if err != nil {
			t.Fatalf("stage the pair: %v", err)
		}
		if target.Marshal.ControlLevel != 0 || target.Bridge.ControlLevel != 0 || target.AcceptsControlLevel != 0 {
			t.Fatalf("an unreadable acp-control line recorded levels %+v, want none",
				[]int{target.Marshal.ControlLevel, target.Bridge.ControlLevel, target.AcceptsControlLevel})
		}
	})
}
