import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart' hide CheckState;
import 'package:marshal_app/src/model/changes_model.dart';
import 'package:marshal_app/src/ui/inspector/changes_tab.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';
import 'scripted.dart';

/// What a person sees after pressing Run gate, Resolve or Discard on the
/// Changes tab: the action shows as pending while the bridge works, and a
/// refusal is said beside the change set instead of vanishing.
void main() {
  const diff =
      'diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-one\n+two\n';

  ReviewComment comment() => const ReviewComment(
    id: 'rc-1',
    agentID: 'a-1',
    path: 'a.go',
    line: 1,
    side: 'new',
    quote: '+two',
    body: 'Keep one',
    createdAt: '2026-11-17T04:00:00Z',
    sentAt: '',
    ownerID: 'u',
  );

  Future<(ScriptedTransport, ChangesModel)> pump(WidgetTester tester) async {
    final transport = ScriptedTransport()
      ..reply('GET', '/api/agents/a-1/diff', {
        'files': [
          {'path': 'a.go', 'added': 1, 'removed': 1},
        ],
        'diff': diff,
      })
      ..reply('GET', '/api/agents/a-1/gate', {
        'at': '2026-11-17T04:08:00Z',
        'result': {'ok': true, 'skipped': false},
      })
      ..reply('GET', '/api/agents/a-1/commit-draft', {'message': 'a: change'})
      ..reply('GET', '/api/agents/a-1/review/comments', {
        'comments': [comment().toJson()],
      });
    final model = ChangesModel(BridgeClient(transport), agentId: 'a-1');
    addTearDown(model.dispose);
    await model.refresh();
    await pumpKit(
      tester,
      SizedBox(width: 800, height: 900, child: ChangesTab(model: model)),
      width: 840,
      height: 940,
    );
    await tester.pumpAndSettle();
    return (transport, model);
  }

  testWidgets('a gate run the bridge refused is said, not swallowed', (
    tester,
  ) async {
    final (transport, _) = await pump(tester);
    transport.refuse(
      'POST',
      '/api/agents/a-1/verify',
      500,
      'the verify command could not start',
    );

    await tester.tap(find.widgetWithText(Btn, 'Run gate'));
    await tester.pumpAndSettle();

    expect(find.text('the verify command could not start'), findsOneWidget);
    expect(find.widgetWithText(Btn, 'Run gate'), findsOneWidget);
  });

  testWidgets('resolve shows pending, then the refusal when it fails', (
    tester,
  ) async {
    final (transport, _) = await pump(tester);
    transport
      ..hold('POST', '/api/agents/a-1/review/comments/rc-1/resolve')
      ..refuse(
        'POST',
        '/api/agents/a-1/review/comments/rc-1/resolve',
        409,
        'the comment is already resolved elsewhere',
      );

    await tester.tap(find.widgetWithText(Btn, 'Resolve'));
    await tester.pump();

    // In flight: the control says so and cannot be pressed twice.
    expect(find.widgetWithText(Btn, 'Resolving'), findsOneWidget);
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Resolving')).onTap,
      isNull,
    );

    transport.release('POST', '/api/agents/a-1/review/comments/rc-1/resolve');
    await tester.pumpAndSettle();

    expect(
      find.text('the comment is already resolved elsewhere'),
      findsOneWidget,
    );
    expect(find.widgetWithText(Btn, 'Resolve'), findsOneWidget);
    expect(find.text('Resolved'), findsNothing);
  });

  testWidgets('discard shows pending, and a refusal leaves the work in view', (
    tester,
  ) async {
    final (transport, model) = await pump(tester);
    transport
      ..hold('POST', '/api/agents/a-1/discard')
      ..refuse('POST', '/api/agents/a-1/discard', 500, 'the worktree is busy');

    await tester.tap(find.widgetWithText(Btn, 'Discard'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Btn, 'Discard the work'));
    await tester.pump();
    await tester.pump();

    expect(find.widgetWithText(Btn, 'Discarding'), findsOneWidget);

    transport.release('POST', '/api/agents/a-1/discard');
    await tester.pumpAndSettle();

    expect(find.text('the worktree is busy'), findsOneWidget);
    expect(model.files, isNotEmpty, reason: 'nothing was thrown away');
    expect(find.widgetWithText(Btn, 'Discard'), findsOneWidget);
  });
}
