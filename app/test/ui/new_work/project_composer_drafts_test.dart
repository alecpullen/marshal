import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/drafts_model.dart';
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/new_work/project_composer.dart';
import 'package:marshal_app/src/ui/shell/shell.dart' show draftsScopeMoved;

/// The moment the drafts were read, so "Saved 5m" is a stated age rather than
/// whatever the clock said while the test ran.
final _now = DateTime.utc(2026, 11, 17, 4, 12);

/// A composer whose routes only record what they were asked: it starts nothing
/// and reads no bridge, so the Drafts menu is the only subject.
NewWorkModel _model() => NewWorkModel(
  defaults: NewWorkDefaults.fromProject(
    const ProjectStatus(
      root: '/home/u/marshal',
      available: true,
      trust: TrustState.trustTrusted,
      isolation: 'available',
    ),
  ),
  recentPrompts: () async => const RecentPrompts(prompts: []),
  issues: (project) async => const [],
  recipes: () async => const [],
  spawn: (request) async => const SpawnResult(agentID: 'a-9'),
  options: const {},
  notes: const {},
);

DraftVersion _draft(
  String id, {
  required String title,
  String state = 'editing',
  required DateTime updatedAt,
}) => DraftVersion(
  id: id,
  version: 3,
  title: title,
  plan: 'plan',
  spec: '',
  state: state,
  updatedAt: updatedAt.toIso8601String(),
);

/// The composer with [drafts] in its Options menu, ready to be opened.
Widget _composer({
  required List<DraftVersion> drafts,
  void Function(DraftVersion draft)? onOpenDraft,
}) {
  final model = _model();
  addTearDown(model.dispose);
  return EmberApp(
    brightness: Brightness.light,
    home: ProjectComposer(
      model: model,
      project: '/home/u/marshal',
      host: 'local',
      drafts: drafts,
      now: _now,
      onOpenDraft: onOpenDraft,
    ),
  );
}

/// Opens the composer's Options menu, then the Drafts list inside it.
Future<void> _openDrafts(WidgetTester tester) async {
  await tester.tap(find.text(ProjectComposer.optionsLabel).last);
  await tester.pumpAndSettle();
  await tester.tap(find.text('Drafts').last);
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('the composer lists only unfinished drafts', (tester) async {
    // The list is what the model offers — editing and converting drafts — and
    // each entry says where it stands: the time it was saved, or that the
    // bridge is still converting it.
    final seen = <String>[];
    await tester.pumpWidget(
      _composer(
        drafts: [
          _draft(
            'd-1',
            title: 'Ship the reviewed draft',
            updatedAt: _now.subtract(const Duration(minutes: 5)),
          ),
          _draft(
            'd-2',
            title: 'Waiting on the bridge',
            state: 'converting',
            updatedAt: _now.subtract(const Duration(minutes: 2)),
          ),
        ],
        onOpenDraft: (draft) => seen.add(draft.id),
      ),
    );
    await tester.pump();

    await _openDrafts(tester);

    expect(find.text('Ship the reviewed draft'), findsOneWidget);
    expect(find.text('Saved 5m'), findsOneWidget);
    expect(find.text('Waiting on the bridge'), findsOneWidget);
    expect(find.text('Converting'), findsOneWidget);

    await tester.tap(find.text('Ship the reviewed draft').last);
    await tester.pumpAndSettle();
    expect(seen, ['d-1'], reason: 'the entry opens the draft it names');
  });

  testWidgets('a project with no drafts says so', (tester) async {
    await tester.pumpWidget(_composer(drafts: const [], onOpenDraft: (_) {}));
    await tester.pump();

    await _openDrafts(tester);

    expect(find.text('No unfinished drafts'), findsOneWidget);
  });

  testWidgets('a host that keeps no drafts draws no Drafts menu', (
    tester,
  ) async {
    // The menu is only where a list can be opened: a composer built with no
    // `onOpenDraft` — a host whose `draftsFor` is null, and the new-work dialog
    // — offers no entry whose choices would silently go nowhere.
    await tester.pumpWidget(_composer(drafts: const []));
    await tester.pump();

    await tester.tap(find.text(ProjectComposer.optionsLabel).last);
    await tester.pumpAndSettle();

    expect(find.text('Drafts'), findsNothing);
    expect(
      find.text('Recipes'),
      findsOneWidget,
      reason: 'the other prompt lists are still offered',
    );
  });

  // The drafts belong to one project on one host, so either chip moving has to
  // rebuild them: the same root on another daemon holds other drafts, and a
  // draft read from the old host cannot be saved on the host its sheet would
  // then be built for.
  test('the drafts follow the project and the host', () {
    bool moved({
      String builtRoot = '/home/u/marshal',
      String builtHost = 'local',
      String project = '/home/u/marshal',
      String host = 'local',
    }) => draftsScopeMoved(
      builtRoot: builtRoot,
      builtHost: builtHost,
      project: project,
      host: host,
    );

    expect(moved(), isFalse, reason: 'nothing moved');
    expect(
      moved(project: '/home/u/other'),
      isTrue,
      reason: 'the Project chip moved',
    );
    expect(
      moved(host: 'studio'),
      isTrue,
      reason: 'the same root on another daemon holds other drafts',
    );
  });
}
