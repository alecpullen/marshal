import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  late List<String> done;

  setUp(() => done = []);

  List<MenuChoice> choices() => [
    MenuChoice(
      'New thread',
      'Talk a feature through',
      onSelect: () => done.add('thread'),
    ),
    MenuChoice(
      'New agent',
      'A coding agent',
      onSelect: () => done.add('agent'),
    ),
  ];

  testWidgets('in a bar it is an icon button that opens the choices', (
    tester,
  ) async {
    await pumpKit(tester, NewButton(choices()), width: Layout.phone);
    expect(find.byType(IconBtn), findsOneWidget);
    await tester.tap(find.byTooltip('New'));
    await tester.pump();
    expect(done, isEmpty);
    await tester.tap(find.text('New agent'));
    await tester.pump();
    expect(done, ['agent']);
  });

  testWidgets('in a title row it is a round button like its neighbours', (
    tester,
  ) async {
    await pumpKit(
      tester,
      NewButton(choices(), large: true),
      width: Layout.phone,
    );
    expect(
      tester.getSize(find.byType(TitleButton)),
      const Size.square(Sizes.touch),
    );
    expect(
      tester.widget<TitleButton>(find.byType(TitleButton)).primary,
      isFalse,
    );
  });

  testWidgets('a large title under a scope ends its row with it', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: Layout.phone,
        height: 500,
        child: NewScope(
          choices: choices(),
          child: LargeTitleScaffold(
            title: 'Work',
            actions: [
              TitleButton(Glyphs.ellipsis, tooltip: 'More', onTap: () {}),
            ],
            slivers: const [],
          ),
        ),
      ),
      width: Layout.phone,
    );
    expect(
      tester.getTopLeft(find.byTooltip('New')).dx,
      greaterThan(tester.getTopLeft(find.byTooltip('More')).dx),
    );
  });
}
