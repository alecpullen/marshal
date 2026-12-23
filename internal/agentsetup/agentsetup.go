// Package agentsetup connects an outside agent to the local Marshal daemon:
// its MCP client and credential, the client's grant on this project, the
// agent's server entry, and the marshal-factory skill.
package agentsetup

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strings"

	"marshal/internal/daemon"
)

// Agent is one agent this package can connect.
type Agent string

const (
	ClaudeCode  Agent = "claude-code"
	Antigravity Agent = "antigravity"
)

// ParseAgent answers the agent a name means, or an error that lists them.
func ParseAgent(name string) (Agent, error) {
	switch Agent(strings.TrimSpace(name)) {
	case ClaudeCode:
		return ClaudeCode, nil
	case Antigravity:
		return Antigravity, nil
	default:
		return "", fmt.Errorf("unknown agent %q: choose %s or %s", name, ClaudeCode, Antigravity)
	}
}

// Daemon is what setup asks of the daemon; *daemon.Client satisfies it.
type Daemon interface {
	OwnerJSON(ctx context.Context, method, path string, in, out any) error
	PostMCP(ctx context.Context, credential string, body []byte) (int, []byte, error)
}

// Options are one run's inputs. Every path is absolute.
type Options struct {
	Agent       Agent
	Home        string
	ConfigDir   string // config.UserDir(home)
	ClaudeDir   string // $CLAUDE_CONFIG_DIR, or ~/.claude
	ProjectRoot string // the checkout's git root
	Marshal     string // the command an agent runs
	Force       bool   // replace a skill that was edited by hand
	// Run runs a program without a shell and answers its combined output.
	Run func(ctx context.Context, name string, args ...string) (string, error)
}

// Step is one change setup will make, in words, and the function that makes it.
type Step struct {
	Words string
	Apply func(ctx context.Context) error
}

// Plan reads the present state and answers the changes still needed, in order.
// It changes nothing. No steps means that everything is in place. Notes are
// things the person must know or do that setup does not do for them.
func Plan(ctx context.Context, d Daemon, o Options) (steps []Step, notes []string, err error) {
	if o.Run == nil {
		o.Run = runCommand
	}
	if o.Agent == "" {
		return nil, nil, fmt.Errorf("agentsetup: no agent named")
	}
	if strings.TrimSpace(o.ProjectRoot) == "" {
		return nil, nil, fmt.Errorf("agentsetup: no project root")
	}

	project, err := findProject(ctx, d, o.ProjectRoot)
	if err != nil {
		return nil, nil, err
	}

	credPath, recordPath := credentialPaths(o)
	credential, hasCredential, err := readCredential(credPath)
	if err != nil {
		return nil, nil, err
	}
	record, hasRecord, err := readClientRecord(recordPath)
	if err != nil {
		return nil, nil, err
	}

	if !hasCredential {
		step := createClientStep(d, o, project, credPath, recordPath)
		steps = append(steps, step)
	} else if hasRecord {
		grantSteps, grantNotes, err := planGrant(ctx, d, record.ClientID, project.factoryID())
		if err != nil {
			var refusal *daemon.OwnerError
			if errors.As(err, &refusal) && refusal.Status == http.StatusNotFound {
				// The client was removed in the Studio; the saved files now
				// point at nothing, so say how to start over.
				notes = append(notes, fmt.Sprintf(
					"The client recorded in %s no longer exists on the daemon; remove %s and %s, then run the command again to create a new client.",
					recordPath, recordPath, credPath))
			} else {
				return nil, nil, err
			}
		}
		steps = append(steps, grantSteps...)
		notes = append(notes, grantNotes...)
	} else {
		listed, err := factoryListsProject(ctx, d, credential, project.factoryID())
		if err != nil {
			return nil, nil, err
		}
		if !listed {
			notes = append(notes, fmt.Sprintf(
				"The credential %s was made by hand and is not recorded by setup; give this client the project in the Studio under Settings, Access.",
				credPath))
		}
	}

	registerSteps, registerNotes, err := planRegister(ctx, o, credPath)
	if err != nil {
		return nil, nil, err
	}
	steps = append(steps, registerSteps...)
	notes = append(notes, registerNotes...)

	skillSteps, skillNotes, err := planSkill(o, skillDir(o), skillFiles())
	if err != nil {
		return nil, nil, err
	}
	steps = append(steps, skillSteps...)
	notes = append(notes, skillNotes...)

	return steps, notes, nil
}

// runCommand runs a program without a shell and answers its combined output.
func runCommand(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return string(out), err
}
