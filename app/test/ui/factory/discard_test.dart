import 'package:flutter/widgets.dart' show EditableText;
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show WorkItemView;
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart' show Sheet;

import '../../model/support.dart';
import '../../support/kit.dart';

/// Discarding a draft (factory-authoring 1 §4.3): the action, its confirmation,
/// the drafts that go with it, and the page a discarded item is left as.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  FactoryEvent discarded(String message) => FactoryEvent.fromJson({
    'sequence': 1,
    'at': '2026-11-17T11:00:00Z',
    'kind': 'discarded',
    'message': message,
    'effectId': '',
  });

  /// The screen for [subject], with the discard wired as the shell wires it.
  Future<void> pump(
    WidgetTester tester,
    FactoryItem subject, {
    List<DiscardDependent> dependents = const [],
    void Function(List<String> ids, String reason)? onDiscard,
  }) => pumpKit(
    tester,
    WorkItemScreen(
      item: WorkItemView.of('local', subject),
      now: now,
      pulls: const [],
      dependents: dependents,
      onDiscard: onDiscard == null
          ? null
          : (ids, reason) async => onDiscard(ids, reason),
    ),
  );

  /// Opens the header's `⋯` menu, where every action but the first two
  /// decisions lives (D11).
  Future<void> openMore(WidgetTester tester) async {
    await tester.tap(find.byTooltip('More actions'));
    await tester.pumpAndSettle();
  }

  testWidgets('discard is offered only on a draft', (tester) async {
    var calls = 0;
    await pump(
      tester,
      factoryItem(id: 'item-1', state: 'draft'),
      onDiscard: (_, _) => calls++,
    );
    await openMore(tester);
    expect(find.text(discardDraftLabel), findsOneWidget);

    // The same wiring on an item that has left draft: no discard, because only
    // a draft that was never approved can be thrown away (spec 1 D1). The menu
    // stays, for the item's ID and branch, but holds no discard.
    await pump(
      tester,
      factoryItem(id: 'item-2', state: 'implementing'),
      onDiscard: (_, _) => calls++,
    );
    expect(find.byTooltip('More actions'), findsOneWidget);
    expect(find.text(discardDraftLabel), findsNothing);
    await openMore(tester);
    expect(find.text(discardDraftLabel), findsNothing);
    expect(calls, 0);
  });

  testWidgets('the discard sheet lists dependents and discards them together', (
    tester,
  ) async {
    List<String>? sent;
    String? note;
    await pump(
      tester,
      factoryItem(id: 'item-1', title: 'The first plan', state: 'draft'),
      dependents: const [
        (id: 'item-2', title: 'The second plan', isDraft: true),
      ],
      onDiscard: (ids, reason) {
        sent = ids;
        note = reason;
      },
    );

    await openMore(tester);
    await tester.tap(find.text(discardDraftLabel));
    await tester.pumpAndSettle();

    // The sheet names the draft that goes with this one, and its primary says
    // how many will go.
    expect(find.text('Discard 2 drafts?'), findsOneWidget);
    expect(
      find.textContaining('Also discards The second plan'),
      findsOneWidget,
    );
    expect(find.text('Discard 2 drafts'), findsOneWidget);

    await tester.tap(find.text('Discard 2 drafts'));
    await tester.pumpAndSettle();

    // One all-or-nothing request, because a chain that needs each other only
    // goes together (spec 1 D3).
    expect(sent, ['item-1', 'item-2']);
    expect(note, '');
  });

  testWidgets('a draft discarded alone sends no reason', (tester) async {
    List<String>? sent;
    String? note;
    await pump(
      tester,
      factoryItem(id: 'item-1', state: 'draft'),
      onDiscard: (ids, reason) {
        sent = ids;
        note = reason;
      },
    );

    await openMore(tester);
    await tester.tap(find.text(discardDraftLabel));
    await tester.pumpAndSettle();
    expect(find.text('Discard this draft?'), findsOneWidget);

    // The reason is optional, so the primary is enabled with nothing typed and
    // an empty note is what it sends.
    await tester.tap(find.text(discardDraftLabel).last);
    await tester.pumpAndSettle();

    expect(sent, ['item-1']);
    expect(note, '');
  });

  testWidgets('a dependent that is not a draft disables the discard', (
    tester,
  ) async {
    var calls = 0;
    await pump(
      tester,
      factoryItem(id: 'item-1', state: 'draft'),
      dependents: const [
        (id: 'item-2', title: 'The running work', isDraft: false),
      ],
      onDiscard: (_, _) => calls++,
    );

    await openMore(tester);
    await tester.tap(find.text(discardDraftLabel));
    await tester.pumpAndSettle();

    // It is named, with what to do about it: an item left pointing at a
    // discarded draft fails the moment it is approved (spec 1 D2).
    expect(
      find.textContaining('is not a draft; drop its need first'),
      findsOneWidget,
    );

    await tester.tap(find.text(discardDraftLabel).last);
    await tester.pumpAndSettle();
    expect(calls, 0);
  });

  testWidgets('a note does not unlock a blocked discard', (tester) async {
    var calls = 0;
    await pump(
      tester,
      factoryItem(id: 'item-1', state: 'draft'),
      dependents: const [
        (id: 'item-2', title: 'The running work', isDraft: false),
      ],
      onDiscard: (_, _) => calls++,
    );

    await openMore(tester);
    await tester.tap(find.text(discardDraftLabel));
    await tester.pumpAndSettle();

    // The blocker is the request, not the note: the reason is optional, so a
    // person may type one, and it must not turn the send on. Reusing the
    // reason's gate for the blocker made any words re-enable a send the bridge
    // would refuse (spec 1 D2).
    await tester.enterText(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.byType(EditableText),
      ),
      'the plan was wrong',
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text(discardDraftLabel).last);
    await tester.pumpAndSettle();

    expect(calls, 0);
  });

  testWidgets(
    'a discarded item\u2019s page shows who and why, and no actions',
    (tester) async {
      await pumpKit(
        tester,
        WorkItemScreen(
          item: WorkItemView.of(
            'local',
            factoryItem(
              id: 'item-1',
              state: 'discarded',
              history: [discarded('the plan was wrong')],
            ),
          ),
          now: now,
          pulls: const [],
        ),
      );

      expect(find.text('Discarded'), findsOneWidget);
      expect(find.textContaining('Discarded on'), findsOneWidget);
      expect(find.textContaining('the plan was wrong'), findsOneWidget);
      // Nothing is offered: the draft is over, and approving it is impossible
      // (spec 1 D4).
      expect(find.text(discardDraftLabel), findsNothing);
      expect(find.text('Approve'), findsNothing);
    },
  );
}
