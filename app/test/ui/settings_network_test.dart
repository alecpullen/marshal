import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/network_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/network_section.dart';

/// Settings' Network section (F7 decision 7): an empty list says why it is
/// empty, and the filter stays only when there is something to filter.
void main() {
  const proxyOff =
      "Nothing is recorded, because this host's network proxy is off.";
  const nothingYet = 'No agent has reached the network yet.';

  Future<void> pump(WidgetTester tester, NetworkModel model) async {
    addTearDown(model.dispose);
    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: NetworkSection(model: model),
      ),
    );
  }

  testWidgets('with the proxy off it says nothing is recorded', (tester) async {
    final model = NetworkModel.fixture(processMode: true);
    expect(model.recordsNothing, isTrue);
    await pump(tester, model);

    expect(find.text(proxyOff), findsOneWidget);
    expect(find.text(nothingYet), findsNothing);
    // Nothing to filter, so the filter row is left out.
    expect(find.text('Filter'), findsNothing);
  });

  testWidgets('with the proxy on it says no agent has reached the network', (
    tester,
  ) async {
    final model = NetworkModel.fixture();
    expect(model.recordsNothing, isFalse);
    await pump(tester, model);

    expect(find.text(nothingYet), findsOneWidget);
    expect(find.text(proxyOff), findsNothing);
    expect(find.text('Filter'), findsNothing);
  });

  testWidgets('the filter stays when it hides every host', (tester) async {
    final model = NetworkModel.fixture(scope: const NetworkScope(agent: 'a-1'));
    await pump(tester, model);

    expect(find.text('Filter'), findsOneWidget);
    expect(find.text(nothingYet), findsNothing);
  });
}
