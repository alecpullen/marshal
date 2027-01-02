# Hooks factory handoff

This draft contains the approved specification and 12 implementation plans. It changes no runtime code. Submit one set of drafts with `expectedPlans: 12` and the shared `specSource.path` `docs/hooks/feature-spec.md`. Use the pinned sources in `docs/hooks/factory.json` for the dry run. Supply project identity, request ID and any required defaults from your Studio factory. The JSON is a request fragment, not an automatic queue action.

## Execution order and edges

Each row is one implementation PR. Plan files are `docs/hooks/plans/2026-12-29-<key>-plan.md`. Enter the rows in this order. `needs` lists direct prerequisites, not an instruction to wait for the entire preceding wave. Each plan has `notAlongside: []`: shared writes already have dependency edges. Use isolated worker checkouts.

| # | Key | Direct needs | Deliverable |
|---|---|---|---|
| 1 | engine | none | Layered configuration, matching, v1 protocol and aggregation |
| 2 | evidence | none | Per-turn change history, freshness and outstanding failures |
| 3 | storage | none | Revision-checked SQLite checkpoints before final messages |
| 4 | consent | key:engine | Reviewed fingerprints, session grants and contained execution |
| 5 | runtime | key:consent, key:evidence | Native checks, actual tool events and a shared continuation budget |
| 6 | recovery | key:runtime, key:storage | Persisted activity, blocked drafts and explicit retry |
| 7 | management | key:recovery | Shared management service, ACP and turn projections |
| 8 | cli | key:management | Headless inspection, validation, preview and execution |
| 9 | tui | key:management | Terminal trust, /hooks and transcript recovery |
| 10 | bridge | key:management | Browser transport and generated Dart contract |
| 11 | studio | key:bridge | Studio management, trust and transcript UI |
| 12 | release | key:cli, key:tui, key:studio | Production cutover, examples, documentation and release gates |

```mermaid
flowchart LR
  engine --> consent
  consent --> runtime
  evidence --> runtime
  runtime --> recovery
  storage --> recovery
  recovery --> management
  management --> cli
  management --> tui
  management --> bridge
  bridge --> studio
  cli --> release
  tui --> release
  studio --> release
```

**Parallel work:** Start engine, evidence and storage together. Consent can start when engine lands, even if evidence or storage is still running. Runtime can start before storage finishes. Recovery joins the runtime and persistence work. After management, start CLI, TUI and bridge together. Studio needs the generated contract from bridge but can overlap unfinished CLI or TUI work. Peak useful concurrency is three workers.

**Release boundary:** Keep the new execution paths off until release. The last worker must integrate all three clients, remove the independent legacy reminder, and verify consent, blocked recovery and real examples before enabling the feature for shipment. No plan publishes a release.

**Review:** Cross-checked the spec and task handoffs, including the ACP method registry, import direction, explicit declines, generated contract ownership and activation gate. Validate the pinned files and graph locally, then use the factory dry run to check project-specific routing and availability. This PR does not submit, approve or run factory work.
