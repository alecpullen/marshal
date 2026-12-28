import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/factory_usage_model.dart';
import 'package:marshal_app/src/model/item_overview_store.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../model/support.dart';
import 'pulls.dart';

/// The work item page's Overview as a daemon that serves the route answers it
/// (work-item-overview): the four stages the mockups draw.
enum OverviewStage { building, review, ready, waiting }

final overviewNow = DateTime.utc(2026, 12, 24, 12);

String _ago(Duration span) => overviewNow.subtract(span).toIso8601String();

final _zero = DateTime.utc(1).toIso8601String();

const overviewGoal =
    'A thread keeps its work items in view: it shows how each one is going, '
    'wakes its agent when one needs help with the plan, and lets the agent '
    'answer.';

const overviewReport =
    'Threads now carry their items and a line saying where they stand. A '
    'thread\u2019s agent is woken for questions about its plan and can answer '
    'them. Nothing is left to do.';

const _sentBack =
    'Sent back: 4 faults. The first: a handed-back question could be lost if '
    'the save failed.';

const _titles = [
  'Thread items, their stories and Done',
  'Waking the thread',
  'Answering',
  'One owner each',
];

Map<String, Object?> _round(
  int number, {
  required Duration started,
  Duration? ended,
  String? phase,
  int build = 0,
  int checks = 0,
  int review = 0,
  int person = 0,
  String? line,
}) => {
  'number': number,
  'startedAt': _ago(started),
  'endedAt': ended == null ? _zero : _ago(ended),
  'phase': ?phase,
  'buildSeconds': build,
  'checksSeconds': checks,
  'reviewSeconds': review,
  'personSeconds': person,
  'line': ?line,
};

Map<String, Object?> _worker(
  String agent,
  String role,
  int? round,
  String state,
  String line,
  int seconds,
) => {
  'agentId': agent,
  'sessionId': 'sess-$agent',
  'role': role,
  'round': ?round,
  'state': state,
  'line': line,
  'seconds': seconds,
};

FactoryItemOverview overviewAnswer(
  OverviewStage stage, {
  FactoryOverviewReview? review,
}) {
  final building = stage == OverviewStage.building;
  final ready = stage == OverviewStage.ready;
  final states = building
      ? const [('done', 660), ('done', 960), ('doing', 240), ('pending', 0)]
      : const [('done', 1140), ('done', 900), ('done', 660), ('done', 480)];
  final first = _round(
    1,
    started: const Duration(minutes: 93),
    ended: const Duration(minutes: 32),
    build: 3180,
    checks: 40,
    review: 420,
    person: stage == OverviewStage.review ? 900 : 0,
    line: _sentBack,
  );
  return FactoryItemOverview.fromJson({
    'itemId': 'wo-overview',
    'decisionsChange': false,
    if (review != null) 'review': review.toJson(),
    'goal': overviewGoal,
    'now': switch (stage) {
      OverviewStage.building => {
        'kind': 'working',
        'title': 'Building step 3 of 4: Answering',
        'detail':
            'The implementer is working. Last commit 4 minutes ago: '
            '\u201cwaking the thread\u201d.',
        'since': _ago(const Duration(minutes: 31)),
      },
      OverviewStage.review => {
        'kind': 'working',
        'title': 'Reviewing round 2: the automated review is running',
        'detail':
            'The reviewer starts when it is done. All 14 checks passed on this '
            'version.',
        'since': _ago(const Duration(minutes: 12)),
      },
      OverviewStage.ready => {
        'kind': 'ready',
        'title': 'Ready to merge',
        'detail':
            'Reviewed twice. 14 checks passed. One small note was left open.',
        'since': _ago(const Duration(minutes: 3)),
      },
      OverviewStage.waiting => {
        'kind': 'person',
        'title': 'Which branch should this target?',
        'since': _ago(const Duration(minutes: 8)),
      },
    },
    if (!building) 'changed': {'text': overviewReport, 'round': 2},
    'steps': [
      for (final (index, (state, seconds)) in states.indexed)
        {
          'number': index + 1,
          'title': _titles[index],
          'state': state,
          if (seconds > 0) 'seconds': seconds,
        },
    ],
    'rounds': [
      if (building)
        _round(
          1,
          started: const Duration(minutes: 31),
          phase: 'build',
          build: 1860,
        )
      else ...[
        _round(
          2,
          started: const Duration(minutes: 31),
          ended: ready ? const Duration(minutes: 3) : null,
          phase: ready ? null : 'review',
          build: 600,
          checks: 40,
          review: ready ? 1200 : 740,
          line: ready
              ? 'Fixed the four faults. Passed review with one small note.'
              : 'Fixes the four faults from round 1.',
        ),
        first,
      ],
    ],
    'workers': [
      if (building)
        _worker(
          'agent-1',
          'implementer',
          1,
          'working',
          'Working on step 3',
          1860,
        )
      else ...[
        _worker(
          'agent-3',
          'reviewer',
          2,
          ready ? 'finished' : 'waiting',
          ready
              ? 'Finished \u00B7 passed it'
              : 'Waiting for the automated review',
          ready ? 1200 : 720,
        ),
        _worker(
          'agent-2',
          'reviewer',
          1,
          'finished',
          'Finished \u00B7 sent it back',
          420,
        ),
        _worker(
          'agent-1',
          'implementer',
          2,
          'finished',
          'Finished round 2',
          3780,
        ),
      ],
    ],
  });
}

FactoryCI _ci() => FactoryCI.fromJson({
  'headSha': 'head-2',
  'checks': [
    for (var i = 0; i < 14; i++)
      {
        'key': {'kind': 'check_run', 'name': 'check $i', 'appId': 7},
        'id': 'check-$i',
        'sha': 'head-2',
        'status': 'completed',
        'conclusion': 'success',
        'url': '',
        'logTail': '',
        'observedAt': '2026-12-24T11:00:00Z',
      },
  ],
  'complete': true,
  'observedAt': '2026-12-24T11:00:00Z',
});

/// The item's record at [stage].
FactoryItem overviewItem(OverviewStage stage) => factoryItem(
  id: 'wo-overview',
  title: 'A thread follows its work items',
  state: switch (stage) {
    OverviewStage.building => 'implementing',
    OverviewStage.review => 'reviewing',
    OverviewStage.ready => 'ready',
    OverviewStage.waiting => 'needs_input',
  },
  stage: stage == OverviewStage.building ? 'implement' : 'review',
  project: '/home/u/marshal',
  plan: [
    for (final (index, title) in _titles.indexed)
      '## Task ${index + 1}: $title\nDo it.\n',
  ].join(),
  workers: [
    factoryWorker(agentId: 'agent-1', sessionId: 'sess-agent-1'),
    if (stage != OverviewStage.building) ...[
      factoryWorker(
        agentId: 'agent-2',
        sessionId: 'sess-agent-2',
        role: 'reviewer',
      ),
      factoryWorker(
        agentId: 'agent-3',
        sessionId: 'sess-agent-3',
        role: 'reviewer',
      ),
    ],
  ],
  rounds: [
    factoryRound(),
    if (stage != OverviewStage.building) factoryRound(number: 2, ci: _ci()),
  ],
  updatedAt: overviewNow.subtract(const Duration(minutes: 3)),
  submission: const FactorySubmissionRef(
    id: 'sub-1',
    title: 'Marshal threads',
    position: 8,
    size: 8,
  ),
  prs: [
    if (stage != OverviewStage.building)
      factoryPR(number: 777, draft: stage != OverviewStage.ready),
  ],
  history: [factoryEvent(1, 'created', 'The draft was created')],
  decision: stage == OverviewStage.waiting
      ? FactoryDecision.fromJson({
          'id': 'decision-1',
          'kind': 'question',
          'question': 'Which branch should this target?',
          'reason': '',
          'effectId': 'effect-1',
          'createdAt': _ago(const Duration(minutes: 8)),
        })
      : null,
);

/// The overview held for [stage], as the page is given it.
ItemOverviewView overviewView(
  OverviewStage stage, {
  ItemOverviewStatus status = ItemOverviewStatus.ready,
  FactoryOverviewReview? review,
}) => ItemOverviewView(
  status: status,
  data: status == ItemOverviewStatus.ready || status == ItemOverviewStatus.stale
      ? overviewAnswer(stage, review: review)
      : null,
  staleAge: status == ItemOverviewStatus.stale ? '2m' : null,
  failure:
      status == ItemOverviewStatus.stale || status == ItemOverviewStatus.error
      ? 'The daemon did not answer.'
      : null,
  onRetry: () {},
);

/// The item page at [stage].
Widget overviewScreen(
  OverviewStage stage, {
  ItemOverviewView? overview,
  FactoryOverviewReview? review,
  Future<void> Function(bool skipIfClean)? onSetReview,
  Future<void> Function()? onApprove,
  FactoryItem? item,
  StateKind? state,
  void Function(WorkItemWorker worker)? onOpenWorker,
  FactoryUsageView? usage,
}) {
  final record = item ?? overviewItem(stage);
  final pulls = <PullView>[
    if (stage != OverviewStage.building)
      pullView(
        number: 777,
        draft: stage != OverviewStage.ready,
        factoryItem: record.id,
      ),
  ];
  return WorkItemScreen(
    item: WorkItemView.of(
      'local',
      record,
      now: overviewNow,
      status: FactoryItemStatus(
        itemID: record.id,
        retryNeedsRounds: false,
        unpushed: 0,
        unpushedKnown: false,
        observedAt: '',
        waitingSince: _zero,
        route: const FactoryProviderPoolRoute(model: 'deepseek-v4.1-flash'),
      ),
    ),
    state: state,
    usage: usage,
    now: overviewNow,
    pulls: pulls,
    overview: overview ?? overviewView(stage, review: review),
    onSetReview: onSetReview,
    onApprove: onApprove,
    onOpenWorker: onOpenWorker ?? (_) {},
    onSetPriority: (_) {},
    onOpenItem: (_) {},
  );
}

/// The Review part as the daemon sends it, for the item page's states.
FactoryOverviewReview overviewReviewFixture({
  bool skipIfClean = false,
  bool? suggested,
  bool canChange = true,
  List<String>? commands,
  List<String>? unrunnable,
  String? line,
}) => FactoryOverviewReview(
  skipIfClean: skipIfClean,
  suggested: suggested,
  canChange: canChange,
  commands: commands,
  unrunnable: unrunnable,
  line: line,
);
