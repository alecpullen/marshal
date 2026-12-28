import 'dart:async';

import '../../model/age.dart';
import '../../model/inbox_model.dart' as inbox;
import '../../model/marshal_briefing.dart';
import '../../model/marshal_model.dart';
import '../../model/marshal_watch_model.dart';
import '../../model/place.dart';
import '../../model/stack_store.dart';
import '../../model/thread_view_state.dart';
import '../inbox/answerable_ask.dart' show AnswerAsk;
import '../kit/kit.dart';
import '../thread/link_scope.dart';
import '../thread/transcript.dart';
import 'decision_card.dart';
import 'first_use.dart';
import 'update_block.dart';
import 'watch_panel.dart';

/// What the composer's empty field says (marshal-always-on D20).
const marshalComposerHint = 'Ask Marshal, or tell it what to do';

/// Marshal's page (marshal-always-on §4.5): one conversation that reads as a
/// briefing, beside what Marshal is watching.
///
/// It draws the models it is given and posts nothing but a decision's answer,
/// a pause and a dropped commitment, each through [MarshalWatchModel], which
/// refuses while the host cannot be reached. Every link is a [Place] handed
/// back to the shell.
class MarshalPlace extends StatefulWidget {
  const MarshalPlace({
    super.key,
    required this.watch,
    required this.host,
    required this.now,
    this.store,
    this.view,
    this.composer,
    this.child,
    this.accessory,
    this.earlier = const [],
    this.onOpen,
    this.onOpenSubagent,
    this.onAttach,
    this.permissions,
    this.detailFor,
    this.asks = const [],
    this.onAnswer,
    this.onRunAgain,
  });

  final MarshalWatchModel watch;

  /// The host whose daemon serves this conversation.
  final String host;
  final DateTime now;

  /// The conversation's session, or null before the daemon opened one.
  final StackStore? store;

  /// The conversation's own choices, its draft included.
  final ThreadViewState? view;

  /// Builds the conversation's composer. [consume] is offered a message that is
  /// text alone, and answers true when it pressed a decision instead.
  final Widget Function(bool Function(String text) consume)? composer;

  /// One investigative child beside the conversation, or null.
  final Widget? child;

  /// What is drawn above one row of the transcript: the cards resolved for it.
  final Widget? Function(String nodeId)? accessory;

  /// The conversations this host held before this one.
  final List<MarshalTask> earlier;

  final void Function(Place place)? onOpen;
  final void Function(int subagentId)? onOpenSubagent;

  /// Offers what the next message may name. Null leaves *Attach a reference*
  /// out.
  final VoidCallback? onAttach;

  /// What Marshal may do in the factory. Null leaves *Permissions* out.
  final WidgetBuilder? permissions;

  /// The detail an item opens beside the conversation — a proposal to review,
  /// what blocks it, its worker — or null when it has none and its own page is
  /// where it opens.
  final Widget? Function(BuildContext context, String itemId)? detailFor;

  /// What this conversation waits for a person to answer.
  final List<inbox.Ask> asks;

  /// Answers one of [asks].
  final AnswerAsk? onAnswer;

  /// Sends a stopped turn's request again. Null draws no button.
  final void Function(String text)? onRunAgain;

  @override
  State<MarshalPlace> createState() => _MarshalPlaceState();
}

class _MarshalPlaceState extends State<MarshalPlace> {
  final _viewport = GlobalKey(debugLabel: 'marshal conversation');

  /// Each drawn decision card, so the page knows which are on screen.
  final _cards = <String, BuildContext>{};

  /// The open decisions whose card is not on screen.
  Set<String> _outOfSight = const {};
  bool _looking = false;

  /// The item whose detail the panel shows, or null for the panel itself. A
  /// notifier, because on a phone the panel is a sheet: a route of its own that
  /// this page's rebuilds do not reach.
  final _detail = ValueNotifier<String?>(null);
  bool _sheetOpen = false;

  /// The briefing as it was last built, for a press that comes between frames.
  MarshalBriefing? _briefing;

  bool get _docked => MediaQuery.sizeOf(context).width >= Layout.medium;

  @override
  void dispose() {
    _detail.dispose();
    super.dispose();
  }

  // ── Getting to things ──────────────────────────────────────────────────

  /// Opens an item: beside the conversation when there is a detail for it, and
  /// on its own page otherwise.
  void _openItem(String itemId) {
    if (widget.detailFor?.call(context, itemId) != null) {
      _detail.value = itemId;
      if (!_docked && !_sheetOpen) _openSheet();
      return;
    }
    _leaveFor(Place.floorWithItem(widget.host, itemId));
  }

  void _leaveFor(Place place) {
    _closeSheet();
    widget.onOpen?.call(place);
  }

  void _closeSheet() {
    if (_sheetOpen) Navigator.of(context, rootNavigator: true).maybePop();
  }

  void _openSheet() {
    if (_sheetOpen) return;
    _sheetOpen = true;
    unawaited(
      Sheet.showLive<void>(
        context,
        listenable: Listenable.merge([widget.watch, _detail]),
        build: (context) => Sheet(
          title: 'Marshal',
          fullHeightNarrow: true,
          scrollable: false,
          maxWidth: Layout.palette,
          child: LinkScope.carry(this.context, context, child: _panel()),
        ),
      ).whenComplete(() {
        _sheetOpen = false;
        if (mounted) _detail.value = null;
      }),
    );
  }

  /// Goes to a decision's card. A card too far away to be built is reached
  /// through the turn that raised it.
  void _jumpTo(String decisionId) {
    _closeSheet();
    final card = _cards[decisionId];
    if (card != null && card.mounted) {
      unawaited(Scrollable.ensureVisible(card, alignment: 0.5));
      return;
    }
    final view = widget.view;
    final store = widget.store;
    if (view == null || store == null) return;
    final turn = _briefing?.turnOf(decisionId);
    if (turn == null || store.roots.isEmpty || turn == store.roots.last) {
      // The last turn's card, and one no turn here raised, sit at the end.
      view
        ..following = false
        ..following = true;
    } else {
      final held = store.node(turn)?.children ?? const <String>[];
      if (held.isEmpty) return;
      view
        ..following = false
        ..cursor = null
        ..cursor = held.last;
    }
    _whenDrawn(decisionId, 4);
  }

  /// Centres a card once the frames that build it are done.
  void _whenDrawn(String decisionId, int frames) {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final card = _cards[decisionId];
      if (card != null && card.mounted) {
        unawaited(Scrollable.ensureVisible(card, alignment: 0.5));
      } else if (frames > 0) {
        _whenDrawn(decisionId, frames - 1);
        WidgetsBinding.instance.scheduleFrame();
      }
    });
  }

  /// Notes, after the frame, which open decisions are off screen.
  void _lookSoon() {
    if (_looking) return;
    _looking = true;
    // Two frames on: a conversation that follows its live end moves there after
    // the first, and what is drawn before that is not where it rests.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      WidgetsBinding.instance
        ..addPostFrameCallback((_) => _look())
        ..scheduleFrame();
    });
  }

  void _look() {
    _looking = false;
    if (!mounted) return;
    final hidden = <String>{
      for (final decision in widget.watch.openDecisions)
        if (!_onScreen(decision.id)) decision.id,
    };
    if (hidden.length == _outOfSight.length &&
        hidden.containsAll(_outOfSight)) {
      return;
    }
    setState(() => _outOfSight = hidden);
  }

  bool _onScreen(String decisionId) {
    final view = _viewport.currentContext?.findRenderObject();
    final card = _cards[decisionId];
    final box = card != null && card.mounted ? card.findRenderObject() : null;
    if (view is! RenderBox || box is! RenderBox) return false;
    if (!view.hasSize || !box.hasSize || !box.attached) return false;
    final top = box.localToGlobal(Offset.zero, ancestor: view).dy;
    // A sliver of the card is not a card a person can read: its question sits
    // at its top.
    return top > -Sizes.touch && top < view.size.height - Sizes.touch;
  }

  /// D15: a bare "yes" presses the recommended option of the one question that
  /// was the last thing said.
  bool _consume(String text) {
    final briefing = MarshalBriefing.of(widget.store, widget.watch);
    final option = briefing.pressedBy(text);
    if (option == null) return false;
    _press(briefing.sole!, option);
    return true;
  }

  void _press(MarshalDecisionView decision, String optionId) {
    for (final option in decision.options) {
      if (option.id != optionId) continue;
      final item = option.opensItem;
      if (item != null) return _openItem(item);
    }
    unawaited(widget.watch.answer(decision.id, optionId));
  }

  // ── Drawing ────────────────────────────────────────────────────────────

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: Listenable.merge([
      widget.watch,
      if (widget.store != null) widget.store!,
    ]),
    builder: (context, _) => _page(context),
  );

  Widget _page(BuildContext context) {
    final watch = widget.watch;
    _briefing = MarshalBriefing.of(widget.store, watch);
    if (_outOfSight.isNotEmpty || watch.openDecisions.isNotEmpty) _lookSoon();
    final docked = _docked;
    // A phone's keyboard leaves only the top of the window, so what is above
    // the conversation comes down to its title (D22).
    final tight =
        MediaQuery.sizeOf(context).width < Layout.narrow &&
        MediaQuery.viewInsetsOf(context).bottom > 0;
    final hasPanel =
        watch.openDecisions.isNotEmpty ||
        watch.commitments.isNotEmpty ||
        watch.actions.isNotEmpty;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        MarshalBar(
          sentence: tight ? null : watch.statusSentence,
          menu: tight ? null : _menu(),
        ),
        Expanded(
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    if (!docked && !tight && hasPanel) _panelBar(context),
                    Expanded(child: _conversation(context)),
                    ..._foot(context),
                  ],
                ),
              ),
              if (docked && (hasPanel || watch.isFirstUse)) ...[
                const Hairline.vertical(),
                SizedBox(
                  width: Layout.inspectorFloor,
                  child: Surface.flush(
                    bordered: false,
                    radius: Radii.bar,
                    child: ListenableBuilder(
                      listenable: _detail,
                      builder: (context, _) => _panel(),
                    ),
                  ),
                ),
              ],
            ],
          ),
        ),
      ],
    );
  }

  Widget _menu() {
    final watch = widget.watch;
    final permissions = widget.permissions;
    final attach = watch.state == MarshalPageState.notRunning
        ? null
        : widget.onAttach;
    final choices = [
      if (watch.canPause)
        watch.paused
            ? MenuChoice(
                'Resume watching',
                'Marshal tells you what changed meanwhile',
                onSelect: () => unawaited(watch.setPaused(false)),
              )
            : MenuChoice(
                'Pause watching',
                'Changes are kept and told when you resume',
                onSelect: () => unawaited(watch.setPaused(true)),
              ),
      if (attach != null)
        MenuChoice(
          'Attach a reference',
          'Name an item, a project or a check in your message',
          onSelect: attach,
        ),
      if (permissions != null)
        MenuChoice(
          'Permissions',
          'What Marshal may do in the factory',
          onSelect: () => unawaited(
            Sheet.show<void>(
              context,
              Sheet(
                title: 'Permissions',
                maxWidth: Layout.palette,
                child: Builder(builder: permissions),
              ),
            ),
          ),
        ),
      if (widget.earlier.isNotEmpty)
        MenuChoice(
          'Earlier',
          'Read what was said before',
          onSelect: _openEarlier,
        ),
    ];
    if (choices.isEmpty) return const SizedBox.shrink();
    return Menu(
      choices: choices,
      anchor: (context, toggle) =>
          IconBtn(Glyphs.ellipsis, tooltip: 'More', onTap: toggle),
    );
  }

  void _openEarlier() => unawaited(
    Sheet.show<void>(
      context,
      Sheet(
        title: 'Earlier',
        maxWidth: Layout.palette,
        child: Rows([
          for (final task in widget.earlier)
            RowItem(
              name: task.name,
              description: 'Read only',
              value: relativeAge(task.updatedAt, widget.now),
              onTap: () {
                Navigator.of(context, rootNavigator: true).maybePop();
                widget.onOpen?.call(
                  Place.marshal(host: widget.host, id: task.id),
                );
              },
            ),
        ]),
      ),
    ),
  );

  /// The one bar under a phone's title: what waits, and the way to the panel.
  Widget _panelBar(BuildContext context) {
    final e = Ember.of(context);
    final waiting = widget.watch.openDecisions.length;
    final watching = widget.watch.commitments.length;
    return _Column(
      top: Space.s12,
      bottom: Space.s8,
      child: Surface(
        level: SurfaceLevel.surface,
        radius: Radii.control,
        padding: const EdgeInsets.symmetric(horizontal: Space.s12),
        onTap: _openSheet,
        child: ConstrainedBox(
          constraints: const BoxConstraints(minHeight: Sizes.touch),
          child: Row(
            children: [
              Expanded(
                child: CutText.rich(
                  TextSpan(
                    children: [
                      if (waiting > 0)
                        TextSpan(
                          text: waiting == 1
                              ? '1 needs your call'
                              : '$waiting need your call',
                          style: e.bodyStrong.tint(e.warn),
                        ),
                      if (waiting > 0 && watching > 0)
                        TextSpan(text: ' · ', style: e.body.tint(e.muted)),
                      if (watching > 0)
                        TextSpan(
                          text: waiting > 0
                              ? 'watching $watching'
                              : 'Watching $watching',
                          style: e.body,
                        ),
                      if (waiting == 0 && watching == 0)
                        TextSpan(text: 'What Marshal did', style: e.body),
                    ],
                  ),
                  maxLines: 2,
                ),
              ),
              const SizedBox(width: Space.s8),
              Icon(Glyphs.chevron_down, size: Sizes.iconInline, color: e.muted),
            ],
          ),
        ),
      ),
    );
  }

  Widget _panel() {
    final item = _detail.value;
    final detail = item == null ? null : widget.detailFor?.call(context, item);
    if (item == null || detail == null) {
      return WatchPanel(
        watch: widget.watch,
        now: widget.now,
        onJumpToDecision: _jumpTo,
        onOpenItem: _openItem,
        onOpenNow: () => _leaveFor(const Place.inbox()),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.all(Space.s12),
          child: Wrap(
            alignment: WrapAlignment.spaceBetween,
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              Btn(
                'Back',
                icon: Glyphs.chevron_left,
                onTap: () => _detail.value = null,
              ),
              Btn(
                'Open the item',
                onTap: () => _leaveFor(Place.floorWithItem(widget.host, item)),
              ),
            ],
          ),
        ),
        const Hairline(),
        Expanded(child: detail),
      ],
    );
  }

  /// The conversation, under what is wrong with the page when something is.
  Widget _conversation(BuildContext context) {
    final watch = widget.watch;
    final store = widget.store;
    final view = widget.view;
    final trouble = _trouble();
    final said = store != null && store.roots.isNotEmpty;
    final hasMore = watch.decisions.isNotEmpty || watch.quietLine != null;
    final Widget? body;
    if (store != null && view != null && (said || hasMore)) {
      body = _transcript(store, view);
    } else if (trouble != null) {
      body = null;
    } else if (watch.isFirstUse) {
      body = MarshalFirstUse(
        waiting: watch.othersInNow + watch.openDecisions.length,
        queued: watch.counts?.queued,
        onStart: view == null ? null : (text) => view.draft = text,
      );
    } else if (store != null && store.status == StackStatus.ready) {
      body = const SizedBox.shrink();
    } else {
      body = const Align(
        alignment: Alignment.topCenter,
        child: SingleChildScrollView(
          padding: EdgeInsets.symmetric(
            horizontal: Layout.pageSide,
            vertical: Space.s24,
          ),
          child: StateMessage.loading(lines: 4),
        ),
      );
    }
    final child = widget.child;
    final Widget filled = body == null
        ? SingleChildScrollView(
            child: _Column(top: Space.s24, child: trouble!),
          )
        : Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (trouble != null) ...[
                _Column(top: Space.s12, bottom: Space.s12, child: trouble),
                const Hairline(),
              ],
              Expanded(
                child: Center(
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(
                      maxWidth: Layout.reading + Layout.pageSide * 2,
                    ),
                    child: body,
                  ),
                ),
              ),
            ],
          );
    return NotificationListener<Notification>(
      onNotification: (notification) {
        if (notification is ScrollNotification ||
            notification is ScrollMetricsNotification) {
          _lookSoon();
        }
        return false;
      },
      child: KeyedSubtree(
        key: _viewport,
        child: child == null
            ? filled
            : Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Expanded(flex: 3, child: filled),
                  const Hairline(),
                  Expanded(flex: 2, child: child),
                ],
              ),
      ),
    );
  }

  /// What is wrong, in §7's own components, or null when nothing is.
  Widget? _trouble() {
    final watch = widget.watch;
    final retry = StateAction(
      'Try again',
      onTap: () => unawaited(watch.refresh()),
    );
    final readAt = watch.readAt;
    return switch (watch.state) {
      MarshalPageState.unauthorized => StateMessage.unauthorized(
        host: widget.host,
      ),
      MarshalPageState.unreachable => StateMessage.unavailable(
        host: widget.host,
        lastSeen: readAt == null ? null : relativeAge(readAt, widget.now),
        action: retry,
      ),
      // A daemon that answered with no agent, and one that cannot run one, are
      // a fact about it. A read that failed is a fault, and says so.
      MarshalPageState.notRunning =>
        watch.task == null && !watch.unsupported
            ? StateMessage.error(
                message:
                    watch.notRunningBecause ?? 'Marshal could not be read.',
                retry: retry,
              )
            : StateMessage.unreadable(
                what: 'Marshal',
                reason: watch.notRunningBecause ?? marshalUnsupportedWords,
                action: retry,
              ),
      MarshalPageState.stale => StateMessage.stale(
        age: relativeAge(readAt ?? widget.now, widget.now),
        detail:
            'This could not be read again, so its buttons wait until it can.',
      ),
      _ => null,
    };
  }

  Widget _transcript(StackStore store, ThreadViewState view) {
    final watch = widget.watch;
    final briefing = _briefing!;
    final first = watch.firstUnseen;
    final quiet = watch.quietLine;
    final e = Ember.of(context);
    return Transcript(
      kind: TranscriptKind.chat,
      store: store,
      view: view,
      now: widget.now,
      running: watch.state == MarshalPageState.working,
      progress: TranscriptProgress(
        connected: watch.state != MarshalPageState.unreachable,
      ),
      flush: true,
      asks: widget.asks,
      asksFlush: true,
      onAnswer: widget.onAnswer,
      onRunAgain: widget.onRunAgain,
      accessory: widget.accessory,
      onOpenSubagent: widget.onOpenSubagent,
      links: TranscriptLinks(
        mark: watch.linkNumbers,
        open: (href) {
          final place = watch.placeFor(href);
          if (place == null) return null;
          final item = place.floorItem;
          return item == null
              ? () => _leaveFor(place)
              : () => _openItem(item.id);
        },
      ),
      turnHeader: (context, prompt) {
        final update = watch.updateFor(prompt.message?.content ?? '');
        if (update == null) return null;
        return UpdateBlock(
          update: update,
          now: widget.now,
          first: first != null && update.at.isAtSameMomentAs(first),
        );
      },
      turnFooter: (context, turn) {
        final notes = briefing.byTurn[turn];
        if (notes == null) return null;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            TurnNotes(notes: notes),
            for (final decision in notes.decisions) _card(decision),
          ],
        );
      },
      tail: briefing.unplaced.isEmpty && quiet == null
          ? null
          : Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (quiet != null)
                  Padding(
                    padding: const EdgeInsets.only(bottom: Space.s16),
                    child: Text(quiet, style: e.small.tint(e.muted)),
                  ),
                for (final decision in briefing.unplaced) _card(decision),
              ],
            ),
    );
  }

  Widget _card(MarshalDecisionView decision) => _CardSight(
    key: ValueKey('decision/${decision.id}'),
    id: decision.id,
    cards: _cards,
    child: MarshalDecisionCard(
      decision: decision,
      now: widget.now,
      onAnswer: (option) => _press(decision, option),
      onOpenItem: _openItem,
    ),
  );

  /// What sits under the conversation: the way back to a question that scrolled
  /// away, and the composer.
  List<Widget> _foot(BuildContext context) {
    final e = Ember.of(context);
    final watch = widget.watch;
    final hidden = [
      for (final decision in watch.openDecisions)
        if (_outOfSight.contains(decision.id)) decision,
    ];
    final build = widget.composer;
    final running =
        watch.task != null && watch.state != MarshalPageState.notRunning;
    final composer = build == null || !running ? null : build(_consume);
    final failure = watch.pauseFailure;
    if (hidden.isEmpty && composer == null && failure == null) return const [];
    return [
      _Column(
        top: Space.s8,
        bottom: Space.s16,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (failure != null) ...[
              Text(failure, style: e.small.tint(e.err)),
              const SizedBox(height: Space.s8),
            ],
            if (hidden.isNotEmpty && widget.store != null) ...[
              Surface(
                tone: SurfaceTone.attention,
                radius: Radii.control,
                padding: const EdgeInsets.symmetric(
                  horizontal: Space.s12,
                  vertical: Space.s6,
                ),
                onTap: () => _jumpTo(hidden.first.id),
                child: Row(
                  children: [
                    Expanded(
                      child: Text(
                        hidden.length == 1
                            ? '1 decision waiting'
                            : '${hidden.length} decisions waiting',
                        style: e.bodyStrong.tint(e.warn),
                      ),
                    ),
                    Icon(
                      Glyphs.arrow_down,
                      size: Sizes.iconInline,
                      color: e.muted,
                    ),
                  ],
                ),
              ),
              const SizedBox(height: Space.s8),
            ],
            ?composer,
          ],
        ),
      ),
    ];
  }
}

/// Marshal's one header line: its name, how it is, and one menu (D17). Under
/// the shell it is the shell's bar; alone it is the same bar without the
/// shell's controls.
class MarshalBar extends StatelessWidget {
  const MarshalBar({super.key, this.sentence, this.menu});

  final String? sentence;
  final Widget? menu;

  @override
  Widget build(BuildContext context) {
    final compact = MediaQuery.sizeOf(context).width < Layout.narrow;
    final sentence = this.sentence;
    final menu = this.menu;
    // The compact bar centres its second row, so the sentence and its menu are
    // one child as wide as the row: the sentence then starts at its edge and
    // stays there whatever it says.
    final subtitle = compact ? null : sentence;
    final actions = [
      if (compact && (sentence != null || menu != null))
        _CompactLine(sentence: sentence ?? '', menu: menu)
      else
        ?menu,
    ];
    final scope = TopBarScope.maybeOf(context);
    return scope?.bar(
          title: 'Factory watch',
          subtitle: subtitle,
          actions: actions,
        ) ??
        TopBar(
          title: 'Factory watch',
          subtitle: subtitle,
          actions: actions,
          compact: compact,
        );
  }
}

/// The status sentence and the menu on a phone's bar, across its second row.
class _CompactLine extends StatelessWidget {
  const _CompactLine({required this.sentence, this.menu});

  final String sentence;
  final Widget? menu;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Row(
      children: [
        Expanded(
          child: CutText(sentence, maxLines: 2, style: e.small.tint(e.muted)),
        ),
        ?menu,
      ],
    );
  }
}

/// A band held to the conversation's own column.
class _Column extends StatelessWidget {
  const _Column({required this.child, this.top = 0, this.bottom = 0});

  final Widget child;
  final double top;
  final double bottom;

  @override
  Widget build(BuildContext context) => Padding(
    padding: EdgeInsets.fromLTRB(Layout.pageSide, top, Layout.pageSide, bottom),
    child: Align(
      alignment: Alignment.topCenter,
      heightFactor: 1,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: Layout.reading),
        child: SizedBox(width: double.infinity, child: child),
      ),
    ),
  );
}

/// Registers where a decision's card is drawn, for as long as it is.
class _CardSight extends StatefulWidget {
  const _CardSight({
    super.key,
    required this.id,
    required this.cards,
    required this.child,
  });

  final String id;
  final Map<String, BuildContext> cards;
  final Widget child;

  @override
  State<_CardSight> createState() => _CardSightState();
}

class _CardSightState extends State<_CardSight> {
  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    widget.cards[widget.id] = context;
  }

  @override
  void dispose() {
    if (widget.cards[widget.id] == context) widget.cards.remove(widget.id);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => widget.child;
}
