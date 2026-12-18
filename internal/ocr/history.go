package ocr

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Private session history for repair comparison (factory OCR design D6).
//
// A repair round compares its OCR session with the previous compatible session
// of the same trusted project, item, approval and profile digest. The history
// lives in private agent state, outside the checkout and the OCR configuration:
// only the session's JSONL data is retained, never the generated provider
// config, and every artifact is bounded, validated and atomically written.
const (
	historyMaxSessions = 2
	historyMaxBytes    = 32 << 20
	historyTTL         = 7 * 24 * time.Hour
	historySessionsDir = "sessions"
	historyTempPrefix  = ".tmp-"
	historyMaxLine     = 1 << 20
)

// HistoryScope is the trusted scope one retained session belongs to: the
// canonical trusted project root, the factory item, the approval revision and
// the frozen profile digest. It is never read from a session artifact.
type HistoryScope struct {
	Project  string
	Item     string
	Approval uint64
	Digest   string
}

// History is the private agent state that retains compatible OCR sessions for
// comparison across repair rounds (factory OCR D6). It is bounded to the last
// two sessions per scope, 32 MiB each and seven days, sweeping on every use.
type History struct {
	// Dir is the private agent state directory holding retained sessions.
	Dir string
	// Now is the clock tests advance to observe expiry. Nil is time.Now.
	Now func() time.Time
}

// RestoredSession is one retained session copied into the isolated OCR_HOME for
// `ocr session compare --json`. It is the previous session the comparison
// names as its before side.
type RestoredSession struct {
	SessionID string
	Path      string
}

// ComparisonFinding is one bounded finding from `ocr session compare --json`:
// a relative path, its category and severity, an optional line range and its
// bounded explanation.
type ComparisonFinding struct {
	Path        string
	Category    string
	Severity    string
	StartLine   int
	EndLine     int
	Explanation string
}

// Comparison is the bounded comparison of one OCR session with the previous
// compatible retained session (factory OCR D6). New, persisting, resolved and
// not_reviewed are advisory: a finding in a file the after run did not actually
// review is never reported as resolved. State is "available" when the comparison
// ran, and "unavailable" with a fixed reason code otherwise.
type Comparison struct {
	State           string
	ReasonCode      string
	BeforeSessionID string
	AfterSessionID  string
	New             []ComparisonFinding
	Persisting      []ComparisonFinding
	Resolved        []ComparisonFinding
	NotReviewed     []ComparisonFinding
}

type historySessionStart struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionId"`
	Cwd       string `json:"cwd"`
}

func (h *History) now() time.Time {
	if h != nil && h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

// validHistorySessionID accepts an opaque, validated session name: a single
// bounded path element, never a path fragment.
func validHistorySessionID(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	if s == "." || s == ".." || strings.HasPrefix(s, ".") {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case i > 0 && (r == '.' || r == '_' || r == '-'):
		default:
			return false
		}
	}
	return true
}

// validHistoryDigest accepts one canonical lowercase SHA-256.
func validHistoryDigest(s string) bool {
	return isSHA256Hex(s) && strings.ToLower(s) == s
}

// ensurePrivateDir prepares path 0700, tightening an existing real directory to
// private, and refuses a symlink or anything that is not a directory. The
// retained history is private agent state.
func ensurePrivateDir(path string) error {
	if path == "" || !filepath.IsAbs(path) {
		return errorWith(CodeSetupFailed)
	}
	if st, err := os.Lstat(path); err == nil {
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return errorWith(CodeUnsafePath)
		}
	} else if os.IsNotExist(err) {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return errorWith(CodeSetupFailed)
		}
	} else {
		return errorWith(CodeSetupFailed)
	}
	if err := os.Chmod(path, 0o700); err != nil {
		return errorWith(CodeSetupFailed)
	}
	st, err := os.Lstat(path)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() || st.Mode().Perm()&0o077 != 0 {
		return errorWith(CodeUnsafePath)
	}
	return nil
}

// scopeDir validates the trusted scope and answers the private directory that
// holds its retained sessions, along with the canonical project root. The
// directory is the SHA-256 of the scope, so no path or profile is named on disk.
func (h *History) scopeDir(scope HistoryScope) (string, string, error) {
	if h == nil || h.Dir == "" || !filepath.IsAbs(h.Dir) {
		return "", "", errorWith(CodeSetupFailed)
	}
	root, err := canonicalTrustedRoot(scope.Project)
	if err != nil {
		return "", "", errorWith(CodeIdentityMismatch)
	}
	if !printableBounded(scope.Item, 128) || strings.ContainsAny(scope.Item, `/\`) {
		return "", "", errorWith(CodeInvalidRequest)
	}
	if scope.Approval == 0 {
		return "", "", errorWith(CodeInvalidRequest)
	}
	if !validHistoryDigest(scope.Digest) {
		return "", "", errorWith(CodeInvalidRequest)
	}
	payload, err := json.Marshal(struct {
		Project  string `json:"project"`
		Item     string `json:"item"`
		Approval uint64 `json:"approval"`
		Digest   string `json:"digest"`
	}{root, scope.Item, scope.Approval, scope.Digest})
	if err != nil {
		return "", "", errorWith(CodeSetupFailed)
	}
	sum := sha256.Sum256(payload)
	return filepath.Join(h.Dir, hex.EncodeToString(sum[:])), root, nil
}

// encodeHistoryRepoPath is the pinned upstream session path rule
// (internal/session/persist.go encodeRepoPath): the volume is kept, the leading
// separator dropped and the remaining separators replaced with '-'.
func encodeHistoryRepoPath(p string) string {
	if p == "" {
		return "empty"
	}
	vol := filepath.VolumeName(p)
	p = p[len(vol):]
	p = strings.TrimLeft(p, `/\`)
	p = strings.ReplaceAll(p, "/", "-")
	p = strings.ReplaceAll(p, `\`, "-")
	vol = strings.ReplaceAll(vol, ":", "_")
	result := vol + p
	if result == "" {
		return "empty"
	}
	return result
}

// historySourcePath resolves one session's JSONL file in the isolated OCR_HOME,
// refusing a symlinked session directory or file: a retained session is copied
// only from the run's own private state.
func historySourcePath(ocrHome, root, sessionID string) (string, error) {
	if ocrHome == "" || !filepath.IsAbs(ocrHome) || root == "" || !filepath.IsAbs(root) {
		return "", errorWith(CodeInvalidRequest)
	}
	if !validHistorySessionID(sessionID) {
		return "", errorWith(CodeInvalidRequest)
	}
	sessions := filepath.Join(ocrHome, historySessionsDir)
	for _, dir := range []string{sessions, filepath.Join(sessions, encodeHistoryRepoPath(root))} {
		st, err := os.Lstat(dir)
		if err != nil {
			if os.IsNotExist(err) {
				return filepath.Join(sessions, encodeHistoryRepoPath(root), sessionID+".jsonl"), nil
			}
			return "", errorWith(CodeSetupFailed)
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return "", errorWith(CodeUnsafePath)
		}
	}
	repoDir := filepath.Join(sessions, encodeHistoryRepoPath(root))
	if !within(sessions, repoDir) {
		return "", errorWith(CodeUnsafePath)
	}
	path := filepath.Join(repoDir, sessionID+".jsonl")
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return "", errorWith(CodeUnsafePath)
	}
	return path, nil
}

// sameHistoryRoot reports whether two paths name one project root, as the
// pinned upstream SameRepoPath does: the comparison accepts two spellings of one
// directory and refuses a renamed or separate worktree. Nothing is relabelled.
func sameHistoryRoot(a, b string) bool {
	ca, cb := canonicalOrClean(a), canonicalOrClean(b)
	if ca == cb {
		return true
	}
	fa, errA := os.Stat(ca)
	fb, errB := os.Stat(cb)
	if errA != nil || errB != nil {
		return false
	}
	return os.SameFile(fa, fb)
}

// validateHistorySession opens one session artifact and checks its first record:
// a session_start whose session name and recorded checkout name the expected
// session and canonical project. A session recorded in another project, another
// worktree or a renamed path is incompatible, never relabelled.
func validateHistorySession(path, sessionID, root string) error {
	f, err := os.Open(path)
	if err != nil {
		return errorWith(CodeInvalidRequest)
	}
	defer f.Close()
	reader := bufio.NewReaderSize(io.LimitReader(f, historyMaxLine), 64*1024)
	line, err := reader.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return errorWith(CodeInvalidRequest)
	}
	if len(line) > historyMaxLine {
		return errorWith(CodeOutputLimit)
	}
	var start historySessionStart
	dec := json.NewDecoder(bytes.NewReader(line))
	if err := dec.Decode(&start); err != nil {
		return errorWith(CodeInvalidRequest)
	}
	if start.Type != "session_start" || start.SessionID != sessionID {
		return errorWith(CodeIdentityMismatch)
	}
	if start.Cwd == "" || !filepath.IsAbs(start.Cwd) || !sameHistoryRoot(start.Cwd, root) {
		return errorWith(CodeIdentityMismatch)
	}
	return nil
}

// writeHistoryAtomic copies src into dstDir under name through a private temp
// file renamed into place. An interrupted write leaves only a '.tmp-' file,
// which the next sweep removes, so a partial artifact is never restored.
func writeHistoryAtomic(src, dstDir, name string, limit int64) error {
	in, err := os.Open(src)
	if err != nil {
		return errorWith(CodeInvalidRequest)
	}
	defer in.Close()
	tmp, err := os.CreateTemp(dstDir, historyTempPrefix+"*")
	if err != nil {
		return errorWith(CodeSetupFailed)
	}
	tmpName := tmp.Name()
	fail := func(code Code) error {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return errorWith(code)
	}
	if err := tmp.Chmod(0o600); err != nil {
		return fail(CodeSetupFailed)
	}
	if _, err := io.Copy(tmp, io.LimitReader(in, limit+1)); err != nil {
		return fail(CodeSetupFailed)
	}
	if st, err := tmp.Stat(); err != nil {
		return fail(CodeSetupFailed)
	} else if st.Size() > limit {
		return fail(CodeOutputLimit)
	}
	if err := tmp.Sync(); err != nil {
		return fail(CodeSetupFailed)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return errorWith(CodeSetupFailed)
	}
	if err := os.Rename(tmpName, filepath.Join(dstDir, name)); err != nil {
		_ = os.Remove(tmpName)
		return errorWith(CodeSetupFailed)
	}
	return nil
}

// sweep removes interrupted writes, expired sessions and every session past the
// last two, before the caller uses the history. A retention sweep
// (removeUnusable) also removes retained artifacts no restore could accept —
// symlinks, oversized files and invalid session names — so one bad entry never
// wedges history; Restore still refuses those entries.
func (h *History) sweep(scopeDir string, now time.Time, removeUnusable bool) {
	entries, err := os.ReadDir(scopeDir)
	if err != nil {
		return
	}
	type keptSession struct {
		id  string
		mod time.Time
	}
	var kept []keptSession
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(scopeDir, name)
		if strings.HasPrefix(name, historyTempPrefix) {
			if st, err := os.Lstat(path); err == nil && st.Mode().IsRegular() {
				_ = os.Remove(path)
			}
			continue
		}
		if !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		id := strings.TrimSuffix(name, ".jsonl")
		if !validHistorySessionID(id) {
			if removeUnusable {
				_ = os.Remove(path)
			}
			continue
		}
		st, err := os.Lstat(path)
		if err != nil {
			continue
		}
		if st.Mode()&os.ModeSymlink != 0 {
			if removeUnusable {
				_ = os.Remove(path)
			}
			continue
		}
		if !st.Mode().IsRegular() {
			continue
		}
		if st.Size() > historyMaxBytes {
			if removeUnusable {
				_ = os.Remove(path)
			}
			continue
		}
		if now.Sub(st.ModTime()) > historyTTL {
			_ = os.Remove(path)
			continue
		}
		kept = append(kept, keptSession{id: id, mod: st.ModTime()})
	}
	sort.Slice(kept, func(i, j int) bool {
		if !kept[i].mod.Equal(kept[j].mod) {
			return kept[i].mod.After(kept[j].mod)
		}
		return kept[i].id > kept[j].id
	})
	for _, old := range kept[min(len(kept), historyMaxSessions):] {
		_ = os.Remove(filepath.Join(scopeDir, old.id+".jsonl"))
	}
}

// Retain copies one successful OCR session's JSONL data from the run's isolated
// OCR_HOME into the private history. Only the session file is kept — never the
// generated provider config or the private home — and it is validated first.
func (h *History) Retain(scope HistoryScope, ocrHome, root, sessionID string) error {
	scopeDir, canonicalRoot, err := h.scopeDir(scope)
	if err != nil {
		return err
	}
	if !validHistorySessionID(sessionID) {
		return errorWith(CodeInvalidRequest)
	}
	source, err := historySourcePath(ocrHome, root, sessionID)
	if err != nil {
		return err
	}
	st, err := os.Lstat(source)
	if err != nil {
		return errorWith(CodeInvalidRequest)
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return errorWith(CodeUnsafePath)
	}
	if st.Size() == 0 {
		return errorWith(CodeInvalidRequest)
	}
	if st.Size() > historyMaxBytes {
		return errorWith(CodeOutputLimit)
	}
	if err := validateHistorySession(source, sessionID, canonicalRoot); err != nil {
		return err
	}
	if err := ensurePrivateDir(h.Dir); err != nil {
		return err
	}
	if err := ensurePrivateDir(scopeDir); err != nil {
		return err
	}
	now := h.now()
	h.sweep(scopeDir, now, false)
	dest := filepath.Join(scopeDir, sessionID+".jsonl")
	if st, err := os.Lstat(dest); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return errorWith(CodeUnsafePath)
	}
	if err := writeHistoryAtomic(source, scopeDir, sessionID+".jsonl", historyMaxBytes); err != nil {
		return err
	}
	_ = os.Chtimes(dest, now, now)
	h.sweep(scopeDir, now, true)
	return nil
}

// Restore copies the newest retained session other than current into the
// isolated OCR_HOME's sessions directory for its checkout, so the pinned
// `ocr session compare --json` can compare the two. It answers no session when
// none is retained; an incompatible artifact is refused, never rewritten.
func (h *History) Restore(scope HistoryScope, ocrHome, root, current string) (RestoredSession, error) {
	scopeDir, canonicalRoot, err := h.scopeDir(scope)
	if err != nil {
		return RestoredSession{}, err
	}
	if ocrHome == "" || !filepath.IsAbs(ocrHome) || !filepath.IsAbs(root) {
		return RestoredSession{}, errorWith(CodeInvalidRequest)
	}
	if !validHistorySessionID(current) {
		return RestoredSession{}, errorWith(CodeInvalidRequest)
	}
	if st, err := os.Lstat(scopeDir); err != nil {
		if os.IsNotExist(err) {
			return RestoredSession{}, nil
		}
		return RestoredSession{}, errorWith(CodeSetupFailed)
	} else if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return RestoredSession{}, errorWith(CodeUnsafePath)
	}
	if err := ensurePrivateDir(scopeDir); err != nil {
		return RestoredSession{}, err
	}
	now := h.now()
	h.sweep(scopeDir, now, false)
	entries, err := os.ReadDir(scopeDir)
	if err != nil {
		return RestoredSession{}, errorWith(CodeSetupFailed)
	}
	type candidate struct {
		id  string
		mod time.Time
	}
	var candidates []candidate
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		id := strings.TrimSuffix(name, ".jsonl")
		if !validHistorySessionID(id) || id == current {
			continue
		}
		path := filepath.Join(scopeDir, name)
		st, err := os.Lstat(path)
		if err != nil {
			continue
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return RestoredSession{}, errorWith(CodeUnsafePath)
		}
		if !st.Mode().IsRegular() {
			continue
		}
		if st.Size() > historyMaxBytes {
			return RestoredSession{}, errorWith(CodeOutputLimit)
		}
		candidates = append(candidates, candidate{id: id, mod: st.ModTime()})
	}
	if len(candidates) == 0 {
		return RestoredSession{}, nil
	}
	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].mod.Equal(candidates[j].mod) {
			return candidates[i].mod.After(candidates[j].mod)
		}
		return candidates[i].id > candidates[j].id
	})
	previous := candidates[0].id
	source := filepath.Join(scopeDir, previous+".jsonl")
	if err := validateHistorySession(source, previous, canonicalRoot); err != nil {
		return RestoredSession{}, err
	}

	sessions := filepath.Join(ocrHome, historySessionsDir)
	if st, err := os.Lstat(sessions); err == nil {
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return RestoredSession{}, errorWith(CodeUnsafePath)
		}
	} else if !os.IsNotExist(err) {
		return RestoredSession{}, errorWith(CodeSetupFailed)
	}
	if err := ensurePrivateDir(sessions); err != nil {
		return RestoredSession{}, err
	}
	repoDir := filepath.Join(sessions, encodeHistoryRepoPath(canonicalRoot))
	if !within(sessions, repoDir) {
		return RestoredSession{}, errorWith(CodeUnsafePath)
	}
	if st, err := os.Lstat(repoDir); err == nil {
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return RestoredSession{}, errorWith(CodeUnsafePath)
		}
	} else if !os.IsNotExist(err) {
		return RestoredSession{}, errorWith(CodeSetupFailed)
	}
	if err := ensurePrivateDir(repoDir); err != nil {
		return RestoredSession{}, err
	}
	dest := filepath.Join(repoDir, previous+".jsonl")
	if st, err := os.Lstat(dest); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return RestoredSession{}, errorWith(CodeUnsafePath)
	}
	if err := writeHistoryAtomic(source, repoDir, previous+".jsonl", historyMaxBytes); err != nil {
		return RestoredSession{}, err
	}
	return RestoredSession{SessionID: previous, Path: dest}, nil
}

const (
	comparisonMaxFindings = 40
	comparisonMaxEvidence = 64 << 10
	comparisonMaxText     = 256
	comparisonMaxCategory = 128
)

type comparisonComment struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
	Category  string `json:"category"`
	Severity  string `json:"severity"`
}

type comparisonEnvelope struct {
	Before struct {
		SessionID string `json:"session_id"`
	} `json:"before"`
	After struct {
		SessionID string `json:"session_id"`
	} `json:"after"`
	New         []comparisonComment `json:"new"`
	Persisting  []comparisonComment `json:"persisting"`
	Resolved    []comparisonComment `json:"resolved"`
	NotReviewed []comparisonComment `json:"not_reviewed"`
}

// DecodeComparison turns the output of `ocr session compare --json` into the
// bounded comparison the journal carries (factory OCR D6). Both session ids must
// be the two runs it was asked to compare, every finding is sanitized, bounded
// and relative, and a finding is reported resolved only when the after run's
// actual reviewed coverage proves it — a partial or incomplete run leaves those
// findings unreviewed instead. An invalid answer is unavailable.
func DecodeComparison(raw []byte, before, after string, afterResult Result, secret string) *Comparison {
	out := &Comparison{State: "unavailable", BeforeSessionID: before, AfterSessionID: after}
	if len(raw) > MaxStdoutBytes {
		out.ReasonCode = "output_limit"
		return out
	}
	var env comparisonEnvelope
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&env); err != nil {
		out.ReasonCode = "invalid_result"
		return out
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		out.ReasonCode = "invalid_result"
		return out
	}
	if env.Before.SessionID != before || env.After.SessionID != after {
		out.ReasonCode = "identity_mismatch"
		return out
	}
	out.State = "available"
	budget := comparisonMaxEvidence
	decodeBucket := func(items []comparisonComment) []ComparisonFinding {
		var findings []ComparisonFinding
		for _, c := range items {
			if len(findings) >= comparisonMaxFindings {
				break
			}
			if budget <= 0 {
				break
			}
			path, _ := sanitizeWithSecretBound(c.Path, secret, maxPathBytes)
			path = strings.TrimSpace(path)
			if !validRelativePath(path) {
				continue
			}
			start, end := c.StartLine, c.EndLine
			if start < 0 || end < 0 {
				continue
			}
			if start > 0 && end == 0 {
				end = start
			}
			if end > 0 && start == 0 {
				start = end
			}
			if start > 0 && end < start {
				start, end = end, start
			}
			content, _ := sanitizeWithSecretBound(c.Content, secret, budget)
			budget -= len(content)
			severity := string(parseSeverity(c.Severity))
			findings = append(findings, ComparisonFinding{
				Path:        path,
				Category:    sanitizeWithSecret(c.Category, secret, comparisonMaxCategory),
				Severity:    severity,
				StartLine:   start,
				EndLine:     end,
				Explanation: content,
			})
		}
		return findings
	}
	out.New = decodeBucket(env.New)
	out.Persisting = decodeBucket(env.Persisting)
	out.NotReviewed = decodeBucket(env.NotReviewed)
	// A finding is reported resolved only when the after run actually reviewed
	// the coverage it claims: a partial or failed run never proves a fix.
	reviewed := afterResult.State == StateComplete &&
		afterResult.Coverage.Failed == 0 &&
		afterResult.Coverage.Waived == 0 &&
		afterResult.Coverage.Selected > 0 &&
		afterResult.Coverage.Completed+afterResult.Coverage.Reused >= afterResult.Coverage.Selected
	if reviewed {
		out.Resolved = decodeBucket(env.Resolved)
		return out
	}
	for _, c := range env.Resolved {
		if len(out.NotReviewed) >= comparisonMaxFindings {
			break
		}
		findings := decodeBucket([]comparisonComment{c})
		out.NotReviewed = append(out.NotReviewed, findings...)
	}
	return out
}
