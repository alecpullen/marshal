import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  Future<void> pumpPage(
    WidgetTester tester, {
    double width = 1440,
    PageWidth pageWidth = PageWidth.full,
    List<Widget>? actions,
  }) async {
    tester.view.physicalSize = Size(width, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: PageBody(
          title: 'Overview',
          subtitle: '8 threads across 3 projects',
          width: pageWidth,
          actions:
              actions ??
              [Btn.primary('New', onTap: () {}), Btn('Refresh', onTap: () {})],
          children: const [SizedBox(height: 40, child: Placeholder())],
        ),
      ),
    );
  }

  testWidgets('title in heading, subtitle muted, padded 24 and 20', (
    tester,
  ) async {
    await pumpPage(tester, width: 1000);
    expect(styleOf(tester, 'Overview').fontSize, e.heading.fontSize);
    expect(styleOf(tester, '8 threads across 3 projects').color, e.muted);
    final title = tester.getTopLeft(find.text('Overview'));
    expect(title.dy, Layout.pageTop);
    expect(title.dx, Layout.pageSide);
  });

  testWidgets('content stops at its maximum on a wide window', (tester) async {
    await pumpPage(tester);
    expect(tester.getSize(find.byType(Placeholder)).width, Layout.page);

    await pumpPage(tester, pageWidth: PageWidth.list);
    expect(tester.getSize(find.byType(Placeholder)).width, Layout.pageList);
  });

  testWidgets('actions sit beside the title, and below it when narrow', (
    tester,
  ) async {
    await pumpPage(tester, width: 1000);
    expect(
      tester.getTopLeft(find.text('New')).dy,
      lessThan(tester.getBottomLeft(find.text('Overview')).dy),
    );

    await pumpPage(tester, width: 390);
    expect(
      tester.getTopLeft(find.text('New')).dy,
      greaterThan(tester.getBottomLeft(find.text('Overview')).dy),
    );
    expect(tester.takeException(), isNull);
  });

  testWidgets('a second primary action, or one not first, is refused', (
    tester,
  ) async {
    await pumpPage(
      tester,
      actions: [
        Btn('Refresh', onTap: () {}),
        Btn.primary('New', onTap: () {}),
      ],
    );
    expect(tester.takeException(), isA<AssertionError>());
  });

  testWidgets('under a TopBarScope the page has no heading of its own', (
    tester,
  ) async {
    String? gotTitle;
    String? gotSubtitle;
    List<Widget>? gotExtras;
    List<Widget>? gotFacts;
    List<Widget>? gotActions;
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: TopBarScope(
          bar:
              ({
                required title,
                parentLabel,
                onParent,
                views,
                subtitle,
                extras = const [],
                facts = const [],
                actions = const [],
                usage,
              }) {
                gotTitle = title;
                gotSubtitle = subtitle;
                gotExtras = extras;
                gotFacts = facts;
                gotActions = actions;
                return TopBar(
                  title: title,
                  subtitle: subtitle,
                  extras: extras,
                  facts: facts,
                  actions: actions,
                  usage: usage,
                );
              },
          child: PageBody(
            title: 'Overview',
            subtitle: '8 threads across 3 projects',
            extras: const [Pill('2 running')],
            facts: const [Pill('All projects')],
            actions: [Btn.primary('New', onTap: () {})],
            children: const [
              SizedBox(key: ValueKey('body'), height: 40, child: Placeholder()),
            ],
          ),
        ),
      ),
    );

    expect(gotTitle, 'Overview');
    expect(gotSubtitle, '8 threads across 3 projects');
    expect(gotExtras, isNotEmpty);
    expect(gotFacts, isNotEmpty);
    expect(gotActions, isNotEmpty);
    expect(find.byType(TopBar), findsOneWidget);
    // The bar carries the title and the action: no second heading in the
    // scrolling content.
    expect(find.text('Overview'), findsOneWidget);
    expect(find.byType(Btn), findsOneWidget);
    expect(find.byType(TopBar), findsOneWidget);
    expect(find.byKey(const ValueKey('body')), findsOneWidget);
    // The body still scrolls, beneath the bar.
    expect(
      tester.getTopLeft(find.byKey(const ValueKey('body'))).dy,
      greaterThan(tester.getBottomLeft(find.byType(TopBar)).dy),
    );
    expect(find.byType(SingleChildScrollView), findsOneWidget);
  });
}
