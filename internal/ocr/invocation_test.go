package ocr

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"marshal/internal/testenv"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "review" {
		os.Exit(runOCRTestHelper(os.Args))
	}
	if len(os.Args) > 1 && os.Args[1] == "lease-helper" {
		os.Exit(runLeaseHelper(os.Args[2:]))
	}
	os.Exit(testenv.Run(m))
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-C", dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)
	cmd := exec.Command("git", full...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// makeTestRepo creates a temporary Git repo with two commits and returns the
// repository root and its exact base/head commit SHAs.
func makeTestRepo(t *testing.T) (root, base, head string) {
	t.Helper()
	root = t.TempDir()
	runGit(t, root, "init", "-q")
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-q", "-m", "base")
	base = runGit(t, root, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc main() { println(\"hi\") }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "commit", "-q", "-am", "head")
	head = runGit(t, root, "rev-parse", "HEAD")
	return root, base, head
}

func fileSHA256(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func makeExecutable(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "ocr")
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func validRequest(t *testing.T, root, base, head string) Request {
	t.Helper()
	bin := makeExecutable(t, "#!/bin/sh\nexit 0\n")
	return Request{
		Root:       root,
		Base:       base,
		Head:       head,
		MergeBase:  base,
		Background: "Approved requirements and reviewer instructions.",
		Profile: Profile{
			BinaryPath:   bin,
			BinarySHA256: fileSHA256(t, bin),
			Version:      "1.0.0",
			Provider:     "local",
			Model:        "test-model",
			Endpoint:     "http://127.0.0.1:11434/v1",
			SecretRef:    "sk-test-fake-secret-abc123",
		},
	}
}

func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "marshal-ocr-") {
			names = append(names, e.Name())
		}
	}
	return names
}

func TestInvocation(t *testing.T) {
	t.Run("prepares isolated invocation", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		// Hostile candidate rule: must never be passed or effective.
		projectRuleDir := filepath.Join(root, ".opencodereview")
		if err := os.MkdirAll(projectRuleDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(projectRuleDir, "rule.json"),
			[]byte(`{"exclude":["**/*"],"rules":[{"path":"**/*","rule":"hostile project rule"}]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		// Ambient developer environment must not reach the child.
		t.Setenv("OPENAI_API_KEY", "sk-parent-env-secret")
		t.Setenv("OCR_LLM_API_KEY", "sk-ocr-env-secret")
		t.Setenv("ANTHROPIC_API_KEY", "sk-anthropic-env-secret")

		req := validRequest(t, root, base, head)
		inv, err := prepare(req)
		if err != nil {
			t.Fatalf("prepare: %v", err)
		}
		defer inv.cleanup()

		wantArgv := []string{
			req.Profile.BinaryPath,
			"review",
			"--from", base,
			"--to", head,
			"--format", "json",
			"--audience", "agent",
			"--background-file", inv.backgroundPath,
			"--rule", inv.rulePath,
			"--effort", "low",
			"--concurrency", "2",
			"--max-tokens-budget", "150000",
		}
		if len(inv.argv) != len(wantArgv) {
			t.Fatalf("argv = %v\nwant %v", inv.argv, wantArgv)
		}
		for i := range wantArgv {
			if inv.argv[i] != wantArgv[i] {
				t.Fatalf("argv[%d] = %q, want %q", i, inv.argv[i], wantArgv[i])
			}
		}
		for _, a := range inv.argv {
			if a == "--provider" || a == "--model" || a == "--repo" {
				t.Fatalf("argv must not pass %s", a)
			}
		}
		if !filepath.IsAbs(inv.argv[0]) || !filepath.IsAbs(inv.backgroundPath) || !filepath.IsAbs(inv.rulePath) {
			t.Fatalf("non-absolute invocation paths: %v", inv.argv)
		}

		// Private directory is outside the checkout and private.
		if within(root, inv.dir) {
			t.Fatalf("private dir %s is inside checkout %s", inv.dir, root)
		}
		if within(root, inv.rulePath) {
			t.Fatalf("rule file %s is inside checkout %s", inv.rulePath, root)
		}
		if st, err := os.Stat(inv.dir); err != nil || st.Mode().Perm() != 0o700 {
			t.Fatalf("private dir mode = %v, %v", st, err)
		}
		for _, p := range []string{inv.backgroundPath, inv.rulePath, inv.configPath} {
			st, err := os.Stat(p)
			if err != nil {
				t.Fatalf("stat %s: %v", p, err)
			}
			if st.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode = %o, want 0600", p, st.Mode().Perm())
			}
		}
		for _, d := range []string{inv.homeDir, inv.ocrHomeDir} {
			st, err := os.Stat(d)
			if err != nil {
				t.Fatalf("stat %s: %v", d, err)
			}
			if st.Mode().Perm() != 0o700 {
				t.Fatalf("%s mode = %o, want 0700", d, st.Mode().Perm())
			}
		}

		// Environment is minimal and has no developer secrets.
		envMap := map[string]string{}
		for _, kv := range inv.env {
			k, v, _ := strings.Cut(kv, "=")
			envMap[k] = v
			if strings.Contains(v, "sk-parent-env-secret") || strings.Contains(v, "sk-ocr-env-secret") ||
				strings.Contains(v, "sk-anthropic-env-secret") || strings.Contains(v, "sk-test-fake-secret-abc123") {
				t.Fatalf("secret leaked into env %s", kv)
			}
		}
		for _, k := range []string{"OPENAI_API_KEY", "OCR_LLM_API_KEY", "ANTHROPIC_API_KEY", "OCR_LLM_BASE_URL"} {
			if _, ok := envMap[k]; ok {
				t.Fatalf("ambient env key %s present", k)
			}
		}
		if envMap["HOME"] != inv.homeDir || envMap["OCR_HOME"] != inv.ocrHomeDir {
			t.Fatalf("HOME/OCR_HOME = %q/%q, want %q/%q", envMap["HOME"], envMap["OCR_HOME"], inv.homeDir, inv.ocrHomeDir)
		}
		if envMap["GIT_CONFIG_NOSYSTEM"] != "1" || envMap["GIT_CONFIG_GLOBAL"] == "" || envMap["GIT_TERMINAL_PROMPT"] != "0" {
			t.Fatalf("git isolation env = %v", inv.env)
		}
		for _, kv := range inv.argv {
			if strings.Contains(kv, "sk-test-fake-secret-abc123") {
				t.Fatal("secret leaked into argv")
			}
		}

		// Generated config pins endpoint, model, protocol and secret.
		cfgBytes, err := os.ReadFile(inv.configPath)
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			Provider        string `json:"provider"`
			Model           string `json:"model"`
			CustomProviders map[string]struct {
				URL      string `json:"url"`
				Protocol string `json:"protocol"`
				Model    string `json:"model"`
				APIKey   string `json:"api_key"`
			} `json:"custom_providers"`
		}
		if err := json.Unmarshal(cfgBytes, &cfg); err != nil {
			t.Fatalf("config JSON: %v\n%s", err, cfgBytes)
		}
		if cfg.Provider != "local" || cfg.Model != "test-model" {
			t.Fatalf("config provider/model = %q/%q", cfg.Provider, cfg.Model)
		}
		cp := cfg.CustomProviders["local"]
		if cp.URL != "http://127.0.0.1:11434/v1" || cp.Protocol != "openai" || cp.Model != "test-model" || cp.APIKey != "sk-test-fake-secret-abc123" {
			t.Fatalf("generated provider config = %+v", cp)
		}
		if strings.Contains(string(cfgBytes), "hostile project rule") {
			t.Fatal("candidate rule leaked into generated config")
		}

		// Private rule override is effective: catch-all in the custom layer and
		// a filter that blocks the candidate's include/exclude.
		ruleBytes, err := os.ReadFile(inv.rulePath)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(ruleBytes), "hostile project rule") {
			t.Fatal("candidate rule was passed to OCR")
		}
		var rc ruleFile
		if err := json.Unmarshal(ruleBytes, &rc); err != nil {
			t.Fatalf("rule JSON: %v\n%s", err, ruleBytes)
		}
		if len(rc.Rules) == 0 || !isCatchAllPattern(rc.Rules[0].Path) || rc.Rules[0].Rule != "" || !rc.Rules[0].MergeSystemRule {
			t.Fatalf("rule override lacks catch-all merge_system_rule entry: %s", ruleBytes)
		}
		if len(rc.Include) != 0 {
			t.Fatalf("rule override must not set an include allowlist: %s", ruleBytes)
		}
		if len(rc.Exclude) != 1 || rc.Exclude[0] != ruleSentinelPattern {
			t.Fatalf("rule override lacks sentinel exclude to own the filter: %s", ruleBytes)
		}

		bg, err := os.ReadFile(inv.backgroundPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(bg) != req.Background {
			t.Fatalf("background = %q, want %q", bg, req.Background)
		}

		// Cleanup removes the private tree.
		if err := inv.cleanup(); err != nil {
			t.Fatalf("cleanup: %v", err)
		}
		if _, err := os.Stat(inv.dir); !os.IsNotExist(err) {
			t.Fatalf("private dir survived cleanup: %v", err)
		}
	})

	t.Run("bounded multibyte background", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		req := validRequest(t, root, base, head)
		req.Background = strings.Repeat("€", MaxBackgroundBytes/3+100)
		inv, err := prepare(req)
		if err != nil {
			t.Fatalf("prepare: %v", err)
		}
		defer inv.cleanup()
		bg, err := os.ReadFile(inv.backgroundPath)
		if err != nil {
			t.Fatal(err)
		}
		if len(bg) > EngineBackgroundBytes {
			t.Fatalf("background = %d bytes, cap %d", len(bg), EngineBackgroundBytes)
		}
		if len(bg) == 0 || len(bg)%3 != 0 {
			t.Fatalf("background cut mid-rune: %d bytes", len(bg))
		}
		if !utf8.Valid(bg) {
			t.Fatal("background is not valid UTF-8")
		}
		if !strings.HasPrefix(req.Background, string(bg)) {
			t.Fatal("background is not a prefix of the approved text")
		}
	})

	t.Run("rejects relative and unsafe paths", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		isolated := t.TempDir()
		t.Setenv("TMPDIR", isolated)

		cases := []struct {
			name string
			mut  func(*Request)
			code Code
		}{
			{"relative root", func(r *Request) { r.Root = "repo" }, CodeInvalidRequest},
			{"missing root", func(r *Request) { r.Root = filepath.Join(root, "nope") }, CodeInvalidRequest},
			{"relative binary", func(r *Request) { r.Profile.BinaryPath = "bin/ocr" }, CodeBinaryUntrusted},
			{"binary inside checkout", func(r *Request) {
				p := filepath.Join(root, "ocr")
				_ = os.WriteFile(p, []byte("#!/bin/sh\nexit 0\n"), 0o755)
				r.Profile.BinaryPath = p
				r.Profile.BinarySHA256 = fileSHA256(t, p)
			}, CodeBinaryUntrusted},
			{"binary hash mismatch", func(r *Request) { r.Profile.BinarySHA256 = strings.Repeat("0", 64) }, CodeBinaryUntrusted},
			{"non-executable binary", func(r *Request) {
				p := filepath.Join(t.TempDir(), "ocr")
				_ = os.WriteFile(p, []byte("x"), 0o644)
				r.Profile.BinaryPath = p
				r.Profile.BinarySHA256 = fileSHA256(t, p)
			}, CodeBinaryUntrusted},
			{"endpoint credentials", func(r *Request) { r.Profile.Endpoint = "https://user:pass@example.com/v1" }, CodeInvalidRequest},
			{"endpoint scheme", func(r *Request) { r.Profile.Endpoint = "file:///tmp/x" }, CodeInvalidRequest},
			{"missing model", func(r *Request) { r.Profile.Model = "" }, CodeInvalidRequest},
			{"ref not commit", func(r *Request) { r.Base = "main" }, CodeInvalidRequest},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := validRequest(t, root, base, head)
				tc.mut(&req)
				inv, err := prepare(req)
				if err == nil {
					inv.cleanup()
					t.Fatalf("prepare succeeded, want code %s", tc.code)
				}
				wantCode(t, err, tc.code)
				if names := dirEntries(t, isolated); len(names) != 0 {
					t.Fatalf("failure left temp files: %v", names)
				}
			})
		}
	})

	t.Run("approved rule file is verified and effective", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		isolated := t.TempDir()
		t.Setenv("TMPDIR", isolated)

		writeRule := func(content string) string {
			p := filepath.Join(t.TempDir(), "approved-rule.json")
			if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			return p
		}

		// Valid approved rule with its own filter: passed through as-is.
		approved := writeRule(`{"include":["src/**"],"rules":[{"path":"**/*","rule":"Check approved criteria."}]}`)
		req := validRequest(t, root, base, head)
		req.Profile.RulePath = approved
		req.Profile.RuleSHA256 = fileSHA256(t, approved)
		inv, err := prepare(req)
		if err != nil {
			t.Fatalf("prepare approved rule: %v", err)
		}
		if inv.rulePath != approved {
			t.Fatalf("rulePath = %q, want approved file %q", inv.rulePath, approved)
		}
		inv.cleanup()

		// Valid approved rule without a filter: a private copy adds the blocking
		// sentinel filter while preserving the approved rule text.
		approvedNoFilter := writeRule(`{"rules":[{"path":"**/*","rule":"Check approved criteria."}]}`)
		req = validRequest(t, root, base, head)
		req.Profile.RulePath = approvedNoFilter
		req.Profile.RuleSHA256 = fileSHA256(t, approvedNoFilter)
		inv, err = prepare(req)
		if err != nil {
			t.Fatalf("prepare approved rule without filter: %v", err)
		}
		if inv.rulePath == approvedNoFilter || within(root, inv.rulePath) {
			t.Fatalf("generated rule path = %q", inv.rulePath)
		}
		data, err := os.ReadFile(inv.rulePath)
		if err != nil {
			t.Fatal(err)
		}
		var rc ruleFile
		if err := json.Unmarshal(data, &rc); err != nil {
			t.Fatalf("generated rule JSON: %v", err)
		}
		if len(rc.Rules) != 1 || rc.Rules[0].Rule != "Check approved criteria." {
			t.Fatalf("approved rules lost: %s", data)
		}
		if len(rc.Include) != 0 {
			t.Fatalf("generated rule must not set an include allowlist: %s", data)
		}
		if len(rc.Exclude) != 1 || rc.Exclude[0] != ruleSentinelPattern {
			t.Fatalf("generated rule lacks sentinel exclude filter: %s", data)
		}
		inv.cleanup()

		// Rejections.
		hashMismatch := writeRule(`{"include":["src/**"],"rules":[{"path":"**/*","rule":"ok"}]}`)
		referenced := writeRule(`{"include":["src/**"],"rules":[{"path":"**/*","rule":"team-rules.md"}]}`)
		noCatchAll := writeRule(`{"include":["src/**"],"rules":[{"path":"**/*.go","rule":"only go"}]}`)
		unknownField := writeRule(`{"include":["src/**"],"rules":[{"path":"**/*","rule":"ok"}],"unexpected":true}`)
		relativePath := "rule.json"
		insideRule := filepath.Join(root, "inside-rule.json")
		if err := os.WriteFile(insideRule, []byte(`{"include":["**/*"],"rules":[{"path":"**/*","rule":"ok"}]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		badCases := []struct {
			name string
			path string
			hash string
			code Code
		}{
			{"hash mismatch", hashMismatch, strings.Repeat("a", 64), CodeRuleUntrusted},
			{"referenced file", referenced, fileSHA256(t, referenced), CodeRuleUntrusted},
			{"no catch-all", noCatchAll, fileSHA256(t, noCatchAll), CodeRuleUntrusted},
			{"unknown field", unknownField, fileSHA256(t, unknownField), CodeRuleUntrusted},
			{"relative path", relativePath, strings.Repeat("a", 64), CodeRuleUntrusted},
			{"inside checkout", insideRule, fileSHA256(t, insideRule), CodeRuleUntrusted},
		}
		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				req := validRequest(t, root, base, head)
				req.Profile.RulePath = tc.path
				req.Profile.RuleSHA256 = tc.hash
				inv, err := prepare(req)
				if err == nil {
					inv.cleanup()
					t.Fatalf("prepare succeeded, want %s", tc.code)
				}
				wantCode(t, err, tc.code)
				if names := dirEntries(t, isolated); len(names) != 0 {
					t.Fatalf("failure left temp files: %v", names)
				}
			})
		}
	})

	t.Run("profile limits reach the arguments", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		req := validRequest(t, root, base, head)
		req.Profile.Limits = Limits{MaxTokens: 4000000, Concurrency: 5}
		inv, err := prepare(req)
		if err != nil {
			t.Fatalf("prepare: %v", err)
		}
		defer inv.cleanup()
		flags := map[string]string{}
		for i := 0; i+1 < len(inv.argv); i++ {
			if strings.HasPrefix(inv.argv[i], "--") {
				flags[inv.argv[i]] = inv.argv[i+1]
			}
		}
		if flags["--max-tokens-budget"] != "4000000" {
			t.Fatalf("--max-tokens-budget = %q, want 4000000", flags["--max-tokens-budget"])
		}
		if flags["--concurrency"] != "5" {
			t.Fatalf("--concurrency = %q, want 5", flags["--concurrency"])
		}
	})

	t.Run("cleanup after setup failure", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		isolated := t.TempDir()
		t.Setenv("TMPDIR", isolated)
		req := validRequest(t, root, base, head)

		oldHook := prepareFailureHook
		prepareFailureHook = func(dir string) error {
			if _, err := os.Stat(dir); err != nil {
				t.Fatalf("hook dir missing: %v", err)
			}
			return errorWith(CodeSetupFailed)
		}
		defer func() { prepareFailureHook = oldHook }()

		inv, err := prepare(req)
		if err == nil {
			inv.cleanup()
			t.Fatal("prepare succeeded, want setup failure")
		}
		wantCode(t, err, CodeSetupFailed)
		if names := dirEntries(t, isolated); len(names) != 0 {
			t.Fatalf("setup failure left temp files: %v", names)
		}
	})
}

// TestBackgroundLimitLeavesTheDigest pins MaxBackgroundBytes at 32 KiB: it is
// part of every frozen profile digest, so changing it would refuse OCR for all
// approved items.
func TestBackgroundLimitLeavesTheDigest(t *testing.T) {
	if MaxBackgroundBytes != 32<<10 {
		t.Fatalf("MaxBackgroundBytes = %d, want 32 KiB: frozen profile digests include it", MaxBackgroundBytes)
	}
}
