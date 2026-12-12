package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/commands"
	"marshal/internal/llm/provider"
	"marshal/internal/plugins"
	"marshal/internal/trust"
)

// errNotATrust is what applyClientTrust refuses: only a permanent or a session
// trust changes the running session. The host refuses these already; this is
// the last line of defence.
var errNotATrust = errors.New("app: only a permanent or a session trust applies in place")

// applyClientTrust applies a permanent or session trust to the running session
// in place (P4 D8, decision 6): load the trusted layers, record, mark trusted,
// reload, replace the layers, write the note. A failure before the reload
// changes nothing; a failed reload unmarks the session, and a recorded
// permanent trust stays recorded.
func (rt *Runtime) applyClientTrust(ctx context.Context, decision trust.Decision) error {
	switch decision {
	case trust.DecisionTrustPermanent, trust.DecisionTrustSession:
	default:
		return errNotATrust
	}
	// A cancelled call records nothing and writes no note.
	if err := ctx.Err(); err != nil {
		return err
	}

	// Load the trusted layers first: a config that does not load fails the
	// call before anything is recorded, so the session keeps its answer.
	layers, err := rt.loadTrustedLayers()
	if err != nil {
		return rt.trustNotApplied(fmt.Errorf("load the trusted config: %w", err))
	}

	// A permanent trust is recorded exactly as embedded mode records it: the
	// canonical directory, the config hash, and SetTrust. A session trust
	// records nothing.
	if decision == trust.DecisionTrustPermanent {
		abs := trust.Canonicalize(rt.WorkingDir)
		hash, _ := trust.ConfigHashFor(rt.WorkingDir)
		if err := trust.NewStore(config.DataDir(rt.HomeDir)).SetTrust(abs, true, hash); err != nil {
			return rt.trustNotApplied(fmt.Errorf("record the trust: %w", err))
		}
	}

	note := "Project config trusted for this session; it is in force now."
	if decision == trust.DecisionTrustPermanent {
		note = "Project config trusted; it is in force now."
	}
	return rt.enterTrustedConfig(layers, note)
}

// projectTrustStatus reports the runtime's project trust as the engine decides
// it: the effective decision, the revision a review is of, and the files that
// revision covers.
//
// The project is the runtime's own working directory and the store is in the
// configured data directory, so the answer is the one this session's runtime
// acts on. A read that fails — an unreadable file, an unreadable store — is
// returned rather than reported as "untrusted": the caller shows it as
// unavailable, which is the truth.
func (rt *Runtime) projectTrustStatus(ctx context.Context) (acpwire.TrustStatus, error) {
	store := trust.NewStore(config.DataDir(rt.HomeDir))
	status, err := trust.StatusFor(store, rt.WorkingDir)
	if err != nil {
		return acpwire.TrustStatus{}, err
	}
	return trustStatusWire(status), nil
}

// acceptProjectTrust is the owner action: it records a permanent trust bound
// to the revision the operator reviewed, or leaves a decline unrecorded, and
// puts a permanent trust in force in the running session.
//
// The revision is rechecked inside trust.Accept, before the record is written
// and again after it is persisted. A project that changed since the review
// records nothing and comes back with Changed and the new status, so the
// client opens the new review instead of claiming a trust that does not hold.
func (rt *Runtime) acceptProjectTrust(ctx context.Context, reviewed string, decision trust.Decision) (acpwire.TrustAcceptResult, error) {
	switch decision {
	case trust.DecisionTrustPermanent, trust.DecisionDontTrust:
	default:
		// A session trust belongs to the client's own conversation. Applying
		// one here would extend a temporary answer past the session it was
		// given for.
		return acpwire.TrustAcceptResult{}, errNotATrust
	}
	if err := ctx.Err(); err != nil {
		return acpwire.TrustAcceptResult{}, err
	}

	store := trust.NewStore(config.DataDir(rt.HomeDir))
	if decision == trust.DecisionDontTrust {
		// A decline records nothing: the project stays as it was, and the
		// answer is what a later review would show.
		status, err := rt.projectTrustStatus(ctx)
		return acpwire.TrustAcceptResult{Status: status}, err
	}

	after, err := trust.Accept(store, rt.WorkingDir, reviewed)
	result := acpwire.TrustAcceptResult{Status: trustStatusWire(after)}
	switch {
	case errors.Is(err, trust.ErrReviewChanged):
		// The project moved under the review. Nothing was recorded; the
		// caller shows the new revision.
		result.Changed = true
		return result, nil
	case err != nil:
		return result, rt.trustNotApplied(err)
	}

	if err := rt.putTrustInForce(ctx); err != nil {
		return result, err
	}
	return result, nil
}

// putTrustInForce loads the newly trusted layers and applies them to the
// running session, without recording a trust of its own: the caller has
// already recorded exactly the revision the operator reviewed.
func (rt *Runtime) putTrustInForce(ctx context.Context) error {
	layers, err := rt.loadTrustedLayers()
	if err != nil {
		return rt.trustNotApplied(fmt.Errorf("load the trusted config: %w", err))
	}
	return rt.enterTrustedConfig(layers, "Project config trusted; it is in force now.")
}

// ReloadTrustedConfig puts an already-recorded permanent trust in force in
// this running session: it loads the trusted layers and applies them, without
// recording a trust of its own.
//
// It is what a project child calls after an owner settled the project's trust
// (plan 6 task 1): the engine recorded exactly the revision the operator
// reviewed, and every live session of that project reloads rather than waiting
// for a restart.
func (rt *Runtime) ReloadTrustedConfig(ctx context.Context) error {
	return rt.putTrustInForce(ctx)
}

// loadTrustedLayers loads the session's config with the project layer in
// force, with the template defaults rebound as the startup loader and the
// layer reloader rebind them.
func (rt *Runtime) loadTrustedLayers() (config.Layers, error) {
	layers, err := config.LoadSessionLayers(rt.HomeDir, rt.WorkingDir, true)
	if err != nil {
		return config.Layers{}, err
	}
	// Same template-default rebind as the startup loader and the layer
	// reloader, so an in-session reload cannot resurrect a stale false.
	provider.RebindTemplateDefaults(&layers.Merged)
	return layers, nil
}

// enterTrustedConfig marks the session trusted, reloads with the merged
// config, replaces the layers and writes note. A failed reload leaves the
// session untrusted and its layers as they were.
func (rt *Runtime) enterTrustedConfig(layers config.Layers, note string) error {
	rt.State.SetTrusted(true)
	logger := rt.Logger
	if logger == nil {
		logger = slog.Default()
	}
	// The project's plugins are a trusted layer too: .marshal/plugins/ and its
	// lockfile are gated by the config hash, so the trust decision is what
	// makes their hooks, MCP servers, commands and skills take effect.
	//
	// Their config-visible parts (hooks, MCP servers, policies) go into the
	// merged config before the reload, so the rebuilt runner sees plugin hooks
	// and MCP servers immediately instead of at the next restart. That merge is
	// into a local value, so a failed reload discards it with the layers.
	//
	// The skills and slash commands are live shared state — the session's skill
	// index and command registry — so they are applied only once the reload has
	// succeeded. Registering them first would leave an untrusted project's
	// commands invocable after a reload failure.
	var loaded []plugins.LoadedPlugin
	var pluginCommands []commands.Command
	if rt.SkillIndex != nil {
		loaded = loadPluginStores(rt.HomeDir, rt.WorkingDir, true, logger)
		pluginCommands = applyPluginConfig(&layers.Merged, loaded, logger)
	}
	if rt.ConfigReloader != nil {
		if err := rt.ConfigReloader(layers.Merged); err != nil {
			// The reload changed nothing; the session is untrusted again and
			// no plugin state was touched.
			rt.State.SetTrusted(false)
			return rt.trustNotApplied(err)
		}
	}
	if rt.SkillIndex != nil {
		applyPluginSkills(rt.SkillIndex, loaded)
		rt.registerPluginCommands(pluginCommands, logger)
	}
	rt.State.SetLayers(layers)
	rt.State.AddMessage(session.RoleSystem, note, session.ContentTypePlain)
	return nil
}

// registerPluginCommands adds plugin slash commands to the session's command
// registry, skipping names already registered. It is idempotent: a project
// whose trust is applied twice (a session trust, then a permanent one, or a
// daemon session reloaded after an owner settled the project's trust) must not
// accumulate duplicate commands or fail on the second registration.
func (rt *Runtime) registerPluginCommands(cmds []commands.Command, logger *slog.Logger) {
	if len(cmds) == 0 {
		return
	}
	if rt.CommandRegistry == nil {
		rt.PluginCommands = append(rt.PluginCommands, cmds...)
		return
	}
	for _, cmd := range cmds {
		if _, exists := rt.CommandRegistry.Lookup(cmd.Name); exists {
			continue
		}
		if err := rt.CommandRegistry.Register(cmd); err != nil {
			logger.Warn("skipping project plugin command", "command", cmd.Name, "error", err)
			continue
		}
		rt.PluginCommands = append(rt.PluginCommands, cmd)
	}
}

// trustStatusWire is the engine's status as the ACP seam carries it.
func trustStatusWire(status trust.Status) acpwire.TrustStatus {
	out := acpwire.TrustStatus{
		Root:        status.Root,
		DataDir:     status.DataDir,
		HasConfig:   status.HasConfig,
		Trusted:     status.Trusted,
		NeedsPrompt: status.NeedsPrompt,
		Fingerprint: status.Fingerprint,
		Reviewed:    status.Reviewed,
	}
	if len(status.Files) > 0 {
		out.Files = make([]acpwire.TrustFile, len(status.Files))
		for i, f := range status.Files {
			out.Files[i] = acpwire.TrustFile{Path: f.Path, Kind: f.Kind, SHA256: f.SHA256}
		}
	}
	return out
}

// trustNotApplied writes the failure note D6's failures use, naming the
// error's first line, and returns err unchanged.
func (rt *Runtime) trustNotApplied(err error) error {
	msg := err.Error()
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	rt.State.AddMessage(session.RoleSystem, "✗ Trust not applied: "+msg, session.ContentTypePlain)
	return err
}
