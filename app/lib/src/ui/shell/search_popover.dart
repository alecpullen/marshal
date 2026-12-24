import 'package:flutter/services.dart' show LogicalKeyboardKey;
import 'package:flutter/widgets.dart';

import '../../model/floor_model.dart' show FloorOrderSummary;
import '../../model/nav_model.dart';
import '../../model/place.dart';
import '../../model/rack_model.dart' show RackSlot;
import '../kit/kit.dart';
import '../kit/press.dart';

/// What the bar's search is searching (design-system.md §5): everything, the
/// places and threads and projects, or the work items and workers.
enum SearchScope {
  all('All'),
  places('Places'),
  work('Work items');

  const SearchScope(this.label);

  final String label;
}

/// The bar's search: one `Field.search` with its popover below it, open while
/// the field has focus or holds text.
///
/// The popover lists one result list under a [Tabs] of `All`, `Places` and
/// `Work items`. `Places` is [searchNav]'s ranked places, threads and
/// projects; `Work items` is [searchWork]'s orders and workers. Enter opens
/// the first result of the active scope; Escape calls [onClose].
class SearchPopover extends StatefulWidget {
  const SearchPopover({
    super.key,
    required this.controller,
    required this.focusNode,
    required this.query,
    required this.fixed,
    required this.projects,
    required this.workItems,
    required this.workers,
    required this.onQuery,
    required this.onSelect,
    required this.onOpenWorkItem,
    required this.onClose,
  });

  final TextEditingController controller;
  final FocusNode? focusNode;
  final String query;
  final List<NavPlace> fixed;
  final List<NavProject> projects;
  final List<FloorOrderSummary> workItems;
  final List<RackSlot> workers;
  final ValueChanged<String> onQuery;
  final ValueChanged<Place> onSelect;
  final void Function(String host, String itemID) onOpenWorkItem;
  final VoidCallback onClose;

  /// The popover's width, which its rows wrap within.
  static const double width = Layout.inspectorFloor;

  @override
  State<SearchPopover> createState() => _SearchPopoverState();
}

class _SearchPopoverState extends State<SearchPopover> {
  final _menu = MenuController();
  final _panel = FocusScopeNode(debugLabel: 'Search');
  final _own = FocusNode(debugLabel: 'Bar search');

  FocusNode get _focus => widget.focusNode ?? _own;

  SearchScope _scope = SearchScope.all;

  bool get _open => _focus.hasFocus || widget.controller.text.isNotEmpty;

  @override
  void initState() {
    super.initState();
    _focus.addListener(_sync);
    widget.controller.addListener(_sync);
  }

  @override
  void didUpdateWidget(SearchPopover old) {
    super.didUpdateWidget(old);
    if (old.focusNode != widget.focusNode) {
      (old.focusNode ?? _own).removeListener(_sync);
      _focus.addListener(_sync);
    }
    if (old.controller != widget.controller) {
      old.controller.removeListener(_sync);
      widget.controller.addListener(_sync);
    }
    _sync();
  }

  @override
  void dispose() {
    _focus.removeListener(_sync);
    widget.controller.removeListener(_sync);
    _panel.dispose();
    _own.dispose();
    super.dispose();
  }

  /// Opens and closes the panel to match the field: it is open while the field
  /// has focus or holds text.
  void _sync() {
    if (!mounted) return;
    final open = _open;
    if (open && !_menu.isOpen) {
      _menu.open();
    } else if (!open && _menu.isOpen) {
      _menu.close();
    }
  }

  /// The results of [scope], each with what opening it does, or null when the
  /// worker it names is a lane with no item to open.
  List<_Hit> _hits(SearchScope scope) {
    final query = widget.query;
    if (query.trim().isEmpty) return const [];
    final places = searchNav(widget.fixed, widget.projects, query);
    final work = searchWork(widget.workItems, widget.workers, query);
    return [
      if (scope != SearchScope.work) ...[
        for (final place in places.places)
          _Hit(place.label, onTap: () => widget.onSelect(Place(place.kind))),
        for (final thread in places.threads)
          _Hit(
            thread.title,
            detail: projectName(thread.project),
            onTap: () => widget.onSelect(
              Place(PlaceKind.thread, host: thread.host, id: thread.id),
            ),
          ),
        for (final project in places.projects)
          _Hit(
            project.name,
            onTap: () =>
                widget.onSelect(Place(PlaceKind.project, id: project.id)),
          ),
      ],
      if (scope != SearchScope.places) ...[
        for (final order in work.items)
          _Hit(
            order.code,
            detail:
                '${order.item.title} · ${order.projectName} · ${order.host}',
            onTap: () => widget.onOpenWorkItem(order.host, order.item.id),
          ),
        for (final slot in work.workers)
          _Hit(
            slot.role,
            detail: '${slot.host} · ${slot.detail}',
            onTap: slot.itemId == null
                ? null
                : () => widget.onOpenWorkItem(slot.host, slot.itemId!),
          ),
      ],
    ];
  }

  void _choose(VoidCallback open) {
    open();
    widget.onClose();
  }

  /// Escape empties the search, closes the panel and lets the keyboard go, so
  /// the place's own shortcuts work again.
  void _escape() {
    _focus.unfocus();
    widget.onClose();
  }

  /// Enter opens the first result of the active scope, when it opens anything.
  void _openFirst() {
    final hits = [
      for (final hit in _hits(_scope))
        if (hit.onTap != null) hit,
    ];
    if (hits.isEmpty) return;
    _choose(hits.first.onTap!);
  }

  @override
  Widget build(BuildContext context) {
    final anchor = RawMenuAnchor(
      controller: _menu,
      consumeOutsideTaps: true,
      overlayBuilder: (context, info) {
        final e = Ember.of(context);
        final below = info.anchorRect.bottomLeft + const Offset(0, Space.s4);
        final left = below.dx.clamp(
          0.0,
          (info.overlaySize.width - SearchPopover.width).clamp(
            0.0,
            double.infinity,
          ),
        );
        final hits = _hits(_scope);
        final blank = widget.query.trim().isEmpty;
        return Positioned(
          left: left,
          top: below.dy,
          width: SearchPopover.width,
          child: TapRegion(
            groupId: info.tapRegionGroupId,
            onTapOutside: (_) => _menu.close(),
            child: Shortcuts(
              shortcuts: const {
                SingleActivator(LogicalKeyboardKey.escape): DismissIntent(),
              },
              child: Actions(
                actions: {
                  DismissIntent: CallbackAction<DismissIntent>(
                    onInvoke: (_) {
                      _escape();
                      return null;
                    },
                  ),
                },
                child: FocusScope(
                  node: _panel,
                  child: Appear(
                    child: DecoratedBox(
                      decoration: BoxDecoration(
                        color: e.bg,
                        border: Border.all(
                          color: e.border,
                          width: Sizes.border,
                        ),
                        borderRadius: BorderRadius.circular(Radii.panel),
                      ),
                      child: Padding(
                        padding: const EdgeInsets.all(Space.s4),
                        child: Column(
                          mainAxisSize: MainAxisSize.min,
                          crossAxisAlignment: CrossAxisAlignment.stretch,
                          children: [
                            Tabs(
                              tabs: [
                                for (final scope in SearchScope.values)
                                  TabItem(scope.label),
                              ],
                              index: _scope.index,
                              onChanged: (i) => setState(
                                () => _scope = SearchScope.values[i],
                              ),
                            ),
                            const SizedBox(height: Space.s8),
                            if (!blank && hits.isEmpty)
                              Padding(
                                padding: const EdgeInsets.symmetric(
                                  horizontal: Space.s8,
                                  vertical: Space.s6,
                                ),
                                child: Text(
                                  'Nothing is called “${widget.query.trim()}”',
                                  style: e.small.tint(e.muted),
                                ),
                              ),
                            for (final hit in hits) _Row(hit, onTap: _choose),
                          ],
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ),
        );
      },
      builder: (context, controller, child) => Tip(
        message: 'Find an agent, project, work item or worker',
        child: CallbackShortcuts(
          // Escape empties the search and lets the keyboard go, so the place's
          // own shortcuts work again.
          bindings: {const SingleActivator(LogicalKeyboardKey.escape): _escape},
          child: Field.search(
            controller: widget.controller,
            hint: 'Search places and work',
            focusNode: _focus,
            onChanged: widget.onQuery,
            onSubmitted: (_) => _openFirst(),
          ),
        ),
      ),
    );
    // In a Row the field's own width is unbounded (the bar's search slot);
    // a bounded parent, such as a Sheet or the bar's open row, sizes it. The
    // `SizedBox` stays in both cases, so a change of constraints rebuilds
    // nothing but its width.
    return LayoutBuilder(
      builder: (context, constraints) => SizedBox(
        width: constraints.hasBoundedWidth
            ? constraints.maxWidth
            : Layout.rackSlotMax,
        child: anchor,
      ),
    );
  }
}

/// One result row: what it says, and what opening it does — null for a fact
/// that opens nothing, such as a lane whose worker has no item.
@immutable
class _Hit {
  const _Hit(this.title, {this.detail, this.onTap});

  final String title;
  final String? detail;
  final VoidCallback? onTap;
}

class _Row extends StatelessWidget {
  const _Row(this.hit, {required this.onTap});

  final _Hit hit;
  final void Function(VoidCallback open) onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final detail = hit.detail;
    final body = Padding(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s8,
        vertical: Space.s6,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            hit.title,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: e.body,
          ),
          if (detail != null)
            Text(
              detail,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: e.small.tint(e.muted),
            ),
        ],
      ),
    );
    final open = hit.onTap;
    if (open == null) return body;
    return Press(
      onTap: () => onTap(open),
      ringInside: true,
      builder: (context, state) => DecoratedBox(
        decoration: BoxDecoration(
          color: state.hovered ? e.hover : null,
          borderRadius: BorderRadius.circular(Radii.control),
        ),
        child: body,
      ),
    );
  }
}
