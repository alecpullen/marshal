import 'dart:async';

import '../../model/floor_model.dart' show FloorOrderSummary;
import '../../model/floor_seen_model.dart' show MovedMark;
import '../../model/inbox_model.dart' as inbox;
import '../../model/now_model.dart';
import '../../model/triage_model.dart';
import '../../model/work_item_model.dart' show WorkItemView;
import '../../model/work_item_outline.dart' show OutlineReader;
import '../factory/hold_sheets.dart';
import '../factory/item_asks.dart' show WorkItemAskDraft;
import '../kit/kit.dart';
import '../shared/phone_back.dart';
import 'now_asks.dart';
import 'now_detail.dart';
import 'now_list.dart';
import 'now_phone.dart';
import 'now_triage.dart';

export 'now_asks.dart' show NowAnswer, NowItemAsks;

/// Now (Studio redesign D3, D8, D10): the start page list and its states,
/// with the selected entry's detail beside it at or above `Layout.medium` and
/// as a sheet from the right edge below it.
///
/// The groups come from the same pure model the tests pin (`nowGroups`) and the
/// item's data from `WorkItemView.of`: the screen draws what it is given and
/// never reads a store itself.
class NowPlace extends StatefulWidget {
  const NowPlace({
    super.key,
    required this.asks,
    required this.orders,
    required this.statuses,
    required this.now,
    this.host,
    this.id,
    this.showNeeds = false,
    this.triage = false,
    this.onTriage,
    this.mode = 'list',
    this.onMode,
    this.spendToday,
    this.state,
    this.staleAge,
    this.onSelect,
    this.onAnswer,
    this.itemAsksFor,
    this.onNewWork,
    this.onRetry,
    this.onOpenFullPage,
    this.onOpenActivity,
    this.onOpenItem,
    this.onClose,
    this.desk,
    this.modelFor,
    this.spendFor,
    this.itemPageFor,
    this.draftFor,
    this.holdFor,
    this.downHosts = const [],
    this.projectFilter,
    this.onClearProject,
    this.moved,
    this.outlines,
  });

  /// Reads the overviews a work-item row's outline adds.
  final OutlineReader? outlines;

  /// The *Moved* mark of a row's item.
  final MovedMark? Function(NowEntry entry)? moved;

  /// Only this project's entries are shown (studio-work-layout S3).
  final String? projectFilter;
  final VoidCallback? onClearProject;

  /// The Inbox model's queue (every ask a person can answer).
  final List<inbox.Ask> asks;

  /// The Floor's orders.
  final List<FloorOrderSummary> orders;

  /// The bridge's derived status for each host and item.
  final Map<(String, String), FactoryItemStatus> statuses;

  /// What a relative age is measured against.
  final DateTime now;

  /// The selected row's host and id, from `/now/<host>/<id>`, or null.
  final String? host;
  final String? id;

  /// Whether `/now?show=needs` asks for *Needs you* alone.
  final bool showNeeds;

  /// Whether `/now?show=triage` asks for the deck (T2).
  final bool triage;

  /// Opens Now's deck, from the list's *Go through N* (T3).
  final VoidCallback? onTriage;

  /// The device's choice of Now's view on a phone: 'list' or 'triage' (T3).
  final String mode;

  /// Writes that choice.
  final ValueChanged<String>? onMode;

  /// Today's spend, formatted ("$4.20 today"), or null when no host reported
  /// one.
  final String? spendToday;

  /// The fleet's data state, when it is not ready (§7).
  final StateKind? state;

  /// How long ago the fleet last answered, when [state] is stale: "4m".
  final String? staleAge;

  final ValueChanged<NowEntry>? onSelect;

  /// Posts an inbox ask's answer. Null leaves such asks unanswerable here,
  /// with no control drawn that could only fail.
  final NowAnswer? onAnswer;

  /// A work item's asks (a stopped item's retry, a decision, a completion),
  /// built as the item's page builds them. Null leaves those to the item's
  /// page: their row action opens the pane, and the pane's offers *Open full
  /// page*.
  final NowItemAsks? itemAsksFor;

  final VoidCallback? onNewWork;
  final VoidCallback? onRetry;

  /// Opens the selected entry's work-item page (*Open full page ↗*).
  final ValueChanged<NowEntry>? onOpenFullPage;

  /// Opens the selected entry's whole activity (*All activity →*).
  final ValueChanged<NowEntry>? onOpenActivity;

  /// Opens another work item on the entry's host: what an open action that
  /// names an item does.
  final void Function(String host, String itemID)? onOpenItem;

  /// Closes the pane when it covers the list (below `Layout.medium`), and on
  /// any width for Escape (R7).
  final VoidCallback? onClose;

  /// The screen's one `NowAskDesk` (R7): the shell's palette reads the selected
  /// item's actions from the same controllers. Null creates one of this place's
  /// own, as before.
  final NowAskDesk? desk;

  /// The model to show in the detail pane's properties, when known.
  final String? Function(NowEntry entry)? modelFor;

  /// Today's spend for one item, formatted ("$0.62"), when known.
  final String? Function(NowEntry entry)? spendFor;

  /// A work item's own page on [host], which a phone shows for a selected
  /// entry that is that item's (D18). Null, or null for an item, shows the
  /// detail pane across the screen.
  final Widget? Function(String host, String itemID)? itemPageFor;

  /// An item's hold commands, for *Hold…* on its row. Null draws none.
  final HoldCommands? Function(String host, String itemID)? holdFor;

  /// What a person has typed on an item's asks, kept with the screen that
  /// outlives this one, so the item's page and this pane hold one answer.
  final WorkItemAskDraft Function(String host, String itemID)? draftFor;

  /// The hosts that are not answering, which a phone names in its summary.
  final List<String> downHosts;

  @override
  State<NowPlace> createState() => _NowPlaceState();
}

class _NowPlaceState extends State<NowPlace> {
  /// The ask rules, shared with Work and the palette: one controller per work
  /// item whose asks Now answers, so a typed answer, a form, a confirmation, a
  /// command in flight or a refusal outlives a poll and the pane swapping to
  /// another row. When the shell hands one in, it owns it.
  NowAskDesk? _ownDesk;
  NowAskDesk get _desk =>
      widget.desk ?? (_ownDesk ??= NowAskDesk(onChanged: _changed));

  /// What a phone's list is narrowed to. It lives here, with the page, so it
  /// stays across tabs.
  String? _phoneHost;
  String? _phoneProject;

  /// The list and each entry's pane keep their state when the window crosses
  /// the phone width and the frame around them changes.
  final _listKey = GlobalKey();
  final _detailKeys = <String, GlobalKey>{};

  /// The deck's order and position on a phone (T1, T6, T7).
  final _triage = TriageModel();

  /// The link the deck was last opened at, so coming back from *Full item*
  /// stays on the card it left.
  ({String host, String id})? _lastOpenLink;

  GlobalKey _detailKey(NowEntry entry) =>
      _detailKeys.putIfAbsent('${entry.host}/${entry.id}', GlobalKey.new);

  @override
  void dispose() {
    _ownDesk?.dispose();
    _triage.dispose();
    super.dispose();
  }

  /// The groups of Now as the place draws them: the empty state shows
  /// running and ready work only (§5.4).
  List<NowGroup> _groups() {
    final all = nowGroups(
      asks: widget.asks,
      orders: widget.orders,
      statuses: widget.statuses,
      now: widget.now,
    );
    final project = widget.projectFilter;
    final shown = project == null ? all : nowGroupsOfProject(all, project);
    if (widget.state != StateKind.empty) return shown;
    return [
      for (final group in shown)
        if (group.kind == NowGroupKind.running ||
            group.kind == NowGroupKind.ready)
          group,
    ];
  }

  /// What the desktop list is narrowed to, and which hosts are down: a
  /// change of it moves no row.
  Object get _motionScope =>
      (widget.projectFilter, widget.downHosts.join(','), widget.state);

  void _changed() {
    if (mounted) setState(() {});
  }

  void _select(NowEntry entry) => widget.onSelect?.call(entry);

  List<AskAction> _rowActions(BuildContext context, NowEntry entry) =>
      _desk.rowActions(context, entry);

  /// The ask and its answers for the pane; an inbox answer that went through
  /// selects the next entry.
  ({Widget? card, bool hasReason}) _card(
    BuildContext context,
    NowEntry entry,
    List<NowGroup> groups,
  ) => _desk.card(
    context,
    entry,
    afterAnswer: (sent) => _answered(sent, entry, groups),
  );

  /// After an answer is sent: select the next entry, but only when it went
  /// through. A refusal leaves the pane on its ask, with the reason and *Try
  /// again* where the answer was given.
  Future<void> _answered(
    Future<void> sent,
    NowEntry entry,
    List<NowGroup> groups,
  ) async {
    try {
      await sent;
    } catch (_) {
      return;
    }
    // The inbox reports the outcome by rebuilding the screen with the ask's new
    // state, which is the frame after the answer completes: wait for it, so a
    // refusal is read as a refusal and not as the ask still waiting.
    await WidgetsBinding.instance.endOfFrame;
    if (!mounted) return;
    // A refusal leaves the ask in the queue as failed: the card says why and
    // offers *Try again*, and nothing is selected away from it.
    final key = entry.ask?.key;
    for (final ask in widget.asks) {
      if (ask.key == key && ask.state == inbox.AskState.failed) return;
    }
    if (widget.host != entry.host || widget.id != entry.id) return;
    _selectNext(groups, entry);
  }

  @override
  Widget build(BuildContext context) {
    final phone = MediaQuery.sizeOf(context).width < Layout.narrow;
    _desk.configure(
      // A phone has no pane beside the list: the card opens over it, unless
      // the selected entry's page already draws it.
      phone: phone ? context : null,
      pageOpen: widget.id != null && !widget.triage,
      draftFor: widget.draftFor,
      holdFor: widget.holdFor,
      itemAsksFor: widget.itemAsksFor,
      orders: widget.orders,
      statuses: widget.statuses,
      asks: widget.asks,
      now: widget.now,
      onAnswer: widget.onAnswer,
      // In the deck, *Answer* opens the item's full page: the list selection
      // it would otherwise make has the list as its Back.
      onSelect: widget.triage ? widget.onOpenFullPage : _select,
      onOpenFullPage: widget.onOpenFullPage,
      onOpenItem: widget.onOpenItem,
    );
    final state = widget.state;
    final blocked =
        state != null && state != StateKind.stale && state != StateKind.empty;
    final groups = _groups();
    if (phone) {
      return _phone(context, groups, blocked: blocked);
    }
    if (blocked) {
      return PageBody(title: 'Now', children: [_stateMessage(state)]);
    }
    final list = NowList(
      key: _listKey,
      groups: groups,
      now: widget.now,
      selectedHost: widget.host,
      selectedId: widget.id,
      showNeeds: widget.showNeeds,
      empty: state == StateKind.empty,
      staleAge: state == StateKind.stale
          ? (widget.staleAge ?? 'a while')
          : null,
      onSelect: widget.onSelect,
      actionsFor: _rowActions,
      menuFor: _desk.menu,
      onOpenFullPage: widget.onOpenFullPage,
      onCloseDetail: widget.onClose,
      projectFilter: widget.projectFilter,
      onClearProject: widget.onClearProject,
      moved: widget.moved,
      outlines: widget.outlines,
      statuses: widget.statuses,
      motionScope: _motionScope,
    );
    final selected = _selected(groups);
    if (selected == null) return list;
    final asked = _card(context, selected, groups);
    final detail = NowDetail(
      key: _detailKey(selected),
      entry: selected,
      now: widget.now,
      view: _viewFor(selected),
      model: widget.modelFor?.call(selected),
      spend: widget.spendFor?.call(selected),
      card: asked.card,
      cardHasReason: asked.hasReason,
      onOpenFullPage: widget.onOpenFullPage == null
          ? null
          : () => widget.onOpenFullPage!(selected),
      onOpenActivity: widget.onOpenActivity == null
          ? null
          : () => widget.onOpenActivity!(selected),
    );
    return LayoutBuilder(
      builder: (context, constraints) {
        if (constraints.maxWidth >= Layout.medium) {
          return NowList(
            key: _listKey,
            groups: groups,
            now: widget.now,
            selectedHost: widget.host,
            selectedId: widget.id,
            showNeeds: widget.showNeeds,
            empty: state == StateKind.empty,
            staleAge: list.staleAge,
            onSelect: widget.onSelect,
            actionsFor: _rowActions,
            menuFor: _desk.menu,
            onOpenFullPage: widget.onOpenFullPage,
            onCloseDetail: widget.onClose,
            projectFilter: widget.projectFilter,
            onClearProject: widget.onClearProject,
            moved: widget.moved,
            outlines: widget.outlines,
            statuses: widget.statuses,
            motionScope: _motionScope,
            beside: AnimatedSwitcher(
              duration: Motion.of(context, Motion.fast),
              child: detail,
            ),
          );
        }
        // Below `Layout.medium` the pane covers the list from the right edge
        // (the whole width on a phone), with its own close; the pane brings
        // the fill, so the list never shows through its header.
        final width = constraints.maxWidth < Layout.inspector
            ? constraints.maxWidth
            : Layout.inspector;
        return Stack(
          children: [
            Positioned.fill(child: list),
            Positioned(
              top: 0,
              bottom: 0,
              right: 0,
              child: NowDetail(
                key: _detailKey(selected),
                entry: selected,
                now: widget.now,
                view: _viewFor(selected),
                model: widget.modelFor?.call(selected),
                spend: widget.spendFor?.call(selected),
                card: asked.card,
                cardHasReason: asked.hasReason,
                width: width,
                onClose: widget.onClose,
                onOpenFullPage: widget.onOpenFullPage == null
                    ? null
                    : () => widget.onOpenFullPage!(selected),
                onOpenActivity: widget.onOpenActivity == null
                    ? null
                    : () => widget.onOpenActivity!(selected),
              ),
            ),
          ],
        );
      },
    );
  }

  /// Now on a phone: the list, and over it the selected entry's page. The
  /// list stays mounted under the page, so Back finds it where it was.
  Widget _phone(
    BuildContext context,
    List<NowGroup> all, {
    required bool blocked,
  }) {
    final loaded =
        widget.state == null ||
        widget.state == StateKind.empty ||
        widget.state == StateKind.stale;
    _triage.update(all, loaded: loaded);
    if (widget.triage) {
      final host = widget.host;
      final id = widget.id;
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        if (host != null && id != null) {
          final link = (host: host, id: id);
          if (_lastOpenLink != link) {
            _lastOpenLink = link;
            _triage.openAt(host, id);
          }
        }
        final missing = _triage.takeMissing();
        if (missing == null) return;
        if (widget.itemPageFor?.call(missing.host, missing.id) == null) {
          return;
        }
        widget.onOpenItem?.call(missing.host, missing.id);
      });
    }
    final entries = [for (final group in all) ...group.entries];
    final groups = [
      for (final group in all)
        NowGroup(group.kind, [
          for (final entry in group.entries)
            if ((_phoneHost == null || entry.host == _phoneHost) &&
                (_phoneProject == null || nowProjectOf(entry) == _phoneProject))
              entry,
        ]),
    ]..removeWhere((group) => group.entries.isEmpty);
    final list = NowPhoneList(
      key: _listKey,
      groups: groups,
      now: widget.now,
      actionsFor: _rowActions,
      allActionsFor: _desk.allActions,
      hosts: {for (final entry in entries) entry.host}.toList()..sort(),
      projects: [
        for (final name in {
          for (final entry in entries) ?nowProjectOf(entry),
        }.toList()..sort())
          (name, name),
      ],
      host: _phoneHost,
      project: _phoneProject,
      onHost: (host) => setState(() => _phoneHost = host),
      onProject: (project) => setState(() => _phoneProject = project),
      downHosts: widget.downHosts,
      showNeeds: widget.showNeeds,
      empty: widget.state == StateKind.empty,
      staleAge: widget.state == StateKind.stale
          ? (widget.staleAge ?? 'a while')
          : null,
      spendToday: widget.spendToday,
      state: blocked ? _stateMessage(widget.state!) : null,
      onSelect: widget.onSelect,
      moved: widget.moved,
      outlines: widget.outlines,
      statuses: widget.statuses,
      onNewWork: widget.onNewWork,
      triageCount: _triage.deck.length,
      onTriage: widget.onTriage == null
          ? null
          : () {
              _triage.restart();
              widget.onTriage!();
            },
      mode: widget.mode,
      onMode: widget.onMode,
      triage: ListenableBuilder(
        listenable: _triage,
        builder: (context, _) => NowTriageView(
          model: _triage,
          desk: _desk,
          groups: all,
          now: widget.now,
          downHosts: widget.downHosts,
          onOpen: (entry) => _triage.openAt(entry.host, entry.id),
          onList: () => widget.onMode?.call('list'),
        ),
      ),
    );
    final Widget? page;
    if (widget.triage) {
      final state = blocked ? _stateMessage(widget.state!) : null;
      page = ListenableBuilder(
        listenable: _triage,
        builder: (context, _) => TriagePage(
          model: _triage,
          desk: _desk,
          groups: all,
          now: widget.now,
          onBack: widget.onClose == null
              ? null
              : () {
                  _lastOpenLink = null;
                  widget.onClose!();
                },
          onFullItem: widget.onOpenFullPage,
          state: state,
        ),
      );
    } else {
      page = blocked ? null : _page(context, all);
    }
    return Stack(
      fit: StackFit.expand,
      children: [
        Offstage(offstage: page != null, child: list),
        ?page,
      ],
    );
  }

  /// The selected entry's page, or null when nothing is selected.
  Widget? _page(BuildContext context, List<NowGroup> groups) {
    final host = widget.host;
    final id = widget.id;
    if (host == null || id == null) return null;
    final entry = _selected(groups);
    // The item behind the selection, when its page draws the entry's ask: an
    // answered ask's selection still finds the item it was about.
    final ask = entry?.ask;
    final thread = ask?.thread?.id;
    final itemID = entry == null
        ? id.split(':').first
        : entry.order?.item.id ??
              (thread != null && ask!.id.startsWith('$thread:')
                  ? thread
                  : null);
    final back = widget.onClose;
    final item = itemID == null ? null : widget.itemPageFor?.call(host, itemID);
    final Widget page;
    if (item != null) {
      page = item;
    } else {
      final asked = entry == null ? null : _card(context, entry, groups);
      page = Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (back != null)
            Align(
              alignment: Alignment.centerLeft,
              child: BackLink('Now', onTap: back),
            ),
          Expanded(
            child: entry == null
                ? const Padding(
                    padding: EdgeInsets.all(Space.s16),
                    child: StateMessage.empty(
                      message: 'That is no longer waiting on anyone.',
                    ),
                  )
                : LayoutBuilder(
                    builder: (context, box) => NowDetail(
                      key: _detailKey(entry),
                      entry: entry,
                      now: widget.now,
                      view: _viewFor(entry),
                      model: widget.modelFor?.call(entry),
                      spend: widget.spendFor?.call(entry),
                      card: asked!.card,
                      cardHasReason: asked.hasReason,
                      width: box.maxWidth,
                      onOpenFullPage: widget.onOpenFullPage == null
                          ? null
                          : () => widget.onOpenFullPage!(entry),
                      onOpenActivity: widget.onOpenActivity == null
                          ? null
                          : () => widget.onOpenActivity!(entry),
                    ),
                  ),
          ),
        ],
      );
    }
    return PhoneBack(label: 'Now', onBack: back, child: page);
  }

  /// The entry the URL selects, when it is among [groups].
  NowEntry? _selected(List<NowGroup> groups) {
    final host = widget.host;
    final id = widget.id;
    if (host == null || id == null) return null;
    if (widget.triage) {
      return nowEntryNamed(
        [
          for (final group in groups)
            if (group.kind == NowGroupKind.needsYou ||
                group.kind == NowGroupKind.stopped)
              group,
        ],
        host,
        id,
      );
    }
    for (final group in groups) {
      for (final entry in group.entries) {
        if (entry.host == host && entry.id == id) return entry;
      }
    }
    return null;
  }

  WorkItemView? _viewFor(NowEntry entry) => _desk.viewFor(entry);

  /// Selects the next entry in the same group, or the next group's first
  /// entry when that group is empty, after an answer is sent.
  void _selectNext(List<NowGroup> groups, NowEntry selected) {
    final select = widget.onSelect;
    if (select == null) return;
    var groupIndex = -1;
    var entryIndex = -1;
    for (var g = 0; g < groups.length && groupIndex < 0; g++) {
      for (var e = 0; e < groups[g].entries.length; e++) {
        final entry = groups[g].entries[e];
        if (entry.host == selected.host && entry.id == selected.id) {
          groupIndex = g;
          entryIndex = e;
          break;
        }
      }
    }
    if (groupIndex < 0) return;
    final group = groups[groupIndex].entries;
    if (entryIndex + 1 < group.length) {
      select(group[entryIndex + 1]);
      return;
    }
    for (var g = groupIndex + 1; g < groups.length; g++) {
      if (groups[g].entries.isNotEmpty) {
        select(groups[g].entries.first);
        return;
      }
    }
  }

  Widget _stateMessage(StateKind state) {
    final retry = StateAction(
      'Read the fleet again',
      onTap: widget.onRetry ?? () {},
    );
    return switch (state) {
      StateKind.loading => const StateMessage.loading(
        shape: LoadingShape.rows,
        lines: 4,
      ),
      // Empty and stale draw through NowList, which keeps the list under
      // their message; build never reaches this method with either.
      StateKind.empty || StateKind.stale => const SizedBox.shrink(),
      StateKind.error => StateMessage.error(
        message: 'Now could not be read.',
        retry: retry,
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: 'The daemon',
        action: retry,
      ),
      StateKind.unauthorized => const StateMessage.unauthorized(),
      StateKind.planned => const StateMessage.planned(
        name: 'Now',
        note: 'Not built yet',
      ),
    };
  }
}
