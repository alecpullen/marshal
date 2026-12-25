import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'meter.dart';
import 'press.dart';

/// One sign-in in a list of accounts (design-system.md §10): an initial in a
/// circle, whose it is, one line about it, what it has used of its week, and
/// what can be done with it.
///
/// The row stands in a `Box.flush`, with a `Hairline` between rows. Below
/// `Layout.narrow` of its own width the usage and the status move under the
/// name, and [menu] gives way to [action] where there is one.
class AccountRow extends StatelessWidget {
  const AccountRow({
    super.key,
    required this.name,
    this.initial = '',
    this.detail = '',
    this.used,
    this.usedWords = '',
    this.status = '',
    this.warn = false,
    this.action,
    this.menu,
    this.selected = false,
    this.onTap,
  });

  final String name;

  /// Whose initial the circle carries, when [name] does not say — "You" is
  /// the person's own login. Empty takes [name]'s.
  final String initial;

  /// The line under the name: a login, or what this sign-in is.
  final String detail;

  /// The share of the week used, from 0 to 1, when it is known.
  final double? used;

  /// [used] in words.
  final String usedWords;

  /// Where the sign-in stands, when there is something to say.
  final String status;

  /// Whether [status] asks for something to be done.
  final bool warn;

  /// The one button the row may carry.
  final Widget? action;

  /// The row's menu.
  final Widget? menu;

  /// The account whose settings are drawn below the list.
  final bool selected;
  final VoidCallback? onTap;

  static String _initial(String words) =>
      words.isEmpty ? '' : words.characters.first.toUpperCase();

  /// The row's own width under which it reads as a phone's.
  static const double narrowAt = Layout.pageList / 2 + Space.s32;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final share = used;
    return Press(
      onTap: onTap,
      ringInside: true,
      selected: selected,
      semanticLabel: name,
      builder: (context, state) => ColoredBox(
        color: state.hovered ? e.hover : e.none,
        child: Padding(
          padding: const EdgeInsets.symmetric(
            horizontal: Space.s16,
            vertical: Space.s12,
          ),
          child: LayoutBuilder(
            builder: (context, constraints) {
              final narrow = constraints.maxWidth < narrowAt;
              final under = [
                if (!narrow) detail,
                if (narrow && share != null) usedWords,
                if (narrow && status.isEmpty && share == null) detail,
              ].where((line) => line.isNotEmpty).join(' · ');
              return Row(
                children: [
                  DecoratedBox(
                    decoration: BoxDecoration(
                      shape: BoxShape.circle,
                      color: e.selected,
                    ),
                    child: SizedBox.square(
                      dimension: Space.s32,
                      child: Center(
                        child: ExcludeSemantics(
                          child: Text(
                            _initial(initial.isEmpty ? name : initial),
                            style: e.bodyStrong.tint(e.accent),
                          ),
                        ),
                      ),
                    ),
                  ),
                  const SizedBox(width: Space.s12),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          name,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: e.bodyStrong,
                        ),
                        if (under.isNotEmpty)
                          Text(
                            under,
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                            style: e.small.tint(e.muted),
                          ),
                        if (narrow && status.isNotEmpty)
                          Text(
                            status,
                            style: e.small.tint(warn ? e.warn : e.muted),
                          ),
                      ],
                    ),
                  ),
                  if (!narrow && share != null) ...[
                    const SizedBox(width: Space.s12),
                    SizedBox(
                      width: MediaQuery.textScalerOf(context)
                          .scale(Space.s32 * 4),
                      child: Meter(
                        label: '',
                        value: usedWords,
                        fraction: share,
                      ),
                    ),
                  ],
                  if (!narrow && status.isNotEmpty) ...[
                    const SizedBox(width: Space.s12),
                    Text(status, style: e.small.tint(warn ? e.warn : e.muted)),
                  ],
                  if (action case final action?) ...[
                    const SizedBox(width: Space.s12),
                    action,
                  ],
                  if (menu != null && !(narrow && action != null)) ...[
                    const SizedBox(width: Space.s8),
                    menu!,
                  ],
                ],
              );
            },
          ),
        ),
      ),
    );
  }
}

/// The last row of a list in a box: one thing to do with the list, in
/// `accent` — "Add an account", "Remove this account" (§10).
class ActionRow extends StatelessWidget {
  const ActionRow(this.label, {super.key, required this.onTap});

  final String label;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Press(
      onTap: onTap,
      ringInside: true,
      semanticLabel: label,
      builder: (context, state) => Container(
        width: double.infinity,
        color: state.hovered ? e.hover : e.none,
        child: ConstrainedBox(
          constraints: const BoxConstraints(minHeight: Sizes.touch),
          child: Padding(
            padding: const EdgeInsets.symmetric(
              horizontal: Space.s16,
              vertical: Space.s12,
            ),
            child: Align(
              alignment: Alignment.centerLeft,
              widthFactor: 1,
              heightFactor: 1,
              child: ExcludeSemantics(
                child: Text(
                  label,
                  style: e.bodyStrong.tint(state.enabled ? e.accent : e.muted),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
