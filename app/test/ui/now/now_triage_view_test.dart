import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/attention.dart' show AskScope, AskSource;
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/now_model.dart' show nowModePreference;
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/now/now_place.dart';

import '../../support/screens.dart' show shellNow;

/// Now's Triage view (Studio R6, T3): the first card inside Now, with the
/// list's filter and groups left behind.
void main() {
  inbox.Ask askOf(
    String id, {
    String host = 'local',
    String? title,
    String project = '/home/u/alpha',
  }) => inbox.Ask(
    host: host,
    id: id,
    kind: inbox.AskKind.question,
    thread: null,
    title: title ?? 'Question $id',
    body: 'The body of $id',
    actions: const [
      inbox.AskAction('main', primary: true, kind: inbox.AskActionKind.option),
      inbox.AskAction('release', kind: inbox.AskActionKind.option),
      inbox.AskAction('Answer in words', kind: inbox.AskActionKind.reply),
    ],
    questions: const [
      inbox.AskQuestion(
        text: 'Which branch?',
        options: [inbox.AskOption('main'), inbox.AskOption('release')],
      ),
    ],
    since: shellNow.subtract(const Duration(minutes: 10)),
    source: AskSource.factory,
    project: project,
    scope: AskScope.everyone,
  );

  Future<void> pump(WidgetTester tester, Widget home) async {
    tester.view.physicalSize = const Size(390, 844);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(EmberApp(brightness: Brightness.light, home: home));
    await tester.pump();
  }

  Widget place({
    required List<inbox.Ask> asks,
    String mode = 'triage',
    ValueChanged<String>? onMode,
    List<String> downHosts = const [],
  }) => NowPlace(
    asks: asks,
    orders: const [],
    statuses: const {},
    now: shellNow,
    mode: mode,
    onMode: onMode ?? (_) {},
    downHosts: downHosts,
  );

  testWidgets('triage shows one card and up next', (tester) async {
    await pump(
      tester,
      place(
        asks: [
          askOf('a-1', title: 'First question'),
          askOf('a-2', title: 'Second question'),
          askOf('a-3', title: 'Third question'),
        ],
      ),
    );
    expect(find.byType(TriageCard), findsOneWidget);
    expect(find.text('Up next'), findsOneWidget);
    expect(find.text('Second question'), findsOneWidget);
    expect(find.text('Third question'), findsOneWidget);
    expect(find.text('Triage'), findsOneWidget);
    expect(find.text('List'), findsOneWidget);
  });

  testWidgets('the line returns to the list', (tester) async {
    final modes = <String>[];
    await pump(
      tester,
      place(asks: [askOf('a-1')], downHosts: const ['box'], onMode: modes.add),
    );
    expect(find.textContaining('box down'), findsWidgets);
    await tester.tap(find.textContaining('box down').last);
    await tester.pumpAndSettle();
    expect(modes, ['list']);
  });

  testWidgets('the choice is written, and read at the next start', (
    tester,
  ) async {
    final prefs = <String, String>{};
    late StateSetter update;
    var mode = prefs[nowModePreference] ?? 'list';
    await pump(
      tester,
      StatefulBuilder(
        builder: (context, setState) {
          update = setState;
          return place(
            asks: [askOf('a-1', title: 'First question')],
            mode: mode,
            onMode: (chosen) {
              prefs[nowModePreference] = chosen;
              setState(() => mode = chosen);
            },
          );
        },
      ),
    );
    await tester.tap(find.text('Triage'));
    await tester.pumpAndSettle();
    expect(prefs[nowModePreference], 'triage');
    expect(update, isNotNull);

    // The next start reads the device's choice.
    final reopened = prefs[nowModePreference] ?? 'list';
    await pump(
      tester,
      place(
        asks: [askOf('a-1', title: 'First question')],
        mode: reopened,
      ),
    );
    expect(find.byType(TriageCard), findsOneWidget);
  });

  testWidgets('an up next row opens the deck at it', (tester) async {
    await pump(
      tester,
      place(
        asks: [
          askOf('a-1', title: 'First question'),
          askOf('a-2', title: 'Second question'),
        ],
      ),
    );
    expect(find.textContaining('1 of 2'), findsOneWidget);
    await tester.tap(find.text('Second question'));
    await tester.pumpAndSettle();
    expect(find.textContaining('2 of 2'), findsOneWidget);
  });

  testWidgets("the list's filter does not change the deck", (tester) async {
    late StateSetter update;
    var mode = 'list';
    await pump(
      tester,
      StatefulBuilder(
        builder: (context, setState) {
          update = setState;
          return place(
            asks: [
              askOf('a-1', title: 'Local question'),
              askOf('a-2', title: 'Box question', host: 'box'),
            ],
            mode: mode,
            onMode: (chosen) => setState(() => mode = chosen),
          );
        },
      ),
    );
    await tester.tap(find.textContaining('All hosts'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('box'));
    await tester.pumpAndSettle();
    // The list is narrowed to the box ask.
    expect(find.text('Box question'), findsOneWidget);
    expect(find.text('Local question'), findsNothing);

    await tester.tap(find.text('Triage'));
    await tester.pumpAndSettle();
    expect(find.byType(TriageCard), findsOneWidget);
    expect(find.textContaining('1 of 2'), findsOneWidget);
    expect(find.text('Local question'), findsOneWidget);
    expect(update, isNotNull);
  });
}
