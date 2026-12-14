package permissions

import (
	"testing"

	"marshal/internal/app/session"
)

func TestPatternForApprovalShellRun(t *testing.T) {
	tc := &session.PendingToolCall{Name: "shell.run", Command: "git status"}
	if got := PatternForApproval(tc); got != "git status" {
		t.Fatalf("expected full command, got %q", got)
	}
}

// TestPatternForApprovalFileWriteScopesToDir is the regression test for "always
// allow" on a single-file write persisting "*": one approval of a write to
// pkg/foo/bar.go then auto-allowed every write anywhere in the workspace.
func TestPatternForApprovalFileWriteScopesToDir(t *testing.T) {
	tc := &session.PendingToolCall{
		Name: "file.write",
		Args: `{"path":"pkg/foo/bar.go","content":"package foo"}`,
	}
	got := PatternForApproval(tc)
	if got != "pkg/foo/**" {
		t.Fatalf("file.write approval pattern = %q, want %q", got, "pkg/foo/**")
	}
	if got == "*" {
		t.Fatal("file.write approval pattern is the workspace-wide catch-all")
	}
	if !MatchSubject("file.write", got, "pkg/foo/bar.go") {
		t.Fatalf("scoped pattern %q does not cover the approved file", got)
	}
	if MatchSubject("file.write", got, "pkg/other/baz.go") {
		t.Fatalf("scoped pattern %q covers an unrelated directory", got)
	}

	// A file at the repository root has no directory to scope to. "**" is the
	// explicit any-depth form; "*" would not even match a nested path.
	root := &session.PendingToolCall{Name: "file.write", Args: `{"path":"main.go","content":"x"}`}
	if got := PatternForApproval(root); got != "**" {
		t.Fatalf("root file.write approval pattern = %q, want %q", got, "**")
	}
}
