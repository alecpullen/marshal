# Direct Models — Design Specification (M4 covers §5: TUI, Commands & Roster)

## 5. TUI & Commands (`internal/app/tui/`, `internal/commands/`, `internal/agent/`)
- `/models [provider/model]` switches `models.default` directly without preset materialization.
- `/connect` connects a provider, lets the user pick a default model (`provider/model`), and writes `[providers.<name>]` + `[models] default`. Removes bulk preset prep (`stepPreparing`, `presetflow`, `presetsetup`).
- `/options` opens the sparse `ModelOverride` editor for the active `provider/model` even without a pre-existing override entry; resetting all fields prunes the entry.
- `/agents` removes the `Profile` picker and 14-role table; shows `Default`, `Fast`, `Reviewer` + `Custom Agents` (`model`) + Swarm/SDD budgets.
- `/settings` replaces `Profiles` (`frames_profiles.go`) with `Models` (`frames_models.go`) and updates `Indexing` (`embedding_model`) and `Custom Agents` (`model`), removing the confirm-limits capability-probe modal from `BrowserPanel`.
- `/profiles` command is removed; `/route`, `/config`, `/context`, `/trust` drop profile/preset wording.
- `RenderAgentRosterWithDiscovered` replaces `Model presets` + `PresetRoleBindings` with flat slot tags + discovered models.
- `internal/app/tui/presetflow/` and `internal/app/presetsetup/` are deleted completely.