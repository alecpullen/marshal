import '../kit/kit.dart';

/// One row of a phone's list (Studio redesign D16, D17): a [WorkRow] from edge
/// to edge, swiped right to open its item and left for its actions, and held
/// for every action it admits.
///
/// It draws what it is given and runs only the actions' own callbacks, so a
/// swipe, a pill and the sheet do what the row's button does on desktop.
class PhoneRow extends StatelessWidget {
  const PhoneRow({
    super.key,
    required this.status,
    required this.title,
    required this.sentence,
    required this.age,
    this.ageTip,
    required this.onOpen,
    this.where,
    this.actions = const [],
    this.pills = false,
    this.allActions,
    this.statusTip,
    this.tail = const RowTail(),
    this.warning,
    this.outline,
    this.outlineListenable,
    this.onHold,
  });

  /// What the held sheet draws above the actions, when the row has one.
  final WidgetBuilder? outline;

  /// Redraws the open sheet's [outline] when it changes.
  final Listenable? outlineListenable;

  /// Runs as the sheet opens: asks for what [outline] shows when it arrives.
  final VoidCallback? onHold;

  /// The priority and the *Moved* dot, at the end of the sentence's line.
  final RowTail tail;

  final RowWarning? warning;

  final Status status;
  final String title;
  final String sentence;
  final String age;

  /// The exact time behind [age], for its tooltip; holding the row opens its
  /// sheet, so the flush row draws none itself.
  final String? ageTip;

  /// The project, when the list shows more than one.
  final String? where;

  final VoidCallback onOpen;

  /// The row's one or two actions, the primary first.
  final List<AskAction> actions;

  /// Whether [actions] are also drawn under the sentence: an ask's choices.
  final bool pills;

  /// Every action the row admits, for a long press. Null offers [actions].
  final List<AskAction> Function(BuildContext context)? allActions;

  final String? statusTip;

  SwipeAction _swipe(AskAction action) => SwipeAction(
    action.label,
    primary: action.primary,
    destructive: action.needsTap,
    onTap: action.onTap!,
  );

  Widget? _outlined(BuildContext context) {
    final build = outline;
    if (build == null) return null;
    final live = outlineListenable;
    return live == null
        ? build(context)
        : ListenableBuilder(
            listenable: live,
            builder: (context, _) => build(context),
          );
  }

  Future<void> _hold(BuildContext context) async {
    onHold?.call();
    final every = allActions?.call(context) ?? actions;
    final chosen = await Sheet.show<VoidCallback>(
      context,
      Sheet(
        title: title,
        child: Builder(
          builder: (sheet) {
            final view = _outlined(sheet);
            return Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              mainAxisSize: MainAxisSize.min,
              children: [
                if (view != null) ...[view, const SizedBox(height: Space.s16)],
                Btn(
                  'Open',
                  expand: true,
                  onTap: () => Navigator.pop(sheet, onOpen),
                ),
                for (final action in every) ...[
                  const SizedBox(height: Space.s8),
                  if (action.primary)
                    Btn.primary(
                      action.label,
                      expand: true,
                      onTap: action.onTap == null
                          ? null
                          : () => Navigator.pop(sheet, action.onTap),
                      reason: action.onTap == null ? action.note : null,
                      reasonShown: true,
                    )
                  else
                    Btn(
                      action.label,
                      expand: true,
                      onTap: action.onTap == null
                          ? null
                          : () => Navigator.pop(sheet, action.onTap),
                      reason: action.onTap == null ? action.note : null,
                      reasonShown: true,
                    ),
                  if (action.onTap == null && action.note != null) ...[
                    const SizedBox(height: Space.s4),
                    Text(
                      action.note!,
                      style: Ember.of(sheet).small.tint(Ember.of(sheet).muted),
                    ),
                  ],
                ],
              ],
            );
          },
        ),
      ),
    );
    // Run once the sheet has closed: an action may open one of its own.
    chosen?.call();
  }

  @override
  Widget build(BuildContext context) {
    final live = [
      for (final action in actions)
        if (action.onTap != null) action,
    ];
    return SwipeRow(
      leading: SwipeAction('Open', onTap: onOpen),
      // The primary is on the outside.
      trailing: [
        for (final action in live)
          if (!action.primary) _swipe(action),
        for (final action in live)
          if (action.primary) _swipe(action),
      ],
      child: GestureDetector(
        onLongPress: () => _hold(context),
        child: WorkRow(
          status: status,
          title: title,
          sentence: sentence,
          where: where,
          age: age,
          ageTip: ageTip,
          actions: pills ? actions : const [],
          onTap: onOpen,
          form: WorkRowForm.narrow,
          flush: true,
          tail: tail,
          warning: warning,
          statusTip: statusTip,
        ),
      ),
    );
  }
}
