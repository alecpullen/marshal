# A factory worker does not load the person's own plugins: plan

- **Goal:** a Claude agent working on a factory step loads the project's settings and Marshal's MCP server, and nothing of the person's own.
- **Spec:** `docs/factory-worker-own-plugins/feature-spec.md` (P1–P5)
- **Base commit:** `85422604d` on `main`. Every anchor below was checked there.
- **Non-goals:** changing the permission rules or their words; new wire fields; other agents.
- **Assumptions:** a factory step's turn carries `acpwire.UsageDriver` with a non-empty `ItemID` in its context, which `Engine.Run` already reads for usage. A factory worker's turns are all such turns, so its process never has to change form between turns. `claude-agent-acp` passes `_meta.claudeCode.options` to its SDK at `session/new` and `session/load`, as a thread's limits already rely on. In that SDK, omitting `settingSources` loads every source, `project` is needed for `CLAUDE.md`, and `strictMcpConfig` keeps only the servers passed in.

## Contracts

In `internal/extagent/limits.go`:

```go
// workerParams adds, to a session/new or session/load call's params, what keeps
// the person's own settings, plugins and MCP servers out of a factory worker's
// session, in the form kind's adapter takes. The project's own settings and the
// servers already in params stay, and so do the agent's own tools. A kind it has
// no form for leaves params as they are.
func workerParams(kind string, params map[string]any)
```

In `internal/extagent/conn.go`, a field on `conn`:

```go
// worker reports whether the sessions this connection opens are a factory
// worker's (workerParams). It is set before the first session is opened and
// never changed after.
worker bool
```

## Task 1: Open a factory worker's session without the person's own setup

**Goal:** `session/new` and `session/load` for a factory step carry the worker options.

**Files:** `internal/extagent/limits.go`, `internal/extagent/conn.go`, `internal/extagent/engine.go`, `internal/extagent/worker_params_test.go` (new)

**Steps:**

1. Add `workerParams` after `Limits.sessionParams`. For kind `claude` set exactly:

   ```go
   params["_meta"] = map[string]any{"claudeCode": map[string]any{"options": map[string]any{
   	"settingSources":  []string{"project", "local"},
   	"strictMcpConfig": true,
   }}}
   ```

   Any other kind returns without a change. It sets no `tools`, `disallowedTools` or `systemPrompt`: a worker keeps the agent's own tools.
2. Add the `worker` field to `conn`. In `newSession` and `loadSession`, in the branch for a session with no limits, call `workerParams(kind, params)` when `c.worker` is true, after `server.serverParams(params)` has had its turn. A limited session never takes it: its own options are stricter. Restructure the `else if server != nil` so a worker with a nil server is still given the options.
3. In `Engine.ensure`, read `driver, _ := acpwire.UsageDriverFromContext(ctx)` and let `worker` be `driver.ItemID != ""`. Set `worker` on the new `conn` where `ensure` builds it, before `loadSession` or `newSession` is called.
4. In the same function, the ordinary branch reads the catalog's limits form only when `server != nil`. Make its condition `server != nil || worker`, so `kind` is known for a worker whose server is absent.

**Tests**, in `worker_params_test.go`, using `newServerFixture`, `paramsOf` and `testServer` from the tests beside it, with the configured command `claude-agent-acp`. Give a turn its driver with the function in `internal/acpwire` that `UsageDriverFromContext` reads back:

- `TestWorkerLoadsOnlyTheProjectsSetup`: a turn with a driver sends `session/new` with exactly the two options above and Marshal's one server.
- `TestWorkerOptionsAreSentOnLoad`: after the process is restarted, as `TestLimitsAreSentOnNewAndLoad` restarts it, `session/load` carries them too.
- `TestPersonsSessionKeepsTheirSetup`: a turn with no driver sends no `_meta`.
- `TestWorkerOnAnotherAgentIsUnchanged`: a command the catalog has no limits form for sends no `_meta` with a driver.
- `TestLimitsWinOverWorker`: a limited fixture whose turn has a driver sends the limits' options unchanged.

**Verify:** `CGO_ENABLED=1 go test ./internal/extagent -count=1` passes.

**Commit:** `factory-worker-own-plugins: task 1 — open a worker's session without the person's own setup`, with the trailer `Plan-step: 1`.

## Task 2: Say so in the documentation

**Goal:** a person reads which of their own setup a worker gets.

**Files:** `docs/external-agents/README.md`

**Steps:**

1. At the end of *Building with one in the factory*, add one paragraph: a Claude worker loads the repository's own `CLAUDE.md`, settings and skills, and not the person's own settings, plugins, hooks, memory or MCP servers, because nobody is there to answer for a tool Marshal cannot see into. What a worker needs belongs in the repository.
2. In *Marshal's tools*, after the sentence that says an ordinary session's agent has the person's own servers, plugins and skills, add: "A factory worker's agent does not have them (see *Building with one in the factory*)."

**Verify:** `git diff --check` prints nothing.

**Commit:** `factory-worker-own-plugins: task 2 — say what a worker loads`, with the trailer `Plan-step: 2`.

## Final verification

```bash
gofmt -l internal
go vet ./internal/extagent/... ./internal/app/...
CGO_ENABLED=1 go test ./internal/extagent/... ./internal/app/... ./internal/acp/... -count=1
```

`gofmt` prints nothing and the rest pass.

## Integration note

A worker whose process is running when this is deployed keeps what it loaded;
the next process it starts takes the new form. After the first Claude worker
starts on the new build, its transcript should show no call to a server other
than `marshal`.
