package native

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"marshal/internal/app/session"
	"marshal/internal/filetrack"
	"marshal/internal/tools/patch"
	"marshal/internal/tools/registry"
)

// Head-fallback budget for file.read when a file exceeds the per-tool size
// limit: show at most this many lines or bytes, whichever comes first.
const (
	oversizedHeadMaxLines = 50
	oversizedHeadMaxBytes = 32 * 1024
)

// maxLineChars is the per-line clip applied to file.read output so a single
// minified or generated line cannot dominate the context window.
const maxLineChars = 1500

// errFileTooLarge marks the "file exceeds the read budget" condition so
// file.read can substitute a head fallback instead of failing outright.
var errFileTooLarge = errors.New("file too large")

// clipLines truncates any single line longer than maxLineChars runes,
// appending an elision marker. The cut is rune-safe (a multi-byte UTF-8 rune
// is never split) and the reported elision count is in runes, matching the
// "chars" in the marker. Returns the clipped text and whether any line was
// cut.
func clipLines(s string) (string, bool) {
	lines := strings.Split(s, "\n")
	clipped := false
	for i, ln := range lines {
		if runes := utf8.RuneCountInString(ln); runes > maxLineChars {
			cut := runeCutIndex(ln, maxLineChars)
			lines[i] = ln[:cut] + " … [" + strconv.Itoa(runes-maxLineChars) + " more chars]"
			clipped = true
		}
	}
	return strings.Join(lines, "\n"), clipped
}

// runeCutIndex returns the byte offset in s at which a cut keeps exactly n
// runes without splitting a multi-byte rune. It returns len(s) when s holds n
// or fewer runes. Only the prefix up to the cut is scanned, so a very long
// line is never converted to []rune just to be clipped.
func runeCutIndex(s string, n int) int {
	if n <= 0 {
		return 0
	}
	count := 0
	for i := range s {
		if count == n {
			return i
		}
		count++
	}
	return len(s)
}

// readPathBaseDescription is the path schema base text for the read
// tools; kept short — schema descriptions are prompt budget.
const readPathBaseDescription = "file path relative to the workspace; absolute paths that resolve inside an allowed root are accepted"

type fileReadArgs struct {
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

func (t *toolSet) fileReadTool() registry.Tool {
	tool := registry.Tool{
		Name:        "file.read",
		Description: "Read a workspace file. If the file exceeds the size limit, the head is shown with how to continue (file.read start_line / repo.search). Lines are clipped at 1500 chars; ranged reads over the byte budget are truncated with a footer. Use start_line/end_line (1-based, inclusive) to page.",
		Schema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","description":` +
			t.pathDescription(readPathBaseDescription) +
			`},"start_line":{"type":"integer","description":"1-based first line to return"},"end_line":{"type":"integer","description":"1-based last line to return"}},"required":["path"],"additionalProperties":false}`),
		Risk: registry.RiskReadOnly,
	}
	tool.ResolvePath = t.resolveReadOnlyPathFunc
	tool.Handler = func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		args, err := decodeArgs[fileReadArgs](tool, call.Args)
		if err != nil {
			return registry.ToolResult{}, err
		}
		if args.Path == "" {
			return registry.ToolResult{}, fmt.Errorf("file.read path is required")
		}
		// A reversed range is swapped rather than rejected. Postmortems showed
		// the same start_line > end_line call repeated across sessions months
		// apart; the intent is unambiguous, so the call now succeeds and a
		// range_swapped notice carries the correction instead of a hard error
		// the model has to remember not to repeat.
		var rangeNotice *registry.ToolNotice
		if args.StartLine > 0 && args.EndLine > 0 && args.StartLine > args.EndLine {
			requestedStart, requestedEnd := args.StartLine, args.EndLine
			args.StartLine, args.EndLine = requestedEnd, requestedStart
			footer := fmt.Sprintf("start_line/end_line swapped (requested %d-%d, read %d-%d)",
				requestedStart, requestedEnd, args.StartLine, args.EndLine)
			rangeNotice = &registry.ToolNotice{
				Kind: registry.NoticeRangeSwapped,
				Text: footer,
				Data: map[string]any{
					"requested_start_line": requestedStart,
					"requested_end_line":   requestedEnd,
				},
			}
		}

		result, err := t.readForTool(args)
		if err != nil {
			return registry.ToolResult{}, err
		}
		// The range notice is advisory: a truncation or oversize notice
		// describes the content actually returned, so it wins when both apply.
		if rangeNotice != nil && result.Notice == nil {
			result.Notice = rangeNotice
			result.Content += "\n" + rangeNotice.Text
		}
		return result, nil
	}
	return tool
}

// readForTool performs the read for an already-validated argument set and
// returns the result with any content-shape notice attached. Split out of the
// handler so the range-swap notice can be applied uniformly to the in-budget,
// oversized-head and oversized-range paths.
func (t *toolSet) readForTool(args fileReadArgs) (registry.ToolResult, error) {
	data, err := t.readWorkspaceFile(args.Path, int64(t.maxOutputBytes))
	if err != nil {
		if errors.Is(err, errFileTooLarge) {
			// A ranged read of an oversized file streams the requested
			// window; only an unbounded read falls back to the head. This
			// is what makes the head fallback's advertised continuation
			// (file.read start_line=N+1) actually advance.
			if args.StartLine > 0 || args.EndLine > 0 {
				return t.fileReadOversizedRange(args.Path, args.StartLine, args.EndLine)
			}
			return t.fileReadOversizedHead(args.Path)
		}
		return registry.ToolResult{}, err
	}

	content, start, end := selectLines(string(data), args.StartLine, args.EndLine)
	content, _ = clipLines(content)
	preLimit := len(content)
	content = limitOutput(content, t.maxOutputBytes)

	result := registry.ToolResult{
		Summary: fmt.Sprintf("read %s lines %d-%d", args.Path, start, end),
		Content: content,
	}
	// Detect truncation by comparing the content length around
	// limitOutput rather than testing for the marker suffix: a file whose
	// own content ends with the literal marker would otherwise look
	// truncated when it was not.
	t.applySliceTruncationFooter(&result, preLimit, len(content))
	return result, nil
}

// applySliceTruncationFooter appends the output-budget truncation footer and
// attaches the matching NoticeSliceTruncated notice when limitOutput cut the
// content. Truncation is detected by comparing the content length before and
// after limiting (not by testing for the marker suffix, which a file's own
// content could contain), so the footer is appended exactly once and never on
// a false positive. It returns whether truncation occurred.
func (t *toolSet) applySliceTruncationFooter(result *registry.ToolResult, before, after int) bool {
	if before == after {
		return false
	}
	footer := fmt.Sprintf("output truncated at %d bytes; re-issue with a narrower start_line/end_line", t.maxOutputBytes)
	result.Content += "\n" + footer
	result.Notice = &registry.ToolNotice{
		Kind: registry.NoticeSliceTruncated,
		Text: footer,
		Data: map[string]any{"limit_bytes": t.maxOutputBytes},
	}
	return true
}

// fileReadOversizedHead is the fallback for a file that exceeds the read
// budget: instead of failing, it shows the head of the file (at most
// oversizedHeadMaxLines lines or oversizedHeadMaxBytes bytes) plus a footer
// telling the model how to continue. Total line and byte counts are streamed
// so a huge file is never slurped into memory.
func (t *toolSet) fileReadOversizedHead(requestedPath string) (registry.ToolResult, error) {
	path, err := t.resolveToolPath(requestedPath, true)
	if err != nil {
		return registry.ToolResult{}, err
	}
	// Observe the write revision whose bytes this read is about to see, before
	// opening: recording a newer revision than the bytes shown would clear the
	// shared epoch for content the reader never saw.
	var observedRevision int64
	if t.fileTracker != nil {
		write, werr := t.fileTracker.WriteState(path)
		if werr != nil {
			slog.Warn("observe write revision", "path", path, "error", werr)
		} else if write.OK {
			observedRevision = write.Revision
		}
	}

	f, err := os.Open(path)
	if err != nil {
		return registry.ToolResult{}, fmt.Errorf("read %s: %w", requestedPath, err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return registry.ToolResult{}, fmt.Errorf("stat %s: %w", requestedPath, err)
	}
	totalBytes := info.Size()

	reader := bufio.NewReader(f)
	var head []string
	headBytes := 0
	totalLines := 0
	for {
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			totalLines++
			if len(head) < oversizedHeadMaxLines && headBytes < oversizedHeadMaxBytes {
				segment := strings.TrimRight(line, "\r\n")
				if remaining := oversizedHeadMaxBytes - headBytes; len(segment) > remaining {
					segment = segment[:remaining]
				}
				head = append(head, segment)
				headBytes += len(segment)
			}
		}
		if readErr != nil {
			// io.EOF is the normal end of the file; anything else is a real
			// read failure that would otherwise be swallowed and silently
			// under-report total_lines/total_bytes.
			if !errors.Is(readErr, io.EOF) {
				return registry.ToolResult{}, fmt.Errorf("read %s: %w", requestedPath, readErr)
			}
			break
		}
	}

	shown := len(head)
	headText, _ := clipLines(strings.Join(head, "\n"))
	headText = limitOutput(headText, t.maxOutputBytes)

	footer := fmt.Sprintf("showing lines 1-%d of %d (%d bytes); continue with file.read start_line=%d, or narrow with repo.search",
		shown, totalLines, totalBytes, shown+1)

	content := footer
	if headText != "" {
		content = headText + "\n" + footer
	}

	if t.fileTracker != nil {
		_ = t.fileTracker.RecordRead(path, info.ModTime(), observedRevision)
	}

	return registry.ToolResult{
		Summary: fmt.Sprintf("read %s lines 1-%d of %d (oversized head fallback)", requestedPath, shown, totalLines),
		Content: content,
		Notice: &registry.ToolNotice{
			Kind: registry.NoticeOversizeFallback,
			Text: footer,
			Data: map[string]any{
				"total_lines": totalLines,
				"total_bytes": totalBytes,
				"shown_lines": shown,
			},
		},
	}, nil
}

// fileReadOversizedRange is the fallback for an oversized file when the caller
// supplied start_line/end_line: it streams the requested window instead of
// repeating the head. The file is never slurped — lines are read one at a
// time, lines before the window are skipped, and capturing stops once the
// output byte budget is spent (the remaining lines are only counted, so the
// footer's total stays accurate). Clamping mirrors selectLines: start<=0 → 1,
// end<=0 → EOF, end past EOF → clamp, start past EOF → empty window.
func (t *toolSet) fileReadOversizedRange(requestedPath string, startLine, endLine int) (registry.ToolResult, error) {
	path, err := t.resolveToolPath(requestedPath, true)
	if err != nil {
		return registry.ToolResult{}, err
	}
	// Observe the write revision before opening, for the same reason as the head
	// fallback: the read records the bytes it was shown, never a newer write.
	var observedRevision int64
	if t.fileTracker != nil {
		write, werr := t.fileTracker.WriteState(path)
		if werr != nil {
			slog.Warn("observe write revision", "path", path, "error", werr)
		} else if write.OK {
			observedRevision = write.Revision
		}
	}

	f, err := os.Open(path)
	if err != nil {
		return registry.ToolResult{}, fmt.Errorf("read %s: %w", requestedPath, err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return registry.ToolResult{}, fmt.Errorf("stat %s: %w", requestedPath, err)
	}
	totalBytes := info.Size()

	if startLine <= 0 {
		startLine = 1
	}
	budget := t.maxOutputBytes

	reader := bufio.NewReader(f)
	var window []string
	windowBytes := 0
	budgetExhausted := false
	totalLines := 0
	fileEndsWithNewline := false
	for {
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			totalLines++
			fileEndsWithNewline = strings.HasSuffix(line, "\n")
			inWindow := totalLines >= startLine && (endLine <= 0 || totalLines <= endLine)
			if inWindow && !budgetExhausted {
				// Strip only the '\n' ReadString included. selectLines
				// splits on '\n' and keeps a trailing '\r', so a CRLF file
				// must read the same above and below the size limit.
				segment := strings.TrimSuffix(line, "\n")
				window = append(window, segment)
				windowBytes += len(segment) + 1
				if budget > 0 && windowBytes > budget {
					// Budget spent: stop capturing, but keep counting lines
					// below so the footer's total is accurate.
					budgetExhausted = true
				}
			}
		}
		if readErr != nil {
			// io.EOF is the normal end of the file; anything else is a real
			// read failure that must surface rather than silently truncate
			// the reported totals.
			if !errors.Is(readErr, io.EOF) {
				return registry.ToolResult{}, fmt.Errorf("read %s: %w", requestedPath, readErr)
			}
			break
		}
	}

	// Record the read exactly as the head path does: file.write_patch's
	// freshness guard depends on it. The mark is the version's own stamp, so a
	// retry can prove it is looking at the bytes this read was shown.
	if t.fileTracker != nil {
		_ = t.fileTracker.RecordRead(path, info.ModTime(), observedRevision)
	}

	// A start past the end of the file is an empty window, not an error —
	// mirroring selectLines' in-budget behavior.
	if startLine > totalLines {
		return registry.ToolResult{
			Summary: fmt.Sprintf("read %s: requested start_line %d is past the end of the file (%d lines)", requestedPath, startLine, totalLines),
			Content: "",
		}, nil
	}

	clampedEnd := endLine
	if clampedEnd <= 0 || clampedEnd > totalLines {
		clampedEnd = totalLines
	}

	body := strings.Join(window, "\n")
	if !budgetExhausted && clampedEnd == totalLines && fileEndsWithNewline {
		// Mirror selectLines: a window that runs to the end of a
		// newline-terminated file keeps the trailing newline.
		body += "\n"
	}
	body, _ = clipLines(body)
	limited := limitOutput(body, budget)

	// The advertised window must describe what was actually emitted, not what
	// was captured. limitOutput cuts the body at exactly `budget` bytes (its
	// marker is appended after the cut), so when a cut happens the emitted
	// prefix is body[:budget] and the line the cut lands in is shown only in
	// part. Counting that line as fully shown would send a caller following the
	// "start_line=shownEnd+1" advice past bytes that were never emitted.
	//
	// A line clipped by clipLines counts as shown: the elision marker states
	// explicitly how much was cut, re-reading yields the same clipped text, and
	// treating it as unshown would stall the continuation on one over-long line
	// forever.
	shownStart := startLine
	shownLines := len(window)
	if budget > 0 && len(body) > budget {
		shownLines = strings.Count(body[:budget], "\n")
	}
	// shownEnd is the last FULLY shown line. It falls below shownStart when the
	// window's first line alone exceeds the whole output budget: that line is
	// emitted partially and the rest of it is not reachable with file.read, so
	// the footer says so instead of advertising a continuation that would skip
	// it.
	shownEnd := shownStart + shownLines - 1

	var windowFooter string
	if shownEnd < shownStart {
		windowFooter = fmt.Sprintf("showing line %d of %d (%d bytes) truncated: a single line is longer than the %d-byte output budget; the rest of that line is not reachable with file.read — extract a byte range with shell.run (e.g. tail -c +N), or narrow with repo.search",
			shownStart, totalLines, totalBytes, budget)
	} else {
		windowFooter = fmt.Sprintf("showing lines %d-%d of %d (%d bytes); continue with file.read start_line=%d, or narrow with repo.search",
			shownStart, shownEnd, totalLines, totalBytes, shownEnd+1)
	}

	summary := fmt.Sprintf("read %s lines %d-%d of %d (oversized ranged read)", requestedPath, shownStart, shownEnd, totalLines)
	if shownEnd < shownStart {
		summary = fmt.Sprintf("read %s: line %d of %d is longer than the %d-byte output budget (oversized ranged read)",
			requestedPath, shownStart, totalLines, budget)
	}

	result := registry.ToolResult{
		Summary: summary,
		Content: limited + "\n" + windowFooter,
	}
	windowData := map[string]any{
		"start_line":  shownStart,
		"end_line":    shownEnd,
		"shown_lines": shownLines,
		"total_lines": totalLines,
		"total_bytes": totalBytes,
	}
	if t.applySliceTruncationFooter(&result, len(body), len(limited)) {
		// The window was cut by the byte budget as well as being oversized.
		// The slice-truncation notice wins (it is what the in-budget path
		// emits) and carries the window fields too.
		for k, v := range windowData {
			result.Notice.Data[k] = v
		}
	} else {
		result.Notice = &registry.ToolNotice{
			Kind: registry.NoticeOversizeFallback,
			Text: windowFooter,
			Data: windowData,
		}
	}
	return result, nil
}

// readWorkspaceFile resolves and reads a regular workspace file up to maxBytes.
// It performs the same path validation, TOCTOU size check, and read tracking
// used by file.read.
func (t *toolSet) readWorkspaceFile(requestedPath string, maxBytes int64) ([]byte, error) {
	path, err := t.resolveToolPath(requestedPath, true)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, t.enrichMissingFileError(requestedPath, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", requestedPath)
	}

	var observedRevision int64
	if t.fileTracker != nil {
		write, err := t.fileTracker.WriteState(path)
		if err != nil {
			slog.Warn("observe write revision", "path", path, "error", err)
		} else if write.OK {
			observedRevision = write.Revision
		}
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", requestedPath, err)
	}
	defer f.Close()

	// Re-check size now that we have an open fd; closes the TOCTOU window
	// between os.Stat and the read. A symlink swap after open would change
	// the file backing the fd but the size is fixed at this point.
	info2, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat %s after open: %w", requestedPath, err)
	}
	if info2.Size() > maxBytes+1 {
		return nil, fmt.Errorf("%w: %s is too large to read (%d bytes; limit %d)",
			errFileTooLarge, requestedPath, info2.Size(), maxBytes)
	}

	cap := maxBytes + 1
	data, err := io.ReadAll(io.LimitReader(f, cap))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", requestedPath, err)
	}

	if t.fileTracker != nil {
		_ = t.fileTracker.RecordRead(path, info2.ModTime(), observedRevision)
	}
	return data, nil
}

type readStatus int

const (
	readAllowed readStatus = iota
	readNever
	readStale
)

// isNewestWriter reports whether this toolset made the ledger's latest write
// to the path. The writer is exempt from the revision epoch because it already
// knows the bytes it committed; an external change after that write is still
// checked by the caller against the recorded write time.
func (t *toolSet) isNewestWriter(write filetrack.WriteState) bool {
	if !write.OK {
		return false
	}
	actor := t.actor()
	if actor.ID == "" {
		return false
	}
	if write.Actor.ID != "" {
		return write.Actor.ID == actor.ID
	}
	// Rows written before written_id existed carry no stable identity. Match
	// the label only when this toolset also has no explicit ID; otherwise two
	// agents sharing a display label would exempt each other.
	return t.agentID == "" && write.Actor.Label != "" && write.Actor.Label == actor.Label
}

func (t *toolSet) checkFileRead(path string, info os.FileInfo) (filetrack.WriteState, readStatus, error) {
	if t.fileTracker == nil {
		return filetrack.WriteState{}, readAllowed, nil
	}
	read, err := t.fileTracker.ReadState(path)
	if err != nil {
		return filetrack.WriteState{}, readAllowed, err
	}
	write, err := t.fileTracker.WriteState(path)
	if err != nil {
		return filetrack.WriteState{}, readAllowed, err
	}
	// A read licenses the edit when it is a read of the version now on disk:
	// the same write revision, and the same modification time the read was
	// shown. The version's own stamp is what proves the bytes are the ones that
	// were read — a clock watermark would license an edit over bytes that
	// landed after the read whenever the file's stamp runs ahead of this
	// process's clock (a remote mount, a container sharing a host clock, a
	// host-generated tarball). This is decided before the newest writer's
	// exemption, which ignores every read: one external touch (a formatter, a
	// checkout, a shell-side edit) would otherwise make the path un-editable for
	// the rest of the session, retries included.
	if read.OK && (!write.OK || read.Revision >= write.Revision) && info.ModTime().Equal(read.At) {
		return write, readAllowed, nil
	}
	if t.isNewestWriter(write) {
		// !Equal, not After: an external revert (git checkout, tar -xf,
		// rsync --archive) puts back bytes with an OLDER stamp, and comparing
		// only for "newer" licensed the edit over content the reader never saw.
		if !info.ModTime().Equal(write.At) {
			return write, readStale, nil
		}
		return write, readAllowed, nil
	}
	if !read.OK {
		return write, readNever, nil
	}
	// The read predates the newest write, or the file changed after that read.
	return write, readStale, nil
}

// recheckWriteGuard re-runs the read/staleness check immediately before a
// commit, after the earlier check and any directory creation. A path that
// existed at admission but disappeared, or whose stat fails, fails closed
// instead of being written through an unverified window. A path that did not
// exist at admission may remain absent; if another writer created it in the
// window, the ordinary read guard rejects the write.
func (t *toolSet) recheckWriteGuard(path, displayPath string, fp patch.FilePatch, existed, refreshRead bool) error {
	if t.fileTracker == nil {
		return nil
	}
	info, statErr := os.Stat(path)
	if statErr != nil {
		if os.IsNotExist(statErr) {
			if existed {
				return fmt.Errorf("file %s disappeared while editing; re-read it before editing", displayPath)
			}
			return nil
		}
		return fmt.Errorf("stat %s: %w", displayPath, statErr)
	}
	write, status, err := t.checkFileRead(path, info)
	if err != nil {
		return fmt.Errorf("cannot verify read state for %s: %w; re-read it before editing", displayPath, err)
	}
	switch status {
	case readNever:
		// The phrase "was never read this session" is matched by the agent's
		// repeat-failure coach and by postmortems, so it stays verbatim; what
		// follows it names the ONE call that unblocks the retry, because
		// "read it before editing" left models re-issuing the same edit.
		return fmt.Errorf("file %s was never read this session; call file.read on %s first, then retry the edit",
			displayPath, displayPath)
	case readStale:
		return t.changedOnDiskError(path, fp, write, info.ModTime(), refreshRead)
	}
	return nil
}

// changedOnDiskError builds the "file changed on disk" error, embedding the
// current on-disk content's nearest-matching region for the chunk that
// actually went stale (mirroring patch.ValidatePatch's "search block not
// found" hint) so the model can retry the patch immediately instead of
// spending a separate tool-call round-trip re-reading the file first. Live
// testing showed this exact pattern recurring during multi-step edits.
//
// The stale chunk is located rather than assumed: in a multi-hunk patch
// against a file that changed on disk the earlier chunks frequently still
// apply, and showing the model chunk 0's region for a failure that happened
// in chunk 5 points it at content that is not the problem.
//
// The error names the writer when the session ledger knows one, and pins the
// displayed region to its exact line range. refreshRead marks this path read at
// the current revision once that content has been shown; only the exact-match
// patch path asks for it, because a retried patch is validated byte-for-byte
// against the bytes on disk, so having seen them is what the guard is asking
// for. A whole-file overwrite cannot retry from one region and keeps the full
// re-read.
func writerNote(write filetrack.WriteState, mod time.Time) string {
	if !write.OK {
		return ""
	}
	label := write.Actor.Label
	if label == "" {
		label = write.Actor.ID
	}
	if label == "" {
		return ""
	}
	ts := write.At.UTC().Format("2006-01-02 15:04:05Z")
	if mod.After(write.At) {
		return fmt.Sprintf(" (last written by %s at %s; the file changed again after that write)", label, ts)
	}
	return fmt.Sprintf(" (last written by %s at %s)", label, ts)
}

func (t *toolSet) changedOnDiskError(path string, fp patch.FilePatch, write filetrack.WriteState, mod time.Time, refreshRead bool) error {
	var region string
	var start, end int
	// shown is the version the embedded region was read from. It is stat'd from
	// the descriptor the bytes came from rather than taken from the caller's
	// earlier stat, so a write landing between the guard and this read cannot
	// stamp the refreshed mark with a version other than the one displayed.
	shown := mod
	if len(fp.Chunks) > 0 {
		if f, err := os.Open(path); err == nil {
			info, statErr := f.Stat()
			data, readErr := io.ReadAll(f)
			_ = f.Close()
			if statErr == nil {
				shown = info.ModTime()
			}
			if readErr == nil {
				search, _, failed := patch.FindFailingChunk(string(data), fp)
				if !failed {
					search = fp.Chunks[0].Search
				}
				region, start, end = patch.NearestRegionLines(
					string(data), search, patch.NearestRegionWindowSize(search))
			}
		}
	}

	refresh := false
	if region != "" && refreshRead && t.fileTracker != nil {
		// Record the version that was just displayed: the retry is licensed by
		// the bytes the error showed, so the mark is that version's own stamp,
		// not this process's clock.
		if err := t.fileTracker.RecordRead(path, shown, write.Revision); err == nil {
			refresh = true
		}
	}

	suffix := "; re-read it before editing"
	if refresh {
		suffix = "; the current region is shown below"
	}
	base := fmt.Errorf("file %s changed on disk since last read%s%s",
		fp.Path, writerNote(write, shown), suffix)
	if region == "" {
		return base
	}
	header := fmt.Sprintf("%s lines %d-%d", currentContentHeader, start, end)
	if !refresh {
		return fmt.Errorf("%s\n\n%s\n%s", base, header, region)
	}
	return fmt.Errorf("%s\n\n%s\n%s\n\n%s", base, header, region,
		"Retry with an old_string taken from those lines; the read mark was refreshed with that region, so the edit is accepted without a separate file.read.")
}

// recordWrite records a committed write in the session ledger, naming the
// agent that made it. The ledger is per conversation, not per agent, so one
// recorded read satisfies every agent in the session: there is one working
// tree and one truth about it. The writer is exempted from its own write by
// checkFileRead, not by refreshing the read mark here.
func (t *toolSet) recordWrite(path string) {
	if t.fileTracker == nil {
		return
	}
	// Record the version that was committed, not this process's clock: the
	// writer exemption compares the file's modification time with this instant,
	// so on a filesystem whose stamps run ahead of the clock (a remote mount, a
	// container sharing a host clock) a clock-stamped write would make the
	// agent's own commit look like a change that landed after it.
	at := time.Now()
	if info, err := os.Stat(path); err == nil {
		at = info.ModTime()
	}
	if err := t.fileTracker.RecordWrite(path, at, t.actor()); err != nil {
		// The write itself committed. A ledger failure must not fail the tool
		// call, but it does mean the next edit may be treated as stale, so
		// leave a trace instead of silently degrading the writer exemption.
		slog.Warn("record write", "path", path, "error", err)
	}
}

// currentContentHeader introduces an embedded snapshot of the bytes currently
// on disk. One spelling is used everywhere a tool result pastes file content
// so postmortem greps match a single vocabulary.
const currentContentHeader = "current on-disk content near the target:"

func (t *toolSet) enrichMissingFileError(requestedPath string, origErr error) error {
	baseErr := fmt.Errorf("stat %s: %w", requestedPath, origErr)
	if t.db == nil || t.projectID == 0 {
		return baseErr
	}

	basename := filepath.Base(requestedPath)
	paths, err := t.db.FilesMatchingBasename(t.projectID, basename, 5)
	if err != nil || len(paths) == 0 {
		return baseErr
	}

	var sb strings.Builder
	sb.WriteString(baseErr.Error())
	sb.WriteString("\n\nclosest indexed paths:\n")
	for _, p := range paths {
		sb.WriteString("  ")
		sb.WriteString(p)
		sb.WriteString("\n")
	}
	return fmt.Errorf("%s", sb.String())
}

func selectLines(content string, startLine int, endLine int) (string, int, int) {
	lines := strings.Split(content, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if startLine <= 0 {
		startLine = 1
	}
	if endLine <= 0 || endLine > len(lines) {
		endLine = len(lines)
	}
	if startLine > len(lines) {
		return "", startLine, endLine
	}
	if endLine < startLine-1 {
		// A reversed range with no lines between its ends; callers swap a
		// reversed range first, and this keeps a direct caller from panicking.
		return "", startLine, endLine
	}
	selected := strings.Join(lines[startLine-1:endLine], "\n")
	if endLine == len(lines) && strings.HasSuffix(content, "\n") {
		selected += "\n"
	}
	return selected, startLine, endLine
}

type fileWritePatchArgs struct {
	Patch string `json:"patch"`
}

func (t *toolSet) fileWritePatchTool() registry.Tool {
	tool := registry.Tool{
		Name: "file.write_patch",
		Description: "Apply one or more search/replace patch blocks to workspace files. " +
			"Each block edits one file; chain multiple blocks in a single call to edit several files at once. " +
			"The SEARCH block must match the current file content exactly. " +
			"To create a new file, use an empty SEARCH block. " +
			"Unified diff format (---/+++/@@ hunks) is also accepted and converted internally. " +
			"Always read before editing a file if you have not already done so this session. " +
			"Every SEARCH/REPLACE block must end with >>>>>>> REPLACE; unified diffs use standard ---/+++/@@ syntax.",
		Schema: json.RawMessage(`{"type":"object","properties":{"patch":{"type":"string","description":` +
			t.pathDescription("search/replace patch blocks; each block's `File:` header is a file path relative to the workspace") +
			`}},"required":["patch"],"additionalProperties":false}`),
		Risk: registry.RiskWorkspaceWrite,
		// Internal: reached only by envelope-mode patch actions; the model
		// edits through file.edit.
		Internal: true,
	}
	tool.ResolvePath = t.resolvePathFunc
	tool.Handler = func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		args, err := decodeArgs[fileWritePatchArgs](tool, call.Args)
		if err != nil {
			return registry.ToolResult{}, err
		}

		parsed, err := patch.ParseRepairing(args.Patch)
		if err != nil {
			return registry.ToolResult{}, fmt.Errorf("parse patch error: %w", err)
		}
		patches, patchRepairs := parsed.Patches, parsed.Repairs
		if len(patches) == 0 {
			return registry.ToolResult{}, fmt.Errorf("no valid patches found in proposal")
		}
		return t.applyFilePatches(ctx, patches, patchRepairs, "use an empty SEARCH block to create a new file")
	}
	return tool
}

// applyFilePatches is the single write path for file.write_patch and
// file.edit: stale-file and read-before-edit guards, validation, backups,
// diff, TOCTOU re-check, write, diagnostics. repairs are format repairs the
// patch parser made (always nil for file.edit). createHint is the guidance
// appended when the target file does not exist; it differs per caller
// because only file.write_patch speaks the SEARCH-block format.
func (t *toolSet) applyFilePatches(ctx context.Context, patches []patch.FilePatch, repairs []string, createHint string) (registry.ToolResult, error) {
	// Dry run first
	for _, fp := range patches {
		path, err := t.resolveToolPath(fp.Path, false)
		if err != nil {
			return registry.ToolResult{}, err
		}

		if t.fileTracker != nil {
			if _, statErr := os.Stat(path); statErr != nil {
				if os.IsNotExist(statErr) {
					// New file creation: no on-disk version to be stale against.
					continue
				}
				return registry.ToolResult{}, fmt.Errorf("stat %s: %w", fp.Path, statErr)
			}
			if err := t.recheckWriteGuard(path, fp.Path, fp, true, true); err != nil {
				return registry.ToolResult{}, err
			}
		} else {
			slog.Warn("file.write_patch with nil fileTracker; TOCTOU check skipped",
				"path", fp.Path)
		}

		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				// New file creation: no existing content to validate.
				continue
			}
			return registry.ToolResult{}, fmt.Errorf("read file %s: %w", fp.Path, err)
		}
		ok, err := patch.ValidatePatch(string(data), fp)
		if !ok || err != nil {
			return registry.ToolResult{}, fmt.Errorf("patch validation failed for %s: %v", fp.Path, err)
		}
	}

	// Generate diff to display in session
	var diffs []string
	var backups []session.BackupFile
	var symbols []registry.SymbolRef

	var paths []string
	for _, fp := range patches {
		paths = append(paths, fp.Path)
	}
	var finishDiag func(context.Context) string
	if t.lspSync != nil {
		if f, ok := t.lspSync.BeginEdit(paths); ok {
			finishDiag = f
		}
	}

	// finalize stores the backups of the files that actually committed and
	// builds the tool result. interrupted is nil for a complete attempt; when it
	// is non-nil the result is the truthful partial outcome — the files already
	// written, their diffs and backups — and the interrupting cause is returned
	// with it, so a caller between commit units never loses committed evidence
	// and never claims the unwritten files were applied.
	finalize := func(interrupted error) (registry.ToolResult, error) {
		if ws := t.backupState(); ws != nil {
			// Merge into the session's accumulated rollback set instead of
			// replacing it: Backup() holds every file this session wrote, and a
			// fresh StoreBackup(backups) discarded /undo for all the others.
			merged := ws.Backup()
			for _, b := range backups {
				merged = mergeBackupEntry(merged, b)
			}
			ws.StoreBackup(merged)
		}
		committed := committedPaths(backups)
		var warning strings.Builder
		// Surface healed format mistakes so the model corrects its next
		// proposal instead of relying on the repair. The patch applied, so
		// this is a notice appended to a result, not an error.
		if len(repairs) > 0 {
			warning.WriteString("Note — the proposal's format was repaired before applying:\n- " +
				strings.Join(repairs, "\n- ") +
				"\nClose every REPLACE block with \">>>>>>> REPLACE\".")
		}
		// Diagnostics are checked against the files that committed: reporting a
		// language-server verdict on a file this attempt never wrote would
		// describe work that did not happen.
		var diag string
		if finishDiag != nil {
			diag = finishDiag(ctx)
		} else if t.diagnostics != nil && len(committed) > 0 {
			diag, _ = t.diagnostics.Check(t.activeRoot(), committed, languageOf(committed))
		}
		if diag != "" {
			if warning.Len() > 0 {
				warning.WriteString("\n\n")
			}
			warning.WriteString(diag)
		}
		if interrupted != nil {
			if warning.Len() > 0 {
				warning.WriteString("\n\n")
			}
			if errors.Is(interrupted, session.ErrSendNow) {
				warning.WriteString(fmt.Sprintf(
					"Interrupted by user steering: %d of %d file(s) were committed and are on disk; the remaining files were not written.",
					len(backups), len(patches)))
			} else {
				warning.WriteString(fmt.Sprintf(
					"Stopped after writing %d of %d file(s): %v. The files listed above are on disk; the remaining files were not written.",
					len(backups), len(patches), interrupted))
			}
		}
		return t.patchResult(diffs, backups, symbols, warning.String()), interrupted
	}

	// Apply for real. Each file is one atomic commit unit: admission is checked
	// before the unit starts, and once admitted the write, its backup/diff
	// recording and its symbol capture all finish. An interruption between units
	// therefore keeps every committed file and returns ErrSendNow; a unit that
	// never started is not written, and no speculative backup is stored for it.
	for _, fp := range patches {
		release, err := session.BeginSteeringMutation(ctx)
		if err != nil {
			return finalize(err)
		}
		writeErr := func() error {
			defer release()
			path, err := t.resolveToolPath(fp.Path, false)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(path)
			var original string
			fileExists := err == nil
			if err != nil {
				if !os.IsNotExist(err) {
					return err
				}
				// New file creation: verify SEARCH block is empty.
				for _, chunk := range fp.Chunks {
					if chunk.Search != "" {
						return fmt.Errorf("file %s does not exist; %s", fp.Path, createHint)
					}
				}
			} else {
				original = string(data)
			}

			info, err := os.Stat(path)
			var mode os.FileMode = 0644
			if err == nil {
				mode = info.Mode()
			}

			diff, err := patch.GenerateDiff(fp.Path, original, fp)
			if err != nil {
				diff = ""
			}

			// Preserve the file's own line endings. A replaced hunk whose bytes on
			// disk ended lines with CRLF keeps CRLF, an LF hunk keeps LF, and the
			// untouched lines of a mixed-ending file keep theirs. Converting the
			// whole file to CRLF as soon as it contained one CRLF rewrote every
			// line nobody asked to change.
			patched := patch.ApplyPatchPreservingLineEndings(original, fp)

			// TOCTOU re-check — verify file hasn't been modified
			// between the validate loop and this write. This closes the window
			// between the fileTracker check in the validate loop and the actual
			// write. When fileTracker is nil (e.g. no session active) the check
			// is skipped, which is a known gap.
			if t.fileTracker != nil {
				writeStat, statErr := os.Stat(path)
				if statErr == nil {
					write, status, lrErr := t.checkFileRead(path, writeStat)
					if lrErr != nil {
						return fmt.Errorf(
							"cannot verify read state for %s: %w; re-read it before editing", fp.Path, lrErr)
					}
					switch status {
					case readNever:
						return fmt.Errorf(
							"file %s was never read this session; call file.read on %s first, then retry file.write_patch",
							fp.Path, fp.Path)
					case readStale:
						return t.changedOnDiskError(path, fp, write, writeStat.ModTime(), true)
					}
				}
			} else {
				slog.Warn("file.write_patch TOCTOU re-check skipped: nil fileTracker",
					"path", fp.Path)
			}

			// Same rule as file.write: creating a new file creates the
			// directories it needs, so a patch that adds a file under a new
			// directory does not fail on the missing parent.
			if !fileExists {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					return fmt.Errorf("create parent directory for %s: %w", fp.Path, err)
				}
			}

			// Re-check immediately before the commit: directory creation and
			// diff generation above take time, and a sibling or external writer
			// must not slip between the first TOCTOU check and this write.
			if t.fileTracker != nil {
				if err := t.recheckWriteGuard(path, fp.Path, fp, fileExists, true); err != nil {
					return err
				}
			}

			// AUD-02: persist this file's rollback evidence before the commit.
			// writeFileAtomic cannot truncate the destination, but if the
			// commit itself fails the recovery record must already be stored,
			// and the accumulated set is only persisted by finalize on a
			// complete attempt. A file that does not exist yet has nothing to
			// protect yet: it is recorded with Exists:false once the write
			// commits (see the append below, and finalize's merge for a batch
			// that failed on a later file), so a create that fails leaves no
			// record that would make a rollback fail on os.Remove.
			if ws := t.backupState(); ws != nil && fileExists {
				pending := make([]session.BackupFile, 0, len(backups)+1)
				pending = append(pending, backups...)
				pending = append(pending, session.BackupFile{
					Path:    fp.Path,
					Content: original,
					Mode:    mode,
					Exists:  fileExists,
				})
				ws.StoreBackup(pending)
			}

			if err := writeFileAtomicContained(path, []byte(patched), mode, fileExists, t.writeRoots()); err != nil {
				return fmt.Errorf("write file %s: %w", fp.Path, err)
			}

			t.recordWrite(path)

			// Evidence is recorded only for a file that actually committed, so
			// the result names exactly the files on disk.
			if diff != "" {
				diffs = append(diffs, diff)
				symbols = append(symbols, symbolsForEdit(ctx, fp.Path, patched, diff)...)
			}
			backups = append(backups, session.BackupFile{
				Path:    fp.Path,
				Content: original,
				Mode:    mode,
				Exists:  fileExists,
			})
			return nil
		}()
		if writeErr != nil {
			// The files before this one committed, and their diffs, backups and
			// diagnostics must not be dropped just because a later file failed:
			// finish the edit span and return the truthful partial evidence
			// together with the cause.
			return finalize(writeErr)
		}
	}

	return finalize(nil)
}

// mergeBackupEntry records entry in a copy of the session's accumulated backup
// set: an earlier record for the same path is replaced (undo must restore the
// bytes this write overwrote), every other file's record is kept. The returned
// slice is fresh, so the caller never mutates state it read from the tracker.
func mergeBackupEntry(existing []session.BackupFile, entry session.BackupFile) []session.BackupFile {
	merged := make([]session.BackupFile, 0, len(existing)+1)
	for _, b := range existing {
		if b.Path == entry.Path {
			continue
		}
		merged = append(merged, b)
	}
	return append(merged, entry)
}

// committedPaths returns the on-disk paths a patch attempt actually wrote, so
// the result reports the files that exist rather than the files requested.
func committedPaths(backups []session.BackupFile) []string {
	out := make([]string, 0, len(backups))
	for _, b := range backups {
		out = append(out, b.Path)
	}
	return out
}

// patchResult renders a patch attempt's tool result from its evidence: the
// diffs, the backups of the files committed, the captured symbols and an
// optional warning tail (repairs, diagnostics, an interruption note). Both the
// complete and the interrupted path build their result here, so a partial
// outcome is shaped exactly like a full one and no caller can report committed
// work with a different summary, file list or symbol set.
func (t *toolSet) patchResult(diffs []string, backups []session.BackupFile, symbols []registry.SymbolRef, warning string) registry.ToolResult {
	paths := committedPaths(backups)
	content := strings.Join(diffs, "\n\n")
	if warning != "" {
		if content != "" {
			content += "\n\n"
		}
		content += warning
	}
	summary := "Applied patches to: " + strings.Join(paths, ", ")
	if len(paths) == 0 {
		summary = "No files were written"
	}
	return registry.ToolResult{
		Summary:      summary,
		Content:      content,
		FilesChanged: paths,
		Symbols:      symbols,
	}
}

type fileWriteArgs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// fileWriteTool creates or overwrites a whole file with the exact content
// provided. It shares file.write_patch's plumbing: root resolution, the
// stale-file guard, backups, diff generation, diagnostics, and changed-files
// tracking. New files skip the stale/read guard (no on-disk version to be
// stale against); existing files must have been read this session.
func (t *toolSet) fileWriteTool() registry.Tool {
	tool := registry.Tool{
		Name: "file.write",
		Description: "Create a new file or overwrite an existing file with the exact content provided. " +
			"Prefer this over file.edit when writing a whole new file or replacing most of a file's content; " +
			"use file.edit for targeted edits. " +
			"Never write files via shell.run redirection or heredocs — those bypass diff review and rollback. " +
			"Always read before overwriting an existing file. " +
			"For a new file longer than about 300 lines, write it in parts: file.write with the first part, then file.edit to add the rest.",
		Schema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","description":` +
			t.pathDescription("file path relative to the workspace") +
			`},"content":{"type":"string","description":"exact file content to write"}},"required":["path","content"],"additionalProperties":false}`),
		Risk: registry.RiskWorkspaceWrite,
	}
	tool.ResolvePath = t.resolvePathFunc
	tool.Handler = func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		args, err := decodeArgs[fileWriteArgs](tool, call.Args)
		if err != nil {
			return registry.ToolResult{}, err
		}

		path, err := t.resolveToolPath(args.Path, false)
		if err != nil {
			return registry.ToolResult{}, err
		}

		// Read the current on-disk state (if any) and enforce the stale-file
		// contract for existing files.
		data, readErr := os.ReadFile(path)
		var original string
		exists := readErr == nil
		if readErr != nil && !os.IsNotExist(readErr) {
			return registry.ToolResult{}, fmt.Errorf("read file %s: %w", args.Path, readErr)
		}
		if exists {
			original = string(data)
			if t.fileTracker == nil {
				slog.Warn("file.write on existing file with nil fileTracker; TOCTOU check skipped",
					"path", args.Path)
				return registry.ToolResult{}, fmt.Errorf(
					"file %s already exists; file.write requires a tracker-backed session to overwrite an existing file", args.Path)
			}
			info, statErr := os.Stat(path)
			if statErr != nil {
				return registry.ToolResult{}, fmt.Errorf("stat %s: %w", args.Path, statErr)
			}
			write, status, lrErr := t.checkFileRead(path, info)
			if lrErr != nil {
				return registry.ToolResult{}, fmt.Errorf(
					"cannot verify read state for %s: %w; re-read it before editing", args.Path, lrErr)
			}
			switch status {
			case readNever:
				return registry.ToolResult{}, fmt.Errorf(
					"file %s was never read this session; call file.read on %s first, then retry file.write",
					args.Path, args.Path)
			case readStale:
				// A whole-file overwrite cannot retry from one region, so the
				// read mark is not refreshed here: file.write needs the whole
				// file in context.
				return registry.ToolResult{}, t.changedOnDiskError(path, patch.FilePatch{Path: args.Path, Chunks: []patch.PatchChunk{{Search: original}}}, write, info.ModTime(), false)
			}
		}

		info, err := os.Stat(path)
		var mode os.FileMode = 0644
		if err == nil {
			mode = info.Mode()
		}

		// Synthesize a whole-file patch so the in-session diff looks identical
		// to a patch write: empty SEARCH for a new file, whole-file SEARCH
		// otherwise.
		fp := patch.FilePatch{Path: args.Path}
		if exists {
			fp.Chunks = []patch.PatchChunk{{Search: original, Replace: args.Content}}
		} else {
			fp.Chunks = []patch.PatchChunk{{Search: "", Replace: args.Content}}
		}

		// file.write writes exactly the bytes it was given. It used to rewrite
		// every LF to CRLF whenever the existing file contained a CRLF, which
		// silently changed content the model never asked to change (and
		// corrupted mixed-ending files). A caller that wants CRLF sends CRLF.
		content := args.Content

		// Generate the diff using the content that will actually be
		// written, so the displayed diff matches the on-disk bytes. The
		// whole-file patch is synthesized from the normalized content.
		writeFP := patch.FilePatch{Path: args.Path}
		if exists {
			writeFP.Chunks = []patch.PatchChunk{{Search: original, Replace: content}}
		} else {
			writeFP.Chunks = []patch.PatchChunk{{Search: "", Replace: content}}
		}
		var diff string
		if d, dErr := patch.GenerateDiff(args.Path, original, writeFP); dErr == nil {
			diff = d
		}

		// TOCTOU re-check for existing files: verify the file hasn't changed
		// between the read above and this write. A file that appears between
		// admission and this check is rejected by the ordinary read guard.
		if t.fileTracker != nil {
			if err := t.recheckWriteGuard(path, args.Path, fp, exists, false); err != nil {
				return registry.ToolResult{}, err
			}
		}

		var finishDiag func(context.Context) string
		if t.lspSync != nil {
			if f, ok := t.lspSync.BeginEdit([]string{args.Path}); ok {
				finishDiag = f
			}
		}

		// The whole-file write is one atomic commit unit: admission is checked
		// before it starts, so a write that has not begun when the operation is
		// interrupted is not started, and a write that was admitted finishes along
		// with its tracker/backup recording. A single unit cannot leave a
		// half-written file, so the release is deferred rather than threaded.
		release, err := session.BeginSteeringMutation(ctx)
		if err != nil {
			return registry.ToolResult{}, err
		}
		defer release()

		// A new file's parent directories are created rather than refused.
		// Postmortems showed the same write/mkdir/retry round trip across
		// sessions: the intent to create the file is unambiguous, so the
		// directory tree it needs is part of the same request.
		if !exists {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return registry.ToolResult{}, fmt.Errorf("create parent directory for %s: %w", args.Path, err)
			}
		}

		// Re-check immediately before the commit: admission and directory
		// creation above take time, and a sibling or external writer must not
		// slip between the first TOCTOU check and this write.
		if t.fileTracker != nil {
			if err := t.recheckWriteGuard(path, args.Path, fp, exists, false); err != nil {
				return registry.ToolResult{}, err
			}
		}

		// AUD-02: persist the rollback evidence before the commit, so a failed
		// commit still leaves a recoverable record. The previous set is kept:
		// StoreBackup replaces it. A file this write creates has nothing to
		// protect yet; it is recorded with Exists:false after the commit, so a
		// failed create leaves no record a rollback would trip over.
		if ws := t.backupState(); ws != nil && exists {
			ws.StoreBackup(append(ws.Backup(), session.BackupFile{
				Path:    args.Path,
				Content: original,
				Mode:    mode,
				Exists:  true,
			}))
		}

		if err := writeFileAtomicContained(path, []byte(content), mode, exists, t.writeRoots()); err != nil {
			return registry.ToolResult{}, fmt.Errorf("write file %s: %w", args.Path, err)
		}

		t.recordWrite(path)

		if ws := t.backupState(); ws != nil {
			// Merge, do not replace: Backup() holds the rollback record for
			// every file this session has written, and overwriting it with this
			// one file's entry discarded /undo for the rest.
			ws.StoreBackup(mergeBackupEntry(ws.Backup(), session.BackupFile{
				Path:    args.Path,
				Content: original,
				Mode:    mode,
				Exists:  exists,
			}))
		}

		result := registry.ToolResult{
			Summary:      fmt.Sprintf("Wrote %s", args.Path),
			Content:      diff,
			FilesChanged: []string{args.Path},
			Symbols:      symbolsForEdit(ctx, args.Path, content, diff),
		}
		if finishDiag != nil {
			result.Content += "\n\n" + finishDiag(ctx)
		} else if t.diagnostics != nil {
			diag, _ := t.diagnostics.Check(t.activeRoot(), []string{args.Path}, languageOf([]string{args.Path}))
			if diag != "" {
				result.Content += "\n\n" + diag
			}
		}
		return result, nil
	}
	return tool
}
