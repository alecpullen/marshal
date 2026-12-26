import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'ask_card.dart';
import 'btn.dart';
import 'cut_text.dart';
import 'dot.dart';
import 'hairline.dart';
import 'hover_menu.dart';
import 'icon_btn.dart';
import 'menu.dart';
import 'press.dart';
import 'stage_marker.dart';
import 'tip.dart';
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

/// A priority worth saying in a [WorkRow]'s tail. A normal one says nothing,
/// so it has no value here.
enum RowPriorityLevel {
  urgent('Urgent'),
  high('High'),
  low('Low');

  const RowPriorityLevel(this.word);

  final String word;
}

/// A row's priority: its word, and the sentence its tooltip carries.
@immutable
class RowPriority {
  const RowPriority(this.level, {required this.tooltip});

  final RowPriorityLevel level;
  final String tooltip;
}

/// That a row's item moved while the person was not looking: [when] it did
/// ("Moved · 5m ago") and [what] changed, one change to a line.
@immutable
class RowMoved {
  const RowMoved({required this.when, required this.what});

  final String when;
  final String what;
}

/// The set a row's item belongs to: a small outlined tag at the row's end.
@immutable
class RowSet {
  const RowSet(this.title, {required this.tooltip, this.onTap});

  final String title;
  final String tooltip;
  final VoidCallback? onTap;
}

/// What a [WorkRow] says at the end of its sentence's line: the set it belongs
/// to, the priority as a word, then a dot for an item that moved. It is never
/// cut.
@immutable
class RowTail {
  const RowTail({this.set, this.priority, this.moved});

  final RowSet? set;
  final RowPriority? priority;
  final RowMoved? moved;

  bool get isEmpty => set == null && priority == null && moved == null;
}

/// The one warning a [WorkRow] says, as words in its sentence.
@immutable
class RowWarning {
  /// Said after the sentence: "same finding in 3 reviews".
  const RowWarning(this.words) : usual = null, time = null;

  /// A turn running long, said before whatever else the sentence holds, with
  /// the usual time in needs-you ink: "Reviewing for 21m, usually 9m". A row
  /// with no room for that says "21m, usually 9m", and with less still the
  /// usual time alone, so that it is the last thing cut.
  const RowWarning.longTurn(
    this.words, {
    required String this.time,
    required String this.usual,
  });

  final String words;
  final String? usual;

  /// How long the turn has run, without saying what it is doing.
  final String? time;

  /// The warning as one phrase.
  String get said => usual == null ? words : '$words, $usual';
}

/// One row drawing a work item, an ask or a stopped item in every list
/// (design-system.md §5, D6).
///
/// The status dot leads, the title is `bodyStrong` on one line, and the
/// state sentence is the bridge's own words (D2) in `small`, with the [tail]
/// at the right of its first line and at most one [warning] in it. A stopped
/// row colours its sentence `err` and one that needs you `fg`; every other is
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
    this.ageTip,
    this.actions = const [],
    this.selected = false,
    this.onTap,
    this.form = WorkRowForm.wide,
    this.semanticsLabel,
    this.statusTip,
    this.flush = false,
    this.peeked = false,
    this.tail = const RowTail(),
    this.warning,
    this.menu,
    this.number,
    this.grip,
  }) : assert(actions.length <= 2, 'A WorkRow shows at most two actions.');

  final Status status;

  /// The row's place in the queue, drawn in the dot's place when set.
  final int? number;

  /// The handle a queued row is dragged by, drawn before the age in the list
  /// form while the row is hovered or focused.
  final Widget? grip;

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

  /// The exact time behind [age], for its tooltip (design-system.md §8), or
  /// null when there is no exact time to show. A [flush] phone row draws none:
  /// holding the row opens its sheet.
  final String? ageTip;

  /// The inline actions, at most two: at the right of the wide row, and
  /// under the sentence in the narrow form.
  final List<AskAction> actions;

  final bool selected;
  final VoidCallback? onTap;
  final WorkRowForm form;

  /// What assistive technology says first; the title, the status and the
  /// sentence when null. The [tail] and the [warning] are said after it.
  final String? semanticsLabel;

  /// What the dot says instead of its status word, for a row whose mark stands
  /// for something the five words do not name: something watched, or something
  /// already done.
  final String? statusTip;

  /// A phone's list row: `card`-filled from edge to edge with a hairline under
  /// it, its actions drawn as pills and [where] on a line of its own.
  final bool flush;

  /// Whether a [Peek] around the row says the sentence in full, so a cut
  /// sentence draws no tooltip of its own.
  final bool peeked;

  /// The priority and the *Moved* dot.
  final RowTail tail;

  final RowWarning? warning;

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

  /// The title's line: its height, and its baseline, whatever else is on it.
  static StrutStyle _titleStrut(Ember e) =>
      StrutStyle.fromTextStyle(e.bodyStrong, forceStrutHeight: true);

  /// The sentence's line, which the tail shares.
  static StrutStyle _sentenceStrut(Ember e) =>
      StrutStyle.fromTextStyle(e.small, forceStrutHeight: true);

  /// Everything the row says: [semanticsLabel] or the title, the status and
  /// the sentence, then the priority, what moved and the warning.
  String get _said {
    final priority = tail.priority;
    final moved = tail.moved;
    return [
      semanticsLabel ??
          [
            title,
            if (number != null) 'number $number in the queue',
            statusTip ?? status.word,
            if (sentence.isNotEmpty) sentence,
          ].join(', '),
      if (priority != null) '${priority.level.word} priority',
      if (moved != null) '${moved.when}, ${moved.what.replaceAll('\n', '; ')}',
      ?warning?.said,
    ].join(', ');
  }

  bool get _hasSentence => sentence.isNotEmpty || warning != null;

  Widget _title(Ember e, {int maxLines = 1}) => CutText(
    title,
    maxLines: maxLines,
    style: e.bodyStrong,
    strutStyle: _titleStrut(e),
    // A phone's row and a peeked row open their outline on a hold or beside
    // the row, which says all of it (spec T3).
    tip: !flush && !peeked,
  );

  /// The sentence, with the warning in it. Cut, it says itself in full in a
  /// tooltip, except on a phone's row, where holding the row is for its
  /// actions.
  Widget _sentence(Ember e, {required Color ink, required int maxLines}) {
    final warning = this.warning;
    final usual = warning?.usual;
    final rest = [
      if (sentence.isNotEmpty) sentence,
      if (warning != null && usual == null) warning.words,
    ].join(' \u00B7 ');
    TextSpan line(String? lead) => TextSpan(
      style: e.small.tint(ink),
      children: [
        if (usual != null) ...[
          if (lead != null) TextSpan(text: '$lead, '),
          TextSpan(text: usual, style: e.small.tint(Status.needsYou.color(e))),
          if (rest.isNotEmpty) const TextSpan(text: ' \u00B7 '),
        ],
        TextSpan(text: rest),
      ],
    );
    return _CutText(
      [
        line(warning?.words),
        // Shorter ways to say a long turn, tried in turn.
        if (usual != null) ...[line(warning!.time), line(null)],
      ],
      maxLines: maxLines,
      strut: _sentenceStrut(e),
      tip: !flush && !peeked,
    );
  }

  /// The set tag: an outlined `caption` in `muted`, cut to `Sizes.rowSet`, with
  /// its own press and focus so pressing it never opens the row.
  Widget _setTag(Ember e, RowSet set) {
    final tag = ConstrainedBox(
      constraints: const BoxConstraints(maxWidth: Sizes.rowSet),
      child: CutText(set.title, maxLines: 1, style: e.caption.tint(e.muted)),
    );
    final framed = Press(
      onTap: set.onTap,
      radius: Radii.control,
      builder: (context, state) => Container(
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s4,
          vertical: Space.s2,
        ),
        decoration: BoxDecoration(
          border: Border.all(color: e.border, width: Sizes.border),
          borderRadius: BorderRadius.circular(Radii.control),
        ),
        child: tag,
      ),
    );
    return Tip(message: set.tooltip, child: framed);
  }

  Widget _tail(Ember e) {
    final set = tail.set;
    final priority = tail.priority;
    final moved = tail.moved;
    final strut = _sentenceStrut(e);
    return Row(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        if (set != null) _setTag(e, set),
        if (set != null && (priority != null || moved != null))
          const SizedBox(width: Space.s6),
        if (priority != null)
          Tip(
            message: priority.tooltip,
            child: Text(
              priority.level.word,
              maxLines: 1,
              softWrap: false,
              strutStyle: strut,
              style: e.caption.tint(switch (priority.level) {
                RowPriorityLevel.urgent => e.err,
                RowPriorityLevel.high => e.fg,
                RowPriorityLevel.low => e.muted,
              }),
            ),
          ),
        if (priority != null && moved != null) const SizedBox(width: Space.s6),
        // Last, so the dots of all rows stand in one line.
        if (moved != null)
          Text.rich(
            WidgetSpan(
              alignment: PlaceholderAlignment.middle,
              child: Tip(
                message: '${moved.when}\n${moved.what}',
                child: SizedBox.square(
                  dimension: Space.s6,
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      color: e.accent,
                      shape: BoxShape.circle,
                    ),
                  ),
                ),
              ),
            ),
            style: e.small,
            strutStyle: strut,
          ),
      ],
    );
  }

  /// The sentence's line: the sentence gives way, the tail stays at its end.
  Widget _sentenceLine(Ember e, {required Color ink, required int maxLines}) =>
      Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Expanded(
            child: _sentence(e, ink: ink, maxLines: maxLines),
          ),
          if (!tail.isEmpty) ...[const SizedBox(width: Space.s8), _tail(e)],
        ],
      );

  Widget _lead(Ember e) {
    final number = this.number;
    if (number == null) return Dot(status, tooltip: statusTip);
    return Tip(
      message: statusTip ?? status.word,
      child: Semantics(
        label: 'number $number in the queue',
        child: Text('$number', style: e.monoSmall.tint(e.faint)),
      ),
    );
  }

  Widget _age(Ember e) {
    final text = Text(
      age,
      style: e.monoSmall.tint(e.muted),
      strutStyle: _titleStrut(e),
    );
    final tip = ageTip;
    if (flush || tip == null) return text;
    return Tip(message: tip, child: text);
  }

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
    final said = _said;
    // A phone's ask with no sentence of its own (the question is its title)
    // gives the title the second line, and the tail stands beside it.
    final titleOnly = flush && !_hasSentence;

    final Widget body;
    if (narrow) {
      body = Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(child: _title(e, maxLines: titleOnly ? 2 : 1)),
              if (titleOnly && !tail.isEmpty) ...[
                const SizedBox(width: Space.s8),
                _tail(e),
              ],
              const SizedBox(width: Space.s12),
              _age(e),
            ],
          ),
          if (!titleOnly) ...[
            const SizedBox(height: Space.s2),
            _sentenceLine(e, ink: sentenceInk, maxLines: 2),
          ],
          if (flush && where != null) ...[
            const SizedBox(height: Space.s2),
            CutText(
              where,
              maxLines: 1,
              style: e.caption.tint(e.muted),
              // A phone's row opens its outline on a hold (spec T3).
              tip: !flush && !peeked,
            ),
          ],
          // On a phone the actions sit under the sentence, in thumb reach
          // (Studio redesign D16); on desktop they sit inline, below.
          if (!flush && actions.isNotEmpty) ...[
            const SizedBox(height: Space.s8),
            _actionRow(),
          ],
        ],
      );
    } else {
      // The age and the tail are one column at the row's end, so the tail of
      // every row stands in one place; the actions come before it.
      body = Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _title(e),
                const SizedBox(height: Space.s2),
                _sentence(e, ink: sentenceInk, maxLines: 1),
              ],
            ),
          ),
          if (actions.isNotEmpty) ...[
            const SizedBox(width: Space.s12),
            _actionRow(),
          ],
          const SizedBox(width: Space.s12),
          Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.end,
            children: [
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  if (mark != null) ...[mark, const SizedBox(width: Space.s12)],
                  if (where != null) ...[
                    Text(
                      where,
                      style: e.small.tint(e.muted),
                      strutStyle: _titleStrut(e),
                    ),
                    const SizedBox(width: Space.s12),
                  ],
                  _age(e),
                ],
              ),
              if (!tail.isEmpty) ...[
                const SizedBox(height: Space.s2),
                _tail(e),
              ],
            ],
          ),
        ],
      );
    }

    final row = Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        SizedBox(
          width: Space.s16,
          child: Padding(
            padding: const EdgeInsets.only(top: Space.s4),
            child: Align(
              alignment: Alignment.topLeft,
              child: _lead(e),
            ),
          ),
        ),
        Expanded(child: body),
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
                        // Under the age too: the actions take the row's whole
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
    final said = _said;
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
                      child: _lead(e),
                    ),
                  ),
                ),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      Row(
                        children: [
                          Expanded(child: _title(e)),
                          if (grip != null &&
                              (state.hovered || state.focused)) ...[
                            const SizedBox(width: Space.s4),
                            grip!,
                          ],
                          const SizedBox(width: Space.s8),
                          trailing(
                            ageTip == null
                                ? Text(age, style: e.monoSmall.tint(e.muted))
                                : Tip(
                                    message: ageTip!,
                                    child: Text(
                                      age,
                                      style: e.monoSmall.tint(e.muted),
                                    ),
                                  ),
                          ),
                        ],
                      ),
                      const SizedBox(height: Space.s2),
                      _sentenceLine(e, ink: e.muted, maxLines: 1),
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

  Widget _actionRow() => Wrap(
    spacing: Space.s8,
    runSpacing: Space.s8,
    crossAxisAlignment: WrapCrossAlignment.center,
    children: [for (final action in actions) _action(action)],
  );

  Widget _action(AskAction action) => action.primary
      ? Btn.primary(
          action.label,
          onTap: action.onTap,
          pill: flush,
          reason: action.onTap == null ? action.note : null,
        )
      : Btn(
          action.label,
          onTap: action.onTap,
          pill: flush,
          reason: action.onTap == null ? action.note : null,
        );
}

/// The first of [spans] that fits on at most [maxLines] lines, or the last,
/// cut. Where [tip] is set and that is not the first one whole, a tooltip says
/// the first in full.
class _CutText extends StatelessWidget {
  const _CutText(
    this.spans, {
    required this.maxLines,
    required this.strut,
    required this.tip,
  });

  final List<TextSpan> spans;
  final int maxLines;
  final StrutStyle strut;
  final bool tip;

  bool _fits(BuildContext context, TextSpan span, double width) {
    final painter = TextPainter(
      text: TextSpan(
        style: DefaultTextStyle.of(context).style.merge(span.style),
        children: span.children,
      ),
      maxLines: maxLines,
      strutStyle: strut,
      textDirection: Directionality.of(context),
      textScaler: MediaQuery.textScalerOf(context),
    )..layout(maxWidth: width);
    final fits = !painter.didExceedMaxLines;
    painter.dispose();
    return fits;
  }

  // The span's style goes on the Text itself, where the default style is
  // merged under it as for any other line.
  Widget _text(TextSpan span) => CutText.rich(
    TextSpan(children: span.children),
    style: span.style,
    maxLines: maxLines,
    strutStyle: strut,
    // This widget's own tip says the whole sentence.
    tip: false,
  );

  @override
  Widget build(BuildContext context) {
    if (!tip && spans.length == 1) return _text(spans.single);
    return LayoutBuilder(
      builder: (context, box) {
        var at = 0;
        var fits = _fits(context, spans.first, box.maxWidth);
        while (!fits && at < spans.length - 1) {
          fits = _fits(context, spans[++at], box.maxWidth);
        }
        final text = _text(spans[at]);
        return tip && (at > 0 || !fits)
            ? Tip(message: spans.first.toPlainText(), child: text)
            : text;
      },
    );
  }
}
