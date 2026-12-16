package bridge

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// auditDir is the directory an AuditLog over stateDir writes to.
func auditDir(stateDir string) string { return filepath.Join(stateDir, "audit") }

// readAuditFile returns the raw lines of the active month file.
func readAuditFile(t *testing.T, stateDir string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(auditDir(stateDir), currentAuditName(time.Now())))
	if err != nil {
		t.Fatalf("read audit file: %v", err)
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}

func TestAuditRecordSurvivesARestart(t *testing.T) {
	state := t.TempDir()
	log := NewAuditLog(state)
	lanes := "16"
	want := AuditRecord{
		Actor:     Actor{Kind: ActorPerson, Name: "alice"},
		Surface:   AuditSurfaceWeb,
		Method:    "POST",
		Route:     "POST /api/factory/items/{id}/commands",
		IDs:       map[string]string{"id": "w-1"},
		Item:      "w-1",
		Kind:      "approve",
		Status:    200,
		RequestID: "req-1",
		Summary:   "approved",
		Changes: []AuditChange{
			{Field: "lanes", Value: &lanes},
			{Field: "intake"},
		},
	}
	if err := log.AppendRecord(want); err != nil {
		t.Fatalf("append: %v", err)
	}

	// The file is the one D4 names, at the mode it names, and the record is
	// one JSON object on one line.
	path := filepath.Join(auditDir(state), currentAuditName(time.Now()))
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("audit file mode = %o, want 600", mode)
	}
	lines := readAuditFile(t, state)
	if len(lines) != 1 {
		t.Fatalf("wrote %d lines, want 1", len(lines))
	}
	if n := strings.Count(lines[0], "\n"); n != 0 {
		t.Fatalf("a record spans %d newlines, want one line each", n)
	}

	// A second process — a restarted daemon — reads it back through the same
	// path and finds the same record.
	restarted := NewAuditLog(state)
	records, next, err := restarted.Records(AuditQuery{})
	if err != nil {
		t.Fatalf("records: %v", err)
	}
	if next != "" {
		t.Fatalf("next cursor = %q, want none for one page", next)
	}
	if len(records) != 1 {
		t.Fatalf("read %d records, want 1", len(records))
	}
	got := records[0]
	if got.Actor != want.Actor || got.Surface != want.Surface || got.Route != want.Route {
		t.Fatalf("record = %+v, want actor %+v surface %q route %q", got, want.Actor, want.Surface, want.Route)
	}
	if got.IDs["id"] != "w-1" || got.Kind != "approve" || got.Status != 200 || got.RequestID != "req-1" {
		t.Fatalf("record = %+v, want the ids, kind, status and request id", got)
	}
	if got.Summary != want.Summary {
		t.Fatalf("summary = %q, want %q", got.Summary, want.Summary)
	}
	if len(got.Changes) != 2 || got.Changes[0].Field != "lanes" ||
		got.Changes[0].Value == nil || *got.Changes[0].Value != "16" ||
		got.Changes[1].Field != "intake" || got.Changes[1].Value != nil {
		t.Fatalf("changes = %+v, want lanes=16 and intake with no value", got.Changes)
	}
	if _, err := time.Parse(time.RFC3339Nano, got.TS); err != nil {
		t.Fatalf("ts %q is not RFC 3339 with nanoseconds: %v", got.TS, err)
	}
}

// TestAuditRecordWithoutSummaryOrChangesStillReads pins D1's compatibility
// clause: a record written before the summary and the changes existed has
// neither, and this reader accepts it.
func TestAuditRecordWithoutSummaryOrChangesStillReads(t *testing.T) {
	state := t.TempDir()
	log := NewAuditLog(state)
	legacy := `{"ts":"2026-12-01T00:00:00Z","actor":{"kind":"owner"},"surface":"socket","method":"POST","route":"POST /api/clients","status":201}` + "\n"
	if err := os.MkdirAll(auditDir(state), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(auditDir(state), currentAuditName(time.Now())),
		[]byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}

	records, _, err := log.Records(AuditQuery{})
	if err != nil {
		t.Fatalf("records: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("read %d records, want 1", len(records))
	}
	if records[0].Summary != "" || records[0].Changes != nil {
		t.Fatalf("legacy record = %+v, want no summary and no changes", records[0])
	}
	if records[0].Route != "POST /api/clients" || records[0].Status != 201 {
		t.Fatalf("legacy record = %+v, want the route and status it carried", records[0])
	}
}

func TestAuditRecordWritersNeverInterleave(t *testing.T) {
	state := t.TempDir()
	log := NewAuditLog(state)

	const writers, each = 8, 25
	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				rec := AuditRecord{
					Actor:   Actor{Kind: ActorOwner},
					Surface: AuditSurfaceSocket,
					Method:  "POST",
					Route:   fmt.Sprintf("POST /api/test/%d/%d", w, i),
					Status:  200,
				}
				if err := log.AppendRecord(rec); err != nil {
					t.Errorf("append: %v", err)
					return
				}
			}
		}(w)
	}
	wg.Wait()

	lines := readAuditFile(t, state)
	if len(lines) != writers*each {
		t.Fatalf("wrote %d lines, want %d", len(lines), writers*each)
	}
	for i, line := range lines {
		var rec AuditRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("line %d does not parse on its own: %v\n%s", i, err, line)
		}
		if rec.Route == "" || rec.Surface != AuditSurfaceSocket {
			t.Fatalf("line %d is a partial record: %+v", i, rec)
		}
	}
}

func TestAuditSweepKeepsWhatRetentionDoesNotName(t *testing.T) {
	state := t.TempDir()
	dir := auditDir(state)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name string, age time.Duration) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		when := time.Now().Add(-age)
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
		return path
	}
	old := write("2026-01.jsonl", 120*24*time.Hour)
	oldRolled := write("2026-01.jsonl.1", 120*24*time.Hour)
	recent := write("2026-08.jsonl", 40*24*time.Hour)
	fresh := write(currentAuditName(time.Now()), 0)
	// Not this log's: a directory, and a file that is not a month.
	keepDir := filepath.Join(dir, "keep")
	if err := os.MkdirAll(keepDir, 0o700); err != nil {
		t.Fatal(err)
	}
	keepReadme := filepath.Join(dir, "README.txt")
	if err := os.WriteFile(keepReadme, []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	log := NewAuditLog(state)
	log.SetRetention(90 * 24 * time.Hour)
	removed, err := log.Sweep(time.Now())
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if removed != 2 {
		t.Fatalf("removed %d files, want 2", removed)
	}
	for _, gone := range []string{old, oldRolled} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s survived the sweep", gone)
		}
	}
	for _, kept := range []string{recent, fresh, keepDir, keepReadme} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("%s was swept: %v", kept, err)
		}
	}

	// Zero days keeps everything: retention is the only removal, and an
	// operator who asks for none gets none.
	log.SetRetention(0)
	if removed, err := log.Sweep(time.Now()); err != nil || removed != 0 {
		t.Fatalf("sweep with no retention removed %d (%v), want 0", removed, err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("sweep without retention removed the active month: %v", err)
	}
}

func TestAuditWriteFailureIsReportedNotFatal(t *testing.T) {
	state := t.TempDir()
	// A regular file where the audit directory goes: nothing can be written,
	// which is the shape of a full or read-only disk as far as this log is
	// concerned.
	if err := os.WriteFile(auditDir(state), []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	log := NewAuditLog(state)
	err := log.AppendRecord(AuditRecord{Surface: AuditSurfaceWeb, Method: "POST", Route: "POST /api/x", Status: 200})
	if err == nil {
		t.Fatal("append into an unwritable directory reported no error")
	}
	at, detail, ok := log.Failure()
	if !ok {
		t.Fatal("no failure reported")
	}
	if at.IsZero() || !strings.Contains(detail, "audit") {
		t.Fatalf("failure = %v %q, want a time and the audit path", at, detail)
	}
	// The record is not in the log, and reading it is empty rather than wrong.
	records, _, rerr := log.Records(AuditQuery{})
	if rerr != nil {
		t.Fatalf("records on a broken log: %v", rerr)
	}
	if len(records) != 0 {
		t.Fatalf("read %d records from a log nothing could be written to", len(records))
	}
}
