# Studio attach 1 — registry concurrency for late tool registration

Factory: `key: studio-attach-1`, `needs: []`, `notAlongside: []`.

Design: [`../studio-attach-resilience-design.md`](../studio-attach-resilience-design.md) §1 and D3.

## Goal

`registry.Registry` becomes safe to read and write concurrently, so a tool added
after the runtime is built cannot race a running turn's lookup.

This item changes no behaviour. It is the foundation Studio attach 2 stands on:
without it, a late MCP attach registers into a map that turns read
concurrently.

## Files

- `internal/tools/registry/registry.go`
- new `internal/tools/registry/concurrency_test.go`

## Task 1 — the lock

Add `sync` to the imports and the mutex to the struct
(`internal/tools/registry/registry.go:22-25`):

```go
type Registry struct {
	mu    sync.RWMutex
	tools map[string]Tool
}
```

`New()` is unchanged.

## Task 2 — Register becomes a locking wrapper

Today's `Register` (`registry.go:28-57`) takes no lock and writes `r.tools`
directly. Split it: the exported method locks, the body moves unchanged into an
unexported `register`.

```go
func (r *Registry) Register(tool Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.register(tool)
}

// register adds one tool. The caller holds r.mu for writing.
func (r *Registry) register(tool Tool) error {
	// today's Register body, verbatim: the name/handler/risk checks, the
	// CompileSchema call, the duplicate check, and the cloneTool insert.
}
```

Keep the body exactly as it is, comments included. In particular keep
`CompileSchema` inside the locked section: registration is rare (build time, or
one late MCP attach) and validation under the write lock is simpler than
splitting it from insertion.

## Task 3 — Replace and Lookup

`Replace` today (`registry.go:59-63`) is `delete` then `Register`, which would
re-enter the lock. It must take the lock once:

```go
func (r *Registry) Replace(tool Tool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tools, tool.Name)
	return r.register(tool)
}
```

`Lookup` (`registry.go:90-98`) takes the read lock:

```go
func (r *Registry) Lookup(name string) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tool, ok := r.tools[name]
	if !ok {
		return Tool{}, false
	}
	return cloneTool(tool), true
}
```

## Task 4 — the list path

`listWhere` (`registry.go:165-180`) is the single read point behind `List`,
`ListDeferred`, `ListLoaded` and `ReadOnlyNames`. Lock it there and nowhere else:

```go
func (r *Registry) listWhere(keep func(Tool) bool) []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	// today's body, unchanged
}
```

## Task 5 — keep Dispatch off the lock

`Dispatch` (`registry.go:102-111`) must **not** hold the lock while the handler
runs. It already looks up through `Lookup` (which clones and releases) and then
calls `tool.Handler`; leave that shape exactly as it is.

Add a comment recording why, because it is the trap this item creates:

```go
	// The lock is released before the handler runs: a handler may register a
	// tool (the built-in Studio's late attach does), and holding the write
	// lock here would deadlock the runtime against itself.
```

`Inherit` (`registry.go:75-88`) needs no change: it copies through
`src.List()` and `r.Register`, and `List` releases before any `Register` is
attempted. Do not add a lock to it.

## Task 6 — tests

New `internal/tools/registry/concurrency_test.go`:

- `TestRegistryConcurrentRegisterAndRead` — N goroutines registering distinct
  tools while M goroutines call `List`, `Lookup`, `ListDeferred` and
  `ReadOnlyNames`; run with `-race`.
- `TestRegistryDuplicateRegistrationIsExact` — two goroutines register the same
  name; exactly one returns `ErrDuplicateTool`, the other succeeds, and the
  registry holds exactly one tool with that name.
- `TestReplaceIsAtomicUnderConcurrency` — repeated `Replace` of one tool while
  readers list; every observed tool has a valid schema and a handler.
- `TestDispatchHandlerMayRegister` — a tool whose handler calls
  `reg.Register` completes rather than deadlocking. Guard it with a timeout so a
  regression fails instead of hanging CI.
- `TestInheritWhileRegistering` — `Inherit` into a registry that is being
  written by another goroutine; no race, no duplicate error from the copy.

## Verification

```bash
gofmt -l internal/tools/registry
CGO_ENABLED=1 go test ./internal/tools/registry -race -count=1
CGO_ENABLED=1 go test ./internal/tools/registry -count=1
CGO_ENABLED=1 go vet ./internal/tools/registry/...
```

The packages that build registries must still pass:

```bash
CGO_ENABLED=1 go test ./internal/tools/... -count=1
CGO_ENABLED=1 go build ./...
```

## Done when

- The `-race` runs are clean.
- Removing any one of the locks (Register, Replace, Lookup, `listWhere`) makes at
  least one of these tests fail under `-race`.
- `Dispatch` never holds the lock while a handler runs (asserted by the
  handler-registers test, which would hang otherwise).
- No exported signature changed.

## Risks

- `cloneTool` shares the compiled validator deliberately
  (`registry.go:183-186`: immutable after compilation, safe for concurrent use).
  Do not clone it — that would recompile per read.
- `ReadOnlyNames` (the free function) takes a slice and needs no lock; only the
  method that calls `List` does, and it gets it through `listWhere`. Do not add a
  second lock in between.
- A handler that calls `List` is fine (read lock, released before the handler);
  a handler that calls `Register` is fine too. A handler that somehow re-entered
  `Dispatch` on the same registry is fine as well — there is no nesting.

## Non-goals

- Any late-attach logic (Studio attach 2).
- A batch or staging registration API (design D3).
- Changing tool validation, schemas or dispatch semantics.
