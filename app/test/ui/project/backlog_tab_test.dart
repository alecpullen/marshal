import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart'
    show BacklogEntryCreate, BacklogEntryUpdate, FactoryReport, FactoryRound;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/backlog_model.dart';
import 'package:marshal_app/src/model/drafts_model.dart' show DraftVersion;
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show WorkItemView;
import 'package:marshal_app/src/ui/factory/checks_tab.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/project/backlog_tab.dart';

import '../../model/support.dart' show factoryItem;
import '../../support/kit.dart';

/// The moment the fixtures are measured against.
final _now = DateTime.utc(2026, 11, 17, 4, 12);

/// One backlog entry as the bridge answers it.
Map<String, Object?> entry({
  required String id,
  String title = 'Tidy the docs',
  String state = 'open',
  int version = 1,
  String? priority,
  List<String>? tags,
  Map<String, Object?>? source,
  Map<String, Object?>? started,
  List<Map<String, Object?>>? links,
}) => {
  'id': id,
  'projectRoot': '/home/u/alpha',
  'title': title,
  'notes': 'The readme first.',
  'tags': tags ?? ['docs'],
  'rank': 'a$version',
  'state': state,
  'priority': ?priority,
  'source': source ?? {'kind': 'person'},
  'started': ?started,
  'links': ?links,
  'version': version,
  'createdAt': '2026-11-17T04:00:00Z',
  'updatedAt': '2026-11-17T04:00:00Z',
};

/// The working draft a start answers with.
Map<String, Object?> draft() => {
  'id': 'draft-1',
  'projectRoot': '/home/u/alpha',
  'version': 1,
  'state': 'editing',
  'content': {
    'title': 'Tidy the docs',
    'plan': 'The readme first.',
    'spec': '',
    'repoId': 'repo-1',
    'targetBranchOverride': '',
    'workspaceOverride': '',
    'implementerOverride': '',
    'reviewerOverride': '',
    'reviewerInstructions': '',
    'maxRoundsOverride': '',
    'ciPollOverride': '',
    'ciWaitOverride': '',
    'checksMode': '',
    'expectedChecksText': '',
    'native': true,
    'nativeChosen': true,
    'implementerAuto': true,
    'noRequiredCiAcknowledged': true,
    'backlogEntryId': 'entry-1',
  },
  'updatedAt': '2026-11-17T04:00:00Z',
};

/// A transport that answers the backlog routes the way the bridge does, and
/// records what it was asked: an in-memory bridge, so a widget test needs no
/// socket.
class _Backlog implements Transport {
  _Backlog({List<Map<String, Object?>>? entries}) : entries = [...?entries];

  /// The list the bridge holds, in its order.
  final List<Map<String, Object?>> entries;

  /// What the bridge was asked, as `METHOD path`.
  final calls = <String>[];

  /// The bodies it was sent, one per call that carried one.
  final bodies = <Object?>[];

  int _version = 10;

  @override
  Future<Response> send(Request request) async {
    calls.add('${request.method} ${request.path}');
    if (request.body != null) bodies.add(request.body);
    final path = request.path;
    if (request.method == 'GET' && path == '/api/factory/backlog') {
      return _json({'entries': entries});
    }
    if (request.method == 'POST' && path == '/api/factory/backlog') {
      final create = request.body! as BacklogEntryCreate;
      final created = entry(
        id: 'entry-new',
        title: create.title,
        version: _version++,
      );
      entries.add(created);
      return _json({'entry': created});
    }
    if (request.method == 'PUT' && path.startsWith('/api/factory/backlog/')) {
      final id = path.split('/').last;
      final update = request.body! as BacklogEntryUpdate;
      final at = entries.indexWhere((each) => each['id'] == id);
      final updated = {
        ...entries[at],
        if (update.priority != null)
          'priority': update.priority == FactoryPriority.normal.wire
              ? null
              : update.priority,
        'version': _version++,
      };
      entries[at] = updated;
      return _json({'entry': updated});
    }
    if (request.method == 'POST' && path.endsWith('/start')) {
      final id = path.split('/')[4];
      final started = {
        ...entries.firstWhere((each) => each['id'] == id),
        'state': 'started',
        'started': {'draftId': 'draft-1'},
        'version': _version++,
      };
      final at = entries.indexWhere((each) => each['id'] == id);
      entries[at] = started;
      return _json({'entry': started, 'draft': draft()});
    }
    if (request.method == 'GET' &&
        path.startsWith('/api/factory/working-drafts/')) {
      return _json({'draft': draft()});
    }
    if (request.method == 'DELETE') {
      final id = path.split('/').last;
      entries.removeWhere((each) => each['id'] == id);
      return _json(<String, Object?>{});
    }
    return _json(<String, Object?>{}, status: 404);
  }

  @override
  Stream<String> lines(Request request) =>
      throw StateError('the backlog opens no stream');

  static Response _json(Object body, {int status = 200}) => Response(
    status: status,
    headers: const {'content-type': 'application/json'},
    body: jsonEncode(body),
  );
}

/// A backlog model over one in-memory bridge.
BacklogModel _model(_Backlog bridge) => BacklogModel(
  BridgeClient(bridge),
  projectRoot: '/home/u/alpha',
  now: () => _now,
);

/// Pumps the backlog tab with [model] under the kit's root.
Future<void> _pump(
  WidgetTester tester,
  BacklogModel model, {
  void Function(DraftVersion draft)? onOpenDraft,
  void Function(String itemID)? onOpenItem,
}) async {
  await pumpKit(
    tester,
    BacklogTab(
      backlog: model,
      now: _now,
      onOpenDraft: onOpenDraft,
      onOpenItem: onOpenItem,
    ),
    width: 900,
    height: 1400,
  );
  // The tab reads the list when it mounts.
  await tester.pump();
}

/// Types [text] into the quick-add field and presses Enter.
Future<void> _quickAdd(WidgetTester tester, String text) async {
  final field = find.ancestor(
    of: find.text('Add an entry'),
    matching: find.byType(Field),
  );
  await tester.enterText(
    find.descendant(of: field, matching: find.byType(EditableText)),
    text,
  );
  await tester.pump();
  await tester.testTextInput.receiveAction(TextInputAction.done);
  await tester.pump();
}

/// The entries the tab draws, top to bottom, from the rows' names.
/// The entries the tab draws, in the order it draws them: the open ones in the
/// bridge's rank order (a `RankedList`, so they can be dragged), then any
/// finished ones once their group is open (a plain `Rows`).
List<String> _rows(WidgetTester tester) => [
  for (final list in tester.widgetList<RankedList>(find.byType(RankedList)))
    for (final item in list.items) item.title,
  for (final rows in tester.widgetList<Rows>(find.byType(Rows)))
    for (final row in rows.rows) row.name,
];

/// One work item with one review finding, as the Checks tab draws it.
WorkItemView _findingItem() {
  final review = FactoryReport.fromJson({
    'operationId': 'effect-reviewer',
    'outcome': 'findings',
    'summary': 'One finding.',
    'question': '',
    'reason': '',
    'baseSha': 'base-1',
    'headSha': 'head-1',
    'inputsAccessible': true,
    'findings': [
      {
        'severity': 'minor',
        'path': 'app/lib/src/ui/factory/checks_tab.dart',
        'line': 42,
        'title': 'Name the finding in the row',
      },
    ],
  });
  final round = FactoryRound.fromJson({
    'number': 1,
    'approvalRevision': 1,
    'implementEffectId': 'effect-implementer',
    'baseSha': 'base-1',
    'headSha': 'head-1',
    'treeSha': 'tree-1',
    'ci': null,
    'implementation': null,
    'review': review.toJson(),
    'startedAt': '2026-11-17T04:00:00Z',
    'finishedAt': '2026-11-17T04:30:00Z',
  });
  return WorkItemView.of(
    'local',
    factoryItem(id: 'item-1', title: 'Draft the intake', rounds: [round]),
  );
}

void main() {
  testWidgets('quick add puts an entry at the bottom', (tester) async {
    final bridge = _Backlog(
      entries: [
        entry(id: 'entry-1', title: 'Tidy the docs'),
        entry(id: 'entry-2', title: 'Add a lint rule', version: 2),
      ],
    );
    final model = _model(bridge);
    addTearDown(model.dispose);

    await _pump(tester, model);
    expect(_rows(tester), ['Tidy the docs', 'Add a lint rule']);

    await _quickAdd(tester, 'Ship the intake');

    // The bridge was asked to add it, and the answer is the last row.
    expect(bridge.calls, contains('POST /api/factory/backlog'));
    expect(
      (bridge.bodies.last! as BacklogEntryCreate).title,
      'Ship the intake',
    );
    expect(_rows(tester), [
      'Tidy the docs',
      'Add a lint rule',
      'Ship the intake',
    ]);
  });

  testWidgets('start opens the working draft', (tester) async {
    final bridge = _Backlog(entries: [entry(id: 'entry-1')]);
    final model = _model(bridge);
    addTearDown(model.dispose);
    final opened = <DraftVersion>[];

    await _pump(tester, model, onOpenDraft: opened.add);
    await tester.tap(find.text('Tidy the docs'));
    await tester.pumpAndSettle();

    // The entry's sheet offers the start, which creates the draft it becomes.
    await tester.tap(find.text('Start it'));
    await tester.pumpAndSettle();

    expect(bridge.calls, contains('POST /api/factory/backlog/entry-1/start'));
    expect(opened, hasLength(1));
    expect(opened.single.version, 1);
    expect(opened.single.title, 'Tidy the docs');
    // The entry is started, so it is drawn as such.
    expect(model.entryOf('entry-1')?.state, 'started');
  });

  testWidgets('a started entry opens its draft', (tester) async {
    final bridge = _Backlog(
      entries: [
        entry(id: 'entry-1', state: 'started', started: {'draftId': 'draft-1'}),
      ],
    );
    final model = _model(bridge);
    addTearDown(model.dispose);
    final opened = <DraftVersion>[];

    await _pump(tester, model, onOpenDraft: opened.add);
    await tester.tap(find.text('Tidy the docs'));
    await tester.pumpAndSettle();

    // A started entry has no Start to offer, so tapping it opens the working
    // draft its start record names rather than its own sheet.
    expect(bridge.calls, contains('GET /api/factory/working-drafts/draft-1'));
    expect(opened, hasLength(1));
    expect(opened.single.title, 'Tidy the docs');
    expect(opened.single.version, 1);
    expect(find.text('Backlog entry'), findsNothing);
  });

  testWidgets('a finding becomes an entry', (tester) async {
    final bridge = _Backlog(entries: const []);
    final model = _model(bridge);
    addTearDown(model.dispose);
    final item = _findingItem();

    await pumpKit(
      tester,
      ChecksTab(
        item: item,
        onAddToBacklog: (finding, index) async {
          final created = await model.addFinding(
            itemID: item.id,
            itemTitle: item.title,
            round: finding.round,
            index: index,
            title: finding.title,
            notes: finding.detail,
          );
          return created == null
              ? (words: model.failure ?? 'It was not added.', ok: false)
              : (words: 'In the backlog: ${created.title}', ok: true);
        },
      ),
      width: 900,
      height: 1400,
    );
    await tester.pump();

    // The finding opens its own action, which sends it to the backlog.
    await tester.tap(find.text('Name the finding in the row'));
    await tester.pump();
    await tester.tap(find.text('Add to backlog'));
    await tester.pump();

    expect(bridge.calls, contains('POST /api/factory/backlog'));
    final body = bridge.bodies.last! as BacklogEntryCreate;
    expect(body.title, 'Name the finding in the row');
    expect(body.notes, contains('checks_tab.dart'));
    expect([for (final link in body.links!) link.kind], ['finding', 'item']);
    // The finding's link names the item, the round the review came from and
    // the finding's index in it (spec §6.1).
    expect(
      [for (final link in body.links!) link.ref],
      ['item-1/1/0', 'item-1'],
    );
    // It says where it went.
    expect(
      find.text('In the backlog: Name the finding in the row'),
      findsOneWidget,
    );
  });

  testWidgets('finished entries are grouped', (tester) async {
    final bridge = _Backlog(
      entries: [
        entry(id: 'entry-1', title: 'Tidy the docs'),
        entry(
          id: 'entry-2',
          title: 'Ship the intake',
          state: 'done',
          version: 2,
        ),
        entry(
          id: 'entry-3',
          title: 'Drop the old panel',
          state: 'dropped',
          version: 3,
        ),
      ],
    );
    final model = _model(bridge);
    addTearDown(model.dispose);

    await _pump(tester, model);

    // What is open is drawn; what is finished is behind its own label.
    expect(_rows(tester), ['Tidy the docs']);
    expect(find.text('Finished'), findsOneWidget);
    expect(find.text('2'), findsWidgets);

    await tester.tap(find.text('Show'));
    await tester.pump();

    expect(_rows(tester), [
      'Tidy the docs',
      'Ship the intake',
      'Drop the old panel',
    ]);
    expect(model.entryOf('entry-2')?.state, 'done');
    expect(model.entryOf('entry-3')?.state, 'dropped');
  });

  testWidgets('delete confirms first', (tester) async {
    final bridge = _Backlog(entries: [entry(id: 'entry-1')]);
    final model = _model(bridge);
    addTearDown(model.dispose);

    await _pump(tester, model);
    await tester.tap(find.text('Tidy the docs'));
    await tester.pumpAndSettle();

    await tester.tap(find.text('Delete this entry'));
    await tester.pumpAndSettle();

    // The confirmation names what is lost, and nothing has been deleted yet.
    expect(find.text('Delete "Tidy the docs"?'), findsOneWidget);
    expect(find.textContaining('The entry is deleted.'), findsOneWidget);
    expect(bridge.calls.where((call) => call.startsWith('DELETE')), isEmpty);

    await tester.tap(find.text('Delete it'));
    await tester.pumpAndSettle();

    expect(bridge.calls, contains('DELETE /api/factory/backlog/entry-1'));
    expect(model.entryOf('entry-1'), isNull);
  });

  test('a review is named as the source', () {
    expect(BacklogTab.sourceWords('factory', null), 'From a review');
  });

  testWidgets('a non-normal entry shows a priority pill and normal is silent', (
    tester,
  ) async {
    final bridge = _Backlog(
      entries: [
        entry(id: 'entry-1', title: 'Urgent one', priority: 'urgent'),
        entry(id: 'entry-2', title: 'High one', priority: 'high'),
        entry(id: 'entry-3', title: 'Normal one'),
        entry(id: 'entry-4', title: 'Low one', priority: 'low'),
      ],
    );
    final model = _model(bridge);
    addTearDown(model.dispose);

    await _pump(tester, model);

    expect(find.text('Urgent'), findsOneWidget);
    expect(find.text('High'), findsOneWidget);
    expect(find.text('Low'), findsOneWidget);
    // Normal stays silent: no chip carries the word "Normal" in the list.
    expect(find.text('Normal'), findsNothing);
  });

  testWidgets('choosing a tier in the entry sheet sets its priority', (
    tester,
  ) async {
    final bridge = _Backlog(entries: [entry(id: 'entry-1')]);
    final model = _model(bridge);
    addTearDown(model.dispose);

    await _pump(tester, model);
    await tester.tap(find.text('Tidy the docs'));
    await tester.pumpAndSettle();

    // The entry's sheet offers the priority picker, anchored on the tier in
    // force.
    expect(find.text('Priority'), findsOneWidget);
    await tester.tap(find.text('Normal'));
    await tester.pump();
    await tester.tap(find.text('High'));
    await tester.pump();

    expect(bridge.calls, contains('PUT /api/factory/backlog/entry-1'));
    final body = bridge.bodies.last! as BacklogEntryUpdate;
    expect(body.priority, 'high');
    expect(model.entryOf('entry-1')?.priority, 'high');
  });

  testWidgets('a finished entry keeps its priority pill', (tester) async {
    final bridge = _Backlog(
      entries: [
        entry(id: 'entry-1', title: 'Open one'),
        entry(id: 'entry-2', title: 'Done one', state: 'done', priority: 'low'),
      ],
    );
    final model = _model(bridge);
    addTearDown(model.dispose);

    await _pump(tester, model);
    await tester.tap(find.text('Show'));
    await tester.pump();

    expect(find.text('Low'), findsOneWidget);
  });

  testWidgets('an entry from a review can open its item', (tester) async {
    final bridge = _Backlog(
      entries: [
        entry(
          id: 'entry-1',
          title: 'Name it plainly',
          tags: ['review', 'nit'],
          source: {'kind': 'factory'},
          links: [
            {
              'kind': 'finding',
              'ref': 'item-1/1/0',
              'title': 'Name it plainly',
            },
            {'kind': 'item', 'ref': 'item-1', 'title': 'Draft the intake'},
          ],
        ),
      ],
    );
    final model = _model(bridge);
    addTearDown(model.dispose);
    final opened = <String>[];

    await _pump(tester, model, onOpenItem: opened.add);
    await tester.tap(find.text('Name it plainly'));
    await tester.pumpAndSettle();

    expect(find.text('Backlog entry'), findsOneWidget);
    // The row's description and the sheet's heading both carry the source words.
    expect(find.textContaining('From a review'), findsWidgets);
    await tester.tap(find.text('Open the item'));
    await tester.pumpAndSettle();

    expect(opened, ['item-1']);
    // The item opens in the screen under the sheet, so the sheet is gone: one
    // left on top would cover the thing the tap opened.
    expect(find.text('Backlog entry'), findsNothing);
  });

  testWidgets('"Open the item" needs an item link and somewhere to open it', (
    tester,
  ) async {
    final bridge = _Backlog(
      entries: [
        entry(
          id: 'entry-1',
          title: 'Name it plainly',
          links: [
            {
              'kind': 'finding',
              'ref': 'item-1/1/0',
              'title': 'Name it plainly',
            },
            {'kind': 'item', 'ref': 'item-1', 'title': 'Draft the intake'},
          ],
        ),
        entry(id: 'entry-2', title: 'Tidy the note'),
      ],
    );
    final model = _model(bridge);
    addTearDown(model.dispose);

    // A tab with nowhere to open an item draws no button, even for an entry
    // that names one.
    await _pump(tester, model);
    await tester.tap(find.text('Name it plainly'));
    await tester.pumpAndSettle();
    expect(find.text('Open the item'), findsNothing);
    await tester.tap(find.text('Close'));
    await tester.pumpAndSettle();

    // A tab that can open items draws none for an entry that names no item.
    await _pump(tester, model, onOpenItem: (_) {});
    await tester.tap(find.text('Tidy the note'));
    await tester.pumpAndSettle();
    expect(find.text('Open the item'), findsNothing);
  });
}
