package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// verificationProfileResult builds the host/verification_profiles answer a test
// serves through its fake control agent.
func verificationProfileResult(root, digest, catalogDigest string) map[string]any {
	return map[string]any{
		"capability": map[string]any{
			"name":      "isolated-checkout",
			"available": true,
			"backend":   "restricted",
		},
		"profiles": []map[string]any{{
			"name":                "marshal-prepush",
			"argv":                []string{"bash", "scripts/ci/prepush.sh"},
			"projects":            []string{root},
			"workspaceCapability": "isolated-checkout",
			"timeoutSeconds":      120,
			"executable":          "/usr/bin/bash",
			"executableDigest":    "sha256:exe",
			"digest":              digest,
			"available":           true,
		}},
		"catalogDigest": catalogDigest,
	}
}

// TestVerificationProfile covers the profile half of plan 1 task 1: project
// defaults inherit a profile name, unknown aliases and selecting both forms are
// refused at dry run and approval, a changed catalog between dry run and
// approval is refused by the settings version, an approval freezes the
// descriptor server-side with its settings digest, and legacy approvals keep
// their exact bytes and keep replaying.
func TestVerificationProfile(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	root := f.root
	canonical := root
	if resolved, err := factoryCanonicalRoot(root); err == nil {
		canonical = resolved
	}
	digest := "sha256:profile-one"
	catalog := "sha256:catalog-one"
	f.agent.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method == "host/verification_profiles" {
			return verificationProfileResult(canonical, digest, catalog), nil, true
		}
		return nil, nil, false
	}

	// The project's factory defaults may select an allowed profile name.
	routing := factoryDefaultsRouting()
	f.putSettings(t, root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch:       "main",
		HostID:             "local",
		ImplementerRouting: routing,
		ReviewerRouting:    routing,
		MaxRounds:          5,
		CIPollSeconds:      15,
		CIWaitSeconds:      1800,
		PrePublishProfile:  "marshal-prepush",
	}})

	// A dry run resolves the inherited name and reports its source.
	api := f.api.(*factoryAPI)
	dry, err := api.DryRunDraft(f.handoff("dry-1", root), "dry-1", nil, nil)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if len(dry.Items) != 1 || dry.Items[0].Config.PrePublishProfile != "marshal-prepush" {
		t.Fatalf("dry run config = %+v, want the inherited profile", dry.Items)
	}
	if got := dry.Items[0].Sources["prePublishProfile"]; got != factorySourceProjectFactoryDefaults {
		t.Fatalf("prePublishProfile source = %q, want %q", got, factorySourceProjectFactoryDefaults)
	}

	// An unknown alias is refused where the draft is written (dry run and
	// create), naming the field.
	unknown := f.handoff("dry-unknown", root)
	unknown.Config.PrePublishProfile = "no-such-profile"
	if _, err := api.DryRunDraft(unknown, "dry-unknown", nil, nil); err == nil {
		t.Fatal("unknown profile alias was accepted by a dry run")
	} else if refusal, ok := factoryRefusalOf(err); !ok || refusal.Field != "config.prePublishProfile" {
		t.Fatalf("unknown alias refusal = %v", err)
	}
	// Selecting both the legacy command check and a profile is refused.
	both := f.handoff("dry-both", root)
	both.Config.PrePublishProfile = "marshal-prepush"
	both.Config.PrePushCheck = &FactoryPrePushCheck{Command: []string{"check.sh"}}
	if err := factoryNormalize(&both); err == nil {
		t.Fatal("selecting both prePushCheck and prePublishProfile was accepted")
	}
	// Selecting both through the project default and the request is refused
	// at preflight as well, naming the request field.
	bothReq := f.handoff("dry-both-request", root)
	bothReq.Config.PrePushCheck = &FactoryPrePushCheck{Command: []string{"check.sh"}}
	if _, err := api.PrepareDraft(bothReq); err == nil {
		t.Fatal("a request check beside the project's default profile was accepted")
	}

	// A request that states its own allowed profile overrides the project
	// default; the project default is still a name only.
	override := f.handoff("dry-override", root)
	override.Config.PrePublishProfile = "marshal-prepush"
	resolved, err := api.PrepareDraft(override)
	if err != nil {
		t.Fatalf("prepare override: %v", err)
	}
	if resolved.Config.PrePublishProfile != "marshal-prepush" {
		t.Fatalf("override profile = %q", resolved.Config.PrePublishProfile)
	}

	// The version the review displayed includes the catalog digest; a profile
	// that changed between the dry run and the approval is refused as changed.
	version, err := api.FactorySettingsVersion(root)
	if err != nil {
		t.Fatalf("settings version: %v", err)
	}
	item := f.created(t, f.handoff("create-1", root))
	if item.Draft.Config.PrePublishProfile != "marshal-prepush" {
		t.Fatalf("stored draft profile = %q", item.Draft.Config.PrePublishProfile)
	}

	// Change the catalog between review and approval.
	digest = "sha256:profile-two"
	catalog = "sha256:catalog-two"
	err = func() error {
		_, err := api.Command(context.Background(), item.ID, FactoryCommand{
			RequestID: "approve-stale", Kind: "approve", ExpectedVersion: item.Version, SettingsVersion: version,
		})
		return err
	}()
	if err == nil || !strings.Contains(err.Error(), "settings changed since review") {
		t.Fatalf("approval after a profile change = %v, want a settings conflict", err)
	}

	// Reread the version and approve: the approval freezes the current descriptor
	// server-side, with its digest, executable identity and limits.
	version, err = api.FactorySettingsVersion(root)
	if err != nil {
		t.Fatalf("settings version: %v", err)
	}
	approved, err := api.Command(context.Background(), item.ID, FactoryCommand{
		RequestID: "approve-1", Kind: "approve", ExpectedVersion: item.Version, SettingsVersion: version,
	})
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if len(approved.Approvals) != 1 {
		t.Fatalf("approvals = %d, want 1", len(approved.Approvals))
	}
	frozen := approved.Approvals[0].PrePublish
	if frozen == nil || frozen.Name != "marshal-prepush" || frozen.Digest != digest || frozen.ExecutableDigest != "sha256:exe" ||
		frozen.WorkspaceCapability != "isolated-checkout" || frozen.TimeoutSeconds != 120 {
		t.Fatalf("frozen descriptor = %+v", frozen)
	}

	// Legacy approvals keep their exact bytes: no prePublish key when none is
	// frozen, and an approval with a profile round-trips the descriptor.
	legacy := FactoryApproval{
		Revision: 1, Plan: "p", Spec: "s", PlanHash: FactoryPlanHash("p", "s"),
		Config:     FactoryConfig{RepoID: "r", Native: true},
		ApprovedAt: approved.Approvals[0].ApprovedAt,
	}
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "prePublish") {
		t.Fatalf("a legacy approval wrote a prePublish key: %s", raw)
	}
	profileRaw, err := json.Marshal(approved.Approvals[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(profileRaw), `"prePublish":{`) {
		t.Fatalf("approved revision lost its frozen profile: %s", profileRaw)
	}
	var roundTrip FactoryApproval
	if err := json.Unmarshal(profileRaw, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if roundTrip.PrePublish == nil || roundTrip.PrePublish.Digest != digest {
		t.Fatalf("frozen profile round-trip = %+v", roundTrip.PrePublish)
	}

	// Old items replay: an approval with no profile validates, and one that
	// selects a profile without its frozen descriptor is refused as corrupt.
	old := loopItem()
	if err := validateFactoryItem(old); err != nil {
		t.Fatalf("legacy item rejected: %v", err)
	}
	bad := loopItem()
	bad.Approvals[0].Config.PrePublishProfile = "marshal-prepush"
	if err := validateFactoryItem(bad); err == nil {
		t.Fatal("an approval naming a profile without its frozen descriptor was accepted")
	}
}
