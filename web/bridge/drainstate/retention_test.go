package drainstate

import (
	"os"
	"path/filepath"
	"testing"
)

// The generation a running daemon was launched from is read from its own
// directory, every time it starts: it is the one thing no restart can recreate
// once it is gone. On a real host a second `daemon stage` of the pair that was
// already selected made the pair its own predecessor, and the generation the
// daemon was running was pruned out from under it. These tests hold the rules
// that keep it (docs/daemon/durable-restart-drain.md, "Durability and failed
// activation": keep both generations until readiness).

// stagedGeneration stages one build and answers its pair.
func stagedGeneration(t *testing.T, state, version string) Target {
	t.Helper()
	target, err := StagePair(state, buildDir(t, version))
	if err != nil {
		t.Fatalf("stage %s: %v", version, err)
	}
	return target
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// TestStagingNeverRemovesAGeneration is the pruning bug: staging deleted every
// directory the catalog did not select, which includes the generation a daemon
// that was never recorded as active is running from.
func TestStagingNeverRemovesAGeneration(t *testing.T) {
	state := t.TempDir()

	// The generation the daemon was launched from, adopted before the catalog
	// learned to record it as active.
	running := stagedGeneration(t, state, "1.0.0")
	second := stagedGeneration(t, state, "1.1.0")
	third := stagedGeneration(t, state, "1.2.0")

	for _, g := range []Target{running, second, third} {
		if !exists(g.Dir) {
			t.Fatalf("staging removed the generation %s (%s); the running daemon can no longer be launched from it", g.ID, g.Version)
		}
	}
}

// TestRestagingTheSelectionKeepsItsPredecessor is the clobber that made the
// pruning fatal: staging identical bytes twice set Previous to the pair that was
// already Previous's successor, and the launcher's idea of the generation to
// fall back to became the target itself.
func TestRestagingTheSelectionKeepsItsPredecessor(t *testing.T) {
	state := t.TempDir()
	running := stagedGeneration(t, state, "1.0.0")
	build := buildDir(t, "1.1.0")
	first, err := StagePair(state, build)
	if err != nil {
		t.Fatalf("stage the new build: %v", err)
	}
	// The same bytes again, from the same directory, as a second run of a deploy
	// helper does.
	again, err := StagePair(state, build)
	if err != nil {
		t.Fatalf("stage the new build again: %v", err)
	}
	if again.ID != first.ID {
		t.Fatalf("the same bytes staged as two pairs: %s and %s", first.ID, again.ID)
	}
	cat := selected(t, state)
	if cat.Selected.ID != first.ID {
		t.Fatalf("selected = %q, want %q", cat.Selected.ID, first.ID)
	}
	if cat.Previous.ID != running.ID {
		t.Fatalf("previous = %q after staging the selection again, want the earlier generation %q", cat.Previous.ID, running.ID)
	}
}

func TestPruneGenerationsKeepsWhatIsInUse(t *testing.T) {
	state := t.TempDir()
	a := stagedGeneration(t, state, "1.0.0")
	b := stagedGeneration(t, state, "1.1.0")
	c := stagedGeneration(t, state, "1.2.0")
	d := stagedGeneration(t, state, "1.3.0")
	// Selected d, previous c; b is the generation the operation replaced and a
	// is the one nothing needs.
	if err := SetActive(state, d.Pair); err != nil {
		t.Fatalf("SetActive: %v", err)
	}
	scratch := filepath.Join(state, generationDirName, stagePrefix+"in-flight")
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		t.Fatalf("make a staging scratch directory: %v", err)
	}

	if err := PruneGenerations(state, b.ID); err != nil {
		t.Fatalf("PruneGenerations: %v", err)
	}
	for name, g := range map[string]Target{"selected": d, "previous": c, "named to keep": b} {
		if !exists(g.Dir) {
			t.Errorf("pruning removed the %s generation %s", name, g.ID)
		}
	}
	if exists(a.Dir) {
		t.Errorf("pruning kept %s, which nothing names", a.ID)
	}
	if !exists(scratch) {
		t.Errorf("pruning removed a scratch directory that belongs to a staging in flight")
	}
}

func TestSetActiveIsTheCatalogsAndSurvivesStaging(t *testing.T) {
	state := t.TempDir()
	running := stagedGeneration(t, state, "1.0.0")
	if err := SetActive(state, running.Pair); err != nil {
		t.Fatalf("SetActive: %v", err)
	}
	stagedGeneration(t, state, "1.1.0")
	stagedGeneration(t, state, "1.2.0")
	cat := selected(t, state)
	if cat.Active.ID != running.ID || cat.Active.Digest != running.Digest || cat.Active.HostDigest != running.HostDigest {
		t.Fatalf("active = %+v after later stagings, want the recorded %+v", cat.Active, running.Pair)
	}
	if err := PruneGenerations(state); err != nil {
		t.Fatalf("PruneGenerations: %v", err)
	}
	if !exists(running.Dir) {
		t.Fatalf("the active generation %s was pruned", running.ID)
	}
	// With no catalog there is nothing to record it beside, and nothing to prune.
	empty := t.TempDir()
	if err := SetActive(empty, running.Pair); err != nil {
		t.Fatalf("SetActive without a catalog: %v", err)
	}
	if err := PruneGenerations(empty); err != nil {
		t.Fatalf("PruneGenerations without a catalog: %v", err)
	}
}

func TestPairOfExecutableNamesTheGenerationItRunsFrom(t *testing.T) {
	state := t.TempDir()
	running := stagedGeneration(t, state, "1.0.0")

	got, ok := PairOfExecutable(state, running.Bridge.Path)
	if !ok {
		t.Fatalf("the staged copy %s is not recognised as a generation", running.Bridge.Path)
	}
	if got.ID != running.ID || got.Digest != running.Digest || got.HostDigest != running.HostDigest {
		t.Fatalf("PairOfExecutable = %+v, want %+v", got, running.Pair)
	}
	if got.Version != running.Version {
		t.Fatalf("version = %q, want the staged %q", got.Version, running.Version)
	}

	// An installed binary is no generation.
	installed := filepath.Join(t.TempDir(), ArtifactWebbridge)
	writeExecutable(t, installed, versionScript(ArtifactWebbridge, "1.0.0"))
	if _, ok := PairOfExecutable(state, installed); ok {
		t.Fatal("an installed binary was taken for a generation")
	}
	// A directory whose copies are not the pair it is named by is not one.
	if err := os.WriteFile(running.Bridge.Path, []byte("#!/bin/sh\necho tampered\n"), 0o755); err != nil {
		t.Fatalf("rewrite the copy: %v", err)
	}
	if _, ok := PairOfExecutable(state, running.Bridge.Path); ok {
		t.Fatal("a generation whose copy was rewritten was still recognised")
	}
}
