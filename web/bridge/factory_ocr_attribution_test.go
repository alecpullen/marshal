package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func ocrAttribAssistedConfig() *FactoryOCRConfig {
	cfg := ocrShadowConfig()
	cfg.Mode = factoryOCRModeAssisted
	return cfg
}

func ocrAttribFinding(id, severity, path, explanation string) map[string]any {
	return map[string]any{
		"id": id, "severity": severity, "category": "bug",
		"path": path, "startLine": 1, "endLine": 1, "explanation": explanation,
	}
}

func ocrAttribResult(base, head string, findings ...map[string]any) json.RawMessage {
	paths := make([]string, 0, len(findings))
	for _, f := range findings {
		if p, _ := f["path"].(string); p != "" {
			paths = append(paths, p)
		}
	}
	raw, _ := json.Marshal(map[string]any{
		"state": "complete", "runId": "run-1", "engineVersion": "0.1.0",
		"provider": "local", "model": "qwen3-coder",
		"coverage": map[string]any{"selected": len(paths), "completed": len(paths), "completedPaths": paths},
		"findings": findings,
	})
	return raw
}

func ocrAttribSynth(findings []factorySynthFinding, disps []FactoryOCRDisposition) factorySynthResponse {
	accessible := true
	return factorySynthResponse{
		Outcome: "complete", Summary: "reviewed",
		InputsAccessible: &accessible,
		Findings:         findings,
		OCRDispositions:  disps,
	}
}

// TestOCRAttribution covers the bridge's validation and resolution of OCR
// adjudications in assisted mode (factory OCR D5): duplicate and unknown ids,
// missing dispositions, repeated titles, dropped empty nits, recovered
// synthesis, capped severity separate from OCR severity, old replies and
// earlier round references.
func TestOCRAttribution(t *testing.T) {
	root, base, head := ocrShadowRepo(t)

	t.Run("duplicate, unknown and missing ids stay visibly unverified", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, ocrAttribAssistedConfig())
		fx.defaultReviewScript(t)
		fx.tr.results["session/ocr_review"] = ocrAttribResult(base, head,
			ocrAttribFinding("f1", "high", "a.go", "one"),
			ocrAttribFinding("f2", "low", "b.go", "two"),
			ocrAttribFinding("f3", "medium", "c.go", "three"),
		)
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			return ocrAttribSynth(
				[]factorySynthFinding{{Severity: "blocking", Title: "bug", Path: "a.go", Line: 1}},
				[]FactoryOCRDisposition{
					{RunID: "run-1", EvidenceID: "f1", Status: "confirmed", Reason: "verified in source", Finding: 1},
					{RunID: "run-1", EvidenceID: "f1", Status: "dismissed", Reason: "changed my mind"},
					{RunID: "run-1", EvidenceID: "f3", Status: "confirmed", Reason: "stale reference", Finding: 9},
					{RunID: "run-1", EvidenceID: "zz", Status: "confirmed", Reason: "invented id", Finding: 1},
				}), nil
		}
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("review: %+v, %v", out, err)
		}
		disps := out.Report.OCRDispositions
		if len(disps) != 3 {
			t.Fatalf("dispositions = %+v, want the three supplied ids", disps)
		}
		for _, d := range disps {
			if d.Status != "unverified" || d.Finding != 0 {
				t.Fatalf("disposition = %+v, want visibly unverified with no finding", d)
			}
		}
		if disps[1].EvidenceID != "f2" || disps[1].Reason != "no disposition recorded" {
			t.Fatalf("missing disposition = %+v", disps[1])
		}
		for _, d := range disps {
			if d.EvidenceID == "zz" {
				t.Fatal("an unsupplied evidence id was kept")
			}
		}
		stored := fx.latest(t)
		if stored.ID != fx.item.ID {
			t.Fatalf("stored item = %+v", stored.ID)
		}
		if len(out.Report.Findings) != 1 || out.Report.Findings[0].Severity != "blocking" {
			t.Fatalf("findings were changed by attribution: %+v", out.Report.Findings)
		}
	})

	t.Run("repeated titles and dropped empty nits keep the retained finding", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, ocrAttribAssistedConfig())
		fx.defaultReviewScript(t)
		fx.tr.results["session/ocr_review"] = ocrAttribResult(base, head,
			ocrAttribFinding("f1", "high", "a.go", "one"),
			ocrAttribFinding("f2", "low", "b.go", "two"),
			ocrAttribFinding("f3", "medium", "c.go", "three"),
		)
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			return ocrAttribSynth(
				[]factorySynthFinding{
					{Severity: "nit", Title: "", Path: "a.go"},
					{Severity: "should-fix", Title: "Same title", Path: "b.go"},
					{Severity: "should-fix", Title: "Same title", Path: "c.go"},
				},
				[]FactoryOCRDisposition{
					{RunID: "run-1", EvidenceID: "f1", Status: "confirmed", Reason: "verified", Finding: 3},
					{RunID: "run-1", EvidenceID: "f2", Status: "duplicate", Reason: "same issue", Finding: 2},
					{RunID: "run-1", EvidenceID: "f3", Status: "confirmed", Reason: "points at a dropped nit", Finding: 1},
				}), nil
		}
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("review: %+v, %v", out, err)
		}
		if len(out.Report.Findings) != 2 {
			t.Fatalf("findings = %+v, want the nameless nit dropped", out.Report.Findings)
		}
		for _, f := range out.Report.Findings {
			if f.Title != "Same title" || f.Severity != "should-fix" {
				t.Fatalf("finding = %+v, want the repeated titles and Marshal severity preserved", f)
			}
		}
		disps := out.Report.OCRDispositions
		if len(disps) != 3 {
			t.Fatalf("dispositions = %+v", disps)
		}
		if disps[0].EvidenceID != "f1" || disps[0].Status != "confirmed" || disps[0].Finding != 2 {
			t.Fatalf("f1 disposition = %+v, want finding 2 (c.go)", disps[0])
		}
		if out.Report.Findings[disps[0].Finding-1].Path != "c.go" {
			t.Fatalf("f1 resolved to %+v, want c.go", out.Report.Findings[disps[0].Finding-1])
		}
		if disps[1].EvidenceID != "f2" || disps[1].Status != "duplicate" || disps[1].Finding != 1 {
			t.Fatalf("f2 disposition = %+v, want finding 1 (b.go)", disps[1])
		}
		if out.Report.Findings[disps[1].Finding-1].Path != "b.go" {
			t.Fatalf("f2 resolved to %+v, want b.go", out.Report.Findings[disps[1].Finding-1])
		}
		if disps[2].EvidenceID != "f3" || disps[2].Status != "unverified" || disps[2].Finding != 0 {
			t.Fatalf("dropped-nit disposition = %+v, want unverified", disps[2])
		}
	})

	t.Run("capped severity stays separate from OCR severity", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, ocrAttribAssistedConfig())
		fx.defaultReviewScript(t)
		fx.tr.results["session/ocr_review"] = ocrAttribResult(base, head,
			ocrAttribFinding("f1", "critical", "a.go", "one"),
		)
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			return ocrAttribSynth(
				[]factorySynthFinding{{Severity: "should-fix", Title: "bug", Path: "a.go", Line: 1}},
				[]FactoryOCRDisposition{
					{RunID: "run-1", EvidenceID: "f1", Status: "confirmed", Reason: "verified", Finding: 1},
				}), nil
		}
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("review: %+v, %v", out, err)
		}
		if out.Report.Findings[0].Severity != "should-fix" {
			t.Fatalf("finding severity = %q, want the reviewer's should-fix", out.Report.Findings[0].Severity)
		}
		if len(out.Report.OCRDispositions) != 1 || out.Report.OCRDispositions[0].Status != "confirmed" {
			t.Fatalf("dispositions = %+v", out.Report.OCRDispositions)
		}
		run := fx.ocrRun(t)
		if run == nil || len(run.Findings) != 1 || run.Findings[0].Severity != "critical" {
			t.Fatalf("OCR severity = %+v, want its own critical kept separate", run)
		}

		// An unknown Marshal severity still rejects the review even when an
		// OCR disposition confirms a finding; attribution never rescues it.
		bad := newOCRShadowFixture(t, root, base, head, ocrAttribAssistedConfig())
		bad.defaultReviewScript(t)
		bad.tr.results["session/ocr_review"] = ocrAttribResult(base, head,
			ocrAttribFinding("f1", "high", "a.go", "one"),
		)
		bad.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			return ocrAttribSynth(
				[]factorySynthFinding{{Severity: "critical", Title: "bug", Path: "a.go", Line: 1}},
				[]FactoryOCRDisposition{
					{RunID: "run-1", EvidenceID: "f1", Status: "confirmed", Reason: "verified", Finding: 1},
				}), nil
		}
		if out, err := bad.run(context.Background()); err == nil {
			t.Fatalf("an invalid finding severity was accepted: %+v", out)
		}
	})

	t.Run("recovered synthesis resolves dispositions against retained findings", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, ocrAttribAssistedConfig())
		fx.defaultReviewScript(t)
		seeded := factoryOCRTestComplete("review-1")
		seeded.BaseSHA, seeded.HeadSHA = base, head
		seeded.Profile, seeded.Digest = "local", factoryOCRTestDigest('a')
		seeded.RunID = "run-recovered"
		seeded.Findings = []FactoryOCRFinding{{
			ID: "f1", Severity: "high", Category: "bug", Path: "a.go",
			StartLine: 1, EndLine: 1, Explanation: "recovered defect",
		}}
		seeded.Coverage = &FactoryOCRCoverage{Selected: 1, Completed: 1, CompletedPaths: []string{"a.go"}}
		current := fx.latest(t)
		updated, err := fx.store.Update(current.ID, "seed-ocr-attrib", current.Version, json.RawMessage(`{"seed":"ocr-attrib"}`), func(dst *FactoryItem) error {
			dst.Rounds[0].OCRRun = &seeded
			return nil
		}, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		fx.item = updated
		fx.effect = updated.Effects[0]
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			return ocrAttribSynth(
				[]factorySynthFinding{{Severity: "blocking", Title: "bug", Path: "a.go", Line: 1}},
				[]FactoryOCRDisposition{
					{RunID: "run-recovered", EvidenceID: "f1", Status: "confirmed", Reason: "verified", Finding: 1},
				}), nil
		}
		report, _, err := fx.workers.synthesizeRecoveredReport(context.Background(), fx.item, fx.effect, fx.worker, "reviewed text")
		if err != nil {
			t.Fatalf("recovered synthesis: %v", err)
		}
		if len(fx.synth) != 1 {
			t.Fatalf("recovered synthesis sent %d requests, want 1", len(fx.synth))
		}
		ctx := fx.synth[0].OCRContext
		if ctx == nil || ctx.RunID != "run-recovered" || len(ctx.EvidenceIDs) != 1 || ctx.EvidenceIDs[0] != "f1" {
			t.Fatalf("recovered synthesis OCR context = %+v", ctx)
		}
		if len(report.OCRDispositions) != 1 || report.OCRDispositions[0].Status != "confirmed" || report.OCRDispositions[0].Finding != 1 {
			t.Fatalf("recovered dispositions = %+v", report.OCRDispositions)
		}
	})

	t.Run("old replies without dispositions become unverified and stay bytes", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, ocrAttribAssistedConfig())
		fx.defaultReviewScript(t)
		fx.tr.results["session/ocr_review"] = ocrAttribResult(base, head,
			ocrAttribFinding("f1", "high", "a.go", "one"),
		)
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			// An older synthesizer that never names ocrDispositions.
			return ocrAttribSynth(
				[]factorySynthFinding{{Severity: "blocking", Title: "bug", Path: "a.go", Line: 1}},
				nil), nil
		}
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("review: %+v, %v", out, err)
		}
		disps := out.Report.OCRDispositions
		if len(disps) != 1 || disps[0].EvidenceID != "f1" || disps[0].Status != "unverified" {
			t.Fatalf("old reply dispositions = %+v, want the supplied id unverified", disps)
		}
		if disps[0].Reason != "no disposition recorded" {
			t.Fatalf("old reply disposition reason = %q", disps[0].Reason)
		}
		// A report with no dispositions keeps its bytes: the field is omitted.
		raw, err := json.Marshal(FactoryReport{OperationID: "review-1", Outcome: "complete", Summary: "reviewed"})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), "ocrDispositions") {
			t.Fatalf("an old report gained ocrDispositions: %s", raw)
		}
	})

	t.Run("earlier round references never resolve to another round", func(t *testing.T) {
		effect := FactoryEffect{
			ID: "review-2", Kind: "review", Status: "dispatched", WorkerRole: "reviewer",
			Round: 2, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head2",
		}
		ocr := &factorySynthOCRContext{RunID: "run-2", EvidenceIDs: []string{"f1", "f2"}}
		res := ocrAttribSynth(
			[]factorySynthFinding{
				{Severity: "blocking", Title: "current defect", Path: "a.go", Line: 1},
				{Severity: "nit", Title: "current nit", Path: "b.go", Line: 2},
			},
			[]FactoryOCRDisposition{
				{RunID: "run-2", EvidenceID: "f1", Status: "confirmed", Reason: "verified", Finding: 1},
				{RunID: "run-2", EvidenceID: "f2", Status: "confirmed", Reason: "earlier round's finding", Finding: 3},
			})
		report, err := factoryReportFromSynthesisOCR(res, effect, "reviewer", "", ocr)
		if err != nil {
			t.Fatalf("synthesis: %v", err)
		}
		disps := report.OCRDispositions
		if len(disps) != 2 {
			t.Fatalf("dispositions = %+v", disps)
		}
		if disps[0].EvidenceID != "f1" || disps[0].Finding != 1 || disps[0].Status != "confirmed" {
			t.Fatalf("f1 disposition = %+v, want the retained finding 1", disps[0])
		}
		if disps[1].EvidenceID != "f2" || disps[1].Finding != 0 || disps[1].Status != "unverified" {
			t.Fatalf("f2 disposition = %+v, want unverified; an earlier round's finding is not a retained finding", disps[1])
		}
		// No supplied ids means no attribution is stored at all.
		plain, err := factoryReportFromSynthesisOCR(res, effect, "reviewer", "", nil)
		if err != nil {
			t.Fatalf("synthesis without context: %v", err)
		}
		if plain.OCRDispositions != nil {
			t.Fatalf("dispositions stored without a context: %+v", plain.OCRDispositions)
		}
	})

	t.Run("shadow isolation keeps attribution out of synthesis and report", func(t *testing.T) {
		fx := newOCRShadowFixture(t, root, base, head, ocrShadowConfig())
		fx.defaultReviewScript(t)
		fx.tr.results["session/ocr_review"] = ocrAttribResult(base, head,
			ocrAttribFinding("f1", "high", "a.go", "one"),
		)
		fx.answer = func(factorySynthRequest) (factorySynthResponse, error) {
			return ocrAttribSynth(
				[]factorySynthFinding{{Severity: "blocking", Title: "bug", Path: "a.go", Line: 1}},
				[]FactoryOCRDisposition{
					{RunID: "run-1", EvidenceID: "f1", Status: "confirmed", Reason: "verified", Finding: 1},
				}), nil
		}
		out, err := fx.run(context.Background())
		if err != nil || out.Report == nil {
			t.Fatalf("shadow review: %+v, %v", out, err)
		}
		if len(fx.synth) == 0 || fx.synth[0].OCRContext != nil {
			t.Fatalf("shadow synthesis carried an OCR context: %+v", fx.synth)
		}
		if out.Report.OCRDispositions != nil {
			t.Fatalf("shadow report carried dispositions: %+v", out.Report.OCRDispositions)
		}
	})
}
