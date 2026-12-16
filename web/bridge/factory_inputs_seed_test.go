// web/bridge/factory_inputs_seed_test.go — the seed commits every approved
// input into the checkout's factory folder, and the prompts name those paths
// (design D5).
package bridge

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// gitTextErr runs git and answers its error instead of failing the test: a ref
// that must not exist is checked by whether git can resolve it.
func gitTextErr(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	out, err := c.Output()
	return strings.TrimSpace(string(out)), err
}

// TestSeedWritesEveryApprovedInput proves the second half of D5: a worker never
// depends on a commit it cannot fetch, because the seed commits the approved
// bytes of every input into the checkout's factory folder.
func TestSeedWritesEveryApprovedInput(t *testing.T) {
	g, item, worker, work, _ := factoryGitFixture(t)
	item.Approvals[0].Plan = "the approved design\n"
	item.Approvals[0].PlanFrom = &FactorySource{
		Ref: "docs/x", Path: "docs/latency-diagnostics/async-title-design.md",
		Commit: "ec98256340000000000000000000000000000000", Blob: "b10b",
	}
	head, _, err := g.Seed(context.Background(), item, worker)
	if err != nil {
		t.Fatal(err)
	}

	const rel = "docs/marshal-factory/item-1/inputs/docs/latency-diagnostics/async-title-design.md"
	data, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("the seed did not write the input at %s: %v", rel, err)
	}
	if string(data) != item.Approvals[0].Plan {
		t.Fatalf("the input's bytes = %q, want the approved bytes %q", data, item.Approvals[0].Plan)
	}
	// It is in the seed's commit, not merely in the worktree: a worker's clone
	// gets it.
	committed := gitText(t, work, "show", head+":"+rel)
	if committed != strings.TrimSpace(item.Approvals[0].Plan) {
		t.Fatalf("committed input = %q, want the approved bytes", committed)
	}
	// The approval records no spec source, so the seed writes no spec input.
	if _, err := os.Stat(filepath.Join(work, "docs/marshal-factory/item-1/inputs/docs/spec.md")); !os.IsNotExist(err) {
		t.Fatalf("the seed wrote an input the approval never recorded: %v", err)
	}
}

// TestSeedRefusesInputsItCannotWrite proves the seed's own rule holds for an
// input too: a path that leaves the checkout is refused before the branch is
// created, so an approval cannot make a seed write outside the factory folder.
func TestSeedRefusesInputsItCannotWrite(t *testing.T) {
	g, item, worker, work, _ := factoryGitFixture(t)
	before := gitText(t, work, "rev-parse", "HEAD")
	item.Approvals[0].PlanFrom = &FactorySource{Ref: "docs/x", Path: "../escape.md", Commit: "abc", Blob: "b"}
	_, _, err := g.Seed(context.Background(), item, worker)
	if err == nil {
		t.Fatal("a seed wrote an input outside the checkout")
	}
	if !strings.Contains(err.Error(), "not a path inside the repository") {
		t.Fatalf("refusal = %v, want one naming the path", err)
	}
	if now := gitText(t, work, "rev-parse", "HEAD"); now != before {
		t.Fatalf("the refused seed moved HEAD from %s to %s", before, now)
	}
	if _, branchErr := gitTextErr(t, work, "rev-parse", "--verify", "refs/heads/"+item.Branch); branchErr == nil {
		t.Fatalf("the refused seed created the branch %s", item.Branch)
	}
}

// TestPromptNamesTheSeededCopyOfAnInput proves both prompts name the checkout
// path the seed writes, so a worker whose clone lacks the recorded commit reads
// the approved bytes from its own tree instead of stopping.
func TestPromptNamesTheSeededCopyOfAnInput(t *testing.T) {
	i := loopItem()
	i.Approvals[0].SpecFrom = &FactorySource{
		Ref: "docs/x", Path: "docs/design.md",
		Commit: "1a2b3c4d5e6f", Blob: "b10b",
	}
	want := "docs/marshal-factory/item/inputs/docs/design.md"
	for _, role := range []struct{ kind, worker string }{{"implement", "implementer"}, {"review", "reviewer"}} {
		e := factoryNext(&i, role.kind, role.worker, 1, time.Now())
		prompt, err := BuildFactoryPrompt(i, *e)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(prompt, want) {
			t.Fatalf("%s prompt does not name the seeded copy %q:\n%s", role.kind, want, prompt)
		}
	}
}

// TestReplacementApprovalClaimsNoSeededCopy proves the prompt names a copy only
// where the seed wrote one: the seed runs once, when the branch is created, so a
// later approval revision's inputs are not in the checkout and its prompt must
// not say they are.
func TestReplacementApprovalClaimsNoSeededCopy(t *testing.T) {
	i := loopItem()
	i.Approvals[0].Revision = 2
	i.Approvals[0].SpecFrom = &FactorySource{
		Ref: "docs/x", Path: "docs/design.md",
		Commit: "1a2b3c4d5e6f", Blob: "b10b",
	}
	e := factoryNext(&i, "implement", "implementer", 1, time.Now())
	prompt, err := BuildFactoryPrompt(i, *e)
	if err != nil {
		t.Fatal(err)
	}
	// The source is still named: where the text came from has not changed.
	if !strings.Contains(prompt, "Spec source: docs/design.md at commit 1a2b3c4d5e6f") {
		t.Fatalf("the prompt lost the source it records:\n%s", prompt)
	}
	if strings.Contains(prompt, "docs/marshal-factory/item/inputs/docs/design.md") {
		t.Fatalf("a revision the seed never wrote claims a copy in the checkout:\n%s", prompt)
	}
}
