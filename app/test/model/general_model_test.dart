import 'package:flutter/foundation.dart' show Brightness;
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/app_mode.dart';
import 'package:marshal_app/src/model/general_model.dart';
import 'package:marshal_app/src/model/thread_view_state.dart' show Density;

/// The preferences General sets: what a device's saved names open as, and what
/// a change writes back to that device.
void main() {
  test('saved choices open as the preferences', () {
    final preferences = GeneralPreferences(appearance: 'dark', density: 'full');

    expect(preferences.appearance, Appearance.dark);
    expect(preferences.brightness, Brightness.dark);
    expect(preferences.appearanceWords, 'Dark');
    expect(preferences.density, Density.full);
    expect(preferences.densityWords, 'Detailed');
  });

  test('an unknown saved name is ignored', () {
    // A name another version wrote, or a file edited by hand: the preference
    // opens on the default rather than failing.
    final preferences = GeneralPreferences(
      appearance: 'sepia',
      density: 'cosy',
    );

    expect(preferences.appearance, Appearance.system);
    expect(preferences.brightness, isNull);
    expect(preferences.density, Density.comfortable);
  });

  test('a change is saved', () {
    final saved = <String, String>{};
    final preferences = GeneralPreferences(
      save: (key, value) => saved[key] = value,
    );

    preferences.setAppearance(Appearance.dark);
    expect(saved, {'appearance': 'dark'});

    preferences.setDensity(Density.outline);
    expect(saved, {'appearance': 'dark', 'density': 'outline'});

    // Choosing what is already chosen changes nothing, so nothing is written.
    preferences.setAppearance(Appearance.dark);
    expect(saved, {'appearance': 'dark', 'density': 'outline'});
  });

  // Native apps D3, task 2: Settings › General shows the mode and lets the
  // person change it. Leaving *run here* asks whether to stop this machine's
  // daemon or leave it running, and never removes it.
  group('the mode row', () {
    /// A model over [mode], with [stopped] recording whether the daemon was
    /// stopped, and [trayUnavailable] what the app knows of a missing
    /// menu-bar item.
    (GeneralModel, List<String>) modelFor(
      AppModeStore? mode, {
      String? Function()? trayUnavailable,
    }) {
      final stopped = <String>[];
      final model = GeneralModel.fixture(
        preferences: GeneralPreferences(),
        mode: mode,
        stopDaemon: () async => stopped.add('stop'),
        trayUnavailable: trayUnavailable,
      );
      return (model, stopped);
    }

    test('is drawn with the mode in force', () {
      final (model, _) = modelFor(AppModeStore(null)..choose(AppMode.runHere));

      final row = model.items.firstWhere((s) => s.id == 'mode');
      expect(row.name, 'Where Marshal runs');
      expect(row.value, 'runHere');
      expect(row.chosenLabel, 'Run Marshal here');
    });

    test('a mode this device kept reads as connect', () {
      final (model, _) = modelFor(AppModeStore(null)..choose(AppMode.connect));

      expect(model.items.firstWhere((s) => s.id == 'mode').value, 'connect');
    });

    test('a build with no mode has no row at all', () {
      // A browser was served by the daemon it reaches, so it never chose.
      final (model, _) = modelFor(null);

      expect(
        model.items.where((s) => s.id == 'mode'),
        isEmpty,
        reason: 'a browser is never asked how to run Marshal',
      );
    });

    test('choosing run here keeps the daemon running', () async {
      final store = AppModeStore(null)..choose(AppMode.connect);
      final (model, stopped) = modelFor(store);

      final row = model.items.firstWhere((s) => s.id == 'mode');
      await model.persist(row.chosen('runHere'));

      expect(store.mode, AppMode.runHere);
      expect(
        stopped,
        isEmpty,
        reason: 'returning to run here never stops the daemon on the way',
      );
    });

    test(
      'connecting and leaving it running does not stop the daemon',
      () async {
        final store = AppModeStore(null)..choose(AppMode.runHere);
        final (model, stopped) = modelFor(store);

        final row = model.items.firstWhere((s) => s.id == 'mode');
        await model.persist(row.chosen('connect'));

        expect(store.mode, AppMode.connect);
        expect(stopped, isEmpty);
      },
    );

    test('choosing connect drops the hosts a daemon found, and only then', () async {
      // Leaving *run here* says this machine runs no daemon (native apps D3),
      // so the hosts reached down its socket are not ones the app can reach:
      // they go, and the addresses the person added stay — which is why the
      // drop is the registry's own question rather than a list emptied here.
      final store = AppModeStore(null)..choose(AppMode.runHere);
      var dropped = 0;
      final model = GeneralModel.fixture(
        preferences: GeneralPreferences(),
        mode: store,
        dropDaemonHosts: () => dropped++,
      );

      await model.persist(
        model.items.firstWhere((s) => s.id == 'mode').chosen('connect'),
      );

      expect(store.mode, AppMode.connect);
      expect(
        dropped,
        1,
        reason: 'connect is what makes the sockets unreachable',
      );

      // Returning to run here drops nothing: the daemon's hosts come back with
      // the next discovery, and the list is left as it stands.
      await model.persist(
        model.items.firstWhere((s) => s.id == 'mode').chosen('runHere'),
      );

      expect(store.mode, AppMode.runHere);
      expect(
        dropped,
        1,
        reason: 'a return to run here keeps the list as it is',
      );
    });

    test(
      'connecting and stopping it stops the daemon, and only then',
      () async {
        final store = AppModeStore(null)..choose(AppMode.runHere);
        final (model, stopped) = modelFor(store);

        final row = model.items.firstWhere((s) => s.id == 'mode');
        final saved = await model.persist(row.chosen('connectStop'));

        expect(store.mode, AppMode.connect, reason: 'the mode still changes');
        expect(stopped, ['stop'], reason: 'the choice that says so stops it');
        // The row says where the app ended up, not how it got there.
        expect(saved.value, 'connect');
      },
    );

    test('the change never uninstalls: only a stop is asked of the tray', () {
      // The row offers a stop and nothing else, so the daemon a person left is
      // the daemon they come back to.
      final (model, _) = modelFor(AppModeStore(null)..choose(AppMode.runHere));

      final row = model.items.firstWhere((s) => s.id == 'mode');
      expect(row.choices.map((c) => c.value), [
        'runHere',
        'connect',
        'connectStop',
      ]);
      for (final choice in row.choices) {
        expect(
          choice.about.toLowerCase(),
          isNot(contains('uninstall')),
          reason: 'no choice uninstalls this machine’s daemon',
        );
      }
    });

    // Native apps D3, task 3: a desktop with no AppIndicator still runs, and
    // Settings says once why there is no menu-bar item.
    test('says why this desktop has no menu-bar item', () {
      final (model, _) = modelFor(
        AppModeStore(null)..choose(AppMode.connect),
        trayUnavailable: () => 'no AppIndicator support on this desktop',
      );

      final row = model.items.firstWhere((s) => s.id == 'mode');
      expect(
        row.note,
        contains('no AppIndicator support on this desktop'),
        reason: 'the one place a person looks for the missing icon',
      );
    });

    test('says nothing about a tray when the desktop has one', () {
      final (model, _) = modelFor(AppModeStore(null)..choose(AppMode.runHere));

      final row = model.items.firstWhere((s) => s.id == 'mode');
      expect(row.note, isNot(contains('menu-bar item')));
    });

    test('the note is written for the plain text it is drawn as', () {
      // A `note` is a plain `Text` in General, never markdown: emphasis
      // markers would reach the person as asterisks.
      final (model, _) = modelFor(AppModeStore(null)..choose(AppMode.runHere));

      final row = model.items.firstWhere((s) => s.id == 'mode');
      expect(row.note, isNot(contains('*')));
    });
  });
}
