package preferences

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

func openTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "preferences", "ledger.db")
	s, err := Open(OpenInput{Path: path})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, path
}

func reflectionSource(reflectionID, turn string) Source {
	return Source{
		SourceRef: SourceRef{
			Origin:       OriginReflection,
			ProjectID:    1,
			SessionID:    "s1",
			Generation:   "g1",
			ReflectionID: reflectionID,
		},
		Rationale: "the user corrected this twice",
		Citations: []Citation{{Generation: "g1", Turn: turn, Accessible: true}},
	}
}

func TestOpenGeneratesAndKeepsHostID(t *testing.T) {
	first, path := openTestStore(t)
	id := first.HostID()
	if len(id) != 32 {
		t.Fatalf("HostID length = %d, want 32 (%q)", len(id), id)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	second, err := Open(OpenInput{Path: path})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer second.Close()
	if second.HostID() != id {
		t.Fatalf("reopened HostID = %q, want %q", second.HostID(), id)
	}

	other, err := Open(OpenInput{Path: filepath.Join(t.TempDir(), "other.db")})
	if err != nil {
		t.Fatalf("other open: %v", err)
	}
	defer other.Close()
	if other.HostID() == id {
		t.Fatal("two ledgers share one host identity")
	}
}

func TestProposeCreatesOnePendingProposal(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	rec, created, err := s.Propose(ctx, ProposeInput{
		Text:   "  Prefer terse answers  ",
		Source: reflectionSource("10", "Turns 1"),
	})
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	if !created || rec.State != StatePending {
		t.Fatalf("created=%v state=%q, want new pending", created, rec.State)
	}
	if rec.Text != "Prefer terse answers" || rec.OriginalText != rec.Text {
		t.Fatalf("text = %q, original = %q", rec.Text, rec.OriginalText)
	}
	if rec.Rationale != "the user corrected this twice" || len(rec.Sources) != 1 {
		t.Fatalf("provenance = %+v", rec.Sources)
	}
	if rec.Revision != 1 || rec.ResolvedAt != nil {
		t.Fatalf("revision=%d resolved=%v", rec.Revision, rec.ResolvedAt)
	}
	active, err := s.Active(ctx)
	if err != nil {
		t.Fatalf("Active: %v", err)
	}
	if len(active) != 0 {
		t.Fatalf("a pending proposal is visible to the snapshot: %+v", active)
	}
}

func TestProposeIsIdempotentOnTheTuple(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	first, created, err := s.Propose(ctx, ProposeInput{
		Text:   "Prefer terse answers",
		Source: reflectionSource("10", "Turns 1"),
	})
	if err != nil || !created {
		t.Fatalf("first Propose: created=%v err=%v", created, err)
	}
	again, created, err := s.Propose(ctx, ProposeInput{
		Text:   "Prefer verbose answers",
		Source: reflectionSource("10", "Turns 2"),
	})
	if err != nil {
		t.Fatalf("repeat Propose: %v", err)
	}
	if created || again.ID != first.ID {
		t.Fatalf("repeat created=%v id=%s, want existing %s", created, again.ID, first.ID)
	}
	if again.Text != first.Text || again.Revision != first.Revision {
		t.Fatalf("repeat changed the record: %+v", again)
	}
	list, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("List returned %d rows, want 1", len(list))
	}
}

func TestProposeMergesPendingCitationsWithoutOverwritingEdits(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	rec, _, err := s.Propose(ctx, ProposeInput{
		Text:   "Prefer terse answers",
		Source: reflectionSource("10", "Turns 1"),
	})
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	rec, err = s.Edit(ctx, rec.ID, rec.Revision, "Prefer very terse answers")
	if err != nil {
		t.Fatalf("Edit: %v", err)
	}
	if rec.Revision != 2 {
		t.Fatalf("edit revision = %d, want 2", rec.Revision)
	}
	next := reflectionSource("11", "Turns 2")
	next.Citations = []Citation{{Generation: "g1", Turn: "Turns 2", Accessible: true}}
	merged, created, err := s.Propose(ctx, ProposeInput{
		Text:   "Prefer terse answers",
		Source: next,
	})
	if err != nil {
		t.Fatalf("merge Propose: %v", err)
	}
	if created || merged.ID != rec.ID {
		t.Fatalf("merge created=%v id=%s, want existing %s", created, merged.ID, rec.ID)
	}
	if merged.Text != "Prefer very terse answers" || merged.OriginalText != "Prefer terse answers" {
		t.Fatalf("edited wording overwritten: text=%q original=%q", merged.Text, merged.OriginalText)
	}
	if merged.Revision != rec.Revision {
		t.Fatalf("merge revision = %d, want %d", merged.Revision, rec.Revision)
	}
	if merged.Rationale != rec.Rationale {
		t.Fatalf("merge rationale = %q, want %q", merged.Rationale, rec.Rationale)
	}
	if len(merged.Sources) != 2 {
		t.Fatalf("sources = %d, want 2 merged citations", len(merged.Sources))
	}
}

func TestProposeOnActiveIsCoveredNotOverwritten(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	rec, _, err := s.Propose(ctx, ProposeInput{
		Text:   "Prefer terse answers",
		Source: reflectionSource("10", "Turns 1"),
	})
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	active, covered, err := s.Approve(ctx, ApproveInput{ID: rec.ID, Revision: rec.Revision, SourceAvailable: true})
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if covered || active.State != StateActive {
		t.Fatalf("approve covered=%v state=%q", covered, active.State)
	}
	again, created, err := s.Propose(ctx, ProposeInput{
		Text:   "Prefer terse answers",
		Source: reflectionSource("11", "Turns 2"),
	})
	if err != nil {
		t.Fatalf("Propose after active: %v", err)
	}
	if created || again.ID != active.ID || again.State != StateActive {
		t.Fatalf("active duplicate created=%v id=%s state=%q, want untouched active %s", created, again.ID, again.State, active.ID)
	}
	if again.Text != "Prefer terse answers" || again.Revision != active.Revision {
		t.Fatalf("active record changed: %+v", again)
	}
	list, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("List returned %d rows, want only the active preference", len(list))
	}
}

func TestProposeOnTombstoneStaysForgotten(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	rec, _, err := s.CreateManual(ctx, "Prefer terse answers")
	if err != nil {
		t.Fatalf("CreateManual: %v", err)
	}
	rec, err = s.Forget(ctx, rec.ID, rec.Revision)
	if err != nil {
		t.Fatalf("Forget: %v", err)
	}
	again, created, err := s.Propose(ctx, ProposeInput{
		Text:   "Prefer terse answers",
		Source: reflectionSource("10", "Turns 1"),
	})
	if err != nil {
		t.Fatalf("Propose after forget: %v", err)
	}
	if created || again.ID != rec.ID || again.State != StateForgotten {
		t.Fatalf("tombstone re-proposed: created=%v id=%s state=%q", created, again.ID, again.State)
	}
	if again.Text != "" {
		t.Fatalf("tombstone text = %q, want empty", again.Text)
	}
	list, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("List returned %d rows, want only the tombstone", len(list))
	}
}

func TestPunctuationDistinctFingerprintsStaySeparate(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	a, createdA, err := s.Propose(ctx, ProposeInput{
		Text:   "Prefer terse answers.",
		Source: reflectionSource("10", "Turns 1"),
	})
	if err != nil || !createdA {
		t.Fatalf("first Propose: created=%v err=%v", createdA, err)
	}
	b, createdB, err := s.Propose(ctx, ProposeInput{
		Text:   "Prefer terse answers",
		Source: reflectionSource("11", "Turns 2"),
	})
	if err != nil || !createdB {
		t.Fatalf("second Propose: created=%v err=%v", createdB, err)
	}
	if a.ID == b.ID {
		t.Fatalf("punctuation-distinct proposals merged into %s", a.ID)
	}
	if a.Fingerprint == b.Fingerprint {
		t.Fatal("punctuation-distinct fingerprints are equal")
	}
}

func TestApproveRefusesStaleRevision(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	rec, _, err := s.Propose(ctx, ProposeInput{
		Text:   "Prefer terse answers",
		Source: reflectionSource("10", "Turns 1"),
	})
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	if _, _, err := s.Approve(ctx, ApproveInput{ID: rec.ID, Revision: rec.Revision + 1, SourceAvailable: true}); !errors.Is(err, ErrStale) {
		t.Fatalf("Approve stale = %v, want ErrStale", err)
	}
	list, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 || list[0].State != StatePending || list[0].Revision != 1 {
		t.Fatalf("stale approval changed the row: %+v", list)
	}
}

func TestApproveRefusesSourceGone(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	rec, _, err := s.Propose(ctx, ProposeInput{
		Text:   "Prefer terse answers",
		Source: reflectionSource("10", "Turns 1"),
	})
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	if _, _, err := s.Approve(ctx, ApproveInput{ID: rec.ID, Revision: rec.Revision, SourceAvailable: false}); !errors.Is(err, ErrSourceGone) {
		t.Fatalf("Approve gone = %v, want ErrSourceGone", err)
	}
	active, err := s.Active(ctx)
	if err != nil {
		t.Fatalf("Active: %v", err)
	}
	if len(active) != 0 {
		t.Fatalf("a source-gone proposal became active: %+v", active)
	}
}

func TestApproveResolvesCoveredWhenActiveAppearedAfterQueueing(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	pending, _, err := s.Propose(ctx, ProposeInput{
		Text:   "Prefer terse answers",
		Source: reflectionSource("10", "Turns 1"),
	})
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	manual, created, err := s.CreateManual(ctx, "prefer   terse answers")
	if err != nil || !created {
		t.Fatalf("CreateManual: created=%v err=%v", created, err)
	}
	resolved, covered, err := s.Approve(ctx, ApproveInput{ID: pending.ID, Revision: pending.Revision, SourceAvailable: true})
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if !covered || resolved.State != StateCovered {
		t.Fatalf("covered=%v state=%q, want covered", covered, resolved.State)
	}
	active, err := s.Active(ctx)
	if err != nil {
		t.Fatalf("Active: %v", err)
	}
	if len(active) != 1 || active[0].ID != manual.ID || active[0].Revision != manual.Revision || active[0].Text != manual.Text {
		t.Fatalf("covered approval changed the active preference: %+v", active)
	}
}

func TestApproveAndForgetAreAtomicOnInjectedFailure(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	rec, _, err := s.Propose(ctx, ProposeInput{
		Text:   "Prefer terse answers",
		Source: reflectionSource("10", "Turns 1"),
	})
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	if _, err := s.SQLDB().Exec(`CREATE TRIGGER fail_approve BEFORE UPDATE ON preferences BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatalf("trigger: %v", err)
	}
	if _, _, err := s.Approve(ctx, ApproveInput{ID: rec.ID, Revision: rec.Revision, SourceAvailable: true}); err == nil {
		t.Fatal("Approve succeeded under a failing update trigger")
	}
	if _, err := s.SQLDB().Exec(`DROP TRIGGER fail_approve`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	list, err := s.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 || list[0].State != StatePending || list[0].Revision != rec.Revision {
		t.Fatalf("failed approval changed the row: %+v", list)
	}

	manual, _, err := s.CreateManual(ctx, "Prefer full sentences")
	if err != nil {
		t.Fatalf("CreateManual: %v", err)
	}
	if _, err := s.SQLDB().Exec(`CREATE TRIGGER fail_forget BEFORE UPDATE ON preferences BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatalf("forget trigger: %v", err)
	}
	if _, err := s.Forget(ctx, manual.ID, manual.Revision); err == nil {
		t.Fatal("Forget succeeded under a failing update trigger")
	}
	if _, err := s.SQLDB().Exec(`DROP TRIGGER fail_forget`); err != nil {
		t.Fatalf("drop forget trigger: %v", err)
	}
	active, err := s.Active(ctx)
	if err != nil {
		t.Fatalf("Active: %v", err)
	}
	if len(active) != 1 || active[0].ID != manual.ID || active[0].Text != "Prefer full sentences" || active[0].Revision != manual.Revision {
		t.Fatalf("failed forget changed the active preference: %+v", active)
	}
}

func TestForgetErasesTextAndLeavesTombstone(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	rec, _, err := s.CreateManual(ctx, "Prefer terse answers")
	if err != nil {
		t.Fatalf("CreateManual: %v", err)
	}
	forgotten, err := s.Forget(ctx, rec.ID, rec.Revision)
	if err != nil {
		t.Fatalf("Forget: %v", err)
	}
	if forgotten.State != StateForgotten {
		t.Fatalf("state = %q, want forgotten", forgotten.State)
	}
	if forgotten.Text != "" || forgotten.OriginalText != "" || forgotten.Rationale != "" {
		t.Fatalf("forgotten keeps text: %+v", forgotten)
	}
	if len(forgotten.Sources) != 1 || forgotten.Sources[0].Origin != OriginManual {
		t.Fatalf("forgotten sources = %+v", forgotten.Sources)
	}
	if forgotten.Sources[0].Rationale != "" || len(forgotten.Sources[0].Citations) != 0 {
		t.Fatalf("forgotten source keeps rationale or citations: %+v", forgotten.Sources[0])
	}
	if forgotten.Fingerprint != rec.Fingerprint {
		t.Fatalf("forgotten fingerprint = %q, want %q", forgotten.Fingerprint, rec.Fingerprint)
	}
	if forgotten.Revision != rec.Revision+1 || forgotten.ResolvedAt == nil {
		t.Fatalf("forgotten revision=%d resolved=%v", forgotten.Revision, forgotten.ResolvedAt)
	}
	var reflectionID string
	var candidateIdx int
	var text, rationale string
	if err := s.SQLDB().QueryRow(`SELECT reflection_id, candidate_index, text, rationale FROM preferences WHERE id = ?`, rec.ID).
		Scan(&reflectionID, &candidateIdx, &text, &rationale); err != nil {
		t.Fatalf("read row: %v", err)
	}
	if reflectionID != "" || candidateIdx != 0 || text != "" || rationale != "" {
		t.Fatalf("tombstone columns reflection=%q candidate=%d text=%q rationale=%q", reflectionID, candidateIdx, text, rationale)
	}
	active, err := s.Active(ctx)
	if err != nil {
		t.Fatalf("Active: %v", err)
	}
	if len(active) != 0 {
		t.Fatalf("forgotten still active: %+v", active)
	}
}

func TestConcurrentApproveHasOneWinner(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	rec, _, err := s.Propose(ctx, ProposeInput{
		Text:   "Prefer terse answers",
		Source: reflectionSource("10", "Turns 1"),
	})
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, errs[i] = s.Approve(ctx, ApproveInput{ID: rec.ID, Revision: rec.Revision, SourceAvailable: true})
		}(i)
	}
	wg.Wait()
	winners, stale := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			winners++
		case errors.Is(err, ErrStale), errors.Is(err, ErrWrongState):
			stale++
		default:
			t.Fatalf("unexpected approve error: %v", err)
		}
	}
	if winners != 1 || stale != 1 {
		t.Fatalf("winners=%d stale=%d errs=%v, want one winner and one refusal", winners, stale, errs)
	}
	active, err := s.Active(ctx)
	if err != nil {
		t.Fatalf("Active: %v", err)
	}
	if len(active) != 1 || active[0].Revision != rec.Revision+1 {
		t.Fatalf("active rows = %+v, want exactly one committed approval", active)
	}
}

func TestCreateManualNeedsNoCitation(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	rec, created, err := s.CreateManual(ctx, "Prefer terse answers")
	if err != nil {
		t.Fatalf("CreateManual: %v", err)
	}
	if !created || rec.State != StateActive || rec.Origin != OriginManual {
		t.Fatalf("created=%v state=%q origin=%q", created, rec.State, rec.Origin)
	}
	if len(rec.Sources) != 1 || rec.Sources[0].Origin != OriginManual {
		t.Fatalf("manual sources = %+v", rec.Sources)
	}
	if rec.Sources[0].Rationale != "" || len(rec.Sources[0].Citations) != 0 {
		t.Fatalf("manual creation fabricated evidence: %+v", rec.Sources[0])
	}
	if rec.ResolvedAt != nil {
		t.Fatalf("new active record resolvedAt = %v, want nil", rec.ResolvedAt)
	}
	dup, created, err := s.CreateManual(ctx, "  prefer   TERSE answers ")
	if err != nil {
		t.Fatalf("duplicate CreateManual: %v", err)
	}
	if created || dup.ID != rec.ID || dup.State != StateActive {
		t.Fatalf("duplicate created=%v id=%s state=%q, want existing %s", created, dup.ID, dup.State, rec.ID)
	}
	active, err := s.Active(ctx)
	if err != nil {
		t.Fatalf("Active: %v", err)
	}
	if len(active) != 1 {
		t.Fatalf("Active returned %d rows, want 1", len(active))
	}
	if _, _, err := s.CreateManual(ctx, "   "); !errors.Is(err, ErrEmptyText) {
		t.Fatalf("empty CreateManual = %v, want ErrEmptyText", err)
	}
}

func TestConvertCreatesASeparatePendingProposal(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	rec, created, err := s.Convert(ctx, 7, 42, "Prefer terse answers")
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if !created || rec.State != StatePending || rec.Origin != OriginProjectSuggestion {
		t.Fatalf("created=%v state=%q origin=%q", created, rec.State, rec.Origin)
	}
	if len(rec.Sources) != 1 || rec.Sources[0].ProjectID != 7 || rec.Sources[0].SuggestionID != 42 {
		t.Fatalf("converted sources = %+v", rec.Sources)
	}
	again, created, err := s.Convert(ctx, 7, 42, "Prefer terse answers")
	if err != nil {
		t.Fatalf("repeat Convert: %v", err)
	}
	if created || again.ID != rec.ID {
		t.Fatalf("repeat Convert created=%v id=%s, want existing %s", created, again.ID, rec.ID)
	}
	if len(again.Sources) != 1 {
		t.Fatalf("repeat Convert duplicated the source: %+v", again.Sources)
	}
}
