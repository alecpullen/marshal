import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/marshal_place.dart';

/// A Marshal task says what its session may do in the factory, and where each
/// part of that comes from (access findings 1-2, decision 2).
void main() {
  MarshalTask task() => MarshalTask(
    id: 'task-1',
    sessionId: 'sess-1',
    title: 'Land the intake change',
    state: MarshalTaskState.open,
    updatedAt: DateTime.utc(2026, 11, 17, 4),
    host: 'local',
    scope: const [MarshalTarget(host: 'local', projectId: 'p-alpha')],
  );

  MarshalAccessView view({
    MarshalFactoryAccess? stored,
    MarshalAccessLayer? override,
  }) => MarshalAccessView(
    state: 'connected',
    projectID: 'p-alpha',
    default_: MarshalAccessLayer(
      access:
          stored ?? const MarshalFactoryAccess(read: true, createDraft: true),
      version: 'v1',
    ),
    override: override,
    effective: const MarshalFactoryAccess(
      read: true,
      createDraft: true,
      approvalAuthority: 'user_directed',
    ),
    editable: true,
  );

  MarshalModel model({
    required Future<MarshalAccessView> Function({
      required String projectId,
      String? sessionId,
    })
    access,
  }) => MarshalModel.seeded(host: 'local', task: task(), access: access);

  Widget show(MarshalModel model) => EmberApp(
    brightness: Brightness.light,
    home: MarshalPlace(model: model, host: 'local'),
  );

  Future<void> open(WidgetTester tester) async {
    tester.view.physicalSize = const Size(1200, 1800);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Factory access'));
    await tester.pumpAndSettle();
  }

  testWidgets('a task lists its effective access', (tester) async {
    var askedProject = '';
    var askedSession = '';
    await tester.pumpWidget(
      show(
        model(
          access: ({required projectId, sessionId}) async {
            askedProject = projectId;
            askedSession = sessionId ?? '';
            return view();
          },
        ),
      ),
    );
    await open(tester);

    // Each field, with what it resolves to and where that comes from.
    expect(find.text('Read the factory'), findsOneWidget);
    expect(find.text('Create drafts'), findsOneWidget);
    expect(find.text('Approve on its own authority'), findsOneWidget);
    expect(find.text('Allowed'), findsWidgets);
    expect(find.text('When you direct it'), findsOneWidget);
    expect(find.text('From the project'), findsWidgets);

    // The read names the task's own project and session.
    expect(askedProject, 'p-alpha');
    expect(askedSession, 'sess-1');
    // Nothing is set by the session, so the tab does not claim it is.
    expect(
      find.textContaining('This session has its own access'),
      findsNothing,
    );
  });

  testWidgets('a session override is named as one', (tester) async {
    await tester.pumpWidget(
      show(
        model(
          access: ({required projectId, sessionId}) async => view(
            override: const MarshalAccessLayer(
              access: MarshalFactoryAccess(createDraft: false),
              version: 'v2',
            ),
          ),
        ),
      ),
    );
    await open(tester);

    expect(find.text('From this session'), findsWidgets);
    expect(
      find.text(
        'This session has its own access. It is set from the session, not '
        'here.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('the permission disclosure closes and reads again', (
    tester,
  ) async {
    var reads = 0;
    await tester.pumpWidget(
      show(
        model(
          access: ({required projectId, sessionId}) async {
            reads++;
            return view();
          },
        ),
      ),
    );
    await open(tester);
    expect(find.text('Read the factory'), findsOneWidget);

    // The disclosure closes and drops its rows; opening it again reads the
    // permissions afresh rather than reusing a stale answer.
    await tester.tap(find.text('Factory access'));
    await tester.pumpAndSettle();
    expect(find.text('Read the factory'), findsNothing);
    expect(reads, 1);
    await tester.tap(find.text('Factory access'));
    await tester.pumpAndSettle();
    expect(find.text('Read the factory'), findsOneWidget);
    expect(reads, 2);
  });

  testWidgets('an unreadable access leaves the task drawn', (tester) async {
    await tester.pumpWidget(
      show(
        model(
          access: ({required projectId, sessionId}) async =>
              throw BridgeFailure(404, 'no such project'),
        ),
      ),
    );
    await open(tester);

    // The row says what failed, and the task itself is still on screen.
    expect(find.textContaining('no such project'), findsOneWidget);
    expect(find.text('Factory access'), findsOneWidget);
    expect(find.text('Land the intake change'), findsOneWidget);
  });
}
