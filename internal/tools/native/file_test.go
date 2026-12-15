package native

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/filetrack"
	"marshal/internal/tools/patch"
	"marshal/internal/tools/registry"
)

// TestFileWriteNilTrackerWarns verifies that file.write logs a warning
// when fileTracker is nil and the file already exists (TOOLS-MOD-F13).
func TestFileWriteNilTrackerWarns(t *testing.T) {
	dir := t.TempDir()
	existingPath := filepath.Join(dir, "exists.txt")
	os.WriteFile(existingPath, []byte("old"), 0644)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	slog.SetDefault(logger)
	defer slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	ts := &toolSet{
		root: dir,
		// fileTracker is nil — the gap we're warning about
	}
	tool := ts.fileWriteTool()
	_, err := tool.Handler(context.Background(), registry.ToolCall{
		Name: "file.write",
		Args: json.RawMessage(`{"path":"exists.txt","content":"new"}`),
	})
	if err == nil {
		t.Fatal("expected error for existing file with nil tracker")
	}
	if !strings.Contains(logBuf.String(), "nil fileTracker") {
		t.Errorf("expected warning about nil fileTracker in log, got: %s", logBuf.String())
	}
}

func TestFileReadReadsWholeFile(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "README.md"), "one\ntwo\nthree\n")
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":"README.md"}`)
	if err != nil {
		t.Fatalf("file.read returned error: %v", err)
	}
	if result.Content != "one\ntwo\nthree\n" {
		t.Fatalf("Content = %q", result.Content)
	}
	if !strings.Contains(result.Summary, "README.md") {
		t.Fatalf("Summary = %q, want path", result.Summary)
	}
}

func TestFileReadReadsLineRange(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "notes.txt"), "one\ntwo\nthree\nfour\n")
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":"notes.txt","start_line":2,"end_line":3}`)
	if err != nil {
		t.Fatalf("file.read returned error: %v", err)
	}
	if result.Content != "two\nthree" {
		t.Fatalf("Content = %q, want selected lines", result.Content)
	}
}

func TestFileReadRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	_, err := invokeTool(t, reg, "file.read", `{"path":"../secret.txt"}`)
	if err == nil {
		t.Fatal("file.read traversal returned nil error")
	}
}

func TestFileReadAcceptsAbsolutePathInsideRoot(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "README.md"), "hello\n")
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	args, err := json.Marshal(map[string]string{"path": filepath.Join(root, "README.md")})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	result, err := invokeTool(t, reg, "file.read", string(args))
	if err != nil {
		t.Fatalf("file.read absolute path inside root returned error: %v", err)
	}
	if result.Content != "hello\n" {
		t.Fatalf("Content = %q, want %q", result.Content, "hello\n")
	}
}

func TestFileReadAcceptsAbsolutePathInAdditionalRoot(t *testing.T) {
	projectRoot := t.TempDir()
	worktreePath := t.TempDir()

	docPath := filepath.Join(projectRoot, "docs", "architecture.md")
	writeFile(t, docPath, "architecture\n")

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:   worktreePath,
		AdditionalRoots: []string{projectRoot},
		CommandRunner:   &fakeRunner{},
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	args, err := json.Marshal(map[string]string{"path": docPath})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	result, err := invokeTool(t, reg, "file.read", string(args))
	if err != nil {
		t.Fatalf("file.read absolute path in additional root returned error: %v", err)
	}
	if !strings.Contains(result.Content, "architecture") {
		t.Fatalf("Content should contain the file body, got: %q", result.Content)
	}
}

func TestFileReadRejectsAbsolutePathOutsideAllRoots(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	outsideFile := filepath.Join(other, "secret.txt")
	writeFile(t, outsideFile, "secret\n")

	reg := registry.New()
	// No scratch roots: this test pins the strict boundary, where a path
	// outside the workspace is outside every root the session holds.
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}, ScratchRoots: []string{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	// Absolute path of a file in an unrelated temp dir must fail.
	args, err := json.Marshal(map[string]string{"path": outsideFile})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	_, err = invokeTool(t, reg, "file.read", string(args))
	if err == nil {
		t.Fatal("file.read absolute path outside all roots returned nil error")
	}
	if !strings.Contains(err.Error(), "outside all allowed roots") {
		t.Fatalf("error should name the allowed roots, got: %v", err)
	}

	// /etc/passwd must also fail through the tool.
	_, err = invokeTool(t, reg, "file.read", `{"path":"/etc/passwd"}`)
	if err == nil {
		t.Fatal("file.read /etc/passwd returned nil error")
	}
}

// TestFileRead_AllowlistedPostmortem pins that file.read reaches a
// Marshal-owned postmortem path under $HOME via the ~/ form, without a
// workspace override.
func TestFileRead_AllowlistedPostmortem(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	writeFile(t, filepath.Join(home, ".config", "marshal", "postmortems", "proj", "sess_x.json"), `{"session":"x"}`+"\n")

	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: t.TempDir(), CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":"~/.config/marshal/postmortems/proj/sess_x.json"}`)
	if err != nil {
		t.Fatalf("file.read allowlisted postmortem returned error: %v", err)
	}
	if !strings.Contains(result.Content, `"session":"x"`) {
		t.Fatalf("Content = %q, want the fixture body", result.Content)
	}
}

// TestFileRead_AllowlistSkills pins the skills allowlist entry.
func TestFileRead_AllowlistSkills(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	writeFile(t, filepath.Join(home, ".config", "marshal", "skills", "foo", "SKILL.md"), "# Skill\n")

	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: t.TempDir(), CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":"~/.config/marshal/skills/foo/SKILL.md"}`)
	if err != nil {
		t.Fatalf("file.read allowlisted skill returned error: %v", err)
	}
	if !strings.Contains(result.Content, "# Skill") {
		t.Fatalf("Content = %q, want the fixture body", result.Content)
	}
}

// TestFileRead_ConfigTomlNotAllowlisted pins that config.toml is deliberately
// NOT readable: it can hold literal provider api_key values, which file.read
// would hand to the model verbatim. config.read serves it with keys masked.
func TestFileRead_ConfigTomlNotAllowlisted(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	writeFile(t, filepath.Join(home, ".config", "marshal", "config.toml"), "[providers.x]\napi_key = \"sk-live-secret\"\n")

	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: t.TempDir(), CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	_, err := invokeTool(t, reg, "file.read", `{"path":"~/.config/marshal/config.toml"}`)
	if err == nil {
		t.Fatal("file.read on config.toml returned nil error; it must not expose literal api_key values")
	}
	if !errors.Is(err, ErrPathEscapes) {
		t.Fatalf("err = %v, want ErrPathEscapes", err)
	}
}

// TestFileRead_AllowlistSymlinkPivotRejected pins the end-to-end behaviour of
// the allowlist against a symlink planted inside an allowlisted directory: the
// read must be refused rather than following the link off the allowlist.
func TestFileRead_AllowlistSymlinkPivotRejected(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink semantics differ on Windows")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.txt"), "TOP-SECRET\n")
	postmortems := filepath.Join(home, ".config", "marshal", "postmortems")
	if err := os.MkdirAll(postmortems, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(postmortems, "leak")); err != nil {
		t.Fatal(err)
	}

	reg := registry.New()
	// No scratch roots: this test pins the strict boundary, where the
	// allowlist is the only way out of the workspace.
	if err := RegisterAll(reg, Options{WorkspaceRoot: t.TempDir(), CommandRunner: &fakeRunner{}, ScratchRoots: []string{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	_, err := invokeTool(t, reg, "file.read", `{"path":"~/.config/marshal/postmortems/leak/secret.txt"}`)
	if err == nil {
		t.Fatal("file.read followed a symlink out of the allowlisted directory")
	}
}

// TestFileReadThroughSeededWorktreeSymlink reproduces the production shape a
// worktree session sees: `.docs-archive` is a real directory inside the
// worktree whose top-level entries are symlinks into the project root, and the
// project root is an additional root. A lexically-contained path whose symlink
// resolves into a LATER root must resolve there rather than failing on the
// first root's containment check.
func TestFileReadThroughSeededWorktreeSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink semantics differ on Windows")
	}
	projectRoot := t.TempDir()
	worktreePath := t.TempDir()

	// The real archive lives in the project root.
	writeFile(t, filepath.Join(projectRoot, ".docs-archive", "superpowers", "plans", "p.md"), "# plan body\n")
	// The worktree gets a real .docs-archive directory with a per-entry
	// symlink, which is what the seeder now creates.
	if err := os.MkdirAll(filepath.Join(worktreePath, ".docs-archive"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(
		filepath.Join(projectRoot, ".docs-archive", "superpowers"),
		filepath.Join(worktreePath, ".docs-archive", "superpowers"),
	); err != nil {
		t.Fatal(err)
	}

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:   worktreePath,
		AdditionalRoots: []string{projectRoot},
		CommandRunner:   &fakeRunner{},
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":".docs-archive/superpowers/plans/p.md"}`)
	if err != nil {
		t.Fatalf("file.read through a seeded worktree archive returned error: %v", err)
	}
	if !strings.Contains(result.Content, "# plan body") {
		t.Fatalf("Content = %q, want the archive body", result.Content)
	}
}

// TestFileReadRejectsSymlinkTargetOutsideAllRoots pins the containment rule the
// multi-root fallthrough must not break: when a worktree path is a symlink
// whose target lies outside EVERY root, the request is refused — even though a
// same-named path exists in a later root. Answering from that lookalike would
// silently return a different file than the one asked for.
func TestFileReadRejectsSymlinkTargetOutsideAllRoots(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink semantics differ on Windows")
	}
	external := t.TempDir()
	writeFile(t, filepath.Join(external, "notes.md"), "EXTERNAL ORIGINAL\n")

	projectRoot := t.TempDir()
	writeFile(t, filepath.Join(projectRoot, "notes.md"), "PROJECT VERSION\n")

	worktreePath := t.TempDir()
	if err := os.Symlink(filepath.Join(external, "notes.md"), filepath.Join(worktreePath, "notes.md")); err != nil {
		t.Fatal(err)
	}

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:   worktreePath,
		AdditionalRoots: []string{projectRoot},
		CommandRunner:   &fakeRunner{},
		// No scratch roots: this test pins the strict boundary, where a
		// path outside the workspace is outside every root the session
		// holds.
		ScratchRoots: []string{},
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":"notes.md"}`)
	if err == nil {
		t.Fatalf("file.read answered from a different location: %q", result.Content)
	}
	if !errors.Is(err, ErrPathEscapes) {
		t.Fatalf("err = %v, want ErrPathEscapes", err)
	}
}

// TestFileWriteRejectsSymlinkTargetOutsideAllRoots is the write-side twin: an
// agent isolated in a worktree must not be able to edit a same-named file in
// the project checkout through a symlink, which would break the isolation
// internal/worktree exists to provide.
func TestFileWriteRejectsSymlinkTargetOutsideAllRoots(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink semantics differ on Windows")
	}
	external := t.TempDir()
	writeFile(t, filepath.Join(external, "notes.md"), "EXTERNAL ORIGINAL\n")

	projectRoot := t.TempDir()
	target := filepath.Join(projectRoot, "notes.md")
	writeFile(t, target, "PROJECT VERSION\n")

	worktreePath := t.TempDir()
	if err := os.Symlink(filepath.Join(external, "notes.md"), filepath.Join(worktreePath, "notes.md")); err != nil {
		t.Fatal(err)
	}

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:   worktreePath,
		AdditionalRoots: []string{projectRoot},
		CommandRunner:   &fakeRunner{},
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	args, err := json.Marshal(map[string]string{
		"path":    "notes.md",
		"content": "PATCHED BY AGENT IN WORKTREE\n",
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err := invokeTool(t, reg, "file.write", string(args)); err == nil {
		t.Fatal("file.write through a symlink outside all roots returned nil error")
	}

	// The isolation guarantee: the project checkout is untouched.
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read project file: %v", err)
	}
	if string(got) != "PROJECT VERSION\n" {
		t.Fatalf("project checkout was modified: %q", got)
	}
}

// TestFileReadDoubledWorktreePrefixDiagnostic pins that the file tools — not
// just the git tools that route through SafeResolve — explain a repeated
// .marshal/worktrees/<branch>/ prefix instead of returning a bare not-found.
func TestFileReadDoubledWorktreePrefixDiagnostic(t *testing.T) {
	root := t.TempDir()

	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	doubled := filepath.ToSlash(filepath.Join(
		".marshal", "worktrees", "feat-x",
		".marshal", "worktrees", "feat-x", "foo.go",
	))
	args, err := json.Marshal(map[string]string{"path": doubled})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	_, err = invokeTool(t, reg, "file.read", string(args))
	if err == nil {
		t.Fatal("file.read on a doubled worktree prefix returned nil error")
	}
	if !strings.Contains(err.Error(), "duplicated worktree segment") {
		t.Fatalf("error should explain the duplicated prefix, got: %v", err)
	}
	if !strings.Contains(err.Error(), "foo.go") {
		t.Fatalf("error should suggest the collapsed path, got: %v", err)
	}
}

// TestFileReadDoubledWorktreePrefixRealPathAllowed pins that the doubled-prefix
// diagnostic yields to reality: a workspace that genuinely nests that layout
// must stay readable rather than being rejected as a mistaken prefix.
func TestFileReadDoubledWorktreePrefixRealPathAllowed(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(
		".marshal", "worktrees", "feat-x",
		".marshal", "worktrees", "feat-x",
	)
	writeFile(t, filepath.Join(root, real, "example.md"), "documented layout\n")

	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	args, err := json.Marshal(map[string]string{
		"path": filepath.ToSlash(filepath.Join(real, "example.md")),
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	result, err := invokeTool(t, reg, "file.read", string(args))
	if err != nil {
		t.Fatalf("a real doubly-nested path was rejected: %v", err)
	}
	if !strings.Contains(result.Content, "documented layout") {
		t.Fatalf("Content = %q, want the file body", result.Content)
	}
}

// TestFileRead_NotAllowlistedEtcPasswd pins that the escape rejection still
// fires for a non-allowlisted absolute path and that the enriched error names
// the readable set.
func TestFileRead_NotAllowlistedEtcPasswd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: t.TempDir(), CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	_, err := invokeTool(t, reg, "file.read", `{"path":"/etc/passwd"}`)
	if err == nil {
		t.Fatal("file.read /etc/passwd returned nil error")
	}
	if !errors.Is(err, ErrPathEscapes) {
		t.Fatalf("err = %v, want ErrPathEscapes", err)
	}
	if !strings.Contains(err.Error(), "postmortems") {
		t.Fatalf("error should list the readable set, got: %v", err)
	}
}

// TestFileWrite_AllowlistedStillRejects pins that the allowlist is read-only:
// a write aimed at an allowlisted Marshal-owned path is rejected and the file
// on disk is left untouched.
func TestFileWrite_AllowlistedStillRejects(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	target := filepath.Join(home, ".config", "marshal", "postmortems", "proj", "sess_x.json")
	writeFile(t, target, "original\n")
	before, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: t.TempDir(), CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	args, err := json.Marshal(map[string]string{
		"path":    "~/.config/marshal/postmortems/proj/sess_x.json",
		"content": "overwritten\n",
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err := invokeTool(t, reg, "file.write", string(args)); err == nil {
		t.Fatal("file.write to an allowlisted path returned nil error")
	}

	// The allowlist is read-only: the write must not have landed.
	after, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("re-read fixture: %v", err)
	}
	if string(after) != string(before) {
		t.Fatalf("allowlisted file was modified: got %q, want %q", after, before)
	}
}

func TestFileReadRejectsSymlinkEscapingAbsolutePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink tests not supported on Windows")
	}
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(outside, "secret.txt"), "secret\n")

	reg := registry.New()
	// No scratch roots: this test pins the strict boundary, where a path
	// outside the workspace is outside every root the session holds.
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}, ScratchRoots: []string{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	args, err := json.Marshal(map[string]string{"path": filepath.Join(root, "link", "secret.txt")})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	_, err = invokeTool(t, reg, "file.read", string(args))
	if err == nil {
		t.Fatal("file.read symlink-escaping absolute path returned nil error")
	}
	if !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("error should mention escape, got: %v", err)
	}
}

func TestFileReadSwapsReversedRange(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "notes.txt"), "one\ntwo\nthree\nfour\n")
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	res, err := invokeTool(t, reg, "file.read", `{"path":"notes.txt","start_line":3,"end_line":2}`)
	if err != nil {
		t.Fatalf("file.read reversed range should be swapped, not rejected: %v", err)
	}
	if !strings.Contains(res.Content, "two") || !strings.Contains(res.Content, "three") {
		t.Fatalf("swapped range should read lines 2-3, got: %q", res.Content)
	}
	if res.Notice == nil || res.Notice.Kind != registry.NoticeRangeSwapped {
		t.Fatalf("expected range_swapped notice, got: %+v", res.Notice)
	}
	if !strings.Contains(res.Notice.Text, "requested 3-2") {
		t.Fatalf("notice should name the requested range, got: %q", res.Notice.Text)
	}
	if got := res.Notice.Data["requested_start_line"]; got != 3 {
		t.Fatalf("notice data requested_start_line = %v, want 3", got)
	}
}

// TestFileReadReversedRangeKeepsContentNotice pins the precedence rule: a
// notice describing the content actually returned (truncation, oversize) wins
// over the advisory range-swap notice, so the model is never told the range was
// swapped at the cost of losing why the output was cut.
func TestFileReadReversedRangeKeepsContentNotice(t *testing.T) {
	root := t.TempDir()
	var sb strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&sb, "line %05d\n", i)
	}
	writeFile(t, filepath.Join(root, "big.txt"), sb.String())
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	res, err := invokeTool(t, reg, "file.read", `{"path":"big.txt","start_line":9000,"end_line":10}`)
	if err != nil {
		t.Fatalf("file.read reversed range on oversized file: %v", err)
	}
	if res.Notice == nil {
		t.Fatal("expected a notice on an oversized ranged read")
	}
	if res.Notice.Kind == registry.NoticeRangeSwapped {
		t.Fatalf("content notice should win over range_swapped, got %q", res.Notice.Kind)
	}
}

func TestFileReadFallsBackToHeadWhenLargerThanOutputLimit(t *testing.T) {
	root := t.TempDir()
	var sb strings.Builder
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&sb, "line %05d\n", i)
	}
	writeFile(t, filepath.Join(root, "big.txt"), sb.String())

	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	// file.read no longer rejects the whole file: it exceeds the default
	// per-tool output limit, so it falls back to showing the head with a
	// footer telling the model how to continue.
	head, err := invokeTool(t, reg, "file.read", `{"path":"big.txt"}`)
	if err != nil {
		t.Fatalf("file.read should fall back to a head read, got error: %v", err)
	}
	if !strings.Contains(head.Content, "showing lines") {
		t.Fatalf("file.read oversized fallback missing footer: %q", head.Content)
	}
	if head.Notice == nil || head.Notice.Kind != registry.NoticeOversizeFallback {
		t.Fatalf("file.read oversized Notice = %#v, want %q", head.Notice, registry.NoticeOversizeFallback)
	}
}

func TestFileReadMissingFileSuggestsClosestPaths(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "README.md"), "hello\n")

	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	projectID, err := database.GetOrCreateProject(root, "test")
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	indexedAt := time.Date(2026, 7, 2, 10, 0, 0, 0, time.UTC)
	files := []db.FileIndex{
		{Path: "internal/app/main.go", Language: "go", Hash: "a", SizeBytes: 1, LastIndexedAt: indexedAt},
		{Path: "internal/db/files.go", Language: "go", Hash: "b", SizeBytes: 2, LastIndexedAt: indexedAt},
	}
	if err := database.SaveFileIndex(projectID, files); err != nil {
		t.Fatalf("SaveFileIndex: %v", err)
	}

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		DB:            database,
		ProjectID:     projectID,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	_, err = invokeTool(t, reg, "file.read", `{"path":"src/main.go"}`)
	if err == nil {
		t.Fatal("expected error for missing file")
	}
	errMsg := err.Error()
	if !strings.Contains(errMsg, "closest indexed paths") {
		t.Fatalf("error should mention closest indexed paths, got: %s", errMsg)
	}
	if !strings.Contains(errMsg, "internal/app/main.go") {
		t.Fatalf("error should suggest internal/app/main.go, got: %s", errMsg)
	}
}

// TestFileReadHugeFileFallsBackToHead pins the Task 2 contract: a file above
// the per-tool read budget no longer errors; file.read shows the head plus a
// footer telling the model how to continue. (This replaced the older
// TestFileReadRefusesHugeFile, which asserted the pre-Task-2 error behavior.)
func TestFileReadHugeFileFallsBackToHead(t *testing.T) {
	tmp := t.TempDir()
	big := filepath.Join(tmp, "big.txt")
	// A file comfortably larger than the configured 8 KiB read budget.
	var sb strings.Builder
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&sb, "line %05d\n", i)
	}
	if err := os.WriteFile(big, []byte(sb.String()), 0644); err != nil {
		t.Fatalf("write big: %v", err)
	}

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:  tmp,
		CommandRunner:  &fakeRunner{},
		MaxOutputBytes: 8 * 1024,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":"big.txt"}`)
	if err != nil {
		t.Fatalf("file.read oversized file should fall back to a head read, got error: %v", err)
	}
	if !strings.Contains(result.Content, "showing lines") {
		t.Fatalf("Content should contain the head-fallback footer, got: %q", result.Content)
	}
	if result.Notice == nil || result.Notice.Kind != registry.NoticeOversizeFallback {
		t.Fatalf("Notice = %#v, want kind %q", result.Notice, registry.NoticeOversizeFallback)
	}
}

func TestFileReadOversizedHeadFallback(t *testing.T) {
	root := t.TempDir()
	var sb strings.Builder
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&sb, "line %05d padding padding\n", i)
	}
	writeFile(t, filepath.Join(root, "big.txt"), sb.String())

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:  root,
		CommandRunner:  &fakeRunner{},
		MaxOutputBytes: 1024,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":"big.txt"}`)
	if err != nil {
		t.Fatalf("file.read returned error: %v", err)
	}
	if !strings.Contains(result.Content, "showing lines") {
		t.Fatalf("Content should contain the head-plus-footer, got: %q", result.Content)
	}
	if !strings.Contains(result.Summary, "oversized head fallback") {
		t.Fatalf("Summary = %q, want it to mention the oversized head fallback", result.Summary)
	}
	if result.Notice == nil {
		t.Fatal("expected a Notice on the oversized head fallback")
	}
	if result.Notice.Kind != registry.NoticeOversizeFallback {
		t.Fatalf("Notice.Kind = %q, want %q", result.Notice.Kind, registry.NoticeOversizeFallback)
	}
	if got := result.Notice.Data["total_lines"]; got != 300 {
		t.Fatalf("Notice.Data[total_lines] = %v, want 300", got)
	}
}

// oversizedLinesFixture writes a file of n lines ("line %05d padding" style)
// whose byte size comfortably exceeds the configured read budget, and returns
// the path. The line format is stable so tests can assert real line content.
func oversizedLinesFixture(t *testing.T, dir, name string, n int) string {
	t.Helper()
	var sb strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&sb, "line %05d\n", i)
	}
	path := filepath.Join(dir, name)
	writeFile(t, path, sb.String())
	return path
}

// TestFileReadOversizedRangedReadReturnsRequestedWindow pins the approved fix:
// a range request against an oversized file returns the requested window
// (real line content), not the head.
func TestFileReadOversizedRangedReadReturnsRequestedWindow(t *testing.T) {
	root := t.TempDir()
	oversizedLinesFixture(t, root, "big.txt", 2000)

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:  root,
		CommandRunner:  &fakeRunner{},
		MaxOutputBytes: 8 * 1024,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":"big.txt","start_line":101,"end_line":103}`)
	if err != nil {
		t.Fatalf("file.read ranged oversized returned error: %v", err)
	}
	// Line 101 is index 100: "line 00100".
	for _, want := range []string{"line 00100", "line 00101", "line 00102"} {
		if !strings.Contains(result.Content, want) {
			t.Fatalf("Content missing %q:\n%s", want, result.Content)
		}
	}
	if strings.Contains(result.Content, "line 00000") {
		t.Fatalf("ranged read must not return the head:\n%s", result.Content)
	}
	if result.Notice == nil || result.Notice.Kind != registry.NoticeOversizeFallback {
		t.Fatalf("Notice = %#v, want kind %q", result.Notice, registry.NoticeOversizeFallback)
	}
	if got := result.Notice.Data["total_lines"]; got != 2000 {
		t.Fatalf("Notice.Data[total_lines] = %v, want 2000", got)
	}
	if got := result.Notice.Data["shown_lines"]; got != 3 {
		t.Fatalf("Notice.Data[shown_lines] = %v, want 3", got)
	}
	if got := result.Notice.Data["start_line"]; got != 101 {
		t.Fatalf("Notice.Data[start_line] = %v, want 101", got)
	}
}

// TestFileReadOversizedHeadContinuationAdvances is the regression that
// motivated the fix: the head fallback's advertised continuation
// (file.read start_line=N+1) must return a *different* window, not the same
// head forever.
func TestFileReadOversizedHeadContinuationAdvances(t *testing.T) {
	root := t.TempDir()
	oversizedLinesFixture(t, root, "big.txt", 2000)

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:  root,
		CommandRunner:  &fakeRunner{},
		MaxOutputBytes: 8 * 1024,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	head, err := invokeTool(t, reg, "file.read", `{"path":"big.txt"}`)
	if err != nil {
		t.Fatalf("file.read head returned error: %v", err)
	}
	if !strings.Contains(head.Content, "line 00000") {
		t.Fatalf("head should contain the first line:\n%s", head.Content)
	}

	// Parse the advertised continuation from the footer.
	idx := strings.Index(head.Content, "continue with file.read start_line=")
	if idx < 0 {
		t.Fatalf("head footer missing advertised continuation:\n%s", head.Content)
	}
	rest := head.Content[idx+len("continue with file.read start_line="):]
	digits := rest
	for i, r := range rest {
		if r < '0' || r > '9' {
			digits = rest[:i]
			break
		}
	}
	next, err := strconv.Atoi(digits)
	if err != nil {
		t.Fatalf("could not parse advertised start_line %q: %v", digits, err)
	}

	cont, err := invokeTool(t, reg, "file.read", fmt.Sprintf(`{"path":"big.txt","start_line":%d}`, next))
	if err != nil {
		t.Fatalf("file.read continuation returned error: %v", err)
	}
	// The continuation window starts at the advertised line, not at line 1.
	first := fmt.Sprintf("line %05d", next-1)
	if !strings.Contains(cont.Content, first) {
		t.Fatalf("continuation window should contain %q:\n%s", first, cont.Content)
	}
	if strings.Contains(cont.Content, "line 00000") {
		t.Fatalf("continuation returned the head again (infinite loop):\n%s", cont.Content)
	}
	if cont.Content == head.Content {
		t.Fatal("continuation returned identical content to the head")
	}
}

// TestFileReadOversizedRangeStartPastEOF mirrors selectLines' in-budget
// behavior: a start beyond the last line is an empty window, not an error.
func TestFileReadOversizedRangeStartPastEOF(t *testing.T) {
	root := t.TempDir()
	oversizedLinesFixture(t, root, "big.txt", 300)

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:  root,
		CommandRunner:  &fakeRunner{},
		MaxOutputBytes: 1024,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":"big.txt","start_line":5000,"end_line":5100}`)
	if err != nil {
		t.Fatalf("file.read start past EOF returned error: %v", err)
	}
	if result.Content != "" {
		t.Fatalf("Content = %q, want empty window", result.Content)
	}
	if !strings.Contains(result.Summary, "past the end of the file") {
		t.Fatalf("Summary = %q, want a past-EOF note", result.Summary)
	}
}

// TestFileReadOversizedRangeByteBudgetTruncation covers a window that is cut
// by the output byte budget: it carries the slice-truncation footer and the
// NoticeSliceTruncated notice (with accurate window/total fields).
func TestFileReadOversizedRangeByteBudgetTruncation(t *testing.T) {
	root := t.TempDir()
	oversizedLinesFixture(t, root, "big.txt", 400)

	const limit = 1024
	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:  root,
		CommandRunner:  &fakeRunner{},
		MaxOutputBytes: limit,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	// Whole-file window: its byte size far exceeds the limit, so it is cut.
	result, err := invokeTool(t, reg, "file.read", `{"path":"big.txt","start_line":1,"end_line":400}`)
	if err != nil {
		t.Fatalf("file.read returned error: %v", err)
	}
	if result.Notice == nil || result.Notice.Kind != registry.NoticeSliceTruncated {
		t.Fatalf("Notice = %#v, want kind %q", result.Notice, registry.NoticeSliceTruncated)
	}
	if !strings.Contains(result.Content, "output truncated at") {
		t.Fatalf("Content should contain the truncation footer, got: %q", result.Content)
	}
	if got := result.Notice.Data["total_lines"]; got != 400 {
		t.Fatalf("Notice.Data[total_lines] = %v, want 400", got)
	}
	// shown_lines must reflect the emitted window, which is cut short of 400.
	// Each line is 11 bytes ("line %05d" + '\n'), so the 1024 emitted bytes
	// end at the newline of line 93; line 94 is cut mid-line and is therefore
	// only partially shown. Exactly 93 lines are fully shown. Reporting more
	// would advertise part of line 94 as shown and send a caller following the
	// continuation past bytes it never received.
	shown, ok := result.Notice.Data["shown_lines"].(int)
	if !ok {
		t.Fatalf("Notice.Data[shown_lines] = %#v, want int", result.Notice.Data["shown_lines"])
	}
	if shown != 93 {
		t.Fatalf("Notice.Data[shown_lines] = %d, want 93", shown)
	}
	if end, _ := result.Notice.Data["end_line"].(int); end != 93 {
		t.Fatalf("Notice.Data[end_line] = %v, want 93", result.Notice.Data["end_line"])
	}
	if start, _ := result.Notice.Data["start_line"].(int); start != 1 {
		t.Fatalf("Notice.Data[start_line] = %v, want 1", result.Notice.Data["start_line"])
	}
	// The footer text must agree with the data it advertises.
	if !strings.Contains(result.Content, "showing lines 1-93 of 400") {
		t.Fatalf("Content footer should advertise lines 1-93, got:\n%s", result.Content)
	}
	if len(result.Content) < limit {
		t.Fatalf("emitted prefix is %d bytes, want at least %d", len(result.Content), limit)
	}
	if !strings.Contains(result.Content, "continue with file.read start_line=94") {
		t.Fatalf("Content footer should advertise start_line=94, got:\n%s", result.Content)
	}
	// The emitted prefix must end mid-line: that is the partially shown line 94,
	// so the last body byte before the marker is not a line break.
	if result.Content[limit-1] == '\n' {
		t.Fatalf("the truncated body should end mid-line (line 94), not at a line break")
	}
}

// TestFileReadOversizedRangeSingleOverlongLineFooter pins that the degenerate
// branch (the window's first line alone exceeds the whole output budget) does
// not recommend file.page: file.page applies the same output budget, so it
// cannot recover the tail of the line either. The footer must point at a route
// that can actually work.
func TestFileReadOversizedRangeSingleOverlongLineFooter(t *testing.T) {
	root := t.TempDir()
	// One line far longer than the budget; the trailing newline keeps the file
	// oversized and gives the streaming path a window to work with.
	writeFile(t, filepath.Join(root, "wide.txt"), strings.Repeat("x", 200)+"\n")

	const limit = 64
	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:  root,
		CommandRunner:  &fakeRunner{},
		MaxOutputBytes: limit,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":"wide.txt","start_line":1,"end_line":1}`)
	if err != nil {
		t.Fatalf("file.read returned error: %v", err)
	}
	if !strings.Contains(result.Content, "not reachable with file.read") {
		t.Fatalf("degenerate branch footer missing the unreachable-warning, got:\n%s", result.Content)
	}
	if strings.Contains(result.Content, "use file.page") {
		t.Fatalf("footer must not recommend file.page, which cannot recover the tail:\n%s", result.Content)
	}
	if !strings.Contains(result.Content, "shell.run") {
		t.Fatalf("footer should offer a route that can work (shell.run byte range), got:\n%s", result.Content)
	}
}

// TestClipLinesRuneSafe pins that the per-line clip never splits a multi-byte
// UTF-8 rune and that the reported elision count is in runes.
func TestClipLinesRuneSafe(t *testing.T) {
	const runeCount = 2000
	line := strings.Repeat("→", runeCount) // 3 bytes each; > maxLineChars runes.
	clipped, did := clipLines(line)
	if !did {
		t.Fatal("clipLines reported no clip for an over-long line")
	}
	if !utf8.ValidString(clipped) {
		t.Fatalf("clipLines produced invalid UTF-8: %q", clipped)
	}
	marker := fmt.Sprintf(" … [%d more chars]", runeCount-maxLineChars)
	if !strings.HasSuffix(clipped, marker) {
		t.Fatalf("clipped line should end with %q, got: %q", marker, clipped)
	}
	kept := strings.TrimSuffix(clipped, marker)
	if got := utf8.RuneCountInString(kept); got != maxLineChars {
		t.Fatalf("kept %d runes, want %d", got, maxLineChars)
	}
}

func TestFileReadRangedTruncationFooter(t *testing.T) {
	root := t.TempDir()
	// readWorkspaceFile admits files up to limit+1 bytes and selectLines can
	// only ever return a subset of what was read, so a ranged read can only
	// exceed the byte budget at this exact boundary.
	const limit = 64
	writeFile(t, filepath.Join(root, "ranged.txt"), strings.Repeat("x", limit)+"\n")

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:  root,
		CommandRunner:  &fakeRunner{},
		MaxOutputBytes: limit,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":"ranged.txt","start_line":1,"end_line":1}`)
	if err != nil {
		t.Fatalf("file.read returned error: %v", err)
	}
	if !strings.Contains(result.Content, "output truncated at") {
		t.Fatalf("Content should contain the truncation footer, got: %q", result.Content)
	}
	if result.Notice == nil || result.Notice.Kind != registry.NoticeSliceTruncated {
		t.Fatalf("Notice = %#v, want kind %q", result.Notice, registry.NoticeSliceTruncated)
	}
}

// TestFileReadRangedTruncationAdvertisesFullyShownLines is the exact
// reproduction of the silent-data-loss bug in the streaming ranged read: with
// a 64-byte budget and 63-'x' lines the body is cut one byte into line 2, so
// line 2 is emitted only in part. The footer must not claim line 2 as fully
// shown — its "start_line=shownEnd+1" advice would then skip the remaining 62
// bytes of line 2 — and the rest of the output must be reachable by following
// the advertised continuation.
func TestFileReadRangedTruncationAdvertisesFullyShownLines(t *testing.T) {
	root := t.TempDir()
	const limit = 64
	line := strings.Repeat("x", 63) // 64 bytes per line, exactly the budget.
	writeFile(t, filepath.Join(root, "wide.txt"), strings.Repeat(line+"\n", 3))

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:  root,
		CommandRunner:  &fakeRunner{},
		MaxOutputBytes: limit,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":"wide.txt","start_line":1,"end_line":3}`)
	if err != nil {
		t.Fatalf("file.read returned error: %v", err)
	}
	if result.Notice == nil || result.Notice.Kind != registry.NoticeSliceTruncated {
		t.Fatalf("Notice = %#v, want kind %q", result.Notice, registry.NoticeSliceTruncated)
	}

	// The cut lands one byte into line 2, so line 1 is the last FULLY shown
	// line. Pre-fix this reported end_line 2.
	if end, _ := result.Notice.Data["end_line"].(int); end != 1 {
		t.Fatalf("Notice.Data[end_line] = %#v, want 1 (the last fully shown line)", result.Notice.Data["end_line"])
	}
	if shown, _ := result.Notice.Data["shown_lines"].(int); shown != 1 {
		t.Fatalf("Notice.Data[shown_lines] = %#v, want 1", result.Notice.Data["shown_lines"])
	}
	if strings.Contains(result.Content, "showing lines 1-2 ") {
		t.Fatalf("footer claims line 2 is fully shown, but it was cut mid-line:\n%s", result.Content)
	}
	if !strings.Contains(result.Content, "showing lines 1-1 of 3") {
		t.Fatalf("footer should advertise the fully shown line only, got:\n%s", result.Content)
	}
	if !strings.Contains(result.Content, "continue with file.read start_line=2") {
		t.Fatalf("footer should advertise start_line=2, got:\n%s", result.Content)
	}

	// Following the advice must reach the bytes the cut dropped, not jump
	// past them.
	cont, err := invokeTool(t, reg, "file.read", `{"path":"wide.txt","start_line":2,"end_line":3}`)
	if err != nil {
		t.Fatalf("file.read continuation returned error: %v", err)
	}
	if !strings.Contains(cont.Content, line) {
		t.Fatalf("continuation must reach the remainder of line 2:\n%s", cont.Content)
	}
	if !strings.Contains(cont.Content, "showing lines 2-2 of 3") {
		t.Fatalf("continuation should report line 2 (not 3) as the last fully shown line, got:\n%s", cont.Content)
	}
}

// TestFileReadOversizedRangeKeepsCarriageReturns pins that the ranged path
// trims exactly what selectLines trims. selectLines splits on '\n' and keeps a
// trailing '\r', so a CRLF file must read the same above and below the size
// limit instead of silently losing the carriage returns.
func TestFileReadOversizedRangeKeepsCarriageReturns(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "crlf.txt"), "alpha\r\nbeta\r\ngamma\r\n")

	// The budget forces file.read down the streaming path.
	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:  root,
		CommandRunner:  &fakeRunner{},
		MaxOutputBytes: 16,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	ranged, err := invokeTool(t, reg, "file.read", `{"path":"crlf.txt","start_line":1,"end_line":2}`)
	if err != nil {
		t.Fatalf("file.read ranged returned error: %v", err)
	}
	// The window is lines 1-2, which do not reach EOF, so the body keeps the
	// carriage returns but has no trailing newline of its own.
	if !strings.HasPrefix(ranged.Content, "alpha\r\nbeta\r") {
		t.Fatalf("ranged read should keep the carriage returns, got: %q", ranged.Content)
	}
	if !strings.Contains(ranged.Content, "showing lines 1-2 of 3") {
		t.Fatalf("ranged read should carry the window footer, got: %q", ranged.Content)
	}
	if strings.Contains(ranged.Content, "alpha\nbeta") {
		t.Fatalf("ranged read dropped the '\\r' that selectLines keeps: %q", ranged.Content)
	}
}

// TestFileReadMarkerLiteralIsNotTruncation pins that the truncation footer is
// driven by the emitted-length comparison and not by looking for the marker
// text: a file that is exactly the limit and whose own last line is the
// literal marker must come back whole and with a nil Notice.
func TestFileReadMarkerLiteralIsNotTruncation(t *testing.T) {
	root := t.TempDir()
	const limit = 64
	content := strings.Repeat("z", limit-len(truncationMarker)) + truncationMarker
	if len(content) != limit {
		t.Fatalf("fixture is %d bytes, want exactly %d", len(content), limit)
	}
	writeFile(t, filepath.Join(root, "marker.txt"), content)

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot:  root,
		CommandRunner:  &fakeRunner{},
		MaxOutputBytes: limit,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":"marker.txt"}`)
	if err != nil {
		t.Fatalf("file.read returned error: %v", err)
	}
	if result.Notice != nil {
		t.Fatalf("Notice = %#v, want nil for a file returned whole", result.Notice)
	}
	if strings.Contains(result.Content, "output truncated at") {
		t.Fatalf("Content should not carry a truncation footer, got:\n%q", result.Content)
	}
	if result.Content != content {
		t.Fatalf("Content = %q, want the file verbatim", result.Content)
	}
}

func TestFileReadLineClip(t *testing.T) {
	root := t.TempDir()
	longLine := strings.Repeat("y", 2000)
	writeFile(t, filepath.Join(root, "long.txt"), longLine+"\n")

	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	result, err := invokeTool(t, reg, "file.read", `{"path":"long.txt"}`)
	if err != nil {
		t.Fatalf("file.read returned error: %v", err)
	}
	if !strings.Contains(result.Content, "more chars]") {
		t.Fatalf("expected an elision marker on the clipped line, got: %q", result.Content)
	}
	if strings.Contains(result.Content, longLine) {
		t.Fatalf("the 2000-char line should have been clipped, got: %q", result.Content)
	}
	if !strings.Contains(result.Content, longLine[:maxLineChars]) {
		t.Fatalf("expected the first %d chars to be retained", maxLineChars)
	}
}

// Writing a spec-shaped doc under docs/ must not append any location note:
// where specs live is the repository's decision, not the tool's.
func TestFileWriteDocsSpecHasNoLocationNote(t *testing.T) {
	root := t.TempDir()
	// file.write creates the parent directories a new file needs.
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("register: %v", err)
	}
	res, err := invokeTool(t, reg, "file.write", `{"path":"docs/feature/design.md","content":"# design\n"}`)
	if err != nil {
		t.Fatalf("file.write: %v", err)
	}
	if strings.Contains(res.Content, ".docs-archive") {
		t.Fatalf("file.write appended a location note: %q", res.Content)
	}
}

// A new file's parent directories are created rather than refused: the
// postmortem corpus showed the same write/mkdir/retry round trip across
// sessions, and the intent to create the file is unambiguous.
func TestFileWriteCreatesParentDirectories(t *testing.T) {
	root := t.TempDir()
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := invokeTool(t, reg, "file.write", `{"path":"docs/feature/nested/design.md","content":"# design\n"}`); err != nil {
		t.Fatalf("file.write: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(root, "docs", "feature", "nested", "design.md"))
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(got) != "# design\n" {
		t.Fatalf("content = %q", got)
	}
}

// The patch path follows the same rule: a patch that creates a file under a
// directory that does not exist yet must not fail on the missing parent.
func TestFileWritePatchCreatesParentDirectories(t *testing.T) {
	root := t.TempDir()
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("register: %v", err)
	}
	args := `{"patch": "File: docs/new/nested.txt\n<<<<<<< SEARCH\n=======\nhello\n>>>>>>> REPLACE"}`
	if _, err := invokeTool(t, reg, "file.write_patch", args); err != nil {
		t.Fatalf("file.write_patch: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(root, "docs", "new", "nested.txt"))
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(got) != "hello" {
		t.Fatalf("content = %q", got)
	}
}

func writeFile(t *testing.T, path string, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

func TestFileWritePatchTool(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "app.go")
	orig := "package main\n\nfunc main() {\n\tprintln(\"hello\")\n}\n"
	if err := os.WriteFile(filePath, []byte(orig), 0644); err != nil {
		t.Fatalf("WriteFile error: %v", err)
	}

	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll error: %v", err)
	}

	args := `{"patch": "File: app.go\n<<<<<<< SEARCH\n\tprintln(\"hello\")\n=======\n\tprintln(\"patched\")\n>>>>>>> REPLACE"}`
	res, err := invokeTool(t, reg, "file.write_patch", args)
	if err != nil {
		t.Fatalf("handler failed: %v", err)
	}

	if res.Summary == "" {
		t.Fatal("expected non-empty summary")
	}
	if !reflect.DeepEqual(res.FilesChanged, []string{"app.go"}) {
		t.Fatalf("FilesChanged = %#v, want %#v", res.FilesChanged, []string{"app.go"})
	}

	// Verify file was patched
	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read file failed: %v", err)
	}
	if !strings.Contains(string(data), "println(\"patched\")") {
		t.Fatalf("file content not patched: %s", string(data))
	}
}

// Attribution must reach the ToolResult, and must never fail a write that
// otherwise succeeded.
func TestWritePatchRecordsSymbols(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "app.go")
	orig := "package main\n\nfunc Alpha() int {\n\treturn 1\n}\n\nfunc Beta() int {\n\treturn 2\n}\n"
	if err := os.WriteFile(filePath, []byte(orig), 0644); err != nil {
		t.Fatalf("WriteFile error: %v", err)
	}

	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll error: %v", err)
	}

	// Patch Alpha's body.
	args := `{"patch": "File: app.go\n<<<<<<< SEARCH\n\treturn 1\n=======\n\treturn 11\n>>>>>>> REPLACE"}`
	res, err := invokeTool(t, reg, "file.write_patch", args)
	if err != nil {
		t.Fatalf("handler failed: %v", err)
	}
	if res.Error != "" {
		t.Fatalf("write_patch reported an error: %s", res.Error)
	}
	if len(res.Symbols) == 0 {
		t.Fatal("expected symbols on the ToolResult")
	}
	if res.Symbols[0].Name != "Alpha" {
		t.Fatalf("attributed to %q, want Alpha", res.Symbols[0].Name)
	}
}

func TestWritePatch_NewFileCreation(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "new.txt")

	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll error: %v", err)
	}

	// Patch with empty SEARCH block — signals new file creation.
	args := `{"patch": "File: new.txt\n<<<<<<< SEARCH\n=======\nhello\n>>>>>>> REPLACE"}`
	res, err := invokeTool(t, reg, "file.write_patch", args)
	if err != nil {
		t.Fatalf("write_patch failed: %v", err)
	}

	if res.Summary == "" {
		t.Fatal("expected non-empty summary")
	}
	if !reflect.DeepEqual(res.FilesChanged, []string{"new.txt"}) {
		t.Fatalf("FilesChanged = %#v, want %#v", res.FilesChanged, []string{"new.txt"})
	}

	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read created file failed: %v", err)
	}
	if string(data) != "hello" {
		t.Fatalf("file content = %q, want %q", string(data), "hello")
	}
}

func TestFileWritePatchRollbackIntegration(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "app.go")
	orig := "package main\r\n\r\nfunc main() {\r\n\tprintln(\"hello\")\r\n}\r\n"
	if err := os.WriteFile(filePath, []byte(orig), 0755); err != nil {
		t.Fatalf("WriteFile error: %v", err)
	}

	state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		SessionState:  state,
	}); err != nil {
		t.Fatalf("RegisterAll error: %v", err)
	}

	args := `{"patch": "File: app.go\n<<<<<<< SEARCH\n\tprintln(\"hello\")\n=======\n\tprintln(\"patched\")\n>>>>>>> REPLACE"}`
	_, err := invokeTool(t, reg, "file.write_patch", args)
	if err != nil {
		t.Fatalf("write_patch failed: %v", err)
	}

	// 1. Verify backup was saved in session state
	if !state.HasBackup() {
		t.Fatal("expected session state to contain backup after patch")
	}

	backup := state.Backup()
	if len(backup) != 1 || backup[0].Path != "app.go" || backup[0].Content != orig || backup[0].Mode != 0755 {
		t.Fatalf("unexpected backup contents/mode: %#v", backup)
	}

	// 2. Verify line endings were preserved as CRLF
	patchedData, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("failed to read patched file: %v", err)
	}
	if !strings.Contains(string(patchedData), "\r\n") {
		t.Fatal("expected CRLF line endings to be preserved in patched file")
	}

	// 3. Perform Rollback
	err = state.RollbackBackup()
	if err != nil {
		t.Fatalf("rollback failed: %v", err)
	}

	// 4. Verify file reverted completely including permissions and CRLF
	revertedData, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("failed to read reverted file: %v", err)
	}
	if string(revertedData) != orig {
		t.Fatalf("reverted file content mismatch: got %q, want %q", string(revertedData), orig)
	}

	info, err := os.Stat(filePath)
	if err != nil {
		t.Fatalf("failed to stat reverted file: %v", err)
	}
	if info.Mode() != 0755 {
		t.Fatalf("expected reverted permissions to be 0755, got %v", info.Mode())
	}
}

// TestWritePatch_RejectsFileChangedSinceRead proves the pre-invocation
// stale-read check: a tracked file modified after its read and before
// file.write_patch is invoked is rejected, and the external edit survives
// untouched. This is a stale-read check, not an atomic compare-and-swap —
// a non-atomic interval still remains between the last timestamp recheck and
// the write itself.
func TestWritePatch_RejectsFileChangedSinceRead(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "test.txt")
	if err := os.WriteFile(filePath, []byte("v1\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	// The tool's path resolver symlink-resolves what it records, and on
	// macOS t.TempDir() lives behind the /var -> /private/var symlink, so
	// the tracker keys this file by its canonical path. Resolve it once and
	// use that for the tracker lookup so the key matches what file.read
	// recorded. Both paths name the same file.
	trackedPath, err := filepath.EvalSymlinks(filePath)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}

	dbPath := filepath.Join(t.TempDir(), "filetrack.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	ft := filetrack.New(database.SQLDB(), "test-session")

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   ft,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	// Read the file first so the tracker records a read time for it.
	if _, err := invokeTool(t, reg, "file.read", `{"path":"test.txt"}`); err != nil {
		t.Fatalf("file.read failed: %v", err)
	}
	read, err := ft.ReadState(trackedPath)
	if err != nil {
		t.Fatalf("ReadState: %v", err)
	}
	if !read.OK {
		t.Fatal("file.read did not record a read time for the file")
	}
	lastRead := read.At

	// Apply the external edit now, synchronously, before file.write_patch is
	// invoked, and stamp its mtime strictly later than the recorded read. The
	// two-second offset survives coarse filesystem timestamp resolution
	// without a sleep; the tool's check is mtime.After(lastRead).
	modified := lastRead.Add(2 * time.Second)
	if err := os.WriteFile(filePath, []byte("v1-modified\n"), 0644); err != nil {
		t.Fatalf("external write: %v", err)
	}
	if err := os.Chtimes(filePath, modified, modified); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	info, err := os.Stat(filePath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if !info.ModTime().After(lastRead) {
		t.Fatalf("mtime %v is not after the recorded read time %v", info.ModTime(), lastRead)
	}

	// Patch v1 -> v2. The file changed after its read, so the tool must
	// reject it rather than overwrite the external edit.
	args := `{"patch": "File: test.txt\n<<<<<<< SEARCH\nv1\n=======\nv2\n>>>>>>> REPLACE"}`
	if _, err := invokeTool(t, reg, "file.write_patch", args); err == nil {
		t.Fatal("expected an error for a file changed since its read, got nil")
	} else if !strings.Contains(err.Error(), "changed on disk") {
		t.Fatalf("error should mention 'changed on disk', got: %v", err)
	}

	// The external edit must survive: the rejected patch wrote nothing.
	got, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(got) != "v1-modified\n" {
		t.Fatalf("rejected patch modified the file: got %q, want %q", got, "v1-modified\n")
	}
}

// The "changed on disk" error used to only tell the model to re-read the
// file, forcing a separate file.read round-trip before it could retry the
// patch. Live testing showed this pattern recurring during multi-step
// edits (a file changes from the agent's own earlier patch, then a later
// patch attempt against stale content fails) -- embedding the current
// content directly in the error lets the model retry immediately instead
// of spending an extra iteration on a follow-up read.
func TestWritePatch_ChangedOnDiskErrorIncludesCurrentContent(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "test.txt")
	if err := os.WriteFile(filePath, []byte("v1\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	dbPath := filepath.Join(t.TempDir(), "filetrack.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	ft := filetrack.New(database.SQLDB(), "test-session")

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   ft,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	if _, err := invokeTool(t, reg, "file.read", `{"path":"test.txt"}`); err != nil {
		t.Fatalf("file.read failed: %v", err)
	}

	// Modify the file AFTER the read, with a deterministic later mtime.
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(filePath, []byte("v1-modified-on-disk\n"), 0644); err != nil {
		t.Fatalf("WriteFile (modify): %v", err)
	}

	args := `{"patch": "File: test.txt\n<<<<<<< SEARCH\nv1\n=======\nv2\n>>>>>>> REPLACE"}`
	_, err = invokeTool(t, reg, "file.write_patch", args)
	if err == nil {
		t.Fatal("expected error for stale read, got nil")
	}
	if !strings.Contains(err.Error(), "changed on disk") {
		t.Fatalf("error should mention 'changed on disk', got: %v", err)
	}
	if !strings.Contains(err.Error(), "v1-modified-on-disk") {
		t.Fatalf("error should include the current file content so the model can retry without a separate read, got: %v", err)
	}
}

// TestStaleEditErrorNamesWriterAndLineRange pins what a stale-file error must
// carry once several agents write the same tree. Field reports showed the
// failure being paid for twice: the error said only "changed on disk", so the
// caller had to re-read the whole file to rebuild an old_string, and it could
// not tell whether its own delegate or something outside the session had
// written. The error now names the writer, pins the region it prints to exact
// line numbers, and refreshes the read mark so a retry against that displayed
// text is accepted without a separate file.read.
func TestStaleEditErrorNamesWriterAndLineRange(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	filePath := filepath.Join(root, "app.txt")
	if err := os.WriteFile(filePath, []byte("alpha\nbeta\ngamma\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	database, err := db.Open(filepath.Join(t.TempDir(), "filetrack.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	ft := filetrack.New(database.SQLDB(), "test-session")

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   ft,
		AgentLabel:    "a subagent",
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	// This reader's view predates a sibling's write: an old read mark, and a
	// fresh write in the ledger naming the agent that made it.
	if err := ft.RecordRead(filePath, time.Now().Add(-time.Hour), 0); err != nil {
		t.Fatalf("RecordRead: %v", err)
	}
	if err := ft.RecordWrite(filePath, time.Now(), filetrack.Actor{ID: "subagent", Label: "a subagent"}); err != nil {
		t.Fatalf("RecordWrite: %v", err)
	}

	args := `{"path":"app.txt","old_string":"beta","new_string":"BETA"}`
	if _, err := invokeTool(t, reg, "file.edit", args); err == nil {
		t.Fatal("expected a stale-file error, got nil")
	} else {
		msg := err.Error()
		if !strings.Contains(msg, "changed on disk") {
			t.Fatalf("error should mention 'changed on disk', got: %v", msg)
		}
		if !strings.Contains(msg, "last written by a subagent at ") {
			t.Errorf("error should name the writer and the write time, got: %v", msg)
		}
		if !strings.Contains(msg, "the current region is shown below") {
			t.Errorf("error should say the current region is shown, got: %v", msg)
		}
		if !strings.Contains(msg, "lines 1-4") {
			t.Errorf("error should pin the displayed region to its line range, got: %v", msg)
		}
		if !strings.Contains(msg, "alpha") || !strings.Contains(msg, "gamma") {
			t.Errorf("error should embed the current region, got: %v", msg)
		}
		if !strings.Contains(msg, "read mark was refreshed with that region") {
			t.Errorf("error should say a retry needs no separate read, got: %v", msg)
		}
	}

	// The same edit, retried against the text the error just showed, must cost
	// no extra read: that is the whole point of refreshing the mark.
	res, err := invokeTool(t, reg, "file.edit", args)
	if err != nil {
		t.Fatalf("retry after a stale error should be accepted without a file.read, got: %v", err)
	}
	if !strings.Contains(res.Summary, "app.txt") {
		t.Fatalf("retry summary = %q, want it to name the edited file", res.Summary)
	}
	got, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != "alpha\nBETA\ngamma\n" {
		t.Fatalf("file content = %q, want the edit applied", got)
	}
}

// TestValidatePatchErrorMatchesFailureGate is the cross-package contract test
// for the failure gate. Agent-side coaching decides whether to intervene by
// asking patch.FailureGateMatches about a raw error string, so the producer and
// the consumer must agree on the wording. Before this test nothing drove the
// REAL tool error through the REAL gate: the agent tests stub the error text and
// the diff tests pin the wording, leaving a rename of the message free to
// silently disable the coaching in production while every test stayed green.
func TestValidatePatchErrorMatchesFailureGate(t *testing.T) {
	const content = "alpha := 1\nbeta := 2\n"

	t.Run("not found is gated", func(t *testing.T) {
		fp := patch.FilePatch{Path: "a.go", Chunks: []patch.PatchChunk{{
			Search:  "this block is not on disk\n",
			Replace: "replacement\n",
		}}}
		ok, err := patch.ValidatePatch(content, fp)
		if ok || err == nil {
			t.Fatal("expected a validation failure")
		}
		if !patch.FailureGateMatches(err.Error()) {
			t.Fatalf("the not-found error must satisfy FailureGateMatches, got: %v", err)
		}
	})

	t.Run("whitespace near-match is gated", func(t *testing.T) {
		fp := patch.FilePatch{Path: "a.go", Chunks: []patch.PatchChunk{{
			Search:  "alpha:=1\n",
			Replace: "alpha := 1\n",
		}}}
		ok, err := patch.ValidatePatch(content, fp)
		if ok || err == nil {
			t.Fatal("expected a validation failure")
		}
		if !patch.FailureGateMatches(err.Error()) {
			t.Fatalf("the near-match error must satisfy FailureGateMatches, got: %v", err)
		}
	})

	t.Run("ambiguous match is not gated", func(t *testing.T) {
		fp := patch.FilePatch{Path: "a.go", Chunks: []patch.PatchChunk{{
			Search:  "alpha := 1\n",
			Replace: "alpha := 2\n",
		}}}
		ok, err := patch.ValidatePatch("alpha := 1\nalpha := 1\n", fp)
		if ok || err == nil {
			t.Fatal("expected an ambiguous-match failure")
		}
		if patch.FailureGateMatches(err.Error()) {
			t.Fatalf("an ambiguous match needs more context lines, not a re-read; got: %v", err)
		}
	})
}

// changedOnDiskHarness builds a registry whose file tracker has a read on
// record for every named file, so the changed-on-disk branch is reachable.
func changedOnDiskHarness(t *testing.T, root string, readFirst ...string) *registry.Registry {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "filetrack.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	ft := filetrack.New(database.SQLDB(), "test-session")

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   ft,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	for _, name := range readFirst {
		if _, err := invokeTool(t, reg, "file.read", fmt.Sprintf(`{"path":%q}`, name)); err != nil {
			t.Fatalf("file.read %s: %v", name, err)
		}
	}
	return reg
}

// TestWritePatch_ChangedOnDiskShowsFailingChunkNotFirst is the region-selection
// regression for the changed-on-disk hint. The file is modified on disk after
// the read, so chunk 1 no longer applies while chunk 2 still does (it targets
// untouched lines). The embedded region must describe the block that actually
// went stale -- the old code always rendered chunk 0's search block, pointing
// the model at content that was not the problem.
func TestWritePatch_ChangedOnDiskShowsFailingChunkNotFirst(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "multi.txt")
	if err := os.WriteFile(path, []byte("one_v1\ntwo\nthree\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	reg := changedOnDiskHarness(t, root, "multi.txt")

	// Change line 1 ONLY: chunk 1 (which replaces line 1) is now stale, chunk 2
	// (which replaces line 3) still applies cleanly.
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(path, []byte("one_v1-changed\ntwo\nthree\n"), 0644); err != nil {
		t.Fatalf("WriteFile (modify): %v", err)
	}

	patchText := "File: multi.txt\n" +
		"<<<<<<< SEARCH\none_v1\n=======\none_v2\n>>>>>>> REPLACE\n" +
		"<<<<<<< SEARCH\nthree\n=======\nTHREE\n>>>>>>> REPLACE\n"
	args, err := json.Marshal(map[string]string{"patch": patchText})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}

	_, err = invokeTool(t, reg, "file.write_patch", string(args))
	if err == nil {
		t.Fatal("expected a changed-on-disk error, got nil")
	}
	if !strings.Contains(err.Error(), "changed on disk") {
		t.Fatalf("error should mention 'changed on disk', got: %v", err)
	}
	if !strings.Contains(err.Error(), "current on-disk content near the target:") {
		t.Fatalf("error should embed the current content, got: %v", err)
	}
	if !strings.Contains(err.Error(), "one_v1-changed") {
		t.Fatalf("embedded region must show the stale block's current bytes, got: %v", err)
	}
	if strings.Contains(err.Error(), "THREE") {
		t.Fatalf("embedded region must not show the block that still applies, got: %v", err)
	}
}

// TestWritePatch_ChangedOnDiskErrorNamesChangedTarget is the read-before-edit
// attribution regression: in a multi-file patch the "changed on disk" error
// must name the specific chunk target that actually changed, not another file
// from the same request. Both a.txt and b.txt are read; only b.txt is then
// modified on disk; the patch touches a.txt first (unchanged) and b.txt second
// (changed). The error must name b.txt and must never mention a.txt — a
// regression that bound a request-level (first) path instead of the per-chunk
// target would name a.txt.
//
// b.txt must have been read for this branch to fire: the changed-on-disk guard
// only triggers once a read is on record. The sibling scenario where the second
// target was never read is pinned by
// TestWritePatch_MultiFilePatchAttributionNamesUnreadTarget.
func TestWritePatch_ChangedOnDiskErrorNamesChangedTarget(t *testing.T) {
	root := t.TempDir()
	pathA := filepath.Join(root, "a.txt")
	pathB := filepath.Join(root, "b.txt")
	if err := os.WriteFile(pathA, []byte("a-v1\n"), 0644); err != nil {
		t.Fatalf("WriteFile a.txt: %v", err)
	}
	if err := os.WriteFile(pathB, []byte("b-v1\n"), 0644); err != nil {
		t.Fatalf("WriteFile b.txt: %v", err)
	}

	dbPath := filepath.Join(t.TempDir(), "filetrack.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	ft := filetrack.New(database.SQLDB(), "test-session")

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   ft,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	// Read both targets so the read-before-edit contract is satisfied for each.
	if _, err := invokeTool(t, reg, "file.read", `{"path":"a.txt"}`); err != nil {
		t.Fatalf("file.read a.txt: %v", err)
	}
	if _, err := invokeTool(t, reg, "file.read", `{"path":"b.txt"}`); err != nil {
		t.Fatalf("file.read b.txt: %v", err)
	}

	// Only b.txt changes on disk, after its read.
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(pathB, []byte("b-v1-changed-on-disk\n"), 0644); err != nil {
		t.Fatalf("WriteFile (modify b.txt): %v", err)
	}

	patchText := "File: a.txt\n<<<<<<< SEARCH\na-v1\n=======\na-v2\n>>>>>>> REPLACE\n" +
		"File: b.txt\n<<<<<<< SEARCH\nb-v1\n=======\nb-v2\n>>>>>>> REPLACE\n"
	args, err := json.Marshal(map[string]string{"patch": patchText})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}

	_, err = invokeTool(t, reg, "file.write_patch", string(args))
	if err == nil {
		t.Fatal("expected a changed-on-disk error naming b.txt, got nil")
	}
	if !strings.Contains(err.Error(), "changed on disk") {
		t.Fatalf("error should mention 'changed on disk', got: %v", err)
	}
	if !strings.Contains(err.Error(), "b.txt") {
		t.Fatalf("error must name the changed target b.txt, got: %v", err)
	}
	if strings.Contains(err.Error(), "a.txt") {
		t.Fatalf("error must not misattribute to the unchanged target a.txt, got: %v", err)
	}
}

// TestWritePatch_MultiFilePatchAttributionNamesUnreadTarget covers the literal
// "only file A was read" multi-file scenario: the patch touches a.txt (read,
// unchanged) and b.txt (present on disk but never read this session). With no
// read on record for b.txt this is rejected by the never-read branch rather
// than the changed-on-disk branch, and the rejection must still name b.txt —
// the target whose read state is missing — not a.txt.
func TestWritePatch_MultiFilePatchAttributionNamesUnreadTarget(t *testing.T) {
	root := t.TempDir()
	pathA := filepath.Join(root, "a.txt")
	pathB := filepath.Join(root, "b.txt")
	if err := os.WriteFile(pathA, []byte("a-v1\n"), 0644); err != nil {
		t.Fatalf("WriteFile a.txt: %v", err)
	}
	if err := os.WriteFile(pathB, []byte("b-v1\n"), 0644); err != nil {
		t.Fatalf("WriteFile b.txt: %v", err)
	}

	dbPath := filepath.Join(t.TempDir(), "filetrack.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	ft := filetrack.New(database.SQLDB(), "test-session")

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   ft,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	// Read only a.txt.
	if _, err := invokeTool(t, reg, "file.read", `{"path":"a.txt"}`); err != nil {
		t.Fatalf("file.read a.txt: %v", err)
	}

	patchText := "File: a.txt\n<<<<<<< SEARCH\na-v1\n=======\na-v2\n>>>>>>> REPLACE\n" +
		"File: b.txt\n<<<<<<< SEARCH\nb-v1\n=======\nb-v2\n>>>>>>> REPLACE\n"
	args, err := json.Marshal(map[string]string{"patch": patchText})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}

	_, err = invokeTool(t, reg, "file.write_patch", string(args))
	if err == nil {
		t.Fatal("expected an error naming the unread target b.txt, got nil")
	}
	if !strings.Contains(err.Error(), "b.txt") {
		t.Fatalf("error must name the unread target b.txt, got: %v", err)
	}
	if strings.Contains(err.Error(), "a.txt") {
		t.Fatalf("error must not misattribute to the read file a.txt, got: %v", err)
	}
}

func TestFileWriteCreatesNewFile(t *testing.T) {
	root := t.TempDir()
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	res, err := invokeTool(t, reg, "file.write", `{"path":"new.txt","content":"hello\nworld\n"}`)
	if err != nil {
		t.Fatalf("file.write: %v", err)
	}
	if !reflect.DeepEqual(res.FilesChanged, []string{"new.txt"}) {
		t.Fatalf("FilesChanged = %#v, want [new.txt]", res.FilesChanged)
	}
	if !strings.Contains(res.Content, "new.txt") {
		t.Fatalf("diff content should reference the file, got %q", res.Content)
	}
	data, err := os.ReadFile(filepath.Join(root, "new.txt"))
	if err != nil {
		t.Fatalf("read created file: %v", err)
	}
	if string(data) != "hello\nworld\n" {
		t.Fatalf("content = %q, want %q", string(data), "hello\nworld\n")
	}
}

func TestFileWriteWithoutTrackerRejectsExistingFile(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "app.go")
	if err := os.WriteFile(filePath, []byte("package main\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	_, err := invokeTool(t, reg, "file.write", `{"path":"app.go","content":"package main\n"}`)
	if err == nil {
		t.Fatal("expected error overwriting existing file without tracker")
	}
	if !strings.Contains(err.Error(), "requires a tracker-backed session") {
		t.Fatalf("error should mention tracker-backed session, got: %v", err)
	}
}

func TestFileWriteOverwritesExistingAfterRead(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "app.go")
	orig := "package main\n\nfunc main() {}\n"
	if err := os.WriteFile(filePath, []byte(orig), 0755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	dbPath := filepath.Join(t.TempDir(), "filetrack.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	ft := filetrack.New(database.SQLDB(), "test-session")

	state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   ft,
		SessionState:  state,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	// Read first to satisfy the stale-file contract.
	if _, err := invokeTool(t, reg, "file.read", `{"path":"app.go"}`); err != nil {
		t.Fatalf("file.read: %v", err)
	}

	newContent := "package main\n\nfunc main() { println(\"new\") }\n"
	argsJSON, err := json.Marshal(map[string]string{"path": "app.go", "content": newContent})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	res, err := invokeTool(t, reg, "file.write", string(argsJSON))
	if err != nil {
		t.Fatalf("file.write: %v", err)
	}
	if !reflect.DeepEqual(res.FilesChanged, []string{"app.go"}) {
		t.Fatalf("FilesChanged = %#v, want [app.go]", res.FilesChanged)
	}

	// Backup holds the old content and mode.
	if !state.HasBackup() {
		t.Fatal("expected a backup after file.write")
	}
	backup := state.Backup()
	if len(backup) != 1 || backup[0].Path != "app.go" || backup[0].Content != orig || backup[0].Mode != 0755 {
		t.Fatalf("unexpected backup: %#v", backup)
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if string(data) != newContent {
		t.Fatalf("content = %q, want %q", string(data), newContent)
	}
	info, err := os.Stat(filePath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode() != 0755 {
		t.Fatalf("mode = %v, want 0755 preserved", info.Mode())
	}
}

// TestFileWritePreservesCRLFWithoutCorruption pins that writing to a CRLF
// file converts LF to CRLF without turning existing CRLF sequences into
// CRCRLF.
func TestFileWritePreservesCRLFWithoutCorruption(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "app.go")
	orig := "package main\r\n\r\nfunc main() {\r\n\tprintln(\"hello\")\r\n}\r\n"
	if err := os.WriteFile(filePath, []byte(orig), 0755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	dbPath := filepath.Join(t.TempDir(), "filetrack.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	ft := filetrack.New(database.SQLDB(), "test-session")

	state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   ft,
		SessionState:  state,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	// Read first to satisfy the stale-file contract.
	if _, err := invokeTool(t, reg, "file.read", `{"path":"app.go"}`); err != nil {
		t.Fatalf("file.read: %v", err)
	}

	// Content already contains a CRLF sequence; a naive LF->CRLF conversion
	// would turn it into CRCRLF.
	newContent := "package main\r\n\r\nfunc main() {\r\n\tprintln(\"patched\")\r\n}\r\n"
	argsJSON, err := json.Marshal(map[string]string{"path": "app.go", "content": newContent})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	if _, err := invokeTool(t, reg, "file.write", string(argsJSON)); err != nil {
		t.Fatalf("file.write: %v", err)
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if strings.Contains(string(data), "\r\r\n") {
		t.Fatalf("CRLF corrupted into CRCRLF: %q", string(data))
	}
	if !strings.Contains(string(data), "\r\n") {
		t.Fatalf("expected CRLF line endings preserved, got %q", string(data))
	}
}

func TestFileWriteCRLFDiffMatchesOnDiskBytes(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "app.go")
	orig := "line one\r\nline two\r\n"
	if err := os.WriteFile(filePath, []byte(orig), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	dbPath := filepath.Join(t.TempDir(), "filetrack.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	ft := filetrack.New(database.SQLDB(), "test-session")

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   ft,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	if _, err := invokeTool(t, reg, "file.read", `{"path":"app.go"}`); err != nil {
		t.Fatalf("file.read: %v", err)
	}

	// file.write writes exactly the bytes it is given. It used to rewrite every
	// LF to CRLF whenever the existing file contained a CRLF, silently changing
	// content nobody asked to change; the diff must describe the same bytes.
	const requested = "line one\nline three\n"
	res, err := invokeTool(t, reg, "file.write", `{"path":"app.go","content":"line one\nline three\n"}`)
	if err != nil {
		t.Fatalf("file.write: %v", err)
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	written := string(data)
	if written != requested {
		t.Fatalf("on-disk bytes = %q, want exactly %q", written, requested)
	}
	if strings.Contains(written, "\r\n") {
		t.Fatalf("file.write rewrote line endings nobody asked it to change: %q", written)
	}
	if !strings.Contains(res.Content, "line three") {
		t.Fatalf("diff does not describe the written bytes: %q", res.Content)
	}
}

func TestFileWriteRequiresReadBeforeOverwrite(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "app.go")
	if err := os.WriteFile(filePath, []byte("package main\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	dbPath := filepath.Join(t.TempDir(), "filetrack.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	ft := filetrack.New(database.SQLDB(), "test-session")

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   ft,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	_, err = invokeTool(t, reg, "file.write", `{"path":"app.go","content":"package main\n"}`)
	if err == nil {
		t.Fatal("expected error for overwriting a file never read this session")
	}
	if !strings.Contains(err.Error(), "never read this session") {
		t.Fatalf("error should mention 'never read this session', got: %v", err)
	}
}

func TestFileWriteRejectsStaleRead(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "test.txt")
	if err := os.WriteFile(filePath, []byte("v1\n"), 0644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	dbPath := filepath.Join(t.TempDir(), "filetrack.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	ft := filetrack.New(database.SQLDB(), "test-session")

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   ft,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	if _, err := invokeTool(t, reg, "file.read", `{"path":"test.txt"}`); err != nil {
		t.Fatalf("file.read: %v", err)
	}
	// Modify the file after the read.
	time.Sleep(20 * time.Millisecond)
	if err := os.WriteFile(filePath, []byte("v1-modified\n"), 0644); err != nil {
		t.Fatalf("WriteFile (modify): %v", err)
	}

	_, err = invokeTool(t, reg, "file.write", `{"path":"test.txt","content":"v2\n"}`)
	if err == nil {
		t.Fatal("expected error for stale read")
	}
	if !strings.Contains(err.Error(), "changed on disk") {
		t.Fatalf("error should mention 'changed on disk', got: %v", err)
	}
}

func TestFileWriteRejectsPathEscapingRoot(t *testing.T) {
	root := t.TempDir()
	reg := registry.New()
	// No scratch roots: this test pins the strict boundary, where a path
	// outside the workspace is outside every root the session holds.
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}, ScratchRoots: []string{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	_, err := invokeTool(t, reg, "file.write", `{"path":"../escape.txt","content":"x"}`)
	if err == nil {
		t.Fatal("expected error for path escaping the root")
	}
}

// An absolute spelling of a contained path is a first-class target: it names
// the same canonical file the relative spelling would, and it is writable
// without System access. An absolute path OUTSIDE every root stays refused.
func TestFileWriteAcceptsContainedAbsolutePath(t *testing.T) {
	root := t.TempDir()
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	absPath := filepath.Join(resolvedRoot, "w.txt")
	args, err := json.Marshal(map[string]string{"path": absPath, "content": "x"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err := invokeTool(t, reg, "file.write", string(args)); err != nil {
		t.Fatalf("file.write absolute path inside root: %v", err)
	}
	if _, statErr := os.Stat(absPath); statErr != nil {
		t.Fatalf("file.write absolute path inside root did not create the file: %v", statErr)
	}
}

func TestFileWritePatchAcceptsContainedAbsolutePath(t *testing.T) {
	root := t.TempDir()
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	absPath := filepath.Join(resolvedRoot, "w.txt")
	args, err := json.Marshal(map[string]string{
		"patch": "File: " + absPath + "\n<<<<<<< SEARCH\n=======\nnew\n>>>>>>> REPLACE\n",
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if _, err := invokeTool(t, reg, "file.write_patch", string(args)); err != nil {
		t.Fatalf("file.write_patch absolute path inside root: %v", err)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		t.Fatalf("file.write_patch absolute path inside root did not create the file: %v", err)
	}
	if !strings.Contains(string(data), "new") {
		t.Fatalf("content = %q, want the patch body", string(data))
	}
}

func TestFileWriteRejectsAbsolutePathOutsideRoot(t *testing.T) {
	root := t.TempDir()
	other := t.TempDir()
	reg := registry.New()
	// No scratch roots: this test pins the strict boundary, where a path
	// outside the workspace is outside every root the session holds.
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}, ScratchRoots: []string{}}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	absPath := filepath.Join(other, "w.txt")
	args, err := json.Marshal(map[string]string{"path": absPath, "content": "x"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	_, err = invokeTool(t, reg, "file.write", string(args))
	if err == nil {
		t.Fatal("file.write absolute path outside root returned nil error")
	}
	if !errors.Is(err, ErrPathEscapes) {
		t.Fatalf("err = %v, want ErrPathEscapes", err)
	}
	if !strings.Contains(err.Error(), "outside all allowed roots") {
		t.Fatalf("error should name the allowed roots, got: %v", err)
	}
	if _, statErr := os.Stat(absPath); !os.IsNotExist(statErr) {
		t.Fatalf("out-of-root absolute write created the file: %v", statErr)
	}
}

func TestFileWritePatchToolAcceptsUnifiedDiff(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "app.go")
	orig := "package main\n\nfunc main() {\n\tprintln(\"hello\")\n}\n"
	writeFile(t, filePath, orig)

	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll error: %v", err)
	}

	args := `{"patch": "--- a/app.go\n+++ b/app.go\n@@ -3,3 +3,3 @@\n func main() {\n-\tprintln(\"hello\")\n+\tprintln(\"patched\")\n }"}`
	res, err := invokeTool(t, reg, "file.write_patch", args)
	if err != nil {
		t.Fatalf("handler failed: %v", err)
	}
	if !strings.Contains(res.Content, "converted unified diff") {
		t.Fatalf("expected conversion repair note in result content, got: %s", res.Content)
	}
	if !reflect.DeepEqual(res.FilesChanged, []string{"app.go"}) {
		t.Fatalf("FilesChanged = %#v, want %#v", res.FilesChanged, []string{"app.go"})
	}

	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("read file failed: %v", err)
	}
	if !strings.Contains(string(data), "println(\"patched\")") {
		t.Fatalf("file content not patched: %s", string(data))
	}
}

func TestFileWritePatchToolUnifiedDiffSearchMiss(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "app.go")
	writeFile(t, filePath, "package main\n\nfunc main() {}\n")

	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: root, CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll error: %v", err)
	}

	args := `{"patch": "--- a/app.go\n+++ b/app.go\n@@ -1,2 +1,2 @@\n-no such line\n+replacement\n tail"}`
	_, err := invokeTool(t, reg, "file.write_patch", args)
	if err == nil || !strings.Contains(err.Error(), "search block not found") {
		t.Fatalf("err = %v, want the existing search-miss error with nearest-region hint", err)
	}
}

func TestFileWritePatchDescriptionMentionsUnifiedDiff(t *testing.T) {
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: t.TempDir(), CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll error: %v", err)
	}
	tool, ok := reg.Lookup("file.write_patch")
	if !ok {
		t.Fatal("file.write_patch not registered")
	}
	if !strings.Contains(tool.Description, "Unified diff") {
		t.Fatalf("description missing unified-diff acceptance: %s", tool.Description)
	}
}

func TestReadToolSchemasDocumentAbsolutePaths(t *testing.T) {
	reg := registry.New()
	if err := RegisterAll(reg, Options{WorkspaceRoot: t.TempDir(), CommandRunner: &fakeRunner{}}); err != nil {
		t.Fatalf("RegisterAll error: %v", err)
	}

	readTools := []string{"file.read"}
	writeTools := []string{"file.write", "file.write_patch"}

	for _, name := range readTools {
		tool, ok := reg.Lookup(name)
		if !ok {
			t.Fatalf("%s not registered", name)
		}
		if !strings.Contains(string(tool.Schema), "absolute paths that resolve inside an allowed root") {
			t.Fatalf("%s schema should document absolute-path acceptance, got: %s", name, tool.Schema)
		}
		var v any
		if err := json.Unmarshal(tool.Schema, &v); err != nil {
			t.Fatalf("%s schema is not valid JSON: %v", name, err)
		}
	}

	for _, name := range writeTools {
		tool, ok := reg.Lookup(name)
		if !ok {
			t.Fatalf("%s not registered", name)
		}
		if strings.Contains(string(tool.Schema), "absolute path") {
			t.Fatalf("%s schema should not mention absolute paths, got: %s", name, tool.Schema)
		}
		if !strings.Contains(string(tool.Schema), "relative to the workspace") {
			t.Fatalf("%s schema should still say paths are workspace-relative, got: %s", name, tool.Schema)
		}
		var v any
		if err := json.Unmarshal(tool.Schema, &v); err != nil {
			t.Fatalf("%s schema is not valid JSON: %v", name, err)
		}
	}
}

// testTrackedRegistry builds a write-capable registry over root with a real
// file tracker, so the read-before-edit and stale-file guards behave exactly as
// a session's do. state receives the backups an interrupted write records, so a
// test can assert on the evidence a partial result claims. An optional tracker
// wrapper lets a test observe the moment one file's write was recorded.
func testTrackedRegistry(t *testing.T, root string, state *session.State, wrap func(FileTracker) FileTracker) *registry.Registry {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "filetrack.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	var tracker FileTracker = filetrack.New(database.SQLDB(), "test-session")
	if wrap != nil {
		tracker = wrap(tracker)
	}
	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   tracker,
		SessionState:  state,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	return reg
}

// testFileLedger builds a real filetrack ledger over a temp database, so a
// test can hand the same ledger to several toolsets and exercise the shared
// per-conversation epoch.
func testFileLedger(t *testing.T) *filetrack.Service {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "filetrack.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return filetrack.New(database.SQLDB(), "test-session")
}

// testActorRegistry builds a write-capable registry whose toolset carries a
// stable agent identity, so the writer exemption can tell one agent's writes
// from another's.
func testActorRegistry(t *testing.T, root string, tracker FileTracker, agentID, label string) *registry.Registry {
	t.Helper()
	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   tracker,
		AgentID:       agentID,
		AgentLabel:    label,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	return reg
}

// sharedEpochFixture writes the three-line app.txt every cross-agent case
// edits, under a symlink-resolved temp dir so tool paths and os paths match.
func sharedEpochFixture(t *testing.T) (root, filePath string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	filePath = filepath.Join(root, "app.txt")
	if err := os.WriteFile(filePath, []byte("alpha\nbeta\ngamma\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return root, filePath
}

// mustInvoke dispatches a tool and fails the test on an error.
func mustInvoke(t *testing.T, reg *registry.Registry, name, args string) registry.ToolResult {
	t.Helper()
	res, err := invokeTool(t, reg, name, args)
	if err != nil {
		t.Fatalf("%s(%s): %v", name, args, err)
	}
	return res
}

// editArgs renders a file.edit call.
func editArgs(path, oldString, newString string) string {
	return fmt.Sprintf(`{"path":%q,"old_string":%q,"new_string":%q}`, path, oldString, newString)
}

// TestSharedStaleEpochBlocksSibling pins the shared-ledger rule: one agent's
// write makes the same path stale for every other agent, even when the write
// touched no bytes the reader's view is missing. The error must name the writer
// and the region, and must not claim the path was never read — it was.
func TestSharedStaleEpochBlocksSibling(t *testing.T) {
	root, _ := sharedEpochFixture(t)
	ft := testFileLedger(t)
	parent := testActorRegistry(t, root, ft, "parent", "main agent")
	child := testActorRegistry(t, root, ft, "child", "a subagent (review)")

	mustInvoke(t, parent, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.write", `{"path":"app.txt","content":"alpha\nbeta\ngamma\n"}`)

	_, err := invokeTool(t, parent, "file.edit", editArgs("app.txt", "beta", "BETA"))
	if err == nil {
		t.Fatal("expected the parent's edit to be stale after a sibling write, got nil")
	}
	msg := err.Error()
	if !strings.Contains(msg, "last written by a subagent (review)") {
		t.Errorf("error should name the sibling writer, got: %v", msg)
	}
	if !strings.Contains(msg, "lines 1-4") {
		t.Errorf("error should pin the displayed region to its line range, got: %v", msg)
	}
	if strings.Contains(msg, "was never read") {
		t.Errorf("the parent read the file; the error must not claim it was never read, got: %v", msg)
	}
}

// TestSharedReadClearsSiblingEpoch pins that the epoch is per conversation:
// once any agent has read at the current revision, a sibling's edit is stale
// only if another write lands after that read.
func TestSharedReadClearsSiblingEpoch(t *testing.T) {
	root, filePath := sharedEpochFixture(t)
	ft := testFileLedger(t)
	parent := testActorRegistry(t, root, ft, "parent", "main agent")
	child := testActorRegistry(t, root, ft, "child", "a subagent (review)")
	third := testActorRegistry(t, root, ft, "third", "another subagent")

	mustInvoke(t, parent, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, third, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.write", `{"path":"app.txt","content":"alpha\nbeta\ngamma\n"}`)

	// The parent's re-read advances the shared epoch past the sibling's write.
	mustInvoke(t, parent, "file.read", `{"path":"app.txt"}`)

	mustInvoke(t, third, "file.edit", editArgs("app.txt", "beta", "BETA"))
	got, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != "alpha\nBETA\ngamma\n" {
		t.Fatalf("file content = %q, want the third agent's edit applied", got)
	}
}

// TestEmbeddedRegionClearsSiblingEpoch pins that the region a stale error
// embeds counts as a read for every agent: showing the current bytes and
// pinning their line range is the same information a file.read would give.
func TestEmbeddedRegionClearsSiblingEpoch(t *testing.T) {
	root, filePath := sharedEpochFixture(t)
	ft := testFileLedger(t)
	parent := testActorRegistry(t, root, ft, "parent", "main agent")
	child := testActorRegistry(t, root, ft, "child", "a subagent (review)")
	third := testActorRegistry(t, root, ft, "third", "another subagent")

	mustInvoke(t, parent, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, third, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.write", `{"path":"app.txt","content":"alpha\nbeta\ngamma\n"}`)

	if _, err := invokeTool(t, parent, "file.edit", editArgs("app.txt", "beta", "BETA")); err == nil {
		t.Fatal("expected the parent's edit to be stale, got nil")
	}

	mustInvoke(t, third, "file.edit", editArgs("app.txt", "beta", "BETA"))
	got, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != "alpha\nBETA\ngamma\n" {
		t.Fatalf("file content = %q, want the third agent's edit applied", got)
	}
}

// TestNewerWriteAfterEmbeddedRegionLeavesStale pins that the region refresh
// does not license stale content: a write that lands after it makes every
// agent stale again.
func TestNewerWriteAfterEmbeddedRegionLeavesStale(t *testing.T) {
	root, _ := sharedEpochFixture(t)
	ft := testFileLedger(t)
	parent := testActorRegistry(t, root, ft, "parent", "main agent")
	child := testActorRegistry(t, root, ft, "child", "a subagent (review)")
	third := testActorRegistry(t, root, ft, "third", "another subagent")

	mustInvoke(t, parent, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, third, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.write", `{"path":"app.txt","content":"alpha\nbeta\ngamma\n"}`)

	if _, err := invokeTool(t, parent, "file.edit", editArgs("app.txt", "beta", "BETA")); err == nil {
		t.Fatal("expected the parent's edit to be stale, got nil")
	}

	// The writer's own exemption lets it write again without a fresh read.
	mustInvoke(t, child, "file.write", `{"path":"app.txt","content":"alpha\nbeta\ngamma\n"}`)

	if _, err := invokeTool(t, third, "file.edit", editArgs("app.txt", "beta", "BETA")); err == nil {
		t.Fatal("expected the third agent's edit to be stale after a newer write, got nil")
	} else if !strings.Contains(err.Error(), "changed on disk") {
		t.Fatalf("error should report a stale file, got: %v", err)
	}
}

// TestWriterExemptionAllowsOwnWrite pins that the newest writer can keep
// editing its own output without a second read: it knows what it wrote.
func TestWriterExemptionAllowsOwnWrite(t *testing.T) {
	root, filePath := sharedEpochFixture(t)
	ft := testFileLedger(t)
	child := testActorRegistry(t, root, ft, "child", "a subagent (review)")

	mustInvoke(t, child, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.write", `{"path":"app.txt","content":"alpha\nbeta\ngamma\n"}`)
	mustInvoke(t, child, "file.edit", editArgs("app.txt", "beta", "BETA"))

	got, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != "alpha\nBETA\ngamma\n" {
		t.Fatalf("file content = %q, want the writer's edit applied", got)
	}
}

// TestExternalChangeAfterWriterIsStale pins that the writer exemption covers
// exactly the bytes the writer produced: a change from outside the session
// after that write makes even the writer stale.
func TestExternalChangeAfterWriterIsStale(t *testing.T) {
	root, filePath := sharedEpochFixture(t)
	ft := testFileLedger(t)
	child := testActorRegistry(t, root, ft, "child", "a subagent (review)")

	mustInvoke(t, child, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.write", `{"path":"app.txt","content":"alpha\nbeta\ngamma\n"}`)

	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filePath, future, future); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	_, err := invokeTool(t, child, "file.edit", editArgs("app.txt", "beta", "BETA"))
	if err == nil {
		t.Fatal("expected the writer's edit to be stale after an external change, got nil")
	}
	if !strings.Contains(err.Error(), "changed on disk") {
		t.Fatalf("error should report a stale file, got: %v", err)
	}
}

// TestExternalChangeAfterWriterRecoversOnRetry pins the escape hatch the stale
// error promises the writer: the error embeds the current region and records it
// as a read, so the retry it asks for must be accepted. The newest writer's
// exemption otherwise ignores every read, and one external touch (a formatter, a
// checkout, a shell-side edit) turns the path into one this session can never
// edit again — the same refusal for every retry, for the rest of the session.
func TestExternalChangeAfterWriterRecoversOnRetry(t *testing.T) {
	root, filePath := sharedEpochFixture(t)
	ft := testFileLedger(t)
	child := testActorRegistry(t, root, ft, "child", "a subagent (review)")

	mustInvoke(t, child, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.write", `{"path":"app.txt","content":"alpha\nbeta\ngamma\n"}`)

	// An external writer the ledger never sees rewrites the path just after the
	// agent's own recorded write. Its timestamp is pinned from the ledger
	// rather than left to the filesystem, whose coarse inode clock can put a
	// real write behind the recorded one.
	write, err := ft.WriteState(filePath)
	if err != nil || !write.OK {
		t.Fatalf("WriteState: %v (ok=%v)", err, write.OK)
	}
	changed := write.At.Add(time.Millisecond)
	if err := os.WriteFile(filePath, []byte("alpha\nbeta\ngamma\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chtimes(filePath, changed, changed); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	_, editErr := invokeTool(t, child, "file.edit", editArgs("app.txt", "beta", "BETA"))
	if editErr == nil {
		t.Fatal("expected the writer's edit to be stale after an external change, got nil")
	}
	if !strings.Contains(editErr.Error(), "read mark was refreshed") {
		t.Fatalf("the stale error should license a retry from the shown region, got: %v", editErr)
	}

	// The retry the message asked for is the way out.
	mustInvoke(t, child, "file.edit", editArgs("app.txt", "beta", "BETA"))

	got, readErr := os.ReadFile(filePath)
	if readErr != nil {
		t.Fatalf("ReadFile: %v", readErr)
	}
	if string(got) != "alpha\nBETA\ngamma\n" {
		t.Fatalf("file content = %q, want the retried edit applied", got)
	}
}

// TestSkewedMtimeRecoversOnRetry pins the same escape hatch when the file's
// modification time runs ahead of this process's clock — a remote or
// coarse-grained filesystem, a container sharing a host clock. The read a stale
// error records is the version it displayed, not the wall clock, so the retry is
// licensed even though the file's timestamp is still in the future.
func TestSkewedMtimeRecoversOnRetry(t *testing.T) {
	root, filePath := sharedEpochFixture(t)
	ft := testFileLedger(t)
	child := testActorRegistry(t, root, ft, "child", "a subagent (review)")

	mustInvoke(t, child, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.write", `{"path":"app.txt","content":"alpha\nbeta\ngamma\n"}`)

	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filePath, future, future); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	if _, err := invokeTool(t, child, "file.edit", editArgs("app.txt", "beta", "BETA")); err == nil {
		t.Fatal("expected the writer's edit to be stale after an external change, got nil")
	}

	mustInvoke(t, child, "file.edit", editArgs("app.txt", "beta", "BETA"))

	got, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != "alpha\nBETA\ngamma\n" {
		t.Fatalf("file content = %q, want the retried edit applied", got)
	}
}

// TestFutureStampedFileRefusedAfterExternalChange pins that a read mark is the
// version's own stamp, not a clock watermark. A file whose modification time
// runs ahead of this process's clock — one brought in from a host with an ahead
// clock, extracted from a tarball, or stamped with `touch -d` — must not
// license an edit over bytes that changed after the read: a writer in this
// clock's domain stamps its version behind that watermark, so a watermark
// comparison would accept the edit while equality refuses it.
func TestFutureStampedFileRefusedAfterExternalChange(t *testing.T) {
	root, filePath := sharedEpochFixture(t)
	ft := testFileLedger(t)
	child := testActorRegistry(t, root, ft, "child", "a subagent (review)")

	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filePath, future, future); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}
	mustInvoke(t, child, "file.read", `{"path":"app.txt"}`)

	// An external writer replaces the bytes with a version stamped in this
	// clock's domain, behind the watermark the read recorded.
	if err := os.WriteFile(filePath, []byte("alpha\nbeta\ngamma\ndelta\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	_, editErr := invokeTool(t, child, "file.edit", editArgs("app.txt", "beta", "BETA"))
	if editErr == nil {
		t.Fatal("expected an edit over bytes that changed after the read to be stale, got nil")
	}
	if !strings.Contains(editErr.Error(), "changed on disk") {
		t.Fatalf("error should report a stale file, got: %v", editErr)
	}

	// The read the error asks for clears it: the mark becomes the version it
	// shows, however that version is stamped.
	mustInvoke(t, child, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.edit", editArgs("app.txt", "beta", "BETA"))
}

// TestBackdatedChangeRecoversOnRead pins that a re-read records the version it
// shows even when that version is stamped behind the mark it replaces — a path
// restored from an archive, or a checkout that preserved timestamps. Without
// it, the read the stale error asks for could never clear the mark and the path
// would be un-editable for the rest of the session, which is the failure this
// guard exists to avoid.
func TestBackdatedChangeRecoversOnRead(t *testing.T) {
	root, filePath := sharedEpochFixture(t)
	ft := testFileLedger(t)
	child := testActorRegistry(t, root, ft, "child", "a subagent (review)")

	mustInvoke(t, child, "file.read", `{"path":"app.txt"}`)

	if err := os.WriteFile(filePath, []byte("alpha\nbeta\ngamma\ndelta\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(filePath, past, past); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	if _, err := invokeTool(t, child, "file.edit", editArgs("app.txt", "beta", "BETA")); err == nil {
		t.Fatal("expected an edit over bytes that changed after the read to be stale, got nil")
	}

	mustInvoke(t, child, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.edit", editArgs("app.txt", "beta", "BETA"))

	got, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != "alpha\nBETA\ngamma\ndelta\n" {
		t.Fatalf("file content = %q, want the edit applied", got)
	}
}

// TestRecordWriteStampsTheCommittedVersion pins that the writer exemption is
// compared against the version the write produced, not against this process's
// clock: on a filesystem whose stamps run ahead of the clock (a remote mount, a
// container sharing a host clock) a clock-stamped write would make the agent's
// own commit look like a change that landed after it, and its next edit would
// be refused before any re-read.
func TestRecordWriteStampsTheCommittedVersion(t *testing.T) {
	root, filePath := sharedEpochFixture(t)
	ft := testFileLedger(t)
	child := testActorRegistry(t, root, ft, "child", "a subagent (review)")

	mustInvoke(t, child, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.write", `{"path":"app.txt","content":"alpha\nbeta\ngamma\n"}`)

	info, err := os.Stat(filePath)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	write, err := ft.WriteState(filePath)
	if err != nil || !write.OK {
		t.Fatalf("WriteState: %v (ok=%v)", err, write.OK)
	}
	if !write.At.Equal(info.ModTime()) {
		t.Fatalf("recorded write time = %v, want the committed version's stamp %v", write.At, info.ModTime())
	}
}

// TestWholeFileWriteDoesNotRefreshStaleRead pins that a whole-file overwrite
// cannot be retried from one embedded region, so it never refreshes the read
// mark: the caller still has to re-read the file it is about to replace.
func TestWholeFileWriteDoesNotRefreshStaleRead(t *testing.T) {
	root, _ := sharedEpochFixture(t)
	ft := testFileLedger(t)
	parent := testActorRegistry(t, root, ft, "parent", "main agent")
	child := testActorRegistry(t, root, ft, "child", "a subagent (review)")

	mustInvoke(t, parent, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, child, "file.write", `{"path":"app.txt","content":"alpha\nbeta\ngamma\n"}`)

	args := `{"path":"app.txt","content":"alpha\nBETA\ngamma\n"}`
	if _, err := invokeTool(t, parent, "file.write", args); err == nil {
		t.Fatal("expected the parent's overwrite to be stale after a sibling write, got nil")
	} else {
		msg := err.Error()
		if !strings.Contains(msg, "changed on disk") {
			t.Fatalf("error should report a stale file, got: %v", msg)
		}
		if strings.Contains(msg, "read mark was refreshed") {
			t.Errorf("a whole-file overwrite must not refresh the read mark, got: %v", msg)
		}
	}

	// Nothing was refreshed, so the retry is still stale.
	if _, err := invokeTool(t, parent, "file.write", args); err == nil {
		t.Fatal("retrying the overwrite without a read must still be stale, got nil")
	}
}

// TestWriterExemptionAllowsOwnRewrite pins the two halves of the writer
// exemption: the newest writer may edit again without a fresh read, while a
// different agent carrying the same display label is still stale. Identity is
// the actor ID, never the human-readable label.
func TestWriterExemptionAllowsOwnRewrite(t *testing.T) {
	root, _ := sharedEpochFixture(t)
	ft := testFileLedger(t)
	mainReg := testActorRegistry(t, root, ft, "main", "the main agent")
	sibling := testActorRegistry(t, root, ft, "child", "the main agent")

	mustInvoke(t, mainReg, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, sibling, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, mainReg, "file.write", `{"path":"app.txt","content":"alpha\nbeta\ngamma\n"}`)

	// No read between the write and this edit: the writer exemption must let
	// the agent continue with the bytes it just committed.
	mustInvoke(t, mainReg, "file.edit", editArgs("app.txt", "beta", "BETA"))

	// The sibling shares the display label but not the stable ID, so the
	// writer's exemption must not cover it.
	if _, err := invokeTool(t, sibling, "file.edit", editArgs("app.txt", "BETA", "beta")); err == nil {
		t.Fatal("a different agent with the same label must not inherit the writer exemption")
	} else if !strings.Contains(err.Error(), "changed on disk") {
		t.Fatalf("error should report a stale file, got: %v", err)
	}
}

// TestLegacyWriteWithoutActorIDFallsBackToLabel covers rows created before
// written_id existed. Such a row can only be matched by its display label, and
// only when the toolset itself has no stable ID; a toolset with an ID must not
// fall back to label matching.
func TestLegacyWriteWithoutActorIDFallsBackToLabel(t *testing.T) {
	root, filePath := sharedEpochFixture(t)
	ft := testFileLedger(t)
	reg := testActorRegistry(t, root, ft, "", "legacy agent")

	// Record the write at the file's own stamp, as recordWrite does: a legacy
	// row still carries the version it wrote, so it licenses an edit of that
	// version. (A row whose stamp no longer matches the file is stale — that is
	// the point of comparing modification times for equality.)
	info, err := os.Stat(filePath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if err := ft.RecordWrite(filePath, info.ModTime(), filetrack.Actor{Label: "legacy agent"}); err != nil {
		t.Fatalf("RecordWrite: %v", err)
	}
	mustInvoke(t, reg, "file.edit", editArgs("app.txt", "beta", "BETA"))
}

// interruptingTracker wraps a real FileTracker and runs a hook once, after the
// first write it records. For a one-file commit unit that is the instant the
// file is already on disk and the handler has not yet finished; for a multi-file
// patch it is the boundary between the first file's finished unit and the next
// file's admission, which is exactly where an interruption must be respected.
type interruptingTracker struct {
	FileTracker
	once     sync.Once
	onRecord func()
}

func (t *interruptingTracker) RecordWrite(path string, at time.Time, actor filetrack.Actor) error {
	err := t.FileTracker.RecordWrite(path, at, actor)
	t.once.Do(func() {
		if t.onRecord != nil {
			t.onRecord()
		}
	})
	return err
}

// newTrackedToolset builds the registry the read-before-write contract needs: a
// session, a file tracker, and the session state the rollback evidence lives on.
func newTrackedToolset(t *testing.T, root string) (*registry.Registry, *session.State) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "filetrack.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	ft := filetrack.New(database.SQLDB(), "test-session")
	state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   ft,
		SessionState:  state,
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}
	return reg, state
}

// TestFileWritePreservesExistingBackups is the regression test for file.write
// replacing the session's whole rollback record with a one-element slice: after
// writing two files, /undo could only reach the second.
func TestFileWritePreservesExistingBackups(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "a-old\n")
	writeFile(t, filepath.Join(root, "b.txt"), "b-old\n")
	reg, state := newTrackedToolset(t, root)

	for _, name := range []string{"a.txt", "b.txt"} {
		if _, err := invokeTool(t, reg, "file.read", fmt.Sprintf(`{"path":%q}`, name)); err != nil {
			t.Fatalf("file.read %s: %v", name, err)
		}
		if _, err := invokeTool(t, reg, "file.write",
			fmt.Sprintf(`{"path":%q,"content":"new %s"}`, name, name)); err != nil {
			t.Fatalf("file.write %s: %v", name, err)
		}
	}

	byPath := map[string]session.BackupFile{}
	for _, b := range state.Backup() {
		byPath[b.Path] = b
	}
	if len(byPath) != 2 {
		t.Fatalf("backup = %#v, want one record for each written file", state.Backup())
	}
	if got := byPath["a.txt"].Content; got != "a-old\n" {
		t.Fatalf("a.txt backup = %q, want its original content", got)
	}
	if got := byPath["b.txt"].Content; got != "b-old\n" {
		t.Fatalf("b.txt backup = %q, want its original content", got)
	}
}

// TestFileWritePreservesExactMixedLineEndings pins that file.write writes the
// bytes it was given even when the existing file mixes LF and CRLF. It used to
// convert the whole file to CRLF as soon as one CRLF appeared.
func TestFileWritePreservesExactMixedLineEndings(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "mixed.txt"), "one\r\ntwo\nthree\r\n")
	reg, _ := newTrackedToolset(t, root)

	if _, err := invokeTool(t, reg, "file.read", `{"path":"mixed.txt"}`); err != nil {
		t.Fatalf("file.read: %v", err)
	}
	const content = "one\ntwo\nthree\nfour\n"
	if _, err := invokeTool(t, reg, "file.write", `{"path":"mixed.txt","content":"one\ntwo\nthree\nfour\n"}`); err != nil {
		t.Fatalf("file.write: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(root, "mixed.txt"))
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if string(data) != content {
		t.Fatalf("on-disk bytes = %q, want exactly %q", data, content)
	}
}

// TestApplyFilePatchesPartialFailureFinalizesEvidenceAndBackups pins that a
// multi-file patch which fails while committing a later file still returns the
// files that committed, with their diffs and rollback records.
func TestApplyFilePatchesPartialFailureFinalizesEvidenceAndBackups(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop root, so the commit cannot be made to fail")
	}

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "a-old\n")
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFile(t, filepath.Join(sub, "b.txt"), "b-old\n")
	reg, state := newTrackedToolset(t, root)

	for _, name := range []string{"a.txt", "sub/b.txt"} {
		if _, err := invokeTool(t, reg, "file.read", fmt.Sprintf(`{"path":%q}`, name)); err != nil {
			t.Fatalf("file.read %s: %v", name, err)
		}
	}

	// The first file validates and commits; the second validates (it is readable)
	// but its commit cannot create a temp file in a read-only directory.
	if err := os.Chmod(sub, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })

	patchText := "File: a.txt\n<<<<<<< SEARCH\na-old\n=======\na-new\n>>>>>>> REPLACE\n" +
		"File: sub/b.txt\n<<<<<<< SEARCH\nb-old\n=======\nb-new\n>>>>>>> REPLACE\n"
	argsJSON, err := json.Marshal(map[string]string{"patch": patchText})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	res, err := invokeTool(t, reg, "file.write_patch", string(argsJSON))
	if err == nil {
		t.Fatal("expected the second file's failed commit to fail the batch")
	}
	if !reflect.DeepEqual(res.FilesChanged, []string{"a.txt"}) {
		t.Fatalf("FilesChanged = %#v, want only the file that committed", res.FilesChanged)
	}
	if !strings.Contains(res.Content, "a-new") {
		t.Fatalf("result lost the committed file's diff: %q", res.Content)
	}

	byPath := map[string]session.BackupFile{}
	for _, b := range state.Backup() {
		byPath[b.Path] = b
	}
	if got, ok := byPath["a.txt"]; !ok || got.Content != "a-old\n" {
		t.Fatalf("a.txt rollback record = %#v (present=%v), want its original content", got, ok)
	}
	if got, ok := byPath["sub/b.txt"]; ok && got.Content != "b-old\n" {
		t.Fatalf("sub/b.txt rollback record = %#v, want its own original content (a no-op restore)", got)
	}
	if data, _ := os.ReadFile(filepath.Join(sub, "b.txt")); string(data) != "b-old\n" {
		t.Fatalf("sub/b.txt = %q, want it untouched", data)
	}
}

// TestCheckFileReadDetectsOlderMtimeRevert is the regression test for comparing
// modification times with After: an external revert puts back bytes with an
// OLDER stamp, so "not newer than my write" was licensed as unchanged.
func TestCheckFileReadDetectsOlderMtimeRevert(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.txt")
	writeFile(t, path, "v1\n")
	reg, _ := newTrackedToolset(t, root)

	if _, err := invokeTool(t, reg, "file.read", `{"path":"a.txt"}`); err != nil {
		t.Fatalf("file.read: %v", err)
	}
	if _, err := invokeTool(t, reg, "file.write", `{"path":"a.txt","content":"v2\n"}`); err != nil {
		t.Fatalf("file.write: %v", err)
	}

	// Simulate git checkout / tar -xf: the bytes change and the stamp goes back.
	older := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(path, older, older); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	_, err := invokeTool(t, reg, "file.write", `{"path":"a.txt","content":"v3\n"}`)
	if err == nil {
		t.Fatal("a file reverted to an older mtime was not reported as changed on disk")
	}
	if !strings.Contains(err.Error(), "changed") {
		t.Fatalf("error = %v, want a changed-on-disk rejection", err)
	}
}

// TestWriteFileAtomicRejectsEscapingSymlinkTarget pins the post-resolution
// containment check: a workspace symlink pointing outside must not turn an
// in-workspace write into an out-of-workspace one.
func TestWriteFileAtomicRejectsEscapingSymlinkTarget(t *testing.T) {
	workspace := t.TempDir()
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "victim.txt")
	writeFile(t, outside, "untouched\n")

	link := filepath.Join(workspace, "link.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	if err := writeFileAtomicContained(link, []byte("escaped\n"), 0o644, true, []string{workspace}); err == nil {
		t.Fatal("wrote through a symlink whose target is outside every allowed root")
	}
	if data, _ := os.ReadFile(outside); string(data) != "untouched\n" {
		t.Fatalf("outside file was modified: %q", data)
	}

	// A target inside the workspace still writes normally.
	inside := filepath.Join(workspace, "inside.txt")
	writeFile(t, inside, "before\n")
	if err := writeFileAtomicContained(inside, []byte("after\n"), 0o644, true, []string{workspace}); err != nil {
		t.Fatalf("contained write: %v", err)
	}
	if data, _ := os.ReadFile(inside); string(data) != "after\n" {
		t.Fatalf("contained write produced %q", data)
	}
}

// invokeToolCtx dispatches a registered native tool under ctx, rather than the
// background context invokeTool uses. A handler must run under its operation's
// context for an interruption to reach it.
func invokeToolCtx(reg *registry.Registry, ctx context.Context, name, args string) (registry.ToolResult, error) {
	tool, ok := reg.Lookup(name)
	if !ok {
		return registry.ToolResult{}, fmt.Errorf("%s is not registered", name)
	}
	return tool.Handler(ctx, registry.ToolCall{ID: "call-" + name, Name: name, Args: []byte(args)})
}

// TestFilePatchSteeringBetweenUnitsKeepsCommittedEvidence pins the commit unit
// the file tools use: one admitted file finishes (write, backup, diff, symbols)
// even when the operation is interrupted, and the next file is never started.
//
// An interruption between units therefore produces a truthful partial result —
// the committed file's diff and its recorded backup, with the unwritten file
// absent from both — plus the interrupting cause. Nothing is rolled back, and the
// unwritten file is never reported as applied.
func TestFilePatchSteeringBetweenUnitsKeepsCommittedEvidence(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.txt"), "a-v1\n")
	writeFile(t, filepath.Join(root, "b.txt"), "b-v1\n")

	state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
	// The interruption is accepted once a.txt has committed: interrupting before
	// admission would prove nothing about evidence recorded after it.
	interrupted := make(chan struct{}, 1)
	opCtx, turn, _ := steeringToolContext(t, state, func(context.Context, session.OperationRef) (session.OperationStop, error) {
		select {
		case interrupted <- struct{}{}:
		default:
		}
		return session.OperationStop{}, nil
	})
	reg := testTrackedRegistry(t, root, state, func(inner FileTracker) FileTracker {
		return &interruptingTracker{FileTracker: inner, onRecord: func() { steerNow(t, state, turn, "r1") }}
	})

	// Read both targets so the read-before-edit contract is satisfied for each.
	if _, err := invokeTool(t, reg, "file.read", `{"path":"a.txt"}`); err != nil {
		t.Fatalf("file.read a.txt: %v", err)
	}
	if _, err := invokeTool(t, reg, "file.read", `{"path":"b.txt"}`); err != nil {
		t.Fatalf("file.read b.txt: %v", err)
	}

	patchText := "File: a.txt\n<<<<<<< SEARCH\na-v1\n=======\na-v2\n>>>>>>> REPLACE\n" +
		"File: b.txt\n<<<<<<< SEARCH\nb-v1\n=======\nb-v2\n>>>>>>> REPLACE\n"
	args, err := json.Marshal(map[string]string{"patch": patchText})
	if err != nil {
		t.Fatalf("marshal args: %v", err)
	}
	tool, ok := reg.Lookup("file.write_patch")
	if !ok {
		t.Fatal("file.write_patch not registered")
	}

	type outcome struct {
		res registry.ToolResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := tool.Handler(opCtx, registry.ToolCall{ID: "call-patch", Name: "file.write_patch", Args: args})
		done <- outcome{res: res, err: err}
	}()

	<-interrupted
	var out outcome
	select {
	case out = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("file.write_patch did not return after the interruption")
	}

	// The committed file is on disk; the file whose unit never started is not.
	if got, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(got) != "a-v2\n" {
		t.Fatalf("a.txt = %q, want the committed write", got)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "b.txt")); string(got) != "b-v1\n" {
		t.Fatalf("b.txt = %q, want it left unwritten", got)
	}

	if !errors.Is(out.err, session.ErrSendNow) {
		t.Fatalf("err = %v, want the interrupting steering cause", out.err)
	}
	// The partial result keeps the committed file's evidence and names only it.
	if !reflect.DeepEqual(out.res.FilesChanged, []string{"a.txt"}) {
		t.Fatalf("FilesChanged = %#v, want only the committed file", out.res.FilesChanged)
	}
	if !strings.Contains(out.res.Content, "+a-v2") {
		t.Fatalf("content = %q, want the committed file's diff", out.res.Content)
	}
	if strings.Contains(out.res.Content, "+b-v2") {
		t.Fatalf("content = %q, want no diff for a file that was never written", out.res.Content)
	}
	backup := state.Backup()
	if len(backup) != 1 || backup[0].Path != "a.txt" || backup[0].Content != "a-v1\n" {
		t.Fatalf("backup = %#v, want exactly the committed file's original content", backup)
	}
}

// TestFileWriteSteeringBeforeAndDuringCommit pins the two sides of file.write's
// single commit unit.
//
// An operation whose interruption was already accepted writes nothing at all:
// the mutation is refused before the write starts and the file does not exist.
// An interruption that arrives after the write was admitted does not abandon it —
// the file is on disk, its backup is recorded, and the result describes the
// completed write.
func TestFileWriteSteeringBeforeAndDuringCommit(t *testing.T) {
	t.Run("before admission nothing is written", func(t *testing.T) {
		root := t.TempDir()
		state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		reg := testTrackedRegistry(t, root, state, nil)
		opCtx, turn, _ := steeringToolContext(t, state, nil)

		// The interruption is accepted while the operation is open and before
		// the handler is even called, so admission is already refused.
		steerNow(t, state, turn, "r1")
		if !session.SteeringRequested(opCtx) {
			t.Fatal("acceptance did not mark the operation requested")
		}

		res, err := invokeToolCtx(reg, opCtx, "file.write", `{"path":"new.txt","content":"hello\n"}`)
		if !errors.Is(err, session.ErrSendNow) {
			t.Fatalf("err = %v, want the interrupting steering cause", err)
		}
		if res.FilesChanged != nil || res.Content != "" {
			t.Fatalf("result = %+v, want nothing reported for an unwritten file", res)
		}
		if _, statErr := os.Stat(filepath.Join(root, "new.txt")); !os.IsNotExist(statErr) {
			t.Fatalf("new.txt exists after a refused write (stat err %v)", statErr)
		}
		if state.HasBackup() {
			t.Fatalf("backup = %#v, want none for a write that never started", state.Backup())
		}
	})

	t.Run("an admitted write is preserved", func(t *testing.T) {
		root := t.TempDir()
		state := session.New(config.Default(), root, time.Unix(100, 0), session.Persistence{})
		interrupted := make(chan struct{}, 1)
		opCtx, turn, _ := steeringToolContext(t, state, func(context.Context, session.OperationRef) (session.OperationStop, error) {
			select {
			case interrupted <- struct{}{}:
			default:
			}
			return session.OperationStop{}, nil
		})
		// The hook fires once the file is on disk, before the handler finishes, so
		// the interruption lands inside the admitted unit rather than before it.
		reg := testTrackedRegistry(t, root, state, func(inner FileTracker) FileTracker {
			return &interruptingTracker{FileTracker: inner, onRecord: func() { steerNow(t, state, turn, "r1") }}
		})

		done := make(chan toolOutcome, 1)
		go func() {
			res, err := invokeToolCtx(reg, opCtx, "file.write", `{"path":"new.txt","content":"hello\n"}`)
			done <- toolOutcome{res: res, err: err}
		}()

		<-interrupted
		out := awaitOutcome(t, done)
		if out.err != nil {
			t.Fatalf("a write admitted before the interruption failed: %v", out.err)
		}
		if got, _ := os.ReadFile(filepath.Join(root, "new.txt")); string(got) != "hello\n" {
			t.Fatalf("new.txt = %q, want the admitted write preserved", got)
		}
		if !reflect.DeepEqual(out.res.FilesChanged, []string{"new.txt"}) {
			t.Fatalf("FilesChanged = %#v, want the written file", out.res.FilesChanged)
		}
		backup := state.Backup()
		if len(backup) != 1 || backup[0].Path != "new.txt" || backup[0].Exists {
			t.Fatalf("backup = %#v, want the created file recorded as not previously existing", backup)
		}
	})
}

// TestFileEditNeverReadErrorGuidesToFileRead pins the error text a production
// postmortem showed models retrying verbatim: the refusal keeps the phrase
// "was never read this session" (postmortem matchers and the agent's repeat
// coach key on it) and now names the exact file.read that unblocks the retry.
func TestFileEditNeverReadErrorGuidesToFileRead(t *testing.T) {
	root := t.TempDir()
	filePath := filepath.Join(root, "app.txt")
	writeFile(t, filePath, "alpha\nbeta\n")

	reg := registry.New()
	if err := RegisterAll(reg, Options{
		WorkspaceRoot: root,
		CommandRunner: &fakeRunner{},
		FileTracker:   testFileLedger(t),
	}); err != nil {
		t.Fatalf("RegisterAll: %v", err)
	}

	_, err := invokeTool(t, reg, "file.edit", editArgs("app.txt", "beta", "BETA"))
	if err == nil {
		t.Fatal("file.edit succeeded on a file that was never read this session")
	}
	msg := err.Error()
	if !strings.Contains(msg, "was never read this session") {
		t.Fatalf("the matched failure phrase is gone: %v", msg)
	}
	if !strings.Contains(msg, "call file.read on app.txt first") {
		t.Fatalf("the error does not name the file.read that unblocks the retry: %v", msg)
	}
	if !strings.Contains(msg, "retry the edit") {
		t.Fatalf("the error does not name the retry it unblocks: %v", msg)
	}

	// The guidance is real: the read the error names is the whole remedy.
	mustInvoke(t, reg, "file.read", `{"path":"app.txt"}`)
	mustInvoke(t, reg, "file.edit", editArgs("app.txt", "beta", "BETA"))
	got, err := os.ReadFile(filePath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(got) != "alpha\nBETA\n" {
		t.Fatalf("file content = %q, want the edit applied after the named read", got)
	}

	// file.write carries the same directive against its own tool name.
	other := filepath.Join(root, "other.txt")
	writeFile(t, other, "one\n")
	_, writeErr := invokeTool(t, reg, "file.write", `{"path":"other.txt","content":"two\n"}`)
	if writeErr == nil {
		t.Fatal("file.write succeeded on a file that was never read this session")
	}
	if !strings.Contains(writeErr.Error(), "was never read this session") ||
		!strings.Contains(writeErr.Error(), "call file.read on other.txt first, then retry file.write") {
		t.Fatalf("file.write error = %v, want the read-first directive naming file.write", writeErr)
	}
}
