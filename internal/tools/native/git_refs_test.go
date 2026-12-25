package native

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"marshal/internal/tools/registry"
)

// refTestRepo builds a real git repository for the ref-tool tests.
type refTestRepo struct {
	t    *testing.T
	root string
}

func newRefTestRepo(t *testing.T) *refTestRepo {
	t.Helper()
	r := &refTestRepo{t: t, root: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.git("config", "user.email", "test@example.com")
	r.git("config", "user.name", "Test")
	r.git("config", "commit.gpgsign", "false")
	return r
}

func (r *refTestRepo) git(args ...string) string {
	r.t.Helper()
	out, err := r.gitErr(args...)
	if err != nil {
		r.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return out
}

func (r *refTestRepo) gitErr(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", r.root}, args...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (r *refTestRepo) write(name, content string) {
	r.t.Helper()
	p := filepath.Join(r.root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *refTestRepo) writeBytes(name string, content []byte) {
	r.t.Helper()
	p := filepath.Join(r.root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, content, 0644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *refTestRepo) commit(message string) string {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "-m", message)
	return strings.TrimSpace(r.git("rev-parse", "HEAD"))
}

func (r *refTestRepo) registry() *registry.Registry {
	return r.registryWithLimit(0)
}

func (r *refTestRepo) registryWithLimit(maxOutputBytes int) *registry.Registry {
	r.t.Helper()
	reg := registry.New()
	opts := Options{WorkspaceRoot: r.root, ScratchRoots: []string{}, MaxOutputBytes: maxOutputBytes}
	if err := RegisterAll(reg, opts); err != nil {
		r.t.Fatalf("RegisterAll: %v", err)
	}
	refTools, err := RefTools(opts)
	if err != nil {
		r.t.Fatalf("RefTools: %v", err)
	}
	for _, tool := range refTools {
		if err := reg.Register(tool); err != nil {
			r.t.Fatalf("register %s: %v", tool.Name, err)
		}
	}
	return reg
}

func TestLogAtARef(t *testing.T) {
	repo := newRefTestRepo(t)
	repo.write("file.txt", "main\n")
	repo.commit("main commit")
	repo.git("checkout", "-q", "-b", "feature")
	repo.write("file.txt", "feature\n")
	repo.commit("feature commit")
	repo.git("checkout", "-q", "main")
	repo.write("file.txt", "main again\n")
	repo.commit("later main commit")

	reg := repo.registry()
	res, err := invokeTool(t, reg, "git.log", `{"ref":"feature","limit":5}`)
	if err != nil {
		t.Fatalf("git.log ref: %v", err)
	}
	if !strings.Contains(res.Content, "feature commit") {
		t.Fatalf("git.log feature content = %q, want feature commit", res.Content)
	}
	if strings.Contains(res.Content, "later main commit") {
		t.Fatalf("git.log feature content = %q, must not include main-only commits", res.Content)
	}
	if _, err := invokeTool(t, reg, "git.log", `{"ref":"does-not-exist"}`); err == nil {
		t.Fatal("git.log with an unknown ref returned nil error")
	}
}

func TestShowAtARef(t *testing.T) {
	repo := newRefTestRepo(t)
	repo.write("doc.txt", "one\ntwo\nthree\n")
	repo.write("dir/inner.txt", "inside\n")
	repo.commit("base")
	repo.git("checkout", "-q", "-b", "feature")
	repo.write("doc.txt", "one\nchanged\ntwo\nthree\n")
	repo.commit("change doc")
	repo.writeBytes("blob.bin", []byte{0, 1, 2, 3})
	repo.commit("add binary")
	repo.git("checkout", "-q", "main")

	reg := repo.registry()
	res, err := invokeTool(t, reg, "git.show", `{"ref":"feature","path":"doc.txt"}`)
	if err != nil {
		t.Fatalf("git.show: %v", err)
	}
	if !strings.Contains(res.Content, "changed") {
		t.Fatalf("git.show content = %q, want the branch's version", res.Content)
	}
	if !strings.Contains(res.Content, "2\tchanged") && !strings.Contains(res.Content, "2 changed") {
		t.Fatalf("git.show content = %q, want line numbers", res.Content)
	}

	ranged, err := invokeTool(t, reg, "git.show", `{"ref":"feature","path":"doc.txt","start_line":2,"end_line":2}`)
	if err != nil {
		t.Fatalf("git.show range: %v", err)
	}
	if !strings.Contains(ranged.Content, "changed") || strings.Contains(ranged.Content, "three") {
		t.Fatalf("git.show range content = %q, want only line 2", ranged.Content)
	}

	dir, err := invokeTool(t, reg, "git.show", `{"ref":"feature","path":"dir"}`)
	if err != nil {
		t.Fatalf("git.show folder: %v", err)
	}
	if !strings.Contains(dir.Content, "inner.txt") {
		t.Fatalf("git.show folder content = %q, want inner.txt", dir.Content)
	}

	if _, err := invokeTool(t, reg, "git.show", `{"ref":"feature","path":"missing.txt"}`); err == nil {
		t.Fatal("git.show of a missing path returned nil error")
	}
	if _, err := invokeTool(t, reg, "git.show", `{"ref":"feature","path":"blob.bin"}`); err == nil {
		t.Fatal("git.show of a binary file returned nil error")
	}
}

func TestSearchAtARef(t *testing.T) {
	repo := newRefTestRepo(t)
	repo.write("sub/file.txt", "nothing here\n")
	repo.commit("base")
	repo.git("checkout", "-q", "-b", "feature")
	repo.write("sub/file.txt", "first\nneedle-xyz here\n")
	repo.commit("add needle")
	repo.git("checkout", "-q", "main")

	reg := repo.registry()
	res, err := invokeTool(t, reg, "git.search", `{"ref":"feature","query":"needle-xyz"}`)
	if err != nil {
		t.Fatalf("git.search: %v", err)
	}
	if !strings.Contains(res.Content, "sub/file.txt:2:needle-xyz here") {
		t.Fatalf("git.search content = %q", res.Content)
	}

	filtered, err := invokeTool(t, reg, "git.search", `{"ref":"feature","query":"needle-xyz","path":"sub"}`)
	if err != nil {
		t.Fatalf("git.search path: %v", err)
	}
	if !strings.Contains(filtered.Content, "needle-xyz") {
		t.Fatalf("git.search path content = %q", filtered.Content)
	}

	none, err := invokeTool(t, reg, "git.search", `{"ref":"main","query":"needle-xyz"}`)
	if err != nil {
		t.Fatalf("git.search no matches: %v", err)
	}
	if !strings.Contains(none.Content, "no matches") {
		t.Fatalf("git.search no matches content = %q", none.Content)
	}
}

func TestBranchesMergedAndNot(t *testing.T) {
	repo := newRefTestRepo(t)
	repo.write("a.txt", "base\n")
	base := repo.commit("base")

	// A branch merged with a merge commit.
	repo.git("checkout", "-q", "-b", "merged-branch")
	repo.write("merged.txt", "merged\n")
	repo.commit("merged work")
	repo.git("checkout", "-q", "main")
	repo.git("merge", "-q", "--no-ff", "merged-branch", "-m", "merge merged-branch")

	// A branch squash-merged: its commit is not an ancestor of main.
	repo.git("checkout", "-q", "-b", "squash-branch", base)
	repo.write("squash.txt", "squashed\n")
	repo.commit("squashed work")
	repo.git("checkout", "-q", "main")
	repo.git("merge", "-q", "--squash", "squash-branch")
	repo.git("commit", "-q", "-m", "squash merge")

	// A local branch ahead of main by one commit, and a remote with origin/main
	// and a branch that exists only on origin.
	repo.git("checkout", "-q", "-b", "ahead-branch")
	repo.write("ahead.txt", "ahead\n")
	repo.commit("ahead work")
	repo.git("checkout", "-q", "main")

	bare := t.TempDir()
	cmd := exec.Command("git", "-C", bare, "init", "-q", "--bare")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bare init: %v: %s", err, out)
	}
	repo.git("remote", "add", "origin", bare)
	repo.git("push", "-q", "origin", "main")
	repo.git("remote", "set-head", "origin", "main")
	repo.git("checkout", "-q", "-b", "only-origin")
	repo.write("remote.txt", "remote\n")
	repo.commit("remote only work")
	repo.git("push", "-q", "origin", "only-origin")
	repo.git("checkout", "-q", "main")
	repo.git("branch", "-q", "-D", "only-origin")
	repo.git("fetch", "-q", "origin")

	reg := repo.registry()
	res, err := invokeTool(t, reg, "git.branches", `{}`)
	if err != nil {
		t.Fatalf("git.branches: %v", err)
	}
	content := res.Content
	for _, want := range []string{
		"checked out: main at",
		"ahead of origin/main",
		"default: origin/main at",
		"last fetched:",
		"merged-branch: every commit is in origin/main",
		"squash-branch at",
		"commit is not in origin/main",
		"origin/only-origin at",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("git.branches lacks %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "last fetched: never") {
		t.Errorf("git.branches says never fetched after a fetch:\n%s", content)
	}
	if strings.Contains(content, "merged-branch at") {
		t.Errorf("merged branch reported as unmerged:\n%s", content)
	}

	one, err := invokeTool(t, reg, "git.branches", `{"branch":"squash-branch"}`)
	if err != nil {
		t.Fatalf("git.branches one: %v", err)
	}
	if !strings.Contains(one.Content, "squash-branch at") || !strings.Contains(one.Content, "not in origin/main") {
		t.Fatalf("git.branches squash-branch = %q", one.Content)
	}
	if strings.Contains(one.Content, "merged-branch") {
		t.Fatalf("git.branches one listed other branches:\n%s", one.Content)
	}

	// A branch only on origin can be asked for by its plain name.
	origin, err := invokeTool(t, reg, "git.branches", `{"branch":"only-origin"}`)
	if err != nil {
		t.Fatalf("git.branches only-origin: %v", err)
	}
	if !strings.Contains(origin.Content, "origin/only-origin at") {
		t.Fatalf("git.branches only-origin = %q", origin.Content)
	}

	// Detached head.
	repo.git("checkout", "-q", "--detach", "HEAD")
	detached, err := invokeTool(t, reg, "git.branches", `{}`)
	if err != nil {
		t.Fatalf("git.branches detached: %v", err)
	}
	if !strings.Contains(detached.Content, "checked out: detached at") {
		t.Fatalf("git.branches detached = %q", detached.Content)
	}

	// A repository with no remote.
	plain := newRefTestRepo(t)
	plain.write("p.txt", "plain\n")
	plain.commit("plain commit")
	plainReg := plain.registry()
	noRemote, err := invokeTool(t, plainReg, "git.branches", `{}`)
	if err != nil {
		t.Fatalf("git.branches no remote: %v", err)
	}
	if !strings.Contains(noRemote.Content, "default: none") {
		t.Fatalf("git.branches no remote = %q, want default: none", noRemote.Content)
	}
	if !strings.Contains(noRemote.Content, "last fetched: never") {
		t.Fatalf("git.branches no remote = %q, want last fetched: never", noRemote.Content)
	}
	if !strings.Contains(noRemote.Content, "main at") {
		t.Fatalf("git.branches no remote = %q, want main branch line", noRemote.Content)
	}
}

func TestRefsAreNotOptions(t *testing.T) {
	repo := newRefTestRepo(t)
	repo.write("file.txt", "hello\n")
	repo.commit("base")
	reg := repo.registry()
	marker := filepath.Join(repo.root, "x")
	refs := []string{"--output=x", "-n1", "main\nsecond", "$(touch x)"}
	for _, ref := range refs {
		arg := `{"ref":` + strconv.Quote(ref) + `,"path":"file.txt"}`
		if _, err := invokeTool(t, reg, "git.show", arg); err == nil {
			t.Errorf("git.show accepted ref %q", ref)
		}
		logArg := `{"ref":` + strconv.Quote(ref) + `}`
		if _, err := invokeTool(t, reg, "git.log", logArg); err == nil {
			t.Errorf("git.log accepted ref %q", ref)
		}
		searchArg := `{"ref":` + strconv.Quote(ref) + `,"query":"hello"}`
		if _, err := invokeTool(t, reg, "git.search", searchArg); err == nil {
			t.Errorf("git.search accepted ref %q", ref)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a ref caused a file to be created")
	}
}

func TestRefPathsStayInside(t *testing.T) {
	repo := newRefTestRepo(t)
	repo.write("file.txt", "hello\n")
	repo.commit("base")
	reg := repo.registry()
	paths := []string{"../outside", "/etc/passwd", "dir/../../outside", "file.txt/.."}
	for _, p := range paths {
		args := fmt.Sprintf(`{"ref":"main","path":%s}`, strconv.Quote(p))
		if _, err := invokeTool(t, reg, "git.show", args); err == nil {
			t.Errorf("git.show accepted path %q", p)
		}
		searchArgs := fmt.Sprintf(`{"ref":"main","query":"hello","path":%s}`, strconv.Quote(p))
		if _, err := invokeTool(t, reg, "git.search", searchArgs); err == nil {
			t.Errorf("git.search accepted path %q", p)
		}
	}
}

func TestRegisterAllHasNoRefTools(t *testing.T) {
	root := t.TempDir()
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	for _, name := range []string{"git.branches", "git.show", "git.search"} {
		if _, ok := reg.Lookup(name); ok {
			t.Errorf("RegisterAll registered %s", name)
		}
	}
}

func TestShowReversedRangeAndTreeLikeFile(t *testing.T) {
	repo := newRefTestRepo(t)
	repo.write("doc.txt", "one\ntwo\nthree\nfour\n")
	repo.write("treefile.txt", "tree diagram of thing\nsecond line here\n")
	repo.commit("base")
	reg := repo.registry()

	reversed, err := invokeTool(t, reg, "git.show", `{"ref":"main","path":"doc.txt","start_line":3,"end_line":2}`)
	if err != nil {
		t.Fatalf("git.show reversed range: %v", err)
	}
	if !strings.Contains(reversed.Content, "two") || !strings.Contains(reversed.Content, "three") {
		t.Fatalf("reversed range content = %q, want lines two and three", reversed.Content)
	}
	if strings.Contains(reversed.Content, "one") || strings.Contains(reversed.Content, "four") {
		t.Fatalf("reversed range content = %q, want only lines 2-3", reversed.Content)
	}
	if !strings.Contains(reversed.Content, "swapped") {
		t.Fatalf("reversed range content = %q, want a swap notice", reversed.Content)
	}

	file, err := invokeTool(t, reg, "git.show", `{"ref":"main","path":"treefile.txt"}`)
	if err != nil {
		t.Fatalf("git.show tree-like file: %v", err)
	}
	if !strings.Contains(file.Content, "tree diagram of thing") || strings.Contains(file.Content, "(empty directory)") {
		t.Fatalf("tree-like file content = %q, want the file's own lines", file.Content)
	}
}

func TestShowOversizedAndRanged(t *testing.T) {
	repo := newRefTestRepo(t)
	var b strings.Builder
	for i := 1; i <= 300; i++ {
		fmt.Fprintf(&b, "line %04d %s\n", i, strings.Repeat("x", 40))
	}
	repo.write("big.txt", b.String())
	repo.commit("base")
	reg := repo.registryWithLimit(4096)

	whole, err := invokeTool(t, reg, "git.show", `{"ref":"main","path":"big.txt"}`)
	if err != nil {
		t.Fatalf("git.show oversized: %v", err)
	}
	if !strings.Contains(whole.Content, "line 0001") || !strings.Contains(whole.Content, "line 0050") {
		t.Fatalf("oversized head content = %q, want the first 50 lines", whole.Content)
	}
	if strings.Contains(whole.Content, "line 0051") {
		t.Fatalf("oversized head content = %q, want at most 50 lines", whole.Content)
	}
	if !strings.Contains(whole.Content, "of 300") || !strings.Contains(whole.Content, "continue with git.show start_line=51") {
		t.Fatalf("oversized head content = %q, want the continuation footer", whole.Content)
	}

	ranged, err := invokeTool(t, reg, "git.show", `{"ref":"main","path":"big.txt","start_line":250,"end_line":252}`)
	if err != nil {
		t.Fatalf("git.show oversized range: %v", err)
	}
	if !strings.Contains(ranged.Content, "line 0250") || !strings.Contains(ranged.Content, "line 0252") {
		t.Fatalf("oversized range content = %q, want lines 250-252", ranged.Content)
	}
	if strings.Contains(ranged.Content, "line 0249") || strings.Contains(ranged.Content, "line 0253") {
		t.Fatalf("oversized range content = %q, want only lines 250-252", ranged.Content)
	}
}

func TestRefCommandCancellationIsAnError(t *testing.T) {
	repo := newRefTestRepo(t)
	repo.write("f.txt", "hi\n")
	repo.commit("base")
	set, err := newToolSet(Options{WorkspaceRoot: repo.root, ScratchRoots: []string{}})
	if err != nil {
		t.Fatalf("newToolSet: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = set.resolveRef(ctx, "main")
	if err == nil {
		t.Fatal("resolveRef on a cancelled context returned nil error")
	}
	if isRefNotFound(err) {
		t.Fatalf("cancellation was reported as a missing ref: %v", err)
	}
}
