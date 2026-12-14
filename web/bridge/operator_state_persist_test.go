package bridge

// This file pins the operator-state document's atomic write: the temp file is
// unique per write, so no two saves can interleave into one and a leftover from a
// crashed write is never reused.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOperatorStatePersistUsesUniqueTempFile(t *testing.T) {
	dir := t.TempDir()
	s, err := openOperatorStateStore(dir, nil)
	if err != nil {
		t.Fatalf("openOperatorStateStore: %v", err)
	}
	// A leftover from the fixed temp name an older build used.
	stale := filepath.Join(dir, operatorStateName+".tmp")
	if err := os.WriteFile(stale, []byte("do not reuse"), 0o600); err != nil {
		t.Fatalf("write the stale temp file: %v", err)
	}

	if err := s.persist(); err != nil {
		t.Fatalf("persist: %v", err)
	}

	if data, rerr := os.ReadFile(stale); rerr != nil || string(data) != "do not reuse" {
		t.Fatalf("persist wrote through the fixed temp name: %q (err %v)", data, rerr)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read the state dir: %v", err)
	}
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), ".operator-state-") {
			t.Fatalf("persist left its temp file behind: %s", ent.Name())
		}
	}
	if _, err := os.Stat(s.path); err != nil {
		t.Fatalf("persist left no document at %s: %v", s.path, err)
	}
}
