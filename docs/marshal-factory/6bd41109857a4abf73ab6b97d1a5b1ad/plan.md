# Factory polish 6: the factory HTTP surface keeps its promises

Factory: `key: factory-polish-6-http-surface`, `needs: []`, `notAlongside: []`.

Make the Studio's priority batch carry its actor (R10), make
`sources/refresh` check the version precondition before the fetch (R11), make
an over-limit factory body a 413 `too_large` (R12), and make the two
project-scoped factory reads refuse an unregistered `projectRoot` (R13).

- **Design:** [../feature-spec.md](../feature-spec.md): findings F10–F13,
  requirements R10–R13.
- **Authored against:** `main` at `2dbe66184`.
- **Executed as:** one commit per task, `factory-polish-6: task N — <title>`.

---

## Findings

1. **`web/bridge/factory_http.go`.**
   - `factoryPrioritySetter` is 89–91: `SetPriorityBatch(FactorySetPriorityRequest,
     time.Time) ([]FactoryItem, error)` — no principal. `factoryAPI.SetPriorityBatch`
     is 96–100 and passes `nil` to `store.SetPriorityBatch(req, nil, now)`. The
     route `POST /api/factory/priority` is 1239–1259 and calls
     `setter.SetPriorityBatch(body, time.Now().UTC())` at 1249.
     `studioPrincipal(ctx)` is `web/bridge/webidentity.go:236`; siblings pass it
     (discard 1214, sources/refresh 1324, commands 1004).
   - `POST /api/factory/items/{id}/sources/refresh` is 1279–1330: `api.Get`
     (1294), state check (1302), source check (1308), `RefreshSources` (1315),
     then `if len(refreshed) == 0 { writeJSON(w, http.StatusOK, ...); return }`
     (1320–1323) with no comparison of `body.ExpectedVersion` to `item.Version`.
   - `factoryDecode` is 1695–1712: `io.ReadAll(io.LimitReader(r.Body,
     factoryRequestLimit+1))`; `err != nil || len(raw) > factoryRequestLimit`
     → `errFactoryInput` "body exceeds 2 MiB" → default 400 `invalid_input` in
     `factoryWriteError` (1715–1725). Sibling 413s: `errWorkingDraftTooLarge`
     (`working_draft_http.go:48–50`, branch 149–150, decoder 167–176) and
     `errBacklogTooLarge` (`backlog_http.go:43–45`, branch 128–129, decoder
     141–150). `factoryRequestLimit` is `factory_store.go:28`.
   - `GET /api/factory/settings-version` is 1576–1590; `GET
     /api/factory/defaults` is 1602–1620; both check only
     `root == "" || !filepath.IsAbs(root)`. `Fleet.registeredProject(root)` is
     `projects.go:132`; `workingDraftScope` (`working_draft_http.go:190–198`)
     is the sibling shape.
2. **Tests.** `web/bridge/factory_priority_http_test.go`,
   `web/bridge/factory_sources_refresh_http_test.go`,
   `web/bridge/factory_defaults_surface_test.go` (uses `doReq`, `f.headers`,
   `f.root`); `grep -rn 'factoryDecode\|errFactoryInput' web/bridge/*_test.go`
   finds the request-shape tests.

## Contracts

One new sentinel in `web/bridge/factory_http.go`:

```go
// errFactoryTooLarge is a factory request body past factoryRequestLimit, the
// 413 too_large class the sibling decoders answer (factory-polish R12).
var errFactoryTooLarge = errors.New("factory request body too large")
```

One optional interface in `web/bridge/factory_http.go` so existing narrow
fakes keep compiling (siblings do the same for `factorySourceRefresher`):

```go
// factoryActorPrioritySetter is the priority setter for a transport that knows
// the caller (factory-polish R10).
type factoryActorPrioritySetter interface {
	SetPriorityBatchFor(FactorySetPriorityRequest, *factoryPrincipal, time.Time) ([]FactoryItem, error)
}
```

---

## Task 1: The Studio priority batch carries its actor

**Goal.** `POST /api/factory/priority` journals `priority_changed` with the
Studio actor in `provenance.actor`, like the discard and refresh routes.

**Files.** `web/bridge/factory_http.go`,
`web/bridge/factory_priority_http_test.go`.

**Steps.**

1. Add `SetPriorityBatchFor(req FactorySetPriorityRequest, p *factoryPrincipal,
   now time.Time) ([]FactoryItem, error)` on `*factoryAPI` (next to
   `SetPriorityBatch`, 96–100), calling
   `a.store.SetPriorityBatch(req, p, now)`. The existing `SetPriorityBatch`
   stays for transports that have no principal (do not change its callers).
2. In the route (1239–1259): after decoding, prefer the actor-aware setter:

   ```go
   var items []FactoryItem
   var err error
   if actor, ok := api.(factoryActorPrioritySetter); ok {
       items, err = actor.SetPriorityBatchFor(body, studioPrincipal(r.Context()), time.Now().UTC())
   } else {
       items, err = setter.SetPriorityBatch(body, time.Now().UTC())
   }
   ```

   Keep the existing error handling.
3. In `factory_priority_http_test.go`, add
   `TestFactoryPriorityCarriesTheStudioActor`: POST `/api/factory/priority`
   with the Studio identity header set (as `webidentity_test.go` sets it), then
   read the item and assert its newest `priority_changed` history event carries
   a non-empty `Provenance.Actor.Name`. Use `doReq`/`f.headers()`.

**Verify.**

```bash
go test ./web/bridge -run 'TestFactoryPriorityCarriesTheStudioActor|TestFactoryPriority' -count=1
```

Passes. Before the change the event has no provenance actor.

---

## Task 2: `sources/refresh` checks `expectedVersion` before the fetch

**Goal.** A stale `expectedVersion` is refused with 409 `conflict`
(`stale: true`) before the repository is read, whether the file moved or not.

**Files.** `web/bridge/factory_http.go`,
`web/bridge/factory_sources_refresh_http_test.go`.

**Steps.**

1. In the `sources/refresh` route, directly after `item, err := api.Get(id)`
   (1294) and before the `RefreshSources` call (1315) — keeping the existing
   state/source checks in their order, add:

   ```go
   if body.ExpectedVersion != item.Version {
       factoryWriteError(w, &factoryStaleError{current: item.Version, expected: body.ExpectedVersion}, id, item.Version)
       return
   }
   ```

   (`factoryStaleError` is `factory_store.go:2216–2222`; `factoryWriteError`
   already emits `stale: true` + `currentVersion` for it.)
2. In `factory_sources_refresh_http_test.go`, add
   `TestFactorySourcesRefreshRefusesAStaleVersionWhenNothingChanged`: a sourced
   draft, advance its version (any command), POST refresh with the previous
   `expectedVersion` and an unchanged file; assert 409, `code == "conflict"`,
   `stale == true`. Add the moved-file case beside it asserting the same class.

**Verify.**

```bash
go test ./web/bridge -run 'TestFactorySourcesRefresh' -count=1
```

Passes. Before the change the unchanged-file case returns 200.

---

## Task 3: An oversized factory body is a 413 `too_large`

**Goal.** Every factory route answers 413 `too_large` for a body over
`factoryRequestLimit`, and a read error no longer masquerades as "body exceeds
2 MiB".

**Files.** `web/bridge/factory_http.go`,
`web/bridge/factory_body_limit_test.go` (new).

**Steps.**

1. Add `errFactoryTooLarge` (Contracts) beside `errFactoryInput` (line 45).
2. In `factoryWriteError` (1715–1725) add a branch before the default:
   `case errors.Is(err, errFactoryTooLarge): status, code =
   http.StatusRequestEntityTooLarge, "too_large"`.
3. Rewrite `factoryDecode` (1695–1712) to match `workingDraftDecode`
   (`working_draft_http.go:167–176`): `dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, factoryRequestLimit))`,
   `dec.DisallowUnknownFields()`; map `*http.MaxBytesError` to
   `factoryWriteError(w, fmt.Errorf("%w: body exceeds 2 MiB",
   errFactoryTooLarge), "", 0)`; other decode errors as today; keep the
   trailing-JSON check (`dec.Decode(&extra) != io.EOF`), mapping a
   `MaxBytesError` there to `errFactoryTooLarge` too.
4. Add `TestFactoryBodyTooLargeIs413` in `factory_body_limit_test.go`: a table
   over `POST /api/factory/items`, `POST /api/factory/items/{id}/commands`,
   `POST /api/factory/discard`, `POST /api/factory/priority` and
   `PUT /api/factory/host-settings` posting `factoryRequestLimit+1` bytes (e.g.
   `strings.Repeat(" ", factoryRequestLimit+1)` or a JSON string) and asserting
   `http.StatusRequestEntityTooLarge` and `code == "too_large"`.

**Verify.**

```bash
go test ./web/bridge -run 'TestFactoryBodyTooLargeIs413|TestFactory.*HTTP|TestFactory.*http' -count=1
```

Passes. Before the change the status is 400 and the code `invalid_input`.

---

## Task 4: `settings-version` and `defaults` require a registered project

**Goal.** Both routes refuse an absolute `projectRoot` the fleet does not know
(404 `not_found`), like `workingDraftScope`/`backlogScope`.

**Files.** `web/bridge/factory_http.go`,
`web/bridge/factory_defaults_surface_test.go`.

**Steps.**

1. Add a small helper on `*Server` (or inline in both routes): when `s.fleet
   != nil`, `if err := s.fleet.registeredProject(root); err != nil { ... }`;
   on error return
   `factoryWriteError(w, fmt.Errorf("%w: project is not registered", ErrFactoryNotFound), "", 0)`.
   Keep `!filepath.IsAbs(root)` as the 400 `invalid_input` it is today.
2. Call it in both `GET /api/factory/settings-version` (after 1583) and
   `GET /api/factory/defaults` (after 1609).
3. In `factory_defaults_surface_test.go`, add
   `TestFactoryDefaultsRefusesAnUnregisteredProjectRoot`: an absolute path that
   is not registered (`/tmp/not-a-marshal-project`) returns 404 with code
   `not_found` for both routes; the registered `f.root` still returns 200. Keep
   the existing relative-path 400 test passing.

**Verify.**

```bash
go test ./web/bridge -run 'TestFactoryDefaultsRefusesAnUnregisteredProjectRoot|TestFactoryDefaults' -count=1
```

Passes.

---

## Final verification

```bash
gofmt -l web/bridge
go vet ./web/bridge/...
go test ./web/bridge/... -count=1
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -count=1
```

`gofmt -l` prints nothing and every test passes.

**Integration notes.**

- No contract or Dart change.
- Task 1 keeps `SetPriorityBatch` for transports without a principal: the MCP
  tool path (`SetPriorityAuthorized`) is unchanged.
- Task 3's `MaxBytesReader` wraps the body and also marks the response as too
  large if the handler streams, which no factory route does.
