package postmortem

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"marshal/internal/db"
)

// frictionTestDB opens and migrates a project database for a temp root and
// registers that root as a project, returning the database and its project id.
func frictionTestDB(t *testing.T, root string) (*db.DB, int64) {
	t.Helper()
	path := db.Path(root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll db dir: %v", err)
	}
	database, err := db.Open(path)
	if err != nil {
		t.Fatalf("Open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.Migrate(); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	projectID, err := database.GetOrCreateProject(root, filepath.Base(root))
	if err != nil {
		t.Fatalf("GetOrCreateProject: %v", err)
	}
	return database, projectID
}

func frictionTestRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("EvalSymlinks: %v", err)
	}
	return root
}

// frictionReportBytes builds a raw report body so a test can control each
// section independently, including malformed or absent ones. An empty raw
// section omits that key entirely.
func rawFrictionReport(id, projectRoot string, started, ended time.Time, extraction bool, parseRaw, truncatedRaw string) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, `{"schema_version":%d,`, SchemaVersion)
	fmt.Fprintf(&b, `"session":{"id":%q,"project":"proj","project_root":%q,"started_at":%q,"ended_at":%q,"turns":1,"models_used":[]},`,
		id, projectRoot, started.UTC().Format(time.RFC3339), ended.UTC().Format(time.RFC3339))
	if parseRaw != "" {
		fmt.Fprintf(&b, `"parse_issues":%s,`, parseRaw)
	}
	if truncatedRaw != "" {
		fmt.Fprintf(&b, `"truncated_calls":%s,`, truncatedRaw)
	}
	fmt.Fprintf(&b, `"coverage":{"extraction_pass":%t,"agent_pass":false,"agent_pass_reason":"not_run"}}`, extraction)
	return []byte(b.String())
}

func writeFrictionReport(t *testing.T, home, root, sessionID string, body []byte) string {
	t.Helper()
	dir := Dir(home, ProjectSlug(root))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll report dir: %v", err)
	}
	path := filepath.Join(dir, SessionSlug(sessionID)+".json")
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatalf("WriteFile report: %v", err)
	}
	return path
}

func createFrictionSession(t *testing.T, database *db.DB, projectID int64, id string, started time.Time) {
	t.Helper()
	if err := database.CreateSession(id, projectID, "", started); err != nil {
		t.Fatalf("CreateSession %s: %v", id, err)
	}
}

func bucketBySignal(t *testing.T, review FrictionReview, signal FrictionSignal) FrictionBucket {
	t.Helper()
	for _, b := range review.Buckets {
		if b.Signal == signal {
			return b
		}
	}
	t.Fatalf("review has no %s bucket: %+v", signal, review.Buckets)
	return FrictionBucket{}
}

func TestFrictionReviewUsesFixedSampleAndPerSignalCoverage(t *testing.T) {
	setConfigDir(t)
	home := t.TempDir()
	root := frictionTestRoot(t)
	database, projectID := frictionTestDB(t, root)
	otherRoot := frictionTestRoot(t)

	base := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	ended := base.Add(time.Hour)
	// Newest first in the sample, chosen by start time (no messages exist).
	createFrictionSession(t, database, projectID, "s1", base.Add(6*time.Minute))
	createFrictionSession(t, database, projectID, "s2", base.Add(5*time.Minute))
	createFrictionSession(t, database, projectID, "s3", base.Add(4*time.Minute))
	createFrictionSession(t, database, projectID, "s4", base.Add(3*time.Minute))
	createFrictionSession(t, database, projectID, "s5", base.Add(2*time.Minute))
	createFrictionSession(t, database, projectID, "s6", base.Add(1*time.Minute))

	// s1: both sections usable; parse has a positive entry, truncated is a
	// valid empty array (usable coverage, no occurrences).
	writeFrictionReport(t, home, root, "s1", rawFrictionReport("s1", root, base.Add(6*time.Minute), ended, true,
		`[{"kind":"parse_failure","detail":"raw detail","count":3}]`,
		`[]`))
	// s2: parse is a valid empty array, truncated has a positive length entry.
	writeFrictionReport(t, home, root, "s2", rawFrictionReport("s2", root, base.Add(5*time.Minute), ended, true,
		`[]`,
		`[{"tool":"shell.run","finish_reason":"length","count":2}]`))
	// s3: parse section malformed (wrong type), truncated still usable.
	writeFrictionReport(t, home, root, "s3", rawFrictionReport("s3", root, base.Add(4*time.Minute), ended, true,
		`"not-an-array"`,
		`[{"tool":"file.write","finish_reason":"max_tokens","count":1}]`))
	// s4: wrong stored project root with the same full session id.
	writeFrictionReport(t, home, root, "s4", rawFrictionReport("s4", otherRoot, base.Add(3*time.Minute), ended, true,
		`[{"kind":"parse_failure","detail":"x","count":9}]`,
		`[{"tool":"shell.run","finish_reason":"length","count":9}]`))
	// s5: extraction did not run, so the report is not usable evidence.
	writeFrictionReport(t, home, root, "s5", rawFrictionReport("s5", root, base.Add(2*time.Minute), ended, false,
		`[{"kind":"parse_failure","detail":"x","count":4}]`,
		`[{"tool":"shell.run","finish_reason":"length","count":4}]`))
	// s6 has no report at all.

	now := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
	review, err := ReviewFriction(context.Background(), database, home, root, now)
	if err != nil {
		t.Fatalf("ReviewFriction: %v", err)
	}
	if review.ReviewedAt != "2026-02-01T12:00:00Z" {
		t.Errorf("reviewedAt = %q, want UTC RFC3339", review.ReviewedAt)
	}
	if review.Sampled != 6 {
		t.Errorf("sampled = %d, want 6", review.Sampled)
	}

	parse := bucketBySignal(t, review, FrictionParseFailure)
	// Covered: s1 and s2 (valid sections). s3 malformed, s4 wrong root, s5 no
	// extraction, s6 missing.
	if parse.Covered != 2 || parse.Affected != 1 || parse.Occurrences != 3 {
		t.Errorf("parse bucket = %+v, want covered 2, affected 1, occurrences 3", parse)
	}
	if len(parse.Examples) != 0 {
		t.Errorf("parse examples = %+v, want none for a nonrecurring signal", parse.Examples)
	}

	output := bucketBySignal(t, review, FrictionOutputLimit)
	// Covered: s1 (empty), s2, s3. Affected: s2, s3.
	if output.Covered != 3 || output.Affected != 2 || output.Occurrences != 3 {
		t.Errorf("output bucket = %+v, want covered 3, affected 2, occurrences 3", output)
	}
	if len(output.Examples) != 2 {
		t.Fatalf("output examples = %+v, want 2", output.Examples)
	}
	if output.Examples[0].SessionID != "s2" || output.Examples[1].SessionID != "s3" {
		t.Errorf("example session order = %s, %s, want s2, s3", output.Examples[0].SessionID, output.Examples[1].SessionID)
	}
	if output.Examples[0].Index != 0 || output.Examples[1].Index != 0 {
		t.Errorf("example indexes = %d, %d, want 0, 0", output.Examples[0].Index, output.Examples[1].Index)
	}

	// A nil database yields a zero-sample review with both buckets initialized.
	empty, err := ReviewFriction(context.Background(), nil, home, root, now)
	if err != nil {
		t.Fatalf("ReviewFriction(nil db): %v", err)
	}
	if empty.Sampled != 0 || len(empty.Buckets) != 2 {
		t.Errorf("nil db review = %+v, want zero sample and two buckets", empty)
	}
}

func TestFrictionReview31stSessionIsNotCounted(t *testing.T) {
	setConfigDir(t)
	home := t.TempDir()
	root := frictionTestRoot(t)
	database, projectID := frictionTestDB(t, root)

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ended := base.Add(time.Hour)
	// 31 sessions newest-first: session ids s31..s01 with started times
	// descending, so s01 is the oldest (the 31st). Each has one parse failure,
	// except the oldest which has 100 and must not be counted.
	for i := 31; i >= 1; i-- {
		id := fmt.Sprintf("s%02d", i)
		started := base.Add(time.Duration(i) * time.Minute)
		createFrictionSession(t, database, projectID, id, started)
		count := 1
		if i == 1 {
			count = 100
		}
		writeFrictionReport(t, home, root, id, rawFrictionReport(id, root, started, ended, true,
			fmt.Sprintf(`[{"kind":"parse_failure","detail":"x","count":%d}]`, count), `[]`))
	}

	review, err := ReviewFriction(context.Background(), database, home, root, base.Add(24*time.Hour))
	if err != nil {
		t.Fatalf("ReviewFriction: %v", err)
	}
	if review.Sampled != FrictionSampleLimit {
		t.Fatalf("sampled = %d, want %d", review.Sampled, FrictionSampleLimit)
	}
	parse := bucketBySignal(t, review, FrictionParseFailure)
	if parse.Covered != FrictionSampleLimit || parse.Affected != FrictionSampleLimit {
		t.Errorf("parse bucket = %+v, want %d covered and affected", parse, FrictionSampleLimit)
	}
	if parse.Occurrences != FrictionSampleLimit {
		t.Errorf("occurrences = %d, want %d (the still-readable 31st session excluded)", parse.Occurrences, FrictionSampleLimit)
	}
	if len(parse.Examples) != frictionExampleLimit {
		t.Errorf("examples = %d, want %d", len(parse.Examples), frictionExampleLimit)
	}
}

func TestFrictionReviewRequiresDistinctSessionsAndCapsExamples(t *testing.T) {
	setConfigDir(t)
	home := t.TempDir()
	root := frictionTestRoot(t)
	database, projectID := frictionTestDB(t, root)

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ended := base.Add(time.Hour)

	// One session repeating a signal many times is not recurring.
	createFrictionSession(t, database, projectID, "solo", base.Add(time.Minute))
	writeFrictionReport(t, home, root, "solo", rawFrictionReport("solo", root, base.Add(time.Minute), ended, true,
		`[{"kind":"parse_failure","detail":"a","count":2},{"kind":"parse_failure","detail":"b","count":3}]`, `[]`))

	review, err := ReviewFriction(context.Background(), database, home, root, base.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("ReviewFriction: %v", err)
	}
	parse := bucketBySignal(t, review, FrictionParseFailure)
	if parse.Covered != 1 || parse.Affected != 1 || parse.Occurrences != 5 {
		t.Errorf("single-session bucket = %+v, want covered 1, affected 1, occurrences 5", parse)
	}
	if len(parse.Examples) != 0 {
		t.Errorf("single-session examples = %+v, want none", parse.Examples)
	}

	// Four distinct affected sessions: examples cap at three newest, and each
	// example cites the first qualifying entry in that report's array.
	for i := 4; i >= 1; i-- {
		id := fmt.Sprintf("m%d", i)
		started := base.Add(time.Duration(10+i) * time.Minute)
		createFrictionSession(t, database, projectID, id, started)
		writeFrictionReport(t, home, root, id, rawFrictionReport(id, root, started, ended, true,
			fmt.Sprintf(`[{"kind":"repair","detail":"r","count":1},{"kind":"parse_failure","detail":"x","count":%d},{"kind":"parse_failure","detail":"y","count":2}]`, i),
			`[]`))
	}
	review, err = ReviewFriction(context.Background(), database, home, root, base.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("ReviewFriction: %v", err)
	}
	parse = bucketBySignal(t, review, FrictionParseFailure)
	// solo + four = 5 covered; affected 5; occurrences 5 + (1+2)+(2+2)+(3+2)+(4+2) = 23.
	if parse.Covered != 5 || parse.Affected != 5 || parse.Occurrences != 23 {
		t.Errorf("multi-session bucket = %+v, want covered 5, affected 5, occurrences 23", parse)
	}
	if len(parse.Examples) != 3 {
		t.Fatalf("examples = %d, want 3", len(parse.Examples))
	}
	wantSessions := []string{"m4", "m3", "m2"}
	for i, want := range wantSessions {
		if parse.Examples[i].SessionID != want {
			t.Errorf("example %d session = %s, want %s", i, parse.Examples[i].SessionID, want)
		}
		if parse.Examples[i].Index != 1 {
			t.Errorf("example %d index = %d, want the first qualifying entry at 1", i, parse.Examples[i].Index)
		}
	}
	// Examples from the same report are not duplicated and the oldest affected
	// session is not among the capped examples.
	for _, e := range parse.Examples {
		if e.SessionID == "solo" || e.SessionID == "m1" {
			t.Errorf("unexpected example %+v", e)
		}
	}
}

func TestFrictionReportOwnerSurvivesSlugCollisions(t *testing.T) {
	setConfigDir(t)
	home := t.TempDir()
	baseDir := t.TempDir()
	// Two projects share the folder name "proj", so their report directories
	// collide (the slug is identical); ownership must still tell them apart.
	rootA := filepath.Join(baseDir, "one", "proj")
	rootB := filepath.Join(baseDir, "two", "proj")
	if err := os.MkdirAll(rootA, 0o755); err != nil {
		t.Fatalf("MkdirAll rootA: %v", err)
	}
	if err := os.MkdirAll(rootB, 0o755); err != nil {
		t.Fatalf("MkdirAll rootB: %v", err)
	}
	databaseA, projectA := frictionTestDB(t, rootA)
	databaseB, projectB := frictionTestDB(t, rootB)

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	ended := base.Add(time.Hour)
	shared := base.Add(time.Minute)
	// The same full session id exists in both project databases.
	createFrictionSession(t, databaseA, projectA, "shared-id", shared)
	createFrictionSession(t, databaseB, projectB, "shared-id", shared)

	// A report in the shared slug directory claiming project A.
	reportA := rawFrictionReport("shared-id", rootA, shared, ended, true,
		`[{"kind":"parse_failure","detail":"x","count":2}]`, `[]`)
	writeFrictionReport(t, home, rootA, "shared-id", reportA)

	reviewA, err := ReviewFriction(context.Background(), databaseA, home, rootA, base.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("ReviewFriction A: %v", err)
	}
	bucketA := bucketBySignal(t, reviewA, FrictionParseFailure)
	if bucketA.Covered != 1 || bucketA.Affected != 1 || bucketA.Occurrences != 2 {
		t.Errorf("project A bucket = %+v, want covered 1, affected 1, occurrences 2", bucketA)
	}

	// Project B must not accept A's report through the shared slug directory,
	// even though the full session id matches.
	reviewB, err := ReviewFriction(context.Background(), databaseB, home, rootB, base.Add(2*time.Hour))
	if err != nil {
		t.Fatalf("ReviewFriction B: %v", err)
	}
	bucketB := bucketBySignal(t, reviewB, FrictionParseFailure)
	if bucketB.Covered != 0 || bucketB.Affected != 0 || bucketB.Occurrences != 0 {
		t.Errorf("project B bucket = %+v, want no evidence from project A", bucketB)
	}
	// And an excerpt selector from A's revision must not open for B.
	excerpt, err := ReadFrictionExcerpt(context.Background(), databaseB, home, rootB, FrictionRef{
		SessionID: "shared-id",
		Revision:  sha256Hex(reportA),
		Signal:    FrictionParseFailure,
		Index:     0,
	})
	if err != nil {
		t.Fatalf("ReadFrictionExcerpt B: %v", err)
	}
	if excerpt.Available {
		t.Errorf("project B opened project A's report: %+v", excerpt)
	}
}

// sha256Hex is a small test helper kept beside the collision test.
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestFrictionExampleRejectsReplacedSourceAndOmitsRawFields(t *testing.T) {
	setConfigDir(t)
	home := t.TempDir()
	root := frictionTestRoot(t)
	database, projectID := frictionTestDB(t, root)

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	started := base.Add(time.Minute)
	ended := base.Add(2 * time.Hour)
	createFrictionSession(t, database, projectID, "sess", started)
	body := rawFrictionReport("sess", root, started, ended, true,
		`[{"kind":"repair","detail":"repair","count":1},{"kind":"parse_failure","detail":"RAW DETAIL secret","count":4,"parse_sample":"RAW MODEL SAMPLE"},{"kind":"parse_failure","detail":"other","count":1}]`,
		`[{"tool":"shell.run","finish_reason":"length","count":2},{"tool":"bad tool/with spaces","finish_reason":"max_tokens","count":1},{"tool":"x","finish_reason":"stop","count":9}]`)
	path := writeFrictionReport(t, home, root, "sess", body)
	revision := sha256Hex(body)
	ctx := context.Background()

	// Parse excerpt: allowlisted fields only, fixed diagnostic label, no raw
	// saved detail or sample.
	excerpt, err := ReadFrictionExcerpt(ctx, database, home, root, FrictionRef{
		SessionID: "sess", Revision: revision, Signal: FrictionParseFailure, Index: 1,
	})
	if err != nil {
		t.Fatalf("ReadFrictionExcerpt parse: %v", err)
	}
	if !excerpt.Available {
		t.Fatal("parse excerpt unavailable, want available")
	}
	if excerpt.SessionID != "sess" || excerpt.Signal != FrictionParseFailure || excerpt.Count != 4 {
		t.Errorf("parse excerpt = %+v", excerpt)
	}
	if excerpt.ReportedAt != ended.UTC().Format(time.RFC3339) {
		t.Errorf("reportedAt = %q, want %q", excerpt.ReportedAt, ended.UTC().Format(time.RFC3339))
	}
	if excerpt.Detail != frictionParseDetailLabel {
		t.Errorf("detail = %q, want fixed label %q", excerpt.Detail, frictionParseDetailLabel)
	}
	if excerpt.Tool != "" || excerpt.FinishReason != "" {
		t.Errorf("parse excerpt leaked tool/finish: %+v", excerpt)
	}
	raw, err := json.Marshal(excerpt)
	if err != nil {
		t.Fatalf("Marshal excerpt: %v", err)
	}
	for _, forbidden := range []string{"RAW DETAIL", "secret", "RAW MODEL SAMPLE", "parse_sample"} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("excerpt JSON contains %q: %s", forbidden, raw)
		}
	}

	// Output-limit excerpt keeps an identifier-shaped tool plus finish reason;
	// a non-identifier tool name becomes "unknown".
	limitExcerpt, err := ReadFrictionExcerpt(ctx, database, home, root, FrictionRef{
		SessionID: "sess", Revision: revision, Signal: FrictionOutputLimit, Index: 0,
	})
	if err != nil {
		t.Fatalf("ReadFrictionExcerpt output: %v", err)
	}
	if !limitExcerpt.Available || limitExcerpt.Count != 2 || limitExcerpt.Tool != "shell.run" || limitExcerpt.FinishReason != "length" {
		t.Errorf("limit excerpt = %+v", limitExcerpt)
	}
	if limitExcerpt.Detail != "" {
		t.Errorf("limit excerpt detail = %q, want empty", limitExcerpt.Detail)
	}
	oddExcerpt, err := ReadFrictionExcerpt(ctx, database, home, root, FrictionRef{
		SessionID: "sess", Revision: revision, Signal: FrictionOutputLimit, Index: 1,
	})
	if err != nil {
		t.Fatalf("ReadFrictionExcerpt odd tool: %v", err)
	}
	if !oddExcerpt.Available || oddExcerpt.Tool != "unknown" || oddExcerpt.FinishReason != "max_tokens" {
		t.Errorf("odd tool excerpt = %+v, want unknown tool and max_tokens", oddExcerpt)
	}

	// Ineligible entries and invalid selectors are unavailable.
	unavailable := []FrictionRef{
		{SessionID: "sess", Revision: revision, Signal: FrictionParseFailure, Index: 0},  // repair entry
		{SessionID: "sess", Revision: revision, Signal: FrictionOutputLimit, Index: 2},   // stop finish
		{SessionID: "sess", Revision: revision, Signal: FrictionOutputLimit, Index: 99},  // out of range
		{SessionID: "sess", Revision: revision, Signal: "unknown_signal", Index: 0},      // unsupported
		{SessionID: "", Revision: revision, Signal: FrictionParseFailure, Index: 1},      // empty id
		{SessionID: "sess", Revision: "", Signal: FrictionParseFailure, Index: 1},        // empty revision
		{SessionID: "sess", Revision: revision, Signal: FrictionParseFailure, Index: -1}, // negative index
		{SessionID: "other", Revision: revision, Signal: FrictionParseFailure, Index: 1}, // not in project
	}
	for _, ref := range unavailable {
		got, err := ReadFrictionExcerpt(ctx, database, home, root, ref)
		if err != nil {
			t.Fatalf("ReadFrictionExcerpt(%+v): %v", ref, err)
		}
		if got.Available || got.SessionID != "" || got.Detail != "" || got.Tool != "" || got.Count != 0 {
			t.Errorf("ref %+v = %+v, want unavailable and empty", ref, got)
		}
	}

	// A replaced report with the old revision yields unavailable and no text.
	replaced := rawFrictionReport("sess", root, started, ended, true,
		`[{"kind":"parse_failure","detail":"other","count":7}]`, `[]`)
	if err := os.WriteFile(path, replaced, 0o644); err != nil {
		t.Fatalf("replace report: %v", err)
	}
	got, err := ReadFrictionExcerpt(ctx, database, home, root, FrictionRef{
		SessionID: "sess", Revision: revision, Signal: FrictionParseFailure, Index: 1,
	})
	if err != nil {
		t.Fatalf("ReadFrictionExcerpt replaced: %v", err)
	}
	if got.Available || got.Count != 0 || got.Detail != "" {
		t.Errorf("replaced source excerpt = %+v, want unavailable", got)
	}

	// A missing report is a confirmed miss, not an error.
	if err := os.Remove(path); err != nil {
		t.Fatalf("Remove report: %v", err)
	}
	got, err = ReadFrictionExcerpt(ctx, database, home, root, FrictionRef{
		SessionID: "sess", Revision: sha256Hex(replaced), Signal: FrictionParseFailure, Index: 0,
	})
	if err != nil {
		t.Fatalf("ReadFrictionExcerpt missing: %v", err)
	}
	if got.Available {
		t.Errorf("missing report excerpt = %+v, want unavailable", got)
	}

	// An unreadable report is a transient read failure and returns an error
	// (skipped when running as root, where chmod cannot deny the read).
	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		if err := os.WriteFile(path, replaced, 0o000); err != nil {
			t.Fatalf("WriteFile unreadable: %v", err)
		}
		if _, err := ReadFrictionExcerpt(ctx, database, home, root, FrictionRef{
			SessionID: "sess", Revision: sha256Hex(replaced), Signal: FrictionParseFailure, Index: 0,
		}); err == nil {
			t.Error("unreadable report returned no error")
		}
	}
}
