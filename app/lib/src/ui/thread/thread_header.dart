import '../../model/nav_model.dart' show projectName;
import '../../model/thread_ref.dart' as model;
import '../../model/thread_view_state.dart';
import '../kit/kit.dart';

/// A thread's header (design-system.md §5, spec decision 10): project, kind,
/// branch, environment and host on one line; the status dot, the title and
/// the live headline on the next; Share and the overflow menu at the right.
/// A thread that needs you has no headline: the ask in the conversation is
/// where its question is read, and the dot's tooltip says what waits.
/// On the narrow layout the headline is not drawn either (§4: below
/// [Layout.narrow] there is no second column for it), and the title has the
/// whole line, so a long one is read rather than cut to half its words.
///
/// Share makes a read-only status link for the thread (F7 decision 7). It is
/// drawn disabled until a caller hands it one: a control that cannot work is
/// shown as unavailable, never as working (design-system §7).
class ThreadHeader extends StatelessWidget {
  const ThreadHeader({
    super.key,
    required this.thread,
    this.branch,
    this.environment,
    this.runningCount,
    this.onShowSubagents,
    this.onShare,
    this.onHooks,
    this.hooksReviewCount = 0,
    this.onStop,
    this.onHold,
    this.held = false,
    this.onCancelSubagent,
    this.onDelete,
    this.deleteWhy,
    this.onInspect,
    this.onHandToFactory,
    this.handToFactoryWhy,
    this.density = Density.reading,
    this.onDensityChanged,
  });

  /// The thread this header names.
  final model.ThreadRef thread;

  /// The branch the thread works on, when the fleet reports one.
  final String? branch;

  /// The environment it runs in, when the fleet reports one.
  final String? environment;

  /// How many children are running, shown with a path to the subagents
  /// list when the inspector dock is collapsed (D3). Null leaves the
  /// header without it.
  final int? runningCount;

  /// Opens the subagents list. Null leaves the count a fact.
  final VoidCallback? onShowSubagents;

  /// Shares a read-only status link for this thread. The icon is drawn faint
  /// when this is null, and its tooltip names the action either way.
  final VoidCallback? onShare;

  /// Opens the thread's Hooks pane. Null hides the action.
  final VoidCallback? onHooks;

  /// How many hook definitions are waiting for review: one grouped count, not
  /// a blocking prompt.
  final int hooksReviewCount;

  /// Stops the thread. Null hides the action.
  final VoidCallback? onStop;

  /// Holds the thread, keeping its work — or resumes it when [held]. Null
  /// hides the action.
  final VoidCallback? onHold;

  /// Whether the bridge is holding this thread now, which makes the item say
  /// Resume (agent control, decision 6).
  final bool held;

  /// Asks the live subagent this screen shows to stop (agent control, decision
  /// 2). Null hides the action: a parent's thread has no child to cancel, and a
  /// child that has stopped has nothing left to ask.
  final VoidCallback? onCancelSubagent;

  /// Deletes this conversation for good (agent control, decision 5). Null
  /// hides the action on a screen whose host has no way to delete one.
  final VoidCallback? onDelete;

  /// Why [onDelete] cannot be taken, in the words its tooltip shows: the
  /// bridge cancels a running turn rather than refusing, so the control says
  /// what to do first instead of doing it behind a person's back.
  final String? deleteWhy;

  /// Opens the inspector over the conversation. Null on a wide window, where
  /// the inspector is a column beside it (F4 decision 3).
  final VoidCallback? onInspect;

  /// Hands this planning thread's plan to the factory (external agents plan 5,
  /// task 7). Null on a host with no factory, which the control still says.
  final VoidCallback? onHandToFactory;

  /// Why the plan cannot be handed off yet, in the words the control's tooltip
  /// shows while it is faint: the agent is still writing, it waits on an
  /// answer, it has written no plan, or the host has no factory (§7).
  final String? handToFactoryWhy;

  /// The view in force: Reading or Everything. The
  /// control says its label and offers all three.
  final Density density;

  /// Switches the detail level. Null hides the control on a screen whose host
  /// offers no switch.
  final void Function(Density density)? onDensityChanged;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final branch = this.branch;
    final environment = this.environment;
    // The external agent a thread runs on is named after its kind word, and
    // Marshal's own adds nothing there (docs/external-agents/design.md).
    final agent = thread.agent?.trim();
    // One line, elided to the window, naming the project as the sidebar does
    // rather than by its root. The tooltip is the same line with the full
    // root, so a long path stays readable (§8, §11).
    final rest =
        '$_kindWord  ·  '
        '${[if (agent != null && agent.isNotEmpty) agent, ?branch, ?environment, thread.host].join('  ·  ')}';
    final identity = '${projectName(thread.project)}  ›  $rest';
    final identityTip = '${thread.project}  ›  $rest';
    // design-system.md §4: below `Layout.narrow` one line holds one thing, so
    // the dot and the title take it and the headline is not drawn.
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final title = Tip(
      message: thread.title,
      child: CutText(thread.title, style: e.title, maxLines: 1),
    );
    final headline = narrow ? null : thread.headline;
    // Under the shell the bar carries the title, the kind line and the
    // controls, with the shell's own chrome; the headline stands below it.
    final scope = TopBarScope.maybeOf(context);
    final actions = _actions(narrow: narrow, inBar: scope != null);
    if (scope != null) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          scope.bar(
            title: thread.title,
            subtitle: narrow ? rest : null,
            // In the wide bar each fact is its own, so the last ones give way
            // first and the agent, host and state are kept.
            extras: [
              Dot(_status(thread.status)),
              if (!narrow)
                for (final fact in [
                  if (thread.planning || agent == null || agent.isEmpty)
                    _kindWord,
                  if (agent != null && agent.isNotEmpty) agent,
                  thread.host,
                  ?branch,
                  ?environment,
                ])
                  Tip(
                    message: identityTip,
                    child: Text(fact, style: e.small.tint(e.muted)),
                  ),
            ],
            actions: actions,
          ),
          if (headline != null &&
              headline.isNotEmpty &&
              thread.status != model.ThreadStatus.needsYou)
            Padding(
              padding: const EdgeInsets.fromLTRB(
                Layout.pageSide,
                Space.s8,
                Layout.pageSide,
                Space.s8,
              ),
              child: CutText(
                headline,
                style: e.small.tint(e.muted),
                maxLines: 1,
              ),
            ),
        ],
      );
    }
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        Space.s12,
        Space.s12,
        Space.s12,
      ),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Tip(
                  message: identityTip,
                  child: CutText(
                    identity,
                    style: e.monoSmall.tint(e.muted),
                    maxLines: 1,
                  ),
                ),
                const SizedBox(height: Space.s6),
                Row(
                  children: [
                    Dot(_status(thread.status)),
                    const SizedBox(width: Space.s8),
                    // A whole line for the title on a phone, and a share of it
                    // beside a headline on a wide one.
                    if (narrow)
                      Expanded(child: title)
                    else
                      Flexible(child: title),
                    if (headline != null &&
                        headline.isNotEmpty &&
                        thread.status != model.ThreadStatus.needsYou) ...[
                      const SizedBox(width: Space.s12),
                      Expanded(
                        child: CutText(
                          headline,
                          style: e.small.tint(e.muted),
                          maxLines: 1,
                        ),
                      ),
                    ],
                  ],
                ),
              ],
            ),
          ),
          const SizedBox(width: Space.s8),
          ...actions,
        ],
      ),
    );
  }

  /// The thread's controls at the end of its header, or of its bar under the
  /// shell: the running count, the inspector, the detail level, Share and the
  /// overflow menu.
  List<Widget> _actions({required bool narrow, bool inBar = false}) => [
    if (runningCount != null && onShowSubagents != null) ...[
      Tip(
        message: 'Show the subagents',
        child: Btn('$runningCount running', onTap: onShowSubagents),
      ),
      const SizedBox(width: Space.s6),
    ],
    if (onInspect != null)
      IconBtn(Glyphs.sidebar_right, tooltip: 'Inspector', onTap: onInspect),
    // Under the shell's bar on a phone the detail level is an item of the
    // menu: beside the Inspector and Share the bar's second row would wrap to
    // two rows, and with the doubled type it pushes the thread's own strip and
    // composer out of the window (legibility spec D8).
    if (onDensityChanged != null && !(inBar && narrow)) ...[
      const SizedBox(width: Space.s6),
      Menu(
        choices: [
          for (final level in Density.values)
            MenuChoice(
              level.words,
              level.about,
              onSelect: () => onDensityChanged!(level),
            ),
        ],
        anchor: (context, toggle) => Tip(
          message: 'Detail level',
          child: Btn(density.words, onTap: toggle),
        ),
      ),
    ],
    // Only a planning thread hands a plan off (external agents plan 5,
    // task 7); every other thread draws no such control. On the narrow
    // layout it is an item of the menu, where there is room for it.
    if (thread.planning && !narrow) ...[
      _handToFactory(),
      const SizedBox(width: Space.s6),
    ],
    // On the narrow layout the Hooks action is an item of the menu, for the
    // same reason as the detail level: the bar's second row would wrap and
    // push the thread's strip and composer out of the window.
    if (onHooks != null && !narrow) ...[
      Btn(_hooksLabel(hooksReviewCount), onTap: onHooks),
      const SizedBox(width: Space.s6),
    ],
    IconBtn(
      Glyphs.share,
      tooltip: 'Share a read-only status link',
      onTap: onShare,
    ),
    // The menu carries what this thread can do to itself besides Share:
    // Stop, Hold, a live subagent's Cancel, Delete, a planning thread's
    // handoff on the narrow layout and, there in the bar, the detail level.
    // A null callback is omitted.
    if (onStop != null ||
        onHold != null ||
        onCancelSubagent != null ||
        onDelete != null ||
        (thread.planning && narrow) ||
        (onHooks != null && narrow) ||
        (inBar && narrow && onDensityChanged != null))
      Menu(
        choices: [
          if (onHooks != null && narrow)
            MenuChoice(
              _hooksLabel(hooksReviewCount),
              'Review, edit and manage hooks',
              onSelect: onHooks!,
            ),
          if (inBar && narrow && onDensityChanged != null)
            for (final level in Density.values)
              MenuChoice(
                level.words,
                level.about,
                onSelect: () => onDensityChanged!(level),
              ),
          if (thread.planning && narrow)
            MenuChoice(
              'Hand to the factory',
              handToFactoryWhy ?? 'Freeze the plan and review it',
              // The item carries the reason and, while one stands, does
              // what the wide button's null `onTap` does: nothing. The
              // kit's menu has no disabled state (§7), so the gate is
              // here, where the wide layout gates it too.
              onSelect: handToFactoryWhy == null
                  ? (onHandToFactory ?? () {})
                  : () {},
            ),
          if (onStop != null)
            MenuChoice('Stop', 'End the turn now', onSelect: onStop!),
          if (onHold != null)
            MenuChoice(
              held ? 'Resume' : 'Hold',
              held
                  ? 'Let it carry on from where it stopped'
                  : 'Pause before its next step. Its work is kept.',
              onSelect: onHold!,
            ),
          // A live subagent is cancelled from this menu too (agent
          // control, decision 2): the acknowledgement is not the end, so
          // the item disappears while the child shows Stopping.
          if (onCancelSubagent != null)
            MenuChoice(
              'Cancel subagent',
              'Ask the subagent to stop; its completion says when it did',
              onSelect: onCancelSubagent!,
            ),
          // Deleting a conversation is for an idle one (agent control,
          // decision 5). While a turn runs the item is drawn but does
          // nothing, and the reason is the item's own second line: the
          // kit's menu has no disabled state (§7).
          if (onDelete != null)
            MenuChoice(
              'Delete agent',
              deleteWhy ?? 'Remove its history for good',
              onSelect: deleteWhy == null ? onDelete! : () {},
            ),
        ],
        anchor: (context, toggle) =>
            IconBtn(Glyphs.ellipsis, tooltip: 'More actions', onTap: toggle),
      ),
  ];

  /// The Hooks control's words, with the waiting review count pluralised.
  static String _hooksLabel(int count) => count > 0
      ? 'Hooks · $count ${count == 1 ? 'review' : 'reviews'}'
      : 'Hooks';

  /// The plan's handoff, wide enough for its own button: faint, with the why
  /// it cannot be pressed as its tooltip, while a reason stands (§7).
  Widget _handToFactory() {
    final why = handToFactoryWhy;
    final control = Btn(
      'Hand to the factory',
      icon: Glyphs.arrow_right,
      onTap: why == null ? onHandToFactory : null,
    );
    return why == null ? control : Tip(message: why, child: control);
  }

  /// What the header calls the thread's kind (design-system.md §6): the word
  /// the kind icon's tooltip uses. A planning thread is an agent that plans,
  /// so its kind word says what it is doing (external agents plan 5, task 6).
  String get _kindWord => switch (thread.kind) {
    model.ThreadKind.agent => thread.planning ? 'Plan' : 'Agent',
    model.ThreadKind.workItem => 'Work item',
    model.ThreadKind.planRun => 'Plan run',
    model.ThreadKind.session => 'Other agent',
  };

  /// design-system.md §6: a thread's status is one of the five, and its word
  /// is what the dot says.
  static Status _status(model.ThreadStatus status) => switch (status) {
    model.ThreadStatus.needsYou => Status.needsYou,
    model.ThreadStatus.running => Status.running,
    model.ThreadStatus.ready => Status.ready,
    model.ThreadStatus.failed => Status.failed,
    model.ThreadStatus.idle => Status.idle,
  };
}
