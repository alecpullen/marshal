package commands

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"marshal/internal/tools/registry"
)

func TestRenameTruncatesMultibyteUTF8Cleanly(t *testing.T) {
	reg := New()
	RegisterAll(reg, registry.New())
	cmd, ok := reg.Lookup("rename")
	if !ok {
		t.Fatal("rename command not registered")
	}

	state := newTestState()
	// 300 runes of a 2-byte character: a byte slice at 200 lands mid-rune and
	// stores invalid UTF-8.
	title := strings.Repeat("é", 300)
	if len(title) <= 200 {
		t.Fatalf("fixture is only %d bytes, too short to exercise the cut", len(title))
	}
	cmd.Handler(state, []string{title})

	got := state.Title()
	if !utf8.ValidString(got) {
		t.Fatalf("stored title is not valid UTF-8: %q", got)
	}
	if n := utf8.RuneCountInString(got); n != 200 {
		t.Fatalf("stored title has %d runes, want 200", n)
	}
}

func TestExportRootAndNestedDir(t *testing.T) {
	// The "/" working directory used to be rejected outright: the containment
	// check built "//"+... and no path could match it.
	for _, tc := range []struct {
		name string
		wd   string
		path string
		want bool
	}{
		{"root accepts an absolute path inside it", "/", "/tmp/export.html", true},
		{"root rejects nothing at its own level", "/", "/", true},
		{"nested wd accepts a child", "/work/repo", "/work/repo/out/session.html", true},
		{"nested wd rejects a sibling", "/work/repo", "/work/other/x.html", false},
		{"nested wd rejects a parent escape", "/work/repo", "/work/repo/../x.html", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := exportPathWithin(tc.wd, tc.path); got != tc.want {
				t.Fatalf("exportPathWithin(%q, %q) = %v, want %v", tc.wd, tc.path, got, tc.want)
			}
		})
	}

	// Exporting into a directory that does not exist yet must work: the
	// nearest existing ancestor is resolved and the new tail re-appended.
	reg := New()
	RegisterAll(reg, registry.New())
	cmd, ok := reg.Lookup("export")
	if !ok {
		t.Fatal("export command not registered")
	}
	state := newTestState()
	state.WorkingDir = t.TempDir()

	out := cmd.Handler(state, []string{"nested/deeper/session.html"}).Text
	if strings.Contains(out, "failed") {
		t.Fatalf("export into a new nested directory failed: %q", out)
	}
	written := filepath.Join(state.WorkingDir, "nested/deeper/session.html")
	if _, err := os.Stat(written); err != nil {
		t.Fatalf("export did not write %s: %v", written, err)
	}

	// A symlinked parent that escapes the working directory is still refused.
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(state.WorkingDir, "escape-dir")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	out = cmd.Handler(state, []string{"escape-dir/session.html"}).Text
	if !strings.Contains(out, "escapes") && !strings.Contains(out, "failed") {
		t.Fatalf("export through an escaping symlinked directory was allowed: %q", out)
	}
	if _, err := os.Stat(filepath.Join(outside, "session.html")); err == nil {
		t.Fatal("export wrote outside the working directory")
	}
}
