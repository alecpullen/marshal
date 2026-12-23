package postmortem

// friction.go is ML-09's bounded, read-only project review: it samples up to
// thirty recent sessions of one project, counts two fixed signals from the
// saved postmortem reports that can prove they belong to those sessions, and
// reopens one exact saved report entry as a small allowlisted excerpt.
//
// Nothing here writes a report, backfills a missing one, scans transcripts or
// calls a model. A report is usable evidence only when its stored ownership,
// full session identity, start time and revision all check out; the project
// folder slug and the sanitized report filename are lookup hints, never proof.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"marshal/internal/db"
)

// These fixed caps bound recent sessions, examples per signal and report reads.
const (
	FrictionSampleLimit  = 30
	frictionExampleLimit = 3
	frictionReportBytes  = 8 << 20
)

// FrictionSignal identifies one supported signal; reject unrecognized values.
type FrictionSignal string

const (
	FrictionParseFailure FrictionSignal = "tool_call_parse_failure"
	FrictionOutputLimit  FrictionSignal = "tool_call_output_limit"
)

// frictionParseDetailLabel is the bounded fixed diagnostic label an excerpt
// shows for a parse failure. The saved detail and sample are never forwarded.
const frictionParseDetailLabel = "tool-call parse failure"

// errReportUnusable marks a report copy that exists but cannot be used as
// evidence: a symlink, a non-regular file, an over-cap read or an
// unverifiable body. It is a confirmed miss, not a transient I/O failure.
var errReportUnusable = errors.New("friction report is not usable evidence")

// errReportAmbiguous marks a session with qualifying copies at more than one
// recorded writer location: it is omitted rather than guessed between them.
var errReportAmbiguous = errors.New("friction report is ambiguous")

// FrictionRef locates an exact saved report revision and raw section entry.
// It is a selector, not proof of ownership or permission.
type FrictionRef struct {
	SessionID string         `json:"sessionId"`
	Revision  string         `json:"revision"`
	Signal    FrictionSignal `json:"signal"`
	Index     int            `json:"index"`
}

// FrictionBucket reports per-signal coverage and counts. Examples are empty
// for a nonrecurring signal and never carry report text.
type FrictionBucket struct {
	Signal      FrictionSignal `json:"signal"`
	Covered     int            `json:"covered"`
	Affected    int            `json:"affected"`
	Occurrences int64          `json:"occurrences"`
	Examples    []FrictionRef  `json:"examples"`
}

// FrictionReview is one on-demand snapshot; a zero sample means no sessions.
type FrictionReview struct {
	ReviewedAt string           `json:"reviewedAt"`
	Sampled    int              `json:"sampled"`
	Buckets    []FrictionBucket `json:"buckets"`
}

// FrictionExcerpt returns only allowlisted fields. When Available is false,
// there is no verified report revision or entry and all other fields are empty.
type FrictionExcerpt struct {
	Available    bool           `json:"available"`
	SessionID    string         `json:"sessionId,omitempty"`
	ReportedAt   string         `json:"reportedAt,omitempty"`
	Signal       FrictionSignal `json:"signal,omitempty"`
	Count        int            `json:"count,omitempty"`
	Detail       string         `json:"detail,omitempty"`
	Tool         string         `json:"tool,omitempty"`
	FinishReason string         `json:"finishReason,omitempty"`
}

type frictionParseIssue struct {
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
	Count  int    `json:"count"`
}

type frictionTruncatedCall struct {
	Tool         string `json:"tool"`
	FinishReason string `json:"finish_reason"`
	Count        int    `json:"count"`
}

// frictionReport is one verified report body: the identity fields checked on
// read plus the raw signal sections, decoded separately so one malformed
// section never zeroes out the other.
type frictionReport struct {
	sessionID        string
	revision         string
	endedAt          time.Time
	parseUsable      bool
	parseEntries     []frictionParseIssue
	truncatedUsable  bool
	truncatedEntries []frictionTruncatedCall
}

// sameRoot compares two project roots without letting a trailing separator or
// a dot segment make two spellings of one path disagree.
func sameRoot(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// ReviewFriction samples the project and counts only usable report evidence;
// a failed history read returns an error instead of a zero sample.
func ReviewFriction(ctx context.Context, database *db.DB, home, root string, now time.Time) (FrictionReview, error) {
	review := FrictionReview{
		ReviewedAt: now.UTC().Format(time.RFC3339),
		Buckets: []FrictionBucket{
			{Signal: FrictionParseFailure, Examples: []FrictionRef{}},
			{Signal: FrictionOutputLimit, Examples: []FrictionRef{}},
		},
	}
	if database == nil {
		return review, nil
	}
	entries, _, err := database.ListSessions(ctx, root, "", FrictionSampleLimit)
	if err != nil {
		return FrictionReview{}, err
	}
	if len(entries) > FrictionSampleLimit {
		entries = entries[:FrictionSampleLimit]
	}
	review.Sampled = len(entries)

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return FrictionReview{}, err
		}
		stored, err := database.GetSession(entry.SessionID)
		if err != nil {
			// A confirmed missing row contributes no evidence; a storage read
			// failure is not a plausible zero sample, so it fails the review.
			if sessionLookupMiss(err) {
				continue
			}
			return FrictionReview{}, err
		}
		projectRoot, err := database.ProjectRoot(stored.ProjectID)
		if err != nil {
			if errors.Is(err, db.ErrProjectNotFound) {
				continue
			}
			return FrictionReview{}, err
		}
		if !sameRoot(projectRoot, root) {
			continue
		}
		report, err := loadVerifiedReport(home, root, stored, entry.SessionID)
		if err != nil {
			// Unusable, missing, ambiguous or unreadable copies lower coverage,
			// never counts; only a history read fails the review.
			continue
		}
		contributeBucket(&review.Buckets[0], report, FrictionParseFailure)
		contributeBucket(&review.Buckets[1], report, FrictionOutputLimit)
	}

	for i := range review.Buckets {
		// A signal is recurring only when at least two distinct sampled
		// sessions have usable evidence with a positive count.
		if review.Buckets[i].Affected < 2 {
			review.Buckets[i].Examples = []FrictionRef{}
		}
	}
	return review, nil
}

// contributeBucket folds one verified report into a bucket: coverage counts
// every usable section, including a valid empty one, while counts and examples
// come only from positive qualifying entries. Examples are appended in sample
// order and capped at frictionExampleLimit distinct sessions.
func contributeBucket(bucket *FrictionBucket, report frictionReport, signal FrictionSignal) {
	sum, firstIndex, hasPositive, usable := qualifyingSum(report, signal)
	if !usable {
		return
	}
	bucket.Covered++
	if !hasPositive {
		return
	}
	bucket.Affected++
	bucket.Occurrences += sum
	if len(bucket.Examples) < frictionExampleLimit && firstIndex >= 0 {
		bucket.Examples = append(bucket.Examples, FrictionRef{
			SessionID: reportSessionID(report),
			Revision:  report.revision,
			Signal:    signal,
			Index:     firstIndex,
		})
	}
}

// reportSessionID is a helper kept beside the bucket accumulation; the
// verified report stores its session identity separately from the body.
func reportSessionID(report frictionReport) string {
	return report.sessionID
}

// qualifyingSum returns the sum of positive qualifying entries, the index of
// the first qualifying entry, whether any qualified, and whether the section
// is usable evidence at all (a valid empty section is usable with sum 0).
func qualifyingSum(report frictionReport, signal FrictionSignal) (sum int64, firstIndex int, hasPositive bool, usable bool) {
	switch signal {
	case FrictionParseFailure:
		if !report.parseUsable {
			return 0, -1, false, false
		}
		firstIndex = -1
		for i, entry := range report.parseEntries {
			if entry.Kind != parseFailureKind || entry.Count <= 0 {
				continue
			}
			sum += int64(entry.Count)
			if firstIndex < 0 {
				firstIndex = i
			}
		}
		return sum, firstIndex, firstIndex >= 0, true
	case FrictionOutputLimit:
		if !report.truncatedUsable {
			return 0, -1, false, false
		}
		firstIndex = -1
		for i, entry := range report.truncatedEntries {
			if !isLengthFinish(entry.FinishReason) || entry.Count <= 0 {
				continue
			}
			sum += int64(entry.Count)
			if firstIndex < 0 {
				firstIndex = i
			}
		}
		return sum, firstIndex, firstIndex >= 0, true
	}
	return 0, -1, false, false
}

// ReadFrictionExcerpt rechecks project membership, report identity, revision
// and entry. A confirmed miss yields unavailable; transient I/O returns error.
func ReadFrictionExcerpt(ctx context.Context, database *db.DB, home, root string, ref FrictionRef) (FrictionExcerpt, error) {
	if database == nil {
		return FrictionExcerpt{}, nil
	}
	if ref.SessionID == "" || ref.Revision == "" || ref.Index < 0 {
		return FrictionExcerpt{}, nil
	}
	if ref.Signal != FrictionParseFailure && ref.Signal != FrictionOutputLimit {
		return FrictionExcerpt{}, nil
	}
	if err := ctx.Err(); err != nil {
		return FrictionExcerpt{}, err
	}
	stored, err := database.GetSession(ref.SessionID)
	if err != nil {
		if sessionLookupMiss(err) {
			return FrictionExcerpt{}, nil
		}
		return FrictionExcerpt{}, err
	}
	projectRoot, err := database.ProjectRoot(stored.ProjectID)
	if err != nil {
		if errors.Is(err, db.ErrProjectNotFound) {
			return FrictionExcerpt{}, nil
		}
		return FrictionExcerpt{}, err
	}
	if !sameRoot(projectRoot, root) {
		return FrictionExcerpt{}, nil
	}
	report, err := loadVerifiedReport(home, root, stored, ref.SessionID)
	if err != nil {
		if errors.Is(err, errReportUnusable) || errors.Is(err, errReportAmbiguous) || errors.Is(err, os.ErrNotExist) {
			return FrictionExcerpt{}, nil
		}
		return FrictionExcerpt{}, err
	}
	// The revision binds the client's selector to the exact bytes read now; a
	// replaced or rewritten report is a miss, never a substitute excerpt.
	if report.revision != ref.Revision {
		return FrictionExcerpt{}, nil
	}

	excerpt := FrictionExcerpt{
		Available: true,
		SessionID: ref.SessionID,
		Signal:    ref.Signal,
	}
	if !report.endedAt.IsZero() {
		excerpt.ReportedAt = report.endedAt.UTC().Format(time.RFC3339)
	}
	switch ref.Signal {
	case FrictionParseFailure:
		if !report.parseUsable || ref.Index >= len(report.parseEntries) {
			return FrictionExcerpt{}, nil
		}
		entry := report.parseEntries[ref.Index]
		if entry.Kind != parseFailureKind || entry.Count <= 0 {
			return FrictionExcerpt{}, nil
		}
		excerpt.Count = entry.Count
		// A fixed diagnostic label: the saved detail and sample are omitted.
		excerpt.Detail = frictionParseDetailLabel
	case FrictionOutputLimit:
		if !report.truncatedUsable || ref.Index >= len(report.truncatedEntries) {
			return FrictionExcerpt{}, nil
		}
		entry := report.truncatedEntries[ref.Index]
		if !isLengthFinish(entry.FinishReason) || entry.Count <= 0 {
			return FrictionExcerpt{}, nil
		}
		excerpt.Count = entry.Count
		excerpt.Tool = identifierOrUnknown(entry.Tool)
		excerpt.FinishReason = entry.FinishReason
	}
	return excerpt, nil
}

// sessionLookupMiss reports whether a session lookup confirmed the row is
// gone rather than failing to read storage.
func sessionLookupMiss(err error) bool {
	return strings.HasPrefix(err.Error(), "session not found:")
}

// identifierOrUnknown keeps an identifier-shaped tool name and replaces
// anything else (empty, long, whitespace or punctuation-heavy) with "unknown".
func identifierOrUnknown(name string) string {
	if name == "" || len(name) > 64 {
		return "unknown"
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == '.' || r == ':':
		default:
			return "unknown"
		}
	}
	return name
}

// reportCandidatePaths lists the locations a session's saved report may live
// in: the recorded writer location first (its active worktree root, when
// rebound), then the project root. The writer names the directory from its
// working directory's folder slug and the file from the session id.
func reportCandidatePaths(home, root string, stored db.Session, sessionID string) []string {
	rootPath := filepath.Join(Dir(home, ProjectSlug(root)), SessionSlug(sessionID)+".json")
	if stored.ActiveRoot == "" || sameRoot(stored.ActiveRoot, root) {
		return []string{rootPath}
	}
	activePath := filepath.Join(Dir(home, ProjectSlug(stored.ActiveRoot)), SessionSlug(sessionID)+".json")
	if activePath == rootPath {
		return []string{rootPath}
	}
	return []string{activePath, rootPath}
}

// loadVerifiedReport reads the session's candidate report copies and returns
// the one usable body. A copy qualifies only when it is a regular file inside
// the report tree, within the byte cap, supported schema, extraction ran, and
// its full session id, stored project root and start time match. Two
// qualifying copies at different locations are ambiguous and omitted.
func loadVerifiedReport(home, root string, stored db.Session, sessionID string) (frictionReport, error) {
	var verified []frictionReport
	for _, path := range reportCandidatePaths(home, root, stored, sessionID) {
		data, err := readBoundedReport(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, errReportUnusable) {
				continue
			}
			return frictionReport{}, err
		}
		report, ok := verifyReport(data, root, sessionID, stored.StartedAt)
		if !ok {
			continue
		}
		verified = append(verified, report)
	}
	if len(verified) == 0 {
		return frictionReport{}, os.ErrNotExist
	}
	if len(verified) > 1 {
		return frictionReport{}, errReportAmbiguous
	}
	return verified[0], nil
}

// readBoundedReport reads at most frictionReportBytes+1 from a regular file
// that is not a symlink, so an over-cap or linked report can never be used.
func readBoundedReport(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, os.ErrNotExist
		}
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errReportUnusable
	}
	if info.Size() > frictionReportBytes {
		return nil, errReportUnusable
	}
	dirInfo, err := os.Lstat(filepath.Dir(path))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, os.ErrNotExist
		}
		return nil, err
	}
	if !dirInfo.IsDir() || dirInfo.Mode()&os.ModeSymlink != 0 {
		return nil, errReportUnusable
	}
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, os.ErrNotExist
		}
		return nil, err
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !finfo.Mode().IsRegular() || !os.SameFile(info, finfo) {
		return nil, errReportUnusable
	}
	data, err := io.ReadAll(io.LimitReader(f, frictionReportBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > frictionReportBytes {
		return nil, errReportUnusable
	}
	return data, nil
}

// verifyReport checks a report body against the stored session it claims to
// describe. It decodes the top-level identity fields and keeps each signal
// section raw so one malformed section cannot invalidate the other.
func verifyReport(data []byte, root, sessionID string, storedStart time.Time) (frictionReport, bool) {
	if len(data) > frictionReportBytes {
		return frictionReport{}, false
	}
	var top struct {
		SchemaVersion int `json:"schema_version"`
		Session       struct {
			ID          string    `json:"id"`
			ProjectRoot string    `json:"project_root"`
			StartedAt   time.Time `json:"started_at"`
			EndedAt     time.Time `json:"ended_at"`
		} `json:"session"`
		Coverage struct {
			ExtractionPass bool `json:"extraction_pass"`
		} `json:"coverage"`
		ParseIssues    json.RawMessage `json:"parse_issues"`
		TruncatedCalls json.RawMessage `json:"truncated_calls"`
	}
	if err := json.Unmarshal(data, &top); err != nil {
		return frictionReport{}, false
	}
	if top.SchemaVersion != SchemaVersion {
		return frictionReport{}, false
	}
	if !top.Coverage.ExtractionPass {
		return frictionReport{}, false
	}
	if top.Session.ID == "" || top.Session.ID != sessionID {
		return frictionReport{}, false
	}
	if !sameRoot(top.Session.ProjectRoot, root) {
		return frictionReport{}, false
	}
	if !sameStart(top.Session.StartedAt, storedStart) {
		return frictionReport{}, false
	}
	sum := sha256.Sum256(data)
	report := frictionReport{
		sessionID: sessionID,
		revision:  hex.EncodeToString(sum[:]),
		endedAt:   top.Session.EndedAt,
	}
	report.parseEntries, report.parseUsable = decodeParseSection(top.ParseIssues)
	report.truncatedEntries, report.truncatedUsable = decodeTruncatedSection(top.TruncatedCalls)
	return report, true
}

// sameStart compares report and stored start times at the stored row's
// precision: the database stores RFC3339 seconds.
func sameStart(report, stored time.Time) bool {
	if report.IsZero() || stored.IsZero() {
		return false
	}
	return report.UTC().Truncate(time.Second).Equal(stored.UTC().Truncate(time.Second))
}

// decodeParseSection decodes a parse_issues array. Absent, null or malformed
// data is not usable evidence; a valid [] is usable with no entries.
func decodeParseSection(raw json.RawMessage) ([]frictionParseIssue, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, false
	}
	var entries []frictionParseIssue
	if err := json.Unmarshal(trimmed, &entries); err != nil {
		return nil, false
	}
	if entries == nil {
		return []frictionParseIssue{}, true
	}
	return entries, true
}

// decodeTruncatedSection decodes a truncated_calls array with the same rules.
func decodeTruncatedSection(raw json.RawMessage) ([]frictionTruncatedCall, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, false
	}
	var entries []frictionTruncatedCall
	if err := json.Unmarshal(trimmed, &entries); err != nil {
		return nil, false
	}
	if entries == nil {
		return []frictionTruncatedCall{}, true
	}
	return entries, true
}
