# Issue drafts 2: who builds and reviews, on a thread's plans card

**Goal:** a person can change who builds and who reviews each plan on a thread's card before pressing it, and the drafts keep that choice.
**Spec:** `docs/issue-drafts/feature-spec.md`, I4
**Factory key:** `issue-drafts-2`
**Needs:** `issue-drafts-1`, which adds the crew types, `factoryResolveCrew`, `factoryCrewApply`, `factoryOverviewCrew` and `FactoryItem.CrewChoice`
**Base commit:** `692f2df9c2308d0aa235272e41f26a7789678abe`, with `issue-drafts-1` on top
**Non-goals:** any screen; a tool that lets an agent choose; changing a card that was pressed.

**Assumptions, verified at the base:**

- A press submits `stored.Card.Plans[i].Config` as it stands (`threadReadySubmissions`), so changing that value changes the draft.
- `threadReadyFingerprint` covers each plan's config, and `threadReadyRecord.Resolved` holds a digest of it for each project. Both have to be worked out again when a config changes, or the card reads as changed and cannot be pressed.
- The press and close routes hold `svc.lockThread(id)` and refuse an agent's credential with `threadReadyRefusesAgent`.
- `threadReadyMake` stores a new card in place of an earlier one that was not pressed. An agent calls it again after any change to a document.
- `appendDraft` and `(*FactoryStore).Submit` each build a `FactoryItem` from a resolved `FactoryCreate` and pass it through `factoryStoredDraft`.

Commit each task with the subject `issue-drafts-2: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/contract/thread_ready.go

// ThreadReadyPlan gains:
	// Crew is who builds and reviews this plan, worked out when the card is read.
	Crew *FactoryOverviewCrew `json:"crew,omitempty"`

// ThreadCrewRequest is POST /api/threads/{id}/ready/{card}/crew: who builds and
// reviews one plan of a card that was not pressed.
type ThreadCrewRequest struct {
	// Key names the plan on the card.
	Key         string             `json:"key"`
	Fingerprint string             `json:"fingerprint"`
	Crew        FactoryCrewCommand `json:"crew"`
}

// web/bridge/contract/factory.go

// FactoryCreate gains:
	// CrewChoice is which roles a person chose before the draft existed. The
	// daemon sets it from a thread's card. It is never read from a request.
	CrewChoice *FactoryCrewChoice `json:"-"`

// web/bridge/thread_ready.go

// threadReadyCrew is what a person chose for one plan of a card.
type threadReadyCrew struct {
	Crew FactoryCrewCommand `json:"crew"`
	By   *contract.Actor    `json:"by,omitempty"`
	At   time.Time          `json:"at"`
}

// threadReadyRecord gains:
	// Crew is what a person chose, by plan key. A card made again keeps it.
	Crew map[string]threadReadyCrew `json:"crew,omitempty"`

// web/bridge/factory_crew.go

// factoryCrewConfig answers conf with the picks applied and checked, as
// factoryResolveCrew does for a draft. factoryResolveCrew now checks the item's
// state and calls it.
func (a *factoryAPI) factoryCrewConfig(ctx context.Context, conf FactoryConfig, c *FactoryCrewCommand, by *Actor) (*FactoryConfig, error)

// factoryCrewMerge answers earlier with each role later names put in its place.
func factoryCrewMerge(earlier, later FactoryCrewCommand) FactoryCrewCommand

// factoryCrewChoiceOf answers the record a choice leaves on an item, nil when
// both roles were given back to the project's defaults.
func factoryCrewChoiceOf(c FactoryCrewCommand, by *Actor, at time.Time) *FactoryCrewChoice

// web/bridge/thread_ready_crew.go (new)

// threadReadySetCrew applies a person's choice to one plan of an open card and
// stores the card with its new digest and fingerprint. The caller holds the
// thread's lock. A card that moved answers errThreadReadyChanged, a pressed one
// errThreadReadyPressed, and an unknown card or key errThreadReadyUnknown.
func (s *Server) threadReadySetCrew(ctx context.Context, rec threadRecord, card string, req contract.ThreadCrewRequest, by *contract.Actor) error

// threadReadyCrewRoute is POST /api/threads/{id}/ready/{card}/crew.
func (s *Server) threadReadyCrewRoute(w http.ResponseWriter, r *http.Request)

// threadReadyCrewView answers who builds and reviews one plan, nil when the
// factory cannot say. It reads the host's pools and calls no model or agent.
func (s *Server) threadReadyCrewView(plan contract.ThreadReadyPlan, chosen threadReadyCrew, open bool) *contract.FactoryOverviewCrew
```

In Dart, `BridgeClient` gains `Future<Thread> chooseThreadCrew(String id, String card, ThreadCrewRequest request)`, beside `pressThreadReady`.

## Task 1: The contract and the client

**Goal:** the wire types and the client method exist.
**Files:** `web/bridge/contract/thread_ready.go`, `web/bridge/contract/factory.go`, `web/bridge/contract/factory_tags_test.go`, `app/lib/src/client/contract.g.dart`, `app/lib/src/client/bridge_client.dart`, `app/test/client/client_calls.dart`, `web/bridge/testdata/studio_requests.json`.

**Steps:**

1. Add the fields and types. In `factoryJSONTags`, add `CrewChoice` as `-` under `FactoryCreate`.
2. Regenerate: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
3. Add `chooseThreadCrew`, a `POST` whose body is the request.
4. In `client_calls.dart`, add its entry in the way `closeThreadReady` has one, with a request that names the key `api` and gives the reviewer the pool `reviews`. Then write the requests file with the command `requests_test.dart` prints.

The recorded request is checked against the bridge's routes in Task 3, where the route is added.

**Verify:** `go test ./web/bridge/contract/... && cd app && flutter test test/client/requests_test.dart && flutter analyze`

## Task 2: The choice travels with a created draft

**Goal:** a draft made with `CrewChoice` carries it on the item.
**Files:** `web/bridge/factory_crew.go`, `web/bridge/factory_store.go`, `web/bridge/factory_submission.go`, `web/bridge/factory_sources.go`, `web/bridge/factory_crew_test.go`.

**Steps:**

1. Split `factoryResolveCrew` as Contracts says. Its behaviour stays the same.
2. Add `factoryCrewMerge` and `factoryCrewChoiceOf`. `factoryApplySetCrew` uses `factoryCrewChoiceOf` only when the item has no earlier choice; otherwise it keeps the rule it has for roles that were not named.
3. In `appendDraft` and in `Submit`, copy `resolved.CrewChoice` onto the item beside the line that copies the priority.
4. In `factoryStoredDraft`, set `CrewChoice` to nil, so a draft in memory equals the one read back from the journal.

**Tests:**

- `TestCrewMergeKeepsTheOtherRole`.
- `TestCrewChoiceOfDefaultsIsNil`.
- `TestSubmitKeepsTheCrewChoice`: a submission with a choice gives an item with it, also after the store is opened again. The same submission sent twice gives the same item.

**Verify:** `go test ./web/bridge/ -run 'TestCrew|TestSubmit|TestFactorySubmission'`

## Task 3: Choosing on the card

**Goal:** the route changes one plan, and the card can still be pressed.
**Files:** `web/bridge/thread_ready.go`, `web/bridge/thread_ready_crew.go`, `web/bridge/thread_ready_crew_test.go`, `web/bridge/threads.go`, `web/bridge/audit_fragments.go`.

**Steps:**

1. `threadReadySetCrew` checks in this order: the card's id, closed, pressed, the fingerprint and `threadReadyChanged`, then the key. It merges the request into the stored choice for the key and resolves with `factoryCrewConfig`, starting from the plan's own config. It needs `s.factory.(*factoryAPI)`; without one it answers `ErrFactoryUnavailable`.
2. It then sets the plan's `Config`, works out `Resolved` for that plan's project with `threadResolvedDigest` over `threadReadyDigestSubmissions`, sets `Fingerprint`, and calls `PutReady` once and `threadUpdated`. A failure before `PutReady` stores nothing. The card keeps its id.
3. The route follows `threadReadyPressRoute`: it refuses an agent, takes the lock, and answers a changed card with 409, `changed` and the thread. A refusal that `factoryRefusalOf` recognises answers 400 with `{"error": "invalid_crew", "message": <reason>, "field": <field>}`. Register it beside the press route, and add its audit fragment `chose who works on a thread's plan`.
4. In `threadReadySubmissions`, set `create.CrewChoice` from the stored choice with `factoryCrewChoiceOf`. It is not part of the JSON, so a repeated press still sends the same request.
5. In `threadReadyCardView`, set each plan's `Crew` from `threadReadyCrewView`. It passes a synthetic item with the state `draft` while the card is open and `queued` otherwise, so `canChange` follows. It passes nil defaults, so `projectDefault` stays false there.

**Tests**, on `newThreadReadyFixture`:

- `TestThreadCrewChangesOnePlan`: the second plan keeps its config, the card keeps its id, the fingerprint moves, and the card's state is still open.
- `TestThreadCrewThenPress`: the press with the new fingerprint makes drafts with the chosen reviewer and a `crewChoice`; the old fingerprint answers 409 `changed`.
- `TestThreadCrewRefusals`, with a table: a pressed card, a closed card, an unknown key, an old fingerprint, an agent's credential.
- `TestThreadCrewRefusesWhatCannotRun`: an unknown pool answers 400 with a reason, and the stored card is byte for byte the same.

**Verify:** `go test ./web/bridge/ -run 'TestThreadCrew|TestThreadReady|TestEveryRecordedRoute|TestStudioRequests'`

## Task 4: A card made again keeps the choice

**Goal:** an agent that calls `thread_ready` again does not undo it.
**Files:** `web/bridge/thread_ready.go`, `web/bridge/thread_ready_crew_test.go`.

**Steps:**

1. In `threadReadyMake`, keep the `Crew` map of the stored record when its card was not pressed, closed or not. Drop the keys the new card does not have.
2. After `PrepareDraft` settles a plan's config, apply that plan's stored choice with `factoryCrewConfig` and the person in it, and use the answer as the plan's config. This comes before the digest and the fingerprint are made.
3. When the choice is refused, the card is not made. The problem reads `Plan "<key>": the person chose who works on it, and that cannot run now: <reason> Ask them.`

**Tests:**

- `TestThreadCrewSurvivesANewCard`: the chosen reviewer stays after a plan's text changed and the card was made again.
- `TestThreadCrewIsDroppedWithItsPlan`: a key that left the card is not kept for a later one.
- `TestThreadCrewThatCannotRunIsAsked`: a pool removed from the host gives the problem above.

**Verify:** `go test ./web/bridge/ -run 'TestThreadCrew|TestThreadReady'`

## Final verification

```bash
gofmt -l web/bridge
go vet ./...
go test ./web/...
cd app && flutter analyze && flutter test test/client
```

**Integration note:** a card stored before this has no `crew` and is pressed as before.
