## Findings

**Nothing says what is missing**

1. **An agent started with no model starts, and then never runs.**
   - `spawnAgent` answers 201 and sends the first prompt on a goroutine
     (`web/bridge/http.go`; the warning "first prompt failed" around line
     1168).
   - With no runnable model, the agent side refuses the prompt (a
     `CodeNoRunner` error; find where `internal/acp/service` refuses a prompt
     without a runner, and confirm it).
   - The bridge only logs it. The Studio opens a thread that stays idle and
     says nothing.
2. **The Studio never checks whether a host can run an agent.**
   - `models()` answers a `ModelsConfig`: the providers, the four slots
     (`models.default_`, `fast`, `reviewer`, `embedding`, each a
     `<provider>/<model>` reference or empty), overrides, the discovery cache
     per provider, custom agents and budgets.
   - What runs when nothing says otherwise is the default slot, as
     `HandoffChoices.of` (`app/lib/src/model/handoff_choices.dart`) already
     reads it.
   - Nothing reads it to decide whether a start can succeed. The composer's
     Start is enabled on a host with no provider and no default.
3. **The empty states each point one way.**
   - With no project, the conversation entry offers "Add a project".
   - Models and routing says "No provider is configured yet."
   - Neither says the other is needed too, or in what order.

**Setting up a model takes two places and a blank form**

4. **Adding a provider is a blank form.**
   - Connections' provider form (`app/lib/src/ui/settings/connection_forms.dart`)
     asks for a type, a base URL and a key variable.
   - The agent has a catalog of providers, local servers included (LM Studio
     on `localhost:1234`, Ollama on `localhost:11434`), with each one's type,
     URL, key hint and models (`config/provider_templates`, served by
     `SettingsManager.ProviderTemplates` in `internal/acp/settings.go`).
   - The TUI's connect flow uses it. The bridge does not relay it.
5. **A probed model has no action where it is probed.**
   - Connections can probe a provider (`POST /api/models/probe`), and
     `_ProbeAnswer` lists the models it found.
   - Choosing the default model is done elsewhere: Models and routing's slot
     picker (`app/lib/src/ui/settings/models_section.dart`, `_ModelPicker`).
   - A person who has just connected a provider and seen its models still
     has to find another section to make one of them run.
