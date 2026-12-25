import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'btn.dart';
import 'vocabulary.dart';
import 'large_title.dart';
import 'top_bar.dart';

/// How wide a page's content may grow (design-system.md §4).
enum PageWidth {
  /// 1180: a page with more than one column of content.
  full(Layout.page),

  /// 860: a page that is a single list.
  list(Layout.pageList);

  const PageWidth(this.max);

  final double max;
}

/// Every page that is not a thread (design-system.md §5): a title, an
/// optional subtitle, its actions, and its content, scrolling vertically
/// and stopping at its maximum width rather than stretching (§4).
///
/// Of the [actions], at most one is a primary `Btn` and it comes first.
///
/// Under a [TopBarScope] the heading and its actions are drawn by the scope's
/// bar, and the content sits beneath it; with no scope the page draws its own
/// heading, which is what the gallery and the kit's tests see.
class PageBody extends StatelessWidget {
  const PageBody({
    super.key,
    required this.title,
    this.subtitle,
    this.extras = const [],
    this.facts = const [],
    this.actions = const [],
    this.width = PageWidth.full,
    required this.children,
    this.large = false,
    this.titleActions = const [],
    this.parentLabel,
    this.onParent,
  });

  /// The page this one was opened from, named ahead of the title as a way
  /// back to it. A wide window draws it in the bar's path; a phone draws a
  /// Back control.
  final String? parentLabel;
  final VoidCallback? onParent;

  /// A phone tab's own page (D15): a large title that collapses as it
  /// scrolls, with [titleActions] in its row, in place of the bar.
  final bool large;

  /// `TitleButton`s, drawn only when [large].
  final List<Widget> titleActions;

  final String title;
  final String? subtitle;
  final List<Widget> extras;
  final List<Widget> facts;
  final List<Widget> actions;
  final PageWidth width;
  final List<Widget> children;

  @override
  Widget build(BuildContext context) {
    assert(() {
      final primaries = [
        for (final (i, a) in actions.indexed)
          if (a is Btn && a.primary) i,
      ];
      return primaries.isEmpty || (primaries.length == 1 && primaries[0] == 0);
    }(), 'PageBody: at most one primary action, and it comes first');

    if (large) return _large(context);

    final scope = TopBarScope.maybeOf(context);
    if (scope != null) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          scope.bar(
            title: title,
            parentLabel: parentLabel,
            onParent: onParent,
            subtitle: subtitle,
            extras: extras,
            facts: facts,
            actions: actions,
          ),
          Expanded(child: _scroll(context)),
        ],
      );
    }

    final e = Ember.of(context);
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final heading = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          title,
          maxLines: 2,
          overflow: TextOverflow.ellipsis,
          style: e.heading,
        ),
        if (subtitle != null) ...[
          const SizedBox(height: Space.s4),
          Text(subtitle!, style: e.body.tint(e.muted)),
        ],
      ],
    );
    final buttons = Wrap(
      spacing: Space.s8,
      runSpacing: Space.s8,
      children: actions,
    );

    return SingleChildScrollView(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        Layout.pageTop,
        Layout.pageSide,
        Space.s32,
      ),
      child: Center(
        child: ConstrainedBox(
          constraints: BoxConstraints(maxWidth: width.max),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (onParent != null) ...[
                Align(
                  alignment: Alignment.centerLeft,
                  child: Btn(
                    parentLabel ?? 'Back',
                    icon: Glyphs.chevron_left,
                    onTap: onParent,
                  ),
                ),
                const SizedBox(height: Space.s8),
              ],
              if (narrow || actions.isEmpty) ...[
                heading,
                if (actions.isNotEmpty) ...[
                  const SizedBox(height: Space.s12),
                  Align(alignment: Alignment.centerLeft, child: buttons),
                ],
              ] else
                Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Expanded(child: heading),
                    const SizedBox(width: Space.s16),
                    buttons,
                  ],
                ),
              const SizedBox(height: Space.s20),
              ...children,
            ],
          ),
        ),
      ),
    );
  }

  Widget _large(BuildContext context) {
    final e = Ember.of(context);
    return LargeTitleScaffold(
      title: title,
      scrollKey: PageStorageKey<String>('page-$title'),
      actions: titleActions,
      slivers: [
        SliverPadding(
          padding: const EdgeInsets.fromLTRB(
            Space.s16,
            Space.s8,
            Space.s16,
            Space.s32,
          ),
          sliver: SliverToBoxAdapter(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                if (subtitle case final subtitle?) ...[
                  Text(subtitle, style: e.small.tint(e.muted)),
                  const SizedBox(height: Space.s12),
                ],
                if (actions.isNotEmpty) ...[
                  Wrap(
                    spacing: Space.s8,
                    runSpacing: Space.s8,
                    children: actions,
                  ),
                  const SizedBox(height: Space.s12),
                ],
                ...children,
              ],
            ),
          ),
        ),
      ],
    );
  }

  /// The page's content: scrolling vertically and stopping at its maximum
  /// width, with no heading of its own when the bar above draws it.
  Widget _scroll(BuildContext context) => SingleChildScrollView(
    padding: const EdgeInsets.fromLTRB(
      Layout.pageSide,
      Layout.pageTop,
      Layout.pageSide,
      Space.s32,
    ),
    child: Center(
      child: ConstrainedBox(
        constraints: BoxConstraints(maxWidth: width.max),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: children,
        ),
      ),
    ),
  );
}
