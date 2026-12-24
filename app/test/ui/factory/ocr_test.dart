import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/handoff_model.dart';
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
    Future<({String words, bool ok})> Function(WorkItemFinding, int)? onAdd,
  }) => EmberApp(
    brightness: Brightness.light,
    home: Align(
      alignment: Alignment.topLeft,
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: SingleChildScrollView(
          child: ChecksTab(
            item: item,
            onOpenOcrLocation: onOpen,
            onAddToBacklog: onAdd,
          ),
        ),
      ),
    ),
  );

  testWidgets('a legacy round with no OCR evidence draws no OCR section', (
    tester,
  ) async {
    await tester.pumpWidget(checks(view()));
    expect(find.text('Open Code Review'), findsNothing);
    // The ordinary verdict is still drawn as it always was.
    expect(find.text('Review'), findsOneWidget);
    expect(find.text('The reviewer found nothing.'), findsOneWidget);
  });

  testWidgets('a running run says it is still running and shows no coverage', (
    tester,
  ) async {
    await tester.pumpWidget(
      checks(view(ocrRun: factoryOcrRun(state: 'running'))),
    );
    expect(find.text('Open Code Review'), findsOneWidget);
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
    expect(find.text('Open Code Review'), findsOneWidget);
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
      find.textContaining(
        'Read 2 of 4 files before its token budget ran out',
      ),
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
    expect(find.textContaining('Took longer than its time limit'), findsOneWidget);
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
    expect(find.text('Open Code Review'), findsOneWidget);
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

  WorkItemView assistedView() => WorkItemView.of(
    'local',
    factoryItem(
      id: 'item-ocr',
      state: 'checking',
      approvals: [factoryApproval(ocrMode: 'assisted')],
      rounds: [
        factoryRound(
          number: 1,
          ci: factoryCI(checks: [factoryCheck(name: 'test')]),
          review: factoryReview(
            findings: [
              factoryFinding(
                severity: 'should-fix',
                title: 'Check the token before use',
                path: 'app/lib/src/a.dart',
                line: 12,
              ),
            ],
            ocrDispositions: [
              factoryOcrDisposition(
                evidenceID: 'f1',
                status: 'confirmed',
                reason: 'both comments name the same read',
                finding: 1,
              ),
              factoryOcrDisposition(
                evidenceID: 'f2',
                status: 'duplicate',
                reason: 'same read as f1',
                finding: 1,
              ),
              factoryOcrDisposition(
                evidenceID: 'f3',
                status: 'dismissed',
                reason: 'the guard already checks it',
              ),
              factoryOcrDisposition(
                evidenceID: 'f4',
                status: 'unverified',
                reason: 'no disposition was recorded',
              ),
            ],
          ),
          ocrRun: factoryOcrRun(
            state: 'complete',
            selected: 4,
            completed: 4,
            findings: const [
              {
                'id': 'f1',
                'severity': 'critical',
                'category': 'correctness',
                'path': 'app/lib/src/a.dart',
                'startLine': 12,
                'endLine': 12,
                'explanation': 'The read happens before the check.',
              },
              {
                'id': 'f2',
                'severity': 'high',
                'category': 'correctness',
                'path': 'app/lib/src/a.dart',
                'startLine': 12,
                'endLine': 12,
                'explanation': 'The same read is named again.',
              },
              {
                'id': 'f3',
                'severity': 'high',
                'category': 'security',
                'path': 'app/lib/src/b.dart',
                'startLine': 9,
                'endLine': 9,
                'explanation': 'The guard already checks it.',
              },
              {
                'id': 'f4',
                'severity': 'low',
                'category': 'style',
                'path': 'app/lib/src/c.dart',
                'startLine': 3,
                'endLine': 3,
                'explanation': 'A minor concern nobody adjudicated.',
              },
            ],
          ),
        ),
      ],
    ),
  );

  testWidgets(
    'assisted decisions merge two comments into one should-fix, and a '
    'dismissed high and an unresolved minor concern send nothing back',
    (tester) async {
      final item = assistedView();

      // The reviewer decided alone: one should-fix finding goes to repair, the
      // dismissed high and the unresolved minor concern are evidence only.
      expect(item.findings, hasLength(1));
      expect(item.findings.single.title, 'Check the token before use');
      expect(item.findings.single.detail, 'should-fix · app/lib/src/a.dart:12');
      expect(item.findings.single.round, 1);
      expect(item.findings.single.attribution.map((d) => d.evidenceID), [
        'f1',
        'f2',
      ]);
      expect(item.findings.single.attributionWords, contains('Confirmed'));
      expect(item.findings.single.attributionWords, contains('Duplicate'));

      final ocr = item.ocr!;
      expect(ocr.assisted, isTrue);
      // Original grades are preserved and never mapped onto Marshal's.
      expect(ocr.findings.map((finding) => finding.severity), [
        'critical',
        'high',
        'high',
        'low',
      ]);
      expect(ocr.dispositions.map((disposition) => disposition.evidenceID), [
        'f1',
        'f2',
        'f3',
        'f4',
      ]);
      expect(ocr.dispositions[2].decisionWords, 'Dismissed');
      expect(ocr.dispositions[2].linked, isFalse);
      expect(ocr.dispositions[3].decisionWords, 'Unverified');
      expect(ocr.dispositions[3].linked, isFalse);
      expect(
        ocr.attributionWords(ocr.findings[0]),
        'Confirmed — both comments name the same read',
      );

      var opened = 0;
      WorkItemOcrFinding? openedFinding;
      await tester.pumpWidget(
        checks(
          item,
          onOpen: (finding) {
            opened++;
            openedFinding = finding;
          },
          onAdd: (finding, index) async =>
              (words: 'In the backlog: ${finding.title}', ok: true),
        ),
      );
      expect(find.text('Assisted'), findsOneWidget);
      expect(find.text('Check the token before use'), findsOneWidget);
      expect(find.text('Reviewer decisions'), findsOneWidget);
      expect(
        find.textContaining('Confirmed — both comments name the same read'),
        findsNWidgets(3),
      );
      expect(
        find.textContaining('Duplicate — same read as f1'),
        findsNWidgets(3),
      );
      expect(
        find.textContaining('Dismissed — the guard already checks it'),
        findsNWidgets(2),
      );
      expect(
        find.textContaining('Unverified — no disposition was recorded'),
        findsNWidgets(2),
      );
      expect(
        find.textContaining('Linked to finding 1: Check the token before use'),
        findsNWidgets(2),
      );

      // Accessible links: a disposition opens only its own OCR finding's valid
      // location, and a retained finding opens the backlog sheet alone.
      final dispositionRow = find.text('f3');
      await tester.ensureVisible(dispositionRow);
      await tester.pumpAndSettle();
      await tester.tap(dispositionRow);
      await tester.pumpAndSettle();
      expect(opened, 1);
      expect(openedFinding!.path, 'app/lib/src/b.dart');

      final findingRow = find.text('Check the token before use');
      await tester.ensureVisible(findingRow);
      await tester.pumpAndSettle();
      await tester.tap(findingRow);
      await tester.pumpAndSettle();
      expect(find.text('Add to backlog'), findsOneWidget);
      expect(find.text('Check the token before use'), findsNWidgets(2));
    },
  );

  testWidgets('unverified attribution alone files nothing to the backlog', (
    tester,
  ) async {
    var filed = 0;
    final item = WorkItemView.of(
      'local',
      factoryItem(
        id: 'item-ocr',
        state: 'checking',
        approvals: [factoryApproval(ocrMode: 'assisted')],
        rounds: [
          factoryRound(
            number: 1,
            review: factoryReview(
              findings: const [],
              ocrDispositions: [
                factoryOcrDisposition(
                  evidenceID: 'f1',
                  status: 'unverified',
                  reason: 'no disposition was recorded',
                ),
              ],
            ),
            ocrRun: factoryOcrRun(
              state: 'complete',
              selected: 1,
              completed: 1,
              findings: const [
                {
                  'id': 'f1',
                  'severity': 'high',
                  'path': 'app/lib/src/a.dart',
                  'startLine': 4,
                  'explanation': 'Never confirmed.',
                },
              ],
            ),
          ),
        ],
      ),
    );
    expect(item.findings, isEmpty);
    await tester.pumpWidget(
      checks(
        item,
        onAdd: (finding, index) async {
          filed++;
          return (words: 'In the backlog', ok: true);
        },
      ),
    );
    expect(
      find.textContaining('Unverified — no disposition was recorded'),
      findsNWidgets(2),
    );
    expect(find.text('Add to backlog'), findsNothing);
    expect(filed, 0);
  });

  test('assisted is an opt-in setting with its own disclosure', () {
    const setting = OcrSetting.assisted('local');
    expect(setting.isAssisted, isTrue);
    expect(setting.isShadow, isFalse);
    expect(setting.isActive, isTrue);
    expect(const OcrSetting.off().isActive, isFalse);
    const profile = OcrProfile(
      alias: 'local',
      digest: 'a1',
      origin: 'http://127.0.0.1:11434',
      model: 'qwen3-coder',
      version: '0.1.0',
      available: true,
    );
    expect(
      ocrDisclosureOf(profile, mode: 'assisted'),
      contains('quoted evidence to the reviewer'),
    );
    expect(
      ocrDisclosureOf(profile, mode: 'assisted'),
      contains('http://127.0.0.1:11434'),
    );
    expect(ocrDisclosureOf(profile), contains('stay outside the verdict'));
  });

  testWidgets('repair range and comparison sit separately from the verdict', (
    tester,
  ) async {
    final item = view(
      ocrRun: factoryOcrRun(
        ocrBaseSha: 'a' * 40,
        ocrHeadSha: 'b' * 40,
        selected: 1,
        completed: 1,
        comparison: {
          'state': 'available',
          'beforeSessionId': 'ocr-session-0',
          'afterSessionId': 'ocr-session-1',
          'new': [
            {
              'path': 'a.go',
              'explanation': 'new defect',
              'severity': 'high',
              'category': 'bug',
              'startLine': 1,
            },
          ],
          'persisting': [
            {
              'path': 'a.go',
              'explanation': 'moved defect',
              'severity': 'medium',
              'startLine': 12,
            },
          ],
          'resolved': [
            {
              'path': 'a.go',
              'explanation': 'gone defect',
              'severity': 'low',
              'startLine': 3,
            },
          ],
          'notReviewed': [
            {
              'path': '../escape.go',
              'explanation': 'unrelated path',
              'severity': 'low',
              'startLine': 4,
            },
          ],
        },
      ),
    );
    expect(item.ocr!.repairRange, 'aaaaaaa..bbbbbbb');
    expect(
      item.ocr!.comparison!.words,
      '1 new · 1 persisting · 1 resolved · 1 not reviewed',
    );
    expect(item.ocr!.comparison!.persisting.single.locationWords, 'a.go:12');
    expect(item.ocr!.comparison!.notReviewed.single.hasLocation, isFalse);

    await tester.pumpWidget(checks(item));
    expect(find.text('Repair range'), findsOneWidget);
    expect(find.text('aaaaaaa..bbbbbbb'), findsOneWidget);
    expect(find.text('Comparison'), findsOneWidget);
    expect(find.textContaining('a.go:12'), findsOneWidget);
    expect(find.textContaining('../escape.go'), findsNothing);
    // The verdict is unchanged and separate above it.
    expect(find.text('Review'), findsOneWidget);
    expect(find.text('The reviewer found nothing.'), findsOneWidget);
  });

  testWidgets('a partial run never displays resolved', (tester) async {
    final item = view(
      ocrRun: factoryOcrRun(
        state: 'partial',
        selected: 2,
        completed: 1,
        failed: 1,
        comparison: {
          'state': 'available',
          'beforeSessionId': 'ocr-session-0',
          'afterSessionId': 'ocr-session-1',
          'resolved': [
            {
              'path': 'a.go',
              'explanation': 'not proven fixed',
              'severity': 'low',
              'startLine': 1,
            },
          ],
        },
      ),
    );
    expect(item.ocr!.comparison!.resolved, isEmpty);
    expect(
      item.ocr!.comparison!.notReviewed.single.explanation,
      'not proven fixed',
    );
    await tester.pumpWidget(checks(item));
    expect(find.text('Resolved (1)'), findsNothing);
    expect(find.text('Not reviewed (1)'), findsOneWidget);
  });

  testWidgets('an unavailable comparison says why without resolved', (
    tester,
  ) async {
    final item = view(
      ocrRun: factoryOcrRun(
        selected: 1,
        completed: 1,
        comparison: {
          'state': 'unavailable',
          'reasonCode': 'no_session',
          'afterSessionId': 'ocr-session-1',
        },
      ),
    );
    expect(item.ocr!.comparison!.available, isFalse);
    await tester.pumpWidget(checks(item));
    expect(
      find.textContaining(
        'Comparison with the previous review is unavailable (no_session).',
      ),
      findsOneWidget,
    );
    expect(find.text('Resolved (1)'), findsNothing);
  });

  testWidgets('invalid comparison identities stay unavailable', (tester) async {
    final item = view(
      ocrRun: factoryOcrRun(
        selected: 1,
        completed: 1,
        comparison: {
          'state': 'available',
          'beforeSessionId': 'ocr-session-0',
          'afterSessionId': 'another-session',
          'resolved': [
            {
              'path': 'a.go',
              'explanation': 'unverified fix',
              'severity': 'low',
              'startLine': 1,
            },
          ],
        },
      ),
    );
    expect(item.ocr!.comparison!.available, isFalse);
    expect(item.ocr!.comparison!.resolved, isEmpty);
    await tester.pumpWidget(checks(item));
    expect(find.text('Resolved (1)'), findsNothing);
  });
}
