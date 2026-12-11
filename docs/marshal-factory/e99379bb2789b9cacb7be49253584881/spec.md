# Direct Models — Design Specification (M6 covers §7: Final Cleanup & Full Verification)

## 7. Phased Rollout & Transitional Compatibility
- Remove every transitional preset/profile field and wire method kept during M1–M5 from `internal/llm/routing`, `internal/llm/pricing`, `internal/app/config`, `internal/app`, `internal/acp*`, `web/bridge/contract`, `web/bridge`, and `app/lib/src/client/contract.g.dart`.
- Preserve read-only load-time TOML config migration (`file_types.go`, `merge.go`, `migrate.go`, `hoist.go`) and historical Factory journal / `fleet.json` read compatibility.
- Break the `pricing -> routing` import cycle by updating `pricing.Lookup(provider, model, override, logger)`.
- Update `AGENTS.md` and `docs/ARCHITECTURE.md` and verify full Go + Flutter + Studio web builds.