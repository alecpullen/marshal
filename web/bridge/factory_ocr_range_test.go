package bridge

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ocrRangeRepo initializes one checkout whose commits are named in order and
// answers the root and their commit names, so a test can build an ancestry it
// names rather than a linear range every time.
func ocrRangeRepo(t *testing.T, names ...string) (string, []string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	gitText(t, root, "init", "--initial-branch=main")
	gitText(t, root, "config", "user.email", "test@example.com")
	gitText(t, root, "config", "user.name", "Test")
	shas := make([]string, 0, len(names))
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(root, name+".txt"), []byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitText(t, root, "add", name+".txt")
		gitText(t, root, "commit", "-m", name)
		shas = append(shas, gitText(t, root, "rev-parse", "HEAD"))
	}
	return root, shas
}

// ocrRangeDivergedRepo builds a checkout whose second commit is on another
// branch of the base, so the previous review head is not an ancestor of the
// candidate head a restack replaced it with.
func ocrRangeDivergedRepo(t *testing.T) (root, base, previous, head string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root, shas := ocrRangeRepo(t, "base")
	base = shas[0]
	if err := os.WriteFile(filepath.Join(root, "prev.txt"), []byte("prev\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, root, "add", "prev.txt")
	gitText(t, root, "commit", "-m", "previous review")
	previous = gitText(t, root, "rev-parse", "HEAD")
	gitText(t, root, "checkout", "-b", "restacked", base)
	if err := os.WriteFile(filepath.Join(root, "head.txt"), []byte("head\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, root, "add", "head.txt")
	gitText(t, root, "commit", "-m", "restacked head")
	head = gitText(t, root, "rev-parse", "HEAD")
	return root, base, previous, head
}

func ocrRangeRound(number int, approval uint64, base, head string) FactoryRound {
	return FactoryRound{Number: number, ApprovalRevision: approval, BaseSHA: base, HeadSHA: head}
}

func ocrRangeReview(round int, approval uint64, base, head string) FactoryEffect {
	return FactoryEffect{
		ID: "review-1", Kind: "review", Status: "dispatched", WorkerRole: "reviewer",
		Round: round, ApprovalRevision: approval, ExpectedBase: base, ExpectedHead: head,
	}
}

// ocrRangeFixture seeds the fixture's item with the given rounds, effect and
// optional approvals, so a range case is read off one item state.
func ocrRangeFixture(t *testing.T, root, base, head string, rounds []FactoryRound, effect FactoryEffect, approvals func([]FactoryApproval) []FactoryApproval) *factoryOCRShadowFixture {
	t.Helper()
	fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
	now := time.Date(2026, 12, 16, 11, 5, 0, 0, time.UTC)
	current := fx.latest(t)
	updated, err := fx.store.Update(current.ID, "seed-range", current.Version, json.RawMessage(`{"seed":"range"}`), func(dst *FactoryItem) error {
		dst.Rounds = rounds
		if effect.Worker == nil && len(dst.Workers) > 0 {
			w := dst.Workers[0]
			effect.Worker = &w
		}
		dst.Effects = []FactoryEffect{effect}
		if approvals != nil {
			dst.Approvals = approvals(dst.Approvals)
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	fx.item = updated
	fx.effect = updated.Effects[0]
	fx.defaultReviewScript(t)
	return fx
}

type ocrRangeParams struct {
	Base string `json:"base"`
	Head string `json:"head"`
}

func ocrRangeLastRequest(t *testing.T, fx *factoryOCRShadowFixture) ocrRangeParams {
	t.Helper()
	fx.tr.mu.Lock()
	defer fx.tr.mu.Unlock()
	for n := len(fx.tr.seen) - 1; n >= 0; n-- {
		if fx.tr.seen[n].method != "session/ocr_review" {
			continue
		}
		var p ocrRangeParams
		if err := json.Unmarshal([]byte(fx.tr.seen[n].params), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Fatal("session/ocr_review was never called")
	return ocrRangeParams{}
}

// TestFactoryOCRRange covers the range a repair round's OCR run reviews
// (factory OCR D6): an initial review and a new approval review the approved
// range, a same-approval repair reviews from the previous complete review
// head when it is an ancestor, an empty delta is skipped, a non-ancestor or a
// missing object is unavailable, and the distinct approved and OCR ranges are
// both recorded.
func TestFactoryOCRRange(t *testing.T) {
	t.Run("initial review reviews the approved range", func(t *testing.T) {
		root, base, head := ocrShadowRepo(t)
		fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		fx.defaultReviewScript(t)
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("review: %+v, %v", out, err)
		}
		if p := ocrRangeLastRequest(t, fx); p.Base != base || p.Head != head {
			t.Fatalf("ocr range = %s..%s, want the approved %s..%s", p.Base, p.Head, base, head)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateComplete {
			t.Fatalf("ocr run = %+v", run)
		}
		if run.BaseSHA != base || run.HeadSHA != head || run.OCRBaseSHA != "" || run.OCRHeadSHA != "" {
			t.Fatalf("initial run ranges = %+v, want only the approved range recorded", run)
		}
	})

	t.Run("same-approval repair reviews from the previous complete review head", func(t *testing.T) {
		root, shas := ocrRangeRepo(t, "base", "previous", "head")
		base, previous, head := shas[0], shas[1], shas[2]
		round1 := ocrRangeRound(1, 1, base, previous)
		round1.Review = &FactoryReport{Outcome: "complete", HeadSHA: previous, BaseSHA: base, InputsAccessible: true}
		round2 := ocrRangeRound(2, 1, base, head)
		fx := ocrRangeFixture(t, root, base, head,
			[]FactoryRound{round1, round2},
			ocrRangeReview(2, 1, base, head), nil)
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("review: %+v, %v", out, err)
		}
		if p := ocrRangeLastRequest(t, fx); p.Base != previous || p.Head != head {
			t.Fatalf("ocr range = %s..%s, want the repair %s..%s", p.Base, p.Head, previous, head)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateComplete {
			t.Fatalf("ocr run = %+v", run)
		}
		if run.BaseSHA != base || run.HeadSHA != head {
			t.Fatalf("approved range = %s..%s, want %s..%s", run.BaseSHA, run.HeadSHA, base, head)
		}
		if run.OCRBaseSHA != previous || run.OCRHeadSHA != head {
			t.Fatalf("ocr range = %s..%s, want the repair %s..%s", run.OCRBaseSHA, run.OCRHeadSHA, previous, head)
		}
		if out.Report.BaseSHA != base {
			t.Fatalf("report base = %q, want the approved base %q unchanged", out.Report.BaseSHA, base)
		}
	})

	t.Run("previous incomplete review falls back to the approved range", func(t *testing.T) {
		root, shas := ocrRangeRepo(t, "base", "previous", "head")
		base, previous, head := shas[0], shas[1], shas[2]
		round1 := ocrRangeRound(1, 1, base, previous)
		round1.Review = &FactoryReport{Outcome: "needs_input", HeadSHA: previous, BaseSHA: base, InputsAccessible: false}
		round2 := ocrRangeRound(2, 1, base, head)
		fx := ocrRangeFixture(t, root, base, head,
			[]FactoryRound{round1, round2},
			ocrRangeReview(2, 1, base, head), nil)
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("review: %+v, %v", out, err)
		}
		if p := ocrRangeLastRequest(t, fx); p.Base != base || p.Head != head {
			t.Fatalf("ocr range = %s..%s, want the approved %s..%s", p.Base, p.Head, base, head)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateComplete || run.OCRBaseSHA != "" || run.OCRHeadSHA != "" {
			t.Fatalf("ocr run = %+v, want the approved range only", run)
		}
	})

	t.Run("missing object marks the repair unavailable", func(t *testing.T) {
		root, shas := ocrRangeRepo(t, "base", "head")
		base, head := shas[0], shas[1]
		missing := strings.Repeat("c", 40)
		round1 := ocrRangeRound(1, 1, base, missing)
		round1.Review = &FactoryReport{Outcome: "complete", HeadSHA: missing, BaseSHA: base, InputsAccessible: true}
		round2 := ocrRangeRound(2, 1, base, head)
		fx := ocrRangeFixture(t, root, base, head,
			[]FactoryRound{round1, round2},
			ocrRangeReview(2, 1, base, head), nil)
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("review: %+v, %v", out, err)
		}
		if n := fx.calls("session/ocr_review"); n != 0 {
			t.Fatalf("ocr invocations = %d, want 0 for a missing repair base", n)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateUnavailable || run.ReasonCode != "base_unavailable" {
			t.Fatalf("ocr run = %+v, want unavailable base_unavailable", run)
		}
	})

	t.Run("identical heads skip the empty delta", func(t *testing.T) {
		root, shas := ocrRangeRepo(t, "base", "head")
		base, head := shas[0], shas[1]
		round1 := ocrRangeRound(1, 1, base, head)
		round1.Review = &FactoryReport{Outcome: "complete", HeadSHA: head, BaseSHA: base, InputsAccessible: true}
		round2 := ocrRangeRound(2, 1, base, head)
		fx := ocrRangeFixture(t, root, base, head,
			[]FactoryRound{round1, round2},
			ocrRangeReview(2, 1, base, head), nil)
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("review: %+v, %v", out, err)
		}
		if n := fx.calls("session/ocr_review"); n != 0 {
			t.Fatalf("ocr invocations = %d, want 0 for an empty delta", n)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateSkipped || run.ReasonCode != "empty_delta" {
			t.Fatalf("ocr run = %+v, want skipped empty_delta", run)
		}
	})

	t.Run("restack without ancestry marks the repair unavailable", func(t *testing.T) {
		root, base, previous, head := ocrRangeDivergedRepo(t)
		round1 := ocrRangeRound(1, 1, base, previous)
		round1.Review = &FactoryReport{Outcome: "complete", HeadSHA: previous, BaseSHA: base, InputsAccessible: true}
		round2 := ocrRangeRound(2, 1, base, head)
		fx := ocrRangeFixture(t, root, base, head,
			[]FactoryRound{round1, round2},
			ocrRangeReview(2, 1, base, head), nil)
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("review: %+v, %v", out, err)
		}
		if n := fx.calls("session/ocr_review"); n != 0 {
			t.Fatalf("ocr invocations = %d, want 0 for a non-ancestor repair base", n)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateUnavailable || run.ReasonCode != "not_ancestor" {
			t.Fatalf("ocr run = %+v, want unavailable not_ancestor", run)
		}
	})

	t.Run("new approval ignores the previous approval's review head", func(t *testing.T) {
		root, shas := ocrRangeRepo(t, "base", "previous", "head")
		base, previous, head := shas[0], shas[1], shas[2]
		round1 := ocrRangeRound(1, 1, base, previous)
		round1.Review = &FactoryReport{Outcome: "complete", HeadSHA: previous, BaseSHA: base, InputsAccessible: true}
		round2 := ocrRangeRound(2, 2, base, head)
		fx := ocrRangeFixture(t, root, base, head,
			[]FactoryRound{round1, round2},
			ocrRangeReview(2, 2, base, head),
			func(approvals []FactoryApproval) []FactoryApproval {
				next := approvals[0]
				next.Revision = 2
				next.Plan = "approved plan, amended\n"
				next.PlanHash = FactoryPlanHash(next.Plan, next.Spec)
				return append(approvals, next)
			})
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("review: %+v, %v", out, err)
		}
		if p := ocrRangeLastRequest(t, fx); p.Base != base || p.Head != head {
			t.Fatalf("ocr range = %s..%s, want the new approval's %s..%s", p.Base, p.Head, base, head)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateComplete || run.OCRBaseSHA != "" || run.OCRHeadSHA != "" {
			t.Fatalf("ocr run = %+v, want the approved range only", run)
		}
	})

	t.Run("stacked base reviews the approved stacked range", func(t *testing.T) {
		root, shas := ocrRangeRepo(t, "need", "stacked", "head")
		need, stacked, head := shas[0], shas[1], shas[2]
		round1 := ocrRangeRound(1, 1, stacked, head)
		fx := ocrRangeFixture(t, root, stacked, head,
			[]FactoryRound{round1},
			ocrRangeReview(1, 1, stacked, head), nil)
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("review: %+v, %v", out, err)
		}
		if p := ocrRangeLastRequest(t, fx); p.Base != stacked || p.Head != head {
			t.Fatalf("ocr range = %s..%s, want the stacked approved %s..%s", p.Base, p.Head, stacked, head)
		}
		if p := ocrRangeLastRequest(t, fx); p.Base == need {
			t.Fatalf("ocr range = %s..%s, want the stacked base, not the need %s", p.Base, p.Head, need)
		}
		run := fx.ocrRun(t)
		if run == nil || run.State != factoryOCRStateComplete {
			t.Fatalf("ocr run = %+v", run)
		}
	})
}
