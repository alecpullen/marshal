import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/preference_store.dart';
import 'package:marshal_app/src/client/url_hosts.dart';
import 'package:marshal_app/src/model/hosts_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/first_run.dart';

/// The phone's first run (native apps 3, task 1; design D3, D6): a build that
/// reaches no host opens on the add-a-host form itself, keeps the host the form
/// read and accepted, and opens the Studio on it — while an address that wanted
/// a browser sign-in is refused and keeps the form.
///
/// The address read is the model's own seam, so the real form is what is
/// driven here: only what the address answered is scripted.

/// What the fixture's addresses answer when they answer: a Marshal daemon, as
/// the real read reports it.
Future<UrlHostAnswer> answered(Uri url) async =>
    const UrlHostAnswer.answered(version: '0.9.1', profile: 'default');

/// The refusal a proxy with a sign-in page gives, in the read's own words
/// (design D2).
const signInRefusal =
    'this address asks for a browser sign-in, which this app cannot do yet';

void main() {
  /// This device's hosts store, in memory, as the app keeps it.
  UrlHosts urls() => UrlHosts(_MemoryPreferences());

  /// The model the first run's form adds through: this device's store, and the
  /// read [probe] scripts.
  HostsModel modelFor({
    Future<UrlHostAnswer> Function(Uri url) probe = answered,
    UrlHosts? store,
  }) =>
      HostsModel.fixture(const [], urlHosts: store ?? urls(), probeUrl: probe);

  /// The app as the composition root builds it with no host yet: the gate, the
  /// first run behind it, and the Studio it opens.
  Widget gate({required HostsModel model, bool enabled = true}) => EmberApp(
    brightness: Brightness.light,
    home: FirstRunGate(
      enabled: enabled,
      model: model,
      studio: const SizedBox(key: Key('studio')),
    ),
  );

  /// Types the host's name and address into the form's two fields, in that
  /// order.
  Future<void> fill(
    WidgetTester tester, {
    String name = 'strix',
    String address = 'https://strix.tailnet.ts.net',
  }) async {
    await tester.enterText(find.byType(EditableText).at(0), name);
    await tester.enterText(find.byType(EditableText).at(1), address);
    await tester.pump();
  }

  testWidgets('it says what to do first, and stands the add form alone', (
    tester,
  ) async {
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: FirstRun(model: modelFor(), onAdded: () {}),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('Add your first host'), findsOneWidget);
    // The two steps to have taken before an address answers, in a person's
    // words: the network, then the address the daemon publishes.
    expect(find.textContaining('tailscale serve'), findsOneWidget);
    expect(find.textContaining('web_url'), findsOneWidget);
    // The form itself: a name and an address, and a way to add it.
    expect(find.text('Name'), findsOneWidget);
    expect(find.text('Address'), findsOneWidget);
    expect(find.text('Add'), findsOneWidget);
    expect(find.textContaining('sign-in page'), findsOneWidget);
  });

  testWidgets('a host that answers is kept, and the Studio opens on it', (
    tester,
  ) async {
    final store = urls();
    final model = modelFor(store: store);
    await tester.pumpWidget(gate(model: model));
    await tester.pumpAndSettle();

    await fill(tester);
    await tester.tap(find.text('Add'));
    await tester.pumpAndSettle();

    expect(store.read().map((host) => host.name), [
      'strix',
    ], reason: 'the host the read accepted is this device\'s to keep (D1)');
    expect(
      find.byKey(const Key('studio')),
      findsOneWidget,
      reason: 'a phone with a host opens the Studio, not the form again',
    );
  });

  testWidgets('an address that wants a sign-in is refused, and kept unadded', (
    tester,
  ) async {
    final store = urls();
    final model = modelFor(
      probe: (url) async => const UrlHostAnswer.failed(signInRefusal),
      store: store,
    );
    await tester.pumpWidget(gate(model: model));
    await tester.pumpAndSettle();

    await fill(tester, address: 'https://box.example.com');
    await tester.tap(find.text('Add'));
    await tester.pumpAndSettle();

    expect(find.textContaining('browser sign-in'), findsOneWidget);
    expect(store.read(), isEmpty, reason: 'nothing is kept at a refusal (D2)');
    expect(
      find.byKey(const Key('studio')),
      findsNothing,
      reason: 'the form stays, so the address can be corrected',
    );
  });

  testWidgets('a build that can reach a host opens the Studio at once', (
    tester,
  ) async {
    // A desktop, a browser, and a phone that already added a host: the first
    // run is not theirs, and the gate is not in the way.
    await tester.pumpWidget(gate(model: modelFor(), enabled: false));
    await tester.pumpAndSettle();

    expect(find.byKey(const Key('studio')), findsOneWidget);
    expect(find.text('Add your first host'), findsNothing);
  });

  testWidgets('the form fits a phone at 130% text, upright and turned', (
    tester,
  ) async {
    // design-system.md §4: nothing overflows at a phone's width, and a person
    // who reads at 130% is not a reason to clip the form (native apps 3,
    // task 2).
    for (final size in const [Size(360, 800), Size(800, 360)]) {
      tester.view.physicalSize = size;
      tester.view.devicePixelRatio = 1;
      tester.platformDispatcher.textScaleFactorTestValue = 1.3;
      addTearDown(tester.view.reset);
      addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);

      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: FirstRun(model: modelFor(), onAdded: () {}),
        ),
      );
      await tester.pumpAndSettle();

      expect(tester.takeException(), isNull);
    }
  });
}

/// This device's preference store, in memory: the hosts a test adds are kept
/// here, so a test reads back exactly what the form wrote.
class _MemoryPreferences implements PreferenceStore {
  final Map<String, String> written = {};

  @override
  String? read(String key) => written[key];

  @override
  void write(String key, String value) => written[key] = value;
}
