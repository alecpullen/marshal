import '../../model/floor_timeline_model.dart';
import '../kit/kit.dart';

/// The Floor's Timeline view (floor-attention D8): every open item, and those
/// merged in the range, as rows on one time axis, grouped by programme.
///
/// It draws what [floorTimelineRows] worked out and what the bridge served;
/// it reads nothing itself and infers no span from the gap between two
/// timestamps. The range is the only control over the time scale: a track
/// never scrolls sideways, so the page cannot either (D10).
class FloorTimeline extends StatelessWidget {
  const FloorTimeline({
    super.key,
    required this.groups,
    required this.range,
    required this.now,
    this.state,
    this.stateDetail,
    this.staleAge,
    this.onRange,
    this.onRetry,
    this.onNewWorkOrder,
    this.host,
    this.showRange = true,
  });

  /// Whether the timeline draws its own range control. The factory view puts
  /// the same control at the right of its heading and passes false.
  final bool showRange;

  /// One group per programme, in the attention list's own order, each with its
  /// rows — including an item whose timeline has not arrived, whose row is
  /// drawn empty rather than added late.
  final List<(String programme, List<FloorTimelineRow> rows)> groups;

  /// The window every track is drawn over.
  final FloorRange range;

  /// What "now" means to this drawing: the right edge of the axis, and the end
  /// of every open span.
  final DateTime now;

  /// The timeline read's state: loading, empty, stale, error, unavailable or
  /// unauthorized. Null draws the timeline.
  final StateKind? state;

  /// The state's words: what failed, or that there is nothing to draw.
  final String? stateDetail;

  /// How old the read is, when it is stale.
  final String? staleAge;

  /// Chooses the window. Null leaves the control inert, as a caller that keeps
  /// no preference does.
  final void Function(FloorRange range)? onRange;

  /// Reads the timelines again.
  final VoidCallback? onRetry;

  /// Opens the new-work-item sheet from the empty state. Null leaves the empty
  /// state without a way to fill it.
  final VoidCallback? onNewWorkOrder;

  /// The host the read failed on, named by the unavailable state.
  final String? host;

  @override
  Widget build(BuildContext context) {
    final state = this.state;
    // A caller that has no rows to draw and no state to name them with is an
    // empty floor, not a timeline of nothing: a bare axis with no words would
    // ask the person to fill it in without saying so.
    if (state == null && groups.isEmpty) return _empty();
    if (state == null || state == StateKind.stale) return _timeline(context);
    return switch (state) {
      StateKind.empty => _empty(),
      StateKind.loading => const StateMessage.loading(
        shape: LoadingShape.rows,
        lines: 4,
      ),
      StateKind.error => StateMessage.error(
        message: stateDetail ?? 'The timelines could not be read.',
        retry: StateAction('Try again', onTap: onRetry ?? () {}),
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: host ?? 'This host',
        lastSeen: staleAge,
        action: onRetry != null
            ? StateAction('Try again', onTap: onRetry!)
            : null,
      ),
      StateKind.unauthorized => StateMessage.unauthorized(host: host),
      StateKind.planned => const StateMessage.planned(
        name: 'Timeline',
        note: 'Not built yet.',
      ),
      // Handled above: the timeline is drawn, marked with how old it is.
      StateKind.stale => const SizedBox.shrink(),
    };
  }

  /// The empty state. Its one action adapts the way the list's empty body
  /// does: a Floor with no new-work-item sheet offers a retry, and a button
  /// that can do nothing is never drawn over a null callback.
  Widget _empty() => StateMessage.empty(
    message: stateDetail ?? 'Nothing to trace yet.',
    action: StateAction(
      onNewWorkOrder != null ? 'New work item' : 'Try again',
      onTap: onNewWorkOrder ?? onRetry ?? () {},
    ),
  );

  Widget _timeline(BuildContext context) {
    final e = Ember.of(context);
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final since = floorRangeSince(range, now);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (state == StateKind.stale)
          Padding(
            padding: const EdgeInsets.only(bottom: Space.s12),
            child: StateMessage.stale(
              age: staleAge ?? '1m',
              detail: stateDetail,
            ),
          ),
        if (showRange) ...[
          _rangeControl(context),
          const SizedBox(height: Space.s12),
        ],
        _axis(e, since, narrow: narrow),
        const SizedBox(height: Space.s8),
        for (final (programme, rows) in groups) ...[
          const SizedBox(height: Space.s12),
          Label(programme, count: rows.length),
          const SizedBox(height: Space.s4),
          for (final row in rows)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s8),
              child: _row(context, row, since, narrow: narrow),
            ),
        ],
        const SizedBox(height: Space.s8),
        _legend(e),
      ],
    );
  }

  /// The one control over the time scale (D8): three segments, each a full
  /// touch target below `Layout.narrow`.
  Widget _rangeControl(BuildContext context) {
    return Wrap(
      spacing: Space.s8,
      runSpacing: Space.s8,
      children: [
        for (final value in FloorRange.values)
          _segment(context, value, chosen: value == range),
      ],
    );
  }

  Widget _segment(
    BuildContext context,
    FloorRange value, {
    required bool chosen,
  }) {
    final label = floorRangeWords(value);
    final onTap = onRange == null ? null : () => onRange!(value);
    final button = chosen
        ? Btn.primary(label, onTap: onTap)
        : Btn(label, onTap: onTap);
    // Below `Layout.narrow` every segment is a full touch target (D10); above
    // it the button's own control height is the target.
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    return narrow
        ? SizedBox(height: Sizes.touch, child: button)
        : Align(alignment: Alignment.centerLeft, child: button);
  }

  /// The axis: where the window starts, its middle, and where now is. Below
  /// `Layout.narrow` the middle is dropped, so the two labels the person needs
  /// still fit at a doubled text scale (D10).
  Widget _axis(Ember e, DateTime since, {required bool narrow}) {
    final style = e.monoSmall.tint(e.muted);
    final middle = since.add(now.difference(since) ~/ 2);
    return Row(
      children: [
        Text(_clock(since), maxLines: 1, style: style),
        // Something must take the slack in either branch, or "now" packs
        // against the start of the axis and labels its left edge while every
        // track's now line is at the right one.
        if (narrow)
          const Spacer()
        else
          Expanded(
            child: Center(
              child: Text(_clock(middle), maxLines: 1, style: style),
            ),
          ),
        const SizedBox(width: Space.s8),
        Text('now', maxLines: 1, style: style.tint(e.accent)),
      ],
    );
  }

  /// One item's row. At and above `Layout.narrow` the title sits in a column
  /// beside its track; below it, the title takes a line of its own and the
  /// track runs the full width, because a track squeezed beside a title says
  /// nothing at 390 (D10). Nothing scrolls sideways either way.
  Widget _row(
    BuildContext context,
    FloorTimelineRow row,
    DateTime since, {
    required bool narrow,
  }) {
    final track = TimeTrack(
      since: since,
      until: now,
      spans: row.spans,
      now: now,
    );
    if (narrow) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          ConstrainedBox(
            constraints: const BoxConstraints(minHeight: Sizes.touch),
            child: _title(context, row),
          ),
          const SizedBox(height: Space.s4),
          track,
        ],
      );
    }
    return Row(
      children: [
        Expanded(flex: 2, child: _title(context, row)),
        const SizedBox(width: Space.s12),
        Expanded(flex: 3, child: track),
      ],
    );
  }

  /// The item's title: its short name, ellipsised rather than wrapped, with
  /// the full title in its tip, and a tap that opens the item (D5). A
  /// `Surface` with no padding is the kit's row: it owns the hover fill, the
  /// pointer cursor and the focus ring the title answers to.
  Widget _title(BuildContext context, FloorTimelineRow row) {
    final e = Ember.of(context);
    final title = row.order.item.title.trim().isEmpty
        ? row.order.code
        : row.order.item.title.trim();
    return Surface.flush(
      level: SurfaceLevel.bg,
      bordered: false,
      radius: Radii.bar,
      onTap: row.onTap,
      child: Align(
        alignment: Alignment.centerLeft,
        // CutText carries the full title while it is cut; a title that fits
        // repeats nothing (T1, §9).
        child: CutText(title, maxLines: 2, style: e.bodyStrong),
      ),
    );
  }

  /// What the colours mean, in the same words a span's tip uses. The two kinds
  /// that are hatched as well as coloured — a person's wait and a lost stretch
  /// (design-system §10) — carry their own words, so the legend never relies on
  /// hue alone.
  Widget _legend(Ember e) => Wrap(
    spacing: Space.s12,
    runSpacing: Space.s4,
    children: [
      for (final (words, style) in [
        ('Working', e.active),
        ('Reviewing', e.fg),
        ('Checks', e.muted),
        ('Waiting on you', e.warn),
        ('Lost', e.err),
        ('Queued', e.faint),
      ])
        Text(words, style: e.monoSmall.tint(style)),
    ],
  );

  static String _clock(DateTime at) {
    String two(int value) => value.toString().padLeft(2, '0');
    final local = at.toLocal();
    return '${two(local.hour)}:${two(local.minute)}';
  }
}
