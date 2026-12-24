package ocr

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

const (
	testBase      = "1111111111111111111111111111111111111111"
	testMergeBase = "2222222222222222222222222222222222222222"
	testHead      = "3333333333333333333333333333333333333333"
	testOther     = "4444444444444444444444444444444444444444"
)

func testRequest() Request {
	return Request{
		Base:      testBase,
		Head:      testHead,
		MergeBase: testMergeBase,
		Profile: Profile{
			Version:  "1.0.0",
			Provider: "local",
			Model:    "test-model",
		},
	}
}

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return raw
}

func wantCode(t *testing.T, err error, want Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error code %q, got nil", want)
	}
	if got := CodeOf(err); got != want {
		t.Fatalf("error code = %q (%v), want %q", got, err, want)
	}
}

func TestDecodeRange(t *testing.T) {
	t.Run("complete with zero findings", func(t *testing.T) {
		res, err := DecodeRange(loadFixture(t, "complete_zero.json"), testRequest(), 0)
		if err != nil {
			t.Fatalf("DecodeRange: %v", err)
		}
		if res.State != StateComplete {
			t.Fatalf("state = %q, want complete", res.State)
		}
		if res.RunID != "run-1" || res.EngineVersion != "1.0.0" || res.Provider != "local" || res.Model != "test-model" {
			t.Fatalf("identity = %+v", res)
		}
		if res.SessionID != "run-1" || res.ElapsedMS != 1000 {
			t.Fatalf("session/elapsed = %q/%d", res.SessionID, res.ElapsedMS)
		}
		if res.Coverage.Selected != 1 || res.Coverage.Completed != 1 || res.Coverage.Failed != 0 || res.Coverage.Excluded != 0 {
			t.Fatalf("coverage = %+v", res.Coverage)
		}
		if len(res.Findings) != 0 {
			t.Fatalf("findings = %+v, want none", res.Findings)
		}
		if res.Usage.TotalTokens != 120 || res.Usage.InputTokens != 100 || res.Usage.OutputTokens != 20 {
			t.Fatalf("usage = %+v", res.Usage)
		}
		if res.Truncated {
			t.Fatal("truncated set on a complete result")
		}
	})

	t.Run("engine version and provider share the bridge bounds", func(t *testing.T) {
		// A host profile and result at the exact shared bounds (128 engine
		// version, 64 provider) are valid: profile validation accepts them
		// and the result sanitizer must not clip them.
		version := strings.Repeat("v", maxEngineVersionBytes)
		provider := strings.Repeat("p", maxProviderBytes)
		raw := strings.ReplaceAll(
			string(loadFixture(t, "complete_zero.json")),
			`"provider": "local"`,
			fmt.Sprintf(`"provider": %q`, provider),
		)
		raw = strings.Replace(raw,
			`"ocr_version": "1.0.0"`,
			fmt.Sprintf(`"ocr_version": %q`, version),
			1,
		)
		req := testRequest()
		req.Profile.Version = version
		req.Profile.Provider = provider
		req.Profile.Endpoint = "http://127.0.0.1:11434"
		if err := validateProfileFields(req.Profile); err != nil {
			t.Fatalf("a profile at the shared bounds is invalid: %v", err)
		}
		res, err := DecodeRange([]byte(raw), req, 0)
		if err != nil {
			t.Fatalf("DecodeRange: %v", err)
		}
		if res.EngineVersion != version {
			t.Fatalf("engineVersion clipped to %d bytes, want the full %d", len(res.EngineVersion), maxEngineVersionBytes)
		}
		if res.Provider != provider {
			t.Fatalf("provider clipped to %d bytes, want the full %d", len(res.Provider), maxProviderBytes)
		}
		if res.Truncated {
			t.Fatal("a result at the aligned bound was marked truncated")
		}
		if maxEngineVersionBytes != 128 || maxProviderBytes != 64 {
			t.Fatalf("host bounds %d/%d disagree with the bridge's 128/64",
				maxEngineVersionBytes, maxProviderBytes)
		}
	})

	t.Run("complete with multiple findings", func(t *testing.T) {
		res, err := DecodeRange(loadFixture(t, "complete_multiple.json"), testRequest(), 0)
		if err != nil {
			t.Fatalf("DecodeRange: %v", err)
		}
		if res.State != StateComplete || res.Coverage.Selected != 2 || res.Coverage.Completed != 2 {
			t.Fatalf("result = %+v", res)
		}
		if len(res.Findings) != 2 {
			t.Fatalf("findings = %d, want 2", len(res.Findings))
		}
		f0, f1 := res.Findings[0], res.Findings[1]
		if f0.ID != "run-2:1" || f1.ID != "run-2:2" {
			t.Fatalf("ids = %q, %q; want run-2:1, run-2:2", f0.ID, f1.ID)
		}
		if f0.Severity != SeverityHigh || f0.Category != "bug" || f0.Path != "app/main.go" {
			t.Fatalf("finding 0 = %+v", f0)
		}
		if f0.StartLine != 10 || f0.EndLine != 12 {
			t.Fatalf("finding 0 lines = %d-%d", f0.StartLine, f0.EndLine)
		}
		if f0.Explanation != "Concurrent map access without a lock." {
			t.Fatalf("finding 0 explanation = %q", f0.Explanation)
		}
		if strings.Contains(f0.Explanation, "internal reasoning") {
			t.Fatal("thinking leaked into evidence")
		}
		if f1.Severity != SeverityMedium || f1.StartLine != 4 || f1.EndLine != 4 {
			t.Fatalf("finding 1 = %+v", f1)
		}
		// IDs are deterministic for identical input.
		res2, err := DecodeRange(loadFixture(t, "complete_multiple.json"), testRequest(), 0)
		if err != nil {
			t.Fatalf("second DecodeRange: %v", err)
		}
		if res2.Findings[0].ID != f0.ID || res2.Findings[1].ID != f1.ID {
			t.Fatal("finding IDs are not deterministic")
		}
	})

	t.Run("failed with output", func(t *testing.T) {
		res, err := DecodeRange(loadFixture(t, "failed_output.json"), testRequest(), 1)
		if err != nil {
			t.Fatalf("DecodeRange: %v", err)
		}
		if res.State != StateFailed {
			t.Fatalf("state = %q, want failed", res.State)
		}
		if res.ReasonCode != CodeTimeout {
			t.Fatalf("reason code = %q, want timeout", res.ReasonCode)
		}
		if len(res.Findings) != 1 || res.Coverage.Failed != 1 {
			t.Fatalf("result = %+v", res)
		}
		if len(res.Coverage.FailedItems) != 1 || res.Coverage.FailedItems[0].Classification != "timeout" {
			t.Fatalf("failed items = %+v", res.Coverage.FailedItems)
		}
		// A failed manifest with exit 0 is inconsistent.
		_, err = DecodeRange(loadFixture(t, "failed_output.json"), testRequest(), 0)
		wantCode(t, err, CodeInconsistentOutput)
	})

	t.Run("skipped", func(t *testing.T) {
		res, err := DecodeRange(loadFixture(t, "skipped.json"), testRequest(), 0)
		if err != nil {
			t.Fatalf("DecodeRange: %v", err)
		}
		if res.State != StateSkipped {
			t.Fatalf("state = %q, want skipped", res.State)
		}
		if res.Coverage.Selected != 0 || len(res.Findings) != 0 {
			t.Fatalf("result = %+v", res)
		}
		if res.Coverage.Excluded != 1 || len(res.Coverage.ExcludedPaths) != 1 || res.Coverage.ExcludedPaths[0] != "vendor/lib.go" {
			t.Fatalf("excluded = %+v", res.Coverage)
		}
	})

	t.Run("budget partial", func(t *testing.T) {
		res, err := DecodeRange(loadFixture(t, "partial_budget.json"), testRequest(), 0)
		if err != nil {
			t.Fatalf("DecodeRange: %v", err)
		}
		if res.State != StatePartial {
			t.Fatalf("state = %q, want partial", res.State)
		}
		if len(res.Findings) != 1 {
			t.Fatalf("findings = %d, want 1", len(res.Findings))
		}
		if !res.Usage.BudgetExceeded {
			t.Fatal("budget_exceeded not recorded")
		}
		if len(res.Coverage.FailedItems) != 1 || res.Coverage.FailedItems[0].Classification != "budget" {
			t.Fatalf("failed items = %+v", res.Coverage.FailedItems)
		}
		// A budget-only partial exits zero; a non-budget partial exits one.
		_, err = DecodeRange(loadFixture(t, "partial_budget.json"), testRequest(), 1)
		wantCode(t, err, CodeInconsistentOutput)
	})

	t.Run("partial exit code uses full failed list beyond sample", func(t *testing.T) {
		// maxSampleItems+1 failed items: the bounded FailedItems sample holds
		// only the first maxSampleItems (all budget) while the last is a
		// provider failure, which upstream reports with exit 1.
		loadMany := func() []byte {
			var doc map[string]any
			if err := json.Unmarshal(loadFixture(t, "partial_many_failed.json"), &doc); err != nil {
				t.Fatal(err)
			}
			cov := doc["manifest"].(map[string]any)["coverage"].(map[string]any)
			selected := cov["selected"].([]any)
			failed := cov["failed"].([]any)
			for _, fi := range failed {
				fi.(map[string]any)["classification"] = "budget"
			}
			for len(failed) < maxSampleItems+1 {
				n := len(failed)
				id := fmt.Sprintf("extra-%d", n)
				path := fmt.Sprintf("app/x%02d.go", n)
				selected = append(selected, map[string]any{"item_id": id, "path": path})
				failed = append(failed, map[string]any{
					"item_id": id, "path": path, "classification": "budget", "reason": "token budget reached",
				})
			}
			failed[len(failed)-1].(map[string]any)["classification"] = "provider"
			cov["selected"] = selected
			cov["failed"] = failed
			raw, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			return raw
		}
		res, err := DecodeRange(loadMany(), testRequest(), 1)
		if err != nil {
			t.Fatalf("DecodeRange: %v", err)
		}
		if res.State != StatePartial || res.Coverage.Failed != maxSampleItems+1 {
			t.Fatalf("result = %+v", res)
		}
		if len(res.Coverage.FailedItems) != maxSampleItems {
			t.Fatalf("failed sample = %d, want %d", len(res.Coverage.FailedItems), maxSampleItems)
		}
		if !res.Truncated {
			t.Fatal("truncation not marked for clipped failed sample")
		}
		// Exit 0 must be rejected even though the sampled failures are all
		// budget: the non-budget failure beyond the sample requires exit 1.
		_, err = DecodeRange(loadMany(), testRequest(), 0)
		if err == nil {
			t.Fatal("DecodeRange accepted exit 0 for a partial with a non-budget failure beyond the sample")
		}
		wantCode(t, err, CodeInconsistentOutput)

		// When every failed item is budget, exit 0 is accepted and exit 1 rejected.
		allBudget := strings.Replace(
			string(loadMany()),
			`"classification":"provider"`,
			`"classification":"budget"`,
			1,
		)
		res, err = DecodeRange([]byte(allBudget), testRequest(), 0)
		if err != nil {
			t.Fatalf("DecodeRange all-budget: %v", err)
		}
		if res.State != StatePartial {
			t.Fatalf("state = %q, want partial", res.State)
		}
		_, err = DecodeRange([]byte(allBudget), testRequest(), 1)
		wantCode(t, err, CodeInconsistentOutput)
	})

	t.Run("missing manifest", func(t *testing.T) {
		res, err := DecodeRange(loadFixture(t, "missing_manifest.json"), testRequest(), 0)
		wantCode(t, err, CodeMissingManifest)
		if res.State != StateUnavailable {
			t.Fatalf("state = %q, want unavailable", res.State)
		}
		if len(res.Findings) != 0 {
			t.Fatal("findings survived a missing manifest")
		}
	})

	t.Run("unknown version", func(t *testing.T) {
		res, err := DecodeRange(loadFixture(t, "unknown_version.json"), testRequest(), 0)
		wantCode(t, err, CodeUnsupportedVersion)
		if res.State != StateUnavailable {
			t.Fatalf("state = %q, want unavailable", res.State)
		}
	})

	t.Run("swapped head", func(t *testing.T) {
		_, err := DecodeRange(loadFixture(t, "swapped_head.json"), testRequest(), 0)
		wantCode(t, err, CodeIdentityMismatch)
	})

	t.Run("wrong merge base", func(t *testing.T) {
		_, err := DecodeRange(loadFixture(t, "wrong_merge_base.json"), testRequest(), 0)
		wantCode(t, err, CodeIdentityMismatch)
	})

	t.Run("mismatched model", func(t *testing.T) {
		_, err := DecodeRange(loadFixture(t, "mismatched_model.json"), testRequest(), 0)
		wantCode(t, err, CodeIdentityMismatch)
	})

	t.Run("unknown severity stays explicit", func(t *testing.T) {
		raw := strings.Replace(string(loadFixture(t, "complete_multiple.json")), `"severity": "high"`, `"severity": "blocker"`, 1)
		res, err := DecodeRange([]byte(raw), testRequest(), 0)
		if err != nil {
			t.Fatalf("DecodeRange: %v", err)
		}
		if res.Findings[0].Severity != SeverityUnknown {
			t.Fatalf("severity = %q, want unknown", res.Findings[0].Severity)
		}
	})

	t.Run("invalid finding paths are discarded", func(t *testing.T) {
		for _, bad := range []string{"../escape.go", "/abs/main.go", `app\main.go`, "app//main.go", "C:/x.go"} {
			raw := strings.Replace(
				string(loadFixture(t, "complete_multiple.json")),
				`"path": "app/main.go",
      "content": "Concurrent`,
				fmt.Sprintf(`"path": %q,
      "content": "Concurrent`, bad),
				1,
			)
			res, err := DecodeRange([]byte(raw), testRequest(), 0)
			if err != nil {
				t.Fatalf("bad path %q: DecodeRange: %v", bad, err)
			}
			if len(res.Findings) != 1 {
				t.Fatalf("bad path %q: findings = %d, want 1 (malformed finding discarded)", bad, len(res.Findings))
			}
			if res.Findings[0].Path != "app/util.go" {
				t.Fatalf("bad path %q: kept path %q", bad, res.Findings[0].Path)
			}
		}
	})

	t.Run("finding outside selected coverage is discarded", func(t *testing.T) {
		raw := strings.Replace(
			string(loadFixture(t, "complete_multiple.json")),
			`"path": "app/main.go",
      "content": "Concurrent`,
			`"path": "other/file.go",
      "content": "Concurrent`,
			1,
		)
		res, err := DecodeRange([]byte(raw), testRequest(), 0)
		if err != nil {
			t.Fatalf("DecodeRange: %v", err)
		}
		if len(res.Findings) != 1 || res.Findings[0].Path != "app/util.go" {
			t.Fatalf("findings = %+v, want only app/util.go", res.Findings)
		}
	})

	t.Run("unsafe path in manifest coverage is rejected", func(t *testing.T) {
		raw := strings.Replace(
			string(loadFixture(t, "complete_zero.json")),
			`{"item_id": "item-1", "path": "app/main.go"}`,
			`{"item_id": "item-1", "path": "../main.go"}`,
			1,
		)
		_, err := DecodeRange([]byte(raw), testRequest(), 0)
		wantCode(t, err, CodeUnsafePath)
	})

	t.Run("inconsistent status is rejected", func(t *testing.T) {
		raw := strings.Replace(string(loadFixture(t, "partial_budget.json")), `"status": "partial"`, `"status": "complete"`, 1)
		_, err := DecodeRange([]byte(raw), testRequest(), 0)
		wantCode(t, err, CodeInconsistentOutput)

		raw = strings.Replace(string(loadFixture(t, "partial_budget.json")), `"terminal_state": "partial"`, `"terminal_state": "complete"`, 1)
		_, err = DecodeRange([]byte(raw), testRequest(), 0)
		wantCode(t, err, CodeInconsistentOutput)
	})

	t.Run("malformed counts are rejected", func(t *testing.T) {
		raw := strings.Replace(string(loadFixture(t, "complete_multiple.json")), `"input_tokens": 400`, `"input_tokens": -1`, 1)
		_, err := DecodeRange([]byte(raw), testRequest(), 0)
		wantCode(t, err, CodeInvalidOutput)

		raw = strings.Replace(string(loadFixture(t, "complete_multiple.json")), `"comments": 2,`, `"comments": 3,`, 1)
		_, err = DecodeRange([]byte(raw), testRequest(), 0)
		wantCode(t, err, CodeInvalidOutput)

		raw = strings.Replace(
			string(loadFixture(t, "complete_zero.json")),
			`"completed": [
        {"item_id": "item-1", "path": "app/main.go"}
      ],`,
			`"completed": [],`,
			1,
		)
		_, err = DecodeRange([]byte(raw), testRequest(), 0)
		wantCode(t, err, CodeInvalidOutput)
	})

	t.Run("truncated output is rejected", func(t *testing.T) {
		raw := append(loadFixture(t, "complete_zero.json"), []byte(`{"extra":true}`)...)
		_, err := DecodeRange(raw, testRequest(), 0)
		wantCode(t, err, CodeInvalidOutput)
	})

	t.Run("findings and evidence are bounded", func(t *testing.T) {
		var b strings.Builder
		b.WriteString(`[`)
		for i := 0; i < 45; i++ {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `{"path":"app/main.go","content":"finding %d","start_line":%d,"end_line":%d,"category":"bug","severity":"low"}`, i, i+1, i+1)
		}
		b.WriteString(`]`)
		raw := strings.Replace(string(loadFixture(t, "complete_zero.json")), `"comments": []`, `"comments": `+b.String(), 1)
		raw = strings.Replace(raw, `"comments": 0`, `"comments": 45`, 1)
		res, err := DecodeRange([]byte(raw), testRequest(), 0)
		if err != nil {
			t.Fatalf("DecodeRange: %v", err)
		}
		if len(res.Findings) != MaxFindings {
			t.Fatalf("findings = %d, want %d", len(res.Findings), MaxFindings)
		}
		if !res.Truncated {
			t.Fatal("truncation not marked")
		}
		if res.Findings[0].ID != "run-1:1" || res.Findings[MaxFindings-1].ID != fmt.Sprintf("run-1:%d", MaxFindings) {
			t.Fatalf("finding ids = %q .. %q", res.Findings[0].ID, res.Findings[MaxFindings-1].ID)
		}

		big := strings.Repeat("a", 50*1024)
		comments := fmt.Sprintf(`[{"path":"app/main.go","content":%q,"start_line":1,"end_line":1,"category":"bug","severity":"low"},{"path":"app/main.go","content":%q,"start_line":2,"end_line":2,"category":"bug","severity":"low"}]`, big, big)
		raw = strings.Replace(string(loadFixture(t, "complete_zero.json")), `"comments": []`, `"comments": `+comments, 1)
		raw = strings.Replace(raw, `"comments": 0`, `"comments": 2`, 1)
		res, err = DecodeRange([]byte(raw), testRequest(), 0)
		if err != nil {
			t.Fatalf("DecodeRange big evidence: %v", err)
		}
		if !res.Truncated {
			t.Fatal("evidence truncation not marked")
		}
		total := 0
		for _, f := range res.Findings {
			total += len(f.Explanation)
		}
		if total > MaxEvidenceBytes {
			t.Fatalf("evidence = %d bytes, cap %d", total, MaxEvidenceBytes)
		}
		if len(res.Findings) == 0 {
			t.Fatal("no finding kept under evidence cap")
		}
	})

	t.Run("secret echoes are redacted", func(t *testing.T) {
		raw := strings.Replace(
			string(loadFixture(t, "complete_multiple.json")),
			"Concurrent map access without a lock.",
			"leaked OPENAI_API_KEY=sk-proj-1234567890abcdefGHIJ here",
			1,
		)
		res, err := DecodeRange([]byte(raw), testRequest(), 0)
		if err != nil {
			t.Fatalf("DecodeRange: %v", err)
		}
		if strings.Contains(res.Findings[0].Explanation, "sk-proj-1234567890abcdef") {
			t.Fatalf("secret survived decode: %q", res.Findings[0].Explanation)
		}
	})
}

// TestDecodeFindingsIDBound: a long run id never produces a finding id over 64
// bytes, and distinct findings keep distinct ids after the prefix is cut on a
// UTF-8 rune boundary.
func TestDecodeFindingsIDBound(t *testing.T) {
	var raw map[string]any
	if err := json.Unmarshal(loadFixture(t, "complete_multiple.json"), &raw); err != nil {
		t.Fatal(err)
	}
	runID := strings.Repeat("é", 50) // 100 bytes of multibyte runes
	raw["session_id"] = runID
	manifest := raw["manifest"].(map[string]any)
	manifest["run_id"] = runID
	body, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	res, err := DecodeRange(body, testRequest(), 0)
	if err != nil {
		t.Fatalf("DecodeRange: %v", err)
	}
	if len(res.Findings) != 2 {
		t.Fatalf("findings = %d, want 2", len(res.Findings))
	}
	ids := map[string]bool{}
	for _, f := range res.Findings {
		if len(f.ID) > 64 {
			t.Fatalf("finding id = %q (%d bytes), want at most 64", f.ID, len(f.ID))
		}
		if !utf8.ValidString(f.ID) {
			t.Fatalf("finding id = %q is not valid UTF-8", f.ID)
		}
		if ids[f.ID] {
			t.Fatalf("duplicate finding id %q", f.ID)
		}
		ids[f.ID] = true
	}
	if !strings.HasSuffix(res.Findings[0].ID, ":1") || !strings.HasSuffix(res.Findings[1].ID, ":2") {
		t.Fatalf("ids = %q, %q, want :1 and :2 suffixes", res.Findings[0].ID, res.Findings[1].ID)
	}
}

func TestCodeOfUnwraps(t *testing.T) {
	err := fmt.Errorf("wrapped: %w", &Error{Code: CodeTimeout})
	if !errors.Is(err, err) {
		t.Fatal("sanity")
	}
	if got := CodeOf(err); got != CodeTimeout {
		t.Fatalf("CodeOf = %q, want timeout", got)
	}
}
