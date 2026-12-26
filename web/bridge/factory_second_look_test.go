package bridge

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// secondLookFixture builds a local host over a real store and workspace whose
// project root uses mode and whose host settings name qd.
func secondLookFixture(t *testing.T, mode string, qd *FactoryQuickDecisions) (*factoryLocalHost, *FactoryStore, string) {
	t.Helper()
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if qd != nil {
		if _, _, err := store.PutHostSettings(FactoryHostSettings{Lanes: 1, QuickDecisions: qd}, ""); err != nil {
			t.Fatalf("host settings: %v", err)
		}
	}
	ws := &Workspace{projectSettings: map[string]ProjectSettings{}}
	root := t.TempDir()
	if mode != "" {
		ws.projectSettings[root] = ProjectSettings{QuickChecks: &QuickChecks{Nits: mode}}
	}
	fleet := &Fleet{ws: ws, factory: &FactoryController{store: store}}
	h := newFactoryLocalHost(fleet, nil, nil)
	return h, store, root
}

func secondLookReport() *FactoryReport {
	return &FactoryReport{
		Outcome: "complete",
		Findings: []ReviewFinding{
			{Severity: "should-fix", Title: "A real fault", Body: "Fix it."},
			{Severity: "nit", Title: "Rename it", Body: "The name is long."},
			{Severity: "nit", Title: "Endless request", Body: "A poll loop never exits."},
		},
	}
}

// secondLookReviewItem builds the item and the review effect as production
// does: the review effect carries no round, and the bridge derives it from the
// round that had started when the review was made.
func secondLookReviewItem(root string, round int) (FactoryItem, FactoryEffect) {
	item := FactoryItem{
		ID:          "item-1",
		ProjectRoot: root,
		Rounds:      []FactoryRound{{Number: round, StartedAt: time.Unix(100, 0)}},
	}
	effect := FactoryEffect{ID: "effect-1", Kind: "review", CreatedAt: time.Unix(200, 0)}
	return item, effect
}

func TestSecondLookOffAsksNothing(t *testing.T) {
	h, store, root := secondLookFixture(t, "", &FactoryQuickDecisions{Model: "d/clef-2"})
	var calls atomic.Int32
	h.secondLook = func(context.Context, factoryNitRequest) (factoryNitAnswer, error) {
		calls.Add(1)
		return factoryNitAnswer{Model: "d/clef-2", Serious: 0.9}, nil
	}
	item, effect := secondLookReviewItem(root, 1)
	h.afterReviewTurn(context.Background(), item, effect, FactoryOutcome{Report: secondLookReport()}, nil)
	if calls.Load() != 0 {
		t.Fatalf("asked %d times, want none", calls.Load())
	}
	if _, found, err := factoryReadSecondLook(store.dir, "item-1"); err != nil || found {
		t.Fatalf("record = %v, found %v, want none", err, found)
	}
}

func TestSecondLookAsksOnlyNits(t *testing.T) {
	h, store, root := secondLookFixture(t, "record", &FactoryQuickDecisions{Model: "d/clef-2", Fallback: "d/fallback"})
	var mu sync.Mutex
	var asked []factoryNitRequest
	h.secondLook = func(_ context.Context, r factoryNitRequest) (factoryNitAnswer, error) {
		mu.Lock()
		asked = append(asked, r)
		mu.Unlock()
		if r.Title == "Endless request" {
			return factoryNitAnswer{Model: "d/clef-2", Serious: factoryNitRaised}, nil
		}
		return factoryNitAnswer{Model: "d/clef-2", Serious: 0.2}, nil
	}
	item, effect := secondLookReviewItem(root, 2)
	h.afterReviewTurn(context.Background(), item, effect, FactoryOutcome{Report: secondLookReport()}, nil)
	if len(asked) != 2 {
		t.Fatalf("asked %d times, want 2 nits", len(asked))
	}
	seen := map[string]bool{}
	for _, r := range asked {
		seen[r.Title] = true
		if len(r.Models) != 2 || r.Models[0] != "d/clef-2" || r.Models[1] != "d/fallback" {
			t.Fatalf("models = %v", r.Models)
		}
	}
	if !seen["Rename it"] || !seen["Endless request"] || seen["A real fault"] {
		t.Fatalf("asked about %v", seen)
	}
	rec, found, err := factoryReadSecondLook(store.dir, "item-1")
	if err != nil || !found {
		t.Fatalf("record = %+v, found %v, err %v", rec, found, err)
	}
	if rec.Round != 2 || rec.EffectID != "effect-1" || len(rec.Nits) != 2 {
		t.Fatalf("record = %+v", rec)
	}
	if rec.Nits[0].Index != 1 || rec.Nits[0].Raised || !rec.Nits[1].Raised || rec.Nits[1].Index != 2 {
		t.Fatalf("nits = %+v", rec.Nits)
	}
}

func TestSecondLookKeepsWhatItHasAtItsTime(t *testing.T) {
	h, store, root := secondLookFixture(t, "on", &FactoryQuickDecisions{Model: "d/clef-2"})
	h.secondLook = func(ctx context.Context, r factoryNitRequest) (factoryNitAnswer, error) {
		if r.Title == "slow" {
			<-ctx.Done()
			return factoryNitAnswer{}, ctx.Err()
		}
		return factoryNitAnswer{Model: "d/clef-2", Serious: 0.9}, nil
	}
	report := &FactoryReport{Outcome: "complete"}
	for _, title := range []string{"one", "two", "three", "four", "slow"} {
		report.Findings = append(report.Findings, ReviewFinding{Severity: "nit", Title: title, Body: title})
	}
	item, effect := secondLookReviewItem(root, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	h.afterReviewTurn(ctx, item, effect, FactoryOutcome{Report: report}, nil)
	rec, found, err := factoryReadSecondLook(store.dir, "item-1")
	if err != nil || !found {
		t.Fatalf("record = %+v, found %v, err %v", rec, found, err)
	}
	if len(rec.Nits) != 4 {
		t.Fatalf("nits = %+v, want the four answered before the time was out", rec.Nits)
	}
}

func TestSecondLookErrorChangesNothing(t *testing.T) {
	h, store, root := secondLookFixture(t, "on", &FactoryQuickDecisions{Model: "d/clef-2"})
	h.secondLook = func(context.Context, factoryNitRequest) (factoryNitAnswer, error) {
		return factoryNitAnswer{}, context.DeadlineExceeded
	}
	item, effect := secondLookReviewItem(root, 1)
	out := FactoryOutcome{Report: secondLookReport()}
	before := out.Report.Outcome
	h.afterReviewTurn(context.Background(), item, effect, out, nil)
	if out.Report.Outcome != before {
		t.Fatalf("outcome = %q, want unchanged", out.Report.Outcome)
	}
	if _, found, err := factoryReadSecondLook(store.dir, "item-1"); err != nil || found {
		t.Fatalf("record = %v, found %v, want none", err, found)
	}
}

func TestSecondLookRoute(t *testing.T) {
	item := FactoryItem{
		ID: "item-1",
		Rounds: []FactoryRound{
			{Number: 1, Review: &FactoryReport{OperationID: "review-1", Outcome: "complete", Findings: []ReviewFinding{{Severity: "nit", Title: "old"}}}},
		},
		Effects: []FactoryEffect{{ID: "review-1", Kind: "review", Round: 1}},
	}
	dir := filepath.Join(t.TempDir(), "factory")
	rec := factorySecondLookRecord{
		Round:    1,
		EffectID: "review-1",
		Model:    "d/clef-2",
		Nits:     []FactoryNitSecondLook{{Index: 0, Title: "old", Serious: 0.9, Raised: true}},
	}
	if err := factoryWriteSecondLook(dir, item.ID, rec); err != nil {
		t.Fatal(err)
	}
	got := factorySecondLookAnswer(dir, item, "on")
	if got.Round != 1 || len(got.Nits) != 1 || got.Mode != "on" {
		t.Fatalf("kept answer = %+v", got)
	}
	stale := factorySecondLookRecord{Round: 1, EffectID: "review-gone"}
	if err := factoryWriteSecondLook(dir, item.ID, stale); err != nil {
		t.Fatal(err)
	}
	got = factorySecondLookAnswer(dir, item, "on")
	if got.Round != 0 || len(got.Nits) != 0 {
		t.Fatalf("stale answer = %+v", got)
	}
	itemNoReview := FactoryItem{ID: "item-1"}
	got = factorySecondLookAnswer(dir, itemNoReview, "record")
	if got.Round != 0 || len(got.Nits) != 0 || got.Mode != "record" {
		t.Fatalf("none answer = %+v", got)
	}

	// The route names an unknown item the way the pictures route does.
	f := newFactoryDefaultsFixture(t)
	recHTTP := doReq(t, f.srv, http.MethodGet, "/api/factory/items/no-such-item/second-look", nil, f.headers())
	if recHTTP.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", recHTTP.Code)
	}
	var body struct {
		Error string `json:"error"`
	}
	decodeBody(t, recHTTP, &body)
	if body.Error != "unknown factory item" {
		t.Fatalf("error = %q", body.Error)
	}
}

func TestSecondLookSupersededReview(t *testing.T) {
	item := FactoryItem{
		ID: "item-1",
		Rounds: []FactoryRound{
			{Number: 1, Review: &FactoryReport{OperationID: "review-2", Outcome: "complete", Findings: []ReviewFinding{{Severity: "nit", Title: "new"}}}},
		},
		Effects: []FactoryEffect{
			{ID: "review-1", Kind: "review", Round: 1},
			{ID: "review-2", Kind: "review", Round: 1},
		},
	}
	dir := filepath.Join(t.TempDir(), "factory")
	rec := factorySecondLookRecord{
		Round:    1,
		EffectID: "review-1",
		Model:    "d/clef-2",
		Nits:     []FactoryNitSecondLook{{Index: 0, Title: "old", Serious: 0.9, Raised: true}},
	}
	if err := factoryWriteSecondLook(dir, item.ID, rec); err != nil {
		t.Fatal(err)
	}
	got := factorySecondLookAnswer(dir, item, "on")
	if got.Round != 0 || len(got.Nits) != 0 {
		t.Fatalf("superseded answer = %+v, want none", got)
	}
}

func repairPromptFixture(t *testing.T, storeDir string) (FactoryItem, FactoryEffect) {
	t.Helper()
	i := loopItem()
	i.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-1", Review: &FactoryReport{
			OperationID: "review-1", Outcome: "complete", InputsAccessible: true, BaseSHA: "base", HeadSHA: "head-1",
			Findings: []ReviewFinding{
				{Severity: "nit", Title: "zeta", Path: "a.go", Line: 1, Body: "z body"},
				{Severity: "should-fix", Title: "real fault", Path: "b.go", Line: 2, Body: "r body"},
				{Severity: "nit", Title: "alpha", Path: "c.go", Line: 3, Body: "a body"},
			},
		}},
		{Number: 2, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head-2"},
	}
	i.Effects = []FactoryEffect{{ID: "review-1", Kind: "review", Status: "completed", Round: 1, ApprovalRevision: 1}}
	e := factoryNext(&i, "implement", "implementer", 2, time.Now())
	if storeDir != "" {
		if err := factoryWriteSecondLook(storeDir, i.ID, factorySecondLookRecord{
			Round: 1, EffectID: "review-1", Model: "d/clef-2",
			Nits: []FactoryNitSecondLook{
				{Index: 0, Title: "zeta", Serious: 0.82, Raised: true},
				{Index: 2, Title: "alpha", Serious: 0.94, Raised: true},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	return i, *e
}

func TestRaisedNitsInARepairPrompt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "factory")
	item, effect := repairPromptFixture(t, dir)
	raised := factoryRepairRaisedNits(item, effect, dir, "on")
	if len(raised) != 2 || raised[2] != 0.94 || raised[0] != 0.82 {
		t.Fatalf("raised = %v", raised)
	}
	prompt, err := buildFactoryPromptWithCheckout(item, effect, nil, nil, false, "", "", "", "", true, raised, "")
	if err != nil {
		t.Fatal(err)
	}
	heading := "A second reader thinks these nits matter more. Fix each one that lies in code this repair changes, and say in your report if you leave one:"
	optional := "These nits are optional:"
	if !strings.Contains(prompt, heading) {
		t.Fatalf("prompt misses the raised-nits heading:\n%s", prompt)
	}
	if strings.Index(prompt, optional) >= strings.Index(prompt, heading) {
		t.Fatalf("raised nits are not after the optional sentence:\n%s", prompt)
	}
	alpha := strings.Index(prompt, "Review finding [nit] alpha")
	zeta := strings.Index(prompt, "Review finding [nit] zeta")
	fault := strings.Index(prompt, "Review finding [should-fix] real fault")
	if alpha < 0 || zeta < 0 || fault < 0 {
		t.Fatalf("prompt misses findings:\n%s", prompt)
	}
	if alpha >= zeta {
		t.Fatalf("raised nits are not highest first:\n%s", prompt)
	}
	if strings.Count(prompt, "alpha") != 1 || strings.Count(prompt, "zeta") != 1 {
		t.Fatalf("a raised nit was listed twice:\n%s", prompt)
	}
	if strings.Contains(prompt, "Review finding [nit] alpha") && strings.Contains(prompt, "(id ") && strings.Contains(strings.Split(prompt, "A second reader")[1], "(id ") {
		t.Fatalf("a raised nit carries an id:\n%s", prompt)
	}
}

func TestNoRaisedNitsKeepsThePromptBytes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "factory")
	item, effect := repairPromptFixture(t, "")
	baseline, err := buildFactoryPromptWithCheckout(item, effect, nil, nil, false, "", "", "", "", true, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	raised := factoryRepairRaisedNits(item, effect, dir, "on")
	if raised != nil {
		t.Fatalf("raised = %v, want none without a record", raised)
	}
	with, err := buildFactoryPromptWithCheckout(item, effect, nil, nil, false, "", "", "", "", true, raised, "")
	if err != nil {
		t.Fatal(err)
	}
	if baseline != with {
		t.Fatalf("prompt bytes changed without a record")
	}
	if strings.Contains(baseline, "A second reader") {
		t.Fatalf("baseline names a second reader:\n%s", baseline)
	}
}

func TestRecordOnlyKeepsThePromptBytes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "factory")
	item, effect := repairPromptFixture(t, dir)
	baseline, err := buildFactoryPromptWithCheckout(item, effect, nil, nil, false, "", "", "", "", true, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	raised := factoryRepairRaisedNits(item, effect, dir, "record")
	if raised != nil {
		t.Fatalf("raised = %v, want none in record only", raised)
	}
	with, err := buildFactoryPromptWithCheckout(item, effect, nil, nil, false, "", "", "", "", true, raised, "")
	if err != nil {
		t.Fatal(err)
	}
	if baseline != with {
		t.Fatalf("record only changed the prompt bytes")
	}
}

func TestRaisedNitsNeverOpenARepair(t *testing.T) {
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	i.Rounds[len(i.Rounds)-1].Review.Findings = []ReviewFinding{
		{Severity: "nit", Title: "alpha", Body: "a"},
		{Severity: "nit", Title: "zeta", Body: "z"},
	}
	got, e, err := AdvanceFactory(i, ciObservation(i, "passed"), published.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("advance: %v", err)
	}
	if e == nil || e.Kind != "set_ready" {
		t.Fatalf("effect = %+v, want set_ready and no repair", e)
	}
	if got.Decision != nil {
		t.Fatalf("decision = %+v, want none", got.Decision)
	}
	for _, eff := range got.Effects {
		if eff.Kind == "implement" && eff.Round > 1 {
			t.Fatalf("a raised nit opened a repair: %+v", eff)
		}
	}
}

func TestQuickChecksSetting(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	for _, mode := range []string{"", "record", "on"} {
		if _, _, err := f.fleet.validateProjectSettings(f.root, ProjectSettings{QuickChecks: &QuickChecks{Nits: mode}}); err != nil {
			t.Errorf("mode %q refused: %v", mode, err)
		}
	}
	if _, _, err := f.fleet.validateProjectSettings(f.root, ProjectSettings{QuickChecks: &QuickChecks{Nits: "sometimes"}}); err == nil || !strings.Contains(err.Error(), "quickChecks.nits") {
		t.Fatalf("bad mode: err = %v", err)
	}
}
