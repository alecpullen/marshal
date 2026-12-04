package bridge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testTreeBase is a base commit id: 40 lowercase hex, the shape a capture
// accepts.
const testTreeBase = "0123456789abcdef0123456789abcdef01234567"

// planProjectTree builds a project with one agent worktree under
// .marshal/worktrees, and answers both paths.
func planProjectTree(t *testing.T) (project, tree string) {
	t.Helper()
	project = t.TempDir()
	// A temporary directory can itself sit under a link — macOS hands out
	// /var/..., which is a link to /private/var — so it is resolved once here.
	// Otherwise the refusal test below would pass for the temporary
	// directory's own link rather than the one it planted.
	if resolved, err := filepath.EvalSymlinks(project); err == nil {
		project = resolved
	}
	tree = filepath.Join(project, planWorktreesDir, "wt-1")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatalf("mkdir worktree: %v", err)
	}
	return project, tree
}

func testPlanSnapshots() *PlanSnapshots { return newPlanSnapshots(nil, "") }

// expectTreeRefused asserts the refusal, and that it names the agent alone:
// what an agent reports is not trusted to be a path, and a container's can
// name any place on the host.
func expectTreeRefused(t *testing.T, a Agent, named string) {
	t.Helper()
	tree, ok, err := testPlanSnapshots().tree(a)
	if ok {
		t.Fatalf("tree = %+v, ok, want no worktree", tree)
	}
	if !errors.Is(err, errPlannerUnavailable) {
		t.Fatalf("tree error = %v, want it to wrap errPlannerUnavailable", err)
	}
	if strings.Contains(err.Error(), named) {
		t.Fatalf("tree error = %q, want it to name no path", err)
	}
	if !strings.Contains(err.Error(), a.ID) && (a.Name == "" || !strings.Contains(err.Error(), a.Name)) {
		t.Fatalf("tree error = %q, want it to name agent %s", err, a.ID)
	}
}

// A worktree inside the project's worktrees directory is the tree, resolved,
// with the commit it started from.
func TestAWorktreeInsideTheProjectIsATree(t *testing.T) {
	project, dir := planProjectTree(t)
	a := Agent{ID: "a1", Name: "plan", Project: project, Isolated: true,
		Root: dir, BaseSHA: testTreeBase}

	tree, ok, err := testPlanSnapshots().tree(a)
	if err != nil {
		t.Fatalf("tree: %v", err)
	}
	if !ok {
		t.Fatal("an isolated agent with a worktree has no tree")
	}
	resolved, rerr := filepath.EvalSymlinks(dir)
	if rerr != nil {
		t.Fatalf("resolve worktree: %v", rerr)
	}
	if tree.Dir != resolved {
		t.Fatalf("tree.Dir = %q, want %q", tree.Dir, resolved)
	}
	if tree.Base != testTreeBase {
		t.Fatalf("tree.Base = %q, want %q", tree.Base, testTreeBase)
	}
}

// A recorded root that is not inside the project's worktrees is not a tree:
// the record's path is the agent's report, and only the project's own
// worktrees are the project's.
func TestATreeOutsideTheProjectIsRefused(t *testing.T) {
	project, _ := planProjectTree(t)
	outside := t.TempDir()
	a := Agent{ID: "a1", Name: "plan", Project: project, Isolated: true,
		Root: outside, BaseSHA: testTreeBase}

	expectTreeRefused(t, a, outside)
}

// A root that is a link out of the project reads as the place it points at,
// so resolution is what refuses it.
func TestATreeThatIsALinkOutIsRefused(t *testing.T) {
	project, _ := planProjectTree(t)
	outside := t.TempDir()
	link := filepath.Join(project, planWorktreesDir, "link-out")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	a := Agent{ID: "a1", Name: "plan", Project: project, Isolated: true,
		Root: link, BaseSHA: testTreeBase}

	expectTreeRefused(t, a, outside)
}

// The worktrees directory is where worktrees live, not one of them: the root
// must be strictly inside it.
func TestTheWorktreesDirectoryItselfIsNotATree(t *testing.T) {
	project, _ := planProjectTree(t)
	a := Agent{ID: "a1", Name: "plan", Project: project, Isolated: true,
		Root: filepath.Join(project, planWorktreesDir), BaseSHA: testTreeBase}

	expectTreeRefused(t, a, a.Root)
}

// A containerized agent names its workspace at /work; bridgePath maps that
// back onto the host and answers anything else unchanged. A path that climbs
// out of /work still maps, and lands outside the project's worktrees, which
// the resolution refuses.
func TestAContainersPathOutsideItsWorkIsRefused(t *testing.T) {
	base := t.TempDir()
	rt := &agentRuntime{containerized: true, root: filepath.Join(base, "agent")}
	if err := os.MkdirAll(rt.root, 0o755); err != nil {
		t.Fatalf("mkdir agent root: %v", err)
	}
	escaped := filepath.Join(base, "escaped")
	if err := os.MkdirAll(escaped, 0o755); err != nil {
		t.Fatalf("mkdir escaped: %v", err)
	}
	root, err := rt.bridgePath("/work/../escaped")
	if err != nil {
		t.Fatalf("bridgePath: %v", err)
	}
	if root != escaped {
		t.Fatalf("bridgePath = %q, want %q", root, escaped)
	}
	project, _ := planProjectTree(t)
	a := Agent{ID: "c1", Name: "plan", Project: project, Isolated: true,
		Root: root, BaseSHA: testTreeBase}

	expectTreeRefused(t, a, escaped)
}

// An agent recorded before plan 5 has neither field, and one that is not
// isolated has no worktree of its own: both answer no tree, and no error.
func TestAnOlderAgentHasNoTree(t *testing.T) {
	project, dir := planProjectTree(t)
	for name, a := range map[string]Agent{
		"recorded before plan 5": {ID: "old", Name: "plan", Project: project},
		"isolated but no root": {ID: "old2", Name: "plan", Project: project,
			Isolated: true, BaseSHA: testTreeBase},
		"root but not isolated": {ID: "old3", Name: "plan", Project: project,
			Root: dir, BaseSHA: testTreeBase},
	} {
		t.Run(name, func(t *testing.T) {
			tree, ok, err := testPlanSnapshots().tree(a)
			if ok || err != nil {
				t.Fatalf("tree = %+v, %v, %v; want no tree and no error", tree, ok, err)
			}
		})
	}
}

// The base is an object name or nothing: anything else would be handed to git
// as an argument.
func TestABaseThatIsNotACommitIsRefused(t *testing.T) {
	project, dir := planProjectTree(t)
	for _, base := range []string{
		"",
		"abc",
		"HEAD",
		strings.ToUpper(testTreeBase),
		testTreeBase + "0",
	} {
		t.Run("base "+base, func(t *testing.T) {
			a := Agent{ID: "a1", Name: "plan", Project: project, Isolated: true,
				Root: dir, BaseSHA: base}
			expectTreeRefused(t, a, dir)
		})
	}
}
