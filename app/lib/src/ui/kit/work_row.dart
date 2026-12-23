import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'ask_card.dart';
import 'btn.dart';
import 'dot.dart';
import 'hairline.dart';
import 'hover_menu.dart';
import 'icon_btn.dart';
import 'menu.dart';
import 'press.dart';
import 'stage_marker.dart';
import 'vocabulary.dart';

/// Which list form a [WorkRow] is drawn in (D6).
enum WorkRowForm {
  /// Desktop: one line each for the title and the sentence, with the stage
  /// marker and the where column.
  wide,

  /// A phone: the sentence may wrap to two lines, and the stage marker and
  /// the where column are dropped.
  narrow,

  /// A list column beside the open page (studio-work-layout W2): the dot, the
  /// title and the age, and one line of the sentence. No buttons; the menu
  /// waits under the pointer.
  list,
}

/// One row drawing a work item, an ask or a stopped item in every list
/// (design-system.md §5, D6).
///
/// The status dot leads, the title is `bodyStrong` on one line, and the
/// state sentence is the bridge's own words (D2) in `small`. A stopped row
/// colours its sentence `err` and one that needs you `fg`; every other is
/// `muted`. At most two actions are drawn: inline at the row's right on
/// desktop (desktop-now.html), and under the sentence in the narrow form
/// (D16).
class WorkRow extends StatelessWidget {
  const WorkRow({
    super.key,
    required this.status,
    required this.title,
    required this.sentence,
    this.stage,
    this.where,
    required this.age,
    this.actions = const [],
    this.selected = false,
    this.onTap,
    this.form = WorkRowForm.wide,
    this.semanticsLabel,
    this.statusTip,
    this.flush = false,
    this.marks = const [],
    this.menu,
  }) : assert(actions.length <= 2, 'A WorkRow shows at most two actions.');

  final Status status;

  /// One line, ellipsised.
  final String title;

  /// The bridge's words for this row.
  final String sentence;

  /// The stage marker, hidden in the narrow form.
  final StageMarker? stage;

  /// Project and host: "marshal · studio-box". Dropped in the narrow form.
  final String? where;

  /// How long it has waited or run: "6h", "12m".
  final String age;

  /// The inline actions, at most two: at the right of the wide row, and
  /// under the sentence in the narrow form.
  final List<AskAction> actions;

  final bool selected;
  final VoidCallback? onTap;
  final WorkRowForm form;

  /// What assistive technology says; the title, the status and the sentence
  /// when null.
  final String? semanticsLabel;

  /// What the dot says instead of its status word, for a row whose mark stands
  /// for something the five words do not name: something watched, or something
  /// already done.
  final String? statusTip;

  /// A phone's list row: `card`-filled from edge to edge with a hairline under
  /// it, its actions drawn as pills and [where] on a line of its own.
  final bool flush;

  /// Chips about the item: a priority, a *Moved* mark. Every form draws them
  /// inside the row, under the sentence from the title's edge, so they are
  /// part of its fill and its tap target.
  final List<Widget> marks;

  /// The row's menu, behind `⋯` at its end. An empty list keeps the column
  /// empty, so rows with and without choices line up; null draws none. A flush
  /// row draws none: a phone reaches the same choices by holding the row.
  final List<MenuChoice>? menu;

  /// Whether a row [width] wide has room for its menu's column. A wide row
  /// with enlarged text has none until the window is generous; the item's page
  /// offers the same choices.
  static bool fitsMenu(BuildContext context, double width, WorkRowForm form) =>
      form != WorkRowForm.wide ||
      width >= Layout.medium ||
      MediaQuery.textScalerOf(context).scale(1) <= 1;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    if (form == WorkRowForm.list) return _listRow(context, e);
    final narrow = form == WorkRowForm.narrow;
    final sentenceInk = switch (status) {
      Status.failed => e.err,
      Status.needsYou => e.fg,
      _ => e.muted,
    };
    final where = this.where;
    final mark = stage;
    final said =
        semanticsLabel ?? '$title, ${statusTip ?? status.word}, $sentence';

    final content = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // A phone's ask with no sentence of its own (the question is its
        // title) gives the title the second line.
        Text(
          title,
          maxLines: flush && sentence.isEmpty ? 2 : 1,
          overflow: TextOverflow.ellipsis,
          style: e.bodyStrong,
        ),
        if (!flush || sentence.isNotEmpty) ...[
          const SizedBox(height: Space.s2),
          Text(
            sentence,
            maxLines: narrow ? 2 : 1,
            overflow: TextOverflow.ellipsis,
            style: e.small.tint(sentenceInk),
          ),
        ],
        if (flush && where != null) ...[
          const SizedBox(height: Space.s2),
          Text(
            where,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: e.caption.tint(e.muted),
          ),
        ],
        if (marks.isNotEmpty) ...[const SizedBox(height: Space.s4), _marks()],
        // On a phone the actions sit under the sentence, in thumb reach
        // (Studio redesign D16); on desktop they sit inline at the row's right
        // (desktop-now.html), below.
        if (narrow && !flush && actions.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          _actionRow(),
        ],
      ],
    );

    final row = Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        SizedBox(
          width: Space.s16,
          child: Padding(
            padding: const EdgeInsets.only(top: Space.s4),
            child: Align(
              alignment: Alignment.topLeft,
              child: Dot(status, tooltip: statusTip),
            ),
          ),
        ),
        Expanded(child: content),
        if (!narrow && mark != null) ...[
          const SizedBox(width: Space.s12),
          Padding(
            padding: const EdgeInsets.only(top: Space.s6),
            child: mark,
          ),
        ],
        if (!narrow && where != null) ...[
          const SizedBox(width: Space.s12),
          Padding(
            padding: const EdgeInsets.only(top: Space.s2),
            child: Text(where, style: e.small.tint(e.muted)),
          ),
        ],
        const SizedBox(width: Space.s12),
        Padding(
          padding: const EdgeInsets.only(top: Space.s2),
          child: Text(age, style: e.monoSmall.tint(e.muted)),
        ),
        if (!narrow && actions.isNotEmpty) ...[
          const SizedBox(width: Space.s12),
          _actionRow(),
        ],
        if (!flush && menu != null) ...[
          const SizedBox(width: Space.s8),
          if (menu!.isEmpty)
            const SizedBox(width: Sizes.control)
          else
            Menu(
              choices: menu!,
              anchor: (context, toggle) => IconBtn(
                Glyphs.ellipsis,
                tooltip: 'More actions for $title',
                onTap: toggle,
              ),
            ),
        ],
      ],
    );

    if (flush) {
      return Semantics(
        label: said,
        container: true,
        child: Press(
          onTap: onTap,
          selected: selected,
          ringInside: true,
          semanticLabel: said,
          builder: (context, state) => ColoredBox(
            color: e.card,
            child: ColoredBox(
              color: selected ? e.selected : (state.hovered ? e.hover : e.none),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Padding(
                    padding: const EdgeInsets.symmetric(
                      horizontal: Space.s16,
                      vertical: Space.s12,
                    ),
                    child: actions.isEmpty
                        ? row
                        // Under the age too: the pills take the row's whole
                        // width, however long the age is.
                        : Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              row,
                              const SizedBox(height: Space.s8),
                              Padding(
                                padding: const EdgeInsets.only(left: Space.s16),
                                child: _actionRow(),
                              ),
                            ],
                          ),
                  ),
                  const Hairline(),
                ],
              ),
            ),
          ),
        ),
      );
    }

    return Semantics(
      label: said,
      container: true,
      child: Press(
        onTap: onTap,
        selected: selected,
        semanticLabel: said,
        builder: (context, state) => Container(
          padding: EdgeInsets.symmetric(
            horizontal: Space.s12,
            vertical: narrow ? Space.s12 : Space.s8,
          ),
          decoration: BoxDecoration(
            color: selected ? e.selected : (state.hovered ? e.hover : null),
            borderRadius: BorderRadius.circular(Radii.control),
          ),
          child: row,
        ),
      ),
    );
  }

  Widget _listRow(BuildContext context, Ember e) {
    final said =
        semanticsLabel ?? '$title, ${statusTip ?? status.word}, $sentence';
    return HoverMenu(
      choices: menu,
      tooltip: 'More actions for $title',
      builder: (context, trailing) => Semantics(
        label: said,
        container: true,
        child: Press(
          onTap: onTap,
          selected: selected,
          ringInside: true,
          semanticLabel: said,
          builder: (context, state) => Container(
            padding: const EdgeInsets.symmetric(
              horizontal: Space.s8,
              vertical: Space.s8,
            ),
            decoration: BoxDecoration(
              color: selected ? e.selected : (state.hovered ? e.hover : null),
              borderRadius: BorderRadius.circular(Radii.control),
            ),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                SizedBox(
                  width: Space.s20,
                  child: Padding(
                    padding: const EdgeInsets.only(top: Space.s4),
                    child: Align(
                      alignment: Alignment.topLeft,
                      child: Dot(status, tooltip: statusTip),
                    ),
                  ),
                ),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      Row(
                        children: [
                          Expanded(
                            child: Text(
                              title,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: e.bodyStrong,
                            ),
                          ),
                          const SizedBox(width: Space.s8),
                          trailing(Text(age, style: e.monoSmall.tint(e.muted))),
                        ],
                      ),
                      const SizedBox(height: Space.s2),
                      Text(
                        sentence,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: e.small.tint(e.muted),
                      ),
                      if (marks.isNotEmpty) ...[
                        const SizedBox(height: Space.s4),
                        _marks(),
                      ],
                    ],
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }

  Widget _marks() =>
      Wrap(spacing: Space.s8, runSpacing: Space.s4, children: marks);

  Widget _actionRow() => Wrap(
    spacing: Space.s8,
    runSpacing: Space.s8,
    crossAxisAlignment: WrapCrossAlignment.center,
    children: [for (final action in actions) _action(action)],
  );

  Widget _action(AskAction action) => action.primary
      ? Btn.primary(action.label, onTap: action.onTap, pill: flush)
      : Btn(action.label, onTap: action.onTap, pill: flush);
}
