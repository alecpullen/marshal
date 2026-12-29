package ocr

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// runOCRTestHelper is the fake OCR binary used by TestRun. TestMain routes any
// invocation whose first argument is "review" here instead of running tests.
func runOCRTestHelper(args []string) int {
	bgPath := helperFlag(args, "--background-file")
	data, err := os.ReadFile(bgPath)
	if err != nil {
		return 2
	}
	directive := strings.TrimSpace(string(data))
	switch {
	case directive == "helper:ok":
		helperWriteComplete(args, "")
		return 0
	case strings.HasPrefix(directive, "helper:args:"):
		path := strings.TrimPrefix(directive, "helper:args:")
		if err := os.WriteFile(path, []byte(strings.Join(args, "\n")), 0o600); err != nil {
			return 2
		}
		helperWriteComplete(args, "")
		return 0
	case directive == "helper:secret":
		_, _ = os.Stderr.WriteString("OPENAI_API_KEY=sk-helper-secret-value-123\n")
		helperWriteComplete(args, "sk-helper-secret-value-123")
		return 0
	case directive == "helper:failed":
		helperWriteFailed(args)
		return 1
	case directive == "helper:exit2":
		_, _ = os.Stderr.WriteString("fatal: OPENAI_API_KEY=sk-helper-secret-value-123\n")
		return 2
	case directive == "helper:stdout-overflow":
		chunk := strings.Repeat("x", 4096)
		for i := 0; i < 16; i++ {
			_, _ = os.Stdout.WriteString(chunk)
		}
		time.Sleep(5 * time.Second)
		return 1
	case directive == "helper:stderr-overflow":
		chunk := strings.Repeat("y", 4096)
		for i := 0; i < 16; i++ {
			_, _ = os.Stderr.WriteString(chunk)
		}
		time.Sleep(5 * time.Second)
		return 1
	case strings.HasPrefix(directive, "helper:sleep:"):
		pidFile := strings.TrimPrefix(directive, "helper:sleep:")
		child := exec.Command("sleep", "30")
		if err := child.Start(); err != nil {
			return 2
		}
		if err := os.WriteFile(pidFile, []byte(strconv.Itoa(child.Process.Pid)), 0o600); err != nil {
			return 2
		}
		time.Sleep(5 * time.Second)
		return 0
	case directive == "helper:mutate":
		_ = os.WriteFile("dirty.txt", []byte("mutated by ocr\n"), 0o644)
		helperWriteComplete(args, "")
		return 0
	}
	_, _ = os.Stderr.WriteString("unknown helper directive\n")
	return 2
}

func helperFlag(args []string, name string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == name {
			return args[i+1]
		}
	}
	return ""
}

func helperIdentity(args []string) (from, to, mergeBase, provider, model string) {
	from = helperFlag(args, "--from")
	to = helperFlag(args, "--to")
	mergeBase = from
	if out, err := exec.Command("git", "merge-base", from, to).Output(); err == nil {
		if v := strings.TrimSpace(string(out)); v != "" {
			mergeBase = v
		}
	}
	provider, model = "local", "test-model"
	if oh := os.Getenv("OCR_HOME"); oh != "" {
		if data, err := os.ReadFile(filepath.Join(oh, "config.json")); err == nil {
			var cfg struct {
				Provider string `json:"provider"`
				Model    string `json:"model"`
			}
			if json.Unmarshal(data, &cfg) == nil {
				if cfg.Provider != "" {
					provider = cfg.Provider
				}
				if cfg.Model != "" {
					model = cfg.Model
				}
			}
		}
	}
	return from, to, mergeBase, provider, model
}

func helperWriteComplete(args []string, secretEcho string) {
	from, to, mergeBase, provider, model := helperIdentity(args)
	comments := []map[string]any{}
	if secretEcho != "" {
		comments = append(comments, map[string]any{
			"path":       "app/main.go",
			"content":    "leaked OPENAI_API_KEY=" + secretEcho + " here",
			"start_line": 1,
			"end_line":   1,
			"category":   "bug",
			"severity":   "high",
		})
	}
	doc := map[string]any{
		"status": "complete",
		"llm":    map[string]any{"provider": provider, "model": model},
		"summary": map[string]any{
			"files_reviewed": 1,
			"comments":       len(comments),
			"total_tokens":   15,
			"input_tokens":   10,
			"output_tokens":  5,
			"elapsed":        "0s",
		},
		"comments":   comments,
		"session_id": "run-helper",
		"manifest": map[string]any{
			"schema_version": "ocr.run-manifest/v1",
			"run_id":         "run-helper",
			"operation":      "review",
			"terminal_state": "complete",
			"input": map[string]any{
				"mode":           "range",
				"requested_from": from,
				"requested_head": to,
				"resolved_base":  mergeBase,
				"resolved_head":  to,
				"exact_range":    mergeBase + ".." + to,
			},
			"execution": map[string]any{
				"ocr_version":            "1.0.0",
				"provider":               provider,
				"model":                  model,
				"configured_concurrency": 2,
			},
			"coverage": map[string]any{
				"selected":  []map[string]any{{"item_id": "item-1", "path": "app/main.go"}},
				"completed": []map[string]any{{"item_id": "item-1", "path": "app/main.go"}},
				"reused":    []map[string]any{},
				"failed":    []map[string]any{},
				"waived":    []map[string]any{},
				"excluded":  []map[string]any{},
			},
			"elapsed_ms": 10,
		},
	}
	_ = json.NewEncoder(os.Stdout).Encode(doc)
}

func helperWriteFailed(args []string) {
	from, to, mergeBase, provider, model := helperIdentity(args)
	doc := map[string]any{
		"status": "failed",
		"llm":    map[string]any{"provider": provider, "model": model},
		"summary": map[string]any{
			"files_reviewed": 0,
			"comments":       0,
			"total_tokens":   5,
			"input_tokens":   5,
			"output_tokens":  0,
			"elapsed":        "0s",
		},
		"comments":   []map[string]any{},
		"session_id": "run-helper-failed",
		"manifest": map[string]any{
			"schema_version": "ocr.run-manifest/v1",
			"run_id":         "run-helper-failed",
			"operation":      "review",
			"terminal_state": "failed",
			"input": map[string]any{
				"mode":           "range",
				"requested_from": from,
				"requested_head": to,
				"resolved_base":  mergeBase,
				"resolved_head":  to,
				"exact_range":    mergeBase + ".." + to,
			},
			"execution": map[string]any{
				"ocr_version": "1.0.0",
				"provider":    provider,
				"model":       model,
			},
			"coverage": map[string]any{
				"selected":  []map[string]any{{"item_id": "item-1", "path": "app/main.go"}},
				"completed": []map[string]any{},
				"reused":    []map[string]any{},
				"failed":    []map[string]any{{"item_id": "item-1", "path": "app/main.go", "classification": "timeout", "reason": "task timed out"}},
				"waived":    []map[string]any{},
				"excluded":  []map[string]any{},
			},
			"run_failure": map[string]any{"classification": "timeout", "reason": "deadline exceeded"},
			"elapsed_ms":  20,
		},
	}
	_ = json.NewEncoder(os.Stdout).Encode(doc)
}

var (
	testExeOnce sync.Once
	testExePath string
	testExeHash string
)

func testExecutable(t *testing.T) (string, string) {
	t.Helper()
	testExeOnce.Do(func() {
		p, err := os.Executable()
		if err != nil {
			return
		}
		testExePath = p
		testExeHash = fileSHA256NoT(p)
	})
	if testExePath == "" {
		t.Fatal("could not resolve test executable")
	}
	return testExePath, testExeHash
}

func fileSHA256NoT(path string) string {
	sum, err := sha256File(path)
	if err != nil {
		return ""
	}
	return sum
}

func helperRunRequest(t *testing.T, root, base, head, background string) Request {
	t.Helper()
	exe, hash := testExecutable(t)
	return Request{
		Root:       root,
		Base:       base,
		Head:       head,
		MergeBase:  base,
		Background: background,
		Profile: Profile{
			BinaryPath:   exe,
			BinarySHA256: hash,
			Version:      "1.0.0",
			Provider:     "local",
			Model:        "test-model",
			Endpoint:     "http://127.0.0.1:11434/v1",
			SecretRef:    "sk-helper-secret-value-123",
		},
	}
}

func waitForFile(t *testing.T, path string, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
			return strings.TrimSpace(string(data))
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("file %s did not appear within %s", path, timeout)
	return ""
}

// TestRunnerUsesProfileTimeout checks that an unset Runner.Deadline takes the
// request profile's resolved timeout (and that an explicit Deadline still wins).
func TestRunnerUsesProfileTimeout(t *testing.T) {
	req := Request{Profile: Profile{Limits: Limits{Timeout: 2 * time.Minute}}}
	if got := (&Runner{}).effectiveDeadline(req); got != 2*time.Minute {
		t.Fatalf("effectiveDeadline = %s, want 2m from the profile", got)
	}
	if got := (&Runner{}).effectiveDeadline(Request{}); got != MaxWallTime {
		t.Fatalf("effectiveDeadline with no limits = %s, want %s", got, MaxWallTime)
	}
	if got := (&Runner{Deadline: 30 * time.Second}).effectiveDeadline(req); got != 30*time.Second {
		t.Fatalf("effectiveDeadline = %s, want the runner Deadline 30s", got)
	}

	// A profile with a valid timeout reaches a real run end to end: one minute
	// is the smallest valid timeout, and the helper finishes well within it.
	root, base, head := makeTestRepo(t)
	isolated := t.TempDir()
	t.Setenv("TMPDIR", isolated)
	runReq := helperRunRequest(t, root, base, head, "helper:ok")
	runReq.Profile.Limits = Limits{Timeout: time.Minute}
	res, err := (&Runner{}).Run(context.Background(), runReq)
	if err != nil {
		t.Fatalf("Run with a profile timeout: %v", err)
	}
	if res.State != StateComplete {
		t.Fatalf("state = %q, want complete", res.State)
	}
}

func TestRun(t *testing.T) {
	t.Run("decodes result and preserves arguments", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		isolated := t.TempDir()
		t.Setenv("TMPDIR", isolated)
		argsFile := filepath.Join(isolated, "args.txt")
		req := helperRunRequest(t, root, base, head, "helper:args:"+argsFile)

		res, err := (&Runner{Deadline: 5 * time.Second}).Run(context.Background(), req)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.State != StateComplete || res.Coverage.Selected != 1 {
			t.Fatalf("result = %+v", res)
		}
		raw, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Split(string(raw), "\n")
		wantPrefix := []string{
			req.Profile.BinaryPath,
			"review",
			"--from", base,
			"--to", head,
			"--format", "json",
			"--audience", "agent",
			"--background-file",
		}
		if len(got) != 20 {
			t.Fatalf("received %d args: %v", len(got), got)
		}
		for i, w := range wantPrefix {
			if got[i] != w {
				t.Fatalf("arg[%d] = %q, want %q", i, got[i], w)
			}
		}
		if !filepath.IsAbs(got[11]) || !filepath.IsAbs(got[13]) {
			t.Fatalf("non-absolute paths in argv: %v", got)
		}
		if got[12] != "--rule" || got[14] != "--effort" || got[15] != "low" ||
			got[16] != "--concurrency" || got[17] != "2" ||
			got[18] != "--max-tokens-budget" || got[19] != "150000" {
			t.Fatalf("unexpected flags: %v", got)
		}
		if leftovers := dirEntries(t, isolated); len(leftovers) != 0 {
			t.Fatalf("private dirs left after run: %v", leftovers)
		}
	})

	t.Run("nonzero exit with failed JSON", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		isolated := t.TempDir()
		t.Setenv("TMPDIR", isolated)
		req := helperRunRequest(t, root, base, head, "helper:failed")
		res, err := (&Runner{Deadline: 5 * time.Second}).Run(context.Background(), req)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if res.State != StateFailed || res.ReasonCode != CodeTimeout || res.Coverage.Failed != 1 {
			t.Fatalf("result = %+v", res)
		}
		if leftovers := dirEntries(t, isolated); len(leftovers) != 0 {
			t.Fatalf("private dirs left after run: %v", leftovers)
		}
	})

	t.Run("nonzero exit without JSON is a typed failure", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		isolated := t.TempDir()
		t.Setenv("TMPDIR", isolated)
		req := helperRunRequest(t, root, base, head, "helper:exit2")
		res, err := (&Runner{Deadline: 5 * time.Second}).Run(context.Background(), req)
		wantCode(t, err, CodeExitFailure)
		if res.State != StateUnavailable {
			t.Fatalf("state = %q, want unavailable", res.State)
		}
		if strings.Contains(err.Error(), "sk-helper-secret-value-123") {
			t.Fatalf("stderr secret leaked into error: %v", err)
		}
		if leftovers := dirEntries(t, isolated); len(leftovers) != 0 {
			t.Fatalf("private dirs left after run: %v", leftovers)
		}
	})

	t.Run("stderr redaction and secret echoes", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		isolated := t.TempDir()
		t.Setenv("TMPDIR", isolated)
		req := helperRunRequest(t, root, base, head, "helper:secret")
		res, err := (&Runner{Deadline: 5 * time.Second}).Run(context.Background(), req)
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if len(res.Findings) != 1 {
			t.Fatalf("findings = %+v", res.Findings)
		}
		if strings.Contains(res.Findings[0].Explanation, "sk-helper-secret-value-123") {
			t.Fatalf("secret survived in evidence: %q", res.Findings[0].Explanation)
		}
		if strings.Contains(res.Findings[0].Explanation, "OPENAI_API_KEY") {
			// The key name may remain; its value must not.
			t.Logf("explanation = %q", res.Findings[0].Explanation)
		}
		if leftovers := dirEntries(t, isolated); len(leftovers) != 0 {
			t.Fatalf("private dirs left after run: %v", leftovers)
		}
	})

	t.Run("stdout cap terminates process", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		isolated := t.TempDir()
		t.Setenv("TMPDIR", isolated)
		req := helperRunRequest(t, root, base, head, "helper:stdout-overflow")
		start := time.Now()
		res, err := (&Runner{Deadline: 5 * time.Second, StdoutLimit: 512, StderrLimit: 512}).Run(context.Background(), req)
		wantCode(t, err, CodeOutputLimit)
		if res.State != StateUnavailable || !res.Truncated {
			t.Fatalf("result = %+v", res)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("stdout overflow was not terminated promptly: %s", elapsed)
		}
		if leftovers := dirEntries(t, isolated); len(leftovers) != 0 {
			t.Fatalf("private dirs left after overflow: %v", leftovers)
		}
	})

	t.Run("stderr cap terminates process", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		isolated := t.TempDir()
		t.Setenv("TMPDIR", isolated)
		req := helperRunRequest(t, root, base, head, "helper:stderr-overflow")
		start := time.Now()
		res, err := (&Runner{Deadline: 5 * time.Second, StdoutLimit: 512, StderrLimit: 512}).Run(context.Background(), req)
		wantCode(t, err, CodeOutputLimit)
		if res.State != StateUnavailable || !res.Truncated {
			t.Fatalf("result = %+v", res)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("stderr overflow was not terminated promptly: %s", elapsed)
		}
		if leftovers := dirEntries(t, isolated); len(leftovers) != 0 {
			t.Fatalf("private dirs left after overflow: %v", leftovers)
		}
	})

	t.Run("timeout terminates descendant", func(t *testing.T) {
		if !platformSupported() {
			t.Skip("platform process groups unsupported")
		}
		root, base, head := makeTestRepo(t)
		isolated := t.TempDir()
		t.Setenv("TMPDIR", isolated)
		pidFile := filepath.Join(isolated, "descendant.pid")
		req := helperRunRequest(t, root, base, head, "helper:sleep:"+pidFile)
		start := time.Now()
		res, err := (&Runner{Deadline: 1 * time.Second}).Run(context.Background(), req)
		wantCode(t, err, CodeTimeout)
		if res.State != StateUnavailable {
			t.Fatalf("state = %q, want unavailable", res.State)
		}
		if elapsed := time.Since(start); elapsed > 5*time.Second {
			t.Fatalf("timeout did not terminate promptly: %s", elapsed)
		}
		pidStr, err := os.ReadFile(pidFile)
		if err != nil {
			t.Fatalf("helper did not record descendant pid: %v", err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(pidStr)))
		if err != nil {
			t.Fatalf("pid file = %q", pidStr)
		}
		deadline := time.Now().Add(2 * time.Second)
		for {
			if !processAlive(pid) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("descendant pid %d survived timeout", pid)
			}
			time.Sleep(20 * time.Millisecond)
		}
		if leftovers := dirEntries(t, isolated); len(leftovers) != 0 {
			t.Fatalf("private dirs left after timeout: %v", leftovers)
		}
	})

	t.Run("cancellation terminates and cleans up", func(t *testing.T) {
		if !platformSupported() {
			t.Skip("platform process groups unsupported")
		}
		root, base, head := makeTestRepo(t)
		isolated := t.TempDir()
		t.Setenv("TMPDIR", isolated)
		pidFile := filepath.Join(isolated, "cancel.pid")
		req := helperRunRequest(t, root, base, head, "helper:sleep:"+pidFile)

		ctx, cancel := context.WithCancel(context.Background())
		type outcome struct {
			res Result
			err error
		}
		done := make(chan outcome, 1)
		go func() {
			res, err := (&Runner{Deadline: 30 * time.Second}).Run(ctx, req)
			done <- outcome{res, err}
		}()
		pidStr := waitForFile(t, pidFile, 5*time.Second)
		cancel()
		select {
		case out := <-done:
			wantCode(t, out.err, CodeCancelled)
			if out.res.State != StateUnavailable {
				t.Fatalf("state = %q, want unavailable", out.res.State)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Run did not return after cancellation")
		}
		pid, err := strconv.Atoi(pidStr)
		if err != nil {
			t.Fatalf("pid = %q", pidStr)
		}
		deadline := time.Now().Add(2 * time.Second)
		for {
			if !processAlive(pid) {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("descendant pid %d survived cancellation", pid)
			}
			time.Sleep(20 * time.Millisecond)
		}
		if leftovers := dirEntries(t, isolated); len(leftovers) != 0 {
			t.Fatalf("private dirs left after cancellation: %v", leftovers)
		}
	})

	t.Run("dirty checkout and wrong head are rejected", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		isolated := t.TempDir()
		t.Setenv("TMPDIR", isolated)
		req := helperRunRequest(t, root, base, head, "helper:ok")
		if err := os.WriteFile(filepath.Join(root, "untracked.txt"), []byte("dirty\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := (&Runner{Deadline: 5 * time.Second}).Run(context.Background(), req)
		wantCode(t, err, CodeDirtyCheckout)
		if leftovers := dirEntries(t, isolated); len(leftovers) != 0 {
			t.Fatalf("private dirs left after dirty rejection: %v", leftovers)
		}
		_ = os.Remove(filepath.Join(root, "untracked.txt"))

		wrong := helperRunRequest(t, root, base, head, "helper:ok")
		wrong.Head = testOther
		_, err = (&Runner{Deadline: 5 * time.Second}).Run(context.Background(), wrong)
		wantCode(t, err, CodeWrongHead)
		if leftovers := dirEntries(t, isolated); len(leftovers) != 0 {
			t.Fatalf("private dirs left after head rejection: %v", leftovers)
		}
	})

	t.Run("busy without queuing", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		isolated := t.TempDir()
		t.Setenv("TMPDIR", isolated)
		req := helperRunRequest(t, root, base, head, "helper:ok")
		activeOCRRuns.Store(int32(MaxHostRuns))
		defer activeOCRRuns.Store(0)
		res, err := (&Runner{Deadline: 5 * time.Second}).Run(context.Background(), req)
		wantCode(t, err, CodeBusy)
		if res.State != StateUnavailable {
			t.Fatalf("state = %q, want unavailable", res.State)
		}
		if leftovers := dirEntries(t, isolated); len(leftovers) != 0 {
			t.Fatalf("busy rejection left temp files: %v", leftovers)
		}
	})

	t.Run("checkout mutation is detected after run", func(t *testing.T) {
		root, base, head := makeTestRepo(t)
		isolated := t.TempDir()
		t.Setenv("TMPDIR", isolated)
		req := helperRunRequest(t, root, base, head, "helper:mutate")
		res, err := (&Runner{Deadline: 5 * time.Second}).Run(context.Background(), req)
		wantCode(t, err, CodeDirtyCheckout)
		if res.State != StateUnavailable {
			t.Fatalf("state = %q, want unavailable", res.State)
		}
		if leftovers := dirEntries(t, isolated); len(leftovers) != 0 {
			t.Fatalf("private dirs left after mutation: %v", leftovers)
		}
	})
}

// TestRunRetainsSessionWhenComparisonRestoreFails covers a bad retained
// artifact: the comparison is unavailable with the refusal's own reason code,
// and the current session is still retained so history heals.
func TestRunRetainsSessionWhenComparisonRestoreFails(t *testing.T) {
	root := historyRoot(t)
	clock := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	h := &History{Dir: t.TempDir(), Now: func() time.Time { return clock }}
	scope := historyScope(root, "item-1", 1, 'a')
	scopeDir, _, err := h.scopeDir(scope)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(scopeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.jsonl")
	if err := os.WriteFile(outside, []byte(secretLine(root, "sess-link")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(scopeDir, "sess-link.jsonl")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	home := t.TempDir()
	writeHistorySession(t, home, root, "sess-new", root)
	req := Request{History: h, Scope: scope}
	res := Result{State: StateComplete, SessionID: "sess-new"}
	inv := &invocation{ocrHomeDir: home, root: root}
	(&Runner{}).retainAndCompare(context.Background(), req, inv, &res)
	if res.Comparison == nil || res.Comparison.State != "unavailable" || res.Comparison.ReasonCode != "unsafe_path" {
		t.Fatalf("comparison = %+v, want unavailable unsafe_path", res.Comparison)
	}
	if st, err := os.Stat(filepath.Join(scopeDir, "sess-new.jsonl")); err != nil || !st.Mode().IsRegular() {
		t.Fatalf("current session was not retained: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(scopeDir, "sess-link.jsonl")); !os.IsNotExist(err) {
		t.Fatalf("bad retained artifact survived retention: %v", err)
	}
}

// TestRunLiveCompatibility is opt-in. It drives a real OCR build against a
// disposable repository and a local fixture provider; ordinary tests skip it
// unless MARSHAL_OCR_LIVE_TEST=1 (see docs/factory-ocr/compatibility.md).
func TestRunLiveCompatibility(t *testing.T) {
	if os.Getenv("MARSHAL_OCR_LIVE_TEST") != "1" {
		t.Skip("opt-in: set MARSHAL_OCR_LIVE_TEST=1 with a local fixture provider and disposable repository")
	}
	req := Request{
		Root:       os.Getenv("MARSHAL_OCR_ROOT"),
		Base:       os.Getenv("MARSHAL_OCR_BASE"),
		Head:       os.Getenv("MARSHAL_OCR_HEAD"),
		MergeBase:  os.Getenv("MARSHAL_OCR_MERGE_BASE"),
		Background: os.Getenv("MARSHAL_OCR_BACKGROUND"),
		Profile: Profile{
			BinaryPath:   os.Getenv("MARSHAL_OCR_BINARY"),
			BinarySHA256: os.Getenv("MARSHAL_OCR_BINARY_SHA256"),
			Version:      os.Getenv("MARSHAL_OCR_VERSION"),
			Provider:     os.Getenv("MARSHAL_OCR_PROVIDER"),
			Model:        os.Getenv("MARSHAL_OCR_MODEL"),
			Endpoint:     os.Getenv("MARSHAL_OCR_ENDPOINT"),
			SecretRef:    os.Getenv("MARSHAL_OCR_SECRET"),
			RulePath:     os.Getenv("MARSHAL_OCR_RULE"),
			RuleSHA256:   os.Getenv("MARSHAL_OCR_RULE_SHA256"),
		},
	}
	res, err := (&Runner{Deadline: 2 * time.Minute}).Run(context.Background(), req)
	if err != nil {
		t.Fatalf("live Run: %v", err)
	}
	t.Logf("state=%s coverage=%+v findings=%d usage=%+v", res.State, res.Coverage, len(res.Findings), res.Usage)
}
