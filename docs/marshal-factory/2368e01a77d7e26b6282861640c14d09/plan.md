# Pictures go in with a plan and come back with the work: implementation plan

**Goal.** An approved mockup reaches both workers as a picture, and each round leaves before and after
pictures on the work item.

**Spec.** `docs/factory-screen-pictures/feature-spec.md` (P1 to P6).

**Base commit.** `b17ef1fc4` on `main`, with the item "The factory looks at the screens it builds",
which this one needs: it adds `scripts/ui-shots.sh --review` and `factoryImplementerVisualPrompt`.

**Non-goals.** No picture comparison, no remote worker hosts, nothing in the pull request.

**Assumptions.**

- The seed's edits carry bytes (`factorySeedEdit.Content`), so a binary file goes through the same
  writer, refusals and check after the commit as a text input.
- `.marshal/ui-shots/` is ignored by git, so captured pictures never dirty a checkout.

## Contracts

In `web/bridge/contract/factory.go`:

```go
// FactoryPicture is one picture an approved plan is built from (pictures P1).
type FactoryPicture struct {
	// Name is its file name: letters, digits, dots and dashes, ending in
	// .png, .jpg or .jpeg, and unique within the draft.
	Name string `json:"name"`
	// About is one line saying what it shows.
	About  string `json:"about,omitempty"`
	SHA256 string `json:"sha256"`
	Bytes  int    `json:"bytes"`
}

// FactoryPictureUpload is a picture as a client sends it with a draft.
type FactoryPictureUpload struct {
	Name  string `json:"name"`
	About string `json:"about,omitempty"`
	// Data is the file, in base64.
	Data []byte `json:"data"`
}

// FactoryShot is one rendered screen a round left behind (P3, P4).
type FactoryShot struct {
	// Screen, Case, Width and Theme say what was rendered: "work item",
	// "ready", 390, "dark".
	Screen string `json:"screen"`
	Case   string `json:"case"`
	Width  int    `json:"width"`
	Theme  string `json:"theme"`
	// Before and After are the pictures' digests, "" where there is none.
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// FactoryPictures is GET /api/factory/items/{id}/pictures.
type FactoryPictures struct {
	Approved []FactoryPicture `json:"approved"`
	Shots    []FactoryShot    `json:"shots"`
	// Round is the round Shots came from, 0 when there are none.
	Round int `json:"round,omitempty"`
}
```

`FactoryCreate` gains `PictureUploads []FactoryPictureUpload` (`pictureUploads,omitempty`), a request
option cleared before a draft is stored, as `PlanSource` is, and `Pictures []FactoryPicture`
(`pictures,omitempty`), which is what is stored. `FactoryApproval` gains `Pictures` too, copied from
the draft. `factoryApprovalHash` covers the pictures only when there are any, so every existing hash
stays what it is.

In `web/bridge/factory_pictures.go` (new):

```go
// factoryPictureStore keeps pictures by digest under the factory's state
// directory. The journal holds their descriptions and never their bytes.
type factoryPictureStore struct{ dir string }

// put checks that data is a PNG or a JPEG within the size limit, by its
// content and not its name, and stores it. Storing it again changes nothing.
func (s *factoryPictureStore) put(data []byte) (sha string, err error)
func (s *factoryPictureStore) open(sha string) (io.ReadCloser, string, error)

// factoryCollectShots reads .marshal/ui-shots/round.json and the pictures it
// names from a finished worker's checkout. It refuses a path outside that
// directory and a symbolic link, and stops at the limits. No manifest is no
// pictures, and an error is logged and never fails the round (P6).
func factoryCollectShots(checkout string, store *factoryPictureStore) ([]FactoryShot, error)
```

`GET /api/factory/items/{id}/pictures/{sha}` answers the bytes, only for a digest that item names, with
the sniffed type, `nosniff`, and a year's private caching.

`scripts/ui-shots.sh --compare BASE NAME…` renders the named screens as `--review` does on the working
tree and, from a temporary worktree it always removes, on `BASE`. It writes
`.marshal/ui-shots/round.json`: a list of objects with the fields of `FactoryShot`, holding file paths
relative to `.marshal/ui-shots` in place of the digests. A screen `BASE` does not have gets no before.

## Task 1 — A draft carries pictures

**Goal.** P1 and P2.

**Files.** `web/bridge/contract/factory.go`, `web/bridge/factory_pictures.go` (new),
`web/bridge/factory_pictures_test.go` (new), `web/bridge/factory_http.go`,
`web/bridge/factory_git.go`, `web/bridge/factory_prompts.go`, `web/bridge/mcp_factory_tools.go`,
`app/lib/src/client/contract.g.dart` (generated).

**Steps.**

1. Add the types and the store. Regenerate the Dart contract with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. Store uploads in the paths that create and update a draft, over HTTP and from the MCP tools
   (`pictureUploads` beside `plan` in the draft's schema). Leaving the field out of an update keeps the
   draft's pictures; an empty list removes them. Raise the request body's limit on those routes only by
   what six pictures in base64 need.
3. In `factorySeedInputs`, append an edit for each approved picture at
   `factorySeedFilePath(itemID, "pictures/"+name)`.
4. In the prompt, for both roles, list each picture's path and description under "Approved pictures".
   Tell the implementer to build what they show, and the reviewer to open them and compare. The wording
   is fixed; only the list varies.

**Tests.**

- `TestADraftKeepsItsPictures`, `TestAnUpdateWithoutPicturesKeepsThem`
- `TestAPictureThatIsNotOneIsRefused`: text named `.png`, one over the limit, a seventh, a repeated name,
  and a name with a slash.
- `TestApprovalHashWithoutPicturesIsUnchanged`, `TestAChangedPictureChangesTheApproval`
- `TestTheSeedCommitsThePictures`
- `TestBothPromptsListThePictures`
- `TestTheJournalHoldsNoPictureBytes`

**Verify.** `go test ./web/bridge/ -run 'Picture|Seed|Approval|Prompt'` and
`go test ./web/bridge/contract/...`

**Commit.** `Factory pictures: Task 1 — a draft carries pictures`

## Task 2 — A round leaves before and after

**Goal.** P3, P4 and P6.

**Files.** `scripts/ui-shots.sh`, `app/test/ui_shots_test.dart`, `web/bridge/factory_pictures.go`,
`web/bridge/factory_host.go`, `web/bridge/factory_http.go`, `web/bridge/factory_prompts.go`, their
tests, and `docs/studio-flutter/route-parity.md`.

**Steps.**

1. Add `--compare`. Remove the temporary worktree on every exit, interruption included.
2. In `factoryImplementerVisualPrompt`, ask for one last `--compare` against the round's base after the
   final commit.
3. In `factoryLocalHost.CollectTurn`, once an implementer's turn has completed, collect the shots and
   store them in a small record beside the pictures, keyed by item and round. Use the record, not the
   journal: they are evidence and not state.
4. Serve both routes. Delete pictures no draft, approval or record names when the item's other stored
   evidence is cleaned up.

**Tests.**

- `TestCollectShots`: a manifest, none, a broken one, a path outside the directory, a symbolic link, and
  one past each limit.
- `TestALaterRoundReplacesTheShots`
- `TestARoundWithoutPicturesStillCompletes`
- `TestAPictureIsServedOnlyForItsItem`

**Verify.** `go test ./web/bridge/ -run 'Shot|Picture|Collect'`, and run `--compare` once against `HEAD~1`
for one small screen.

**Commit.** `Factory pictures: Task 2 — a round leaves before and after`

## Task 3 — The work item shows them

**Goal.** P5.

**Files.** `app/lib/src/client/bridge_client.dart`, `app/lib/src/model/item_pictures_model.dart` (new),
`app/lib/src/ui/kit/picture_pair.dart` (new), `app/lib/src/ui/kit/kit.dart`,
`app/lib/src/ui/gallery/gallery.dart`, `app/lib/src/ui/factory/work_item_screen.dart`,
`docs/studio-flutter/design-system.md`, `app/test/support/screens.dart`, `app/test/client/client_calls.dart`,
the request fixture `web/bridge/testdata/studio_requests.json`, and tests beside each.

**Steps.**

1. Add `PicturePair` to the design system first (its §10): two captioned pictures, side by side from
   `Layout.narrow` up and stacked below. A press opens one full size in a `Sheet`. It has loading,
   missing and failed states, and a semantic label made of the screen, state, width and theme.
2. The model reads the route when Changes opens and again when the item's round changes.
3. In Changes, below the pull request's cards, add "Pictures": the approved ones, then the ready state at
   390 and 1440 for each screen in the current theme. *Show every state* opens the rest. A read that
   fails says so with *Try again*; an item with none, or an older daemon, draws nothing.

**Tests.**

- `draws the approved picture, then before and after`
- `a new screen has no before`
- `an item without pictures draws nothing`
- `a failed read offers another try`
- `shows every state when asked`
- `opens a picture full size`

**Verify.** `cd app && flutter analyze`, the new tests, and the screen's pictures.

**Commit.** `Factory pictures: Task 3 — the work item shows them`

## Final verification

- `go vet ./...`, `scripts/test.sh`, `go test ./web/...`
- `cd app && flutter analyze`, then the app's whole suite
- `git diff --check`

**Integration note.** The Overview item also changes `contract/factory.go`, `factory_prompts.go` and the
item page. Regenerate `contract.g.dart` after a merge rather than merging it by hand.
