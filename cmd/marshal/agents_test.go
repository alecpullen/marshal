package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/repo"
	"marshal/internal/testenv"
	"marshal/internal/trust"
)

func TestMain(m *testing.M) {
	os.Exit(testenv.Run(m))
}

// newAgentRepo makes a repository of its own at a fresh root and answers the
// root with a subdirectory well inside it: `marshal agents allow sub` must
// land on the root.
func newAgentRepo(t *testing.T) (root, sub string) {
	t.Helper()
	root = t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatalf("make the repository: %v", err)
	}
	sub = filepath.Join(root, "internal", "deep")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("make the subdirectory: %v", err)
	}
	return root, sub
}

// runAgentsCmd runs `marshal agents ...` through the real dispatcher and
// answers what it wrote and what it returned.
func runAgentsCmd(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errBuf bytes.Buffer
	err = run(context.Background(), append([]string{"agents"}, args...), strings.NewReader(""), &out, &errBuf)
	return out.String(), errBuf.String(), err
}

// TestAgentsLoginRunsInTheAccountsFolder: `marshal agents login claude sam`
// runs the agent's own sign-in program — never the real claude in a test — in
// this terminal, with the account's folder in CLAUDE_CONFIG_DIR and no
// arguments.
func TestAgentsLoginRunsInTheAccountsFolder(t *testing.T) {
	home := isolateHome(t)
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "seen")
	script := "#!/bin/sh\n" +
		"echo \"$CLAUDE_CONFIG_DIR|$#|$*\" > " + marker + "\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatalf("write the fake program: %v", err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	accountDir := config.ExternalAgentAccountPath(home, "claude", "sam")
	if err := os.MkdirAll(accountDir, 0o700); err != nil {
		t.Fatalf("make the account folder: %v", err)
	}
	if err := config.SaveUserConfigExternalAgents(config.UserConfigPath(home), map[string]config.ExternalAgentConfig{
		"claude": {
			Label: "Claude Agent", Command: "claude-agent-acp",
			Program: "claude", ProgramEnv: "CLAUDE_CODE_EXECUTABLE",
			Accounts: map[string]config.ExternalAgentAccount{
				"sam": {Label: "Sam", Dir: accountDir},
			},
		},
	}); err != nil {
		t.Fatalf("seed the config: %v", err)
	}

	stdout, stderr, err := runAgentsCmd(t, "login", "claude", "sam")
	if err != nil {
		t.Fatalf("agents login claude sam: %v", err)
	}
	if stdout != "" || stderr != "" {
		t.Errorf("the program wrote stdout %q and stderr %q", stdout, stderr)
	}
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("the sign-in program did not run: %v", err)
	}
	if got, want := strings.TrimSpace(string(data)), accountDir+"|0|"; got != want {
		t.Fatalf("the program saw %q, want %q", got, want)
	}
}

// TestAgentsLoginSplitsTheSignInCommand: an agent whose catalog sign-in is a
// command line ("opencode auth login") runs its program with those arguments,
// not a file named for the whole line.
func TestAgentsLoginSplitsTheSignInCommand(t *testing.T) {
	home := isolateHome(t)
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "seen")
	script := "#!/bin/sh\n" +
		"echo \"$#|$*\" > " + marker + "\n"
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte(script), 0o755); err != nil {
		t.Fatalf("write the fake program: %v", err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := config.SaveUserConfigExternalAgents(config.UserConfigPath(home), map[string]config.ExternalAgentConfig{
		"opencode": {Label: "OpenCode", Command: "opencode"},
	}); err != nil {
		t.Fatalf("seed the config: %v", err)
	}

	if _, _, err := runAgentsCmd(t, "login", "opencode"); err != nil {
		t.Fatalf("agents login opencode: %v", err)
	}
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("the sign-in program did not run: %v", err)
	}
	if got, want := strings.TrimSpace(string(data)), "2|auth login"; got != want {
		t.Fatalf("the program saw %q, want %q", got, want)
	}
}

func TestAgentsAllowResolvesTheRepositoryRoot(t *testing.T) {
	home := isolateHome(t)
	root, sub := newAgentRepo(t)

	stdout, stderr, err := runAgentsCmd(t, "allow", sub)
	if err != nil {
		t.Fatalf("agents allow: %v", err)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want nothing", stderr)
	}
	want := "External agents may run in " + trust.Canonicalize(repo.Root(sub)) + ". They read this project's own agent settings and hooks.\n"
	if stdout != want {
		t.Errorf("stdout = %q, want %q", stdout, want)
	}
	if root != repo.Root(sub) {
		t.Fatalf("the fixture's root %q is not the repository root of %q", root, sub)
	}

	// The allow-list holds the root, so a session that resolves its project
	// the same way finds it allowed.
	projects := trust.NewAgentProjects(config.DataDir(home))
	allowed, err := projects.Allowed(root)
	if err != nil {
		t.Fatalf("allowed: %v", err)
	}
	if !allowed {
		t.Errorf("the root %q is not allowed after allowing its subdirectory", root)
	}
	dirs, err := projects.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(dirs) != 1 || dirs[0] != trust.Canonicalize(root) {
		t.Errorf("list = %v, want the one root %q", dirs, trust.Canonicalize(root))
	}
}

func TestAgentsList(t *testing.T) {
	isolateHome(t)
	firstRoot, firstSub := newAgentRepo(t)
	secondRoot, secondSub := newAgentRepo(t)
	for _, sub := range []string{secondSub, firstSub} {
		if _, _, err := runAgentsCmd(t, "allow", sub); err != nil {
			t.Fatalf("agents allow %s: %v", sub, err)
		}
	}

	stdout, stderr, err := runAgentsCmd(t, "list")
	if err != nil {
		t.Fatalf("agents list: %v", err)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want nothing", stderr)
	}
	// List is sorted, so the roots come back in order however they were
	// allowed.
	roots := []string{trust.Canonicalize(firstRoot), trust.Canonicalize(secondRoot)}
	if roots[0] > roots[1] {
		roots[0], roots[1] = roots[1], roots[0]
	}
	if got, want := stdout, roots[0]+"\n"+roots[1]+"\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}

	// Revoke takes one back and list shows it gone.
	if _, _, err := runAgentsCmd(t, "revoke", firstSub); err != nil {
		t.Fatalf("agents revoke: %v", err)
	}
	stdout, _, err = runAgentsCmd(t, "list")
	if err != nil {
		t.Fatalf("agents list after revoke: %v", err)
	}
	if got, want := stdout, roots[1]+"\n"; got != want {
		t.Errorf("stdout after revoke = %q, want %q", got, want)
	}
}

func TestAgentsUnknownVerb(t *testing.T) {
	isolateHome(t)

	stdout, stderr, err := runAgentsCmd(t, "nonsense")
	if err == nil {
		t.Fatal("an unknown verb returned no error")
	}
	if got := exitCode(err); got != 2 {
		t.Errorf("exit code = %d, want 2", got)
	}
	if !strings.Contains(err.Error(), "unknown verb") {
		t.Errorf("error %q does not name the unknown verb", err)
	}
	if !strings.Contains(err.Error(), agentsUsage) {
		t.Errorf("error %q does not print the usage", err)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want nothing: the usage goes to stderr", stdout)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want nothing: main prints the returned error", stderr)
	}
}

// TestAgentsLoginRunsTheConfiguredProgram: an entry that names its own copy of
// the program signs in with that copy, and not with the one on PATH.
func TestAgentsLoginRunsTheConfiguredProgram(t *testing.T) {
	home := isolateHome(t)
	marker := filepath.Join(t.TempDir(), "seen")
	write := func(name string) string {
		path := filepath.Join(t.TempDir(), "claude")
		if err := os.WriteFile(path, []byte("#!/bin/sh\necho "+name+" > "+marker+"\n"), 0o755); err != nil {
			t.Fatalf("write the %s program: %v", name, err)
		}
		return path
	}
	configured, onPath := write("configured"), write("path")
	t.Setenv("PATH", filepath.Dir(onPath)+string(os.PathListSeparator)+os.Getenv("PATH"))
	save := func(program string) {
		if err := config.SaveUserConfigExternalAgents(config.UserConfigPath(home), map[string]config.ExternalAgentConfig{
			"claude": {
				Label: "Claude Agent", Command: "claude-agent-acp",
				Program: program, ProgramEnv: "CLAUDE_CODE_EXECUTABLE",
			},
		}); err != nil {
			t.Fatalf("seed the config: %v", err)
		}
	}

	save(configured)
	if _, _, err := runAgentsCmd(t, "login", "claude"); err != nil {
		t.Fatalf("agents login claude: %v", err)
	}
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("the sign-in program did not run: %v", err)
	}
	if got := strings.TrimSpace(string(data)); got != "configured" {
		t.Fatalf("the %s program ran, want the configured one", got)
	}

	save(filepath.Join(t.TempDir(), "claude"))
	if _, _, err := runAgentsCmd(t, "login", "claude"); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("login with a missing program = %v, want it to say so", err)
	}
}

// TestAccountAddOwnerOnly: `marshal agents account add` sets the owner limit,
// refuses it without a person, and clears it with --owner-only=false.
func TestAccountAddOwnerOnly(t *testing.T) {
	home := isolateHome(t)
	if err := config.SaveUserConfigExternalAgents(config.UserConfigPath(home), map[string]config.ExternalAgentConfig{
		"claude": {
			Label: "Claude Agent", Command: "claude-agent-acp",
			Program: "claude", ProgramEnv: "CLAUDE_CODE_EXECUTABLE",
		},
	}); err != nil {
		t.Fatalf("seed external agents: %v", err)
	}

	if _, _, err := runAgentsCmd(t, "account", "add", "claude", "sam", "--person", "sam@example.com", "--owner-only"); err != nil {
		t.Fatalf("account add --owner-only: %v", err)
	}
	cfg, err := config.LoadLayers(config.LoadOptions{HomeDir: home, WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if account := cfg.Merged.ExternalAgents["claude"].Accounts["sam"]; !account.OwnerOnly || account.Person != "sam@example.com" {
		t.Fatalf("account = %+v, want ownerOnly with sam", account)
	}

	if _, _, err := runAgentsCmd(t, "account", "add", "claude", "bob", "--owner-only"); err == nil ||
		!strings.Contains(err.Error(), "say whose account this is before limiting it to them") {
		t.Fatalf("account add --owner-only without a person = %v, want the refusal", err)
	}

	if _, _, err := runAgentsCmd(t, "account", "add", "claude", "sam", "--owner-only=false"); err != nil {
		t.Fatalf("account add --owner-only=false: %v", err)
	}
	cfg, err = config.LoadLayers(config.LoadOptions{HomeDir: home, WorkingDir: t.TempDir()})
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if account := cfg.Merged.ExternalAgents["claude"].Accounts["sam"]; account.OwnerOnly {
		t.Fatalf("account = %+v, want the owner limit cleared", account)
	}
}

// TestLoginRunsAntigravitysSignIn: `marshal agents login antigravity` prepares
// the agent's folder and runs its sign-in with the folder as an argument.
func TestLoginRunsAntigravitysSignIn(t *testing.T) {
	home := isolateHome(t)
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "seen")
	script := "#!/bin/sh\n" +
		"echo \"$#|$*\" > " + marker + "\n"
	if err := os.WriteFile(filepath.Join(bin, "agy"), []byte(script), 0o755); err != nil {
		t.Fatalf("write the fake program: %v", err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	dir := config.ExternalAgentAccountPath(home, "antigravity", config.ExternalAgentMainAccount)
	if err := config.SaveUserConfigExternalAgents(config.UserConfigPath(home), map[string]config.ExternalAgentConfig{
		"antigravity": {
			Label: "Antigravity", Command: "agy", Args: []string{"acp"},
			AskMode: "default", ActMode: "default", Dir: dir,
		},
	}); err != nil {
		t.Fatalf("seed the config: %v", err)
	}

	if _, _, err := runAgentsCmd(t, "login", "antigravity"); err != nil {
		t.Fatalf("agents login antigravity: %v", err)
	}
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("the sign-in program did not run: %v", err)
	}
	want := "4|acp --login --gemini-dir " + filepath.Join(dir, ".gemini")
	if got := strings.TrimSpace(string(data)); got != want {
		t.Fatalf("the program saw %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, ".gemini", "antigravity-cli", "settings.json")); err != nil {
		t.Errorf("the folder was not prepared: %v", err)
	}
}

// TestLoginRefusesAnUnaddedAgent: an entry that is not added yet is told how
// to add it.
func TestLoginRefusesAnUnaddedAgent(t *testing.T) {
	isolateHome(t)
	_, _, err := runAgentsCmd(t, "login", "antigravity")
	if err == nil {
		t.Fatal("agents login antigravity succeeded with no entry")
	}
	if !strings.Contains(err.Error(), "not added yet") || !strings.Contains(err.Error(), "Settings › External agents") {
		t.Fatalf("error = %q, want the way to add it", err)
	}
}

// TestAccountAddRefusesMainForAntigravity: an account of an agent with its own
// folder may not take the main folder's name.
func TestAccountAddRefusesMainForAntigravity(t *testing.T) {
	home := isolateHome(t)
	if err := config.SaveUserConfigExternalAgents(config.UserConfigPath(home), map[string]config.ExternalAgentConfig{
		"antigravity": {
			Label: "Antigravity", Command: "agy", Args: []string{"acp"},
			AskMode: "default", ActMode: "default",
			Dir: config.ExternalAgentAccountPath(home, "antigravity", config.ExternalAgentMainAccount),
		},
	}); err != nil {
		t.Fatalf("seed external agents: %v", err)
	}
	_, _, err := runAgentsCmd(t, "account", "add", "antigravity", "main")
	if err == nil || !strings.Contains(err.Error(), "own sign-in") {
		t.Fatalf("account add main = %v, want it refused as the agent's own sign-in", err)
	}
	if _, _, err := runAgentsCmd(t, "account", "add", "antigravity", "sam"); err != nil {
		t.Fatalf("account add antigravity sam: %v", err)
	}
}

// TestAccountRemoveMainSaysNoAccount: removing main, which can never have been
// added as an account, says the agent has no such account.
func TestAccountRemoveMainSaysNoAccount(t *testing.T) {
	home := isolateHome(t)
	if err := config.SaveUserConfigExternalAgents(config.UserConfigPath(home), map[string]config.ExternalAgentConfig{
		"antigravity": {
			Label: "Antigravity", Command: "agy", Args: []string{"acp"},
			AskMode: "default", ActMode: "default",
			Dir: config.ExternalAgentAccountPath(home, "antigravity", config.ExternalAgentMainAccount),
		},
	}); err != nil {
		t.Fatalf("seed external agents: %v", err)
	}
	_, _, err := runAgentsCmd(t, "account", "remove", "antigravity", "main")
	if err == nil || !strings.Contains(err.Error(), `has no account "main"`) {
		t.Fatalf("account remove main = %v, want no account named main", err)
	}
}
