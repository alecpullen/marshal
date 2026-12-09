import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/plan_handoff_model.dart';

/// A planning thread whose every route is recorded, so a test asserts what the
/// model sent without a socket.
class _Thread {
  final captures = <PlannerSnapshotRequest>[];
  int reads = 0;

  /// The thread's newest answer, as the transcript reports it, and null while
  /// it has answered nothing.
  String? answer;

  /// The files the diff route reports.
  List<DiffFile> files = const [];

  /// The unified diff the same route reports, which a file's row opens.
  String diff = '';

  /// What the diff route throws instead of answering, when it throws.
  Object? diffFailure;

  /// What the capture throws instead of freezing, when it throws.
  Object? captureFailure;

  /// What the capture answers.
  PlannerSnapshotReply reply = _reply();

  Future<DiffResult> read() async {
    reads++;
    final failure = diffFailure;
    if (failure != null) throw failure;
    return DiffResult(files: files, diff: diff);
  }

  Future<PlannerSnapshotReply> capture(PlannerSnapshotRequest request) async {
    captures.add(request);
    final failure = captureFailure;
    if (failure != null) throw failure;
    return reply;
  }

  PlanHandoffModel model({bool worktree = true}) => PlanHandoffModel(
    agentID: 'a-1',
    lastAnswer: () => answer,
    changed: worktree ? read : null,
    capture: capture,
  );
}

PlannerSnapshotReply _reply({String plan = '## Task 1\nFrozen plan.\n'}) =>
    PlannerSnapshotReply(
      id: 'snap-1',
      sha256: 'a1b2c3d4e5f6',
      baseCommit: 'c0ffee1',
      artifacts: [
        PlannerSnapshotArtifact(kind: 'plan', content: plan, sha256: 'p1'),
        PlannerSnapshotArtifact(
          kind: 'spec',
          content: 'The spec.',
          sha256: 's1',
        ),
      ],
      files: const [],
      rejected: const [],
      createdAt: '2026-12-01T04:00:00Z',
    );

List<DiffFile> _files(List<String> paths) => [
  for (final path in paths) DiffFile(path: path, added: 1, removed: 0),
];

/// A plan's bound, in bytes, as the capture holds it.
const _textLimit = 512 << 10;

void main() {
  test('the plan begins as the last answer', () {
    final thread = _Thread()..answer = '## Task 1\nDo the work.\n';
    final model = thread.model();
    expect(model.plan, '## Task 1\nDo the work.\n');
    expect(model.spec, isEmpty);
    expect(model.edited, isFalse);
    expect(model.newerAnswer, isFalse);
    expect(model.problem, isNull);
  });

  test('an edit is kept when the agent answers again', () {
    final thread = _Thread()..answer = '## Task 1\nFirst answer.\n';
    final model = thread.model();
    model.plan = '## Task 1\nThe person\'s own plan.\n';
    thread.answer = '## Task 1\nSecond answer.\n';

    expect(model.plan, '## Task 1\nThe person\'s own plan.\n');
    expect(model.edited, isTrue);
    expect(
      model.newerAnswer,
      isTrue,
      reason: 'the newer answer is offered, never taken by itself',
    );
  });

  test('taking a newer answer replaces the text', () {
    final thread = _Thread()..answer = '## Task 1\nFirst answer.\n';
    final model = thread.model();
    model.plan = '## Task 1\nThe person\'s own plan.\n';
    thread.answer = '## Task 1\nSecond answer.\n';

    model.takeAnswer();

    expect(model.plan, '## Task 1\nSecond answer.\n');
    expect(model.edited, isFalse);
    expect(model.newerAnswer, isFalse);
  });

  test('a thread that has not answered again offers nothing', () {
    final thread = _Thread()..answer = '## Task 1\nOne answer.\n';
    final model = thread.model();
    expect(model.newerAnswer, isFalse);

    model.takeAnswer();

    expect(model.plan, '## Task 1\nOne answer.\n');
  });

  test('no file is selected at first', () async {
    final thread = _Thread()
      ..answer = '## Task 1\nDo the work.\n'
      ..files = _files(['a.dart', 'b.dart']);
    final model = thread.model();
    await pumpEventQueue();

    expect(model.files.map((file) => file.path), ['a.dart', 'b.dart']);
    expect(model.selected, isEmpty);
    expect(thread.reads, 1, reason: 'the diff is read once, when it opens');
  });

  test('a thread with no worktree offers no files', () async {
    final thread = _Thread()..answer = '## Task 1\nDo the work.\n';
    final model = thread.model(worktree: false);
    await pumpEventQueue();

    expect(model.files, isEmpty);
    expect(thread.reads, 0);
  });

  test('a failed read is an empty list and its words', () async {
    final thread = _Thread()
      ..answer = '## Task 1\nDo the work.\n'
      ..diffFailure = Exception('the worktree is gone');
    final model = thread.model();
    await pumpEventQueue();

    expect(model.files, isEmpty);
    expect(model.failure, contains('the worktree is gone'));
  });

  test('freeze sends the text and only the selected files', () async {
    final thread = _Thread()
      ..answer = '## Task 1\nDo the work.\n'
      ..files = _files(['a.dart', 'b.dart', 'c.dart']);
    final model = thread.model();
    await pumpEventQueue();

    model.plan = '## Task 1\nEdited.\n';
    model.spec = 'The spec.';
    model.toggle('a.dart');
    model.toggle('b.dart');
    model.toggle('a.dart');
    final snapshot = await model.freeze();

    final sent = thread.captures.single;
    expect(sent.plan, '## Task 1\nEdited.\n');
    expect(sent.spec, 'The spec.');
    expect(sent.paths, ['b.dart']);
    expect(snapshot?.plan, '## Task 1\nFrozen plan.\n');
    expect(model.failure, isNull);
  });

  test('an empty plan cannot be frozen', () async {
    final thread = _Thread();
    final model = thread.model();

    expect(model.problem, 'The agent has not written a plan yet.');
    expect(await model.freeze(), isNull);
    expect(thread.captures, isEmpty);
    expect(model.failure, 'The agent has not written a plan yet.');
  });

  test('a plan over 512 KiB cannot be frozen', () async {
    final thread = _Thread()..answer = 'a' * (_textLimit + 1);
    final model = thread.model();

    expect(model.problem, contains('plan is over 512 KiB'));
    expect(await model.freeze(), isNull);
    expect(thread.captures, isEmpty);
  });

  test('a specification over 512 KiB cannot be frozen', () async {
    final thread = _Thread()..answer = '## Task 1\nDo the work.\n';
    final model = thread.model();
    model.spec = 'a' * (_textLimit + 1);

    expect(model.problem, contains('specification is over 512 KiB'));
    expect(await model.freeze(), isNull);
    expect(thread.captures, isEmpty);
  });

  test('the bounds are bytes, not characters', () async {
    // A two-byte character is what tells the two counts apart: this text is
    // over 512 KiB and less than 512 KiB characters, so a bound read in
    // characters would let it through.
    final thread = _Thread()..answer = 'é' * (_textLimit ~/ 2 + 1);
    final model = thread.model();

    expect(model.problem, contains('plan is over 512 KiB'));
    expect(await model.freeze(), isNull);
    expect(thread.captures, isEmpty);
  });

  test('a file row opens its own hunks', () async {
    final thread = _Thread()
      ..answer = '## Task 1\nDo the work.\n'
      ..files = _files(['a.go', 'b.go'])
      ..diff =
          'diff --git a/a.go b/a.go\n'
          '--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-one\n+two\n'
          'diff --git a/b.go b/b.go\n'
          '--- a/b.go\n+++ b/b.go\n@@ -1 +1 @@\n-x\n+y\n';
    final model = thread.model();
    await pumpEventQueue();

    expect(model.diffFor('a.go'), contains('-one\n+two'));
    expect(model.diffFor('a.go'), isNot(contains('b.go')));
    expect(model.diffFor('b.go'), contains('-x\n+y'));
    // A path the diff did not name draws nothing rather than the wrong file.
    expect(model.diffFor('c.go'), isEmpty);
  });

  test('a plan and a specification that reach 1 MiB are the bound', () async {
    final thread = _Thread()..answer = 'a' * _textLimit;
    final model = thread.model();
    model.spec = 'a' * _textLimit;

    // Each document is at its own bound and the two are exactly 1 MiB
    // together, which is what the capture holds.
    expect(model.problem, isNull);
    await model.freeze();
    expect(thread.captures, hasLength(1));
  });

  test('the plan is refused before the specification', () async {
    final thread = _Thread()..answer = 'a' * (_textLimit + 1);
    final model = thread.model();
    model.spec = 'a' * (_textLimit + 1);

    expect(model.problem, contains('plan is over 512 KiB'));
  });

  test('more than 100 selected files cannot be frozen', () async {
    final paths = [for (var i = 0; i <= 100; i++) 'file$i.dart'];
    final thread = _Thread()
      ..answer = '## Task 1\nDo the work.\n'
      ..files = _files(paths);
    final model = thread.model();
    await pumpEventQueue();
    for (final path in paths) {
      model.toggle(path);
    }

    expect(model.problem, contains('More than 100 files'));
    expect(await model.freeze(), isNull);
    expect(thread.captures, isEmpty);
  });

  test('a lost answer is not sent again', () async {
    final thread = _Thread()..answer = '## Task 1\nFirst answer.\n';
    final model = thread.model();
    await model.freeze();
    expect(thread.captures, hasLength(1));

    // The answer the snapshot froze is never used, and the thread answers
    // again: nothing is sent by itself, because an unused snapshot costs only
    // space.
    thread.answer = '## Task 1\nSecond answer.\n';
    model.plan = '## Task 1\nAn edit.\n';
    await pumpEventQueue();
    expect(thread.captures, hasLength(1));

    // Only the person's own freeze sends again.
    await model.freeze();
    expect(thread.captures, hasLength(2));
    expect(thread.captures.last.plan, '## Task 1\nAn edit.\n');
  });

  test('a refused freeze is not retried by itself', () async {
    final thread = _Thread()
      ..answer = '## Task 1\nDo the work.\n'
      ..captureFailure = Exception('the bridge refused it');
    final model = thread.model();

    expect(await model.freeze(), isNull);
    expect(model.failure, contains('the bridge refused it'));
    await pumpEventQueue();
    expect(thread.captures, hasLength(1));
  });
}
