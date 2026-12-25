# Provider lists 2: the Order page adds, shows and separates

**Goal:** Settings › Inference › Order has a list for builds and one for reviews, adds any provider or agent with its model and effort, says how full each one is and which is next, and an item's priority menu says each priority's order.

**Spec:** `docs/provider-lists/feature-spec.md`, rules S1 to S8. The approved pictures come with this item: `1-builds`, `2-reviews`, `3-add`, `4-phone`, `5-phone-add` and `6-item-priority`. Layout, order and words follow them; colours, type and spacing come from the kit and `tokens.dart`, never from the pictures. Names and numbers in them are examples.

**Base commit:** `12a0b3c0f` (`main`), on top of "Provider lists 1" (item `7ebf16e3fcc80d72c482905abb7471f2`), which must have merged. Anchors were read at the base commit; the names `factoryPoolAgentRoute` and `factoryPoolRoutePauses` come from that item.

**Non-goals:** agents in the reviews lists; two models of one provider in one pool; choosing who builds one item; the Usage tab; the terminal's screens.

**Assumptions:**

- Read `docs/studio-flutter/design-system.md` first. Screens use the kit only; a new piece goes into the document, the kit, the gallery and the goldens together (its §10).
- A pool route's `model` is `<provider>/<model>`, or `agent:claude/haiku` for an agent, whose `thinking` is its effort. `providerOfModel` and `modelName` already split both. `providerDisplayName('agent:claude')` already reads "Claude agent"; use that name, not the pictures' capital A.
- A pool holds one model per provider, so a provider's model and effort are the same in High, Normal and Low of one side. The sheet says so.
- The scheduler's choice is worked out in Go only. The app never repeats it: rows' states and *Next* come from `GET /api/factory/health`, which `InferenceModel` already reads.

## Contracts

`web/bridge/contract/factory_status.go`:

```go
// The states a provider's row can be in for one priority.
const (
	FactoryPoolOpen   = "open"   // a turn would start on it now
	FactoryPoolSlower = "slower" // it would start beyond its full-speed lanes
	FactoryPoolKept   = "kept"   // its plan is past the share kept for high priority
	FactoryPoolFull   = "full"   // it has no lane free
	FactoryPoolPaused = "paused" // it is limited, or its plan is at the host's threshold
)

// FactoryPoolChoice is what one host pool would do with a new turn of one
// priority now: its rows in the order they are tried.
type FactoryPoolChoice struct {
	Pool string `json:"pool"`
	// Tier is "high", "normal" or "low". Urgent follows high.
	Tier string                 `json:"tier"`
	Rows []FactoryPoolChoiceRow `json:"rows"`
}

// FactoryPoolChoiceRow is one route of a FactoryPoolChoice.
type FactoryPoolChoiceRow struct {
	// Model is the route's reference, as the pool states it.
	Model string `json:"model"`
	State string `json:"state"`
	// Next is true for the one row the next turn would take. No row has it
	// when every one is closed.
	Next bool `json:"next,omitempty"`
	// Until is when a paused row opens again, or absent when that is not known.
	Until *time.Time `json:"until,omitempty"`
}
```

`FactoryHealth` gains, after its provider pools field:

```go
	// PoolChoices is what each host pool would do with new work now, by
	// priority. Absent when the host defines no pool.
	PoolChoices []FactoryPoolChoice `json:"poolChoices,omitempty"`
```

`web/bridge/factory_pool_choices.go` (new):

```go
// poolChoices is every host pool's choice for a new turn of each priority. It
// asks the same planner and capacity a real turn is chosen by, and changes
// nothing. nil when the host defines no pool or its settings cannot be read.
func (c *FactoryController) poolChoices() []FactoryPoolChoice
```

`app/lib/src/model/order_model.dart`:

```dart
/// Which of a host's two sets of lists the Order tab shows.
enum OrderSide { builds, reviews }

/// One row of a list: a route, and what it is doing now.
@immutable
class OrderRow {
  const OrderRow({
    required this.model,
    required this.provider,
    required this.detail,
    this.state = '',
    this.tight = false,
    this.next = false,
  });

  /// The route's reference.
  final String model;

  /// The provider as a person reads it.
  final String provider;

  /// "DeepSeek V4.1 Flash, low effort".
  final String detail;

  /// "65% of the week used", "Full until 3:20 am", or "" when nothing is known.
  final String state;

  /// Whether [state] is drawn as a warning.
  final bool tight;
  final bool next;
}

/// One provider or agent the add sheet offers.
@immutable
class OrderAddition {
  const OrderAddition({
    required this.id,
    required this.name,
    required this.fact,
    required this.models,
    this.agent = false,
    this.listed = false,
    this.model = '',
    this.thinking = '',
    this.problem = '',
  });

  /// The provider profile, or "agent:claude".
  final String id;
  final String name;

  /// How full it is, or "".
  final String fact;

  /// What it can run, each with the efforts it offers.
  final List<ModelChoice> models;
  final bool agent;

  /// Already in the list being added to, so it cannot be chosen.
  final bool listed;

  /// The model and effort another list of this side already gives it.
  final String model;
  final String thinking;

  /// Why it cannot be used now, in the host's words, or "".
  final String problem;
}

// OrderModel gains:

  /// The side the lists show. Always builds when the two share a pool or no
  /// project names a reviewer pool.
  OrderSide get side;
  void chooseSide(OrderSide side);

  /// Whether each side has a pool of its own, so the switch is drawn.
  bool get hasSides;

  /// [tier]'s rows on the shown side, with each one's state from [usage].
  List<OrderRow> rows(String tier, InferenceModel usage);

  /// What can be added to [tier] on the shown side, the host's own order first.
  List<OrderAddition> additions(String tier, InferenceModel usage);

  /// Puts [model] at the end of [tier], and gives its provider this model and
  /// effort in every list of the side.
  Future<void> addRoute(String tier, String model, String thinking);

  /// Changes the model and effort of [from]'s provider in every list of the
  /// side, keeping its places.
  Future<void> changeRoute(String from, String model, String thinking);
```

`app/lib/src/model/model_words.dart` (new):

```dart
/// A model id as a person reads it: "deepseek/deepseek-v4.1-flash" and
/// "deepseek-v4.1-flash:1214" are "DeepSeek V4.1 Flash", "haiku" is "Haiku". An
/// id it cannot improve is answered as it is, never cut.
String modelDisplayName(String id);

/// The words of a priority's order: "Claude agent, then Ollama Cloud, then
/// Openscale". "" when [pool] is not known on the host.
String orderWords(InferenceRouting routing, String pool, String tier);
```

`app/lib/src/ui/kit/order_list.dart`: `OrderItem` gains `state` (String, ''), `tight` (bool, false), `next` (bool, false). `OrderList` loses `additions`, and gains `onAdd` (`VoidCallback?`) and `onChange` (`void Function(int index)?`); `addLabel` defaults to `'Add to this list'`.

`app/lib/src/ui/settings/order_add_sheet.dart` (new):

```dart
/// Asks what to add to a list, or, with [editing], which model and effort one of
/// its rows runs. Answers the reference and the effort ("" for the model's
/// own), or null when it was closed.
Future<({String model, String thinking})?> showOrderSheet(
  BuildContext context, {
  required String list,
  required OrderSide side,
  required List<OrderAddition> additions,
  OrderAddition? editing,
});
```

`app/lib/src/ui/factory/priority_control.dart`: `PriorityPickerMenu` gains `orderOf` (`String Function(FactoryPriority)?`) and `onOrder` (`VoidCallback?`), both null for every caller that does not pass them.

## Task 1: the daemon says what each list would do

**Goal:** the health report carries every pool's rows, their states and which is next.

**Files:** `web/bridge/contract/factory_status.go`, `web/bridge/factory_types.go`, `web/bridge/factory_pool_choices.go`, `web/bridge/factory_pool_choices_test.go`, `web/bridge/factory_health.go`, `app/lib/src/client/contract.g.dart`.

**Steps:**

1. Declare the types, alias them in `factory_types.go` beside `FactoryProviderPoolRoute`, and follow `factory_tags_test.go` and `web/bridge/contract/fixture_test.go` where they ask for the new fields.
2. `poolChoices`: for each pool of the host settings and each of high, normal and low, get the order with `factoryPoolOrderFor`, the plan with `factoryPlanPoolRoutes`, the capacity with `factoryPoolCapacityFor`, and the next route with `factorySelectPoolRoute`. Rows are the tier's routes in the order `factoryOrderedRoutes` gives, or the pool's own order without one. A row's state is the first that holds: `paused` (held, or its `Until` is ahead); `full` (reserved turns at the cap, or beyond the full-speed lanes while the host waits for one); `kept` (metered, normal or low, and `factoryMaySpill` refuses it); `slower` (beyond the full-speed lanes); `open`. `Until` is set only when it is not zero.
3. In `factory_health.go`, set `PoolChoices` beside `ProviderPools`, outside `obsMu`.
4. Regenerate the Dart contract with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Tests:** `TestPoolChoicesNameTheNextRow`; `TestPoolChoicesAgreeWithARealTurn` (table over tiers and capacities: the row marked next is the route `factorySelectPoolRoute` gives a turn); `TestPoolChoicesSayWhyARowIsClosed` (one case per state); `TestPoolChoicesWithEveryRowClosed` (none is next); `TestHealthWithoutPoolsHasNoChoices`.

**Verify:** `go test ./web/bridge -run 'TestPoolChoices|TestHealthWithoutPools|Tags' -count=1` and `go test ./web/bridge/contract/... -count=1` pass.

**Commit:** `provider-lists-screen: task 1 — the daemon says what each list would do` with trailer `Plan-step: 1`.

## Task 2: the model has two sides, rows and additions

**Goal:** `OrderModel` answers all the page draws and writes only the side it shows.

**Files:** `app/lib/src/model/order_model.dart`, `app/lib/src/model/inference_model.dart`, `app/lib/src/model/model_words.dart`, `app/test/model/order_model_test.dart`, `app/test/model/model_words_test.dart`, `app/test/support/inference.dart`.

**Steps:**

1. `hasSides` is true when both sides have pools and share none. `pools.shown` becomes the shown side's first pool. `_setOrder` writes the pools of the shown side; when `hasSides` is false it writes both, as today. `poolWords` keeps "Builds and reviews both use this order." only when they share a pool; with sides it is S6's sentence, "Work you approve from now on can use a provider you add. An item already on Claude stays there unless Claude runs out.", the second half only when an agent is in the shown side.
2. `rows` joins `order(tier)` with the matching `poolChoices` entry of `usage`'s health and the provider's `InferenceProvider`. The state words: paused, "Full until …" with `resetWhen`'s clock, or "Paused" with no time; full, "No lane free"; kept, "82% used, kept for high priority"; slower, "Both full-speed lanes busy, runs slower" for two lanes, "All full-speed lanes busy, runs slower" otherwise, "Full-speed lane busy, runs slower" for one; open, the fullest window as "65% of the week used", else "2 of 6 working" for a provider with lanes and work, else "". `tight` is paused, kept, or a window past `inferenceWarnAt`. A daemon that sends no `poolChoices` gives the open words and no *Next*.
3. `additions`: the providers and agents of the host. Models come from `modelChoicesOf`. An agent is one of `externalAgents()`, read in `_readPeople` beside the owners and kept; its models and efforts are its options `model` and `effort`, its id is `agent:<name>`, and its `problem` is the entry's. Agents are left out on the reviews side, and so are models on this machine. A provider with no model to offer is left out.
4. `addRoute` and `changeRoute` write through `_save`. A provider already in the pool's routes has its route replaced and its reference renamed in every stated order, so the settings never name a model the pool does not hold. When the pool states no order for a tier, write the effective order of that tier first, so adding to High does not add to Normal and Low.
5. Remove `addable` and `add`.
6. `modelDisplayName`: drop everything to the last `/` and any `:tag`, split on `-` and `_`, capitalise words, keep version-like parts with a capital V, and use a small table for names with their own spelling (DeepSeek, MiniMax, GLM, GPT, Qwen).

**Tests:** `builds and reviews are written apart`; `a shared pool has no sides and writes both`; `adding to one list leaves the others as they were`; `a provider's model changes in every list of its side`; `agents and this machine are not offered for reviews`; `each state has its words` (one per state); `an older daemon shows usage and no next`; in the new file, a table for `modelDisplayName` and one for `orderWords`. Extend `inferenceHealth` with `poolChoices` and add an agent to the fixtures through a constructor argument of `OrderModel.fixture`.

**Verify:** the two model test files pass, and `flutter analyze` is clean.

**Commit:** `provider-lists-screen: task 2 — the model has two sides, rows and additions`, `Plan-step: 2`.

## Task 3: the list and the sheet

**Goal:** the kit's `OrderList` draws a state line, *Next* and the add row, and the sheet asks for a provider, a model and an effort.

**Files:** `docs/studio-flutter/design-system.md`, `app/lib/src/ui/kit/order_list.dart`, `app/lib/src/ui/settings/order_add_sheet.dart`, `app/lib/src/ui/gallery/gallery.dart`, `app/test/kit/inference_test.dart`, `app/test/ui/settings/order_add_sheet_test.dart`, the gallery goldens.

**Steps:**

1. The document first: the `OrderList` row in §5, and a short entry in §10 for the state line, *Next* and *Add to this list*.
2. A row is three lines: title with *Next* at its right as the kit's `Pill`, the detail, the state in `small`, muted or the warning text colour when `tight`. The state wraps to two lines at most; the title and detail stay on one with an ellipsis. *Next* is also in the row's semantics label. The menu gains *Change model or effort* first when `onChange` is given.
3. The foot is one press that calls `onAdd`, drawn when it is given.
4. The sheet is a `Sheet` titled "Add to High", or the row's provider when editing. Under the title: "Builds. It goes at the end, and you can drag it up." Then the providers as rows of the kit's `Rows`, one chosen, each with its fact at the right; a listed one says "already here" and takes no press; one with a problem says it and takes no press. Then a model control and an effort control. The model control is a `Menu`, or opens `showModelPickerSheet` when there are more than twelve. Effort's first choice is "The model's own".
5. Below them, the lines that apply: "Runs commands without asking you." for an agent on the builds side; "It runs this model in High, Normal and Low." when the provider is already in another list of the side.
6. The actions are the primary "Add to High" (or "Save") and "Cancel". The primary is disabled until a provider and a model are chosen. Changing the provider clears the model, or takes the one the side already gives it.
7. Regenerate the goldens on Linux with the command in the "Studio's UI" section of `AGENTS.md`.

**Tests:** `a row says its state and next`; `a long state wraps and nothing overflows at 320`; `the menu changes, moves and removes`; `the sheet adds an agent with its model and effort`; `one already here cannot be chosen`; `an agent says it runs without asking`; `a provider in another list keeps its model`; `the sheet closed answers nothing`.

**Verify:** the two test files, `design_rules_test.dart`, `tooltips_test.dart`, `overflow_test.dart`, `contrast_test.dart` and `gallery_test.dart` pass.

**Commit:** `provider-lists-screen: task 3 — the list and the sheet`, `Plan-step: 3`.

## Task 4: the page

**Goal:** the Order tab looks and works like pictures 1 to 5.

**Files:** `app/lib/src/ui/settings/inference_section.dart`, `app/test/ui/settings/inference_section_test.dart`, `app/test/support/screens.dart`, `app/test/support/studio_app.dart`.

**Steps:**

1. The first line reads "Work goes to the first in its list that has room." and has the `Segmented` *Builds* / *Reviews* at its right, or under it below `Layout.narrow`. It is drawn only when `order.hasSides`.
2. `_tier` draws `order.rows(tier, model)`; `onAdd` and `onChange` open the sheet and call `addRoute` and `changeRoute`. Nothing can be pressed while `order.saving`, or while `order.unread` has a project, whose existing message stays.
3. On the reviews side, with a model on this machine set up on the host, the line under the lists starts with "The model on this machine never reviews."
4. The first rule's title is "Keep some for high priority" and its detail "Normal and low work stops using a provider at this much of its week". The other rules stay as they are, the people rule included, now also for an agent in a list. "Never review on this machine" is drawn only when the sides share nothing to say it: that is, when `hasSides` is false.
5. Visiting the tab also refreshes `model`, so states are not older than the health report.
6. Register the tab as a screen of its own in `screens.dart`, named "Inference order", with cases for: ready with an agent; reviews; an agent that is full; every row closed; one shared pool; loading; error; stale; an older daemon. Keep the Usage tab's case.

**Tests:** `the switch shows each side's own lists`; `a shared pool has no switch and says so`; `adding Claude stores its route and its place`; `a full agent is not next`; `a phone puts the switch under the line`. Update the two existing tests for the new words.

**Verify:** the section's test file, `states_test.dart` and `overflow_test.dart` pass. Then `scripts/ui-shots.sh --review "Inference order"`, and compare each PNG with its picture: the same order of things, the same words, nothing cut, light and dark. Fix what differs before committing.

**Commit:** `provider-lists-screen: task 4 — the page`, `Plan-step: 4`.

## Task 5: an item's priority says where it goes

**Goal:** the priority menu on an item's page matches picture 6.

**Files:** `app/lib/src/ui/factory/priority_control.dart`, `app/lib/src/model/work_item_model.dart`, `app/lib/src/ui/factory/work_item_screen.dart`, `app/lib/src/ui/places/work_item_place.dart`, `app/lib/src/ui/shell/shell.dart`, `app/test/ui/factory/priority_control_test.dart`, `app/test/support/screens.dart`.

**Steps:**

1. With `orderOf`, a tier's second line is its order in words; urgent's is "Same list as High, ahead of everything". An empty answer keeps the tier's own explanation. The tier in force is `selected`. With `onOrder`, the last choice is "Change the order".
2. `WorkItemView` gains `implementerPool`: the approved configuration's pool, else the draft's, else "".
3. `WorkItemScreen` gains `orderOf` and `onOrder`, both optional, and passes them to `_priority`. `work_item_place.dart` gives them only when the item has an implementer pool and `InferenceModel.routingFor(host)` has been read, from the `StudioScope` services' `attention.inference`; `orderOf` is `orderWords` of that pool. A pinned item keeps today's menu, because the lists do not decide where it goes.
4. `onOrder` does what the shell's `_openInference(1)` does. Hand it down the way the place already gets its other navigation callbacks; do not write a second route.

**Tests:** `each priority says its order`; `urgent follows high`; `a pinned item keeps the plain menu`; `change the order opens the Order tab`.

**Verify:** the test file, `states_test.dart` and `overflow_test.dart` pass; `scripts/ui-shots.sh --review "work item"` renders and the menu matches picture 6.

**Commit:** `provider-lists-screen: task 5 — an item's priority says where it goes`, `Plan-step: 5`.

## Final verification

```bash
gofmt -l web internal cmd       # prints nothing
go vet ./web/...
scripts/test.sh                 # what the diff can affect, the app's tests included
cd app && dart format --output=none --set-exit-if-changed lib test && flutter analyze
```

## Integration note

The health report gains one optional field, so an older app ignores it and a newer app on an older daemon shows usage without *Next*. No stored setting changes shape. The pull request shows the page before and after at 390 and 1440 wide, light and dark.
