package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"marshal/internal/acpwire"
	"marshal/internal/app/session"
	"marshal/internal/commands"
)

// serviceCommandNames are the TUI-only commands the session's service runs
// itself so a wire client (Studio) can offer them: Commands reports them as
// CommandKindHeadless and Command runs them through the service method instead
// of a registry handler. Kept beside Commands and Command and pinned by a
// test, as headlessCommandNames is kept beside headlessCommands
// (internal/acp/mcpauth.go:21-47).
var serviceCommandNames = map[string]bool{"reflect": true}

// maxActionResults bounds how many results' row actions a session keeps. A
// person drills through one panel at a time, so the newest sixteen results are
// plenty, and the map never grows with the session's life.
const maxActionResults = 16

var (
	errNoCommands  = errors.New("inproc: the session has no command registry")
	errStaleAction = errors.New("inproc: that action is no longer available; run its command again")
)

// Commands lists the session's slash commands in name order, hidden ones
// included. A closed session still answers: it is a read.
func (s *Session) Commands() []acpwire.CommandInfo {
	if s.cmds == nil {
		return nil
	}
	cmds := s.cmds.ListAll()
	if len(cmds) == 0 {
		return nil
	}
	out := make([]acpwire.CommandInfo, len(cmds))
	for i, c := range cmds {
		out[i] = commands.Info(c)
		if serviceCommandNames[strings.ToLower(c.Name)] {
			// A command the service runs itself is headless-capable over
			// the wire even though its registry entry is TUIOnly.
			out[i].Kind = acpwire.CommandKindHeadless
		}
	}
	return out
}

// Command runs the named command's handler over the session with args. It makes
// no busy check (decision 7): a command's handler is the one that decides what
// a running turn means for it.
func (s *Session) Command(ctx context.Context, name string, args []string) (acpwire.CommandResult, error) {
	if s.closed.Load() {
		return acpwire.CommandResult{}, errSessionClosed
	}
	if s.cmds == nil {
		return acpwire.CommandResult{}, errNoCommands
	}
	cmd, ok := s.cmds.Lookup(name)
	if !ok {
		return acpwire.CommandResult{}, fmt.Errorf("inproc: no command /%s", name)
	}
	if serviceCommandNames[strings.ToLower(strings.TrimSpace(name))] {
		res, err := s.Reflect(ctx)
		return acpwire.CommandResult{Text: appendSummary(res.Text, res.SuggestionSummary)}, err
	}
	if cmd.Handler == nil {
		return acpwire.CommandResult{}, nil
	}
	return s.wireResult(cmd.Handler(s.state, args)), nil
}

// appendSummary appends the result-time suggestion summary to text's display
// text: the one place a wire client sees it. An empty summary leaves text as
// it is.
func appendSummary(text, summary string) string {
	if summary == "" {
		return text
	}
	return text + "\n" + summary
}

// CommandAction runs the row action id names and returns its output. The action
// runs outside the lock, so it may mint actions of its own.
func (s *Session) CommandAction(ctx context.Context, id string) (acpwire.CommandResult, error) {
	if s.closed.Load() {
		return acpwire.CommandResult{}, errSessionClosed
	}
	s.mu.Lock()
	action, ok := s.actions[id]
	s.mu.Unlock()
	if !ok {
		return acpwire.CommandResult{}, errStaleAction
	}
	return s.wireResult(action(s.state)), nil
}

// wireResult converts res, minting an ID for each of its row actions and
// keeping them for CommandAction.
func (s *Session) wireResult(res commands.Result) acpwire.CommandResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []string
	out := commands.WireResultOf(res, func(action func(*session.State) commands.Result) string {
		s.actionSeq++
		id := "a" + strconv.FormatUint(s.actionSeq, 10)
		s.actions[id] = action
		ids = append(ids, id)
		return id
	})
	if len(ids) == 0 {
		return out
	}
	s.actionResults = append(s.actionResults, ids)
	for len(s.actionResults) > maxActionResults {
		oldest := s.actionResults[0]
		for _, id := range oldest {
			delete(s.actions, id)
		}
		s.actionResults = s.actionResults[1:]
	}
	return out
}
