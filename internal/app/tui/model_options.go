package tui

import (
	"context"
	"fmt"
	"sort"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/app/config"
	"marshal/internal/app/tui/modeloptions"
	"marshal/internal/app/tui/picker"
	"marshal/internal/app/tui/probe"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
)

// pendingModelOptionsState tracks a model-options config candidate that was
// saved to disk while the runner was busy and still needs to be reloaded and
// applied when the model becomes idle.
type pendingModelOptionsState struct {
	modelKey string
	cfg      config.Config
	retry    bool
}

// resolveReasoningSupport controls visibility from resolved provider metadata.
// Unknown models retain a provider-default row; saved values remain editable.
func (m *Model) resolveReasoningSupport(modelKey string) bool {
	options := m.modelThinkingOptions(modelKey)
	return options == nil || len(options.Levels) > 0 || m.sess.Config().Models.Overrides[modelKey].Thinking != ""
}

// openModelOptions opens the model-options panel for the active route's
// canonical "<provider>/<model>" key. It does not require a pre-existing
// override entry: editing any row creates one, and clearing every row prunes
// it again.
func (m *Model) openModelOptions() tea.Cmd {
	route := m.sess.Status().ActiveRoute
	if !route.Active || route.Provider == "" || route.Model == "" {
		m.note("No active model. Use /models to pick one first.")
		return nil
	}
	modelKey := route.Provider + "/" + route.Model
	if m.pendingModelOptions != nil && m.pendingModelOptions.modelKey == modelKey {
		m.dock.Open(modeloptions.New(m.pendingModelOptions.cfg, modelKey, m.resolveReasoningSupport(modelKey), m.modelThinkingOptions(modelKey)))
		return m.probeThinkingOptions(modelKey)
	}
	m.dock.Open(modeloptions.New(m.sess.Config(), modelKey, m.resolveReasoningSupport(modelKey), m.modelThinkingOptions(modelKey)))
	return m.probeThinkingOptions(modelKey)
}

// openModelOptionsForProvider opens a picker listing the canonical
// "<provider>/<model>" keys that use the named provider — discovered models,
// override keys, and the configured slots — then opens the model-options
// editor for the selected key. It is wired to the "Model options" action in
// the provider drill-in.
func (m *Model) openModelOptionsForProvider(providerName string) {
	cfg := m.sess.Config()
	seen := map[string]bool{}
	var models []string
	add := func(ref string) {
		p, mdl, ok := routing.ParseModelRef(ref)
		if !ok || p != providerName || seen[mdl] {
			return
		}
		seen[mdl] = true
		models = append(models, mdl)
	}
	for _, mi := range m.discovered[providerName] {
		add(providerName + "/" + mi.ID)
	}
	for key := range cfg.Models.Overrides {
		add(key)
	}
	add(cfg.Models.Default)
	add(cfg.Models.Fast)
	add(cfg.Models.Reviewer)
	add(cfg.Indexing.EmbeddingModel)
	sort.Strings(models)
	if len(models) == 0 {
		m.note(fmt.Sprintf("No models known for %q yet. Use /connect or /models to pick one.", providerName))
		return
	}
	items := make([]picker.Item, 0, len(models))
	for _, mdl := range models {
		items = append(items, picker.Item{Label: mdl, Value: providerName + "/" + mdl})
	}
	p := picker.New("Pick a model", "override context/max-output", items)
	m.dock.Open(p)
	m.pickerCommand = "model-options"
}

// handleModelOptionsChanged persists the candidate config and either reloads
// it immediately when idle, or defers the reload until the runner is no longer
// busy. Overrides are user-global, so both paths write the user config; the
// project file carries nothing for this change.
func (m *Model) handleModelOptionsChanged(msg modeloptions.ChangedMsg) tea.Cmd {
	// One read of the session config: the panel's candidate is msg.Config, so
	// this snapshot is the baseline both save paths diff against.
	cfg := m.sess.Config()
	if m.pendingModelOptions != nil && m.pendingModelOptions.modelKey == msg.ModelKey {
		m.pendingModelOptions.retry = false
	}
	if _, homeErr := m.userHome(); homeErr != nil {
		m.note(fmt.Sprintf("Could not apply %s option: %v", msg.FieldID, homeErr))
		return nil
	}
	// Baseline: the session's config, read once above, which seeded the
	// panel. The panel emitted a mutated clone, so that snapshot carries the
	// pre-edit membership — overrides another marshal process persisted after
	// this process loaded survive the merge.
	//
	// A running background command does not defer the reload: command
	// ownership survives a reload, so a job admitted before it keeps its
	// captured runner, cwd, output policy and wait, and only future launches
	// resolve the new defaults.
	if !m.busy {
		m.saveModelOverridesAndReload(msg.Config, msg.ModelKey, cfg.Models.Overrides, func(mm *Model, saveErr, reloadErr error) {
			if saveErr != nil || reloadErr != nil {
				mm.note(fmt.Sprintf("Could not apply %s option: save=%v reload=%v", msg.FieldID, saveErr, reloadErr))
				return
			}
			mm.note(fmt.Sprintf("%s: %s → %s", fieldLabel(msg.FieldID), msg.OldValue, msg.NewValue))
		})
		return nil
	}

	if err := m.host.SaveUserModelOverrides(m.ctx, msg.Config.Models.Overrides, cfg.Models.Overrides); err != nil {
		m.note(fmt.Sprintf("Saved %s option failed: %v", msg.FieldID, err))
		return nil
	}
	m.pendingModelOptions = &pendingModelOptionsState{
		modelKey: msg.ModelKey,
		cfg:      msg.Config,
	}
	m.note(fmt.Sprintf("%s: %s → %s (saved for next idle turn)", fieldLabel(msg.FieldID), msg.OldValue, msg.NewValue))
	return nil
}

// saveModelOverridesAndReload persists the overrides of cfg to the
// user-global config and reloads the runtime, mirroring persistAndReload minus
// the project write (SaveProjectConfig never emits models). baseline is this
// process's load-time override map — the merge keeps overrides other marshal
// processes wrote after it was captured. It reports the save error or, when
// saving succeeded, the reload error (nil on full success); reporting happens
// off the blocking path, when the reload's result lands or the save failed.
//
// A turn that starts between this call and the reload's turn in the queue keeps
// the runtime from being rebuilt under it: the candidate is parked as pending
// options and the next idle turn activates it.
func (m *Model) saveModelOverridesAndReload(cfg config.Config, modelKey string, baseline map[string]routing.ModelOverride, report func(m *Model, saveErr, reloadErr error)) {
	if err := m.host.SaveUserModelOverrides(m.ctx, cfg.Models.Overrides, baseline); err != nil {
		m.applyNewConfig(cfg)
		m.configSavePending = true
		report(m, err, nil)
		return
	}
	m.configSavePending = false
	// reloadAgentRuntime may install cfg before reporting a cleanup
	// error; invalidate config-derived state before attempting it.
	m.setReg = nil
	// The reload rebuilds the runtime, so it runs from the call queue and its
	// outcome is reported when it returns (P3 R6).
	m.enqueueCall(func(mm *Model) callRun {
		if mm.busy {
			// The turn began while this waited its turn in the queue.
			mm.pendingModelOptions = &pendingModelOptionsState{modelKey: modelKey, cfg: cfg}
			return nil
		}
		sess := mm.sess
		return func(ctx context.Context) callOutcome {
			reloaded, err := sess.ReloadConfig(ctx, cfg)
			return func(mm *Model) tea.Cmd {
				if err != nil {
					mm.applyNewConfig(cfg)
					report(mm, nil, err)
					return nil
				}
				if reloaded {
					mm.afterRuntimeReload()
				}
				mm.applyNewConfig(cfg)
				mm.refreshDiagnostics()
				report(mm, nil, nil)
				return nil
			}
		}
	})
}

// flushPendingModelOptions applies a pending options candidate if the model is
// now idle. The reload is queued, so the model can become busy again before it
// starts; that turn keeps the runtime from being rebuilt under it and the
// candidate stays pending for the next idle turn.
//
// Only an active TURN defers the reload. Background commands are not a reason
// to wait: the conversation's command service survives a reload, so applying
// the candidate changes future launches without disturbing a command that is
// already running.
func (m *Model) flushPendingModelOptions() {
	if m.pendingModelOptions == nil {
		return
	}
	if m.busy {
		return
	}
	pending := m.pendingModelOptions
	// The reload rebuilds the runtime, so it runs from the call queue (P3 R6).
	// Its result keeps the retry flag, so a failed activation is retried on the
	// next idle turn.
	m.enqueueCall(func(mm *Model) callRun {
		if mm.busy {
			// A turn began while this waited its turn in the queue: leave the
			// candidate pending (and its retry flag as it was) for the next
			// idle turn rather than rebuilding the runtime under the turn.
			return nil
		}
		sess := mm.sess
		return func(ctx context.Context) callOutcome {
			// A session with no reload path reports (false, nil): the change is
			// activated all the same, which is what the pending entry was for.
			_, reloadErr := sess.ReloadConfig(ctx, pending.cfg)
			return func(mm *Model) tea.Cmd {
				if reloadErr != nil {
					pending.retry = true
					mm.note(fmt.Sprintf("Could not activate %s options: %v", pending.modelKey, reloadErr))
					return nil
				}
				mm.applyNewConfig(pending.cfg)
				mm.pendingModelOptions = nil
				mm.note(fmt.Sprintf("Activated %s options", pending.modelKey))
				return nil
			}
		}
	})
}

func fieldLabel(id string) string {
	switch id {
	case "context_window":
		return "Context window"
	case "max_output_tokens":
		return "Max output tokens"
	case "tool_calling":
		return "Tool calling"
	case "vision":
		return "Vision"
	case "temperature":
		return "Temperature"
	case "verification_gate":
		return "Verification gate"
	case "thinking":
		return "Thinking effort"
	}
	return id
}

// modelThinkingOptions resolves the thinking controls for a canonical
// "<provider>/<model>" key from the provider entry and its sparse override.
func (m *Model) modelThinkingOptions(modelKey string) *schema.ThinkingOptions {
	cfg := m.sess.Config()
	provider, model, ok := routing.ParseModelRef(modelKey)
	if !ok {
		return nil
	}
	pc := cfg.Providers[provider]
	return schema.ResolveThinkingOptions(pc.Type, model, cfg.Models.Overrides[modelKey].ThinkingOptions, m.discovered[provider])
}

// probeThinkingOptions asks the provider for a model's thinking controls when
// the provider is reachable under the privacy rules.
func (m *Model) probeThinkingOptions(modelKey string) tea.Cmd {
	cfg := m.sess.Config()
	provider, _, ok := routing.ParseModelRef(modelKey)
	if !ok {
		return nil
	}
	pc, ok := cfg.Providers[provider]
	if !ok || (!probe.IsLocalhost(pc.BaseURL) && !cfg.Privacy.RemoteProvidersAllowed) {
		return nil
	}
	return probe.Provider(m.host, "thinking-options", provider, pc)
}
