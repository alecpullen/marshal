# Pull request cards that are short and true

**Goal:** a pull request card shows real sizes or none, links to its work item, holds all its buttons, and takes three lines.

**Spec:** `docs/studio-pull-cards/feature-spec.md` (PC1–PC6)

**Factory key:** `studio-pull-cards`

**Needs:** none

**Base commit:** `3025179f255fb6ce59c35a7f0ba1f20fa61c8917`

**Non-goals:** merging from *Pull requests*; the groups and their order; any new route.

**Assumptions, verified at the base:**

- `contract.PullRecord` has `Additions` and `Deletions`. Nothing in `web/bridge` sets either.
- `syncFactoryPull` (`web/bridge/pulls_observe.go`) builds a factory record from the item and never calls the forge. `FactoryController.LastObservation(id)` holds the newest `GetFactoryPR` answer, and `Fleet.factory` is a `*FactoryController`.
- `observePull` lists open pull requests once per pass. A forge's list answer carries no sizes; its single read (`GetPR`, `GetFactoryPR`) does, as `additions` and `deletions`, on GitHub, Gitea and Forgejo.
- `factory_completion_links.go` compares two `FactoryPR`s field by field. The new fields are not added to that comparison: a size is not identity.
- `PullsStore.threadOf` finds a thread by the record's agent ID. A factory record has none, so `PullView.thread` is null, and `_openThread` in `shell.dart` gives its card no link and no *Review*.
- `PullView.host` is filled for every view the model builds, and `Place.work(host:, id:)` opens a work item.

`web/` is standard library only. Commit each task with the subject `studio-pull-cards: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```go
// web/bridge/contract/factory.go, at the end of FactoryPR
// Additions and Deletions are the pull request's size in lines, as a single
// read of it reported them. A list answer carries neither. Both zero means not
// known.
Additions int `json:"additions,omitempty"`
Deletions int `json:"deletions,omitempty"`

// web/bridge/forge.go, at the end of PRInfo
// Additions and Deletions are the size in lines. Only GetPR fills them; both
// zero means not known.
Additions, Deletions int

// web/bridge/pulls_observe.go
// sizedPull returns next with its size filled from the forge when the head
// moved or no size is held. A failed read leaves the size unknown and is not an
// error: the size is a detail, and the pass's other evidence stands.
func (f *Fleet) sizedPull(ctx context.Context, rp *pullRepoPass, repo Repo, prev, next contract.PullRecord) contract.PullRecord
```

```dart
// app/lib/src/model/pulls_model.dart, on PullView
/// The work item that opened this pull request, or null for any other origin.
String? get itemID;

/// Whether the forge said how large it is. Both counts zero is not known.
bool get sized;

// app/lib/src/ui/kit/pr_card.dart, on PullRequestFacts
/// Null when the card does not name its branch: a factory item's (PC3).
final String? branch;
/// The whole path, for the tooltip on the facts: "repo · branch → base".
final String path;
/// Null when not known: the card then draws no size.
final int? adds;
final int? dels;

// app/lib/src/ui/kit/pr_card.dart, on PrActions
/// Talk to Marshal about it. Null draws no button.
final VoidCallback? discuss;
```

`PullRequestFacts.repo` now holds the project's name. `branch`, `adds` and `dels` stay required named arguments and may be null. `path` is required.

## Task 1: The bridge reads the size

**Goal:** PC1's data.

**Files:** `web/bridge/contract/factory.go`, `web/bridge/contract/factory_tags_test.go`, `app/lib/src/client/contract.g.dart`, `web/bridge/forge.go`, `web/bridge/forge_github.go`, `web/bridge/forge_github_factory.go`, `web/bridge/forge_gitea.go`, `web/bridge/forge_gitea_factory.go`, `web/bridge/pulls_observe.go`, `web/bridge/pulls_test.go`, `web/bridge/forge_github_factory_test.go`, `web/bridge/forge_gitea_factory_test.go`

**Steps:**

1. Add the two fields to `FactoryPR`, and to its row in `factory_tags_test.go`. Regenerate the Dart module with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. Add `additions` and `deletions` to `factoryGitHubPR`, `githubPR` and `giteaPR`. Their `factory()`, `info()` and `giteaFactoryPR` copy them. Add both to `PRInfo`.
3. In `syncFactoryPull`, when `f.factory.LastObservation(item.ID)` holds a pull request with this record's number and `next.HeadSHA`, copy its two counts. When the head moved and no such observation exists yet, set both to 0. Otherwise keep what the record has.
4. Add `sizedPull`, and call it in `observePull` just before `next.ObservedAt = now`. It calls `GetPR` only when `prev.HeadSHA != next.HeadSHA` or both of `prev`'s counts are 0.

**Tests:**

- `TestGitHubFactoryPRCarriesItsSize` and `TestGiteaFactoryPRCarriesItsSize`: a single read with `additions: 12, deletions: 3` gives those counts.
- `TestFactoryPullTakesItsSizeFromTheObservation`: the record gets the observed counts without a forge call.
- `TestFactoryPullDropsAnOldHeadsSize`: a moved head with no observation gives 0 and 0.
- `TestAgentPullReadsItsSizeOncePerHead`: two passes on one head make one `GetPR` call, and a new head makes a second.
- `TestAgentPullKeepsItsChecksWhenTheSizeFails`: a failing `GetPR` leaves the checks as read.

**Verify:** `go test ./web/bridge/contract/... && go test ./web/bridge -run 'Pull|GitHub|Gitea|Forgejo'`

## Task 2: The card

**Goal:** PC1, PC2, PC3, PC5 and PC6 in the kit.

**Files:** `app/lib/src/ui/kit/pr_card.dart`, `app/lib/src/ui/pulls/pull_facts.dart`, `app/lib/src/model/pulls_model.dart`, `app/lib/src/ui/gallery/gallery.dart`, `app/test/kit/pr_card_test.dart`, `app/test/model/pulls_model_test.dart`, the gallery's `PrCard` pictures, `docs/studio-flutter/design-system.md`

**Steps:**

1. Replace `_branch` and `_checks` with one `Wrap` under the title, spacing `Space.s12` across and `Space.s4` down. In order: the facts text, the check strip with its summary, the review words, the size.
   - The facts text is `repo`, or `repo · branch → base` when `branch` is given, in `small` and `muted`, cut to one line, with `path` in a `Tip`.
   - The review words are `· ${pull.reviews}`, and only when `reviews` is not blank.
   - The size is "+A −D" in today's two styles, and only when both counts are given.
2. A failing or unavailable summary keeps its colour and may take a line of its own.
3. In `_foot`, draw `Btn('Discuss with Marshal', icon: Glyphs.text_bubble)` after *Open on forge* when `actions.discuss` is given. In `_fixing`, draw it after *Stop*.
4. When `sourceTitle` equals the pull request's title, the source link shows `sourceKind.word` instead of repeating the title.
5. `itemID` is the record's `factoryItem` when it is not blank and `fromFactoryItem` is true. `sized` is true when either count is above 0. `sourceTitle` answers the record's title for a factory pull request with no thread, never its ID.
6. `pullFactsOf` fills `repo` with the project root's last path segment, or the repo ID when the root is blank. It leaves `branch` null for a factory pull request, and both counts null when `sized` is false.
7. Update the six gallery cards: one factory card without a branch, one with no size, one with *Discuss with Marshal*. Regenerate that section's pictures on Linux.
8. In `design-system.md`, extend the `PrCard` row: three lines on a wide window, what is left out when it is not known, and that every button is inside.

**Tests**, in `pr_card_test.dart`:

- `a size that is not known is not drawn`: no "+0" and no "−0".
- `no review words, no dot`.
- `a card with no branch names its project, and the whole path in a tooltip`.
- `discuss is inside the card, after the forge`, in the in-progress and fixing states.
- `a source with the same title is named by its kind`.

In `pulls_model_test.dart`: `a factory pull request never shows its item's ID`, and `both counts zero is not sized`.

**Verify:** run `app/test/kit/pr_card_test.dart`, `app/test/model/pulls_model_test.dart`, `app/test/gallery_test.dart` and `app/test/design_rules_test.dart`.

## Task 3: The page

**Goal:** PC4 and PC5 on *Pull requests*.

**Files:** `app/lib/src/ui/pulls/pulls_place.dart`, `app/lib/src/ui/pulls/fix_control.dart`, `app/lib/src/ui/factory/pulls_tab.dart`, `app/lib/src/ui/shell/shell.dart`, `app/test/ui/pulls/pulls_place_test.dart`, new `app/test/ui/shell/pull_opens_item_test.dart`

**Steps:**

1. `_DiscussAction` becomes a builder around the card: it asks `canDiscuss` as it does now, and hands the card its actions with `discuss` set once the answer is yes. Nothing is drawn under the card.
2. `pullCardActions` gains an optional `discuss` and passes it on. `PullsTab._actionsFor`, in `app/lib/src/ui/factory/pulls_tab.dart`, copies it with the others.
3. In `shell.dart`, `_openThread` answers `Place.work(host: pull.host, id: pull.itemID!)` when the thread is null, `itemID` is given and `host` is not blank.

**Tests:**

- In `pulls_place_test.dart`, change `discuss with marshal is offered only for a readable source` to find the button inside the `PrCard`.
- In `pull_opens_item_test.dart`: `a factory card's link opens its work item`, and `Review on a ready factory card opens its work item`.

**Verify:** run `app/test/ui/pulls`, `app/test/ui/factory/item_needs_test.dart` and `app/test/ui/shell/pull_opens_item_test.dart`.

## Final verification

- `go vet ./... && gofmt -l web` prints nothing.
- `go test ./web/...`
- Run the whole of `app/test`, without the browser tests.

## Integration note

`PrCard` is also drawn in the item's *Changes* tab and above a failing agent's transcript. Both get the same card and need no change of their own, except the copied action in `PullsTab`.
