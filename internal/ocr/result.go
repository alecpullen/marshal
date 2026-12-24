// Package ocr runs an isolated Open Code Review (OCR) range review and decodes
// its bounded, machine-readable evidence. Process and JSON details live here;
// no daemon wiring or user configuration lives in this package.
//
// The contract is pinned to alibaba/open-code-review revision
// 9cb5ae13aa2a842e0f03e5638e5ac2f00df56931 (ocr.run-manifest/v1). See
// docs/factory-ocr/compatibility.md for the exact fields, flags and rule
// isolation proof.
package ocr

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"marshal/internal/redact"
)

const (
	// ManifestSchemaV1 is the only run manifest version this package accepts.
	ManifestSchemaV1 = "ocr.run-manifest/v1"

	// Manifest bounds from the Factory OCR design (D3).
	MaxStdoutBytes     = 8 << 20 // 8 MiB
	MaxStderrBytes     = 64 << 10
	MaxBackgroundBytes = 32 << 10

	// EngineBackgroundBytes is the most background text one run is given. The
	// engine aborts above 8,000 characters, and bytes are never fewer than
	// characters. It is apart from MaxBackgroundBytes, which bounds a request
	// and is part of every frozen profile digest, so that one must not change.
	EngineBackgroundBytes = 8000
	MaxEvidenceBytes      = 64 << 10
	MaxFindings           = 40
)

const (
	// maxSampleItems bounds each coverage sample list. It matches the 40
	// unread paths the assisted reviewer prompt can list (C5).
	maxSampleItems     = 40
	maxSampleTextBytes = 256
	maxCategoryBytes   = 128
	maxPathBytes       = 4096
	maxFindingIDBytes  = 64
	// maxEngineVersionBytes and maxProviderBytes match the configured-profile
	// bounds (validateProfileFields, validProviderName) and the bridge's
	// factoryOCRMaxVersionBytes / factoryOCRMaxProviderBytes, so a valid host
	// result is never clipped past a bound the bridge accepts.
	maxEngineVersionBytes = 128
	maxProviderBytes      = 64
)

// Code is a typed failure/reason code. Errors returned by this package carry
// only a Code, never raw subprocess output or credentials.
type Code string

const (
	CodeNone Code = ""

	CodeInvalidRequest       Code = "invalid_request"
	CodeInvalidOutput        Code = "invalid_output"
	CodeMissingManifest      Code = "missing_manifest"
	CodeUnsupportedVersion   Code = "unsupported_version"
	CodeIdentityMismatch     Code = "identity_mismatch"
	CodeInconsistentOutput   Code = "inconsistent_output"
	CodeUnsafePath           Code = "unsafe_path"
	CodeBinaryUntrusted      Code = "binary_untrusted"
	CodeRuleUntrusted        Code = "rule_untrusted"
	CodeUnsupportedIsolation Code = "unsupported_isolation"
	CodeDirtyCheckout        Code = "dirty_checkout"
	CodeWrongHead            Code = "wrong_head"
	CodeBusy                 Code = "busy"
	CodeOutputLimit          Code = "output_limit"
	CodeExitFailure          Code = "exit_failure"
	CodeUnsupportedPlatform  Code = "unsupported_platform"
	CodeSetupFailed          Code = "setup_failed"

	// Manifest failure classes (per-item and run-level).
	CodeProvider      Code = "provider"
	CodeTimeout       Code = "timeout"
	CodeCancelled     Code = "cancelled"
	CodeConfiguration Code = "configuration"
	CodeInput         Code = "input"
	CodeBudget        Code = "budget"
	CodeInternal      Code = "internal"
	CodePanic         Code = "panic"
	CodeUnknown       Code = "unknown"
)

// Error is the only error type this package returns. It carries a typed code
// and no untrusted detail, so callers can switch on it without leaking logs or
// secrets.
type Error struct {
	Code Code
}

func (e *Error) Error() string { return "ocr: " + string(e.Code) }

// CodeOf extracts the typed code from err, returning CodeNone when err is nil
// or not an *Error.
func CodeOf(err error) Code {
	if err == nil {
		return CodeNone
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return CodeNone
}

func errorResult(code Code) (Result, error) {
	return Result{State: StateUnavailable, ReasonCode: code}, &Error{Code: code}
}

func errorWith(c Code) error { return &Error{Code: c} }

// State is the terminal outcome of an OCR run. Unavailable is produced locally
// when no trustworthy result exists (missing manifest, timeout, overflow,
// cancellation, unsupported isolation), never parsed from a manifest.
type State string

const (
	StateComplete    State = "complete"
	StatePartial     State = "partial"
	StateSkipped     State = "skipped"
	StateFailed      State = "failed"
	StateUnavailable State = "unavailable"
)

// Severity is the finding severity from OCR. Unknown is explicit: an absent or
// unrecognised severity is never silently dropped or remapped.
type Severity string

const (
	SeverityCritical Severity = "critical"
	SeverityHigh     Severity = "high"
	SeverityMedium   Severity = "medium"
	SeverityLow      Severity = "low"
	SeverityUnknown  Severity = "unknown"
)

// Profile is the resolved, trusted OCR profile for a run. SecretRef carries
// the effective API key value already resolved from the user-global profile's
// secret reference for this run; credential-store resolution is the caller's
// job (outside this package) and happens before Request is built. The value is
// never placed in argv, environment or logs; it is written only into the
// private 0600 generated provider config (or an explicit no-key placeholder for
// locally hosted endpoints when empty).
type Profile struct {
	BinaryPath   string
	BinarySHA256 string
	Version      string
	Provider     string
	Model        string
	Endpoint     string
	SecretRef    string
	RulePath     string
	RuleSHA256   string
	Limits       Limits
}

// Request is the trusted input to one OCR range review.
type Request struct {
	Root       string
	Base       string
	Head       string
	MergeBase  string
	Background string
	Profile    Profile
	// History, when non-nil, retains this run's OCR session in private agent
	// state and restores the previous compatible session so the two can be
	// compared with `ocr session compare --json` (factory OCR D6). Scope is
	// the trusted scope the history is keyed under; an incomplete scope
	// retains and compares nothing.
	History *History
	Scope   HistoryScope
}

// Usage records the actual token usage reported by OCR.
type Usage struct {
	InputTokens      int64
	OutputTokens     int64
	TotalTokens      int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	BudgetExceeded   bool
}

// FailedItem is a bounded sample of one failed coverage item.
type FailedItem struct {
	Path           string
	Classification string
	Reason         string
}

// Coverage records coverage counts and bounded path samples. Excluded paths are
// kept separate from the selected denominator and never imply failure.
type Coverage struct {
	Selected       int
	Completed      int
	Reused         int
	Failed         int
	Waived         int
	Excluded       int
	CompletedPaths []string
	FailedItems    []FailedItem
	ExcludedPaths  []string
}

// Finding is one bounded, sanitized OCR finding. ID is deterministic from the
// run ID and the finding's 1-based ordinal in the OCR comment list.
type Finding struct {
	ID          string
	Severity    Severity
	Category    string
	Path        string
	StartLine   int
	EndLine     int
	Explanation string
}

// Result is the decoded, bounded evidence of one OCR range review.
type Result struct {
	State         State
	ReasonCode    Code
	RunID         string
	EngineVersion string
	Provider      string
	Model         string
	SessionID     string
	Coverage      Coverage
	ElapsedMS     int64
	Usage         Usage
	Findings      []Finding
	Truncated     bool
	// Comparison is the bounded comparison of this session with the previous
	// compatible retained session (factory OCR D6). It is nil when no
	// comparison was attempted.
	Comparison *Comparison
}

type rawEnvelope struct {
	Status    string       `json:"status"`
	LLM       *rawLLM      `json:"llm"`
	Summary   *rawSummary  `json:"summary"`
	Comments  []rawComment `json:"comments"`
	SessionID string       `json:"session_id"`
	Manifest  *rawManifest `json:"manifest"`
}

type rawLLM struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

type rawSummary struct {
	FilesReviewed    int64  `json:"files_reviewed"`
	Comments         int64  `json:"comments"`
	TotalTokens      int64  `json:"total_tokens"`
	InputTokens      int64  `json:"input_tokens"`
	OutputTokens     int64  `json:"output_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	Elapsed          string `json:"elapsed"`
	BudgetExceeded   bool   `json:"budget_exceeded"`
}

type rawComment struct {
	Path           string `json:"path"`
	Content        string `json:"content"`
	SuggestionCode string `json:"suggestion_code"`
	ExistingCode   string `json:"existing_code"`
	StartLine      int    `json:"start_line"`
	EndLine        int    `json:"end_line"`
	Thinking       string `json:"thinking"`
	Category       string `json:"category"`
	Severity       string `json:"severity"`
}

type rawManifest struct {
	SchemaVersion string `json:"schema_version"`
	RunID         string `json:"run_id"`
	Operation     string `json:"operation"`
	TerminalState string `json:"terminal_state"`
	Input         struct {
		Mode              string `json:"mode"`
		WorkspaceSnapshot bool   `json:"workspace_snapshot"`
		RequestedFrom     string `json:"requested_from"`
		RequestedHead     string `json:"requested_head"`
		ResolvedBase      string `json:"resolved_base"`
		ResolvedHead      string `json:"resolved_head"`
		ExactRange        string `json:"exact_range"`
	} `json:"input"`
	Execution struct {
		OCRVersion            string `json:"ocr_version"`
		Provider              string `json:"provider"`
		Model                 string `json:"model"`
		ConfiguredConcurrency int    `json:"configured_concurrency"`
		MaxToolRequestTimes   int    `json:"max_tool_request_times"`
		RuleConfigSHA256      string `json:"rule_config_sha256"`
		RuntimeConfigSHA256   string `json:"runtime_config_sha256"`
	} `json:"execution"`
	Coverage   rawCoverage `json:"coverage"`
	RunFailure *struct {
		Classification string `json:"classification"`
		Reason         string `json:"reason"`
	} `json:"run_failure"`
	ElapsedMS int64 `json:"elapsed_ms"`
}

type rawCoverage struct {
	Selected  []rawCoverageItem `json:"selected"`
	Completed []rawCoverageItem `json:"completed"`
	Reused    []rawCoverageItem `json:"reused"`
	Failed    []rawCoverageItem `json:"failed"`
	Waived    []rawCoverageItem `json:"waived"`
	Excluded  []rawExcludedItem `json:"excluded"`
}

type rawCoverageItem struct {
	ItemID         string `json:"item_id"`
	Path           string `json:"path"`
	OldPath        string `json:"old_path"`
	Fingerprint    string `json:"fingerprint"`
	Classification string `json:"classification"`
	Reason         string `json:"reason"`
}

type rawExcludedItem struct {
	ItemID        string `json:"item_id"`
	Path          string `json:"path"`
	OldPath       string `json:"old_path"`
	ExcludeReason string `json:"exclude_reason"`
}

// DecodeRange decodes the stdout of `ocr review --format json --audience agent`
// for one expected range review. It enforces the pinned coverage contract,
// identity, bounds and status consistency. Any error returns an unavailable
// result carrying a typed failure code.
func DecodeRange(raw []byte, expected Request, exitCode int) (Result, error) {
	if len(raw) > MaxStdoutBytes {
		return Result{State: StateUnavailable, ReasonCode: CodeOutputLimit, Truncated: true}, errorWith(CodeOutputLimit)
	}
	if expected.Base == "" || expected.Head == "" || expected.Profile.Model == "" {
		return errorResult(CodeInvalidRequest)
	}
	if !isCommitSHA(expected.Base) || !isCommitSHA(expected.Head) {
		return errorResult(CodeInvalidRequest)
	}
	if expected.MergeBase != "" && !isCommitSHA(expected.MergeBase) {
		return errorResult(CodeInvalidRequest)
	}

	var env rawEnvelope
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&env); err != nil {
		return errorResult(CodeInvalidOutput)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return errorResult(CodeInvalidOutput)
	}

	m := env.Manifest
	if m == nil {
		return errorResult(CodeMissingManifest)
	}
	if m.SchemaVersion != ManifestSchemaV1 {
		return errorResult(CodeUnsupportedVersion)
	}
	if m.RunID == "" {
		return errorResult(CodeInvalidOutput)
	}
	if m.Operation != "review" || m.Input.Mode != "range" || m.Input.WorkspaceSnapshot {
		return errorResult(CodeIdentityMismatch)
	}

	state, ok := parseTerminalState(m.TerminalState)
	if !ok {
		return errorResult(CodeInvalidOutput)
	}
	if env.Status != m.TerminalState {
		return errorResult(CodeInconsistentOutput)
	}

	if err := checkIdentity(m, env.LLM, expected); err != nil {
		return errorResult(CodeOf(err))
	}
	if m.ElapsedMS < 0 {
		return errorResult(CodeInvalidOutput)
	}

	secret := expected.Profile.SecretRef
	cov, err := validateCoverage(m, secret)
	if err != nil {
		return errorResult(errCode(err))
	}
	// Exit-code consistency must use the full failed list, never the bounded
	// evidence sample (which can hide a non-budget failure after the first 20).
	allFailedBudget := allFailedItemsBudget(m.Coverage.Failed)

	// Recompute the terminal state from coverage plus run_failure. Exit zero
	// alone proves nothing: a failed task, truncation or missing coverage can
	// never masquerade as complete.
	derived := deriveTerminalState(cov, m.RunFailure != nil)
	if derived != state {
		return errorResult(CodeInconsistentOutput)
	}
	if m.RunFailure != nil {
		if !validRunFailureClass(m.RunFailure.Classification) {
			return errorResult(CodeInvalidOutput)
		}
	}

	if err := checkSummary(env.Summary, len(env.Comments)); err != nil {
		return errorResult(errCode(err))
	}
	if err := checkExitCode(state, allFailedBudget, exitCode); err != nil {
		return errorResult(errCode(err))
	}

	runID := sanitizeWithSecret(m.RunID, secret, maxSampleTextBytes)
	res := Result{
		State:         state,
		RunID:         runID,
		EngineVersion: sanitizeWithSecret(m.Execution.OCRVersion, secret, maxEngineVersionBytes),
		Provider:      sanitizeWithSecret(m.Execution.Provider, secret, maxProviderBytes),
		Model:         sanitizeWithSecret(m.Execution.Model, secret, maxSampleTextBytes),
		SessionID:     sanitizeWithSecret(env.SessionID, secret, maxSampleTextBytes),
		Coverage:      cov,
		ElapsedMS:     m.ElapsedMS,
	}
	if m.RunFailure != nil {
		res.ReasonCode = Code(m.RunFailure.Classification)
	}
	if env.Summary != nil {
		res.Usage = Usage{
			InputTokens:      env.Summary.InputTokens,
			OutputTokens:     env.Summary.OutputTokens,
			TotalTokens:      env.Summary.TotalTokens,
			CacheReadTokens:  env.Summary.CacheReadTokens,
			CacheWriteTokens: env.Summary.CacheWriteTokens,
			BudgetExceeded:   env.Summary.BudgetExceeded,
		}
	}

	res = decodeFindings(res, runID, m, env.Comments, secret)
	return res, nil
}

func errCode(err error) Code {
	if c := CodeOf(err); c != CodeNone {
		return c
	}
	return CodeInvalidOutput
}

func parseTerminalState(s string) (State, bool) {
	switch State(s) {
	case StateComplete, StatePartial, StateSkipped, StateFailed:
		return State(s), true
	default:
		return "", false
	}
}

func checkIdentity(m *rawManifest, llm *rawLLM, expected Request) error {
	in := m.Input
	if in.ResolvedHead == "" || in.ResolvedBase == "" {
		return errorWith(CodeIdentityMismatch)
	}
	if !isCommitSHA(in.ResolvedHead) || !isCommitSHA(in.ResolvedBase) {
		return errorWith(CodeIdentityMismatch)
	}
	if in.ResolvedHead != expected.Head || in.ResolvedBase == expected.Head || in.ResolvedHead == expected.Base {
		return errorWith(CodeIdentityMismatch)
	}
	if expected.MergeBase != "" && in.ResolvedBase != expected.MergeBase {
		return errorWith(CodeIdentityMismatch)
	}
	if in.ExactRange != in.ResolvedBase+".."+in.ResolvedHead {
		return errorWith(CodeIdentityMismatch)
	}
	if in.RequestedFrom != "" && in.RequestedFrom != expected.Base {
		return errorWith(CodeIdentityMismatch)
	}
	if in.RequestedHead != "" && in.RequestedHead != expected.Head {
		return errorWith(CodeIdentityMismatch)
	}

	ex := m.Execution
	if ex.OCRVersion == "" || ex.Model == "" {
		return errorWith(CodeIdentityMismatch)
	}
	if ex.Model != expected.Profile.Model {
		return errorWith(CodeIdentityMismatch)
	}
	if expected.Profile.Version != "" && ex.OCRVersion != expected.Profile.Version {
		return errorWith(CodeIdentityMismatch)
	}
	if expected.Profile.Provider != "" && ex.Provider != expected.Profile.Provider {
		return errorWith(CodeIdentityMismatch)
	}
	if llm != nil {
		if llm.Model != expected.Profile.Model {
			return errorWith(CodeIdentityMismatch)
		}
		if expected.Profile.Provider != "" && llm.Provider != expected.Profile.Provider {
			return errorWith(CodeIdentityMismatch)
		}
	}
	return nil
}

func validateCoverage(m *rawManifest, secret string) (Coverage, error) {
	c := m.Coverage
	selected := make(map[string]string, len(c.Selected))
	for _, it := range c.Selected {
		if it.ItemID == "" {
			return Coverage{}, errorWith(CodeInvalidOutput)
		}
		if !validRelativePath(it.Path) || (it.OldPath != "" && !validRelativePath(it.OldPath)) {
			return Coverage{}, errorWith(CodeUnsafePath)
		}
		if _, dup := selected[it.ItemID]; dup {
			return Coverage{}, errorWith(CodeInvalidOutput)
		}
		selected[it.ItemID] = it.Path
	}

	terminal := 0
	seenTerminal := make(map[string]bool)
	checkTerminal := func(items []rawCoverageItem, kind string) error {
		for _, it := range items {
			terminal++
			if it.ItemID == "" {
				return errorWith(CodeInvalidOutput)
			}
			if !validRelativePath(it.Path) || (it.OldPath != "" && !validRelativePath(it.OldPath)) {
				return errorWith(CodeUnsafePath)
			}
			path, ok := selected[it.ItemID]
			if !ok || seenTerminal[it.ItemID] || path != it.Path {
				return errorWith(CodeInconsistentOutput)
			}
			seenTerminal[it.ItemID] = true
			switch kind {
			case "failed":
				if !validItemFailureClass(it.Classification) {
					return errorWith(CodeInvalidOutput)
				}
			case "waived":
				if strings.TrimSpace(it.Reason) == "" {
					return errorWith(CodeInvalidOutput)
				}
			}
		}
		return nil
	}
	if err := checkTerminal(c.Completed, "completed"); err != nil {
		return Coverage{}, err
	}
	if err := checkTerminal(c.Reused, "reused"); err != nil {
		return Coverage{}, err
	}
	if err := checkTerminal(c.Failed, "failed"); err != nil {
		return Coverage{}, err
	}
	if err := checkTerminal(c.Waived, "waived"); err != nil {
		return Coverage{}, err
	}
	if terminal != len(c.Selected) {
		return Coverage{}, errorWith(CodeInvalidOutput)
	}

	for _, it := range c.Excluded {
		if it.ItemID == "" || it.ExcludeReason == "" {
			return Coverage{}, errorWith(CodeInvalidOutput)
		}
		if !validRelativePath(it.Path) || (it.OldPath != "" && !validRelativePath(it.OldPath)) {
			return Coverage{}, errorWith(CodeUnsafePath)
		}
		if _, isSelected := selected[it.ItemID]; isSelected {
			return Coverage{}, errorWith(CodeInconsistentOutput)
		}
	}

	out := Coverage{
		Selected:  len(c.Selected),
		Completed: len(c.Completed),
		Reused:    len(c.Reused),
		Failed:    len(c.Failed),
		Waived:    len(c.Waived),
		Excluded:  len(c.Excluded),
	}
	// Coverage samples are bounded independently of the counts; decodeFindings
	// marks Result.Truncated when any sample list was clipped.
	for _, it := range c.Completed {
		if len(out.CompletedPaths) >= maxSampleItems {
			break
		}
		out.CompletedPaths = append(out.CompletedPaths, it.Path)
	}
	for _, it := range c.Failed {
		if len(out.FailedItems) >= maxSampleItems {
			break
		}
		out.FailedItems = append(out.FailedItems, FailedItem{
			Path:           it.Path,
			Classification: it.Classification,
			Reason:         sanitizeWithSecret(it.Reason, secret, maxSampleTextBytes),
		})
	}
	for _, it := range c.Excluded {
		if len(out.ExcludedPaths) >= maxSampleItems {
			break
		}
		out.ExcludedPaths = append(out.ExcludedPaths, it.Path)
	}
	return out, nil
}

func sampleTruncated(c rawCoverage) bool {
	return len(c.Completed) > maxSampleItems || len(c.Failed) > maxSampleItems || len(c.Excluded) > maxSampleItems
}

func deriveTerminalState(cov Coverage, hasRunFailure bool) State {
	if hasRunFailure {
		return StateFailed
	}
	if cov.Selected == 0 {
		return StateSkipped
	}
	switch {
	case cov.Failed == 0:
		return StateComplete
	case cov.Failed == cov.Selected:
		return StateFailed
	default:
		return StatePartial
	}
}

func checkSummary(s *rawSummary, comments int) error {
	if s == nil {
		return nil
	}
	if s.FilesReviewed < 0 || s.Comments < 0 || s.TotalTokens < 0 || s.InputTokens < 0 || s.OutputTokens < 0 ||
		s.CacheReadTokens < 0 || s.CacheWriteTokens < 0 {
		return errorWith(CodeInvalidOutput)
	}
	if s.Comments != int64(comments) {
		return errorWith(CodeInvalidOutput)
	}
	return nil
}

// allFailedItemsBudget reports whether every failed coverage item was caused
// by a budget limit, evaluated over the full failed list rather than the
// bounded FailedItems sample.
func allFailedItemsBudget(items []rawCoverageItem) bool {
	for _, it := range items {
		if it.Classification != string(CodeBudget) {
			return false
		}
	}
	return true
}

func checkExitCode(state State, allFailedBudget bool, exitCode int) error {
	want := 0
	switch state {
	case StateFailed:
		want = 1
	case StatePartial:
		if !allFailedBudget {
			want = 1
		}
	}
	if exitCode != want {
		return errorWith(CodeInconsistentOutput)
	}
	return nil
}

func decodeFindings(res Result, runID string, m *rawManifest, comments []rawComment, secret string) Result {
	selected := make(map[string]bool, len(m.Coverage.Selected))
	for _, it := range m.Coverage.Selected {
		selected[it.Path] = true
	}
	evidenceUsed := 0
	for i, c := range comments {
		if !validRelativePath(c.Path) || !selected[c.Path] {
			continue // malformed or mismatched identity: discard
		}
		if c.StartLine < 0 || c.EndLine < 0 {
			continue
		}
		if c.StartLine == 0 && c.EndLine > 0 {
			continue
		}
		if c.EndLine > 0 && c.StartLine > c.EndLine {
			continue
		}
		start, end := c.StartLine, c.EndLine
		if start > 0 && end == 0 {
			end = start
		}

		if len(res.Findings) >= MaxFindings {
			res.Truncated = true
			break
		}
		remaining := MaxEvidenceBytes - evidenceUsed
		if remaining <= 0 {
			res.Truncated = true
			break
		}
		full, truncatedBySize := sanitizeWithSecretBound(c.Content, secret, MaxEvidenceBytes)
		explanation := full
		if len(explanation) > remaining {
			explanation = truncateUTF8(explanation, remaining)
			res.Truncated = true
		}
		if truncatedBySize {
			res.Truncated = true
		}
		evidenceUsed += len(explanation)

		// An evidence id is at most 64 bytes so the bridge never has to clip
		// it (which would collide two findings or falsely look truncated).
		// The index suffix keeps distinct findings distinct after the prefix
		// is trimmed on a rune boundary.
		suffix := fmt.Sprintf(":%d", i+1)
		id := truncateUTF8(runID, maxFindingIDBytes-len(suffix)) + suffix
		res.Findings = append(res.Findings, Finding{
			ID:          id,
			Severity:    parseSeverity(c.Severity),
			Category:    sanitizeWithSecret(c.Category, secret, maxCategoryBytes),
			Path:        c.Path,
			StartLine:   start,
			EndLine:     end,
			Explanation: explanation,
		})
	}
	if sampleTruncated(m.Coverage) {
		res.Truncated = true
	}
	return res
}

func parseSeverity(s string) Severity {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case string(SeverityCritical):
		return SeverityCritical
	case string(SeverityHigh):
		return SeverityHigh
	case string(SeverityMedium):
		return SeverityMedium
	case string(SeverityLow):
		return SeverityLow
	default:
		return SeverityUnknown
	}
}

func validItemFailureClass(c string) bool {
	switch Code(c) {
	case CodeProvider, CodeTimeout, CodeCancelled, CodeConfiguration, CodeInput, CodeBudget, CodePanic, CodeUnknown:
		return true
	default:
		return false
	}
}

func validRunFailureClass(c string) bool {
	switch Code(c) {
	case CodeInput, CodeConfiguration, CodeTimeout, CodeCancelled, CodeBudget, CodeInternal, CodeUnknown:
		return true
	default:
		return false
	}
}

func isCommitSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// validRelativePath reports whether p is a safe, slash-separated, repository-
// relative path: no absolute path, no volume name, no traversal, no control
// characters and no backslash ambiguity, and at most maxPathBytes.
func validRelativePath(p string) bool {
	if p == "" || len(p) > maxPathBytes || !utf8.ValidString(p) {
		return false
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) || strings.Contains(p, `\`) {
		return false
	}
	if len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z')) {
		return false
	}
	if p == "." || strings.HasPrefix(p, "./") || strings.HasSuffix(p, "/") {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// sanitizeBound masks secrets, strips terminal control characters and bounds
// the result to maxBytes without splitting a UTF-8 rune.
func sanitizeBound(s string, maxBytes int) string {
	out, _ := sanitizeWithSecretBound(s, "", maxBytes)
	return out
}

// sanitizeWithSecret first masks an explicit secret value (which may not match
// the heuristic patterns of redact.Secrets), then applies sanitizeBound. It
// reports whether the bound clipped the text.
func sanitizeWithSecret(s, secret string, maxBytes int) string {
	out, _ := sanitizeWithSecretBound(s, secret, maxBytes)
	return out
}

func sanitizeWithSecretBound(s, secret string, maxBytes int) (string, bool) {
	if maxBytes <= 0 {
		return "", len(s) > 0
	}
	if secret != "" {
		s = strings.ReplaceAll(s, secret, redact.MaskToken)
	}
	s = redact.Secrets(s)
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == utf8.RuneError {
			continue
		}
		if r == '\n' || r == '\t' {
			b.WriteRune(' ')
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == 0x2028 || r == 0x2029 {
			continue
		}
		b.WriteRune(r)
	}
	out := b.String()
	if len(out) <= maxBytes {
		return out, false
	}
	return truncateUTF8(out, maxBytes), true
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
