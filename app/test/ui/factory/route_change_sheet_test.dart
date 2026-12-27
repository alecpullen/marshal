import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/ui/factory/route_change_sheet.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';

/// Changing the models on work already in flight (factory-model-routes): the
/// confirm action that states how many items it reaches and stays disabled
/// until a role moves, the request that names only the roles that moved, and
/// the answer a person reads — the counts, and every refused item in the
/// bridge's own words.
void main() {
  const current = {
    RouteRole.implementer: RouteSpec(model: 'local/qwen3-coder'),
    RouteRole.reviewer: RouteSpec(model: 'local/qwen3-small', thinking: 'high'),
    RouteRole.followUpReviewer: RouteSpec(),
  };

  const models = [
    ModelChoice(
      ref: 'local/qwen3-coder',
      provider: 'local',
      model: 'qwen3-coder',
      contextWindow: 131072,
    ),
    ModelChoice(
      ref: 'local/qwen3-large',
      provider: 'local',
      model: 'qwen3-large',
      contextWindow: 262144,
    ),
  ];

  /// Every request the sheet sent, in the order it sent them.
  late List<Map<RouteRole, RouteSpec>> sent;

  setUp(() => sent = []);

  /// Pumps the sheet with [onSubmit] and answers a report built by [report].
  Future<void> pumpSheet(
    WidgetTester tester, {
    Future<RouteChangeReport> Function(Map<RouteRole, RouteSpec> roles)?
    onSubmit,
    RouteChangeReport? answer,
    int itemCount = 3,
  }) async {
    await pumpKit(
      tester,
      RouteChangeSheet(
        current: current,
        itemCount: itemCount,
        models: models,
        onSubmit: (roles) async {
          sent.add(roles);
          if (onSubmit != null) return onSubmit(roles);
          return answer ?? _report();
        },
      ),
      height: 900,
    );
  }

  /// The field of the role named [label], as its own `Field` and its input.
  Finder fieldOf(String label) =>
      find.ancestor(of: find.text(label), matching: find.byType(Field)).first;

  Finder inputOf(String label) =>
      find.descendant(of: fieldOf(label), matching: find.byType(EditableText));

  /// Types [value] into the role's field, as a person picking a model there.
  Future<void> enter(WidgetTester tester, String label, String value) async {
    final target = inputOf(label);
    await tester.ensureVisible(target);
    await tester.pump();
    await tester.enterText(target, value);
    await tester.pump();
  }

  /// The sheet's one primary action, by the count it states.
  Finder confirm() => find.widgetWithText(Btn, 'Change 3 work items');

  testWidgets('the confirm states how many it reaches and is disabled until a '
      'role moves', (tester) async {
    await pumpSheet(tester);

    // The count is the floor's, not a round trip: the label says it before
    // anything is sent.
    expect(find.text('Change 3 work items'), findsOneWidget);
    expect(tester.widget<Btn>(confirm()).onTap, isNull);
    // §9: a disabled control says why, in its tip.
    expect(
      hasTip(
        tester,
        find.descendant(
          of: confirm(),
          matching: find.text('Change 3 work items'),
        ),
        'Name a model for at least one role first',
      ),
      isTrue,
    );
    expect(sent, isEmpty);

    // A role filled with the model it already runs on is not a change.
    await enter(tester, 'Reviewer model', 'local/qwen3-small');
    expect(tester.widget<Btn>(confirm()).onTap, isNull);

    await enter(tester, 'Reviewer model', 'local/qwen3-large');
    expect(tester.widget<Btn>(confirm()).onTap, isNotNull);
  });

  testWidgets('a two-role change posts both roles and nothing else', (
    tester,
  ) async {
    await pumpSheet(tester);

    await enter(tester, 'Reviewer model', 'local/qwen3-large');
    await enter(tester, 'Implementer model', 'local/qwen3-large');
    await tester.tap(confirm());
    await tester.pumpAndSettle();

    expect(
      sent.single.keys,
      unorderedEquals([RouteRole.implementer, RouteRole.reviewer]),
    );
    expect(sent.single[RouteRole.reviewer]!.model, 'local/qwen3-large');
    expect(sent.single[RouteRole.implementer]!.model, 'local/qwen3-large');
    // The role nobody touched is absent, which is what leaves its route alone.
    expect(sent.single.containsKey(RouteRole.followUpReviewer), isFalse);
  });

  testWidgets('the result renders the counts and lists a refused reason', (
    tester,
  ) async {
    await pumpSheet(
      tester,
      answer: const RouteChangeReport(
        changed: 3,
        unchanged: 1,
        skipped: 0,
        refused: 1,
        refusals: [
          RouteChangeRefusal(itemID: 'wo-17', reason: 'the item has ended'),
        ],
      ),
    );

    await enter(tester, 'Reviewer model', 'local/qwen3-large');
    await tester.tap(confirm());
    await tester.pumpAndSettle();

    expect(find.textContaining('3 work items changed'), findsOneWidget);
    expect(
      find.textContaining('1 work item already on that model'),
      findsOneWidget,
    );
    expect(find.textContaining('1 work item refused'), findsOneWidget);
    // The refusal is the bridge's own sentence, beside the item it is about.
    expect(find.textContaining('wo-17: the item has ended'), findsOneWidget);
    // The action is offered again, and the sheet offers its way out.
    expect(find.widgetWithText(Btn, 'Change the models again'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Close'), findsOneWidget);
  });

  testWidgets('a route that is not a provider/model cannot be sent', (
    tester,
  ) async {
    await pumpSheet(tester);

    await enter(tester, 'Reviewer model', 'qwen3-large');
    expect(tester.widget<Btn>(confirm()).onTap, isNull);
    expect(
      hasTip(
        tester,
        find.descendant(
          of: confirm(),
          matching: find.text('Change 3 work items'),
        ),
        'Reviewer needs a model, as provider/model',
      ),
      isTrue,
    );
    expect(sent, isEmpty);
  });

  testWidgets('a refusal by the bridge is said in its own words and the '
      'action is offered again', (tester) async {
    await pumpSheet(
      tester,
      onSubmit: (roles) async => throw BridgeFailure(
        422,
        '{"error":"unsupported: ollama/ names no model"}',
      ),
    );

    await enter(tester, 'Reviewer model', 'local/qwen3-large');
    await tester.tap(confirm());
    await tester.pumpAndSettle();

    expect(find.textContaining('ollama/ names no model'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Try again'), findsOneWidget);

    // The same change again reaches the bridge: the refusal kept the fields.
    await tester.tap(find.widgetWithText(Btn, 'Try again'));
    await tester.pumpAndSettle();
    expect(sent, hasLength(2));
    expect(sent.last[RouteRole.reviewer]!.model, 'local/qwen3-large');
  });

  testWidgets('the primary reads Changing… while the change is in flight', (
    tester,
  ) async {
    final gate = Completer<RouteChangeReport>();
    await pumpKit(
      tester,
      RouteChangeSheet(
        current: current,
        itemCount: 3,
        models: models,
        onSubmit: (roles) {
          sent.add(roles);
          return gate.future;
        },
      ),
      height: 900,
    );

    await enter(tester, 'Reviewer model', 'local/qwen3-large');
    await tester.tap(confirm());
    await tester.pump();

    // §7: an action taken is acknowledged at once, and cannot be sent twice.
    expect(find.text('Changing…'), findsOneWidget);
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Changing…')).onTap,
      isNull,
    );

    gate.complete(_report());
    await tester.pumpAndSettle();
    expect(sent, hasLength(1));
  });

  testWidgets('one item is named in the singular', (tester) async {
    await pumpSheet(tester, itemCount: 1);

    expect(find.text('Change 1 work item'), findsOneWidget);
  });

  testWidgets("the sheet shows an implementer's agent as its route now", (
    tester,
  ) async {
    await pumpKit(
      tester,
      RouteChangeSheet(
        current: const {
          RouteRole.implementer: RouteSpec(
            agent: 'claude',
            options: {'model': 'haiku', 'effort': 'low'},
          ),
          RouteRole.reviewer: RouteSpec(model: 'local/qwen3-small'),
          RouteRole.followUpReviewer: RouteSpec(),
        },
        itemCount: 3,
        models: models,
        onSubmit: (roles) async => _report(),
      ),
      height: 900,
    );

    expect(find.text('Now: claude (haiku, low)'), findsOneWidget);
    expect(find.text('Now: local/qwen3-small'), findsOneWidget);
    expect(find.text('Now: No route: it inherits one'), findsOneWidget);
  });
}

/// The outcome a change answers with when a test does not care what it was.
RouteChangeReport _report() => const RouteChangeReport(
  changed: 3,
  unchanged: 0,
  skipped: 0,
  refused: 0,
  refusals: [],
);
