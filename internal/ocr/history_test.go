package ocr

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func historyRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		return resolved
	}
	return root
}

func historyDigest(b byte) string {
	return strings.Repeat(string(b), 64)
}

func historyScope(root, item string, approval uint64, digest byte) HistoryScope {
	return HistoryScope{Project: root, Item: item, Approval: approval, Digest: historyDigest(digest)}
}

// writeHistorySession writes a fake isolated OCR session at the pinned upstream
// session path ($OCR_HOME/sessions/<encoded-repo-path>/<id>.jsonl) recording
// cwd as its session_start.
func writeHistorySession(t *testing.T, ocrHome, locationRoot, sessionID, cwd string) string {
	t.Helper()
	dir := filepath.Join(ocrHome, historySessionsDir, encodeHistoryRepoPath(locationRoot))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, sessionID+".jsonl")
	data := fmt.Sprintf("{\"type\":\"session_start\",\"sessionId\":%q,\"cwd\":%q}\n{\"type\":\"session_end\"}\n", sessionID, cwd)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func wantHistoryCode(t *testing.T, err error, want Code) {
	t.Helper()
	if got := CodeOf(err); got != want {
		t.Fatalf("code = %q, want %q (err %v)", got, want, err)
	}
}

// TestOCRHistory covers the private session history for repair comparison
// (factory OCR D6): two projects, multiple worktrees, a renamed checkout, a
// missing file, an incompatible profile, interrupted writes, a symlink escape,
// an oversized artifact, expiry, the last-two limit and the bounded comparison
// decoder with both run identities.
func TestOCRHistory(t *testing.T) {
	t.Run("two projects never share history", func(t *testing.T) {
		rootA, rootB := historyRoot(t), historyRoot(t)
		clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		h := &History{Dir: t.TempDir(), Now: func() time.Time { return clock }}
		homeA, homeB := t.TempDir(), t.TempDir()
		writeHistorySession(t, homeA, rootA, "sess-a1", rootA)
		writeHistorySession(t, homeB, rootB, "sess-b1", rootB)
		if err := h.Retain(historyScope(rootA, "item-1", 1, 'a'), homeA, rootA, "sess-a1"); err != nil {
			t.Fatalf("retain A: %v", err)
		}
		if err := h.Retain(historyScope(rootB, "item-1", 1, 'a'), homeB, rootB, "sess-b1"); err != nil {
			t.Fatalf("retain B: %v", err)
		}
		isolatedA, isolatedB := t.TempDir(), t.TempDir()
		gotA, err := h.Restore(historyScope(rootA, "item-1", 1, 'a'), isolatedA, rootA, "sess-new")
		if err != nil || gotA.SessionID != "sess-a1" {
			t.Fatalf("restore A = %+v, %v", gotA, err)
		}
		gotB, err := h.Restore(historyScope(rootB, "item-1", 1, 'a'), isolatedB, rootB, "sess-new")
		if err != nil || gotB.SessionID != "sess-b1" {
			t.Fatalf("restore B = %+v, %v", gotB, err)
		}
		if _, err := os.Stat(gotA.Path); err != nil {
			t.Fatalf("restored A session: %v", err)
		}
	})

	t.Run("multiple worktrees are separate scopes and never relabelled", func(t *testing.T) {
		worktreeA, worktreeB := historyRoot(t), historyRoot(t)
		clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		h := &History{Dir: t.TempDir(), Now: func() time.Time { return clock }}
		home := t.TempDir()
		writeHistorySession(t, home, worktreeA, "sess-a1", worktreeA)
		if err := h.Retain(historyScope(worktreeA, "item-1", 1, 'a'), home, worktreeA, "sess-a1"); err != nil {
			t.Fatalf("retain worktree A: %v", err)
		}
		got, err := h.Restore(historyScope(worktreeB, "item-1", 1, 'a'), t.TempDir(), worktreeB, "sess-new")
		if err != nil || got.SessionID != "" {
			t.Fatalf("worktree B restore = %+v, %v, want no session", got, err)
		}
		// An artifact whose recorded checkout names worktree A is refused for
		// worktree B rather than having its repository identity rewritten.
		writeHistorySession(t, home, worktreeB, "sess-b1", worktreeA)
		err = h.Retain(historyScope(worktreeB, "item-1", 1, 'a'), home, worktreeB, "sess-b1")
		wantHistoryCode(t, err, CodeIdentityMismatch)
	})

	t.Run("rename refuses the old recorded checkout", func(t *testing.T) {
		oldRoot := historyRoot(t)
		newRoot := filepath.Join(filepath.Dir(oldRoot), filepath.Base(oldRoot)+"-renamed")
		if err := os.Rename(oldRoot, newRoot); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Rename(newRoot, oldRoot) })
		if resolved, err := filepath.EvalSymlinks(newRoot); err == nil {
			newRoot = resolved
		}
		clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		h := &History{Dir: t.TempDir(), Now: func() time.Time { return clock }}
		home := t.TempDir()
		writeHistorySession(t, home, newRoot, "sess-1", oldRoot)
		err := h.Retain(historyScope(newRoot, "item-1", 1, 'a'), home, newRoot, "sess-1")
		wantHistoryCode(t, err, CodeIdentityMismatch)
	})

	t.Run("missing file is never a previous session", func(t *testing.T) {
		root := historyRoot(t)
		clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		h := &History{Dir: t.TempDir(), Now: func() time.Time { return clock }}
		home := t.TempDir()
		scope := historyScope(root, "item-1", 1, 'a')
		writeHistorySession(t, home, root, "sess-1", root)
		if err := h.Retain(scope, home, root, "sess-1"); err != nil {
			t.Fatalf("retain: %v", err)
		}
		dir, _, err := h.scopeDir(scope)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(dir, "sess-1.jsonl")); err != nil {
			t.Fatal(err)
		}
		got, err := h.Restore(scope, t.TempDir(), root, "sess-new")
		if err != nil || got.SessionID != "" {
			t.Fatalf("restore after missing file = %+v, %v, want no session", got, err)
		}
	})

	t.Run("incompatible profile is never compared", func(t *testing.T) {
		root := historyRoot(t)
		clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		h := &History{Dir: t.TempDir(), Now: func() time.Time { return clock }}
		home := t.TempDir()
		writeHistorySession(t, home, root, "sess-1", root)
		if err := h.Retain(historyScope(root, "item-1", 1, 'a'), home, root, "sess-1"); err != nil {
			t.Fatalf("retain: %v", err)
		}
		got, err := h.Restore(historyScope(root, "item-1", 1, 'b'), t.TempDir(), root, "sess-new")
		if err != nil || got.SessionID != "" {
			t.Fatalf("incompatible profile restore = %+v, %v, want no session", got, err)
		}
		// A different item or approval is also another scope.
		if got, err := h.Restore(historyScope(root, "item-2", 1, 'a'), t.TempDir(), root, "sess-new"); err != nil || got.SessionID != "" {
			t.Fatalf("different item restore = %+v, %v, want no session", got, err)
		}
		if got, err := h.Restore(historyScope(root, "item-1", 2, 'a'), t.TempDir(), root, "sess-new"); err != nil || got.SessionID != "" {
			t.Fatalf("different approval restore = %+v, %v, want no session", got, err)
		}
	})

	t.Run("interrupted writes are swept on use", func(t *testing.T) {
		root := historyRoot(t)
		clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		h := &History{Dir: t.TempDir(), Now: func() time.Time { return clock }}
		home := t.TempDir()
		scope := historyScope(root, "item-1", 1, 'a')
		writeHistorySession(t, home, root, "sess-1", root)
		if err := h.Retain(scope, home, root, "sess-1"); err != nil {
			t.Fatalf("retain: %v", err)
		}
		dir, _, err := h.scopeDir(scope)
		if err != nil {
			t.Fatal(err)
		}
		partial := filepath.Join(dir, historyTempPrefix+"interrupted")
		if err := os.WriteFile(partial, []byte("{\"type\":\"session_start\""), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := h.Restore(scope, t.TempDir(), root, "sess-new")
		if err != nil || got.SessionID != "sess-1" {
			t.Fatalf("restore beside an interrupted write = %+v, %v", got, err)
		}
		if _, err := os.Stat(partial); !os.IsNotExist(err) {
			t.Fatalf("interrupted write survived the sweep: %v", err)
		}
	})

	t.Run("symlink escape is refused", func(t *testing.T) {
		root := historyRoot(t)
		clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		h := &History{Dir: t.TempDir(), Now: func() time.Time { return clock }}
		home := t.TempDir()
		outside := filepath.Join(t.TempDir(), "outside.jsonl")
		secret := fmt.Sprintf("{\"type\":\"session_start\",\"sessionId\":\"sess-evil\",\"cwd\":%q}\n", root)
		if err := os.WriteFile(outside, []byte(secret), 0o600); err != nil {
			t.Fatal(err)
		}
		// A symlinked source session file is never read as a session.
		dir := filepath.Join(home, historySessionsDir, encodeHistoryRepoPath(root))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(dir, "sess-evil.jsonl")); err != nil {
			t.Skipf("symlinks unsupported: %v", err)
		}
		scope := historyScope(root, "item-1", 1, 'a')
		err := h.Retain(scope, home, root, "sess-evil")
		wantHistoryCode(t, err, CodeUnsafePath)

		// A symlink left in the retained history is refused on restore and
		// never followed.
		writeHistorySession(t, home, root, "sess-1", root)
		if err := h.Retain(scope, home, root, "sess-1"); err != nil {
			t.Fatalf("retain: %v", err)
		}
		scopeDir, _, err := h.scopeDir(scope)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(scopeDir, "sess-link.jsonl")); err != nil {
			t.Fatal(err)
		}
		_, err = h.Restore(scope, t.TempDir(), root, "sess-new")
		wantHistoryCode(t, err, CodeUnsafePath)
	})

	t.Run("oversized artifact is refused", func(t *testing.T) {
		root := historyRoot(t)
		clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		h := &History{Dir: t.TempDir(), Now: func() time.Time { return clock }}
		home := t.TempDir()
		scope := historyScope(root, "item-1", 1, 'a')
		source := writeHistorySession(t, home, root, "sess-big", root)
		f, err := os.OpenFile(source, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Truncate(historyMaxBytes + 1); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
		err = h.Retain(scope, home, root, "sess-big")
		wantHistoryCode(t, err, CodeOutputLimit)

		// A retained artifact grown past the bound is refused on restore too.
		writeHistorySession(t, home, root, "sess-1", root)
		if err := h.Retain(scope, home, root, "sess-1"); err != nil {
			t.Fatalf("retain: %v", err)
		}
		dir, _, err := h.scopeDir(scope)
		if err != nil {
			t.Fatal(err)
		}
		big := filepath.Join(dir, "sess-huge.jsonl")
		if err := os.WriteFile(big, []byte(secretLine(root, "sess-huge")), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(big, historyMaxBytes+1); err != nil {
			t.Fatal(err)
		}
		_, err = h.Restore(scope, t.TempDir(), root, "sess-new")
		wantHistoryCode(t, err, CodeOutputLimit)
	})

	t.Run("expiry sweeps the session on use", func(t *testing.T) {
		root := historyRoot(t)
		clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		h := &History{Dir: t.TempDir(), Now: func() time.Time { return clock }}
		home := t.TempDir()
		scope := historyScope(root, "item-1", 1, 'a')
		writeHistorySession(t, home, root, "sess-1", root)
		if err := h.Retain(scope, home, root, "sess-1"); err != nil {
			t.Fatalf("retain: %v", err)
		}
		dir, _, err := h.scopeDir(scope)
		if err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(historyTTL + time.Minute)
		got, err := h.Restore(scope, t.TempDir(), root, "sess-new")
		if err != nil || got.SessionID != "" {
			t.Fatalf("expired restore = %+v, %v, want no session", got, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "sess-1.jsonl")); !os.IsNotExist(err) {
			t.Fatalf("expired session survived the sweep: %v", err)
		}
	})

	t.Run("a bad retained artifact never blocks new retention", func(t *testing.T) {
		root := historyRoot(t)
		clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		h := &History{Dir: t.TempDir(), Now: func() time.Time { return clock }}
		home := t.TempDir()
		scope := historyScope(root, "item-1", 1, 'a')
		writeHistorySession(t, home, root, "sess-1", root)
		if err := h.Retain(scope, home, root, "sess-1"); err != nil {
			t.Fatalf("retain: %v", err)
		}
		dir, _, err := h.scopeDir(scope)
		if err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(t.TempDir(), "outside.jsonl")
		if err := os.WriteFile(outside, []byte(secretLine(root, "sess-link")), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(dir, "sess-link.jsonl")); err != nil {
			t.Skipf("symlinks unsupported: %v", err)
		}
		big := filepath.Join(dir, "sess-huge.jsonl")
		if err := os.WriteFile(big, []byte(secretLine(root, "sess-huge")), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(big, historyMaxBytes+1); err != nil {
			t.Fatal(err)
		}
		clock = clock.Add(time.Minute)
		writeHistorySession(t, home, root, "sess-2", root)
		if err := h.Retain(scope, home, root, "sess-2"); err != nil {
			t.Fatalf("retain beside a bad artifact: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(dir, "sess-link.jsonl")); !os.IsNotExist(err) {
			t.Fatalf("symlinked retained artifact survived retention: %v", err)
		}
		if _, err := os.Lstat(big); !os.IsNotExist(err) {
			t.Fatalf("oversized retained artifact survived retention: %v", err)
		}
		got, err := h.Restore(scope, t.TempDir(), root, "sess-new")
		if err != nil || got.SessionID != "sess-2" {
			t.Fatalf("restore after retention = %+v, %v, want sess-2", got, err)
		}
	})

	t.Run("keeps only the last two sessions", func(t *testing.T) {
		root := historyRoot(t)
		clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		h := &History{Dir: t.TempDir(), Now: func() time.Time { return clock }}
		home := t.TempDir()
		scope := historyScope(root, "item-1", 1, 'a')
		for _, id := range []string{"sess-1", "sess-2", "sess-3"} {
			clock = clock.Add(time.Minute)
			writeHistorySession(t, home, root, id, root)
			if err := h.Retain(scope, home, root, id); err != nil {
				t.Fatalf("retain %s: %v", id, err)
			}
		}
		dir, _, err := h.scopeDir(scope)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "sess-1.jsonl")); !os.IsNotExist(err) {
			t.Fatalf("oldest session survived the last-two limit: %v", err)
		}
		got, err := h.Restore(scope, t.TempDir(), root, "sess-new")
		if err != nil || got.SessionID != "sess-3" {
			t.Fatalf("restore = %+v, %v, want the newest retained session", got, err)
		}
	})

	t.Run("comparison decoder bounds categories and keeps both identities", func(t *testing.T) {
		after := Result{
			State: StateComplete,
			Coverage: Coverage{
				Selected: 1, Completed: 1, CompletedPaths: []string{"a.go"},
			},
		}
		raw, err := json.Marshal(map[string]any{
			"before":       map[string]any{"session_id": "run-1"},
			"after":        map[string]any{"session_id": "run-2"},
			"new":          []any{map[string]any{"path": "a.go", "content": "new", "severity": "high", "start_line": 1}},
			"persisting":   []any{map[string]any{"path": "a.go", "content": "persists", "severity": "medium", "start_line": 2, "end_line": 3}},
			"resolved":     []any{map[string]any{"path": "a.go", "content": "fixed", "severity": "low"}},
			"not_reviewed": []any{map[string]any{"path": "b.go", "content": "unseen", "severity": "low"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		cmp := DecodeComparison(raw, "run-1", "run-2", after, "sk-test-secret")
		if cmp == nil || cmp.State != "available" || cmp.BeforeSessionID != "run-1" || cmp.AfterSessionID != "run-2" {
			t.Fatalf("comparison = %+v", cmp)
		}
		if len(cmp.New) != 1 || len(cmp.Persisting) != 1 || len(cmp.Resolved) != 1 || len(cmp.NotReviewed) != 1 {
			t.Fatalf("buckets = %+v", cmp)
		}

		// A partial after run never proves resolution: resolved findings are
		// reported unreviewed instead.
		partial := after
		partial.State = StatePartial
		partial.Coverage = Coverage{Selected: 2, Completed: 1, Failed: 1, CompletedPaths: []string{"a.go"}}
		cmp = DecodeComparison(raw, "run-1", "run-2", partial, "")
		if cmp == nil || cmp.State != "available" || len(cmp.Resolved) != 0 || len(cmp.NotReviewed) != 2 {
			t.Fatalf("partial comparison = %+v, want the resolved finding unreviewed", cmp)
		}

		// Comparison ids that name other runs are invalid: unavailable.
		bad := DecodeComparison(raw, "run-other", "run-2", after, "")
		if bad == nil || bad.State != "unavailable" || bad.ReasonCode != "identity_mismatch" {
			t.Fatalf("invalid comparison ids = %+v", bad)
		}
	})
}

func secretLine(root, sessionID string) string {
	data, _ := json.Marshal(map[string]any{"type": "session_start", "sessionId": sessionID, "cwd": root})
	return string(data) + "\n"
}

func TestHistoryUnavailableOnUnsafeScope(t *testing.T) {
	root := historyRoot(t)
	h := &History{Dir: t.TempDir()}
	_, err := h.Restore(HistoryScope{Project: root, Item: "", Approval: 1, Digest: historyDigest('a')}, t.TempDir(), root, "sess-new")
	wantHistoryCode(t, err, CodeInvalidRequest)
}
