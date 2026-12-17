# Factory authoring 2: refusals that say why

Factory: `key: factory-authoring-2`, `needs: []`, `notAlongside: []`.

Give every configuration and input refusal on the factory's create, update and
submit paths a reason and a field that the bridge composed itself, and carry
both through HTTP and MCP. Underlying errors are logged, never passed through.

- **Spec:** [factory-authoring-2-reasons-and-dry-run-spec.md](../factory-authoring-2-reasons-and-dry-run-spec.md),
  D1 and D2. The dry run (D3–D5) is plan 3.
- **Authored against:** `main` at `64aeb565`.
- **Executed as:** one commit per task, `factory-authoring-2: task N — <title>`.

## Findings

1. **The sentinels.**
   - `errFactoryConfig` and `errFactoryInput` are declared at
     `web/bridge/factory_http.go:43–44`.
   - `ErrFactoryConflict` is declared at `factory_store.go:30`.
2. **MCP flattens.** `factoryFailureOf` (`mcp_factory_tools.go:120`):
   - answers every `errFactoryConfig` as "configuration unsupported"
     (line 149);
   - answers everything unclassified as "invalid request" (line 155);
   - for conflicts, keeps the reason via `factoryConflictReason`
     (`factory_http.go:882`).
3. **HTTP passes everything through.** `factoryWriteError`
   (`factory_http.go:839`) writes `err.Error()` as `error` for every status,
   and adds `reason` only on 409. The 422 answers therefore already leak an
   inner error. For example, `preflight` wraps one with `%v` at lines 625 and
   628 ("workspace unavailable: %v" and "workspace image unavailable: %v").
4. **Where config refusals are made.** 38 non-test sites:
   - 15 in `factory_http.go`, most of them in `preflight` (line 580);
   - 10 in `factory_routing.go` (`factoryValidateRoutes`, line 226);
   - 1 in `factory_defaults.go`;
   - 11 in the completion, adopt-head and controller files.

   Only the create, update and submit paths are in scope: those reached
   through `prepareDraft` (`factory_http.go:313`), `factoryResolveDefaults`,
   `factoryNormalize` (`factory_store.go:592`) and
   `factoryCheckSubmissionShape`.
5. **Input refusals.**
   - `factoryNormalize` returns bare `fmt.Errorf` text, wrapped by
     `prepareDraft` as `%w: %v` with `errFactoryInput`.
   - The submission shape check wraps `ErrFactoryConflict`, and MCP answers it
     through the conflict path, so it already carries its reason.

## Decisions

1. **One refusal type.** `factoryRefusal` wraps either sentinel and carries:
   - `Field`, a JSON path in the request: `plan`, `config.implementerRouting`,
     `plans[2].spec`;
   - `Reason`, the bridge's own sentence;
   - optionally `cause`, the inner error, kept for logging and `Unwrap` only.

   `Error()` reads "<sentinel>: <reason>", so `errors.Is` and the existing log
   lines keep working.
2. **The reason vocabulary.**
   - Every site of finding 4 that is on the create path gets a `factoryRefusal`.
   - The sites that already write bridge-composed text keep it word for word
     as the reason. "explicit implementer model required" stays exactly that.
   - The two `%v` sites become "workspace unavailable" and "workspace image
     unavailable". Their cause is logged with `slog` at warn, with the
     request's id and the workspace reference. A path or remote output is
     never included in the reason.
   - `factoryNormalize`'s two messages split into fields:
     - "requestId, title, plan and repository required" becomes one refusal
       per missing field, the first one found, in that order;
     - "plan/spec exceed 1 MiB" becomes field `plan`, reason "plan and spec
       together exceed 1 MiB".
3. **Fields in a submission are prefixed.** When a plan of a submission is
   resolved, a refusal's field is rewritten to `plans[<index>].<field>`. The
   rewrite happens at the one place the submission loops over its plans in
   `factoryToolSubmitPlans` (`mcp_factory_tools.go:419`). Fields from the
   submission's own `defaults` stay `defaults.<field>`: the tool knows which
   layer a value came from because it lays them in order.
4. **MCP.** `factoryFailureOf` answers a `factoryRefusal`:
   - code `unsupported` or `invalid_input`, as now;
   - message "configuration unsupported: {reason}" or "invalid request:
     {reason}";
   - the new `field`.

   An error that is not a `factoryRefusal` keeps today's fixed message.
   `factoryToolFailure` gains `Field string` with `json:"field,omitempty"`.
5. **HTTP.** `factoryWriteError` adds `reason` and `field` to the 400 and 422
   bodies when the error is a `factoryRefusal`. When the refusal has a cause,
   its `error` member is the refusal's own `Error()`, not the cause's, so the
   leak in finding 3 closes.
6. **Out of scope:** refusals on paths other than create, update and submit
   (completion, adopt-head, routes-only retry). Those keep their behaviour.
   The table test of task 3 lists the create-path sites only.

## Non-goals

- Changing which configurations are accepted.
- Dry runs (plan 3).
- Studio display (plan 7).

## Contracts

```go
// web/bridge/factory_refusal.go (new)
type factoryRefusal struct {
	sentinel error // errFactoryConfig or errFactoryInput
	Field    string
	Reason   string
	cause    error
}
func (r *factoryRefusal) Error() string
func (r *factoryRefusal) Unwrap() []error // sentinel, and cause when present
func factoryConfigRefusal(field, reason string, cause error) error
func factoryInputRefusal(field, reason string) error
func factoryRefusalIn(err error, prefix string) error // rewrites Field to prefix + "." + Field

// web/bridge/mcp_factory_tools.go
// factoryToolFailure gains: Field string `json:"field,omitempty"`
```

## Task 1: The refusal type

**Files:**
- `web/bridge/factory_refusal.go` (new)
- `web/bridge/factory_refusal_test.go` (new)

**Steps:** write the type and its helpers per decision 1.

**Tests:**
- `TestRefusalIsItsSentinel`.
- `TestRefusalUnwrapsItsCause`.
- `TestRefusalErrorNamesOnlyTheReason`.
- `TestRefusalInPrefixesTheField`.

**Verify:** `go test ./web/bridge -run Refusal` passes.

## Task 2: The create path's refusals

**Files:**
- `web/bridge/factory_http.go` (`preflight`, `prepareDraft`, `Create`)
- `web/bridge/factory_routing.go`
- `web/bridge/factory_defaults.go`
- `web/bridge/factory_store.go` (`factoryNormalize`)
- `web/bridge/mcp_factory_tools.go` (the submission loop)

**Steps:**
1. Convert each create-path site of finding 4 per decision 2. A site's field
   is the request field the value came from: the `config.` fields, `plan`,
   `title`, `requestId`, and `config.repoId` for repository refusals.
2. Make `prepareDraft` and `Create` pass a `factoryRefusal` through unwrapped,
   rather than re-wrapping with `%w: %v`.
3. Apply decision 3 in the submission loop.

**Tests:** existing tests that match on refusal text keep passing. Where one
matched the old `%v` text, update it to the new reason, and say so in the
commit message.

**Verify:** `go test ./web/bridge` passes.

## Task 3: Both surfaces, and the table test

**Files:**
- `web/bridge/mcp_factory_tools.go` (`factoryFailureOf`,
  `factoryToolFailure`)
- `web/bridge/factory_http.go` (`factoryWriteError`)
- `web/bridge/factory_refusal_table_test.go` (new)

**Steps:**
1. Apply decisions 4 and 5.
2. Write `TestCreateRefusalsSayWhy`, a table over every create-path refusal.
   - Each row drives the refusal through `factory_create_draft` (or
     `factory_submit_plans` for the shape and per-plan rows) and through
     `POST /api/factory/items`.
   - It asserts the code, the reason, the field, and that neither body
     contains the test's temporary directory, a credential reference, or the
     fake workspace resolver's error text.
   - The rows cover at least: a missing implementer model, a missing reviewer
     model, an invalid model, an unregistered repository, an untrusted project,
     a missing workspace image, a plan over the limit, a missing title, and a
     second plan's spec field in a submission.

**Mutation check.** Revert one site to a bare `fmt.Errorf("%w: …",
errFactoryConfig)`, see its row fail, and restore it. Say in the commit
message which site was used.

**Verify:** `go test ./web/bridge -run 'CreateRefusalsSayWhy|FactoryFailure|WriteError'`
passes.

## Final verification

- `gofmt -l web/` prints nothing.
- `go vet ./web/...` is clean.
- `go test ./web/...` passes.

**Needs a Mac:** nothing.
