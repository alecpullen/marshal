package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"marshal/internal/agent"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/filetrack"
	"marshal/internal/hooks"
	"marshal/internal/tools/native"
	"marshal/internal/trust"
)

// hooksReleased is the production rollout gate for the registry-driven hook
// runtime. The consent-aware path replaced the legacy runner when the trust
// and management flows shipped.
const hooksReleased = true

// configureHooks binds a per-session engine builder onto r. Disabled preserves
// supported legacy behaviour and exposes no new config or event path. Enabled
// replaces the legacy runner and builds a fresh authority-bound gate for this
// runner only, so a child never shares its parent's executor.
func (rt *Runtime) configureHooks(r *agent.Runner, enabled bool) {
	if rt == nil || r == nil {
		return
	}
	configureRunnerHooks(r, enabled, rt.HookGate, rt.Config, rt.DataDir, rt.HomeDir)
}

// configureRunnerHooks installs the fresh per-runner hook engine builder. It
// is the shared form used by the runtime's own runner and by every child
// runner, each bound to its own session state, root and authorizer.
func configureRunnerHooks(r *agent.Runner, enabled bool, baseGate *HookGate, cfg config.Config, dataDir, homeDir string) {
	if r == nil {
		return
	}
	if !enabled {
		r.HookEngine = nil
		r.HooksDisabled = true
		return
	}
	r.HooksDisabled = false

	gate := &HookGate{}
	if baseGate != nil {
		*gate = *baseGate
	}
	// Never inherit the parent's session state or authorizer: this runner's
	// own State and Authorizer are the authority it evaluates under.
	if r.State != nil {
		gate.State = r.State
		gate.Root = trust.Canonicalize(r.State.WorkingDir)
	}
	gate.Authorizer = r.Authorizer
	if gate.Root == "" && gate.State != nil {
		gate.Root = trust.Canonicalize(gate.State.WorkingDir)
	}
	if gate.RequiredBackend == "" {
		gate.RequiredBackend = hookBackendName(cfg)
	}
	if dataDir != "" {
		gate.Store = trust.NewStore(dataDir)
	}
	home := homeDir
	gate.RouteGate = r.RouteVerificationGate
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
			return r.ResolveHookTargetPaths(toolName, args), nil
		}
		return gate.Engine(agent.BuiltinHooks(), targets)
	}
}

// attachHookWriteTracking records hook-observed paths in the session's file
// ledger with the hook actor, resolving relative paths against the runner's
// active workspace root rather than a fixed working directory.
func attachHookWriteTracking(r *agent.Runner, tracker native.FileTracker) {
	if r == nil || tracker == nil {
		return
	}
	r.RecordHookWrite = func(root string, paths []string) {
		for _, p := range paths {
			full := filepath.FromSlash(p)
			if !filepath.IsAbs(full) {
				if root == "" && r.State != nil {
					root = r.State.WorkingDir
				}
				full = filepath.Join(root, full)
			}
			at := time.Now()
			if info, err := os.Stat(full); err == nil {
				at = info.ModTime()
			}
			if err := tracker.RecordWrite(full, at, filetrack.Actor{ID: "hook", Label: "a hook"}); err != nil {
				if r.State != nil && r.State.Logger() != nil {
					r.State.Logger().Warn("record hook write", "path", full, "error", err)
				}
			}
		}
	}
}

// bindChildRunnerHooks attaches hook-write tracking and the per-runner hook
// engine (when released) to a child runner. The child's own State and
// Authorizer decide its effective authority; a parent gate is only copied as
// the configuration/backend template.
func bindChildRunnerHooks(r *agent.Runner, baseGate *HookGate, cfg config.Config, dataDir, homeDir string, trackerAt func(*session.State) native.FileTracker) {
	if r == nil {
		return
	}
	if hooksReleased && trackerAt != nil && r.State != nil {
		attachHookWriteTracking(r, trackerAt(r.State))
	}
	configureRunnerHooks(r, hooksReleased, baseGate, cfg, dataDir, homeDir)
}
