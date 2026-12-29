package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	"marshal/internal/app/config"
	"marshal/internal/extagent"
	"marshal/internal/repo"
	"marshal/internal/trust"
)

// agentsUsage is what `marshal agents` prints for a verb it does not know.
const agentsUsage = `usage: marshal agents <verb> [args]

  allow [dir]    let external agents run in the project containing dir
                 (default: the working directory)
  revoke [dir]   take that back
  list           print the projects external agents may run in, and the
                 configured agents with their accounts
  account add <agent> <account> [--label NAME] [--person LOGIN] [--owner-only]
                 add an account of an agent, with a private folder; --owner-only
                 lets only --person send messages on it (--owner-only=false clears it)
  account remove <agent> <account>
                 stop offering that account (its folder is kept)
  login <agent> [account]
                 run the agent's own sign-in program in this terminal`

// usageError is a refusal that names the usage it wanted and asks the process
// to exit 2, the status an unknown verb has. main() reads it through its
// ExitCode method.
type usageError struct{ msg string }

func (e *usageError) Error() string { return e.msg }

// ExitCode is the status the process ends with: 2 for a usage error.
func (e *usageError) ExitCode() int { return 2 }

// exitError carries the exit status of a program Marshal ran in the terminal,
// so `marshal agents login` ends with the program's own status.
type exitError struct{ code int }

func (e *exitError) Error() string {
	return fmt.Sprintf("the program exited with status %d", e.code)
}

// ExitCode is the program's own exit status.
func (e *exitError) ExitCode() int { return e.code }

// runAgents implements `marshal agents`: it lets external agents run in a
// project and takes that back (D5), adds and removes an agent's accounts, and
// runs the agent's own sign-in program. The list lives in the data directory,
// so it is the user's answer, shared by every project they open.
func runAgents(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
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
		return listAgentAccounts(home, stdout)
	case "account":
		return runAgentsAccount(args[1:], stdout)
	case "login":
		return runAgentsLogin(ctx, args[1:], stdin, stdout, stderr)
	default:
		return &usageError{msg: fmt.Sprintf("marshal agents: unknown verb %q\n%s", args[0], agentsUsage)}
	}
}

// listAgentAccounts prints each configured agent, with each of its accounts
// under it.
func listAgentAccounts(home string, stdout io.Writer) error {
	cfg, err := loadAgentsConfig(home)
	if err != nil {
		return fmt.Errorf("marshal agents list: %w", err)
	}
	names := make([]string, 0, len(cfg.ExternalAgents))
	for name := range cfg.ExternalAgents {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		agent := cfg.ExternalAgents[name]
		if agent.Person != "" {
			fmt.Fprintf(stdout, "%s (%s)\n", name, agent.Person)
		} else {
			fmt.Fprintln(stdout, name)
		}
		accounts := make([]string, 0, len(agent.Accounts))
		for account := range agent.Accounts {
			accounts = append(accounts, account)
		}
		sort.Strings(accounts)
		for _, accountName := range accounts {
			account := agent.Accounts[accountName]
			label := account.Label
			if label == "" {
				label = accountName
			}
			fmt.Fprintf(stdout, "  %s@%s (%s) %s\n", name, accountName, label, account.Dir)
		}
	}
	return nil
}

// runAgentsAccount implements `marshal agents account add|remove`.
func runAgentsAccount(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return &usageError{msg: "marshal agents account: a verb is required\n" + agentsUsage}
	}
	verb := args[0]
	if verb != "add" && verb != "remove" {
		return &usageError{msg: fmt.Sprintf("marshal agents account: unknown verb %q\n%s", verb, agentsUsage)}
	}
	var positional []string
	var label, person string
	var labelSet, personSet, ownerOnlySet, ownerOnly bool
	rest := args[1:]
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		switch {
		case arg == "--label", arg == "--person":
			if i+1 >= len(rest) {
				return fmt.Errorf("marshal agents account %s: %s needs a value", verb, arg)
			}
			i++
			if arg == "--label" {
				label, labelSet = rest[i], true
			} else {
				person, personSet = rest[i], true
			}
		case arg == "--owner-only":
			ownerOnly, ownerOnlySet = true, true
		case strings.HasPrefix(arg, "--owner-only="):
			value, err := strconv.ParseBool(strings.TrimPrefix(arg, "--owner-only="))
			if err != nil {
				return fmt.Errorf("marshal agents account %s: --owner-only needs true or false", verb)
			}
			ownerOnly, ownerOnlySet = value, true
		case strings.HasPrefix(arg, "--label="):
			label, labelSet = strings.TrimPrefix(arg, "--label="), true
		case strings.HasPrefix(arg, "--person="):
			person, personSet = strings.TrimPrefix(arg, "--person="), true
		case strings.HasPrefix(arg, "-"):
			return fmt.Errorf("marshal agents account %s: unexpected flag %q", verb, arg)
		default:
			positional = append(positional, arg)
		}
	}
	if len(positional) != 2 {
		return &usageError{msg: fmt.Sprintf("marshal agents account %s: needs <agent> <account>\n%s", verb, agentsUsage)}
	}
	agentName, accountName := positional[0], positional[1]
	if !config.ValidExternalAgentName(accountName) {
		return fmt.Errorf("marshal agents account %s: account name %q must be lower-case letters, digits and dashes", verb, accountName)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("marshal agents account %s: find home directory: %w", verb, err)
	}
	cfg, err := loadAgentsConfig(home)
	if err != nil {
		return fmt.Errorf("marshal agents account %s: %w", verb, err)
	}
	if _, err := cfg.ExternalAgent(agentName); err != nil {
		return fmt.Errorf("marshal agents account %s: %w", verb, err)
	}
	held := cfg.ExternalAgents[agentName]
	if config.ExternalAgentOwnFolder(held) && accountName == config.ExternalAgentMainAccount && verb != "remove" {
		return fmt.Errorf("marshal agents account %s: account name %q is the agent's own sign-in", verb, accountName)
	}
	if config.ExternalAgentAccountDir(held) == "" && !config.ExternalAgentOwnFolder(held) {
		return fmt.Errorf("marshal agents account %s: external agent %q has no account sign-in folder", verb, agentName)
	}
	next := make(map[string]config.ExternalAgentConfig, len(cfg.ExternalAgents))
	for name, entry := range cfg.ExternalAgents {
		next[name] = entry
	}
	accounts := make(map[string]config.ExternalAgentAccount, len(held.Accounts)+1)
	for name, account := range held.Accounts {
		accounts[name] = account
	}
	account, exists := accounts[accountName]
	if verb == "remove" {
		if !exists {
			return fmt.Errorf("marshal agents account remove: external agent %q has no account %q", agentName, accountName)
		}
		delete(accounts, accountName)
		held.Accounts = accounts
		next[agentName] = held
		if err := config.SaveUserConfigExternalAgents(config.UserConfigPath(home), next); err != nil {
			return fmt.Errorf("marshal agents account remove: %w", err)
		}
		fmt.Fprintln(stdout, account.Dir)
		return nil
	}
	if !exists {
		account.Dir = config.ExternalAgentAccountPath(home, agentName, accountName)
		if err := os.MkdirAll(account.Dir, 0o700); err != nil {
			return fmt.Errorf("marshal agents account add: make the account's folder: %w", err)
		}
		if err := os.Chmod(account.Dir, 0o700); err != nil {
			return fmt.Errorf("marshal agents account add: make the account's folder private: %w", err)
		}
	}
	if labelSet {
		account.Label = label
	}
	if personSet {
		account.Person = person
	}
	if ownerOnlySet {
		account.OwnerOnly = ownerOnly
	}
	accounts[accountName] = account
	held.Accounts = accounts
	next[agentName] = held
	validate := cfg
	validate.ExternalAgents = next
	if _, err := validate.ExternalAgent(agentName + "@" + accountName); err != nil {
		return fmt.Errorf("marshal agents account add: %w", err)
	}
	if err := config.SaveUserConfigExternalAgents(config.UserConfigPath(home), next); err != nil {
		return fmt.Errorf("marshal agents account add: %w", err)
	}
	fmt.Fprintf(stdout, "Account %s@%s uses %s. Sign in with: marshal agents login %s %s\n",
		agentName, accountName, account.Dir, agentName, accountName)
	return nil
}

// runAgentsLogin implements `marshal agents login <agent> [account]`: it runs
// the agent's own sign-in program in this terminal with the account's folder,
// passes no arguments, and answers the program's exit status.
func runAgentsLogin(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) < 1 || len(args) > 2 {
		return &usageError{msg: "marshal agents login: needs <agent> [account]\n" + agentsUsage}
	}
	agentName := args[0]
	fullName := agentName
	if len(args) == 2 {
		if !config.ValidExternalAgentName(args[1]) {
			return fmt.Errorf("marshal agents login: account name %q must be lower-case letters, digits and dashes", args[1])
		}
		fullName = agentName + "@" + args[1]
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("marshal agents login: find home directory: %w", err)
	}
	cfg, err := loadAgentsConfig(home)
	if err != nil {
		return fmt.Errorf("marshal agents login: %w", err)
	}
	resolved, err := cfg.ExternalAgent(fullName)
	if err != nil {
		if _, ok := cfg.ExternalAgents[agentName]; !ok {
			return fmt.Errorf("marshal agents login: external agent %q is not added yet. Add it in Settings › External agents, then sign in", agentName)
		}
		return fmt.Errorf("marshal agents login: %w", err)
	}
	known, ok := extagent.CatalogFor(resolved.Command)
	if !ok || known.SignIn == "" {
		return fmt.Errorf("marshal agents login: Marshal knows no sign-in program for %q", fullName)
	}
	if err := extagent.PrepareFolder(resolved); err != nil {
		return fmt.Errorf("marshal agents login: %w", err)
	}
	program, args := extagent.SignInCommand(known, resolved)
	if program == "" {
		return fmt.Errorf("marshal agents login: Marshal knows no sign-in program for %q", fullName)
	}
	// The entry may name its own copy of the program. Signing in runs that copy,
	// the one Marshal starts the agent with, and not the first one on PATH.
	resolvedProgram, err := extagent.ResolveProgram(resolved, resolved.Title(fullName))
	if err != nil {
		return fmt.Errorf("marshal agents login: %w", err)
	}
	if resolvedProgram != "" {
		program = resolvedProgram
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	env := os.Environ()
	if dirVar := config.ExternalAgentAccountDir(resolved); dirVar != "" {
		if dir := resolved.Env[dirVar]; dir != "" {
			env = setEnvValue(env, dirVar, dir)
		}
	}
	cmd.Env = env
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return &exitError{code: exitErr.ExitCode()}
		}
		return fmt.Errorf("marshal agents login: %w", err)
	}
	return nil
}

// loadAgentsConfig reads the user config the way the daemon's manager does:
// defaults and the user file, with no project layer.
func loadAgentsConfig(home string) (config.Config, error) {
	l, err := config.LoadLayers(config.LoadOptions{HomeDir: home, WorkingDir: home, SkipProjectConfig: true})
	if err != nil {
		return config.Config{}, err
	}
	return l.Merged, nil
}

// setEnvValue answers env with name set to value, replacing any entry it had.
func setEnvValue(env []string, name, value string) []string {
	prefix := name + "="
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			continue
		}
		out = append(out, entry)
	}
	return append(out, prefix+value)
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
