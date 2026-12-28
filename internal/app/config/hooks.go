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
	if matcher != "" {
		if err := validateToolMatcher(matcher); err != nil {
			return HookConfig{}, false
		}
	}
	timeout := 0
	if entry.TimeoutMS != nil {
		if *entry.TimeoutMS <= 0 {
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
	for i, entry := range file.Hooks.Entries {
		def := hookDefinitionFromEntry(entry)
		var reasons []string
		if i < len(rawEntries) {
			if tbl, ok := rawEntries[i].(map[string]any); ok {
				for _, key := range sortedRawKeys(tbl) {
					if !hookEntryKeys[key] {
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
	if len(layer.Entries) > 0 {
		out.Entries = make([]fileHookEntry, 0, len(layer.Entries))
		for _, def := range layer.Entries {
			out.Entries = append(out.Entries, encodeHookDefinition(def))
		}
		nonEmpty = true
	}
	if !nonEmpty {
		return nil
	}
	return out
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

	data, err := toml.Marshal(&file)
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

// applyHookLayerForSave writes the requested source's hooks layer into the
// file mirror. When layers are present but this source has none, the file's
// loaded hooks table is left untouched so absence and the other scope's
// settings are preserved.
func applyHookLayerForSave(file *configFile, layers []HookLayer, source string) {
	if len(layers) == 0 {
		return
	}
	for _, layer := range layers {
		if normalizeHookSource(layer.Source) == source {
			file.Hooks = encodeHookLayer(layer)
			return
		}
	}
}
