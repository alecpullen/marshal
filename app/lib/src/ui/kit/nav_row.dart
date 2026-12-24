import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'brand_mark.dart';
import 'hover_menu.dart';
import 'menu.dart';
import 'motion.dart';
import 'press.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// A row of the sidebar (design-system.md §5): an icon, a label, and an
/// optional count at the right end. For a project it draws a disclosure
/// chevron instead of an icon.
///
/// The selected row is filled with `selected` and its icon takes `accent`;
/// nothing else on the row is coloured (§3: colour means status, and a row of
/// navigation carries none). A row that shows a thread is a `ThreadRow`, not a
/// `NavRow`: a thread has a status, and this row has none.
class NavRow extends StatelessWidget {
  const NavRow({
    super.key,
    required this.label,
    required this.onTap,
    this.icon,
    this.draw,
    this.count,
    this.countTone,
    this.selected = false,
    this.expanded,
    this.onToggle,
    this.indent = false,
    this.mono = false,
    this.note,
    this.noteTone,
    this.mark,
    this.menu,
    this.menuTooltip,
  });

  /// A few words at the right end instead of a count: "1 ready".
  final String? note;

  /// The note's status colour; muted when null.
  final Status? noteTone;

  /// A small square before the label, in a status colour: a project's row.
  final Status? mark;

  /// The row's choices, behind `⋯` in place of its count while the pointer or
  /// the keyboard is on it.
  final List<MenuChoice>? menu;

  /// What that `⋯` says.
  final String? menuTooltip;

  /// What the row says.
  final String label;

  /// Set the label in mono: for a row that names a path or another
  /// identifier (§3), as `Pill.mono` does for a chip.
  final bool mono;

  /// Opens what the row names.
  final VoidCallback onTap;

  /// The row's mark; a project's row has a chevron instead.
  final IconData? icon;

  /// The mark the kit paints in place of [icon].
  final IconDraw? draw;

  /// What the row counts, drawn at its right end in mono: the Inbox's queue.
  final int? count;

  /// The count's status colour, when it is drawn as a badge rather than plain
  /// mono (Studio redesign D5: Now's needs-you count is `warn`). Null leaves
  /// the count in mono.
  final Status? countTone;

  /// This row is where the person is.
  final bool selected;

  /// Whether what this row discloses is open. Null for a row that discloses
  /// nothing, which draws no chevron.
  final bool? expanded;

  /// Opens and closes what the row discloses. The chevron is its own control,
  /// so opening a project is not the same click as opening the project.
  final VoidCallback? onToggle;

  /// Indented one step, as a disclosure's rows are.
  final bool indent;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final expanded = this.expanded;
    return HoverMenu(
      choices: menu,
      tooltip: menuTooltip ?? 'More actions for $label',
      builder: (context, trailing) => Press(
        onTap: onTap,
        selected: selected,
        builder: (context, state) => AnimatedContainer(
          duration: Motion.of(context, Motion.fast),
          curve: Motion.curve,
          constraints: const BoxConstraints(minHeight: Sizes.row),
          padding: EdgeInsets.only(
            left: indent ? Space.s16 : Space.s4,
            right: Space.s4,
          ),
          decoration: BoxDecoration(
            color: selected ? e.selected : (state.hovered ? e.hover : null),
            borderRadius: BorderRadius.circular(Radii.control),
          ),
          child: Row(
            children: [
              if (expanded != null) _disclosure(e, expanded),
              if (mark case final mark?) ...[
                SizedBox(
                  width: Sizes.control,
                  child: Center(
                    child: SizedBox.square(
                      dimension: Space.s8,
                      child: DecoratedBox(
                        decoration: BoxDecoration(
                          color: mark.color(e),
                          borderRadius: BorderRadius.circular(Radii.bar),
                        ),
                      ),
                    ),
                  ),
                ),
                const SizedBox(width: Space.s4),
              ],
              if (icon != null || draw != null) ...[
                // The icon sits in a cell of a button's width, so a row's mark
                // is in the same place as the collapsed navigation panel's.
                SizedBox(
                  width: Sizes.control,
                  child: Center(
                    child:
                        draw?.call(
                          Sizes.iconNav,
                          selected ? e.accent : e.muted,
                        ) ??
                        Icon(
                          icon,
                          size: Sizes.iconNav,
                          color: selected ? e.accent : e.muted,
                        ),
                  ),
                ),
                const SizedBox(width: Space.s4),
              ],
              Expanded(
                child: Text(
                  label,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: mono
                      ? e.mono.tint(selected ? e.fg : e.muted)
                      : (selected ? e.bodyStrong : e.body),
                ),
              ),
              if (note != null || count != null || menu != null) ...[
                const SizedBox(width: Space.s8),
                trailing(FadeOnChange(on: note ?? count, child: _trailing(e))),
              ],
            ],
          ),
        ),
      ),
    );
  }

  Widget _trailing(Ember e) {
    if (note case final note?) {
      return Text(note, style: e.caption.tint(noteTone?.color(e) ?? e.muted));
    }
    final count = this.count;
    if (count == null) return const SizedBox(width: Space.s8);
    if (countTone case final tone?) {
      return DecoratedBox(
        decoration: BoxDecoration(
          color: tone.color(e),
          borderRadius: BorderRadius.circular(Radii.full),
        ),
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: Space.s4),
          child: Text('$count', style: e.monoSmall.tint(e.onAccent)),
        ),
      );
    }
    return Text('$count', style: e.monoSmall.tint(selected ? e.fg : e.muted));
  }

  /// The chevron that opens and closes a project. It has no words, so its
  /// tooltip names it (§9).
  Widget _disclosure(Ember e, bool open) {
    final message = open ? 'Hide its agents' : 'Show its agents';
    return Tip(
      message: message,
      child: Press(
        onTap: onToggle,
        semanticLabel: message,
        builder: (context, state) => SizedBox(
          width: Space.s24,
          height: Sizes.row,
          child: Icon(
            open ? Glyphs.chevron_down : Glyphs.chevron_right,
            size: Sizes.iconInline,
            color: e.faint,
          ),
        ),
      ),
    );
  }
}
