# Direct Models — Design Specification (see M1 for full spec; M2 covers §4: Model Discovery & Wire Contract)

## 4. Model Discovery & Wire Contract (`internal/acp/`, `web/bridge/contract/`)

- `ConfigManager.Get` reads `modelcache.Load(dataDir)` for every configured provider (matching `modelcache.HashProvider(pc)` regardless of TTL so cached lists stay available in pickers), returning `discovered: map[string][]DiscoveredModel` right inside `config/get` / `GET /api/models`.
- `ConfigManager.ProbeProvider` (`POST /api/models/probe`) probes the provider AND writes the fresh `[]schema.ModelInfo` back into `modelcache` (`modelcache.Save`).
- `GET /api/models` returns `providers`, `models` (`{default, fast, reviewer, embedding}`), `overrides` (`map[string]ModelOverride`), `discovered`, `customAgents`, `budgets` (retaining legacy fields until M6).
- `PUT /api/models/routing` (`config/set_routing`) accepts `{default?, fast?, reviewer?, embedding?}`.
- `PUT /api/models/overrides` (`config/set_overrides`) accepts `{overrides: map[string]*ModelOverride}` (`nil` or zero-value deletes the override).
- `session/new` `routing` accepts `{"model": "<provider>/<model>", "thinking"?: "..."}` (retaining legacy `{profile, overrides}` until M6).
- `acpclient.Host` gains `SaveUserModelOverrides` (`config/save_model_overrides`) and `SaveUserModels` (`config/save_models`).
- `WorkingDraftContent` gains `implementerThinkingOverride` and `reviewerThinkingOverride`; `RerouteRule` gains `slot` and `model`.
- Regenerate `app/lib/src/client/contract.g.dart` with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.