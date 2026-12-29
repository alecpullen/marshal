package hooks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"marshal/internal/app/config"
)

// Key identifies one hook within the executing user and project context.
type Key struct {
	Source string
	ID     string
}

// State is the caller-owned per-turn continuation state. Evaluate never
// mutates it: the caller charges a unit when it dispatches a continuation.
type State struct {
	Used  int
	Spent map[string]bool
}

// Metadata describes a native hook for validation, clients and documentation.
type Metadata struct {
	ID                string
	Name              string
	Description       string
	Category          string
	Event             string
	Behaviour         string
	OnError           string
	Activation        string
	Silence           string
	Default           bool
	Commands          bool
	Writes            bool
	Settings          []string
	InterventionLimit int
}

// Handler is a native hook implementation.
type Handler func(context.Context, Input) (Output, error)

// Native pairs a compiled handler with its metadata.
type Native struct {
	Metadata
	Handle Handler
}

// Entry is one resolved hook in catalog order.
type Entry struct {
	Key
	Meta        Metadata
	Definition  config.HookDefinition
	File        string
	Dir         string
	Preference  string
	Reason      string
	Fingerprint string
	Enabled     bool
	Active      bool
	Legacy      bool
	// Invalid marks an entry rejected by validation or a duplicate id; the
	// typed signal clients and management use instead of parsing Reason.
	Invalid bool
}

// Catalog is the resolved, ordered set of hooks for one project context.
type Catalog struct {
	Entries     []Entry
	Enabled     bool
	Limit       int
	Visibility  string
	Diagnostics []string
}

func copyHookDefinition(def config.HookDefinition) config.HookDefinition {
	out := def
	out.Paths = append([]string(nil), def.Paths...)
	if def.Paths != nil && out.Paths == nil {
		out.Paths = []string{}
	}
	out.Exclude = append([]string(nil), def.Exclude...)
	if def.Exclude != nil && out.Exclude == nil {
		out.Exclude = []string{}
	}
	if def.Enabled != nil {
		v := *def.Enabled
		out.Enabled = &v
	}
	if def.TimeoutMS != nil {
		v := *def.TimeoutMS
		out.TimeoutMS = &v
	}
	return out
}

func copyMetadata(m Metadata) Metadata {
	out := m
	out.Settings = append([]string(nil), m.Settings...)
	return out
}

func normalizeSource(source string) string {
	switch source {
	case "project":
		return "project"
	case "global", "user", "":
		return "global"
	default:
		return source
	}
}

func normalizeHookLayer(layer config.HookLayer) config.HookLayer {
	out := layer
	out.Source = normalizeSource(layer.Source)
	if layer.Enabled != nil {
		v := *layer.Enabled
		out.Enabled = &v
	}
	if layer.FailClosed != nil {
		v := *layer.FailClosed
		out.FailClosed = &v
	}
	if layer.VerificationGate != nil {
		v := *layer.VerificationGate
		out.VerificationGate = &v
	}
	if layer.MaxContinuations != nil {
		v := *layer.MaxContinuations
		out.MaxContinuations = &v
	}
	if layer.Visibility != nil {
		v := *layer.Visibility
		out.Visibility = &v
	}
	if layer.Builtin != nil {
		out.Builtin = make(map[string]bool, len(layer.Builtin))
		for k, v := range layer.Builtin {
			out.Builtin[k] = v
		}
	}
	out.Entries = make([]config.HookDefinition, 0, len(layer.Entries))
	for _, def := range layer.Entries {
		out.Entries = append(out.Entries, copyHookDefinition(def))
	}
	out.Diagnostics = append([]string(nil), layer.Diagnostics...)
	return out
}

func entryReasons(def config.HookDefinition) []string {
	if def.Invalid != "" {
		return []string{def.Invalid}
	}
	return nil
}

func entryValid(def config.HookDefinition) bool {
	return def.Invalid == ""
}

// legacyAnonymous reports whether def is an anonymous old-style row.
func legacyAnonymous(def config.HookDefinition) bool {
	if def.ID != "" {
		return false
	}
	return def.Name == "" && def.Description == "" && def.Paths == nil &&
		def.Exclude == nil && def.DataAccess == "" && def.OnError == "" &&
		def.Enabled == nil
}

// legacyID derives a stable identifier for an anonymous entry from the tuple
// (source, event, matcher, command), with a one-based suffix for identical
// duplicates within the same source.
func legacyID(source string, def config.HookDefinition, occurrence, total int) string {
	tuple, _ := json.Marshal([]string{source, def.Event, def.Matcher, def.Command})
	sum := sha256.Sum256(tuple)
	id := "legacy-" + hex.EncodeToString(sum[:])
	if total > 1 {
		id += fmt.Sprintf("-%d", occurrence)
	}
	return id
}

func fingerprintEntry(e Entry) string {
	resolved := ""
	digest := ""
	dir := e.Dir
	if dir != "" {
		candidate := e.Definition.Command
		if !strings.ContainsAny(candidate, " \t\n'\"") && !strings.HasPrefix(candidate, "-") {
			script := candidate
			if !filepath.IsAbs(script) {
				script = filepath.Join(dir, script)
			}
			if info, err := os.Stat(script); err == nil && info.Mode().IsRegular() {
				resolved = script
				if data, err := os.ReadFile(script); err == nil {
					sum := sha256.Sum256(data)
					digest = hex.EncodeToString(sum[:])
				}
			}
		}
	}
	timeout := 5000
	if e.Definition.TimeoutMS != nil {
		timeout = *e.Definition.TimeoutMS
	}
	fields := struct {
		Event      string
		Matcher    string
		Paths      []string
		Exclude    []string
		Command    string
		TimeoutMS  int
		DataAccess string
		OnError    string
		Dir        string
		ScriptPath string
		Digest     string
	}{
		Event:      entryEvent(e),
		Matcher:    e.Definition.Matcher,
		Paths:      e.Definition.Paths,
		Exclude:    e.Definition.Exclude,
		Command:    e.Definition.Command,
		TimeoutMS:  timeout,
		DataAccess: effectiveAccess(e),
		OnError:    effectiveOnError(e),
		Dir:        e.Dir,
		ScriptPath: resolved,
		Digest:     digest,
	}
	data, _ := json.Marshal(fields)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Resolve computes the effective, ordered catalog from the configured layers
// and compiled native hooks. It never mutates its inputs.
func Resolve(layers []config.HookLayer, native []Native, personal map[Key]bool, trusted bool, root, legacyDir string) Catalog {
	cat := Catalog{Enabled: true, Limit: 1, Visibility: "normal"}

	var globalLayer, projectLayer *config.HookLayer
	seenSource := map[string]bool{}
	for _, raw := range layers {
		layer := normalizeHookLayer(raw)
		switch layer.Source {
		case "global", "project":
			if seenSource[layer.Source] {
				cat.Diagnostics = append(cat.Diagnostics, fmt.Sprintf("%s: duplicate hooks layer ignored", layer.Source))
				continue
			}
			seenSource[layer.Source] = true
			if layer.Source == "global" {
				copied := layer
				globalLayer = &copied
			} else {
				copied := layer
				projectLayer = &copied
			}
		default:
			cat.Diagnostics = append(cat.Diagnostics, fmt.Sprintf("%s: unknown hook source ignored", layer.Source))
			continue
		}
		for _, d := range layer.Diagnostics {
			cat.Diagnostics = append(cat.Diagnostics, fmt.Sprintf("%s: %s", layer.Source, d))
		}
	}

	// Shared project preferences are only trusted when the project is.
	projectTrusted := projectLayer != nil && trusted
	if projectLayer != nil && !trusted {
		hasPrefs := projectLayer.Enabled != nil || len(projectLayer.Builtin) > 0 ||
			projectLayer.MaxContinuations != nil || projectLayer.Visibility != nil
		if hasPrefs {
			cat.Diagnostics = append(cat.Diagnostics, "project: untrusted project hook preferences ignored")
		}
	}

	// Master switch: defaults < shared project < explicit user.
	master := true
	if projectTrusted && projectLayer.Enabled != nil {
		master = *projectLayer.Enabled
	}
	if globalLayer != nil && globalLayer.Enabled != nil {
		master = *globalLayer.Enabled
	}
	cat.Enabled = master

	if globalLayer != nil {
		if globalLayer.MaxContinuations != nil {
			v := *globalLayer.MaxContinuations
			if v >= 1 && v <= 5 {
				cat.Limit = v
			} else {
				cat.Diagnostics = append(cat.Diagnostics, fmt.Sprintf("global: invalid hooks.max_continuations %d; using default 1", v))
			}
		}
		if globalLayer.Visibility != nil {
			switch *globalLayer.Visibility {
			case "minimal", "normal", "detailed":
				cat.Visibility = *globalLayer.Visibility
			default:
				cat.Diagnostics = append(cat.Diagnostics, fmt.Sprintf("global: invalid hooks.visibility %q; using normal", *globalLayer.Visibility))
			}
		}
	}
	if projectTrusted {
		if projectLayer.MaxContinuations != nil {
			cat.Diagnostics = append(cat.Diagnostics, "project: hooks.max_continuations is user-global only and was ignored")
		}
		if projectLayer.Visibility != nil {
			cat.Diagnostics = append(cat.Diagnostics, "project: hooks.visibility is user-global only and was ignored")
		}
	} else if projectLayer != nil {
		if projectLayer.MaxContinuations != nil {
			cat.Diagnostics = append(cat.Diagnostics, "project: hooks.max_continuations is user-global only and was ignored")
		}
		if projectLayer.Visibility != nil {
			cat.Diagnostics = append(cat.Diagnostics, "project: hooks.visibility is user-global only and was ignored")
		}
	}

	// Legacy verification_gate=false maps only below explicit new preferences.
	gate := (*bool)(nil)
	if globalLayer != nil && globalLayer.VerificationGate != nil {
		v := *globalLayer.VerificationGate
		gate = &v
	}
	if projectTrusted && projectLayer.VerificationGate != nil {
		v := *projectLayer.VerificationGate
		gate = &v
	}
	legacyOptOut := gate != nil && !*gate

	// Native hooks in registry order.
	seenNative := map[string]bool{}
	knownNative := map[string]bool{}
	for _, n := range native {
		meta := copyMetadata(n.Metadata)
		if meta.ID == "" || !config.HookIDValid(meta.ID) {
			cat.Diagnostics = append(cat.Diagnostics, fmt.Sprintf("native: invalid hook id %q", meta.ID))
			continue
		}
		if seenNative[meta.ID] {
			cat.Diagnostics = append(cat.Diagnostics, fmt.Sprintf("native: duplicate hook id %q", meta.ID))
			continue
		}
		seenNative[meta.ID] = true
		knownNative[meta.ID] = true

		enabled := meta.Default
		pref := "default"
		explicitPref := false
		if projectTrusted && projectLayer.Builtin != nil {
			if v, ok := projectLayer.Builtin[meta.ID]; ok {
				enabled = v
				pref = "project"
				explicitPref = true
			}
		}
		if globalLayer != nil && globalLayer.Builtin != nil {
			if v, ok := globalLayer.Builtin[meta.ID]; ok {
				enabled = v
				pref = "global"
				explicitPref = true
			}
		}
		if meta.ID == "verification-reminder" && legacyOptOut && !explicitPref {
			enabled = false
			pref = "legacy"
		}
		if personal != nil {
			if v, ok := personal[Key{Source: "builtin", ID: meta.ID}]; ok {
				enabled = v
				pref = "personal"
			}
		}

		entry := Entry{
			Key:        Key{Source: "builtin", ID: meta.ID},
			Meta:       meta,
			Preference: pref,
			Enabled:    enabled,
			Active:     enabled && master,
			Definition: config.HookDefinition{
				ID:          meta.ID,
				Name:        meta.Name,
				Description: meta.Description,
				Event:       meta.Event,
				OnError:     meta.OnError,
				// Native handlers receive the typed event directly; the full
				// access marker lets a compiled pre_tool_use handler rewrite
				// arguments through the same validation path as an external
				// full-access entry.
				DataAccess: "full",
			},
		}
		switch {
		case !master:
			entry.Reason = "hooks disabled by master switch"
		case !enabled:
			if pref == "legacy" {
				entry.Reason = "disabled by legacy verification_gate = false"
			} else {
				entry.Reason = "disabled"
			}
		default:
			entry.Reason = "enabled"
		}
		entry.Fingerprint = fingerprintEntry(entry)
		cat.Entries = append(cat.Entries, entry)
	}

	// Unknown builtin preferences are diagnostics (unsupported settings).
	checkBuiltinIDs := func(layer *config.HookLayer, active bool) {
		if layer == nil || layer.Builtin == nil {
			return
		}
		ids := make([]string, 0, len(layer.Builtin))
		for id := range layer.Builtin {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			if knownNative[id] {
				continue
			}
			if active {
				cat.Diagnostics = append(cat.Diagnostics, fmt.Sprintf("%s: unknown builtin hook %q", layer.Source, id))
			}
		}
	}
	checkBuiltinIDs(globalLayer, true)
	checkBuiltinIDs(projectLayer, projectTrusted)

	// External entries: global file order, then project file order.
	for _, source := range []string{"global", "project"} {
		var layer *config.HookLayer
		if source == "global" {
			layer = globalLayer
		} else {
			layer = projectLayer
		}
		if layer == nil {
			continue
		}
		layerTrusted := source != "project" || trusted
		failClosed := layer.FailClosed != nil && *layer.FailClosed

		// Precompute anonymous tuple totals for deterministic suffixing.
		tupleTotals := map[string]int{}
		anonTuple := make([]string, len(layer.Entries))
		for i, def := range layer.Entries {
			if def.ID != "" {
				continue
			}
			t, _ := json.Marshal([]string{source, def.Event, def.Matcher, def.Command})
			anonTuple[i] = string(t)
			tupleTotals[string(t)]++
		}
		tupleOcc := map[string]int{}

		built := make([]Entry, 0, len(layer.Entries))
		keyCounts := map[string]int{}
		for i, rawDef := range layer.Entries {
			def := copyHookDefinition(rawDef)
			legacy := legacyAnonymous(def)
			id := def.ID
			if id == "" {
				t := anonTuple[i]
				tupleOcc[t]++
				id = legacyID(source, def, tupleOcc[t], tupleTotals[t])
			}
			disabledReasons := []string{}
			if !entryValid(def) {
				disabledReasons = append(disabledReasons, "invalid: "+strings.Join(entryReasons(def), "; "))
			}
			if def.Invalid == "" {
				if reasons := configEntryReasons(source, def); len(reasons) > 0 {
					def.Invalid = strings.Join(reasons, "; ")
					disabledReasons = append(disabledReasons, "invalid: "+def.Invalid)
				}
			}
			if def.Name == "" {
				def.Name = id
			}
			if def.DataAccess == "" {
				if legacy && def.Event == EventPreToolUse {
					def.DataAccess = "full"
				} else {
					def.DataAccess = "summary"
				}
			}
			if def.OnError == "" {
				if legacy && failClosed {
					def.OnError = "block"
				} else {
					def.OnError = "warn"
				}
			}

			enabled := true
			if def.Enabled != nil {
				enabled = *def.Enabled
			}
			pref := source
			if personal != nil {
				if v, ok := personal[Key{Source: source, ID: id}]; ok {
					enabled = v
					pref = "personal"
				}
			}
			dir := root
			if legacy && legacyDir != "" {
				dir = legacyDir
			}
			entry := Entry{
				Key:        Key{Source: source, ID: id},
				Definition: def,
				File:       layer.File,
				Dir:        dir,
				Preference: pref,
				Enabled:    enabled,
				Legacy:     legacy,
			}
			entry.Fingerprint = fingerprintEntry(entry)
			built = append(built, entry)
			keyCounts[id]++
			_ = disabledReasons
		}

		// Same-source duplicates are invalid and inactive; every occurrence of
		// a duplicated id is shown but kept out of dispatch.
		for i := range built {
			e := &built[i]
			var reasons []string
			if !entryValid(e.Definition) {
				reasons = append(reasons, "invalid: "+e.Definition.Invalid)
			}
			if keyCounts[e.ID] > 1 {
				reasons = append(reasons, fmt.Sprintf("duplicate id %q", e.ID))
				cat.Diagnostics = append(cat.Diagnostics, fmt.Sprintf("%s: duplicate id %q", source, e.ID))
			}
			if e.Definition.OnError == "block" && (entryEvent(*e) == EventPostToolUse || entryEvent(*e) == EventPostToolUseFailure) {
				reasons = append(reasons, "invalid: on_error = block is not allowed on post events")
			}
			if len(reasons) > 0 {
				e.Active = false
				e.Invalid = true
				e.Reason = strings.Join(reasons, "; ")
				cat.Entries = append(cat.Entries, *e)
				continue
			}
			switch {
			case source == "project" && !layerTrusted:
				e.Active = false
				e.Reason = "project not trusted"
			case !master:
				e.Active = false
				e.Reason = "hooks disabled by master switch"
			case !e.Enabled:
				e.Active = false
				e.Reason = "disabled"
			default:
				e.Active = true
				e.Reason = "enabled"
			}
			cat.Entries = append(cat.Entries, *e)
		}
	}
	return cat
}

// configEntryReasons re-checks a definition's structured fields after capture.
// It mirrors the config package's validation for layers built in memory.
func configEntryReasons(source string, def config.HookDefinition) []string {
	// The config package owns validation; a layer with an Invalid marker has
	// already been checked. Layers constructed by callers directly are
	// validated for the fields the runtime depends on.
	var reasons []string
	switch def.Event {
	case EventPreToolUse, EventPostToolUse, EventPostToolUseFailure, EventTurnEnd:
	case "":
		reasons = append(reasons, "event is required")
	default:
		reasons = append(reasons, fmt.Sprintf("unknown event %q", def.Event))
	}
	if def.Command == "" {
		reasons = append(reasons, "command is required")
	}
	if def.ID != "" && !config.HookIDValid(def.ID) {
		reasons = append(reasons, fmt.Sprintf("invalid id %q", def.ID))
	}
	if def.ID == "" && !legacyAnonymous(def) {
		reasons = append(reasons, "hook entry requires an id")
	}
	switch def.DataAccess {
	case "", "summary", "full":
	default:
		reasons = append(reasons, fmt.Sprintf("invalid data_access %q", def.DataAccess))
	}
	switch def.OnError {
	case "", "warn", "block":
	default:
		reasons = append(reasons, fmt.Sprintf("invalid on_error %q", def.OnError))
	}
	if def.OnError == "block" && (def.Event == EventPostToolUse || def.Event == EventPostToolUseFailure) {
		reasons = append(reasons, "on_error = block is not allowed on post events")
	}
	if def.TimeoutMS != nil && *def.TimeoutMS <= 0 {
		reasons = append(reasons, "timeout_ms must be a positive integer")
	}
	for _, p := range def.Paths {
		if err := validatePathPatternForMatch(p); err != nil {
			reasons = append(reasons, err.Error())
		}
	}
	for _, p := range def.Exclude {
		if err := validatePathPatternForMatch(p); err != nil {
			reasons = append(reasons, err.Error())
		}
	}
	return reasons
}

func validatePathPatternForMatch(pattern string) error {
	if pattern == "" {
		return fmt.Errorf("empty path pattern")
	}
	if strings.HasPrefix(pattern, "/") || strings.Contains(pattern, "\\") {
		return fmt.Errorf("path pattern %q must be workspace-relative", pattern)
	}
	for _, seg := range strings.Split(pattern, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("invalid path pattern %q", pattern)
		}
		if seg != "**" && strings.Contains(seg, "**") {
			return fmt.Errorf("invalid path pattern %q", pattern)
		}
	}
	return nil
}

func entryEvent(e Entry) string {
	if e.Meta.Event != "" {
		return e.Meta.Event
	}
	return e.Definition.Event
}

func effectiveAccess(e Entry) string {
	if e.Definition.DataAccess != "" {
		return e.Definition.DataAccess
	}
	if e.Legacy && entryEvent(e) == EventPreToolUse {
		return "full"
	}
	return "summary"
}

func effectiveOnError(e Entry) string {
	if e.Definition.OnError != "" {
		return e.Definition.OnError
	}
	if e.Meta.OnError != "" {
		return e.Meta.OnError
	}
	return "warn"
}

func effectiveTimeoutMS(e Entry) int {
	if e.Definition.TimeoutMS != nil && *e.Definition.TimeoutMS > 0 {
		return *e.Definition.TimeoutMS
	}
	return 5000
}

// Match reports whether e applies to in and names the first failed stage, or
// "success". It never executes anything.
func Match(e Entry, in Input) (bool, string) {
	event := entryEvent(e)
	if event != in.Event {
		return false, fmt.Sprintf("event %q does not match %q", event, in.Event)
	}
	if in.Event != EventTurnEnd {
		matcher := e.Definition.Matcher
		if matcher != "" && matcher != "*" && !matchToolPattern(matcher, in.ToolName) {
			return false, fmt.Sprintf("tool matcher %q does not match %q", matcher, in.ToolName)
		}
	}
	paths := e.Definition.Paths
	exclude := e.Definition.Exclude
	if len(paths) == 0 && len(exclude) == 0 {
		return true, "success"
	}
	if len(in.Paths) == 0 {
		return false, "paths: no known paths"
	}
	sawIncluded := false
	for _, p := range in.Paths {
		if !validRelativePath(p) {
			continue
		}
		if len(paths) > 0 {
			matched := false
			for _, pat := range paths {
				if pathMatch(pat, p) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		sawIncluded = true
		excluded := false
		for _, pat := range exclude {
			if pathMatch(pat, p) {
				excluded = true
				break
			}
		}
		if excluded {
			continue
		}
		return true, "success"
	}
	if sawIncluded {
		return false, "paths: excluded"
	}
	return false, "paths: no path matched"
}

// MatchFilters explains how each filter (event, tool matcher, include and
// exclude patterns) treated the input, for a match preview. It never executes
// anything and its overall result agrees with Match.
func MatchFilters(e Entry, in Input) (bool, []string) {
	var filters []string
	matched := true
	event := entryEvent(e)
	if event == in.Event {
		filters = append(filters, fmt.Sprintf("event %q matches", event))
	} else {
		matched = false
		filters = append(filters, fmt.Sprintf("event %q does not match %q", event, in.Event))
	}
	if in.Event != EventTurnEnd {
		matcher := e.Definition.Matcher
		switch {
		case matcher == "" || matcher == "*":
			filters = append(filters, "tool: all tools")
		case matchToolPattern(matcher, in.ToolName):
			filters = append(filters, fmt.Sprintf("tool matcher %q matches %q", matcher, in.ToolName))
		default:
			matched = false
			filters = append(filters, fmt.Sprintf("tool matcher %q does not match %q", matcher, in.ToolName))
		}
	}
	paths := e.Definition.Paths
	exclude := e.Definition.Exclude
	if len(paths) == 0 && len(exclude) == 0 {
		filters = append(filters, "paths: no path filter")
		return matched, filters
	}
	if len(paths) > 0 {
		filters = append(filters, "paths include: "+strings.Join(paths, ", "))
	}
	if len(exclude) > 0 {
		filters = append(filters, "paths exclude: "+strings.Join(exclude, ", "))
	}
	if len(in.Paths) == 0 {
		filters = append(filters, "paths: no known paths")
		matched = false
		return matched, filters
	}
	sawIncluded := false
	for _, p := range in.Paths {
		if !validRelativePath(p) {
			continue
		}
		if len(paths) > 0 {
			included := false
			for _, pat := range paths {
				if pathMatch(pat, p) {
					included = true
					break
				}
			}
			if !included {
				filters = append(filters, fmt.Sprintf("path %q not included", p))
				continue
			}
		}
		sawIncluded = true
		excluded := false
		for _, pat := range exclude {
			if pathMatch(pat, p) {
				excluded = true
				break
			}
		}
		if excluded {
			filters = append(filters, fmt.Sprintf("path %q excluded", p))
			continue
		}
		filters = append(filters, fmt.Sprintf("path %q qualifies", p))
		return matched, filters
	}
	matched = false
	if sawIncluded {
		filters = append(filters, "paths: excluded")
	} else {
		filters = append(filters, "paths: no path matched")
	}
	return matched, filters
}

func validRelativePath(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// matchToolPattern matches a tool name against a matcher with | alternatives
// and the legacy file.write_patch alias.
func matchToolPattern(pattern, value string) bool {
	if pattern == "" || pattern == "*" {
		return true
	}
	for _, alt := range strings.Split(pattern, "|") {
		if matchToolAlternative(alt, value) {
			return true
		}
	}
	return false
}

func matchToolAlternative(pattern, value string) bool {
	if pattern == "" || pattern == "*" {
		return true
	}
	// Legacy alias: the retired model-facing file.write_patch tool and its
	// successor file.edit are the same matchable operation. Match the
	// pattern against both spellings of the value, so an exact alias and a
	// wildcard written for the retired spelling (file.write_*, *write_patch)
	// both keep matching.
	for _, candidate := range toolSpellings(value) {
		if ok, err := filepath.Match(pattern, candidate); err == nil && ok {
			return true
		}
	}
	return false
}

// toolSpellings returns value and, for the tool name that has a legacy alias,
// the other spelling too.
func toolSpellings(value string) []string {
	switch value {
	case "file.write_patch":
		return []string{value, "file.edit"}
	case "file.edit":
		return []string{value, "file.write_patch"}
	default:
		return []string{value}
	}
}

// pathMatch matches a workspace-relative slash-separated path against a
// pattern where ** matches zero or more directory levels.
func pathMatch(pattern, p string) bool {
	pat := strings.Split(pattern, "/")
	segs := strings.Split(p, "/")
	type state struct{ pi, si int }
	memo := map[state]bool{}
	seen := map[state]bool{}
	var match func(pi, si int) bool
	match = func(pi, si int) bool {
		st := state{pi, si}
		if seen[st] {
			return memo[st]
		}
		seen[st] = true
		ok := false
		switch {
		case pi == len(pat):
			ok = si == len(segs)
		case pat[pi] == "**":
			ok = match(pi+1, si) || (si < len(segs) && match(pi, si+1))
		case si < len(segs):
			if segMatch(pat[pi], segs[si]) {
				ok = match(pi+1, si+1)
			}
		}
		memo[st] = ok
		return ok
	}
	return match(0, 0)
}

func segMatch(pattern, seg string) bool {
	ok, err := path.Match(pattern, seg)
	return err == nil && ok
}
