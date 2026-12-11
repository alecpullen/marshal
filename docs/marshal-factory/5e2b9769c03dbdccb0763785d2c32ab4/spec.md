# Direct Models — Design Specification (M3 covers §4.3–§4.4: Bridge Factory, Project Defaults & Watch Reroutes)

## 4.3 Factory, Session, Project, Recipe & Spawn `routing` JSON
- Canonical JSON object everywhere `routing` is passed or stored: `{"model": "ollama-cloud/deepseek-v4.1-flash", "thinking": "high"}` (`thinking` optional).
- `factoryValidateRoutes` checks for each pass (`implementer`, `reviewer`): non-empty `model` matching `provider/model`; `provider` exists in `modelConfig.Providers` with non-empty `type`; credential present when required; if `thinking != ""`, valid non-whitespace token (and in `thinkingLevels` when advertised by provider discovery).
- `factoryRouteChangeMessage` formats `"<role> route <old> -> <new>"` with model and optional `(thinking: <level>)`.
- `WorkingDraftContent` converts `ImplementerOverride`/`ImplementerThinkingOverride` and `ReviewerOverride`/`ReviewerThinkingOverride` into `{model, thinking}` routes (inheriting model from project defaults when only thinking is overridden).
- Legacy read compatibility: stored `{"profile": "..."}` objects fall back to `modelConfig.Models.Default` when read; new writes always emit `{model, thinking?}`.

## 4.4 Watch Reroutes (`web/bridge/watches.go`, `web/bridge/workspace.go`)
- `RerouteRule`: `{"slot": "default" | "fast" | "reviewer", "model": "<provider>/<model>"}`.
- `Reroute`: `{id, watchId, watch, slot, from, to, at, undone?}` with plain model string `from`/`to`.
- `applyReroute` writes the slot via `config/set_routing`; `UndoReroute` checks the slot still equals `rr.To` and restores `rr.From`.
- Persisted `fleet.json` watch rules with legacy `{role, preset}` migrate on load (`fast`/`title`/`router`/`summarizer`/`repo_scout` → `fast`, `*reviewer*` → `reviewer`, else `default`).