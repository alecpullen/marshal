import 'dart:async';

import '../../model/age.dart';
import '../../model/inbox_model.dart' as inbox;
import '../../model/place.dart';
import '../../model/talk_answer.dart';
import '../../model/talk_desk.dart';
import '../../model/threads_model.dart';
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../automations/confirm_action.dart';
import '../inbox/answerable_ask.dart' show AnswerAsk;
import '../kit/kit.dart';
import 'talk_answer_view.dart';
import 'watch_card.dart';

/// The dot a thread is listed with (marshal-threads T12). An idle thread says
/// where its work items stand.
Status talkStatus(Thread thread) => switch (thread.state) {
  ThreadState.threadAsking || ThreadState.threadPlansReady => Status.needsYou,
  ThreadState.threadWorking => Status.running,
  ThreadState.threadFailed => Status.failed,
  ThreadState.threadIdle => _itemsStatus(thread),
  ThreadState.threadClosed || ThreadState.unknown => Status.idle,
};

/// How many open threads wait for the person, over every host.
int talksWaiting(ThreadsModel threads) => threads.entries
    .where((entry) => talkStatus(entry.thread) == Status.needsYou)
    .length;

Status _itemsStatus(Thread thread) {
  final items = thread.items ?? const [];
  if (items.isEmpty) return Status.idle;
  if (thread.done ?? false) return Status.ready;
  final states = [
    for (final item in items)
      if ((item.outcome ?? '').isEmpty) item.state,
  ];
  // What waits on a person, as the daemon's own line counts it.
  const yours = {'draft', 'needs_input', 'ready'};
  if (states.any(yours.contains)) return Status.needsYou;
  if (states.any((state) => state != 'stopped')) return Status.running;
  return Status.idle;
}

/// What a thread's menu offers: rename, close while it is open, and delete.
List<MenuChoice> talkChoices(
  BuildContext context,
  ThreadsModel threads,
  TalkEntry entry, {
  VoidCallback? onDeleted,
}) {
  final (host: host, thread: thread) = entry;
  Future<void> act(Future<void> Function() call) async {
    try {
      await call();
    } catch (error) {
      if (!context.mounted) return;
      await Sheet.show<void>(
        context,
        Sheet(
          title: 'Not done',
          child: Text(talkFailureWords(error), style: Ember.of(context).body),
        ),
      );
    }
  }

  return [
    MenuChoice(
      'Rename',
      'Change its title',
      onSelect: () => unawaited(
        showRenameThread(context, thread.title, (title) async {
          await act(() => threads.rename(host, thread.id, title));
        }),
      ),
    ),
    if (thread.state != ThreadState.threadClosed)
      MenuChoice(
        'Close thread',
        'Stops it for good. It stays readable',
        onSelect: () => unawaited(
          _confirm(
            context,
            question: 'Close ${thread.title}?',
            loss: 'Its agent stops, and no more can be sent to it.',
            label: 'Close thread',
            run: () => act(() => threads.close(host, thread.id)),
          ),
        ),
      ),
    MenuChoice(
      'Delete',
      'Removes it and its messages',
      onSelect: () => unawaited(
        _confirm(
          context,
          question: 'Delete ${thread.title}?',
          loss: 'The thread and its messages are removed for everyone.',
          label: 'Delete',
          run: () => act(() async {
            await threads.delete(host, thread.id);
            onDeleted?.call();
          }),
        ),
      ),
    ),
  ];
}

Future<void> _confirm(
  BuildContext context, {
  required String question,
  required String loss,
  required String label,
  required Future<void> Function() run,
}) async {
  final sure = await Sheet.show<bool>(
    context,
    Sheet(
      title: label,
      child: Builder(
        builder: (context) => ConfirmAction(
          question: question,
          loss: loss,
          confirmLabel: label,
          onConfirm: () => Navigator.of(context).pop(true),
          onCancel: () => Navigator.of(context).pop(false),
        ),
      ),
    ),
  );
  if (sure == true) await run();
}

/// Asks for a thread's new title.
Future<void> showRenameThread(
  BuildContext context,
  String title,
  Future<void> Function(String title) rename,
) async {
  final next = await Sheet.show<String>(
    context,
    Sheet(
      title: 'Rename thread',
      child: _Rename(title: title),
    ),
  );
  if (next == null || next.trim().isEmpty || next.trim() == title) return;
  await rename(next.trim());
}

class _Rename extends StatefulWidget {
  const _Rename({required this.title});

  final String title;

  @override
  State<_Rename> createState() => _RenameState();
}

class _RenameState extends State<_Rename> {
  late final _title = TextEditingController(text: widget.title);

  @override
  void dispose() {
    _title.dispose();
    super.dispose();
  }

  void _done() => Navigator.of(context).pop(_title.text);

  @override
  Widget build(BuildContext context) => Column(
    crossAxisAlignment: CrossAxisAlignment.start,
    mainAxisSize: MainAxisSize.min,
    children: [
      Field(
        label: 'Title',
        controller: _title,
        autofocus: true,
        onSubmitted: (_) => _done(),
      ),
      const SizedBox(height: Space.s12),
      Btn.primary('Rename', onTap: _done),
    ],
  );
}

/// The Marshal page's list: Factory watch pinned, the threads newest first,
/// and *Earlier* (marshal-threads T11).
class TalkList extends StatefulWidget {
  const TalkList({
    super.key,
    required this.desk,
    required this.place,
    required this.now,
    required this.onOpen,
    required this.watchHost,
    this.watchedItems,
    this.state,
    this.onWarm,
    this.asks = const <inbox.Ask>[],
    this.onAnswer,
    this.initialOpen,
  });

  /// The asks waiting anywhere; a thread's own are what its row can answer.
  final List<inbox.Ask> asks;

  /// Answers one ask, as the thread's page does.
  final AnswerAsk? onAnswer;

  /// The row a fixture opens on, by `host/threadId`.
  final String? initialOpen;

  /// Reads a conversation's transcript ahead of its page (spec F5). Null reads
  /// none.
  final Future<void> Function(String host, String sessionId)? onWarm;

  final TalkDesk desk;

  /// The place open beside the list, which says which row is selected.
  final Place place;
  final DateTime now;
  final void Function(Place place) onOpen;

  /// The host whose Factory watch is pinned.
  final String watchHost;

  /// How many work items it watches, when they have been read.
  final int? watchedItems;

  /// The data state a fixture draws this screen in (§7).
  final StateKind? state;

  @override
  State<TalkList> createState() => _TalkListState();
}

class _TalkListState extends State<TalkList> {
  bool _earlier = false;

  /// The key of the one row that is open, or null.
  String? _open;

  /// What was typed as an answer to each thread's question, kept while the
  /// list lives.
  final _answerDrafts = <String, TextEditingController>{};

  /// What moves as threads come and go.
  late final _changes = RowChanges(onSettled: () => setState(() {}));

  @override
  void initState() {
    super.initState();
    _open = widget.initialOpen;
  }

  @override
  void dispose() {
    for (final controller in _answerDrafts.values) {
      controller.dispose();
    }
    super.dispose();
  }

  TextEditingController _draftFor(String key) =>
      _answerDrafts.putIfAbsent(key, TextEditingController.new);

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: Listenable.merge([widget.desk, widget.desk.threads]),
    builder: (context, _) => _list(context),
  );

  Widget _list(BuildContext context) {
    final desk = widget.desk;
    final threads = desk.threads;
    final place = widget.place;
    final entries = threads.entries;
    final several = desk.store.hosts.length > 1;
    final blank = place.talk == '';
    final recent = [
      for (final each in entries)
        if (!talkIsEarlier(each.thread, widget.now)) each,
    ];
    final old = [
      for (final each in entries)
        if (talkIsEarlier(each.thread, widget.now)) each,
    ];
    final tasks = desk.earlier(widget.watchHost);
    final watching =
        place.kind == PlaceKind.marshal &&
        place.talk == null &&
        place.id == null &&
        !place.threadList;

    final answers = <String, TalkAnswer?>{
      for (final entry in entries)
        '${entry.host}/${entry.thread.id}': talkAnswerOf(entry, widget.asks),
    };
    // A row whose need is gone closes by itself, and its arrow leaves.
    if (_open != null && answers[_open] == null) _open = null;

    MotionRow row(TalkEntry entry) {
      final thread = entry.thread;
      final at = DateTime.tryParse(thread.activeAt);
      final id = '${entry.host}/${thread.id}';
      final answer = answers[id];
      final open = answer != null && _open == id;
      return MotionRow(
        id,
        TalkRow(
          key: ValueKey(id),
          title: thread.title,
          line: several ? '${entry.host} · ${thread.line}' : thread.line,
          status: talkStatus(thread),
          age: at == null ? null : relativeAge(at, widget.now),
          ageTip: at == null ? null : exactTimeLabel(at),
          selected: place.talk == thread.id,
          asks: thread.state == ThreadState.threadAsking,
          open: answer == null ? null : open,
          onToggle: answer == null
              ? null
              : () => setState(() => _open = _open == id ? null : id),
          detail: !open
              ? null
              : TalkAnswerView(
                  key: ValueKey('answer/$id'),
                  answer: answer,
                  controller: _draftFor(id),
                  onAnswer: widget.onAnswer,
                  onResend: () => widget.desk.resend(entry.host, thread.id),
                  onOpen: () => widget.onOpen(
                    Place.talk(host: entry.host, id: thread.id),
                  ),
                ),
          onIntent:
              widget.onWarm == null ||
                  thread.sessionID == null ||
                  thread.sessionID!.isEmpty
              ? null
              : () => widget.onWarm!(entry.host, thread.sessionID!),
          onTap: () =>
              widget.onOpen(Place.talk(host: entry.host, id: thread.id)),
          choices: talkChoices(
            context,
            threads,
            entry,
            onDeleted: () {
              if (place.talk == thread.id) widget.onOpen(const Place.talk());
            },
          ),
        ),
      );
    }

    final state = widget.state;
    final down = [
      for (final host in desk.store.hosts)
        if (!host.live) host,
    ];
    final signedOut =
        state == StateKind.unauthorized ||
        (down.isNotEmpty &&
            down.length == desk.store.hosts.length &&
            down.every((host) => host.refused));
    final silent = [
      for (final host in down)
        if (host.reach.name == 'unreachable' &&
            !entries.any((each) => each.host == host.name))
          host.name,
    ];
    if (signedOut) {
      return ListView(
        padding: const EdgeInsets.all(Space.s12),
        children: const [StateMessage.unauthorized()],
      );
    }
    if (state == StateKind.unavailable) {
      return ListView(
        padding: const EdgeInsets.all(Space.s12),
        children: [StateMessage.unavailable(host: widget.watchHost)],
      );
    }

    return ListView(
      padding: const EdgeInsets.all(Space.s8),
      children: [
        WatchCard(
          key: ValueKey('watch/${widget.watchHost}'),
          desk: desk,
          host: widget.watchHost,
          now: widget.now,
          watchedItems: widget.watchedItems,
          selected: watching,
          onOpen: widget.onOpen,
        ),
        const SizedBox(height: Space.s16),
        const Padding(
          padding: EdgeInsets.symmetric(horizontal: Space.s12),
          child: Label('Threads'),
        ),
        const SizedBox(height: Space.s4),
        if (blank || desk.draft.draft.trim().isNotEmpty)
          TalkRow(
            title: 'New thread',
            line: 'Not started',
            selected: blank,
            onTap: () => widget.onOpen(const Place.talk()),
          ),
        if (state == StateKind.stale)
          const Padding(
            padding: EdgeInsets.all(Space.s12),
            child: StateMessage.stale(age: '4m'),
          ),
        // The window's own notice says a host is stale; this one names a
        // host whose threads are not here at all.
        for (final host in silent)
          Padding(
            padding: const EdgeInsets.all(Space.s12),
            child: StateMessage.unavailable(host: host),
          ),
        for (final MapEntry(key: host, value: why) in threads.failures.entries)
          if (!silent.contains(host))
            Padding(
              padding: const EdgeInsets.all(Space.s12),
              child: StateMessage.error(
                message: several ? '$host: $why' : why,
                retry: StateAction(
                  'Try again',
                  onTap: () => unawaited(threads.refresh(host)),
                ),
              ),
            ),
        if (threads.loading || state == StateKind.loading)
          const Padding(
            padding: EdgeInsets.all(Space.s12),
            child: StateMessage.loading(shape: LoadingShape.rows),
          )
        else if (entries.isEmpty &&
            threads.failures.isEmpty &&
            silent.isEmpty &&
            (!blank || state == StateKind.empty))
          Padding(
            padding: const EdgeInsets.all(Space.s12),
            child: StateMessage.empty(
              message: 'No threads yet.',
              action: StateAction(
                'New thread',
                onTap: () => widget.onOpen(const Place.talk()),
              ),
            ),
          ),
        ..._changes.draw(
          context,
          [
            for (final each in recent) row(each),
            if (old.isNotEmpty || tasks.isNotEmpty)
              MotionGroup(
                'earlier',
                open: _earlier,
                heading: Padding(
                  padding: const EdgeInsets.only(top: Space.s12),
                  child: Align(
                    alignment: Alignment.centerLeft,
                    child: Btn(
                      'Earlier',
                      icon: _earlier
                          ? Glyphs.chevron_down
                          : Glyphs.chevron_right,
                      onTap: () => setState(() => _earlier = !_earlier),
                    ),
                  ),
                ),
                items: [
                  for (final each in old) row(each),
                  for (final task in tasks)
                    () {
                      final at = DateTime.tryParse(task.updatedAt);
                      return MotionRow(
                        'task/${task.id}',
                        TalkRow(
                          title: (task.title ?? '').trim().isEmpty
                              ? 'Earlier talk'
                              : task.title!.trim(),
                          line: 'Read only',
                          age: at == null ? null : relativeAge(at, widget.now),
                          ageTip: at == null ? null : exactTimeLabel(at),
                          selected: place.id == task.id,
                          onTap: () => widget.onOpen(
                            Place.marshal(host: widget.watchHost, id: task.id),
                          ),
                        ),
                      );
                    }(),
                ],
              ),
          ],
          // A host that stops or starts answering replaces the list.
          scope: (
            widget.watchHost,
            [for (final host in down) host.name].join(','),
            state,
          ),
          still: state == StateKind.stale || threads.loading,
          lazy: true,
        ),
      ],
    );
  }
}
