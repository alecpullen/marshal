package bridge

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func blobFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestBlobPutGetRoundTrip(t *testing.T) {
	b := factoryBlobs{dir: filepath.Join(t.TempDir(), "blobs")}
	text := strings.Repeat("log line\n", 1000)
	ref, err := b.put(text)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ref, "sha256:") || len(ref) != len("sha256:")+64 {
		t.Fatalf("ref = %q, want a sha256 ref", ref)
	}
	got, ok := b.get(ref)
	if !ok || got != text {
		t.Fatalf("get(%q) = %d bytes, %v; want the %d bytes put", ref, len(got), ok, len(text))
	}
	info, err := os.Stat(filepath.Join(b.dir, strings.TrimPrefix(ref, "sha256:")+".log"))
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("blob mode = %o, want 600", mode)
	}
}

func TestBlobPutIdempotent(t *testing.T) {
	b := factoryBlobs{dir: filepath.Join(t.TempDir(), "blobs")}
	text := "the same log\n"
	first, err := b.put(text)
	if err != nil {
		t.Fatal(err)
	}
	second, err := b.put(text)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("put returned %q then %q for the same text", first, second)
	}
	if names := blobFiles(t, b.dir); len(names) != 1 {
		t.Fatalf("blobs = %v, want one file", names)
	}
}

func TestBlobGetRejectsCorrupt(t *testing.T) {
	b := factoryBlobs{dir: filepath.Join(t.TempDir(), "blobs")}
	text := "the original log\n"
	ref, err := b.put(text)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "sha256:", "sha256:zz", "../" + strings.TrimPrefix(ref, "sha256:"), ref + "0"} {
		if _, ok := b.get(bad); ok {
			t.Fatalf("get(%q) found a blob", bad)
		}
	}
	if _, ok := b.get("sha256:" + strings.Repeat("a", 64)); ok {
		t.Fatal("get found a missing blob")
	}
	path := filepath.Join(b.dir, strings.TrimPrefix(ref, "sha256:")+".log")
	if err := os.WriteFile(path, []byte("tampered\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.get(ref); ok {
		t.Fatal("get accepted a blob whose contents no longer match its ref")
	}
}

func TestBlobGCKeepsReferencedAndYoung(t *testing.T) {
	b := factoryBlobs{dir: filepath.Join(t.TempDir(), "blobs")}
	referenced, err := b.put("referenced log\n")
	if err != nil {
		t.Fatal(err)
	}
	old, err := b.put("old log\n")
	if err != nil {
		t.Fatal(err)
	}
	young, err := b.put("young log\n")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	oldTime := now.Add(-2 * factoryBlobGCMinAge)
	blobPath := func(ref string) string {
		return filepath.Join(b.dir, strings.TrimPrefix(ref, "sha256:")+".log")
	}
	for _, ref := range []string{referenced, old} {
		if err := os.Chtimes(blobPath(ref), oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}
	oldTmp := filepath.Join(b.dir, ".tmp-old")
	youngTmp := filepath.Join(b.dir, ".tmp-young")
	for _, tmp := range []string{oldTmp, youngTmp} {
		if err := os.WriteFile(tmp, []byte("partial"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(oldTmp, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(b.dir, "notes.txt")
	if err := os.WriteFile(other, []byte("not a blob"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(other, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	removed, err := b.gc(map[string]bool{referenced: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Fatalf("gc removed %d files, want 2 (the old unreferenced blob and the old temporary)", removed)
	}
	if _, ok := b.get(referenced); !ok {
		t.Fatal("gc removed a referenced blob")
	}
	if _, ok := b.get(young); !ok {
		t.Fatal("gc removed a young blob")
	}
	for _, gone := range []string{blobPath(old), oldTmp} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("gc kept %s", filepath.Base(gone))
		}
	}
	for _, kept := range []string{youngTmp, other} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("gc removed %s: %v", filepath.Base(kept), err)
		}
	}
}

func TestAppendExternalizesLongLogs(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	a, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	full := "LOG-START " + strings.Repeat("x", 100<<10) + " LOG-END\n"
	b, err := s.Update(a.ID, "ci", a.Version, json.RawMessage(`{"kind":"ci"}`), func(i *FactoryItem) error {
		i.Rounds = failedCheckRound(full)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	check := b.Rounds[0].CI.Checks[0]
	if len(check.LogTail) > factoryLogExcerpt {
		t.Fatalf("stored log tail is %d bytes, want at most %d", len(check.LogTail), factoryLogExcerpt)
	}
	if check.LogRef == "" {
		t.Fatal("a long log was stored inline with no ref")
	}
	if got := s.CheckLog(check); got != full {
		t.Fatalf("CheckLog = %d bytes, want the %d byte log", len(got), len(full))
	}
	blob := filepath.Join(s.blobs.dir, strings.TrimPrefix(check.LogRef, "sha256:")+".log")
	if info, err := os.Stat(blob); err != nil || info.Size() != int64(len(full)) {
		t.Fatalf("blob: %v %v, want %d bytes", info, err, len(full))
	}
	records := compactJournalPayloads(t, dir)
	if len(records) == 0 {
		t.Fatal("no journal records")
	}
	last := records[len(records)-1].Item.Rounds[0].CI.Checks[0]
	if last.LogRef != check.LogRef || len(last.LogTail) > factoryLogExcerpt {
		t.Fatalf("the journalled check = %d bytes excerpt, ref %q; want the small item", len(last.LogTail), last.LogRef)
	}
}

func TestStoredCheckNamesItsFailure(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	a, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	log.WriteString("2026-12-25T00:00:00Z --- FAIL: TestNamesTheFailure (0.00s)\n")
	log.WriteString("2026-12-25T00:00:00Z     x_test.go:8: got 1, want 2\n")
	for i := 0; i < 2000; i++ {
		fmt.Fprintf(&log, "2026-12-25T00:00:00Z ok  \texample.com/pkg%04d\t0.002s\n", i)
	}
	full := log.String()
	if len(full) < 20<<10 {
		t.Fatalf("fixture is %d bytes, want over 20 KB", len(full))
	}
	b, err := s.Update(a.ID, "ci", a.Version, json.RawMessage(`{"kind":"ci"}`), func(i *FactoryItem) error {
		i.Rounds = failedCheckRound(full)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	check := b.Rounds[0].CI.Checks[0]
	if !strings.Contains(check.LogTail, "--- FAIL: TestNamesTheFailure") {
		t.Fatalf("stored excerpt lacks the failure:\n%s", check.LogTail)
	}
	if len(check.LogTail) > factoryLogExcerpt {
		t.Fatalf("stored excerpt is %d bytes, want at most %d", len(check.LogTail), factoryLogExcerpt)
	}
	if check.LogRef == "" {
		t.Fatal("the long log was stored inline with no ref")
	}
	if got := s.CheckLog(check); got != full {
		t.Fatalf("CheckLog = %d bytes, want the whole %d byte log", len(got), len(full))
	}
}

func TestShortLogStaysInline(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	a, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	log := "short failure log\n"
	b, err := s.Update(a.ID, "ci", a.Version, json.RawMessage(`{"kind":"ci"}`), func(i *FactoryItem) error {
		i.Rounds = failedCheckRound(log)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	check := b.Rounds[0].CI.Checks[0]
	if check.LogRef != "" {
		t.Fatalf("a short log was externalized with ref %q", check.LogRef)
	}
	if check.LogTail != log {
		t.Fatalf("stored log tail = %q, want %q", check.LogTail, log)
	}
	if got := s.CheckLog(check); got != log {
		t.Fatalf("CheckLog = %q, want %q", got, log)
	}
	if names := blobFiles(t, s.blobs.dir); len(names) != 0 {
		t.Fatalf("a short log wrote blobs %v", names)
	}
}

func TestReplayExternalizesOldRecords(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	a, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	log := "OLD-START " + strings.Repeat("x", 200<<10) + " OLD-END\n"
	over := a
	over.Version++
	over.Rounds = failedCheckRound(log)
	line, err := factoryEncodeRecord(factoryPayload{Format: factoryFormatOrdinary, Sequence: 2, RequestID: "old-record", ItemID: over.ID, CommandHash: "hash", Item: over})
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "journal.jsonl"), os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(line); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = OpenFactoryStore(dir)
	if err != nil {
		t.Fatalf("reopening with an inline long log: %v", err)
	}
	defer s.Close()
	got, err := s.Get(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	check := got.Rounds[0].CI.Checks[0]
	if check.LogRef == "" || len(check.LogTail) > factoryLogExcerpt {
		t.Fatalf("replayed check = %d bytes excerpt, ref %q; want a small item and a ref", len(check.LogTail), check.LogRef)
	}
	if text := s.CheckLog(check); text != log {
		t.Fatalf("CheckLog after replay = %d bytes, want the %d byte log", len(text), len(log))
	}
	raw, err := os.ReadFile(filepath.Join(dir, "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "OLD-START") {
		t.Fatal("replay rewrote the journal, want it left as written")
	}
}

func TestBlobWriteFailureKeepsInline(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := os.MkdirAll(s.blobs.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(s.blobs.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(s.blobs.dir, 0o700) })
	now := time.Now().UTC()
	a, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	log := "INLINE " + strings.Repeat("x", 100<<10)
	b, err := s.Update(a.ID, "ci", a.Version, json.RawMessage(`{"kind":"ci"}`), func(i *FactoryItem) error {
		i.Rounds = failedCheckRound(log)
		return nil
	}, now)
	if err != nil {
		t.Fatalf("a blob write failure failed the append: %v", err)
	}
	check := b.Rounds[0].CI.Checks[0]
	if check.LogRef != "" || check.LogTail != log {
		t.Fatalf("after a blob write failure: ref %q, %d bytes; want the log inline", check.LogRef, len(check.LogTail))
	}
	got, err := s.Get(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Rounds[0].CI.Checks[0].LogTail != log {
		t.Fatal("the stored item lost the inline log")
	}
}

func TestPromptAfterCIFailureHasFullLog(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	a, err := s.Create(factoryReq(), now)
	if err != nil {
		t.Fatal(err)
	}
	full := "LOG-START " + strings.Repeat("x", 100<<10) + " LOG-END\n"
	if _, err := s.Update(a.ID, "ci", a.Version, json.RawMessage(`{"kind":"ci"}`), func(i *FactoryItem) error {
		i.Approvals = append(i.Approvals, FactoryApproval{Revision: 1, Plan: i.Draft.Plan, Spec: i.Draft.Spec, PlanHash: FactoryPlanHash(i.Draft.Plan, i.Draft.Spec), Config: i.Draft.Config, ApprovedAt: now})
		i.State = "repairing"
		i.Rounds = failedCheckRound(full)
		return nil
	}, now); err != nil {
		t.Fatal(err)
	}
	item, err := s.Get(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if check := item.Rounds[0].CI.Checks[0]; strings.Contains(check.LogTail, "LOG-START") {
		t.Fatal("the stored check still holds the start of the log")
	}
	item = s.HydrateCheckLogs(item)
	e := factoryNext(&item, "implement", "implementer", 2, now)
	prompt, err := BuildFactoryPrompt(item, *e)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "LOG-START") {
		t.Fatalf("the repair prompt lacks the start of the full log:\n%s", prompt)
	}
}

func TestPRBodyNotesExcerpt(t *testing.T) {
	round := FactoryRound{Number: 1, HeadSHA: "head", CI: &FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{{
		Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, SHA: "head", Status: "completed", Conclusion: "failure",
		URL: "https://ci.example/checks/7", LogTail: "the excerpt\n", LogRef: "sha256:" + strings.Repeat("a", 64),
	}}}}
	body := factoryCIBody(round)
	if !strings.Contains(body, "the excerpt") {
		t.Fatalf("the body lacks the excerpt:\n%s", body)
	}
	if !strings.Contains(body, "(the failing part of the log; the full log is at the check's link)") {
		t.Fatalf("the body does not say the excerpt is the failing part:\n%s", body)
	}
	round.CI.Checks[0].LogRef = ""
	if body := factoryCIBody(round); strings.Contains(body, "the failing part of the log") {
		t.Fatalf("the body noted an excerpt with no ref:\n%s", body)
	}
}

func TestCompactCollectsUnreferencedBlobs(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now().UTC()
	keptItem, err := s.Create(factoryReqNamed("kept", "kept"), now)
	if err != nil {
		t.Fatal(err)
	}
	keptLog := "KEPT " + strings.Repeat("k", 8<<10)
	kept, err := s.Update(keptItem.ID, "ci-kept", keptItem.Version, json.RawMessage(`{"kind":"ci"}`), func(i *FactoryItem) error {
		i.Rounds = failedCheckRound(keptLog)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	droppedItem, err := s.Create(factoryReqNamed("dropped", "dropped"), now)
	if err != nil {
		t.Fatal(err)
	}
	droppedLog := "DROPPED " + strings.Repeat("d", 8<<10)
	dropped, err := s.Update(droppedItem.ID, "ci-dropped", droppedItem.Version, json.RawMessage(`{"kind":"ci"}`), func(i *FactoryItem) error {
		i.Rounds = failedCheckRound(droppedLog)
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	keptRef := kept.Rounds[0].CI.Checks[0].LogRef
	droppedRef := dropped.Rounds[0].CI.Checks[0].LogRef
	if keptRef == "" || droppedRef == "" {
		t.Fatal("the long logs were not externalized")
	}
	if _, err := s.Update(droppedItem.ID, "clear-dropped", dropped.Version, json.RawMessage(`{"kind":"clear"}`), func(i *FactoryItem) error {
		i.Rounds = nil
		return nil
	}, now); err != nil {
		t.Fatal(err)
	}
	old := now.Add(-2 * factoryBlobGCMinAge)
	for _, ref := range []string{keptRef, droppedRef} {
		p := filepath.Join(s.blobs.dir, strings.TrimPrefix(ref, "sha256:")+".log")
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.compact(); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.blobs.get(droppedRef); ok {
		t.Fatal("compaction kept an unreferenced blob older than the minimum age")
	}
	if _, ok := s.blobs.get(keptRef); !ok {
		t.Fatal("compaction removed a referenced blob")
	}
}
