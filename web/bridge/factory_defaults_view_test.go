package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// defaultsOf answers the defaults view for root, with no repository scope,
// against the offline fixture: a real factory API over a temp-dir journal and a
// fake control agent whose config/get the test owns.
func (f *factoryDefaultsFixture) defaultsOf(t *testing.T, root string) FactoryDefaultsView {
	t.Helper()
	concrete, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("factory API is %T, not *factoryAPI", f.api)
	}
	view, err := concrete.Defaults(context.Background(), root, nil)
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	return view
}

// assertDefaultField pins one field's entry: its source, and its value as the
// JSON a client reads. An empty want means no value is carried.
func assertDefaultField(t *testing.T, view FactoryDefaultsView, name, source, want string) {
	t.Helper()
	entry, ok := view.Fields[name]
	if !ok {
		t.Fatalf("field %q is missing from the answer: %v", name, view.Fields)
	}
	if entry.Source != source {
		t.Fatalf("field %q came from %q, want %q", name, entry.Source, source)
	}
	if want == "" {
		if len(entry.Value) != 0 {
			t.Fatalf("field %q carries value %s, want none", name, entry.Value)
		}
		return
	}
	if !bytes.Equal(entry.Value, json.RawMessage(want)) {
		t.Fatalf("field %q has value %s, want %s", name, entry.Value, want)
	}
}

// requiredFields answers the required list's field paths, so a test reads them
// as a set.
func requiredFields(view FactoryDefaultsView) map[string]string {
	out := make(map[string]string, len(view.Required))
	for _, field := range view.Required {
		out[field.Field] = field.Reason
	}
	return out
}

// TestDefaultsViewFieldsAndSources answers the three projects the plan names —
// factory defaults only, agent defaults only, and neither — and pins each
// field's effective value and the layer that supplied it.
func TestDefaultsViewFieldsAndSources(t *testing.T) {
	f := newFactoryDefaultsFixture(t)

	defaultsOnly := t.TempDir()
	if err := f.fleet.ws.AddProject(defaultsOnly); err != nil {
		t.Fatal(err)
	}
	f.putSettings(t, defaultsOnly, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch:         "develop",
		HostID:               "local",
		ImplementerRouting:   json.RawMessage(`{"model":"test/model"}`),
		ReviewerRouting:      json.RawMessage(`{"model":"test/model"}`),
		ReviewerInstructions: "review the diff",
		MaxRounds:            4,
		CIPollSeconds:        20,
		CIWaitSeconds:        60,
		ImplementerSubagents: &FactorySubagentOverrides{Enabled: boolPtr(true)},
	}})

	agentOnly := t.TempDir()
	if err := f.fleet.ws.AddProject(agentOnly); err != nil {
		t.Fatal(err)
	}
	f.putSettings(t, agentOnly, ProjectSettings{
		Workspace: "published",
		Routing:   json.RawMessage(`{"model":"test/model"}`),
	})

	neither := t.TempDir()
	if err := f.fleet.ws.AddProject(neither); err != nil {
		t.Fatal(err)
	}

	// Factory defaults only. Every field they state is theirs; the rest is unset
	// rather than filled with a zero value.
	view := f.defaultsOf(t, defaultsOnly)
	assertDefaultField(t, view, "targetBranch", factorySourceProjectFactoryDefaults, `"develop"`)
	assertDefaultField(t, view, "hostId", factorySourceProjectFactoryDefaults, `"local"`)
	assertDefaultField(t, view, "implementerRouting", factorySourceProjectFactoryDefaults, `{"model":"test/model"}`)
	assertDefaultField(t, view, "reviewerRouting", factorySourceProjectFactoryDefaults, `{"model":"test/model"}`)
	assertDefaultField(t, view, "reviewerInstructions", factorySourceProjectFactoryDefaults, `"review the diff"`)
	assertDefaultField(t, view, "maxRounds", factorySourceProjectFactoryDefaults, `4`)
	assertDefaultField(t, view, "ciPollSeconds", factorySourceProjectFactoryDefaults, `20`)
	assertDefaultField(t, view, "ciWaitSeconds", factorySourceProjectFactoryDefaults, `60`)
	assertDefaultField(t, view, "workspace", factorySourceUnset, "")
	assertDefaultField(t, view, "implementerSubagents", factorySourceProjectFactoryDefaults, `{"enabled":true}`)
	assertDefaultField(t, view, "reviewerSubagents", factorySourceUnset, "")
	if strings.TrimSpace(view.SettingsVersion) == "" {
		t.Fatal("the answer carries no settings version")
	}

	// Agent defaults only. The three fields they cover are theirs; nothing else
	// is filled by them.
	view = f.defaultsOf(t, agentOnly)
	assertDefaultField(t, view, "workspace", factorySourceProjectAgentDefaults, `"published"`)
	assertDefaultField(t, view, "implementerRouting", factorySourceProjectAgentDefaults, `{"model":"test/model"}`)
	assertDefaultField(t, view, "reviewerRouting", factorySourceProjectAgentDefaults, `{"model":"test/model"}`)
	assertDefaultField(t, view, "targetBranch", factorySourceUnset, "")
	assertDefaultField(t, view, "maxRounds", factorySourceUnset, "")

	// Neither: every field is unset, and the answer is still complete.
	view = f.defaultsOf(t, neither)
	for _, field := range factoryInheritableFields {
		assertDefaultField(t, view, field.name, factorySourceUnset, "")
	}
	if view.Repositories == nil {
		t.Fatal("the answer carries no repositories list")
	}
}

// TestDefaultsViewListsRequiredRoutes: a project with no route defaults lists
// both routes, each with the sentence a refusal would give and where to put the
// value.
func TestDefaultsViewListsRequiredRoutes(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch: "main",
		// No routes, and a workspace, so the routes are the only gaps.
		Workspace: "ws://published/example",
	}})

	view := f.defaultsOf(t, f.root)
	required := requiredFields(view)
	for _, role := range []string{"implementer", "reviewer"} {
		field := "config." + role + "Routing"
		reason, ok := required[field]
		if !ok {
			t.Fatalf("%s is not listed as required: %v", field, required)
		}
		want := "explicit " + role + " model required; name one in " + field
		if reason != want {
			t.Fatalf("%s's reason is %q, want %q", field, reason, want)
		}
	}
	if _, ok := required["config.maxRounds"]; ok {
		t.Fatalf("a field no preflight requires is listed: %v", required)
	}
}

// TestDefaultsViewADefaultPoolSatisfiesTheImplementer: a project whose factory
// defaults name an implementer pool does not list implementerRouting as
// required, because the inherited pool fills the implementer side and a route
// named to satisfy the answer would beat the pool (priority routing R12).
func TestDefaultsViewADefaultPoolSatisfiesTheImplementer(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch:    "main",
		Workspace:       "ws://published/example",
		ImplementerPool: "pilot",
		ReviewerRouting: json.RawMessage(`{"model":"test/model"}`),
	}})

	view := f.defaultsOf(t, f.root)
	assertDefaultField(t, view, "implementerPool", factorySourceProjectFactoryDefaults, `"pilot"`)
	assertDefaultField(t, view, "implementerRouting", factorySourceUnset, "")
	required := requiredFields(view)
	if _, ok := required["config.implementerRouting"]; ok {
		t.Fatalf("implementerRouting is listed as required despite the default pool: %v", required)
	}
}

// TestDefaultsViewReportsHostDefaultPools: a pool filled from the host's
// default pool is attributed to the host defaults layer, so the view agrees
// with what a create would inherit.
func TestDefaultsViewReportsHostDefaultPools(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch: "main",
		Workspace:    "ws://published/example",
	}})
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{
		Lanes: 4,
		ProviderPools: []FactoryProviderPool{{
			Name:   "pilot",
			Routes: []FactoryProviderPoolRoute{{Model: "test/model"}},
		}},
		DefaultImplementerPool: "pilot",
		DefaultReviewerPool:    "pilot",
	}, ""); err != nil {
		t.Fatalf("seed host settings: %v", err)
	}

	view := f.defaultsOf(t, f.root)
	assertDefaultField(t, view, "implementerPool", factorySourceHostDefaults, `"pilot"`)
	assertDefaultField(t, view, "reviewerPool", factorySourceHostDefaults, `"pilot"`)
	required := requiredFields(view)
	if _, ok := required["config.implementerRouting"]; ok {
		t.Fatalf("implementerRouting is listed as required despite the host default pool: %v", required)
	}
}

// TestDefaultsViewReportsABadDefault: a stored default that does not validate is
// answered with the field's source and the sentence a create would be refused
// with, and with no value that could be relied on. The rest of the answer is
// still served.
func TestDefaultsViewReportsABadDefault(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	// Stored through the store rather than the settings surface, because the
	// surface refuses to write it: this is the record a hand edit or an older
	// binary leaves behind, which is what the view has to survive.
	if err := f.fleet.ws.PutProjectSettings(f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch: "main",
		MaxRounds:    -1,
	}}); err != nil {
		t.Fatal(err)
	}

	view := f.defaultsOf(t, f.root)
	entry, ok := view.Fields["maxRounds"]
	if !ok {
		t.Fatalf("maxRounds is missing from the answer: %v", view.Fields)
	}
	if entry.Source != factorySourceProjectFactoryDefaults {
		t.Fatalf("maxRounds came from %q, want the project's factory defaults", entry.Source)
	}
	if entry.Problem == "" {
		t.Fatal("a default that does not validate is reported without a problem")
	}
	if !strings.Contains(entry.Problem, "maxRounds must not be negative") {
		t.Fatalf("the problem is %q, want the validator's own sentence", entry.Problem)
	}
	if len(entry.Value) != 0 {
		t.Fatalf("maxRounds carries value %s, which nothing may inherit from", entry.Value)
	}
	// The record is refused by preflight, so nothing is inherited from any of
	// it: the fields it does state are not reported as values either.
	assertDefaultField(t, view, "targetBranch", factorySourceUnset, "")
	// The poisoned record answers no required list: a list built from the empty
	// resolved configuration would name settings the project does state.
	if len(view.Required) != 0 {
		t.Fatalf("required = %+v, want none for a stored default that does not validate", view.Required)
	}
}

// TestDefaultsViewListsOnlyKeyedProviders: the models list is every provider the
// configuration holds a key for, each model as the canonical reference a route
// takes, with its thinking levels, and the default model marked.
func TestDefaultsViewListsOnlyKeyedProviders(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	f.agent.results["config/get"] = map[string]any{
		"providers": map[string]any{
			"test":   map[string]any{"type": "openai_compatible", "hasKey": true},
			"nokey":  map[string]any{"type": "openai_compatible"},
			"empty":  map[string]any{"type": "openai_compatible", "hasKey": true},
			"absent": map[string]any{"type": "openai_compatible", "hasKey": true},
		},
		"models": map[string]any{"default": "test/big"},
		"discovered": map[string]any{
			"test": []map[string]any{
				{"id": "big", "thinkingLevels": []string{"low", "high"}},
				{"id": "small"},
			},
			"nokey": []map[string]any{{"id": "hidden"}},
			"empty": []map[string]any{},
		},
	}

	view := f.defaultsOf(t, f.root)
	if view.ModelsUnavailable != "" {
		t.Fatalf("the answer reports models unavailable: %q", view.ModelsUnavailable)
	}
	refs := make([]string, 0, len(view.Models))
	for _, model := range view.Models {
		refs = append(refs, model.Ref)
	}
	// Both providers with a key and nothing discovered are listed by their
	// provider half, and neither unkeyed provider contributes anything.
	want := []string{"absent/", "empty/", "test/big", "test/small"}
	if strings.Join(refs, ",") != strings.Join(want, ",") {
		t.Fatalf("models = %v, want %v", refs, want)
	}
	big := view.Models[2]
	if big.Ref != "test/big" || !big.Default {
		t.Fatalf("the default model is not marked: %+v", big)
	}
	if len(big.ThinkingLevels) != 2 {
		t.Fatalf("test/big's thinking levels = %v, want two", big.ThinkingLevels)
	}
	if view.Models[0].Note != factoryDefaultsNoModels {
		t.Fatalf("a keyed provider with no models is listed as %+v, want the note", view.Models[0])
	}
}

// TestDefaultsViewWithoutModelConfig: a model configuration that cannot be read
// is not a refusal. The view is answered without models, and says why.
func TestDefaultsViewWithoutModelConfig(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	f.agent.refusals = map[string]*childError{"config/get": {Code: -32603, Message: "no configuration"}}

	view := f.defaultsOf(t, f.root)
	if view.ModelsUnavailable != factoryDefaultsModelUnavailable {
		t.Fatalf("modelsUnavailable = %q, want %q", view.ModelsUnavailable, factoryDefaultsModelUnavailable)
	}
	if len(view.Models) != 0 {
		t.Fatalf("a failed read answered models: %+v", view.Models)
	}
	// The rest of the answer is served: a client that means to send its own
	// routes still reads which fields the project fills.
	if _, ok := view.Fields["workspace"]; !ok {
		t.Fatalf("the fields are missing from an answer without models: %v", view.Fields)
	}
}

// TestEffectiveRouteFromModel pins the route that is already current: a stored
// {model, thinking} pair is answered as it is, with nothing marked as resolved.
func TestEffectiveRouteFromModel(t *testing.T) {
	got := factoryEffectiveRoute(json.RawMessage(`{"model":"test/big","thinking":"high"}`), "implementer", factoryModelConfig{})
	if got == nil {
		t.Fatal("a route naming its model was dropped")
	}
	if got.Model != "test/big" || got.Thinking != "high" || got.ResolvedFrom != "" {
		t.Fatalf("route = %+v, want the stored pair unchanged", got)
	}
	// An absent route, and one that names nothing usable, answer nothing.
	for _, route := range []json.RawMessage{nil, json.RawMessage(`null`), json.RawMessage(`{}`), json.RawMessage(`{"profile":""}`)} {
		if got := factoryEffectiveRoute(route, "implementer", factoryModelConfig{}); got != nil {
			t.Fatalf("route %s answered %+v, want nothing", route, got)
		}
	}
}

// TestEffectiveRouteFromOverrides pins the preset era's per-role selection: the
// model the route's overrides name for this role, marked as resolved from the
// profile.
func TestEffectiveRouteFromOverrides(t *testing.T) {
	route := json.RawMessage(`{"profile":"single","overrides":{"implementer":"test/a","reviewer":"test/b"}}`)
	// The default model is a different one, so an implementation that fell back
	// to it instead of reading the override is caught.
	m := factoryModelConfig{}
	m.Models.Default = "test/default"

	implementer := factoryEffectiveRoute(route, "implementer", m)
	if implementer == nil || implementer.Model != "test/a" || implementer.ResolvedFrom != "profile" {
		t.Fatalf("implementer route = %+v, want test/a resolved from the profile", implementer)
	}
	reviewer := factoryEffectiveRoute(route, "reviewer", m)
	if reviewer == nil || reviewer.Model != "test/b" || reviewer.ResolvedFrom != "profile" {
		t.Fatalf("reviewer route = %+v, want test/b resolved from the profile", reviewer)
	}
}

// TestEffectiveRouteFromBareProfile pins the preset era's other shape: a route
// that names a profile and no override resolves to the configuration's current
// default model, which is what the route rules check it against.
func TestEffectiveRouteFromBareProfile(t *testing.T) {
	m := factoryModelConfig{}
	m.Models.Default = "test/default"

	got := factoryEffectiveRoute(json.RawMessage(`{"profile":"single"}`), "reviewer", m)
	if got == nil || got.Model != "test/default" || got.ResolvedFrom != "profile" {
		t.Fatalf("route = %+v, want the configuration's default model", got)
	}

	// A configuration that names no default leaves the route unresolved, and an
	// entry with an empty model is not a route a client can send.
	if got := factoryEffectiveRoute(json.RawMessage(`{"profile":"single"}`), "reviewer", factoryModelConfig{}); got != nil {
		t.Fatalf("a profile with no default model answered %+v, want nothing", got)
	}
}
