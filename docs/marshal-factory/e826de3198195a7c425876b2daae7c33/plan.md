# Priority routing 3: a model of their own for new threads: implementation plan

**Goal.** Threads a person opens start on a model chosen for them, apart from the always-on Marshal thread, and offer
another when that model's provider is at its limit.

**Spec.** `docs/priority-routing/feature-spec.md` (R13 and R14).

**Base commit.** `5d8b6c395` on `main`. Independent of plans 1 and 2.

**Non-goals.** The Settings row for the slot. Changing the model of a thread already open. External agents' threads.

**Assumptions.**

- `[models]` has the slots `default`, `fast`, `reviewer` and `marshal`. `RoleSlot` in `internal/llm/routing/types.go`
  answers `SlotMarshal` for both `RoleCoordinator` (the always-on thread) and `RoleThread` (threads a person opens), and
  `ResolveRole` in `router.go` falls back from it to the default model.
- Commit `2a0da97bb` added the `marshal` slot. Its places are the list for this one: `internal/acp/config.go` (read,
  and `SetRouting`), `internal/acp/settings.go`, `internal/acpclient/rpc/settings.go`, `internal/acpwire/settings.go`;
  in `internal/app/config`: `diagnostics.go`, `file_types.go`, `layers.go`, `merge.go`, `rename.go`, `routing.go`,
  `save.go` (four places) and `types.go`; `internal/app/runtime.go`, where the configured models are gathered; and
  `web/bridge/contract/models.go`.
- `internal/app/config/marshal_slot_test.go` and `internal/llm/routing/router_marshal_test.go` are the tests to follow.
- In the Studio, `TalkStartModel.load` takes its default model from `config.models.marshal`, then the default.
  `TalkDesk._routes` builds its `TalkRoutes`. `BridgeClient.planUsage()` reads each provider's windows, whose `used` is a
  fraction from 0 to 1 and whose `limited` is true when the provider said so.

## Contracts

```go
// internal/llm/routing/types.go

// SlotThread is the model for threads a person opens. Empty falls back to the
// marshal slot, then the default.
SlotThread Slot = "thread"

// Config gains, beside MarshalModel:
ThreadModel string

// internal/app/config/types.go — the models section gains, after Marshal:
Thread string `toml:"thread,omitempty"`

// web/bridge/contract/models.go — the model slots gain, after Marshal:

// Thread is the model threads a person opens start on; "" follows the marshal
// slot, then the default.
Thread string `json:"thread,omitempty"`
```

```dart
// app/lib/src/model/talk_start_model.dart

/// TalkRoutes gains: how much of each provider's plan is used. Null when the
/// host does not say.
final Future<ProviderUsageAnswer> Function()? usage;

/// Why the thread is not offered the model it would start on, in words, or
/// null when it is. Cleared once the person chooses a model.
String? get modelNote;

/// Whether [usage] says [provider] is at its limit: a window the provider
/// marked limited, or one at least 98% used, that has not reset by [now].
bool providerAtLimit(ProviderUsageAnswer? usage, String provider, DateTime now);
```

## Task 1 — The slot

**Goal.** R13.

**Files.** The files listed in the second assumption, `internal/llm/routing/types.go`, `internal/llm/routing/router.go`,
`app/lib/src/client/contract.g.dart` (generated), and two new tests:
`internal/app/config/thread_slot_test.go` and additions to `internal/llm/routing/router_thread_test.go`.

**Steps.**

1. Add the slot everywhere the `marshal` slot is read, merged, saved, renamed, listed or checked. It is user-global, so a
   project file's value is ignored and stays on disk, as the others' are.
2. `RoleSlot` answers `SlotThread` for `RoleThread` alone. `ValidSlot` accepts it. `ResolveRole` falls back to
   `MarshalModel`, then `DefaultModel`. In `ResolveRoleIfBound` a thread is bound when either its own slot or the marshal
   slot is set.
3. Regenerate the Dart contract:
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
4. Name the slot in the configuration's documentation wherever `marshal` is named.

**Tests.**

- `TestThreadSlotFallsBack`: the thread slot, then marshal, then default.
- `TestTheAlwaysOnThreadIgnoresTheThreadSlot`
- `TestThreadSlotRoundTripsThroughTheConfig`: read, save, rename of its provider, and clear.
- `TestAProjectCannotSetTheThreadSlot`

**Verify.** `go test ./internal/llm/routing ./internal/app/config ./internal/acp/... ./internal/acpclient/... ./web/bridge/contract/...`

**Commit.** `Priority routing 3: Task 1 — the thread slot`, ending with the line `Plan-step: 1`

## Task 2 — A new thread's first model

**Goal.** R14, in the Studio.

**Files.** `app/lib/src/model/talk_start_model.dart`, `app/lib/src/model/talk_desk.dart`, the widget that draws a blank
thread's chips, `app/test/model/talk_test.dart`, `app/test/ui/talk/start_test.dart`, `app/test/support/talk_screens.dart`.

**Steps.**

1. `load` takes the default model from the `thread` slot, then `marshal`, then the default.
2. `load` also reads `usage`, beside the models and not after them. A read that fails counts as no limit.
3. When the person has chosen no model, the runner is Marshal, and the default's provider is at its limit: offer the
   host's `default` model, if its provider is another one and is not at its limit too. `options` then sends that model, so
   the thread really starts on it. `modelNote` answers
   `Ollama is at its limit, so this thread starts on DeepSeek.`, with the provider's and the model's own names as the
   chips show them.
4. A model the person chose, or one remembered on this device, is never replaced. When its provider is at its limit the
   note answers `Ollama is at its limit until 11:00.`, without the time when none is known.
5. Draw the note as one small quiet line under the chips, in the kit's text role for that, at phone and desktop widths.

**Tests.**

- `a new thread starts on the thread slot`
- `a full provider moves a new thread to the default model`
- `the moved model is sent with the first message`
- `a model the person chose stays, with a note`
- `both full keeps the first model`
- `a reading that has reset is not a limit`
- widget: the note shows at 390 and 1440 wide with nothing cut off. Register the state with a fixture.

**Verify.** the app tests for the files above. Draw the changed screens with `scripts/ui-shots.sh` and look at them.

**Commit.** `Priority routing 3: Task 2 — a new thread's first model`, ending with the line `Plan-step: 2`

## Final verification

- `go vet ./...`, `gofmt -l internal web cmd`, and `go test` for `./internal/...` and `./web/...`
- in `app/`: `dart format lib test`, `flutter analyze` and the app's tests
- `git diff --check`

**Integration note.** Nothing changes until the slot is set. An older daemon sends no `thread` field, and the Studio then
follows the marshal slot, as today.
