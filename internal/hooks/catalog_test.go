package hooks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"marshal/internal/app/config"
)

func boolp(v bool) *bool { return &v }
func intp(v int) *int    { return &v }

func reminderNative(id string, def bool) Native {
	return Native{
		Metadata: Metadata{
			ID:                id,
			Name:              id,
			Event:             EventTurnEnd,
			Default:           def,
			InterventionLimit: 1,
		},
		Handle: func(ctx context.Context, in Input) (Output, error) {
			return Output{}, nil
		},
	}
}

func TestResolveHooks(t *testing.T) {
	natives := []Native{
		reminderNative("verification-reminder", true),
		reminderNative("unresolved-verification-failures", true),
	}

	anon := config.HookDefinition{Event: EventPreToolUse, Matcher: "shell.run", Command: "echo same"}
	global := config.HookLayer{
		Source: "global",
		Builtin: map[string]bool{
			"unresolved-verification-failures": false,
		},
		MaxContinuations: intp(2),
		Entries: []config.HookDefinition{
			anon,
			{ID: "shared-id", Event: EventPreToolUse, Command: "echo global-one"},
			{ID: "bad", Event: "nonsense", Command: "echo bad"},
		},
	}
	project := config.HookLayer{
		Source:           "project",
		MaxContinuations: intp(5),
		Visibility:       strp("detailed"),
		Entries: []config.HookDefinition{
			anon,
			{ID: "shared-id", Event: EventTurnEnd, Command: "echo project-one"},
			{ID: "off", Event: EventPreToolUse, Command: "echo off", Enabled: boolp(false)},
		},
	}
	// Pass project first to prove resolution still orders global then project.
	cat := Resolve([]config.HookLayer{project, global}, natives, nil, true, "/root", "/legacy")

	if !cat.Enabled || cat.Limit != 2 || cat.Visibility != "normal" {
		t.Fatalf("catalog settings = enabled:%v limit:%d visibility:%q", cat.Enabled, cat.Limit, cat.Visibility)
	}
	// Project limit/visibility attempts are ignored with diagnostics.
	var sawIgnoredLimit, sawIgnoredVisibility bool
	for _, d := range cat.Diagnostics {
		if strings.Contains(d, "max_continuations") {
			sawIgnoredLimit = true
		}
		if strings.Contains(d, "visibility") {
			sawIgnoredVisibility = true
		}
	}
	if !sawIgnoredLimit || !sawIgnoredVisibility {
		t.Fatalf("diagnostics = %v, want ignored project limit and visibility", cat.Diagnostics)
	}

	// Order: natives in registry order, then global file order, then project.
	wantOrder := []Key{
		{Source: "builtin", ID: "verification-reminder"},
		{Source: "builtin", ID: "unresolved-verification-failures"},
		{Source: "global", ID: "shared-id"},
		{Source: "global", ID: "bad"},
		{Source: "project", ID: "shared-id"},
		{Source: "project", ID: "off"},
	}
	if len(cat.Entries) != len(wantOrder)+2 {
		// natives(2) + global(3) + project(3) = 8: the anonymous row in each
		// layer adds one entry beyond wantOrder's named rows.
		t.Fatalf("entries (%d) = %+v", len(cat.Entries), cat.Entries)
	}
	// The first two are the natives; the builtin preference disabled one.
	if cat.Entries[0].Key != wantOrder[0] || !cat.Entries[0].Active {
		t.Fatalf("entry[0] = %+v", cat.Entries[0])
	}
	if cat.Entries[1].Key != wantOrder[1] || cat.Entries[1].Enabled || cat.Entries[1].Active {
		t.Fatalf("entry[1] = %+v, want disabled by global builtin pref", cat.Entries[1])
	}
	// Global entries come before project entries.
	seenProject := false
	for i, e := range cat.Entries[2:] {
		if e.Source == "project" {
			seenProject = true
		} else if seenProject && e.Source == "global" {
			t.Fatalf("global entry %d came after project entries", i+2)
		}
	}
	// Cross-source id collision: distinct keys, both active.
	var globalShared, projectShared *Entry
	for i := range cat.Entries {
		e := &cat.Entries[i]
		if e.Source == "global" && e.ID == "shared-id" {
			globalShared = e
		}
		if e.Source == "project" && e.ID == "shared-id" {
			projectShared = e
		}
	}
	if globalShared == nil || projectShared == nil || !globalShared.Active || !projectShared.Active {
		t.Fatalf("cross-source collision: global=%+v project=%+v", globalShared, projectShared)
	}
	// Invalid row retained but inactive with reason.
	var bad *Entry
	for i := range cat.Entries {
		if cat.Entries[i].Source == "global" && cat.Entries[i].ID == "bad" {
			bad = &cat.Entries[i]
		}
	}
	if bad == nil || bad.Active || bad.Reason == "" {
		t.Fatalf("invalid row = %+v, want retained inactive with reason", bad)
	}
	// Disabled row.
	var off *Entry
	for i := range cat.Entries {
		if cat.Entries[i].Source == "project" && cat.Entries[i].ID == "off" {
			off = &cat.Entries[i]
		}
	}
	if off == nil || off.Enabled || off.Active {
		t.Fatalf("disabled row = %+v", off)
	}

	// Anonymous derived IDs: stable sha256 of the JSON string array
	// [source,event,matcher,command], with one-based suffix on duplicates.
	anonGlobal := 0
	for _, e := range cat.Entries {
		if e.Source == "global" && e.Legacy {
			anonGlobal++
			wantTuple, _ := json.Marshal([]string{"global", EventPreToolUse, "shell.run", "echo same"})
			sum := sha256.Sum256(wantTuple)
			want := "legacy-" + hex.EncodeToString(sum[:])
			if e.ID != want {
				t.Fatalf("anonymous global id = %q, want %q", e.ID, want)
			}
			if e.Definition.DataAccess != "full" {
				t.Fatalf("legacy pre_tool_use access = %q, want full", e.Definition.DataAccess)
			}
			if e.Dir != "/legacy" {
				t.Fatalf("legacy dir = %q, want /legacy", e.Dir)
			}
		}
	}
	if anonGlobal != 1 {
		t.Fatalf("anonymous global entries = %d, want 1", anonGlobal)
	}
	for _, e := range cat.Entries {
		if e.Source == "project" && e.Legacy {
			if strings.HasSuffix(e.ID, "-1") {
				t.Fatalf("single anonymous project row should have no suffix: %q", e.ID)
			}
			if e.Dir != "/legacy" {
				t.Fatalf("project legacy dir = %q, want legacyDir", e.Dir)
			}
		}
		if e.Source == "project" && !e.Legacy && e.ID == "shared-id" && e.Dir != "/root" {
			t.Fatalf("new project entry dir = %q, want root", e.Dir)
		}
	}

	// Identical anonymous tuples in one source get one-based occurrence
	// suffixes while staying distinct entries.
	dupAnon := Resolve([]config.HookLayer{{
		Source:  "global",
		Entries: []config.HookDefinition{anon, anon},
	}}, nil, nil, true, "/root", "")
	if len(dupAnon.Entries) != 2 || !strings.HasSuffix(dupAnon.Entries[0].ID, "-1") || !strings.HasSuffix(dupAnon.Entries[1].ID, "-2") {
		t.Fatalf("duplicate anonymous ids = %q, %q", dupAnon.Entries[0].ID, dupAnon.Entries[1].ID)
	}

	// Personal override disables an otherwise enabled entry; master switch
	// wins over a personal attempt to re-enable.
	cat2 := Resolve([]config.HookLayer{global, project}, natives, map[Key]bool{
		{Source: "global", ID: "shared-id"}: false,
		{Source: "project", ID: "off"}:      true,
	}, true, "/root", "")
	for _, e := range cat2.Entries {
		if e.Source == "global" && e.ID == "shared-id" && (e.Active || e.Enabled) {
			t.Fatalf("personal override failed to disable: %+v", e)
		}
		if e.Source == "project" && e.ID == "off" && !e.Active {
			t.Fatalf("personal override failed to enable: %+v", e)
		}
	}
	cat3 := Resolve([]config.HookLayer{{Source: "global", Enabled: boolp(false)}}, natives, map[Key]bool{
		{Source: "builtin", ID: "verification-reminder"}: true,
	}, true, "/root", "")
	if cat3.Enabled {
		t.Fatal("master switch was not applied")
	}
	for _, e := range cat3.Entries {
		if e.Active {
			t.Fatalf("entry active despite master switch off: %+v", e)
		}
	}

	// Legacy opt-out: verification_gate = false disables the reminder unless
	// an explicit new preference supersedes it.
	optOut := Resolve([]config.HookLayer{{Source: "global", VerificationGate: boolp(false)}}, natives, nil, true, "/root", "")
	if optOut.Entries[0].Active || optOut.Entries[0].Enabled {
		t.Fatalf("legacy opt-out did not disable reminder: %+v", optOut.Entries[0])
	}
	if !optOut.Entries[1].Active {
		t.Fatalf("legacy opt-out disabled the wrong builtin: %+v", optOut.Entries[1])
	}
	superseded := Resolve([]config.HookLayer{{
		Source:           "global",
		VerificationGate: boolp(false),
		Builtin:          map[string]bool{"verification-reminder": true},
	}}, natives, nil, true, "/root", "")
	if !superseded.Entries[0].Active {
		t.Fatalf("explicit builtin preference did not supersede legacy opt-out: %+v", superseded.Entries[0])
	}

	// Untrusted project: entries retained for inspection but inactive and
	// shared preferences ignored.
	untrusted := Resolve([]config.HookLayer{global, project}, natives, nil, false, "/root", "")
	for _, e := range untrusted.Entries {
		if e.Source == "project" && e.Active {
			t.Fatalf("untrusted project entry active: %+v", e)
		}
	}
	if untrusted.Limit != 2 {
		t.Fatalf("untrusted project changed limit to %d", untrusted.Limit)
	}

	// Duplicate native ids are rejected with a diagnostic.
	dup := Resolve(nil, []Native{reminderNative("dup", true), reminderNative("dup", true)}, nil, true, "/root", "")
	if len(dup.Entries) != 1 {
		t.Fatalf("duplicate native entries = %+v", dup.Entries)
	}
	sawDup := false
	for _, d := range dup.Diagnostics {
		if strings.Contains(d, "duplicate") {
			sawDup = true
		}
	}
	if !sawDup {
		t.Fatalf("duplicate native diagnostic missing: %v", dup.Diagnostics)
	}
}

func strp(s string) *string { return &s }

func matchEntry(event, matcher string, paths, exclude []string) Entry {
	return Entry{
		Key: Key{Source: "project", ID: "test"},
		Definition: config.HookDefinition{
			Event:   event,
			Matcher: matcher,
			Paths:   paths,
			Exclude: exclude,
		},
	}
}

func TestMatchHooks(t *testing.T) {
	pre := func(matcher string, paths, exclude []string) Entry {
		return matchEntry(EventPreToolUse, matcher, paths, exclude)
	}

	// Alias semantics, including per-alternative.
	if ok, reason := Match(pre("file.write_patch", nil, nil), Input{Event: EventPreToolUse, ToolName: "file.edit"}); !ok {
		t.Fatalf("alias did not match: %s", reason)
	}
	if ok, reason := Match(pre("file.write_patch", nil, nil), Input{Event: EventPreToolUse, ToolName: "shell.run"}); ok {
		t.Fatalf("alias matched wrong tool: %s", reason)
	}
	if ok, _ := Match(pre("file.write_patch|shell.run", nil, nil), Input{Event: EventPreToolUse, ToolName: "shell.run"}); !ok {
		t.Fatal("per-alternative matcher did not match")
	}
	// A wildcard written for the retired spelling keeps matching the new
	// operation, and a wildcard for the new spelling matches an envelope
	// patch call.
	if ok, reason := Match(pre("file.write_*", nil, nil), Input{Event: EventPreToolUse, ToolName: "file.edit"}); !ok {
		t.Fatalf("retired-spelling wildcard did not match file.edit: %s", reason)
	}
	if ok, reason := Match(pre("file.edit*", nil, nil), Input{Event: EventPreToolUse, ToolName: "file.write_patch"}); !ok {
		t.Fatalf("new-spelling wildcard did not match file.write_patch: %s", reason)
	}
	if ok, reason := Match(pre("*write_patch", nil, nil), Input{Event: EventPreToolUse, ToolName: "file.edit"}); !ok {
		t.Fatalf("retired-spelling wildcard did not match file.edit: %s", reason)
	}
	if ok, _ := Match(pre("file.write_*", nil, nil), Input{Event: EventPreToolUse, ToolName: "shell.run"}); ok {
		t.Fatal("retired-spelling wildcard matched an unrelated tool")
	}

	// Zero-depth **.
	e := pre("", []string{"**/*.go"}, nil)
	if ok, reason := Match(e, Input{Event: EventPreToolUse, ToolName: "file.edit", Paths: []string{"main.go"}}); !ok {
		t.Fatalf("**/*.go did not match top-level file: %s", reason)
	}
	if ok, reason := Match(e, Input{Event: EventPreToolUse, ToolName: "file.edit", Paths: []string{"a/b/c.go"}}); !ok {
		t.Fatalf("**/*.go did not match nested file: %s", reason)
	}
	if ok, _ := Match(e, Input{Event: EventPreToolUse, ToolName: "file.edit", Paths: []string{"a/b/c.txt"}}); ok {
		t.Fatal("**/*.go matched a txt file")
	}

	// Mixed exclusions: exclusion wins per path, any qualifying path matches.
	ex := pre("file.edit|file.write", []string{"**/*.go"}, []string{"vendor/**"})
	if ok, reason := Match(ex, Input{Event: EventPreToolUse, ToolName: "file.edit", Paths: []string{"vendor/a.go", "main.go"}}); !ok {
		t.Fatalf("mixed exclusion did not match qualifying path: %s", reason)
	}
	if ok, reason := Match(ex, Input{Event: EventPreToolUse, ToolName: "file.edit", Paths: []string{"vendor/a.go"}}); ok {
		t.Fatalf("excluded path matched: %s", reason)
	} else if !strings.Contains(reason, "exclud") {
		t.Fatalf("excluded reason = %q", reason)
	}

	// Unknown paths never satisfy a filter; without filters none is required.
	if ok, _ := Match(e, Input{Event: EventPreToolUse, ToolName: "file.edit"}); ok {
		t.Fatal("filtered hook matched with no known paths")
	}
	if ok, _ := Match(e, Input{Event: EventPreToolUse, ToolName: "file.edit", Paths: []string{"../escape.go"}}); ok {
		t.Fatal("filtered hook matched an unknown path")
	}
	if ok, reason := Match(pre("", nil, nil), Input{Event: EventPreToolUse, ToolName: "file.edit"}); !ok {
		t.Fatalf("unfiltered hook did not match: %s", reason)
	}

	// First failed stage is named.
	if ok, reason := Match(pre("shell.run", nil, nil), Input{Event: EventTurnEnd}); ok || !strings.Contains(reason, "event") {
		t.Fatalf("event mismatch = ok:%v reason:%q", ok, reason)
	}
	if ok, reason := Match(pre("shell.run", nil, nil), Input{Event: EventPreToolUse, ToolName: "file.edit"}); ok || !strings.Contains(reason, "tool") {
		t.Fatalf("tool mismatch = ok:%v reason:%q", ok, reason)
	}

	// Completion: no tool matcher; paths come from the turn's changes.
	turn := matchEntry(EventTurnEnd, "ignored-here", []string{"**/*.go"}, nil)
	if ok, reason := Match(turn, Input{Event: EventTurnEnd, ToolName: "shell.run", Paths: []string{"pkg/main.go"}}); !ok {
		t.Fatalf("turn_end match = %s", reason)
	}
	if ok, _ := Match(turn, Input{Event: EventTurnEnd, Paths: []string{"README.md"}}); ok {
		t.Fatal("turn_end matched a non-matching path")
	}
}
