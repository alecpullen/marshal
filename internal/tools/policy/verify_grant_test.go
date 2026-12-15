package policy

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/interaction"
	"marshal/internal/tools/registry"
)

// verifyGrantTestWorkspace builds a checkout whose ignore rules are the ones
// this repository has for the paths a check writes, so the D2 clause — build
// output inside the checkout is admitted only when git ignores it — is
// exercised rather than assumed.
func verifyGrantTestWorkspace(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	ignore := strings.Join([]string{
		"/marshal",
		"/bin/",
		"*.test",
		"*.out",
	}, "\n") + "\n"
	writeVerifyFile(t, root, ".gitignore", ignore)
	// A flutter package whose own ignore file covers the artifacts a check
	// rebuilds beside it, as app/.gitignore does in this repository.
	writeVerifyFile(t, root, "app/pubspec.yaml", "name: app\n")
	writeVerifyFile(t, root, "app/.gitignore", ".dart_tool/\n/build/\n/coverage/\n")
	// A repository script that renders screens through a test run, as
	// scripts/ui-shots.sh does: reading it is how a check that is not one of
	// the analyzer's known tools is admitted.
	writeVerifyScript(t, root, "scripts/ui-shots.sh", `#!/usr/bin/env bash
set -euo pipefail
cd app
flutter test test/ui_shots_test.dart
find . -name '*.png' | sort
`)
	// A repository script that rewrites sources: reading it is how such a
	// script is refused rather than admitted on its name.
	writeVerifyScript(t, root, "scripts/fmt.sh", `#!/usr/bin/env bash
set -euo pipefail
gofmt -w .
`)
	return root
}

// verifyGrantIgnorelessWorkspace is a checkout whose package writes artifacts
// the repository does not ignore: the case D2 refuses, and the one a fixture
// with the right ignore file cannot show.
func verifyGrantIgnorelessWorkspace(t *testing.T, ignore string) string {
	t.Helper()
	root := t.TempDir()
	writeVerifyFile(t, root, ".gitignore", ignore)
	writeVerifyFile(t, root, "app/pubspec.yaml", "name: app\n")
	return root
}

// writeVerifyFile writes one file into a test checkout.
func writeVerifyFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", rel, err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

// writeVerifyScript writes one script into the test checkout.
func writeVerifyScript(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", rel, err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

// verifyGrantTestEngine is a policy engine with the file tools registered, so
// the non-shell half of the ceiling is exercised too.
func verifyGrantTestEngine(t *testing.T) *PolicyEngine {
	t.Helper()
	reg := registry.New()
	handler := func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		return registry.ToolResult{}, nil
	}
	for _, name := range []string{"file.write", "file.edit"} {
		if err := reg.Register(registry.Tool{Name: name, Risk: registry.RiskWorkspaceWrite, Handler: handler}); err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
	}
	cfg := config.Default()
	cfg.Tools.Shell.Deny.Patterns = nil
	pe := NewEngine(&cfg, nil)
	pe.WithRegistry(reg)
	return pe
}

func verifyGrantState(mode interaction.Mode, verify bool) interaction.State {
	return interaction.State{Mode: mode, Verify: verify, Revision: 1}
}

// evalVerifyCommand evaluates one shell command in one state against the test
// workspace.
func evalVerifyCommand(t *testing.T, pe *PolicyEngine, state interaction.State, root, cmd string) Evaluation {
	t.Helper()
	a, err := AnalyzeShell(ShellInput{
		Command:       cmd,
		WorkspaceRoot: root,
		Dir:           root,
		ScratchRoots:  []string{os.TempDir()},
	})
	if err != nil {
		t.Fatalf("AnalyzeShell(%q): %v", cmd, err)
	}
	ev, err := pe.EvaluateInput(Input{
		ToolName:      "shell.run",
		ActorState:    state,
		Shell:         &a,
		WorkspaceRoot: root,
	})
	if err != nil {
		t.Fatalf("EvaluateInput(%q): %v", cmd, err)
	}
	return ev
}

func hasReason(ev Evaluation, code ReasonCode) bool {
	for _, reason := range ev.Reasons {
		if reason.Code == code {
			return true
		}
	}
	return false
}

// TestAskWithVerifyAdmitsChecks is the first half of the matrix: with the
// grant, a build or test run whose writes stay outside the workspace is
// admitted, and a read stays admitted.
func TestAskWithVerifyAdmitsChecks(t *testing.T) {
	root := verifyGrantTestWorkspace(t)
	pe := verifyGrantTestEngine(t)
	granted := verifyGrantState(interaction.ModeAsk, true)

	for _, cmd := range []string{
		"go test ./web/bridge -run X",
		"go vet ./...",
		"go build ./cmd/marshal",
		"flutter analyze",
		"flutter test test/model",
		"scripts/ui-shots.sh shell",
		"git diff",
		"git log",
	} {
		t.Run(cmd, func(t *testing.T) {
			if got := evalVerifyCommand(t, pe, granted, root, cmd); got.Decision != DecisionAllow {
				t.Fatalf("ask+verify %q = %s (%+v), want allow", cmd, got.Decision, got.Reasons)
			}
		})
	}
}

// TestAskWithoutVerifyRefusesChecks is the second half: the same build and test
// commands are refused as they always were without the grant, so the change
// fails closed when the grant is absent. Reads never needed the grant.
func TestAskWithoutVerifyRefusesChecks(t *testing.T) {
	root := verifyGrantTestWorkspace(t)
	pe := verifyGrantTestEngine(t)
	plain := verifyGrantState(interaction.ModeAsk, false)

	for _, cmd := range []string{
		"go test ./web/bridge -run X",
		"go vet ./...",
		"go build ./cmd/marshal",
		"flutter analyze",
		"flutter test test/model",
	} {
		t.Run(cmd, func(t *testing.T) {
			got := evalVerifyCommand(t, pe, plain, root, cmd)
			if got.Decision != DecisionDeny {
				t.Fatalf("ask without verify %q = %s, want deny", cmd, got.Decision)
			}
			if !hasReason(got, ReasonRequiresAct) {
				t.Fatalf("ask without verify %q reasons = %+v, want the Act requirement", cmd, got.Reasons)
			}
		})
	}

	for _, cmd := range []string{"git diff", "git log"} {
		if got := evalVerifyCommand(t, pe, plain, root, cmd); got.Decision != DecisionAllow {
			t.Fatalf("ask %q = %s, want allow: a read never needed the grant", cmd, got.Decision)
		}
	}
}

// TestAskWithVerifyRefusesWorkspaceWrites is the ceiling: everything that would
// change the checkout, publish, destroy or cannot be analyzed stays refused,
// and the reason names the effect rather than telling the reader to ask for Act.
func TestAskWithVerifyRefusesWorkspaceWrites(t *testing.T) {
	root := verifyGrantTestWorkspace(t)
	pe := verifyGrantTestEngine(t)
	granted := verifyGrantState(interaction.ModeAsk, true)

	cases := []struct {
		cmd      string
		wantText string
	}{
		{"go test ./x -update", "writes into the workspace"},
		{"UPDATE_STUDIO_REQUESTS=1 flutter test", "writes into the workspace"},
		{"go generate ./...", "writes into the workspace"},
		{"gofmt -w .", "writes into the workspace"},
		{"sed -i s/a/b/ f.go", "writes into the workspace"},
		{"git checkout -- f.go", "deletes or restores"},
		{"git commit", "writes into the workspace"},
		{"git push", "publishes"},
		{`python3 -c "open('x','w')"`, "cannot be analyzed"},
		{"rm -rf app/build", "deletes or restores"},
		{"scripts/fmt.sh", "writes into the workspace"},
	}
	for _, tc := range cases {
		t.Run(tc.cmd, func(t *testing.T) {
			got := evalVerifyCommand(t, pe, granted, root, tc.cmd)
			if got.Decision != DecisionDeny {
				t.Fatalf("ask+verify %q = %s, want deny", tc.cmd, got.Decision)
			}
			if !hasReason(got, ReasonVerifyRefused) {
				t.Fatalf("ask+verify %q reasons = %+v, want a verify refusal", tc.cmd, got.Reasons)
			}
			if hasReason(got, ReasonRequiresAct) {
				t.Fatalf("ask+verify %q still refuses with %q; the reason must name the effect", tc.cmd, ReasonRequiresAct)
			}
			var messages []string
			for _, reason := range got.Reasons {
				messages = append(messages, reason.Message)
			}
			if !strings.Contains(strings.Join(messages, " / "), tc.wantText) {
				t.Fatalf("ask+verify %q reasons = %+v, want one mentioning %q", tc.cmd, got.Reasons, tc.wantText)
			}
		})
	}
}

// TestAskWithVerifyRefusesFileTools pins D1's tool half: verify widens Ask's
// shell ceiling only, so the file tools stay Act-only.
func TestAskWithVerifyRefusesFileTools(t *testing.T) {
	pe := verifyGrantTestEngine(t)
	granted := verifyGrantState(interaction.ModeAsk, true)
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"file.write", map[string]any{"path": "docs/notes.md", "content": "x"}},
		{"file.edit", map[string]any{"path": "docs/notes.md", "old_string": "a", "new_string": "b"}},
	} {
		ev, err := pe.EvaluateInput(Input{
			ToolName:      tc.tool,
			Args:          tc.args,
			ActorState:    granted,
			WorkspaceRoot: t.TempDir(),
		})
		if err != nil {
			t.Fatalf("EvaluateInput(%s): %v", tc.tool, err)
		}
		if ev.Decision != DecisionDeny {
			t.Fatalf("%s in ask+verify = %s, want deny", tc.tool, ev.Decision)
		}
		if got := string(pe.toolRisk(tc.tool)); got != string(registry.RiskWorkspaceWrite) {
			t.Fatalf("%s risk = %q", tc.tool, got)
		}
	}
}

// TestActIsUnchangedByVerify pins that Act already ran every one of these
// commands, so the grant neither widens nor narrows it.
func TestActIsUnchangedByVerify(t *testing.T) {
	root := verifyGrantTestWorkspace(t)
	pe := verifyGrantTestEngine(t)

	commands := []string{
		"go test ./web/bridge -run X",
		"go vet ./...",
		"go build ./cmd/marshal",
		"flutter analyze",
		"flutter test test/model",
		"scripts/ui-shots.sh shell",
		"git diff",
		"git log",
		"go test ./x -update",
		"UPDATE_STUDIO_REQUESTS=1 flutter test",
		"go generate ./...",
		"gofmt -w .",
		"sed -i s/a/b/ f.go",
		"git checkout -- f.go",
		"git commit",
		"git push",
		`python3 -c "open('x','w')"`,
		"rm -rf app/build",
	}
	for _, verify := range []bool{false, true} {
		act := verifyGrantState(interaction.ModeAct, verify)
		for _, cmd := range commands {
			got := evalVerifyCommand(t, pe, act, root, cmd)
			if got.Decision != DecisionAllow {
				t.Errorf("act (verify=%v) %q = %s, want allow", verify, cmd, got.Decision)
			}
			if got.Required.Act || got.Required.System {
				t.Errorf("act (verify=%v) %q still requires %+v", verify, cmd, got.Required)
			}
		}
	}
}

// TestVerifyAdmitsScratchAndIgnoredWrites pins the two places D2 lets a check
// write inside the checkout's reach: outside it (the temp directory), and
// inside it where git already ignores the path.
func TestVerifyAdmitsScratchAndIgnoredWrites(t *testing.T) {
	root := verifyGrantTestWorkspace(t)
	pe := verifyGrantTestEngine(t)
	granted := verifyGrantState(interaction.ModeAsk, true)

	admits := []string{
		"mkdir -p " + filepath.Join(os.TempDir(), "marshal-verify-scratch"),
		"touch " + filepath.Join(root, "coverage.out"),
		"touch " + filepath.Join(root, "app.test"),
		// app/build is inside the checkout, so it is admitted only because
		// app/.gitignore ignores it (D2).
		"mkdir -p " + filepath.Join(root, "app", "build"),
	}
	for _, cmd := range admits {
		if got := evalVerifyCommand(t, pe, granted, root, cmd); got.Decision != DecisionAllow {
			t.Errorf("ask+verify %q = %s (%+v), want allow", cmd, got.Decision, got.Reasons)
		}
	}

	refuses := []string{
		"touch " + filepath.Join(root, "notes.md"),
		"mkdir -p " + filepath.Join(root, "app", "lib", "generated"),
	}
	for _, cmd := range refuses {
		got := evalVerifyCommand(t, pe, granted, root, cmd)
		if got.Decision != DecisionDeny {
			t.Errorf("ask+verify %q = %s, want deny: the path is tracked", cmd, got.Decision)
		}
	}
}

// TestVerifyRefusesCheckWritingIntoWorkspace pins the redirect half: a check
// that sends its output into the checkout is a workspace write, even though
// the check itself writes only caches.
func TestVerifyRefusesCheckWritingIntoWorkspace(t *testing.T) {
	root := verifyGrantTestWorkspace(t)
	pe := verifyGrantTestEngine(t)
	granted := verifyGrantState(interaction.ModeAsk, true)

	for _, cmd := range []string{
		"go test ./... > notes.md",
		"go build ./cmd/marshal > notes.md",
	} {
		got := evalVerifyCommand(t, pe, granted, root, cmd)
		if got.Decision != DecisionDeny {
			t.Fatalf("ask+verify %q = %s, want deny", cmd, got.Decision)
		}
	}
	// The same redirect to an ignored path is admitted, as D2 says.
	if got := evalVerifyCommand(t, pe, granted, root, "go test ./... > coverage.out"); got.Decision != DecisionAllow {
		t.Fatalf("ask+verify %q = %s (%+v), want allow", "go test ./... > coverage.out", got.Decision, got.Reasons)
	}
}

// TestVerifyChecksNamedOutputPaths pins the flag half of D2: a build or test
// run that names where it writes is checked, in the "=value" spelling as well
// as the space-separated one, and an ignored or outside path is still admitted.
func TestVerifyChecksNamedOutputPaths(t *testing.T) {
	root := verifyGrantTestWorkspace(t)
	pe := verifyGrantTestEngine(t)
	granted := verifyGrantState(interaction.ModeAsk, true)

	refuses := []string{
		"go build --output=notes.md ./cmd/marshal",
		"go build -o=notes.md ./cmd/marshal",
		"go build -output=notes.md ./cmd/marshal",
		"go build -o notes.md ./cmd/marshal",
		"go test -coverprofile=cover.md ./...",
		"go test -coverprofile cover.md ./...",
	}
	for _, cmd := range refuses {
		got := evalVerifyCommand(t, pe, granted, root, cmd)
		if got.Decision != DecisionDeny {
			t.Errorf("ask+verify %q = %s (%+v), want deny: the output path is tracked", cmd, got.Decision, got.Reasons)
			continue
		}
		if !hasReason(got, ReasonVerifyRefused) {
			t.Errorf("ask+verify %q reasons = %+v, want a verify refusal", cmd, got.Reasons)
		}
	}

	admits := []string{
		// A named output the repository ignores, and one outside the checkout.
		"go build -o bin/marshal ./cmd/marshal",
		"go test -coverprofile=cover.out ./...",
		"go build -o " + filepath.Join(os.TempDir(), "marshal-verify-bin") + " ./cmd/marshal",
		// An unresolvable value is refused rather than skipped; a readable one
		// that lands outside the checkout is admitted.
		"go test -coverprofile=" + filepath.Join(os.TempDir(), "marshal-verify-cover") + " ./...",
	}
	for _, cmd := range admits {
		if got := evalVerifyCommand(t, pe, granted, root, cmd); got.Decision != DecisionAllow {
			t.Errorf("ask+verify %q = %s (%+v), want allow", cmd, got.Decision, got.Reasons)
		}
	}

	// A flag whose value is not in the command cannot be resolved, so the run
	// is refused rather than admitted on an unchecked default.
	got := evalVerifyCommand(t, pe, granted, root, "go test -coverprofile")
	if got.Decision != DecisionDeny || !hasReason(got, ReasonVerifyRefused) {
		t.Fatalf("ask+verify %q = %s (%+v), want a verify refusal", "go test -coverprofile", got.Decision, got.Reasons)
	}
}

// TestVerifyChecksWriteOperandsWithRedirect pins that a redirect does not
// launder the write operands beside it: every target the command names is
// checked, not only the one the redirect points at.
func TestVerifyChecksWriteOperandsWithRedirect(t *testing.T) {
	root := verifyGrantTestWorkspace(t)
	pe := verifyGrantTestEngine(t)
	granted := verifyGrantState(interaction.ModeAsk, true)

	for _, cmd := range []string{
		"touch notes.md > coverage.out",
		"touch coverage.out > notes.md",
		"tee notes.md > coverage.out",
	} {
		got := evalVerifyCommand(t, pe, granted, root, cmd)
		if got.Decision != DecisionDeny {
			t.Fatalf("ask+verify %q = %s (%+v), want deny: a named operand writes into the workspace", cmd, got.Decision, got.Reasons)
		}
		if !hasReason(got, ReasonVerifyRefused) {
			t.Fatalf("ask+verify %q reasons = %+v, want a verify refusal", cmd, got.Reasons)
		}
	}
}

// TestVerifyChecksInCheckoutArtifacts pins D2's build-output clause for the
// toolchains that write inside the checkout: a flutter run rebuilds beside its
// manifest, so those paths are admitted only where the repository ignores them.
func TestVerifyChecksInCheckoutArtifacts(t *testing.T) {
	granted := verifyGrantState(interaction.ModeAsk, true)
	pe := verifyGrantTestEngine(t)

	t.Run("ignored artifacts are admitted", func(t *testing.T) {
		root := verifyGrantTestWorkspace(t)
		for _, cmd := range []string{
			"cd app && flutter test test/model",
			"cd app && flutter test --coverage",
			"cd app && flutter build web",
			"cd app && flutter analyze",
			// A package root that is not there claims nothing: the command
			// cannot run for a package, so it cannot write one's artifacts.
			"flutter test test/model",
		} {
			if got := evalVerifyCommand(t, pe, granted, root, cmd); got.Decision != DecisionAllow {
				t.Errorf("ask+verify %q = %s (%+v), want allow", cmd, got.Decision, got.Reasons)
			}
		}
	})

	t.Run("unignored artifacts are refused", func(t *testing.T) {
		root := verifyGrantIgnorelessWorkspace(t, "/marshal\n")
		for _, cmd := range []string{
			"cd app && flutter test test/model",
			"cd app && flutter build web",
		} {
			got := evalVerifyCommand(t, pe, granted, root, cmd)
			if got.Decision != DecisionDeny {
				t.Errorf("ask+verify %q = %s (%+v), want deny: the artifact path is tracked", cmd, got.Decision, got.Reasons)
				continue
			}
			if !hasReason(got, ReasonVerifyRefused) {
				t.Errorf("ask+verify %q reasons = %+v, want a verify refusal", cmd, got.Reasons)
			}
		}
	})

	t.Run("coverage is checked on its own", func(t *testing.T) {
		// .dart_tool ignored, coverage/ not: the test run is admitted and the
		// coverage run is refused. The rule sits in the package's own ignore
		// file, as app/.gitignore has it in this repository.
		root := verifyGrantIgnorelessWorkspace(t, "/marshal\n")
		writeVerifyFile(t, root, "app/.gitignore", ".dart_tool/\n")
		if got := evalVerifyCommand(t, pe, granted, root, "cd app && flutter test test/model"); got.Decision != DecisionAllow {
			t.Fatalf("ask+verify flutter test = %s (%+v), want allow", got.Decision, got.Reasons)
		}
		got := evalVerifyCommand(t, pe, granted, root, "cd app && flutter test --coverage")
		if got.Decision != DecisionDeny || !hasReason(got, ReasonVerifyRefused) {
			t.Fatalf("ask+verify flutter test --coverage = %s (%+v), want a verify refusal", got.Decision, got.Reasons)
		}
	})
}

// TestVerifyTracksStderrRedirects pins the write plumbing for stderr: this
// shell parser spells `2> f` as a stdout redirect on descriptor 2, so it writes
// a file exactly as `> f` does, and /dev/null discards it instead.
func TestVerifyTracksStderrRedirects(t *testing.T) {
	root := verifyGrantTestWorkspace(t)
	pe := verifyGrantTestEngine(t)
	granted := verifyGrantState(interaction.ModeAsk, true)

	for _, cmd := range []string{
		"go vet ./... 2> notes.md",
		"go vet ./... 2>> notes.md",
		"go test ./... 2>notes.md",
	} {
		got := evalVerifyCommand(t, pe, granted, root, cmd)
		if got.Decision != DecisionDeny {
			t.Fatalf("ask+verify %q = %s (%+v), want deny: the redirect writes into the workspace", cmd, got.Decision, got.Reasons)
		}
	}

	if got := evalVerifyCommand(t, pe, granted, root, "go vet ./... 2> /dev/null"); got.Decision != DecisionAllow {
		t.Fatalf("ask+verify %q = %s (%+v), want allow", "go vet ./... 2> /dev/null", got.Decision, got.Reasons)
	}
	// The same stderr redirect to an ignored path is admitted, as D2 says.
	if got := evalVerifyCommand(t, pe, granted, root, "go vet ./... 2> coverage.out"); got.Decision != DecisionAllow {
		t.Fatalf("ask+verify %q = %s (%+v), want allow", "go vet ./... 2> coverage.out", got.Decision, got.Reasons)
	}
}

// TestVerifyAdmitsReadOperandsWithRedirect pins the other half of the operand
// check: an operand a command only reads is not a write, so a redirect does not
// turn a read of the checkout into a workspace write. Saving a diff, a log or a
// file's contents outside the checkout is the reviewer idiom D3 asks for.
func TestVerifyAdmitsReadOperandsWithRedirect(t *testing.T) {
	root := verifyGrantTestWorkspace(t)
	pe := verifyGrantTestEngine(t)
	granted := verifyGrantState(interaction.ModeAsk, true)
	scratch := os.TempDir()

	for _, cmd := range []string{
		"git diff HEAD~1 > " + filepath.Join(scratch, "marshal-verify-patch.diff"),
		"git diff > " + filepath.Join(scratch, "marshal-verify-patch.diff"),
		"git log --oneline > " + filepath.Join(scratch, "marshal-verify-log.txt"),
		// The grep operand is a read of the workspace root; the only write is
		// the redirect, and the repository ignores that path.
		"grep -r foo . > " + filepath.Join(root, "coverage.out"),
		"cat " + filepath.Join(root, "go.mod") + " > " + filepath.Join(scratch, "marshal-verify-inspect.md"),
	} {
		if got := evalVerifyCommand(t, pe, granted, root, cmd); got.Decision != DecisionAllow {
			t.Errorf("ask+verify %q = %s (%+v), want allow", cmd, got.Decision, got.Reasons)
		}
	}

	// The write operands beside a redirect are still writes: admitting the
	// reads above must not be bought by dropping them (`notes.md` is what
	// touch writes, even though the redirect points at an ignored path).
	got := evalVerifyCommand(t, pe, granted, root,
		"touch "+filepath.Join(root, "notes.md")+" > "+filepath.Join(root, "coverage.out"))
	if got.Decision != DecisionDeny || !hasReason(got, ReasonVerifyRefused) {
		t.Fatalf("ask+verify touch notes.md > coverage.out = %s (%+v), want a verify refusal", got.Decision, got.Reasons)
	}
}

// TestVerifyRefusesScriptRedirectIntoWorkspace pins that expanding a repository
// script keeps the statement's own redirect: the body decides what the script
// writes, and the redirect is part of that, so a script whose body is admitted
// cannot become a way of writing into the checkout.
func TestVerifyRefusesScriptRedirectIntoWorkspace(t *testing.T) {
	root := verifyGrantTestWorkspace(t)
	pe := verifyGrantTestEngine(t)
	granted := verifyGrantState(interaction.ModeAsk, true)

	got := evalVerifyCommand(t, pe, granted, root, "scripts/ui-shots.sh shell > notes.md")
	if got.Decision != DecisionDeny || !hasReason(got, ReasonVerifyRefused) {
		t.Fatalf("ask+verify scripts/ui-shots.sh shell > notes.md = %s (%+v), want a verify refusal", got.Decision, got.Reasons)
	}
	// The same redirect to a path the repository ignores is admitted.
	if got := evalVerifyCommand(t, pe, granted, root, "scripts/ui-shots.sh shell > coverage.out"); got.Decision != DecisionAllow {
		t.Fatalf("ask+verify scripts/ui-shots.sh shell > coverage.out = %s (%+v), want allow", got.Decision, got.Reasons)
	}
}

// TestVerifyChecksNullAndExternalOutputPaths pins the null device for a named
// output path, and the reason a path that is merely outside every place a check
// may write gets: the same discard a redirect to /dev/null makes, and a refusal
// that names the effect rather than claiming a workspace write.
func TestVerifyChecksNullAndExternalOutputPaths(t *testing.T) {
	root := verifyGrantTestWorkspace(t)
	pe := verifyGrantTestEngine(t)
	granted := verifyGrantState(interaction.ModeAsk, true)

	if got := evalVerifyCommand(t, pe, granted, root, "go build -o /dev/null ./cmd/marshal"); got.Decision != DecisionAllow {
		t.Fatalf("ask+verify go build -o /dev/null = %s (%+v), want allow", got.Decision, got.Reasons)
	}
	got := evalVerifyCommand(t, pe, granted, root, "go build -o /opt/marshal-verify ./cmd/marshal")
	if got.Decision != DecisionDeny {
		t.Fatalf("ask+verify go build -o /opt/marshal-verify = %s, want deny", got.Decision)
	}
	if hasReasonMessage(got, "writes into the workspace") {
		t.Fatalf("ask+verify go build -o /opt/marshal-verify reasons = %+v, want a reason other than a workspace write", got.Reasons)
	}
}
