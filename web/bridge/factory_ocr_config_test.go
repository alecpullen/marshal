package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// factoryOCRTestDigest is a canonical lowercase SHA-256 for a fixture profile.
func factoryOCRTestDigest(c byte) string {
	return strings.Repeat(string(c), 64)
}

// factoryOCRTestProfile is one safe descriptor host/ocr_profiles answers with.
func factoryOCRTestProfile(alias, digest string, available bool) map[string]any {
	return map[string]any{
		"alias":     alias,
		"digest":    digest,
		"origin":    "http://127.0.0.1:11434",
		"model":     "qwen3-coder",
		"version":   "0.1.0",
		"available": available,
	}
}

func setFactoryOCRProfiles(f *factoryDefaultsFixture, profiles ...map[string]any) {
	list := make([]any, 0, len(profiles))
	for _, p := range profiles {
		list = append(list, p)
	}
	f.agent.results["host/ocr_profiles"] = map[string]any{"profiles": list}
}

func factoryOCRCalls(f *factoryDefaultsFixture, method string) int {
	return len(f.agent.calls(method))
}

func factoryOCRShadowConfig(profile string) *FactoryOCRConfig {
	return &FactoryOCRConfig{Mode: "shadow", Profile: profile}
}

// factoryOCRHandoff is the fixture handoff with the target branch every valid
// handoff names.
func factoryOCRHandoff(f *factoryDefaultsFixture, id string) FactoryCreate {
	req := f.handoff(id, f.root)
	req.Config.TargetBranch = "main"
	req.Config.ImplementerRouting = factoryDefaultsRouting()
	req.Config.ReviewerRouting = factoryDefaultsRouting()
	return req
}

// TestFactoryOCRConfig covers the frozen OCR profile: legacy replay, off,
// shadow resolution (including a caller-supplied descriptor being ignored),
// unsupported modes, unknown or unavailable aliases, stale digests at
// approval, replacement, defaults, the safe choices a project settings read
// returns, and an MCP dry run that resolves without starting OCR.
func TestFactoryOCRConfig(t *testing.T) {
	d1 := factoryOCRTestDigest('a')
	d2 := factoryOCRTestDigest('b')

	t.Run("legacy replay keeps its bytes", func(t *testing.T) {
		legacy := `{"repoId":"r1","projectRoot":"/p","hostId":"local","targetBranch":"main","workspace":"","native":true,"implementerRouting":null,"reviewerRouting":null,"reviewerInstructions":"","implementerAuto":false,"expectedChecks":null,"noRequiredCiAcknowledged":true,"maxRounds":5,"ciPollSeconds":15,"ciWaitSeconds":1800}`
		var cfg FactoryConfig
		if err := json.Unmarshal([]byte(legacy), &cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.OCR != nil {
			t.Fatalf("legacy config decoded OCR = %+v", cfg.OCR)
		}
		raw, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if string(raw) != legacy {
			t.Fatalf("legacy config replay changed bytes:\n got %s\nwant %s", raw, legacy)
		}
	})

	t.Run("off does not resolve or run", func(t *testing.T) {
		f := newFactoryDefaultsFixture(t)
		setFactoryOCRProfiles(f, factoryOCRTestProfile("local", d1, true))
		req := factoryOCRHandoff(f, "ocr-off")
		req.Config.OCR = &FactoryOCRConfig{Mode: "off", Profile: "local"}
		item := f.created(t, req)
		if item.Draft.Config.OCR == nil || item.Draft.Config.OCR.Mode != "off" {
			t.Fatalf("off config = %+v", item.Draft.Config.OCR)
		}
		if item.Draft.Config.OCR.Digest != "" || item.Draft.Config.OCR.Origin != "" || item.Draft.Config.OCR.Model != "" {
			t.Fatalf("off config froze a descriptor: %+v", item.Draft.Config.OCR)
		}
		if n := factoryOCRCalls(f, "host/ocr_profiles"); n != 0 {
			t.Fatalf("off config read host/ocr_profiles %d times, want none", n)
		}
		if n := factoryOCRCalls(f, "session/ocr_review"); n != 0 {
			t.Fatalf("off config started OCR %d times, want none", n)
		}
	})

	t.Run("shadow resolves descriptor and dry run starts no OCR", func(t *testing.T) {
		f := newFactoryDefaultsFixture(t)
		setFactoryOCRProfiles(f, factoryOCRTestProfile("local", d1, true))
		req := factoryOCRHandoff(f, "ocr-dry")
		req.Config.OCR = &FactoryOCRConfig{
			Mode:    "shadow",
			Profile: "local",
			// A caller's descriptor is never authority: resolution must replace
			// every one of these with the host's.
			Digest:  factoryOCRTestDigest('f'),
			Origin:  "https://attacker.example",
			Model:   "attacker/model",
			Version: "9.9.9",
		}
		rec := doReq(t, f.srv, http.MethodPost, "/api/factory/items?dryRun=1", factoryHandoffBody(t, req), f.headers())
		if rec.Code != http.StatusOK {
			t.Fatalf("dry run: status %d, body %s", rec.Code, rec.Body.String())
		}
		var result FactoryDryRunResult
		decodeBody(t, rec, &result)
		if len(result.Items) != 1 {
			t.Fatalf("dry run answered %d items", len(result.Items))
		}
		got := result.Items[0].Config.OCR
		if got == nil || got.Mode != "shadow" || got.Profile != "local" || got.Digest != d1 ||
			got.Origin != "http://127.0.0.1:11434" || got.Model != "qwen3-coder" || got.Version != "0.1.0" {
			t.Fatalf("resolved ocr = %+v", got)
		}
		if len(f.store.List()) != 0 {
			t.Fatal("a dry run wrote an item")
		}
		if n := factoryOCRCalls(f, "session/ocr_review"); n != 0 {
			t.Fatalf("a dry run started OCR %d times, want none", n)
		}

		// A real create stores the same resolved descriptor and leaves no host
		// call unanswered.
		item := f.created(t, req)
		if item.Draft.Config.OCR == nil || item.Draft.Config.OCR.Digest != d1 || item.Draft.Config.OCR.Origin != "http://127.0.0.1:11434" || item.Draft.Config.OCR.Model != "qwen3-coder" {
			t.Fatalf("stored ocr = %+v", item.Draft.Config.OCR)
		}
		if n := factoryOCRCalls(f, "session/ocr_review"); n != 0 {
			t.Fatalf("creating a draft started OCR %d times, want none", n)
		}
	})

	t.Run("unsupported mode refused", func(t *testing.T) {
		f := newFactoryDefaultsFixture(t)
		setFactoryOCRProfiles(f, factoryOCRTestProfile("local", d1, true))
		for _, mode := range []string{"assisted", "enforce", "bogus"} {
			req := factoryOCRHandoff(f, "ocr-mode-"+mode)
			req.Config.OCR = &FactoryOCRConfig{Mode: mode, Profile: "local"}
			if _, err := f.api.Create(req); err == nil {
				t.Fatalf("mode %q was accepted", mode)
			}
		}
		if items := f.store.List(); len(items) != 0 {
			t.Fatalf("refused creates wrote %d items", len(items))
		}
	})

	t.Run("unauthorized alias refused", func(t *testing.T) {
		f := newFactoryDefaultsFixture(t)
		setFactoryOCRProfiles(f,
			factoryOCRTestProfile("local", d1, true),
			factoryOCRTestProfile("offline", d1, false),
		)
		req := factoryOCRHandoff(f, "ocr-alias")
		req.Config.OCR = factoryOCRShadowConfig("other")
		if _, err := f.api.Create(req); err == nil {
			t.Fatal("an unconfigured profile alias was accepted")
		}
		req = factoryOCRHandoff(f, "ocr-unavailable")
		req.Config.OCR = factoryOCRShadowConfig("offline")
		if _, err := f.api.Create(req); err == nil {
			t.Fatal("an unavailable profile was accepted")
		}
	})

	t.Run("stale digest refused at approval", func(t *testing.T) {
		f := newFactoryDefaultsFixture(t)
		setFactoryOCRProfiles(f, factoryOCRTestProfile("local", d1, true))
		req := factoryOCRHandoff(f, "ocr-stale")
		req.Config.OCR = factoryOCRShadowConfig("local")
		item := f.created(t, req)
		// The host profile changes between the draft and the approval.
		setFactoryOCRProfiles(f, factoryOCRTestProfile("local", d2, true))
		_, err := f.api.Command(context.Background(), item.ID, FactoryCommand{
			RequestID: "approve-stale", Kind: "approve", ExpectedVersion: item.Version,
		})
		if !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("stale digest approval error = %v, want ErrFactoryConflict", err)
		}
		stored, err := f.store.Get(item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if stored.State != "draft" || len(stored.Approvals) != 0 {
			t.Fatalf("stale approval changed the item: state=%s approvals=%d", stored.State, len(stored.Approvals))
		}
	})

	t.Run("approval freezes the descriptor", func(t *testing.T) {
		f := newFactoryDefaultsFixture(t)
		setFactoryOCRProfiles(f, factoryOCRTestProfile("local", d1, true))
		req := factoryOCRHandoff(f, "ocr-approve")
		req.Config.OCR = factoryOCRShadowConfig("local")
		item := f.created(t, req)
		approved, err := f.api.Command(context.Background(), item.ID, FactoryCommand{
			RequestID: "approve-1", Kind: "approve", ExpectedVersion: item.Version,
		})
		if err != nil {
			t.Fatalf("approve: %v", err)
		}
		if len(approved.Approvals) != 1 {
			t.Fatalf("approvals = %d, want 1", len(approved.Approvals))
		}
		got := approved.Approvals[0].Config.OCR
		if got == nil || got.Mode != "shadow" || got.Profile != "local" || got.Digest != d1 ||
			got.Origin != "http://127.0.0.1:11434" || got.Model != "qwen3-coder" || got.Version != "0.1.0" {
			t.Fatalf("approval froze ocr = %+v", got)
		}
		// The approval owns its OCR settings independently of the draft.
		if approved.Approvals[0].Config.OCR == approved.Draft.Config.OCR {
			t.Fatal("approval shares the draft's OCR pointer")
		}
	})

	t.Run("replacement resolves the new selection", func(t *testing.T) {
		f := newFactoryDefaultsFixture(t)
		dOther := factoryOCRTestDigest('c')
		setFactoryOCRProfiles(f,
			factoryOCRTestProfile("local", d1, true),
			factoryOCRTestProfile("other", dOther, true),
		)
		req := factoryOCRHandoff(f, "ocr-replace")
		req.Config.OCR = factoryOCRShadowConfig("local")
		item := f.created(t, req)
		replacement := factoryOCRHandoff(f, "ocr-replace")
		replacement.Config.OCR = factoryOCRShadowConfig("other")
		resolved, err := f.api.PrepareDraft(replacement)
		if err != nil {
			t.Fatalf("prepare replacement: %v", err)
		}
		if replaced, err := f.api.ReplaceDraftAuthorized(item.ID, replacement, resolved, item.Version, nil, factoryPrincipal{
			ClientID: "c1", ProjectID: "p1", Action: factoryCapabilityEditDraft,
		}); err != nil {
			t.Fatalf("replace: %v", err)
		} else if replaced.Draft.Config.OCR == nil || replaced.Draft.Config.OCR.Profile != "other" || replaced.Draft.Config.OCR.Digest != dOther {
			t.Fatalf("replacement ocr = %+v", replaced.Draft.Config.OCR)
		}
		// A replacement that carried no descriptor also resolves from the host.
		fresh := factoryOCRHandoff(f, "ocr-replace-2")
		fresh.Config.OCR = &FactoryOCRConfig{Mode: "shadow", Profile: "local"}
		freshResolved, err := f.api.PrepareDraft(fresh)
		if err != nil {
			t.Fatalf("prepare fresh replacement: %v", err)
		}
		if freshResolved.Config.OCR == nil || freshResolved.Config.OCR.Digest != d1 {
			t.Fatalf("fresh replacement resolved ocr = %+v", freshResolved.Config.OCR)
		}
	})

	t.Run("defaults inherit ocr and settings read offers safe profiles", func(t *testing.T) {
		f := newFactoryDefaultsFixture(t)
		setFactoryOCRProfiles(f,
			factoryOCRTestProfile("local", d1, true),
			factoryOCRTestProfile("offline", d2, false),
		)
		routing := factoryDefaultsRouting()
		f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
			TargetBranch:       "main",
			ImplementerRouting: routing,
			ReviewerRouting:    routing,
			OCR:                factoryOCRShadowConfig("local"),
		}})
		item := f.created(t, f.handoff("ocr-default", f.root))
		if item.Draft.Config.OCR == nil || item.Draft.Config.OCR.Mode != "shadow" ||
			item.Draft.Config.OCR.Profile != "local" || item.Draft.Config.OCR.Digest != d1 {
			t.Fatalf("inherited ocr = %+v", item.Draft.Config.OCR)
		}
		rec := doReq(t, f.srv, http.MethodGet, "/api/projects/settings?root="+f.root, nil, f.headers())
		if rec.Code != http.StatusOK {
			t.Fatalf("settings read: status %d, body %s", rec.Code, rec.Body.String())
		}
		var ps ProjectSettings
		decodeBody(t, rec, &ps)
		if len(ps.OCRProfiles) != 2 {
			t.Fatalf("settings ocrProfiles = %+v, want two choices", ps.OCRProfiles)
		}
		for _, p := range ps.OCRProfiles {
			if p.Alias == "" || p.Digest == "" || p.Origin != "http://127.0.0.1:11434" || p.Model == "qwen3-coder" {
				continue
			}
			if p.Alias == "local" {
				t.Fatalf("settings profile lost its model: %+v", p)
			}
		}
		// The choices are not persisted, and the ETag names the stored settings.
		if stored := f.fleet.ws.ProjectSettingsFor(f.root); len(stored.OCRProfiles) != 0 {
			t.Fatal("a settings read persisted ocrProfiles")
		}
		// A settings write echoing ocrProfiles back does not store them.
		ps.OCRProfiles = ps.OCRProfiles[:1]
		if rec := doReq(t, f.srv, http.MethodPut, "/api/projects/settings?root="+f.root, ps, f.headers()); rec.Code != http.StatusOK {
			t.Fatalf("settings write: status %d, body %s", rec.Code, rec.Body.String())
		}
		if stored := f.fleet.ws.ProjectSettingsFor(f.root); len(stored.OCRProfiles) != 0 {
			t.Fatal("a settings write persisted ocrProfiles")
		}
	})

	t.Run("mcp dry run resolves without starting ocr", func(t *testing.T) {
		fx := newMCPFactoryToolFixture(t, fullGrant())
		setFactoryOCRProfiles(fx.factoryDefaultsFixture, factoryOCRTestProfile("local", d1, true))
		args := fx.proposal("mcp-ocr-dry")
		config := args["config"].(map[string]any)
		config["ocr"] = map[string]any{"mode": "shadow", "profile": "local"}
		args["dryRun"] = true
		value := factoryToolOK(t, fx.srv, fx.token, factoryToolCreateDraft, args)
		items, _ := value["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("mcp dry run answered %v", value)
		}
		item := items[0].(map[string]any)
		cfg := item["config"].(map[string]any)
		ocr, _ := cfg["ocr"].(map[string]any)
		if ocr == nil || ocr["mode"] != "shadow" || ocr["profile"] != "local" ||
			ocr["digest"] != d1 || ocr["origin"] != "http://127.0.0.1:11434" || ocr["model"] != "qwen3-coder" {
			t.Fatalf("mcp dry run ocr = %v", cfg["ocr"])
		}
		if n := len(fx.agent.calls("session/ocr_review")); n != 0 {
			t.Fatalf("mcp dry run started OCR %d times", n)
		}
	})
}
