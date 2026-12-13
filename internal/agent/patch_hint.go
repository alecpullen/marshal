package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"marshal/internal/pathutil"
	"marshal/internal/tools/patch"
)

// failedPatchTargetHint builds the tier-3+ retry hint for a failed
// file.write_patch or file.edit: which SEARCH block actually failed, and the
// exact file.read call that shows the current bytes for it.
//
// It deliberately does NOT inline the region. The tool's own error already
// embeds the nearest region for the failing chunk (both "search block not
// found" and "changed on disk" render one), so pasting a second copy added
// nothing in the single-chunk case and pointed at the WRONG bytes whenever the
// failure was not in the first chunk. What is genuinely missing is that the
// model keeps rebuilding its SEARCH block from its own stale memory of the
// file, so the intervention is a bounded, explicit re-read of the real target.
//
// Any failure to parse, resolve, read, or match returns "" — a retry aid must
// never become a new error path.
func failedPatchTargetHint(r *Runner, toolName string, args json.RawMessage, execErr error) string {
	search, path, ok := failingPatchTarget(r, toolName, args, execErr)
	if !ok {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxHintReadBytes))
	if err != nil {
		return ""
	}
	region, start, end := patch.NearestRegionLines(string(data), search, patch.NearestRegionWindowSize(search))
	if region == "" || start <= 0 {
		return ""
	}
	// Advertise only lines the region actually spans: NearestRegionLines caps
	// the window at the end of the file, so the raw end is not always a line
	// that exists.
	end = start + strings.Count(region, newline)
	// The located region is anchored on the best-matching LINE, so it can end
	// before a later line of the failing block: a block whose tail is the stale
	// part lands with its anchor at the region's edge, and a hint that stops
	// one line short sends the model straight back to the bytes it already
	// guessed wrong. Extend by the block's own line count so the window covers
	// the whole footprint it has to retype, whichever line the anchor matched.
	if blockLines := strings.Count(search, newline) + 1; blockLines > 1 {
		end += blockLines - 1
	}
	return fmt.Sprintf("\n\nre-read the exact bytes before retrying: file.read %s start_line=%d end_line=%d (%d lines)",
		pathutil.WorkspaceRelative(r.workspaceRoot(), path), start, end, end-start+1)
}

// newline keeps the line-count arithmetic above free of escape noise.
const newline = "\n"

// neverReadMarker is the phrase the file tools use when they refuse an edit
// because the target was never read this session. It is one constant so the
// tool's own error text and this coach cannot drift apart, and it stays verbatim
// because postmortem matchers and the repeat ladder key on it.
const neverReadMarker = "was never read this session"

// neverReadEditHint builds the tier-2+ hint for a write tool that failed because
// its target file was never read this session.
//
// The tool's error names the read, but that is exactly where models stalled in
// production: the model re-sent the same edit and burned the repeat ladder
// instead of spending one cheap read. This repeats the directive as the NEXT
// call, naming the path the tool was given.
//
// It returns "" for anything but an unread-file failure of a write tool below
// the nudge threshold, so it can never add text to an unrelated failure.
func neverReadEditHint(toolName string, args json.RawMessage, execErr error, tier int) string {
	if execErr == nil || tier < failedRepeatNudge {
		return ""
	}
	switch toolName {
	case "file.edit", "file.write", "file.write_patch":
	default:
		return ""
	}
	if !strings.Contains(execErr.Error(), neverReadMarker) {
		return ""
	}
	path := toolPathArg(args)
	if path == "" {
		// file.write_patch carries its target inside the patch text, so the
		// tool's own error is the only place the path is spelled out.
		return fmt.Sprintf("\n\nthis %s was refused because the file was never read this session: call file.read on the target file, then retry %s.",
			toolName, toolName)
	}
	return fmt.Sprintf("\n\nthis %s was refused because the file was never read this session: call file.read %s now (the whole file, no line range), then retry %s with the bytes it returns.",
		toolName, path, toolName)
}

// toolPathArg returns a write tool's "path" argument verbatim, which is
// already the workspace-relative spelling file.read accepts.
func toolPathArg(args json.RawMessage) string {
	if len(args) == 0 {
		return ""
	}
	var m struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &m); err != nil {
		return ""
	}
	return strings.TrimSpace(m.Path)
}

// maxHintReadBytes bounds how much of a target file the hint reader loads. It
// is a safety bound rather than a semantic limit: a file this large simply
// loses the hint (no region can be located in the prefix read) and never
// produces a wrong one.
const maxHintReadBytes = 1 << 20

// failingPatchTarget returns the SEARCH block that failed and the absolute path
// of the file it failed in. Only a SEARCH block that could not be located at
// all qualifies (patch.FailureGateMatches): an ambiguous match has a different
// remedy and must not trigger a re-read.
func failingPatchTarget(r *Runner, toolName string, args json.RawMessage, execErr error) (search, path string, ok bool) {
	if execErr == nil || !patch.FailureGateMatches(execErr.Error()) || len(args) == 0 {
		return "", "", false
	}
	var m map[string]interface{}
	if err := json.Unmarshal(args, &m); err != nil {
		return "", "", false
	}
	// FromToolArgs covers both write tools: file.edit's single chunk comes
	// straight from its structured fields, so a literal "=======" line in the
	// content cannot be mistaken for a delimiter.
	patches, ok := patch.FromToolArgs(toolName, m)
	if !ok {
		return "", "", false
	}
	// The failing file is located, never assumed to be the first one: walk the
	// patch in order and take the first file whose chunks genuinely do not
	// apply. A multi-file or multi-hunk patch therefore names the target that
	// actually broke, and a file the patch applies to cleanly is never reported
	// as the failing target.
	for _, fp := range patches {
		resolved, resolves := resolvePatchPath(r, toolName, fp.Path)
		if !resolves {
			continue
		}
		data, err := os.ReadFile(resolved)
		if err != nil {
			continue
		}
		search, _, failed := patch.FindFailingChunk(string(data), fp)
		if !failed {
			continue
		}
		return search, resolved, true
	}
	return "", "", false
}

// resolvePatchPath resolves a patch's File: header the way the failing write
// tool would, so the hint names the copy that tool really edits: the bound
// worktree, a named artifact alias ("@name/..."), or a permitted absolute
// path. The tool's own resolver is the only authority here — when it refuses
// the path the hint degrades to nothing rather than describing a same-named
// file under some other root. A tool with no resolver (an injected fake) keeps
// the explicit-root behavior.
func resolvePatchPath(r *Runner, toolName, rel string) (string, bool) {
	if rel == "" {
		return "", false
	}
	if tool, ok := r.Registry.Lookup(toolName); ok && tool.ResolvePath != nil {
		resolved, err := tool.ResolvePath(context.Background(), rel, true)
		if err != nil {
			return "", false
		}
		return resolved, true
	}
	if r.State.SystemAccess() && filepath.IsAbs(rel) {
		abs, err := pathutil.ResolveAbsolute(filepath.Clean(rel))
		if err != nil {
			return "", false
		}
		return abs, true
	}
	resolved, err := pathutil.ResolveWithinRoots(r.workspaceRoot(), nil, rel)
	if err != nil {
		return "", false
	}
	return resolved, true
}
