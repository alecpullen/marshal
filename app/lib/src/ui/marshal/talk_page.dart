import 'dart:async';

import '../../model/agent_options_model.dart';
import '../../model/backlog_picks.dart';
import '../../model/composer_model.dart';
import '../../model/inbox_model.dart' as inbox;
import '../../model/marshal_watch_model.dart' show MarshalWatchModel;
import '../../model/nav_model.dart' show projectName;
import '../../model/now_model.dart' show NowEntry;
import '../../model/place.dart';
import '../../model/session_access_model.dart';
import '../../model/stack_store.dart';
import '../../model/talk_desk.dart';
import '../../model/talk_permission.dart';
import '../../model/talk_start_model.dart';
import '../../model/thread_paper.dart';
import '../../model/thread_press.dart';
import '../../model/thread_progress.dart';
import '../../model/thread_saves.dart';
import '../../model/thread_view_state.dart';
import '../../model/transcript_reading.dart' show spanWords;
import '../../model/turn_progress.dart';
import '../../model/threads_model.dart';
import '../inbox/answerable_ask.dart' show AnswerAsk;
import '../kit/kit.dart';
import '../scope/studio_scope.dart';
import '../shared/agent_permission_box.dart';
import '../shared/item_link.dart';
import '../shared/start_frame.dart';
import '../thread/reconnecting_line.dart';
import '../thread/thread_composer.dart';
import '../thread/transcript.dart';
import 'backlog_picked.dart';
import 'backlog_picker.dart';
import 'talk_documents.dart';
import 'talk_items.dart';
import 'talk_list.dart';
import 'talk_plans.dart';
import 'talk_unsent.dart';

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

  BacklogPicks get _picked => widget.desk.picks;

  @override
  void initState() {
    super.initState();
    widget.desk.onStarted = _started;
    _picked.addListener(_word);
    _start.addListener(_word);
    _word();
  }

  /// Puts the chosen backlog entries' wording in the box of the project they
  /// were chosen for.
  void _word() {
    final place = _start.place;
    if (place != null) _picked.word(widget.desk.draft, place.key);
  }

  /// Opens the backlog of [place] and takes what the person adds.
  Future<void> _pickBacklog(TalkPlace place) async {
    final model = widget.desk.backlogPicker(place.host, place.root, place.key);
    final chosen = await showBacklogPicker(
      context,
      model,
      host: place.host,
      onOpenItem: widget.onOpen == null
          ? null
          : (id) => widget.onOpen!(itemLink(context, place.host, id)),
    );
    model.dispose();
    if (chosen != null) _picked.set(place.key, chosen);
    unawaited(_start.reloadFills());
  }

  /// Only while this page is up: a person who has left is not pulled back.
  @override
  void dispose() {
    _picked.removeListener(_word);
    _start.removeListener(_word);
    widget.desk.startPermission.decline();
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
    final place = start.place?.name ?? 'Any project';
    return [
      ComposerPick(
        label: place,
        tooltip: 'Project: $place',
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
        tooltip: 'Who runs it: ${start.runnerName}',
        sheetTitle: 'Who runs it',
        choices: _choices(start.runnerPicks, start.runner, start.chooseRunner),
      ),
      if (start.modelName case final model? when joined)
        ComposerPick(
          label: model,
          tail: _effortTail(start),
          tooltip: 'Model and effort: $model${_effortTail(start)}',
          choices: [
            ..._choices(start.modelPicks, start.model, start.chooseModel),
            ..._choices(start.effortPicks, start.effort, start.chooseEffort),
          ],
        ),
      if (start.modelName case final model? when !joined)
        ComposerPick(
          label: model,
          tooltip: 'Model: $model',
          choices: _choices(start.modelPicks, start.model, start.chooseModel),
        ),
      if (start.effortName case final effort? when !joined)
        ComposerPick(
          label: effort,
          tooltip: 'Effort: $effort',
          choices: _choices(
            start.effortPicks,
            start.effort,
            start.chooseEffort,
          ),
        ),
    ];
  }

  /// The effort after a joined model pick's name, or empty when there is none.
  static String _effortTail(TalkStartModel start) => switch (start.effortName) {
    null => '',
    _ when start.effort.isEmpty => ' · Default',
    final effort => ' · $effort',
  };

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
    final permission = widget.desk.startPermission;
    return ListenableBuilder(
      listenable: Listenable.merge([
        _start,
        widget.desk.draft,
        _picked,
        permission,
      ]),
      builder: (context, _) {
        final compact = MediaQuery.sizeOf(context).width < Layout.narrow;
        final attach = [
          ..._fills(_start.recipes, 'Recipe'),
          ..._fills(_start.issues, 'Issue'),
        ];
        final project = _start.place;
        final key = project?.key ?? '';
        final picked = _picked.of(key);
        final written = _start.backlogCount;
        final sending = widget.desk.draft.outgoing
            .where((out) => !out.failed)
            .lastOrNull;
        // The first message is drawn where the thread will draw it while the
        // thread is made. A failure comes back to the box, which kept it all.
        if (sending != null) {
          final bar = TopBarScope.maybeOf(context)?.bar(title: 'New thread');
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              ?bar,
              Expanded(
                child: _FirstMessage(
                  sending,
                  connected: widget.desk.store.hosts.any(
                    (each) => each.name == host && each.live,
                  ),
                  external: _start.runner != marshalRunner,
                  agentName: _start.runnerName,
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
                        if (permission.asking case final ask?) ...[
                          AgentPermissionBox(
                            projects: ask.projects,
                            agent: ask.agent,
                            action: 'Allow and send',
                            busy: permission.allowing,
                            onAllow: () => unawaited(permission.allow()),
                            onDecline: permission.decline,
                          ),
                          const SizedBox(height: Space.s8),
                        ],
                        ThreadComposer(
                          model: _composer,
                          view: widget.desk.draft,
                          hint: 'Message Marshal',
                          talk: true,
                        ),
                      ],
                    ),
                  ),
                ),
              ),
            ],
          );
        }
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
            if (permission.asking case final ask?)
              AgentPermissionBox(
                projects: ask.projects,
                agent: ask.agent,
                action: 'Allow and send',
                busy: permission.allowing,
                onAllow: () => unawaited(permission.allow()),
                onDecline: permission.decline,
              ),
          ],
          composer: ThreadComposer(
            model: _composer,
            view: widget.desk.draft,
            hint: 'Message Marshal',
            talk: true,
            autofocus: true,
            picks: _picks(compact),
            note: _start.modelNote,
            attachChoices: attach,
            referenceSlot: picked.isEmpty
                ? null
                : BacklogPicked(
                    picks: picked,
                    onRemove: (id) => _picked.remove(key, id),
                    onRemoveAll: () => _picked.set(key, const []),
                  ),
            referenceBlock: () => backlogBlock(_picked.of(key)),
            onReferenceSent: () => _picked.sent(key),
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
            if (project != null && project.root.isNotEmpty)
              Btn(
                written > 0
                    ? 'Pick from the backlog · $written'
                    : 'Pick from the backlog',
                onTap: () => unawaited(_pickBacklog(project)),
              ),
          ],
        );
      },
    );
  }
}

/// A thread's first message, drawn as its transcript will draw it, before
/// there is a transcript.
class _FirstMessage extends StatelessWidget {
  const _FirstMessage(
    this.message, {
    required this.connected,
    required this.external,
    required this.agentName,
    this.running = false,
  });

  final Outgoing message;

  /// Whether the host answers.
  final bool connected;

  /// Whether the agent is not Marshal's own.
  final bool external;

  /// Who reads a message added to running work.
  final String agentName;

  /// Whether a turn is known to run.
  final bool running;

  @override
  Widget build(BuildContext context) {
    final chosen = StudioScope.maybeOf(context)?.preferences.general;
    final bubbles =
        chosen?.layoutFor(TranscriptKind.chat) != TranscriptLayout.flat;
    final line = _firstStatus(
      connected: connected,
      external: external,
      running: running,
      message: message,
    );
    return SingleChildScrollView(
      padding: const EdgeInsets.symmetric(
        horizontal: Layout.pageSide,
        vertical: Space.s12,
      ),
      child: Align(
        alignment: Alignment.topCenter,
        heightFactor: 1,
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: Layout.reading),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              PendingMessage(
                bubble: bubbles,
                message: TurnPrompt(
                  text: message.text,
                  speaker: bubbles ? null : 'You',
                  at: message.at,
                ),
                failed: message.failed,
                status: switch (message.state) {
                  OutgoingState.failed => message.why,
                  OutgoingState.queued =>
                    'Queued until the daemon finishes updating',
                  OutgoingState.sending => 'Sending',
                  OutgoingState.sent => 'Sent',
                },
                tick: message.state == OutgoingState.sent,
              ),
              if (line != null)
                Padding(
                  padding: const EdgeInsets.only(bottom: Space.s12),
                  child: line,
                ),
            ],
          ),
        ),
      ),
    );
  }
}

/// What the agent is doing while a thread has no transcript yet, or null when
/// there is nothing to say.
Widget? _firstStatus({
  required bool connected,
  required bool external,
  required bool running,
  Outgoing? message,
}) {
  final progress = turnProgress(
    null,
    running: running,
    outgoing: [?message],
    connected: connected,
    external: external,
  );
  if (progress == null) return null;
  return StatusLine(
    progress.words,
    since: progress.startedAt,
    tone: connected ? StatusLineTone.busy : StatusLineTone.off,
    detail: progress.detail,
  );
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
    this.documents = false,
    this.work,
  });

  /// What the Studio holds about the thread's work items; null where there is
  /// no factory to hold any.
  final TalkWork? work;

  /// Whether this is the page of the thread's documents, for a window with no
  /// room for them beside the talk.
  final bool documents;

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
  ThreadPaper? _paper;
  ThreadPress? _press;
  ThreadProgressModel? _progress;
  TalkPermission? _permission;

  /// Moves on when the items a sheet may be showing are drawn again.
  final _drawn = ValueNotifier<int>(0);

  /// Whether every ask of the thread's items is drawn, not only the first.
  bool _allAsks = false;

  /// Moves on when the keyboard is asked into the message box.
  final _typing = ValueNotifier<int>(0);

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
    _permission?.decline();
    _typing.dispose();
    _drawn.dispose();
    super.dispose();
  }

  @override
  void didUpdateWidget(TalkPage old) {
    super.didUpdateWidget(old);
    // After the frame: an open sheet is not rebuilt while this one is.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _drawn.value++;
    });
  }

  void _changed() {
    if (mounted) setState(_follow);
  }

  void _release() {
    _store
      ?..removeListener(_storeChanged)
      ..stop()
      ..dispose();
    _composer?.dispose();
    _options?.dispose();
    _store = null;
    _composer = null;
    _options = null;
    _view = null;
  }

  /// A store's status changed: what the page draws in place of an empty
  /// transcript depends on it.
  void _storeChanged() {
    if (mounted) setState(() {});
  }

  /// Builds what reads the thread's session once it has one, and follows the
  /// turn it reports.
  void _follow() {
    final entry = _threads.entry(widget.host, widget.id);
    if (entry == null) return;
    final (host: host, thread: thread) = entry;
    _paper ??= widget.desk.paperFor(host, thread.id);
    _press ??= widget.desk.pressFor(host, thread.id);
    _permission ??= widget.desk.permissionFor(host, thread.id);
    // A closed thread draws no question, so a waiting send would never be
    // answered.
    if (thread.state == ThreadState.threadClosed) _permission?.decline();
    final progress = _progress ??= widget.desk.progressFor(host, thread.id);
    progress.follow(thread);
    final session = thread.sessionID ?? '';
    final running = thread.state == ThreadState.threadWorking;
    if (session.isNotEmpty && session != _session) {
      _release();
      _session = session;
      _running = running;
      final view = widget.desk.viewFor(host, thread.id, session);
      _view = view;
      final first = widget.desk.takeFirst(host, thread.id);
      if (first != null) {
        if (first.typed.isNotEmpty) view.draft = first.typed;
        view.addOutgoing(first.message);
      }
      _composer = widget.desk.composerFor(host, thread, view);
      final store =
          widget.storeFor?.call(session) ??
          widget.desk.storeFor(host, thread.id, session);
      _store = store;
      store.addListener(_storeChanged);
      store.start();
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
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: Listenable.merge([
      widget.desk.store,
      ?_paper,
      ?_press,
      ?_progress,
      ?_permission,
    ]),
    builder: (context, _) => LayoutBuilder(
      builder: (context, box) => _page(
        context,
        // Room for the documents and a talk no narrower than they are.
        width: box.maxWidth,
        beside: box.maxWidth >= Layout.documentsMin * 2,
      ),
    ),
  );

  Widget _page(
    BuildContext context, {
    required double width,
    required bool beside,
  }) {
    final entry = _threads.entry(widget.host, widget.id);
    final compact = MediaQuery.sizeOf(context).width < Layout.narrow;
    final paper = _paper;
    // The thread counts its documents, so a list that cannot be read still
    // has its place, which says so.
    final written =
        entry != null &&
        paper != null &&
        (paper.hasDocuments || (entry.thread.documents ?? 0) > 0);
    final ownPage = widget.documents && !beside && paper != null;
    final docked = beside && written && !paper.closed;
    final choices = entry == null
        ? const <MenuChoice>[]
        : talkChoices(
            context,
            _threads,
            entry,
            onDeleted: () => widget.onOpen(const Place.talk()),
          );
    final items = entry?.thread.items ?? const <ThreadItem>[];
    final actions = [
      if (beside && items.isNotEmpty)
        Btn(
          talkItemCount(items),
          icon: Glyphs.list_bullet,
          onTap: () => _showItems(entry!.host),
        ),
      if (beside && written && paper.closed)
        Btn(
          paper.summary,
          icon: Glyphs.doc_text,
          onTap: () => paper.closed = false,
        ),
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
    final panel = entry == null || paper == null || !(docked || ownPage)
        ? null
        : TalkDocuments(
            key: ValueKey('documents/${entry.host}/${entry.thread.id}'),
            paper: paper,
            now: () => widget.now ?? widget.desk.store.now,
            docked: docked,
            onClose: docked ? () => paper.closed = true : null,
            stale: !_live(entry.host),
            state: widget.state,
          );
    final page = Column(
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
        if (ownPage && panel != null) ...[
          Expanded(child: panel),
          if (paper.unsent.isNotEmpty)
            Padding(
              padding: const EdgeInsets.all(Space.s12),
              child: Btn.primary(
                'Send ${paper.unsent.length == 1 ? '1 comment' : '${paper.unsent.length} comments'}…',
                expand: true,
                onTap: _toMessage,
              ),
            ),
        ] else ...[
          if (written && !beside)
            Padding(
              padding: const EdgeInsets.fromLTRB(
                Space.s12,
                Space.s8,
                Space.s12,
                0,
              ),
              child: _opener(
                context,
                Glyphs.doc_text,
                paper.summary,
                _openDocuments,
              ),
            ),
          if (items.isNotEmpty && !beside)
            Padding(
              padding: const EdgeInsets.fromLTRB(
                Space.s12,
                Space.s8,
                Space.s12,
                0,
              ),
              child: _opener(
                context,
                Glyphs.list_bullet,
                talkItemsWords(widget.work, entry!.host, items),
                () => _showItems(entry.host),
              ),
            ),
          Expanded(child: _body(context, entry, beside)),
        ],
      ],
    );
    if (!docked || panel == null) return page;
    // The documents take what a talk as wide as they are can spare.
    final side = (width * 0.42).clamp(Layout.documentsMin, Layout.documents);
    return Row(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Expanded(child: page),
        SizedBox(width: side, child: panel),
      ],
    );
  }

  /// A row at the top of a narrow thread: to its documents, or to its items.
  Widget _opener(
    BuildContext context,
    IconData icon,
    String words,
    VoidCallback open,
  ) {
    final e = Ember.of(context);
    return Box.flush(
      onTap: open,
      child: Padding(
        padding: const EdgeInsets.all(Space.s12),
        child: Row(
          children: [
            Icon(icon, size: Sizes.iconRow, color: e.muted),
            const SizedBox(width: Space.s8),
            Expanded(child: CutText(words, maxLines: 1, style: e.bodyStrong)),
            Icon(Glyphs.chevron_right, size: Sizes.iconInline, color: e.faint),
          ],
        ),
      ),
    );
  }

  /// The thread's work items, over the talk, each a link to its page.
  Future<void> _showItems(String host) => Sheet.showLive<void>(
    context,
    listenable: Listenable.merge([_threads, _drawn]),
    build: (sheet) {
      final thread = _threads.entry(host, widget.id)?.thread;
      final items = thread?.items ?? const <ThreadItem>[];
      return Sheet(
        title: 'Work items',
        child: items.isEmpty
            ? const StateMessage.empty(
                message: 'This thread has no work items.',
              )
            : TalkItemList(
                host: host,
                items: items,
                work: widget.work,
                onOpen: (id) {
                  Navigator.of(sheet, rootNavigator: true).pop();
                  _openItem(host, id);
                },
              ),
      );
    },
  );

  void _openItem(String host, String id) =>
      widget.onOpen(itemLink(context, host, id));

  void _openDocuments() => widget.onOpen(
    Place.talk(host: widget.host, id: widget.id, documents: true),
  );

  /// From the documents' page to the message box, where the comments wait.
  void _toMessage() {
    _view?.rememberFocus(ThreadFocus.composer);
    widget.onOpen(Place.talk(host: widget.host, id: widget.id));
  }

  bool _live(String host) =>
      widget.desk.store.hosts.any((each) => each.name == host && each.live);

  /// Whether [host] answers now, as the status line reads it: a host still
  /// being found or not listed yet counts as answering.
  bool _answers(String host) => widget.desk.store.hostAnswers(host);

  /// A line under the loading shapes while the thread works and has no
  /// transcript yet: the agent is starting.
  Widget? _startingLine(String? host, Thread thread) => _firstStatus(
    connected: host != null && _answers(host),
    external: (thread.runner ?? '').isNotEmpty,
    running: true,
  );

  String _projectNameOf(String host, String id) {
    for (final project in widget.desk.store.projects(host: host)) {
      if (SessionAccessModel.factoryId(project) == id) {
        return projectName(project.root);
      }
    }
    return 'another project';
  }

  /// What a turn's work line says when the turn saved documents (T24), and
  /// where it goes.
  ({String words, VoidCallback open})? _saved(
    List<String> nodeIds,
    int? duration,
    bool beside,
  ) {
    final paper = _paper;
    final store = _store;
    if (paper == null || store == null || !paper.hasDocuments) return null;
    final saves = savedDocuments([for (final id in nodeIds) ?store.node(id)]);
    final words = paper.savedWords(saves);
    if (words == null) return null;
    final (:document, :version) = paper.savedFirst(saves)!;
    return (
      words: duration == null ? words : '$words · ${spanWords(duration)}',
      open: () {
        paper
          ..closed = false
          ..select(document, since: version > 1 ? version - 1 : version);
        if (!beside) _openDocuments();
      },
    );
  }

  static String _capital(String words) =>
      words.isEmpty ? words : words[0].toUpperCase() + words.substring(1);

  /// One block of progress lines, folded where it is long.
  Widget _lines(
    ThreadViewState view,
    String turn,
    List<ProgressEntry> lines,
    bool named,
  ) {
    final key = 'updates:$turn';
    return ListenableBuilder(
      listenable: view,
      builder: (context, _) {
        final open = view.openChoice(key) ?? false;
        final now = widget.now ?? widget.desk.store.now;
        return ProgressLines(
          open: open,
          onToggle: () {
            // Opening is reading: nothing moves under the person.
            view.following = false;
            view.setOpen(key, !open);
          },
          lines: [
            for (final line in lines)
              ProgressLine(
                time: MarshalWatchModel.clock(line.at, now),
                name: named ? line.title : null,
                text: line.text,
              ),
          ],
        );
      },
    );
  }

  /// The lines that follow each turn, placed by their time.
  Widget? Function(BuildContext, String) _updates(
    StackStore store,
    ThreadViewState view,
    List<ProgressEntry> lines,
    bool named,
  ) {
    Map<String, List<ProgressEntry>>? placed;
    var at = -1;
    return (context, turn) {
      if (at != store.rev) {
        at = store.rev;
        placed = progressByTurn(store, lines);
      }
      final here = placed![turn];
      return here == null ? null : _lines(view, turn, here, named);
    };
  }

  /// What follows the last turn: lines no turn took, the plans' card and the
  /// asks of the thread's items.
  Widget? _tail(
    StackStore store,
    ThreadViewState view,
    List<ProgressEntry> lines, {
    required bool named,
    required Widget? card,
    required List<NowEntry> waiting,
  }) {
    final unplaced = progressByTurn(store, lines)[''];
    if (unplaced == null && waiting.isEmpty) return card;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (unplaced != null) _lines(view, '', unplaced, named),
        ?card,
        if (waiting.isNotEmpty)
          TalkItemAsks(
            work: widget.work!,
            entries: waiting,
            all: _allAsks,
            onShowAll: () => setState(() => _allAsks = true),
            onOpen: _openItem,
          ),
      ],
    );
  }

  Widget _body(BuildContext context, TalkEntry? entry, bool beside) {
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
      // A thread just made may not be listed yet.
      final first = widget.desk.firstOf(widget.host, widget.id);
      if (first != null) {
        return _FirstMessage(
          first,
          connected: widget.host != null && _answers(widget.host!),
          external: false,
          agentName: 'Marshal',
        );
      }
      final failure = _threads.failures[widget.host];
      return Padding(
        padding: const EdgeInsets.all(Space.s24),
        child: _threads.loading
            ? const StateMessage.loading(shape: LoadingShape.conversation)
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
    final first = widget.desk.firstOf(host, thread.id);
    final closed = thread.state == ThreadState.threadClosed;
    final composer = _composer;
    final store = _store;
    final view = _view;
    // The plans are answered on their card, so their ask is not pinned too.
    final asks = [
      for (final ask in widget.asks)
        if (ask.kind != inbox.AskKind.plans &&
            ask.thread?.host == host &&
            ask.thread?.id == thread.sessionID)
          ask,
    ];
    final paper = _paper;
    final press = _press;
    final ready = thread.ready;
    final card = ready == null || press == null || closed
        ? null
        : TalkPlans(
            key: ValueKey('plans/$host/${thread.id}'),
            press: press,
            card: ready,
            projectName: (id) => _projectNameOf(host, id),
            live: _live(host) && widget.state != StateKind.stale,
            onKeepTalking: () => _typing.value++,
          );

    final items = thread.items ?? const <ThreadItem>[];
    final work = widget.work;
    final waiting = closed || work == null || items.isEmpty
        ? const <NowEntry>[]
        : work.waiting(host, items);
    if (waiting.isNotEmpty) work!.configure(context);
    final progress = _progress;
    final lines = progress?.lines ?? const <ProgressEntry>[];

    final status = store?.status;
    // A transcript that could not be read says why wherever it is drawn: in
    // place of an empty page, or above the composer when what is held stays
    // (P7 decisions 6–7).
    final storeReason = switch (status) {
      StackStatus.error => store!.failure ?? 'This thread could not be opened.',
      StackStatus.gone => 'This agent was closed while idle.',
      _ => null,
    };
    final unsupported = status == StackStatus.unsupported;
    final held = store != null && store.roots.isNotEmpty;
    final note = [
      if (thread.done ?? false) 'Every work item has merged or closed.',
      if (thread.restartedAt != null)
        'This thread was started again, and its earlier turns are gone.',
      if (thread.state == ThreadState.threadFailed &&
          thread.line != storeReason &&
          thread.unsent == null)
        thread.line,
    ];
    // A message on its way says more than that the thread is being read.
    final opening =
        store != null &&
        store.status == StackStatus.loading &&
        !held &&
        (view?.outgoing.isEmpty ?? true) &&
        store.waiting.isEmpty;
    // What stands in place of the rows when the transcript has none to draw:
    // the reason a failed open gives, or the first read still running. The
    // thread's card and asks are still drawn under it, so a plans approval
    // or a pending ask does not vanish with the transcript.
    final empty = store == null
        ? null
        : !held && storeReason != null
        ? StateMessage.error(
            message: storeReason,
            retry: StateAction(
              status == StackStatus.gone ? 'Reopen' : 'Try again',
              onTap: () => unawaited(store.reopen()),
            ),
          )
        : !held && unsupported
        ? const StateMessage.unreadable(
            what: 'This transcript',
            reason: 'This agent has no transcript to read.',
          )
        : opening
        ? const StateMessage.loading(shape: LoadingShape.conversation)
        : null;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Expanded(
          child: (store == null || view == null) && first != null
              ? _FirstMessage(
                  first,
                  connected: _answers(host),
                  external: (thread.runner ?? '').isNotEmpty,
                  agentName: (thread.runner ?? '').isEmpty
                      ? 'Marshal'
                      : thread.runner!,
                  running: thread.state == ThreadState.threadWorking,
                )
              : store == null || view == null
              ? Padding(
                  padding: const EdgeInsets.all(Space.s24),
                  child: thread.state == ThreadState.threadWorking
                      ? Column(
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            const StateMessage.loading(
                              shape: LoadingShape.conversation,
                            ),
                            ?_startingLine(host, thread),
                          ],
                        )
                      : card ??
                            StateMessage.empty(
                              message: thread.unsent != null
                                  ? 'Nothing has run yet.'
                                  : thread.line,
                            ),
                )
              : Transcript(
                  kind: TranscriptKind.chat,
                  turnFooter: lines.isEmpty
                      ? null
                      : _updates(store, view, lines, items.length > 1),
                  tail: _tail(
                    store,
                    view,
                    lines,
                    named: items.length > 1,
                    card: card,
                    waiting: waiting,
                  ),
                  empty: empty,
                  // A reason drawn in place of the rows leads the list, so
                  // nothing rests it out of view at the end of a tall tail.
                  restAtTail:
                      empty == null && (card != null || waiting.isNotEmpty),
                  workHeading: (ids, duration) => _saved(ids, duration, beside),
                  store: store,
                  view: view,
                  unsentText: thread.unsent?.text,
                  asks: asks,
                  asksFlush: true,
                  asksNameHost: widget.desk.store.hosts.length > 1,
                  onAnswer: widget.onAnswer,
                  onRunAgain:
                      composer == null ||
                          thread.state == ThreadState.threadWorking ||
                          closed ||
                          asks.isNotEmpty ||
                          _permission?.asking != null
                      ? null
                      : (text) => unawaited(composer.send(text)),
                  now: widget.now,
                  running: thread.state == ThreadState.threadWorking,
                  home: (host: host, project: null),
                  progress: TranscriptProgress(
                    connected: _answers(host),
                    external: (thread.runner ?? '').isNotEmpty,
                    agentName: (thread.runner ?? '').isEmpty
                        ? 'Marshal'
                        : thread.runner!,
                  ),
                ),
        ),
        // A message not sent keeps to the transcript's column.
        if (!closed && thread.unsent != null)
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: Layout.pageSide),
            child: Align(
              heightFactor: 1,
              child: ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: Layout.reading),
                child: TalkUnsent(
                  reason: thread.line,
                  unsent: thread.unsent!,
                  onResend: () => widget.desk.resend(host, thread.id),
                ),
              ),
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
                  if (held)
                    ReconnectingLine(
                      store: store,
                      lastActive: DateTime.tryParse(thread.activeAt),
                      now: widget.now ?? widget.desk.store.now,
                    ),
                  if (progress?.loading ?? false) ...[
                    Text(
                      'Reading the updates on its work items…',
                      style: e.small.tint(e.muted),
                    ),
                    const SizedBox(height: Space.s8),
                  ],
                  if (progress?.failure != null) ...[
                    Row(
                      children: [
                        Expanded(
                          child: Text(
                            'The updates on its work items could not be '
                            'read.',
                            style: e.small.tint(e.muted),
                          ),
                        ),
                        const SizedBox(width: Space.s8),
                        Btn(
                          'Try again',
                          onTap: () => unawaited(progress!.retry()),
                        ),
                      ],
                    ),
                    const SizedBox(height: Space.s8),
                  ],
                  if (closed)
                    Text(
                      'This thread is closed. It can be read.',
                      style: e.small.tint(e.muted),
                    )
                  else ...[
                    // Drawn even before a session exists: Send again on a failed
                    // start can ask for a project's permission with no composer yet.
                    if (_permission?.asking case final ask?) ...[
                      AgentPermissionBox(
                        projects: ask.projects,
                        agent: ask.agent,
                        action: 'Allow and send',
                        busy: _permission!.allowing,
                        onAllow: () => unawaited(_permission!.allow()),
                        onDecline: _permission!.decline,
                      ),
                      const SizedBox(height: Space.s8),
                    ],
                    if (composer != null && view != null)
                      ThreadComposer(
                        model: composer,
                        view: view,
                        connection: _store,
                        hint: 'Message Marshal',
                        talk: true,
                        agentOptions: _options,
                        focusRequests: _typing,
                        onSend: _press?.clearNote,
                        quotes: [
                          for (final c in paper?.unsent ?? const [])
                            ComposerQuote(
                              on: _capital(paper!.nameOf(c.document)),
                              quote: plainWords(c.quote),
                              text: c.text,
                              onRemove: () => paper.resolve(c.id),
                            ),
                        ],
                        quoted: paper == null
                            ? null
                            : () {
                                final quoted = paper.quoted;
                                return (
                                  text: quoted.text,
                                  sent: () => paper.markSent(quoted.ids),
                                );
                              },
                      ),
                  ],
                ],
              ),
            ),
          ),
        ),
      ],
    );
  }
}
