import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/stack_merge.dart';
import 'package:marshal_app/src/ui/factory/stack_merge_sheet.dart';
import 'package:marshal_app/src/ui/factory/stack_progress_card.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';

FactoryStackPreviewRow _row(
  String id, {
  String? title,
  List<String>? needs,
  String? blocked,
  int number = 16,
}) => FactoryStackPreviewRow(
  itemID: id,
  title: title ?? id,
  version: 1,
  number: number,
  headSHA: 'head-$id',
  needs: needs,
  checks: 'passed',
  findings: id == 'b' ? 1 : 0,
  blocked: blocked,
);

FactoryStackPreview _preview({
  List<FactoryStackPreviewRow> rows = const [],
  String? blocked,
}) => FactoryStackPreview(rows: rows, blocked: blocked);

StackMergeModel _model({
  FactoryStackPreview? preview,
  String? failure,
  bool unavailable = false,
  bool loading = false,
  Future<FactoryStackMergeAnswer> Function(FactoryStackMergeRequest)? merge,
}) => StackMergeModel(
  itemID: 'b',
  initialPreview: preview,
  initialFailure: failure,
  initialUnavailable: unavailable,
  initialLoading: loading,
  preview: (_) async => preview ?? _preview(),
  merge:
      merge ??
      (_) async => const FactoryStackMergeAnswer(id: 'stack-1', items: []),
);

Future<void> _openSheet(WidgetTester tester, StackMergeModel model) async {
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: Builder(
        builder: (context) => Center(
          child: Btn(
            'Open',
            onTap: () => showStackMergeSheet(context, model),
          ),
        ),
      ),
    ),
  );
  await tester.tap(find.text('Open'));
  await tester.pumpAndSettle();
}

void main() {
  final rows = [
    _row('a', title: 'Search remembers its filters', number: 16),
    _row(
      'b',
      title: 'Filters can be shared',
      needs: ['a'],
      number: 17,
    ),
  ];

  testWidgets('the sheet lists the rows in order with the merge style', (
    tester,
  ) async {
    final model = _model(preview: _preview(rows: rows));
    addTearDown(model.dispose);
    await _openSheet(tester, model);

    expect(find.text('Merge 2 pull requests in order'), findsOneWidget);
    expect(find.text('Search remembers its filters'), findsOneWidget);
    expect(find.text('Filters can be shared'), findsOneWidget);
    expect(find.text('Goes first: #17 needs it'), findsOneWidget);
    expect(find.text('Leave it off'), findsOneWidget);
    expect(find.text('Review passed, 1 small note · checks passed'), findsOneWidget);
    expect(find.text('Squash'), findsOneWidget);
    expect(find.text('Merge'), findsOneWidget);
    expect(find.text('Rebase'), findsOneWidget);
    expect(
      find.textContaining('It stops if a rebase changes the reviewed work'),
      findsOneWidget,
    );
    expect(find.text('Merge 2 and complete'), findsOneWidget);
  });

  testWidgets('leaving one row off turns the press into an ordinary merge', (
    tester,
  ) async {
    final model = _model(preview: _preview(rows: rows));
    addTearDown(model.dispose);
    await _openSheet(tester, model);

    await tester.tap(find.text('Leave it off'));
    await tester.pumpAndSettle();
    expect(find.text('Merge 1 pull request in order'), findsOneWidget);
    expect(find.text('Merge and complete'), findsOneWidget);

    await tester.tap(find.text('Put it back'));
    await tester.pumpAndSettle();
    expect(find.text('Merge 2 and complete'), findsOneWidget);
  });

  testWidgets('a blocked row draws its reason and disables the primary', (
    tester,
  ) async {
    final model = _model(
      preview: _preview(
        rows: [
          _row('a', title: 'Search remembers its filters', number: 16),
          _row(
            'b',
            title: 'Filters can be shared',
            needs: ['a'],
            blocked: 'Its checks failed.',
            number: 17,
          ),
        ],
      ),
    );
    addTearDown(model.dispose);
    await _openSheet(tester, model);

    expect(find.text('Its checks failed.'), findsOneWidget);
    final button = tester.widget<Btn>(
      find.widgetWithText(Btn, 'Merge 2 and complete'),
    );
    expect(button.onTap, isNull);
  });

  testWidgets('a conflict keeps the sheet open and says what changed', (
    tester,
  ) async {
    var reads = 0;
    final model = StackMergeModel(
      itemID: 'b',
      preview: (_) async {
        reads++;
        return _preview(rows: rows);
      },
      merge: (_) async => throw BridgeFailure(
        409,
        'Filters can be shared changed; refresh the stack and try again',
      ),
    );
    addTearDown(model.dispose);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Builder(
          builder: (context) => Center(
            child: Btn(
              'Open',
              onTap: () => showStackMergeSheet(context, model),
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();

    await tester.tap(find.text('Merge 2 and complete'));
    await tester.pumpAndSettle();
    expect(reads, 2);
    expect(
      find.textContaining('Filters can be shared changed'),
      findsOneWidget,
    );
    expect(find.text('Merge 2 pull requests in order'), findsOneWidget);
  });

  testWidgets('a host with no stack route says to update Marshal', (
    tester,
  ) async {
    final model = _model(unavailable: true);
    addTearDown(model.dispose);
    await _openSheet(tester, model);

    expect(find.text(noStackMergeRoute), findsOneWidget);
    expect(find.textContaining('Merge 2 and complete'), findsNothing);
  });

  testWidgets('the card shows each state and stops a running stack', (
    tester,
  ) async {
    var stopped = false;
    final progress = StackProgress(
      id: 'stack-1',
      rows: [
        (
          itemID: 'a',
          title: 'Search remembers its filters',
          number: 16,
          state: FactoryStackMergeState.factoryStackMergeMerged,
          line: 'Merged',
        ),
        (
          itemID: 'b',
          title: 'Filters can be shared',
          number: 17,
          state: FactoryStackMergeState.factoryStackMergeWaiting,
          line: 'Rebased without changes. 11 of 13 checks passed.',
        ),
      ],
      merged: 1,
      state: StackProgressState.running,
      line: 'Merged 1 of 2. Waiting for checks on #17.',
    );
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SingleChildScrollView(
          child: StackProgressCard(
            progress: progress,
            onOpenItem: (_) {},
            onStop: () => stopped = true,
          ),
        ),
      ),
    );

    expect(find.text('Merged 1 of 2'), findsOneWidget);
    expect(
      find.text('Waiting for checks on #17. It then merges by itself.'),
      findsOneWidget,
    );
    expect(find.text('#16'), findsOneWidget);
    expect(find.text('#17'), findsOneWidget);
    expect(find.text('Stop after this one'), findsOneWidget);

    await tester.tap(find.text('Stop after this one'));
    expect(stopped, isTrue);
  });

  testWidgets('a stopped card shows the reason on its row', (tester) async {
    const progress = StackProgress(
      id: 'stack-1',
      rows: [
        (
          itemID: 'a',
          title: 'Search remembers its filters',
          number: 16,
          state: FactoryStackMergeState.factoryStackMergeMerged,
          line: 'Merged',
        ),
        (
          itemID: 'b',
          title: 'Filters can be shared',
          number: 17,
          state: FactoryStackMergeState.factoryStackMergeStopped,
          line: 'The rebase met a conflict in filters.dart.',
        ),
      ],
      merged: 1,
      state: StackProgressState.stopped,
      line: 'The stack stopped after 1 of 2. #17 is reviewed again.',
      reason: 'The rebase met a conflict in filters.dart.',
    );
    await tester.pumpWidget(
      const EmberApp(
        brightness: Brightness.light,
        home: SingleChildScrollView(
          child: StackProgressCard(progress: progress),
        ),
      ),
    );

    expect(find.text('The stack stopped after 1 of 2'), findsOneWidget);
    expect(
      find.text('#17 is reviewed again after the repair. You then merge it '
          'yourself.'),
      findsOneWidget,
    );
    expect(
      find.text('The rebase met a conflict in filters.dart.'),
      findsOneWidget,
    );
    expect(find.text('Stop after this one'), findsNothing);
  });
}
