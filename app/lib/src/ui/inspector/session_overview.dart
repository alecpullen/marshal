import 'dart:async';

import '../../model/child_thread_model.dart' show ChildState, childStateWords;
import '../../model/session_overview.dart';
import '../../model/thread_ref.dart' as model;
import '../kit/kit.dart';
import '../project/status.dart';
import '../thread/work_plan.dart';

/// The Overview tab (design.md D1–D3): Work plan first, then collapsible
/// Subagents and the Session's own facts.
///
/// It supplies the projection from a conversation's stack and thread,
/// independent of any Inspect request: the [overview] is built before it is
/// handed here, and nothing is fetched. Every field it draws is evidenced;
/// a missing host, route, context or attached state is left out, never
/// invented. One clock updates the elapsed time of running children and is
/// disposed with the panel; a parked or stored transcript never ticks.
class SessionOverviewPanel extends StatefulWidget {
  const SessionOverviewPanel({
    super.key,
    required this.overview,
    this.session,
    this.status,
    this.childState,
    this.terminal,
    this.onOpenTask,
    this.onOpenSubagent,
    this.now,
    this.compact = false,
  });

  /// The read-only projection from the conversation's stack and thread.
  final SessionOverview overview;

  /// The session this panel belongs to: a different one resets the person's
  /// collapse of the subagent list.
  final Object? session;

  /// The thread's own reported status, when there is one.
  final model.ThreadStatus? status;

  /// The child's own state, when this panel is showing a child's overview.
  /// The child's labelled status is shown instead of the parent's, and the
  /// parent's attached state is never borrowed for it (D1, D3, D5).
  final ChildState? childState;

  /// What the session reports is attached to it, when it reports one.
  final String? terminal;

  /// Opens the first recorded beat for a work plan step's ref.
  final void Function(String ref)? onOpenTask;

  /// Opens a readable child beside the parent: the child's own plan,
  /// messages and controls. Null leaves the row a fact.
  final void Function(int subagentId)? onOpenSubagent;

  /// What a relative age is measured against; null uses the one clock.
  final DateTime? now;

  /// Whether the work plan opens in its compact four-row window: the
  /// transcript popup and a parked transcript show the plan folded, so the
  /// transcript keeps its room and its reading place, while the Overview tab
  /// opens it expanded. A fully completed list still folds to its summary,
  /// and the way to every step stays beside the window. The other sections
  /// are unchanged.
  final bool compact;

  @override
  State<SessionOverviewPanel> createState() => _SessionOverviewPanelState();
}

class _SessionOverviewPanelState extends State<SessionOverviewPanel> {
  bool _subagentsOpen = true;
  late DateTime _now;
  Timer? _clock;

  @override
  void initState() {
    super.initState();
    _now = widget.now ?? DateTime.now();
    _syncClock();
  }

  @override
  void didUpdateWidget(SessionOverviewPanel old) {
    super.didUpdateWidget(old);
    if (old.session != widget.session) _subagentsOpen = true;
    if (old.overview != widget.overview ||
        old.now != widget.now ||
        old.session != widget.session) {
      _now = widget.now ?? DateTime.now();
      _syncClock();
    }
  }

  /// One clock for the running children's elapsed times — never for a parked
  /// or stored transcript — and only while a running child reported a start.
  void _syncClock() {
    _clock?.cancel();
    _clock = null;
    if (widget.now != null || widget.overview.historical) return;
    final running = widget.overview.children.any(
      (child) =>
          child.running && child.startedAt != null && child.elapsed == null,
    );
    if (!running) return;
    _clock = Timer.periodic(const Duration(seconds: 1), (_) {
      if (!mounted) return;
      setState(() => _now = DateTime.now());
    });
  }

  @override
  void dispose() {
    _clock?.cancel();
    super.dispose();
  }

  Status _statusOf(SessionChild child) => switch (child.status) {
    'running' => Status.running,
    'done' => Status.ready,
    'failed' => Status.failed,
    _ => Status.idle,
  };

  /// The labelled status: a status this build knows keeps its word, and any
  /// other reported status is shown as it was reported, never as success.
  String _statusWord(SessionChild child) => switch (child.status) {
    'running' => 'Running',
    'done' => 'Done',
    'failed' => 'Failed',
    _ => child.status.trim().isEmpty ? 'Unknown' : child.status,
  };

  String _durationWords(Duration span) {
    if (span.inSeconds < 1) return '${span.inMilliseconds}ms';
    if (span.inSeconds < 60) return '${span.inSeconds}s';
    if (span.inHours < 1) {
      final seconds = span.inSeconds.remainder(60);
      return seconds == 0
          ? '${span.inMinutes}m'
          : '${span.inMinutes}m ${seconds}s';
    }
    final minutes = span.inMinutes.remainder(60);
    return minutes == 0 ? '${span.inHours}h' : '${span.inHours}h ${minutes}m';
  }

  /// How long the child ran, from its reported duration, else — while it is
  /// live and running — from its documented start against the one clock. A
  /// parked transcript never derives an elapsed time from a clock.
  String? _elapsedOf(SessionChild child) {
    final elapsed = child.elapsed;
    if (elapsed != null) return _durationWords(elapsed);
    if (widget.overview.historical || !child.running) return null;
    final started = child.startedAt;
    if (started == null) return null;
    final span = _now.difference(started);
    if (span.isNegative) return null;
    return _durationWords(span);
  }

  /// The model and provider the evidence names, else its preset; null when
  /// none was reported.
  String? _route(String? model, String? provider, String? preset) {
    final name = model?.trim() ?? '';
    final served = provider?.trim() ?? '';
    if (name.isNotEmpty) {
      return served.isEmpty ? name : '$name · $served';
    }
    final chosen = preset?.trim() ?? '';
    return chosen.isEmpty ? null : chosen;
  }

  String _tokens(int count) {
    if (count >= 1000000) {
      final million = count / 1000000;
      return million == million.roundToDouble()
          ? '${million.round()}M'
          : '${million.toStringAsFixed(1)}M';
    }
    if (count >= 1000) {
      final thousand = count / 1000;
      return thousand == thousand.roundToDouble()
          ? '${thousand.round()}k'
          : '${thousand.toStringAsFixed(1)}k';
    }
    return '$count';
  }

  @override
  Widget build(BuildContext context) {
    final overview = widget.overview;
    final sections = <Widget>[];

    if (overview.total > 0) {
      sections.add(
        WorkPlan(
          overview: overview,
          session: widget.session,
          onOpenTask: widget.onOpenTask,
          expanded: !widget.compact,
        ),
      );
      sections.add(const SizedBox(height: Space.s16));
      sections.add(const Hairline());
      sections.add(const SizedBox(height: Space.s16));
    }

    // A saved transcript that had no subagents has none to come, so it draws
    // no empty block.
    if (!overview.historical || overview.children.isNotEmpty) {
      sections.add(_subagents(context));
      sections.add(const SizedBox(height: Space.s16));
      sections.add(const Hairline());
      sections.add(const SizedBox(height: Space.s16));
    }
    sections.add(_session(context));

    return ListView(
      padding: const EdgeInsets.all(Space.s16),
      children: sections,
    );
  }

  /// The team at session level, never bound to a step by prose, timing or
  /// position. The running count and a path to the list stay visible when
  /// the list is folded away.
  Widget _subagents(BuildContext context) {
    final e = Ember.of(context);
    final children = _orderedSubagents(widget.overview.children);
    final open = _subagentsOpen;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Label(
          'Subagents',
          count: children.length,
          link: LabelLink(
            open ? 'Hide' : 'Show',
            onTap: () => setState(() => _subagentsOpen = !_subagentsOpen),
          ),
        ),
        const SizedBox(height: Space.s4),
        Text(
          '${widget.overview.runningCount} running',
          style: e.monoSmall.tint(e.muted),
        ),
        if (open) ...[
          const SizedBox(height: Space.s8),
          if (children.isEmpty)
            Text('No subagents here.', style: e.small.tint(e.muted))
          else
            for (final child in children)
              Padding(
                padding: const EdgeInsets.only(bottom: Space.s8),
                child: _child(context, child),
              ),
        ],
      ],
    );
  }

  /// The team in its attention, running and terminal sections, keeping the
  /// evidence's stable order inside each (D3). A failed or needs-you child
  /// is never left after finished children.
  List<SessionChild> _orderedSubagents(List<SessionChild> children) {
    final attention = <SessionChild>[];
    final running = <SessionChild>[];
    final terminal = <SessionChild>[];
    for (final child in children) {
      if (child.needsAttention) {
        attention.add(child);
      } else if (child.running) {
        running.add(child);
      } else {
        terminal.add(child);
      }
    }
    return [...attention, ...running, ...terminal];
  }

  /// One child: its ID, assignment, labelled status, latest narration or
  /// current tool, elapsed time, route and its report or failure, each only
  /// when the evidence reported it.
  Widget _child(BuildContext context, SessionChild child) {
    final e = Ember.of(context);
    final status = _statusOf(child);
    final words = _statusWord(child);
    final elapsed = _elapsedOf(child);
    final route = _route(child.model, child.provider, null);
    final headline = child.headline.trim();
    final failure = child.failure?.trim() ?? '';
    final report = child.report?.trim() ?? '';
    // A child that can be read beside the parent opens, and so does one whose
    // recorded report can be read where there is no live drill to open (D3):
    // report access is independent of drill access. A parked or stored
    // transcript answers no action (D3, D5), and a child whose evidence
    // offers neither stays a status-only row rather than a control that
    // cannot do anything.
    final recorded = report.isNotEmpty || failure.isNotEmpty;
    final open =
        !widget.overview.historical &&
        (child.drillable || recorded) &&
        widget.onOpenSubagent != null;

    final body = Padding(
      padding: const EdgeInsets.all(Space.s12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Dot(status, tooltip: words),
              const SizedBox(width: Space.s8),
              Expanded(
                child: Text(
                  child.label,
                  style: e.bodyStrong,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                ),
              ),
              const SizedBox(width: Space.s8),
              Text('#${child.id}', style: e.monoSmall.tint(e.muted)),
            ],
          ),
          const SizedBox(height: Space.s4),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s4,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Text(words, style: e.small.tint(e.muted)),
              if (elapsed != null)
                Text(elapsed, style: e.monoSmall.tint(e.muted)),
              if (route != null) Text(route, style: e.monoSmall.tint(e.muted)),
            ],
          ),
          if (headline.isNotEmpty) ...[
            const SizedBox(height: Space.s4),
            Text(headline, style: e.small),
          ],
          if (failure.isNotEmpty) ...[
            const SizedBox(height: Space.s4),
            Text(failure, style: e.small.tint(e.err)),
          ] else if (report.isNotEmpty) ...[
            const SizedBox(height: Space.s4),
            Text(report, style: e.small.tint(e.muted)),
          ],
        ],
      ),
    );

    return Surface(
      level: SurfaceLevel.card,
      bordered: false,
      radius: Radii.control,
      padding: EdgeInsets.zero,
      onTap: open ? () => widget.onOpenSubagent!(child.id) : null,
      child: body,
    );
  }

  /// The Session's own facts: its labelled status, host, route, context,
  /// attached state and whether it is a parked transcript, each only when
  /// known.
  Widget _session(BuildContext context) {
    final e = Ember.of(context);
    final overview = widget.overview;
    final status = widget.status;
    final facts = <Widget>[];
    final rows = <RowItem>[];

    final host = overview.host.trim();
    if (host.isNotEmpty) {
      rows.add(
        RowItem(
          name: 'Host',
          description: 'The host whose fleet reported it',
          value: host,
          mono: true,
        ),
      );
    }
    final agent = overview.agent?.trim() ?? '';
    if (agent.isNotEmpty) {
      rows.add(
        RowItem(
          name: 'Agent',
          description: 'The agent that answers, and its model',
          value: [agent, ?overview.model, ?overview.effort].join(' · '),
          mono: true,
        ),
      );
    } else {
      final route = _route(overview.model, overview.provider, overview.preset);
      if (route != null) {
        rows.add(
          RowItem(
            name: 'Route',
            description: 'The model and provider it answers on',
            value: route,
            mono: true,
          ),
        );
      }
    }
    final terminal = widget.terminal?.trim() ?? '';
    if (terminal.isNotEmpty) {
      rows.add(
        RowItem(
          name: 'Attached',
          description: 'What it reports is attached to this agent',
          value: terminal,
        ),
      );
    }
    if (overview.historical) {
      rows.add(
        const RowItem(
          name: 'Transcript',
          description: 'A parked or stored transcript is not live work',
          value: 'Parked',
        ),
      );
    }

    final childState = widget.childState;
    if (childState != null) {
      final words = childStateWords(childState);
      final kit = switch (childState) {
        ChildState.running => Status.running,
        ChildState.stopping => Status.running,
        ChildState.finished => Status.ready,
        ChildState.failed => Status.failed,
      };
      facts.add(
        Row(
          children: [
            Dot(kit, tooltip: words),
            const SizedBox(width: Space.s8),
            Text(words, style: e.body),
          ],
        ),
      );
      facts.add(const SizedBox(height: Space.s8));
    } else if (status != null) {
      final kit = threadStatusOf(status);
      facts.add(
        Row(
          children: [
            Dot(kit, tooltip: kit.word),
            const SizedBox(width: Space.s8),
            Text(kit.word, style: e.body),
          ],
        ),
      );
      facts.add(const SizedBox(height: Space.s8));
    }
    if (rows.isNotEmpty) {
      facts.add(Rows(rows));
      facts.add(const SizedBox(height: Space.s12));
    }

    final estimated = overview.estimatedTokens;
    final max = overview.maxTokens;
    final pct = overview.contextPct;
    if (estimated != null && max != null && max > 0) {
      facts.add(
        Meter(
          label: 'Context',
          value: '${_tokens(estimated)} of ${_tokens(max)}',
          fraction: estimated / max,
          tooltip: '$estimated of $max tokens',
        ),
      );
    } else if (pct != null) {
      facts.add(
        Meter(
          label: 'Context',
          value: '$pct%',
          fraction: pct / 100,
          tooltip: '$pct% used',
        ),
      );
    }

    if (facts.isEmpty) {
      facts.add(
        Text('No details were reported.', style: e.small.tint(e.muted)),
      );
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const Label('Details'),
        const SizedBox(height: Space.s8),
        ...facts,
      ],
    );
  }
}
