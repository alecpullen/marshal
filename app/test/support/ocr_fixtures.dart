/// Sanitized fixtures for the Factory OCR pilot rehearsal (design D7).
///
/// Nothing here is live: no endpoint is contacted, no model request is made,
/// no credential, checkout or installed Open Code Review appears. Every value
/// is invented and bounded the way the bridge bounds what it journals
/// (factory OCR D3, plan 3), so the rehearsal feeds the same wire shape
/// through the same model the Studio reads.
///
/// The rehearsal item has two fixed candidate heads of one change:
///
/// - **head-1**, the first candidate, has a complete OCR run whose findings
///   hold one duplicate of a Marshal finding (the same file and line) and one
///   additional finding the reviewer did not report.
/// - **head-2**, the repair head, has a partial OCR run stopped by the soft
///   token budget, and a Marshal review that still records a plan omission
///   OCR did not report.
library;

/// The frozen profile digest the fixture runs were keyed to: a canonical
/// lowercase SHA-256 of an invented profile.
final String pilotDigest = 'a1' * 32;

/// The base every pilot head stands on.
const pilotBaseSHA = 'base-1';

/// The first candidate head.
const pilotHeadOne = 'head-1';

/// The repair head.
const pilotHeadTwo = 'head-2';

/// One sanitized Open Code Review finding in the wire shape the bridge stores
/// on a round (factory OCR D3): a relative path, an optional line range, the
/// engine's own severity and bounded explanation.
Map<String, Object?> ocrFindingWire({
  String id = 'f1',
  String severity = 'high',
  String category = 'bug',
  String path = 'lib/a.dart',
  int startLine = 1,
  int endLine = 1,
  String explanation = 'A defect.',
}) => {
  'id': id,
  'severity': severity,
  'category': category,
  'path': path,
  'startLine': startLine,
  'endLine': endLine,
  'explanation': explanation,
};

/// One sanitized Open Code Review run in the wire shape the bridge journals on
/// a round (factory OCR plan 3, D3): keyed by the review effect, approval
/// revision, base and head, with bounded coverage, usage and findings.
Map<String, Object?> ocrRunWire({
  String effectId = 'effect-review-1',
  int approvalRevision = 1,
  String baseSha = pilotBaseSHA,
  String headSha = pilotHeadOne,
  String state = 'complete',
  String? reasonCode,
  String? engineVersion = '0.1.0',
  String? provider = 'local',
  String? model = 'qwen3-coder',
  int? selected,
  int? completed,
  int? reused,
  int? failed,
  int? waived,
  int? excluded,
  List<String>? excludedPaths,
  List<Map<String, Object?>>? failedItems,
  int? elapsedMs,
  Map<String, Object?>? usage,
  List<Map<String, Object?>>? findings,
  bool? truncated,
}) => {
  'effectId': effectId,
  'approvalRevision': approvalRevision,
  'baseSha': baseSha,
  'headSha': headSha,
  'profile': 'local',
  'digest': pilotDigest,
  'state': state,
  'reasonCode': ?reasonCode,
  'engineVersion': ?engineVersion,
  'provider': ?provider,
  'model': ?model,
  if (selected != null)
    'coverage': {
      'selected': selected,
      'completed': ?completed,
      'reused': ?reused,
      'failed': ?failed,
      'waived': ?waived,
      'excluded': ?excluded,
      'excludedPaths': ?excludedPaths,
      'failedItems': ?failedItems,
    },
  'elapsedMs': ?elapsedMs,
  'usage': ?usage,
  'findings': ?findings,
  'truncated': ?truncated,
};

/// The Marshal review of the first candidate, in the wire shape a plan-3
/// round carries it: one finding at `lib/orders/order.dart:42` that OCR also
/// reports (the duplicate), and one plan omission OCR never reports.
Map<String, Object?> pilotReviewWire({
  String operationId = 'effect-review-1',
  String headSha = pilotHeadOne,
  List<Map<String, Object?>>? findings,
}) => {
  'operationId': operationId,
  'outcome': 'complete',
  'summary': '',
  'question': '',
  'reason': '',
  'baseSha': pilotBaseSHA,
  'headSha': headSha,
  'inputsAccessible': true,
  'findings':
      findings ??
      const [
        {
          'severity': 'blocking',
          'title': 'Compute tax after the order total is fixed',
          'path': 'lib/orders/order.dart',
          'line': 42,
        },
        {
          'severity': 'blocking',
          'title': 'Plan task 2 (persist the refund) is not implemented',
          'path': 'lib/orders/refund.dart',
          'line': 3,
        },
      ],
};

/// The first candidate's round: a carried-free review of head-1 and a
/// complete OCR run with one duplicate finding and one additional finding.
///
/// The duplicate is `lib/orders/order.dart:42` — the same place the reviewer's
/// blocking finding names. The additional is `lib/orders/idle.dart:12`, which
/// the reviewer did not report.
Map<String, Object?> pilotRoundOneWire() => {
  'number': 1,
  'approvalRevision': 1,
  'implementEffectId': 'effect-implementer-1',
  'baseSha': pilotBaseSHA,
  'headSha': pilotHeadOne,
  'treeSha': 'tree-1',
  'ci': null,
  'implementation': null,
  'review': pilotReviewWire(),
  'ocrRun': ocrRunWire(
    headSha: pilotHeadOne,
    state: 'complete',
    selected: 3,
    completed: 3,
    elapsedMs: 48000,
    usage: const {
      'inputTokens': 9000,
      'outputTokens': 1500,
      'totalTokens': 10500,
    },
    findings: [
      ocrFindingWire(
        id: 'f1',
        severity: 'high',
        category: 'bug',
        path: 'lib/orders/order.dart',
        startLine: 42,
        endLine: 44,
        explanation: 'Tax is applied to the total before the total is fixed.',
      ),
      ocrFindingWire(
        id: 'f2',
        severity: 'medium',
        category: 'bug',
        path: 'lib/orders/idle.dart',
        startLine: 12,
        endLine: 12,
        explanation: 'The retry loop never resets the backoff.',
      ),
    ],
  ),
  'startedAt': '2026-11-17T09:00:00Z',
  'finishedAt': '2026-11-17T09:24:00Z',
};

/// The repair head's round: the reviewer still records the plan omission OCR
/// did not report, and OCR's run stopped on the soft token budget — a partial
/// result that reviewed two of four eligible files.
Map<String, Object?> pilotRoundTwoWire() => {
  'number': 2,
  'approvalRevision': 1,
  'implementEffectId': 'effect-implementer-2',
  'baseSha': pilotBaseSHA,
  'headSha': pilotHeadTwo,
  'treeSha': 'tree-2',
  'ci': null,
  'implementation': null,
  'review': pilotReviewWire(
    operationId: 'effect-review-2',
    headSha: pilotHeadTwo,
    findings: const [
      {
        'severity': 'blocking',
        'title': 'Plan task 2 (persist the refund) is not implemented',
        'path': 'lib/orders/refund.dart',
        'line': 3,
      },
    ],
  ),
  'ocrRun': ocrRunWire(
    effectId: 'effect-review-2',
    headSha: pilotHeadTwo,
    state: 'partial',
    reasonCode: 'incomplete_coverage',
    selected: 4,
    completed: 2,
    failed: 0,
    waived: 2,
    elapsedMs: 96000,
    usage: const {
      'inputTokens': 140000,
      'outputTokens': 10000,
      'totalTokens': 150000,
      'budgetExceeded': true,
    },
    findings: [
      ocrFindingWire(
        id: 'f1',
        severity: 'low',
        category: 'style',
        path: 'lib/orders/refund.dart',
        startLine: 9,
        endLine: 9,
        explanation: 'The refund row is written without its currency.',
      ),
    ],
  ),
  'startedAt': '2026-11-17T09:30:00Z',
  'finishedAt': '2026-11-17T10:06:00Z',
};

/// A run still waiting for another automated review to release the host slot
/// (C1): the record stays running with the reason `waiting` until the agent
/// reports that the run began, and it carries no coverage or findings.
Map<String, Object?> pilotWaitingRunWire({
  String effectId = 'effect-review-2',
  String headSha = pilotHeadTwo,
}) => ocrRunWire(
  effectId: effectId,
  headSha: headSha,
  state: 'running',
  reasonCode: 'waiting',
);
