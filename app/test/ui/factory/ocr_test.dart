import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/checks_tab.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';

/// The Checks tab's Open Code Review section (factory OCR D3, D4): shadow
/// evidence drawn beside the reviewer's verdict, its coverage, exclusions,
/// cost and findings, and — the review focus — a skipped or stale run with no
/// comments that must not read as a clean result.
void main() {
  WorkItemView view({FactoryOCRRun? ocrRun, String? carriedReviewFrom}) =>
      WorkItemView.of(
        'local',
        factoryItem(
          id: 'item-ocr',
          state: 'checking',
          rounds: [
            factoryRound(
              number: 1,
              ci: factoryCI(checks: [factoryCheck(name: 'test')]),
              carriedReviewFrom: carriedReviewFrom,
              ocrRun: ocrRun,
            ),
          ],
        ),
      );

  Widget checks(
    WorkItemView item, {
    void Function(WorkItemOcrFinding finding)? onOpen,
  }) => EmberApp(
    brightness: Brightness.light,
    home: Align(
      alignment: Alignment.topLeft,
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: SingleChildScrollView(
          child: ChecksTab(item: item, onOpenOcrLocation: onOpen),
        ),
      ),
    ),
  );

  testWidgets('a legacy round with no OCR evidence draws no OCR section', (
    tester,
  ) async {
    await tester.pumpWidget(checks(view()));
    expect(find.text('OPEN CODE REVIEW'), findsNothing);
    // The ordinary verdict is still drawn as it always was.
    expect(find.text('REVIEW'), findsOneWidget);
    expect(find.text('The reviewer found nothing.'), findsOneWidget);
  });

  testWidgets('a running run says it is still running and shows no coverage', (
    tester,
  ) async {
    await tester.pumpWidget(
      checks(view(ocrRun: factoryOcrRun(state: 'running'))),
    );
    expect(find.text('OPEN CODE REVIEW'), findsOneWidget);
    expect(find.text('Still running: no evidence yet.'), findsOneWidget);
    expect(find.text('Coverage'), findsNothing);
  });

  testWidgets('a complete empty run says every eligible file was reviewed', (
    tester,
  ) async {
    final item = view(
      ocrRun: factoryOcrRun(
        state: 'complete',
        selected: 3,
        completed: 3,
        elapsedMs: 12000,
        usage: const {'totalTokens': 900},
      ),
    );
    expect(item.ocr!.clean, isTrue);

    await tester.pumpWidget(checks(item));
    expect(find.text('OPEN CODE REVIEW'), findsOneWidget);
    expect(
      find.text('Reviewed every eligible file and commented on nothing.'),
      findsOneWidget,
    );
    expect(find.text('reviewed 3 of 3 eligible files'), findsOneWidget);
    expect(find.text('0.1.0'), findsOneWidget);
    expect(find.text('local/qwen3-coder'), findsOneWidget);
    expect(find.text('900'), findsOneWidget);
    expect(find.text('12s'), findsOneWidget);
  });

  testWidgets('a partial run warns and still shows its findings', (
    tester,
  ) async {
    final item = view(
      ocrRun: factoryOcrRun(
        state: 'partial',
        selected: 4,
        completed: 2,
        failed: 2,
        reasonCode: 'incomplete_coverage',
        findings: const [
          {
            'id': 'f1',
            'severity': 'high',
            'category': 'correctness',
            'path': 'app/lib/src/a.dart',
            'startLine': 12,
            'endLine': 18,
            'explanation': 'The change reads a field before checking it.',
          },
        ],
      ),
    );

    await tester.pumpWidget(checks(item));
    expect(find.textContaining('Partial: 1 comment'), findsOneWidget);
    expect(
      find.textContaining('not every eligible file was reviewed'),
      findsOneWidget,
    );
    expect(find.text('reviewed 2 of 4 eligible files'), findsOneWidget);
    expect(find.text('high · correctness'), findsOneWidget);
    expect(find.textContaining('app/lib/src/a.dart:12-18'), findsOneWidget);
  });

  testWidgets('a skipped run with no comments does not look clean', (
    tester,
  ) async {
    final item = view(
      ocrRun: factoryOcrRun(
        state: 'skipped',
        reasonCode: 'unsupported',
        selected: 3,
        completed: 3,
      ),
    );
    expect(item.ocr!.clean, isFalse);

    await tester.pumpWidget(checks(item));
    expect(
      find.text('Skipped: nothing was reviewed — this host cannot run it.'),
      findsOneWidget,
    );
    expect(
      find.text('Reviewed every eligible file and commented on nothing.'),
      findsNothing,
    );
  });

  testWidgets('an unavailable run says why it did not run', (tester) async {
    final item = view(
      ocrRun: factoryOcrRun(
        state: 'unavailable',
        reasonCode: 'deadline',
        selected: 3,
        completed: 3,
        elapsedMs: 600000,
      ),
    );
    await tester.pumpWidget(checks(item));
    expect(
      find.textContaining('Unavailable: nothing was reviewed'),
      findsOneWidget,
    );
    expect(find.textContaining('it reached its wall deadline'), findsOneWidget);
    expect(find.text('10m'), findsOneWidget);
  });

  testWidgets('a failed run is shown as failed', (tester) async {
    final item = view(
      ocrRun: factoryOcrRun(
        state: 'failed',
        reasonCode: 'cancelled',
        selected: 2,
        completed: 2,
      ),
    );
    await tester.pumpWidget(checks(item));
    expect(find.textContaining('Failed: nothing was reviewed'), findsOneWidget);
    expect(find.textContaining('the work was cancelled'), findsOneWidget);
  });

  testWidgets('stale evidence for another head is called stale, not clean', (
    tester,
  ) async {
    final item = view(
      ocrRun: factoryOcrRun(
        state: 'complete',
        // Keyed to a head the round no longer stands on.
        headSha: 'head-0',
        selected: 3,
        completed: 3,
      ),
    );
    expect(item.ocr!.stale, isTrue);
    expect(item.ocr!.clean, isFalse);

    await tester.pumpWidget(checks(item));
    expect(
      find.text(
        'Stale: this evidence was keyed to another range than the one '
        'on screen.',
      ),
      findsOneWidget,
    );
    expect(
      find.text('Reviewed every eligible file and commented on nothing.'),
      findsNothing,
    );
  });

  testWidgets('carried evidence keeps its original provenance', (tester) async {
    final item = view(
      carriedReviewFrom: 'head-0',
      ocrRun: factoryOcrRun(
        state: 'complete',
        headSha: 'head-0',
        selected: 2,
        completed: 2,
      ),
    );
    expect(item.ocr!.carriedFrom, 'head-0');
    expect(item.ocr!.stale, isTrue);

    await tester.pumpWidget(checks(item));
    expect(
      find.text(
        'Carried from head-0: this evidence described that head, not '
        'the one on screen.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('excluded paths and failure reasons are shown separately', (
    tester,
  ) async {
    final item = view(
      ocrRun: factoryOcrRun(
        state: 'partial',
        selected: 2,
        completed: 1,
        failed: 1,
        excluded: 2,
        excludedPaths: const ['vendor/x.go', 'gen/y.go'],
        failedItems: const [
          {
            'path': 'big/z.go',
            'classification': 'too_large',
            'reason': 'over the file size limit',
          },
        ],
        reasonCode: 'incomplete_coverage',
      ),
    );

    await tester.pumpWidget(checks(item));
    expect(find.text('Excluded paths'), findsOneWidget);
    expect(find.text('vendor/x.go'), findsOneWidget);
    expect(find.text('gen/y.go'), findsOneWidget);
    expect(find.text('Why files were left out'), findsOneWidget);
    expect(find.text('too_large: over the file size limit'), findsOneWidget);
    expect(find.text('Excluded'), findsOneWidget);
  });

  testWidgets('a shadow finding has no filing action, only its location', (
    tester,
  ) async {
    var opened = 0;
    final item = view(
      ocrRun: factoryOcrRun(
        state: 'complete',
        selected: 2,
        completed: 2,
        findings: const [
          {
            'id': 'f1',
            'severity': 'critical',
            'category': 'security',
            'path': 'app/lib/src/a.dart',
            'startLine': 4,
            'explanation': 'Trusts an unvalidated path.',
          },
        ],
      ),
    );

    await tester.pumpWidget(checks(item, onOpen: (_) => opened++));
    final row = find.text('critical · security');
    expect(row, findsOneWidget);
    await tester.tap(row);
    await tester.pumpAndSettle();

    // Tapping opens the location, never a backlog sheet: shadow evidence stays
    // outside the backlog, the pull request and the repair loop (D4).
    expect(opened, 1);
    expect(find.text('Add to backlog'), findsNothing);
  });

  testWidgets('a stale run offers no location navigation', (tester) async {
    final item = view(
      ocrRun: factoryOcrRun(
        state: 'complete',
        headSha: 'head-0',
        selected: 2,
        completed: 2,
        findings: const [
          {
            'id': 'f1',
            'severity': 'low',
            'category': 'style',
            'path': 'app/lib/src/a.dart',
            'startLine': 9,
            'explanation': 'A stale line number is not this diff\'s line.',
          },
        ],
      ),
    );

    var opened = 0;
    await tester.pumpWidget(checks(item, onOpen: (_) => opened++));
    final row = find.text('low · style');
    expect(row, findsOneWidget);
    await tester.tap(row);
    await tester.pumpAndSettle();
    expect(opened, 0);
  });

  testWidgets('the ordinary verdict and its backlog action stay independent', (
    tester,
  ) async {
    final item = WorkItemView.of(
      'local',
      factoryItem(
        id: 'item-ocr',
        state: 'checking',
        rounds: [
          factoryRound(
            number: 1,
            ci: factoryCI(checks: [factoryCheck(name: 'test')]),
            review: factoryReview(
              findings: [factoryFinding(title: 'Name the stage in words')],
            ),
            ocrRun: factoryOcrRun(
              state: 'complete',
              selected: 2,
              completed: 2,
              findings: const [
                {
                  'id': 'f1',
                  'severity': 'high',
                  'path': 'app/lib/src/a.dart',
                  'startLine': 3,
                  'explanation': 'Shadow only.',
                },
              ],
            ),
          ),
        ],
      ),
    );

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Align(
          alignment: Alignment.topLeft,
          child: SingleChildScrollView(
            child: ChecksTab(
              item: item,
              onAddToBacklog: (finding, index) async =>
                  (words: 'In the backlog: ${finding.title}', ok: true),
            ),
          ),
        ),
      ),
    );

    // The reviewer's own finding still opens its sheet, saying where the
    // backlog item went, while the shadow finding sits in its own section.
    await tester.tap(find.text('Name the stage in words'));
    await tester.pumpAndSettle();
    expect(find.text('Add to backlog'), findsOneWidget);
    expect(find.text('OPEN CODE REVIEW'), findsOneWidget);
    expect(find.text('high'), findsOneWidget);
  });

  testWidgets('long Unicode text fits a narrow and a desktop window', (
    tester,
  ) async {
    final longWords = '检查这段代码是否存在并发问题 ' * 12;
    final item = view(
      ocrRun: factoryOcrRun(
        state: 'partial',
        selected: 2,
        completed: 1,
        failed: 1,
        reasonCode: 'incomplete_coverage',
        findings: [
          {
            'id': 'f1',
            'severity': 'medium',
            'category': 'correctness · 正确性',
            'path': 'app/lib/src/长路径名称/文件.dart',
            'startLine': 1,
            'endLine': 2,
            'explanation': longWords,
          },
        ],
      ),
    );

    for (final width in [390.0, 1440.0]) {
      tester.view.physicalSize = Size(width, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(checks(item));
      expect(tester.takeException(), isNull, reason: 'at $width');
    }
  });
}
