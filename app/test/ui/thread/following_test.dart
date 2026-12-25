import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/model/transcript_activity.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/selection_layer.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import 'support.dart';

/// A transport the seeded test store never uses: its fetcher is injected.
class _UnusedTransport implements Transport {
  @override
  Future<Response> send(Request request) async =>
      throw StateError('the following test does not send requests');

  @override
  Stream<String> lines(Request request) =>
      throw StateError('the following test does not open streams');
}

/// The transcript's scroll position.
ScrollPosition _position(WidgetTester tester) =>
    tester.state<ScrollableState>(find.byType(Scrollable).first).position;

/// The words of the row the fixture draws for [step].
String _headline(int step) => 'Step number $step mapped the fixtures';

/// Where the row for [step] is drawn on screen.
double _topOf(WidgetTester tester, int step) =>
    tester.getTopLeft(find.text(_headline(step))).dy;

/// Where the row for [nodeId] is drawn on screen, whichever row kind it is.
double _topOfNode(WidgetTester tester, String nodeId) => tester
    .getTopLeft(
      find.byWidgetPredicate(
        (widget) => widget is SelectableRow && widget.nodeId == nodeId,
      ),
    )
    .dy;

/// The step number a source node id names, or null when it names none.
/// A tool row belongs to its parent step.
int? _stepOfNode(String id) {
  final part = id.split(':');
  if (part.length != 2) return null;
  if (part[0] == 'step') return int.tryParse(part[1]);
  if (part[0] == 'tool') return int.tryParse(part[1].split('-').first);
  return null;
}

/// A patch that appends [id] as a step of the turn: one event the session
/// appended while the person was reading older content.
Map<String, dynamic> _appendStep(
  StackStore store,
  String id, {
  String headline = 'An appended step',
}) => <String, dynamic>{
  'kind': 'stack_patch',
  'rev': store.rev + 1,
  'baseRev': store.rev,
  'roots': store.roots,
  'upsert': [
    {
      'id': 'turn:1',
      'kind': 'turn',
      'children': [...?store.node('turn:1')?.children, id],
    },
    {
      'id': id,
      'kind': 'step',
      'parent': 'turn:1',
      'step': {'headline': headline},
    },
  ],
};

/// A patch that edits a step the tree already holds, without appending
/// anything: the same node ID, with new words.
Map<String, dynamic> _editStep(StackStore store, String id, String headline) {
  final node = store.node(id);
  return <String, dynamic>{
    'kind': 'stack_patch',
    'rev': store.rev + 1,
    'baseRev': store.rev,
    'roots': store.roots,
    'upsert': [
      {
        'id': id,
        'kind': 'step',
        'parent': 'turn:1',
        if (node?.children != null) 'children': node!.children,
        'step': {'headline': headline},
      },
    ],
  };
}

/// A snapshot of the same turn with [id] appended as a step: what the bridge
/// reads again when a snapshot is replayed.
StackSnapshot _snapshotWithStep(
  StackSnapshot snapshot,
  String id,
  String headline,
) => StackSnapshot(
  sessionID: snapshot.sessionID,
  rev: snapshot.rev + 1,
  roots: snapshot.roots,
  nodes: [
    for (final node in snapshot.nodes)
      if (node.id == 'turn:1')
        WireNode(id: 'turn:1', kind: 'turn', children: [...?node.children, id])
      else
        node,
    WireNode(
      id: id,
      kind: 'step',
      parent: 'turn:1',
      step: WireStep(headline: headline),
    ),
  ],
);

/// A step of the fixture whose beat holds [reads] read calls in one beat, so
/// the project groups them (design.md D4: activity in collapsible groups).
StackSnapshot _grouped({int steps = 40, int reads = 3}) => StackSnapshot(
  sessionID: 's-1',
  rev: 1,
  roots: const ['turn:1'],
  nodes: [
    WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: [for (var i = 1; i <= steps; i++) 'step:$i'],
    ),
    for (var i = 1; i <= steps; i++) ...[
      WireNode(
        id: 'step:$i',
        kind: 'step',
        parent: 'turn:1',
        children: [for (var r = 1; r <= reads; r++) 'tool:$i-$r'],
        step: WireStep(headline: _headline(i)),
      ),
      for (var r = 1; r <= reads; r++)
        WireNode(
          id: 'tool:$i-$r',
          kind: 'tool',
          parent: 'step:$i',
          tool: WireTool(
            name: 'file.read',
            display: 'Read file',
            verb: 'read',
            calls: [
              WireCall(
                callID: 'c$i-$r',
                target: 'a$r.dart',
                summaryLine: '10 lines',
              ),
            ],
          ),
        ),
    ],
  ],
);

void main() {
  testWidgets('follows while it is at the end', (tester) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    expect(view.following, isTrue);
    expect(_position(tester).pixels, _position(tester).maxScrollExtent);

    // A new step arrives while the view is at the end: it stays there.
    store.onUpdate({
      'kind': 'stack_patch',
      'rev': store.rev + 1,
      'baseRev': store.rev,
      'roots': store.roots,
      'upsert': [
        {
          'id': 'turn:1',
          'kind': 'turn',
          'children': [...store.node('turn:1')!.children!, 'step:41'],
        },
        {
          'id': 'step:41',
          'kind': 'step',
          'parent': 'turn:1',
          'step': {'headline': 'A new step arrived'},
        },
      ],
    });
    await tester.pumpAndSettle();

    expect(view.following, isTrue);
    expect(_position(tester).pixels, _position(tester).maxScrollExtent);
    expect(find.text('A new step arrived'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('stops following on scroll up, with one jump control', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();

    expect(view.following, isFalse);
    expect(find.textContaining('Jump to live'), findsOneWidget);
    // One control, not one per row.
    expect(find.textContaining('Jump to live'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('the jump control carries the live headline', (tester) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();

    // The newest row's first line is what the agent is doing now.
    expect(
      find.textContaining('Step number 40 mapped the fixtures'),
      findsOneWidget,
    );

    store.dispose();
    view.dispose();
  });

  testWidgets('jump to live resumes following', (tester) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();
    expect(view.following, isFalse);

    await tester.tap(find.textContaining('Jump to live'));
    await tester.pumpAndSettle();

    expect(view.following, isTrue);
    expect(find.textContaining('Jump to live'), findsNothing);
    expect(_position(tester).pixels, _position(tester).maxScrollExtent);

    store.dispose();
    view.dispose();
  });

  testWidgets('returning to the end resumes following', (tester) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();
    expect(view.following, isFalse);

    await tester.drag(find.byType(ListView), const Offset(0, -600));
    await tester.pumpAndSettle();

    expect(view.following, isTrue);

    store.dispose();
    view.dispose();
  });

  testWidgets('a failed send while reading older messages moves nothing', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    var prompts = 0;
    final composer = ComposerModel(
      prompt: (text) async {
        prompts++;
        throw Exception('the bridge went away');
      },
      steer: (text) async {},
      cancel: () async {},
      setMode: (mode) async {},
      access: () async =>
          AccessState(mode: 'act', auto: false, system: false, revision: 1),
      view: view,
      model: 'qwen3-coder',
    );
    await pumpThread(
      tester,
      store: store,
      view: view,
      composer: ThreadComposer(model: composer, view: view),
    );

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();
    expect(view.following, isFalse);
    final reading = _position(tester).pixels;

    await tester.enterText(find.byType(EditableText), 'one more thing');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Send'));
    await tester.pumpAndSettle();

    // The send was refused, so it neither moved the reader to the live end nor
    // took the text: reading older messages is not interrupted by a failure.
    expect(prompts, 1);
    expect(composer.failure, isNotNull);
    expect(_position(tester).pixels, reading);
    expect(view.following, isFalse);
    expect(find.textContaining('Jump to live'), findsOneWidget);
    expect(view.draft, 'one more thing');

    composer.dispose();
    store.dispose();
    view.dispose();
  });

  testWidgets('counts an appended event once while reading older content', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();
    expect(view.following, isFalse);
    expect(view.unseen, 0);

    // An event the session appended while the person reads older content is
    // counted once, and the jump control names it.
    store.onUpdate(_appendStep(store, 'step:41'));
    await tester.pumpAndSettle();
    expect(view.unseen, 1);
    expect(find.textContaining('· 1 new'), findsOneWidget);

    // A clock tick appends nothing.
    await tester.pump(const Duration(seconds: 5));
    await tester.pump(const Duration(seconds: 5));
    expect(view.unseen, 1);

    // A patch that only edits a node the tree already holds appends nothing.
    store.onUpdate(_editStep(store, 'step:40', '${_headline(40)} again'));
    await tester.pumpAndSettle();
    expect(view.unseen, 1);

    // A second patch appends its own event, which is counted once too.
    store.onUpdate(
      _appendStep(store, 'step:42', headline: 'Another appended step'),
    );
    await tester.pumpAndSettle();
    expect(view.unseen, 2);
    expect(find.textContaining('· 2 new'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('jump to live clears the unseen count', (tester) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();
    store.onUpdate(_appendStep(store, 'step:41'));
    await tester.pumpAndSettle();
    expect(view.unseen, 1);

    await tester.tap(find.textContaining('Jump to live'));
    await tester.pumpAndSettle();

    expect(view.unseen, 0);
    expect(view.following, isTrue);
    expect(find.textContaining('Jump to live'), findsNothing);

    store.dispose();
    view.dispose();
  });

  testWidgets('a snapshot replay counts nothing as unseen', (tester) async {
    var snapshot = transcriptFixture(steps: 40);
    final store = StackStore(
      BridgeClient(_UnusedTransport()),
      's-1',
      fetcher: (sessionId, subagentId) async => snapshot,
    );
    await store.refresh();
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();
    expect(view.following, isFalse);

    // A snapshot the bridge read again is the whole tree, never events the
    // session appended: the step it added while the page was away is counted
    // as seen.
    snapshot = _snapshotWithStep(snapshot, 'step:41', 'A snapshot read again');
    await store.refresh();
    await tester.pumpAndSettle();
    expect(view.unseen, 0);
    expect(find.textContaining('Jump to live'), findsOneWidget);

    // The events that arrive after the snapshot are the session's, and counted.
    store.onUpdate(
      _appendStep(store, 'step:42', headline: 'An event the session sent'),
    );
    await tester.pumpAndSettle();
    expect(view.unseen, 1);

    store.dispose();
    view.dispose();
  });

  testWidgets('keeps the reading place when an activity group opens above it', (
    tester,
  ) async {
    final store = StackStore.seeded(_grouped(steps: 40));
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();
    expect(view.following, isFalse);
    final anchor = view.anchor;
    expect(anchor, isNotNull);
    final step = _stepOfNode(anchor!.nodeId);
    expect(step, isNotNull);
    final before = _topOfNode(tester, anchor.nodeId);

    // The group of the step above the top edge opens: the rows above the
    // person move, and what they were reading stays where it is.
    final groups = projectActivity(store, [
      for (final row in flattenRows(store, view)) row.id,
    ]);
    final above = groups.firstWhere(
      (group) => group.ids.contains('tool:${step! - 1}-1'),
    );
    expect(above.isGrouped, isTrue);
    view.toggleGroup(above.firstId);
    await tester.pumpAndSettle();

    expect(view.groupExpanded(above.firstId), isTrue);
    expect(_topOfNode(tester, anchor.nodeId), closeTo(before, 0.5));

    store.dispose();
    view.dispose();
  });

  testWidgets('keeps the reading place when a patch adds a row above it', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState()..density = Density.full;
    await pumpThread(tester, store: store, view: view);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();
    final anchor = view.anchor!;
    final step = _stepOfNode(anchor.nodeId)!;
    final before = _topOf(tester, step);
    final pixels = _position(tester).pixels;

    // A patch rewraps the step above the top edge: one more row stands above
    // the anchor, so the list scrolls by the difference instead of leaving
    // the person on a row they were not reading.
    final above = 'step:${step - 1}';
    store.onUpdate(<String, dynamic>{
      'kind': 'stack_patch',
      'rev': store.rev + 1,
      'baseRev': store.rev,
      'roots': store.roots,
      'upsert': [
        {
          'id': above,
          'kind': 'step',
          'parent': 'turn:1',
          'children': ['tool:${step - 1}', 'tool:above'],
          'step': {'headline': _headline(step - 1)},
        },
        {
          'id': 'tool:above',
          'kind': 'tool',
          'parent': above,
          'tool': {
            'name': 'file.read',
            'display': 'Read file',
            'verb': 'read',
            'calls': [
              {
                'callID': 'c-above',
                'target': 'b.dart',
                'summaryLine': '12 lines',
              },
            ],
          },
        },
      ],
    });
    await tester.pumpAndSettle();

    expect(view.following, isFalse);
    expect(_topOf(tester, step), closeTo(before, 0.5));
    expect(_position(tester).pixels, greaterThan(pixels));

    store.dispose();
    view.dispose();
  });

  testWidgets('a removed anchor keeps the list where it is', (tester) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();
    final anchor = view.anchor!;
    final step = _stepOfNode(anchor.nodeId)!;
    final pixels = _position(tester).pixels;
    final removed = 'step:$step';

    // A patch removes the row the person was reading: the place becomes a row
    // the list does draw, and the list is never moved to a row it cannot
    // find.
    store.onUpdate(<String, dynamic>{
      'kind': 'stack_patch',
      'rev': store.rev + 1,
      'baseRev': store.rev,
      'roots': store.roots,
      'upsert': [
        {
          'id': 'turn:1',
          'kind': 'turn',
          'children': [
            for (final child in store.node('turn:1')!.children!)
              if (child != removed) child,
          ],
        },
      ],
      'remove': [removed, 'tool:$step'],
    });
    await tester.pumpAndSettle();

    expect(tester.takeException(), isNull);
    expect(store.node(removed), isNull);
    expect(view.anchor, isNotNull);
    expect(view.anchor!.nodeId, isNot(removed));
    expect(view.following, isFalse);
    expect(_position(tester).pixels, closeTo(pixels, 1));

    store.dispose();
    view.dispose();
  });

  testWidgets('an unseen completion counts once while reading older content', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();

    store.onUpdate(<String, dynamic>{
      'kind': 'stack_patch',
      'rev': store.rev + 1,
      'baseRev': store.rev,
      'roots': store.roots,
      'upsert': [
        {
          'id': 'turn:1',
          'kind': 'turn',
          'children': [...?store.node('turn:1')?.children, 'completion:1'],
        },
        {
          'id': 'completion:1',
          'kind': 'completion',
          'parent': 'turn:1',
          'completion': {
            'source': 'job',
            'id': 'job-1',
            'label': 'Bash',
            'outcome': 'finished',
          },
        },
      ],
    });
    await tester.pumpAndSettle();

    // A completion the session appended is one event, counted once.
    expect(view.unseen, 1);
    expect(find.textContaining('· 1 new'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('long scrollback keeps the reading place and counts once', (
    tester,
  ) async {
    final store = fixtureStore(steps: 400);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    final position = _position(tester);
    position.jumpTo(position.maxScrollExtent / 2);
    await tester.pumpAndSettle();
    expect(view.following, isFalse);
    final anchor = view.anchor!;
    final before = _topOfNode(tester, anchor.nodeId);

    store.onUpdate(
      _appendStep(store, 'step:401', headline: 'An appended step'),
    );
    await tester.pumpAndSettle();

    expect(view.anchor!.nodeId, anchor.nodeId);
    expect(_topOfNode(tester, anchor.nodeId), closeTo(before, 0.5));
    expect(view.unseen, 1);

    store.dispose();
    view.dispose();
  });

  testWidgets('a card above a row keeps the reading place', (tester) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    // A card the caller draws for one step: it starts empty and appears
    // above the row while the person reads older content, the way a
    // refreshed card does beside the shared transcript.
    final shown = ValueNotifier<bool>(false);
    addTearDown(shown.dispose);
    tester.view.physicalSize = const Size(900, 700);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Transcript(
          kind: TranscriptKind.coding,
          store: store,
          view: view,
          accessory: (nodeId) => nodeId != 'step:20'
              ? null
              : ValueListenableBuilder<bool>(
                  valueListenable: shown,
                  builder: (context, value, _) => value
                      ? const SizedBox(
                          height: 60,
                          child: Text('A card appeared above the row'),
                        )
                      : const SizedBox.shrink(),
                ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    final position = _position(tester);
    position.jumpTo(position.maxScrollExtent / 2);
    await tester.pumpAndSettle();
    expect(view.following, isFalse);
    final anchor = view.anchor!;
    expect(anchor.nodeId, isNotEmpty);

    // The card appears above the row the person reads: the reading place
    // stays where it was, the parent does not jump and the transcript is
    // not rebuilt or re-counted as unseen.
    shown.value = true;
    await tester.pumpAndSettle();
    expect(find.text('A card appeared above the row'), findsOneWidget);
    expect(view.anchor!.nodeId, anchor.nodeId);
    expect(view.anchor!.offset, closeTo(anchor.offset, 0.5));
    expect(view.unseen, 0);

    // The row the card belongs to is drawn exactly once.
    expect(find.text(_headline(20)), findsOneWidget);

    store.dispose();
    view.dispose();
  });
}
