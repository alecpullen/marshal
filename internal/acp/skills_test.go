package acp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
)

func writeTestSkillFile(t *testing.T, dir, name string) string {
	t.Helper()
	content := `+++
name = "` + name + `"
description = "a test skill"
risk = "read_only"
+++

# ` + name + `

Body content.
`
	path := filepath.Join(dir, name+".md")
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("write test skill file: %v", err)
	}
	return path
}

func TestSkillsListReturnsScopedSkills(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	globalDir := filepath.Join(home, ".config", "marshal", "skills")
	if err := os.MkdirAll(globalDir, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestSkillFile(t, globalDir, "my-skill")

	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: home, WorkingDir: work}, true
		},
	})

	raw, _ := json.Marshal(map[string]any{"sessionId": "sess_1"})
	res, err := mgr.SkillsList(context.Background(), raw)
	if err != nil {
		t.Fatalf("SkillsList: %v", err)
	}
	result, ok := res.(SkillsListResult)
	if !ok {
		t.Fatalf("SkillsList result type = %T, want SkillsListResult", res)
	}
	if len(result.Skills) != 1 || result.Skills[0].Name != "my-skill" || result.Skills[0].Scope != "global" {
		t.Fatalf("SkillsList = %+v, unexpected", result.Skills)
	}
}

func TestSkillsListRequiresSessionID(t *testing.T) {
	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) { return nil, false },
	})
	_, err := mgr.SkillsList(context.Background(), json.RawMessage(`{}`))
	if err == nil {
		t.Fatal("SkillsList with no sessionId: got nil error, want an error")
	}
}

func TestSkillsRemoveDeletesFromDisk(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	globalDir := filepath.Join(home, ".config", "marshal", "skills")
	if err := os.MkdirAll(globalDir, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestSkillFile(t, globalDir, "to-remove")

	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: home, WorkingDir: work}, true
		},
	})
	raw, _ := json.Marshal(SkillsRemoveParams{SessionID: "sess_1", Name: "to-remove", Scope: "global"})
	if _, err := mgr.SkillsRemove(context.Background(), raw); err != nil {
		t.Fatalf("SkillsRemove: %v", err)
	}
	if _, err := os.Stat(filepath.Join(globalDir, "to-remove.md")); !os.IsNotExist(err) {
		t.Fatalf("to-remove.md still exists after SkillsRemove (stat err = %v)", err)
	}
}

func TestSkillsInstallPreviewParsesStagedMetadataWithoutInstalling(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	srcDir := t.TempDir()
	source := writeTestSkillFile(t, srcDir, "previewed-skill")

	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: home, WorkingDir: work}, true
		},
	})

	raw, _ := json.Marshal(SkillsInstallPreviewParams{SessionID: "sess_1", Source: source})
	res, err := mgr.SkillsInstallPreview(context.Background(), raw)
	if err != nil {
		t.Fatalf("SkillsInstallPreview: %v", err)
	}
	result, ok := res.(SkillsInstallPreviewResult)
	if !ok {
		t.Fatalf("SkillsInstallPreview result type = %T, want SkillsInstallPreviewResult", res)
	}
	if result.StagingToken == "" || result.Name != "previewed-skill" || result.Description != "a test skill" {
		t.Fatalf("SkillsInstallPreview result = %+v, unexpected", result)
	}

	// Nothing installed for real yet.
	globalDir := filepath.Join(home, ".config", "marshal", "skills")
	if _, err := os.Stat(filepath.Join(globalDir, "previewed-skill.md")); !os.IsNotExist(err) {
		t.Fatalf("preview installed into the real scope dir (stat err = %v), want no-op", err)
	}
}

func TestSkillsInstallPreviewRejectsEmptySource(t *testing.T) {
	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) { return nil, false },
	})
	raw, _ := json.Marshal(SkillsInstallPreviewParams{SessionID: "sess_1", Source: "  "})
	_, err := mgr.SkillsInstallPreview(context.Background(), raw)
	if err == nil {
		t.Fatal("SkillsInstallPreview with blank source: got nil error, want an error")
	}
}

// A source that cannot be fetched is the caller's mistake — a typo, a
// path that does not exist, a URL that 404s — not an internal fault. The
// bridge maps an invalid-params error to 400 and an internal error to
// 502, so returning the latter tells the user the bridge is broken when
// their input is simply wrong.
func TestSkillsInstallPreviewRejectsAnUnfetchableSource(t *testing.T) {
	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) { return &SkillsRuntime{}, true },
	})
	raw, _ := json.Marshal(SkillsInstallPreviewParams{
		SessionID: "sess_1",
		Source:    filepath.Join(t.TempDir(), "does-not-exist.md"),
	})
	_, err := mgr.SkillsInstallPreview(context.Background(), raw)
	if err == nil {
		t.Fatal("SkillsInstallPreview with an unfetchable source: got nil error, want an error")
	}
	var rpc *jsonRPCError
	if !errors.As(err, &rpc) {
		t.Fatalf("error type = %T, want *jsonRPCError", err)
	}
	if rpc.Code != invalidParams {
		t.Fatalf("error code = %d, want %d (invalid params): %v", rpc.Code, invalidParams, err)
	}
}

func TestSkillsInstallConfirmWritesToScopeDir(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	srcDir := t.TempDir()
	source := writeTestSkillFile(t, srcDir, "confirmed-skill")

	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: home, WorkingDir: work}, true
		},
	})

	previewRaw, _ := json.Marshal(SkillsInstallPreviewParams{SessionID: "sess_1", Source: source})
	previewRes, err := mgr.SkillsInstallPreview(context.Background(), previewRaw)
	if err != nil {
		t.Fatalf("SkillsInstallPreview: %v", err)
	}
	token := previewRes.(SkillsInstallPreviewResult).StagingToken
	tempDir := mgr.staging["sess_1"][token].tempDir

	confirmRaw, _ := json.Marshal(SkillsInstallConfirmParams{SessionID: "sess_1", StagingToken: token, Scope: "global"})
	confirmRes, err := mgr.SkillsInstallConfirm(context.Background(), confirmRaw)
	if err != nil {
		t.Fatalf("SkillsInstallConfirm: %v", err)
	}
	if confirmRes.(SkillsInstallResult).Name != "confirmed-skill" {
		t.Fatalf("SkillsInstallConfirm result = %+v, want Name=confirmed-skill", confirmRes)
	}

	globalDir := filepath.Join(home, ".config", "marshal", "skills")
	data, err := os.ReadFile(filepath.Join(globalDir, "confirmed-skill.md"))
	if err != nil {
		t.Fatalf("read installed skill: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("installed skill file is empty")
	}

	// Temp dir and staging entry are both gone.
	if _, err := os.Stat(tempDir); !os.IsNotExist(err) {
		t.Fatalf("temp dir %s still exists after confirm", tempDir)
	}
	if _, exists := mgr.staging["sess_1"][token]; exists {
		t.Fatal("staging entry still present after confirm")
	}
}

func TestSkillsInstallConfirmRejectsUnknownToken(t *testing.T) {
	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: t.TempDir(), WorkingDir: t.TempDir()}, true
		},
	})
	raw, _ := json.Marshal(SkillsInstallConfirmParams{SessionID: "sess_1", StagingToken: "stg_nonexistent", Scope: "global"})
	_, err := mgr.SkillsInstallConfirm(context.Background(), raw)
	if err == nil {
		t.Fatal("SkillsInstallConfirm with unknown token: got nil error, want an error")
	}
}

func TestSkillsInstallConfirmRejectsInvalidScope(t *testing.T) {
	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) { return nil, false },
	})
	raw, _ := json.Marshal(SkillsInstallConfirmParams{SessionID: "sess_1", StagingToken: "stg_x", Scope: "nowhere"})
	_, err := mgr.SkillsInstallConfirm(context.Background(), raw)
	if err == nil {
		t.Fatal("SkillsInstallConfirm with invalid scope: got nil error, want an error")
	}
}

func TestSkillsInstallDiscardRemovesStagingWithoutInstalling(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	srcDir := t.TempDir()
	source := writeTestSkillFile(t, srcDir, "discarded-skill")

	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: home, WorkingDir: work}, true
		},
	})
	previewRaw, _ := json.Marshal(SkillsInstallPreviewParams{SessionID: "sess_1", Source: source})
	previewRes, err := mgr.SkillsInstallPreview(context.Background(), previewRaw)
	if err != nil {
		t.Fatalf("SkillsInstallPreview: %v", err)
	}
	token := previewRes.(SkillsInstallPreviewResult).StagingToken
	tempDir := mgr.staging["sess_1"][token].tempDir

	discardRaw, _ := json.Marshal(SkillsInstallDiscardParams{SessionID: "sess_1", StagingToken: token})
	if _, err := mgr.SkillsInstallDiscard(context.Background(), discardRaw); err != nil {
		t.Fatalf("SkillsInstallDiscard: %v", err)
	}

	if _, err := os.Stat(tempDir); !os.IsNotExist(err) {
		t.Fatalf("temp dir %s still exists after discard", tempDir)
	}
	if _, exists := mgr.staging["sess_1"][token]; exists {
		t.Fatal("staging entry still present after discard")
	}

	// Confirming a discarded token fails.
	confirmRaw, _ := json.Marshal(SkillsInstallConfirmParams{SessionID: "sess_1", StagingToken: token, Scope: "global"})
	if _, err := mgr.SkillsInstallConfirm(context.Background(), confirmRaw); err == nil {
		t.Fatal("SkillsInstallConfirm after discard: got nil error, want an error")
	}
}

func TestSkillsRemoveRejectsInvalidScope(t *testing.T) {
	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) { return nil, false },
	})
	raw, _ := json.Marshal(SkillsRemoveParams{SessionID: "sess_1", Name: "x", Scope: "everywhere"})
	_, err := mgr.SkillsRemove(context.Background(), raw)
	if err == nil {
		t.Fatal("SkillsRemove with invalid scope: got nil error, want an error")
	}
}

func newTestState() *session.State {
	return session.New(config.Default(), "/tmp", time.Unix(100, 0), session.Persistence{})
}

func TestSkillsLoadActivatesSkillInSession(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	globalDir := filepath.Join(home, ".config", "marshal", "skills")
	if err := os.MkdirAll(globalDir, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestSkillFile(t, globalDir, "loadable-skill")
	state := newTestState()

	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: home, WorkingDir: work, State: state}, true
		},
	})
	raw, _ := json.Marshal(SkillsLoadParams{SessionID: "sess_1", Name: "loadable-skill"})
	if _, err := mgr.SkillsLoad(context.Background(), raw); err != nil {
		t.Fatalf("SkillsLoad: %v", err)
	}
	if !state.HasActiveSkill("loadable-skill") {
		t.Fatal("state does not have loadable-skill active after SkillsLoad")
	}
}

func TestSkillsLoadRejectsUnknownSkill(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	state := newTestState()
	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: home, WorkingDir: work, State: state}, true
		},
	})
	raw, _ := json.Marshal(SkillsLoadParams{SessionID: "sess_1", Name: "does-not-exist"})
	_, err := mgr.SkillsLoad(context.Background(), raw)
	if err == nil {
		t.Fatal("SkillsLoad for an unknown skill: got nil error, want an error")
	}
}

func TestSkillsLoadRejectsNilState(t *testing.T) {
	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: t.TempDir(), WorkingDir: t.TempDir(), State: nil}, true
		},
	})
	raw, _ := json.Marshal(SkillsLoadParams{SessionID: "sess_1", Name: "x"})
	_, err := mgr.SkillsLoad(context.Background(), raw)
	if err == nil {
		t.Fatal("SkillsLoad with nil State: got nil error, want an error")
	}
}

func TestCloseSessionRemovesStagedTempDirs(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	srcDir := t.TempDir()
	source := writeTestSkillFile(t, srcDir, "abandoned-skill")

	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: home, WorkingDir: work}, true
		},
	})
	previewRaw, _ := json.Marshal(SkillsInstallPreviewParams{SessionID: "sess_close", Source: source})
	previewRes, err := mgr.SkillsInstallPreview(context.Background(), previewRaw)
	if err != nil {
		t.Fatalf("SkillsInstallPreview: %v", err)
	}
	token := previewRes.(SkillsInstallPreviewResult).StagingToken
	tempDir := mgr.staging["sess_close"][token].tempDir

	mgr.CloseSession("sess_close")

	if _, err := os.Stat(tempDir); !os.IsNotExist(err) {
		t.Fatalf("temp dir %s still exists after CloseSession", tempDir)
	}
	if _, exists := mgr.staging["sess_close"]; exists {
		t.Fatal("staging map still has an entry for sess_close after CloseSession")
	}
}

func TestCloseSessionIsNoOpForSessionWithNoStaging(t *testing.T) {
	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) { return nil, false },
	})
	mgr.CloseSession("sess_never_staged") // must not panic
}

// TestSkillsRemoveRejectsPathTraversal guards a path-traversal hole in a
// method reachable over the wire: session/skills_remove joined the
// client-supplied name onto the scope directory and handed the result to
// os.RemoveAll, so a name like "../../.." deleted an arbitrary directory
// tree outside the skills scope.
func TestSkillsRemoveRejectsPathTraversal(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	victim := filepath.Join(home, "important")
	if err := os.MkdirAll(victim, 0755); err != nil {
		t.Fatal(err)
	}

	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: home, WorkingDir: work}, true
		},
	})
	for _, name := range []string{
		"../../../important",
		"..",
		"nested/child",
		filepath.Join(home, "important"),
	} {
		raw, _ := json.Marshal(SkillsRemoveParams{SessionID: "sess_1", Name: name, Scope: "global"})
		if _, err := mgr.SkillsRemove(context.Background(), raw); err == nil {
			t.Errorf("SkillsRemove(%q): got nil error, want rejection", name)
		}
		if _, err := os.Stat(victim); os.IsNotExist(err) {
			t.Fatalf("SkillsRemove(%q) deleted %s outside the skills scope", name, victim)
		}
	}
}

// TestSkillsRemoveBundleDirectory covers the other on-disk layout: a skill
// stored as a bundle directory rather than a flat <name>.md file.
func TestSkillsRemoveBundleDirectory(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	bundle := filepath.Join(home, ".config", "marshal", "skills", "bundled")
	if err := os.MkdirAll(bundle, 0755); err != nil {
		t.Fatal(err)
	}
	writeTestSkillFile(t, bundle, "SKILL")

	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: home, WorkingDir: work}, true
		},
	})
	raw, _ := json.Marshal(SkillsRemoveParams{SessionID: "sess_1", Name: "bundled", Scope: "global"})
	if _, err := mgr.SkillsRemove(context.Background(), raw); err != nil {
		t.Fatalf("SkillsRemove: %v", err)
	}
	if _, err := os.Stat(bundle); !os.IsNotExist(err) {
		t.Fatalf("bundle dir still exists after SkillsRemove (stat err = %v)", err)
	}
}

// TestSkillsRemoveUnknownSkillErrors pins the behaviour that hid the
// single-file bug: os.RemoveAll returns nil for a path that does not exist,
// so removing a skill that was never there used to report success.
func TestSkillsRemoveUnknownSkillErrors(t *testing.T) {
	home := t.TempDir()
	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: home, WorkingDir: t.TempDir()}, true
		},
	})
	raw, _ := json.Marshal(SkillsRemoveParams{SessionID: "sess_1", Name: "never-installed", Scope: "global"})
	if _, err := mgr.SkillsRemove(context.Background(), raw); err == nil {
		t.Fatal("SkillsRemove of an absent skill: got nil error, want an error")
	}
}

// TestSkillsManagerRejectsUntrustedProjectInstallAndRemove: a project-scope
// install or removal writes into the working tree, which an untrusted project
// may not do. The same calls succeed once the session is trusted, so the
// refusal is the trust flag and not the scope.
func TestSkillsManagerRejectsUntrustedProjectInstallAndRemove(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	source := writeTestSkillFile(t, t.TempDir(), "project-skill")
	projectDir := filepath.Join(work, ".marshal", "skills")

	trusted := false
	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: home, WorkingDir: work, Trusted: trusted}, true
		},
	})

	previewRaw, _ := json.Marshal(SkillsInstallPreviewParams{SessionID: "sess_1", Source: source})
	previewRes, err := mgr.SkillsInstallPreview(context.Background(), previewRaw)
	if err != nil {
		t.Fatalf("SkillsInstallPreview: %v", err)
	}
	token := previewRes.(SkillsInstallPreviewResult).StagingToken

	confirmRaw, _ := json.Marshal(SkillsInstallConfirmParams{SessionID: "sess_1", StagingToken: token, Scope: "project"})
	if _, err := mgr.SkillsInstallConfirm(context.Background(), confirmRaw); err == nil {
		t.Fatal("SkillsInstallConfirm wrote a project skill on an untrusted session")
	}
	if _, err := os.Stat(projectDir); !os.IsNotExist(err) {
		t.Errorf("the refused install created %s", projectDir)
	}

	// A project skill already on disk cannot be removed either.
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	onDisk := writeTestSkillFile(t, projectDir, "existing")
	removeRaw, _ := json.Marshal(SkillsRemoveParams{SessionID: "sess_1", Name: "existing", Scope: "project"})
	if _, err := mgr.SkillsRemove(context.Background(), removeRaw); err == nil {
		t.Fatal("SkillsRemove deleted a project skill on an untrusted session")
	}
	if _, err := os.Stat(onDisk); err != nil {
		t.Errorf("the refused removal deleted %s: %v", onDisk, err)
	}

	// The same removal is what a trusted session does.
	trusted = true
	if _, err := mgr.SkillsRemove(context.Background(), removeRaw); err != nil {
		t.Fatalf("SkillsRemove on a trusted session: %v", err)
	}
	if _, err := os.Stat(onDisk); !os.IsNotExist(err) {
		t.Errorf("the trusted removal left %s on disk", onDisk)
	}
}

// TestSkillsManagerRespectsMarshalConfigDir: the global store is the skills
// directory under the config directory Marshal reads, so MARSHAL_CONFIG_DIR
// moves it. A listing that still looked in ~/.config/marshal would answer
// nothing while the session installed into the moved directory.
func TestSkillsManagerRespectsMarshalConfigDir(t *testing.T) {
	home := t.TempDir()
	work := t.TempDir()
	configDir := t.TempDir()
	t.Setenv("MARSHAL_CONFIG_DIR", configDir)

	skillsDir := filepath.Join(configDir, "skills")
	if err := os.MkdirAll(skillsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestSkillFile(t, skillsDir, "moved-skill")

	mgr := NewSkillsManager(SkillsManagerConfig{
		Lookup: func(sessionID string) (*SkillsRuntime, bool) {
			return &SkillsRuntime{HomeDir: home, WorkingDir: work}, true
		},
	})
	raw, _ := json.Marshal(map[string]any{"sessionId": "sess_1"})
	res, err := mgr.SkillsList(context.Background(), raw)
	if err != nil {
		t.Fatalf("SkillsList: %v", err)
	}
	got := res.(SkillsListResult).Skills
	if len(got) != 1 || got[0].Name != "moved-skill" || got[0].Scope != "global" {
		t.Fatalf("SkillsList = %+v, want the skill from %s", got, skillsDir)
	}
}
