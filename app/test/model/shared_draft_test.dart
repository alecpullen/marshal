import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';

/// A daemon's copy of one thread's draft, as two browser profiles share it
/// (remote Studio plan 3 task 2).
///
/// It is a fake of the store, not of the socket: the routes
/// [SharedDraftRoutes] take are functions, so one test can be two devices
/// editing the same draft with no transport and no daemon.
class _FakeDaemon {
  String text = '';
  int revision = 0;

  /// Whether the daemon answers at all. A false daemon is a device that lost
  /// its connection, which is not the same as one with nothing stored.
  bool reachable = true;

  /// What was stored, in order, so a test can tell one save from several.
  final saves = <String>[];

  /// The revisions a clear named.
  final clears = <int>[];

  SharedDraftRoutes routes({
    Duration debounce = const Duration(milliseconds: 5),
  }) => SharedDraftRoutes(
    debounce: debounce,
    read: () async {
      if (!reachable) throw StateError('the daemon is unreachable');
      if (revision == 0) return null;
      return SharedDraft(text: text, revision: revision);
    },
    save: (value, {required expectedRevision}) async {
      if (!reachable) throw StateError('the daemon is unreachable');
      if (expectedRevision != revision) {
        throw SharedDraftConflict(SharedDraft(text: text, revision: revision));
      }
      revision++;
      text = value;
      saves.add(value);
      return SharedDraft(text: text, revision: revision);
    },
    clear: ({required expectedRevision}) async {
      if (!reachable) throw StateError('the daemon is unreachable');
      if (expectedRevision != revision) {
        throw SharedDraftConflict(SharedDraft(text: text, revision: revision));
      }
      clears.add(expectedRevision);
      revision++;
      text = '';
      return SharedDraft(text: '', revision: revision);
    },
  );
}

/// One browser profile's view of a thread: its own [ThreadViewState], sharing
/// the one daemon the other profile shares.
Future<ThreadViewState> _profile(_FakeDaemon daemon, {String text = ''}) async {
  final view = ThreadViewState();
  if (text.isNotEmpty) view.draft = text;
  await view.shareDraft(daemon.routes());
  return view;
}

void main() {
  test('a reply typed on one device opens on another', () async {
    final daemon = _FakeDaemon();
    final a = await _profile(daemon);
    a.draft = 'use the existing session store';
    await a.flushDraft();
    expect(daemon.text, 'use the existing session store');
    expect(a.sharing, DraftSharing.shared);

    // The second profile has never seen this thread; it opens on the same text.
    final b = await _profile(daemon);
    expect(b.draft, 'use the existing session store');
    expect(b.sharing, DraftSharing.shared);
    expect(b.sharedDraft!.revision, 1);

    a.dispose();
    b.dispose();
  });

  test('both devices edit: the second save shows both texts and asks', () async {
    final daemon = _FakeDaemon();
    final a = await _profile(daemon, text: 'first draft');
    await a.flushDraft();
    final b = await _profile(daemon);
    expect(b.draft, 'first draft');

    // A writes, then B — still holding revision 1 — writes.
    a.draft = 'A, written while B was reading';
    await a.flushDraft();
    b.draft = 'B, written offline';
    await b.flushDraft();

    expect(b.sharing, DraftSharing.conflict);
    expect(b.draft, 'B, written offline', reason: 'B keeps its own words');
    expect(b.draftConflict!.text, 'A, written while B was reading');
    expect(b.draftConflict!.revision, 2);

    // The explicit choice: keep this device's text, which writes over the
    // daemon's copy at the revision it holds now.
    await b.keepLocalDraft();
    expect(daemon.text, 'B, written offline');
    expect(b.sharing, DraftSharing.shared);

    // The other choice takes the daemon's text instead. A still holds revision
    // 2, so its own save is refused first — the same conflict from the other
    // side — and taking the daemon's text settles it.
    a.draft = 'A again';
    await a.flushDraft();
    expect(a.sharing, DraftSharing.conflict);
    a.useSharedDraft();
    expect(a.draft, 'B, written offline');
    expect(a.sharing, DraftSharing.shared);

    a.draft = 'A moved on';
    await a.flushDraft();
    final c = await _profile(daemon);
    expect(c.draft, 'A moved on');
    c.draft = 'C typed over it';
    a.draft = 'A moved on again';
    await a.flushDraft();
    await c.flushDraft();
    expect(c.sharing, DraftSharing.conflict);
    c.useSharedDraft();
    expect(c.draft, 'A moved on again');
    expect(c.sharing, DraftSharing.shared);
    expect(c.draftConflict, isNull);

    a.dispose();
    b.dispose();
    c.dispose();
  });

  test('a device that loses its connection keeps its text and says it is not saved', () async {
    final daemon = _FakeDaemon();
    final a = await _profile(daemon);

    // The connection drops, and then the operator types.
    daemon.reachable = false;
    a.draft = 'half a thought';
    await a.flushDraft();
    expect(a.draft, 'half a thought', reason: 'the text is still here');
    expect(a.sharing, DraftSharing.failed);
    expect(daemon.text, isEmpty);

    // A reload while the daemon is unreachable reports the same thing rather
    // than claiming a shared copy it never read.
    final b = await _profile(daemon);
    expect(b.sharing, DraftSharing.failed);
    b.dispose();

    // Reconnected, the same save goes through.
    daemon.reachable = true;
    await a.flushDraft();
    expect(daemon.text, 'half a thought');
    expect(a.sharing, DraftSharing.shared);

    a.dispose();
  });

  test(
    'clearing names the revision actually read, and never drops newer text',
    () async {
      final daemon = _FakeDaemon();
      final a = await _profile(daemon, text: 'what was sent');
      await a.flushDraft();
      expect(a.sharedDraft!.revision, 1);

      // Another device types something after the send but before the clear.
      final b = await _profile(daemon);
      b.draft = 'not sent by anyone';
      await b.flushDraft();
      expect(daemon.text, 'not sent by anyone');

      // A's clear names revision 1 and is refused: the newer text is adopted,
      // not deleted, because clearing a sent draft must not lose unsent words.
      await a.clearSharedDraft();
      expect(daemon.text, 'not sent by anyone');
      expect(a.draft, 'not sent by anyone');
      expect(a.sharing, DraftSharing.shared);

      // With nobody else typing, the clear lands on the revision it read.
      await b.clearSharedDraft();
      expect(daemon.text, isEmpty);
      expect(daemon.clears, [2]);
      expect(b.sharing, DraftSharing.local);

      a.dispose();
      b.dispose();
    },
  );

  test('a secret field is never shared', () async {
    final daemon = _FakeDaemon();
    final view = ThreadViewState();
    await view.shareDraft(daemon.routes(), secretField: true);
    view.draft = 'hunter2';
    await view.flushDraft();

    expect(view.draftIsShared, isFalse);
    expect(daemon.text, isEmpty);
    expect(daemon.saves, isEmpty);
    view.dispose();
  });

  test('a save follows a pause in typing, and leaving saves at once', () async {
    final daemon = _FakeDaemon();
    final view = await _profile(daemon);

    view.draft = 'typed';
    expect(daemon.text, isEmpty, reason: 'the debounce has not expired yet');
    await Future<void>.delayed(const Duration(milliseconds: 40));
    expect(daemon.text, 'typed');
    expect(daemon.saves, ['typed']);

    // A navigation flushes what is still dirty instead of waiting it out.
    view.draft = 'typed and left at once';
    await view.flushDraft();
    expect(daemon.text, 'typed and left at once');
    expect(view.sharing, DraftSharing.shared);

    view.dispose();
  });

  test(
    'a daemon holding a different text is a conflict, never an overwrite',
    () async {
      final daemon = _FakeDaemon();
      // The local device has text the daemon has never seen, and the daemon has
      // its own: opening must not pick one silently.
      daemon.text = 'from the other device';
      daemon.revision = 4;
      final view = await _profile(daemon, text: 'from this device');

      expect(view.sharing, DraftSharing.conflict);
      expect(view.draft, 'from this device');
      expect(view.draftConflict!.text, 'from the other device');
      expect(view.draftConflict!.revision, 4);
      expect(daemon.saves, isEmpty, reason: 'nothing was written over either');

      view.dispose();
    },
  );
}
