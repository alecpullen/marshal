package bridge

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// assertFactoryRoutes pins both roles' routes to want: an empty want means the
// field stays unset, a non-empty one means both roles carry exactly those
// bytes.
func assertFactoryRoutes(t *testing.T, c FactoryConfig, want string) {
	t.Helper()
	for _, route := range []struct {
		role string
		raw  json.RawMessage
	}{
		{"implementer", c.ImplementerRouting},
		{"reviewer", c.ReviewerRouting},
	} {
		if want == "" {
			if len(route.raw) != 0 {
				t.Fatalf("%s routing = %q, want unset", route.role, route.raw)
			}
			continue
		}
		if !bytes.Equal(route.raw, json.RawMessage(want)) {
			t.Fatalf("%s routing = %q, want %q", route.role, route.raw, want)
		}
	}
}

// TestFactoryAgentRoutingRouteOnly pins the shape of resolution's lower
// precedence level for routing: the project's own {model, thinking} route is
// inherited, restated in the canonical shape so unknown keys do not travel with
// it, and a stored message that names no route — absent, null, malformed, or
// carrying neither a model nor a profile — contributes no fallback at all. The
// stored message is only ever read.
func TestFactoryAgentRoutingRouteOnly(t *testing.T) {
	cases := []struct {
		name    string
		routing json.RawMessage
		want    string // "" means neither route is supplied
	}{
		{name: "missing"},
		{name: "null", routing: json.RawMessage(`null`)},
		{name: "malformed", routing: json.RawMessage(`{"model":`)},
		{name: "not an object", routing: json.RawMessage(`["chosen"]`)},
		{name: "no route field", routing: json.RawMessage(`{"mode":"ask"}`)},
		{name: "null model", routing: json.RawMessage(`{"model":null}`)},
		{name: "non-string model", routing: json.RawMessage(`{"model":7}`)},
		{name: "empty model", routing: json.RawMessage(`{"model":""}`)},
		{
			name:    "a model",
			routing: json.RawMessage(`{"model":"test/model"}`),
			want:    `{"model":"test/model"}`,
		},
		{
			name:    "a model and a thinking level",
			routing: json.RawMessage(`{"model":"test/model","thinking":"high"}`),
			want:    `{"model":"test/model","thinking":"high"}`,
		},
		{
			name:    "extra fields are dropped",
			routing: json.RawMessage(`{"model":"test/model","overrides":{"implementer":"other"},"mode":"ask"}`),
			want:    `{"model":"test/model"}`,
		},
		{
			name:    "a legacy profile route is carried through",
			routing: json.RawMessage(`{"profile":"chosen"}`),
			want:    `{"profile":"chosen"}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := append(json.RawMessage(nil), tc.routing...)
			ps := ProjectSettings{Workspace: "ws://published/example", Routing: tc.routing}
			got := factoryApplyProjectAgentDefaults(FactoryConfig{}, ps)
			assertFactoryRoutes(t, got, tc.want)
			if !bytes.Equal(ps.Routing, before) {
				t.Fatalf("stored routing changed to %q, want %q", ps.Routing, before)
			}
			// The fallback is idempotent: a second pass over its own output
			// changes nothing, which is what makes the two precedence levels
			// compose in the order the contract states.
			if again := factoryApplyProjectAgentDefaults(got, ps); !reflect.DeepEqual(again, got) {
				t.Fatalf("fallback is not idempotent: %+v then %+v", got, again)
			}
		})
	}

	// An explicit route is never rewritten, extra fields and all, and a route
	// the handoff wrote as an empty object stays exactly that: the fallback
	// applies to an unset route, not to a set one.
	project := ProjectSettings{Routing: json.RawMessage(`{"model":"test/model","overrides":{"implementer":"other"}}`)}
	conf := FactoryConfig{
		ImplementerRouting: json.RawMessage(`{"model":"test/mine","overrides":{"reviewer":"other"}}`),
		ReviewerRouting:    json.RawMessage(`{}`),
	}
	got := factoryApplyProjectAgentDefaults(conf, project)
	if !bytes.Equal(got.ImplementerRouting, conf.ImplementerRouting) {
		t.Fatalf("implementer routing = %q, want the explicit %q", got.ImplementerRouting, conf.ImplementerRouting)
	}
	if !bytes.Equal(got.ReviewerRouting, json.RawMessage(`{}`)) {
		t.Fatalf("reviewer routing = %q, want the explicit empty object", got.ReviewerRouting)
	}
}

// TestFactoryThinkingOnlyRouteInheritsTheProjectModel pins the completion of a
// thinking-only route: a draft that raises the effort without choosing a model
// takes the model its project's own route names, from the agent settings first
// and from the project's factory defaults second. A route that names a model,
// or names no effort, is never rewritten.
func TestFactoryThinkingOnlyRouteInheritsTheProjectModel(t *testing.T) {
	thinkingOnly := json.RawMessage(`{"thinking":"high"}`)
	full := json.RawMessage(`{"model":"test/model","thinking":"low"}`)
	for _, tc := range []struct {
		name     string
		routing  json.RawMessage
		defaults *FactoryDefaults
		want     string
	}{
		{
			name:    "from the project's agent route",
			routing: json.RawMessage(`{"model":"test/agent"}`),
			want:    `{"model":"test/agent","thinking":"high"}`,
		},
		{
			name:     "from the project's factory defaults",
			defaults: &FactoryDefaults{ImplementerRouting: json.RawMessage(`{"model":"test/defaults"}`), ReviewerRouting: json.RawMessage(`{"model":"test/defaults"}`)},
			want:     `{"model":"test/defaults","thinking":"high"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ps := ProjectSettings{Routing: tc.routing, FactoryDefaults: tc.defaults}
			conf := FactoryConfig{ImplementerRouting: thinkingOnly, ReviewerRouting: thinkingOnly}
			got := factoryApplyProjectAgentDefaults(conf, ps)
			assertFactoryRoutes(t, got, tc.want)
		})
	}

	// Nothing to inherit: the thinking-only route is left exactly as written,
	// so preflight reports the missing model against the route that has it.
	got := factoryApplyProjectAgentDefaults(FactoryConfig{
		ImplementerRouting: thinkingOnly, ReviewerRouting: thinkingOnly,
	}, ProjectSettings{})
	assertFactoryRoutes(t, got, `{"thinking":"high"}`)

	// A route that names a model keeps it, and a route with no effort states
	// nothing to complete.
	got = factoryApplyProjectAgentDefaults(FactoryConfig{
		ImplementerRouting: full, ReviewerRouting: json.RawMessage(`{"model":"test/mine"}`),
	}, ProjectSettings{Routing: json.RawMessage(`{"model":"test/project"}`)})
	if !bytes.Equal(got.ImplementerRouting, full) {
		t.Fatalf("implementer routing = %q, want the explicit %q", got.ImplementerRouting, full)
	}
	if !bytes.Equal(got.ReviewerRouting, json.RawMessage(`{"model":"test/mine"}`)) {
		t.Fatalf("reviewer routing = %q, want the explicit model", got.ReviewerRouting)
	}
}

// TestFactoryResolveDefaultsReadsANullRouteAsUnset pins resolution's reading of
// a route a request writes as the JSON literal null. A null route states no
// route, so the project's routing profile applies exactly as it would to an
// omitted field — and because resolution works on a copy of the request, the
// request keeps the bytes the journal hashed for a replay.
func TestFactoryResolveDefaultsReadsANullRouteAsUnset(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	f.putSettings(t, f.root, ProjectSettings{Routing: json.RawMessage(`{"model":"test/model"}`)})
	req := f.handoff("create-null-route", f.root)
	req.Config.ImplementerRouting = json.RawMessage(`null`)
	req.Config.ReviewerRouting = json.RawMessage(`null`)
	implementerBefore := append(json.RawMessage(nil), req.Config.ImplementerRouting...)
	reviewerBefore := append(json.RawMessage(nil), req.Config.ReviewerRouting...)
	resolved := f.resolve(t, req)
	// The project's profile reached both routes, which is what a null route
	// failing to inherit would have prevented.
	assertFactoryRoutes(t, resolved, `{"model":"test/model"}`)
	// The request itself still carries the literal it wrote: resolution copied
	// the configuration, it did not rewrite it.
	if !bytes.Equal(req.Config.ImplementerRouting, implementerBefore) || !bytes.Equal(req.Config.ReviewerRouting, reviewerBefore) {
		t.Fatalf("request routes = %q/%q, want the %q/%q it carried", req.Config.ImplementerRouting, req.Config.ReviewerRouting, implementerBefore, reviewerBefore)
	}
	// Unset, not literal-null: the resolved route is the profile's own bytes
	// rather than the four bytes the request wrote.
	if bytes.Equal(resolved.ImplementerRouting, []byte("null")) || bytes.Equal(resolved.ReviewerRouting, []byte("null")) {
		t.Fatalf("resolved routes = %q/%q, want the project's profile", resolved.ImplementerRouting, resolved.ReviewerRouting)
	}
}

// TestFactoryDefaultsApplyPerTypeUnsetRules pins the per-type definition of
// "unset" from the specification's §4.3: a string default applies to an empty
// handoff string, an int default to a zero one, a json.RawMessage default to a
// nil or zero-length one, and a check-list default only to a nil list. In
// every case a value the handoff sets itself wins, and a non-nil empty check
// list is an explicit choice that survives.
func TestFactoryDefaultsApplyPerTypeUnsetRules(t *testing.T) {
	defCheck := FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 7}
	handoffCheck := FactoryCheckKey{Kind: "commit_status", Name: "gate", AppID: 0}

	bytesEqual := func(t *testing.T, got json.RawMessage, want string) {
		t.Helper()
		if !bytes.Equal(got, json.RawMessage(want)) {
			t.Fatalf("raw message = %q, want %q", got, want)
		}
	}

	cases := []struct {
		field string
		def   func(*FactoryDefaults)
		set   func(*FactoryConfig)
		// wantDefault asserts the default applied to the unset handoff.
		wantDefault func(*testing.T, FactoryConfig)
		// wantSet asserts the handoff's own value survived the merge.
		wantSet func(*testing.T, FactoryConfig)
	}{
		{
			field: "targetBranch",
			def:   func(d *FactoryDefaults) { d.TargetBranch = "main" },
			set:   func(c *FactoryConfig) { c.TargetBranch = "release" },
			wantDefault: func(t *testing.T, c FactoryConfig) {
				if c.TargetBranch != "main" {
					t.Fatalf("targetBranch = %q, want default %q", c.TargetBranch, "main")
				}
			},
			wantSet: func(t *testing.T, c FactoryConfig) {
				if c.TargetBranch != "release" {
					t.Fatalf("targetBranch = %q, want handoff %q", c.TargetBranch, "release")
				}
			},
		},
		{
			field: "workspace",
			def:   func(d *FactoryDefaults) { d.Workspace = "ws://published/example" },
			set:   func(c *FactoryConfig) { c.Workspace = "ws://handoff/example" },
			wantDefault: func(t *testing.T, c FactoryConfig) {
				if c.Workspace != "ws://published/example" {
					t.Fatalf("workspace = %q, want default %q", c.Workspace, "ws://published/example")
				}
			},
			wantSet: func(t *testing.T, c FactoryConfig) {
				if c.Workspace != "ws://handoff/example" {
					t.Fatalf("workspace = %q, want handoff %q", c.Workspace, "ws://handoff/example")
				}
			},
		},
		{
			field: "hostId",
			def:   func(d *FactoryDefaults) { d.HostID = "local" },
			set:   func(c *FactoryConfig) { c.HostID = "remote" },
			wantDefault: func(t *testing.T, c FactoryConfig) {
				if c.HostID != "local" {
					t.Fatalf("hostId = %q, want default %q", c.HostID, "local")
				}
			},
			wantSet: func(t *testing.T, c FactoryConfig) {
				if c.HostID != "remote" {
					t.Fatalf("hostId = %q, want handoff %q", c.HostID, "remote")
				}
			},
		},
		{
			field: "implementerRouting",
			def: func(d *FactoryDefaults) {
				d.ImplementerRouting = json.RawMessage(`{"model":"test/frontier"}`)
			},
			set: func(c *FactoryConfig) { c.ImplementerRouting = json.RawMessage(`{}`) },
			wantDefault: func(t *testing.T, c FactoryConfig) {
				bytesEqual(t, c.ImplementerRouting, `{"model":"test/frontier"}`)
			},
			wantSet: func(t *testing.T, c FactoryConfig) {
				bytesEqual(t, c.ImplementerRouting, `{}`)
			},
		},
		{
			field: "implementerRoutingNull",
			def: func(d *FactoryDefaults) {
				d.ImplementerRouting = json.RawMessage(`{"model":"test/frontier"}`)
			},
			set: func(c *FactoryConfig) { c.ImplementerRouting = json.RawMessage(`null`) },
			wantDefault: func(t *testing.T, c FactoryConfig) {
				bytesEqual(t, c.ImplementerRouting, `{"model":"test/frontier"}`)
			},
			wantSet: func(t *testing.T, c FactoryConfig) {
				bytesEqual(t, c.ImplementerRouting, `null`)
			},
		},
		{
			field: "reviewerRouting",
			def: func(d *FactoryDefaults) {
				d.ReviewerRouting = json.RawMessage(`{"model":"test/frontier"}`)
			},
			set: func(c *FactoryConfig) { c.ReviewerRouting = json.RawMessage(`{}`) },
			wantDefault: func(t *testing.T, c FactoryConfig) {
				bytesEqual(t, c.ReviewerRouting, `{"model":"test/frontier"}`)
			},
			wantSet: func(t *testing.T, c FactoryConfig) {
				bytesEqual(t, c.ReviewerRouting, `{}`)
			},
		},
		{
			field: "reviewerRoutingNull",
			def: func(d *FactoryDefaults) {
				d.ReviewerRouting = json.RawMessage(`{"model":"test/frontier"}`)
			},
			set: func(c *FactoryConfig) { c.ReviewerRouting = json.RawMessage(`null`) },
			wantDefault: func(t *testing.T, c FactoryConfig) {
				bytesEqual(t, c.ReviewerRouting, `{"model":"test/frontier"}`)
			},
			wantSet: func(t *testing.T, c FactoryConfig) {
				bytesEqual(t, c.ReviewerRouting, `null`)
			},
		},
		{
			field: "reviewerInstructions",
			def:   func(d *FactoryDefaults) { d.ReviewerInstructions = "be terse" },
			set:   func(c *FactoryConfig) { c.ReviewerInstructions = "be thorough" },
			wantDefault: func(t *testing.T, c FactoryConfig) {
				if c.ReviewerInstructions != "be terse" {
					t.Fatalf("reviewerInstructions = %q, want default %q", c.ReviewerInstructions, "be terse")
				}
			},
			wantSet: func(t *testing.T, c FactoryConfig) {
				if c.ReviewerInstructions != "be thorough" {
					t.Fatalf("reviewerInstructions = %q, want handoff %q", c.ReviewerInstructions, "be thorough")
				}
			},
		},
		{
			field: "expectedChecks",
			def:   func(d *FactoryDefaults) { d.ExpectedChecks = []FactoryCheckKey{defCheck} },
			set:   func(c *FactoryConfig) { c.ExpectedChecks = []FactoryCheckKey{} },
			wantDefault: func(t *testing.T, c FactoryConfig) {
				if c.ExpectedChecks == nil {
					t.Fatal("expectedChecks = nil, want the default's non-nil list")
				}
				if len(c.ExpectedChecks) != 1 || c.ExpectedChecks[0] != defCheck {
					t.Fatalf("expectedChecks = %+v, want the default's list", c.ExpectedChecks)
				}
			},
			wantSet: func(t *testing.T, c FactoryConfig) {
				if c.ExpectedChecks == nil {
					t.Fatal("expectedChecks = nil, want the handoff's explicitly empty list")
				}
				if len(c.ExpectedChecks) != 0 {
					t.Fatalf("expectedChecks = %+v, want an empty list", c.ExpectedChecks)
				}
			},
		},
		{
			field: "expectedChecksOverride",
			def:   func(d *FactoryDefaults) { d.ExpectedChecks = []FactoryCheckKey{defCheck} },
			set: func(c *FactoryConfig) {
				c.ExpectedChecks = []FactoryCheckKey{handoffCheck}
			},
			wantDefault: func(t *testing.T, c FactoryConfig) {
				if len(c.ExpectedChecks) != 1 || c.ExpectedChecks[0] != defCheck {
					t.Fatalf("expectedChecks = %+v, want the default's list", c.ExpectedChecks)
				}
			},
			wantSet: func(t *testing.T, c FactoryConfig) {
				if len(c.ExpectedChecks) != 1 || c.ExpectedChecks[0] != handoffCheck {
					t.Fatalf("expectedChecks = %+v, want the handoff's list", c.ExpectedChecks)
				}
			},
		},
		{
			field: "maxRounds",
			def:   func(d *FactoryDefaults) { d.MaxRounds = 9 },
			set:   func(c *FactoryConfig) { c.MaxRounds = 3 },
			wantDefault: func(t *testing.T, c FactoryConfig) {
				if c.MaxRounds != 9 {
					t.Fatalf("maxRounds = %d, want default %d", c.MaxRounds, 9)
				}
			},
			wantSet: func(t *testing.T, c FactoryConfig) {
				if c.MaxRounds != 3 {
					t.Fatalf("maxRounds = %d, want handoff %d", c.MaxRounds, 3)
				}
			},
		},
		{
			field: "ciPollSeconds",
			def:   func(d *FactoryDefaults) { d.CIPollSeconds = 7 },
			set:   func(c *FactoryConfig) { c.CIPollSeconds = 2 },
			wantDefault: func(t *testing.T, c FactoryConfig) {
				if c.CIPollSeconds != 7 {
					t.Fatalf("ciPollSeconds = %d, want default %d", c.CIPollSeconds, 7)
				}
			},
			wantSet: func(t *testing.T, c FactoryConfig) {
				if c.CIPollSeconds != 2 {
					t.Fatalf("ciPollSeconds = %d, want handoff %d", c.CIPollSeconds, 2)
				}
			},
		},
		{
			field: "ciWaitSeconds",
			def:   func(d *FactoryDefaults) { d.CIWaitSeconds = 900 },
			set:   func(c *FactoryConfig) { c.CIWaitSeconds = 60 },
			wantDefault: func(t *testing.T, c FactoryConfig) {
				if c.CIWaitSeconds != 900 {
					t.Fatalf("ciWaitSeconds = %d, want default %d", c.CIWaitSeconds, 900)
				}
			},
			wantSet: func(t *testing.T, c FactoryConfig) {
				if c.CIWaitSeconds != 60 {
					t.Fatalf("ciWaitSeconds = %d, want handoff %d", c.CIWaitSeconds, 60)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.field, func(t *testing.T) {
			d := &FactoryDefaults{}
			tc.def(d)

			tc.wantDefault(t, factoryMergeDefaults(FactoryConfig{}, d))

			handoff := FactoryConfig{}
			tc.set(&handoff)
			tc.wantSet(t, factoryMergeDefaults(handoff, d))
		})
	}

	// A zero-length raw message is unset, exactly as the factory preflight
	// treats it.
	d := &FactoryDefaults{ImplementerRouting: json.RawMessage(`{"model":"test/frontier"}`)}
	if got := factoryMergeDefaults(FactoryConfig{ImplementerRouting: json.RawMessage{}}, d); !bytes.Equal(got.ImplementerRouting, d.ImplementerRouting) {
		t.Fatalf("zero-length implementerRouting = %q, want the default", got.ImplementerRouting)
	}

	// A nil handoff check list inherits, and the inherited list is a copy:
	// mutating it must never reach the stored defaults.
	d = &FactoryDefaults{ExpectedChecks: []FactoryCheckKey{defCheck}}
	got := factoryMergeDefaults(FactoryConfig{}, d)
	if got.ExpectedChecks == nil {
		t.Fatal("expectedChecks = nil, want the default's list")
	}
	if &got.ExpectedChecks[0] == &d.ExpectedChecks[0] {
		t.Fatal("expectedChecks aliases the defaults' backing array")
	}
	got.ExpectedChecks[0].Name = "mutated"
	if d.ExpectedChecks[0].Name != "build" {
		t.Fatalf("stored default mutated to %q", d.ExpectedChecks[0].Name)
	}

	// A nil default leaves the handoff untouched, including check-list
	// nil-ness.
	handoff := FactoryConfig{
		RepoID:         "repo-1",
		ProjectRoot:    "/repo",
		Native:         true,
		TargetBranch:   "main",
		ExpectedChecks: nil,
	}
	if got := factoryMergeDefaults(handoff, nil); !reflect.DeepEqual(got, handoff) {
		t.Fatalf("nil defaults changed the handoff: %+v, want %+v", got, handoff)
	}
}

// TestFactoryDefaultsNeverSupplyNonInheritableFields pins that the type is the
// rule: the five non-inheritable fields are structurally absent, and a merge
// never invents a value for them.
func TestFactoryDefaultsNeverSupplyNonInheritableFields(t *testing.T) {
	typ := reflect.TypeOf(FactoryDefaults{})
	present := make(map[string]bool, typ.NumField())
	names := make([]string, 0, typ.NumField())
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		present[name] = true
		names = append(names, name)
	}
	for _, name := range []string{"RepoID", "ProjectRoot", "Native", "ImplementerAuto", "NoRequiredCIAcknowledged"} {
		if present[name] {
			t.Fatalf("FactoryDefaults carries non-inheritable field %q", name)
		}
	}
	// AutoAnswerRecommendation is here because it lives on the type, not
	// because a handoff inherits it: it is a project policy the controller
	// reads at answer time, and factoryMergeDefaults never copies it into a
	// configuration.
	want := []string{"TargetBranch", "Workspace", "HostID", "ImplementerRouting", "ReviewerRouting", "ReviewerInstructions", "ExpectedChecks", "MaxRounds", "MaxMerges", "CIPollSeconds", "CIWaitSeconds", "ImplementerSubagents", "ReviewerSubagents", "FollowUpReviewerRouting", "AutoAnswerRecommendation", "OCR", "PrePublishProfile", "ScheduleConcurrency", "AutoSettle", "Escalation", "ImplementerPool", "ReviewerPool", "ChecksNotWaited"}
	if len(names) != len(want) {
		t.Fatalf("FactoryDefaults fields = %v, want exactly %v", names, want)
	}
	for _, name := range want {
		if !present[name] {
			t.Fatalf("FactoryDefaults is missing inheritable field %q (has %v)", name, names)
		}
	}

	full := &FactoryDefaults{
		TargetBranch:            "main",
		Workspace:               "ws://published/example",
		HostID:                  "local",
		ImplementerRouting:      json.RawMessage(`{"model":"test/frontier"}`),
		ReviewerRouting:         json.RawMessage(`{"model":"test/frontier"}`),
		FollowUpReviewerRouting: json.RawMessage(`{"model":"test/flash"}`),
		ReviewerInstructions:    "be terse",
		ExpectedChecks:          []FactoryCheckKey{{Kind: "check_run", Name: "build", AppID: 7}},
		MaxRounds:               9,
		CIPollSeconds:           7,
		CIWaitSeconds:           900,
		PrePublishProfile:       "marshal-prepush",
	}

	set := FactoryConfig{
		RepoID:                   "repo-1",
		ProjectRoot:              "/path/to/project",
		Native:                   true,
		ImplementerAuto:          true,
		NoRequiredCIAcknowledged: true,
	}
	got := factoryMergeDefaults(set, full)
	if got.RepoID != "repo-1" || got.ProjectRoot != "/path/to/project" || !got.Native || !got.ImplementerAuto || !got.NoRequiredCIAcknowledged {
		t.Fatalf("merge changed non-inheritable fields: %+v", got)
	}

	// The same holds when the handoff sets them false: a default never turns
	// one of them true.
	unset := FactoryConfig{RepoID: "repo-1", ProjectRoot: "/path/to/project"}
	got = factoryMergeDefaults(unset, full)
	if got.Native || got.ImplementerAuto || got.NoRequiredCIAcknowledged {
		t.Fatalf("merge supplied a non-inheritable field: %+v", got)
	}
	if got.RepoID != "repo-1" || got.ProjectRoot != "/path/to/project" {
		t.Fatalf("merge changed identity fields: %+v", got)
	}
}

// TestFactoryValidateDefaults pins the validation subset from the
// specification's §4.6: nil is valid, the limits are not negative, the host is
// local when set, and each expected check carries a valid identity. The
// validator never fills anything in.
func TestFactoryValidateDefaults(t *testing.T) {
	cases := []struct {
		name    string
		d       *FactoryDefaults
		wantErr string // substring the error must name; "" means valid
	}{
		{name: "nil"},
		{name: "zero value", d: &FactoryDefaults{}},
		{
			name:    "negative maxRounds",
			d:       &FactoryDefaults{MaxRounds: -1},
			wantErr: "maxRounds",
		},
		{
			name:    "negative ciPollSeconds",
			d:       &FactoryDefaults{CIPollSeconds: -1},
			wantErr: "ciPollSeconds",
		},
		{
			name:    "negative ciWaitSeconds",
			d:       &FactoryDefaults{CIWaitSeconds: -1},
			wantErr: "ciWaitSeconds",
		},
		{
			name:    "non-local host",
			d:       &FactoryDefaults{HostID: "remote"},
			wantErr: "hostId",
		},
		{
			name: "local host",
			d:    &FactoryDefaults{HostID: "local"},
		},
		{
			name:    "check without a name",
			d:       &FactoryDefaults{ExpectedChecks: []FactoryCheckKey{{Kind: "check_run", AppID: 7}}},
			wantErr: "expectedChecks",
		},
		{
			name:    "check with an unknown kind",
			d:       &FactoryDefaults{ExpectedChecks: []FactoryCheckKey{{Kind: "issue", Name: "build", AppID: 7}}},
			wantErr: "expectedChecks",
		},
		{
			name:    "check_run without an app id",
			d:       &FactoryDefaults{ExpectedChecks: []FactoryCheckKey{{Kind: "check_run", Name: "build"}}},
			wantErr: "expectedChecks",
		},
		{
			name:    "commit_status with an app id",
			d:       &FactoryDefaults{ExpectedChecks: []FactoryCheckKey{{Kind: "commit_status", Name: "gate", AppID: 7}}},
			wantErr: "expectedChecks",
		},
		{
			name: "valid checks and limits",
			d: &FactoryDefaults{
				TargetBranch:         "main",
				Workspace:            "ws://published/example",
				HostID:               "local",
				ImplementerRouting:   json.RawMessage(`{"model":"test/frontier"}`),
				ReviewerRouting:      json.RawMessage(`{"model":"test/frontier"}`),
				ReviewerInstructions: "be terse",
				ExpectedChecks: []FactoryCheckKey{
					{Kind: "check_run", Name: "build", AppID: 7},
					{Kind: "commit_status", Name: "gate"},
				},
				MaxRounds:     9,
				CIPollSeconds: 7,
				CIWaitSeconds: 900,
			},
		},
		{name: "empty check list"},
		{
			name: "explicitly empty check list",
			d:    &FactoryDefaults{ExpectedChecks: []FactoryCheckKey{}},
		},
		{
			name: "named implementer pool",
			d:    &FactoryDefaults{ImplementerPool: "pilot"},
		},
		{
			name:    "implementer pool with surrounding white space",
			d:       &FactoryDefaults{ImplementerPool: " pilot "},
			wantErr: "implementerPool",
		},
		{
			name: "implementer pool beside a default route",
			d: &FactoryDefaults{
				ImplementerPool:    "pilot",
				ImplementerRouting: json.RawMessage(`{"model":"test/model"}`),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := factoryValidateDefaults(tc.d)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("factoryValidateDefaults() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("factoryValidateDefaults() = nil, want an error")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q does not name %q", err, tc.wantErr)
			}
		})
	}

	// The validator never fills the built-in limits in: a zero stays zero, so
	// a handoff can still inherit the default.
	d := &FactoryDefaults{}
	if err := factoryValidateDefaults(d); err != nil {
		t.Fatalf("factoryValidateDefaults() = %v", err)
	}
	if d.MaxRounds != 0 || d.CIPollSeconds != 0 || d.CIWaitSeconds != 0 || d.HostID != "" {
		t.Fatalf("validator filled the defaults: %+v", d)
	}
}

// assertPreSliceConfiguration asserts, field by field, the configuration the
// bootstrap factory produced for a handoff that states its own target branch
// and routings, before project defaults existed. The host and the three
// limits are the values normalisation contributes, so they appear here even
// though the handoff never set them.
func assertPreSliceConfiguration(t *testing.T, got FactoryConfig, root string) {
	t.Helper()
	want := FactoryConfig{
		RepoID:                   "repo-1",
		ProjectRoot:              root,
		HostID:                   "local",
		TargetBranch:             "main",
		Native:                   true,
		ImplementerRouting:       factoryDefaultsRouting(),
		ReviewerRouting:          factoryDefaultsRouting(),
		NoRequiredCIAcknowledged: true,
		MaxRounds:                5,
		MaxMerges:                6,
		CIPollSeconds:            15,
		CIWaitSeconds:            1800,
	}
	if got.RepoID != want.RepoID {
		t.Errorf("repoId = %q, want %q", got.RepoID, want.RepoID)
	}
	if got.ProjectRoot != want.ProjectRoot {
		t.Errorf("projectRoot = %q, want %q", got.ProjectRoot, want.ProjectRoot)
	}
	if got.HostID != want.HostID {
		t.Errorf("hostId = %q, want the built-in %q", got.HostID, want.HostID)
	}
	if got.TargetBranch != want.TargetBranch {
		t.Errorf("targetBranch = %q, want %q", got.TargetBranch, want.TargetBranch)
	}
	if got.Workspace != "" {
		t.Errorf("workspace = %q, want empty", got.Workspace)
	}
	if got.Native != want.Native {
		t.Errorf("native = %v, want %v", got.Native, want.Native)
	}
	if !bytes.Equal(got.ImplementerRouting, want.ImplementerRouting) {
		t.Errorf("implementerRouting = %q, want %q", got.ImplementerRouting, want.ImplementerRouting)
	}
	if !bytes.Equal(got.ReviewerRouting, want.ReviewerRouting) {
		t.Errorf("reviewerRouting = %q, want %q", got.ReviewerRouting, want.ReviewerRouting)
	}
	if got.ReviewerInstructions != "" {
		t.Errorf("reviewerInstructions = %q, want empty", got.ReviewerInstructions)
	}
	if got.ImplementerAuto {
		t.Error("implementerAuto = true, want false")
	}
	if got.ExpectedChecks != nil {
		t.Errorf("expectedChecks = %+v, want nil", got.ExpectedChecks)
	}
	if got.NoRequiredCIAcknowledged != want.NoRequiredCIAcknowledged {
		t.Errorf("noRequiredCiAcknowledged = %v, want %v", got.NoRequiredCIAcknowledged, want.NoRequiredCIAcknowledged)
	}
	if got.MaxRounds != want.MaxRounds {
		t.Errorf("maxRounds = %d, want the built-in %d", got.MaxRounds, want.MaxRounds)
	}
	if got.CIPollSeconds != want.CIPollSeconds {
		t.Errorf("ciPollSeconds = %d, want the built-in %d", got.CIPollSeconds, want.CIPollSeconds)
	}
	if got.CIWaitSeconds != want.CIWaitSeconds {
		t.Errorf("ciWaitSeconds = %d, want the built-in %d", got.CIWaitSeconds, want.CIWaitSeconds)
	}
	// Finally the whole configuration, which also pins nil-versus-empty for
	// the fields asserted above individually.
	sameFactoryConfig(t, got, want)
}

// TestProjectWithoutDefaultsBehavesExactlyAsToday pins the specification's
// §6 and §10 guarantee that project defaults are purely additive: where there
// are none to apply, the create path produces exactly the configuration the
// bootstrap factory produced before this slice.
//
// Three states are indistinguishable to resolution — no settings record at
// all, a record whose FactoryDefaults is nil, and an all-zero FactoryDefaults
// object — so all three are pinned against the same field-by-field
// expectation, including the built-in host, round count and CI limits that
// normalisation contributes.
func TestProjectWithoutDefaultsBehavesExactlyAsToday(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	// A settings record that exists and carries an intake mapping but no
	// factory defaults: the intake project must not stand in for them.
	nilDefaults := t.TempDir()
	if err := f.fleet.ws.AddProject(nilDefaults); err != nil {
		t.Fatal(err)
	}
	f.putSettings(t, nilDefaults, ProjectSettings{Intake: ProjectIntake{RepoID: "repo-1"}})
	// An all-zero defaults object: present, valid, and contributing nothing.
	zeroDefaults := t.TempDir()
	if err := f.fleet.ws.AddProject(zeroDefaults); err != nil {
		t.Fatal(err)
	}
	f.putSettings(t, zeroDefaults, ProjectSettings{FactoryDefaults: &FactoryDefaults{}})

	for _, tc := range []struct {
		key  string
		name string
		root string
	}{
		// f.root is registered and trusted, and nothing has ever been stored
		// for it: the fixture registers the repository, not its settings.
		{key: "no-record", name: "no settings record", root: f.root},
		{key: "nil-defaults", name: "nil factory defaults", root: nilDefaults},
		{key: "zero-defaults", name: "zero-valued factory defaults", root: zeroDefaults},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := f.handoff("no-defaults-"+tc.key, tc.root)
			// The fields a handoff had to state itself before this slice,
			// because nothing else could supply them.
			req.Config.TargetBranch = "main"
			req.Config.ImplementerRouting = factoryDefaultsRouting()
			req.Config.ReviewerRouting = factoryDefaultsRouting()
			item := f.created(t, req)
			assertPreSliceConfiguration(t, item.Draft.Config, tc.root)
			// The stored item carries the same configuration the response
			// showed; nothing rewrites it afterwards.
			stored, err := f.store.Get(item.ID)
			if err != nil {
				t.Fatal(err)
			}
			assertPreSliceConfiguration(t, stored.Draft.Config, tc.root)
			if item.State != "draft" || stored.State != "draft" {
				t.Fatalf("state = %q/%q, want draft", item.State, stored.State)
			}
		})
	}
}

// resolveWithSources runs resolution and answers, beside the resolved
// configuration, the layer each inheritable field came from.
func (f *factoryDefaultsFixture) resolveWithSources(t *testing.T, req FactoryCreate) (FactoryConfig, map[string]string) {
	t.Helper()
	concrete, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("factory API is %T, not *factoryAPI", f.api)
	}
	resolved, sources, err := concrete.factoryResolveDefaultsWithSources(req)
	if err != nil {
		t.Fatalf("resolve defaults: %v", err)
	}
	return resolved.Config, sources
}

// assertFactorySources pins one source map against the layers the case
// expects: every inheritable field is reported, every source is one of the
// four the contract names, and a field the case leaves out is `unset`.
func assertFactorySources(t *testing.T, sources map[string]string, want map[string]string) {
	t.Helper()
	known := map[string]bool{
		factorySourceRequest:                true,
		factorySourceProjectFactoryDefaults: true,
		factorySourceProjectAgentDefaults:   true,
		factorySourceUnset:                  true,
	}
	if len(sources) != len(factoryInheritableFields) {
		t.Fatalf("sources holds %d fields, want one per inheritable field (%d): %v", len(sources), len(factoryInheritableFields), sources)
	}
	for _, field := range factoryInheritableFields {
		source, ok := sources[field.name]
		if !ok {
			t.Fatalf("field %q has no source", field.name)
		}
		if !known[source] {
			t.Fatalf("field %q came from %q, which is not one of the four layers", field.name, source)
		}
		wanted, ok := want[field.name]
		if !ok {
			wanted = factorySourceUnset
		}
		if source != wanted {
			t.Fatalf("field %q came from %q, want %q (all sources: %v)", field.name, source, wanted, sources)
		}
	}
}

// TestResolveReportsEachFieldsSource pins decision 1's answer: resolution
// reports, per inheritable field, the layer that supplied the value — the
// request itself, the project's factory defaults, the project's agent
// defaults, or nothing at all.
//
// The three projects are the ones the plan names: factory defaults only, agent
// defaults only, and neither. Each states one field of its own, so the
// `request` source is pinned beside the two inherited ones.
func TestResolveReportsEachFieldsSource(t *testing.T) {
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
		ExpectedChecks:       []FactoryCheckKey{{Kind: "check_run", Name: "build", AppID: 7}},
		MaxRounds:            4,
		CIPollSeconds:        20,
		CIWaitSeconds:        60,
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

	for _, tc := range []struct {
		name string
		root string
		// config is the request's own configuration: the fields it states are
		// the ones report `request`.
		config FactoryConfig
		want   map[string]string
	}{
		{
			name: "factory defaults only",
			root: defaultsOnly,
			// Native, so the lower level's workspace fallback is suppressed
			// rather than being the source of an inherited workspace: the
			// fixture's factory defaults state none, so workspace is `unset`.
			config: FactoryConfig{Native: true},
			want: map[string]string{
				"targetBranch":         factorySourceProjectFactoryDefaults,
				"hostId":               factorySourceProjectFactoryDefaults,
				"implementerRouting":   factorySourceProjectFactoryDefaults,
				"reviewerRouting":      factorySourceProjectFactoryDefaults,
				"reviewerInstructions": factorySourceProjectFactoryDefaults,
				"expectedChecks":       factorySourceProjectFactoryDefaults,
				"maxRounds":            factorySourceProjectFactoryDefaults,
				"ciPollSeconds":        factorySourceProjectFactoryDefaults,
				"ciWaitSeconds":        factorySourceProjectFactoryDefaults,
			},
		},
		{
			name: "agent defaults only",
			root: agentOnly,
			// The request states its target branch and no native flag, so the
			// project's workspace and route are the agent-defaults layer's.
			config: FactoryConfig{TargetBranch: "main"},
			want: map[string]string{
				"targetBranch":       factorySourceRequest,
				"workspace":          factorySourceProjectAgentDefaults,
				"implementerRouting": factorySourceProjectAgentDefaults,
				"reviewerRouting":    factorySourceProjectAgentDefaults,
			},
		},
		{
			name:   "neither",
			root:   neither,
			config: FactoryConfig{Native: true, TargetBranch: "main"},
			want: map[string]string{
				"targetBranch": factorySourceRequest,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := FactoryCreate{
				RequestID: "sources-" + tc.name,
				Title:     "Add the thing",
				Plan:      "implement the thing",
				Config:    tc.config,
			}
			req.Config.RepoID = "repo-1"
			req.Config.ProjectRoot = tc.root
			req.Config.NoRequiredCIAcknowledged = true
			_, sources := f.resolveWithSources(t, req)
			assertFactorySources(t, sources, tc.want)
		})
	}
}

// TestResolveWithoutSourcesIsUnchanged pins that the sources variant and the
// plain resolver are one resolver: the resolved configuration is the same
// value, and the map is the only thing the variant adds. The existing
// resolver tests drive factoryResolveDefaults and pass unedited, which is the
// other half of the same property.
func TestResolveWithoutSourcesIsUnchanged(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		TargetBranch: "develop",
		MaxRounds:    4,
	}})
	concrete, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("factory API is %T, not *factoryAPI", f.api)
	}
	req := f.handoff("resolve-unchanged", f.root)
	plain, err := concrete.factoryResolveDefaults(req)
	if err != nil {
		t.Fatal(err)
	}
	withSources, sources, err := concrete.factoryResolveDefaultsWithSources(req)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plain, withSources) {
		t.Fatalf("the sources variant resolved %+v, want the plain resolver's %+v", withSources, plain)
	}
	// The layers the project's defaults filled are reported as theirs; every
	// field the request stated or nobody stated is not.
	assertFactorySources(t, sources, map[string]string{
		"targetBranch": factorySourceProjectFactoryDefaults,
		"maxRounds":    factorySourceProjectFactoryDefaults,
	})
	// And the request keeps its own bytes: resolution records sources, it does
	// not rewrite the configuration the journal hashes.
	if req.Config.TargetBranch != "" || req.Config.MaxRounds != 0 {
		t.Fatalf("resolution rewrote the request it was given: %+v", req.Config)
	}
}

func TestFactoryFollowUpReviewerRoutingDefaultsInheritance(t *testing.T) {
	f := newFactoryDefaultsFixture(t)

	withDefaults := t.TempDir()
	if err := f.fleet.ws.AddProject(withDefaults); err != nil {
		t.Fatal(err)
	}
	f.putSettings(t, withDefaults, ProjectSettings{
		Routing: json.RawMessage(`{"model":"test/agent-default"}`),
		FactoryDefaults: &FactoryDefaults{
			ImplementerRouting:      json.RawMessage(`{"model":"test/impl"}`),
			ReviewerRouting:         json.RawMessage(`{"model":"test/frontier"}`),
			FollowUpReviewerRouting: json.RawMessage(`{"model":"test/flash"}`),
		},
	})

	agentOnly := t.TempDir()
	if err := f.fleet.ws.AddProject(agentOnly); err != nil {
		t.Fatal(err)
	}
	f.putSettings(t, agentOnly, ProjectSettings{
		Routing: json.RawMessage(`{"model":"test/agent-default"}`),
	})

	// Inherited from project factory defaults when omitted.
	req := f.handoff("inherit-followup", withDefaults)
	resolved, sources := f.resolveWithSources(t, req)
	if string(resolved.FollowUpReviewerRouting) != `{"model":"test/flash"}` {
		t.Fatalf("inherited followUpReviewerRouting = %s, want {\"model\":\"test/flash\"}", resolved.FollowUpReviewerRouting)
	}
	if sources["followUpReviewerRouting"] != factorySourceProjectFactoryDefaults {
		t.Fatalf("source = %q, want %q", sources["followUpReviewerRouting"], factorySourceProjectFactoryDefaults)
	}

	// Request override wins over project factory defaults.
	req.Config.FollowUpReviewerRouting = json.RawMessage(`{"model":"test/override"}`)
	resolved, sources = f.resolveWithSources(t, req)
	if string(resolved.FollowUpReviewerRouting) != `{"model":"test/override"}` {
		t.Fatalf("overridden followUpReviewerRouting = %s, want {\"model\":\"test/override\"}", resolved.FollowUpReviewerRouting)
	}
	if sources["followUpReviewerRouting"] != factorySourceRequest {
		t.Fatalf("source = %q, want %q", sources["followUpReviewerRouting"], factorySourceRequest)
	}

	// Agent-level Routing does NOT populate followUpReviewerRouting: it stays unset so follow-ups fall back to reviewerRouting.
	reqAgent := f.handoff("agent-only-followup", agentOnly)
	resolved, sources = f.resolveWithSources(t, reqAgent)
	if len(resolved.FollowUpReviewerRouting) != 0 {
		t.Fatalf("followUpReviewerRouting = %s, want unset when only project agent routing is configured", resolved.FollowUpReviewerRouting)
	}
	if sources["followUpReviewerRouting"] != factorySourceUnset {
		t.Fatalf("source = %q, want %q", sources["followUpReviewerRouting"], factorySourceUnset)
	}
}

// TestADefaultPoolIsInherited pins the implementer's half of R12: a project's
// factory defaults may name the implementer's pool, and a handoff that states
// neither a pool nor a route inherits it, leaving its route unset.
func TestADefaultPoolIsInherited(t *testing.T) {
	f := newFactoryPoolFixture(t)
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		ImplementerPool: "pilot",
		ReviewerRouting: factoryDefaultsRouting(),
	}})
	req := f.handoff("default-pool", f.root)
	req.Config.TargetBranch = "main"
	resolved, sources := f.resolveWithSources(t, req)
	if resolved.ImplementerPool != "pilot" {
		t.Fatalf("implementerPool = %q, want pilot", resolved.ImplementerPool)
	}
	if len(resolved.ImplementerRouting) != 0 {
		t.Fatalf("implementerRouting = %q, want unset when the default pool is inherited", resolved.ImplementerRouting)
	}
	assertFactorySources(t, sources, map[string]string{
		"implementerPool": factorySourceProjectFactoryDefaults,
		"reviewerRouting": factorySourceProjectFactoryDefaults,
		"targetBranch":    factorySourceRequest,
	})

	item := f.created(t, req)
	if item.Draft.Config.ImplementerPool != "pilot" {
		t.Fatalf("draft implementerPool = %q, want pilot", item.Draft.Config.ImplementerPool)
	}
	if route := strings.TrimSpace(string(item.Draft.Config.ImplementerRouting)); route != "" && route != "null" {
		t.Fatalf("a pool draft carried a pinned implementer route: %s", item.Draft.Config.ImplementerRouting)
	}
}

// TestAnItemsOwnRouteBeatsTheDefaultPool pins that a route chosen on the item
// wins over the project's default pool: a named model, an external agent, and a
// route with an effort only all keep the item's own route and take no pool
// (priority routing R12).
func TestAnItemsOwnRouteBeatsTheDefaultPool(t *testing.T) {
	f := newFactoryPoolFixture(t)
	f.putSettings(t, f.root, ProjectSettings{
		Routing: json.RawMessage(`{"model":"test/model"}`),
		FactoryDefaults: &FactoryDefaults{
			ImplementerPool: "pilot",
		},
	})
	for _, tc := range []struct {
		name  string
		route string
	}{
		{name: "a named model", route: `{"model":"test/model"}`},
		{name: "an external agent", route: `{"agent":"claude"}`},
		{name: "a route with an effort only", route: `{"thinking":"high"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := f.handoff("own-"+strings.ReplaceAll(tc.name, " ", "-"), f.root)
			req.Config.ImplementerRouting = json.RawMessage(tc.route)
			resolved, sources := f.resolveWithSources(t, req)
			if resolved.ImplementerPool != "" {
				t.Fatalf("implementerPool = %q, want empty when the item states its own route", resolved.ImplementerPool)
			}
			if sources["implementerRouting"] != factorySourceRequest {
				t.Fatalf("implementerRouting source = %q, want request", sources["implementerRouting"])
			}
			if sources["implementerPool"] != factorySourceUnset {
				t.Fatalf("implementerPool source = %q, want unset", sources["implementerPool"])
			}
			switch tc.name {
			case "a named model":
				if got := strings.TrimSpace(string(resolved.ImplementerRouting)); got != `{"model":"test/model"}` {
					t.Fatalf("implementerRouting = %s, want the item's named model", got)
				}
			case "an external agent":
				if got := strings.TrimSpace(string(resolved.ImplementerRouting)); got != `{"agent":"claude"}` {
					t.Fatalf("implementerRouting = %s, want the item's external agent", got)
				}
			case "a route with an effort only":
				var read struct {
					Model    string `json:"model"`
					Thinking string `json:"thinking"`
				}
				if err := json.Unmarshal(resolved.ImplementerRouting, &read); err != nil {
					t.Fatalf("decode implementerRouting %s: %v", resolved.ImplementerRouting, err)
				}
				if read.Model != "test/model" || read.Thinking != "high" {
					t.Fatalf("implementerRouting = %+v, want the project's model with the item's effort", read)
				}
			}
		})
	}
}

// TestADefaultPoolBeatsADefaultRoute pins that both may be stored and the pool
// wins: the route is left unset and its source is unset (priority routing R12).
func TestADefaultPoolBeatsADefaultRoute(t *testing.T) {
	f := newFactoryPoolFixture(t)
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		ImplementerPool:    "pilot",
		ImplementerRouting: factoryDefaultsRouting(),
		ReviewerRouting:    factoryDefaultsRouting(),
	}})
	resolved, sources := f.resolveWithSources(t, f.handoff("pool-wins", f.root))
	if resolved.ImplementerPool != "pilot" {
		t.Fatalf("implementerPool = %q, want pilot", resolved.ImplementerPool)
	}
	if route := strings.TrimSpace(string(resolved.ImplementerRouting)); route != "" && route != "null" {
		t.Fatalf("implementerRouting = %s, want unset when the default pool wins", route)
	}
	assertFactorySources(t, sources, map[string]string{
		"implementerPool": factorySourceProjectFactoryDefaults,
		"reviewerRouting": factorySourceProjectFactoryDefaults,
	})
	if sources["implementerRouting"] != factorySourceUnset {
		t.Fatalf("implementerRouting source = %q, want unset when the default pool wins", sources["implementerRouting"])
	}
}

// TestAMissingDefaultPoolIsRefusedAtApproval pins that a default pool the host
// no longer defines is refused when the item is approved, as a handoff's own
// pool is.
func TestAMissingDefaultPoolIsRefusedAtApproval(t *testing.T) {
	f := newFactoryPoolFixture(t)
	f.putSettings(t, f.root, ProjectSettings{FactoryDefaults: &FactoryDefaults{
		ImplementerPool: "pilot",
		ReviewerRouting: factoryDefaultsRouting(),
	}})
	req := f.handoff("missing-pool", f.root)
	req.Config.TargetBranch = "main"
	item := f.created(t, req)
	if item.Draft.Config.ImplementerPool != "pilot" {
		t.Fatalf("draft implementerPool = %q, want pilot", item.Draft.Config.ImplementerPool)
	}

	// The host drops the pool before the person approves the draft.
	if _, _, err := f.store.PutHostSettings(FactoryHostSettings{Lanes: 12}, ""); err != nil {
		t.Fatalf("drop the host pool: %v", err)
	}
	approved := f.approve(t, item.ID, FactoryCommand{
		RequestID:       "approve-missing-pool",
		Kind:            "approve",
		ExpectedVersion: item.Version,
		SettingsVersion: f.settingsVersion(t),
	})
	if approved.Code == http.StatusOK || !strings.Contains(approved.Body.String(), "unknown implementer pool") {
		t.Fatalf("approval with a missing default pool: status %d, body %s, want a refusal naming the unknown pool", approved.Code, approved.Body.String())
	}
}
