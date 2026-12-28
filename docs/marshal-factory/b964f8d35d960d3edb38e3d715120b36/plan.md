# Model groups 3: the screens

**Goal:** a person sets up a model group, chooses who builds and reviews by default, and sees on every item which provider and model does the work.
**Spec:** `docs/model-groups/feature-spec.md`, G1 to G18
**Factory key:** `model-groups-3`
**Needs:** `model-groups-2`, and through it `model-groups-1`; `provider-daily-share-2`, which changes the same tab and adds `FactoryStore.repointItem`
**Base commit:** `76ac7bcc77de23d7c7f83c79cc591f427d44a67b`, with the needed items and the draft review page (`app/lib/src/ui/factory/crew_rows.dart`) on top
**Non-goals:** any change to the daemon; threads and conversations; the models of quick decisions and other small jobs; choosing a match for the person.

The attached pictures are the approved mockups. They show layout and words. The design system decides sizes and colours.

**Assumptions, verified at the base:**

- `InferenceSection` (`app/lib/src/ui/settings/inference_section.dart`) draws the *Order* tab over `OrderModel`. Its rules are `_Rule` rows in a `Box.flush`. The three lists stand side by side in `_tier`, each an `OrderList`.
- `OrderModel._save` takes a function from the settings held now to the changed fields, writes them with their ETag, and reads again after a conflict. `_pool` rebuilds a pool and drops any field it does not name.
- `OrderPools.of` finds the pools of a side in the projects' defaults only (`InferenceRouting.namedPools`).
- `FactoryDefaultsView.fields` holds a project's own `implementerPool`, `reviewerPool`, `implementerRouting` and `reviewerRouting`.
- `CrewRows` picks for a draft with `FactoryStore.setCrew`. An approved item takes a model or an agent through `repointItem`, and goes back to the default through `POST /api/factory/routes` with `implementerDefault` or `reviewerDefault` and its ID. An approved item cannot take another pool.
- `workItemTurnsOf` (`app/lib/src/model/work_item_model.dart`) words who builds and who reviews from the newest `poolRoute` and its reason. `WorkItemScreen` lists it as `item.turns`.

Read `docs/studio-flutter/design-system.md` before Task 2.

Commit each task with the subject `model-groups-3: task N — <title>` and the trailer `Plan-step: N`.

## Contracts

```dart
// app/lib/src/model/model_group_model.dart (new)

/// One provider's place in a group, as the page shows it.
@immutable
class GroupMember {
  const GroupMember({
    required this.model,
    required this.provider,
    this.left,
    this.unlimited = false,
    this.lanes = 0,
    this.busy = 0,
    this.next = false,
    this.movedTo = '',
    this.madeWith = '',
  });

  /// "<provider>/<model>".
  final String model;
  /// The provider as a person reads it.
  final String provider;
  /// How much of today's share is left, 0 to 1; null when nothing is reported.
  final double? left;
  final bool unlimited;
  /// Its full-speed lanes, 0 when it has no such limit.
  final int lanes;
  /// Turns running there now.
  final int busy;
  /// Whether the next piece of normal work goes here.
  final bool next;
  /// The build it serves now and the one the group was made with, when they
  /// differ (G3). Both "" otherwise.
  final String movedTo;
  final String madeWith;
}

/// Who does a role by default.
@immutable
class DefaultRole {
  const DefaultRole({this.pool = '', this.group = '', this.model = '', this.thinking = ''});
  /// The pool's name, "" when the host has no default for the role.
  final String pool;
  /// The group it draws from, "" when it names one exact model or a plain list.
  final String group;
  final String model;
  /// "" is each model's own default.
  final String thinking;
}

/// A match a person may add, in words (G2).
typedef MatchRow = ({
  String model, String provider, String why, bool likely, String build,
});

/// Why [match] may be the same model as [asked], in one line.
String matchWords(ModelMatch match, String asked);

/// [matches] as rows, best first. A provider the group already has is left out.
List<MatchRow> matchRows(ModelMatches matches, FactoryModelGroup group, ModelsConfig? models);

/// A pool's name when it draws from one group, or has one model: the group's or
/// the model's display name. Otherwise the pool's own name.
String poolWords(FactoryProviderPool pool);

// app/lib/src/model/order_model.dart

/// OrderModel gains:
  List<FactoryModelGroup> get groups;
  List<GroupMember> members(FactoryModelGroup group, InferenceModel usage);
  /// Writes [group] in place of the one called [was], "" for a new one. A new
  /// name is changed in every pool that names the group, in the same save.
  Future<void> saveGroup(FactoryModelGroup group, {String was = ''});
  /// Why [name] cannot be deleted, or null.
  String? deleteBlocked(String name);
  /// Deletes the group, and the pools that draw from it alone.
  Future<void> deleteGroup(String name);
  /// Takes the build the provider serves now as the group's own.
  Future<void> acceptBuild(String group, String model);
  DefaultRole defaultFor(OrderSide side);
  /// Makes [group], or one [model], do the role. One of the two is "".
  Future<void> setDefault(OrderSide side, {String group = '', String model = '', String thinking = ''});
  /// The projects whose own defaults decide, each with its words.
  List<({String root, String words})> get ownDefaults;
  /// [tier]'s order in words, one entry for each step.
  List<({String words, bool shared})> steps(String tier);
  Future<ModelMatches> matches(String model);

// app/lib/src/model/factory_store.dart

/// How many live items follow a default, and what a new one does to them.
typedef DefaultReach = ({int working, int waiting, int own});

/// FactoryStore gains:
  /// Counts [host]'s items for one role, over the projects not in [except].
  DefaultReach defaultReach(String host, RouteRole role, {Set<String> except = const {}});
  /// Gives a role of [ids] back to the default.
  Future<RouteChangeReport> followDefault(String host, RouteRole role, List<String> ids);

// app/lib/src/ui/kit/group_card.dart (new), exported by kit.dart

/// One model at several providers (design-system.md §5): its name, a row for
/// each provider with what is left there, a build that moved, and one switch.
class GroupCard extends StatelessWidget {
  const GroupCard({
    super.key,
    required this.name,
    required this.rows,
    required this.shared,
    this.onEdit,
    this.onShared,
    this.onKeep,
    this.onRemove,
  });
  final String name;
  final List<GroupCardRow> rows;
  final bool shared;
  final VoidCallback? onEdit;
  final ValueChanged<bool>? onShared;
  final void Function(int row)? onKeep;
  final void Function(int row)? onRemove;
}

@immutable
class GroupCardRow {
  const GroupCardRow({
    required this.provider, required this.model, required this.words,
    this.fraction, this.lanes = 0, this.busy = 0, this.note = '',
    this.next = false, this.warning = '',
  });
  final String provider;
  final String model;   // in mono
  final String words;   // "34% of today’s share left", "No usage limit"
  final double? fraction; // a bar, null for none
  final int lanes;      // drawn as short blocks, [busy] of them filled
  final int busy;
  final String note;    // "2 working", at the right
  final bool next;      // draws "Next turn" in place of [note]
  final String warning; // draws a line under the row with Keep it and Remove it
}

// app/lib/src/ui/settings/model_group_sheet.dart (new)
Future<void> showModelGroupSheet(BuildContext context, {required OrderModel order, FactoryModelGroup? group});

// app/lib/src/ui/settings/default_role_sheet.dart (new)
Future<void> showDefaultRoleSheet(BuildContext context, {
  required OrderModel order, required OrderSide side, required DefaultReach? reach,
});

// app/lib/src/ui/factory/item_model_sheet.dart (new)

/// Who builds or reviews one approved item.
Future<void> showItemModelSheet(BuildContext context, {
  required RouteRole role,
  required bool follows,
  required String defaultWords,
  required String current,
  required List<ModelChoice> models,
  required Future<void> Function() onDefault,
  required Future<void> Function(String model, String thinking) onModel,
});

// app/lib/src/model/work_item_model.dart

/// WorkItemTurn gains:
  final RouteRole role;
  /// Whether it follows the default (G6).
  final bool follows;
```

## Words

| Where | Text |
|---|---|
| Section and line | `Who does the work`: `Every project uses these unless it has its own. A change also moves approved items, from their next turn.` |
| A role | `Builds`, then `DeepSeek V4.1 Flash, low effort`. With no default: `Not set. Each project says who.` |
| A project of its own | its name, then `Has its own: <words>`, and `Open` |
| Section and line | `Model groups`: `One model, and every provider you can get it from.` |
| A provider's share | `34% of today’s share left`; unlimited: `No usage limit`; no figure: `Does not say what is left` |
| At the right | `2 working`; `1 of 2 lanes busy`, `Both lanes busy`; `Next turn` |
| Switch | `Share the work`: `On: the next turn goes where most of today’s share is left` or `Off: the first provider is used until it is full` |
| Build moved | `OpenCode Go now serves build 0105 here. This group was made with 1214.` with `Keep it`, `Remove it` |
| Order steps | `Openscale’s full-speed lanes`, `OpenCode Go and Ollama Cloud, shared`, `Openscale, slower` |
| Group sheet | `New group`, `Edit group`; `In this group`; `Used today`; `Likely the same model`; `Similar, but not the same`; `All models` |
| `build` | `Same build: the provider calls it DeepSeek V4.1 Flash 1214` |
| `name` | `Same name. The provider does not say which build it is` |
| `other` | `Another build, 1017` |
| `variant` | `The fast version`; with a build: `Build 1214, the fast version` |
| `near` | `A similar name` |
| Provider already there | `This provider already has a model in the group` |
| Default sheet | `Who builds by default`, `Who reviews by default`; `One exact model`: `No sharing between providers`; `What changes` |
| What changes | `11 items follow this default. 3 are working and change at their next turn, and 8 are waiting. 2 items have a model of their own and stay as they are.` |
| Item | `Building on OpenCode Go`; `DeepSeek V4.1 Flash on OpenCode Go, low effort`; `Project default. <reason>`; `Chosen for this item. A new default does not change it.`; `Project default. The provider is chosen when the review starts.` |

Names of models come from `modelDisplayName`, of providers from `inferenceProviderName`. One item and one lane take the singular.

## Task 1: The model

**Goal:** the page's facts, words and writes, with no widget.
**Files:** `app/lib/src/model/model_group_model.dart`, `app/lib/src/model/order_model.dart`, `app/lib/src/model/factory_store.dart`, `app/lib/src/model/crew_choices.dart`, `app/lib/src/model/work_item_model.dart`, and their tests under `app/test/model/`.

**Steps:**

1. `_pool` keeps a pool's `groups`. Without this the first move in a list turns a pool back into a plain one.
2. `OrderPools.of` counts `defaultImplementerPool` and `defaultReviewerPool` as named, after the projects' own.
3. `members` reads the pool choice of the normal tier for the group's models: `left`, `shared` and `next` come from its rows, lanes and running turns from `InferenceModel.providersOn`. The build a provider serves now is `DiscoveredModel.build`. A build moved only when both are known and differ.
4. `setDefault` never changes a pool that exists, because an item may have been given it. It takes the pool that has exactly the wanted group, or model, and effort, or adds one. A new pool is called `<group or provider/model>, <effort>` (`default effort` for ""), with ` 2` and so on when the name is taken. It copies `orders` from the side's present pool when every model they name is in the new one. The default field is set in the same save.
5. `deleteBlocked` answers `Builds use it by default`, `Reviews use it by default`, or `<project> uses it`, for a pool of the group that a default or a project names. Pools with another group beside it keep the pool and lose the group.
6. `steps` turns `effectiveOrder` into steps. For normal and low, an unlimited provider with full-speed lanes is one step in its place and one more, `slower`, at the end, unless work waits for a full-speed lane. Neighbouring metered providers of one sharing group are one step, `shared`.
7. `ownDefaults` lists each project with a pool or a route of its own for either role, sorted by name.
8. `defaultReach` reads each live item's configuration in force. A paused item counts as waiting. An ended item and a draft are not counted.
9. `CrewPool` gains `words`, from `poolWords`, and `crewRoleName` uses them for a pool, so a draft reads `DeepSeek V4.1 Flash`. `crewRoleDetail` says `project default` as before.
10. `workItemTurnsOf` fills `role` and `follows`, and words a turn as in *Words*. A pool with no turn yet names its group and no provider.

**Tests:** in `app/test/model/model_group_model_test.dart`: `each kind of match has its words`, `a provider already in the group is not suggested`, `a build that is not known has not moved`. In `order_model_test.dart`: `moving a row keeps the pool's groups`, `a default that exists is used and not copied`, `a new effort keeps the order`, `a renamed group is renamed in its pools`, `a group a default uses cannot be deleted`, `steps say what is shared` (normal, high, and with waiting for a lane on), `the host's defaults name the pools`. In the store's and work item's tests: `the reach leaves out projects of their own`, `an item with a chosen model does not follow`.

**Verify:** `cd app && flutter analyze && flutter test test/model test/boundary_test.dart`

## Task 2: The kit

**Goal:** the group card is a kit piece.
**Files:** `docs/studio-flutter/design-system.md`, `app/lib/src/ui/kit/group_card.dart`, `app/lib/src/ui/kit/kit.dart`, `app/lib/src/ui/gallery/gallery.dart`, `app/test/kit/group_card_test.dart`, the gallery goldens.

**Steps:**

1. Add a row and a section for `GroupCard`: one model at several providers, with what is left at each. It is not for a provider's plan (`ProviderBlock`) nor for an order (`OrderList`).
2. Write it on `Box.flush` with `Hairline`s. On a wide card a row is three columns: names, the bar with its words, the note. Below `Layout.narrow` the bar goes under the names. The bar is `Meter`'s track in `muted`, without a warning colour: little left at one provider is not a fault while another has room. Lanes are short blocks, `active` when busy.
3. *Next turn* is plain strong text, not a pill. The warning line is in `warn`, with `Keep it` as a button and `Remove it` as the quiet kind.
4. Add to the gallery: three providers sharing, one that moved, and one provider with no figure. Regenerate the goldens on Linux.

**Tests:** the semantics of a row say provider, model, words and note in one label; the switch has its tooltip; at 320 wide with text at twice the size nothing overflows; a long model name wraps and is not cut.

**Verify:** `cd app && flutter analyze && flutter test test/kit test/gallery_test.dart test/design_rules_test.dart test/tooltips_test.dart test/contrast_test.dart`

## Task 3: The Order tab

**Goal:** the page of the first picture.
**Files:** `app/lib/src/ui/settings/inference_section.dart`, `app/lib/src/ui/settings/model_group_sheet.dart`, `app/lib/src/ui/settings/default_role_sheet.dart`, `app/lib/src/ui/settings/order_tier_sheet.dart` (new), the shell's file that builds `InferenceSection`, `app/test/support/screens.dart`, `app/test/ui/settings/`.

**Steps:**

1. The tab's sections, in this order: *Who does the work*, *Model groups*, *Order for each priority*, *Spread the week out*, *When a provider is busy*, *Quick decisions*. The last three stay as they are.
2. *Who does the work* has a row for each role, then one for each project of `ownDefaults`. `Open` calls a new callback, `onOpenProject(root)`, which the shell answers with that project's settings.
3. *Model groups* has a `GroupCard` for each group. With none it says `No groups yet. Make one to use the same model from several providers.` *New group* stands beside the heading.
4. *Order for each priority* is one row for each tier with its steps, and *Change*. Steps wrap; the shared one is filled with `selected`. *Change* opens a sheet with that tier's `OrderList`, with everything it does today: move, remove, add, change and *Next*. The *Builds* and *Reviews* switch stands above the rows. A host with no group keeps this form too.
5. The group sheet:
   - With no model yet, *Used today* lists the models of the defaults and of the side's pools, and the search lists all.
   - After the first, the name is filled in from `modelDisplayName` unless the person typed one. The matches are read for the first model, and drawn under *Likely the same model* (`build`, `name`) and *Similar, but not the same* (the rest).
   - Nothing is added without a press. A match whose provider is already in the group is not shown; one found by the search says why it cannot be added.
   - While matches are read, `StateMessage.loading` stands in their place. A failure is said there with *Try again*, and the search still works.
   - *Make the group* is disabled without a name and a model. A refusal stays in the sheet, in the daemon's words.
   - An edit also offers *Delete this group*, disabled with the reason of `deleteBlocked`.
6. The default sheet lists each group with its providers, then *One exact model*, which opens the model picker. Under it is the effort, with the levels that every model of the choice offers. *What changes* is left out when `reach` is null. A refusal stays in the sheet.
7. Register in `screens.dart`: the tab with a group, with a build that moved, and with no group; the group sheet empty, with matches, loading and failed; both default sheets; the tier sheet.

**Tests:** `adding a match needs a press`, `the name a person typed stays`, `keep it writes the new build`, `remove it takes the model out`, `the switch writes inOrder`, `a tier's sheet moves a row`, `the default sheet says what changes`, `a refused save stays in the sheet`, `a project of its own opens`.

**Verify:** `cd app && flutter analyze && flutter test test/ui/settings test/states_test.dart test/design_rules_test.dart test/tooltips_test.dart`

## Task 4: The work item

**Goal:** an item says which provider and model does the work, and whether it follows the default.
**Files:** `app/lib/src/ui/factory/item_model_sheet.dart`, `app/lib/src/ui/factory/work_item_screen.dart`, `app/lib/src/ui/factory/crew_rows.dart`, `app/lib/src/ui/places/work_item_place.dart`, `app/test/ui/factory/`, `app/test/support/screens.dart`.

**Steps:**

1. Where the page lists `item.turns` now, draw *Who does the work* with a row for each role, as in the picture: the model, provider and effort in strong text, then the default or the choice with the reason. *Change* is there while a route can change.
2. *Change* opens `showItemModelSheet`. It offers *Project default* with its words and `Follows the default when it changes`, and *Another model*, which opens the picker. An agent stays available through the same picker as today. *Project default* calls `followDefault`, a model calls `repointItem`.
3. While a turn runs, the heading of its block is `Building on <provider>` or `Reviewing on <provider>`.
4. `CrewRows` lists the pools by their words. Two pools with the same words keep the pool's own name in brackets.
5. Register: an item on the default, one with a chosen model, one whose review has no provider yet, and the sheet.

**Tests:** `an item goes back to the default`, `a chosen model is sent for its role only`, `a refusal is said in the sheet`, `an ended item offers no change`, `a role with no turn names no provider`.

**Verify:** `cd app && flutter analyze && flutter test test/ui/factory test/states_test.dart test/design_rules_test.dart test/tooltips_test.dart`

## Final verification

```bash
cd app && flutter analyze && flutter test --exclude-tags browser
scripts/ui-shots.sh
```

Compare the *Order* tab, the group sheet, the default sheet and the item with the attached pictures, wide and on a phone, light and dark.

**Integration note:** a host without groups shows its pools as before, in the new form. A daemon without `model-groups-1` drops the new fields, so a save that comes back without them is said as `OrderModel.setPeople` says it.
