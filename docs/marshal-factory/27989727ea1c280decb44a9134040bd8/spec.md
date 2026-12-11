# Direct Models — Design Specification (M5 covers §6: Flutter Studio)

## 6. Flutter Studio (`app/`)
- All UI changes stay strictly on the existing kit (`app/lib/src/ui/kit/kit.dart`) and `Ember` tokens (`app/lib/src/ui/tokens.dart`) — zero new kit components, zero gallery golden churn.
- Model selection uses a scrollable kit `Sheet` (`showModelPickerSheet`) with `Field` (direct `provider/model` typing + live filter), optional `Probe providers` button, and `Rows` of `RowItem`s populated from `discovered` ∪ configured models.
- Thinking selection uses `Menu` over the model's advertised `thinkingLevels` (or default levels `['off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']`) with `'Default'` first.
- Settings → Models and routing edits `Models` (`Default`, `Fast`, `Reviewer`, `Embedding`), sparse `Overrides` (create/edit/delete), `Keys`, and `Spending`.
- Project Defaults, Factory Handoff, and Recovery Retry use `RouteSpec` (`{model, thinking}`) for project agent default, implementer pass, and reviewer pass.
- Watch Reroutes pick `Slot` (`default` | `fast` | `reviewer`) + `Model` (`provider/model`).
- `app/test/support/screens.dart` fixtures and all Studio tests pass (`design_rules_test`, `boundary_test`, `tooltips_test`, `states_test`, `overflow_test`, `contrast_test`).