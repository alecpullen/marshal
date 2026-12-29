import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/remove_project_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/project/remove_project_sheet.dart';

import '../support/kit.dart' show tokens;

/// A page with one button that opens the removal sheet, so the modal route
/// behaves as it does from a project page.
Future<void> _open(
  WidgetTester tester,
  RemoveProjectModel model, {
  String name = 'kardexis',
  void Function(String itemId)? onOpenItem,
  VoidCallback? onRemoved,
}) async {
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: Builder(
        builder: (context) => Center(
          child: Btn(
            'Open removal',
            onTap: () => showRemoveProjectSheet(
              context,
              model,
              name: name,
              onOpenItem: onOpenItem ?? (_) {},
              onRemoved: onRemoved ?? () {},
            ),
          ),
        ),
      ),
    ),
  );
  await tester.tap(find.text('Open removal'));
  await tester.pumpAndSettle();
}

RemoveProjectModel _model({
  ProjectRemoval? removal,
  Future<ProjectRemoval> Function(String)? read,
  Future<List<ProjectStatus>> Function(RemoveProjectRequest)? remove,
}) => RemoveProjectModel(
  root: removal?.root ?? '/home/u/kardexis',
  read: read ?? (root) async => removal ?? removalFixture(root: root),
  remove: remove ?? (_) async => const [],
);

void main() {
  testWidgets('the ready sheet names what happens, what stays and the box', (
    tester,
  ) async {
    await _open(tester, _model(removal: removalFixture(accessEnds: true)));

    expect(find.text('Remove kardexis from the Studio?'), findsOneWidget);
    expect(
      find.text(
        'Everyone who uses this Studio stops seeing it. Adding it again '
        'brings back its work, threads and settings.',
      ),
      findsOneWidget,
    );
    expect(find.text('Stops'), findsOneWidget);
    expect(find.text('1 idle agent, “hello claude”'), findsOneWidget);
    expect(find.text('Hidden'), findsOneWidget);
    expect(find.text('4 finished work items, 1 thread'), findsOneWidget);
    expect(find.text('Ends'), findsOneWidget);
    expect(
      find.text('Access outside apps have to it. You give that again yourself'),
      findsOneWidget,
    );
    expect(find.text('Stays'), findsOneWidget);
    expect(
      find.text('The folder, its branches and its open pull requests'),
      findsOneWidget,
    );
    expect(find.text('Also disconnect its repository'), findsOneWidget);
    expect(
      find.textContaining(
        'Deletes the token saved for kardexis-collective/kardexis.',
      ),
      findsOneWidget,
    );
    expect(find.textContaining('Nothing changes at the forge'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Remove from Studio'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Cancel'), findsOneWidget);
  });

  testWidgets('facts with nothing to say are left out, and the box is absent '
      'without a repository', (tester) async {
    await _open(
      tester,
      _model(
        removal: removalFixture(
          agents: const [],
          finishedItems: 0,
          threads: 0,
          repos: const [],
        ),
      ),
    );

    expect(find.text('Stops'), findsNothing);
    expect(find.text('Hidden'), findsNothing);
    expect(find.text('Ends'), findsNothing);
    expect(find.text('Stays'), findsOneWidget);
    expect(find.byType(TickRow), findsNothing);
  });

  testWidgets('more than two agents are counted', (tester) async {
    await _open(
      tester,
      _model(removal: removalFixture(agents: const ['a', 'b', 'c'])),
    );
    expect(find.text('3 idle agents'), findsOneWidget);
  });

  testWidgets('blocked names the open items, and a press opens one and closes '
      'the sheet', (tester) async {
    final removal = removalFixture(
      openItems: const [
        ProjectRemovalItem(
          id: 'i-1',
          title: 'Price-alert evaluation',
          state: 'implementing',
        ),
        ProjectRemovalItem(
          id: 'i-2',
          title: 'Pricing docs drift cleanup',
          state: 'draft',
        ),
      ],
    );
    String? opened;
    await _open(
      tester,
      _model(removal: removal),
      onOpenItem: (id) => opened = id,
    );

    expect(find.text('kardexis still has open work'), findsOneWidget);
    expect(
      find.text(
        'Finish or close these first. Closing one keeps its branch and pull '
        'request.',
      ),
      findsOneWidget,
    );
    expect(find.text('Price-alert evaluation'), findsOneWidget);
    expect(find.text('Building'), findsOneWidget);
    expect(find.text('Pricing docs drift cleanup'), findsOneWidget);
    expect(find.text('Draft'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Close'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Remove from Studio'), findsNothing);

    await tester.tap(find.text('Price-alert evaluation'));
    await tester.pumpAndSettle();
    expect(opened, 'i-1');
    expect(find.byType(Sheet), findsNothing);
  });

  testWidgets('a failure says so in the error colour with Try again', (
    tester,
  ) async {
    final model = _model(
      remove: (_) async => throw BridgeFailure(
        500,
        '“hello claude” did not stop in time. Nothing was changed.',
      ),
    );
    await _open(tester, model);

    await tester.tap(find.widgetWithText(Btn, 'Remove from Studio'));
    await tester.pumpAndSettle();

    final text = find.text(
      'Not removed. “hello claude” did not stop in time. Nothing was changed.',
    );
    expect(text, findsOneWidget);
    expect(tester.widget<Text>(text).style!.color, tokens().err);
    expect(find.widgetWithText(Btn, 'Try again'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Cancel'), findsOneWidget);
  });

  testWidgets('while removing, the button is disabled and there is no Cancel', (
    tester,
  ) async {
    final gate = Completer<List<ProjectStatus>>();
    var calls = 0;
    final model = _model(
      remove: (_) {
        calls++;
        return gate.future;
      },
    );
    await _open(tester, model);

    await tester.tap(find.widgetWithText(Btn, 'Remove from Studio'));
    await tester.pump();

    final button = tester.widget<Btn>(find.widgetWithText(Btn, 'Removing…'));
    expect(button.onTap, isNull);
    expect(find.widgetWithText(Btn, 'Cancel'), findsNothing);
    await tester.tap(find.text('Removing…'));
    await tester.pump();
    expect(calls, 1);
    expect(model.state, RemoveProjectState.removing);
    gate.complete(const []);
    await tester.pumpAndSettle();
  });

  testWidgets('while removing, the disconnect box cannot be changed', (
    tester,
  ) async {
    final gate = Completer<List<ProjectStatus>>();
    final model = _model(remove: (_) => gate.future);
    await _open(tester, model);

    expect(tester.widget<TickRow>(find.byType(TickRow)).onChanged, isNotNull);
    await tester.tap(find.widgetWithText(Btn, 'Remove from Studio'));
    await tester.pump();

    expect(tester.widget<TickRow>(find.byType(TickRow)).onChanged, isNull);
    await tester.tap(find.text('Also disconnect its repository'));
    await tester.pump();
    expect(model.disconnect, isFalse);
    gate.complete(const []);
    await tester.pumpAndSettle();
  });

  testWidgets('a sheet closed while removing still tells onRemoved', (
    tester,
  ) async {
    final gate = Completer<List<ProjectStatus>>();
    var removed = 0;
    final model = _model(remove: (_) => gate.future);
    await _open(tester, model, onRemoved: () => removed++);

    await tester.tap(find.widgetWithText(Btn, 'Remove from Studio'));
    await tester.pump();
    expect(find.text('Removing…'), findsOneWidget);
    await tester.tap(find.byTooltip('Close'));
    await tester.pumpAndSettle();
    expect(find.byType(Sheet), findsNothing);
    expect(removed, 0, reason: 'nothing has ended yet');

    gate.complete(const []);
    await tester.pumpAndSettle();
    expect(removed, 1);
  });

  testWidgets('a successful removal closes the sheet and tells onRemoved', (
    tester,
  ) async {
    var removed = 0;
    final model = _model(removal: removalFixture());
    await _open(tester, model, onRemoved: () => removed++);

    await tester.tap(find.widgetWithText(Btn, 'Remove from Studio'));
    await tester.pumpAndSettle();

    expect(model.state, RemoveProjectState.removed);
    expect(find.byType(Sheet), findsNothing);
    expect(removed, 1);
  });

  testWidgets('loading and unread use StateMessage', (tester) async {
    final pending = Completer<ProjectRemoval>();
    await _open(
      tester,
      _model(removal: removalFixture(), read: (_) => pending.future),
    );
    expect(
      tester
          .widgetList<StateMessage>(find.byType(StateMessage))
          .map((m) => m.kind),
      [StateKind.loading],
    );
    pending.complete(removalFixture());

    await tester.pumpWidget(const SizedBox.shrink());
    await _open(
      tester,
      _model(
        removal: removalFixture(),
        read: (_) async =>
            throw BridgeFailure(500, 'The Studio could not reach the daemon.'),
      ),
    );
    expect(
      tester
          .widgetList<StateMessage>(find.byType(StateMessage))
          .map((m) => m.kind),
      [StateKind.error],
    );
    expect(find.text('The Studio could not reach the daemon.'), findsOneWidget);
  });
}
