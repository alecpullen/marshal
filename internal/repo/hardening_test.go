package repo

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestScannerWalksSymlinkedRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink semantics differ on Windows")
	}
	real := t.TempDir()
	if err := os.WriteFile(filepath.Join(real, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}

	// The scanner's root is reached through a symlink. WalkDir reports the
	// root itself as a symlink entry; skipping it used to walk nothing.
	link := filepath.Join(t.TempDir(), "linked-root")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	s := NewScanner(Config{Root: link})
	scanned, err := s.ScanDetailed(context.Background())
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}
	found := false
	for _, f := range scanned {
		if f.Path == "main.go" {
			found = true
		}
	}
	if !found {
		t.Fatalf("scanned %d files through a symlinked root, main.go missing: %+v", len(scanned), scanned)
	}
	for _, sk := range s.Skipped() {
		if sk.Path == "." {
			t.Fatalf("root itself was recorded as skipped: %+v", sk)
		}
	}
}

func TestScannerResetsSkippedBetweenScans(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink semantics differ on Windows")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "real.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink("real.txt", link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	s := NewScanner(Config{Root: root})
	if _, err := s.ScanDetailed(context.Background()); err != nil {
		t.Fatalf("first scan: %v", err)
	}
	if len(s.Skipped()) == 0 {
		t.Fatal("first scan recorded no skips")
	}

	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ScanDetailed(context.Background()); err != nil {
		t.Fatalf("second scan: %v", err)
	}
	if got := s.Skipped(); len(got) != 0 {
		t.Fatalf("second scan reported %d stale skips: %+v", len(got), got)
	}
}
