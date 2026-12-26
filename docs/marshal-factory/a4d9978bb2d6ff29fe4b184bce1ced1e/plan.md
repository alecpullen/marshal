# A quick look at the screens a worker made

**Goal.** Changed screens are looked at before a review, and the reviewer is told where to look.

**Spec.** [docs/factory-own-screens-check/feature-spec.md](../feature-spec.md) (V1 to V8).

**Base commit.** `173367e09` on `main`, with these work items merged or stacked: "A second opinion on small review notes" and, below it,
"Quick decisions" and the picture review; and "A worker's pictures are kept after every turn". Names marked *(need)* come from them. Where
their names differ, follow their code.

**Non-goals.** No finding, check, journal event or cause of a repair. No change to how pictures are made or kept.

**Assumptions.**
- `factoryReadShots` answers the round and shots kept for an item; a `FactoryShot` names its before and after by digest, and the store
  keeps each picture as a file of that name under `factoryPictureStore.dir`.
- `factoryWorkers.Execute` in `web/bridge/factory_workers.go` runs `factoryOCRShadowPass` before it builds a review's prompt, and then
  calls `buildFactoryPromptWithCheckout`. `w.pictures` is the picture store there, and is nil or empty on a peer host.
- The picture review's `first` and `look` seams *(need)* run `marshal decide` and `marshal look` on a picture's path, and
  `factoryFirstLook` *(need)* has `flagged`, `words` and `report`.
- `QuickChecks`, `FactorySecondLook`, its route and client call, and `DefaultsTab`'s `Second look at nits` row are *(need)*.

## Contracts

`web/bridge/contract`:

```go
// QuickChecks (need) gains, last:

	// Screens is the mode for the pictures a worker made (own screens V4).
	Screens string `json:"screens,omitempty"`
	// ScreensModel is the provider/model that takes the second look.
	ScreensModel string `json:"screensModel,omitempty"`

// FactorySecondLook (need) gains, last:

	// Screens is what was said about the round's pictures, absent when they
	// were not looked at.
	Screens *FactoryScreensLook `json:"screens,omitempty"`

// FactoryScreensLook is one look at a round's changed pictures.
type FactoryScreensLook struct {
	Mode    string                `json:"mode"` // the mode it ran in
	Round   int                   `json:"round"`
	Changed int                   `json:"changed"` // pictures there were to look at
	Looked  int                   `json:"looked"`
	Faults  []FactoryScreensFault `json:"faults"`
}

// FactoryScreensFault is one confirmed fault and the picture it is in.
type FactoryScreensFault struct {
	Shot    FactoryShot `json:"shot"`
	Problem string      `json:"problem"`
	Sure    string      `json:"sure,omitempty"` // "cut off: 96%"
}
```

`web/bridge/factory_screens_look.go` (new):

```go
const (
	factoryScreensTimeout = 90 * time.Second // spec V7
	factoryScreensAtOnce  = 4
)

// factoryChangedShots is the shots with an after picture that is new or
// differs from its before.
func factoryChangedShots(shots []FactoryShot) []FactoryShot

// screensLook looks at the pictures of the round effect reviews, keeps the
// result in the item's second-look record, and answers it. It answers nil when
// the mode is off, no model is set or there is no picture store. Pictures kept
// from another round count as none. An error is logged and costs that picture.
func (w *factoryWorkers) screensLook(ctx context.Context, item FactoryItem, effect FactoryEffect) *FactoryScreensLook

// factoryScreensPrompt is the reviewer's section: "" for nil, for a look that
// ran in the record mode, and for one without faults.
func factoryScreensPrompt(look *FactoryScreensLook) string
```

`factorySecondLookRecord` *(need)* gains `Screens *FactoryScreensLook` last. `buildFactoryPromptWithCheckout` gains a last parameter
`screens string`; every other caller passes `""`.

## Task 1 — Look

**Goal.** The changed pictures of a round are looked at once and the answer is served.

**Files.** `web/bridge/contract/projectsettings.go`, `web/bridge/contract/factory.go`, `web/bridge/contract/fixture_test.go`,
`web/bridge/contract/factory_tags_test.go`, `web/bridge/projects.go`, `web/bridge/factory_screens_look.go`,
`web/bridge/factory_screens_look_test.go`, `web/bridge/factory_second_look.go` *(need)*, `web/bridge/factory_http.go`,
`app/lib/src/client/contract.g.dart` (generated).

**Steps.**
1. Add the contracts, register them in both contract tests, and regenerate with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`. `validateProjectSettings` accepts `Screens` as `""`, `record`
   or `on`, and wants a `provider/model` in `ScreensModel` when it is not off.
2. In `screensLook`, look once at each different after picture, 4 at a time, with one deadline over all. Not flagged is the end for it. A
   flagged one gets `look` with the before picture, if any, and `report()`. Only a confirmed one is a fault, listed for the first shot that
   shows it. Order faults by screen, case, width and theme. When the first look fails, that picture is not looked at.
3. Save through the need's record. The nits and the screens each carry their own round and are replaced separately. A second dispatch of
   the same round uses the kept look when its mode is the same.
4. Serve `Screens` on the need's route when its round is the item's latest, whatever the mode is now.

**Tests.** With fake seams: `TestChangedShots`, `TestScreensLookOffAsksNothing`, `TestScreensLookSkipsUnchanged`,
`TestScreensLookConfirmsBeforeItCounts`, `TestScreensLookStopsAtItsTime` (what was found is kept), `TestScreensLookOtherRound`,
`TestScreensLookIsNotRepeated`, `TestScreensLookKeepsTheNits`, `TestSecondLookRouteHasScreens`, `TestQuickChecksScreensSetting`.

**Verify.** `go test ./web/bridge/contract/... ./web/bridge -run 'TestDartContract|TestContract|TestFactoryTags|TestChangedShots|TestScreens|TestSecondLook|TestQuickChecks|TestProjectSettings'`
passes, and `go test -race ./web/bridge -run TestScreens` passes.

**Commit.** `factory-own-screens-check: task 1 — look` with `Plan-step: 1`.

## Task 2 — Tell the reviewer

**Goal.** A review starts with the places to look.

**Files.** `web/bridge/factory_workers.go`, `web/bridge/factory_prompts.go`, `web/bridge/factory_screens_look_test.go`.

**Steps.**
1. In `Execute`, for a `review`, call `screensLook` right after `factoryOCRShadowPass`, and pass `factoryScreensPrompt` of its answer.
2. In `buildFactoryPromptWithCheckout`, write `screens` right after `factoryOCREvidenceSection`. It reads:

   ```
   A quick automatic look at the pictures the implementer rendered found places to check. They are hints and may be wrong. Render each one, look yourself, and report a finding only for what you see:
   - work item, ready, 390, dark: Text or a control is cut off by an edge or runs out of its box. (cut off: 96%)
   ```

   Name at most 10 and count the rest. Put each on one line with control characters removed.

**Tests.** `TestReviewerIsToldWhereToLook`, `TestReviewerPromptUnchangedWithoutFaults`, `TestReviewerPromptUnchangedInRecordOnly`,
`TestScreensLookNeverFailsAReview` (a seam that errors and one that hangs past the time).

**Verify.** `go test ./web/bridge -run 'TestReviewer|TestScreens|TestFactoryPrompt|TestBuildFactory|TestOCR|TestFactoryOCR'` passes.

**Commit.** `factory-own-screens-check: task 2 — tell the reviewer` with `Plan-step: 2`.

## Task 3 — Show it

**Goal.** The item says what was looked at, and a project turns it on.

**Files.** `app/lib/src/model/item_pictures_model.dart`, `app/lib/src/ui/factory/work_item_screen.dart`,
`app/lib/src/model/project_model.dart`, `app/lib/src/ui/project/defaults_tab.dart`, `app/test/model/item_pictures_round_test.dart`,
`app/test/ui/factory/item_pictures_test.dart`, the project defaults tests, `app/test/support/screens.dart`.

**Steps.**
1. `ItemPicturesModel` reads the second look with the pictures. A failure leaves the pictures as they are.
2. In `work_item_screen.dart`, above the item's rendered `PicturePair`s, one muted line: "Looked at 28 changed pictures: 1 to check",
   "Looked at 28 changed pictures: nothing to check", or, when the look had no changed picture, "No pictures to check". When not all were
   reached, "Looked at 12 of 28 changed pictures: 1 to check". A picture with a fault comes first and has its problem and `sure` under it,
   in `e.small.tint(e.warn)`.
3. `DefaultsTab` gains a `Look at a worker's screens` row after `Second look at nits`, with the same three choices and the model picker of the
   `Default model` row, and beneath it "Quick decisions look at the pictures a worker made and tell the reviewer where to look." The choice is
   not saved without a model, and says so.
4. Register `ScreenCase`s: pictures with one fault, with none, and no pictures.

**Tests.** `a picture to check comes first`, `each line says what was looked at` (the four forms), `a failed read leaves the pictures`,
`a mode needs a model`, `it fits a 390 px phone`.

**Verify.** From `app/`: `flutter analyze` is clean, and `flutter test test/model test/ui/factory test/ui/project test/design_rules_test.dart
test/tooltips_test.dart test/states_test.dart test/overflow_test.dart test/contrast_test.dart test/words_test.dart
test/boundary_test.dart` passes.

**Commit.** `factory-own-screens-check: task 3 — show it` with `Plan-step: 3`.

## Final verification

From the root: `gofmt -l cmd internal web` prints nothing, `go vet ./...` is clean, and `go test ./web/... ./cmd/...` passes. From `app/`:
`dart format --output=none --set-exit-if-changed lib test`, `flutter analyze` and `flutter test` pass.

**Integration note.** `contract.g.dart` is generated: if `main` changed it meanwhile, take `main`'s and regenerate.
