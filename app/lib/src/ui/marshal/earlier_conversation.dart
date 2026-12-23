import '../../model/marshal_model.dart';
import '../../model/place.dart';
import '../../model/stack_store.dart';
import '../../model/thread_view_state.dart';
import '../kit/kit.dart';
import '../thread/transcript.dart';

/// A conversation from before this host had one Marshal, read only
/// (marshal-always-on D24).
///
/// Most of them never had an agent, so there is often nothing to read; the page
/// says that and offers the conversation that does.
class EarlierConversation extends StatelessWidget {
  const EarlierConversation({
    super.key,
    required this.model,
    required this.now,
    required this.onBack,
    this.reading = false,
    this.store,
    this.view,
    this.onOpen,
    this.host = '',
  });

  /// The daemon the conversation is on: its answers' references are read
  /// there, across its projects as Marshal's own are.
  final String host;

  final MarshalModel model;
  final DateTime now;

  /// Returns to Marshal's own conversation.
  final VoidCallback onBack;

  /// Whether the conversation itself is still being read.
  final bool reading;
  final StackStore? store;
  final ThreadViewState? view;
  final void Function(Place place)? onOpen;

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: Listenable.merge([model, ?store]),
    builder: (context, _) => _page(context),
  );

  Widget _page(BuildContext context) {
    final task = model.task;
    final actions = [
      Btn('Back to Marshal', onTap: onBack),
      // Work it handed out may still be running, and this is the only place
      // that can end it.
      if (model.stopping || (model.handoff != null && model.canStop))
        Tip(
          message:
              'Stops what this conversation started. Threads it only linked '
              'keep running.',
          child: Btn(
            model.stopping ? 'Stopping…' : 'Stop its work',
            onTap: model.stopping ? null : model.stopTask,
          ),
        ),
    ];
    final title = task?.name ?? 'Earlier conversation';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        TopBarScope.maybeOf(context)?.bar(
              title: title,
              parentLabel: 'Marshal',
              onParent: onBack,
              subtitle: 'Read only',
              actions: actions,
            ) ??
            TopBar(
              title: title,
              subtitle: 'Read only',
              actions: actions,
              compact: MediaQuery.sizeOf(context).width < Layout.narrow,
            ),
        Expanded(
          child: Center(
            child: ConstrainedBox(
              constraints: const BoxConstraints(
                maxWidth: Layout.reading + Layout.pageSide * 2,
              ),
              child: _body(context),
            ),
          ),
        ),
      ],
    );
  }

  Widget _body(BuildContext context) {
    final store = this.store;
    final view = this.view;
    if (store != null && view != null && store.roots.isNotEmpty) {
      return Transcript(
        store: store,
        view: view,
        now: now,
        running: false,
        home: (host: host, project: null),
      );
    }
    final handoff = model.handoff;
    final waiting = reading || store?.status == StackStatus.loading;
    return SingleChildScrollView(
      padding: const EdgeInsets.symmetric(
        horizontal: Layout.pageSide,
        vertical: Space.s16,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // The work it handed out is a record of its own, and outlives the
          // conversation that never happened.
          if (handoff != null)
            HandoffBand(handoff: handoff, now: now, onOpenAssignment: onOpen),
          if (model.stopFailure case final failure?)
            Text(
              failure,
              style: Ember.of(context).small.tint(Ember.of(context).err),
            ),
          if (waiting)
            const StateMessage.loading()
          else if (model.task == null)
            _unread(context)
          else
            StateMessage.empty(
              message:
                  'This conversation never had an agent. Ask Marshal here '
                  'instead.',
              action: StateAction('Ask Marshal', onTap: onBack),
            ),
        ],
      ),
    );
  }

  Widget _unread(BuildContext context) => switch (model.status) {
    MarshalStatus.unauthorized => StateMessage.unauthorized(host: model.host),
    MarshalStatus.unavailable => StateMessage.unavailable(
      host: model.host,
      action: StateAction('Try again', onTap: model.refresh),
    ),
    MarshalStatus.error => StateMessage.error(
      message: model.failure ?? 'This conversation could not be read.',
      retry: StateAction('Try again', onTap: model.refresh),
    ),
    _ => StateMessage.empty(
      message: 'This host holds no such conversation.',
      action: StateAction('Ask Marshal', onTap: onBack),
    ),
  };
}
