# The Studio is checked against a real bridge

A plan to test the Studio's client against the bridge's real handlers instead
of hand-written fakes, so a wrong path, query key, envelope or body fails a
test before it reaches a person. The **Findings** section is the spec.

- **Authored against**: `main` at `b7b238db`. Run it after the working-drafts
  plan, whose convert call it covers.
- **Executed as**: one commit per task, `real-bridge: task N — <title>`.
- **Verification runs on Linux**, with Go and Flutter both installed, as the
  `app` CI job has.

## How the findings were gathered

By reading `main` and the history of the last four Studio fixes. On 2026-12-01,
45 of the client's read calls were sent to a real local daemon. None
mismatched, but most lists were empty and no write was sent.

## Findings

1. **Every recent Studio fault was a wire mismatch that fakes hid.** *(read)*
   PR 215: the Bots tab sent `root` where the bridge reads `projectRoot`, and
   two lists were read bare where the bridge wraps them (`{"drafts"}`,
   `{"history"}`). PR 216: grants were listed for projects the bridge no longer
   held. Factory-ready: the host name, `{"model"}` for `{"profile"}`, and a JSON
   `null` route. Working-drafts finding 1 is the same kind on the Go side. In
   each case the test's fake answered what the client expected, not what the
   bridge sends.
2. **The app's tests never reach a bridge.** *(read)* `test/support/fake_bridge.dart`
   scripts answers per path. `contract_fixture_test.dart` round-trips the
   contract's types, which catches a renamed field. It cannot catch a route,
   a method, a query key, an envelope or a status.
3. **The client has 182 calls, each with a literal path.** *(read)*
   `bridge_client.dart` builds each request by hand through `_objectOf`,
   `_listOf` and `_draftOf`. Nothing ties a call to the route the bridge
   registers.
4. **The smoke test proves the build is served, not that it works.** *(read)*
   `scripts/studio-smoke.sh` checks `GET /`, `GET /api/agents` and the guard's
   two refusals.
5. **The bridge can be built whole in a test.** *(read)* `NewServer` on a
   `ctlFleet` with a `fakeAgent` (as `studioFactoryFixture` does) serves every
   route `webbridge` serves, with the agent side scripted. Only the agent
   behind the bridge is fake, and the ACP side has its own contract and tests.

## Decisions

1. **Two layers.** First, every client call's request reaches a route that
   accepts its method. This is complete and cheap. Second, seeded round trips
   per area check that what a call reads is what the bridge holds, and that
   what it writes reads back. These are deep, and limited to what can be
   seeded.
2. **Go drives Flutter.** A Go test builds and seeds the server, serves it on a
   unix socket, and runs `flutter test test/live` with the socket and the seed
   file as `--dart-define`s. The test owns the server's lifetime, and the Dart
   side uses the production `BridgeClient` over the production unix transport.
3. **Every call is accounted for.** Each client method is exercised by the live
   suite, or listed in one table with the reason it is not. A test reads the
   client's source and fails on a method in neither.
4. **A mismatch is fixed in the task that finds it**, with its own test, on the
   side that is wrong. The bridge's handler is the authority unless it
   contradicts its own contract comment, and then the plan stops and asks.
5. **The live suite is opt-in locally and required in CI.**
   `MARSHAL_STUDIO_LIVE=1` runs it. Without that, the Go test skips. The `app`
   job sets it.

## Non-goals

- The browser path's guard, which `studio-smoke.sh` covers.
- Real agents behind the bridge. The agent's half has its own tests, and the
  first-run plan exercises the whole chain by hand.
- Generating the client from a route table. It is a better end state, but it
  rewrites 182 calls. This plan pins them first.
- Event streams beyond the first event of each. `event_stream_test.dart` covers
  decoding.

## Contracts

```go
// web/bridge/studio_live_test.go (new)

// studioSeeds is what the live suite may expect to find: the ids the fixture
// created, written to a JSON file the Dart side reads.
type studioSeeds struct {
	Project    string            `json:"project"`
	Repo       string            `json:"repo"`
	Credential string            `json:"credential"`
	Agent      string            `json:"agent"`
	Session    string            `json:"session"`
	FactoryItem string           `json:"factoryItem"`
	Extra      map[string]string `json:"extra"` // per-area ids, named by the area's task
}

// serveStudioFixture builds a seeded server on a unix socket under a short
// temporary directory and answers its socket path and seeds. It stops the
// server and removes the directory at cleanup.
func serveStudioFixture(t *testing.T) (socket string, seeds studioSeeds)
```

```dart
// app/test/live/live_bridge.dart (new)

/// The bridge the live suite talks to, or null when the suite was not started
/// by `TestStudioAgainstTheBridge`.
LiveBridge? liveBridge();

class LiveBridge {
  final BridgeClient client;
  final Map<String, dynamic> seeds;
}

// app/test/client/client_calls.dart (new)

/// Every BridgeClient method, with how the live suite covers it: the live test
/// file that calls it, or the reason it is not called.
const Map<String, String> clientCalls = { /* 'agents': 'live/fleet_test.dart', … */ };
```

## Task 1: Every request reaches a route

**Goal.** A test sends one request per client call to the real server and fails
on one the bridge has no route for.

**Files.** `app/test/client/requests_test.dart` (new),
`app/test/client/client_calls.dart` (new),
`web/bridge/testdata/studio_requests.json` (new, generated),
`web/bridge/studio_requests_test.go` (new)

**Steps.**
1. `requests_test.dart` builds a `BridgeClient` over a recording transport. The
   transport keeps each `Request` and answers 599, so every call stops before
   decoding. It calls every method once, with placeholder arguments such as
   `id-1` and `/root`, and catches the failure. Streams are listened to and
   cancelled after the request is recorded.
2. With `UPDATE_STUDIO_REQUESTS=1` it writes the records, sorted by method name,
   to `web/bridge/testdata/studio_requests.json`. Each record holds the method
   name, the HTTP method, the path, the query keys and the body's top-level
   keys. Without it, the test compares the records with the file and fails on a
   difference, naming the regeneration command.
3. `client_calls.dart` lists every method (Contracts). For now each value is
   `'requests only'`. `'every client method is listed'` reads
   `lib/src/client/bridge_client.dart` as text, collects each public method
   that returns a `Future` or a `Stream`, and fails on one missing from the map
   or a map entry with no method.
4. `TestStudioRequestsReachARoute` builds the server as `studioFactoryFixture`
   does and sends each record, with a JSON body of `{}` where one is sent. It
   fails on a 405, and on a 404 whose body is the mux's own `404 page not
   found`. A handler's 404 for an unknown id passes. The failure lists every
   record that failed, not only the first.
5. Fix each record that fails, as decision 4 says, before committing.

**Verify.** `cd app && flutter test test/client/requests_test.dart && cd .. && go test ./web/bridge -run TestStudioRequestsReachARoute -count=1`

## Task 2: The live suite runs

**Goal.** A Go test serves a seeded bridge and runs the Dart live suite against
it, and one area passes through it.

**Files.** `web/bridge/studio_live_test.go` (new), `app/test/live/live_bridge.dart`
(new), `app/test/live/hosts_projects_test.dart` (new),
`.github/workflows/go-checks.yml`, `docs/testing-ci-audit.md`

**Steps.**
1. `serveStudioFixture` (Contracts) builds the server as `studioFactoryFixture`
   does: one registered project with a git checkout, repository `alpha` with
   its token credential, and the model configuration. It serves `srv` with
   `http.Serve` on a unix listener under a directory from `os.MkdirTemp("",
   "msl")`, because a socket path must be short. It writes the seeds beside the
   socket.
2. `TestStudioAgainstTheBridge` skips unless `MARSHAL_STUDIO_LIVE` is `1`. It
   finds `flutter` on `PATH` or fails with what to install. It runs `flutter
   test test/live` in `../../app`, with `--dart-define=MARSHAL_LIVE_SOCKET=…`
   and `--dart-define=MARSHAL_LIVE_SEEDS=…`, streams the output into the test
   log, and fails on a non-zero exit. The timeout is five minutes.
3. `live_bridge.dart` reads both defines. It sets `HttpOverrides.global = null`,
   because the Flutter test binding's mock client answers 400 to everything,
   and builds a `BridgeClient` over `unixTransport`. Each live test file calls
   `liveBridge()` and marks its tests `skip` when it is null, so a plain
   `flutter test` passes without a bridge.
4. `hosts_projects_test.dart` covers `daemon`, `hosts`, `projects`,
   `newProjectOptions`, `projectSettings`, `putProjectSettings` (a change that
   reads back, then a stale ETag that is refused with 412), `projectDocument`,
   `putProjectDocument`, `projectHealth` and `factorySettingsVersion`. Each read
   asserts the seeded project is there, not merely that it decoded.
5. The `app` CI job runs, after `flutter test`, from the repository root:
   `MARSHAL_STUDIO_LIVE=1 go test ./web/bridge -run TestStudioAgainstTheBridge
   -count=1 -v`.
6. `docs/testing-ci-audit.md` gains a section on the live suite: what it covers,
   how to run it locally, and that a new client call must be listed.
7. In `client_calls.dart`, the methods covered here name their file.

**Verify.** `MARSHAL_STUDIO_LIVE=1 go test ./web/bridge -run TestStudioAgainstTheBridge -count=1 -v`

## Task 3: The fleet, sessions and asks

**Goal.** The calls the Overview, a thread and Needs you make are checked
against a fleet with one scripted agent.

**Files.** `web/bridge/studio_live_test.go`, `app/test/live/fleet_test.dart` (new),
`app/test/client/client_calls.dart`

**Steps.**
1. The fixture gains one agent on the seeded project. Its fake answers
   `session/status`, a roster, a stack of two turns, and one pending
   permission and one pending question. Seed their ids.
2. Cover: `agents`, `sessionIndex`, `openSession`, `stack`, `sessionRoster`,
   `inbox`, `pending`, `answerPermission`, `answerQuestion`, `prompt`, `steer`,
   `cancel`, `setMode`, `access`, `spawn`, and the event stream's first event.
   Each write asserts what the fake agent received, read back through a seed
   route the fixture exposes for the test only (`GET /test/agent-calls`, served
   by the fixture's own mux in front of `srv`, never by `NewServer`).
3. Update `client_calls.dart`.

**Verify.** as task 2.

## Task 4: The factory, drafts and runs

**Goal.** The factory's calls are checked end to end, through approval.

**Files.** `web/bridge/studio_live_test.go`, `app/test/live/factory_test.dart` (new),
`app/test/client/client_calls.dart`

**Steps.**
1. Cover: `createFactoryItem` with the request `HandoffModel.draft` builds for
   the seeds (not a hand-written body), `factoryItems`, `factoryItem`,
   `factoryCommand` (approve), the working-draft calls (create, list, read,
   save, a stale save refused with 409, delete, and convert), `runs`, and
   `coordinatorTasks`.
2. Build each request through the Studio's own models where one exists
   (`HandoffModel`, `DraftsModel`, `FactoryStore`), so the test sends what the
   app sends.
3. Update `client_calls.dart`.

**Verify.** as task 2.

## Task 5: Automations and the Library

**Goal.** Schedules, recipes, watches, review drafts, CI history, skills,
plugins and memory are checked with seeded data.

**Files.** `web/bridge/studio_live_test.go`, `app/test/live/automations_test.dart`
(new), `app/test/live/library_test.dart` (new), `app/test/client/client_calls.dart`

**Steps.**
1. Seed one schedule, one recipe, one held review draft and one CI history
   entry in the fixture's stores, and one skill and one memory entry through
   the fake agent's answers.
2. Cover every read in both areas, and each write that has a read to confirm it:
   save and delete a schedule, save, copy and delete a recipe, create and stop a
   watch, edit and discard a review draft, preview and discard a skill, and
   promote a memory suggestion. A write whose effect cannot be read back (`run…`)
   asserts its status and answer only, and says so in its test name.
3. Update `client_calls.dart`.

**Verify.** as task 2.

## Task 6: Settings

**Goal.** Models, connections, secrets, clients, budgets, notifications, the
network and environments are checked.

**Files.** `web/bridge/studio_live_test.go`, `app/test/live/settings_test.dart`
(new), `app/test/client/client_calls.dart`

**Steps.**
1. The fixture gains a `local` secrets backend with a key file in its temporary
   directory, so secret writes are real.
2. Cover: `models` and the four `set…` calls (each read back through the fake
   agent's recorded `config/set`), `repos`, `registerRepo`, `removeRepo`,
   `credentials`, `putCredential`, `deleteCredential`, `secretsStatus`,
   `secrets`, `putSecret`, `deleteSecret`, `clients`, `createClient`,
   `deleteClient`, `factoryGrant`, `putFactoryGrant`, `budgets`, `saveBudgets`,
   `usage`, `audit`, `disk`, `notifications`, `saveNotifications`,
   `statusLinks`, `createStatusLink`, `revokeStatusLink`, the four network
   reads, `environments`, `environment`, `createEnvironment`,
   `saveEnvironmentDraft` and `deleteEnvironment`.
3. `publishEnvironment`, `startEnvironmentBuild` and `probeProvider` need a
   container runtime or a provider. They stay `'requests only'`, with that
   reason.
4. Update `client_calls.dart`.

**Verify.** as task 2.

## Task 7: The inspector, pulls and the rest

**Goal.** What remains is either covered or listed with its reason, and the
listing test holds no `'requests only'` without one.

**Files.** `web/bridge/studio_live_test.go`, `app/test/live/inspector_test.dart`
(new), `app/test/client/client_calls.dart`, `app/test/client/requests_test.dart`

**Steps.**
1. The seeded agent gets a git worktree with one committed and one uncommitted
   change. Cover `diff`, `files`, `file`, `commitDraft`, `stepDiffs`, `node`,
   `lastRequest`, `reviewComments`, `addReviewComment`,
   `resolveReviewComment`, `gate` and `verify`.
2. Pulls and issues use the GitHub stub in `web/bridge/testdata/forge`. Cover
   `pulls`, `pull`, `issues`.
3. A value of `'requests only'` must now give a reason (`'requests only: …'`).
   `'every call is covered or explained'` fails otherwise. Terminals, previews,
   `exit`, `discard`, `patch`, `mergeAgent`, the planner's calls (retired by
   `docs/external-agents/`) and host enrolment are expected to stay
   requests-only, each with a reason.

**Verify.** `cd app && flutter test test/client && cd .. && MARSHAL_STUDIO_LIVE=1 go test ./web/bridge -run 'TestStudioAgainstTheBridge|TestStudioRequestsReachARoute' -count=1`

## Final verification

1. `go vet ./... && CGO_ENABLED=1 go build ./...`
2. `scripts/test.sh` from the repository root.
3. `cd app && flutter analyze && flutter test`
4. `MARSHAL_STUDIO_LIVE=1 go test ./web/bridge -run 'TestStudio' -count=1 -v`
5. Reintroduce PR 215's fault alone (`root` for `projectRoot` in the Bots read)
   and the factory-ready fault (`{"model"}` for `{"profile"}`), and watch a live
   test fail for each. Restore them.
6. The PR description lists every mismatch the suite found, with the side that
   was fixed.

## Integration notes

- The working-drafts plan adds `convertWorkingDraft`, which task 4 covers. If
  this plan runs first, task 4 covers the other draft calls and lists convert as
  pending.
- A later plan that adds a client call must add it to `client_calls.dart`. The
  listing test makes that a failure, not a convention.
- `TestStudioAgainstTheBridge` is excluded from `scripts/test.sh quick` by its
  environment gate.
