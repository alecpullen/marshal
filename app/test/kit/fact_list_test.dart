import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('draws a muted word and its value per fact', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: FactList(
          facts: [
            Fact('Stops', '1 idle agent, “hello claude”'),
            Fact(
              'Stays',
              'The folder, its branches and its open pull requests',
            ),
          ],
        ),
      ),
    );
    expect(find.text('Stops'), findsOneWidget);
    expect(find.text('1 idle agent, “hello claude”'), findsOneWidget);
    expect(find.text('Stays'), findsOneWidget);
    expect(
      find.text('The folder, its branches and its open pull requests'),
      findsOneWidget,
    );
    expect(styleOf(tester, 'Stops').color, e.muted);
    expect(styleOf(tester, '1 idle agent, “hello claude”').color, e.fg);
  });

  testWidgets('the word sits in a fixed column', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: FactList(
          facts: [Fact('Stops', 'one value'), Fact('Hidden', 'another value')],
        ),
      ),
    );
    final first = tester.getTopLeft(find.text('one value')).dx;
    final second = tester.getTopLeft(find.text('another value')).dx;
    expect(second, moreOrLessEquals(first, epsilon: 1));
    expect(
      tester.getTopLeft(find.text('Hidden')).dx,
      moreOrLessEquals(tester.getTopLeft(find.text('Stops')).dx, epsilon: 1),
    );
  });

  testWidgets('a long value wraps beside the word rather than pushing it', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 320,
        child: FactList(
          facts: [
            Fact(
              'Ends',
              'Access outside apps have to it. You give that again yourself',
            ),
          ],
        ),
      ),
    );
    final value = find.text(
      'Access outside apps have to it. You give that again yourself',
    );
    expect(tester.getSize(value).height, greaterThan(e.small.fontSize!));
    expect(tester.takeException(), isNull);
  });
}
