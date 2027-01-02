import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/attention.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as model;
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/marshal_watch_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/inbox/answerable_ask.dart' show AnswerAsk;
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/earlier_conversation.dart';
import 'package:marshal_app/src/ui/marshal/marshal_place.dart';
import 'package:marshal_app/src/ui/marshal/watch_panel.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';

import 'screens.dart';

/// Marshal's page as the enforcement tests pump it: one supervisor on an
/// ordinary afternoon, and each state marshal-always-on D23 names.
///
/// The clock is a local one, so the times the page draws are the same in every
/// zone the tests run in.
final marshalNow = DateTime(2026, 12, 22, 15, 47);

String _at(Duration before) =>
    marshalNow.subtract(before).toUtc().toIso8601String();

int _ms(Duration before) => marshalNow.subtract(before).millisecondsSinceEpoch;

const _minute = Duration(minutes: 1);

/// The host's one conversation.
MarshalHome marshalHome({
  CoordinatorAgentState agent = CoordinatorAgentState.coordinatorAgentRunning,
  String? detail,
}) => MarshalHome(
  task: CoordinatorTask(
    id: 'primary',
    sessionID: 'coord-primary',
    title: 'Marshal',
    status: CoordinatorTaskStatus.coordinatorTaskOpen,
    revision: 1,
    projects: const [],
    createdAt: _at(const Duration(days: 6)),
    updatedAt: _at(_minute),
  ),
  agent: agent,
  detail: detail,
);

/// The question this afternoon's update ends with.
MarshalDecision marshalDecision({
  String id = 'd-689',
  String question = 'Merge #689, the fix #670 is waiting on?',
  String why =
      'All 13 checks pass and the review is clean. It takes effect after a '
      'daemon restart, which pauses three running agents for about a minute.',
  MarshalDecisionStatus status = MarshalDecisionStatus.marshalDecisionOpen,
  String? answer,
  String? detail,
  Duration age = const Duration(minutes: 4),
  Duration settled = _minute,
  List<MarshalDecisionOption>? options,
}) => MarshalDecision(
  id: id,
  question: question,
  why: why,
  recommended: 'merge',
  options:
      options ??
      const [
        MarshalDecisionOption(
          id: 'merge',
          label: 'Merge #689',
          command: MarshalDecisionCommand(
            kind: 'merge_pr',
            itemID: 'i-settle',
            reason: 'Unblocks #670',
          ),
        ),
        MarshalDecisionOption(
          id: 'read',
          label: 'Read the change',
          openItem: 'i-settle',
        ),
        MarshalDecisionOption(
          id: 'later',
          label: 'Not yet',
          reply: 'Not yet. Ask me again after the release.',
        ),
      ],
  basis: const [MarshalDecisionBasis(itemID: 'i-settle', state: 'ready')],
  status: status,
  answer: answer,
  detail: detail,
  createdAt: _at(age),
  settledAt: status == MarshalDecisionStatus.marshalDecisionOpen
      ? null
      : _at(settled),
);

MarshalCommitment _commitment(
  String id,
  String title,
  Duration age, {
  String? waitingOn,
  String goal = '',
  String? next,
  List<String> items = const [],
}) => MarshalCommitment(
  id: id,
  title: title,
  goal: goal,
  waitingOn: waitingOn,
  next: next,
  itemIDs: items,
  status: MarshalCommitmentStatus.marshalCommitmentWatching,
  createdAt: _at(age),
  updatedAt: _at(age),
);

final _commitments = [
  _commitment(
    'c-670',
    'Get #670 moving again',
    const Duration(hours: 26),
    waitingOn: 'Waiting on #689 to merge, then I retry it',
    goal:
        'Finish the self-resolving stops work: its review has no worker left '
        'to answer, so it cannot settle until #689 is live.',
    next: 'Retry its review round',
    items: ['i-stops', 'i-settle'],
  ),
  _commitment(
    'c-speed',
    'Factory speed',
    const Duration(hours: 6),
    waitingOn: 'Journal patches next, then I measure for an hour',
    goal: 'Bring a scheduling pass under two seconds with 20 items open.',
    items: ['i-journal'],
  ),
  _commitment(
    'c-studio',
    'Studio redesign',
    const Duration(hours: 3),
    waitingOn: 'R2 and R3 in progress, 4 parts queued',
    goal: 'Tell you when each part is ready to look at.',
    items: ['i-r2', 'i-r3'],
  ),
];

MarshalAction _action(
  String id,
  String kind,
  String title,
  String reason,
  Duration age,
) => MarshalAction(
  id: id,
  at: _at(age),
  kind: kind,
  itemID: 'i-$id',
  title: title,
  reason: reason,
);

final _actions = [
  _action(
    'journal',
    'reconcile',
    'Journal patches',
    'Known flaky test, now passing',
    const Duration(minutes: 3),
  ),
  _action(
    'shell',
    'retry',
    'the redesign shell',
    'Its stream stalled with 8 tasks done',
    const Duration(hours: 5),
  ),
  _action(
    'lost',
    'create_draft',
    'a fix for lost publishes',
    'Waiting for your approval in Now',
    const Duration(hours: 8),
  ),
];

/// What Marshal is watching this afternoon.
MarshalWatch marshalWatch({
  List<MarshalDecision>? decisions,
  List<MarshalCommitment>? commitments,
  List<MarshalAction>? actions,
  bool paused = false,
  int held = 0,
  Duration? quiet,
  int checks = 0,
  List<MarshalUpdate>? updates,
  MarshalReply? reply,
}) => MarshalWatch(
  commitments: commitments ?? _commitments,
  decisions: decisions ?? [marshalDecision()],
  actions: actions ?? _actions,
  watching: MarshalWatching(
    paused: paused,
    lastCheckAt: _at(const Duration(minutes: 2)),
    quietSince: quiet == null ? null : _at(quiet),
    quietChecks: checks,
    held: held,
    updates:
        updates ??
        [
          MarshalUpdate(
            id: 'u-1',
            at: _at(const Duration(hours: 4)),
            cause: 'changes',
          ),
          MarshalUpdate(
            id: 'u-2',
            at: _at(const Duration(minutes: 4, seconds: 30)),
            items: const ['i-publish', 'i-journal', 'i-stops'],
            cause: 'changes',
          ),
        ],
    reply: reply,
  ),
);

/// The items the updates name.
const marshalNames = {
  'i-settle': 'Delegated recovery settles without its worker',
  'i-stops': 'Self-resolving stops',
  'i-journal': 'Journal patches',
  'i-publish': 'Publish never rewinds',
  'i-r2': 'Studio redesign R2 — Now, on the desktop',
  'i-r3': 'Studio redesign R3 — The work-item page',
};
const _pulls = {689: 'i-settle', 670: 'i-stops', 688: 'i-journal'};

/// One turn of the conversation: what opened it, what it did and what it said.
typedef MarshalTurnFixture = ({
  String id,
  String opened,
  Duration age,
  List<(String verb, String target)> calls,
  String said,
  bool live,
  bool restarted,
});

MarshalTurnFixture marshalTurn(
  String id,
  String opened,
  Duration age,
  String said, {
  List<(String, String)> calls = const [],
  bool live = false,
  bool restarted = false,
}) => (
  id: id,
  opened: opened,
  age: age,
  calls: calls,
  said: said,
  live: live,
  restarted: restarted,
);

StackStore marshalStore(
  List<MarshalTurnFixture> turns, {
  List<String> waiting = const [],
}) => StackStore.seeded(
  StackSnapshot(
    sessionID: 'coord-primary',
    rev: 1,
    roots: [for (final turn in turns) turn.id],
    nodes: [
      if (waiting.isNotEmpty)
        WireNode(
          id: StackStore.bandId,
          kind: 'band',
          band: WireBand(done: 0, total: 0, waiting: waiting),
        ),
      for (final turn in turns) ...[
        WireNode(
          id: turn.id,
          kind: 'turn',
          live: turn.live ? true : null,
          children: [
            '${turn.id}/prompt',
            if (turn.restarted) '${turn.id}/restart',
            if (turn.calls.isNotEmpty) '${turn.id}/step',
            if (turn.said.isNotEmpty) '${turn.id}/final',
          ],
        ),
        if (turn.restarted)
          WireNode(
            id: '${turn.id}/restart',
            kind: 'message',
            parent: turn.id,
            message: WireMessage(
              role: 'system',
              contentType: 'harness_notice',
              content: 'Restarting on a new build.',
            ),
          ),
        WireNode(
          id: '${turn.id}/prompt',
          kind: 'message',
          parent: turn.id,
          message: WireMessage(
            role: 'user',
            content: turn.opened,
            at: _ms(turn.age),
          ),
        ),
        if (turn.calls.isNotEmpty) ...[
          WireNode(
            id: '${turn.id}/step',
            kind: 'step',
            parent: turn.id,
            live: turn.live ? true : null,
            children: [
              for (var i = 0; i < turn.calls.length; i++) '${turn.id}/call$i',
            ],
            step: WireStep(
              headline: '',
              startedAt: _ms(turn.age),
              endedAt: turn.live
                  ? null
                  : _ms(turn.age - const Duration(seconds: 20)),
            ),
          ),
          for (final (i, (verb, target)) in turn.calls.indexed)
            WireNode(
              id: '${turn.id}/call$i',
              kind: 'tool',
              parent: '${turn.id}/step',
              tool: WireTool(
                name: 'marshal_factory_get',
                display: 'Factory',
                verb: verb,
                calls: turn.live && i == turn.calls.length - 1
                    ? null
                    : [WireCall(callID: '${turn.id}-$i', target: target)],
                running: turn.live && i == turn.calls.length - 1
                    ? WireRunning(target: target)
                    : null,
              ),
            ),
        ],
        if (turn.said.isNotEmpty)
          WireNode(
            id: '${turn.id}/final',
            kind: 'final',
            parent: turn.id,
            message: WireMessage(role: 'assistant', content: turn.said),
          ),
      ],
    ],
  ),
);

String _update(String id) =>
    '[marshal-update $id]\nPublish never rewinds: reviewing → ready';

final _morning = marshalTurn(
  't-0',
  'is 670 still stuck after the restart?',
  const Duration(hours: 2),
  'Yes. Its review has no worker left to answer, and nothing today can settle '
      'that. The fix is #689, which is being built now. I’ll retry #670 as '
      'soon as that fix is live.',
  calls: [('read', 'Self-resolving stops'), ('read', 'its last review round')],
);

final _afternoon = marshalTurn(
  't-1',
  _update('u-2'),
  const Duration(minutes: 4, seconds: 30),
  '**Two fixes finished, and one item is still stuck.**\n\n'
      '[Publish never rewinds](/floor?item=i-publish) passed review and is '
      'ready. [Journal patches](/floor?item=i-journal) failed one check, a '
      'test that also fails on main about 14 times in 100, so I checked it '
      'again and it now passes.\n\n'
      '#670 is still stopping. It can only finish once #689 is live.',
  calls: [
    ('read', 'Journal patches'),
    ('read', 'its failing check'),
    ('read', 'the same check on main'),
  ],
);

/// A factory confirmation Factory watch is parked on.
model.Ask marshalConfirmationAsk({
  String session = 'coord-primary',
  String title = 'Retry Example with 2 more rounds',
}) => model.Ask(
  host: 'local',
  id: 'tc-watch',
  sessionId: session,
  kind: model.AskKind.approval,
  thread: watchRef('local', session, marshalNow.subtract(_minute)),
  title: title,
  body: '',
  actions: const [
    model.AskAction('Approve once', primary: true),
    model.AskAction('Deny'),
  ],
  since: marshalNow.subtract(_minute),
  source: AskSource.fleet,
  scope: AskScope.everyone,
);

/// The page over fixtures, inside the Studio's own frame.
Widget marshalPage({
  MarshalHome? home,
  MarshalWatch? watch,
  Object? homeFailure,
  Object? watchFailure,
  MarshalWatchRoutes? routes,
  Duration readAge = Duration.zero,
  bool seenBefore = true,
  bool running = false,
  bool empty = false,
  List<MarshalTurnFixture>? turns,
  List<String> waiting = const [],
  void Function(String text)? onRunAgain,
  List<model.Ask> asks = const [],
  AnswerAsk? onAnswer,
  Map<String, String> sending = const {},
  Map<String, String> refusals = const {},
  MarshalCounts counts = (items: 12, running: 5, stopped: 0, queued: 10),
  int others = 3,
  // False gives the place alone, for a test that builds the frame itself.
  bool framed = true,
}) {
  final view = ThreadViewState();
  final held = home == null ? null : (turns ?? [_morning, _afternoon]);
  Widget frame(Widget child) => framed ? _MarshalFrame(child: child) : child;
  return frame(
    MarshalPlace(
      watch: MarshalWatchModel.seeded(
        host: 'local',
        now: () => marshalNow,
        home: home,
        watch: watch,
        homeFailure: homeFailure,
        watchFailure: watchFailure,
        routes: routes,
        readAt: watch == null ? null : marshalNow.subtract(readAge),
        seenAt: seenBefore
            ? marshalNow.subtract(const Duration(hours: 1))
            : null,
        turnRunning: running,
        conversationEmpty: empty,
        othersInNow: others,
        counts: home == null ? null : counts,
        names: marshalNames,
        pulls: _pulls,
        moving: const {'i-journal', 'i-r2', 'i-r3'},
        sending: sending,
        refusals: refusals,
      ),
      host: 'local',
      now: marshalNow,
      store: held == null
          ? null
          : marshalStore(empty ? const [] : held, waiting: waiting),
      view: view,
      composer: (consume) => ThreadComposer(
        model: ComposerModel.fixture(
          view: view,
          host: 'local',
          running: running,
        ),
        view: view,
        hint: marshalComposerHint,
        consume: consume,
      ),
      earlier: marshalEarlier,
      onOpen: (_) {},
      permissions: (_) => const SizedBox.shrink(),
      asks: asks,
      onAnswer: onAnswer,
      onRunAgain: onRunAgain,
    ),
  );
}

/// The conversations this host held before it had one Marshal.
final marshalEarlier = [
  MarshalTask(
    id: 'old-1',
    sessionId: 'coord-old-1',
    title: 'What is holding up the capture branch?',
    state: MarshalTaskState.open,
    updatedAt: marshalNow.subtract(const Duration(days: 7)),
  ),
];

Widget _earlier({StackStore? store}) => _MarshalFrame(
  child: EarlierConversation(
    model: MarshalModel.seeded(
      host: 'local',
      tasks: marshalEarlier,
      task: marshalEarlier.first,
      now: () => marshalNow,
    ),
    now: marshalNow,
    store: store,
    view: ThreadViewState(),
    onBack: () {},
  ),
);

/// A route set nothing answers yet.
final marshalSilentRoutes = MarshalWatchRoutes(
  home: () => Future<MarshalHome>.error(StateError('a fixture reads nothing')),
  watch: () =>
      Future<MarshalWatch>.error(StateError('a fixture reads nothing')),
  answer: (_, _) async {},
  setPaused: (_) async {},
  drop: (_) async {},
);

/// Marshal's page in each state every screen has.
Map<StateKind, Widget Function()> marshalStates() => {
  for (final kind in requiredStates)
    kind: () => switch (kind) {
      StateKind.loading => marshalPage(routes: marshalSilentRoutes),
      StateKind.empty => _earlier(),
      StateKind.stale => marshalPage(
        home: marshalHome(),
        watch: marshalWatch(),
        watchFailure: BridgeFailure(500, 'the watch could not be read'),
        readAge: const Duration(minutes: 9),
      ),
      StateKind.error => marshalPage(
        homeFailure: BridgeFailure(
          500,
          'Marshal’s record could not be read on this host.',
        ),
      ),
      StateKind.unavailable => marshalPage(
        homeFailure: const BridgeUnreachable('no answer'),
      ),
      StateKind.unauthorized => marshalPage(
        homeFailure: Unauthorized('sign in'),
      ),
      StateKind.planned => const SizedBox.shrink(),
    },
};

ScreenCase _case(String name, Widget Function() ready) =>
    ScreenCase(name: name, ready: ready, states: marshalStates());

/// Every way Marshal's page is registered (marshal-always-on MA-4, task 5).
final List<ScreenCase> marshalScreens = [
  _case(
    'marshal',
    () => marshalPage(home: marshalHome(), watch: marshalWatch()),
  ),
  _case(
    'marshal · asking for a confirmation',
    () => marshalPage(
      home: marshalHome(),
      watch: marshalWatch(),
      asks: [marshalConfirmationAsk()],
      onAnswer: (ask, action, {reply, answers}) {},
    ),
  ),
  _case(
    'marshal · first use',
    () => marshalPage(
      home: marshalHome(),
      watch: marshalWatch(
        decisions: const [],
        commitments: const [],
        actions: const [],
        updates: const [],
      ),
      empty: true,
      others: 4,
      counts: (items: 12, running: 5, stopped: 1, queued: 10),
    ),
  ),
  _case(
    'marshal · working',
    () => marshalPage(
      home: marshalHome(),
      watch: marshalWatch(decisions: const []),
      running: true,
      turns: [
        _morning,
        _afternoon,
        marshalTurn(
          't-2',
          'what would it take to get everything merged tonight?',
          const Duration(seconds: 20),
          '',
          calls: [
            ('read', 'the queue'),
            ('read', 'Publish never rewinds'),
            ('read', 'Journal patches'),
          ],
          live: true,
        ),
      ],
    ),
  ),
  _case(
    'marshal · stopped by a restart',
    () => marshalPage(
      home: marshalHome(),
      watch: marshalWatch(decisions: const []),
      turns: [
        marshalTurn(
          't-2',
          'what would it take to get everything merged tonight?',
          const Duration(minutes: 2),
          '',
          calls: [('read', 'the queue')],
          restarted: true,
        ),
      ],
      waiting: const ['Also check the phone'],
      onRunAgain: (_) {},
    ),
  ),
  _case(
    'marshal · paused',
    () => marshalPage(
      home: marshalHome(),
      watch: marshalWatch(decisions: const [], paused: true, held: 3),
    ),
  ),
  _case(
    'marshal · quiet stretch',
    () => marshalPage(
      home: marshalHome(),
      watch: marshalWatch(
        decisions: [
          marshalDecision(
            status: MarshalDecisionStatus.marshalDecisionAnswered,
            answer: 'merge',
            age: const Duration(minutes: 104),
            settled: const Duration(minutes: 96),
          ),
        ],
        actions: _actions.skip(1).toList(),
        updates: [
          MarshalUpdate(
            id: 'u-2',
            at: _at(const Duration(minutes: 105)),
            cause: 'changes',
          ),
        ],
        quiet: const Duration(minutes: 93),
        checks: 18,
      ),
      turns: [
        marshalTurn(
          't-1',
          _update('u-2'),
          const Duration(minutes: 105),
          _afternoon.said,
          calls: _afternoon.calls,
        ),
      ],
      seenBefore: false,
    ),
  ),
  _case(
    'marshal · answer sending',
    () => marshalPage(
      home: marshalHome(),
      watch: marshalWatch(),
      sending: const {'d-689': 'merge'},
    ),
  ),
  _case(
    'marshal · answer refused',
    () => marshalPage(
      home: marshalHome(),
      watch: marshalWatch(),
      refusals: const {
        'd-689':
            'The forge would not merge it: a required check, app tests 3 of '
            '4, is still running.',
      },
    ),
  ),
  _case(
    'marshal · lapsed decision',
    () => marshalPage(
      home: marshalHome(),
      watch: marshalWatch(
        decisions: [
          marshalDecision(
            status: MarshalDecisionStatus.marshalDecisionSuperseded,
            detail: '#688 went back to draft',
          ),
        ],
      ),
    ),
  ),
  _case(
    'marshal · decision out of sight',
    () => marshalPage(
      home: marshalHome(),
      watch: marshalWatch(
        decisions: [marshalDecision(age: const Duration(minutes: 118))],
      ),
      turns: [
        _morning,
        for (var i = 0; i < 6; i++)
          marshalTurn(
            't-more$i',
            i.isEven ? 'and the redesign?' : 'why four parts?',
            Duration(minutes: 60 - i * 8),
            'R2 and R3 are being reviewed. Four parts wait on them, because '
                'they all change the shell and would conflict if they ran '
                'together. I expect the first to be ready to look at this '
                'evening.',
          ),
      ],
    ),
  ),
  _case(
    'marshal · long titles',
    () => marshalPage(
      home: marshalHome(),
      watch: marshalWatch(
        decisions: [
          marshalDecision(
            question:
                'Stop “Multi-host factory 12: hosts, projects and drains in '
                'the Studio’s settings” and start it again?',
            why:
                'It has used its three review rounds on the same finding, '
                'about a race in the drain that the plan itself describes '
                'wrongly. More rounds will not settle it. Stopping keeps its '
                'branch, and I would draft a corrected plan for you to '
                'approve.',
            options: const [
              MarshalDecisionOption(
                id: 'merge',
                label: 'Stop it and draft a new plan',
                command: MarshalDecisionCommand(
                  kind: 'stop',
                  itemID: 'i-r2',
                  reason: 'Not converging',
                ),
              ),
              MarshalDecisionOption(
                id: 'read',
                label: 'Read the three reviews first',
                openItem: 'i-r2',
              ),
              MarshalDecisionOption(
                id: 'later',
                label: 'Give it two more review rounds',
                reply: 'Give it two more rounds.',
              ),
            ],
          ),
        ],
        commitments: [
          _commitment(
            'c-long',
            'Tell me when every part of the redesign that touches the shell is '
                'merged',
            const Duration(days: 12),
            waitingOn:
                'Waiting on R2, then on R3, which both change the shell and '
                'cannot run together, and then on the four parts queued '
                'behind them',
            goal: 'Say when it is safe to start on the phone layout.',
            items: ['i-r2', 'i-r3'],
          ),
          ..._commitments,
        ],
      ),
    ),
  ),
  _case(
    'marshal · not running · old daemon',
    () => marshalPage(homeFailure: BridgeFailure(404, 'not found')),
  ),
  _case(
    'marshal · not running · agent failed',
    () => marshalPage(
      home: marshalHome(
        agent: CoordinatorAgentState.coordinatorAgentFailed,
        detail:
            'No model is set for Marshal on this host, and the default slot '
            'is empty.',
      ),
      watch: marshalWatch(),
    ),
  ),
  _case(
    'marshal · host unreachable',
    () => marshalPage(
      home: marshalHome(),
      watch: marshalWatch(),
      homeFailure: const BridgeUnreachable('no answer'),
      readAge: const Duration(minutes: 12),
    ),
  ),
  _case(
    'marshal · panel',
    () => _MarshalFrame(
      child: _PanelSheet(
        watch: MarshalWatchModel.seeded(
          host: 'local',
          now: () => marshalNow,
          home: marshalHome(),
          watch: marshalWatch(),
          counts: (items: 12, running: 5, stopped: 0, queued: 10),
          othersInNow: 3,
          names: marshalNames,
          moving: const {'i-journal', 'i-r2', 'i-r3'},
        ),
      ),
    ),
  ),
  _case(
    'marshal · earlier conversation',
    () => _earlier(store: marshalStore([_morning])),
  ),
];

/// The panel as a phone's sheet draws it, with one commitment open.
class _PanelSheet extends StatelessWidget {
  const _PanelSheet({required this.watch});

  final MarshalWatchModel watch;

  @override
  Widget build(BuildContext context) => Align(
    alignment: Alignment.topCenter,
    child: ConstrainedBox(
      constraints: const BoxConstraints(maxWidth: Layout.palette),
      child: Sheet(
        title: 'Marshal',
        fullHeightNarrow: true,
        scrollable: false,
        child: WatchPanel(
          watch: watch,
          now: marshalNow,
          initiallyOpen: 'c-670',
          onJumpToDecision: (_) {},
          onOpenItem: (_) {},
          onOpenNow: () {},
        ),
      ),
    ),
  );
}

/// The Studio's own frame, so the page is judged where a person meets it.
class _MarshalFrame extends StatelessWidget {
  const _MarshalFrame({required this.child});

  final Widget child;

  @override
  Widget build(BuildContext context) => Shell(
    nav: shellNavFor(const Place.marshal()),
    hosts: shellHosts,
    place: const Place.marshal(),
    now: marshalNow,
    onSelect: (_) {},
    onNew: () {},
    onLeaveSettings: () {},
    content: (_) => child,
  );
}
