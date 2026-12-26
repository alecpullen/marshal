package bridge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQuickDecisionsHostSettings(t *testing.T) {
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatalf("open factory store: %v", err)
	}
	// A full value is stored.
	full := FactoryHostSettings{
		Lanes:          1,
		QuickDecisions: &FactoryQuickDecisions{Model: "ollama-cloud/clef:27b", Fallback: "opencode-go/clef-2:35b-a3b"},
	}
	got, _, err := store.PutHostSettings(full, "")
	if err != nil {
		t.Fatalf("full value refused: %v", err)
	}
	if got.QuickDecisions == nil || *got.QuickDecisions != *full.QuickDecisions {
		t.Fatalf("stored quick decisions = %+v", got.QuickDecisions)
	}

	// A model with no fallback is stored too.
	only := FactoryHostSettings{Lanes: 1, QuickDecisions: &FactoryQuickDecisions{Model: "ollama-cloud/clef:27b"}}
	if _, _, err := store.PutHostSettings(only, ""); err != nil {
		t.Fatalf("model without fallback refused: %v", err)
	}

	// No model is refused.
	noModel := FactoryHostSettings{Lanes: 1, QuickDecisions: &FactoryQuickDecisions{}}
	if _, _, err := store.PutHostSettings(noModel, ""); err == nil || !strings.Contains(err.Error(), "is not <provider>/<model>") {
		t.Fatalf("no model: err = %v", err)
	}

	// A bad reference is refused, with and without a fallback.
	for name, qd := range map[string]FactoryQuickDecisions{
		"model no slash":    {Model: "clef:27b"},
		"model space":       {Model: " ollama-cloud/clef:27b"},
		"fallback no slash": {Model: "ollama-cloud/clef:27b", Fallback: "clef-2"},
		"fallback same":     {Model: "ollama-cloud/clef:27b", Fallback: "ollama-cloud/clef:27b"},
		"fallback space":    {Model: "ollama-cloud/clef:27b", Fallback: "ollama-cloud/clef:27b "},
	} {
		s := FactoryHostSettings{Lanes: 1, QuickDecisions: &qd}
		if _, _, err := store.PutHostSettings(s, ""); err == nil {
			t.Errorf("%s: accepted %+v", name, qd)
		}
	}

	// Settings without the member keep their bytes.
	plain := FactoryHostSettings{Lanes: 1}
	if _, _, err := store.PutHostSettings(plain, ""); err != nil {
		t.Fatalf("plain settings refused: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(store.dir, factoryHostSettingsFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "quickDecisions") {
		t.Fatalf("settings without the member carry it: %s", raw)
	}
}
