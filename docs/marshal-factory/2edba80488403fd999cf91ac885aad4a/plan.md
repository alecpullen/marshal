# Factory authoring 3: dry runs, digests and `expectedPlans`

Factory: `key: factory-authoring-3`, `needs: [factory-authoring-2]`, `notAlongside: []`.

Add `dryRun` to `factory_create_draft`, `factory_update_draft`,
`factory_submit_plans`, and the create and replace routes. A dry run checks
everything the real call checks, answers what it would store with each field's
source, and writes nothing. Real answers gain byte counts and digests, and a
submission can state `expectedPlans`.

- **Spec:** [factory-authoring-2-reasons-and-dry-run-spec.md](../factory-authoring-2-reasons-and-dry-run-spec.md),
  D3–D5 and §4.
- **Authored against:** `main` at `64aeb565`, with plan 2 merged.
- **Executed as:** one commit per task, `factory-authoring-3: task N — <title>`.

## Findings

1. **The read-only half of a create already exists.** `prepareDraft`
   (`web/bridge/factory_http.go:313`) resolves defaults, normalizes and runs
   preflight without writing. `PrepareDraft` (line 308) is its exported form,
   and `PrepareFrozen` (line 135) is another read-only caller.
2. **The edge check is made under the store's lock.** The journal's edges are
   checked at write time (`factoryCheckEdges`, `factory_queue.go:240`).
   - The MCP create checks them first with `s.factoryToolCheckEdges`
     (`mcp_factory_tools.go`, in `factoryToolCreateDraft` at line 333).
   - A dry run uses that same pre-check, which reads the journal through a
     view without writing.
3. **A submission resolves each plan, then writes.** `factoryToolSubmitPlans`
   (`mcp_factory_tools.go:419`) builds each plan's `FactoryCreate` with
   `factoryToolProposal` (line 1845), resolves it, checks the shape, then
   calls `FactoryStore.Submit`. The shape check
   (`factoryCheckSubmissionShape`) reads only the call.
4. **Default resolution does not report sources.** `factoryResolveDefaults`
   (`factory_defaults.go:45`) fills fields from:
   - the project's factory defaults;
   - the project's agent defaults: the workspace, and the two routes from
     `ProjectSettings.Routing`.

   It does not say which layer filled what.
5. **The replay identity excludes request options only by not having any.**
   A create's identity is its `FactoryCreate` as sent, hashed with the
   `"create:"` prefix in the store.

## Decisions

1. **Sources are reported by a sibling of the resolver.**
   `factoryResolveDefaultsWithSources` returns the resolved create together
   with a map from field name to source: `request`, `projectFactoryDefaults`,
   `projectAgentDefaults` or `unset`.
   - `factoryResolveDefaults` becomes a call to it that drops the map, so the
     two cannot drift.
   - The field names are the JSON names of `FactoryConfig`, which plan 4
     reuses.
2. **A dry run stops before the store.** For a create or update, a dry run:
   1. runs the capability check;
   2. runs `prepareDraft` (the sources variant);
   3. runs the edge pre-check;
   4. checks the import limit;
   5. answers a `FactoryDryRunResult`.

   It never calls `CreateDraftAuthorized`, `ReplaceDraftAuthorized`, `Submit`,
   or the backlog start.
3. **Request ids in a dry run.** A dry run does not record its request id. If
   the id was already used, it answers a refusal: field `requestId`, reason
   "request id already used by item {id}". Asking the store whether a request
   id exists is `priorRequest` (`factory_http.go:77`) for creates. For MCP
   creates, use the namespaced request id the authorized path builds.
4. **A submission's dry run collects per-plan refusals.**
   - The shape check runs first, and its refusal is answered alone (spec 2
     D3).
   - Then each plan is resolved independently, and each refusal is recorded on
     that plan's result, with its field prefixed as plan 2 decision 3 does.
   - Key edges are answered as `key:<key>`.
5. **Digests.** `planBytes`, `planSha256`, `specBytes` and `specSha256` are
   computed over the stored strings: SHA-256, lower-case hex.
   - A dry run reports the resolved strings.
   - The real create, update and submit answers report them for each item they
     return.
   - On MCP, the create, update and submit results gain the four members per
     item. On HTTP, the item JSON is not changed. The four members go on the
     create and replace answers beside `item`, as `digests`.
6. **`expectedPlans`.** It is checked first in `factoryToolSubmitPlans`, before
   the shape check. A mismatch is an input refusal: field `plans`, reason "the
   submission names {n} plans and expected {m}".
7. **Request options stay out of the replay identity.** `dryRun` and
   `expectedPlans` live on the tool arguments and the HTTP query, never on
   `FactoryCreate`, so the hashed request is unchanged. Add a test that a real
   create, repeated with `expectedPlans` added, replays.

## Non-goals

- `factory_defaults` (plan 4), although it reuses decision 1's map.
- Dry-running approvals, or any command.
- Studio changes.

## Contracts

```go
// web/bridge/contract/factory.go
type FactoryContentDigest struct {
	PlanBytes  int    `json:"planBytes"`
	PlanSha256 string `json:"planSha256"`
	SpecBytes  int    `json:"specBytes"`
	SpecSha256 string `json:"specSha256"`
}
type FactoryDryRunItem struct {
	Key     string            `json:"key,omitempty"`
	Title   string            `json:"title"`
	Digest  FactoryContentDigest `json:"digest"`
	Config  FactoryConfig     `json:"config"`  // project root blanked, as factoryToolConfigView does
	Sources map[string]string `json:"sources"` // field -> request | projectFactoryDefaults | projectAgentDefaults | unset
	Needs        []string     `json:"needs,omitempty"`
	NotAlongside []string     `json:"notAlongside,omitempty"`
	Refusal *FactoryRefusalView `json:"refusal,omitempty"`
}
type FactoryRefusalView struct {
	Code   string `json:"code"`
	Field  string `json:"field,omitempty"`
	Reason string `json:"reason"`
}
type FactoryDryRunResult struct {
	Items []FactoryDryRunItem `json:"items"`
}

// web/bridge
func (a *factoryAPI) factoryResolveDefaultsWithSources(req FactoryCreate) (FactoryCreate, map[string]string, error)
func factoryDigestOf(plan, spec string) FactoryContentDigest
```

## Task 1: Sources from the resolver

**Files:**
- `web/bridge/factory_defaults.go`
- `web/bridge/factory_defaults_test.go`

**Steps:** apply decision 1. Each fill site of the resolver records its layer.
A field the request set is recorded as `request`, and a field nobody set is
recorded as `unset`.

**Tests:**
- `TestResolveReportsEachFieldsSource`, with three fixtures: a project with
  factory defaults only, one with agent defaults only, and one with neither.
- `TestResolveWithoutSourcesIsUnchanged`: the existing resolver tests pass
  unedited.

**Verify:** `go test ./web/bridge -run Resolve` passes.

## Task 2: Dry-run create and update

**Files:**
- `web/bridge/mcp_factory_tools.go` (create and update handlers, argument
  structs at lines 2478 and 2497, schemas)
- `web/bridge/factory_http.go` (the create route and the replace route)
- tests

**Steps:**
1. Add `dryRun` to both MCP tools and `?dryRun=1` to both routes.
2. Apply decisions 2, 3 and 5.

**Tests:**
- `TestDryRunCreateWritesNothing`: the journal file's bytes and the backlog
  store are unchanged.
- `TestDryRunCreateThenRealCreateWithTheSameRequestId`.
- `TestDryRunCreateWithAUsedRequestIdSaysSo`.
- `TestDryRunReportsResolvedConfigAndSources`.
- `TestDryRunRefusalCarriesFieldAndReason`.
- `TestRealCreateAnswersDigests`: the digests equal SHA-256 of the stored
  item's plan and spec.
- `TestDryRunUpdateWritesNothing`.

**Verify:** `go test ./web/bridge -run 'DryRun|Digest'` passes.

## Task 3: Dry-run submission and `expectedPlans`

**Files:**
- `web/bridge/mcp_factory_tools.go` (`factoryToolSubmitPlans`, argument
  struct at line 2580, schema)
- tests

**Steps:** apply decisions 4, 6 and 7. Add a sentence to the tool's
description recommending `expectedPlans`.

**Tests:**
- `TestDryRunSubmissionNamesEveryBadPlan`: three bad plans out of five.
- `TestDryRunSubmissionShapeErrorIsAnsweredAlone`.
- `TestExpectedPlansMismatchWritesNothing`.
- `TestExpectedPlansMatchBehavesAsBefore`.
- `TestRequestOptionsStayOutOfTheReplayIdentity`.
- `TestRealSubmissionAnswersDigestsPerPlan`.

**Verify:** `go test ./web/bridge -run 'Submission|ExpectedPlans|DryRun'`
passes.

## Final verification

- `gofmt -l web/` prints nothing.
- `go vet ./web/...` is clean.
- `go test ./web/...` passes.
- The Dart contract is regenerated, and `TestDartContractIsCurrent` passes.

**Needs a Mac:** nothing.
