import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('the field carries its hint and its chips', (tester) async {
    final controller = TextEditingController();
    addTearDown(controller.dispose);
    await pumpKit(
      tester,
      SizedBox(
        width: 500,
        child: Composer(
          controller: controller,
          hint: 'Reply to the agent…',
          mode: 'Act',
          model: 'qwen3-coder',
          onSend: () {},
        ),
      ),
    );
    expect(find.text('Reply to the agent…'), findsOneWidget);
    expect(find.text('Act'), findsOneWidget);
    expect(find.text('qwen3-coder'), findsOneWidget);
    expect(find.text('Send'), findsOneWidget);
    expect(find.text('Stop'), findsNothing);
  });

  testWidgets('no mode chip when the mode is unknown', (tester) async {
    final controller = TextEditingController();
    addTearDown(controller.dispose);
    await pumpKit(
      tester,
      SizedBox(
        width: 500,
        child: Composer(
          controller: controller,
          hint: 'Reply to the agent…',
          mode: null,
          onSend: () {},
        ),
      ),
    );
    // A mode nobody reported is no fact to state: the chip and its tooltip
    // are both left out, and the field still sends.
    expect(find.byType(Pill), findsNothing);
    expect(find.byTooltip('Permission mode'), findsNothing);
    expect(find.text('Send'), findsOneWidget);
  });

  testWidgets('the mode chip defaults to Ask', (tester) async {
    final controller = TextEditingController();
    addTearDown(controller.dispose);
    await pumpKit(
      tester,
      SizedBox(
        width: 500,
        child: Composer(controller: controller, hint: 'Reply to the agent…'),
      ),
    );
    // An omitted mode is the default, not an unknown one: every caller that
    // says nothing still draws the chip.
    expect(find.text('Ask'), findsOneWidget);
    expect(hasTip(tester, find.text('Ask'), 'Permission mode'), isTrue);
  });

  testWidgets('the chips lead and the actions trail', (tester) async {
    final controller = TextEditingController();
    addTearDown(controller.dispose);
    await pumpKit(
      tester,
      SizedBox(
        width: 700,
        child: Composer(
          controller: controller,
          hint: 'Reply to the agent…',
          mode: 'Act',
          model: 'qwen3-coder',
          onSend: () {},
        ),
      ),
    );

    // The row spans the composer: the chips start at its left edge and the
    // action ends at its right, rather than the whole row floating in the
    // middle of a centring column.
    final composer = tester.getRect(find.byType(Composer));
    final mode = tester.getRect(
      find.ancestor(of: find.text('Act'), matching: find.byType(Pill)),
    );
    final send = tester.getRect(find.byType(Btn));
    expect(mode.left - composer.left, lessThanOrEqualTo(Space.s12));
    expect(composer.right - send.right, lessThanOrEqualTo(Space.s8));
  });

  testWidgets('on a narrow composer the actions keep the end', (tester) async {
    final controller = TextEditingController();
    addTearDown(controller.dispose);
    Future<void> pump(double width) => pumpKit(
      tester,
      SizedBox(
        width: width,
        child: Composer(
          controller: controller,
          hint: 'Reply to the agent…',
          mode: 'Act',
          model: 'qwen3-coder',
          onSend: () {},
          // What a send carries sits with the chips, so the leading group is
          // what wraps first at a phone's width.
          chips: [
            ComposerChip(label: 'lib/src/theme.dart', onRemove: () {}),
            ComposerChip(label: 'notes.txt · 16 B', onRemove: () {}),
          ],
        ),
      ),
    );

    // A phone's width. Send holds the composer's end and the mode chip leads
    // it, as at 700: 390 still fits both groups on one row, because the chips
    // are given the row's spare width rather than sized to their content.
    await pump(390);
    final composer = tester.getRect(find.byType(Composer));
    final mode = tester.getRect(
      find.ancestor(of: find.text('Act'), matching: find.byType(Pill)),
    );
    final send = tester.getRect(
      find.ancestor(of: find.text('Send'), matching: find.byType(Btn)),
    );
    expect(composer.right - send.right, lessThanOrEqualTo(Space.s8));
    expect(mode.left - composer.left, lessThanOrEqualTo(Space.s12));
    // One row, not two: the actions sit beside the chips, not below them.
    expect(send.top, lessThan(mode.bottom));

    // Narrower still, the chips take a second run inside their half of the
    // row. The actions stay at the end — the defect was their landing at the
    // left when the group they shared a run with no longer fitted.
    await pump(320);
    final narrow = tester.getRect(find.byType(Composer));
    final narrowMode = tester.getRect(
      find.ancestor(of: find.text('Act'), matching: find.byType(Pill)),
    );
    final narrowSend = tester.getRect(
      find.ancestor(of: find.text('Send'), matching: find.byType(Btn)),
    );
    // The leading group took a second run, which is what makes the composer
    // taller at this width.
    expect(
      narrow.height,
      greaterThan(composer.height),
      reason: 'the chips take a second run',
    );
    // The actions stay at the composer's end: the defect this guards was their
    // landing at the left when the group they shared a run with no longer
    // fitted.
    expect(narrow.right - narrowSend.right, lessThanOrEqualTo(Space.s8));
    expect(narrowSend.left, greaterThan(narrowMode.left));
  });

  testWidgets('the effort chip sits beside the model chip', (tester) async {
    final controller = TextEditingController();
    addTearDown(controller.dispose);
    await pumpKit(
      tester,
      SizedBox(
        width: 500,
        child: Composer(
          controller: controller,
          hint: 'Reply to the agent…',
          mode: 'Act',
          model: 'Opus 5.6',
          modelTooltip: "Claude Agent's model",
          effort: 'High',
          effortTooltip: "Claude Agent's effort",
          onSend: () {},
        ),
      ),
    );
    expect(find.text('High'), findsOneWidget);
    expect(hasTip(tester, find.text('High'), "Claude Agent's effort"), isTrue);
    expect(
      hasTip(tester, find.text('Opus 5.6'), "Claude Agent's model"),
      isTrue,
    );
  });

  testWidgets('a running turn steers and offers Stop', (tester) async {
    var stops = 0;
    final controller = TextEditingController();
    addTearDown(controller.dispose);
    await pumpKit(
      tester,
      SizedBox(
        width: 500,
        child: Composer(
          controller: controller,
          hint: 'Steer the agent…',
          running: true,
          onSend: () {},
          onStop: () => stops++,
        ),
      ),
    );
    expect(find.text('Steer'), findsOneWidget);
    expect(find.text('Send'), findsNothing);
    await tester.tap(find.text('Stop'));
    expect(stops, 1);
  });

  testWidgets('a read-only session is one line saying why', (tester) async {
    final controller = TextEditingController();
    addTearDown(controller.dispose);
    await pumpKit(
      tester,
      SizedBox(
        width: 500,
        child: Composer(
          controller: controller,
          hint: 'Reply to the agent…',
          readOnly: true,
          readOnlyReason:
              'This session is in ask mode with no editing granted.',
        ),
      ),
    );
    expect(
      find.text('This session is in ask mode with no editing granted.'),
      findsOneWidget,
    );
    expect(
      styleOf(
        tester,
        'This session is in ask mode with no editing granted.',
      ).color,
      e.muted,
    );
    expect(find.byType(EditableText), findsNothing);
    expect(find.text('Send'), findsNothing);
  });

  testWidgets('every icon-only control is named by its tooltip', (
    tester,
  ) async {
    final controller = TextEditingController();
    addTearDown(controller.dispose);
    await pumpKit(
      tester,
      SizedBox(
        width: 500,
        child: Composer(
          controller: controller,
          hint: 'Reply to the agent…',
          mode: 'Act',
          model: 'qwen3-coder',
          onSend: () {},
        ),
      ),
    );
    // The paperclip is the one icon-only control, and it has no words of its
    // own, so its tooltip is its name.
    expect(find.byType(IconBtn), findsOneWidget);
    for (final button in tester.widgetList<IconBtn>(find.byType(IconBtn))) {
      expect(button.tooltip, isNotEmpty);
    }
    expect(hasTip(tester, find.text('Act'), 'Permission mode'), isTrue);
    expect(hasTip(tester, find.text('qwen3-coder'), 'Model'), isTrue);
  });

  testWidgets('the send button is disabled with no callback', (tester) async {
    final controller = TextEditingController();
    addTearDown(controller.dispose);
    await pumpKit(
      tester,
      SizedBox(
        width: 500,
        child: Composer(controller: controller, hint: 'Reply to the agent…'),
      ),
    );
    final send = tester.widget<Btn>(find.byType(Btn));
    expect(send.onTap, isNull);
  });

  group('a phone talk box', () {
    ComposerPick pickOf(String label, {String tail = ''}) => ComposerPick(
      label: label,
      tail: tail,
      tooltip: label,
      choices: const [],
    );

    Widget talkBox(
      TextEditingController controller,
      List<ComposerPick> picks,
    ) => Composer(
      controller: controller,
      hint: 'What do you want to build?',
      talk: true,
      mode: null,
      picks: picks,
      onSend: () {},
    );

    Future<void> pumpTalk(
      WidgetTester tester,
      Widget child, {
      required double width,
      double textScale = 1,
    }) => pumpKit(
      tester,
      Builder(
        builder: (context) => MediaQuery(
          data: MediaQuery.of(
            context,
          ).copyWith(textScaler: TextScaler.linear(textScale)),
          child: SizedBox(width: width, child: child),
        ),
      ),
      width: width + 32,
      height: 400,
    );

    testWidgets('the longest name shortens first', (tester) async {
      const short = 'One';
      const medium = 'Middle name';
      const long = 'A model name far too long for a phone row';
      final picks = [pickOf(short), pickOf(medium), pickOf(long)];
      final controller = TextEditingController();
      addTearDown(controller.dispose);

      await pumpTalk(
        tester,
        talkBox(controller, picks),
        width: 900,
      );
      final wide = {
        for (final label in [short, medium, long])
          label: tester.getSize(find.text(label)).width,
      };

      await pumpTalk(tester, talkBox(controller, picks), width: 480);
      expect(tester.getSize(find.text(short)).width, wide[short]);
      expect(tester.getSize(find.text(medium)).width, wide[medium]);
      expect(tester.getSize(find.text(long)).width, lessThan(wide[long]!));
      expect(tester.takeException(), isNull);
    });

    testWidgets('the effort is never cut', (tester) async {
      const effort = ' · High';
      const model = 'A very long model name that runs on and on';
      final picks = [
        pickOf('marshal'),
        pickOf('Marshal'),
        pickOf(model, tail: effort),
      ];
      final controller = TextEditingController();
      addTearDown(controller.dispose);

      await pumpTalk(tester, talkBox(controller, picks), width: 900);
      final tailWidth = tester.getSize(find.text(effort)).width;
      final modelWidth = tester.getSize(find.text(model)).width;

      await pumpTalk(tester, talkBox(controller, picks), width: 390);
      expect(tester.getSize(find.text(effort)).width, tailWidth);
      expect(tester.getSize(find.text(model)).width, lessThan(modelWidth));
      expect(tester.takeException(), isNull);
    });

    testWidgets('twice the text size wraps instead of clipping', (
      tester,
    ) async {
      final picks = [
        pickOf('marshal'),
        pickOf('Marshal'),
        pickOf('A very long model name', tail: ' · High'),
      ];
      final controller = TextEditingController();
      addTearDown(controller.dispose);

      await pumpTalk(
        tester,
        talkBox(controller, picks),
        width: 390,
        textScale: 2,
      );
      expect(
        find.ancestor(
          of: find.text('marshal'),
          matching: find.byType(Wrap),
        ),
        findsWidgets,
      );
      expect(find.text('marshal'), findsOneWidget);
      expect(find.text(' · High'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    testWidgets('a wide composer is unchanged', (tester) async {
      final picks = [
        pickOf('marshal'),
        pickOf('Marshal'),
        pickOf('qwen3-coder', tail: ' · High'),
      ];
      final controller = TextEditingController();
      addTearDown(controller.dispose);

      await pumpTalk(tester, talkBox(controller, picks), width: 900);
      expect(
        find.ancestor(
          of: find.text('marshal'),
          matching: find.byType(Wrap),
        ),
        findsWidgets,
      );
      // A wide window keeps the wrap, and every label reads whole.
      expect(
        tester.getSize(find.text('qwen3-coder')).width,
        greaterThan(tester.getSize(find.text('marshal')).width),
      );
      expect(tester.takeException(), isNull);
    });
  });
}
