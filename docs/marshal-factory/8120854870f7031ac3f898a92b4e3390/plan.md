# The factory looks at the pictures Argos took

**Goal.** A project can have the factory look at the screens an Argos build changed, and send clear faults back to the
implementer before a person looks.

**Spec.** [docs/factory-picture-review/feature-spec.md](../feature-spec.md) (P1 to P12).

**Base commit.** `173367e09` on `main`, with the work item "A check that waits for your approval is not a failure" merged or
stacked below.

**Non-goals.** No write to Argos. No new effect kind, journal event or worker role. No change to how a repair round is opened,
or to the code reviewer. No page for looking at the pictures in the Studio.

**Assumptions.**
- `factoryEffects.Observe` (`web/bridge/factory_effects.go`) sets `o.CI` from `ObserveFactoryCI` for the pull request's head.
  `advanceFactory` reads only that evidence, so a check added to it there is waited on, repaired and shown like any other.
- `EvaluateFactoryCI` fails on any completed check with conclusion `failure`, expected or not; waits on any check that is not
  completed; and ignores `neutral` for a check that is not expected.
- The need below gives `FactoryCheck` its `Awaits` words. Argos reports a build waiting for approval through such a status, and
  its link is `<site>/<owner>/<project>/builds/<number>`.
- `Fleet.marshalBin` runs `marshal transcript` for the bridge already (`factory_worker_transcript.go`). `web/` is standard library
  only, so the model is called by `marshal`, never by the bridge.
- `f.fleet.secrets.Get(ctx, DefaultOwnerID, path)` reads a stored secret, and the app's `putSecret` writes one.
- A model reference in the bridge may carry a revision as `provider/name:revision`; pass it to `marshal` unchanged.

## Contracts

### `web/bridge/contract/projectsettings.go`

```go
// ProjectSettings gains:

	// PictureReview has the factory look at the screens a visual test build
	// changed. Nil means off.
	PictureReview *PictureReview `json:"pictureReview,omitempty"`

// PictureReview is a project's picture review settings (spec P1).
type PictureReview struct {
	Enabled bool `json:"enabled"`
	// ProjectURL is the Argos project's page, such as
	// "https://argos.example.com/team/site".
	ProjectURL string `json:"projectUrl"`
	// TokenRef names the stored read-only project token, as "vault:<path>".
	TokenRef string `json:"tokenRef"`
	// Model is the provider/model that looks at the pictures.
	Model string `json:"model"`
}
```

### `internal/picturelook/look.go` (new package)

```go
// Request is one question about one picture. Before is empty when there is no
// earlier picture. Report is empty for a first look; for a second look it is
// the fault the first one reported.
type Request struct {
	Model  string `json:"model"`
	After  string `json:"after"`            // path of the picture to judge
	Before string `json:"before,omitempty"` // path of the same screen before
	Report string `json:"report,omitempty"`
}

// Answer is what the model said. Fault is true when a first look found a fault
// or a second look confirmed one.
type Answer struct {
	Fault   bool   `json:"fault"`
	Problem string `json:"problem,omitempty"` // one sentence, at most 300 characters
}

// Look sends one request to the model and reads its answer. It makes one call,
// uses the model's own default thinking, and returns an error for an answer it
// cannot read.
func Look(ctx context.Context, cfg config.Config, auth provider.AuthResolver, dataDir string, r Request) (Answer, error)
```

`marshal look` reads one `Request` as JSON on standard input and prints one `Answer` as JSON.

### `web/bridge/argos.go` (new)

```go
// argosProject is where one Argos project's page and API are.
type argosProject struct{ Site, API, Path string } // Path is "owner/project"

// parseArgosProject reads a project's page address. The API of
// https://app.argos-ci.com is https://api.argos-ci.com/v2; any other site's is
// <site>/v2. It accepts only an https address with exactly two path segments,
// and no user, query or fragment.
func parseArgosProject(raw string) (argosProject, error)

// buildNumber reads the build a check's link names, when the link is a build
// of this project on this site.
func (p argosProject) buildNumber(checkURL string) (int, bool)

type argosBuild struct {
	Number           int
	HeadSHA, BaseSHA string // BaseSHA is empty when the build has no reference
	Status           string
}

// finished reports whether Argos is done with the build: any status but
// "pending" and "progress".
func (b argosBuild) finished() bool

// broken reports whether the build ended without all its pictures: "error",
// "aborted" or "expired".
func (b argosBuild) broken() bool

type argosDiff struct {
	Name   string // the picture's file name
	Story  string // the story it shows: metadata.story.id, else Name without its " mode-[…]" part
	Status string // "changed" or "added"
	Score  float64
	Before string // picture address, empty for an added screen
	After  string
}

// errArgosRefused is an answer of 401, 403 or 404: a wrong token or project.
var errArgosRefused = errors.New("Argos refused the token or does not know this project")

type argosClient struct {
	project argosProject
	token   string
	http    *http.Client
}

func (c *argosClient) build(ctx context.Context, number int) (argosBuild, error)

// diffs reads every changed and added screen, across all pages.
func (c *argosClient) diffs(ctx context.Context, number int) ([]argosDiff, error)

// picture downloads one picture into dir and returns its path. It never sends
// the token, takes PNG, JPEG or WebP of at most 10 MiB, and names the file by
// the SHA-256 of its bytes.
func (c *argosClient) picture(ctx context.Context, address, dir string) (path, sha string, err error)
```

### `web/bridge/factory_picture_review.go` (new)

```go
const (
	factoryPictureCheckKind   = "marshal"
	factoryPictureCheckName   = "Picture review"
	factoryPictureReviewMax   = 60
	factoryPictureReviewLooks = 4 // model calls at once, for the whole daemon
	factoryPictureReviewTime  = 15 * time.Minute
	factoryPictureSendBacks   = 2 // times an item goes back for pictures
)

// factoryPictureFault is one confirmed fault. Pictures holds the SHA-256 of
// each picture it is about.
type factoryPictureFault struct {
	Stories  []string `json:"stories"`
	Problem  string   `json:"problem"`
	Before   string   `json:"before,omitempty"` // address
	After    string   `json:"after"`            // address
	Pictures []string `json:"pictures"`
}

// factoryPictureRun is the review of one build. State is "running", "passed",
// "failed" or "neutral".
type factoryPictureRun struct {
	Build      int                   `json:"build"`
	HeadSHA    string                `json:"headSha"`
	State      string                `json:"state"`
	StartedAt  time.Time             `json:"startedAt"`
	FinishedAt *time.Time            `json:"finishedAt,omitempty"`
	Looked     int                   `json:"looked"`
	Changed    int                   `json:"changed"`
	Reason     string                `json:"reason,omitempty"`   // why it is neutral
	Faults     []factoryPictureFault `json:"faults,omitempty"`   // sent back by this run
	Leftover   []factoryPictureFault `json:"leftover,omitempty"` // for the person only (spec P8)
}

// factoryPictureRecord is one item's file, <store dir>/picture-reviews/<item id>.json.
type factoryPictureRecord struct {
	Runs []factoryPictureRun `json:"runs"`
	// Looks remembers each answer by the hash of the model, the prompt version
	// and both pictures, so a restart or a new build does not ask twice.
	Looks map[string]factoryPictureLook `json:"looks,omitempty"`
}
type factoryPictureLook struct {
	Fault   bool   `json:"fault"`
	Problem string `json:"problem,omitempty"`
}

// factoryPictureReviews runs reviews and answers with their check.
type factoryPictureReviews struct { /* record directory, limits, clock, and the seams below */ }

// The seams, set to the real ones by newFactoryPictureReviews:
//   settings func(root string) (*PictureReview, bool)
//   token    func(ctx context.Context, ref string) (string, error)
//   look     func(ctx context.Context, r factoryLookRequest) (factoryLookAnswer, error)

// check answers the picture review's check for the item's head, starting the
// review in the background when it is due. It answers false when there is
// nothing to say: the setting is off, no check of ci names a build of the
// project, that check has passed, or the build is not finished or is for
// another head. It never waits for the review.
func (p *factoryPictureReviews) check(ctx context.Context, item FactoryItem, ci FactoryCI) (FactoryCheck, bool)

// factoryPictureCheck reports whether key is the picture review's.
func factoryPictureCheck(key FactoryCheckKey) bool

// factorySameStories finds stories whose pictures differed before and are one
// picture now, among screens of the same size (spec P6).
func factorySameStories(seen []factorySeenPicture) []factoryPictureFault
type factorySeenPicture struct{ Diff argosDiff; BeforeSHA, AfterSHA string; Width, Height int }
```

`factoryLookRequest` and `factoryLookAnswer` are the bridge's own copies of `Request` and `Answer`, with the same JSON.

## Task 1 — The setting

**Goal.** A project's settings hold and check the picture review.

**Files.** `web/bridge/contract/projectsettings.go`, `web/bridge/contract/fixture_test.go`, `web/bridge/projects.go`,
`web/bridge/argos.go` (new, `parseArgosProject` only), `web/bridge/argos_test.go` (new), the existing project settings test in
`web/bridge`, `app/lib/src/client/contract.g.dart` (generated).

**Steps.**
1. Add the type and the field. Register `PictureReview` beside `ProjectSettings` in `fixture_test.go`. If the settings types have
   rows in `factory_tags_test.go`, extend them. Regenerate the Dart contract with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. Write `argosProject` and `parseArgosProject`.
3. In `validateProjectSettings`, trim the three strings. When `Enabled`, require an address `parseArgosProject` accepts, a
   `tokenRef` that starts with `vault:` and is not a reserved path, and a model with a provider and a name. When it is off, keep
   what is written so turning it on again is one tap, and refuse only an address that is set and cannot be read.

**Tests.** `TestParseArgosProject`: a table with the hosted and a self-hosted address, a trailing slash, `http`, a build's address,
one segment, and one with a user. `TestPictureReviewSettings`: enabled with each part missing is refused by name, a complete one is
stored, off with empty strings is stored, and settings without the member keep their bytes.

**Verify.** `go test ./web/bridge/contract/... ./web/bridge -run 'TestDartContract|TestContract|TestParseArgos|TestPictureReviewSettings|TestProjectSettings'` passes.

**Commit.** `factory-picture-review: task 1 — the setting` with `Plan-step: 1`.

## Task 2 — `marshal look`

**Goal.** One command asks one model about one picture.

**Files.** `internal/picturelook/look.go`, `internal/picturelook/look_test.go`, `cmd/marshal/look.go`, `cmd/marshal/look_test.go`,
`cmd/marshal/main.go`, `AGENTS.md`.

**Steps.**
1. In `Look`, resolve the model as `synthesizeRouteAllowed` and `resolveSynthesizeRoute` do in `internal/acp/synthesize.go`, but
   with no fallback: a model whose provider is not configured is an error, and `ErrRemoteProviderBlocked` is returned as it is
   (spec P12). Build the provider with `provider.NewFromConfigWithAuth` and a fresh session id.
2. Send one user message with the text and the pictures, `Before` first, through an `ImageSource` that holds the bytes. Send a
   picture as it is: shrinking a tall page makes its text unreadable, and then everything looks like a fault. Refuse a file over
   10 MiB. Leave `Thinking` empty.
3. Read the first JSON object in the answer with `internal/jsonextract`. A first look answers `verdict` and `problem`, a second look
   `confirmed` and `why`. For a confirmed fault, `Problem` is the report. Anything else is an error.
4. Use these prompts word for word. They are the ones that were tried.

   First look:

   ```
   You check screenshots of a web app for clear visual defects a careful person would send back: text spilling out of its container or cut off, elements overlapping, controls cut off by the screen edge, unreadable contrast, broken images. Do not report design taste, empty space, placeholder text, error states shown on purpose, or a component shown on its own. Full-page pictures may be tall. If nothing is clearly broken, say pass.
   Answer with JSON only: {"verdict":"pass"|"fail","problem":"one sentence, naming the element"}
   ```

   Second look with a picture from before (`%s` is the report as a JSON string):

   ```
   A reviewer looked at a screenshot of a web app after a change and reported this: %s
   The first picture is the same screen before the change. The second is after it. Decide whether the report is a real, visible defect in the second picture that is not in the first. Text shortened with an ellipsis on purpose, and anything that looks the same in both pictures, is not one.
   Answer with JSON only: {"confirmed":true|false,"why":"one sentence"}
   ```

   Second look without one:

   ```
   A reviewer looked at this screenshot of a web app and reported this: %s
   Decide whether that is a real, visible defect a careful person would send back. Text shortened with an ellipsis on purpose, and controls that are close to an edge but whole, are not.
   Answer with JSON only: {"confirmed":true|false,"why":"one sentence"}
   ```
5. Dispatch `look` in `run()` beside `transcript`, through a `lookRunner` variable. It loads the user's configuration only, never a
   project's, so the folder it runs in cannot choose the model or the provider. Name the command and the package in `AGENTS.md`.

**Tests.** Against an `httptest` provider: `TestLookFirst` (pass and fail), `TestLookSecond` (with and without a before, and the order
of the pictures), `TestLookReadsAnswerInsideProse`, `TestLookRefusesUnreadableAnswer`, `TestLookRefusesRemoteWhenBlocked`,
`TestLookUnknownProvider`, `TestLookRefusesBigPicture`. In `cmd/marshal`: `TestLookCommand` passes JSON through, and
`TestLookIgnoresProjectConfig`.

**Verify.** `go test ./internal/picturelook ./cmd/marshal -run 'TestLook|TestRun'` and `go vet ./internal/picturelook ./cmd/marshal` pass.

**Commit.** `factory-picture-review: task 2 — marshal look` with `Plan-step: 2`.

## Task 3 — Read a build from Argos

**Goal.** The bridge reads a finished build's changed and added screens.

**Files.** `web/bridge/argos.go`, `web/bridge/argos_test.go`.

**Steps.**
1. Write the rest of the contract. Paths under the API are `/projects/<owner>/<project>/builds/<n>` and the same with `/diffs`,
   with `page` and `perPage=100` and `Authorization: Bearer <token>`. Escape both path segments.
2. Read `head.sha`, `base.sha` and `status` of a build, where `base` may be null. Of a diff, read `name`, `status`, `score`,
   `base.url`, `head.url` and `head.metadata.story.id`. Keep only `changed` and `added` with a `head.url`.
3. Stop after 50 pages. Limit an answer to 8 MiB and a request to 30 seconds. Do not follow a redirect to another host with the
   token. A picture's address must be `https`; accept `http` only for a loopback address, which the tests use.
4. Never put the token in an error.

**Tests.** With an `httptest` server: `TestArgosBuild` (finished, in progress, no base), `TestArgosDiffsReadsEveryPage`,
`TestArgosDiffsKeepsChangedAndAdded`, `TestArgosStoryFromName` (`home--day mode-[hd].png` is `home--day`), `TestArgosRefusedToken`,
`TestArgosPictureSendsNoToken`, `TestArgosPictureLimits`, `TestArgosBuildNumberFromCheckLink` (right project, another project, another
site, no number).

**Verify.** `go test ./web/bridge -run 'TestArgos|TestParseArgos|TestWebIsStdlibOnly'` passes.

**Commit.** `factory-picture-review: task 3 — read a build` with `Plan-step: 3`.

## Task 4 — Look at a build

**Goal.** A review runs in the background, survives a restart, and ends with a result.

**Files.** `web/bridge/factory_picture_review.go`, `web/bridge/factory_picture_review_test.go`.

**Steps.**
1. In `check`, find the first check of `ci`, by name, whose link `buildNumber` reads. Answer false when its conclusion is `success`:
   the person approved, or nothing changed (spec P10). Read the record. A run for this head and build that is not `running` answers
   its check without a request to Argos. Otherwise, when no review of this item is running in this process, start one goroutine and
   answer a running check. It is in the same pass, so the item never shows as waiting for the person first.
2. The review reads the build. While it is not finished, or is for another head, it ends without saving a run, and `check` answers
   false until a later pass finds it ready. Hold a build that is not ready for 60 seconds before asking Argos again. With no
   `BaseSHA`, end neutral with "this build has no reference build to compare with" (spec P3). When it is `broken`, end neutral with
   "Argos did not finish this build".
3. Sort the screens by score, highest first, then by name; added ones have no score and come last. Take 60. Download each pair into
   a temporary directory that is removed at the end. Look once at each different picture, through a semaphore of 4 shared by all
   items. When a first look reports a fault, take a second look, with the before picture when there is one.
4. Add `factorySameStories` over the downloaded screens. Two stories count when their `AfterSHA` is equal, their `BeforeSHA`s are set
   and differ, and the sizes are equal. One fault names all stories of a group.
5. Split the confirmed faults (spec P8). A fault is left over when every one of its pictures was in the `Faults` of an earlier run of
   this item, or when two earlier runs already have `Faults`. The rest are `Faults`. The state is `failed` with any `Faults`, else
   `passed`.
6. A look that fails is tried twice more, a second apart. If it still fails, skip that picture. End neutral when more than half were
   skipped, on `errArgosRefused`, on a missing token, or after 15 minutes. `Reason` is one plain sentence with no address or token.
7. Save the record when a run starts, after each look and when it ends, by writing a temporary file and renaming it. A run found
   `running` at the start of a new process starts again and uses the saved `Looks`. Remove the record of an item the store no longer
   lists, where the store sweeps pictures.
8. The default `look` runs `<marshalBin> look` with the request on standard input, as `readStoredTranscript` runs `transcript`: the
   temporary directory as its folder, a 4 minute limit, and at most 64 KiB read.
9. Build the check: the key, `SHA` the head, the build's page as `URL`, `ID` `picture-review-<build>`, and status `in_progress`, or
   `completed` with `success`, `failure` or `neutral`. `ObservedAt` and `CompletedAt` come from the run, so an unchanged answer is
   the same bytes on every pass. While it runs, `LogTail` stays "looking at the changed screens". Finished, it is at most 3 KiB:

   ```
   Picture review looked at 48 of 48 changed screens and found 2 clear faults.
   1. Story pages-invite--email: the text of the "Save this contact" button is cut off at the right edge.
      after: <address>  before: <address>
   2. Stories home--morning, home--evening and 5 more now render the same picture. Each showed something different before.
      after: <address>
   Open the pictures, find the cause and fix it in the app, or in the story's own sample data when only the story is wrong. Do not delete, skip or loosen a story. If a report is wrong, change nothing for it and say so in your report.
   ```

   Name at most 2 stories and count the rest. Put each problem on one line with control characters removed. When faults are left
   over, end with "Left for the person:" and the same list.

**Tests.** With fake seams and a fixed clock: `TestPictureReviewOff`, `TestPictureReviewRunsThenPasses`,
`TestPictureReviewSecondLookDropsAFalseReport`, `TestPictureReviewFailsWithTheStoryAndFault`, `TestPictureReviewSkipsAnApprovedBuild`,
`TestPictureReviewSkipsABuildWithNoReference`, `TestPictureReviewSkipsABrokenBuild`, `TestPictureReviewWaitsForTheBuild`, `TestPictureReviewOtherHead`,
`TestSamePictureIsSentBackOnce`, `TestThirdSendBackIsLeftForThePerson`, `TestPictureReviewSixtyMostChanged`,
`TestPictureReviewNeutralWhenTokenRefused` (and the text has no token), `TestPictureReviewNeutralAfterItsTime`,
`TestPictureReviewResumesAfterARestart` (no picture is looked at twice), `TestSameStories` (same before is not a fault, different sizes
are not), `TestPictureReviewCheckIsStable` (two passes give equal bytes).

**Verify.** `go test ./web/bridge -run 'TestPictureReview|TestSame|TestThirdSendBack'` passes, and passes with `-race`.

**Commit.** `factory-picture-review: task 4 — look at a build` with `Plan-step: 4`.

## Task 5 — The item acts on it

**Goal.** The check joins the item's evidence, and a fault opens an ordinary repair.

**Files.** `web/bridge/factory_effects.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_picture_review_item_test.go` (new).

**Steps.**
1. Give `factoryEffects` a `pictures *factoryPictureReviews` field. Set it where `NewFactoryController` calls `setPictureStore`, because
   that is where the store's directory is known. Nil means no review, so adapters built as literals in tests do not change.
2. In `Observe`, right after `o.CI = &ci`, append the check `pictures.check` answers. It must come before the `TargetFailed` block, and
   that block must skip `factoryPictureCheck` keys: the target branch has no such check to read.
3. In `factoryRoundConfirmFailedCI`, when any failed check is the picture review's, clear the target wait as the empty case does and
   answer `false, ""`. A picture review is not a forge's run. Its `RunBase` is empty, which would otherwise ask for a fresh run and
   push a merge for nothing.
4. In the `rerun` effect, skip the key for the same reason.
5. Do not add it to `ObserveFactoryCI`. Readiness and merging read the forge, and must not wait for a review.

**Tests.** With `newWaitingFixture`, `statusItem`, `reviewParked` and `ciObservation`, and the awaited check of the need below:
- `TestPictureFaultOpensARepair`: the next step sends the implementer back with cause `ci`, and the prompt has the story and the fault.
- `TestPictureFaultAsksForNoFreshRun`: with a forge that can re-run and refresh, no `rerun` or `freshrun` is derived.
- `TestRunningPictureReviewComesBeforeThePerson`: the item waits on `checks`, not on `person`.
- `TestPassedPictureReviewWaitsForThePerson`: with the awaited Argos check, it waits on `person` and no round is spent.
- `TestNeutralPictureReviewDoesNotBlock`: the item goes on.
- `TestObserveAddsThePictureCheck` and `TestObserveWithoutPictureReview` (the evidence is unchanged).

**Verify.** `go test ./web/bridge -run 'TestPicture|TestRunningPicture|TestPassedPicture|TestNeutralPicture|TestObserve|TestFactory'` passes.

**Commit.** `factory-picture-review: task 5 — the item acts on it` with `Plan-step: 5`.

## Task 6 — Turn it on in the Studio

**Goal.** A person sets it up from the project's defaults.

**Files.** `app/lib/src/model/project_model.dart`, `app/lib/src/ui/project/defaults_tab.dart`,
`app/lib/src/ui/project/picture_review_sheet.dart` (new), `app/test/model/project_model_test.dart`,
`app/test/ui/project/picture_review_sheet_test.dart` (new), `app/test/support/screens.dart`.

**Steps.**
1. Carry the four fields on `ProjectDraft`, beside `ocrMode` and `ocrProfile`, with a `ProjectField.pictureReview`. Write
   `pictureReview` only when something is set, and keep members this build does not know, as `ocr` does.
2. Add a `Picture review` row to `DefaultsTab` after `Open Code Review`. Its value is `Off`, or the model's name. Beneath, off reads
   "Look for clear faults in the screens Argos took", and on reads "Reads <owner/project> on <site>".
3. The sheet has an on/off switch, a field for the Argos project's address, a field for the token, and the model chosen with the
   picker the `Default model` row uses. Under them: "Sends each changed screen to this model. It never approves anything in Argos."
4. The token field never shows a stored token. It reads "Stored" with *Replace* when there is a `tokenRef`. *Done* sends a typed token
   through the client's `putSecret` to `vault:argos/<owner>-<project>`, in lower case with anything but letters, digits and dashes
   made a dash, and only then puts the reference in the draft. If it cannot be stored, the sheet stays open and says why. The token is
   never in the draft, a log or an error.
5. *Done* is disabled while it is on and a part is missing, with a line that says which. Register `ScreenCase`s for the sheet: off, on
   with a stored token, and a token that could not be stored.

**Tests.** `project_model_test.dart`: the settings go out and come back, unknown members are kept, and off with nothing set writes no
member. `picture_review_sheet_test.dart`: `a stored token is never shown`, `the token is stored before the settings name it`,
`a token that cannot be stored keeps the sheet open`, `Done waits for every part`, `it fits a 390 px phone`.

**Verify.** From `app/`: `flutter analyze` is clean, and `flutter test test/model/project_model_test.dart test/ui/project
test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart test/overflow_test.dart test/contrast_test.dart
test/words_test.dart test/boundary_test.dart` passes.

**Commit.** `factory-picture-review: task 6 — turn it on in the Studio` with `Plan-step: 6`.

## Final verification

From the root: `gofmt -l cmd internal web` prints nothing, `go vet ./...` is clean, and `go test ./web/... ./cmd/...
./internal/picturelook/...` passes. From `app/`: `dart format --output=none --set-exit-if-changed lib test`, `flutter analyze` and
`flutter test` pass.

**Integration note.** `contract.g.dart` is generated: if `main` changed it meanwhile, take `main`'s and regenerate. Until a project
turns this on, no evidence, record or prompt changes. A `marshal` older than the daemon answers `look` with "unknown argument", which
ends the review neutral and says to restart the daemon.
