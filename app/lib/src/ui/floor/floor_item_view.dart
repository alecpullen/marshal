import 'dart:async';

import '../../model/age.dart';
import '../../model/floor_list_model.dart';
import '../../model/floor_model.dart';
import '../../model/inbox_model.dart' as model show Ask;
import '../../model/model_choices.dart';
import '../../model/work_item_model.dart';
import '../factory/item_asks.dart';
import '../factory/recovery_form.dart' show RecoveryChoice;
import '../inbox/answerable_ask.dart';
import '../kit/kit.dart';

/// The one control that turns the item into a side panel and back
/// (floor-attention D6).
const pinToSideLabel = 'Pin to side';

/// The same control, once the item is a panel: it returns the item to a modal.
const popOutLabel = 'Pop out';

/// The preference a browser keeps the pinned state under (D6).
const floorPinnedPreference = 'floor.pinned';

/// One item's time as the Floor serves it (D7): the spans of a range and the
/// totals per kind.
///
/// The read that fills it is plan 5's; until a caller passes one, the item view
/// leaves the section out rather than drawing an empty track. The Studio never
/// infers a span from history prose or from a gap between two timestamps.
@immutable
class FloorItemTimeline {
  const FloorItemTimeline({
    required this.since,
    required this.until,
    required this.spans,
    this.totals = const {},
  });

  /// The start of the range, twelve hours before [until] by default (D7).
  final DateTime since;

  /// The end of the range: now, as the read that filled it saw it.
  final DateTime until;

  final List<TimeSpanData> spans;

  /// How long each kind took over the range. A kind it names nothing for has
  /// no chip; a total of zero has none either.
  final Map<TimeSpanKind, Duration> totals;
}

/// The stages a floor item's strip draws, in the assembly line's order.
const _stageLabels = ['Plan', 'Implement', 'Checks', 'Review', 'Ready'];

/// Builds one item's view for the Floor, told how it is being shown
/// (floor-attention D5, D6).
///
/// The screen decides *where* an item opens — a modal, a pinned panel or the
/// phone's sheet — and the host supplies the store and the commands, so the
/// view itself takes no width decision and reaches for no model.
typedef FloorItemWidgetBuilder =
    Widget Function(
      FloorOrderSummary order, {
      required FloorWaitGroup status,
      required bool pinned,
      required bool twoColumns,
      required bool scrollToAsk,
      required bool showTitle,
      required void Function(String host, String id)? onOpenItem,
      VoidCallback? onTogglePin,
      VoidCallback? onClose,
    });

/// One work item, drawn in the order floor-attention D5 sets: the ask first,
/// then the stage, Now, the actions, the timeline, its needs and the latest
/// activity.
///
/// It is the same content wherever it opens — a modal, a pinned panel, or the
/// phone's full-height sheet — and it makes no width decision of its own: the
/// host says whether it is [twoColumns] and which of modal, panel or sheet it
/// is. [FloorPinButton] is the pin control, so the sheet can put it beside its
/// own Close and the panel can draw it in the item's header.
class FloorItemView extends StatefulWidget {
  const FloorItemView({
    super.key,
    required this.order,
    required this.status,
    required this.now,
    required this.pinned,
    this.onTogglePin,
    this.onClose,
    this.showTitle = true,
    this.twoColumns = false,
    this.scrollToAsk = false,
    this.timeline,
    this.itemView,
    this.models = const [],
    this.conflict,
    this.outcome,
    this.workerAsk,
    this.workerAskRole = '',
    this.onAnswerWorkerAsk,
    this.onApprove,
    this.onAnswer,
    this.onAccept,
    this.onAdoptHead,
    this.onStopWorker,
    this.onDeliveryChoice,
    this.onRetryWork,
    this.onReconcile,
    this.onComplete,
    this.onMergeAndComplete,
    this.onReopen,
    this.onProposeChange,
    this.onDropNeed,
    this.onOpenTranscript,
    this.onOpenParkedTranscript,
    this.onAttachTui,
    this.onOpenPullRequest,
    this.onOpenFullPage,
    this.onOpenItem,
    this.onSteerWorker,
    this.attachCommand,
  });

  final FloorOrderSummary order;

  /// Who has the item's next move, as plan 3's row worked it out: the header's
  /// status word and its colour come from here, never from the thread's own
  /// status.
  final FloorWaitGroup status;

  /// Whether the header draws the item's title. A sheet passes false, because
  /// its own title is the item's title and the item would say it twice.
  final bool showTitle;

  /// What a relative age is measured against.
  final DateTime now;

  /// Whether the item is drawn as a side panel rather than a modal or sheet:
  /// the pin control says Pop out instead of Pin to side.
  final bool pinned;

  /// Turns the item into a side panel, or back into a modal. Null leaves the
  /// control off — below `Layout.medium` there is no side to pin to (D6).
  final VoidCallback? onTogglePin;

  /// Closes the panel. Null in a sheet, whose own Close does it.
  final VoidCallback? onClose;

  /// Whether the item is a modal at `Layout.medium` and up: items 1–6 on the
  /// left, the latest activity on the right (D5). The host decides, from the
  /// width and from whether the item is pinned.
  final bool twoColumns;

  /// Whether to scroll to the ask once drawn: a row's action button opens the
  /// item at its ask, because the ask is what the person was told it was
  /// (D3, D10).
  final bool scrollToAsk;

  /// The item's time, when plan 5's read has filled it. Null leaves the
  /// section out.
  final FloorItemTimeline? timeline;

  /// The item as its screen draws it: the asks, the activity, the needs.
  final WorkItemView? itemView;

  final List<ModelChoice> models;

  /// The bridge's refusal of the last action, in its own words.
  final String? conflict;

  /// What a command the bridge took but that changed nothing said.
  final String? outcome;

  /// The request the item's worker is parked on, when a worker asks one.
  final model.Ask? workerAsk;

  /// The role that is asking, in words.
  final String workerAskRole;

  final AnswerAsk? onAnswerWorkerAsk;
  final Future<void> Function()? onApprove;
  final Future<void> Function(String answer)? onAnswer;
  final Future<void> Function(String reason)? onAccept;
  final Future<void> Function(String reason)? onAdoptHead;
  final Future<void> Function()? onStopWorker;
  final Future<void> Function(String choice, String brief)? onDeliveryChoice;
  final Future<void> Function(RecoveryChoice choice)? onRetryWork;
  final Future<void> Function({bool stopped})? onReconcile;
  final Future<void> Function()? onComplete;
  final Future<void> Function()? onMergeAndComplete;
  final Future<void> Function()? onReopen;
  final VoidCallback? onProposeChange;
  final Future<void> Function(String needID)? onDropNeed;

  /// Opens the worker's transcript in the existing transcript modal.
  final VoidCallback? onOpenTranscript;

  /// Opens the parked worker's stored transcript, for an item whose worker has
  /// stopped and left its session behind.
  final VoidCallback? onOpenParkedTranscript;

  final void Function(String command)? onAttachTui;

  /// Opens the item's pull request on the forge.
  final VoidCallback? onOpenPullRequest;

  /// Opens the full work item page (`/thread/<host>/<id>`), which keeps the
  /// plan, specification, settings and diff tabs (D5).
  final VoidCallback? onOpenFullPage;

  /// Opens another item in the same view: a need or a dependent (D5).
  final void Function(String host, String id)? onOpenItem;

  final Future<void> Function(String sessionId, String text)? onSteerWorker;

  /// The `marshal attach` command for the item's worker, when it has one.
  final String? attachCommand;

  @override
  State<FloorItemView> createState() => _FloorItemViewState();
}

class _FloorItemViewState extends State<FloorItemView> {
  /// The ask's own box, so a row's action button can bring it into view.
  final _askKey = GlobalKey();

  @override
  void initState() {
    super.initState();
    if (widget.scrollToAsk) _scrollToAskAfterFrame();
  }

  @override
  void didUpdateWidget(FloorItemView oldWidget) {
    super.didUpdateWidget(oldWidget);
    // Opening another item from a need asks for its ask too: the view stays the
    // same widget and only the item under it changes.
    final was = (oldWidget.order.host, oldWidget.order.item.id);
    final now = (widget.order.host, widget.order.item.id);
    if (widget.scrollToAsk && (was != now || !oldWidget.scrollToAsk)) {
      _scrollToAskAfterFrame();
    }
  }

  /// Brings the ask into view once it has been laid out. Never inside the build
  /// that found it: the box has no position until that frame is done.
  void _scrollToAskAfterFrame() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final box = _askKey.currentContext;
      if (!mounted || box == null) return;
      unawaited(
        Scrollable.ensureVisible(
          box,
          alignment: 0,
          duration: const Duration(milliseconds: 200),
        ),
      );
    });
  }

  @override
  Widget build(BuildContext context) {
    final two = widget.twoColumns;
    final activity = _activity();
    final left = <Widget>[
      ..._headerBlock(context),
      if (activity != null && !two) ...[
        const SizedBox(height: Space.s16),
        activity,
      ],
    ];
    final main = <Widget>[
      ..._asks(context),
      ..._stage(context),
      ..._now(context),
      ..._worker(context),
      ..._actions(context),
      ..._timelineBlock(context),
      ..._edges(context),
    ];
    final columns = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        ...left,
        const SizedBox(height: Space.s16),
        ...main,
      ],
    );
    if (!two || activity == null) return columns;
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Expanded(flex: 3, child: columns),
        const SizedBox(width: Space.s24),
        Expanded(flex: 2, child: activity),
      ],
    );
  }

  /// The item's own header row: the pin control and Close, when the host draws
  /// it here rather than in a sheet's title row. Null when there is neither,
  /// which is the sheet's case: its Close sits in its title and its pin beside
  /// it.
  List<Widget> _headerBlock(BuildContext context) {
    final e = Ember.of(context);
    final pin = widget.onTogglePin;
    final close = widget.onClose;
    final status = waitStatus(widget.status);
    final programme = floorProgrammeLine(widget.order);
    final title = widget.order.item.title.trim().isEmpty
        ? widget.order.code
        : widget.order.item.title.trim();
    return [
      // D5's header: the status word in its colour, the title, and the
      // programme line under it. In a sheet the title is the sheet's own, so
      // [showTitle] leaves it out here rather than saying it twice.
      Row(
        crossAxisAlignment: CrossAxisAlignment.center,
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                Row(
                  children: [
                    Dot(status, tooltip: status.word),
                    const SizedBox(width: Space.s6),
                    Expanded(
                      child: Text(
                        status.word,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: e.small.tint(_statusColour(e, widget.status)),
                      ),
                    ),
                  ],
                ),
                if (widget.showTitle && title.isNotEmpty) ...[
                  const SizedBox(height: Space.s4),
                  Text(
                    title,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: e.strong,
                  ),
                ],
                if (programme.isNotEmpty) ...[
                  const SizedBox(height: Space.s4),
                  Text(
                    programme,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: e.small.tint(e.faint),
                  ),
                ],
              ],
            ),
          ),
          if (pin != null) ...[
            const SizedBox(width: Space.s8),
            FloorPinButton(pinned: widget.pinned, onTap: pin),
          ],
          if (close != null) ...[
            const SizedBox(width: Space.s8),
            IconBtn(Glyphs.xmark, tooltip: 'Close', onTap: close),
          ],
        ],
      ),
    ];
  }

  /// The colour of the waiting party's word: the same one its dot takes, so a
  /// row and the item it opens say who has the next move the same way.
  static Color _statusColour(Ember e, FloorWaitGroup group) => switch (group) {
    FloorWaitGroup.you => e.warn,
    FloorWaitGroup.working => e.active,
    FloorWaitGroup.ready ||
    FloorWaitGroup.checks ||
    FloorWaitGroup.queued ||
    FloorWaitGroup.merged => e.muted,
  };

  /// The ask, when there is one, then anything else the item stops on (D5's
  /// first body item). It is the same `ItemAsks` the work item page draws, so
  /// answering from here answers exactly as it does there.
  List<Widget> _asks(BuildContext context) {
    final item = widget.itemView;
    final workerAsk = widget.workerAsk;
    final outcome = widget.outcome;
    final conflict = widget.conflict;
    final showItem =
        item != null &&
        (item.asks.isNotEmpty ||
            item.completionReceipt != null ||
            (conflict?.isNotEmpty ?? false) ||
            (outcome?.isNotEmpty ?? false));
    if (workerAsk == null && !showItem) return const [];
    return [
      Column(
        key: _askKey,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          if (workerAsk != null) ...[
            _workerAskCard(workerAsk),
            const SizedBox(height: Space.s16),
          ],
          if (showItem)
            ItemAsks(
              item: item,
              now: widget.now,
              conflict: widget.conflict,
              outcome: widget.outcome,
              models: widget.models,
              onApprove: widget.onApprove,
              onAnswer: widget.onAnswer,
              onAccept: widget.onAccept,
              onAdoptHead: widget.onAdoptHead,
              onStopWorker: widget.onStopWorker,
              onDeliveryChoice: widget.onDeliveryChoice,
              onRetryWork: widget.onRetryWork,
              onReconcile: widget.onReconcile,
              onComplete: widget.onComplete,
              onMergeAndComplete: widget.onMergeAndComplete,
              onReopen: widget.onReopen,
              onProposeChange: widget.onProposeChange,
              onDropNeed: widget.onDropNeed,
            ),
        ],
      ),
      const SizedBox(height: Space.s16),
    ];
  }

  /// What the item's worker is waiting on: who asks, then the inbox's own card
  /// for the request, so it is answered here as it is in the inbox.
  Widget _workerAskCard(model.Ask ask) {
    final e = Ember.of(context);
    return Column(
      key: const ValueKey('floor-item-worker-ask'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.only(left: Space.s4),
          child: Text(
            '${roleWords(widget.workerAskRole.trim())} is waiting on you',
            style: e.small.tint(e.muted),
          ),
        ),
        const SizedBox(height: Space.s4),
        AnswerableAsk(
          ask: ask,
          placement: AskPlacement.thread,
          now: widget.now,
          onAnswer: widget.onAnswerWorkerAsk,
        ),
      ],
    );
  }

  /// Where the item is, as the work item page draws it: a fact, not a control.
  List<Widget> _stage(BuildContext context) {
    final view = widget.itemView;
    return [
      StageStrip(
        labels: _stageLabels,
        current: widget.order.stage.index,
        status: waitStatus(widget.status),
        endWord: view?.endWord,
      ),
      const SizedBox(height: Space.s16),
    ];
  }

  /// Now (legibility D6), in the rows the item's own screen words.
  List<Widget> _now(BuildContext context) {
    final item = widget.order.item;
    final rows = nowOf(item, null, widget.now);
    if (rows.isEmpty) return const [];
    return [
      const Label(nowLabel),
      const SizedBox(height: Space.s4),
      Rows([
        for (final row in rows)
          RowItem(
            name: row.name,
            description: row.description,
            value: row.value,
          ),
      ]),
      const SizedBox(height: Space.s16),
    ];
  }

  /// The held step or stopped node, when the floor's own read named one: what
  /// the inspector drew as a card, kept because it is the one place the item
  /// says a daemon update is holding it.
  List<Widget> _worker(BuildContext context) {
    final e = Ember.of(context);
    final order = widget.order;
    if (!order.held) return const [];
    return [
      Surface(
        level: SurfaceLevel.card,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: MainAxisSize.min,
          children: [
            Row(
              children: [
                Dot(Status.needsYou, tooltip: 'Held'),
                const SizedBox(width: Space.s8),
                Expanded(child: Text('Held for an update', style: e.bodyStrong)),
              ],
            ),
            const SizedBox(height: Space.s8),
            Text(
              'A daemon update holds this item’s next step. It resumes when '
              'the update lands.',
              style: e.body,
            ),
          ],
        ),
      ),
      const SizedBox(height: Space.s16),
    ];
  }

  /// The item's actions: its transcript, the TUI handoff, its pull request and
  /// the way to the full page. They wrap, and on a phone each is 44 tall (D10).
  List<Widget> _actions(BuildContext context) {
    final order = widget.order;
    final prs = order.item.pRs;
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    Widget sized(Widget child) => narrow
        ? ConstrainedBox(
            constraints: const BoxConstraints(minHeight: Sizes.touch),
            child: child,
          )
        : child;
    final actions = <Widget>[
      if (widget.onOpenTranscript != null)
        sized(Btn('Open transcript', onTap: widget.onOpenTranscript)),
      if (widget.onOpenParkedTranscript != null)
        sized(
          Btn('Open transcript', onTap: widget.onOpenParkedTranscript),
        ),
      if (widget.attachCommand != null && widget.onAttachTui != null)
        sized(
          TuiAttachBtn(
            command: widget.attachCommand!,
            onTap: () => widget.onAttachTui!(widget.attachCommand!),
          ),
        ),
      if (prs.isNotEmpty && widget.onOpenPullRequest != null)
        sized(
          Btn(
            'Pull request #${prs.last.number}',
            icon: Glyphs.arrow_up_right_square,
            onTap: widget.onOpenPullRequest,
          ),
        ),
      if (widget.onOpenFullPage != null)
        sized(
          Btn(
            'Open full page',
            icon: Glyphs.chevron_right,
            onTap: widget.onOpenFullPage,
          ),
        ),
    ];
    if (actions.isEmpty) return const [];
    return [
      Wrap(
        spacing: Space.s8,
        runSpacing: Space.s8,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: actions,
      ),
      const SizedBox(height: Space.s16),
    ];
  }

  /// The item's time over the range (D7): one `TimeTrack` and the totals in
  /// words. Left out entirely until a caller has a timeline to draw.
  List<Widget> _timelineBlock(BuildContext context) {
    final timeline = widget.timeline;
    if (timeline == null) return const [];
    final e = Ember.of(context);
    final chips = [
      for (final MapEntry(key: kind, value: spent) in timeline.totals.entries)
        if (spent > Duration.zero)
          '${durationWords(spent)} ${timeKindWords(kind)}',
    ];
    return [
      const Label('Last 12 hours'),
      const SizedBox(height: Space.s4),
      TimeTrack(
        since: timeline.since,
        until: timeline.until,
        spans: timeline.spans,
        now: timeline.until,
      ),
      if (chips.isNotEmpty) ...[
        const SizedBox(height: Space.s8),
        Text(chips.join(' · '), style: e.small.tint(e.muted)),
      ],
      const SizedBox(height: Space.s16),
    ];
  }

  /// Needs and needed by: one row per edge, each opening that item in this same
  /// view (D5).
  List<Widget> _edges(BuildContext context) {
    final view = widget.itemView;
    if (view == null) return const [];
    final needs = view.needs;
    final neededBy = view.neededBy;
    if (needs.isEmpty && neededBy.isEmpty) return const [];
    final host = widget.order.host;
    final open = widget.onOpenItem;
    return [
      if (needs.isNotEmpty) ...[
        const Label('Needs'),
        const SizedBox(height: Space.s4),
        Rows([
          for (final need in needs)
            RowItem(
              name: need.title,
              description: 'This work item builds on it',
              value: need.stateWords,
              onTap: open == null ? null : () => open(host, need.id),
            ),
        ]),
        const SizedBox(height: Space.s16),
      ],
      if (neededBy.isNotEmpty) ...[
        const Label('Needed by'),
        const SizedBox(height: Space.s4),
        Rows([
          for (final title in neededBy)
            RowItem(
              name: title,
              description: 'It builds on this work item',
            ),
        ]),
        const SizedBox(height: Space.s16),
      ],
    ];
  }

  /// The latest activity in sentences, newest first, with the rest behind Show
  /// all (legibility D6, D7). Null when the item has no history yet.
  Widget? _activity() {
    final view = widget.itemView;
    if (view == null) return null;
    final all = view.activity;
    if (all.isEmpty) return null;
    final shown = all.reversed.take(latestActivityCount).toList();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Label(latestActivityLabel, count: all.length),
        const SizedBox(height: Space.s4),
        Box.flush(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              for (final (index, entry) in shown.indexed) ...[
                if (index > 0) const Hairline(),
                Padding(
                  padding: const EdgeInsets.symmetric(
                    horizontal: Space.s16,
                    vertical: Space.s8,
                  ),
                  child: ActivityRow(
                    who: entry.who,
                    text: entry.text,
                    age: entry.at == null
                        ? 'Unknown'
                        : relativeAge(entry.at!, widget.now),
                    ageTip: entry.at == null
                        ? null
                        : exactTimeLabel(entry.at!),
                    detail: entry.detail,
                  ),
                ),
              ],
            ],
          ),
        ),
        if (all.length > latestActivityCount) ...[
          const SizedBox(height: Space.s8),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(showAllActivityLabel, onTap: () => _showAll(all)),
          ),
        ],
      ],
    );
  }

  /// Opens the whole history in the existing activity sheet.
  void _showAll(List<ActivityEntry> all) {
    Sheet.show<void>(
      context,
      Sheet(
        title: 'Activity',
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: MainAxisSize.min,
          children: [
            for (final (index, entry) in all.reversed.indexed) ...[
              if (index > 0) const Hairline(),
              Padding(
                padding: const EdgeInsets.symmetric(vertical: Space.s8),
                child: ActivityRow(
                  who: entry.who,
                  text: entry.text,
                  age: entry.at == null
                      ? 'Unknown'
                      : relativeAge(entry.at!, widget.now),
                  ageTip: entry.at == null ? null : exactTimeLabel(entry.at!),
                  detail: entry.detail,
                ),
              ),
            ],
          ],
        ),
      ),
    );
  }
}

/// The one pin control (D6): **Pin to side** while the item is a modal, **Pop
/// out** once it is a panel.
///
/// The sheet puts it beside its own Close through `Sheet.headerTrailing`, and
/// the panel draws it in the item's header. It is not offered below
/// `Layout.medium`, where a narrower Floor has no side to pin to.
class FloorPinButton extends StatelessWidget {
  const FloorPinButton({super.key, required this.pinned, required this.onTap});

  final bool pinned;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) => IconBtn(
    pinned ? Glyphs.rectangle_on_rectangle : Glyphs.sidebar_right,
    tooltip: pinned ? popOutLabel : pinToSideLabel,
    onTap: onTap,
  );
}

/// A waiting party in the kit's status vocabulary, so the item's header is
/// coloured by who has the next move and not by the thread's own status.
Status waitStatus(FloorWaitGroup group) => switch (group) {
  FloorWaitGroup.you => Status.needsYou,
  FloorWaitGroup.working => Status.running,
  FloorWaitGroup.ready ||
  FloorWaitGroup.checks ||
  FloorWaitGroup.merged => Status.ready,
  FloorWaitGroup.queued => Status.idle,
};

/// The party an item waits on, in words (D2's closed vocabulary, as a row says
/// it).
String waitWord(FloorWaitGroup group) => switch (group) {
  FloorWaitGroup.ready => 'Ready to merge',
  FloorWaitGroup.you => 'Waiting on you',
  FloorWaitGroup.working => 'Agent working',
  FloorWaitGroup.checks => 'Waiting on checks',
  FloorWaitGroup.queued => 'Queued',
  FloorWaitGroup.merged => 'Merged',
};

/// A span's kind in words, as its chip reads: "2h 10m working".
String timeKindWords(TimeSpanKind kind) => switch (kind) {
  TimeSpanKind.working => 'working',
  TimeSpanKind.reviewing => 'reviewing',
  TimeSpanKind.checks => 'waiting on checks',
  TimeSpanKind.person => 'waiting on you',
  TimeSpanKind.lost => 'lost',
  TimeSpanKind.queued => 'queued',
  TimeSpanKind.merged => 'merged',
};

/// A duration as the design system words one: "45m", "8h 23m", "2d 3h".
String durationWords(Duration d) {
  final minutes = d.inMinutes.remainder(60);
  if (d.inDays > 0) {
    final hours = d.inHours.remainder(24);
    return hours == 0 ? '${d.inDays}d' : '${d.inDays}d ${hours}h';
  }
  if (d.inHours > 0) {
    return minutes == 0 ? '${d.inHours}h' : '${d.inHours}h ${minutes}m';
  }
  return '${d.inMinutes}m';
}
