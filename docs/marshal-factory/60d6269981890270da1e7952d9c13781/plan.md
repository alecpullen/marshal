# Factory floor signals — plan

**Factory key** `factory-floor-signals`
**Needs** the Studio redesign R4, "Work: the Floor rebuilt on WorkRow", because
it rebuilds the Floor rows these chips go on.
**Not alongside** `factory-decision-cards`.
**Spec** [feature-spec.md](../feature-spec.md)
**Executed as** one commit per task.

**Goal** The Floor warns before an item stops, and the factory can report how
each reviewer model is doing.

## Global constraints

- `web/` is standard library only; read-only; additive contract, regenerated.
- `statfs` behind build tags; unsupported platforms report no `tmp_space`.
- Studio: kit, tokens and design system rules; states registered.

## Task 1 — item signals (R1)

- `web/bridge/factory_signals.go`: pure functions over `FactoryItem` and a
  stats snapshot; served on the summary. Tests.

## Task 2 — host signals and review stats (R2, R3)

- Extend the factory health handler (`GET /api/factory/health` in `factory_http.go`;
  the `factory_health` tool, `factoryToolHealth`); add the `factory_review_stats` MCP tool
  (register in `mcp_factory_tools.go` and `factory_surfaces.go`). Cache for 60s.
  Tests with a fixture journal.

## Task 3 — Studio (R3, R4)

- Floor row chips, header signal and the Settings › Factory stats table.
  Fixtures and goldens.

## Review focus

- No hot-path cost: the computation is cached and never runs per request
  across all items without the cache.
