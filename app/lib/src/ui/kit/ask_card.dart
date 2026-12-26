import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'box.dart';
import 'btn.dart';
import 'cut_text.dart';
import 'pill.dart';
import 'press.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// What an ask is. The first four block work and draw as needing you; a
/// review draft, an intake proposal and a pull request's failed fix are there
/// to look at.
enum AskKind {
  decision('Decision', Glyphs.arrow_branch, blocking: true),
  question('Question', Glyphs.question_circle, blocking: true),
  approval('Approval', Glyphs.lock_shield, blocking: true),
  network('Network', Glyphs.globe, blocking: true),
  review('Review draft', Glyphs.text_bubble, blocking: false),
  intake('Intake', Glyphs.tray_arrow_down, blocking: false),
  pull('Pull request', Glyphs.arrow_merge, blocking: false),

  /// A settled personal preference (ML-03): it is there to read or edit,
  /// never something waiting on an answer, so it is non-blocking.
  preference('Preference', Glyphs.checkmark_circle, blocking: false),

  /// An agent stopped at its own budget, and a person may let it continue
  /// (agent control, decision 4). It does not block work the way a question
  /// does: the work is already stopped, and nothing is waiting on the answer
  /// except the agent's next turn.
  budgetPaused('Budget', Glyphs.exclamationmark_triangle, blocking: false);

  const AskKind(this.word, this.icon, {required this.blocking});

  final String word;
  final IconData icon;

  /// Whether work waits on the answer.
  final bool blocking;
}

/// One answer an ask offers.
@immutable
class AskAction {
  const AskAction(
    this.label, {
    required this.onTap,
    this.note,
    this.primary = false,
    this.destructive = false,
    this.needsTap = false,
  });

  final String label;
  final VoidCallback? onTap;

  /// The one action drawn primary. At most one action of a card is, and it
  /// is the first; a card may have none.
  final bool primary;

  /// Irreversible or costly to undo (R7): the palette and the `a` key never
  /// run one without the confirmation its own surface gives it.
  final bool destructive;

  /// Whether a phone's full swipe must not run it: it cannot be undone and
  /// opens no form or confirmation first, so it needs its button tapped
  /// (Studio redesign D17). [destructive] is a different question: a stop
  /// opens its confirmation, so a swipe may start it, and the palette still
  /// ranks it last.
  final bool needsTap;

  /// Why an action with no [onTap] cannot be taken, drawn as its tooltip
  /// (§9). An action the app cannot perform says so rather than offering a
  /// control that would fail, as `PrCard`'s [PrActions.mergeNote] does.
  final String? note;
}

/// Where an ask is shown, which decides how much of it is drawn.
enum AskPlacement {
  /// The Inbox: everything.
  inbox,

  /// The Overview's "Needs you": the body only for a decision.
  overview,

  /// Pinned in its own thread: no source line, since you are in it.
  thread,

  /// In the detail pane: no outer border, because the pane is the border. Its
  /// title is `title` and its body is `reading`.
  detail,

  /// In the triage deck: the actions are full width and stacked, the primary
  /// first and `Sizes.touch` tall; two secondaries may share a row.
  deck,
}

/// Something waiting on the user (design-system.md §5): the only way an
/// ask is shown, the same card in the Inbox, on the Overview and pinned in
/// its thread, so answering it anywhere is one action.
///
/// A blocking ask has the `attention` border and a `warn` icon; its kind is
/// also spelled out, so it is never colour alone. The action the caller marks
/// [AskAction.primary] is drawn as the primary one (§5: at most one, and
/// first); a card may mark none.
class AskCard extends StatelessWidget {
  const AskCard({
    super.key,
    required this.kind,
    required this.title,
    this.body,
    this.detail,
    this.cause,
    required this.waiting,
    this.waitingSince,
    this.source,
    this.onOpenSource,
    required this.actions,
    this.placement = AskPlacement.inbox,
    this.showHeader = true,
    this.quiet = false,
  });

  /// Drawn without the needs-you tone: the ask is on a held item, which is not
  /// waiting on this person (§6).
  final bool quiet;

  final AskKind kind;

  /// The question itself; for an approval, the command to approve.
  final String title;

  /// The context the answer needs.
  final String? body;

  /// What kind of cause the ask is about, drawn as a `Pill` beside the wait:
  /// "environment", "model", "conflict" (factory decision cards R3). Null
  /// draws no pill.
  final String? cause;

  /// What the answer is read against, when a paragraph of [body] cannot carry
  /// it: a stopped item's open findings, for instance. It sits between the
  /// context and the actions, so a person sees what they are answering before
  /// they answer (§5).
  final Widget? detail;

  /// How long it has waited, short and relative: "12m".
  final String waiting;

  /// The exact time it was asked, for the tooltip on [waiting] (§8).
  final String? waitingSince;

  /// Where it came from: "marshal › Reliable session recovery".
  final String? source;
  final VoidCallback? onOpenSource;

  final List<AskAction> actions;
  final AskPlacement placement;

  /// Whether the kind, source and wait line and the title are drawn. A
  /// detail pane that already names the ask in its own header leaves them
  /// out, so the title is not drawn twice; the context, the detail and the
  /// actions remain. Only [AskPlacement.detail] honours it.
  final bool showHeader;

  @override
  Widget build(BuildContext context) {
    // §5: at most one action is primary, and it is the first.
    assert(
      actions.indexed.every((entry) => !entry.$2.primary || entry.$1 == 0),
      'At most one action of a card is primary, and it is the first.',
    );
    final e = Ember.of(context);
    final ink = kind.blocking && !quiet ? e.warn : e.muted;
    final source = placement == AskPlacement.thread ? null : this.source;
    final inDetail = placement == AskPlacement.detail;
    final inDeck = placement == AskPlacement.deck;
    final showBody =
        body != null &&
        (placement != AskPlacement.overview || kind == AskKind.decision);

    final header = showHeader || !inDetail;
    final content = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (header) ...[
          // The wait sits at the right end of the line, and drops to its
          // own line when the kind and the source leave it no room.
          Wrap(
            alignment: WrapAlignment.spaceBetween,
            crossAxisAlignment: WrapCrossAlignment.center,
            spacing: Space.s12,
            runSpacing: Space.s4,
            children: [
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(kind.icon, size: Sizes.iconRow, color: ink),
                  const SizedBox(width: Space.s6),
                  Text(kind.word, style: e.caption.tint(ink)),
                  if (source != null) ...[
                    const SizedBox(width: Space.s6),
                    Text('·', style: e.caption.tint(e.muted)),
                    const SizedBox(width: Space.s6),
                    Flexible(
                      child: Press(
                        onTap: onOpenSource,
                        builder: (context, state) => CutText(
                          source,
                          maxLines: 1,
                          style: e.small.tint(state.hovered ? e.fg : e.muted),
                        ),
                      ),
                    ),
                  ],
                ],
              ),
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  if (cause != null) ...[
                    Pill(cause!),
                    const SizedBox(width: Space.s8),
                  ],
                  _since(
                    Text('waiting $waiting', style: e.monoSmall.tint(e.muted)),
                  ),
                ],
              ),
            ],
          ),
          const SizedBox(height: Space.s8),
          Text(
            title,
            style: kind == AskKind.approval
                ? e.mono
                : inDetail
                ? e.title
                : e.strong,
          ),
        ],
        if (showBody) ...[
          if (header) const SizedBox(height: Space.s4),
          Text(body!, style: inDetail ? e.reading : e.small.tint(e.muted)),
        ],
        if (detail != null) ...[const SizedBox(height: Space.s12), detail!],
        if (header || showBody || detail != null)
          const SizedBox(height: Space.s12),
        if (inDeck)
          ..._deckActions()
        else
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [for (final action in actions) _action(action)],
          ),
      ],
    );

    if (inDetail) return content;
    return Box(
      tone: kind.blocking && !quiet ? BoxTone.attention : BoxTone.plain,
      // Stretched so the meta row below takes the card's width: its wait sits
      // at the right end rather than reading as part of the source (§5).
      child: content,
    );
  }

  /// The deck's actions: full width and stacked, the primary first and
  /// `Sizes.touch` tall; two secondaries may share a row.
  List<Widget> _deckActions() {
    final rows = <Widget>[];
    final rest = <AskAction>[];
    for (final action in actions) {
      if (action.primary) {
        rows.add(_deckAction(action, primary: true));
      } else {
        rest.add(action);
      }
    }
    for (var i = 0; i < rest.length; i += 2) {
      if (i + 1 < rest.length) {
        rows.add(
          Row(
            children: [
              Expanded(child: _deckAction(rest[i], primary: false)),
              const SizedBox(width: Space.s8),
              Expanded(child: _deckAction(rest[i + 1], primary: false)),
            ],
          ),
        );
      } else {
        rows.add(_deckAction(rest[i], primary: false));
      }
    }
    return [
      for (var i = 0; i < rows.length; i++) ...[
        if (i > 0) const SizedBox(height: Space.s8),
        rows[i],
      ],
    ];
  }

  Widget _deckAction(AskAction action, {required bool primary}) {
    final reason = action.onTap == null ? action.note : null;
    final button = primary
        ? Btn.primary(
            action.label,
            expand: true,
            onTap: action.onTap,
            reason: reason,
          )
        : Btn(action.label, expand: true, onTap: action.onTap, reason: reason);
    final note = action.onTap == null ? null : action.note;
    return note == null ? button : Tip(message: note, child: button);
  }

  /// One action: primary when the caller marks it, and disabled with its
  /// reason when it has no callback but says why (§7, §9).
  Widget _action(AskAction action) {
    final reason = action.onTap == null ? action.note : null;
    final button = action.primary
        ? Btn.primary(action.label, onTap: action.onTap, reason: reason)
        : Btn(action.label, onTap: action.onTap, reason: reason);
    final note = action.onTap == null ? null : action.note;
    return note == null ? button : Tip(message: note, child: button);
  }

  Widget _since(Widget child) {
    final since = waitingSince;
    return since == null ? child : Tip(message: since, child: child);
  }
}
