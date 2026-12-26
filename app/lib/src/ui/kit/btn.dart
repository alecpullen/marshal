import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'cut_text.dart';
import 'press.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// A text button (design-system.md §5): plain, or primary in `accent`.
///
/// At most one primary in any group of actions, and it comes first. A
/// destructive action is plain and confirms before it acts. The label is a
/// verb, or a verb and an object (§8). With no [onTap] the button is
/// disabled: outlined, its label muted, whatever its kind.
///
/// A chosen option among several is [selected], not primary: primary belongs to
/// the screen's one action, so a choice must not compete with it.
class Btn extends StatelessWidget {
  /// A plain button: outlined, filled only on hover.
  const Btn(
    this.label, {
    super.key,
    this.onTap,
    this.icon,
    this.opens = false,
    this.expand = false,
    this.selected = false,
    this.pill = false,
    this.tall = false,
    this.height,
    this.semanticLabel,
    this.reason,
    this.reasonShown = false,
  }) : primary = false;

  /// The one primary action in its group: filled with `accent`.
  const Btn.primary(
    this.label, {
    super.key,
    this.onTap,
    this.icon,
    this.expand = false,
    this.pill = false,
    this.tall = false,
    this.height,
    this.semanticLabel,
    this.reason,
    this.reasonShown = false,
  }) : primary = true,
       selected = false,
       opens = false;

  final String label;

  /// The control's name where [label] is empty and only the icon is drawn.
  final String? semanticLabel;
  final VoidCallback? onTap;

  /// An optional icon before the label.
  final IconData? icon;

  /// Whether the button shows a value and opens its other choices: a chevron
  /// after the label.
  final bool opens;

  /// Whether this is the group's primary action.
  final bool primary;

  /// Whether this option is the chosen one among several: tinted with
  /// `selected` and an `accent` border, which says "this is in force" without
  /// claiming the group's primary.
  final bool selected;

  /// Whether the button fills the width it is given, at the 44 touch height.
  ///
  /// A drawn 28-tall control can still take a 44 tap, because `Press` grows the
  /// area around it (§4) — but an action inside a narrow card that *looks* like
  /// a card-wide button has to be drawn that way (D10), so it asks for this.
  ///
  /// With [opens] it is a field that shows a value: the label at the left and
  /// the chevron at the right end, as wide as the space it is given, and
  /// `Sizes.control` high on a wide window rather than `Sizes.touch`.
  final bool expand;

  /// Drawn at the 44 touch height, as wide as its label.
  final bool tall;

  /// Drawn as a phone row's pill: `Sizes.pill` tall and fully round.
  final bool pill;

  /// The least height, when a deck card asks for more than the usual one.
  final double? height;

  /// Why the button cannot be pressed, said in a [Tip] while [onTap] is null
  /// (spec T4). Ignored while it can be.
  final String? reason;

  /// Whether the reason is already in words beside the button, so it needs no
  /// tooltip.
  final bool reasonShown;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final field = expand && opens;
    final disabledReason =
        onTap == null && !reasonShown && (reason?.trim().isNotEmpty ?? false)
        ? reason!.trim()
        : null;
    final control = Press(
      onTap: onTap,
      semanticLabel: semanticLabel,
      semanticHint: disabledReason,
      builder: (context, state) {
        final filled = primary && state.enabled;
        final chosen = selected && !primary;
        final ink = !state.enabled
            ? e.muted
            : filled
            ? e.onAccent
            : e.fg;
        final labelText = CutText(label, maxLines: 1, style: e.body.tint(ink));
        Widget body = Container(
          // At least 28; taller only when the text is scaled up — or when it is
          // the narrow layout's full-width action, or a phone's field.
          constraints: BoxConstraints(
            minHeight:
                height ??
                (field
                    ? (narrow ? Sizes.touch : Sizes.control)
                    : expand || tall
                    ? Sizes.touch
                    : pill
                    ? Sizes.pill
                    : Sizes.control),
          ),
          width: expand ? double.infinity : null,
          padding: EdgeInsets.symmetric(
            horizontal: pill ? Space.s16 : Space.s12,
          ),
          decoration: BoxDecoration(
            color: filled
                ? e.accent
                : chosen
                ? e.selected
                : (state.hovered ? e.hover : null),
            border: Border.all(
              color: filled || chosen ? e.accent : e.border,
              width: Sizes.border,
            ),
            borderRadius: BorderRadius.circular(
              pill ? Radii.full : Radii.control,
            ),
          ),
          child: Row(
            mainAxisSize: expand ? MainAxisSize.max : MainAxisSize.min,
            mainAxisAlignment: expand && !opens
                ? MainAxisAlignment.center
                : MainAxisAlignment.start,
            children: [
              if (icon != null) ...[
                Icon(icon, size: Sizes.iconRow, color: ink),
                if (label.isNotEmpty) const SizedBox(width: Space.s6),
              ],
              if (field)
                Expanded(child: labelText)
              else
                Flexible(child: labelText),
              if (opens) ...[
                const SizedBox(width: Space.s6),
                Icon(Glyphs.chevron_down, size: Sizes.iconInline, color: ink),
              ],
            ],
          ),
        );
        if ((filled || chosen) && state.hovered) {
          // The hover fill, laid over the accent so a filled button answers the
          // pointer like every other control does.
          body = DecoratedBox(
            position: DecorationPosition.foreground,
            decoration: BoxDecoration(
              color: e.hover,
              borderRadius: BorderRadius.circular(
                pill ? Radii.full : Radii.control,
              ),
            ),
            child: body,
          );
        }
        return body;
      },
    );
    // Over the control, not inside it, so the tooltip is the control's own.
    if (disabledReason != null) {
      return Tip(message: disabledReason, child: control);
    }
    if (semanticLabel case final name? when label.isEmpty) {
      return Tip(message: name, child: control);
    }
    return control;
  }
}
