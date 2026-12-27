package bridge

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"unicode"
)

// factoryCITestPair names one Go test failure inside a package: the package
// import path the Go test summary named, and the Test function (or subtest)
// that failed in it. Both are bounded identifiers extracted from the retained
// check log; nothing else from the log survives classification (spec D1).
type factoryCITestPair struct {
	Package string `json:"package"`
	Test    string `json:"test"`
}

// factoryCIFailure is one qualifying failed check: its exact approved key, the
// forge's run ID, and the parsed package/test pairs its log carries. The
// controller checks approval, pull request and round state separately.
type factoryCIFailure struct {
	Key   FactoryCheckKey
	RunID string
	Pairs []factoryCITestPair
	// Truncated says that the log carried more pairs than this bounded result
	// keeps, so a prompt rendering the pairs can mark the cut.
	Truncated bool
}

const (
	// factoryCIRepairMaxLogBytes bounds how much retained log a classifier pass
	// reads. CheckLog already returns a 256 KiB tail; anything larger than this
	// cannot be trusted to be complete and falls back.
	factoryCIRepairMaxLogBytes = 512 << 10
	// factoryCIRepairMaxLines bounds the line scan.
	factoryCIRepairMaxLines = 20000
	// factoryCIRepairMaxLine bounds one scanned line. A longer structural line
	// (a test failure, footer, package boundary or annotation) is a log the
	// classifier cannot trust and falls back; a longer non-structural test-body or
	// command line is skipped after it is checked for an unsupported failure
	// class.
	factoryCIRepairMaxLine = 4096
	// factoryCIRepairMaxPairsPerCheck bounds the pairs kept for one check.
	factoryCIRepairMaxPairsPerCheck = 8
	// factoryCIRepairMaxChecks bounds the failed checks a direct repair names.
	factoryCIRepairMaxChecks = 8
	// factoryCIRepairMaxPackage, factoryCIRepairMaxTestName and
	// factoryCIRepairMaxCheckName bound the identifiers the payload may hold.
	factoryCIRepairMaxPackage   = 160
	factoryCIRepairMaxTestName  = 160
	factoryCIRepairMaxCheckName = 160
	factoryCIRepairMaxRunID     = 128
	factoryCIRepairMaxHead      = 128
	factoryCIRepairMaxURLLength = 512
	// factoryCIRepairMaxSegments bounds how deep a subtest name may nest.
	factoryCIRepairMaxSegments = 8
)

// factoryDirectCIFailures classifies the retained CI evidence for head (design
// D1). It returns the qualifying failed checks, in a stable order, and true only
// when every required check is present and terminal, every non-success row is a
// supported failed check_run, and every failed check's retained log carries a
// complete, unambiguous Go test failure block. Any uncertainty answers false so
// the caller keeps the existing reviewer path.
func factoryDirectCIFailures(ci FactoryCI, expected []FactoryCheckKey, head string) ([]factoryCIFailure, bool) {
	if head == "" || len(head) > factoryCIRepairMaxHead || strings.ContainsAny(head, " \t\r\n") || !ci.Complete || ci.HeadSHA == "" || ci.HeadSHA != head || len(expected) == 0 {
		return nil, false
	}
	required := make(map[FactoryCheckKey]bool, len(expected))
	for _, k := range expected {
		if required[k] {
			// A duplicate expected key makes which row answers for it ambiguous.
			return nil, false
		}
		required[k] = true
	}
	// The existing evaluator owns the overall state, but its failed state can
	// outrank waiting, so the required rows are checked terminal separately below.
	if state, _ := EvaluateFactoryCI(ci, expected, false); state != "failed" {
		return nil, false
	}
	seen := make(map[FactoryCheckKey]int, len(expected))
	var failed []FactoryCheck
	for _, c := range ci.Checks {
		isRequired := required[c.Key]
		if !isRequired {
			// An optional row that is anything but terminal success or neutral is
			// evidence the supported path does not explain.
			if c.SHA != head || c.Status != "completed" {
				return nil, false
			}
			switch c.Conclusion {
			case "success", "skipped", "neutral":
			default:
				return nil, false
			}
			continue
		}
		seen[c.Key]++
		if seen[c.Key] > 1 || c.SHA != head || c.Status != "completed" {
			return nil, false
		}
		switch c.Conclusion {
		case "success":
		case "failure":
			if c.Key.Kind != "check_run" || c.Key.AppID <= 0 || c.ID == "" {
				return nil, false
			}
			if c.Key.Name == "" || len(c.Key.Name) > factoryCIRepairMaxCheckName || len(c.ID) > factoryCIRepairMaxRunID {
				// Enforce the same bounds validateFactoryDirectCIRepair
				// rejects: an out-of-bounds check falls back to the reviewer
				// instead of wedging store.Update on every tick.
				return nil, false
			}
			failed = append(failed, c)
		default:
			// error, skipped, neutral, cancelled, timed_out, action_required,
			// stale, startup_failure and anything unknown stay on the existing path.
			return nil, false
		}
	}
	for _, k := range expected {
		if seen[k] != 1 {
			return nil, false
		}
	}
	if len(failed) == 0 || len(failed) > factoryCIRepairMaxChecks {
		return nil, false
	}
	out := make([]factoryCIFailure, 0, len(failed))
	for _, c := range failed {
		pairs, truncated, ok := factoryParseGoTestLog(c.LogTail)
		if !ok || len(pairs) == 0 {
			return nil, false
		}
		out = append(out, factoryCIFailure{Key: c.Key, RunID: c.ID, Pairs: pairs, Truncated: truncated})
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Key.Kind != out[b].Key.Kind {
			return out[a].Key.Kind < out[b].Key.Kind
		}
		if out[a].Key.Name != out[b].Key.Name {
			return out[a].Key.Name < out[b].Key.Name
		}
		return out[a].Key.AppID < out[b].Key.AppID
	})
	return out, true
}

// factoryParseGoTestLog reads one retained Go test log tail and answers the
// package/test pairs of its completed failure blocks. It answers false when the
// block is missing, truncated, ambiguous, or belongs to any failure class other
// than a named Go test failure (spec D1).
func factoryParseGoTestLog(log string) ([]factoryCITestPair, bool, bool) {
	if strings.TrimSpace(log) == "" || len(log) > factoryCIRepairMaxLogBytes {
		return nil, false, false
	}
	lines := strings.Split(log, "\n")
	if len(lines) > factoryCIRepairMaxLines {
		return nil, false, false
	}
	var (
		pairs        []factoryCITestPair
		pending      []string
		truncated    bool
		inGoEnvGroup bool
	)
	for _, raw := range lines {
		line := factorySanitizeGoLogLine(raw)
		if line == "" {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "##[group]") {
			// actions/setup-go prints the whole `go env` output inside a
			// group, including GOPROXY='https://proxy.golang.org,direct'.
			// It is ordinary job output, never failure evidence.
			if strings.HasPrefix(strings.TrimSpace(strings.TrimPrefix(trimmed, "##[group]")), "go env") {
				inGoEnvGroup = true
			}
			continue
		}
		if inGoEnvGroup {
			if strings.HasPrefix(trimmed, "##[endgroup]") {
				inGoEnvGroup = false
			}
			continue
		}
		if strings.HasPrefix(trimmed, "GOPROXY=") {
			continue
		}
		if len(line) > factoryCIRepairMaxLine {
			// An overlong test-body or command line is not structural: it is
			// still checked for an unsupported failure class, and skipped
			// when it carries none. A structural line (a test failure, footer,
			// package boundary or annotation) that is overlong is a log the
			// classifier cannot trust, so it falls back.
			if factoryGoLogLineStructural(line) {
				return nil, false, false
			}
			if factoryGoLogLineUnsupported(line) {
				return nil, false, false
			}
			continue
		}
		if factoryGoLogStepExitAnnotation(line) {
			// A failed GitHub Actions step ends with the runner's
			// "##[error]Process completed with exit code N." framing. It is not
			// a runner failure of its own: accept it only after a completed
			// failure block and never between a test failure and its footer.
			if len(pairs) == 0 || len(pending) > 0 {
				return nil, false, false
			}
			continue
		}
		if factoryGoLogLineUnsupported(line) {
			return nil, false, false
		}
		if name, indent, ok := factoryGoFailTestLine(line); ok {
			if indent > 0 {
				// A nested subtest is only associated when a parent failure for it
				// is already in the block; otherwise it is quoted or truncated.
				parent := false
				for _, seen := range pending {
					if strings.HasPrefix(name, seen+"/") {
						parent = true
						break
					}
				}
				if !parent {
					return nil, false, false
				}
				if !factoryValidGoTestName(name) {
					// A nested name we cannot keep (an unusual symbol, or
					// more than the bounded depth) keeps the valid parent
					// already in the block, and marks the result truncated
					// rather than discarding the parent failure.
					truncated = true
					continue
				}
			} else if !factoryValidGoTestName(name) {
				return nil, false, false
			}
			pending = append(pending, name)
			continue
		}
		if pkg, ok, bad := factoryGoFailFooter(line); ok || bad {
			if bad || len(pending) == 0 || !factoryValidGoPackage(pkg) {
				return nil, false, false
			}
			for _, name := range pending {
				pair := factoryCITestPair{Package: pkg, Test: name}
				if factoryCITestPairPresent(pairs, pair) {
					continue
				}
				if len(pairs) >= factoryCIRepairMaxPairsPerCheck {
					truncated = true
					continue
				}
				pairs = append(pairs, pair)
			}
			pending = nil
			continue
		}
		if factoryGoPackageBoundary(line) {
			if len(pending) > 0 {
				// Tests failed but the package reported success or no test files:
				// the association is ambiguous.
				return nil, false, false
			}
		}
	}
	if len(pending) > 0 {
		// A failure block that never reached its package footer is truncated or
		// incomplete.
		return nil, false, false
	}
	return pairs, truncated, len(pairs) > 0
}

func factoryCITestPairPresent(pairs []factoryCITestPair, pair factoryCITestPair) bool {
	for _, p := range pairs {
		if p == pair {
			return true
		}
	}
	return false
}

// factorySanitizeGoLogLine strips the optional GitHub Actions timestamp prefix,
// ANSI escape sequences, invalid UTF-8 and control characters from one line so
// matching happens on a clean line and no control byte can reach an identifier.
func factorySanitizeGoLogLine(s string) string {
	s = strings.TrimSuffix(s, "\r")
	// A UTF-8 BOM at the start of the retained log would otherwise sit in
	// front of the first line's timestamp and defeat timestamp stripping.
	s = strings.TrimPrefix(s, "\ufeff")
	s = factoryStripGoLogTimestamp(s)
	s = strings.ToValidUTF8(s, "\uFFFD")
	var b strings.Builder
	b.Grow(len(s))
	for n := 0; n < len(s); {
		ch := s[n]
		if ch == 0x1b {
			// OSC: ESC ']' payload terminated by BEL or ST. The payload may
			// hold anything, including spaces and newlines, and must never
			// leak into the cleaned line (an OSC 8 hyperlink, for example).
			if n+1 < len(s) && s[n+1] == ']' {
				m := n + 2
				for m < len(s) {
					if s[m] == 0x07 {
						m++
						break
					}
					if s[m] == 0x1b && m+1 < len(s) && s[m+1] == '\\' {
						m += 2
						break
					}
					m++
				}
				n = m
				continue
			}
			// CSI: ESC '[' parameters finals
			if n+1 < len(s) && s[n+1] == '[' {
				m := n + 2
				for m < len(s) && s[m] >= 0x20 && s[m] <= 0x3f {
					m++
				}
				if m < len(s) {
					m++ // final byte
				}
				n = m
				continue
			}
			n++
			continue
		}
		switch {
		case ch == '\t':
			b.WriteByte('\t')
		case ch < 0x20 || ch == 0x7f:
			b.WriteByte(' ')
		default:
			b.WriteByte(ch)
		}
		n++
	}
	return strings.TrimRight(b.String(), " ")
}

// factoryStripGoLogTimestamp removes a leading GitHub Actions log timestamp
// ("2026-11-11T00:00:02.1234567Z ") when there is one.
func factoryStripGoLogTimestamp(s string) string {
	if len(s) < 22 || s[4] != '-' || s[7] != '-' || s[10] != 'T' || s[13] != ':' || s[16] != ':' {
		return s
	}
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	for _, at := range []int{0, 1, 2, 3, 5, 6, 8, 9, 11, 12, 14, 15, 17, 18} {
		if !digit(s[at]) {
			return s
		}
	}
	n := 19
	if n < len(s) && s[n] == '.' {
		n++
		start := n
		for n < len(s) && digit(s[n]) {
			n++
		}
		if n == start {
			return s
		}
	}
	if n+1 < len(s) && s[n] == 'Z' && s[n+1] == ' ' {
		return s[n+2:]
	}
	return s
}

// factoryGoFailTestLine matches a Go test failure line: "--- FAIL: NAME (0.00s)"
// at column zero, or an indented nested subtest line. It answers the name and
// the indentation width, and nothing for a line that is not one.
func factoryGoFailTestLine(line string) (string, int, bool) {
	indent := 0
	for indent < len(line) && line[indent] == ' ' {
		indent++
	}
	rest := line[indent:]
	const prefix = "--- FAIL: "
	if !strings.HasPrefix(rest, prefix) {
		return "", 0, false
	}
	if indent%4 != 0 {
		return "", 0, false
	}
	body := strings.TrimSpace(rest[len(prefix):])
	fields := strings.Fields(body)
	if len(fields) == 0 {
		return "", 0, false
	}
	name := fields[0]
	if len(fields) == 1 {
		return name, indent, true
	}
	if len(fields) != 2 || !factoryGoDurationToken(fields[1]) {
		// "Test\x07A (0.00s)" sanitises to "Test A (0.00s)": not one identifier.
		return "", 0, false
	}
	return name, indent, true
}

func factoryGoDurationToken(s string) bool {
	if len(s) < 4 || s[0] != '(' || s[len(s)-1] != ')' {
		return false
	}
	body := s[1 : len(s)-1]
	if !strings.HasSuffix(body, "s") {
		return false
	}
	body = strings.TrimSuffix(body, "s")
	if body == "" {
		return false
	}
	dot := false
	for n := 0; n < len(body); n++ {
		switch {
		case body[n] >= '0' && body[n] <= '9':
		case body[n] == '.' && !dot:
			dot = true
		default:
			return false
		}
	}
	return true
}

// factoryGoFailFooter reads a Go test package summary footer: "FAIL\tpkg\t0.012s",
// "FAIL\tpkg [build failed]" or "FAIL\tpkg [setup failed]". ok is a completed
// failure footer with the package to associate; bad is an unsupported footer
// class (build/setup failure).
func factoryGoFailFooter(line string) (pkg string, ok, bad bool) {
	if strings.Contains(line, "[build failed]") || strings.Contains(line, "[setup failed]") {
		return "", false, true
	}
	if !strings.HasPrefix(line, "FAIL\t") {
		// A Go test package summary footer is tab-separated: "FAIL\tpkg\tdur".
		// A space-separated "FAIL pkg" is prose or a shell comment, not a
		// footer, and a bare "FAIL" ends a block without naming a package.
		return "", false, false
	}
	fields := strings.Split(line, "\t")
	if len(fields) != 3 || fields[1] == "" {
		return "", false, false
	}
	if !factoryGoDurationToken("(" + fields[2] + ")") {
		return "", false, false
	}
	return fields[1], true, false
}

// factoryGoPackageBoundary reports a column-0 line that ends one package's block
// without a failure: an "ok" summary or a "[no test files]" line. An indented
// "ok pkg" or "? pkg" is quoted test output inside a test body, not a package
// boundary.
func factoryGoPackageBoundary(line string) bool {
	if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
		return false
	}
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return false
	}
	if fields[0] == "ok" {
		return factoryValidGoPackage(fields[1])
	}
	return fields[0] == "?" && factoryValidGoPackage(fields[1])
}

// factoryGoCompilerHeader reports a column-0 Go compiler package header:
// "# <pkg>" or "# <pkg> [<pkg>.test]". The package token must be a valid
// import path, so an indented "# ..." in a test diff or an echoed workflow
// shell comment "# comment" is never read as a build failure.
func factoryGoCompilerHeader(line string) bool {
	if !strings.HasPrefix(line, "# ") {
		return false
	}
	fields := strings.Fields(strings.TrimSpace(line[len("# "):]))
	if len(fields) == 0 || !factoryValidGoPackage(fields[0]) {
		return false
	}
	if len(fields) == 1 {
		return true
	}
	if len(fields) != 2 || !strings.HasPrefix(fields[1], "[") || !strings.HasSuffix(fields[1], "]") {
		return false
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(fields[1], "["), "]")
	if !strings.HasSuffix(inner, ".test") {
		return false
	}
	return factoryValidGoPackage(strings.TrimSuffix(inner, ".test"))
}

// factoryGoLogLineStructural reports whether line is a structural line the Go
// test-log classifier reads: a test failure, a package footer, a package
// boundary, a compiler header or a runner annotation. An overlong line that is
// structural falls back; an overlong test body or command echo does not.
func factoryGoLogLineStructural(line string) bool {
	if _, _, ok := factoryGoFailTestLine(line); ok {
		return true
	}
	if _, ok, bad := factoryGoFailFooter(line); ok || bad {
		return true
	}
	if factoryGoPackageBoundary(line) {
		return true
	}
	if factoryGoLogStepExitAnnotation(line) {
		return true
	}
	return factoryGoCompilerHeader(line)
}

// factoryGoLogStepExitAnnotation reports the GitHub Actions runner's terminal
// step annotation "##[error]Process completed with exit code N." that ends
// every failed job step, including an ordinary failing `go test` step. The raw
// job log the forge adapter retains always carries it, so it is framing around
// the test failure rather than a runner error. It only matches the exact step
// exit line; other "##[error]" annotations stay unsupported.
func factoryGoLogStepExitAnnotation(line string) bool {
	trimmed := strings.TrimSpace(line)
	const prefix = "##[error]Process completed with exit code "
	if !strings.HasPrefix(trimmed, prefix) {
		return false
	}
	rest := strings.TrimSuffix(trimmed[len(prefix):], ".")
	if rest == "" {
		return false
	}
	for n := 0; n < len(rest); n++ {
		if rest[n] < '0' || rest[n] > '9' {
			return false
		}
	}
	return true
}

// factoryGoLogLineUnsupported answers whether a line proves a failure class the
// direct repair does not support: a build or setup failure, a panic or stack
// trace, a timeout, cancellation, a runner error, or a dependency or network
// failure.
func factoryGoLogLineUnsupported(line string) bool {
	if factoryGoCompilerHeader(line) {
		// "# pkg" at column 0 is a compiler's package header for a build
		// failure; an indented "# ..." in a diff or a shell comment is not.
		return true
	}
	trimmed := strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(trimmed, "panic:"),
		strings.HasPrefix(trimmed, "fatal error:"),
		strings.HasPrefix(trimmed, "goroutine "),
		strings.HasPrefix(trimmed, "##[error]"):
		return true
	case strings.HasPrefix(trimmed, "go: "):
		// "go: downloading ..." is ordinary progress output; every other go:
		// line reports a toolchain or module failure.
		return !strings.HasPrefix(trimmed, "go: downloading ")
	}
	for _, marker := range []string{
		"[build failed]",
		"[setup failed]",
		"panic: test timed out",
		"test timed out after",
		"*** Test killed",
		"DATA RACE",
		"context deadline exceeded",
		"context canceled",
		"dial tcp",
		"no such host",
		"i/o timeout",
		"connection refused",
		"connection reset by peer",
		"temporary failure in name resolution",
		"server misbehaving",
		"signal: killed",
		"Process completed with exit code",
		"The operation was canceled",
	} {
		if strings.Contains(line, marker) {
			return true
		}
	}
	if strings.Contains(line, "proxy.golang.org") {
		// actions/setup-go prints GOPROXY='https://proxy.golang.org,direct'
		// in `go env` output on every job run; that is ordinary job output.
		// Only an error fetching from the proxy is a module failure.
		if strings.Contains(trimmed, "GOPROXY=") {
			return false
		}
		for _, marker := range []string{
			`Get "`,
			"dial tcp",
			"lookup ",
			"no such host",
			"i/o timeout",
			"connection refused",
			"connection reset by peer",
			"temporary failure in name resolution",
			"server misbehaving",
		} {
			if strings.Contains(line, marker) {
				return true
			}
		}
	}
	return false
}

// factoryValidGoTestName bounds a Go test identifier: a Test function and zero
// or more subtests, each a plain identifier, under the length and depth limits.
func factoryValidGoTestName(name string) bool {
	if name == "" || len(name) > factoryCIRepairMaxTestName || !strings.HasPrefix(name, "Test") {
		return false
	}
	parts := strings.Split(name, "/")
	if len(parts) > factoryCIRepairMaxSegments {
		return false
	}
	for idx, part := range parts {
		if part == "" {
			return false
		}
		for n := 0; n < len(part); n++ {
			ch := part[n]
			switch {
			case ch >= 'A' && ch <= 'Z', ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9':
			case ch == '_':
			case idx > 0 && (ch == '-' || ch == '.'):
			case idx > 0 && strings.IndexByte(":,=#()'+", ch) >= 0:
				// Go's testing package preserves these in t.Run subtest names
				// (table-driven tests use ":=", "#01", "(a=b)" and so on).
			default:
				return false
			}
		}
	}
	return true
}

// factoryDirectCIRepairConsumed reports whether an implementation effect has
// already consumed the direct CI repair shortcut for this approval revision. A
// dedicated repair resume reserves nothing, so restarts, worker replacements,
// repeated polls and retries cannot mint a second shortcut (direct CI repair
// D2).
func factoryDirectCIRepairConsumed(i FactoryItem, revision uint64) bool {
	for _, e := range i.Effects {
		if e.Kind != "implement" || e.DirectCIRepair == nil {
			continue
		}
		if factoryRevisionsAlike(i, e.DirectCIRepair.ApprovalRevision, revision) {
			return true
		}
	}
	return false
}

// factoryDirectCIRepairFor answers the compact payload for a direct CI repair at
// the implementer's post-publish park boundary (design D2). The controller state
// is checked here; the classifier (D1) judges the CI evidence itself.
func factoryDirectCIRepairFor(i FactoryItem, r FactoryRound, observed FactoryObservation, conf FactoryConfig) (*FactoryDirectCIRepair, bool) {
	if factoryDirectCIRepairConsumed(i, r.ApprovalRevision) {
		return nil, false
	}
	return factoryDirectCIRepairEvidence(i, r, observed, conf)
}

// factoryDirectCIRepairEvidence validates the evidence for a direct CI repair
// independently of whether the shortcut was consumed, so the dedicated repair
// resume can revalidate it at its continuation and at dispatch. Any predicate
// that is uncertain answers false and keeps the existing reviewer path.
func factoryDirectCIRepairEvidence(i FactoryItem, r FactoryRound, observed FactoryObservation, conf FactoryConfig) (*FactoryDirectCIRepair, bool) {
	if observed.Error != "" || observed.CI == nil || observed.PR == nil {
		return nil, false
	}
	if len(i.Approvals) == 0 || r.Number <= 0 || r.ApprovalRevision == 0 || r.HeadSHA == "" {
		return nil, false
	}
	if !factoryRevisionCurrent(i, r.ApprovalRevision) {
		return nil, false
	}
	if r.Review != nil || (r.CarriedReviewFrom != "" && factoryRoundReviewed(i, r)) {
		return nil, false
	}
	if observed.CI.HeadSHA != r.HeadSHA || observed.PR.HeadSHA != r.HeadSHA {
		return nil, false
	}
	if observed.PR.State != "open" || !observed.PR.Draft || !factoryPRMatches(i, *observed.PR) {
		return nil, false
	}
	if observed.PR.BaseSHA != factoryRoundPRBase(i, r) {
		return nil, false
	}
	expected, _ := factoryRequiredChecks(i)
	failures, ok := factoryDirectCIFailures(*observed.CI, expected, r.HeadSHA)
	if !ok || len(failures) == 0 {
		return nil, false
	}
	p := factoryDirectCIRepairPayload(r, *observed.CI, failures)
	if p == nil || validateFactoryDirectCIRepair(*p) != nil {
		// Never return a payload the validator would refuse on store.Update:
		// that would wedge the item on every scheduler tick. Fall back to the
		// existing reviewer path instead.
		return nil, false
	}
	return p, true
}

// factoryDirectCIRepairPayload builds the compact evidence payload from the
// classifier's failures and the observed check rows.
func factoryDirectCIRepairPayload(r FactoryRound, ci FactoryCI, failures []factoryCIFailure) *FactoryDirectCIRepair {
	p := &FactoryDirectCIRepair{SourceRound: r.Number, ApprovalRevision: r.ApprovalRevision, SourceHead: r.HeadSHA}
	for _, f := range failures {
		if len(p.Checks) >= factoryCIRepairMaxChecks {
			p.Truncated = true
			break
		}
		c := FactoryDirectCIRepairCheck{Key: f.Key, RunID: f.RunID}
		for _, row := range ci.Checks {
			if row.Key == f.Key && row.ID == f.RunID {
				c.URL = factorySafeCheckURL(row.URL)
				break
			}
		}
		for _, pair := range f.Pairs {
			c.Pairs = append(c.Pairs, FactoryDirectCIRepairPair{Package: pair.Package, Test: pair.Test})
		}
		if f.Truncated {
			p.Truncated = true
		}
		p.Checks = append(p.Checks, c)
	}
	return p
}

// factoryDirectCIRepairContinue revalidates the evidence a dedicated repair
// resume was opened on against the current observation: the same approval, the
// same round and head, and the same failed check runs and identifiers. A CI
// rerun that changed the evidence answers false, and the caller returns to the
// park boundary for a fresh routing decision (design D2).
func factoryDirectCIRepairContinue(i FactoryItem, resume FactoryEffect, observed FactoryObservation, conf FactoryConfig) (*FactoryDirectCIRepair, bool) {
	p := resume.DirectCIRepair
	if p == nil || len(i.Rounds) == 0 || len(i.Approvals) == 0 {
		return nil, false
	}
	if !factoryRevisionCurrent(i, p.ApprovalRevision) {
		return nil, false
	}
	if resume.ApprovalRevision != 0 && !factoryRevisionsAlike(i, resume.ApprovalRevision, p.ApprovalRevision) {
		return nil, false
	}
	r := i.Rounds[len(i.Rounds)-1]
	if r.Number != p.SourceRound || r.HeadSHA != p.SourceHead || !factoryRevisionsAlike(i, r.ApprovalRevision, p.ApprovalRevision) {
		return nil, false
	}
	if factoryDirectCIRepairConsumed(i, p.ApprovalRevision) {
		return nil, false
	}
	current, ok := factoryDirectCIRepairEvidence(i, r, observed, conf)
	if !ok || !factoryDirectCIRepairMatches(p, current) {
		return nil, false
	}
	return current, true
}

// factoryDirectCIRepairSourceRound is the round a payload's evidence was observed
// on. It is looked up by number because an implementation effect carrying the
// payload has already opened the round it repairs.
func factoryDirectCIRepairSourceRound(i FactoryItem, p *FactoryDirectCIRepair) (FactoryRound, bool) {
	if p == nil {
		return FactoryRound{}, false
	}
	for _, r := range i.Rounds {
		if r.Number == p.SourceRound {
			return r, true
		}
	}
	return FactoryRound{}, false
}

// factoryDirectCIRepairRevalidated checks the payload an effect carries against
// the current observation at the dispatch boundary: the same source head,
// approval revision, required evidence and parsed identifiers (design D2).
func factoryDirectCIRepairRevalidated(i FactoryItem, e FactoryEffect, observed FactoryObservation, conf FactoryConfig) bool {
	p := e.DirectCIRepair
	if p == nil || len(i.Approvals) == 0 {
		return false
	}
	if !factoryRevisionCurrent(i, p.ApprovalRevision) {
		return false
	}
	r, ok := factoryDirectCIRepairSourceRound(i, p)
	if !ok || r.HeadSHA != p.SourceHead || !factoryRevisionsAlike(i, r.ApprovalRevision, p.ApprovalRevision) {
		return false
	}
	current, ok := factoryDirectCIRepairEvidence(i, r, observed, conf)
	if !ok {
		return false
	}
	return factoryDirectCIRepairMatches(p, current)
}

// directCIRepairDispatch says what a prepared direct CI repair should do at the
// dispatch boundary after its evidence is revalidated against the current
// observation.
type directCIRepairDispatch int

const (
	// directCIRepairDispatchGo: the evidence still holds and the effect may be
	// dispatched as prepared.
	directCIRepairDispatchGo directCIRepairDispatch = iota
	// directCIRepairDispatchWait: the forge did not answer this pass, so nothing
	// is judged on evidence it did not give; the effect stays prepared.
	directCIRepairDispatchWait
	// directCIRepairDispatchWithdrawn: the evidence changed; the effect was
	// withdrawn and the item derives again from the park boundary.
	directCIRepairDispatchWithdrawn
)

// revalidateDirectCIRepairAtDispatch rechecks the evidence a prepared direct CI
// repair effect carries against the current observation (direct CI repair D2). A
// prepared effect that waited — for a slot, a paused lane, or across a restart —
// is dispatched only while the evidence still holds. When a CI rerun or a moved
// head changed the evidence, the prepared effect is withdrawn and the caller
// derives again from the park boundary for a fresh routing decision.
//
// An observation that is skipped or cannot be read leaves the effect prepared
// for a later tick without dispatching: nothing is judged on evidence the forge
// did not give.
func (c *FactoryController) revalidateDirectCIRepairAtDispatch(ctx context.Context, i FactoryItem, e FactoryEffect) (FactoryItem, directCIRepairDispatch, error) {
	conf := i.Approvals[len(i.Approvals)-1].Config
	r := c.observeFor(ctx, i)
	if r.skipped || r.class != observeOK || r.err != nil {
		return i, directCIRepairDispatchWait, nil
	}
	if factoryDirectCIRepairRevalidated(i, e, r.obs, conf) {
		return i, directCIRepairDispatchGo, nil
	}
	updated, err := c.withdrawDirectCIRepairEffect(i, e)
	if err != nil {
		return i, directCIRepairDispatchWait, err
	}
	return updated, directCIRepairDispatchWithdrawn, nil
}

// withdrawDirectCIRepairEffect removes a prepared direct CI repair effect whose
// evidence no longer holds. It was never dispatched, so nothing about the work
// is unknown: an implementation's empty round is dropped with it, and the item
// returns to the park boundary for a fresh routing decision.
func (c *FactoryController) withdrawDirectCIRepairEffect(item FactoryItem, e FactoryEffect) (FactoryItem, error) {
	return c.internalUpdate(item, "direct_ci_withdraw", func(dst *FactoryItem) error {
		if len(dst.Effects) == 0 {
			return ErrFactoryConflict
		}
		last := dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "prepared" || last.DirectCIRepair == nil {
			return ErrFactoryConflict
		}
		dst.Effects = dst.Effects[:len(dst.Effects)-1]
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "direct_ci_repair_withdrawn", EffectID: e.ID, Message: "CI evidence changed before dispatch; the direct CI repair was withdrawn for a fresh routing decision"})
		if last.Kind == "implement" {
			if n := len(dst.Rounds); n > 0 && dst.Rounds[n-1].ImplementEffectID == last.ID && dst.Rounds[n-1].HeadSHA == "" {
				dst.Rounds = dst.Rounds[:n-1]
			}
		}
		dst.State = "checking"
		return nil
	})
}

// factoryDirectCIRepairMatches compares the evidence a payload was routed on with
// the evidence the classifier finds now: the same failed checks, run IDs and
// package/test pairs, in order.
func factoryDirectCIRepairMatches(p, current *FactoryDirectCIRepair) bool {
	if p == nil || current == nil || p.SourceRound != current.SourceRound ||
		p.ApprovalRevision != current.ApprovalRevision || p.SourceHead != current.SourceHead {
		return false
	}
	if len(p.Checks) != len(current.Checks) {
		return false
	}
	for n := range p.Checks {
		a, b := p.Checks[n], current.Checks[n]
		if a.Key != b.Key || a.RunID != b.RunID || len(a.Pairs) != len(b.Pairs) {
			return false
		}
		for m := range a.Pairs {
			if a.Pairs[m] != b.Pairs[m] {
				return false
			}
		}
	}
	return true
}

// factoryDirectCIRepairHistoryMessage names, for the journal, the source round
// and why the reviewer was skipped for this implementation preparation.
func factoryDirectCIRepairHistoryMessage(p *FactoryDirectCIRepair) string {
	names := make([]string, 0, len(p.Checks))
	for _, c := range p.Checks {
		if c.Key.Name != "" {
			names = append(names, c.Key.Name)
		}
	}
	checks := strings.Join(names, ", ")
	if checks == "" {
		checks = "required checks"
	}
	return fmt.Sprintf("round %d failed %s with clear Go test failures: reviewer skipped, implementer repairs %s before review", p.SourceRound, checks, p.SourceHead)
}

// factorySafeCheckURL keeps a check's link only when it is a plain http(s) URL of
// bounded length and no whitespace or control characters: the link is rendered
// to the implementer, so a forged or malformed value is omitted rather than
// shown (design D3).
func factorySafeCheckURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > factoryCIRepairMaxURLLength {
		return ""
	}
	for _, r := range raw {
		if r < 0x21 || r == 0x7f || unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ""
		}
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return ""
	}
	return raw
}

// validateFactoryDirectCIRepair bounds a stored direct CI repair payload: the
// identifiers are the only log-derived data a repair prompt is given, so they
// are validated wherever stored effects are validated.
func validateFactoryDirectCIRepair(p FactoryDirectCIRepair) error {
	if p.SourceRound <= 0 || p.ApprovalRevision == 0 {
		return fmt.Errorf("invalid direct CI repair round or approval")
	}
	if p.SourceHead == "" || len(p.SourceHead) > factoryCIRepairMaxHead || strings.ContainsAny(p.SourceHead, " \t\r\n") {
		return fmt.Errorf("invalid direct CI repair head")
	}
	if len(p.Checks) == 0 || len(p.Checks) > factoryCIRepairMaxChecks {
		return fmt.Errorf("invalid direct CI repair checks")
	}
	for _, c := range p.Checks {
		if c.Key.Kind != "check_run" || c.Key.AppID <= 0 || c.Key.Name == "" || len(c.Key.Name) > factoryCIRepairMaxCheckName {
			return fmt.Errorf("invalid direct CI repair check key")
		}
		if c.RunID == "" || len(c.RunID) > factoryCIRepairMaxRunID {
			return fmt.Errorf("invalid direct CI repair run id")
		}
		if len(c.URL) > factoryCIRepairMaxURLLength || (c.URL != "" && factorySafeCheckURL(c.URL) == "") {
			return fmt.Errorf("invalid direct CI repair check url")
		}
		if len(c.Pairs) == 0 || len(c.Pairs) > factoryCIRepairMaxPairsPerCheck {
			return fmt.Errorf("invalid direct CI repair pairs")
		}
		for _, pair := range c.Pairs {
			if !factoryValidGoPackage(pair.Package) || !factoryValidGoTestName(pair.Test) {
				return fmt.Errorf("invalid direct CI repair identifier")
			}
		}
	}
	return nil
}

// factoryValidGoPackage bounds a Go package import path: a plain path of the
// characters import paths use, long enough to be a package and short enough to
// be kept.
func factoryValidGoPackage(pkg string) bool {
	if len(pkg) < 2 || len(pkg) > factoryCIRepairMaxPackage {
		return false
	}
	if !strings.ContainsAny(pkg, "/.") || strings.HasPrefix(pkg, ".") || strings.HasPrefix(pkg, "/") || strings.HasSuffix(pkg, "/") || strings.HasSuffix(pkg, ".") || strings.Contains(pkg, "//") {
		return false
	}
	for _, seg := range strings.Split(pkg, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	for n := 0; n < len(pkg); n++ {
		ch := pkg[n]
		switch {
		case ch >= 'A' && ch <= 'Z', ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9':
		case ch == '.' || ch == '_' || ch == '-' || ch == '/' || ch == '~':
		default:
			return false
		}
	}
	return true
}
