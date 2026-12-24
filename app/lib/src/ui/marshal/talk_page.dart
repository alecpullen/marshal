import 'dart:async';

import '../../model/agent_options_model.dart';
import '../../model/composer_model.dart';
import '../../model/inbox_model.dart' as inbox;
import '../../model/nav_model.dart' show projectName;
import '../../model/place.dart';
import '../../model/session_access_model.dart';
import '../../model/stack_store.dart';
import '../../model/talk_desk.dart';
import '../../model/talk_start_model.dart';
import '../../model/thread_view_state.dart';
import '../../model/threads_model.dart';
import '../inbox/answerable_ask.dart' show AnswerAsk;
import '../kit/kit.dart';
import '../shared/start_frame.dart';
import '../thread/thread_composer.dart';
import '../thread/transcript.dart';
import 'talk_list.dart';

/// A thread that has not started (marshal-threads T6 to T8): three ways in
/// and the box, with the chips the first message fixes. Nothing reaches a
/// daemon before that message.
class NewTalkPage extends StatefulWidget {
  const NewTalkPage({super.key, required this.desk, this.onOpen, this.state});

  final TalkDesk desk;

  /// Where the thread the first message made is opened.
  final void Function(Place place)? onOpen;

  /// The data state a fixture draws this screen in (§7).
  final StateKind? state;

  @override
  State<NewTalkPage> createState() => _NewTalkPageState();
}

class _NewTalkPageState extends State<NewTalkPage> {
  late final TalkStartModel _start = widget.desk.start();
  late final ComposerModel _composer = widget.desk.blank;

  @override
  void initState() {
    super.initState();
    widget.desk.onStarted = _started;
  }

  /// Only while this page is up: a person who has left is not pulled back.
  @override
  void dispose() {
    if (widget.desk.onStarted == _started) widget.desk.onStarted = null;
    super.dispose();
  }

  void _started(String host, Thread thread) =>
      widget.onOpen?.call(Place.talk(host: host, id: thread.id));

  List<MenuChoice> _choices(
    List<TalkPick> picks,
    String chosen,
    void Function(String value) choose,
  ) => [
    for (final pick in picks)
      MenuChoice(
        pick.name,
        pick.explanation,
        selected: pick.value == chosen,
        onSelect: pick.enabled ? () => choose(pick.value) : null,
      ),
  ];

  /// [joined] makes the model and effort one chip, as a phone's box has room
  /// for.
  List<ComposerPick> _picks(bool joined) {
    final start = _start;
    final several = widget.desk.store.hosts.length > 1;
    return [
      ComposerPick(
        label: start.place?.name ?? 'Any project',
        tooltip: 'Project',
        choices: [
          for (final place in start.places)
            MenuChoice(
              place.name,
              place.root.isEmpty
                  ? 'Every project it can read'
                  : (several ? '${place.root} on ${place.host}' : place.root),
              selected: place.key == start.place?.key,
              onSelect: () => start.choosePlace(place),
            ),
        ],
      ),
      ComposerPick(
        label: start.runnerName,
        tooltip: 'Who runs it',
        choices: _choices(start.runnerPicks, start.runner, start.chooseRunner),
      ),
      if (start.modelName case final model? when joined)
        ComposerPick(
          label: switch (start.effortName) {
            null => model,
            _ when start.effort.isEmpty => '$model · Default',
            final effort => '$model · $effort',
          },
          tooltip: 'Model and effort',
          choices: [
            ..._choices(start.modelPicks, start.model, start.chooseModel),
            ..._choices(start.effortPicks, start.effort, start.chooseEffort),
          ],
        ),
      if (start.modelName case final model? when !joined)
        ComposerPick(
          label: model,
          tooltip: 'Model',
          choices: _choices(start.modelPicks, start.model, start.chooseModel),
        ),
      if (start.effortName case final effort? when !joined)
        ComposerPick(
          label: effort,
          tooltip: 'Effort',
          choices: _choices(
            start.effortPicks,
            start.effort,
            start.chooseEffort,
          ),
        ),
    ];
  }

  /// Puts [text] in the box, after what is there.
  void _fill(String text) {
    final draft = widget.desk.draft;
    final held = draft.draft.trimRight();
    draft
      ..rememberFocus(ThreadFocus.composer)
      ..draft = held.isEmpty ? text : '$held\n\n$text';
  }

  List<MenuChoice> _fills(List<TalkFill> fills, String explanation) => [
    for (final fill in fills)
      MenuChoice(fill.name, explanation, onSelect: () => _fill(fill.text)),
  ];

  @override
  Widget build(BuildContext context) {
    final state = widget.state;
    final host = _start.place?.host ?? '';
    return ListenableBuilder(
      listenable: Listenable.merge([_start, widget.desk.draft]),
      builder: (context, _) {
        final compact = MediaQuery.sizeOf(context).width < Layout.narrow;
        final attach = [
          ..._fills(_start.recipes, 'Recipe'),
          ..._fills(_start.issues, 'Issue'),
        ];
        final backlog = _start.backlog;
        return StartFrame(
          title: 'New thread',
          heading: 'What should we build?',
          text: compact
              ? 'Describe it roughly. Marshal writes the spec and plans with '
                    'you.'
              : 'Describe it roughly. Marshal reads the code, asks what it '
                    'needs to, and writes the spec and plans with you.',
          notes: [
            if (state == StateKind.loading) const StateMessage.loading(),
            if (state == StateKind.stale) const StateMessage.stale(age: '4m'),
            if (state == StateKind.unauthorized)
              const StateMessage.unauthorized(),
            if (state == StateKind.empty)
              const StateMessage.empty(
                message:
                    'No projects yet. A thread can read one once it is added.',
              ),
            if (state == StateKind.unavailable || _start.places.isEmpty)
              StateMessage.unavailable(host: host.isEmpty ? 'The host' : host),
            if (state == StateKind.error)
              StateMessage.error(
                message: 'The host could not be read.',
                retry: StateAction(
                  'Try again',
                  onTap: () => unawaited(_start.load()),
                ),
              ),
          ],
          composer: ThreadComposer(
            model: _composer,
            view: widget.desk.draft,
            hint: 'Message Marshal',
            talk: true,
            autofocus: true,
            picks: _picks(compact),
            attachChoices: attach,
          ),
          below: [
            Btn(
              'Something is broken',
              onTap: () => _fill('Something is broken: '),
            ),
            Menu(
              choices: [
                MenuChoice(
                  'Paste it',
                  'Put the plan in the box',
                  onSelect: () => _fill('I have a plan already:\n'),
                ),
                MenuChoice(
                  'Attach it',
                  'A text file from this computer',
                  onSelect: () {
                    _fill('I have a plan already. It is attached.');
                    unawaited(_composer.pickAndAttach());
                  },
                ),
              ],
              anchor: (context, toggle) =>
                  Btn('I have a plan already', onTap: toggle),
            ),
            if (backlog.isNotEmpty)
              Menu(
                choices: _fills(backlog, 'From the backlog'),
                anchor: (context, toggle) => Btn(
                  'Pick from the backlog · ${backlog.length}',
                  onTap: toggle,
                ),
              ),
          ],
        );
      },
    );
  }
}

/// One thread: its transcript and its box (marshal-threads T9, T11).
class TalkPage extends StatefulWidget {
  const TalkPage({
    super.key,
    required this.desk,
    required this.host,
    required this.id,
    required this.onOpen,
    this.asks = const [],
    this.onAnswer,
    this.now,
    this.storeFor,
    this.state,
  });

  final TalkDesk desk;
  final String? host;
  final String id;
  final void Function(Place place) onOpen;

  /// The asks waiting anywhere; the ones of this thread are pinned in it.
  final List<inbox.Ask> asks;
  final AnswerAsk? onAnswer;
  final DateTime? now;

  /// A fixture's transcript in place of the host's.
  final StackStore Function(String sessionId)? storeFor;

  /// The data state a fixture draws this screen in (§7).
  final StateKind? state;

  @override
  State<TalkPage> createState() => _TalkPageState();
}

class _TalkPageState extends State<TalkPage> {
  StackStore? _store;
  ComposerModel? _composer;
  AgentOptionsModel? _options;
  ThreadViewState? _view;
  String _session = '';
  bool _running = false;

  ThreadsModel get _threads => widget.desk.threads;

  @override
  void initState() {
    super.initState();
    _threads.addListener(_changed);
    _follow();
  }

  @override
  void dispose() {
    _threads.removeListener(_changed);
    _release();
    super.dispose();
  }

  void _changed() {
    if (mounted) setState(_follow);
  }

  void _release() {
    _store
      ?..stop()
      ..dispose();
    _composer?.dispose();
    _options?.dispose();
    _view?.dispose();
    _store = null;
    _composer = null;
    _options = null;
    _view = null;
  }

  /// Builds what reads the thread's session once it has one, and follows the
  /// turn it reports.
  void _follow() {
    final entry = _threads.entry(widget.host, widget.id);
    if (entry == null) return;
    final (host: host, thread: thread) = entry;
    final session = thread.sessionID ?? '';
    final running = thread.state == ThreadState.threadWorking;
    if (session.isNotEmpty && session != _session) {
      _release();
      _session = session;
      _running = running;
      final view = ThreadViewState();
      _view = view;
      _composer = widget.desk.composerFor(host, thread, view);
      final store =
          widget.storeFor?.call(session) ??
          widget.desk.storeFor(host, thread.id, session);
      _store = store..start();
      _options = widget.desk.optionsFor(host, session);
      unawaited(_options!.refresh());
    } else if (_running != running) {
      _running = running;
      _composer?.setRunning(running);
      if (!running) unawaited(_options?.refresh());
    }
  }

  String _where(TalkEntry entry) {
    final thread = entry.thread;
    final runner = (thread.runner ?? '').isEmpty ? 'Marshal' : thread.runner!;
    final roots = [
      for (final project in widget.desk.store.projects(host: entry.host))
        if (thread.projectIDs.contains(SessionAccessModel.factoryId(project)))
          projectName(project.root),
    ];
    return '$runner · ${roots.isEmpty ? 'Any project' : roots.join(', ')}';
  }

  @override
  Widget build(BuildContext context) {
    final entry = _threads.entry(widget.host, widget.id);
    final compact = MediaQuery.sizeOf(context).width < Layout.narrow;
    final choices = entry == null
        ? const <MenuChoice>[]
        : talkChoices(
            context,
            _threads,
            entry,
            onDeleted: () => widget.onOpen(const Place.talk()),
          );
    final actions = [
      if (choices.isNotEmpty)
        Menu(
          icon: true,
          choices: choices,
          anchor: (context, toggle) =>
              IconBtn(Glyphs.ellipsis, tooltip: 'Thread menu', onTap: toggle),
        ),
    ];
    final title = entry?.thread.title ?? 'Thread';
    final where = entry == null || compact ? null : _where(entry);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        TopBarScope.maybeOf(context)
                ?.bar(title: title, subtitle: where, actions: actions) ??
            TopBar(
              title: title,
              subtitle: where,
              actions: actions,
              compact: compact,
            ),
        Expanded(child: _body(context, entry)),
      ],
    );
  }

  Widget _body(BuildContext context, TalkEntry? entry) {
    final e = Ember.of(context);
    final refused = widget.desk.store.hosts.any(
      (host) => host.name == widget.host && host.refused,
    );
    if (widget.state == StateKind.unauthorized || refused) {
      return const Padding(
        padding: EdgeInsets.all(Space.s24),
        child: StateMessage.unauthorized(),
      );
    }
    if (widget.state == StateKind.unavailable) {
      return Padding(
        padding: const EdgeInsets.all(Space.s24),
        child: StateMessage.unavailable(host: widget.host ?? 'The host'),
      );
    }
    if (entry == null) {
      final failure = _threads.failures[widget.host];
      return Padding(
        padding: const EdgeInsets.all(Space.s24),
        child: _threads.loading
            ? const StateMessage.loading()
            : failure != null
            ? StateMessage.error(
                message: failure,
                retry: StateAction(
                  'Try again',
                  onTap: () => unawaited(_threads.reload()),
                ),
              )
            : StateMessage.empty(
                message: 'This thread is gone.',
                action: StateAction(
                  'New thread',
                  onTap: () => widget.onOpen(const Place.talk()),
                ),
              ),
      );
    }
    final (host: host, thread: thread) = entry;
    final closed = thread.state == ThreadState.threadClosed;
    final composer = _composer;
    final store = _store;
    final view = _view;
    final asks = [
      for (final ask in widget.asks)
        if (ask.thread?.host == host && ask.thread?.id == thread.sessionID) ask,
    ];
    final note = [
      if (thread.restartedAt != null)
        'This thread was started again, and its earlier turns are gone.',
      if (thread.state == ThreadState.threadFailed) thread.line,
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Expanded(
          child: store == null || view == null
              ? Padding(
                  padding: const EdgeInsets.all(Space.s24),
                  child: thread.state == ThreadState.threadWorking
                      ? const StateMessage.loading()
                      : StateMessage.empty(message: thread.line),
                )
              : Transcript(
                  store: store,
                  view: view,
                  asks: asks,
                  asksFlush: true,
                  onAnswer: widget.onAnswer,
                  now: widget.now,
                  running: thread.state == ThreadState.threadWorking,
                  home: (host: host, project: null),
                ),
        ),
        Align(
          heightFactor: 1,
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: Layout.reading),
            child: Padding(
              padding: const EdgeInsets.fromLTRB(
                Space.s12,
                Space.s8,
                Space.s12,
                Space.s12,
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                mainAxisSize: MainAxisSize.min,
                children: [
                  if (widget.state == StateKind.stale) ...[
                    const StateMessage.stale(age: '4m'),
                    const SizedBox(height: Space.s8),
                  ],
                  for (final line in note) ...[
                    Text(line, style: e.small.tint(e.muted)),
                    const SizedBox(height: Space.s8),
                  ],
                  if (closed)
                    Text(
                      'This thread is closed. It can be read.',
                      style: e.small.tint(e.muted),
                    )
                  else if (composer != null && view != null)
                    ThreadComposer(
                      model: composer,
                      view: view,
                      hint: 'Message Marshal',
                      talk: true,
                      agentOptions: _options,
                    ),
                ],
              ),
            ),
          ),
        ),
      ],
    );
  }
}
