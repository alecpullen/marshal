package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"marshal/internal/agentsetup"
	"marshal/internal/app/config"
	"marshal/internal/daemon"
	"marshal/internal/repo"
)

// mcpSetupDaemonFor builds the daemon client setup talks to. It is indirected
// so tests can inject a scripted daemon.
var mcpSetupDaemonFor = func(socket string) agentsetup.Daemon { return daemon.NewClient(socket) }

// mcpSetupHomeDir answers the home directory setup resolves paths against.
var mcpSetupHomeDir = os.UserHomeDir

// mcpSetupWorkDir answers the directory the command is run from.
var mcpSetupWorkDir = os.Getwd

// runMCPSetup implements `marshal mcp setup AGENT [--print] [--yes] [--force]`.
func runMCPSetup(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	var (
		agentName string
		printOnly bool
		assumeYes bool
		force     bool
	)
	for _, arg := range args {
		switch arg {
		case "--print":
			printOnly = true
		case "--yes", "-y":
			assumeYes = true
		case "--force":
			force = true
		case "--help", "-h":
			fmt.Fprintln(stdout, "usage: marshal mcp setup AGENT [--print] [--yes] [--force]")
			fmt.Fprintln(stdout, "agents: claude-code, antigravity")
			return nil
		default:
			if strings.HasPrefix(arg, "-") {
				return fmt.Errorf("marshal mcp setup: unknown flag %q", arg)
			}
			if agentName != "" {
				return fmt.Errorf("marshal mcp setup: unexpected argument %q", arg)
			}
			agentName = arg
		}
	}
	if agentName == "" {
		return errors.New("marshal mcp setup: name an agent: claude-code or antigravity")
	}
	agent, err := agentsetup.ParseAgent(agentName)
	if err != nil {
		return fmt.Errorf("marshal mcp setup: %w", err)
	}

	workDir, err := mcpSetupWorkDir()
	if err != nil {
		return fmt.Errorf("marshal mcp setup: find the working directory: %w", err)
	}
	projectRoot := repo.FindRoot(workDir)
	if projectRoot == "" {
		return fmt.Errorf("marshal mcp setup: run this inside the project: %s is not in a git repository", workDir)
	}

	home, err := mcpSetupHomeDir()
	if err != nil {
		return fmt.Errorf("marshal mcp setup: find home directory: %w", err)
	}
	claudeDir := os.Getenv("CLAUDE_CONFIG_DIR")
	if strings.TrimSpace(claudeDir) == "" {
		claudeDir = filepath.Join(home, ".claude")
	}
	marshalCmd, err := agentMarshalCommand()
	if err != nil {
		return fmt.Errorf("marshal mcp setup: find this marshal program: %w", err)
	}

	opts := agentsetup.Options{
		Agent:       agent,
		Home:        home,
		ConfigDir:   config.UserDir(home),
		ClaudeDir:   claudeDir,
		ProjectRoot: projectRoot,
		Marshal:     marshalCmd,
		Force:       force,
	}
	d := mcpSetupDaemonFor(config.DaemonSocketPath(home))
	steps, notes, err := agentsetup.Plan(ctx, d, opts)
	if err != nil {
		return fmt.Errorf("marshal mcp setup: %w", err)
	}

	for _, step := range steps {
		fmt.Fprintf(stdout, "  - %s\n", step.Words)
	}
	for _, note := range notes {
		fmt.Fprintf(stdout, "Note: %s\n", note)
	}
	if len(steps) == 0 {
		fmt.Fprintln(stdout, "Everything is already set up.")
		return nil
	}
	if printOnly {
		return nil
	}
	if !assumeYes {
		fmt.Fprint(stdout, "Make these changes? [y/N] ")
		line, readErr := bufio.NewReader(stdin).ReadString('\n')
		answer := strings.ToLower(strings.TrimSpace(line))
		if answer == "" && readErr != nil {
			fmt.Fprintln(stdout, "No answer; nothing changed.")
			return nil
		}
		if answer != "y" && answer != "yes" {
			fmt.Fprintln(stdout, "Nothing changed.")
			return nil
		}
	}

	var done []string
	for _, step := range steps {
		if err := step.Apply(ctx); err != nil {
			if len(done) == 0 {
				return fmt.Errorf("marshal mcp setup: %s: %w", step.Words, err)
			}
			return fmt.Errorf("marshal mcp setup: %s: %w (done: %s)", step.Words, err, strings.Join(done, "; "))
		}
		done = append(done, step.Words)
		fmt.Fprintf(stdout, "Done: %s\n", step.Words)
	}
	fmt.Fprintf(stdout, "Restart %s to pick up the change.\n", agent)
	return nil
}

// agentMarshalCommand is the command an agent runs. When the `marshal` on PATH
// is this same program, its PATH location is used, so a package manager's
// symlink keeps working across upgrades; otherwise this executable's own path.
func agentMarshalCommand() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	onPath, err := exec.LookPath("marshal")
	if err == nil && sameFile(onPath, exe) {
		return onPath, nil
	}
	return exe, nil
}

// sameFile reports whether a and b name the same file.
func sameFile(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}
