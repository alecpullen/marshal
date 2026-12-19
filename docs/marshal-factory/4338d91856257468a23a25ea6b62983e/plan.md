# Expose session evidence on the existing stack

A terminal-attached parent receives child summaries and context through the same revision as
its transcript. Do not change TUI rendering, add polling or attach child viewers.

## Global Constraints

Base main at `b3b1d41ab`. Factory predecessors — none. Read [the design](../design.md) in
`docs/studio-supervision/` when available. Work from merged predecessors. Tests use
deterministic clocks and local fixtures. Preserve existing host, session and child boundaries.
Never infer missing evidence or expose unsupported actions. Use repository AGENTS.md and the
Studio kit. Run commands from repository root.

## Task 1: Define optional band evidence

Depends on: none

- `internal/acpwire/stack.go`
- `web/bridge/contract/stack.go`
- `app/lib/src/client/contract.g.dart`
- `internal/acp/stack_wire_test.go`

Add TestSupervisionBandWire to round-trip omitted fields, an explicit empty roster and a
populated roster between both node declarations. Add optional WireBand fields children (pointer
to slice of new WireChildSummary, so [] differs from absent), model, provider, estimatedTokens
and maxTokens (optional integer pointers for the last two). Mirror lower camel JSON keys.
WireChildSummary carries required numeric id and status, optional label, headline, model,
provider and drillable boolean, default false. Keep the bridge contract declaration-only.
Regenerate Dart using the currency test with -update. Confirm the generated decoder preserves
null versus [].

**Verify**

```sh
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update && go test ./internal/acp -run TestSupervisionBandWire && go test ./web/bridge/contract/dartgen
```

## Task 2: Populate the same evidence on initial read and patch

Depends on: 1

- `internal/acp/stack.go`
- `internal/acp/stack_test.go`
- `internal/acp/subagents_update.go`
- `internal/acp/turn.go`
- `internal/acp/stack_wire_test.go`

Add TestStackSessionEvidence for parent, child, cleared children, unknown capacity and
unchanged revision. Enrich only the band in stackSnapshot and flushProjectorFor before encoding
or diffing. Use the selected source state, service.SubagentsOf on its Subagents, drill
presence, routeOf and ContextPack token usage. Scrub display text and omit unknown route or
capacity. Never copy workspace internals, prompts or child state. Avoid message scans and lock
inversion. Use nil when evidence is unavailable. A confirmed empty live roster emits []. In
sendSubagents mark the parent stack dirty on actual summary changes outside the list lock. Test
a headline-only change with a quiet parent and a release, asserting one upsert then no repeated
patches. Cover token-only changes on telemetry refresh through the existing dirty path. Check
the same fixture against a legacy decoder. Extend sameAsProjector with independent expected
band evidence. Preserve the canonical tree comparison. Use sendTelemetry for context dirtiness
without marking the stack dirty on every idle tick.

**Verify**

```sh
go test ./internal/acp/... ./internal/viewmodel ./web/bridge/contract/...
```

**Integration**

All named checks must pass. Run gofmt on edited Go files and verify generated Dart currency
without -update. Record any unavailable checks separately from passing results.
