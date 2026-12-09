package trust

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"marshal/internal/testenv"
)

func TestMain(m *testing.M) {
	os.Exit(testenv.Run(m))
}

// newAgentProjects answers an allow-list in a data directory of its own.
func newAgentProjects(t *testing.T) *AgentProjects {
	t.Helper()
	return NewAgentProjects(filepath.Join(t.TempDir(), "marshal-data"))
}

func TestAllowThenRevoke(t *testing.T) {
	dir := t.TempDir()
	p := newAgentProjects(t)

	if err := p.Allow(dir); err != nil {
		t.Fatalf("allow: %v", err)
	}
	allowed, err := p.Allowed(dir)
	if err != nil {
		t.Fatalf("allowed: %v", err)
	}
	if !allowed {
		t.Fatalf("allowed(%s) = false after allow", dir)
	}

	// Idempotent: allowing an allowed project changes nothing and is no error.
	if err := p.Allow(dir); err != nil {
		t.Fatalf("allow again: %v", err)
	}
	if dirs, err := p.List(); err != nil || len(dirs) != 1 {
		t.Fatalf("list after two allows = %v, %v; want one entry", dirs, err)
	}

	if err := p.Revoke(dir); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	allowed, err = p.Allowed(dir)
	if err != nil {
		t.Fatalf("allowed: %v", err)
	}
	if allowed {
		t.Fatalf("allowed(%s) = true after revoke", dir)
	}

	// Idempotent: revoking an unlisted project is no error either.
	if err := p.Revoke(dir); err != nil {
		t.Fatalf("revoke again: %v", err)
	}
	if dirs, err := p.List(); err != nil || len(dirs) != 0 {
		t.Fatalf("list after revoke = %v, %v; want none", dirs, err)
	}
}

func TestAnUnlistedProjectIsNotAllowed(t *testing.T) {
	p := newAgentProjects(t)
	allowed, err := p.Allowed(t.TempDir())
	if err != nil {
		t.Fatalf("allowed: %v", err)
	}
	if allowed {
		t.Fatal("a project is allowed though the file does not exist")
	}
	dirs, err := p.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(dirs) != 0 {
		t.Fatalf("list = %v, want none", dirs)
	}
}

func TestASymlinkedRootIsTheSameProject(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(t.TempDir(), "through-a-link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	p := newAgentProjects(t)
	if err := p.Allow(link); err != nil {
		t.Fatalf("allow through the link: %v", err)
	}
	allowed, err := p.Allowed(root)
	if err != nil {
		t.Fatalf("allowed: %v", err)
	}
	if !allowed {
		t.Fatalf("the project %s is not allowed after allowing %s", root, link)
	}
	dirs, err := p.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(dirs) != 1 || dirs[0] != Canonicalize(root) {
		t.Fatalf("list = %v, want the one canonical project %q", dirs, Canonicalize(root))
	}

	// Revoking through the other name takes the one project off the list.
	if err := p.Revoke(root); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if allowed, err := p.Allowed(link); err != nil || allowed {
		t.Fatalf("allowed through the link = %v, %v after revoke; want false, nil", allowed, err)
	}
}

func TestAnUnreadableFileIsAnError(t *testing.T) {
	cases := []struct {
		name  string
		write func(t *testing.T, path string)
	}{
		{"undecodable", func(t *testing.T, path string) {
			t.Helper()
			if err := os.WriteFile(path, []byte("not an allow-list"), 0o600); err != nil {
				t.Fatalf("write the file: %v", err)
			}
		}},
		{"unreadable", func(t *testing.T, path string) {
			t.Helper()
			if os.Geteuid() == 0 {
				t.Skip("root reads a 0000 file")
			}
			if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
				t.Fatalf("write the file: %v", err)
			}
			if err := os.Chmod(path, 0o000); err != nil {
				t.Fatalf("chmod the file: %v", err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataDir := filepath.Join(t.TempDir(), "marshal-data")
			if err := os.MkdirAll(dataDir, 0o700); err != nil {
				t.Fatalf("make the data dir: %v", err)
			}
			tc.write(t, filepath.Join(dataDir, agentProjectsFile))

			p := NewAgentProjects(dataDir)
			dir := t.TempDir()
			if _, err := p.Allowed(dir); err == nil {
				t.Error("allowed reported no error for a bad file")
			}
			if err := p.Allow(dir); err == nil {
				t.Error("allow reported no error for a bad file")
			}
			if err := p.Revoke(dir); err == nil {
				t.Error("revoke reported no error for a bad file")
			}
			if _, err := p.List(); err == nil {
				t.Error("list reported no error for a bad file")
			}
		})
	}
}

func TestAllowNeverOverwritesAnUnreadableFile(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "marshal-data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatalf("make the data dir: %v", err)
	}
	path := filepath.Join(dataDir, agentProjectsFile)
	body := []byte("{ the user's file, which a parse cannot read")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatalf("write the file: %v", err)
	}

	p := NewAgentProjects(dataDir)
	if err := p.Allow(t.TempDir()); err == nil {
		t.Fatal("allow replaced a file it could not decode")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the file back: %v", err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("the file now holds %q, want it untouched: %q", got, body)
	}
}

func TestTheFileIsPrivate(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "marshal-data")
	p := NewAgentProjects(dataDir)
	if err := p.Allow(t.TempDir()); err != nil {
		t.Fatalf("allow: %v", err)
	}

	dirInfo, err := os.Stat(dataDir)
	if err != nil {
		t.Fatalf("stat the data dir: %v", err)
	}
	if got, want := dirInfo.Mode().Perm(), os.FileMode(0o700); got != want {
		t.Errorf("data dir mode = %o, want %o", got, want)
	}
	fileInfo, err := os.Stat(filepath.Join(dataDir, agentProjectsFile))
	if err != nil {
		t.Fatalf("stat the file: %v", err)
	}
	if got, want := fileInfo.Mode().Perm(), os.FileMode(0o600); got != want {
		t.Errorf("file mode = %o, want %o", got, want)
	}
}
