import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/work_item_model.dart';

import '../support/ocr_fixtures.dart';
import 'support.dart';

/// The Factory OCR pilot rehearsal (design D7), without live services: the
/// plan 3 wire shape is fed through the real model for two heads of one
/// change, and the selected round and the final findings are asserted to stay
/// distinct.
///
/// - head-1's complete run holds one duplicate of a Marshal finding and one
///   additional finding the reviewer did not report;
/// - head-2's partial run stopped on the soft token budget;
/// - the plan omission OCR never reported is still the reviewer's finding.
void main() {
  FactoryItem itemWith(List<Map<String, Object?>> rounds) => factoryItem(
    id: 'item-pilot',
    title: 'Rehearse the Factory OCR pilot',
    state: 'checking',
    project: '/home/u/pilot',
    rounds: [for (final round in rounds) FactoryRound.fromJson(round)],
  );

  test(
    'the selected round is the latest head, not an earlier complete run',
    () {
      final item = itemWith([pilotRoundOneWire(), pilotRoundTwoWire()]);
      final view = WorkItemView.of('local', item);
      final ocr = view.ocr!;

      // Round 1's complete run is not the selected round's evidence: round 2's
      // budget-stopped partial run is.
      expect(ocr.state, OcrRunState.partial);
      expect(ocr.reason, 'incomplete_coverage');
      expect(ocr.budgetExceeded, isTrue);
      expect(ocr.stale, isFalse);
      expect(ocr.clean, isFalse);
      expect(ocr.summaryWords, contains('Partial'));
      expect(ocr.coverageWords, 'reviewed 2 of 4 eligible files');
      expect(ocr.elapsedWords, '1m 36s');
      expect(ocr.findings.map((finding) => finding.locationWords), [
        'lib/orders/refund.dart:9',
      ]);
      // Round 1's findings did not leak into the selected round.
      expect(
        ocr.findings.any((finding) => finding.path == 'lib/orders/order.dart'),
        isFalse,
      );
      expect(
        ocr.findings.any((finding) => finding.path == 'lib/orders/idle.dart'),
        isFalse,
      );
    },
  );

  test('the final findings are the reviewer\'s, never the shadow evidence', () {
    final item = itemWith([pilotRoundOneWire(), pilotRoundTwoWire()]);
    final view = WorkItemView.of('local', item);
    final ocr = view.ocr!;

    // The verdict is the Marshal reviewer's alone: the plan omission OCR did
    // not report is still a finding, and no OCR finding is one.
    expect(view.findings.map((finding) => finding.title), [
      'Plan task 2 (persist the refund) is not implemented',
    ]);
    expect(view.findings.single.round, 2);
    expect(
      view.findings.any((finding) => finding.title.contains('currency')),
      isFalse,
    );
    // The shadow finding stays in its own list, at its own location.
    expect(ocr.findings.single.explanation, contains('currency'));
    expect(
      view.findings.any(
        (finding) => ocr.findings.any(
          (shadow) => finding.detail.contains(shadow.locationWords),
        ),
      ),
      isFalse,
    );
  });

  test('a duplicate is scored as a duplicate, not an incremental detection', () {
    final item = itemWith([pilotRoundOneWire()]);
    final view = WorkItemView.of('local', item);
    final ocr = view.ocr!;

    expect(ocr.state, OcrRunState.complete);
    expect(ocr.clean, isFalse, reason: 'it carries comments');

    // The duplicate: OCR names the same file and line as a Marshal finding, so
    // it is a duplicate and must not be scored as an incremental detection.
    final duplicate = ocr.findings.firstWhere(
      (finding) => finding.path == 'lib/orders/order.dart',
    );
    expect(duplicate.locationWords, 'lib/orders/order.dart:42-44');
    expect(duplicate.severity, 'high');
    expect(
      view.findings.any(
        (finding) => finding.detail == 'blocking · lib/orders/order.dart:42',
      ),
      isTrue,
      reason: 'the Marshal reviewer reported the same place',
    );

    // The additional finding: nowhere in the Marshal findings, so it is the
    // only candidate for an incremental detection.
    final additional = ocr.findings.firstWhere(
      (finding) => finding.path == 'lib/orders/idle.dart',
    );
    expect(additional.locationWords, 'lib/orders/idle.dart:12');
    expect(
      view.findings.any(
        (finding) => finding.detail.contains('lib/orders/idle.dart'),
      ),
      isFalse,
    );

    // Both stay shadow evidence: the verdict holds the reviewer's two findings
    // and nothing OCR said.
    expect(view.findings, hasLength(2));
    expect(
      view.findings.any((finding) => finding.title == additional.explanation),
      isFalse,
    );
  });

  test(
    'the budget stop is partial, keeps its findings, and is never clean',
    () {
      final item = itemWith([pilotRoundTwoWire()]);
      final view = WorkItemView.of('local', item);
      final ocr = view.ocr!;

      expect(ocr.state, OcrRunState.partial);
      expect(ocr.budgetExceeded, isTrue);
      expect(ocr.totalTokens, 150000);
      expect(ocr.clean, isFalse);
      expect(ocr.findings, hasLength(1));
      expect(
        ocr.reasonWords,
        'Read 2 of 4 files before its token budget ran out',
      );
      expect(
        ocr.summaryWords,
        contains('Read 2 of 4 files before its token budget ran out'),
      );
    },
  );

  test('a plan omission OCR missed stays a blocking reviewer finding', () {
    final item = itemWith([pilotRoundOneWire(), pilotRoundTwoWire()]);
    final view = WorkItemView.of('local', item);
    final ocr = view.ocr!;

    // OCR's findings do not mention the missing task at all...
    expect(
      ocr.findings.any(
        (finding) =>
            finding.explanation.toLowerCase().contains('refund') &&
            finding.explanation.toLowerCase().contains('task'),
      ),
      isFalse,
    );
    // ...and the omission is still the reviewer's blocking finding.
    final omission = view.findings.singleWhere(
      (finding) => finding.title.contains('Plan task 2'),
    );
    expect(omission.detail, startsWith('blocking'));
    // The gap OCR leaves is stated, not hidden: partial coverage with a reason.
    expect(ocr.state, OcrRunState.partial);
    expect(ocr.reasonWords, isNotEmpty);
  });

  test('a waiting run says it is waiting for another automated review', () {
    final item = itemWith([
      {
        ...pilotRoundTwoWire(),
        'ocrRun': pilotWaitingRunWire(headSha: pilotHeadTwo),
      },
    ]);
    final ocr = WorkItemView.of('local', item).ocr!;
    expect(ocr.state, OcrRunState.running);
    expect(ocr.reasonWords, 'Waiting for another automated review');
    expect(ocr.summaryWords, 'Waiting for another automated review.');
  });

  test('a run keyed to the earlier head is stale on this one', () {
    final item = itemWith([
      {
        ...pilotRoundTwoWire(),
        'ocrRun': ocrRunWire(
          headSha: pilotHeadOne,
          state: 'complete',
          selected: 3,
          completed: 3,
        ),
      },
    ]);
    final view = WorkItemView.of('local', item);
    final ocr = view.ocr!;
    expect(ocr.stale, isTrue);
    expect(ocr.clean, isFalse);
    expect(ocr.summaryWords, startsWith('Stale:'));
  });
}
