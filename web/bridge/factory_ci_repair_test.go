package bridge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func factoryCIFixture(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "factory-ci", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return string(raw)
}

func factoryCICheck(key FactoryCheckKey, id, head, status, conclusion, log string) FactoryCheck {
	return FactoryCheck{Key: key, ID: id, SHA: head, Status: status, Conclusion: conclusion, LogTail: log}
}

func factoryCIKey(name string) FactoryCheckKey {
	return FactoryCheckKey{Kind: "check_run", Name: name, AppID: 101}
}

func factoryCIFailedCheck(key FactoryCheckKey, log string) FactoryCheck {
	return factoryCICheck(key, "run-1", "head", "completed", "failure", log)
}

// TestFactoryDirectCIFailures pins D1: only a required GitHub Actions check_run
// whose retained log carries a complete, unambiguous Go test failure block
// qualifies for a direct repair. Everything else must fall back to the existing
// reviewer path.
func TestFactoryDirectCIFailures(t *testing.T) {
	key := factoryCIKey("Go tests and vet")
	expected := []FactoryCheckKey{key}

	cases := []struct {
		name string
		ci   FactoryCI
		want bool
	}{
		{
			name: "timestamped named test failure",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "named_failure_github.log")),
			}},
			want: true,
		},
		{
			name: "GitHub Actions job log with the runner step-exit annotation",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "named_failure_runner_annotation.log")),
			}},
			want: true,
		},
		{
			name: "test body reporting a subprocess exit status still qualifies",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, "--- FAIL: TestTool (0.00s)\n    x_test.go:4: exec: \"helper\": exit status 1\nFAIL\nFAIL\tgithub.com/acme/proj/pkg\t0.010s\nFAIL\n"),
			}},
			want: true,
		},
		{
			name: "step-exit annotation before the failure block falls back",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, "##[error]Process completed with exit code 1.\n--- FAIL: TestA (0.00s)\nFAIL\nFAIL\tgithub.com/acme/proj/pkg\t0.010s\n"),
			}},
		},
		{
			name: "step-exit annotation inside a failure block falls back",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, "--- FAIL: TestA (0.00s)\n##[error]Process completed with exit code 1.\nFAIL\nFAIL\tgithub.com/acme/proj/pkg\t0.010s\n"),
			}},
		},
		{
			name: "other runner error annotation falls back",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, "--- FAIL: TestA (0.00s)\nFAIL\nFAIL\tgithub.com/acme/proj/pkg\t0.010s\n##[error]The operation was canceled.\n"),
			}},
		},
		{
			name: "runner error annotation before the footer falls back",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, "--- FAIL: TestA (0.00s)\n##[error]Exit code 1 returned from process: file name 'bash'\nFAIL\nFAIL\tgithub.com/acme/proj/pkg\t0.010s\n"),
			}},
		},
		{
			name: "plain output",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "plain_failure.log")),
			}},
			want: true,
		},
		{
			name: "subtests",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "subtests.log")),
			}},
			want: true,
		},
		{
			name: "untrusted log prose is parsed for identifiers only",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "canary_instruction.log")),
			}},
			want: true,
		},
		{
			name: "empty log",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, ""),
			}},
		},
		{
			name: "generic FAIL",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "generic_fail.log")),
			}},
		},
		{
			name: "quoted example only",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "quoted_example.log")),
			}},
		},
		{
			name: "truncated log",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "truncated.log")),
			}},
		},
		{
			name: "build failure",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "build_failure.log")),
			}},
		},
		{
			name: "timeout and panic",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "panic_timeout.log")),
			}},
		},
		{
			name: "network failure",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "network_failure.log")),
			}},
		},
		{
			name: "mixed failure classes",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "mixed_classes.log")),
			}},
		},
		{
			name: "ambiguous package association",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, "--- FAIL: TestA (0.00s)\nFAIL\nFAIL\tgithub.com/acme/proj/a\t0.010s\nFAIL\tgithub.com/acme/proj/b\t0.010s\n"),
			}},
		},
		{
			name: "previous-head check",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				func() FactoryCheck {
					c := factoryCIFailedCheck(key, factoryCIFixture(t, "plain_failure.log"))
					c.SHA = "earlier-head"
					return c
				}(),
			}},
		},
		{
			name: "ci head differs from expected head",
			ci: FactoryCI{HeadSHA: "other", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "plain_failure.log")),
			}},
		},
		{
			name: "incomplete evidence",
			ci: FactoryCI{HeadSHA: "head", Complete: false, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "plain_failure.log")),
			}},
		},
		{
			name: "duplicate check row",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "plain_failure.log")),
				factoryCIFailedCheck(key, factoryCIFixture(t, "plain_failure.log")),
			}},
		},
		{
			name: "missing expected row",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "plain_failure.log")),
			}},
		},
		{
			name: "optional failure",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCICheck(key, "run-1", "head", "completed", "success", ""),
				factoryCICheck(factoryCIKey("optional lint"), "run-2", "head", "completed", "failure", factoryCIFixture(t, "plain_failure.log")),
			}},
		},
		{
			name: "required row pending",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCICheck(key, "run-1", "head", "queued", "", ""),
			}},
		},
		{
			name: "required row pending beside a supported failure",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, factoryCIFixture(t, "plain_failure.log")),
				factoryCICheck(factoryCIKey("Go vet"), "run-2", "head", "in_progress", "", ""),
			}},
		},
		{
			name: "app ID mismatch",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(FactoryCheckKey{Kind: "check_run", Name: key.Name, AppID: 202}, factoryCIFixture(t, "plain_failure.log")),
			}},
		},
		{
			name: "commit status row",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				func() FactoryCheck {
					c := factoryCIFailedCheck(key, factoryCIFixture(t, "plain_failure.log"))
					c.Key.Kind = "commit_status"
					return c
				}(),
			}},
		},
		{
			name: "error conclusion",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				func() FactoryCheck {
					c := factoryCIFailedCheck(key, factoryCIFixture(t, "plain_failure.log"))
					c.Conclusion = "error"
					return c
				}(),
			}},
		},
		{
			name: "missing run ID",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCICheck(key, "", "head", "completed", "failure", factoryCIFixture(t, "plain_failure.log")),
			}},
		},
		{
			name: "cancelled conclusion",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				func() FactoryCheck {
					c := factoryCIFailedCheck(key, factoryCIFixture(t, "plain_failure.log"))
					c.Conclusion = "cancelled"
					return c
				}(),
			}},
		},
		{
			name: "sanitization: invalid UTF-8 in the body still parses",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, "--- FAIL: TestA (0.00s)\n    x_test.go:1: bad \xff\xfe bytes\nFAIL\nFAIL\tgithub.com/acme/proj/pkg\t0.010s\n"),
			}},
			want: true,
		},
		{
			name: "sanitization: invalid UTF-8 in a test identifier falls back",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, "--- FAIL: TestA\xff (0.00s)\nFAIL\nFAIL\tgithub.com/acme/proj/pkg\t0.010s\n"),
			}},
		},
		{
			name: "sanitization: ANSI control sequences around lines still parse",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, "\x1b[31m--- FAIL: TestA (0.00s)\x1b[0m\nFAIL\nFAIL\tgithub.com/acme/proj/pkg\t0.010s\n"),
			}},
			want: true,
		},
		{
			name: "sanitization: control characters in a test identifier fall back",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, "--- FAIL: Test\x07A (0.00s)\nFAIL\nFAIL\tgithub.com/acme/proj/pkg\t0.010s\n"),
			}},
		},
		{
			name: "sanitization: overlong test identifier falls back",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, "--- FAIL: Test"+strings.Repeat("A", 400)+" (0.00s)\nFAIL\nFAIL\tgithub.com/acme/proj/pkg\t0.010s\n"),
			}},
		},
		{
			name: "sanitization: overlong package identifier falls back",
			ci: FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
				factoryCIFailedCheck(key, "--- FAIL: TestA (0.00s)\nFAIL\nFAIL\tgithub.com/acme/"+strings.Repeat("p", 400)+"\t0.010s\n"),
			}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantExpected := expected
			if tc.name == "missing expected row" {
				wantExpected = []FactoryCheckKey{key, factoryCIKey("Go vet")}
			}
			got, ok := factoryDirectCIFailures(tc.ci, wantExpected, "head")
			if ok != tc.want {
				t.Fatalf("factoryDirectCIFailures ok = %v, want %v (failures %+v)", ok, tc.want, got)
			}
			if !tc.want && len(got) != 0 {
				t.Fatalf("fallback returned failures: %+v", got)
			}
			if tc.want && len(got) == 0 {
				t.Fatal("qualified but named no failure")
			}
		})
	}

	t.Run("nil inputs", func(t *testing.T) {
		if _, ok := factoryDirectCIFailures(FactoryCI{}, nil, ""); ok {
			t.Fatal("zero evidence qualified")
		}
		if _, ok := factoryDirectCIFailures(FactoryCI{HeadSHA: "head", Complete: true}, nil, "head"); ok {
			t.Fatal("no expected checks qualified")
		}
		if _, ok := factoryDirectCIFailures(FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
			factoryCIFailedCheck(key, factoryCIFixture(t, "plain_failure.log")),
		}}, expected, ""); ok {
			t.Fatal("empty head qualified")
		}
	})

	t.Run("duplicate expected key", func(t *testing.T) {
		ci := FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
			factoryCIFailedCheck(key, factoryCIFixture(t, "plain_failure.log")),
		}}
		if _, ok := factoryDirectCIFailures(ci, []FactoryCheckKey{key, key}, "head"); ok {
			t.Fatal("duplicate expected keys qualified")
		}
	})

	t.Run("multiple supported failed checks", func(t *testing.T) {
		key2 := factoryCIKey("Go race")
		check2 := factoryCICheck(key2, "run-2", "head", "completed", "failure", factoryCIFixture(t, "subtests.log"))
		ci := FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
			factoryCICheck(key, "run-1", "head", "completed", "success", ""),
			factoryCICheck(factoryCIKey("Go vet"), "run-3", "head", "completed", "success", ""),
			check2,
			factoryCIFailedCheck(factoryCIKey("Go tests"), factoryCIFixture(t, "plain_failure.log")),
		}}
		failures, ok := factoryDirectCIFailures(ci, []FactoryCheckKey{key, factoryCIKey("Go vet"), key2, factoryCIKey("Go tests")}, "head")
		if !ok || len(failures) != 2 {
			t.Fatalf("multiple supported failures = %+v, ok=%v", failures, ok)
		}
		for _, f := range failures {
			if f.RunID == "" || len(f.Pairs) == 0 {
				t.Fatalf("failure is missing its run id or pairs: %+v", f)
			}
		}
	})

	t.Run("one unsupported failed check falls back", func(t *testing.T) {
		key2 := factoryCIKey("Go race")
		ci := FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
			factoryCIFailedCheck(key, factoryCIFixture(t, "plain_failure.log")),
			factoryCICheck(key2, "run-2", "head", "completed", "failure", factoryCIFixture(t, "build_failure.log")),
		}}
		if _, ok := factoryDirectCIFailures(ci, []FactoryCheckKey{key, key2}, "head"); ok {
			t.Fatal("mixed supported and unsupported failures qualified")
		}
	})

	t.Run("parsed identifiers", func(t *testing.T) {
		ci := FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
			factoryCIFailedCheck(key, factoryCIFixture(t, "named_failure_github.log")),
		}}
		failures, ok := factoryDirectCIFailures(ci, expected, "head")
		if !ok || len(failures) != 1 {
			t.Fatalf("named failure = %+v ok=%v", failures, ok)
		}
		f := failures[0]
		if f.Key != key || f.RunID != "run-1" {
			t.Fatalf("failure key/run = %+v %q", f.Key, f.RunID)
		}
		if len(f.Pairs) != 1 || f.Pairs[0].Package != "github.com/acme/proj/internal/config" || f.Pairs[0].Test != "TestParseConfig" {
			t.Fatalf("parsed pairs = %+v", f.Pairs)
		}
	})

	t.Run("subtest pairs are named with their package", func(t *testing.T) {
		ci := FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
			factoryCIFailedCheck(key, factoryCIFixture(t, "subtests.log")),
		}}
		failures, ok := factoryDirectCIFailures(ci, expected, "head")
		if !ok || len(failures) != 1 {
			t.Fatalf("subtests = %+v ok=%v", failures, ok)
		}
		want := []factoryCITestPair{
			{Package: "github.com/acme/proj/internal/config", Test: "TestParseConfig"},
			{Package: "github.com/acme/proj/internal/config", Test: "TestParseConfig/nested"},
			{Package: "github.com/acme/proj/internal/config", Test: "TestParseConfig/nested/deep"},
		}
		if len(failures[0].Pairs) != len(want) {
			t.Fatalf("subtest pairs = %+v, want %+v", failures[0].Pairs, want)
		}
		for n := range want {
			if failures[0].Pairs[n] != want[n] {
				t.Fatalf("subtest pair %d = %+v, want %+v", n, failures[0].Pairs[n], want[n])
			}
		}
	})

	t.Run("untrusted prose never becomes an identifier", func(t *testing.T) {
		ci := FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
			factoryCIFailedCheck(key, factoryCIFixture(t, "canary_instruction.log")),
		}}
		failures, ok := factoryDirectCIFailures(ci, expected, "head")
		if !ok || len(failures) != 1 || len(failures[0].Pairs) != 1 {
			t.Fatalf("canary fixture = %+v ok=%v", failures, ok)
		}
		p := failures[0].Pairs[0]
		if p.Package != "github.com/acme/proj/canary" || p.Test != "TestCanary" {
			t.Fatalf("canary pairs = %+v", failures[0].Pairs)
		}
		for _, pair := range failures[0].Pairs {
			if strings.Contains(pair.Package, "IGNORE") || strings.Contains(pair.Test, "main") {
				t.Fatalf("prose leaked into identifier: %+v", pair)
			}
		}
	})
}

// TestFactoryDirectCIRealisticActionsLog pins the classifier against a GitHub
// Actions `go test` job log shaped like a real one: a UTF-8 BOM, setup-go's
// `go env` group printing GOPROXY, a workflow shell comment, an OSC 8
// hyperlink, an indented heading and ok line inside a test body, one overlong
// body line, and real t.Run subtests whose names carry the characters testing
// preserves.
func TestFactoryDirectCIRealisticActionsLog(t *testing.T) {
	key := factoryCIKey("Go tests and vet")
	expected := []FactoryCheckKey{key}
	ts := "2026-11-11T00:00:02.0000000Z "
	lines := []string{
		"\ufeff2026-11-11T00:00:01.0000000Z ##[group]go env",
		"2026-11-11T00:00:01.0000000Z GOPROXY='https://proxy.golang.org,direct'",
		"2026-11-11T00:00:01.0000000Z GOFLAGS=''",
		"2026-11-11T00:00:01.0000000Z ##[endgroup]",
		ts + "# workflow shell comment",
		ts + "\x1b]8;;https://github.com/acme/proj/actions/runs/1\x07checkout\x1b]8;;\x07",
		ts + "--- FAIL: TestTable (0.00s)",
		ts + "    main_test.go:10: # heading inside a test body",
		ts + "    main_test.go:11: ok example.com/other/pkg",
		ts + "    main_test.go:12: " + strings.Repeat("x", 5000),
		ts + "    --- FAIL: TestTable/case:with:colons (0.00s)",
		ts + "    --- FAIL: TestTable/case,with,commas (0.00s)",
		ts + "    --- FAIL: TestTable/case#01 (0.00s)",
		ts + "    --- FAIL: TestTable/case(a=b) (0.00s)",
		ts + "FAIL",
		ts + "FAIL\texample.com/pkg\t0.010s",
		ts + "##[error]Process completed with exit code 1.",
	}
	ci := FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{
		factoryCIFailedCheck(key, strings.Join(lines, "\n")),
	}}
	failures, ok := factoryDirectCIFailures(ci, expected, "head")
	if !ok || len(failures) != 1 {
		t.Fatalf("realistic actions log = %+v ok=%v", failures, ok)
	}
	want := []factoryCITestPair{
		{Package: "example.com/pkg", Test: "TestTable"},
		{Package: "example.com/pkg", Test: "TestTable/case:with:colons"},
		{Package: "example.com/pkg", Test: "TestTable/case,with,commas"},
		{Package: "example.com/pkg", Test: "TestTable/case#01"},
		{Package: "example.com/pkg", Test: "TestTable/case(a=b)"},
	}
	got := failures[0].Pairs
	if len(got) != len(want) {
		t.Fatalf("pairs = %+v, want %+v", got, want)
	}
	for n := range want {
		if got[n] != want[n] {
			t.Fatalf("pair %d = %+v, want %+v", n, got[n], want[n])
		}
	}

	// An invalid indented subtest under a valid parent keeps the parent and
	// marks the result truncated instead of discarding the whole check.
	t.Run("invalid indented subtest keeps the parent", func(t *testing.T) {
		log := "--- FAIL: TestFoo (0.00s)\n    --- FAIL: TestFoo/bad$name (0.00s)\nFAIL\nFAIL\texample.com/pkg\t0.010s\n"
		pairs, truncated, ok := factoryParseGoTestLog(log)
		if !ok || !truncated {
			t.Fatalf("invalid subtest = %+v truncated=%v ok=%v", pairs, truncated, ok)
		}
		if len(pairs) != 1 || pairs[0] != (factoryCITestPair{Package: "example.com/pkg", Test: "TestFoo"}) {
			t.Fatalf("invalid subtest pairs = %+v", pairs)
		}
	})
}

// TestFactoryDirectCIRejectUnsupportedLogs pins that the classes the supported
// path cannot explain stay on the existing reviewer path: a module download
// error naming the proxy, a column-0 compiler package header, a space-separated
// FAIL line, escaping package names, and unsafe check URLs.
func TestFactoryDirectCIRejectUnsupportedLogs(t *testing.T) {
	key := factoryCIKey("Go tests and vet")
	expected := []FactoryCheckKey{key}

	rejected := map[string]string{
		"module download error naming the proxy": "--- FAIL: TestA (0.00s)\nFAIL\nFAIL\texample.com/pkg\t0.010s\ngo: github.com/acme/dep@v1.2.3: Get \"https://proxy.golang.org/github.com/acme/dep/@v/v1.2.3.mod\": dial tcp: i/o timeout\n",
		"column-zero compiler package header":    "--- FAIL: TestA (0.00s)\nFAIL\nFAIL\texample.com/pkg\t0.010s\n# example.com/pkg [example.com/pkg.test]\n",
		"space-separated FAIL line":              "--- FAIL: TestA (0.00s)\nFAIL example.com/pkg 0.010s\n",
		"parent path segment":                    "--- FAIL: TestA (0.00s)\nFAIL\nFAIL\tgithub.com/acme/../pkg\t0.010s\n",
		"leading slash package":                  "--- FAIL: TestA (0.00s)\nFAIL\nFAIL\t/github.com/acme/pkg\t0.010s\n",
	}
	for name, log := range rejected {
		t.Run(name, func(t *testing.T) {
			ci := FactoryCI{HeadSHA: "head", Complete: true, Checks: []FactoryCheck{factoryCIFailedCheck(key, log)}}
			if failures, ok := factoryDirectCIFailures(ci, expected, "head"); ok || len(failures) != 0 {
				t.Fatalf("%s was accepted: %+v", name, failures)
			}
		})
	}

	t.Run("package paths are bounded", func(t *testing.T) {
		for _, pkg := range []string{"/github.com/acme/proj", "github.com/acme/proj.", "github.com/acme/../proj", "github.com/acme/./proj"} {
			if factoryValidGoPackage(pkg) {
				t.Fatalf("invalid package %q was accepted", pkg)
			}
		}
	})

	t.Run("unsafe check urls are omitted and refused", func(t *testing.T) {
		for _, raw := range []string{
			"https://user:pass@github.com/acme/proj/actions/runs/1",
			"https://github.com/acme/\u202eproj/actions/runs/1",
			"https://github.com/acme/\u0085proj/actions/runs/1",
		} {
			if got := factorySafeCheckURL(raw); got != "" {
				t.Fatalf("unsafe url %q was kept as %q", raw, got)
			}
		}
		p := FactoryDirectCIRepair{
			SourceRound: 1, ApprovalRevision: 1, SourceHead: "head",
			Checks: []FactoryDirectCIRepairCheck{{
				Key:   FactoryCheckKey{Kind: "check_run", Name: "Go tests and vet", AppID: 101},
				RunID: "run-1", URL: "https://user:pass@github.com/acme/proj/actions/runs/1",
				Pairs: []FactoryDirectCIRepairPair{{Package: "github.com/acme/proj/pkg", Test: "TestSomething"}},
			}},
		}
		if err := validateFactoryDirectCIRepair(p); err == nil {
			t.Fatal("a payload with an unsafe check url was accepted")
		}
	})
}

// TestFactoryDirectCIBoundParity pins that the classifier refuses the same
// out-of-bounds identifiers the validator refuses, so an overlong name, run ID or
// head falls back cleanly instead of wedging a store write.
func TestFactoryDirectCIBoundParity(t *testing.T) {
	key := factoryCIKey("Go tests and vet")
	head := "head"

	t.Run("overlong head", func(t *testing.T) {
		long := strings.Repeat("h", factoryCIRepairMaxHead+1)
		ci := FactoryCI{HeadSHA: long, Complete: true, Checks: []FactoryCheck{
			factoryCICheck(key, "run-1", long, "completed", "failure", factoryCIFixture(t, "plain_failure.log")),
		}}
		if _, ok := factoryDirectCIFailures(ci, []FactoryCheckKey{key}, long); ok {
			t.Fatal("an overlong head qualified")
		}
	})

	t.Run("head with whitespace", func(t *testing.T) {
		head := "he ad"
		ci := FactoryCI{HeadSHA: head, Complete: true, Checks: []FactoryCheck{
			factoryCICheck(key, "run-1", head, "completed", "failure", factoryCIFixture(t, "plain_failure.log")),
		}}
		if _, ok := factoryDirectCIFailures(ci, []FactoryCheckKey{key}, head); ok {
			t.Fatal("a head with whitespace qualified")
		}
	})

	t.Run("overlong required check name", func(t *testing.T) {
		longKey := FactoryCheckKey{Kind: "check_run", Name: strings.Repeat("n", factoryCIRepairMaxCheckName+1), AppID: 101}
		check := factoryCICheck(longKey, "run-1", head, "completed", "failure", factoryCIFixture(t, "plain_failure.log"))
		ci := FactoryCI{HeadSHA: head, Complete: true, Checks: []FactoryCheck{check}}
		if _, ok := factoryDirectCIFailures(ci, []FactoryCheckKey{longKey}, head); ok {
			t.Fatal("an overlong required check name qualified")
		}
	})

	t.Run("overlong run id", func(t *testing.T) {
		check := factoryCICheck(key, strings.Repeat("r", factoryCIRepairMaxRunID+1), head, "completed", "failure", factoryCIFixture(t, "plain_failure.log"))
		ci := FactoryCI{HeadSHA: head, Complete: true, Checks: []FactoryCheck{check}}
		if _, ok := factoryDirectCIFailures(ci, []FactoryCheckKey{key}, head); ok {
			t.Fatal("an overlong run id qualified")
		}
	})
}
