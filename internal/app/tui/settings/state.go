package settings

import (
	"maps"
	"slices"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
)

// state holds the single mutable working copy of the config that every
// section pane binds to by pointer. It is heap-allocated (Model stores
// *state) so pointer bindings survive Model value copies.
type state struct {
	cfg              config.Config
	discovered       map[string][]schema.ModelInfo
	actionState      map[string]actionState
	connectRequested bool
	pendingCmd       tea.Cmd

	// renamed maps a provider renamed since the browser opened to its name in
	// the config the save is merged against, so its stored key follows it
	// through the write. Entries chain-collapse: a rename back to the original
	// removes the entry rather than recording a no-op.
	renamed map[string]string

	// host is the client host every probe launched from this state asks.
	// A nil host fails every probe with probe's no-host error.
	host acpclient.Host
	// sess is the session the Studio section reads and writes through. Nil
	// means no session: the section reports that and refuses writes.
	sess acpclient.Session
	// access is the Studio connection and access view the last read returned;
	// accessErr names a read that failed and accessLoaded says a read has
	// answered. The Studio frames render from these, and no config save
	// depends on them.
	access       acpwire.MarshalAccessView
	accessErr    string
	accessLoaded bool
	// probed records providers already probed during this browser's
	// lifetime, so rebuilding a frame does not re-probe on every refresh.
	probed map[string]bool
}

type actionState struct {
	label string
}

func newState(cfg config.Config) *state {
	working := cloneConfig(cfg)
	return &state{
		cfg:         working,
		discovered:  map[string][]schema.ModelInfo{},
		actionState: map[string]actionState{},
		renamed:     map[string]string{},
		probed:      map[string]bool{},
	}
}

// queueCmd adds a command to the pending batch. Unlike assigning pendingCmd
// directly it never drops an already-queued command, so a frame can probe
// several providers in one pass.
func (s *state) queueCmd(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	if s.pendingCmd == nil {
		s.pendingCmd = cmd
		return
	}
	s.pendingCmd = tea.Batch(s.pendingCmd, cmd)
}

// markProbed reports whether provider should be probed now, recording it so
// later calls return false.
func (s *state) markProbed(provider string) bool {
	if s.probed == nil {
		s.probed = map[string]bool{}
	}
	if s.probed[provider] {
		return false
	}
	s.probed[provider] = true
	return true
}

// NewState is the exported constructor for *State (alias for *state).
func NewState(cfg config.Config) *state { return newState(cfg) }

func (s *state) takePendingCmd() tea.Cmd {
	cmd := s.pendingCmd
	s.pendingCmd = nil
	return cmd
}

func (s *state) takeConnectRequested() bool {
	requested := s.connectRequested
	s.connectRequested = false
	return requested
}

func (s *state) applyActionResult(fieldID, label string) {
	s.actionState[fieldID] = actionState{label: label}
}

// State is an exported alias for state.
type State = state

// StateCfg returns the config from a state.
func StateCfg(s *State) config.Config { return s.cfg }

// SetStateCustomAgent stores agent under name in the working config, allocating
// the map on the heap-owned state when it is nil. Callers outside this package
// must use it rather than mutating the value StateCfg returns: assigning into a
// nil map through that copy would fault, and writing the copy back would lose
// every other field's unflushed edit.
func SetStateCustomAgent(s *State, name string, agent routing.CustomAgent) {
	if s == nil {
		return
	}
	if s.cfg.CustomAgents == nil {
		s.cfg.CustomAgents = map[string]routing.CustomAgent{}
	}
	s.cfg.CustomAgents[name] = agent
}

// cloneConfig deep-copies every map and slice reachable from cfg that the
// settings panes can mutate, so edits to the working copy never leak into
// the caller's config.
func cloneConfig(cfg config.Config) config.Config {
	out := cfg
	out.Project.Languages = slices.Clone(cfg.Project.Languages)
	out.Indexing.Ignore = slices.Clone(cfg.Indexing.Ignore)
	out.Providers = maps.Clone(cfg.Providers)
	out.Models.Overrides = maps.Clone(cfg.Models.Overrides)
	out.Agents = maps.Clone(cfg.Agents)
	if cfg.CustomAgents != nil {
		out.CustomAgents = make(map[string]routing.CustomAgent, len(cfg.CustomAgents))
		for name, a := range cfg.CustomAgents {
			ca := a
			ca.ToolDenylist = slices.Clone(a.ToolDenylist)
			out.CustomAgents[name] = ca
		}
	}
	out.Tools.Shell.Allow.Commands = slices.Clone(cfg.Tools.Shell.Allow.Commands)
	out.Tools.Shell.Confirm.Commands = slices.Clone(cfg.Tools.Shell.Confirm.Commands)
	out.Tools.Shell.Deny.Patterns = slices.Clone(cfg.Tools.Shell.Deny.Patterns)
	out.Tools.Shell.Sandbox.EnvAllowlist = slices.Clone(cfg.Tools.Shell.Sandbox.EnvAllowlist)
	out.Tools.Shell.Sandbox.EnvDenylist = slices.Clone(cfg.Tools.Shell.Sandbox.EnvDenylist)
	out.Swarm.Budget.ToolIters = maps.Clone(cfg.Swarm.Budget.ToolIters)
	if cfg.MCP.Servers != nil {
		out.MCP.Servers = make(map[string]config.MCPServerConfig, len(cfg.MCP.Servers))
		for name, srv := range cfg.MCP.Servers {
			srv.Args = slices.Clone(srv.Args)
			srv.Env = maps.Clone(srv.Env)
			out.MCP.Servers[name] = srv
		}
	}
	out.MCP.Policies = maps.Clone(cfg.MCP.Policies)
	out.Permissions.Rules = slices.Clone(cfg.Permissions.Rules)
	out.Diagnostics.Commands = maps.Clone(cfg.Diagnostics.Commands)
	out.Hooks.Entries = slices.Clone(cfg.Hooks.Entries)
	return out
}
