import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/host.dart' show HostKind, HostReach;
import 'package:marshal_app/src/client/preference_store.dart';
import 'package:marshal_app/src/client/url_hosts.dart';
import 'package:marshal_app/src/model/fleet_store.dart' show HostView;
import 'package:marshal_app/src/model/hosts_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/hosts_section.dart';

/// Settings › Hosts for a host the person added by its address (native apps 1,
/// task 2): the detail says how it is reached, removing it forgets it on this
/// device alone, and the add form shows what the address answered before
/// anything is kept (D1, D2).
///
/// The address read is the model's own seam, so every case here drives the real
/// form and the real detail: what a read answers is scripted, and what the form
/// does with it is what is under test.
final now = DateTime.utc(2026, 11, 17, 4, 8);

final strixUrl = Uri.parse('https://strix.tailnet.ts.net');

/// The host the fixtures add, as the store keeps it.
final strixHost = UrlHost(name: 'strix', url: strixUrl);

/// The address answer the fixtures use: a Marshal daemon, as the real read
/// would report it.
Future<UrlHostAnswer> answered(Uri url) async =>
    const UrlHostAnswer.answered(version: '0.9.1', profile: 'default');

HostView urlHost({HostReach reach = HostReach.live}) => HostView(
  name: 'strix',
  kind: HostKind.server,
  reach: reach,
  lastContact: reach == HostReach.live
      ? now
      : now.subtract(const Duration(minutes: 4)),
  url: strixUrl,
);

void main() {
  /// A model holding strix, with the address kept in a store of this test's.
  HostsModel modelWith({
    Future<UrlHostAnswer> Function(Uri url)? probe,
    List<String>? forgotten,
    UrlHosts? urls,
  }) => HostsModel.fixture(
    [urlHost()],
    urlHosts: urls ?? (UrlHosts(_MemoryPreferences())..add(strixHost)),
    probeUrl: probe ?? answered,
    forget: forgotten?.add,
  );

  /// A model that lists no host yet, which is what the add form starts from: a
  /// name the fleet already lists is refused by the model, not the form.
  HostsModel formModel({
    Future<UrlHostAnswer> Function(Uri url)? probe,
    UrlHosts? urls,
  }) => HostsModel.fixture(
    const [],
    urlHosts: urls ?? UrlHosts(_MemoryPreferences()),
    probeUrl: probe ?? answered,
  );

  /// The form on its own, as the add sheet presents it.
  Future<void> pumpForm(WidgetTester tester, HostsModel model) async {
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SingleChildScrollView(child: HostUrlForm(model: model)),
      ),
    );
    await tester.pumpAndSettle();
  }

  /// Types a value into the form's field at [at]: the name is first, the
  /// address second.
  Future<void> type(WidgetTester tester, int at, String value) async {
    await tester.enterText(find.byType(EditableText).at(at), value);
    await tester.pump();
  }

  testWidgets('the detail says the host is reached over HTTPS at its address', (
    tester,
  ) async {
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HostsSection(model: modelWith(), now: now),
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.text('strix').first);
    await tester.pumpAndSettle();

    expect(
      find.text('Over HTTPS at https://strix.tailnet.ts.net'),
      findsWidgets,
      reason:
          'the row and the detail both say how the host is reached; a '
          'tunnelled host says it over SSH',
    );
    expect(find.text('SSH'), findsNothing);
  });

  testWidgets('removing it forgets it on this device, and says so', (
    tester,
  ) async {
    final urls = UrlHosts(_MemoryPreferences())..add(strixHost);
    final forgotten = <String>[];
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HostsSection(
          model: modelWith(urls: urls, forgotten: forgotten),
          now: now,
        ),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('strix').first);
    await tester.pumpAndSettle();

    await tester.tap(find.widgetWithText(Btn, 'Remove…'));
    await tester.pumpAndSettle();

    expect(
      find.textContaining('Nothing on that machine changes'),
      findsOneWidget,
      reason: 'the confirmation names what is and is not lost',
    );
    expect(
      find.textContaining('deletes its table from fleet.toml'),
      findsNothing,
      reason: 'a host added by address has no table there',
    );

    await tester.tap(find.widgetWithText(Btn, 'Remove'));
    await tester.pumpAndSettle();

    expect(urls.read(), isEmpty, reason: 'it is forgotten in the app only');
    expect(forgotten, ['strix'], reason: 'the fleet drops its row');
  });

  testWidgets('the add form shows what the address answered', (tester) async {
    await pumpForm(tester, formModel());

    await type(tester, 0, 'strix');
    await type(tester, 1, 'strix.tailnet.ts.net');
    await tester.tap(find.widgetWithText(Btn, 'Check the address'));
    await tester.pumpAndSettle();

    expect(
      find.text('A Marshal 0.9.1 daemon answered, on profile default.'),
      findsOneWidget,
      reason: 'the person sees what is there before a host is kept',
    );
  });

  testWidgets('a failed check shows the words and keeps the name', (
    tester,
  ) async {
    await pumpForm(
      tester,
      formModel(
        probe: (url) async => const UrlHostAnswer.failed(
          'this address asks for a browser sign-in, which this app cannot do '
          'yet',
        ),
      ),
    );

    await type(tester, 0, 'strix');
    await type(tester, 1, 'strix.tailnet.ts.net');
    await tester.tap(find.widgetWithText(Btn, 'Check the address'));
    await tester.pumpAndSettle();

    expect(
      find.textContaining('asks for a browser sign-in'),
      findsOneWidget,
      reason: 'the failure is what a person reads, not a status code',
    );
    expect(
      find.text('strix'),
      findsWidgets,
      reason: 'the fields are kept so the address can be corrected',
    );
  });

  testWidgets('adding keeps the address', (tester) async {
    final urls = UrlHosts(_MemoryPreferences());
    await pumpForm(tester, formModel(urls: urls));

    await type(tester, 0, 'strix');
    await type(tester, 1, 'https://strix.tailnet.ts.net');
    await tester.tap(find.widgetWithText(Btn, 'Add'));
    await tester.pumpAndSettle();

    expect(urls.read().single.name, 'strix');
    expect(urls.read().single.url, strixUrl);
  });
}

/// This device's store, in memory.
class _MemoryPreferences implements PreferenceStore {
  final Map<String, String> written = {};

  @override
  String? read(String key) => written[key];

  @override
  void write(String key, String value) => written[key] = value;
}
