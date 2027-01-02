import 'dart:async';

import '../../model/age.dart';
import '../../model/draft_review.dart';
import '../../model/factory_store.dart';
import '../../model/item_overview_store.dart';
import '../factory/draft_review_screen.dart';
import '../kit/kit.dart';

/// The review page over the factory store: the draft it names, or with none
/// the first that waits, and the drafts it steps through (issue drafts I1,
/// I7).
class ReviewPlace extends StatefulWidget {
  const ReviewPlace({
    super.key,
    required this.factory,
    required this.onOpen,
    required this.onClose,
    this.steps,
    this.host,
    this.id,
    this.now,
    this.approveBlocked,
    this.reach,
    this.askForChange,
    this.conversationFor,
    this.togetherLabel,
    this.onTogether,
  });

  final FactoryStore factory;
  final String? host;
  final String? id;
  final DateTime? now;

  /// Shows another draft in the same review.
  final void Function(DraftRef draft) onOpen;

  /// Closes the review.
  final VoidCallback onClose;

  /// What the review sheet's header draws for the draft on screen: its count
  /// and the two steps. It is offered here rather than read from the store
  /// twice, so the header and the body always name the same draft.
  final ValueNotifier<DraftReviewSteps?>? steps;

  /// Why nothing can be started on a host, such as a paused factory.
  final String? Function(String host)? approveBlocked;

  /// The kind of state a host's failure to answer is.
  final StateKind Function(String host, {required bool held})? reach;

  /// Asks Marshal for a change to a draft with no conversation, or null when
  /// it cannot be asked.
  final VoidCallback? Function(String host, String id)? askForChange;

  /// The conversation a draft came from, drawn inside the page.
  final WidgetBuilder? Function(String host, String threadID)? conversationFor;

  /// What approving several of a host's drafts together is called, or null
  /// when there is nothing to do together.
  final String? Function(String host, int waiting)? togetherLabel;
  final void Function(String host, String? submissionID)? onTogether;

  @override
  State<ReviewPlace> createState() => _ReviewPlaceState();
}

class _ReviewPlaceState extends State<ReviewPlace> {
  /// The draft on screen, its overview and what was read of it.
  DraftRef? _shown;
  ItemOverviewStore? _overview;
  Future<FactoryPlanCheck?>? _checking;
  String _checkedKey = '';
  PlanCheckWords? _check;

  /// The signature of the steps last offered to [ReviewPlace.steps], so a
  /// rebuild that changes nothing does not notify the sheet again.
  String? _stepsKey;

  @override
  void initState() {
    super.initState();
    widget.factory.addListener(_changed);
    _show(_target());
  }

  @override
  void didUpdateWidget(ReviewPlace old) {
    super.didUpdateWidget(old);
    if (!identical(old.factory, widget.factory)) {
      old.factory.removeListener(_changed);
      _release(old.factory);
      widget.factory.addListener(_changed);
    }
    if (!identical(old.steps, widget.steps)) _stepsKey = null;
    _show(_target());
  }

  @override
  void dispose() {
    widget.factory.removeListener(_changed);
    _release(widget.factory);
    super.dispose();
  }

  void _changed() {
    if (!mounted) return;
    setState(() => _show(_target()));
  }

  /// The drafts that wait, host by host, in each host's order.
  List<DraftRef> _waiting() => [
    for (final host in widget.factory.hosts)
      for (final item in widget.factory.items(host: host))
        if (item.state == 'draft') (host: host, id: item.id),
  ];

  /// The draft the page's address names, else the one already on screen while
  /// it waits, else the first that waits.
  DraftRef? _target() {
    final host = widget.host, id = widget.id;
    if (host != null && id != null) return (host: host, id: id);
    final waiting = _waiting();
    final shown = _shown;
    if (shown != null && waiting.contains(shown)) return shown;
    return waiting.firstOrNull;
  }

  void _release(FactoryStore factory) {
    final shown = _shown;
    _overview?.removeListener(_overviewChanged);
    _overview?.dispose();
    _overview = null;
    if (shown != null) factory.close(shown.host, shown.id);
    _shown = null;
  }

  void _show(DraftRef? next) {
    if (next == _shown) return;
    _release(widget.factory);
    _check = null;
    _checking = null;
    _checkedKey = '';
    if (next == null) return;
    _shown = next;
    widget.factory.open(next.host, next.id);
    _overview =
        ItemOverviewStore(host: next.host, id: next.id, factory: widget.factory)
          ..addListener(_overviewChanged)
          ..start();
  }

  void _overviewChanged() {
    if (mounted) setState(() {});
  }

  /// Looks the plan's names up once for each plan the draft has.
  void _readCheck(DraftRef draft, String plan) {
    final key = '${draft.host}/${draft.id}/${plan.hashCode}';
    if (key == _checkedKey) return;
    _checkedKey = key;
    _check = const PlanCheckWords('Checking…');
    final read = _checking = widget.factory.readPlanCheck(draft.host, draft.id);
    void settle(PlanCheckWords? words) {
      if (mounted && identical(read, _checking)) {
        setState(() => _check = words);
      }
    }

    unawaited(
      read.then(
        (check) => settle(
          check == null
              ? null
              : PlanCheckWords(
                  planCheckLine(check),
                  warn: check.missing.isNotEmpty,
                ),
        ),
        onError: (Object _) =>
            settle(const PlanCheckWords('Could not be checked')),
      ),
    );
  }

  /// The draft after [from] in the waiting list, wrapping, or null when it is
  /// the only one.
  DraftRef? _after(DraftRef from) {
    final waiting = _waiting();
    final at = waiting.indexOf(from);
    final others = [
      for (var i = 1; i <= waiting.length; i++)
        waiting[(at + i) % waiting.length],
    ]..remove(from);
    return others.firstOrNull;
  }

  void _leaveFor(DraftRef? next) =>
      next == null ? widget.onClose() : widget.onOpen(next);

  /// Offers the sheet's header the count and steps for [draft] among
  /// [waiting], after the frame so the sheet that reads them is not notified
  /// while it builds.
  void _publishSteps(DraftRef? draft, List<DraftRef> waiting) {
    final notifier = widget.steps;
    if (notifier == null) return;
    // A draft that is not waiting — approved elsewhere, or a link to an id
    // no host lists — has no position among them: offer no steps rather than
    // "0 of N" with dead arrows.
    final at = draft == null ? -1 : waiting.indexOf(draft);
    final shown = at >= 0;
    final position = at + 1;
    final count = shown ? waiting.length : 0;
    final key = draft == null || at < 0
        ? 'none'
        : '${draft.host}/${draft.id}/$position/$count/'
              '${waiting.map((each) => '${each.host}/${each.id}').join(',')}';
    if (key == _stepsKey) return;
    _stepsKey = key;
    final next = !shown || count <= 1
        ? null
        : DraftReviewSteps(
            position: position,
            count: count,
            onPrevious: position > 1
                ? () => widget.onOpen(waiting[position - 2])
                : null,
            onNext: position > 0 && position < count
                ? () => widget.onOpen(waiting[position])
                : null,
          );
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || _stepsKey != key) return;
      notifier.value = next;
    });
  }

  Future<void> _approve(DraftRef draft) async {
    final next = _after(draft);
    await widget.factory.approve(draft.host, draft.id, rethrowConflict: true);
    if (mounted) _leaveFor(next);
  }

  Future<void> _discard(DraftRef draft, List<String> ids, String reason) async {
    final waiting = _waiting();
    final at = waiting.indexOf(draft);
    final next = [
      for (var i = 1; i < waiting.length; i++)
        waiting[(at + i) % waiting.length],
    ].where((each) => each.host != draft.host || !ids.contains(each.id));
    final after = next.firstOrNull;
    if (ids.length == 1) {
      await widget.factory.discard(
        draft.host,
        ids.single,
        reason: reason,
        rethrowConflict: true,
      );
    } else {
      await widget.factory.discardMany(draft.host, ids, reason: reason);
    }
    if (mounted) _leaveFor(after);
  }

  @override
  Widget build(BuildContext context) {
    final factory = widget.factory;
    final now = widget.now ?? DateTime.now();
    final draft = _shown;
    final waiting = _waiting();
    _publishSteps(draft, waiting);
    final host = draft?.host ?? widget.host;
    final item = draft == null ? null : factory.byId(draft.host, draft.id);
    final full = draft != null && factory.isFull(draft.host, draft.id);
    final failure = host == null
        ? factory.hosts.map(factory.failure).nonNulls.firstOrNull
        : factory.failure(host) ??
              (draft == null ? null : factory.detailFailure(host, draft.id));
    StateKind failed({required bool held}) =>
        widget.reach?.call(host ?? '', held: held) ??
        (held ? StateKind.stale : StateKind.error);
    void retry() {
      if (host != null) unawaited(factory.refresh(host));
      if (draft != null) factory.reread(draft.host, draft.id);
    }

    DraftReviewScreen message(StateKind state, {String? empty}) =>
        DraftReviewScreen(
          state: state,
          host: host ?? '',
          failure: failure,
          onRetry: retry,
          onClose: widget.onClose,
          emptyMessage: empty ?? nothingElseWaits,
        );

    if (draft == null) {
      if (failure != null) return message(failed(held: false));
      final read = factory.hosts.any((h) => factory.lastReadAt(h) != null);
      return message(read ? StateKind.empty : StateKind.loading);
    }
    if (item == null && factory.isUnknownHost(draft.host)) {
      return message(
        StateKind.empty,
        empty: 'There is no host called ${draft.host} here',
      );
    }
    if (item == null || !full) {
      return message(failure == null ? StateKind.loading : failed(held: false));
    }
    if (item.state != 'draft') {
      return message(StateKind.empty, empty: 'This is no longer a draft');
    }
    _readCheck(draft, item.draft.plan);
    final overview = _overview?.view;
    final data = overview?.data;
    final onHost = [
      for (final each in waiting)
        if (each.host == draft.host) each,
    ].length;
    final thread = draftThreadID(item);
    String titleOf(String id) {
      final title = factory.byId(draft.host, id)?.title.trim() ?? '';
      return title.isEmpty ? id : title;
    }

    final held = factory.isHeld(draft.host, draft.id);
    final ask = widget.askForChange?.call(draft.host, draft.id);
    final together = widget.togetherLabel?.call(draft.host, onHost);
    final stale =
        failure != null || overview?.status == ItemOverviewStatus.stale;
    final readAt = factory.lastReadAt(draft.host);
    return DraftReviewScreen(
      draft: DraftOnReview(
        id: draft.id,
        host: draft.host,
        title: item.title,
        meta: draftMeta(item, now),
        plan: item.draft.plan,
        spec: item.draft.spec,
        crew: data?.crew,
        review: data?.review,
        waitsFor: [for (final need in item.needs ?? const []) titleOf(need)],
        tasks: planTasks(item.draft.plan),
        planCheck: _check,
        dependents: [
          for (final each in factory.liveDependentsOf(draft.host, {draft.id}))
            (
              id: each.id,
              title: titleOf(each.id),
              isDraft: each.state == 'draft',
            ),
        ],
      ),
      state: stale ? StateKind.stale : null,
      staleAge: readAt == null ? null : relativeAge(readAt, now),
      failure: failure ?? overview?.failure,
      onRetry: retry,
      onClose: widget.onClose,
      onApprove: () => _approve(draft),
      approveBlocked: held
          ? 'Release the hold first'
          : widget.approveBlocked?.call(draft.host),
      onAskForChange: ask,
      askBlocked: 'Marshal cannot be asked about this project',
      onNotNow: () {
        final next = _after(draft);
        next == null ? widget.onClose() : widget.onOpen(next);
      },
      onDiscard: (ids, reason) => _discard(draft, ids, reason),
      choices: () =>
          factory.readCrewChoices(draft.host, root: item.projectRoot),
      onChooseCrew: (command) async {
        await factory.setCrew(draft.host, draft.id, command);
        unawaited(_overview?.load());
      },
      onSetReview: (skipIfClean) async {
        try {
          await factory.setReview(
            draft.host,
            draft.id,
            skipIfClean: skipIfClean,
          );
        } finally {
          unawaited(_overview?.load());
        }
      },
      togetherLabel: together,
      onTogether: together == null || widget.onTogether == null
          ? null
          : () => widget.onTogether!(draft.host, item.submission?.id),
      conversation: thread == null
          ? null
          : widget.conversationFor?.call(draft.host, thread),
    );
  }
}
