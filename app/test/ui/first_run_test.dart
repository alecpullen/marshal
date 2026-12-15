import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/first_run/first_run_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

/// The one question a desktop asks on its first start (native apps D3, task 2):
/// running Marshal here, and connecting to one that runs elsewhere.
void main() {
  /// Pumps the screen with the answers a test names.
  Future<void> pump(
    WidgetTester tester, {
    Future<void> Function()? onRunHere,
    Future<FirstRunAnswer> Function(String name, String address)? onConnect,
  }) async {
    tester.view.physicalSize = const Size(1024, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        home: FirstRunScreen(
          onRunHere: onRunHere ?? () async {},
          onConnect:
              onConnect ??
              (name, address) async =>
                  const FirstRunAnswer.answered(version: '0.9.1'),
        ),
      ),
    );
  }

  testWidgets('offers both ways in before anything is chosen', (tester) async {
    await pump(tester);

    expect(find.text('Set up Marshal'), findsOneWidget);
    // Running here says what it will do, so the answer is informed.
    expect(find.textContaining('starts at login'), findsOneWidget);
    // An AppImage install copies the binaries to ~/.local/bin first, and says
    // so before the person chooses (plan 5, task 2).
    expect(find.textContaining('~/.local/bin'), findsOneWidget);
    expect(find.text('Run Marshal here'), findsOneWidget);
    expect(find.text('Connect'), findsOneWidget);
    // Nothing has been answered, so nothing is wrong yet.
    expect(find.byType(StateMessage), findsNothing);
  });

  testWidgets('running here hands over to the install', (tester) async {
    var ran = 0;
    await pump(tester, onRunHere: () async => ran++);

    await tester.tap(find.text('Run Marshal here'));
    await tester.pump();

    expect(ran, 1);
  });

  testWidgets('a failed install is shown under the action that asked', (
    tester,
  ) async {
    await pump(
      tester,
      onRunHere: () async => throw StateError('systemctl: no such unit'),
    );

    await tester.tap(find.text('Run Marshal here'));
    await tester.pump();
    await tester.pump();

    expect(find.textContaining('no such unit'), findsOneWidget);
    // The button is usable again: a failure is not a dead screen.
    expect(
      tester.widget<Btn>(find.byType(Btn).first).onTap,
      isNotNull,
      reason: 'a failed install must be retryable',
    );
  });

  testWidgets('connecting keeps the fields and says why an address failed', (
    tester,
  ) async {
    var checks = 0;
    await pump(
      tester,
      onConnect: (name, address) async {
        checks++;
        expect(name, 'box');
        expect(address, 'https://box.tailnet.ts.net');
        return const FirstRunAnswer.failed(
          'the proxy at box.tailnet.ts.net asked for a browser sign-in, which '
          'this app cannot do yet',
        );
      },
    );

    await tester.enterText(find.byType(EditableText).first, 'box');
    await tester.enterText(
      find.byType(EditableText).last,
      'https://box.tailnet.ts.net',
    );
    await tester.tap(find.text('Connect'));
    await tester.pump();
    await tester.pump();

    expect(checks, 1, reason: 'the address was read once');
    expect(find.textContaining('browser sign-in'), findsOneWidget);
  });

  testWidgets('an address that answered is kept and opens the Studio', (
    tester,
  ) async {
    var kept = 0;
    await pump(
      tester,
      onConnect: (name, address) async {
        kept++;
        return const FirstRunAnswer.answered(version: '0.9.1');
      },
    );

    await tester.enterText(find.byType(EditableText).first, 'box');
    await tester.enterText(
      find.byType(EditableText).last,
      'https://box.tailnet.ts.net',
    );
    await tester.tap(find.text('Connect'));
    await tester.pump();
    await tester.pump();

    expect(kept, 1);
    // Nothing failed, so nothing is said: the app leaves this screen.
    expect(find.textContaining('asked for a browser sign-in'), findsNothing);
  });

  testWidgets('a URL that failed the check is drawn under the fields', (
    tester,
  ) async {
    // The fixture state: what a person comes back to when the address they
    // typed is not a Marshal daemon.
    tester.view.physicalSize = const Size(1024, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        home: FirstRunScreen(
          onRunHere: () async {},
          onConnect: (name, address) async =>
              const FirstRunAnswer.answered(version: '0.9.1'),
          initialFailure: 'nothing answered at box.tailnet.ts.net.',
        ),
      ),
    );

    expect(
      find.text('nothing answered at box.tailnet.ts.net.'),
      findsOneWidget,
    );
    // The fields are still there to correct.
    expect(find.byType(EditableText), findsNWidgets(2));
  });
}
