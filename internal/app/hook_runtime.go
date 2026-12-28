package app

import (
	"context"
	"encoding/json"
	"errors"

	"marshal/internal/agent"
	"marshal/internal/hooks"
	"marshal/internal/trust"
)

// hooksReleased is the production rollout gate for the registry-driven hook
// runtime. Only a release changes its default; it is false until the trust
// and management flows work.
const hooksReleased = false

// configureHooks binds a per-session engine builder onto r. Disabled preserves
// supported legacy behaviour and exposes no new config or event path. Enabled
// replaces the legacy runner and builds a fresh authority-bound gate for this
// runner only, so a child never shares its parent's executor.
func (rt *Runtime) configureHooks(r *agent.Runner, enabled bool) {
	if rt == nil || r == nil {
		return
	}
	if !enabled {
		r.HookEngine = nil
		return
	}

	gate := &HookGate{}
	if rt.HookGate != nil {
		*gate = *rt.HookGate
	}
	if rt.State != nil {
		gate.State = rt.State
	}
	if r.State != nil {
		gate.State = r.State
		gate.Root = trust.Canonicalize(r.State.WorkingDir)
	}
	if r.Authorizer != nil {
		gate.Authorizer = r.Authorizer
	} else if gate.State != nil && gate.State != rt.State {
		// A child with its own authority must never borrow the parent's
		// authorizer. NewRunner binds one; a missing one fails closed.
		gate.Authorizer = nil
	}
	if gate.Root == "" && gate.State != nil {
		gate.Root = trust.Canonicalize(gate.State.WorkingDir)
	}
	if gate.RequiredBackend == "" {
		gate.RequiredBackend = hookBackendName(rt.Config)
	}
	if rt.DataDir != "" {
		gate.Store = trust.NewStore(rt.DataDir)
	}
	home := rt.HomeDir
	gate.Current = func(native []hooks.Native) (hooks.Catalog, error) {
		return currentHookCatalog(gate, home, native)
	}

	// Enabled replaces the legacy runner entirely, including for untrusted
	// projects where compiled built-ins still run.
	r.HookRunner = nil
	r.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if gate.Current == nil {
			return nil, errors.New("hook gate has no catalog source")
		}
		targets := func(toolName string, args json.RawMessage) ([]string, error) {
			return nil, nil
		}
		return gate.Engine(agent.BuiltinHooks(), targets)
	}
}
