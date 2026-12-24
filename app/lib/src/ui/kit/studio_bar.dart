import 'package:flutter/rendering.dart' show SemanticsRole;
import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'btn.dart';
import 'fit_row.dart';
import 'hairline.dart';
import 'icon_btn.dart';
import 'menu.dart';
import 'nav_panel.dart';
import 'page_bar.dart';
import 'pill.dart';
import 'press.dart';
import 'search_button.dart';
import 'surface.dart';
import 'tabs.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// An action a bar can move into its `⋯`: what it would offer as choices.
abstract interface class BarMenuSource {
  List<MenuChoice> get menuChoices;
}

/// The choices [action] stands for, so one that does not fit is never lost.
List<MenuChoice> menuChoicesOf(Widget action) => switch (action) {
  final BarMenuSource source => source.menuChoices,
  Btn(:final label, :final onTap) => [MenuChoice(label, '', onSelect: onTap)],
  IconBtn(:final tooltip, :final onTap) => [
    MenuChoice(tooltip, '', onSelect: onTap),
  ],
  Menu(:final choices) => choices,
  Tip(:final child, :final message) => [
    for (final choice in menuChoicesOf(child))
      MenuChoice(
        choice.name,
        choice.explanation.isEmpty ? message : choice.explanation,
        onSelect: choice.onSelect,
      ),
  ],
  _ => const [],
};

/// A filter in force, with the way out of it, as one of a page's actions.
class BarFilter extends StatelessWidget implements BarMenuSource {
  const BarFilter({
    super.key,
    required this.label,
    this.clearLabel,
    this.onClear,
    this.choices = const [],
    this.onShown,
  });

  /// Told, after a `StudioBar` has laid its actions out, whether this one is
  /// drawn: where it is not, it is only in the bar's `⋯`, and a page whose
  /// filter is in force says so itself.
  final ValueChanged<bool>? onShown;

  /// What may be chosen instead: with any, [label] is a button that offers
  /// them.
  final List<MenuChoice> choices;

  /// "Project: marshal".
  final String label;

  /// "Show every project", or null while nothing is filtered.
  final String? clearLabel;
  final VoidCallback? onClear;

  @override
  List<MenuChoice> get menuChoices => [
    if (clearLabel case final clear?)
      MenuChoice(clear, label, onSelect: onClear),
    ...choices,
  ];

  @override
  Widget build(BuildContext context) => Row(
    mainAxisSize: MainAxisSize.min,
    children: [
      Flexible(
        child: choices.isEmpty
            ? Pill(label)
            : Menu(
                choices: choices,
                anchor: (context, toggle) =>
                    Btn(label, icon: Glyphs.chevron_down, onTap: toggle),
              ),
      ),
      if (clearLabel case final clear?)
        IconBtn(Glyphs.xmark, tooltip: clear, onTap: onClear),
    ],
  );
}

/// The Studio's one bar on a wide window (design-system.md §10): the brand
/// mark over the navigation, the page's path and facts, the search centred in
/// the window, the page's actions, and the shell's fixed group.
///
/// The search and the fixed group sit where the window's width puts them,
/// whatever the page holds. The page's parts give way to the room that is
/// left: facts first, then actions into a `⋯`, then the title is shortened.
class StudioBar extends StatelessWidget {
  const StudioBar({
    super.key,
    required this.data,
    required this.expanded,
    required this.onToggle,
    required this.brandWidth,
    required this.onSearch,
    required this.searchShortcut,
    required this.fixed,
    this.brand = 'Marshal',
    this.searchLabel = 'Search or run a command',
  });

  final PageBarData data;
  final String brand;

  /// Whether the navigation is unfolded, which is when [brand] is written.
  final bool expanded;

  /// Folds or unfolds the navigation. Null where it cannot.
  final VoidCallback? onToggle;

  /// The navigation's own width, which the mark and the name sit over.
  final double brandWidth;

  final VoidCallback onSearch;
  final String searchShortcut;
  final String searchLabel;

  /// The shell's own controls at the end.
  final Widget fixed;

  /// The window's width in the text's own units: at twice the size the bar
  /// needs twice the width for the same layout.
  static double _room(BuildContext context) =>
      MediaQuery.sizeOf(context).width /
      MediaQuery.textScalerOf(context).scale(1);

  /// Whether there is room for today's spend beside the fixed group.
  static bool showsSpend(BuildContext context) =>
      _room(context) >= Layout.medium;

  /// Whether there is room for the gauge button to say its warning.
  static bool showsWarning(BuildContext context) =>
      _room(context) >= Layout.page;

  /// Whether there is room for that warning and today's spend together.
  static bool showsWarningAndSpend(BuildContext context) =>
      _room(context) >= Layout.barWarningAndSpend;

  /// Whether there is room to write *New* beside its plus.
  static bool showsNewLabel(BuildContext context) =>
      _room(context) >= Layout.barNewLabel;

  @override
  Widget build(BuildContext context) {
    final room = _room(context);
    final width = MediaQuery.sizeOf(context).width;
    final field = room >= Layout.barSearchIcon;
    final searchWidth = !field
        ? Sizes.control
        : room >= Layout.page
        ? Layout.barSearch
        : Layout.barSearchNarrow;
    final searchStart = (width - searchWidth) / 2;
    return Semantics(
      container: true,
      explicitChildNodes: true,
      role: SemanticsRole.navigation,
      label: 'Top bar',
      child: Surface.flush(
        level: SurfaceLevel.surface,
        bordered: false,
        radius: Radii.bar,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            ConstrainedBox(
              constraints: const BoxConstraints(
                minHeight: Layout.topBar - Sizes.border,
              ),
              child: Row(
                children: [
                  SizedBox(
                    width: searchStart,
                    child: Row(
                      children: [
                        SizedBox(width: brandWidth, child: _brand(context)),
                        const SizedBox(width: Space.s16),
                        Expanded(child: _title(context)),
                        const SizedBox(width: Space.s12),
                      ],
                    ),
                  ),
                  SizedBox(
                    width: searchWidth,
                    child: field
                        ? SearchButton(
                            label: searchLabel,
                            shortcut: searchShortcut,
                            onTap: onSearch,
                          )
                        : IconBtn(
                            Glyphs.search,
                            tooltip: searchLabel,
                            onTap: onSearch,
                          ),
                  ),
                  Expanded(
                    child: Padding(
                      padding: const EdgeInsets.symmetric(
                        horizontal: Space.s12,
                      ),
                      child: Row(
                        children: [
                          Expanded(
                            child: _Actions(
                              actions: data.actions,
                              maxShown: room < Layout.medium ? 2 : null,
                            ),
                          ),
                          const SizedBox(width: Space.s24),
                          fixed,
                        ],
                      ),
                    ),
                  ),
                ],
              ),
            ),
            const Hairline(),
          ],
        ),
      ),
    );
  }

  Widget _brand(BuildContext context) => Padding(
    padding: const EdgeInsets.only(left: Space.s8),
    child: Row(
      children: [
        BrandToggle(brand: brand, expanded: expanded, onToggle: onToggle),
        if (expanded) ...[
          const SizedBox(width: Space.s4),
          Expanded(
            child: Text(
              brand,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: Ember.of(context).bodyStrong,
            ),
          ),
        ],
      ],
    ),
  );

  Widget _title(BuildContext context) {
    if (data.views case final views?) {
      return LayoutBuilder(
        builder: (context, constraints) =>
            _titled(context, _views(context, views, constraints.maxWidth)),
      );
    }
    return _titled(context, null);
  }

  /// The view switch: tabs while the title keeps some room beside them, and
  /// otherwise one button that names the view on screen.
  Widget _views(BuildContext context, PageViews views, double room) {
    final e = Ember.of(context);
    double measure(String text, TextStyle style) {
      final painter = TextPainter(
        text: TextSpan(text: text, style: style),
        textDirection: Directionality.of(context),
        textScaler: MediaQuery.textScalerOf(context),
      )..layout();
      final width = painter.width;
      painter.dispose();
      return width;
    }

    // What is left of a long title: it says the rest in its tooltip.
    final title = measure(data.title, e.strong).clamp(0.0, Space.s32 * 4);
    final parent = data.parentLabel;
    final path = parent == null
        ? 0.0
        : measure('$parent /', e.body) + Space.s6 * 2;
    final fits =
        path + title + Space.s16 + Tabs.widthOf(context, views.labels) <= room;
    if (fits) {
      return Tabs(
        oneLine: true,
        index: views.index,
        tabs: [for (final label in views.labels) TabItem(label)],
        onChanged: views.onChanged,
      );
    }
    return Menu(
      choices: [
        for (final (i, label) in views.labels.indexed)
          MenuChoice(
            label,
            '',
            selected: i == views.index,
            onSelect: () => views.onChanged(i),
          ),
      ],
      anchor: (context, toggle) => Btn(
        views.labels[views.index],
        icon: Glyphs.chevron_down,
        onTap: toggle,
      ),
    );
  }

  Widget _titled(BuildContext context, Widget? views) {
    final e = Ember.of(context);
    final parent = data.parentLabel;
    final title = Semantics(
      header: true,
      headingLevel: 1,
      child: Tip(
        message: data.title,
        child: Text(
          data.title,
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
          style: e.strong,
        ),
      ),
    );
    return FitRow(
      gap: Space.s8,
      lead: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          if (parent != null) ...[
            Press(
              onTap: data.onParent,
              builder: (context, state) => Text(
                parent,
                maxLines: 1,
                style: e.body.tint(state.hovered ? e.fg : e.muted),
              ),
            ),
            const SizedBox(width: Space.s6),
            Text('/', style: e.body.tint(e.muted)),
            const SizedBox(width: Space.s6),
          ],
          Flexible(child: title),
          if (views != null) ...[const SizedBox(width: Space.s16), views],
        ],
      ),
      items: data.facts,
    );
  }
}

/// The page's actions, the ones that do not fit moved into a `⋯`.
class _Actions extends StatefulWidget {
  const _Actions({required this.actions, required this.maxShown});

  final List<Widget> actions;
  final int? maxShown;

  @override
  State<_Actions> createState() => _ActionsState();
}

class _ActionsState extends State<_Actions> {
  /// How many of the actions the row drew at its last layout: the rest take no
  /// keyboard focus and are what the `⋯` offers.
  int _shown = 0;
  int? _next;

  /// A page may hand several actions as one row; each gives way on its own.
  static Iterable<Widget> _flat(Iterable<Widget> actions) sync* {
    for (final action in actions) {
      if (action is Row && action is! BarMenuSource) {
        yield* _flat(action.children);
      } else if (action is! SizedBox) {
        yield action;
      }
    }
  }

  void _fit(int shown) {
    if (shown == (_next ?? _shown)) return;
    final scheduled = _next != null;
    _next = shown;
    if (scheduled) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final next = _next;
      _next = null;
      if (mounted && next != null && next != _shown) {
        setState(() => _shown = next);
      }
    });
  }

  @override
  Widget build(BuildContext context) {
    final actions = _flat(widget.actions).toList();
    final hidden = actions.skip(_shown);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      for (final (index, action) in actions.indexed) {
        if (action is BarFilter) {
          action.onShown?.call(index < (_next ?? _shown));
        }
      }
    });
    return FitRow(
      gap: Space.s8,
      alignEnd: true,
      maxShown: widget.maxShown,
      onFit: _fit,
      items: [
        for (final (index, action) in actions.indexed)
          ExcludeFocus(excluding: index >= _shown, child: action),
      ],
      // Built only while something is hidden, so it is never a second
      // "More actions" beside a page's own.
      more: hidden.isEmpty
          ? null
          : Menu(
              icon: true,
              choices: [for (final action in hidden) ...menuChoicesOf(action)],
              anchor: (context, toggle) => IconBtn(
                Glyphs.ellipsis,
                tooltip: 'More actions',
                onTap: toggle,
              ),
            ),
    );
  }
}
