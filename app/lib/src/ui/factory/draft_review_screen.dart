import 'dart:async';

import '../../model/crew_choices.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/item_overview_store.dart' show FactoryOverviewReview;
import '../kit/kit.dart';
import 'crew_rows.dart';
import 'overview_sections.dart' show OverviewReview;
import 'work_item_screen.dart'
    show DiscardDependent, discardIdsOf, discardSheetFor;

/// The page's title in the bar.
const draftReviewTitle = 'Review';

/// What the page says once no draft waits.
const nothingElseWaits = 'Nothing else needs you';

/// What the factory's plan check came to.
@immutable
class PlanCheckWords {
  const PlanCheckWords(this.words, {this.warn = false});

  final String words;
  final bool warn;
}

/// One draft as the review page draws it.
@immutable
class DraftOnReview {
  const DraftOnReview({
    required this.id,
    required this.title,
    this.host = '',
    required this.meta,
    this.plan = '',
    this.spec = '',
    this.crew,
    this.review,
    this.waitsFor = const [],
    this.tasks = 0,
    this.planCheck,
    this.dependents = const [],
  });

  final String id;
  final String title;
  final String host;

  /// Where it came from, its project and how old it is.
  final String meta;
  final String plan;
  final String spec;

  /// Who builds and reviews it, when the daemon says.
  final FactoryOverviewCrew? crew;

  /// The skip-review choice, when the daemon offers it.
  final FactoryOverviewReview? review;
  final List<String> waitsFor;
  final int tasks;

  /// Null on a daemon that does not check plans.
  final PlanCheckWords? planCheck;

  /// The work that names this draft, for a discard.
  final List<DiscardDependent> dependents;
}

/// The page where a person reads a draft before approving it (issue drafts
/// I1 to I7).
class DraftReviewScreen extends StatefulWidget {
  const DraftReviewScreen({
    super.key,
    this.draft,
    this.state,
    this.host = '',
    this.failure,
    this.staleAge,
    this.onRetry,
    this.onBack,
    this.backLabel = 'Needs you',
    this.position = 0,
    this.count = 0,
    this.onPrevious,
    this.onNext,
    this.onApprove,
    this.approveBlocked,
    this.onAskForChange,
    this.askBlocked,
    this.onNotNow,
    this.onDiscard,
    this.choices,
    this.onChooseCrew,
    this.onSetReview,
    this.togetherLabel,
    this.onTogether,
    this.conversation,
    this.initialTab,
    this.emptyMessage = nothingElseWaits,
    this.refusal,
    this.pickerOpen = false,
  });

  final DraftOnReview? draft;
  final StateKind? state;
  final String host;
  final String? failure;
  final String? staleAge;
  final VoidCallback? onRetry;
  final VoidCallback? onBack;
  final String backLabel;

  /// Which of the waiting drafts this is, from 1, and how many wait.
  final int position;
  final int count;
  final VoidCallback? onPrevious;
  final VoidCallback? onNext;

  /// Approves the draft. A refusal is thrown and said above the buttons.
  final Future<void> Function()? onApprove;

  /// Why approval cannot be pressed, or null.
  final String? approveBlocked;

  /// Where a change is asked for. Null draws it disabled with [askBlocked].
  final VoidCallback? onAskForChange;
  final String? askBlocked;

  /// Leaves this draft for later: on to the next one.
  final VoidCallback? onNotNow;
  final Future<void> Function(List<String> ids, String reason)? onDiscard;

  final Future<CrewChoices> Function()? choices;
  final Future<void> Function(FactoryCrewCommand command)? onChooseCrew;
  final Future<void> Function(bool skipIfClean)? onSetReview;

  /// Approving several drafts at once.
  final String? togetherLabel;
  final VoidCallback? onTogether;

  /// The conversation the draft came from, or null when it came from none.
  final WidgetBuilder? conversation;

  /// The tab the page opens on; the plan when null.
  final String? initialTab;

  /// What the page says when there is no draft to draw.
  final String emptyMessage;

  /// A refused approval to say before anything is pressed.
  final String? refusal;

  /// Whether the builder's picker is open from the start.
  final bool pickerOpen;

  @override
  State<DraftReviewScreen> createState() => _DraftReviewScreenState();
}

const _planTab = 'Plan';
const _specTab = 'Spec';
const _checksTab = 'Checks and models';
const _talkTab = 'Conversation';

class _DraftReviewScreenState extends State<DraftReviewScreen> {
  late String _tab = widget.initialTab ?? _planTab;
  bool _approving = false;
  bool _discarding = false;
  bool _reviewSending = false;
  String? _refused;

  @override
  void didUpdateWidget(DraftReviewScreen old) {
    super.didUpdateWidget(old);
    if (old.draft?.id != widget.draft?.id ||
        old.draft?.host != widget.draft?.host) {
      _tab = widget.initialTab ?? _planTab;
      _refused = null;
      _approving = false;
      _discarding = false;
      _reviewSending = false;
    }
  }

  Future<void> _run(
    void Function(bool) busy,
    Future<void> Function() act,
  ) async {
    setState(() {
      busy(true);
      _refused = null;
    });
    final id = widget.draft?.id;
    try {
      await act();
    } catch (error) {
      if (mounted && widget.draft?.id == id) {
        setState(() => _refused = describeFailure(error));
      }
    } finally {
      if (mounted && widget.draft?.id == id) setState(() => busy(false));
    }
  }

  Future<void> _approve() =>
      _run((on) => _approving = on, () => widget.onApprove!());

  Future<void> _discard(DraftOnReview draft) async {
    final ids = discardIdsOf(draft.id, draft.dependents);
    final reason = await Sheet.show<String>(
      context,
      discardSheetFor(itemID: draft.id, dependents: draft.dependents),
    );
    if (reason == null || !mounted) return;
    await _run((on) => _discarding = on, () => widget.onDiscard!(ids, reason));
  }

  Widget _message(StateKind state) {
    final retry = StateAction('Try again', onTap: widget.onRetry ?? () {});
    return switch (state) {
      StateKind.loading => const StateMessage.loading(lines: 4),
      StateKind.empty => StateMessage.empty(
        message: widget.emptyMessage,
        action: widget.onBack == null
            ? null
            : StateAction('Back', onTap: widget.onBack!),
      ),
      StateKind.error => StateMessage.error(
        message: widget.failure == null
            ? 'The draft could not be read.'
            : 'The draft could not be read. ${widget.failure}',
        retry: retry,
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: widget.host,
        action: retry,
      ),
      StateKind.unauthorized => StateMessage.unauthorized(host: widget.host),
      StateKind.stale => StateMessage.stale(
        age: widget.staleAge ?? 'a while',
        detail: widget.failure,
      ),
      StateKind.planned => const StateMessage.loading(),
    };
  }

  /// The reading column.
  Widget _column(Widget child) => Padding(
    padding: const EdgeInsets.symmetric(horizontal: Layout.pageSide),
    child: Center(
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: Layout.reading),
        child: SizedBox(width: double.infinity, child: child),
      ),
    ),
  );

  @override
  Widget build(BuildContext context) {
    final scope = TopBarScope.maybeOf(context);
    final state = widget.state;
    final draft = widget.draft;
    final Widget body;
    if (draft == null || (state != null && state != StateKind.stale)) {
      body = SingleChildScrollView(
        padding: const EdgeInsets.symmetric(vertical: Space.s16),
        child: _column(_message(state ?? StateKind.empty)),
      );
    } else {
      body = _draft(context, draft);
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (scope != null)
          scope.bar(
            title: draftReviewTitle,
            parentLabel: widget.backLabel,
            onParent: widget.onBack,
            subtitle: null,
            extras: const [],
            facts: const [],
            actions: const [],
          )
        else if (widget.onBack != null)
          Align(
            alignment: Alignment.centerLeft,
            child: BackLink(widget.backLabel, onTap: widget.onBack!),
          ),
        Expanded(child: body),
      ],
    );
  }

  Widget _head(Ember e, DraftOnReview draft) {
    Widget step(String label, IconData icon, VoidCallback? onTap) => Tip(
      message: label,
      child: Btn('', icon: icon, semanticLabel: label, onTap: onTap),
    );
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const SizedBox(height: Space.s16),
        Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Expanded(child: Text(draft.title, style: e.heading)),
            if (widget.count > 1) ...[
              const SizedBox(width: Space.s12),
              Text(
                '${widget.position} of ${widget.count}',
                style: e.small.tint(e.muted),
              ),
              const SizedBox(width: Space.s8),
              step('Previous draft', Glyphs.chevron_left, widget.onPrevious),
              const SizedBox(width: Space.s4),
              step('Next draft', Glyphs.chevron_right, widget.onNext),
            ],
          ],
        ),
        const SizedBox(height: Space.s4),
        Text(draft.meta, style: e.small.tint(e.muted)),
        if (widget.onTogether != null && widget.togetherLabel != null) ...[
          const SizedBox(height: Space.s8),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(widget.togetherLabel!, onTap: widget.onTogether),
          ),
        ],
        const SizedBox(height: Space.s8),
      ],
    );
  }

  Widget _draft(BuildContext context, DraftOnReview draft) {
    final e = Ember.of(context);
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final tabs = [
      _planTab,
      if (draft.spec.trim().isNotEmpty) _specTab,
      _checksTab,
      if (widget.conversation != null) _talkTab,
    ];
    final tab = tabs.contains(_tab) ? _tab : _planTab;
    final problem = (draft.crew?.problem ?? '').trim();
    final top = [
      if (widget.state == StateKind.stale) ...[
        const SizedBox(height: Space.s8),
        _message(StateKind.stale),
      ],
      if (problem.isNotEmpty && tab != _checksTab) ...[
        const SizedBox(height: Space.s8),
        AlertCard(
          title: 'This cannot run as chosen',
          detail: problem,
          actions: [
            Btn(
              'See who does it',
              onTap: () => setState(() => _tab = _checksTab),
            ),
          ],
        ),
      ],
    ];
    final Widget content;
    if (tab == _talkTab) {
      content = widget.conversation!(context);
    } else {
      content = SingleChildScrollView(
        key: ValueKey('${draft.id}/$tab'),
        padding: const EdgeInsets.symmetric(vertical: Space.s16),
        child: _column(switch (tab) {
          _checksTab => _checks(e, draft),
          _specTab => Narration(text: draft.spec, document: true),
          _ =>
            draft.plan.trim().isEmpty
                ? Text('This draft has no plan.', style: e.body.tint(e.muted))
                : Narration(text: draft.plan, document: true),
        }),
      );
    }
    final head = _column(
      Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _head(e, draft),
          Tabs(
            spread: MediaQuery.sizeOf(context).width < Layout.narrow,
            tabs: [for (final each in tabs) TabItem(each)],
            index: tabs.indexOf(tab),
            onChanged: (i) => setState(() => _tab = tabs[i]),
          ),
          ...top,
          if (top.isNotEmpty) const SizedBox(height: Space.s8),
        ],
      ),
    );
    return LayoutBuilder(
      builder: (context, box) {
        // Large text in a short window leaves no room for a fixed head and
        // foot: then the whole page scrolls.
        final scale = MediaQuery.textScalerOf(context).scale(1);
        final short = box.maxHeight < Layout.narrow * scale * 0.8;
        final footer = _footer(e, draft, narrow);
        if (short && tab != _talkTab) {
          return SingleChildScrollView(
            key: ValueKey('${draft.id}/$tab/short'),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                head,
                const Hairline(),
                const SizedBox(height: Space.s16),
                _column(switch (tab) {
                  _checksTab => _checks(e, draft),
                  _specTab => Narration(text: draft.spec, document: true),
                  _ => Narration(text: draft.plan, document: true),
                }),
                const SizedBox(height: Space.s16),
                footer,
              ],
            ),
          );
        }
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            head,
            const Hairline(),
            Expanded(child: content),
            footer,
          ],
        );
      },
    );
  }

  Widget _checks(Ember e, DraftOnReview draft) {
    final crew = draft.crew;
    final choices = widget.choices;
    final review = draft.review;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (crew != null && choices != null) ...[
          Text('Who does it', style: e.title),
          const SizedBox(height: Space.s12),
          CrewRows(
            key: ValueKey('crew/${draft.id}'),
            crew: crew,
            choices: choices,
            onChoose: widget.onChooseCrew,
            builderOpen: widget.pickerOpen,
          ),
          const SizedBox(height: Space.s24),
        ],
        if (review != null) ...[
          OverviewReview(
            key: ValueKey('review/${draft.id}'),
            review: review,
            onChanged: widget.onSetReview,
            onSendingChanged: (sending) {
              if (mounted) setState(() => _reviewSending = sending);
            },
          ),
          const SizedBox(height: Space.s24),
        ],
        Text('Worth knowing', style: e.title),
        const SizedBox(height: Space.s12),
        PropertyList(
          properties: [
            Property(
              'Waits for',
              draft.waitsFor.isEmpty ? 'Nothing' : draft.waitsFor.join(', '),
            ),
            if (draft.tasks > 0)
              Property(
                'Size',
                draft.tasks == 1 ? '1 task' : '${draft.tasks} tasks',
              ),
            if (draft.planCheck case final check?)
              Property(
                'Plan check',
                check.words,
                tone: check.warn ? Status.needsYou : null,
              ),
          ],
        ),
      ],
    );
  }

  Widget _footer(Ember e, DraftOnReview draft, bool narrow) {
    final busy = _approving || _discarding || _reviewSending;
    final blocked = widget.approveBlocked;
    final approve = Btn.primary(
      _approving ? 'Starting…' : 'Approve and start',
      expand: narrow,
      onTap: busy || blocked != null || widget.onApprove == null
          ? null
          : () => unawaited(_approve()),
      reason: blocked,
      reasonShown: narrow,
    );
    final others = [
      Btn(
        'Ask for a change',
        tall: narrow,
        // A draft from a conversation is changed there.
        onTap: busy
            ? null
            : widget.conversation != null
            ? () => setState(() => _tab = _talkTab)
            : widget.onAskForChange,
        reason: widget.conversation == null && widget.onAskForChange == null
            ? widget.askBlocked
            : null,
      ),
      Btn('Not now', tall: narrow, onTap: busy ? null : widget.onNotNow),
      Btn(
        _discarding ? 'Discarding…' : 'Discard',
        tall: narrow,
        onTap: busy || widget.onDiscard == null
            ? null
            : () => unawaited(_discard(draft)),
      ),
    ];
    final notes = [
      if (_refused ?? widget.refusal case final refused?) ...[
        Text(refused, style: e.small.tint(e.err)),
        const SizedBox(height: Space.s8),
      ],
      if (!narrow && blocked != null) ...[
        Text(blocked, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s8),
      ],
    ];
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const Hairline(),
        const SizedBox(height: Space.s12),
        _column(
          Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              ...notes,
              if (narrow) ...[
                approve,
                const SizedBox(height: Space.s8),
                Wrap(spacing: Space.s8, runSpacing: Space.s8, children: others),
              ] else
                Wrap(
                  spacing: Space.s8,
                  runSpacing: Space.s8,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [approve, ...others],
                ),
            ],
          ),
        ),
        SizedBox(height: Space.s12 + MediaQuery.paddingOf(context).bottom),
      ],
    );
  }
}
