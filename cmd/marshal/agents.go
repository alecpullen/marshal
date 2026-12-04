package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"marshal/internal/app/config"
	"marshal/internal/repo"
	"marshal/internal/trust"
)

// agentsUsage is what `marshal agents` prints for a verb it does not know.
const agentsUsage = `usage: marshal agents <verb> [dir]

  allow [dir]    let external agents run in the project containing dir
                 (default: the working directory)
  revoke [dir]   take that back
  list           print the projects external agents may run in`

// usageError is a refusal that names the usage it wanted and asks the process
// to exit 2, the status an unknown verb has. main() reads it through its
// ExitCode method.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

// ExitCode is the status the process ends with: 2 for a usage error.
func (e *usageError) ExitCode() int { return 2 }

// runAgents implements `marshal agents <allow|revoke|list>`: it lets external
// agents run in a project and takes that back (D5). The list lives in the data
// directory, so it is the user's answer, shared by every project they open.
func runAgents(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return &usageError{msg: "marshal agents: a verb is required\n" + agentsUsage}
	}
	switch args[0] {
	case "allow", "revoke":
		root, err := agentsProjectDir(args[0], args[1:])
		if err != nil {
			return err
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("marshal agents %s: find home directory: %w", args[0], err)
		}
		projects := trust.NewAgentProjects(config.DataDir(home))
		if args[0] == "revoke" {
			return projects.Revoke(root)
		}
		if err := projects.Allow(root); err != nil {
			return fmt.Errorf("marshal agents allow: %w", err)
		}
		fmt.Fprintf(stdout, "External agents may run in %s. They read this project's own agent settings and hooks.\n", root)
		return nil
	case "list":
		if len(args) > 1 {
			return fmt.Errorf("marshal agents list: unexpected argument %q", args[1])
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return fmt.Errorf("marshal agents list: find home directory: %w", err)
		}
		dirs, err := trust.NewAgentProjects(config.DataDir(home)).List()
		if err != nil {
			return fmt.Errorf("marshal agents list: %w", err)
		}
		for _, dir := range dirs {
			fmt.Fprintln(stdout, dir)
		}
		return nil
	default:
		return &usageError{msg: fmt.Sprintf("marshal agents: unknown verb %q\n%s", args[0], agentsUsage)}
	}
}

// agentsProjectDir is the project a verb acts on: the root of the repository
// containing dir, anchored as project state is, and canonicalized so a project
// reached through a symlink is the project that was allowed. A directory that
// is not in a repository is itself. dir defaults to the working directory.
func agentsProjectDir(verb string, args []string) (string, error) {
	if len(args) > 1 {
		return "", fmt.Errorf("marshal agents %s: at most one directory", verb)
	}
	dir := ""
	if len(args) == 1 {
		dir = args[0]
		if strings.HasPrefix(dir, "-") {
			return "", fmt.Errorf("marshal agents %s: unexpected flag %q", verb, dir)
		}
	} else {
		wd, err := os.Getwd()
		if err != nil {
			return "", fmt.Errorf("marshal agents %s: find working directory: %w", verb, err)
		}
		dir = wd
	}
	return trust.Canonicalize(repo.Root(dir)), nil
}
