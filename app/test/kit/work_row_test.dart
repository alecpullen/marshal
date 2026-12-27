import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  Widget row({
    Status status = Status.failed,
    List<AskAction> actions = const [],
    bool selected = false,
    VoidCallback? onTap,
    WorkRowForm form = WorkRowForm.wide,
  }) => SizedBox(
    width: 720,
    child: WorkRow(
      status: status,
      title: 'Restack after the rebase',
      sentence: 'main moved 3 commits since the plan',
      stage: const StageMarker(
        stages: 5,
        current: 1,
        status: Status.failed,
        tooltip: 'Implement · round 1 of 3',
      ),
      where: 'marshal · studio-box',
      age: '5h',
      actions: actions,
      selected: selected,
      onTap: onTap,
      form: form,
    ),
  );

  testWidgets('wide shows title, sentence, where and age', (tester) async {
    await pumpKit(tester, row());
    expect(find.text('Restack after the rebase'), findsOneWidget);
    expect(find.text('main moved 3 commits since the plan'), findsOneWidget);
    expect(find.text('marshal · studio-box'), findsOneWidget);
    expect(find.text('5h'), findsOneWidget);
    expect(find.byType(StageMarker), findsOneWidget);
  });

  testWidgets('narrow hides the stage', (tester) async {
    await pumpKit(tester, row(form: WorkRowForm.narrow));
    expect(find.byType(StageMarker), findsNothing);
    expect(find.text('Restack after the rebase'), findsOneWidget);
  });

  testWidgets('a stopped row colours its sentence err', (tester) async {
    await pumpKit(tester, row(status: Status.failed));
    expect(styleOf(tester, 'main moved 3 commits since the plan').color, e.err);

    await pumpKit(tester, row(status: Status.running));
    expect(
      styleOf(tester, 'main moved 3 commits since the plan').color,
      e.muted,
    );
  });

  testWidgets('tapping the row calls onTap but tapping a button does not', (
    tester,
  ) async {
    var rows = 0;
    var drops = 0;
    await pumpKit(
      tester,
      row(
        actions: [AskAction('Drop it', primary: true, onTap: () => drops++)],
        onTap: () => rows++,
      ),
    );
    await tester.tap(find.text('Restack after the rebase'));
    expect(rows, 1);
    expect(drops, 0);

    await tester.tap(find.text('Drop it'));
    expect(rows, 1);
    expect(drops, 1);
  });

  testWidgets('a menu sits at the row\'s end and does not open the row', (
    tester,
  ) async {
    var rows = 0;
    var held = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 720,
        child: WorkRow(
          status: Status.running,
          title: 'A row',
          sentence: 'A sentence',
          age: '1m',
          menu: [MenuChoice('Hold', 'You have it', onSelect: () => held++)],
          onTap: () => rows++,
        ),
      ),
    );
    await tester.tap(find.byIcon(Glyphs.ellipsis));
    await tester.pump();
    await tester.tap(find.text('Hold'));
    await tester.pump();
    expect((rows, held), (0, 1));
  });

  test('more than two actions asserts', () {
    expect(
      () => WorkRow(
        status: Status.needsYou,
        title: 'A row',
        sentence: 'A sentence',
        age: '1m',
        actions: const [
          AskAction('One', onTap: null),
          AskAction('Two', onTap: null),
          AskAction('Three', onTap: null),
        ],
      ),
      throwsAssertionError,
    );
  });

  testWidgets('its semantics label names the status', (tester) async {
    final handle = tester.ensureSemantics();
    await pumpKit(tester, row(status: Status.failed));
    final node = tester.getSemantics(find.byType(WorkRow));
    expect(node.label, contains('Failed'));
    handle.dispose();
  });

  testWidgets('a status tip replaces the status word everywhere it is said', (
    tester,
  ) async {
    final handle = tester.ensureSemantics();
    await pumpKit(
      tester,
      WorkRow(
        status: Status.ready,
        statusTip: 'Done',
        title: 'Checked Journal patches again',
        sentence: 'Known flaky test, now passing',
        age: '3m',
      ),
    );
    expect(tester.widget<Dot>(find.byType(Dot)).tooltip, 'Done');
    final label = tester.getSemantics(find.byType(WorkRow)).label;
    expect(label, contains('Done'));
    expect(label, isNot(contains('Ready')));
    handle.dispose();
  });

  const high = RowPriority(RowPriorityLevel.high, tooltip: 'Do this first');
  const moved = RowMoved(when: 'Moved · 5m ago', what: 'Stage: Plan → Checks');

  Widget tailed({
    WorkRowForm form = WorkRowForm.list,
    String sentence = 'Resolving a conflict',
    RowTail tail = const RowTail(priority: high, moved: moved),
    RowWarning? warning,
    bool selected = false,
    bool flush = false,
    bool peeked = false,
    List<AskAction> actions = const [],
    VoidCallback? onTap,
    double width = 360,
    double scale = 1,
    String age = '3m',
  }) => MediaQuery(
    data: MediaQueryData(textScaler: TextScaler.linear(scale)),
    child: SizedBox(
      width: width,
      child: WorkRow(
        status: Status.running,
        title: 'Model and effort menus',
        sentence: sentence,
        age: age,
        selected: selected,
        form: form,
        flush: flush,
        peeked: peeked,
        actions: actions,
        onTap: onTap,
        tail: tail,
        warning: warning,
      ),
    ),
  );

  /// The dot of a row that moved.
  final dot = find.byWidgetPredicate(
    (widget) =>
        widget is DecoratedBox &&
        widget.decoration is BoxDecoration &&
        (widget.decoration as BoxDecoration).shape == BoxShape.circle &&
        (widget.decoration as BoxDecoration).color == e.accent,
  );

  for (final form in WorkRowForm.values) {
    testWidgets('the tail ends the sentence line of a ${form.name} row, two '
        'lines and no pill', (tester) async {
      await pumpKit(tester, tailed(form: form, tail: const RowTail()));
      final plain = tester.getSize(find.byType(WorkRow)).height;

      var opened = 0;
      await pumpKit(tester, tailed(form: form, onTap: () => opened++));
      expect(tester.getSize(find.byType(WorkRow)).height, plain);
      expect(find.byType(Pill), findsNothing);

      final row = tester.getRect(find.byType(WorkRow));
      final word = tester.getRect(find.text('High'));
      final mark = tester.getRect(dot);
      final sentence = tester.getRect(find.text('Resolving a conflict'));
      expect(word.top, sentence.top, reason: 'on the sentence line');
      expect(word.right, lessThan(mark.left), reason: 'the dot is last');
      expect(mark.size, const Size.square(Space.s6));
      expect(sentence.right, lessThanOrEqualTo(word.left));
      expect(row.contains(mark.center), isTrue);

      await tester.tap(find.text('High'));
      expect(opened, 1, reason: 'the tail is still the row');
    });

    testWidgets('dots line up with and without a priority in a ${form.name} '
        'row', (tester) async {
      await pumpKit(tester, tailed(form: form));
      final beside = tester.getRect(dot).right;
      await pumpKit(
        tester,
        tailed(
          form: form,
          age: '12h',
          tail: const RowTail(moved: moved),
        ),
      );
      expect(tester.getRect(dot).right, beside);
    });
  }

  testWidgets('a wide row with actions keeps its dot where a bare one has it', (
    tester,
  ) async {
    await pumpKit(tester, tailed(form: WorkRowForm.wide, width: 720));
    final bare = tester.getRect(dot).right;
    await pumpKit(
      tester,
      tailed(
        form: WorkRowForm.wide,
        width: 720,
        actions: [AskAction('Answer', onTap: () {})],
      ),
    );
    expect(tester.getRect(dot).right, bare);
  });

  testWidgets('priority is a word in its ink, and the dot is accent', (
    tester,
  ) async {
    for (final (level, ink) in [
      (RowPriorityLevel.urgent, e.err),
      (RowPriorityLevel.high, e.fg),
      (RowPriorityLevel.low, e.muted),
    ]) {
      await pumpKit(
        tester,
        tailed(
          tail: RowTail(priority: RowPriority(level, tooltip: 'why')),
        ),
      );
      expect(styleOf(tester, level.word).color, ink);
      expect(dot, findsNothing);
    }
  });

  testWidgets('the tail tooltips say why and what changed', (tester) async {
    await pumpKit(tester, tailed());
    final tips = tester
        .widgetList<Tip>(find.byType(Tip))
        .map((tip) => tip.message);
    expect(
      tips,
      containsAll(['Do this first', 'Moved · 5m ago\nStage: Plan → Checks']),
    );
  });

  testWidgets('a long turn leads the sentence, its usual time in needs-you '
      'ink', (tester) async {
    await pumpKit(
      tester,
      tailed(
        sentence: 'on studio',
        warning: const RowWarning.longTurn(
          'Reviewing for 21m',
          time: '21m',
          usual: 'usually 9m',
        ),
      ),
    );
    final line = find.text('Reviewing for 21m, usually 9m · on studio');
    expect(line, findsOneWidget);
    final inks = <String, Color?>{};
    tester.widget<Text>(line).textSpan!.visitChildren((span) {
      if (span is TextSpan && span.text != null) {
        inks[span.text!] = span.style?.color;
      }
      return true;
    });
    expect(inks['usually 9m'], e.warn);
    expect(inks['Reviewing for 21m, '], isNull);
  });

  testWidgets('a long turn too long for its row drops who is doing what, '
      'and keeps it in the tooltip and the label', (tester) async {
    const full = 'Implementing for 1h 22m, usually 19m';
    Finder line(String words) => find.text(words, findRichText: true);
    final handle = tester.ensureSemantics();
    Future<void> pump(double width, {WorkRowForm form = WorkRowForm.list}) =>
        pumpKit(
          tester,
          tailed(
            width: width,
            form: form,
            flush: form == WorkRowForm.narrow,
            sentence: '',
            warning: const RowWarning.longTurn(
              'Implementing for 1h 22m',
              time: '1h 22m',
              usual: 'usually 19m',
            ),
          ),
        );
    Iterable<String?> tips() =>
        tester.widgetList<Tip>(find.byType(Tip)).map((tip) => tip.message);

    await pump(600);
    expect(line(full), findsOneWidget);
    expect(tips(), isNot(contains(full)));

    await pump(304);
    expect(line('1h 22m, usually 19m'), findsOneWidget);
    expect(line(full), findsNothing);
    expect(tips(), contains(full));
    expect(tester.getSemantics(find.byType(WorkRow)).label, contains(full));

    // With less room still, the usual time is what is left.
    await pump(160);
    expect(line('usually 19m'), findsOneWidget);
    expect(tips(), contains(full));

    // A phone's row has two lines, and keeps the whole phrase.
    await pump(304, form: WorkRowForm.narrow);
    expect(tester.takeException(), isNull);
    expect(line(full), findsOneWidget);
    handle.dispose();
  });

  testWidgets('a warning follows the sentence', (tester) async {
    await pumpKit(
      tester,
      tailed(width: 520, warning: const RowWarning('last repair round')),
    );
    expect(
      find.text('Resolving a conflict · last repair round', findRichText: true),
      findsOneWidget,
    );
  });

  testWidgets('the row says the priority, what moved, then the warning', (
    tester,
  ) async {
    final handle = tester.ensureSemantics();
    await pumpKit(
      tester,
      tailed(warning: const RowWarning('last repair round')),
    );
    expect(
      tester.getSemantics(find.byType(WorkRow)).label,
      startsWith(
        'Model and effort menus, Running, Resolving a conflict, '
        'High priority, Moved · 5m ago, Stage: Plan → Checks, '
        'last repair round',
      ),
    );
    handle.dispose();
  });

  testWidgets('a cut sentence says itself in a tooltip, a whole one does not', (
    tester,
  ) async {
    const long = 'Reviewer is reading every file the plan names, one by one';
    Iterable<String?> tips() =>
        tester.widgetList<Tip>(find.byType(Tip)).map((tip) => tip.message);
    await pumpKit(tester, tailed(sentence: long, width: 300));
    expect(tips(), contains(long));
    await pumpKit(tester, tailed(sentence: long, width: 300, peeked: true));
    expect(tips(), isNot(contains(long)));
    await pumpKit(tester, tailed(sentence: 'Reading', width: 300));
    expect(tips(), isNot(contains('Reading')));
  });

  testWidgets('the tail is never cut, at 130% text in a narrow column', (
    tester,
  ) async {
    await pumpKit(tester, tailed(width: 600, scale: 1.3));
    final whole = tester.getSize(find.text('High'));
    await pumpKit(
      tester,
      tailed(
        width: 240,
        scale: 1.3,
        warning: const RowWarning.longTurn(
          'Implementing for 1h 21m',
          time: '1h 21m',
          usual: 'usually 19m',
        ),
      ),
    );
    expect(tester.takeException(), isNull);
    expect(tester.getSize(find.text('High')), whole);
    expect(
      tester.getRect(dot).right,
      lessThanOrEqualTo(tester.getRect(find.byType(WorkRow)).right),
    );
  });

  testWidgets('a phone row keeps the tail on the first line of a sentence of '
      'two, no taller than without it', (tester) async {
    const long = 'Should the capture branch keep the old shim for one more?';
    Widget phone(RowTail tail) => tailed(
      form: WorkRowForm.narrow,
      flush: true,
      sentence: long,
      tail: tail,
    );
    await pumpKit(tester, phone(const RowTail()));
    final plain = tester.getSize(find.byType(WorkRow)).height;
    await pumpKit(tester, phone(const RowTail(priority: high, moved: moved)));
    expect(tester.getSize(find.byType(WorkRow)).height, plain);
    expect(
      tester.getTopLeft(find.text('High')).dy,
      tester.getTopLeft(find.text(long)).dy,
    );
  });

  testWidgets('a phone ask titled by its question has the tail on the title '
      'line', (tester) async {
    await pumpKit(
      tester,
      tailed(form: WorkRowForm.narrow, flush: true, sentence: ''),
    );
    expect(
      tester.getTopLeft(find.text('High')).dy,
      closeTo(
        tester.getTopLeft(find.text('Model and effort menus')).dy,
        Space.s4,
      ),
    );
  });

  testWidgets('the age says the exact time', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 720,
        child: WorkRow(
          status: Status.running,
          title: 'Restack after the rebase',
          sentence: 'main moved',
          age: '5h',
          ageTip: '2026-11-17 06:12 UTC',
        ),
      ),
    );
    expect(hasTip(tester, find.text('5h'), '2026-11-17 06:12 UTC'), isTrue);
  });

  testWidgets("a phone's row does not", (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 390,
        child: WorkRow(
          status: Status.running,
          title: 'Restack after the rebase',
          sentence: 'main moved',
          age: '5h',
          ageTip: '2026-11-17 06:12 UTC',
          flush: true,
        ),
      ),
    );
    expect(hasTip(tester, find.text('5h'), '2026-11-17 06:12 UTC'), isFalse);
  });

  testWidgets('a numbered row says its place and draws no dot', (tester) async {
    final handle = tester.ensureSemantics();
    await pumpKit(
      tester,
      WorkRow(
        status: Status.idle,
        number: 1,
        statusTip: 'Queued',
        title: 'Prioritize intake queue labels',
        sentence: 'Starts next',
        age: '2m',
      ),
    );
    expect(find.byType(Dot), findsNothing);
    expect(find.text('1'), findsOneWidget);
    expect(styleOf(tester, '1').color, e.faint);
    final label = tester.getSemantics(find.byType(WorkRow)).label;
    expect(label, contains('number 1 in the queue'));
    expect(
      'in the queue'.allMatches(label).length,
      1,
      reason: 'the row says its place once, not twice',
    );
    expect(hasTip(tester, find.text('1'), 'Queued'), isTrue);
    handle.dispose();
  });

  testWidgets('the handle is drawn on hover and on focus, and takes no room '
      'otherwise', (tester) async {
    const handleKey = ValueKey('grip');
    Widget row() => SizedBox(
      width: 360,
      child: WorkRow(
        status: Status.idle,
        number: 1,
        title: 'Prioritize intake queue labels',
        sentence: 'Starts next',
        age: '2m',
        form: WorkRowForm.list,
        onTap: () {},
        grip: const SizedBox(key: handleKey, width: 13, height: 13),
      ),
    );
    await pumpKit(tester, row());
    expect(find.byKey(handleKey), findsNothing);
    final plain = tester.getSize(find.byType(WorkRow)).height;

    final mouse = await hover(
      tester,
      find.text('Prioritize intake queue labels'),
    );
    expect(find.byKey(handleKey), findsOneWidget);
    await mouse.moveTo(const Offset(1, 1));
    await tester.pump();
    expect(find.byKey(handleKey), findsNothing);

    expect(tester.getSize(find.byType(WorkRow)).height, plain);
  });

  testWidgets('the handle is drawn on focus', (tester) async {
    const handleKey = ValueKey('grip');
    await pumpKit(
      tester,
      SizedBox(
        width: 360,
        child: WorkRow(
          status: Status.idle,
          number: 1,
          title: 'Prioritize intake queue labels',
          sentence: 'Starts next',
          age: '2m',
          form: WorkRowForm.list,
          onTap: () {},
          grip: const SizedBox(key: handleKey, width: 13, height: 13),
        ),
      ),
    );
    expect(find.byKey(handleKey), findsNothing);
    await tester.sendKeyEvent(LogicalKeyboardKey.tab);
    await tester.pump();
    expect(find.byKey(handleKey), findsOneWidget);
  });

  testWidgets('pressing the tag does not open the row', (tester) async {
    var rows = 0;
    var tags = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 720,
        child: WorkRow(
          status: Status.running,
          title: 'Telemetry host reachability chips',
          sentence: 'Reviewer reading telemetry_bar.dart',
          age: '12m',
          onTap: () => rows++,
          tail: RowTail(
            set: RowSet(
              'The queue spec',
              tooltip: 'Show only the items submitted together',
              onTap: () => tags++,
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('The queue spec'));
    expect((rows, tags), (0, 1));
  });

  testWidgets('a long tag is cut and says itself in a tooltip', (tester) async {
    const long = 'The very long name of a submission submitted together';
    await pumpKit(
      tester,
      SizedBox(
        width: 720,
        child: WorkRow(
          status: Status.running,
          title: 'A row',
          sentence: 'A sentence',
          age: '12m',
          tail: RowTail(
            set: RowSet(
              long,
              tooltip: 'Show only the items submitted together',
              onTap: () {},
            ),
          ),
        ),
      ),
    );
    await tester.pump();
    final tag = find.text(long);
    expect(tag, findsOneWidget);
    final outline = find
        .ancestor(of: tag, matching: find.byType(Container))
        .first;
    expect(tester.getSize(outline).width, lessThanOrEqualTo(Sizes.rowSet));
    final tips = tester
        .widgetList<Tip>(find.ancestor(of: tag, matching: find.byType(Tip)))
        .toList();
    expect(tips, hasLength(1));
    expect(
      tips.single.message,
      '$long\nShow only the items submitted together',
    );
  });
}
