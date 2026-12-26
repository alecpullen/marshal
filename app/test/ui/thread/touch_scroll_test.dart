import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/selection_layer.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import 'support.dart';

/// What the last Clipboard.setData carried.
String? _clipboard;

void _captureClipboard() {
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
      .setMockMethodCallHandler(SystemChannels.platform, (call) async {
        if (call.method == 'Clipboard.setData') {
          _clipboard = (call.arguments as Map)['text'] as String?;
        }
        return null;
      });
  addTearDown(() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(SystemChannels.platform, null);
    _clipboard = null;
  });
}

ScrollPosition _listPosition(WidgetTester tester) =>
    tester.widget<ListView>(find.byType(ListView)).controller!.position;

SelectionLayerState _layer(WidgetTester tester) =>
    tester.state<SelectionLayerState>(find.byType(SelectionLayer));

/// Drags a finger from [from] by [step] a frame for [frames] frames, after
/// the list has been pumped and the gesture has begun.
Future<void> _dragFinger(
  WidgetTester tester, {
  required Offset from,
  required Offset step,
  required int frames,
  void Function(double pixels)? onFrame,
}) async {
  final gesture = await tester.startGesture(
    from,
    kind: PointerDeviceKind.touch,
  );
  await tester.pump();
  var at = from;
  for (var i = 0; i < frames; i++) {
    at += step;
    await gesture.moveTo(at);
    await tester.pump(const Duration(milliseconds: 16));
    onFrame?.call(_listPosition(tester).pixels);
  }
  await gesture.up();
  await tester.pump();
}

void main() {
  testWidgets('a finger dragged to the top edge keeps scrolling the same way', (
    tester,
  ) async {
    final store = fixtureStore(steps: 60);
    final view = ThreadViewState()..following = false;
    await pumpThread(tester, store: store, view: view);

    final window = tester.getRect(find.byType(ListView));
    final from = Offset(window.center.dx, window.bottom - 80);
    final delivered = <double>[];
    var last = _listPosition(tester).pixels;
    await _dragFinger(
      tester,
      from: from,
      step: const Offset(0, -15),
      frames: 34,
      onFrame: (pixels) {
        final delta = pixels - last;
        last = pixels;
        if (delta.abs() > 0.01) delivered.add(delta);
      },
    );

    expect(delivered, isNotEmpty);
    for (final delta in delivered) {
      expect(delta, closeTo(15, 0.01), reason: 'moved $delta');
    }

    store.dispose();
    view.dispose();
  });

  testWidgets(
    'a finger dragged to the bottom edge keeps scrolling the same way',
    (tester) async {
      final store = fixtureStore(steps: 60);
      final view = ThreadViewState();
      await pumpThread(tester, store: store, view: view);

      final window = tester.getRect(find.byType(ListView));
      final from = Offset(window.center.dx, window.top + 80);
      final delivered = <double>[];
      var last = _listPosition(tester).pixels;
      await _dragFinger(
        tester,
        from: from,
        step: const Offset(0, 15),
        frames: 34,
        onFrame: (pixels) {
          final delta = pixels - last;
          last = pixels;
          if (delta.abs() > 0.01) delivered.add(delta);
        },
      );

      expect(delivered, isNotEmpty);
      for (final delta in delivered) {
        expect(delta, closeTo(-15, 0.01), reason: 'moved $delta');
      }

      store.dispose();
      view.dispose();
    },
  );

  testWidgets("a finger's drag selects nothing", (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    final from = tester.getCenter(
      find.text('Clean up the test fixtures nobody uses any more.'),
    );
    final gesture = await tester.startGesture(
      from,
      kind: PointerDeviceKind.touch,
    );
    await tester.pump();
    await gesture.moveTo(from + const Offset(0, -60));
    await tester.pump();
    await gesture.up();
    await tester.pump();

    expect(_layer(tester).selection.isEmpty, isTrue);

    store.dispose();
    view.dispose();
  });

  testWidgets('a mouse dragged to the edge still scrolls and selects', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState()..following = false;
    await pumpThread(tester, store: store, view: view);

    const message = 'Clean up the test fixtures nobody uses any more.';
    final from = tester.getCenter(find.text(message));
    final window = tester.getRect(find.byType(ListView));
    final gesture = await tester.startGesture(
      from,
      kind: PointerDeviceKind.mouse,
    );
    await tester.pump();
    await gesture.moveTo(Offset(from.dx, window.bottom + 8));
    for (var i = 0; i < 40; i++) {
      await tester.pump(const Duration(milliseconds: 16));
    }
    await gesture.up();
    await tester.pump();

    expect(_listPosition(tester).pixels, greaterThan(0));
    final text = _layer(tester).selectedText();
    expect(text, startsWith('s nobody uses any more.'));
    expect(text, contains('Step number 5 mapped the fixtures'));

    store.dispose();
    view.dispose();
  });

  testWidgets('holding a finger on a word selects it and offers copy', (
    tester,
  ) async {
    _captureClipboard();
    final store = fixtureStore();
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    final at = tester.getCenter(
      find.text('Clean up the test fixtures nobody uses any more.'),
    );
    await tester.longPressAt(at, kind: PointerDeviceKind.touch);
    await tester.pump();

    expect(_layer(tester).selection.isEmpty, isFalse);
    expect(find.text('Copy'), findsOneWidget);
    expect(find.text('Copy the message'), findsOneWidget);

    store.dispose();
    view.dispose();
  });

  testWidgets('copy the message copies all of it', (tester) async {
    _captureClipboard();
    final store = fixtureStore();
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    final at = tester.getCenter(
      find.text('Clean up the test fixtures nobody uses any more.'),
    );
    await tester.longPressAt(at, kind: PointerDeviceKind.touch);
    await tester.pump();
    await tester.tap(find.text('Copy the message'));
    await tester.pumpAndSettle();

    expect(_clipboard, 'Clean up the test fixtures nobody uses any more.');

    store.dispose();
    view.dispose();
  });

  testWidgets('a tap clears what a hold selected', (tester) async {
    final store = fixtureStore();
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    final at = tester.getCenter(
      find.text('Clean up the test fixtures nobody uses any more.'),
    );
    await tester.longPressAt(at, kind: PointerDeviceKind.touch);
    await tester.pump();
    expect(_layer(tester).selection.isEmpty, isFalse);

    final window = tester.getRect(find.byType(ListView));
    await tester.tapAt(
      Offset(window.center.dx, window.bottom - 10),
      kind: PointerDeviceKind.touch,
    );
    await tester.pump();
    expect(_layer(tester).selection.isEmpty, isTrue);

    store.dispose();
    view.dispose();
  });

  testWidgets('holding a link does what the link does', (tester) async {
    final opened = <String>[];
    final store = StackStore.seeded(
      StackSnapshot(
        sessionID: 's-1',
        rev: 1,
        roots: const ['turn:1'],
        nodes: const [
          WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
          WireNode(
            id: 'msg:1',
            kind: 'message',
            parent: 'turn:1',
            message: WireMessage(
              role: 'assistant',
              content: '[the plan](plan:1)',
            ),
          ),
        ],
      ),
    );
    final view = ThreadViewState();
    addTearDown(() {
      store.dispose();
      view.dispose();
    });
    tester.view.physicalSize = const Size(900, 700);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        home: Transcript(
          kind: TranscriptKind.chat,
          store: store,
          view: view,
          links: TranscriptLinks(
            mark: (text) => text,
            open: (href) =>
                () => opened.add(href),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();

    await tester.longPressAt(
      tester.getCenter(find.byType(Narration)),
      kind: PointerDeviceKind.touch,
    );
    await tester.pumpAndSettle();

    expect(opened, ['plan:1']);
    expect(find.text('Copy the message'), findsNothing);
  });
}
