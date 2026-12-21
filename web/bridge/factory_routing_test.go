package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// factoryRoutingModelConfig is the canned config/get result the route-rule
// tests share. It carries a credential-bearing provider and an uncredentialed
// anthropic one (the type the credential rule does not exempt alongside
// openai_codex), the flat direct-model slots, and a discovered model list that
// advertises thinking levels for one model and nothing at all for another.
func factoryRoutingModelConfig() map[string]any {
	return map[string]any{
		"providers": map[string]any{
			"test":  map[string]any{"type": "openai_compatible", "hasKey": true},
			"nokey": map[string]any{"type": "anthropic", "hasKey": false},
		},
		"models": map[string]any{
			"default": "test/model", "fast": "test/fast", "reviewer": "test/model",
		},
		"discovered": map[string]any{
			"test": []map[string]any{
				{"id": "model", "thinkingLevels": []string{"low", "medium", "high"}},
				{"id": "untracked"},
			},
		},
	}
}

// factoryRoutingAPI builds the transport-free API over a control agent whose
// config/get serves cfg, so the route rules can be exercised without the rest
// of the preflight's repository, project and forge fixtures.
func factoryRoutingAPI(t *testing.T, cfg map[string]any) *factoryAPI {
	t.Helper()
	agent := newFakeAgent()
	agent.results["config/get"] = cfg
	return &factoryAPI{fleet: ctlFleet(t, agent)}
}

// TestFactoryValidateRoutesDirectModel pins the core of the direct rule: a
// canonical "<provider>/<model>" validates against the provider set alone, with
// no preset entry anywhere in the configuration.
func TestFactoryValidateRoutesDirectModel(t *testing.T) {
	api := factoryRoutingAPI(t, factoryRoutingModelConfig())
	route := json.RawMessage(`{"model":"test/model"}`)
	if err := api.factoryValidateRoutes(context.Background(), FactoryConfig{ImplementerRouting: route, ReviewerRouting: route}); err != nil {
		t.Fatalf("a directly named model was refused: %v", err)
	}
	// A model ID may itself contain a slash: only the first one splits, so the
	// provider is "test" and the model "vendor/model".
	nested := json.RawMessage(`{"model":"test/vendor/model"}`)
	if err := api.factoryValidateRoutes(context.Background(), FactoryConfig{ImplementerRouting: nested, ReviewerRouting: nested}); err != nil {
		t.Fatalf("a model id containing a slash was refused: %v", err)
	}
}

func TestFactoryValidateRoutesNamesTheFailingRole(t *testing.T) {
	api := factoryRoutingAPI(t, factoryRoutingModelConfig())
	valid := json.RawMessage(`{"model":"test/model"}`)
	for _, tc := range []struct {
		name  string
		route json.RawMessage
		want  string
	}{
		{"no route", nil, "explicit %s model required"},
		{"not a routing object", json.RawMessage(`5`), "explicit %s model required"},
		{"no model", json.RawMessage(`{}`), "explicit %s model required"},
		{"model without a provider", json.RawMessage(`{"model":"noslash"}`), "invalid %s model"},
		{"empty provider", json.RawMessage(`{"model":"/model"}`), "invalid %s model"},
		{"empty model", json.RawMessage(`{"model":"test/"}`), "invalid %s model"},
		{"whitespace in the provider", json.RawMessage(`{"model":"bad provider/model"}`), "invalid %s model"},
		{"unconfigured provider", json.RawMessage(`{"model":"ghost/model"}`), "%s provider unavailable"},
		{"missing credential", json.RawMessage(`{"model":"nokey/model"}`), "%s provider credential unavailable"},
	} {
		for _, role := range []string{"implementer", "reviewer"} {
			t.Run(role+" "+tc.name, func(t *testing.T) {
				conf := FactoryConfig{ImplementerRouting: valid, ReviewerRouting: valid}
				if role == "implementer" {
					conf.ImplementerRouting = tc.route
				} else {
					conf.ReviewerRouting = tc.route
				}
				err := api.factoryValidateRoutes(context.Background(), conf)
				want := errFactoryConfig.Error() + ": " + fmt.Sprintf(tc.want, role)
				if !errors.Is(err, errFactoryConfig) || err == nil || err.Error() != want {
					t.Fatalf("error = %v, want %q", err, want)
				}
			})
		}
	}
}

// TestFactoryValidateRoutesThinkingLevel pins the effort half of the route
// rule: an empty level states none, a level the provider advertised is
// accepted, a level it did not is refused, and a model discovery knows nothing
// about constrains nothing.
func TestFactoryValidateRoutesThinkingLevel(t *testing.T) {
	api := factoryRoutingAPI(t, factoryRoutingModelConfig())
	for _, tc := range []struct {
		name  string
		route string
		want  string
	}{
		{name: "an advertised level", route: `{"model":"test/model","thinking":"high"}`},
		{name: "no level", route: `{"model":"test/model"}`},
		{name: "an undiscovered model takes any token", route: `{"model":"test/untracked","thinking":"whatever"}`},
		{name: "a provider with no discovery", route: `{"model":"test/vendor/model","thinking":"high"}`},
		{
			name:  "a level the provider did not advertise",
			route: `{"model":"test/model","thinking":"turbo"}`,
			want:  "invalid implementer thinking level",
		},
		{
			name:  "whitespace inside the level",
			route: `{"model":"test/model","thinking":"very high"}`,
			want:  "invalid implementer thinking level",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := json.RawMessage(tc.route)
			err := api.factoryValidateRoutes(context.Background(), FactoryConfig{
				ImplementerRouting: route, ReviewerRouting: json.RawMessage(`{"model":"test/model"}`),
			})
			if tc.want == "" {
				if err != nil {
					t.Fatalf("route %s refused: %v", tc.route, err)
				}
				return
			}
			want := errFactoryConfig.Error() + ": " + tc.want
			if !errors.Is(err, errFactoryConfig) || err == nil || err.Error() != want {
				t.Fatalf("error = %v, want %q", err, want)
			}
		})
	}
}

// TestFactoryValidateRoutesReadsALegacyProfile pins the read compatibility the
// specification requires: a route written before direct models names a preset
// profile, which resolves to the configuration's default model. It is refused
// when the configuration names no default to resolve to.
func TestFactoryValidateRoutesReadsALegacyProfile(t *testing.T) {
	legacy := json.RawMessage(`{"profile":"chosen"}`)
	api := factoryRoutingAPI(t, factoryRoutingModelConfig())
	if err := api.factoryValidateRoutes(context.Background(), FactoryConfig{ImplementerRouting: legacy, ReviewerRouting: legacy}); err != nil {
		t.Fatalf("a stored profile route was refused: %v", err)
	}
	// The same route with no default model to resolve to names no model at all.
	nodefault := factoryRoutingModelConfig()
	nodefault["models"] = map[string]any{}
	api = factoryRoutingAPI(t, nodefault)
	err := api.factoryValidateRoutes(context.Background(), FactoryConfig{ImplementerRouting: legacy, ReviewerRouting: legacy})
	want := errFactoryConfig.Error() + ": explicit implementer model required"
	if !errors.Is(err, errFactoryConfig) || err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

// TestFactoryRouteChangeMessageIncludesThinking pins how a route change reads in
// the journal: the model each route names, with the thinking level when it
// states one, and "-" for a route that names nothing.
func TestFactoryRouteChangeMessageIncludesThinking(t *testing.T) {
	before := FactoryConfig{
		ImplementerRouting: json.RawMessage(`{"model":"ollama-cloud/deepseek-v4.1-flash"}`),
		ReviewerRouting:    json.RawMessage(`{"model":"test/model","thinking":"low"}`),
	}
	after := FactoryConfig{
		ImplementerRouting: json.RawMessage(`{"model":"anthropic/claude-opus-4-6","thinking":"high"}`),
		ReviewerRouting:    json.RawMessage(`{"model":"test/model","thinking":"low"}`),
	}
	want := "implementer route ollama-cloud/deepseek-v4.1-flash -> anthropic/claude-opus-4-6 (thinking: high)"
	if got := factoryRouteChangeMessage(before, after); got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
	// A route that states no model reads as "-", and a legacy profile route is
	// labelled by its profile name so a historical entry still reads.
	both := FactoryConfig{
		ImplementerRouting: json.RawMessage(`{"model":"test/model"}`),
		ReviewerRouting:    json.RawMessage(`{"profile":"cheap-review"}`),
	}
	empty := FactoryConfig{
		ImplementerRouting: json.RawMessage(`{}`),
		ReviewerRouting:    json.RawMessage(`{}`),
	}
	want = "implementer route test/model -> -; reviewer route cheap-review -> -"
	if got := factoryRouteChangeMessage(both, empty); got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
	if got := factoryRouteChangeMessage(before, before); got != "" {
		t.Fatalf("an unchanged pair produced %q", got)
	}
}

func TestFactoryRouteSelectionRejectsANullRoute(t *testing.T) {
	for _, field := range []string{"implementerRouting", "reviewerRouting"} {
		var cmd FactoryCommand
		if err := json.Unmarshal([]byte(`{"`+field+`":null}`), &cmd); err != nil {
			t.Fatal(err)
		}
		_, err := factoryRouteSelectionOf(cmd)
		want := errFactoryInput.Error() + ": " + field + " must be a routing object, not null"
		if !errors.Is(err, errFactoryInput) || err == nil || err.Error() != want {
			t.Fatalf("%s: error = %v, want %q", field, err, want)
		}
	}
}

func TestFactoryRouteSelectionReadsAbsentAndPresentRoutes(t *testing.T) {
	var absent FactoryCommand
	if err := json.Unmarshal([]byte(`{"kind":"retry"}`), &absent); err != nil {
		t.Fatal(err)
	}
	sel, err := factoryRouteSelectionOf(absent)
	if err != nil || sel.hasImplementer || sel.hasReviewer {
		t.Fatalf("absent routes: %+v, %v", sel, err)
	}
	var present FactoryCommand
	if err := json.Unmarshal([]byte(`{"reviewerRouting":{"profile":"cheap"}}`), &present); err != nil {
		t.Fatal(err)
	}
	sel, err = factoryRouteSelectionOf(present)
	if err != nil || sel.hasImplementer || !sel.hasReviewer {
		t.Fatalf("one route: %+v, %v", sel, err)
	}
	if string(sel.reviewer) != `{"profile":"cheap"}` {
		t.Fatalf("reviewer route = %s, want the bytes the command carried", sel.reviewer)
	}
	// The reported route is the exact bytes the command carried, whitespace
	// included: a selection that re-encoded the route would silently rewrite
	// the approval's configuration.
	exact := json.RawMessage("{ \"profile\" : \"frontier\" }")
	sel, err = factoryRouteSelectionOf(FactoryCommand{ImplementerRouting: exact})
	if err != nil || !sel.hasImplementer || !bytes.Equal(sel.implementer, exact) {
		t.Fatalf("exact bytes: %+v, %v", sel, err)
	}
}

func TestFactoryValidateRoutesRejectsANilFleet(t *testing.T) {
	api := &factoryAPI{}
	route := json.RawMessage(`{"model":"test/model"}`)
	err := api.factoryValidateRoutes(context.Background(), FactoryConfig{ImplementerRouting: route, ReviewerRouting: route})
	if !errors.Is(err, ErrFactoryUnavailable) || err == nil || err.Error() != ErrFactoryUnavailable.Error()+": fleet unavailable" {
		t.Fatalf("error = %v, want the unavailable error", err)
	}
}

func TestFactoryPreflightUsesTheSharedRouteRules(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("fixture API is %T, want *factoryAPI", f.api)
	}
	conf := FactoryConfig{
		RepoID:             "repo-1",
		ProjectRoot:        f.root,
		TargetBranch:       "main",
		Native:             true,
		ImplementerRouting: json.RawMessage(`{"model":"ghost/model"}`),
		ReviewerRouting:    factoryDefaultsRouting(),
	}
	err := api.preflight(context.Background(), conf, "route-preflight")
	want := errFactoryConfig.Error() + ": implementer provider unavailable"
	if !errors.Is(err, errFactoryConfig) || err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

// setFactoryModelConfig replaces the canned config/get result. The fake agent
// reads its results under its own lock, so the write takes the same one.
func setFactoryModelConfig(f *factoryDefaultsFixture, cfg map[string]any) {
	f.agent.mu.Lock()
	f.agent.results["config/get"] = cfg
	f.agent.mu.Unlock()
}

// routingFixture is the offline HTTP fixture whose model configuration serves
// factoryRoutingModelConfig, so a retry can name models the rules accept and
// models they refuse.
func routingFixture(t *testing.T) *factoryDefaultsFixture {
	t.Helper()
	f := newFactoryDefaultsFixture(t)
	setFactoryModelConfig(f, factoryRoutingModelConfig())
	return f
}

// blockedRoutedItem creates and approves a work item through the real surface,
// then parks it on a decision — the position a retry is applied from. Its
// approval names the harness's own model for both roles.
func blockedRoutedItem(t *testing.T, f *factoryDefaultsFixture) FactoryItem {
	t.Helper()
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch:       "main",
		ImplementerRouting: factoryDefaultsRouting(),
		ReviewerRouting:    factoryDefaultsRouting(),
	}})
	item := f.created(t, f.handoff("create-1", f.root))
	approved, err := f.api.Command(context.Background(), item.ID, FactoryCommand{RequestID: "approve-1", Kind: "approve", ExpectedVersion: item.Version})
	if err != nil {
		t.Fatal(err)
	}
	blocked, err := f.store.Update(approved.ID, "park", approved.Version, json.RawMessage(`{"decision":"conflict"}`), func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "block", Kind: "conflict", Reason: "the run stalled"}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return blocked
}

// retryCommand sends a retry for item through the HTTP surface the studio uses.
func retryCommand(t *testing.T, f *factoryDefaultsFixture, item FactoryItem, body any) *httptest.ResponseRecorder {
	t.Helper()
	return doReq(t, f.srv, http.MethodPost, "/api/factory/items/"+item.ID+"/commands", body, f.headers())
}

// commandError decodes a command refusal's status, code and message.
func commandError(t *testing.T, rec *httptest.ResponseRecorder) (string, string) {
	t.Helper()
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	decodeBody(t, rec, &body)
	return body.Code, body.Error
}

func TestFactoryRouteOnlyRetryAcceptsAValidRoute(t *testing.T) {
	f := routingFixture(t)
	item := blockedRoutedItem(t, f)
	route := json.RawMessage(`{"model":"test/alternate"}`)
	rec := retryCommand(t, f, item, map[string]any{
		"requestId": "retry-1", "kind": "retry", "decisionId": "block", "reason": "the implementer model stalls",
		"expectedVersion": item.Version, "additionalRounds": 2, "implementerRouting": json.RawMessage(`{"model":"test/alternate"}`),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("retry: status %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, rec, &body)
	got := body.Item
	if len(got.Approvals) != 2 {
		t.Fatalf("approvals = %d, want 2", len(got.Approvals))
	}
	previous := item.Approvals[len(item.Approvals)-1]
	a := got.Approvals[len(got.Approvals)-1]
	if a.Plan != previous.Plan || a.Spec != previous.Spec || a.PlanHash != previous.PlanHash {
		t.Fatalf("approval did not carry the plan and specification over: %+v", a)
	}
	if !bytes.Equal(a.Config.ImplementerRouting, route) {
		t.Fatalf("implementer routing = %s, want %s", a.Config.ImplementerRouting, route)
	}
	grant := got.Grants[len(got.Grants)-1]
	if grant.AdditionalRounds != 2 || grant.Reason != "the implementer model stalls" {
		t.Fatalf("grant = %+v", grant)
	}
}

func TestFactoryRouteOnlyRetryRefusesAnInvalidRoute(t *testing.T) {
	for _, tc := range []struct {
		name  string
		role  string
		route json.RawMessage
		why   string
	}{
		{"not a routing object", "implementer", json.RawMessage(`5`), "model required"},
		{"no model", "implementer", json.RawMessage(`{}`), "model required"},
		{"uncanonical model", "implementer", json.RawMessage(`{"model":"noslash"}`), "invalid implementer model"},
		{"unknown thinking level", "implementer", json.RawMessage(`{"model":"test/model","thinking":"turbo"}`), "invalid implementer thinking level"},
		{"unconfigured provider", "implementer", json.RawMessage(`{"model":"ghost/model"}`), "implementer provider unavailable"},
		{"missing credential", "implementer", json.RawMessage(`{"model":"nokey/model"}`), "implementer provider credential unavailable"},
		{"unknown reviewer provider", "reviewer", json.RawMessage(`{"model":"ghost/model"}`), "reviewer provider unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := routingFixture(t)
			item := blockedRoutedItem(t, f)
			cmd := map[string]any{
				"requestId": "retry-1", "kind": "retry", "decisionId": "block", "reason": "the model stalls",
				"expectedVersion": item.Version, "additionalRounds": 1,
			}
			if tc.role == "implementer" {
				cmd["implementerRouting"] = tc.route
			} else {
				cmd["reviewerRouting"] = tc.route
			}
			rec := retryCommand(t, f, item, cmd)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
			}
			code, message := commandError(t, rec)
			if code != "unsupported" || !strings.Contains(message, tc.why) || !strings.Contains(message, tc.role) {
				t.Fatalf("error code=%q message=%q, want unsupported naming the %s", code, message, tc.role)
			}
			saved, err := f.store.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			before, _ := json.Marshal(item)
			after, _ := json.Marshal(saved)
			if !bytes.Equal(before, after) {
				t.Fatalf("refused retry changed the item: %s", after)
			}
		})
	}
}

func TestFactoryRouteOnlyRetryRefusesAnInvalidInheritedRoute(t *testing.T) {
	f := routingFixture(t)
	item := blockedRoutedItem(t, f)
	// The provider the approval's untouched implementer route names is
	// withdrawn from the model configuration after the approval was granted.
	withdrawn := factoryRoutingModelConfig()
	delete(withdrawn["providers"].(map[string]any), "test")
	setFactoryModelConfig(f, withdrawn)
	rec := retryCommand(t, f, item, map[string]any{
		"requestId": "retry-1", "kind": "retry", "decisionId": "block", "reason": "the reviewer model stalls",
		"expectedVersion": item.Version, "additionalRounds": 1, "reviewerRouting": json.RawMessage(`{"model":"test/alternate"}`),
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
	code, message := commandError(t, rec)
	if code != "unsupported" || !strings.Contains(message, "implementer provider unavailable") {
		t.Fatalf("error code=%q message=%q, want the untouched implementer route named", code, message)
	}
}

func TestFactoryRouteOnlyRetryRefusesANullRoute(t *testing.T) {
	f := routingFixture(t)
	item := blockedRoutedItem(t, f)
	rec := retryCommand(t, f, item, map[string]any{
		"requestId": "retry-1", "kind": "retry", "decisionId": "block", "reason": "the implementer model stalls",
		"expectedVersion": item.Version, "additionalRounds": 1, "implementerRouting": nil,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
	code, message := commandError(t, rec)
	if code != "invalid_input" || !strings.Contains(message, "implementerRouting must be a routing object, not null") {
		t.Fatalf("error code=%q message=%q", code, message)
	}
	saved, err := f.store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Version != item.Version || len(saved.Approvals) != 1 || len(saved.Grants) != 1 {
		t.Fatalf("refused retry changed the item: %+v", saved)
	}
}

func TestFactoryRouteOnlyRetryIsNotBlockedByAnUnrelatedPreflightCondition(t *testing.T) {
	f := routingFixture(t)
	// The approval names a workspace the fleet cannot resolve. An approval is
	// append-only, so the item is built directly rather than through the
	// surface, whose preflight would refuse that workspace at approval time.
	created, err := f.store.Create(f.handoff("create-1", f.root), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	item, err := f.store.Update(created.ID, "approve", created.Version, json.RawMessage(`{"approve":true}`), func(dst *FactoryItem) error {
		conf := dst.Draft.Config
		conf.Native = false
		conf.Workspace = "repo:missing-template"
		conf.TargetBranch = "main"
		conf.ImplementerRouting = factoryDefaultsRouting()
		conf.ReviewerRouting = factoryDefaultsRouting()
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: dst.Draft.Plan, Spec: dst.Draft.Spec, PlanHash: FactoryPlanHash(dst.Draft.Plan, dst.Draft.Spec), Config: conf, ApprovedAt: time.Now()}}
		dst.Grants = []FactoryGrant{{ID: "initial", Reason: "initial approval", AdditionalRounds: 5, At: time.Now()}}
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "block", Kind: "conflict", Reason: "the run stalled"}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	replacement := FactoryCreate{
		RequestID: "replacement",
		Title:     "Add the thing",
		Plan:      "implement the thing a different way",
		Config: FactoryConfig{
			RepoID:                   "repo-1",
			ProjectRoot:              f.root,
			TargetBranch:             "main",
			Workspace:                "repo:missing-template",
			ImplementerRouting:       factoryDefaultsRouting(),
			ReviewerRouting:          factoryDefaultsRouting(),
			NoRequiredCIAcknowledged: true,
		},
	}
	refused := retryCommand(t, f, item, map[string]any{
		"requestId": "retry-replacement", "kind": "retry", "decisionId": "block", "reason": "replace the plan",
		"expectedVersion": item.Version, "additionalRounds": 1, "replacement": replacement,
	})
	if refused.Code != http.StatusUnprocessableEntity || !strings.Contains(refused.Body.String(), "workspace unavailable") {
		t.Fatalf("plan replacement: status %d, body %s", refused.Code, refused.Body.String())
	}
	accepted := retryCommand(t, f, item, map[string]any{
		"requestId": "retry-route", "kind": "retry", "decisionId": "block", "reason": "the implementer model stalls",
		"expectedVersion": item.Version, "additionalRounds": 1, "implementerRouting": json.RawMessage(`{"profile":"alternate"}`),
	})
	if accepted.Code != http.StatusOK {
		t.Fatalf("route-only retry: status %d, body %s", accepted.Code, accepted.Body.String())
	}
}

func TestFactoryRouteOnlyRetryWithAReplacementValidatesTheCombinedConfig(t *testing.T) {
	f := routingFixture(t)
	item := blockedRoutedItem(t, f)
	replacement := FactoryCreate{
		RequestID: "replacement",
		Title:     "Add the thing",
		Plan:      "implement the thing a different way",
		Spec:      "replace the specification too",
		Config: FactoryConfig{
			RepoID:                   "repo-1",
			ProjectRoot:              f.root,
			TargetBranch:             "main",
			Native:                   true,
			ImplementerRouting:       json.RawMessage(`{"profile":"alternate"}`),
			ReviewerRouting:          json.RawMessage(`{"profile":"alternate"}`),
			NoRequiredCIAcknowledged: true,
		},
	}
	rec := retryCommand(t, f, item, map[string]any{
		"requestId": "retry-1", "kind": "retry", "decisionId": "block", "reason": "new plan and new implementer",
		"expectedVersion": item.Version, "additionalRounds": 1,
		"implementerRouting": json.RawMessage(`{"profile":"chosen"}`), "replacement": replacement,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, rec, &body)
	a := body.Item.Approvals[len(body.Item.Approvals)-1]
	if a.Plan != replacement.Plan || a.Spec != replacement.Spec {
		t.Fatalf("approval plan/spec = %q/%q, want the replacement's", a.Plan, a.Spec)
	}
	if !bytes.Equal(a.Config.ImplementerRouting, json.RawMessage(`{"profile":"chosen"}`)) {
		t.Fatalf("implementer routing = %s, want the route the command supplied", a.Config.ImplementerRouting)
	}
	if !bytes.Equal(a.Config.ReviewerRouting, json.RawMessage(`{"profile":"alternate"}`)) {
		t.Fatalf("reviewer routing = %s, want the replacement's, not the previous approval's", a.Config.ReviewerRouting)
	}
}

func TestFactoryPlanReplacementRetryWithoutRoutesIsUnchanged(t *testing.T) {
	f := routingFixture(t)
	item := blockedRoutedItem(t, f)
	replacement := FactoryCreate{
		RequestID: "replacement",
		Title:     "Add the thing",
		Plan:      "implement the thing a different way",
		Config: FactoryConfig{
			RepoID:                   "repo-1",
			ProjectRoot:              f.root,
			TargetBranch:             "release",
			Native:                   true,
			ImplementerRouting:       json.RawMessage(`{"profile":"alternate"}`),
			ReviewerRouting:          factoryDefaultsRouting(),
			NoRequiredCIAcknowledged: true,
		},
	}
	rec := retryCommand(t, f, item, map[string]any{
		"requestId": "retry-1", "kind": "retry", "decisionId": "block", "reason": "replace the plan",
		"expectedVersion": item.Version, "additionalRounds": 1, "replacement": replacement,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, rec, &body)
	if len(body.Item.Approvals) != 2 {
		t.Fatalf("approvals = %d, want 2", len(body.Item.Approvals))
	}
	a := body.Item.Approvals[len(body.Item.Approvals)-1]
	want := replacement
	if err := factoryNormalize(&want); err != nil {
		t.Fatal(err)
	}
	if a.Plan != replacement.Plan || a.Spec != replacement.Spec || a.PlanHash != FactoryPlanHash(replacement.Plan, replacement.Spec) {
		t.Fatalf("approval did not take the replacement's plan: %+v", a)
	}
	sameFactoryConfig(t, a.Config, want.Config)
}

func TestFactoryRouteOnlyRetryReplaysToTheOriginalItem(t *testing.T) {
	f := routingFixture(t)
	item := blockedRoutedItem(t, f)
	cmd := map[string]any{
		"requestId": "retry-1", "kind": "retry", "decisionId": "block", "reason": "the implementer model stalls",
		"expectedVersion": item.Version, "additionalRounds": 1, "implementerRouting": json.RawMessage(`{"profile":"alternate"}`),
	}
	first := retryCommand(t, f, item, cmd)
	if first.Code != http.StatusOK {
		t.Fatalf("retry: status %d, body %s", first.Code, first.Body.String())
	}
	var once struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, first, &once)
	replay := retryCommand(t, f, item, cmd)
	if replay.Code != http.StatusOK {
		t.Fatalf("replay: status %d, body %s", replay.Code, replay.Body.String())
	}
	var twice struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, replay, &twice)
	if twice.Item.Version != once.Item.Version || len(twice.Item.Approvals) != 2 {
		t.Fatalf("replay = %s@%d with %d approvals, want the original %s@%d", twice.Item.ID, twice.Item.Version, len(twice.Item.Approvals), once.Item.ID, once.Item.Version)
	}
	changed := map[string]any{
		"requestId": "retry-1", "kind": "retry", "decisionId": "block", "reason": "a different reason for the same request",
		"expectedVersion": item.Version, "additionalRounds": 1, "implementerRouting": json.RawMessage(`{"profile":"alternate"}`),
	}
	if rec := retryCommand(t, f, item, changed); rec.Code != http.StatusConflict {
		t.Fatalf("changed content: status %d, body %s", rec.Code, rec.Body.String())
	}
}

// TestFactoryRouteOnlyRetryReplaysAfterTheProviderIsWithdrawn pins the replay
// promise: a replayed route-only retry returns the original item even when
// the provider the route it named has since been withdrawn from the model
// configuration. The replay is answered from the recorded request, not
// re-validated.
func TestFactoryRouteOnlyRetryReplaysAfterTheProviderIsWithdrawn(t *testing.T) {
	f := routingFixture(t)
	item := blockedRoutedItem(t, f)
	cmd := map[string]any{
		"requestId": "retry-1", "kind": "retry", "decisionId": "block", "reason": "the implementer model stalls",
		"expectedVersion": item.Version, "additionalRounds": 1, "implementerRouting": json.RawMessage(`{"model":"test/alternate"}`),
	}
	first := retryCommand(t, f, item, cmd)
	if first.Code != http.StatusOK {
		t.Fatalf("retry: status %d, body %s", first.Code, first.Body.String())
	}
	var once struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, first, &once)
	// The provider the retry named is withdrawn from the model configuration.
	withdrawn := factoryRoutingModelConfig()
	delete(withdrawn["providers"].(map[string]any), "test")
	setFactoryModelConfig(f, withdrawn)
	replay := retryCommand(t, f, item, cmd)
	if replay.Code != http.StatusOK {
		t.Fatalf("replay after the provider was withdrawn: status %d, body %s", replay.Code, replay.Body.String())
	}
	var twice struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, replay, &twice)
	if twice.Item.Version != once.Item.Version || len(twice.Item.Approvals) != 2 {
		t.Fatalf("replay = %s@%d with %d approvals, want the original %s@%d", twice.Item.ID, twice.Item.Version, len(twice.Item.Approvals), once.Item.ID, once.Item.Version)
	}
}

func TestFactoryFollowUpReviewerRoutingValidationAndRetry(t *testing.T) {
	t.Run("validate allows unset followUpReviewerRouting and rejects invalid", func(t *testing.T) {
		f := newFactoryDefaultsFixture(t)
		api := f.api.(*factoryAPI)
		valid := FactoryConfig{
			ImplementerRouting: json.RawMessage(`{"model":"test/model"}`),
			ReviewerRouting:    json.RawMessage(`{"model":"test/model"}`),
		}
		if err := api.factoryValidateRoutes(context.Background(), valid); err != nil {
			t.Fatalf("unset followUpReviewerRouting rejected: %v", err)
		}
		valid.FollowUpReviewerRouting = json.RawMessage(`{"model":"test/model","thinking":"low"}`)
		if err := api.factoryValidateRoutes(context.Background(), valid); err != nil {
			t.Fatalf("valid followUpReviewerRouting rejected: %v", err)
		}
		invalid := valid
		invalid.FollowUpReviewerRouting = json.RawMessage(`{"model":"ghost/model"}`)
		err := api.factoryValidateRoutes(context.Background(), invalid)
		if err == nil || !strings.Contains(err.Error(), "follow-up reviewer provider unavailable") {
			t.Fatalf("err = %v, want follow-up reviewer provider unavailable", err)
		}
	})

	t.Run("retry updates followUpReviewerRouting and rejects null", func(t *testing.T) {
		f := routingFixture(t)
		item := blockedRoutedItem(t, f)

		bad := retryCommand(t, f, item, map[string]any{
			"requestId": "retry-null", "kind": "retry", "decisionId": "block", "reason": "bad",
			"expectedVersion": item.Version, "additionalRounds": 1, "followUpReviewerRouting": nil,
		})
		if bad.Code != http.StatusBadRequest {
			t.Fatalf("null followUpReviewerRouting status = %d, body %s", bad.Code, bad.Body.String())
		}
		code, msg := commandError(t, bad)
		if code != "invalid_input" || !strings.Contains(msg, "followUpReviewerRouting must be a routing object, not null") {
			t.Fatalf("code=%q msg=%q", code, msg)
		}

		route := json.RawMessage(`{"model":"test/alternate"}`)
		okRec := retryCommand(t, f, item, map[string]any{
			"requestId": "retry-ok", "kind": "retry", "decisionId": "block", "reason": "use faster follow-up reviewer",
			"expectedVersion": item.Version, "additionalRounds": 1, "followUpReviewerRouting": route,
		})
		if okRec.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s", okRec.Code, okRec.Body.String())
		}
		var body struct {
			Item FactoryItem `json:"item"`
		}
		decodeBody(t, okRec, &body)
		if len(body.Item.Approvals) != 2 {
			t.Fatalf("approvals = %d, want 2", len(body.Item.Approvals))
		}
		latest := body.Item.Approvals[1]
		if !bytes.Equal(latest.Config.FollowUpReviewerRouting, route) {
			t.Fatalf("followUpReviewerRouting = %s, want %s", latest.Config.FollowUpReviewerRouting, route)
		}
		if !bytes.Equal(latest.Config.ReviewerRouting, item.Approvals[0].Config.ReviewerRouting) {
			t.Fatalf("reviewerRouting changed unexpectedly to %s", latest.Config.ReviewerRouting)
		}
		lastEvent := body.Item.History[len(body.Item.History)-1]
		if lastEvent.Kind != "route_changed" || !strings.Contains(lastEvent.Message, "follow-up reviewer route - -> test/alternate") {
			t.Fatalf("history event = %+v", lastEvent)
		}
	})
}

// TestFactoryRouteRoleChangesNamesMovedRoles pins the per-role table a bulk
// route change answers with: every role whose route moved, by the label it had
// and the label it now has, in implementer, reviewer, follow-up reviewer order
// — and nothing for a pair whose routes are the ones in force.
func TestFactoryRouteRoleChangesNamesMovedRoles(t *testing.T) {
	base := FactoryConfig{
		ImplementerRouting:      json.RawMessage(`{"model":"test/model"}`),
		ReviewerRouting:         json.RawMessage(`{"model":"test/model","thinking":"low"}`),
		FollowUpReviewerRouting: json.RawMessage(`{"model":"test/fast"}`),
	}
	for _, tc := range []struct {
		name   string
		mutate func(*FactoryConfig)
		want   []contract.FactoryRouteRoleChange
	}{
		{
			name:   "the implementer",
			mutate: func(c *FactoryConfig) { c.ImplementerRouting = json.RawMessage(`{"model":"test/alternate"}`) },
			want:   []contract.FactoryRouteRoleChange{{Role: "implementer", From: "test/model", To: "test/alternate"}},
		},
		{
			name: "the reviewer, thinking level included",
			mutate: func(c *FactoryConfig) {
				c.ReviewerRouting = json.RawMessage(`{"model":"test/alternate","thinking":"high"}`)
			},
			want: []contract.FactoryRouteRoleChange{{Role: "reviewer", From: "test/model (thinking: low)", To: "test/alternate (thinking: high)"}},
		},
		{
			name:   "the follow-up reviewer, dropping its route",
			mutate: func(c *FactoryConfig) { c.FollowUpReviewerRouting = nil },
			want:   []contract.FactoryRouteRoleChange{{Role: "followUpReviewer", From: "test/fast", To: "-"}},
		},
		{
			name:   "a pair whose routes did not move",
			mutate: func(*FactoryConfig) {},
			want:   []contract.FactoryRouteRoleChange{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			after := base
			tc.mutate(&after)
			got := factoryRouteRoleChanges(base, after)
			if len(got) != len(tc.want) {
				t.Fatalf("roles = %+v, want %+v", got, tc.want)
			}
			for n := range tc.want {
				if got[n] != tc.want[n] {
					t.Fatalf("role %d = %+v, want %+v", n, got[n], tc.want[n])
				}
			}
		})
	}
	// The journal message and the result table report the same roles: the
	// message names them in prose, the result in JSON keys, and neither is
	// derived from the other, so this asserts they agree rather than that one
	// is built from the other.
	moved := base
	moved.ImplementerRouting = json.RawMessage(`{"model":"test/alternate"}`)
	moved.ReviewerRouting = json.RawMessage(`{"model":"test/alternate","thinking":"low"}`)
	roles := factoryRouteRoleChanges(base, moved)
	prose := map[string]string{"implementer": "implementer", "reviewer": "reviewer", "followUpReviewer": "follow-up reviewer"}
	parts := strings.Split(factoryRouteChangeMessage(base, moved), "; ")
	if len(roles) != 2 || len(parts) != len(roles) {
		t.Fatalf("roles = %+v, message parts = %v, want one part per moved role", roles, parts)
	}
	for _, r := range roles {
		named := false
		for _, part := range parts {
			named = named || strings.HasPrefix(part, prose[r.Role]+" route ")
		}
		if !named {
			t.Fatalf("the message %v does not name the %s role that %+v reports", parts, r.Role, roles)
		}
	}
}

// TestFactoryValidateRouteSelectionNamesTheRole pins the bulk command's
// validation: a null route is invalid input naming the field the request
// carried it in, and an uncanonical model is the configuration refusal naming
// the role at fault.
func TestFactoryValidateRouteSelectionNamesTheRole(t *testing.T) {
	api := factoryRoutingAPI(t, factoryRoutingModelConfig())
	// A role the request leaves out of the selection is not validated at all.
	if err := api.factoryValidateRouteSelection(context.Background(), factoryRouteSelection{}); err != nil {
		t.Fatalf("an empty selection was refused: %v", err)
	}
	_, err := factoryRouteSetSelectionOf(contract.FactoryRouteSet{Reviewer: json.RawMessage(` null `)})
	want := errFactoryInput.Error() + ": routes.reviewer must be a routing object, not null"
	if !errors.Is(err, errFactoryInput) || err == nil || err.Error() != want {
		t.Fatalf("null route: error = %v, want %q", err, want)
	}
	sel, err := factoryRouteSetSelectionOf(contract.FactoryRouteSet{Reviewer: json.RawMessage(`{"model":"ollama/"}`)})
	if err != nil {
		t.Fatal(err)
	}
	err = api.factoryValidateRouteSelection(context.Background(), sel)
	if !errors.Is(err, errFactoryConfig) || err == nil || !strings.Contains(err.Error(), "invalid reviewer model") {
		t.Fatalf("invalid route: error = %v, want the reviewer's invalid-model refusal", err)
	}
	// A valid route of the same selection passes, so the refusal above is the
	// route's and not the selection's.
	good, err := factoryRouteSetSelectionOf(contract.FactoryRouteSet{
		Reviewer: json.RawMessage(`{"model":"test/model","thinking":"high"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := api.factoryValidateRouteSelection(context.Background(), good); err != nil {
		t.Fatalf("a valid reviewer route was refused: %v", err)
	}
}
