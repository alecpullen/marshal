import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/handoff_choices.dart';
import 'package:marshal_app/src/model/handoff_model.dart';
import 'package:marshal_app/src/model/plan_handoff_model.dart';
import 'package:marshal_app/src/model/plan_snapshot.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/ui/kit/kit.dart' hide ThreadKind;
import 'package:marshal_app/src/ui/thread/plan_handoff_sheet.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';

/// A planning thread whose transcript ends with what the agent wrote, so the
/// plan's first text is a real answer rather than a fixture string.
StackStore _store({String? answer}) => StackStore.seeded(
  StackSnapshot(
    sessionID: 's-1',
    rev: 1,
    roots: const ['turn:1'],
    nodes: [
      WireNode(
        id: 'turn:1',
        kind: 'turn',
        children: [if (answer != null) 'final:1'],
      ),
      if (answer != null)
        WireNode(
          id: 'final:1',
          kind: 'final',
          parent: 'turn:1',
          message: WireMessage(role: 'assistant', content: answer),
        ),
    ],
  ),
);

ThreadRef _thread({
  bool planning = true,
  ThreadStatus status = ThreadStatus.idle,
}) => ThreadRef(
  host: 'local',
  id: 'a-1',
  project: '/home/u/marshal',
  title: 'Clean up the fixtures',
  kind: ThreadKind.agent,
  status: status,
  headline: '',
  planning: planning,
  lastActive: DateTime.utc(2026, 12, 1, 4),
);

const _answer = '## Task 1\nMap the fixtures.\n\n## Task 2\nDelete the rest.\n';

/// The files the thread's worktree changed.
const _files = [
  DiffFile(path: 'internal/repo/fixtures.go', added: 12, removed: 3),
  DiffFile(path: 'internal/repo/fixtures_test.go', added: 40, removed: 0),
];

/// What a capture answers: the text it was sent, frozen, with the paths it
/// refused when [refused].
PlannerSnapshotReply _reply(
  PlannerSnapshotRequest request, {
  String id = 'snap-1',
  List<PlannerRejection> refused = const [],
}) => PlannerSnapshotReply(
  id: id,
  sha256: 'a1b2c3d4e5f6',
  baseCommit: 'c0ffee1',
  artifacts: [
    PlannerSnapshotArtifact(kind: 'plan', content: request.plan, sha256: 'p1'),
    if (request.spec.isNotEmpty)
      PlannerSnapshotArtifact(
        kind: 'spec',
        content: request.spec,
        sha256: 's1',
      ),
  ],
  files: const [],
  createdAt: '2026-12-01T04:00:00Z',
  rejected: refused,
);

/// The host's own choices: one repository the factory can use, one profile.
const _choices = HandoffChoices(
  repositories: [
    HandoffRepository(
      id: 'repo-1',
      url: 'https://github.com/acme/marshal',
      branch: 'main',
      forge: 'github',
      credential: RepositoryCredential.ready,
    ),
  ],
  models: [
    ModelChoice(ref: 'local/single', provider: 'local', model: 'single'),
  ],
  defaultModel: 'local/single',
  reviewerModel: 'local/single',
  configuredProviders: const {'local'},
);

FactoryItem _item(String id, FactoryCreate draft) => FactoryItem.fromJson({
  'id': id,
  'title': draft.title,
  'state': 'draft',
  'stage': 'plan',
  'repoId': draft.config.repoID,
  'projectRoot': draft.config.projectRoot,
  'hostId': draft.config.hostID,
  'branch': 'factory/$id',
  'baseSha': 'base-1',
  'version': 1,
  'draft': {
    'requestId': draft.requestID,
    'title': draft.title,
    'plan': draft.plan,
    'spec': draft.spec,
    'config': draft.config.toJson(),
  },
  'approvals': <Object?>[],
  'grants': <Object?>[],
  'rounds': <Object?>[],
  'workers': <Object?>[],
  'prs': <Object?>[],
  'effects': <Object?>[],
  'history': <Object?>[],
  'createdAt': '2026-12-01T04:00:00Z',
  'approvedAt': '',
  'updatedAt': '2026-12-01T04:00:00Z',
});

/// One planning thread's screen, with the handoff its header opens: the model
/// is the place's, as the shell keeps it, so closing a sheet loses nothing.
class _Host extends StatefulWidget {
  _Host({
    required this.thread,
    required this.store,
    this.files,
    this.capture,
    this.handoffRefusal,
    this.hasFactory = true,
    this.onItem,
  });

  final ThreadRef thread;
  final StackStore store;
  final List<DiffFile>? files;

  /// The handoffs the sheet froze and the reviews it approved, so a test reads
  /// what was sent rather than what was drawn.
  final captures = <PlannerSnapshotRequest>[];
  final created = <FactoryCreate>[];

  /// What the capture answers, or the reply a test scripts.
  final Future<PlannerSnapshotReply> Function(PlannerSnapshotRequest request)?
  capture;

  /// What the snapshot handoff route throws instead of an item, when it does.
  final Object? handoffRefusal;

  final bool hasFactory;

  /// Where a handoff's item goes, as opening the work item does.
  final void Function(String item)? onItem;

  @override
  State<_Host> createState() => _HostState();
}

class _HostState extends State<_Host> {
  late final PlanHandoffModel? _plan = widget.hasFactory
      ? PlanHandoffModel(
          agentID: widget.thread.id,
          lastAnswer: () => finalAnswerOf(widget.store),
          changed: widget.files == null
              ? null
              : () async => DiffResult(files: widget.files!),
          capture: (request) {
            widget.captures.add(request);
            return widget.capture?.call(request) ??
                Future.value(_reply(request));
          },
        )
      : null;

  @override
  void dispose() {
    _plan?.dispose();
    super.dispose();
  }

  /// The review the freeze is bound to, built as the shell builds it.
  Future<HandoffModel> _review(PlanSnapshot snapshot) async {
    final review = HandoffModel(
      defaults: const ProjectDefaults(repoID: 'repo-1', maxRounds: 3),
      projectRoot: widget.thread.project,
      title: widget.thread.title,
      plan: snapshot.plan,
      spec: snapshot.spec,
      choices: _choices,
      reviewedSnapshot: snapshot,
      agentID: _plan!.agentID,
      create: (draft) async {
        widget.created.add(draft);
        final refusal = widget.handoffRefusal;
        if (refusal != null) throw refusal;
        return _item('item-${widget.created.length}', draft);
      },
      handoffSnapshot: (planner, snapshotID, request) async {
        widget.created.add(request);
        final refusal = widget.handoffRefusal;
        if (refusal != null) throw refusal;
        return _item('item-${widget.created.length}', request);
      },
    );
    // The bridge needs a check or the acknowledgement before it stores an item.
    review.setNoRequiredCIAcknowledged(true);
    return review;
  }

  @override
  Widget build(BuildContext context) => ThreadScreen(
    thread: widget.thread,
    store: widget.store,
    view: ThreadViewState(),
    onHandToFactory: _plan == null ? null : () => unawaited(_open(context)),
  );

  Future<void> _open(BuildContext context) async {
    final item = await showPlanHandoffSheet(
      context,
      _plan!,
      host: widget.thread.host,
      review: _review,
    );
    if (item != null) widget.onItem?.call(item);
  }
}

/// The handoff a screen would open, so the sheet is pumped on its own too.
PlanHandoffModel _model({
  List<PlannerSnapshotRequest>? captures,
  List<DiffFile>? files,
  String? answer = _answer,
}) {
  final model = PlanHandoffModel(
    agentID: 'a-1',
    lastAnswer: () => answer,
    changed: files == null ? null : () async => DiffResult(files: files),
    capture: (request) async {
      captures?.add(request);
      return _reply(request);
    },
  );
  addTearDown(model.dispose);
  return model;
}

Future<void> _pump(
  WidgetTester tester,
  Widget home, {
  double width = 1200,
}) async {
  tester.view.physicalSize = Size(width, 900);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  tester.platformDispatcher.accessibilityFeaturesTestValue =
      const FakeAccessibilityFeatures(disableAnimations: true);
  addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
  // A screen pumped after another is a new one: nothing of the last one's
  // state survives into it.
  await tester.pumpWidget(const SizedBox());
  await tester.pumpWidget(EmberApp(brightness: Brightness.light, home: home));
  await tester.pumpAndSettle();
}

/// What the header's handoff control says when it cannot be pressed.
String? _why(WidgetTester tester) {
  final control = find.ancestor(
    of: find.text('Hand to the factory'),
    matching: find.byType(Tip),
  );
  if (control.evaluate().isEmpty) return null;
  return tester.widget<Tip>(control.first).message;
}

/// The text the Plan field holds.
String _planText(WidgetTester tester) {
  final field = find.ancestor(
    of: find.text('Plan'),
    matching: find.byType(Field),
  );
  final editable = find.descendant(
    of: field.first,
    matching: find.byType(EditableText),
  );
  return tester.widget<EditableText>(editable.first).controller.text;
}

/// The header's handoff control: the sheet it opens carries the same words as
/// its title, so the control is named by its button.
Finder get _handoffControl => find.widgetWithText(Btn, 'Hand to the factory');

/// The field named [label], as a finder.
Finder _field(String label) =>
    find.ancestor(of: find.text(label), matching: find.byType(Field)).first;

void main() {
  // The control's four reasons are the thread's, in the plan's own order, and
  // each is the tooltip the faint control carries (external agents plan 5,
  // task 7).
  testWidgets('the control says why it cannot be pressed', (tester) async {
    await _pump(
      tester,
      _Host(
        thread: _thread(status: ThreadStatus.running),
        store: _store(answer: _answer),
      ),
    );
    expect(_why(tester), 'The agent is still writing');

    await _pump(
      tester,
      _Host(
        thread: _thread(status: ThreadStatus.needsYou),
        store: _store(answer: _answer),
      ),
    );
    expect(_why(tester), 'Answer the agent first');

    await _pump(tester, _Host(thread: _thread(), store: _store()));
    expect(_why(tester), 'The agent has not written a plan yet');

    await _pump(
      tester,
      _Host(
        thread: _thread(),
        store: _store(answer: _answer),
        hasFactory: false,
      ),
    );
    expect(_why(tester), 'This host has no factory');
  });

  testWidgets('a thread everything is ready for offers it', (tester) async {
    await _pump(
      tester,
      _Host(
        thread: _thread(),
        store: _store(answer: _answer),
      ),
    );
    expect(find.text('Hand to the factory'), findsOneWidget);
    expect(_why(tester), isNull);
  });

  testWidgets('a thread that is not planning has no control', (tester) async {
    await _pump(
      tester,
      _Host(
        thread: _thread(planning: false),
        store: _store(answer: _answer),
      ),
    );
    expect(find.text('Hand to the factory'), findsNothing);
  });

  testWidgets('the plan begins as the last answer', (tester) async {
    await _pump(
      tester,
      _Host(
        thread: _thread(),
        store: _store(answer: _answer),
      ),
    );
    await tester.tap(_handoffControl);
    await tester.pumpAndSettle();

    expect(_planText(tester), _answer);
    // The summary line under it counts the tasks it read.
    expect(find.textContaining('2 tasks'), findsOneWidget);
  });

  testWidgets('editing and going back keeps the plan', (tester) async {
    final host = _Host(
      thread: _thread(),
      store: _store(answer: _answer),
    );
    await _pump(tester, host);

    await tester.tap(_handoffControl);
    await tester.pumpAndSettle();
    await tester.enterText(
      find.descendant(of: _field('Plan'), matching: find.byType(EditableText)),
      '## Task 1\nThe person\'s own plan.\n',
    );
    await tester.pump();

    await tester.tap(find.widgetWithText(Btn, 'Cancel'));
    await tester.pumpAndSettle();
    expect(find.text('Plan'), findsNothing);

    // Going back to the conversation and opening the sheet again loses
    // nothing: the text belongs to the thread, not to the sheet.
    await tester.tap(_handoffControl);
    await tester.pumpAndSettle();
    expect(_planText(tester), '## Task 1\nThe person\'s own plan.\n');
  });

  testWidgets(
    'no file is selected at first, and only the selected are frozen',
    (tester) async {
      final host = _Host(
        thread: _thread(),
        store: _store(answer: _answer),
        files: _files,
      );
      await _pump(tester, host);
      await tester.tap(_handoffControl);
      await tester.pumpAndSettle();

      // The group is drawn with every file unselected.
      expect(find.text('FILES TO INCLUDE'), findsOneWidget);
      expect(find.text('Not included'), findsNWidgets(2));
      expect(find.text('Included'), findsNothing);

      // One is chosen, and only that one is sent.
      await tester.tap(find.text('internal/repo/fixtures.go'));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(Btn, 'Include this file'));
      await tester.pumpAndSettle();
      expect(find.text('Included'), findsOneWidget);

      await tester.tap(find.widgetWithText(Btn, 'Freeze and review'));
      await tester.pumpAndSettle();
      expect(host.captures.single.paths, ['internal/repo/fixtures.go']);
    },
  );

  testWidgets('the refused paths are named with their reasons', (tester) async {
    final host = _Host(
      thread: _thread(),
      store: _store(answer: _answer),
      files: _files,
      capture: (request) async => _reply(
        request,
        refused: const [
          PlannerRejection(
            path: 'internal/repo/generated.go',
            reason: 'the file is generated',
          ),
        ],
      ),
    );
    await _pump(tester, host);
    await tester.tap(_handoffControl);
    await tester.pumpAndSettle();
    await tester.tap(find.text('internal/repo/fixtures.go'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Btn, 'Include this file'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Btn, 'Freeze and review'));
    await tester.pumpAndSettle();

    // Nothing is dropped silently: the path and the reason are both read, and
    // the person chooses between them and the files that were captured.
    expect(find.text('internal/repo/generated.go'), findsWidgets);
    expect(find.text('the file is generated'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Review without them'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Back'), findsOneWidget);

    await tester.tap(find.widgetWithText(Btn, 'Review without them'));
    await tester.pumpAndSettle();
    expect(find.text('Create the factory draft'), findsOneWidget);
  });

  testWidgets('the review shows the frozen text, not the later field', (
    tester,
  ) async {
    final host = _Host(
      thread: _thread(),
      store: _store(answer: _answer),
    );
    await _pump(tester, host);
    await tester.tap(_handoffControl);
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Btn, 'Freeze and review'));
    await tester.pumpAndSettle();

    // The evidence the review draws is what the capture froze.
    expect(find.textContaining('Map the fixtures'), findsWidgets);
    expect(host.captures.single.plan, _answer);
  });

  testWidgets('a moved branch offers to hand off without the files', (
    tester,
  ) async {
    final host = _Host(
      thread: _thread(),
      store: _store(answer: _answer),
      files: _files,
      handoffRefusal: BridgeFailure(
        409,
        '{"error":"These files were changed against c0ffee1, and main is now '
        'at deadbee. Bring the thread up to date and freeze it again, or '
        'hand off the plan without files.","code":"plan_base_moved"}',
      ),
    );
    await _pump(tester, host);
    await tester.tap(_handoffControl);
    await tester.pumpAndSettle();
    await tester.tap(find.text('internal/repo/fixtures.go'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Btn, 'Include this file'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Btn, 'Freeze and review'));
    await tester.pumpAndSettle();

    // The bridge's own words, and the way out it names.
    await tester.tap(find.widgetWithText(Btn, 'Create the factory draft'));
    await tester.pumpAndSettle();
    expect(find.textContaining('the target branch'), findsNothing);
    expect(
      find.textContaining('hand off the plan without files'),
      findsWidgets,
    );
    expect(find.widgetWithText(Btn, 'Hand off without files'), findsOneWidget);

    // Taking it freezes the same text with no files at all.
    final withoutFiles = find.widgetWithText(Btn, 'Hand off without files');
    await tester.ensureVisible(withoutFiles);
    await tester.pump();
    await tester.tap(withoutFiles);
    await tester.pumpAndSettle();
    await tester.pumpAndSettle();
    expect(host.captures, hasLength(2));
    expect(host.captures.last.plan, _answer);
    expect(host.captures.last.paths, isEmpty);
    expect(find.text('Create the factory draft'), findsOneWidget);
  });

  testWidgets('a second handoff makes a second item', (tester) async {
    final items = <String>[];
    final host = _Host(
      thread: _thread(),
      store: _store(answer: _answer),
      onItem: items.add,
    );
    await _pump(tester, host);

    for (var i = 0; i < 2; i++) {
      await tester.tap(_handoffControl);
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(Btn, 'Freeze and review'));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(Btn, 'Create the factory draft'));
      await tester.pumpAndSettle();
    }

    // The planning thread stays as it is, and can be handed off again: each
    // handoff is its own capture and its own item.
    expect(host.captures, hasLength(2));
    expect(host.created, hasLength(2));
    expect(host.created.first.requestID, isNot(host.created.last.requestID));
    expect(items, ['item-1', 'item-2']);
  });

  testWidgets('the sheet fits at 390 pixels', (tester) async {
    final model = _model(files: _files);
    await _pump(tester, planHandoffSheet(model, host: 'local'), width: 390);

    expect(tester.takeException(), isNull);
    final sideways = [
      for (final scrollable in tester.stateList<ScrollableState>(
        find.byType(Scrollable),
      ))
        if (scrollable.position.axis == Axis.horizontal &&
            scrollable.position.maxScrollExtent > 0)
          scrollable.widget,
    ];
    expect(sideways, isEmpty);
  });
}
