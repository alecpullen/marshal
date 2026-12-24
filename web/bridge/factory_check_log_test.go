package bridge

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCheckLogExcerptKeepsAShortLogWhole(t *testing.T) {
	log := "first line\n--- FAIL: TestY (0.00s)\n" + strings.Repeat("x", 100)
	log += strings.Repeat("y", 4096-len(log))
	if len(log) != 4096 {
		t.Fatalf("fixture is %d bytes, want 4096", len(log))
	}
	if got := factoryCheckLogExcerpt(log, 4096); got != log {
		t.Fatalf("a log of exactly the limit was changed: got %d bytes", len(got))
	}
}

func githubPassingLine(n int) string {
	return fmt.Sprintf("2026-12-25T00:00:00Z ok  \texample.com/pkg%04d\t0.002s\n", n)
}

func TestCheckLogExcerptNamesATestFollowedByPassingPackages(t *testing.T) {
	var b strings.Builder
	b.WriteString("2026-12-25T00:00:00Z go test ./...\n")
	for i := 0; i < 1000; i++ {
		b.WriteString(githubPassingLine(i))
	}
	b.WriteString("2026-12-25T00:00:00Z --- FAIL: TestX (0.00s)\n")
	b.WriteString("2026-12-25T00:00:00Z     x_test.go:8: got 1, want 2\n")
	for i := 0; i < 200; i++ {
		b.WriteString(githubPassingLine(1000 + i))
	}
	b.WriteString("2026-12-25T00:00:00Z ##[error]Process completed with exit code 1.\n")
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&b, "2026-12-25T00:00:00Z cleanup line %d\n", i)
	}
	log := b.String()

	got := factoryCheckLogExcerpt(log, 4096)
	if len(got) > 4096 {
		t.Fatalf("excerpt is %d bytes, over the 4096 limit", len(got))
	}
	for _, want := range []string{"--- FAIL: TestX", "x_test.go:8: got 1, want 2", "##[error]Process completed with exit code"} {
		if !strings.Contains(got, want) {
			t.Errorf("excerpt lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "cleanup line") {
		t.Errorf("excerpt holds a clean-up line:\n%s", got)
	}
}

func TestCheckLogExcerptKeepsTheFirstOfManyFailures(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 500; i++ {
		fmt.Fprintf(&b, "--- FAIL: TestFailure%03d (0.00s)\n", i)
		fmt.Fprintf(&b, "    failure%03d_test.go:12: got %d, want 0\n", i, i)
		for j := 0; j < 5; j++ {
			fmt.Fprintf(&b, "    passing line %d of failure %d\n", j, i)
		}
	}
	log := b.String()

	got := factoryCheckLogExcerpt(log, 4096)
	if len(got) > 4096 {
		t.Fatalf("excerpt is %d bytes, over the 4096 limit", len(got))
	}
	if !strings.Contains(got, "--- FAIL: TestFailure000") {
		t.Errorf("excerpt lacks the first failure:\n%s", got)
	}
}

func TestCheckLogExcerptWithoutAFailureLineEndsAtTheExit(t *testing.T) {
	var b strings.Builder
	b.WriteString("running suite\n")
	b.WriteString("failed tests: 1\n")
	b.WriteString("    pkg/foo_test.go\n")
	b.WriteString("##[error]Process completed with exit code 1.\n")
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&b, "cleanup line %d\n", i)
	}
	log := b.String()

	got := factoryCheckLogExcerpt(log, 256)
	if len(got) > 256 {
		t.Fatalf("excerpt is %d bytes, over the 256 limit", len(got))
	}
	for _, want := range []string{"failed tests: 1", "pkg/foo_test.go", "Process completed with exit code"} {
		if !strings.Contains(got, want) {
			t.Errorf("excerpt lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "cleanup line") {
		t.Errorf("excerpt holds a clean-up line:\n%s", got)
	}
}

func TestCheckLogExcerptWithoutAnExitLineGivesTheEnd(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&b, "passing line %d\n", i)
	}
	b.WriteString("the very last line")
	log := b.String()

	got := factoryCheckLogExcerpt(log, 256)
	if len(got) > 256 {
		t.Fatalf("excerpt is %d bytes, over the 256 limit", len(got))
	}
	if !strings.HasSuffix(got, "the very last line\n") {
		t.Errorf("excerpt does not end with the log's last line:\n%s", got)
	}
}

func TestCheckLogExcerptMarksWhatItLeftOut(t *testing.T) {
	var b strings.Builder
	b.WriteString("--- FAIL: TestA (0.00s)\n")
	b.WriteString("    a_test.go:3: message a\n")
	for i := 0; i < 500; i++ {
		fmt.Fprintf(&b, "passing line %d\n", i)
	}
	b.WriteString("--- FAIL: TestB (0.00s)\n")
	b.WriteString("    b_test.go:4: message b\n")
	b.WriteString("##[error]Process completed with exit code 1.\n")
	log := b.String()

	got := factoryCheckLogExcerpt(log, 4096)
	if !strings.Contains(got, "--- FAIL: TestA") || !strings.Contains(got, "--- FAIL: TestB") {
		t.Fatalf("excerpt lacks one of the far-apart failures:\n%s", got)
	}
	// A gap marker stands between the two failures' windows.
	first := strings.Index(got, "--- FAIL: TestA")
	gap := strings.Index(got, factoryCheckLogGap)
	second := strings.Index(got, "--- FAIL: TestB")
	if first < 0 || gap < 0 || second < 0 || !(first < gap && gap < second) {
		t.Errorf("excerpt does not mark a gap between the failures:\n%s", got)
	}
	// Consecutive lines are kept next to each other with no marker between.
	if !strings.Contains(got, "--- FAIL: TestA (0.00s)\n    a_test.go:3: message a\n") {
		t.Errorf("excerpt put a gap between consecutive lines:\n%s", got)
	}
}

func TestCheckLogExcerptStaysWithinItsLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString("--- FAIL: TestBig (0.00s)\n")
	b.WriteString("    big_test.go:7: ✗ 失敗 ✓\n")
	for i := 0; i < 20; i++ {
		b.WriteString(strings.Repeat("✓", 3333))
		b.WriteString("\n")
	}
	log := b.String()

	for _, limit := range []int{64, 1024, 4096, 24576} {
		got := factoryCheckLogExcerpt(log, limit)
		if len(got) > limit {
			t.Errorf("limit %d: excerpt is %d bytes", limit, len(got))
		}
		if !utf8.ValidString(got) {
			t.Errorf("limit %d: excerpt is not valid UTF-8", limit)
		}
	}
}
