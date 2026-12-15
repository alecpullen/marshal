import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/setup_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/overview/overview.dart';

/// The Overview's "Getting set up" card (first run, task 3): what each host
/// still needs before its first agent can run, and the place that fixes each
/// step. It heads the page while a first run is unfinished and goes by itself
/// once nothing is missing.
OverviewModel _overview({List<HostSetup> setups = const []}) => OverviewModel(
  needsYou: const [],
  running: const [],
  needsYouTotal: 0,
  sources: const [],
  projects: const [],
  capacity: const [],
  spend: null,
  setups: setups,
);

Widget _show(
  OverviewModel overview, {
  List<Place>? opened,
  VoidCallback? onNewWork,
}) => EmberApp(
  brightness: Brightness.light,
  home: Overview(
    overview: overview,
    now: DateTime.utc(2026, 11, 17, 4),
    onSelect: (place) => opened?.add(place),
    onNewWork: onNewWork,
    onRetry: () {},
  ),
);

void main() {
  testWidgets('a new daemon shows every step', (tester) async {
    await tester.pumpWidget(
      _show(
        _overview(setups: const [HostSetup(host: 'laptop', reachable: true)]),
      ),
    );
    await tester.pumpAndSettle();

    // The card's label is drawn uppercase, as every section label is.
    expect(find.text('GETTING SET UP'), findsOneWidget);
    // The host answers, so "did not answer" is not one of its steps.
    expect(find.text('laptop did not answer.'), findsNothing);
    expect(find.text('Connect a model provider.'), findsOneWidget);
    expect(find.text('Choose the model agents run.'), findsOneWidget);
    expect(find.text('Add a project to work in.'), findsOneWidget);
  });

  testWidgets('a silent host is only unreachable', (tester) async {
    await tester.pumpWidget(
      _show(
        _overview(setups: const [HostSetup(host: 'laptop', reachable: false)]),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('laptop did not answer.'), findsOneWidget);
    expect(find.text('Connect a model provider.'), findsNothing);
    expect(find.text('Read again'), findsOneWidget);
  });

  testWidgets('each step opens its place', (tester) async {
    final opened = <Place>[];
    var newWork = 0;
    await tester.pumpWidget(
      _show(
        _overview(setups: const [HostSetup(host: 'laptop', reachable: true)]),
        opened: opened,
        onNewWork: () => newWork++,
      ),
    );
    await tester.pumpAndSettle();

    await tester.tap(find.text('Open Connections'));
    await tester.pumpAndSettle();
    expect(
      opened.last,
      const Place(PlaceKind.settings, section: 'connections', host: 'laptop'),
    );

    await tester.tap(find.text('Open Models and routing'));
    await tester.pumpAndSettle();
    expect(
      opened.last,
      const Place(PlaceKind.settings, section: 'models', host: 'laptop'),
    );

    await tester.tap(find.text('Add a project'));
    await tester.pumpAndSettle();
    expect(newWork, 1);
  });

  testWidgets('the card leaves when the host is ready', (tester) async {
    await tester.pumpWidget(_show(_overview()));
    await tester.pumpAndSettle();

    expect(find.text('GETTING SET UP'), findsNothing);
    expect(find.text('Connect a model provider.'), findsNothing);
  });

  testWidgets('two hosts are told apart', (tester) async {
    await tester.pumpWidget(
      _show(
        _overview(
          setups: const [
            HostSetup(host: 'laptop', reachable: true),
            HostSetup(host: 'studio', reachable: true, providers: {'local'}),
          ],
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(find.text('laptop'), findsOneWidget);
    expect(find.text('studio'), findsOneWidget);
    // Each host says only what it is short of.
    expect(find.text('Connect a model provider.'), findsOneWidget);
    expect(find.text('Choose the model agents run.'), findsNWidgets(2));
  });
}
