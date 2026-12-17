package bridge

import (
	"strings"
	"testing"
)

// TestNoAllowlistedFieldLooksLikeASecret is D8's rule for the value
// allowlist: no field whose name suggests a secret, a credential-bearing URL
// or an address is on it. A name that looks like one is never given a value.
func TestNoAllowlistedFieldLooksLikeASecret(t *testing.T) {
	suspect := []string{"secret", "token", "key", "password", "url", "address"}
	for route, fields := range auditValueAllowlist {
		if len(fields) == 0 {
			t.Errorf("%s has an empty value allowlist", route)
			continue
		}
		for field := range fields {
			lower := strings.ToLower(field)
			for _, word := range suspect {
				if strings.Contains(lower, word) {
					t.Errorf("%s: %q is on the value allowlist and its name contains %q", route, field, word)
				}
			}
		}
	}
}

// TestSettingsChangesNamesTheFieldsAndOnlySafeValues pins D8: a field whose
// value differs is named, with its new value only when the field is on the
// route's allowlist, and a field whose value did not change is not listed.
func TestSettingsChangesNamesTheFieldsAndOnlySafeValues(t *testing.T) {
	before := map[string]any{
		"lanes":                float64(12),
		"checkoutGrace":        float64(3600),
		"diskFloor":            "10%",
		"providerLimitPercent": float64(60),
	}
	after := map[string]any{
		"lanes":                float64(16),
		"checkoutGrace":        float64(3600),
		"diskFloor":            "50%",
		"providerLimitPercent": float64(60),
	}
	got := settingsChanges("PUT /api/factory/host-settings", before, after)
	if len(got) != 2 {
		t.Fatalf("changes = %+v, want diskFloor and lanes only", got)
	}
	if got[0].Field != "diskFloor" || got[0].Value == nil || *got[0].Value != "50%" {
		t.Fatalf("change 0 = %+v, want diskFloor = 50%%", got[0])
	}
	if got[1].Field != "lanes" || got[1].Value == nil || *got[1].Value != "16" {
		t.Fatalf("change 1 = %+v, want lanes = 16", got[1])
	}
	// Nothing changed: no changes at all.
	if none := settingsChanges("PUT /api/factory/host-settings", before, before); len(none) != 0 {
		t.Fatalf("unchanged settings named %+v, want none", none)
	}
}

// TestSettingsChangesWalksNestedFactoryDefaults pins that a project's factory
// defaults are named by their nested fields, and that a field outside the
// allowlist is named with no value.
func TestSettingsChangesWalksNestedFactoryDefaults(t *testing.T) {
	before := map[string]any{
		"workspace": "dev@1",
		"factoryDefaults": map[string]any{
			"maxRounds":            float64(2),
			"ciWaitSeconds":        float64(600),
			"ciPollSeconds":        float64(120),
			"implementerRouting":   map[string]any{"model": "a/b", "thinking": "low"},
			"reviewerRouting":      map[string]any{"model": "a/b"},
			"reviewerInstructions": "keep it short",
		},
	}
	after := map[string]any{
		"workspace": "dev@2",
		"factoryDefaults": map[string]any{
			"maxRounds":            float64(3),
			"ciWaitSeconds":        float64(600),
			"ciPollSeconds":        float64(120),
			"implementerRouting":   map[string]any{"model": "a/b", "thinking": "high"},
			"reviewerRouting":      map[string]any{"model": "c/d"},
			"reviewerInstructions": "write it down",
		},
	}
	got := settingsChanges("PUT /api/projects/settings", before, after)
	want := map[string]struct {
		hasValue bool
		value    string
	}{
		"workspace": {false, ""},
		"factoryDefaults.implementerRouting.thinking": {true, "high"},
		"factoryDefaults.maxRounds":                   {true, "3"},
		"factoryDefaults.reviewerInstructions":        {false, ""},
		"factoryDefaults.reviewerRouting.model":       {true, "c/d"},
	}
	if len(got) != len(want) {
		t.Fatalf("changes = %+v, want %d fields", got, len(want))
	}
	for _, change := range got {
		w, ok := want[change.Field]
		if !ok {
			t.Errorf("%q was named and the test knows of no such change", change.Field)
			continue
		}
		if !w.hasValue {
			if change.Value != nil {
				t.Errorf("%q carries a value (%q), want named only", change.Field, *change.Value)
			}
			continue
		}
		if change.Value == nil || *change.Value != w.value {
			t.Errorf("%q = %+v, want value %q", change.Field, change.Value, w.value)
		}
	}
}
