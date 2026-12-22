import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/work_item_model.dart'
    show WorkItemView, retryLabel;
import 'package:marshal_app/src/ui/factory/work_item_header.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// The work-item page's header (D11): a breadcrumb that copies its id, a title
/// row with at most two buttons and `⋯`, and one meta line.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);
  String? clipboard;

  void captureClipboard() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(SystemChannels.platform, (call) async {
          if (call.method == 'Clipboard.setData') {
            clipboard = (call.arguments as Map)['text'] as String?;
          }
          return null;
        });
    addTearDown(() {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(SystemChannels.platform, null);
      clipboard = null;
    });
  }

  WorkItemMeta metaOf({
    String stageWords = 'Implement · round 1 of 3',
    String? host = 'studio-box',
    String? model = 'claude-sonnet-5-5',
    String? pr,
    String? spend,
  }) => WorkItemMeta(
    stage: const StageMarker(
      stages: 5,
      current: 1,
      status: Status.running,
      tooltip: 'Implement · round 1 of 3',
    ),
    stageWords: stageWords,
    host: host,
    model: model,
    pr: pr,
    spend: spend,
  );

  Widget header({
    AskAction? primary,
    AskAction? secondary,
    List<MenuChoice> more = const [],
    WorkItemMeta? meta,
  }) => WorkItemHeader(
    project: 'marshal',
    id: 'fa-1f3e',
    title: 'Restack after the rebase',
    status: Status.failed,
    chip: 'Stopped',
    primary: primary,
    secondary: secondary,
    more: more,
    meta: meta ?? metaOf(),
  );

  testWidgets('the id copies', (tester) async {
    captureClipboard();
    await pumpKit(tester, header(), width: 900, height: 400);

    final id = find.text('fa-1f3e');
    expect(id, findsOneWidget);
    expect(
      hasTip(tester, id, 'Copy id'),
      isTrue,
      reason: 'the id says what tapping it does',
    );
    await tester.tap(id);
    await tester.pump();
    expect(clipboard, 'fa-1f3e');
  });

  testWidgets('at most two buttons sit in the title row', (tester) async {
    var primary = 0;
    await pumpKit(
      tester,
      header(
        primary: AskAction('Retry on new base', onTap: () => primary++),
        secondary: AskAction('Retry as is', onTap: () {}),
        more: const [
          MenuChoice('Set needs', 'What this order needs', onSelect: _noop),
          MenuChoice(
            'Stop the work',
            'It keeps what it produced',
            onSelect: _noop,
          ),
        ],
      ),
      width: 900,
      height: 400,
    );

    // Only the first two decisions are buttons in the title row; the rest is
    // under `⋯`.
    expect(find.byType(Btn), findsNWidgets(2));
    expect(find.byTooltip('More actions'), findsOneWidget);
    expect(find.text('Set needs'), findsNothing);
    expect(find.text('Stop the work'), findsNothing);

    await tester.tap(find.text('Retry on new base'));
    await tester.pump();
    expect(primary, 1);
  });

  testWidgets('every other action is under more', (tester) async {
    var stopped = 0;
    await pumpKit(
      tester,
      header(
        primary: AskAction('Retry as is', onTap: _noop),
        secondary: AskAction('Retry on new base', onTap: _noop),
        more: [
          MenuChoice('Set needs', 'What this order needs', onSelect: _noop),
          MenuChoice(
            'Stop the work',
            'It keeps what it produced',
            onSelect: () => stopped++,
          ),
        ],
      ),
      width: 900,
      height: 600,
    );

    await tester.tap(find.byTooltip('More actions'));
    await tester.pumpAndSettle();
    expect(find.text('Set needs'), findsOneWidget);
    expect(find.text('Stop the work'), findsOneWidget);

    await tester.tap(find.text('Stop the work'));
    await tester.pumpAndSettle();
    expect(stopped, 1);
  });

  testWidgets('the meta line leaves out absent parts', (tester) async {
    await pumpKit(
      tester,
      header(meta: metaOf(host: null, model: null, pr: null, spend: null)),
      width: 900,
      height: 400,
    );

    expect(find.text('Implement · round 1 of 3'), findsOneWidget);
    expect(
      find.text(' · '),
      findsNothing,
      reason: 'no separator is drawn for a part that is absent',
    );
    expect(find.byType(StageMarker), findsOneWidget);
  });

  testWidgets('a stopped item\u2019s primary is its retry', (tester) async {
    final stopped = factoryItem(
      state: 'needs_input',
      decision: FactoryDecision.fromJson({
        'id': 'decision-1',
        'kind': 'worker_failed',
        'question': '',
        'reason': 'the worker stopped',
        'effectId': 'effect-1',
        'createdAt': '2026-11-17T11:00:00Z',
      }),
    );
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', stopped),
        now: now,
        pulls: const [],
        onRetryWork: (_) async {},
      ),
      width: 900,
      height: 2000,
    );

    final header = tester.widget<WorkItemHeader>(find.byType(WorkItemHeader));
    expect(header.primary?.label, retryLabel);
    expect(header.primary?.primary, isTrue);
    expect(
      find.widgetWithText(Btn, retryLabel),
      findsOneWidget,
      reason: 'the stopped item\u2019s retry leads the title row',
    );
  });
}

void _noop() {}
