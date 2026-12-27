package policy

import (
	"os"
	"path/filepath"
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/interaction"
)

func TestShellRoutineOperationTable(t *testing.T) {
	cases := []struct {
		cmd  string
		want ShellEffect
	}{
		{"pwd", ShellRead},
		{"cat file", ShellRead},
		{"git status", ShellRead},
		{"git commit -m x", ShellWrite},
		{"go test ./...", ShellWrite},
		{"cargo build", ShellWrite},
		{"make", ShellWrite},
		{"npm run build", ShellWrite},
		{"cp a b", ShellWrite},
		{"tee out", ShellWrite},
	}
	for _, tc := range cases {
		a := analyze(t, tc.cmd)
		if len(a.Operations) == 0 {
			t.Fatalf("%q: no operations", tc.cmd)
		}
		if a.Operations[0].Effects&tc.want == 0 {
			t.Fatalf("%q: effects = %b, want bit %b", tc.cmd, a.Operations[0].Effects, tc.want)
		}
	}
}

func TestShellReadFlagsArePositive(t *testing.T) {
	// rg --pre executes a helper per file: not a proven read.
	a := analyze(t, "rg --pre ./helper pattern")
	if a.Operations[0].Effects&ShellRead != 0 {
		t.Fatalf("rg --pre classified as read: %b", a.Operations[0].Effects)
	}
	// grep -r is a read.
	a = analyze(t, "grep -r pattern .")
	if a.Operations[0].Effects&ShellRead == 0 {
		t.Fatalf("grep -r not classified as read: %b", a.Operations[0].Effects)
	}
}

func TestShellCommitMessagesAreOnlyData(t *testing.T) {
	a := analyze(t, `git commit -m 'sudo reboot mkfs git reset --hard'`)
	if len(a.Operations) != 1 {
		t.Fatalf("operations = %d, want 1", len(a.Operations))
	}
	op := a.Operations[0]
	if op.Executable.Value != "git" {
		t.Fatalf("executable = %q, want git", op.Executable.Value)
	}
	if op.Effects&ShellWrite == 0 {
		t.Fatalf("commit effects = %b, want a write", op.Effects)
	}
	if op.Effects&ShellDestructive != 0 {
		t.Fatalf("commit message data became destructive: %b", op.Effects)
	}
}

func TestShellLocalInstallTargets(t *testing.T) {
	for _, cmd := range []string{"go get ./...", "go mod tidy", "npm install", "pnpm install"} {
		a := analyze(t, cmd)
		if len(a.Operations) == 0 {
			t.Fatalf("%q: no operations", cmd)
		}
		effects := a.Operations[0].Effects
		if effects&ShellWrite == 0 {
			t.Fatalf("%q: effects = %b, want a routine write", cmd, effects)
		}
		if effects&ShellEnvironment != 0 {
			t.Fatalf("%q: effects = %b, want no environment effect", cmd, effects)
		}
	}
}

func TestShellGlobalAndUncertainInstallTargets(t *testing.T) {
	a := analyze(t, "npm install -g pkg")
	if a.Operations[0].Effects&ShellEnvironment == 0 {
		t.Fatalf("npm install -g effects = %b, want environment", a.Operations[0].Effects)
	}
	a = analyze(t, "pip install pkg")
	if a.Operations[0].Effects&ShellEnvironment == 0 {
		t.Fatalf("pip install effects = %b, want environment", a.Operations[0].Effects)
	}
}

func TestShellOrdinaryOverwriteIsRoutineEdit(t *testing.T) {
	a := analyze(t, "echo x > file")
	if len(a.Operations) == 0 {
		t.Fatal("no operations")
	}
	if a.Operations[0].Effects&ShellWrite == 0 {
		t.Fatalf("redirect effects = %b, want a write", a.Operations[0].Effects)
	}
}

// TestClassifyGitConfigReadWriteAndUnknownForms covers AUD-04: a `git config`
// invocation is read only when it is provably a read. Local setters are
// workspace writes, global/system mutations are environment changes, and an
// unfamiliar form is unknown — never read.
func TestClassifyGitConfigReadWriteAndUnknownForms(t *testing.T) {
	reads := []string{
		"git config --get user.name",
		"git config --get-all user.name",
		`git config --get-regexp '^user\.'`,
		"git config --list",
		"git config -l",
		"git config user.name",
		"git config",
		"git config --local --get user.name",
		"git config --global --get user.name",
	}
	for _, cmd := range reads {
		op := analyze(t, cmd).Operations[0]
		if op.Effects&ShellRead == 0 {
			t.Fatalf("%q: effects = %b, want a read", cmd, op.Effects)
		}
	}

	localMutations := []string{
		"git config user.name audit-poc",
		"git config core.hooksPath /some/path",
		"git config --unset some.key",
		"git config --unset-all some.key",
		"git config --add some.key value",
		"git config --replace-all some.key value",
		"git config --local user.name x",
	}
	for _, cmd := range localMutations {
		op := analyze(t, cmd).Operations[0]
		if op.Effects&ShellRead != 0 {
			t.Fatalf("%q: classified as a read (%b)", cmd, op.Effects)
		}
		if op.Effects&ShellWrite == 0 {
			t.Fatalf("%q: effects = %b, want a local write", cmd, op.Effects)
		}
		if op.Effects&ShellEnvironment != 0 {
			t.Fatalf("%q: effects = %b, want no environment effect", cmd, op.Effects)
		}
	}

	scopeMutations := []string{
		"git config --global user.name x",
		"git config --system user.name x",
		"git config --global --unset some.key",
	}
	for _, cmd := range scopeMutations {
		op := analyze(t, cmd).Operations[0]
		if op.Effects&ShellRead != 0 {
			t.Fatalf("%q: classified as a read (%b)", cmd, op.Effects)
		}
		if op.Effects&ShellEnvironment == 0 {
			t.Fatalf("%q: effects = %b, want environment", cmd, op.Effects)
		}
	}

	unfamiliar := []string{
		"git config --bogus",
		"git config --bogus key value",
		"git config user.name -1",
	}
	for _, cmd := range unfamiliar {
		op := analyze(t, cmd).Operations[0]
		if op.Effects&ShellRead != 0 {
			t.Fatalf("%q: unfamiliar form classified as a read (%b)", cmd, op.Effects)
		}
		if op.Effects&ShellUnknown == 0 {
			t.Fatalf("%q: effects = %b, want unknown", cmd, op.Effects)
		}
	}
}

func newAskEngine(t *testing.T) (*PolicyEngine, interaction.State) {
	t.Helper()
	cfg := config.Default()
	cfg.Tools.Shell.Deny.Patterns = nil
	return NewEngine(&cfg, nil), interaction.State{Mode: interaction.ModeAsk, Revision: 1}
}

func TestShellReadOnlyGitSubcommandsAndAskPolicy(t *testing.T) {
	pe, ask := newAskEngine(t)

	reads := []string{
		"git merge-base --is-ancestor HEAD~1 HEAD",
		"git ls-tree -r --name-only HEAD",
		"git rev-list --count HEAD",
		"git diff-tree --no-commit-id --name-only -r HEAD",
		"git shortlog -sn",
		"git for-each-ref refs/heads/",
		"git check-ignore -v foo",
		"git show-ref --heads",
		"git name-rev HEAD",
		"git cherry main",
		"git patch-id",
		"git -C /tmp/repo ls-tree -r --name-only HEAD",
		"cd internal/tools/policy && git grep ShellRead",
		"cd internal/tools/policy && git cat-file -e HEAD:shell_classify.go 2>/dev/null",
		"git grep -n ShellRead | head -5",
	}
	for _, cmd := range reads {
		a := analyze(t, cmd)
		for _, op := range a.Operations {
			if op.Effects != ShellRead {
				t.Fatalf("%q: op %q effects = %b, want ShellRead only", cmd, op.Executable.Value, op.Effects)
			}
		}
		if ev := evalShell(t, pe, ask, cmd); ev.Decision != DecisionAllow {
			t.Fatalf("%q in Ask: decision = %q, want allow (%+v)", cmd, ev.Decision, ev.Reasons)
		}
	}
}

func TestShellGitBranchAndRemoteClassification(t *testing.T) {
	pe, ask := newAskEngine(t)

	reads := []string{
		"git branch",
		"git branch -a",
		"git branch -r",
		"git branch -v",
		"git branch -vv",
		"git branch -av",
		"git branch --all",
		"git branch --remotes",
		"git branch --show-current",
		"git branch --list 'feat/*'",
		"git branch --contains HEAD",
		"git branch --merged main",
		"git branch --no-merged main",
		"git branch --points-at HEAD",
		"git -C /repo branch -a",
		"git remote",
		"git remote -v",
		"git remote --verbose",
		"git remote get-url origin",
		"git remote get-url --push --all origin",
		"git remote show -n origin",
		"git remote show origin",
	}
	for _, cmd := range reads {
		op := analyze(t, cmd).Operations[0]
		if op.Effects != ShellRead {
			t.Fatalf("%q: effects = %b, want ShellRead only", cmd, op.Effects)
		}
		if ev := evalShell(t, pe, ask, cmd); ev.Decision != DecisionAllow {
			t.Fatalf("%q in Ask: decision = %q, want allow", cmd, ev.Decision)
		}
	}

	nonReads := []struct {
		cmd  string
		want ShellEffect
	}{
		{"git branch -d x", ShellWrite | ShellDestructive},
		{"git branch -D x", ShellWrite | ShellDestructive},
		{"git branch --delete x", ShellWrite | ShellDestructive},
		{"git branch -df x", ShellWrite | ShellDestructive},
		{"git branch -m old new", ShellWrite},
		{"git branch -M old new", ShellWrite},
		{"git branch -f main HEAD", ShellWrite},
		{"git branch -c a b", ShellWrite},
		{"git branch -C a b", ShellWrite},
		{"git branch -u origin/main main", ShellWrite},
		{"git branch new-branch", ShellWrite},
		{"git branch --bogus", ShellUnknown},
		{"git remote add origin https://example.com/repo.git", ShellWrite},
		{"git remote remove origin", ShellWrite},
		{"git remote rm origin", ShellWrite},
		{"git remote rename origin upstream", ShellWrite},
		{"git remote set-url origin https://example.com/repo.git", ShellWrite},
		{"git remote set-head origin -a", ShellWrite},
		{"git remote set-branches origin main", ShellWrite},
		{"git remote prune origin", ShellWrite},
		{"git remote update", ShellWrite},
		{"git remote --bogus", ShellUnknown},
		{"git remote get-url --bogus origin", ShellUnknown},
	}
	for _, tc := range nonReads {
		op := analyze(t, tc.cmd).Operations[0]
		if op.Effects&ShellRead != 0 {
			t.Fatalf("%q: misclassified as read (%b)", tc.cmd, op.Effects)
		}
		if op.Effects&tc.want != tc.want {
			t.Fatalf("%q: effects = %b, want bits %b", tc.cmd, op.Effects, tc.want)
		}
		if ev := evalShell(t, pe, ask, tc.cmd); ev.Decision != DecisionDeny {
			t.Fatalf("%q in Ask: decision = %q, want deny", tc.cmd, ev.Decision)
		}
	}
}

func TestClassifyGofmt(t *testing.T) {
	pe, ask := newAskEngine(t)

	reads := []string{
		"gofmt -l .",
		"gofmt -d main.go",
		"gofmt -e main.go",
		"gofmt -s main.go",
		"gofmt -s -l .",
		"gofmt main.go",
	}
	for _, cmd := range reads {
		op := analyze(t, cmd).Operations[0]
		if op.Effects != ShellRead {
			t.Fatalf("%q: effects = %b, want ShellRead only", cmd, op.Effects)
		}
		if ev := evalShell(t, pe, ask, cmd); ev.Decision != DecisionAllow {
			t.Fatalf("%q in Ask: decision = %q, want allow", cmd, ev.Decision)
		}
	}

	writes := []string{
		"gofmt -w .",
		"gofmt -w main.go",
		"gofmt -sw .",
		"gofmt -lw .",
		"gofmt -ws .",
		"gofmt --write .",
		"gofmt -cpuprofile=/tmp/p.out main.go",
	}
	for _, cmd := range writes {
		op := analyze(t, cmd).Operations[0]
		if op.Effects&ShellRead != 0 {
			t.Fatalf("%q: misclassified as read (%b)", cmd, op.Effects)
		}
		if op.Effects&ShellWrite == 0 {
			t.Fatalf("%q: effects = %b, want ShellWrite", cmd, op.Effects)
		}
		if ev := evalShell(t, pe, ask, cmd); ev.Decision != DecisionDeny {
			t.Fatalf("%q in Ask: decision = %q, want deny", cmd, ev.Decision)
		}
	}
}

func TestClassifyDart(t *testing.T) {
	pe, ask := newAskEngine(t)

	reads := []string{
		"dart format --output=none .",
		"dart format --output none .",
		"dart format -o none .",
		"dart format -o=none .",
		"dart format --output=none --set-exit-if-changed lib/ test/",
	}
	for _, cmd := range reads {
		op := analyze(t, cmd).Operations[0]
		if op.Effects != ShellRead {
			t.Fatalf("%q: effects = %b, want ShellRead only", cmd, op.Effects)
		}
		if ev := evalShell(t, pe, ask, cmd); ev.Decision != DecisionAllow {
			t.Fatalf("%q in Ask: decision = %q, want allow", cmd, ev.Decision)
		}
	}

	nonReads := []struct {
		cmd  string
		want ShellEffect
	}{
		{"dart format .", ShellWrite},
		{"dart format --set-exit-if-changed .", ShellWrite},
		{"dart format -o write .", ShellWrite},
		{"dart format -o none --output=write .", ShellWrite},
		{"dart format -o none --fix .", ShellWrite},
		{"dart format --output=$OUT .", ShellWrite},
		{"dart analyze", ShellUnknown},
		{"dart test", ShellUnknown},
		{"dart pub get", ShellUnknown},
		{"dart --version", ShellUnknown},
	}
	for _, tc := range nonReads {
		op := analyze(t, tc.cmd).Operations[0]
		if op.Effects&ShellRead != 0 {
			t.Fatalf("%q: misclassified as read (%b)", tc.cmd, op.Effects)
		}
		if op.Effects&tc.want == 0 {
			t.Fatalf("%q: effects = %b, want bit %b", tc.cmd, op.Effects, tc.want)
		}
		if ev := evalShell(t, pe, ask, tc.cmd); ev.Decision != DecisionDeny {
			t.Fatalf("%q in Ask: decision = %q, want deny", tc.cmd, ev.Decision)
		}
	}
}

func TestClassifyInspectionUtilities(t *testing.T) {
	pe, ask := newAskEngine(t)

	reads := []string{
		"cd internal/tools/policy",
		"diff -u a.go b.go",
		"cmp -s a b",
		"sort -u file.txt",
		"sort -rn -k2,2 file.txt",
		"uniq",
		"uniq -c",
		"uniq -c -f 1 file.txt",
		"cut -d: -f1 /etc/passwd",
		`tr -d '\r'`,
		"basename /a/b/c.go",
		"dirname /a/b/c.go",
		"file -b --mime-type foo",
		"tree -L 2 src/",
		"test -f go.mod",
		"[ -d internal ]",
		"ls -la 2>/dev/null | head -5",
		"git ls-files | cut -d/ -f1 | sort | uniq -c",
	}
	for _, cmd := range reads {
		a := analyze(t, cmd)
		for _, op := range a.Operations {
			if op.Effects != ShellRead {
				t.Fatalf("%q: op %q effects = %b, want ShellRead only", cmd, op.Executable.Value, op.Effects)
			}
		}
		if ev := evalShell(t, pe, ask, cmd); ev.Decision != DecisionAllow {
			t.Fatalf("%q in Ask: decision = %q, want allow", cmd, ev.Decision)
		}
	}

	nonReads := []struct {
		cmd  string
		want ShellEffect
	}{
		{"sort -o out.txt in.txt", ShellWrite},
		{"sort --output=out.txt in.txt", ShellWrite},
		{"sort --output out.txt in.txt", ShellWrite},
		{"sort -uo out.txt in.txt", ShellWrite},
		{"sort --compress-program=sh in.txt", ShellUnknown},
		{"uniq in.txt out.txt", ShellWrite},
		{"uniq -c in.txt out.txt", ShellWrite},
		{"uniq - out.txt", ShellWrite},
		{"uniq $ARGS", ShellUnknown},
		{"file -C", ShellWrite},
		{"file --compile", ShellWrite},
		{"tree -o out.txt", ShellWrite},
		{"tree -Lo 2 out.txt", ShellWrite},
	}
	for _, tc := range nonReads {
		op := analyze(t, tc.cmd).Operations[0]
		if op.Effects&ShellRead != 0 {
			t.Fatalf("%q: misclassified as read (%b)", tc.cmd, op.Effects)
		}
		if op.Effects&tc.want == 0 {
			t.Fatalf("%q: effects = %b, want bit %b", tc.cmd, op.Effects, tc.want)
		}
		if ev := evalShell(t, pe, ask, tc.cmd); ev.Decision != DecisionDeny {
			t.Fatalf("%q in Ask: decision = %q, want deny", tc.cmd, ev.Decision)
		}
	}

	// Read commands with non-null write redirects retain ShellWrite and are denied in Ask.
	for _, cmd := range []string{"ls 2>/tmp/out", "git grep foo > out.txt"} {
		op := analyze(t, cmd).Operations[0]
		if op.Effects&ShellWrite == 0 {
			t.Fatalf("%q: effects = %b, want ShellWrite", cmd, op.Effects)
		}
		if ev := evalShell(t, pe, ask, cmd); ev.Decision != DecisionDeny {
			t.Fatalf("%q in Ask: decision = %q, want deny", cmd, ev.Decision)
		}
	}
}

// The diff-family subcommands only read, except that --output writes their
// output to any path; an argument the analyzer cannot resolve could be that
// option. git grep's -O/--open-files-in-pager runs a program. None of these
// forms may pass Ask as a proven read.
func TestShellGitOutputAndPagerFormsAreNotReads(t *testing.T) {
	pe, ask := newAskEngine(t)

	reads := []string{
		"git diff HEAD~1 --stat",
		"git log --oneline -5",
		"git show HEAD --output-indicator-new=+",
		"git diff-tree -r HEAD",
		"git grep -n ShellRead",
		"git grep --or -e a -e b",
		"git log --oneline --output-indicator-old=-",
	}
	for _, cmd := range reads {
		a := analyze(t, cmd)
		for _, op := range a.Operations {
			if op.Effects != ShellRead {
				t.Fatalf("%q: op %q effects = %b, want ShellRead only", cmd, op.Executable.Value, op.Effects)
			}
		}
	}

	writes := []string{
		"git diff --output=/tmp/x HEAD",
		"git diff --output /tmp/x HEAD",
		"git log --output=notes.txt",
		"git show --output=/etc/motd HEAD",
		"git diff-tree --output=out -r HEAD",
		"git -C /repo diff --output=/tmp/x",
		"git diff --outp=/tmp/x HEAD",
		"git log --out notes.txt",
	}
	for _, cmd := range writes {
		a := analyze(t, cmd)
		if len(a.Operations) == 0 || a.Operations[0].Effects&ShellWrite == 0 {
			t.Fatalf("%q: want ShellWrite, got %+v", cmd, a.Operations)
		}
		if ev := evalShell(t, pe, ask, cmd); ev.Decision == DecisionAllow {
			t.Fatalf("%q in Ask: decision = allow, want refused", cmd)
		}
	}

	unknowns := []string{
		"git diff $OPTS HEAD",
		"git log \"$FLAG\"",
		"git grep -O less ShellRead",
		"git grep -nO ShellRead",
		"git grep --open-files-in-pager=vim ShellRead",
		"git grep $PAT",
		"git grep --open=vim ShellRead",
		"git grep --op ShellRead",
	}
	for _, cmd := range unknowns {
		a := analyze(t, cmd)
		if len(a.Operations) == 0 || a.Operations[0].Effects&ShellUnknown == 0 {
			t.Fatalf("%q: want ShellUnknown, got %+v", cmd, a.Operations)
		}
		if ev := evalShell(t, pe, ask, cmd); ev.Decision == DecisionAllow {
			t.Fatalf("%q in Ask: decision = allow, want refused", cmd)
		}
	}
}

// GNU sort and file read their long options with getopt_long, which accepts an
// unambiguous prefix, so an abbreviated write option is still a write.
func TestShellGetoptAbbreviatedWriteOptions(t *testing.T) {
	pe, ask := newAskEngine(t)
	for _, cmd := range []string{
		"sort --outp=/tmp/x data.txt",
		"sort --out /tmp/x data.txt",
		"file --comp magic",
	} {
		a := analyze(t, cmd)
		if len(a.Operations) == 0 || a.Operations[0].Effects&ShellWrite == 0 {
			t.Fatalf("%q: want ShellWrite, got %+v", cmd, a.Operations)
		}
		if ev := evalShell(t, pe, ask, cmd); ev.Decision == DecisionAllow {
			t.Fatalf("%q in Ask: decision = allow, want refused", cmd)
		}
	}
	a := analyze(t, "sort --compress=gzip data.txt")
	if len(a.Operations) == 0 || a.Operations[0].Effects&ShellUnknown == 0 {
		t.Fatalf("sort --compress=gzip: want ShellUnknown, got %+v", a.Operations)
	}
	for _, cmd := range []string{"sort -n data.txt", "sort --reverse data.txt", "file README.md"} {
		a := analyze(t, cmd)
		if len(a.Operations) == 0 || a.Operations[0].Effects != ShellRead {
			t.Fatalf("%q: want ShellRead only, got %+v", cmd, a.Operations)
		}
	}
}

// analyzeInWorkspace analyzes cmd in a scratch workspace, with the home folder
// deliberately outside it and no scratch roots: an environment is local only
// when its folder is inside the workspace.
func analyzeInWorkspace(t *testing.T, cmd, ws, home string) ShellAnalysis {
	t.Helper()
	a, err := AnalyzeShell(ShellInput{Command: cmd, WorkspaceRoot: ws, Dir: ws, HomeDir: home})
	if err != nil {
		t.Fatalf("AnalyzeShell(%q): %v", cmd, err)
	}
	return a
}

func TestAnInstallIntoTheWorkspacesEnvironmentIsAWrite(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	commands := []string{
		".venv/bin/pip install x",
		".venv/bin/pip -q install x",
		".venv/bin/pip3 install -r r.txt",
		".venv/bin/python -m pip install x",
		"cd sub && .venv/bin/pip install x",
		filepath.Join(ws, ".venv", "bin", "pip") + " install x",
		"python3 -m venv .venv && .venv/bin/pip install x",
	}
	for _, cmd := range commands {
		a := analyzeInWorkspace(t, cmd, ws, home)
		for _, op := range a.Operations {
			if op.Effects&ShellEnvironment != 0 {
				t.Fatalf("%q: op %q still has ShellEnvironment (%b)", cmd, op.Executable.Value, op.Effects)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(ws, ".venv")); !os.IsNotExist(err) {
		t.Fatalf(".venv exists after analysis: %v", err)
	}
}

func TestAnInstallAnywhereElseIsAnEnvironmentChange(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	commands := []string{
		"pip install x",
		"/usr/bin/pip install x",
		"~/envs/a/bin/pip install x",
		"../other/.venv/bin/pip install x",
		"cd .. && .venv/bin/pip install x",
		".venv/bin/pip install --user x",
		".venv/bin/pip install --prefix=/usr x",
		"python3 -m pip install x",
		".venv/bin/pip install x && pip install y",
	}
	for _, cmd := range commands {
		a := analyzeInWorkspace(t, cmd, ws, home)
		found := false
		for _, op := range a.Operations {
			if op.Effects&ShellEnvironment != 0 {
				found = true
			}
		}
		if !found {
			t.Fatalf("%q: no operation has ShellEnvironment (%+v)", cmd, a.Operations)
		}
	}
}

func TestALinkedEnvironmentOutsideIsAnEnvironmentChange(t *testing.T) {
	ws := t.TempDir()
	home := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(ws, ".venv")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	a := analyzeInWorkspace(t, ".venv/bin/pip install x", ws, home)
	if len(a.Operations) == 0 || a.Operations[0].Effects&ShellEnvironment == 0 {
		t.Fatalf("linked environment: want ShellEnvironment, got %+v", a.Operations)
	}
}

func TestPipThroughPythonKeepsOtherSubcommands(t *testing.T) {
	a := analyzeInWorkspace(t, "python3 -m pip --version", t.TempDir(), t.TempDir())
	if len(a.Operations) == 0 || a.Operations[0].Effects&ShellUnknown == 0 {
		t.Fatalf("python3 -m pip --version: want ShellUnknown, got %+v", a.Operations)
	}
}
