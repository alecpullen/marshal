package acp

import (
	"context"
	"encoding/json"
	"fmt"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/commands"
	"marshal/internal/credentials"
)

// CommandRuntime is the per-session slice of state CommandManager needs.
type CommandRuntime struct {
	State    *session.State
	Registry *commands.Registry
	// ReloadConfig is the runtime's in-place config reload handle
	// (app.Runtime.ConfigReloader). Nil in embedded/test runtimes; the
	// auth flow treats nil as token-stored-only reporting.
	ReloadConfig func(config.Config) error

	// OpenStore opens the credential store this session's OAuth tokens are
	// written to. The owning runtime supplies its selected opener here (in
	// production, the app's auth resolver opener) so a headless /mcp auth
	// flow cannot silently fall back to a different store than the rest of
	// the runtime uses. Nil in embedded runtimes and tests that have no
	// selected opener; see CommandManagerConfig.OpenStore for the fallback
	// order, and note that a supplied opener's error propagates rather than
	// being retried against the real OS keychain.
	OpenStore func() (credentials.Store, error)

	// Learn runs one explicit /learn over the session's service seam: the
	// wire command session/command runs /learn on it. Nil means the session
	// cannot draft over the wire.
	Learn func(ctx context.Context, params acpwire.LearnParams) (acpwire.LearnResult, error)
}

// CommandLookup returns the runtime registered for an ACP session id.
type CommandLookup func(sessionID string) (*CommandRuntime, bool)

// ActiveTurnCheck reports whether sessionID currently has an in-flight
// prompt turn. session/command is rejected while true, matching the TUI's
// disablement of command dispatch while a turn is running.
type ActiveTurnCheck func(sessionID string) bool

// CommandManagerConfig wires a CommandManager to external dependencies.
type CommandManagerConfig struct {
	Lookup    CommandLookup
	HasActive ActiveTurnCheck

	// Notify emits a JSON-RPC notification to the connected client. Headless
	// commands that must surface something before they finish use it: the
	// /mcp auth OAuth flow emits the authorization URL this way, because the
	// flow keeps running (blocked on the loopback callback) after the URL is
	// known. When nil, notifications are skipped.
	Notify NotifyFunc

	// OpenStore is the manager-wide credential-store opener, overriding the
	// per-session runtime opener. When both it and CommandRuntime.OpenStore
	// are nil, credentials.New("marshal") is used — the production fallback
	// for legacy embedded callers that have no selected opener.
	//
	// Whichever opener wins is used exactly once: its error propagates and is
	// never retried against the real OS keychain, so an injected store (or an
	// injected failure) cannot be silently swapped for the developer's own
	// credentials. Injectable so the keyring-unavailable path can be covered
	// without a real OS keychain.
	OpenStore func() (credentials.Store, error)
}

// CommandManager dispatches session/command and session/command_list
// against a session's commands.Registry.
type CommandManager struct {
	lookup    CommandLookup
	hasActive ActiveTurnCheck
	notify    NotifyFunc
	openStore func() (credentials.Store, error)
}

func NewCommandManager(cfg CommandManagerConfig) *CommandManager {
	if cfg.Lookup == nil {
		panic("acp: CommandManagerConfig.Lookup is required")
	}
	if cfg.HasActive == nil {
		panic("acp: CommandManagerConfig.HasActive is required")
	}
	return &CommandManager{
		lookup:    cfg.Lookup,
		hasActive: cfg.HasActive,
		notify:    cfg.Notify,
		openStore: cfg.OpenStore,
	}
}

type commandListParams struct {
	SessionID string `json:"sessionId"`
}

// CommandParams is the JSON-RPC body for session/command.
type CommandParams struct {
	SessionID string   `json:"sessionId"`
	Name      string   `json:"name"`
	Args      []string `json:"args,omitempty"`
}

// Why session/command will not run a command, in the refusal's data. A caller
// branches on one of these rather than on the sentence, and web/ (which may not
// import this package) repeats the strings.
const (
	// CommandRefusedUnknown is a name the session's registry does not hold.
	CommandRefusedUnknown = "unknown"
	// CommandRefusedPrompt is a command that only fills a prompt; its body is
	// the turn, so the caller sends it with session/prompt.
	CommandRefusedPrompt = "prompt"
	// CommandRefusedTUIOnly is a command whose only implementation is the
	// terminal's.
	CommandRefusedTUIOnly = "tui_only"
)

// commandRefusal is a command this session will not run through
// session/command, in words the caller can act on.
//
// The code is its own (commandRefused), not methodNotFound: an agent with no
// session/command at all and a command that cannot run over ACP are different
// answers, and a client that reads the second as the first tells the person the
// feature is missing instead of what the session said. The sentence names no
// client input — the caller knows the name it sent — so it may cross the wire
// with its meaning intact (F-SEC-37).
func commandRefusal(reason, message string) error {
	data, err := json.Marshal(struct {
		Reason string `json:"reason"`
	}{Reason: reason})
	if err != nil {
		data = nil
	}
	return &jsonRPCError{Code: commandRefused, Message: message, Data: data}
}

// Command handles session/command. It rejects unknown commands, commands
// with no headless implementation (a bare PromptBody, or a TUIOnly command
// the manager cannot run itself), and any command while the session has an
// active prompt turn.
func (m *CommandManager) Command(ctx context.Context, params json.RawMessage) (any, error) {
	var p CommandParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, invalidParamsError("parse session/command params: %v", err)
		}
	}
	if p.SessionID == "" {
		return nil, invalidParamsError("session/command requires sessionId")
	}
	if p.Name == "" {
		return nil, invalidParamsError("session/command requires name")
	}

	rt, ok := m.lookup(p.SessionID)
	if !ok {
		return nil, fmt.Errorf("acp: unknown session: %s", p.SessionID)
	}
	if rt.Registry == nil {
		return nil, &jsonRPCError{Code: internalError, Message: "session has no command registry"}
	}

	cmd, ok := rt.Registry.Lookup(p.Name)
	if !ok {
		return nil, commandRefusal(CommandRefusedUnknown, "no command of that name")
	}
	headless := m.supportsHeadless(cmd.Name)
	if !headless && cmd.Handler == nil {
		if cmd.TUIOnly {
			return nil, commandRefusal(CommandRefusedTUIOnly, "that command runs only in the terminal")
		}
		return nil, commandRefusal(CommandRefusedPrompt, "that command is a prompt: send its body with session/prompt instead")
	}

	if m.hasActive(p.SessionID) {
		return nil, serverErrorf("session %s already has an active turn", p.SessionID)
	}

	var result commands.Result
	if headless {
		// The registry entry is TUIOnly (its interactive panel lives in the
		// TUI); the manager supplies the headless implementation instead.
		var err error
		result, err = m.runHeadless(ctx, p.SessionID, rt, cmd.Name, p.Args)
		if err != nil {
			return nil, err
		}
	} else {
		result = cmd.Handler(rt.State, p.Args)
	}
	return acpwire.CommandResult{Text: result.Text, Doc: commands.WireDocOf(result.Doc, nil)}, nil
}

// CommandList handles session/command_list.
func (m *CommandManager) CommandList(ctx context.Context, params json.RawMessage) (any, error) {
	var p commandListParams
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, invalidParamsError("parse session/command_list params: %v", err)
		}
	}
	if p.SessionID == "" {
		return nil, invalidParamsError("session/command_list requires sessionId")
	}

	rt, ok := m.lookup(p.SessionID)
	if !ok {
		return nil, fmt.Errorf("acp: unknown session: %s", p.SessionID)
	}
	if rt.Registry == nil {
		return nil, &jsonRPCError{Code: internalError, Message: "session has no command registry"}
	}

	cmds := rt.Registry.ListAll()
	out := make([]acpwire.CommandInfo, len(cmds))
	for i, c := range cmds {
		// Every field the registry carries, not only the five ACP first
		// reported: a client outside the terminal offers these commands, and a
		// prompt command it cannot see the body of is one it cannot offer.
		info := commands.Info(c)
		if m.supportsHeadless(c.Name) {
			// A command the manager runs itself is headless-capable over the
			// wire even though its registry entry is TUIOnly.
			info.Kind = acpwire.CommandKindHeadless
		}
		out[i] = info
	}
	return acpwire.CommandListResult{Commands: out}, nil
}
