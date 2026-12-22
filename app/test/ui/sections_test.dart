import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/host.dart' show HostKind, HostReach;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/attention.dart';
import 'package:marshal_app/src/model/fleet_store.dart' show HostView;
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/nav_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/section_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as threads;
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/now/now_place.dart';
import 'package:marshal_app/src/ui/sections/section_page.dart';
import 'package:marshal_app/src/ui/sections/unsaved_guard.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

/// A section over strings, whose write a test scripts.
class _Section extends SectionModel<String> {
  _Section(this.rows);

  List<String> rows;
  Future<String> Function(String item) write = (item) async => item;

  /// How many times the section has been read, so a test can see a re-read.
  int reads = 0;

  @override
  Future<List<String>> fetch() async {
    reads++;
    return rows;
  }

  @override
  Object keyOf(String item) => item;

  @override
  bool isNew(String item) => !rows.contains(item);

  @override
  Future<String> persist(String item) => write(item);
}

/// The section page under the kit, with fixture rows.
Future<void> _pump(
  WidgetTester tester,
  _Section model, {
  double width = 1000,
  String? createLabel,
  String Function()? blank,
  List<Widget> actions = const [],
  StateAction? emptyAction,
  String Function(String item)? group,
}) async {
  tester.view.physicalSize = Size(width, 900);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: SectionPage<String>(
        title: 'Schedules',
        model: model,
        createLabel: createLabel,
        blank: blank,
        actions: actions,
        emptyAction: emptyAction,
        group: group,
        row: (item, onTap) => RowItem(
          name: item,
          description: 'The nightly gate, on a cron',
          value: 'Daily',
          onTap: onTap,
        ),
        detail: (context, item) => Text('Editing $item'),
      ),
    ),
  );
}

void main() {
  testWidgets('save shows the refusal in place', (tester) async {
    final model = _Section(['nightly']);
    model.write = (_) async =>
        throw BridgeFailure(500, '{"error":"A schedule needs a recipe"}');
    await model.load();

    await _pump(tester, model);
    await tester.tap(find.text('nightly'));
    await tester.pumpAndSettle();

    model.change('nightly gate');
    await tester.pump();
    expect(find.text('Editing nightly gate'), findsOneWidget);

    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    // The bridge's own words, where the edit is, and the edit is kept.
    expect(find.text('A schedule needs a recipe'), findsOneWidget);
    expect(find.text('Editing nightly gate'), findsOneWidget);
    expect(model.editing, 'nightly gate');
    expect(model.saveState, SaveState.failed);
  });

  testWidgets('a stale save keeps the edit and offers reload', (tester) async {
    final model = _Section(['nightly']);
    model.write = (_) async =>
        throw BridgeFailure(409, 'Somebody else saved it first');
    await model.load();

    await _pump(tester, model);
    await tester.tap(find.text('nightly'));
    await tester.pumpAndSettle();
    model.change('nightly gate');
    await tester.pump();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    expect(model.saveState, SaveState.stale);
    expect(find.text('Somebody else saved it first'), findsOneWidget);
    expect(find.text('Reload'), findsOneWidget);
    expect(find.text('Editing nightly gate'), findsOneWidget);

    // Reload reads what the bridge holds now and keeps the edit.
    model.rows = ['nightly gate', 'weekly'];
    await tester.tap(find.text('Reload'));
    await tester.pumpAndSettle();
    expect(model.items, ['nightly gate', 'weekly']);
    expect(model.editing, 'nightly gate');
    expect(model.saveState, SaveState.dirty);
  });

  testWidgets('leaving with edits asks first', (tester) async {
    final model = _Section(['nightly']);
    await model.load();
    model.edit('nightly');
    model.change('nightly gate');
    final guard = UnsavedGuard()..watch(model);
    final selected = <Place>[];

    tester.view.physicalSize = const Size(900, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Shell(
          nav: NavModel(
            fixed: const [
              NavPlace(kind: PlaceKind.floor, label: 'Factory floor'),
            ],
            projects: const [],
          ),
          hosts: const [
            HostView(
              name: 'local',
              kind: HostKind.local,
              reach: HostReach.live,
              lastContact: null,
            ),
          ],
          place: const Place(PlaceKind.automations),
          content: (_) => const SizedBox.shrink(),
          onSelect: selected.add,
          unsaved: guard,
        ),
      ),
    );

    await tester.tap(find.byTooltip('Factory floor'));
    await tester.pumpAndSettle();
    expect(find.text('Leave without saving?'), findsOneWidget);
    expect(selected, isEmpty);

    // Dismissing the sheet is not an answer: the person stays put.
    await tester.tap(find.text('Keep editing'));
    await tester.pumpAndSettle();
    expect(selected, isEmpty);
    expect(model.hasUnsavedEdits, isTrue);

    await tester.tap(find.byTooltip('Factory floor'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Discard the edit'));
    await tester.pumpAndSettle();
    expect(selected.single.kind, PlaceKind.floor);
    expect(model.hasUnsavedEdits, isFalse);
  });

  testWidgets('leaving a dirty place through Now asks first', (
    tester,
  ) async {
    final model = _Section(['nightly']);
    await model.load();
    model.edit('nightly');
    model.change('nightly gate');

    final now = DateTime.utc(2026, 11, 17, 12);
    final guard = UnsavedGuard();
    addTearDown(guard.dispose);
    final opened = <Place>[];

    tester.view.physicalSize = const Size(900, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Shell(
          nav: NavModel(
            fixed: const [
              NavPlace(kind: PlaceKind.overview, label: 'Overview'),
            ],
            projects: const [],
          ),
          hosts: const [
            HostView(
              name: 'local',
              kind: HostKind.local,
              reach: HostReach.live,
              lastContact: null,
            ),
          ],
          place: const Place(PlaceKind.automations),
          onSelect: opened.add,
          unsaved: guard,
          content: (navigation) => _EditingPlace(
            navigation: navigation,
            model: model,
            now: now,
            asks: [_ask(now)],
          ),
        ),
      ),
    );

    // The place watches the model it edits while it is mounted, which is what
    // the guard asks about.
    expect(guard.hasUnsavedEdits, isTrue);

    // Now's own callback leaves the place, and it asks as the sidebar does:
    // a place's content is no way around the one guard.
    await tester.tap(find.text('git push'));
    await tester.pumpAndSettle();
    expect(find.text('Leave without saving?'), findsOneWidget);
    expect(opened, isEmpty);

    await tester.tap(find.text('Discard the edit'));
    await tester.pumpAndSettle();
    expect(opened.single.kind, PlaceKind.thread);
    expect(model.hasUnsavedEdits, isFalse);
  });

  testWidgets('a detail is a sheet at 760 and wider', (tester) async {
    final model = _Section(['nightly']);
    await model.load();
    await _pump(tester, model, width: 760);
    await tester.tap(find.text('nightly'));
    await tester.pumpAndSettle();
    expect(find.byType(Sheet), findsOneWidget);
    expect(find.text('Editing nightly'), findsOneWidget);
  });

  testWidgets('a detail is a page below 760', (tester) async {
    final model = _Section(['nightly']);
    await model.load();
    await _pump(tester, model, width: 390);
    await tester.tap(find.text('nightly'));
    await tester.pumpAndSettle();
    expect(find.byType(Sheet), findsNothing);
    // The detail's own page; the list's is offstage behind it.
    expect(find.byType(PageBody), findsOneWidget);
    expect(find.text('Editing nightly'), findsOneWidget);
  });

  testWidgets(
    'an empty list with a create offers one create in the empty state',
    (tester) async {
      final model = _Section([]);
      await model.load();
      await _pump(
        tester,
        model,
        createLabel: 'New schedule',
        blank: () => 'a new schedule',
      );

      // When empty, only StateMessage.empty offers the create action (no
      // duplicate primary button in the page header).
      expect(find.text('New schedule'), findsOneWidget);

      await tester.tap(
        find.descendant(
          of: find.byType(StateMessage),
          matching: find.text('New schedule'),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('Editing a new schedule'), findsOneWidget);
    },
  );

  testWidgets('a non-empty list shows the header create button', (
    tester,
  ) async {
    final model = _Section(['nightly']);
    await model.load();
    await _pump(
      tester,
      model,
      createLabel: 'New schedule',
      blank: () => 'a new schedule',
    );

    expect(find.text('New schedule'), findsOneWidget);
    expect(
      find.descendant(
        of: find.byType(StateMessage),
        matching: find.text('New schedule'),
      ),
      findsNothing,
    );

    await tester.tap(find.text('New schedule'));
    await tester.pumpAndSettle();
    expect(find.text('Editing a new schedule'), findsOneWidget);
  });

  testWidgets('an empty list omits a matching header action button', (
    tester,
  ) async {
    final model = _Section([]);
    await model.load();
    var opened = 0;
    await _pump(
      tester,
      model,
      actions: [Btn('New watch', onTap: () => opened++)],
      emptyAction: StateAction('New watch', onTap: () => opened++),
    );

    expect(find.text('New watch'), findsOneWidget);
    await tester.tap(
      find.descendant(
        of: find.byType(StateMessage),
        matching: find.text('New watch'),
      ),
    );
    expect(opened, 1);

    model.rows = ['the gate'];
    await model.load();
    await tester.pump();
    expect(find.text('New watch'), findsOneWidget);
    expect(find.byType(StateMessage), findsNothing);
    await tester.tap(find.text('New watch'));
    expect(opened, 2);
  });

  testWidgets('an empty list without one reads again', (tester) async {
    final model = _Section([]);
    await model.load();
    final reads = model.reads;
    await _pump(tester, model);

    // Nothing creates the section's rows, so its one action re-reads it.
    expect(find.text('Read the section again'), findsOneWidget);
    await tester.tap(find.text('Read the section again'));
    await tester.pumpAndSettle();
    expect(model.reads, reads + 1);
  });

  testWidgets('grouped rows sit under their labels', (tester) async {
    final model = _Section(['nightly', 'weekly', 'hourly']);
    await model.load();
    await _pump(
      tester,
      model,
      group: (item) => item == 'hourly' ? 'Later' : 'Earlier',
    );

    // One label per run of neighbours, and each run in one list of its own.
    expect(find.text('Earlier'), findsOneWidget);
    expect(find.text('Later'), findsOneWidget);
    expect(find.byType(Rows), findsNWidgets(2));

    final firstRun = find.byType(Rows).first;
    final secondRun = find.byType(Rows).last;
    expect(
      find.descendant(of: firstRun, matching: find.text('nightly')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: secondRun, matching: find.text('hourly')),
      findsOneWidget,
    );
    // A run's rows are its own: the other group's row is not in it.
    expect(
      find.descendant(of: firstRun, matching: find.text('hourly')),
      findsNothing,
    );

    // The label sits above its rows, s8 between, and the next group's label
    // clears the last group's rows by s20.
    final labels = find.byType(Label);
    expect(
      tester.getTopLeft(firstRun).dy,
      tester.getBottomLeft(labels.first).dy + Space.s8,
    );
    expect(
      tester.getTopLeft(labels.last).dy,
      tester.getBottomLeft(firstRun).dy + Space.s20,
    );
    expect(
      tester.getTopLeft(find.text('hourly')).dy,
      greaterThan(tester.getTopLeft(labels.last).dy),
    );
  });
}

/// An ask waiting in the Inbox fixture, with the thread its source line opens.
inbox.Ask _ask(DateTime now) => inbox.Ask(
  host: 'local',
  id: 'tc-1',
  kind: inbox.AskKind.approval,
  thread: threads.ThreadRef(
    host: 'local',
    id: 'a-1',
    project: '/home/u/marshal',
    title: 'Reliable session recovery',
    kind: threads.ThreadKind.agent,
    status: threads.ThreadStatus.needsYou,
    headline: 'Waiting for you',
    lastActive: now.subtract(const Duration(minutes: 3)),
  ),
  title: 'git push',
  body: 'The branch is ready',
  actions: const [
    inbox.AskAction('Approve once', primary: true),
    inbox.AskAction('Deny'),
  ],
  since: now.subtract(const Duration(minutes: 12)),
  source: AskSource.fleet,
  scope: AskScope.everyone,
);

/// A place that edits [model]: it watches the model with the shell's guard
/// while it is mounted, as every place that edits does, and draws the real
/// Now so leaving happens through Now's own callback (Studio redesign D3).
class _EditingPlace extends StatefulWidget {
  const _EditingPlace({
    required this.navigation,
    required this.model,
    required this.now,
    required this.asks,
  });

  final PlaceNavigation navigation;
  final _Section model;
  final DateTime now;
  final List<inbox.Ask> asks;

  @override
  State<_EditingPlace> createState() => _EditingPlaceState();
}

class _EditingPlaceState extends State<_EditingPlace> {
  @override
  void initState() {
    super.initState();
    widget.navigation.unsaved?.watch(widget.model);
  }

  @override
  void dispose() {
    widget.navigation.unsaved?.unwatch(widget.model);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => NowPlace(
    asks: widget.asks,
    orders: const [],
    statuses: const {},
    now: widget.now,
    onSelect: (entry) => widget.navigation.go(
      Place(
        PlaceKind.thread,
        host: entry.ask?.thread?.host ?? entry.host,
        id: entry.ask?.thread?.id ?? entry.id,
      ),
    ),
    onAnswer: (_, _, {String? reply, List<String>? answers}) {},
  );
}
