import '../../model/session_overview.dart';
import '../../model/stack_store.dart' show WireTask;
import '../kit/kit.dart';

/// How many steps the compact window shows around the active one.
const _window = 4;

/// How many steps a short plan draws one segment for; a longer list draws a
/// compact bar instead, so segments never crowd the width.
const _shortList = 12;

/// The conversation's read-only work plan (design.md D2): the todo list the
/// agent reports, distinct from a submitted Factory plan.
///
/// It draws the words first, the completed count, the segmented progress, a
/// four-row window around the active step and the way to see every step. In
/// the inspector it opens expanded with wrapped text, per-step timing and
/// links into each step's first recorded beat. A plan that is absent or
/// cleared draws nothing, a pending-only list says "Next" and a fully
/// completed list folds to one expandable summary. Expansion is the person's
/// and survives updates of the same session, resetting on another session.
class WorkPlan extends StatefulWidget {
  const WorkPlan({
    super.key,
    required this.overview,
    this.onOpenTask,
    this.session,
    this.expanded = false,
    this.runningCount,
    this.onShowSubagents,
  });

  /// The projected plan, from the session's stack or its thread summary.
  final SessionOverview overview;

  /// Opens the first recorded beat for a task's original ref (its record's
  /// `ref`). A task with no ref, or a plan given no callback, is plain text.
  final void Function(String ref)? onOpenTask;

  /// The session this plan belongs to: a different one resets the person's
  /// expansion.
  final Object? session;

  /// How many subagents are running, shown beside the way to view every
  /// step when this plan is compact and the inspector panel is not visible
  /// (D3). Null leaves the plan without it.
  final int? runningCount;

  /// Opens the subagents list. Null leaves the count a fact.
  final VoidCallback? onShowSubagents;

  /// Whether the inspector opens the plan expanded. A fully completed plan
  /// still folds to its summary until the person opens it.
  final bool expanded;

  @override
  State<WorkPlan> createState() => _WorkPlanState();
}

class _WorkPlanState extends State<WorkPlan> {
  late bool _expanded;
  bool _manual = false;

  bool get _completed =>
      widget.overview.total > 0 &&
      widget.overview.done >= widget.overview.total;

  @override
  void initState() {
    super.initState();
    _expanded = widget.expanded && !_completed;
  }

  @override
  void didUpdateWidget(WorkPlan old) {
    super.didUpdateWidget(old);
    if (widget.session != old.session) {
      _manual = false;
      _expanded = widget.expanded && !_completed;
      return;
    }
    // Preserve the person's manual expansion across updates; a completed
    // list folds automatically when they never chose to open it.
    if (_manual) return;
    if (_completed) {
      _expanded = false;
    } else if (widget.expanded != old.expanded) {
      _expanded = widget.expanded;
    }
  }

  void _toggle() {
    setState(() {
      _manual = true;
      _expanded = !_expanded;
    });
  }

  int _atLeast(int value, int min) => value < min ? min : value;
  int _atMost(int value, int max) => value > max ? max : value;

  /// The rows the compact window shows, or every step when expanded.
  List<WireTask> _visible(List<WireTask> tasks) {
    if (_expanded) return tasks;
    if (tasks.isEmpty || _completed) return const <WireTask>[];
    final active = widget.overview.activeIndex;
    final anchor = active == null ? widget.overview.done : active - 1;
    final lastStart = _atLeast(tasks.length - _window, 0);
    final start = _atMost(_atLeast(anchor, 0), lastStart);
    final end = _atMost(start + _window, tasks.length);
    return tasks.sublist(start, end);
  }

  /// The right colour for the one segment in progress.
  Status _statusOf(SessionOverview overview) {
    final index = overview.activeIndex;
    if (index == null || index < 0 || index >= overview.tasks.length) {
      return Status.idle;
    }
    return switch (overview.tasks[index].status) {
      'in_progress' => Status.running,
      'failed' => Status.failed,
      'needs_you' || 'needsYou' => Status.needsYou,
      _ => Status.idle,
    };
  }

  /// The words a step's status carries besides its mark, or null for the
  /// check and open circle that mark done and pending on their own.
  String? _statusWords(WireTask task) {
    if (task.status == 'in_progress') return 'In progress';
    if (task.status == 'completed' || task.status == 'pending') return null;
    final status = task.status.trim();
    return status.isEmpty ? 'Unknown' : status;
  }

  /// The mark a step's status takes: a check for done, the labelled active
  /// dot for in progress, an open circle for pending and explicit words for
  /// any other reported status.
  Widget _mark(WireTask task) {
    final e = Ember.of(context);
    switch (task.status) {
      case 'completed':
        return Icon(Glyphs.checkmark, size: Sizes.iconRow, color: e.ok);
      case 'in_progress':
        return const Dot(Status.running, tooltip: 'In progress');
      case 'pending':
        return Icon(Glyphs.circle, size: Sizes.iconRow, color: e.faint);
      default:
        return Icon(
          Glyphs.question_circle,
          size: Sizes.iconRow,
          color: e.muted,
        );
    }
  }

  /// How long the step was reported worked on, e.g. "2.5s", or null when the
  /// task reported neither working time nor both its timestamps.
  String? _timing(WireTask task) {
    final work = task.workMs;
    if (work != null && work >= 0) return _durationMs(work);
    final started = task.startedAt;
    final ended = task.completedAt;
    if (started != null && ended != null && ended >= started) {
      return _durationMs(ended - started);
    }
    return null;
  }

  String _durationMs(int ms) {
    if (ms < 1000) return '${ms}ms';
    final seconds = ms / 1000;
    if (seconds < 60) {
      return seconds == seconds.roundToDouble()
          ? '${seconds.round()}s'
          : '${seconds.toStringAsFixed(1)}s';
    }
    if (ms < 3600000) return '${ms ~/ 60000}m';
    final hours = ms ~/ 3600000;
    final minutes = (ms % 3600000) ~/ 60000;
    return minutes == 0 ? '${hours}h' : '${hours}h ${minutes}m';
  }

  String _staleWords(Duration age) {
    if (age.inMinutes < 1) return 'now';
    if (age.inHours < 1) return '${age.inMinutes}m';
    if (age.inDays < 1) {
      final minutes = age.inMinutes.remainder(60);
      return minutes == 0 ? '${age.inHours}h' : '${age.inHours}h ${minutes}m';
    }
    return '${age.inDays}d';
  }

  Widget _step(BuildContext context, WireTask task) {
    final e = Ember.of(context);
    final active = task.status == 'in_progress';
    final words = _statusWords(task);
    final timing = _expanded ? _timing(task) : null;
    final ref = task.ref;
    final open =
        _expanded &&
        ref != null &&
        widget.onOpenTask != null &&
        widget.overview.hasBeat(ref);

    final content = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          task.content,
          style: active ? e.bodyStrong : e.body,
          maxLines: _expanded ? null : 1,
          overflow: _expanded ? null : TextOverflow.ellipsis,
        ),
        if (words != null) ...[
          const SizedBox(height: Space.s2),
          Text(words, style: e.small.tint(active ? e.active : e.muted)),
        ],
      ],
    );

    final row = Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Padding(
          padding: const EdgeInsets.only(top: Space.s2),
          child: _mark(task),
        ),
        const SizedBox(width: Space.s8),
        Expanded(child: content),
        if (timing != null) ...[
          const SizedBox(width: Space.s8),
          Text(timing, style: e.monoSmall.tint(e.muted)),
        ],
      ],
    );

    if (open) {
      return Surface(
        level: SurfaceLevel.card,
        bordered: false,
        radius: Radii.control,
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s8,
          vertical: Space.s6,
        ),
        onTap: () => widget.onOpenTask!(task.ref!),
        child: row,
      );
    }
    return Padding(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s8,
        vertical: Space.s6,
      ),
      child: row,
    );
  }

  @override
  Widget build(BuildContext context) {
    final overview = widget.overview;
    if (overview.total <= 0) return const SizedBox.shrink();

    final e = Ember.of(context);
    final tasks = overview.tasks;
    final total = overview.total;
    final done = overview.done;
    final completed = _completed;
    final short = total <= _shortList;
    final pendingOnly = overview.activeIndex == null && done < total;
    final current = overview.active;
    final children = <Widget>[];

    // The words and the completed count come first.
    if (short) {
      children.add(
        Row(
          children: [
            const Expanded(child: Label('Work plan')),
            const SizedBox(width: Space.s8),
            Text('$done of $total done', style: e.monoSmall.tint(e.muted)),
          ],
        ),
      );
      children.add(const SizedBox(height: Space.s6));
      children.add(
        Segments(done: done, total: total, status: _statusOf(overview)),
      );
    } else {
      children.add(const Label('Work plan'));
      children.add(const SizedBox(height: Space.s6));
      children.add(
        Meter(
          label: 'Steps',
          value: '$done of $total done',
          fraction: done / total,
          tooltip: '$done of $total steps done',
        ),
      );
    }

    // A stale plan is a maintenance signal and its reported age, never a
    // claim about the agent's health.
    if (overview.stale) {
      final age = overview.staleAge;
      children.add(const SizedBox(height: Space.s6));
      children.add(
        Text(
          age == null ? 'Stale plan' : 'Stale plan · ${_staleWords(age)}',
          style: e.small.tint(e.muted),
        ),
      );
    }

    if (pendingOnly && !completed) {
      children.add(const SizedBox(height: Space.s6));
      children.add(Text('Next', style: e.label.tint(e.muted)));
    }

    if (tasks.isEmpty) {
      // A summary-only source says its current label and counts; no rows are
      // invented for it.
      if (current != null) {
        children.add(const SizedBox(height: Space.s6));
        children.add(Text(current, style: e.body));
      }
    } else {
      final visible = _visible(tasks);
      if (visible.isNotEmpty) children.add(const SizedBox(height: Space.s6));
      for (final task in visible) {
        children.add(_step(context, task));
      }
      // Every step stays accessible: the compact window offers all of them,
      // and a completely folded list is one expandable summary. The
      // running count and its path to the subagents list sit beside it, so
      // the compact strip adds no row when the plan already has a footer.
      final viewAll = !_expanded && (completed || tasks.length > _window);
      final count = widget.runningCount;
      final onShow = widget.onShowSubagents;
      if (viewAll || (count != null && onShow != null)) {
        children.add(const SizedBox(height: Space.s8));
        children.add(
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s6,
            children: [
              if (viewAll) Btn('View all $total steps', onTap: _toggle),
              if (count != null && onShow != null)
                Tip(
                  message: 'Show the subagents',
                  child: Btn('$count running', onTap: onShow),
                ),
            ],
          ),
        );
      } else if (_expanded) {
        children.add(const SizedBox(height: Space.s8));
        children.add(Btn('Show fewer steps', onTap: _toggle));
      }
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: children,
    );
  }
}
