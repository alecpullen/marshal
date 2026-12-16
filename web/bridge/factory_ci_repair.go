package bridge

import (
	"sort"
	"strings"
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
	// factoryCIRepairMaxLine bounds one scanned line. A longer line is a log the
	// classifier cannot reason about and falls back.
	factoryCIRepairMaxLine = 4096
	// factoryCIRepairMaxPairsPerCheck bounds the pairs kept for one check.
	factoryCIRepairMaxPairsPerCheck = 8
	// factoryCIRepairMaxChecks bounds the failed checks a direct repair names.
	factoryCIRepairMaxChecks = 8
	// factoryCIRepairMaxPackage and factoryCIRepairMaxTestName bound the
	// identifiers a log may contribute.
	factoryCIRepairMaxPackage  = 160
	factoryCIRepairMaxTestName = 160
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
	if head == "" || !ci.Complete || ci.HeadSHA == "" || ci.HeadSHA != head || len(expected) == 0 {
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
		pairs     []factoryCITestPair
		pending   []string
		truncated bool
	)
	for _, raw := range lines {
		if len(raw) > factoryCIRepairMaxLine {
			return nil, false, false
		}
		line := factorySanitizeGoLogLine(raw)
		if line == "" {
			continue
		}
		if factoryGoLogLineUnsupported(line) {
			return nil, false, false
		}
		if name, indent, ok := factoryGoFailTestLine(line); ok {
			if !factoryValidGoTestName(name) {
				return nil, false, false
			}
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
	s = factoryStripGoLogTimestamp(s)
	s = strings.ToValidUTF8(s, "\uFFFD")
	var b strings.Builder
	b.Grow(len(s))
	for n := 0; n < len(s); {
		ch := s[n]
		if ch == 0x1b {
			// CSI: ESC '[' parameters finals
			if n+1 < len(s) && (s[n+1] == '[' || s[n+1] == ']') {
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
	if !strings.HasPrefix(line, "FAIL") {
		return "", false, false
	}
	if strings.HasPrefix(line, "FAIL:") || strings.HasPrefix(line, "FAIL ") && !strings.HasPrefix(line, "FAIL\t") && len(strings.Fields(line)) != 2 && len(strings.Fields(line)) != 3 {
		return "", false, false
	}
	if strings.Contains(line, "[build failed]") || strings.Contains(line, "[setup failed]") {
		return "", false, true
	}
	fields := strings.Fields(line)
	if len(fields) < 2 || fields[0] != "FAIL" {
		return "", false, false
	}
	if len(fields) == 2 {
		return fields[1], true, false
	}
	if len(fields) == 3 {
		if !factoryGoDurationToken("(" + fields[2] + ")") {
			return "", false, false
		}
		return fields[1], true, false
	}
	return "", false, false
}

// factoryGoPackageBoundary reports a line that ends one package's block without
// a failure: an "ok" summary or a "[no test files]" line.
func factoryGoPackageBoundary(line string) bool {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return false
	}
	if fields[0] == "ok" {
		return factoryValidGoPackage(fields[1])
	}
	return fields[0] == "?" && factoryValidGoPackage(fields[1])
}

// factoryGoLogLineUnsupported answers whether a line proves a failure class the
// direct repair does not support: a build or setup failure, a panic or stack
// trace, a timeout, cancellation, a runner error, or a dependency or network
// failure.
func factoryGoLogLineUnsupported(line string) bool {
	trimmed := strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(trimmed, "panic:"),
		strings.HasPrefix(trimmed, "fatal error:"),
		strings.HasPrefix(trimmed, "goroutine "),
		strings.HasPrefix(trimmed, "##[error]"),
		strings.HasPrefix(trimmed, "# "):
		// "# pkg" is a compiler's package header for a build failure.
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
		"proxy.golang.org",
		"signal: killed",
		"Process completed with exit code",
		"The operation was canceled",
		"exit status",
	} {
		if strings.Contains(line, marker) {
			return true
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
	for _, part := range parts {
		if part == "" {
			return false
		}
		for n := 0; n < len(part); n++ {
			ch := part[n]
			switch {
			case ch >= 'A' && ch <= 'Z', ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9':
			case ch == '_' || ch == '-' || ch == '.':
			default:
				return false
			}
		}
	}
	return true
}

// factoryValidGoPackage bounds a Go package import path: a plain path of the
// characters import paths use, long enough to be a package and short enough to
// be kept.
func factoryValidGoPackage(pkg string) bool {
	if len(pkg) < 2 || len(pkg) > factoryCIRepairMaxPackage {
		return false
	}
	if !strings.ContainsAny(pkg, "/.") || strings.HasPrefix(pkg, ".") || strings.HasSuffix(pkg, "/") || strings.Contains(pkg, "//") {
		return false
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
