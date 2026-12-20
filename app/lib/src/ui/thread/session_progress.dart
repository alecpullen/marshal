import '../../model/session_overview.dart';
import '../kit/kit.dart';
import 'work_plan.dart';

/// A thread's compact step and activity strip above its composer (design.md
/// D4).
///
/// It is independent of the inspector: the strip draws inside the conversation
/// whatever the dock's width, so the active step, the running count and what
/// waits on the person stay in reach without opening the panel (D3). Its rows
/// are in the design's order of importance:
///
/// 1. what needs action — a request the transcript pins for the person;
/// 2. connectivity — a session this screen cannot reach now;
/// 3. current work — the active step's ordinal, the running count, the plan;
/// 4. an explicit wait — only when the session reports one, because running
///    children alone never prove the parent waits.
///
/// Idle activity is hidden: with nothing to say the strip draws nothing at
/// all. The step ordinal is the step in progress, never the completed count,
/// which the plan itself draws. The model, provider, mode, elapsed time and
/// attached terminal state stay where the evidence for them is — the composer
/// and the Overview panel — rather than being guessed here.
class SessionProgress extends StatelessWidget {
  const SessionProgress({
    super.key,
    required this.overview,
    this.pending = 0,
    this.connection,
    this.waiting,
    this.showPlan = true,
    this.showCount = true,
    this.compact = false,
    this.session,
    this.onOpenPlan,
    this.onOpenSubagents,
    this.onOpenTask,
  });

  /// The plan, children and context the conversation's own stack reports.
  final SessionOverview overview;

  /// How many requests wait on the person now: the approvals the transcript
  /// pins. A budget pause has its own banner above the field and is never
  /// counted here.
  final int pending;

  /// The words a connection that is not live reports, or null while it is
  /// live. It outranks the current work: a person who cannot reach the
  /// session needs that before what it last said.
  final String? connection;

  /// The session's own reported wait, in words, or null when it reports
  /// none.
  final String? waiting;

  /// Whether this strip draws the plan and the step ordinal that opens it.
  /// False where the Overview panel is showing the plan already — a desk's
  /// docked column — so the plan is never drawn twice.
  final bool showPlan;

  /// Whether this strip draws the running count and its path to the roster.
  /// False where a surface that is already showing carries them — the header
  /// on a desk with the dock closed, or the Overview panel on a phone — so
  /// the count is never drawn twice.
  final bool showCount;

  /// Whether the conversation has too little height for the strip's four-row
  /// plan window and meter: a phone held sideways leaves the whole thread
  /// under 300 points, so the strip keeps one line — the active step — and
  /// leaves the rest to the conversation above it and the overview panel.
  /// The screen passes it from the conversation's own height, so a strip
  /// pumped alone in a test is never compact by accident.
  final bool compact;

  /// The session this strip's plan belongs to: another one resets the
  /// person's expansion of the plan.
  final Object? session;

  /// Opens the plan, from the step ordinal. Null leaves the ordinal a fact.
  final VoidCallback? onOpenPlan;

  /// Opens the roster, from the running count. Null leaves the count a fact.
  final VoidCallback? onOpenSubagents;

  /// Opens the first recorded beat of a plan step's ref. Null leaves a step
  /// with no recorded beat plain text.
  final void Function(String ref)? onOpenTask;

  /// The active step's ordinal and the plan's total, such as `Step 2 of 9`, or
  /// null when no step is in progress: a pending-only list, a completed list,
  /// a summary-only source with no index, and every plan-less thread.
  String? get _ordinal {
    final index = overview.activeIndex;
    final total = overview.total;
    if (index == null || index < 0 || total <= 0) return null;
    if (index >= total) return null;
    return 'Step ${index + 1} of $total';
  }

  /// A count in words: the unit is chosen from the value as it is written,
  /// rounded to one decimal, so a count just under a million that rounds to
  /// `1000.0k` is written as `1M` rather than as a thousand that is not
  /// there.
  String _tokens(int count) {
    if (count < 1000) return '$count';
    final thousand = (count / 100).round() / 10;
    if (thousand < 1000) {
      return thousand == thousand.roundToDouble()
          ? '${thousand.round()}k'
          : '${thousand.toStringAsFixed(1)}k';
    }
    final million = (count / 100000).round() / 10;
    return million == million.roundToDouble()
        ? '${million.round()}M'
        : '${million.toStringAsFixed(1)}M';
  }

  /// The context: the stack's own estimate and capacity when both are known,
  /// else the percentage the session reported, else nothing at all — never a
  /// meter inverted from a rounded percentage, and never a zero the evidence
  /// did not report.
  Widget? _context() {
    final estimated = overview.estimatedTokens;
    final max = overview.maxTokens;
    if (estimated != null && max != null && max > 0) {
      return Meter(
        label: 'Context',
        value: '${_tokens(estimated)} of ${_tokens(max)}',
        fraction: estimated / max,
        tooltip: '$estimated of $max tokens',
      );
    }
    final pct = overview.contextPct;
    if (pct != null) {
      return Meter(
        label: 'Context',
        value: '$pct%',
        fraction: pct / 100,
        tooltip: '$pct% used',
      );
    }
    return null;
  }

  /// One text line of the strip: two lines at the most, so a long label
  /// truncates rather than pushing the strip off a phone's width, and the
  /// tooltip carries the whole of it.
  Widget _line(Ember e, String words, Color tone, {int lines = 2}) => Tip(
    message: words,
    onTapOwned: false,
    child: Text(
      words,
      style: e.small.tint(tone),
      maxLines: lines,
      overflow: TextOverflow.ellipsis,
    ),
  );

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final rows = <Widget>[];

    // 1 · What needs action: a request the person has to answer outranks
    // everything the session is doing, and a running child is not one.
    if (pending > 0) {
      rows.add(
        _line(
          e,
          pending == 1
              ? '1 waiting for your answer'
              : '$pending waiting for your answers',
          e.warn,
        ),
      );
    }

    // 2 · Connectivity.
    final link = (connection ?? '').trim();
    if (link.isNotEmpty) rows.add(_line(e, link, e.warn));

    // 3 · Current work: the active step's ordinal and the running count,
    // each a control of its own, so the plan and the roster open apart.
    final ordinal = showPlan ? _ordinal : null;
    final running = overview.runningCount;
    final controls = <Widget>[
      if (ordinal != null)
        progressControl(e, ordinal, tip: 'Show the plan', onTap: onOpenPlan),
      if (running > 0 && showCount)
        progressControl(
          e,
          '$running running',
          tip: 'Show the subagents',
          onTap: onOpenSubagents,
          mono: true,
        ),
    ];
    if (controls.isNotEmpty) {
      rows.add(
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s6,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: controls,
        ),
      );
    }

    // 3 · The plan the session reports: the same read-only projection the
    // Overview draws, so the two never disagree. A summary-only source shows
    // its counts and label and no invented rows.
    //
    // An on-screen keyboard takes the bottom of the window, so while it is
    // open the strip keeps one line: the active step, cut to the width there
    // is and whole in its tooltip, and no four-row window and no meter —
    // the field keeps the typing room (design.md D1). A conversation with
    // too little height for the four-row window — a phone held sideways —
    // keeps the same one line, so the strip never pushes the conversation
    // out of the window it shares.
    final tight = compact || MediaQuery.viewInsetsOf(context).bottom > 0;
    if (showPlan && overview.total > 0) {
      if (tight) {
        final active = overview.active?.trim() ?? '';
        if (active.isNotEmpty) rows.add(_line(e, active, e.muted, lines: 1));
      } else {
        rows.add(
          WorkPlan(
            overview: overview,
            session: session,
            onOpenTask: onOpenTask,
          ),
        );
      }
    }

    // 4 · An explicit wait: only when the session reports one.
    final wait = (waiting ?? '').trim();
    if (wait.isNotEmpty) {
      rows.add(_line(e, wait, e.muted, lines: tight ? 1 : 2));
    }

    final meter = tight ? null : _context();
    if (meter != null) rows.add(meter);

    // Idle activity is hidden: with nothing to say the strip is nothing.
    if (rows.isEmpty) return const SizedBox.shrink();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (var i = 0; i < rows.length; i++) ...[
          if (i > 0) const SizedBox(height: Space.s6),
          rows[i],
        ],
      ],
    );
  }
}

/// One current-work control of the strip: a button when there is somewhere to
/// go, and a plain fact when there is not — never a control that does
/// nothing.
Widget progressControl(
  Ember e,
  String label, {
  required String tip,
  required VoidCallback? onTap,
  bool mono = false,
}) {
  if (onTap == null) {
    return Text(
      label,
      style: (mono ? e.monoSmall : e.small).tint(e.muted),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
    );
  }
  return Tip(
    message: tip,
    child: Btn(label, onTap: onTap),
  );
}
