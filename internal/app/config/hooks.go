package config

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// HookLayer is one source's hooks configuration as it was authored: whether
// each setting was present (a non-nil pointer) and the entries in file order,
// before any flattening or legacy projection. Source is "global" or "project";
// File is the config file the layer came from.
type HookLayer struct {
	Source           string
	File             string
	Enabled          *bool
	FailClosed       *bool
	VerificationGate *bool
	MaxContinuations *int
	Visibility       *string
	Builtin          map[string]bool
	Entries          []HookDefinition
	Diagnostics      []string
}

// HookDefinition is one hooks.entries row, with optional scalars kept as
// pointers so absence stays distinct from an explicit false or zero.
type HookDefinition struct {
	ID          string
	Name        string
	Description string
	Event       string
	Matcher     string
	Command     string
	DataAccess  string
	OnError     string
	Paths       []string
	Exclude     []string
	Enabled     *bool
	TimeoutMS   *int
	Invalid     string

	// unknown keeps the row's unrecognised settings (the reason an otherwise
	// legacy-shaped row is invalid) so a save writes them back instead of
	// dropping them and turning the rejected row into an active one on reload.
	unknown map[string]any
}

func hookBoolPtr(v bool) *bool       { return &v }
func hookIntPtr(v int) *int          { return &v }
func hookStringPtr(v string) *string { return &v }

// hookEntryKeys are the keys a [[hooks.entries]] row may carry in v1.
var hookEntryKeys = map[string]bool{
	"id": true, "name": true, "description": true, "event": true,
	"matcher": true, "paths": true, "exclude": true, "command": true,
	"data_access": true, "timeout_ms": true, "enabled": true, "on_error": true,
}

// hookTopKeys are the keys [hooks] may carry.
var hookTopKeys = map[string]bool{
	"enabled": true, "fail_closed": true, "max_continuations": true,
	"visibility": true, "builtin": true, "entries": true,
}

// legacyProjectable reports whether a parsed file row is an old, anonymous
// entry that may still populate the flattened HooksConfig.Entries projection
// used by the legacy runner.
func legacyProjectable(entry fileHookEntry, raw map[string]any) (HookConfig, bool) {
	if entry.ID != nil {
		return HookConfig{}, false
	}
	if entry.Name != nil || entry.Description != nil || entry.Paths != nil ||
		entry.Exclude != nil || entry.DataAccess != nil || entry.OnError != nil ||
		entry.Enabled != nil {
		return HookConfig{}, false
	}
	if entry.Event == nil || entry.Command == nil || *entry.Command == "" {
		return HookConfig{}, false
	}
	event := *entry.Event
	if event != "pre_tool_use" && event != "turn_end" {
		return HookConfig{}, false
	}
	var matcher string
	if entry.Matcher != nil {
		matcher = *entry.Matcher
	}
	if event == "turn_end" && matcher != "" {
		return HookConfig{}, false
	}
	if matcher != "" {
		if err := validateToolMatcher(matcher); err != nil {
			return HookConfig{}, false
		}
	}
	// Older Marshal versions wrote timeout_ms = 0 for a default timeout; for
	// an anonymous legacy row that is the same as omitting the key.
	timeout := 0
	if entry.TimeoutMS != nil {
		if *entry.TimeoutMS < 0 {
			return HookConfig{}, false
		}
		timeout = *entry.TimeoutMS
	}
	if raw != nil {
		for key := range raw {
			if !hookEntryKeys[key] {
				return HookConfig{}, false
			}
		}
	}
	return HookConfig{Event: event, Matcher: matcher, Command: *entry.Command, TimeoutMS: timeout}, true
}

// captureHookLayer snapshots one source's hooks configuration (and any
// explicit legacy verification_gate) before merge flattens it.
func captureHookLayer(file configFile, source, filePath string) (HookLayer, bool) {
	hasGate := file.Agent != nil && file.Agent.VerificationGate != nil
	if file.Hooks == nil && !hasGate {
		return HookLayer{}, false
	}
	layer := HookLayer{Source: source, File: filePath}
	if hasGate {
		layer.VerificationGate = hookBoolPtr(*file.Agent.VerificationGate)
	}
	if file.Hooks == nil {
		return layer, true
	}

	raw := file.hooksRaw
	for _, key := range sortedRawKeys(raw) {
		if !hookTopKeys[key] {
			layer.Diagnostics = append(layer.Diagnostics, fmt.Sprintf("hooks: unknown setting %q", key))
		}
	}

	if file.Hooks.Enabled != nil {
		layer.Enabled = hookBoolPtr(*file.Hooks.Enabled)
	}
	if file.Hooks.FailClosed != nil {
		layer.FailClosed = hookBoolPtr(*file.Hooks.FailClosed)
	}
	if file.Hooks.MaxContinuations != nil {
		layer.MaxContinuations = hookIntPtr(*file.Hooks.MaxContinuations)
	}
	if file.Hooks.Visibility != nil {
		layer.Visibility = hookStringPtr(*file.Hooks.Visibility)
	}
	if len(file.Hooks.Builtin) > 0 {
		layer.Builtin = make(map[string]bool, len(file.Hooks.Builtin))
		for id, b := range file.Hooks.Builtin {
			if b.Enabled != nil {
				layer.Builtin[id] = *b.Enabled
			}
		}
	}
	// Unknown settings inside [hooks.builtin.<id>] tables.
	if rawBuiltin, ok := raw["builtin"].(map[string]any); ok {
		for _, id := range sortedRawMapKeys(rawBuiltin) {
			tbl, ok := rawBuiltin[id].(map[string]any)
			if !ok {
				layer.Diagnostics = append(layer.Diagnostics, fmt.Sprintf("hooks.builtin.%s: expected a table", id))
				continue
			}
			for _, key := range sortedRawKeys(tbl) {
				if key != "enabled" {
					layer.Diagnostics = append(layer.Diagnostics, fmt.Sprintf("hooks.builtin.%s: unknown setting %q", id, key))
				}
			}
		}
	}

	var rawEntries []any
	if re, ok := raw["entries"].([]any); ok {
		rawEntries = re
	}
	if file.Hooks.Entries != nil {
		// Keep authored presence: entries = [] is a replacement that shadows
		// the other source's legacy entries, unlike an absent entries key.
		layer.Entries = []HookDefinition{}
	}
	for i, entry := range file.Hooks.Entries {
		def := hookDefinitionFromEntry(entry)
		// Legacy anonymous rows may carry the default timeout written as 0 by
		// older versions; treat it as unset so the row stays projectable.
		if def.ID == "" && isLegacyShape(def) && def.TimeoutMS != nil && *def.TimeoutMS == 0 {
			def.TimeoutMS = nil
		}
		var reasons []string
		if i < len(rawEntries) {
			if tbl, ok := rawEntries[i].(map[string]any); ok {
				for _, key := range sortedRawKeys(tbl) {
					if !hookEntryKeys[key] {
						if def.unknown == nil {
							def.unknown = map[string]any{}
						}
						def.unknown[key] = tbl[key]
						reasons = append(reasons, fmt.Sprintf("unknown setting %q", key))
					}
				}
			}
		}
		reasons = append(reasons, hookEntryFieldReasons(def)...)
		if len(reasons) > 0 {
			def.Invalid = strings.Join(reasons, "; ")
		}
		layer.Entries = append(layer.Entries, def)
	}
	return layer, true
}

func hookDefinitionFromEntry(entry fileHookEntry) HookDefinition {
	def := HookDefinition{}
	if entry.ID != nil {
		def.ID = *entry.ID
	}
	if entry.Name != nil {
		def.Name = *entry.Name
	}
	if entry.Description != nil {
		def.Description = *entry.Description
	}
	if entry.Event != nil {
		def.Event = *entry.Event
	}
	if entry.Matcher != nil {
		def.Matcher = *entry.Matcher
	}
	if entry.Command != nil {
		def.Command = *entry.Command
	}
	if entry.DataAccess != nil {
		def.DataAccess = *entry.DataAccess
	}
	if entry.OnError != nil {
		def.OnError = *entry.OnError
	}
	if entry.Paths != nil {
		def.Paths = append([]string{}, (*entry.Paths)...)
	}
	if entry.Exclude != nil {
		def.Exclude = append([]string{}, (*entry.Exclude)...)
	}
	if entry.Enabled != nil {
		def.Enabled = hookBoolPtr(*entry.Enabled)
	}
	if entry.TimeoutMS != nil {
		def.TimeoutMS = hookIntPtr(*entry.TimeoutMS)
	}
	return def
}

func sortedRawKeys(m map[string]any) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedRawMapKeys(m map[string]any) []string { return sortedRawKeys(m) }

// HookIDValid reports whether id is a legal hook identifier: nonempty ASCII
// letters, digits, dots, underscores or hyphens.
func HookIDValid(id string) bool {
	if id == "" {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func isLegacyShape(def HookDefinition) bool {
	return def.ID == "" && def.Name == "" && def.Description == "" &&
		def.Paths == nil && def.Exclude == nil && def.DataAccess == "" &&
		def.OnError == "" && def.Enabled == nil
}

func validateToolMatcher(matcher string) error {
	if matcher == "" || matcher == "*" {
		return nil
	}
	for _, alt := range strings.Split(matcher, "|") {
		if alt == "" {
			return fmt.Errorf("empty matcher alternative in %q", matcher)
		}
		if _, err := filepath.Match(alt, ""); err != nil {
			return fmt.Errorf("invalid matcher pattern %q: %v", alt, err)
		}
	}
	return nil
}

func validatePathPattern(pattern string) error {
	if pattern == "" {
		return fmt.Errorf("empty path pattern")
	}
	if strings.HasPrefix(pattern, "/") || strings.Contains(pattern, "\\") {
		return fmt.Errorf("path pattern %q must be workspace-relative with slash separators", pattern)
	}
	segs := strings.Split(pattern, "/")
	for _, seg := range segs {
		if seg == "" {
			return fmt.Errorf("path pattern %q has an empty segment", pattern)
		}
		if seg == "." || seg == ".." {
			return fmt.Errorf("path pattern %q must not contain %q", pattern, seg)
		}
		if seg == "**" {
			continue
		}
		if strings.Contains(seg, "**") {
			return fmt.Errorf("path pattern %q may use ** only as a whole segment", pattern)
		}
		if _, err := path.Match(seg, ""); err != nil {
			return fmt.Errorf("invalid path pattern %q: %v", pattern, err)
		}
	}
	return nil
}

// hookEntryFieldReasons validates one definition's structured fields per §3.
func hookEntryFieldReasons(def HookDefinition) []string {
	var reasons []string
	if def.ID != "" {
		if !HookIDValid(def.ID) {
			reasons = append(reasons, fmt.Sprintf("invalid id %q", def.ID))
		}
	} else if !isLegacyShape(def) {
		reasons = append(reasons, "hook entry requires an id")
	}
	switch def.Event {
	case "pre_tool_use", "post_tool_use", "post_tool_use_failure", "turn_end":
	case "":
		reasons = append(reasons, "event is required")
	default:
		reasons = append(reasons, fmt.Sprintf("unknown event %q", def.Event))
	}
	if def.Command == "" {
		reasons = append(reasons, "command is required")
	}
	switch def.DataAccess {
	case "", "summary", "full":
	default:
		reasons = append(reasons, fmt.Sprintf("invalid data_access %q", def.DataAccess))
	}
	switch def.OnError {
	case "", "warn":
	case "block":
		if def.Event == "post_tool_use" || def.Event == "post_tool_use_failure" {
			reasons = append(reasons, "on_error = block is not allowed on post events")
		}
	default:
		reasons = append(reasons, fmt.Sprintf("invalid on_error %q", def.OnError))
	}
	if def.TimeoutMS != nil && *def.TimeoutMS <= 0 {
		reasons = append(reasons, "timeout_ms must be a positive integer")
	}
	if def.Event == "turn_end" {
		if def.Matcher != "" {
			reasons = append(reasons, "tool matcher is not allowed on turn_end")
		}
	} else if err := validateToolMatcher(def.Matcher); err != nil {
		reasons = append(reasons, err.Error())
	}
	for _, p := range def.Paths {
		if err := validatePathPattern(p); err != nil {
			reasons = append(reasons, err.Error())
		}
	}
	for _, p := range def.Exclude {
		if err := validatePathPattern(p); err != nil {
			reasons = append(reasons, err.Error())
		}
	}
	return reasons
}

// ValidateHooks validates one source layer per §3, returning every diagnostic
// and invalid-row reason. An empty result means the layer may be saved.
func ValidateHooks(layer HookLayer) []string {
	var out []string
	out = append(out, layer.Diagnostics...)
	source := normalizeHookSource(layer.Source)
	if layer.MaxContinuations != nil {
		if *layer.MaxContinuations < 1 || *layer.MaxContinuations > 5 {
			out = append(out, fmt.Sprintf("hooks.max_continuations = %d: must be between 1 and 5", *layer.MaxContinuations))
		}
		if source == "project" {
			out = append(out, "hooks.max_continuations is user-global only and is ignored in a project config")
		}
	}
	if layer.Visibility != nil {
		switch *layer.Visibility {
		case "minimal", "normal", "detailed":
		default:
			out = append(out, fmt.Sprintf("hooks.visibility = %q: want minimal, normal or detailed", *layer.Visibility))
		}
		if source == "project" {
			out = append(out, "hooks.visibility is user-global only and is ignored in a project config")
		}
	}
	for _, id := range sortedBoolMapKeys(layer.Builtin) {
		if !HookIDValid(id) {
			out = append(out, fmt.Sprintf("hooks.builtin.%s: invalid id", id))
		}
	}
	counts := map[string]int{}
	for _, def := range layer.Entries {
		if def.ID != "" {
			counts[def.ID]++
		}
	}
	for i, def := range layer.Entries {
		label := fmt.Sprintf("hooks.entries[%d]", i)
		if def.ID != "" {
			label = fmt.Sprintf("hooks.entries[%d] (%s)", i, def.ID)
		}
		var reasons []string
		if def.Invalid != "" {
			reasons = append(reasons, def.Invalid)
		} else {
			reasons = append(reasons, hookEntryFieldReasons(def)...)
		}
		if def.ID != "" && counts[def.ID] > 1 {
			reasons = append(reasons, fmt.Sprintf("duplicate id %q", def.ID))
		}
		for _, r := range reasons {
			out = append(out, fmt.Sprintf("%s: %s", label, r))
		}
	}
	return out
}

func sortedBoolMapKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func normalizeHookSource(source string) string {
	switch source {
	case "project":
		return "project"
	case "", "global", "user":
		return "global"
	default:
		return source
	}
}

// encodeHookLayer renders one source layer back to its file mirror. It
// returns nil when the layer carries nothing, so an absent hooks table stays
// absent.
func encodeHookLayer(layer HookLayer) *fileHooks {
	out := &fileHooks{}
	nonEmpty := false
	if layer.Enabled != nil {
		out.Enabled = hookBoolPtr(*layer.Enabled)
		nonEmpty = true
	}
	if layer.FailClosed != nil {
		out.FailClosed = hookBoolPtr(*layer.FailClosed)
		nonEmpty = true
	}
	if layer.MaxContinuations != nil {
		out.MaxContinuations = hookIntPtr(*layer.MaxContinuations)
		nonEmpty = true
	}
	if layer.Visibility != nil {
		out.Visibility = hookStringPtr(*layer.Visibility)
		nonEmpty = true
	}
	if len(layer.Builtin) > 0 {
		out.Builtin = make(map[string]fileHookBuiltin, len(layer.Builtin))
		for id, enabled := range layer.Builtin {
			out.Builtin[id] = fileHookBuiltin{Enabled: hookBoolPtr(enabled)}
		}
		nonEmpty = true
	}
	if layer.Entries != nil {
		out.Entries = make([]fileHookEntry, 0, len(layer.Entries))
		out.entryUnknown = make([]map[string]any, 0, len(layer.Entries))
		for _, def := range layer.Entries {
			out.Entries = append(out.Entries, encodeHookDefinition(def))
			var extra map[string]any
			if len(def.unknown) > 0 {
				extra = make(map[string]any, len(def.unknown))
				for k, v := range def.unknown {
					extra[k] = v
				}
			}
			out.entryUnknown = append(out.entryUnknown, extra)
		}
		nonEmpty = true
	}
	if !nonEmpty {
		return nil
	}
	return out
}

// marshalConfigFile marshals file, re-injecting any hook entry unknown
// settings that entryUnknown carries so an invalid row keeps its rejection
// cause across a save. Files without unknown hook entry keys marshal through
// the typed mirror unchanged.
func marshalConfigFile(file *configFile) ([]byte, error) {
	data, err := toml.Marshal(file)
	if err != nil {
		return nil, err
	}
	if file.Hooks == nil || len(file.Hooks.entryUnknown) == 0 {
		return data, nil
	}
	hasUnknown := false
	for _, extra := range file.Hooks.entryUnknown {
		if len(extra) > 0 {
			hasUnknown = true
			break
		}
	}
	if !hasUnknown {
		return data, nil
	}
	var doc map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	hooks, _ := doc["hooks"].(map[string]any)
	entries, _ := hooks["entries"].([]any)
	for i, extra := range file.Hooks.entryUnknown {
		if len(extra) == 0 || i >= len(entries) {
			continue
		}
		row, ok := entries[i].(map[string]any)
		if !ok {
			continue
		}
		for key, val := range extra {
			if _, exists := row[key]; !exists {
				row[key] = val
			}
		}
	}
	return toml.Marshal(doc)
}

func encodeHookDefinition(def HookDefinition) fileHookEntry {
	e := fileHookEntry{}
	if def.ID != "" {
		e.ID = hookStringPtr(def.ID)
	}
	if def.Name != "" {
		e.Name = hookStringPtr(def.Name)
	}
	if def.Description != "" {
		e.Description = hookStringPtr(def.Description)
	}
	if def.Event != "" {
		e.Event = hookStringPtr(def.Event)
	}
	if def.Matcher != "" {
		e.Matcher = hookStringPtr(def.Matcher)
	}
	if def.Paths != nil {
		p := append([]string{}, def.Paths...)
		e.Paths = &p
	}
	if def.Exclude != nil {
		p := append([]string{}, def.Exclude...)
		e.Exclude = &p
	}
	if def.Command != "" {
		e.Command = hookStringPtr(def.Command)
	}
	if def.DataAccess != "" {
		e.DataAccess = hookStringPtr(def.DataAccess)
	}
	if def.TimeoutMS != nil {
		e.TimeoutMS = hookIntPtr(*def.TimeoutMS)
	}
	if def.Enabled != nil {
		e.Enabled = hookBoolPtr(*def.Enabled)
	}
	if def.OnError != "" {
		e.OnError = hookStringPtr(def.OnError)
	}
	return e
}

// SaveHooks validates layer and atomically replaces only the [hooks] table of
// the config file at path, preserving every unrelated setting. Anonymous
// legacy rows already in the file may be kept; any new row must carry an id.
func SaveHooks(path string, layer HookLayer) error {
	source := normalizeHookSource(layer.Source)
	if source != "global" && source != "project" {
		return fmt.Errorf("save hooks: unknown source %q", layer.Source)
	}
	if reasons := ValidateHooks(layer); len(reasons) > 0 {
		return fmt.Errorf("save hooks: invalid configuration: %s", strings.Join(reasons, "; "))
	}
	file, err := loadFile(path)
	if err != nil {
		return fmt.Errorf("load existing config: %w", err)
	}

	// Anonymous originals: every anonymous row in the layer must correspond to
	// an anonymous row already in the file. New rows require explicit ids.
	var existingAnon []HookConfig
	if file.Hooks != nil {
		for _, entry := range file.Hooks.Entries {
			if entry.ID != nil && *entry.ID != "" {
				continue
			}
			existingAnon = append(existingAnon, HookConfig{
				Event:     stringOr(entry.Event, ""),
				Matcher:   stringOr(entry.Matcher, ""),
				Command:   stringOr(entry.Command, ""),
				TimeoutMS: intOr(entry.TimeoutMS, 0),
			})
		}
	}
	used := make([]bool, len(existingAnon))
	for i, def := range layer.Entries {
		if def.ID != "" {
			continue
		}
		tuple := HookConfig{Event: def.Event, Matcher: def.Matcher, Command: def.Command}
		if def.TimeoutMS != nil {
			tuple.TimeoutMS = *def.TimeoutMS
		}
		found := false
		for j, orig := range existingAnon {
			if used[j] {
				continue
			}
			if orig == tuple {
				used[j] = true
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("save hooks: hooks.entries[%d] requires an explicit id", i)
		}
	}

	file.Hooks = encodeHookLayer(layer)

	data, err := marshalConfigFile(&file)
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	if err := atomicWriteConfig(path, data); err != nil {
		return err
	}
	return nil
}

func stringOr(p *string, def string) string {
	if p == nil {
		return def
	}
	return *p
}

func intOr(p *int, def int) int {
	if p == nil {
		return def
	}
	return *p
}

func atomicWriteConfig(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	mode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(mode); err != nil {
		cleanup()
		return fmt.Errorf("chmod temp config: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("sync temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

// legacyProjectableDefinition reports whether def is an anonymous old-style
// row that belongs to the flattened HooksConfig.Entries projection.
func legacyProjectableDefinition(def HookDefinition) (HookConfig, bool) {
	if def.Invalid != "" || def.ID != "" || !isLegacyShape(def) {
		return HookConfig{}, false
	}
	if def.Command == "" || (def.Event != "pre_tool_use" && def.Event != "turn_end") {
		return HookConfig{}, false
	}
	if def.Event == "turn_end" && def.Matcher != "" {
		return HookConfig{}, false
	}
	if def.Matcher != "" {
		if err := validateToolMatcher(def.Matcher); err != nil {
			return HookConfig{}, false
		}
	}
	timeout := 0
	if def.TimeoutMS != nil {
		if *def.TimeoutMS < 0 {
			return HookConfig{}, false
		}
		timeout = *def.TimeoutMS
	}
	return HookConfig{Event: def.Event, Matcher: def.Matcher, Command: def.Command, TimeoutMS: timeout}, true
}

// hookDefinitionFromConfig converts a legacy projection row back to a
// definition for writing to the file. An unset timeout (0) is omitted so the
// row reloads as a legacy entry instead of an invalid one.
func hookDefinitionFromConfig(h HookConfig) HookDefinition {
	def := HookDefinition{Event: h.Event, Matcher: h.Matcher, Command: h.Command}
	if h.TimeoutMS > 0 {
		def.TimeoutMS = hookIntPtr(h.TimeoutMS)
	}
	return def
}

// hookLayerProjection recomputes the flattened legacy projection from
// load-time layers, mirroring merge.go's [hooks] handling: global first, then
// a project entries list replacing it.
func hookLayerProjection(layers []HookLayer) (entries []HookConfig, failClosed bool) {
	var global, project *HookLayer
	for i := range layers {
		l := layers[i]
		switch normalizeHookSource(l.Source) {
		case "global":
			global = &l
		case "project":
			project = &l
		}
	}
	if global != nil {
		if global.FailClosed != nil {
			failClosed = *global.FailClosed
		}
		if global.Entries != nil {
			entries = hookLayerLegacyRows(*global)
		}
	}
	if project != nil {
		if project.FailClosed != nil {
			failClosed = *project.FailClosed
		}
		if project.Entries != nil {
			entries = hookLayerLegacyRows(*project)
		}
	}
	return entries, failClosed
}

// hookLayerLegacyRows projects one layer's legacy-shaped rows into the
// flattened legacy shape, skipping anything the projection cannot express.
func hookLayerLegacyRows(l HookLayer) []HookConfig {
	var out []HookConfig
	for _, def := range l.Entries {
		if hc, ok := legacyProjectableDefinition(def); ok {
			out = append(out, hc)
		}
	}
	return out
}

func hookConfigCounts(rows []HookConfig) map[HookConfig]int {
	if len(rows) == 0 {
		return nil
	}
	counts := make(map[HookConfig]int, len(rows))
	for _, h := range rows {
		counts[h]++
	}
	return counts
}

func hookConfigsEqual(a, b []HookConfig) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// hookRowDelta returns the rows removed from loaded to reach current and the
// rows added, each as a multiset, so duplicate rows stay distinguishable.
func hookRowDelta(loaded, current []HookConfig) (removed, added []HookConfig) {
	unmatched := func(rows, other []HookConfig) []HookConfig {
		counts := hookConfigCounts(other)
		var out []HookConfig
		for _, h := range rows {
			if counts[h] > 0 {
				counts[h]--
				continue
			}
			out = append(out, h)
		}
		return out
	}
	removed = unmatched(loaded, current)
	added = unmatched(current, loaded)
	return removed, added
}

// reconcileHookEntries applies legacy-projection edits to a layer's existing
// entries without disturbing identified, extended, disabled or invalid rows
// that the projection cannot express. New rows are inserted at the position
// of the legacy rows they replace, or appended when there are none.
func reconcileHookEntries(existing []HookDefinition, removed, added []HookConfig, replaceAll bool) []HookDefinition {
	removeCounts := hookConfigCounts(removed)
	kept := make([]HookDefinition, 0, len(existing)+len(added))
	insertAt := -1
	for _, def := range existing {
		hc, ok := legacyProjectableDefinition(def)
		if ok {
			if insertAt < 0 {
				insertAt = len(kept)
			}
			if replaceAll {
				continue
			}
			if removeCounts[hc] > 0 {
				removeCounts[hc]--
				continue
			}
		}
		kept = append(kept, def)
	}
	if insertAt < 0 {
		insertAt = len(kept)
	}
	newRows := make([]HookDefinition, 0, len(added))
	for _, h := range added {
		newRows = append(newRows, hookDefinitionFromConfig(h))
	}
	out := make([]HookDefinition, 0, len(kept)+len(newRows))
	out = append(out, kept[:insertAt]...)
	out = append(out, newRows...)
	out = append(out, kept[insertAt:]...)
	return out
}

// replaceLegacyRows rewrites a layer's legacy-projectable rows to match
// desired in order, preserving identified, extended, disabled and invalid rows
// in place. It always returns a non-nil slice so an authored empty list stays
// distinguishable from an absent entries key.
func replaceLegacyRows(existing []HookDefinition, desired []HookConfig) []HookDefinition {
	newRows := make([]HookDefinition, 0, len(desired))
	for _, h := range desired {
		newRows = append(newRows, hookDefinitionFromConfig(h))
	}
	kept := make([]HookDefinition, 0, len(existing))
	insertAt := -1
	for _, def := range existing {
		if _, ok := legacyProjectableDefinition(def); ok {
			if insertAt < 0 {
				insertAt = len(kept)
			}
			continue
		}
		kept = append(kept, def)
	}
	if insertAt < 0 {
		insertAt = len(kept)
	}
	out := make([]HookDefinition, 0, len(kept)+len(newRows))
	out = append(out, kept[:insertAt]...)
	out = append(out, newRows...)
	out = append(out, kept[insertAt:]...)
	return out
}

// saveHookTable writes one source's hooks table into the file mirror,
// preserving definitions and settings the flattened legacy projection cannot
// express. fileLayer is the layer as read from the file being saved; snapshot
// is the load-time layer list (falling back to cfg.Hooks.Layers). Legacy edits
// in cfg.Hooks are reconciled onto the source layer; when no snapshot exists
// they replace the source's legacy rows outright, matching the historical
// behaviour of programmatic callers.
func saveHookTable(file *configFile, fileLayer HookLayer, hasFileLayer bool, cfg Config, snapshot []HookLayer, source, path string) {
	layer := HookLayer{Source: source, File: path}
	if hasFileLayer && normalizeHookSource(fileLayer.Source) == source {
		layer = fileLayer
	}
	layer.Source = source
	layer.File = path
	if len(snapshot) == 0 {
		snapshot = cfg.Hooks.Layers
	}
	var project *HookLayer
	for i := range snapshot {
		l := snapshot[i]
		if normalizeHookSource(l.Source) == "project" {
			project = &l
		}
	}
	// Project entries replace global entries whenever the project authors
	// them, so a project save owns the effective legacy rows. A global save
	// owns them only when the project authors nothing.
	projectOwns := project != nil && project.Entries != nil
	if len(snapshot) > 0 {
		loadedEntries, loadedFailClosed := hookLayerProjection(snapshot)
		if cfg.Hooks.FailClosed != loadedFailClosed {
			layer.FailClosed = hookBoolPtr(cfg.Hooks.FailClosed)
		}
		if !hookConfigsEqual(cfg.Hooks.Entries, loadedEntries) {
			switch source {
			case "project":
				// The project either already owns the effective rows or must
				// shadow the user's rows with the full desired list (including
				// the rows that came from the user, so they keep running, and
				// an empty list when the caller removed them).
				layer.Entries = replaceLegacyRows(layer.Entries, cfg.Hooks.Entries)
			default:
				if projectOwns {
					// The effective rows come from the project and cannot be
					// changed by a user save. Apply only the caller's added and
					// removed rows to the user's own legacy rows so nothing of
					// the user's is overwritten or copied from the project.
					removed, added := hookRowDelta(loadedEntries, cfg.Hooks.Entries)
					layer.Entries = reconcileHookEntries(layer.Entries, removed, added, false)
				} else {
					layer.Entries = replaceLegacyRows(layer.Entries, cfg.Hooks.Entries)
				}
			}
		}
	} else {
		def := Default().Hooks
		if cfg.Hooks.FailClosed != def.FailClosed || !hookConfigsEqual(cfg.Hooks.Entries, def.Entries) {
			layer.FailClosed = hookBoolPtr(cfg.Hooks.FailClosed)
			layer.Entries = replaceLegacyRows(layer.Entries, cfg.Hooks.Entries)
		}
	}
	file.Hooks = encodeHookLayer(layer)
}
