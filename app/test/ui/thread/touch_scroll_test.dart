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

/// The words of the row the fixture draws for [step].
String _headline(int step) => 'Step number $step mapped the fixtures';

/// A patch that appends [id] as a step of the turn: one event the session
/// appended while the person was reading older content.
Map<String, dynamic> _appendStep(StackStore store, String id) =>
    <String, dynamic>{
      'kind': 'stack_patch',
      'rev': store.rev + 1,
      'baseRev': store.rev,
      'roots': store.roots,
      'upsert': [
        {
          'id': 'turn:1',
          'kind': 'turn',
          'children': [...?store.node('turn:1')?.children, id],
        },
        {
          'id': id,
          'kind': 'step',
          'parent': 'turn:1',
          'step': {'headline': _headline(int.parse(id.split(':').last))},
        },
      ],
    };

/// A patch that gives an existing step [id] new words, without appending
/// anything.
Map<String, dynamic> _editStep(StackStore store, String id, String headline) {
  final node = store.node(id);
  return <String, dynamic>{
    'kind': 'stack_patch',
    'rev': store.rev + 1,
    'baseRev': store.rev,
    'roots': store.roots,
    'upsert': [
      {
        'id': id,
        'kind': 'step',
        'parent': 'turn:1',
        if (node?.children != null) 'children': node!.children,
        'step': {'headline': headline},
      },
    ],
  };
}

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

  testWidgets('dragging up from the live end is not undone by new lines', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    final window = tester.getRect(find.byType(ListView));
    var at = Offset(window.center.dx, window.bottom - 60);
    final gesture = await tester.startGesture(
      at,
      kind: PointerDeviceKind.touch,
    );
    await tester.pump();
    final pixels = <double>[];
    for (var i = 0; i < 30; i++) {
      at += const Offset(0, 4);
      await gesture.moveTo(at);
      await tester.pump(const Duration(milliseconds: 16));
      if (i % 3 == 0) {
        final step = 41 + i ~/ 3;
        store.onUpdate(_appendStep(store, 'step:$step'));
      }
      await tester.pump(const Duration(milliseconds: 4));
      pixels.add(_listPosition(tester).pixels);
    }
    await gesture.up();
    await tester.pumpAndSettle();

    expect(view.following, isFalse);
    // Once the drag moved the list, it never moved back towards the end.
    final firstMoved = pixels.indexWhere((p) => p < pixels.first - 0.01);
    expect(firstMoved, greaterThan(0), reason: 'the drag moved the list');
    for (var i = firstMoved + 1; i < pixels.length; i++) {
      expect(
        pixels[i],
        lessThanOrEqualTo(pixels[i - 1] + 0.01),
        reason: 'frame $i moved towards the end',
      );
    }

    store.dispose();
    view.dispose();
  });

  testWidgets('a finger resting on the list is not moved by a new line', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    final window = tester.getRect(find.byType(ListView));
    final at = Offset(window.center.dx, window.bottom - 60);
    final gesture = await tester.startGesture(
      at,
      kind: PointerDeviceKind.touch,
    );
    await tester.pump();
    await gesture.moveTo(at + const Offset(0, 80));
    await tester.pump(const Duration(milliseconds: 16));
    final held = _listPosition(tester).pixels;

    store.onUpdate(_appendStep(store, 'step:41'));
    await tester.pump(const Duration(milliseconds: 16));
    await tester.pump(const Duration(milliseconds: 16));

    expect(_listPosition(tester).pixels, closeTo(held, 0.01));

    await gesture.up();
    await tester.pumpAndSettle();

    store.dispose();
    view.dispose();
  });

  testWidgets('a glide is not cut short by a new line', (tester) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.fling(
      find.byType(ListView),
      const Offset(0, 150),
      1200,
      deviceKind: PointerDeviceKind.touch,
    );
    final gliding = _listPosition(tester).pixels;

    store.onUpdate(_appendStep(store, 'step:41'));
    await tester.pump(const Duration(milliseconds: 16));
    final after = _listPosition(tester).pixels;

    // The glide was still going and a new line did not pull it back.
    expect(after, lessThanOrEqualTo(gliding + 0.01));
    expect(view.following, isFalse);

    await tester.pumpAndSettle();

    store.dispose();
    view.dispose();
  });

  testWidgets('one notch of the wheel away from the end stops following', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);
    final window = tester.getRect(find.byType(ListView));
    final before = _listPosition(tester).pixels;

    final pointer = TestPointer(1, PointerDeviceKind.mouse);
    await tester.sendEventToBinding(
      pointer.hover(Offset(window.center.dx, window.center.dy)),
    );
    await tester.sendEventToBinding(pointer.scroll(const Offset(0, -120)));
    await tester.pumpAndSettle();

    expect(_listPosition(tester).pixels, lessThan(before));
    expect(view.following, isFalse);

    store.dispose();
    view.dispose();
  });

  testWidgets('small trackpad steps away from the end all count', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);
    final window = tester.getRect(find.byType(ListView));
    final before = _listPosition(tester).pixels;

    final pointer = TestPointer(1, PointerDeviceKind.trackpad);
    await tester.sendEventToBinding(pointer.hover(window.center));
    for (var step = 1; step <= 6; step++) {
      await tester.sendEventToBinding(pointer.scroll(const Offset(0, -4)));
      await tester.pump(const Duration(milliseconds: 16));
      await tester.pump(const Duration(milliseconds: 16));
      expect(_listPosition(tester).pixels, closeTo(before - 4 * step, 0.01));
      expect(view.following, isFalse);
    }

    // A new line does not take the person back either.
    store.onUpdate(_appendStep(store, 'step:41'));
    await tester.pumpAndSettle();
    expect(view.following, isFalse);

    store.dispose();
    view.dispose();
  });

  testWidgets('trackpad steps back down to the end follow again', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);
    final window = tester.getRect(find.byType(ListView));

    final pointer = TestPointer(1, PointerDeviceKind.trackpad);
    await tester.sendEventToBinding(pointer.hover(window.center));
    await tester.sendEventToBinding(pointer.scroll(const Offset(0, -20)));
    await tester.pumpAndSettle();
    expect(view.following, isFalse);

    await tester.sendEventToBinding(pointer.scroll(const Offset(0, 20)));
    await tester.pumpAndSettle();
    expect(view.following, isTrue);

    store.dispose();
    view.dispose();
  });

  testWidgets('a short drag up stays where the finger left it', (tester) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);
    final before = _listPosition(tester).pixels;

    await tester.drag(find.byType(ListView), const Offset(0, 40));
    await tester.pumpAndSettle();

    expect(_listPosition(tester).pixels, lessThan(before - 1));
    expect(view.following, isFalse);

    store.dispose();
    view.dispose();
  });

  testWidgets('the jump control does not move the list', (tester) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);
    final before = tester.getRect(find.byType(ListView));
    expect(find.textContaining('Jump to live'), findsNothing);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();

    expect(find.textContaining('Jump to live'), findsOneWidget);
    expect(tester.getRect(find.byType(ListView)), before);

    store.dispose();
    view.dispose();
  });

  testWidgets("a mouse wheel's notches glide and add up", (tester) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);
    // The harness asks for less motion; this is the motion.
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures();
    await tester.pump();
    final window = tester.getRect(find.byType(ListView));
    final before = _listPosition(tester).pixels;

    final pointer = TestPointer(1, PointerDeviceKind.mouse);
    await tester.sendEventToBinding(pointer.hover(window.center));
    await tester.sendEventToBinding(pointer.scroll(const Offset(0, -100)));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 16));
    final part = before - _listPosition(tester).pixels;
    expect(part, greaterThan(0));
    expect(part, lessThan(100));

    // The second notch comes before the first has arrived.
    await tester.sendEventToBinding(pointer.scroll(const Offset(0, -100)));
    await tester.pump();
    await tester.pump(const Duration(seconds: 1));
    expect(_listPosition(tester).pixels, closeTo(before - 200, 0.01));

    store.dispose();
    view.dispose();
  });

  testWidgets('a notch moves at once for a person who wants less motion', (
    tester,
  ) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);
    final window = tester.getRect(find.byType(ListView));
    final before = _listPosition(tester).pixels;

    final pointer = TestPointer(1, PointerDeviceKind.mouse);
    await tester.sendEventToBinding(pointer.hover(window.center));
    await tester.sendEventToBinding(pointer.scroll(const Offset(0, -100)));
    await tester.pump();
    expect(_listPosition(tester).pixels, closeTo(before - 100, 0.01));

    store.dispose();
    view.dispose();
  });

  testWidgets('coming to rest at the end follows again', (tester) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);
    final window = tester.getRect(find.byType(ListView));

    final pointer = TestPointer(1, PointerDeviceKind.mouse);
    await tester.sendEventToBinding(
      pointer.hover(Offset(window.center.dx, window.center.dy)),
    );
    await tester.sendEventToBinding(pointer.scroll(const Offset(0, -120)));
    await tester.pumpAndSettle();
    expect(view.following, isFalse);

    await tester.sendEventToBinding(pointer.scroll(const Offset(0, 500)));
    await tester.pumpAndSettle();

    expect(view.following, isTrue);
    expect(
      _listPosition(tester).pixels,
      closeTo(_listPosition(tester).maxScrollExtent, 0.5),
    );

    store.dispose();
    view.dispose();
  });

  testWidgets('jump to live still jumps during a stream', (tester) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();
    expect(view.following, isFalse);

    store.onUpdate(_appendStep(store, 'step:41'));
    await tester.pump();
    await tester.tap(find.textContaining('Jump to live'));
    await tester.pump();

    store.onUpdate(_appendStep(store, 'step:42'));
    await tester.pumpAndSettle();

    expect(view.following, isTrue);
    expect(
      _listPosition(tester).pixels,
      closeTo(_listPosition(tester).maxScrollExtent, 0.5),
    );

    store.dispose();
    view.dispose();
  });

  testWidgets('a row that grows above keeps the reading place when nobody '
      'holds the list', (tester) async {
    final store = fixtureStore(steps: 40);
    final view = ThreadViewState();
    await pumpThread(tester, store: store, view: view);

    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();
    expect(view.following, isFalse);

    final anchor = view.anchor;
    expect(anchor, isNotNull);
    final index = int.parse(anchor!.nodeId.split(':').last);
    expect(index, greaterThan(2));
    double topOf(String id) => tester
        .getTopLeft(
          find.byWidgetPredicate(
            (widget) => widget is SelectableRow && widget.nodeId == id,
          ),
        )
        .dy;
    final before = topOf(anchor.nodeId);

    store.onUpdate(
      _editStep(
        store,
        'step:${index - 2}',
        List.filled(
          6,
          'A longer headline that wraps over several lines',
        ).join(' '),
      ),
    );
    await tester.pumpAndSettle();

    expect(topOf(anchor.nodeId), closeTo(before, 0.5));

    store.dispose();
    view.dispose();
  });
}
