import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/app_mode.dart';
import 'package:marshal_app/src/client/preference_store.dart';

/// The store a test keeps its preferences in: the same map the real
/// `studio.json` is, without a file.
class _MemoryStore implements PreferenceStore {
  final values = <String, String>{};

  @override
  String? read(String key) => values[key];

  @override
  void write(String key, String value) => values[key] = value;
}

void main() {
  // Native apps D3, task 1: the question is asked once, on a machine that has
  // no Marshal, and never of somebody who already uses the app.
  group('what a start does', () {
    test('a first start with no choice shows the first-run screen', () {
      expect(startOf(saved: null, localDaemonAnswers: false), AppStart.ask);
    });

    test('a saved run here starts as the app always has', () {
      expect(
        startOf(saved: AppMode.runHere, localDaemonAnswers: false),
        AppStart.runHere,
      );
    });

    test('a saved connect reaches the addresses and no local daemon', () {
      expect(
        startOf(saved: AppMode.connect, localDaemonAnswers: true),
        AppStart.connect,
      );
    });

    test('a daemon already running is taken as run here, without asking', () {
      // The point of the rule: an app that finds a daemon answering is one
      // somebody already uses, so the question would be new noise for them.
      expect(startOf(saved: null, localDaemonAnswers: true), AppStart.runHere);
    });

    test('the saved choice wins over what this start finds', () {
      expect(
        startOf(saved: AppMode.connect, localDaemonAnswers: false),
        AppStart.connect,
      );
      expect(
        startOf(saved: AppMode.runHere, localDaemonAnswers: true),
        AppStart.runHere,
      );
    });
  });

  // The home switch in `main()` is this rule, so a start that resolved to
  // *run here* or *connect* can never draw the question (task 1). It is pinned
  // here because the switch itself is unreachable from a test: only a start
  // with no choice that found nothing answering asks.
  group('whether the question is shown', () {
    test('a first start with no choice shows the first-run screen', () {
      final start = startOf(saved: null, localDaemonAnswers: false);

      expect(asksFirst(start, null), isTrue);
    });

    test('a daemon already answering never sees the question', () {
      // The harm the plan exists to prevent: somebody who uses the app today
      // meeting a question they never had.
      final start = startOf(saved: null, localDaemonAnswers: true);

      expect(start, AppStart.runHere);
      expect(asksFirst(start, null), isFalse);
    });

    test('a saved choice never sees the question', () {
      for (final saved in AppMode.values) {
        final start = startOf(saved: saved, localDaemonAnswers: false);

        expect(
          asksFirst(start, saved),
          isFalse,
          reason: '$saved was chosen, so the question is answered already',
        );
      }
    });

    test('a question with a choice beside it is not asked', () {
      // Belt and braces for the switch itself: whatever a start resolved, a
      // device that holds a mode is not asked again.
      for (final saved in AppMode.values) {
        expect(asksFirst(AppStart.ask, saved), isFalse);
      }
    });

    test('a phone never probes for a daemon, so it has nothing to ask about', () {
      // The probe spawns `marshal daemon status --json`, and a phone has no
      // binary to spawn (native apps D6). Making the call anyway would be a
      // spawn that cannot work, so the phone never makes it — and the question
      // it feeds is a desktop's.
      expect(probesDaemon(saved: null, runsLocally: false), isFalse);
      expect(
        probesDaemon(saved: AppMode.connect, runsLocally: true),
        isFalse,
        reason: 'a saved choice is not re-examined',
      );
      expect(probesDaemon(saved: null, runsLocally: true), isTrue);
    });

    test(
      'a phone with no host opens the add-a-host form, never the question',
      () {
        // Plan task 1: a phone starts into the Studio with the addresses it was
        // given, and with none opens on the form (D6). Whatever `startOf` would
        // have said had it probed, the platform answers no here — this is the
        // home switch `main()` reads, which a test can otherwise not reach.
        final start = startOf(saved: null, localDaemonAnswers: false);

        expect(
          asksFirstHere(
            start: start,
            saved: null,
            supported: true,
            runsLocally: false,
          ),
          isFalse,
          reason: 'a phone runs no daemon, so it has no choice to offer',
        );
        expect(
          asksFirstHere(
            start: start,
            saved: null,
            supported: true,
            runsLocally: true,
          ),
          isTrue,
          reason: 'a desktop with nothing saved and nothing answering asks',
        );
      },
    );

    test('a browser asks nothing either', () {
      // The same rule on the other platform: a browser was served by the daemon
      // it reaches, so it never chose and has nothing to choose (D3).
      expect(
        asksFirstHere(
          start: AppStart.ask,
          saved: null,
          supported: false,
          runsLocally: false,
        ),
        isFalse,
      );
    });

    test('a build that cannot keep a choice asks nothing', () {
      expect(
        asksFirstHere(
          start: AppStart.ask,
          saved: null,
          supported: false,
          runsLocally: true,
        ),
        isFalse,
        reason: 'the answer would be forgotten, so it is not asked for',
      );
    });
  });

  group('the choice kept on this device', () {
    test('nothing saved is no choice, and reads as run here', () {
      final mode = AppModeStore(_MemoryStore());

      expect(mode.mode, isNull, reason: 'no choice has been made');
      expect(mode.supported, isTrue);
      expect(
        mode.runsHere,
        isTrue,
        reason: 'an app with nothing saved keeps doing what it always did',
      );
    });

    test('a chosen mode is saved and read back by the next start', () {
      final store = _MemoryStore();
      AppModeStore(store).choose(AppMode.connect);

      expect(store.read(AppModeStore.key), 'connect');
      final next = AppModeStore(store);
      expect(next.mode, AppMode.connect);
      expect(next.runsHere, isFalse);
    });

    test('choosing the same mode again writes nothing twice', () {
      final store = _MemoryStore();
      final mode = AppModeStore(store)..choose(AppMode.runHere);
      var notified = 0;
      mode.addListener(() => notified++);

      mode.choose(AppMode.runHere);

      expect(notified, 0);
      expect(store.read(AppModeStore.key), 'runHere');
    });

    test('a value this build did not write is no choice at all', () {
      // Another version's name, or a hand-edited file: it is not a mode this
      // build can honour, so the next start asks rather than failing.
      final mode = AppModeStore(
        _MemoryStore()..write(AppModeStore.key, 'tray'),
      );

      expect(mode.mode, isNull);
      expect(
        startOf(saved: mode.mode, localDaemonAnswers: false),
        AppStart.ask,
      );
    });

    test('a build with no store keeps the choice for this visit only', () {
      final mode = AppModeStore(null);

      expect(mode.supported, isFalse);
      mode.choose(AppMode.connect);

      expect(mode.mode, AppMode.connect);
      expect(AppModeStore(null).mode, isNull);
    });

    test('a change is reported to whoever draws the app', () {
      final mode = AppModeStore(_MemoryStore());
      var notified = 0;
      mode.addListener(() => notified++);

      mode.choose(AppMode.connect);

      expect(notified, 1);
    });
  });
}
