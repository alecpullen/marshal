package verification

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// verificationRunnerFixture is a throwaway git repository with a base commit
// and one committed candidate change, plus a profile script outside the project
// tree so a candidate cannot replace the executable.
type verificationRunnerFixture struct {
	root    string
	base    string
	head    string
	tree    string
	profile Profile
	desc    Descriptor
}

func verificationGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func newVerificationRunnerFixture(t *testing.T, script string) *verificationRunnerFixture {
	t.Helper()
	root := t.TempDir()
	verificationGit(t, root, "init", "-q")
	verificationGit(t, root, "config", "user.email", "verify@example.invalid")
	verificationGit(t, root, "config", "user.name", "verify")
	if err := os.WriteFile(filepath.Join(root, "tracked.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	verificationGit(t, root, "add", "-A")
	verificationGit(t, root, "commit", "-qm", "base")
	f := &verificationRunnerFixture{root: root}
	f.base = verificationGit(t, root, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(root, "candidate.txt"), []byte("candidate-v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "tracked.txt"), []byte("candidate\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	verificationGit(t, root, "add", "-A")
	verificationGit(t, root, "commit", "-qm", "candidate")
	f.head = verificationGit(t, root, "rev-parse", "HEAD")
	f.tree = verificationGit(t, root, "rev-parse", "HEAD^{tree}")

	scriptDir := t.TempDir()
	scriptPath := filepath.Join(scriptDir, "check.sh")
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	f.profile = Profile{
		Name:           "test-profile",
		Argv:           []string{scriptPath},
		Projects:       []string{root},
		TimeoutSeconds: 30,
		Capability:     CapabilityIsolatedCheckout,
	}
	desc, err := Describe(f.profile, HostLookup)
	if err != nil {
		t.Fatalf("Describe profile: %v", err)
	}
	f.desc = desc
	return f
}

func (f *verificationRunnerFixture) input(desc Descriptor, tempRoot string) RunInput {
	return RunInput{
		Catalog:          Catalog{f.profile},
		Executor:         &IsolatedExecutor{Backend: "restricted", TempRoot: tempRoot},
		ProjectRoot:      f.root,
		ItemID:           "item-1",
		EffectID:         "publish-1",
		ApprovalRevision: 3,
		Phase:            "prepublish",
		ProfileDigest:    desc.Digest,
		BaseSHA:          f.base,
		HeadSHA:          f.head,
		TreeSHA:          f.tree,
	}
}

// TestVerificationRunner covers plan 1 task 2's isolated runner: the exact
// committed candidate and base, the original dirty worktree untouched, test
// versus setup failure, cancellation and timeout, bounded logs, missing
// capability, profile/executable change and local fixture communication without
// ambient credentials.
func TestVerificationRunner(t *testing.T) {
	t.Run("exact committed candidate and base", func(t *testing.T) {
		f := newVerificationRunnerFixture(t, `#!/bin/sh
set -eu
echo "head=$(git rev-parse HEAD)"
echo "tree=$(git rev-parse 'HEAD^{tree}')"
echo "base=$MARSHAL_CHECK_BASE"
cat candidate.txt
echo written > checkout-only.txt
`)
		tempRoot := t.TempDir()
		ev := Run(context.Background(), f.input(f.desc, tempRoot))
		if ev.Verdict != VerdictPassed || ev.ExitReason != ExitReasonPassed {
			t.Fatalf("evidence = %+v, want a pass", ev)
		}
		if ev.ItemID != "item-1" || ev.EffectID != "publish-1" || ev.ApprovalRevision != 3 || ev.Phase != "prepublish" || ev.Profile != "test-profile" || ev.ProfileDigest != f.desc.Digest {
			t.Fatalf("identity in evidence = %+v", ev)
		}
		if ev.BaseSHA != f.base || ev.HeadSHA != f.head || ev.TreeSHA != f.tree {
			t.Fatalf("candidate identity in evidence = %+v", ev)
		}
		if !strings.HasPrefix(ev.Environment, CapabilityIsolatedCheckout+"/restricted/exec=") {
			t.Fatalf("environment identity = %q", ev.Environment)
		}
		if ev.DurationMillis <= 0 || ev.StartedAt == "" || ev.FinishedAt == "" {
			t.Fatalf("timing missing in evidence = %+v", ev)
		}
		if entries, err := os.ReadDir(tempRoot); err != nil || len(entries) != 0 {
			t.Fatalf("isolated checkout was not cleaned up: %v %v", entries, err)
		}
		// The original worktree holds no file the check wrote in its checkout.
		if _, err := os.Stat(filepath.Join(f.root, "checkout-only.txt")); !os.IsNotExist(err) {
			t.Fatalf("the check wrote into the original worktree: %v", err)
		}
	})

	t.Run("output shows the exact candidate and base", func(t *testing.T) {
		f := newVerificationRunnerFixture(t, "#!/bin/sh\nexit 0\n")
		// Rewrite with the literal head/tree/base so the script proves the
		// checkout holds exactly the committed candidate rather than the base.
		script := "#!/bin/sh\nset -eu\n" +
			"[ \"$(cat candidate.txt)\" = \"candidate-v2\" ]\n" +
			"[ \"$(cat tracked.txt)\" = \"candidate\" ]\n" +
			"[ \"$(git rev-parse HEAD)\" = \"" + f.head + "\" ]\n" +
			"[ \"$(git rev-parse 'HEAD^{tree}')\" = \"" + f.tree + "\" ]\n" +
			"[ \"$MARSHAL_CHECK_BASE\" = \"" + f.base + "\" ]\n" +
			"echo \"base=$MARSHAL_CHECK_BASE checked=$MARSHAL_CHECK_BASE\"\n" +
			"exit 1\n"
		scriptPath := filepath.Join(t.TempDir(), "check.sh")
		if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		f.profile.Argv = []string{scriptPath}
		desc, err := Describe(f.profile, HostLookup)
		if err != nil {
			t.Fatal(err)
		}
		f.desc = desc
		ev := Run(context.Background(), f.input(f.desc, t.TempDir()))
		if ev.Verdict != VerdictFailed || ev.ExitReason != ExitReasonTestFailed {
			t.Fatalf("evidence = %+v, want a failure from the script's own exit 1", ev)
		}
		if !strings.Contains(ev.Diagnostic, "base="+f.base) {
			t.Fatalf("the check did not see the exact base: %q", ev.Diagnostic)
		}
	})

	t.Run("dirty original worktree is untouched", func(t *testing.T) {
		f := newVerificationRunnerFixture(t, `#!/bin/sh
set -eu
[ ! -e untracked.txt ]
[ "$(cat tracked.txt)" = "candidate" ]
echo "clean-candidate"
exit 0
`)
		if err := os.WriteFile(filepath.Join(f.root, "untracked.txt"), []byte("dirty\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.root, "tracked.txt"), []byte("dirty-in-progress\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		before := verificationGit(t, f.root, "status", "--porcelain=v1")
		ev := Run(context.Background(), f.input(f.desc, t.TempDir()))
		if ev.Verdict != VerdictPassed {
			t.Fatalf("evidence = %+v, want a pass", ev)
		}
		after := verificationGit(t, f.root, "status", "--porcelain=v1")
		if before != after {
			t.Fatalf("original worktree status changed:\nbefore:\n%s\nafter:\n%s", before, after)
		}
		if got, err := os.ReadFile(filepath.Join(f.root, "tracked.txt")); err != nil || string(got) != "dirty-in-progress\n" {
			t.Fatalf("original dirty file was modified: %q %v", got, err)
		}
	})

	t.Run("candidate tree mismatch is a setup failure", func(t *testing.T) {
		f := newVerificationRunnerFixture(t, "#!/bin/sh\nexit 0\n")
		in := f.input(f.desc, t.TempDir())
		in.TreeSHA = strings.Repeat("0", len(f.tree))
		ev := Run(context.Background(), in)
		if ev.Verdict != VerdictUnavailable || ev.ExitReason != ExitReasonSetupFailed {
			t.Fatalf("evidence = %+v, want unavailable setup failure", ev)
		}
		if !strings.Contains(ev.Diagnostic, "tree") {
			t.Fatalf("diagnostic = %q", ev.Diagnostic)
		}
	})

	t.Run("test versus setup failure", func(t *testing.T) {
		cases := []struct {
			name       string
			body       string
			verdict    string
			exitReason string
		}{
			{"test failure", "#!/bin/sh\necho 'FAIL: TestThing'\nexit 1\n", VerdictFailed, ExitReasonTestFailed},
			{"setup failure", "#!/bin/sh\necho 'missing toolchain'\nexit 2\n", VerdictUnavailable, ExitReasonSetupFailed},
			{"required portion unavailable", "#!/bin/sh\necho 'required checks skipped'\nexit 3\n", VerdictUnavailable, ExitReasonUnavailable},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				f := newVerificationRunnerFixture(t, tc.body)
				ev := Run(context.Background(), f.input(f.desc, t.TempDir()))
				if ev.Verdict != tc.verdict || ev.ExitReason != tc.exitReason {
					t.Fatalf("evidence = %+v, want %s/%s", ev, tc.verdict, tc.exitReason)
				}
				if !strings.Contains(ev.Diagnostic, "echo") && !strings.Contains(ev.Diagnostic, "FAIL") && !strings.Contains(ev.Diagnostic, "missing") && !strings.Contains(ev.Diagnostic, "required") {
					t.Fatalf("diagnostic lost the script's message: %q", ev.Diagnostic)
				}
			})
		}
	})

	t.Run("cancellation and timeout", func(t *testing.T) {
		f := newVerificationRunnerFixture(t, "#!/bin/sh\necho starting\nsleep 30\necho done\n")
		ctx, cancel := context.WithCancel(context.Background())
		start := time.Now()
		go func() {
			time.Sleep(150 * time.Millisecond)
			cancel()
		}()
		ev := Run(ctx, f.input(f.desc, t.TempDir()))
		if ev.Verdict != VerdictInterrupted || ev.ExitReason != ExitReasonInterrupted {
			t.Fatalf("cancelled evidence = %+v, want interrupted", ev)
		}
		if time.Since(start) > 10*time.Second {
			t.Fatalf("cancellation took %s", time.Since(start))
		}

		f.profile.TimeoutSeconds = 1
		desc, err := Describe(f.profile, HostLookup)
		if err != nil {
			t.Fatal(err)
		}
		start = time.Now()
		ev = Run(context.Background(), f.input(desc, t.TempDir()))
		if ev.Verdict != VerdictTimedOut || ev.ExitReason != ExitReasonTimedOut {
			t.Fatalf("timed-out evidence = %+v, want timed_out", ev)
		}
		if !strings.Contains(ev.Diagnostic, "timeout") {
			t.Fatalf("timeout diagnostic = %q", ev.Diagnostic)
		}
		if time.Since(start) > 10*time.Second {
			t.Fatalf("timeout took %s", time.Since(start))
		}
	})

	t.Run("log limits", func(t *testing.T) {
		f := newVerificationRunnerFixture(t, `#!/bin/sh
i=0
while [ "$i" -lt 4000 ]; do printf 'ABCDEFGHIJ'; i=$((i+1)); done
printf '\nTAIL_MARKER\n'
exit 1
`)
		ev := Run(context.Background(), f.input(f.desc, t.TempDir()))
		if ev.Verdict != VerdictFailed {
			t.Fatalf("evidence verdict = %q", ev.Verdict)
		}
		if len(ev.Diagnostic) > EvidenceDiagnosticLimit {
			t.Fatalf("diagnostic is %d bytes, limit %d", len(ev.Diagnostic), EvidenceDiagnosticLimit)
		}
		if !strings.Contains(ev.Diagnostic, "TAIL_MARKER") {
			t.Fatalf("diagnostic lost the tail marker: %.100q", ev.Diagnostic)
		}
		if strings.HasPrefix(ev.Diagnostic, "ABCDEFGHIJ") && len(ev.Diagnostic) == EvidenceDiagnosticLimit {
			t.Fatal("diagnostic kept the head instead of the bounded tail")
		}
	})

	t.Run("missing sandbox capability", func(t *testing.T) {
		marker := filepath.Join(t.TempDir(), "ran")
		f := newVerificationRunnerFixture(t, "#!/bin/sh\necho ran > \""+marker+"\"\nexit 0\n")
		in := f.input(f.desc, t.TempDir())
		in.Executor = &IsolatedExecutor{Backend: "passthrough", TempRoot: t.TempDir()}
		ev := Run(context.Background(), in)
		if ev.Verdict != VerdictUnavailable || ev.ExitReason != ExitReasonUnavailable {
			t.Fatalf("evidence = %+v, want unavailable", ev)
		}
		if !strings.Contains(ev.Diagnostic, "passthrough") && !strings.Contains(ev.Diagnostic, "isolation") {
			t.Fatalf("diagnostic = %q", ev.Diagnostic)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatal("the check ran without the required capability")
		}
	})

	t.Run("profile changed and executable identity", func(t *testing.T) {
		f := newVerificationRunnerFixture(t, "#!/bin/sh\nexit 0\n")
		// A changed catalog setting produces a different digest and the old
		// frozen digest matches nothing.
		changed := f.profile
		changed.TimeoutSeconds = 5
		in := f.input(f.desc, t.TempDir())
		in.Catalog = Catalog{changed}
		ev := Run(context.Background(), in)
		if ev.Verdict != VerdictUnavailable || ev.ExitReason != ExitReasonProfileChanged {
			t.Fatalf("changed profile evidence = %+v, want unavailable profile_changed", ev)
		}
		// The executable changed after approval.
		scriptPath := f.profile.Argv[0]
		if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho changed\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		ev = Run(context.Background(), f.input(f.desc, t.TempDir()))
		if ev.Verdict != VerdictUnavailable || ev.ExitReason != ExitReasonProfileChanged {
			t.Fatalf("changed executable evidence = %+v, want unavailable profile_changed", ev)
		}
		// An executable inside the project tree is refused: the candidate
		// controls that file.
		inside := filepath.Join(f.root, "check.sh")
		if err := os.WriteFile(inside, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		f.profile.Argv = []string{inside}
		desc, err := Describe(f.profile, HostLookup)
		if err != nil {
			t.Fatal(err)
		}
		ev = Run(context.Background(), f.input(desc, t.TempDir()))
		if ev.Verdict != VerdictUnavailable || ev.ExitReason != ExitReasonProfileChanged {
			t.Fatalf("inside-project executable evidence = %+v, want unavailable profile_changed", ev)
		}
		if !strings.Contains(ev.Diagnostic, "project tree") {
			t.Fatalf("diagnostic = %q", ev.Diagnostic)
		}
	})

	t.Run("local fixture without ambient credentials", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("/dev/tcp fixture communication is Linux bash-specific")
		}
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/fixture" {
				hits.Add(1)
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()
		port := strings.TrimPrefix(srv.URL, "http://127.0.0.1:")
		t.Setenv("ANTHROPIC_API_KEY", "sk-fixture-secret")
		t.Setenv("MARSHAL_AMBIENT_TEST", "ambient-secret")
		hostHome := os.Getenv("HOME")

		f := newVerificationRunnerFixture(t, `#!/usr/bin/env bash
set -eu
test -z "${ANTHROPIC_API_KEY:-}"
test -z "${MARSHAL_AMBIENT_TEST:-}"
test "$HOME" != "`+hostHome+`"
exec 3<>/dev/tcp/127.0.0.1/`+port+`
printf 'GET /fixture HTTP/1.0\r\nHost: 127.0.0.1\r\n\r\n' >&3
head -n 1 <&3 >/dev/null
echo 'local fixture reachable'
`)
		ev := Run(context.Background(), f.input(f.desc, t.TempDir()))
		if ev.Verdict != VerdictPassed {
			t.Fatalf("local fixture evidence = %+v", ev)
		}
		if hits.Load() != 1 {
			t.Fatalf("local fixture server hits = %d, want 1", hits.Load())
		}
	})

	t.Run("typed runner env marker and project path redaction", func(t *testing.T) {
		env := verificationEnv("/tmp/home", "/tmp/work", "base-sha", []string{
			"PATH=/usr/bin", "ANTHROPIC_API_KEY=sk-secret", "MARSHAL_VERIFY_TYPED=0",
		})
		joined := strings.Join(env, "\n")
		if !strings.Contains(joined, "MARSHAL_VERIFY_TYPED=1") {
			t.Fatalf("the isolated runner env does not carry the typed-result marker:\n%s", joined)
		}
		if strings.Contains(joined, "ANTHROPIC_API_KEY") {
			t.Fatalf("a provider credential leaked into the isolated env:\n%s", joined)
		}
		// A pre-dispatch refusal diagnostic that names the project path must be
		// redacted before it is journalled.
		f := newVerificationRunnerFixture(t, "#!/bin/sh\nexit 0\n")
		file := filepath.Join(f.root, "not-a-dir")
		if err := os.WriteFile(file, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		badRoot := filepath.Join(file, "child")
		in := f.input(f.desc, t.TempDir())
		in.ProjectRoot = badRoot
		ev := Run(context.Background(), in)
		if ev.Verdict != VerdictUnavailable || ev.ExitReason != ExitReasonSetupFailed {
			t.Fatalf("evidence = %+v, want unavailable setup failure", ev)
		}
		if strings.Contains(ev.Diagnostic, badRoot) || strings.Contains(ev.Diagnostic, f.root) {
			t.Fatalf("project path leaked into diagnostic: %q", ev.Diagnostic)
		}
		// The final re-sanitise replaces the resolved project root in evidence
		// an executor returned.
		in = f.input(f.desc, t.TempDir())
		in.Executor = diagnosticLeakExecutor{diagnostic: "failed in " + f.root + " (checkout " + f.root + "/checkout)"}
		ev = Run(context.Background(), in)
		if strings.Contains(ev.Diagnostic, f.root) {
			t.Fatalf("executor diagnostic leaked the project path: %q", ev.Diagnostic)
		}
		if !strings.Contains(ev.Diagnostic, "<project>") {
			t.Fatalf("diagnostic did not carry the redacted project placeholder: %q", ev.Diagnostic)
		}
	})
}

// diagnosticLeakExecutor returns a diagnostic that names the project path so a
// test can prove Run redacts it before journalling.
type diagnosticLeakExecutor struct{ diagnostic string }

func (diagnosticLeakExecutor) Capability() Capability {
	return Capability{Name: CapabilityIsolatedCheckout, Available: true, Backend: "restricted"}
}

func (e diagnosticLeakExecutor) Run(ctx context.Context, req RunRequest) Evidence {
	return Evidence{Verdict: VerdictFailed, ExitReason: ExitReasonTestFailed, Diagnostic: e.diagnostic}
}
