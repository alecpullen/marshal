import 'dart:async';

import 'package:flutter/gestures.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter/services.dart';

import '../../model/selection.dart';
import '../../model/stack_store.dart';
import '../kit/kit.dart';

/// The selection one transcript is making, and the rows it can hit-test.
///
/// A row joins by wrapping itself in a [SelectableRow]; the layer hit-tests
/// only what is built, and the anchors it produces are model positions, so a
/// selection made across built rows still copies the rows between them.
class SelectionLayer extends StatefulWidget {
  const SelectionLayer({
    super.key,
    required this.selection,
    required this.store,
    required this.order,
    required this.controller,
    required this.child,
  });

  /// The selection this layer makes.
  final TranscriptSelection selection;

  /// The store the copied text comes from.
  final StackStore store;

  /// The node ids the list is drawing, in order.
  final List<String> order;

  /// The list's scroll controller, which the edge auto-scroll drives.
  final ScrollController controller;

  /// The list.
  final Widget child;

  @override
  State<SelectionLayer> createState() => SelectionLayerState();
}

/// The layer's state: the row registry, the pointer handling and the copy.
///
/// It is public so a test can drive a selection without a gesture, and so the
/// thread screen can copy what the keys select.
class SelectionLayerState extends State<SelectionLayer> {
  final keys = <String, GlobalKey>{};

  /// The layer's own gesture detector, so a hit-test walk knows where the
  /// rows end and the shell above the layer begins.
  final _detectorKey = GlobalKey();

  Timer? _auto;
  Offset? _last;
  int _clicks = 0;
  DateTime? _lastClickAt;
  Offset? _lastClickPosition;
  OverlayEntry? _menu;

  TranscriptSelection get selection => widget.selection;

  /// Registers a built row, so the layer can hit-test it.
  void register(String nodeId, GlobalKey key) => keys[nodeId] = key;

  /// Forgets a row the list no longer builds.
  void unregister(String nodeId, GlobalKey key) {
    if (keys[nodeId] == key) keys.remove(nodeId);
  }

  @override
  void dispose() {
    _auto?.cancel();
    _menu?.remove();
    super.dispose();
  }

  /// The text the selection would copy.
  String selectedText() => selection.copy(widget.store, widget.order);

  /// Puts the selection on the clipboard.
  Future<void> copy() async {
    final text = selectedText();
    if (text.isEmpty) return;
    await Clipboard.setData(ClipboardData(text: text));
  }

  /// The anchor at a global point, hit-testing the built rows. A point above
  /// or below them clamps to the nearest row, which is what a drag past the
  /// edge should do.
  TextAnchor? anchorAt(Offset global) {
    String? bestId;
    var bestDistance = double.infinity;
    RenderParagraph? bestParagraph;
    for (final entry in keys.entries) {
      final context = entry.value.currentContext;
      if (context == null) continue;
      final box = context.findRenderObject() as RenderBox?;
      if (box == null || !box.attached) continue;
      final top = box.localToGlobal(Offset.zero).dy;
      final bottom = top + box.size.height;
      final distance = global.dy < top
          ? top - global.dy
          : (global.dy > bottom ? global.dy - bottom : 0.0);
      if (distance >= bestDistance) continue;
      final paragraph = _paragraphIn(box);
      if (paragraph == null) continue;
      bestDistance = distance;
      bestId = entry.key;
      bestParagraph = paragraph;
    }
    if (bestId == null || bestParagraph == null) return null;
    final local = bestParagraph.globalToLocal(global);
    final clamped = Offset(
      local.dx,
      local.dy.clamp(0.0, bestParagraph.size.height),
    );
    return TextAnchor(
      bestId,
      bestParagraph.getPositionForOffset(clamped).offset,
    );
  }

  /// The first laid-out paragraph under [root].
  static RenderParagraph? _paragraphIn(RenderObject root) {
    RenderParagraph? found;
    void visit(RenderObject node) {
      if (found != null || _notCopied(node)) return;
      if (node is RenderParagraph) {
        found = node;
        return;
      }
      node.visitChildren(visit);
    }

    visit(root);
    return found;
  }

  void _down(PointerDownEvent event) {
    // Selection by dragging is the mouse's alone: a finger scrolls the list,
    // and a finger's hold selects a word through the long-press recogniser.
    if (event.kind != PointerDeviceKind.mouse) return;
    if (event.buttons == kSecondaryButton) {
      _showMenu(event.position);
      return;
    }
    // A mouse reports which button it pressed. Anything but a reported
    // non-primary button starts a selection.
    if (event.buttons != 0 && (event.buttons & kPrimaryButton) == 0) {
      return;
    }
    final at = anchorAt(event.position);
    if (at == null) return;
    _last = event.position;
    final now = DateTime.now();
    final previous = _lastClickAt;
    final samePlace =
        _lastClickPosition != null &&
        (event.position - _lastClickPosition!).distance < 4;
    _clicks =
        previous != null &&
            now.difference(previous) < const Duration(milliseconds: 400) &&
            samePlace
        ? _clicks + 1
        : 1;
    _lastClickAt = now;
    _lastClickPosition = event.position;
    if (HardwareKeyboard.instance.isShiftPressed) {
      selection.extend(at);
      return;
    }
    if (_clicks == 2) {
      selection.selectWord(at);
      return;
    }
    if (_clicks >= 3) {
      selection.selectLine(at);
      return;
    }
    selection.begin(at);
  }

  void _move(PointerMoveEvent event) {
    if (event.kind != PointerDeviceKind.mouse || _last == null) return;
    _last = event.position;
    final at = anchorAt(event.position);
    if (at != null) selection.extend(at);
    _auto ??= Timer.periodic(const Duration(milliseconds: 16), (_) => _tick());
  }

  void _up(PointerUpEvent event) {
    _last = null;
    _auto?.cancel();
    _auto = null;
  }

  /// A cancelled pointer — focus loss, a system gesture taking over — ends the
  /// drag the way a release does: the auto-scroll timer is the only thing that
  /// keeps running without it, and a timer waiting for an up that will never
  /// come would scroll the transcript for ever.
  void _cancel(PointerCancelEvent event) {
    _last = null;
    _auto?.cancel();
    _auto = null;
  }

  /// Scrolls while the pointer is held near an edge, taking the selection
  /// with it.
  void _tick() {
    final last = _last;
    if (last == null || !widget.controller.hasClients) return;
    final viewport = context.findRenderObject() as RenderBox?;
    if (viewport == null) return;
    final top = viewport.localToGlobal(Offset.zero).dy;
    final bottom = top + viewport.size.height;
    var delta = 0.0;
    if (last.dy > bottom - Sizes.touch) {
      delta = (last.dy - (bottom - Sizes.touch)).clamp(Space.s2, Space.s32);
    } else if (last.dy < top + Sizes.touch) {
      delta = -((top + Sizes.touch) - last.dy).clamp(Space.s2, Space.s32);
    }
    if (delta == 0) return;
    final position = widget.controller.position;
    widget.controller.jumpTo(
      (position.pixels + delta).clamp(
        position.minScrollExtent,
        position.maxScrollExtent,
      ),
    );
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final at = anchorAt(last);
      if (at != null) selection.extend(at);
    });
  }

  /// Copies the whole text of one row's node from the store.
  Future<void> _copyMessage(String nodeId) async {
    final text = widget.store.plainText(nodeId);
    if (text.isEmpty) return;
    await Clipboard.setData(ClipboardData(text: text));
  }

  /// A finger held still on a word selects it and opens the menu there.
  void _longPress(Offset global) {
    final at = anchorAt(global);
    if (at == null) return;
    selection.selectWord(at);
    _showMenu(global, messageNodeId: at.nodeId);
  }

  /// A tap by touch that nothing else took clears the selection.
  void _tap() {
    _hideMenu();
    selection.clear();
  }

  /// Whether the press at [global] landed on a link or a control that has a
  /// gesture of its own, which keeps the press rather than the layer.
  bool _hitsControl(Offset global, int viewId) {
    final result = HitTestResult();
    WidgetsBinding.instance.hitTestInView(result, global, viewId);
    final own = _detectorKey.currentContext?.findRenderObject();
    RenderObject? scrollable;
    for (final key in keys.values) {
      final row = key.currentContext;
      if (row == null) continue;
      scrollable = Scrollable.maybeOf(row)?.notificationContext
          ?.findRenderObject();
      if (scrollable != null) break;
    }
    for (final entry in result.path) {
      final target = entry.target;
      if (identical(target, own)) break;
      if (target is TextSpan && target.recognizer != null) return true;
      if (target is RenderSemanticsGestureHandler &&
          !identical(target, scrollable)) {
        return true;
      }
    }
    return false;
  }

  Map<Type, GestureRecognizerFactory> _touchGestures() => {
    TapGestureRecognizer:
        GestureRecognizerFactoryWithHandlers<TapGestureRecognizer>(
          () => TapGestureRecognizer(debugOwner: this),
          (instance) {
            instance
              ..supportedDevices = _touchDevices
              ..onTap = _tap;
          },
        ),
    _TouchLongPressRecognizer:
        GestureRecognizerFactoryWithHandlers<_TouchLongPressRecognizer>(
          () => _TouchLongPressRecognizer(onControl: _hitsControl),
          (instance) {
            instance
              ..supportedDevices = _touchDevices
              ..onLongPressStart = (details) =>
                  _longPress(details.globalPosition);
          },
        ),
  };

  static const _touchDevices = {
    PointerDeviceKind.touch,
    PointerDeviceKind.stylus,
  };

  /// The Copy menu where the pointer was, inside the window. It is the kit's
  /// `Box` and `Btn`: a popover anchored to a point rather than to a control.
  /// A long press adds Copy the message, which copies all of that row's text.
  void _showMenu(Offset global, {String? messageNodeId}) {
    final overlay = Overlay.of(context);
    _menu?.remove();
    final entry = OverlayEntry(
      builder: (context) => Stack(
        children: [
          Positioned.fill(
            child: GestureDetector(
              behavior: HitTestBehavior.opaque,
              onTap: () {
                _hideMenu();
                if (messageNodeId != null) selection.clear();
              },
            ),
          ),
          CustomSingleChildLayout(
            delegate: _MenuAt(global),
            child: Box(
              child: Column(
                mainAxisSize: MainAxisSize.min,
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Btn(
                    'Copy',
                    onTap: () {
                      unawaited(copy());
                      _hideMenu();
                    },
                  ),
                  if (messageNodeId != null) ...[
                    const SizedBox(height: Space.s8),
                    Btn(
                      'Copy the message',
                      onTap: () {
                        unawaited(_copyMessage(messageNodeId));
                        _hideMenu();
                      },
                    ),
                  ],
                ],
              ),
            ),
          ),
        ],
      ),
    );
    _menu = entry;
    overlay.insert(entry);
  }

  void _hideMenu() {
    _menu?.remove();
    _menu = null;
  }

  @override
  Widget build(BuildContext context) {
    return SelectionScope(
      state: this,
      child: CallbackShortcuts(
        bindings: {
          const SingleActivator(LogicalKeyboardKey.keyC, meta: true): () =>
              unawaited(copy()),
          const SingleActivator(LogicalKeyboardKey.keyC, control: true): () =>
              unawaited(copy()),
          const SingleActivator(LogicalKeyboardKey.keyA, meta: true): () =>
              selection.selectAll(widget.order),
          const SingleActivator(LogicalKeyboardKey.keyA, control: true): () =>
              selection.selectAll(widget.order),
        },
        child: RawGestureDetector(
          key: _detectorKey,
          gestures: _touchGestures(),
          child: Listener(
            onPointerDown: _down,
            onPointerMove: _move,
            onPointerUp: _up,
            onPointerCancel: _cancel,
            child: widget.child,
          ),
        ),
      ),
    );
  }
}

/// A long press by touch or stylus that yields to a link or a control under
/// the finger: when the press lands on one, it leaves the arena so the
/// control's own gesture keeps it.
class _TouchLongPressRecognizer extends LongPressGestureRecognizer {
  _TouchLongPressRecognizer({required this.onControl});

  final bool Function(Offset global, int viewId) onControl;
  Offset? _down;
  int? _viewId;

  @override
  void addAllowedPointer(PointerDownEvent event) {
    _down = event.position;
    _viewId = event.viewId;
    super.addAllowedPointer(event);
  }

  @override
  void didExceedDeadline() {
    final at = _down;
    final viewId = _viewId;
    if (at != null && viewId != null && onControl(at, viewId)) {
      resolve(GestureDisposition.rejected);
      return;
    }
    super.didExceedDeadline();
  }
}

/// Places a popover at its anchor point, kept inside the window by one
/// spacing token.
class _MenuAt extends SingleChildLayoutDelegate {
  const _MenuAt(this.at);

  final Offset at;

  @override
  BoxConstraints getConstraintsForChild(BoxConstraints constraints) =>
      constraints.loosen();

  @override
  Offset getPositionForChild(Size size, Size child) {
    double place(double want, double extent, double childExtent) {
      final room = extent - childExtent - Space.s8;
      if (room <= Space.s8) return 0;
      return want.clamp(Space.s8, room).toDouble();
    }

    return Offset(
      place(at.dx, size.width, child.width),
      place(at.dy, size.height, child.height),
    );
  }

  @override
  bool shouldRelayout(_MenuAt old) => old.at != at;
}

/// The layer the rows below a transcript register with.
class SelectionScope extends InheritedWidget {
  const SelectionScope({super.key, required this.state, required super.child});

  final SelectionLayerState state;

  static SelectionLayerState? maybeOf(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<SelectionScope>()?.state;

  @override
  bool updateShouldNotify(SelectionScope old) => old.state != state;
}

/// One row that a selection can pass through: it registers itself for
/// hit-testing and paints its own share of the highlight.
///
/// It is transparent to layout: the child is drawn exactly where it would be
/// without it.
class SelectableRow extends StatefulWidget {
  const SelectableRow({super.key, required this.nodeId, required this.child});

  /// The node whose plain text the row shows.
  final String nodeId;

  /// The row.
  final Widget child;

  @override
  State<SelectableRow> createState() => _SelectableRowState();
}

class _SelectableRowState extends State<SelectableRow> {
  final _key = GlobalKey();
  SelectionLayerState? _scope;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final scope = SelectionScope.maybeOf(context);
    if (scope == _scope) return;
    _scope?.unregister(widget.nodeId, _key);
    _scope = scope;
    scope?.register(widget.nodeId, _key);
  }

  @override
  void dispose() {
    _scope?.unregister(widget.nodeId, _key);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final scope = _scope;
    if (scope == null) return widget.child;
    return AnimatedBuilder(
      animation: scope.selection,
      builder: (context, child) => CustomPaint(
        key: _key,
        painter: _HighlightPainter(
          context: context,
          selection: scope.selection,
          nodeId: widget.nodeId,
          order: scope.widget.order,
          text: scope.selection.textFor(widget.nodeId),
        ),
        child: child,
      ),
      child: widget.child,
    );
  }
}

/// Whether [node] holds words the row draws but does not copy, such as who
/// wrote a message.
bool _notCopied(RenderObject node) =>
    node is RenderMetaData && node.metaData is NotCopied;

/// Paints the selection's share of one row behind its text, from the boxes
/// the row's own paragraph reports.
class _HighlightPainter extends CustomPainter {
  _HighlightPainter({
    required this.context,
    required this.selection,
    required this.nodeId,
    required this.order,
    required this.text,
  });

  /// The row's build context, where the paragraph walk starts.
  final BuildContext context;

  final TranscriptSelection selection;
  final String nodeId;
  final List<String> order;
  final String text;

  @override
  void paint(Canvas canvas, Size size) {
    final span = selection.spanFor(nodeId, order, text);
    if (span == null) return;
    final (start, end) = span;
    final root = context.findRenderObject();
    if (root is! RenderBox) return;
    final origin = root.localToGlobal(Offset.zero);
    final paragraphs = <RenderParagraph>[];
    void visit(RenderObject node) {
      if (_notCopied(node)) return;
      if (node is RenderParagraph) paragraphs.add(node);
      node.visitChildren(visit);
    }

    visit(root);
    // A drawn row can say less than the store text it copies: the notice
    // drops a blank line, markdown drops its markers. Locating each paragraph
    // in the store text from a running cursor maps its offsets where it really
    // is, so a highlight after such an omission lands on the drawn glyphs. A
    // paragraph the text does not hold falls back to the cursor, so a control
    // the row adds (the notice's *Details*) is not highlighted in its place.
    var cursor = 0;
    for (final paragraph in paragraphs) {
      final plain = paragraph.text.toPlainText();
      final found = plain.isEmpty
          ? cursor
          : text.indexOf(plain, cursor.clamp(0, text.length));
      final base = found < 0 ? cursor : found;
      final from = (start - base).clamp(0, plain.length);
      final to = (end - base).clamp(0, plain.length);
      if (to > from) {
        final boxes = paragraph.getBoxesForSelection(
          TextSelection(baseOffset: from, extentOffset: to),
        );
        final paint = Paint()
          ..color = Ember.resolve(
            MediaQuery.maybePlatformBrightnessOf(context) ?? Brightness.light,
          ).selected;
        for (final box in boxes) {
          final topLeft = paragraph.localToGlobal(box.toRect().topLeft);
          canvas.drawRect(
            Rect.fromLTWH(
              topLeft.dx - origin.dx,
              topLeft.dy - origin.dy,
              box.toRect().width,
              box.toRect().height,
            ),
            paint,
          );
        }
      }
      cursor = base + plain.length;
    }
  }

  @override
  bool shouldRepaint(_HighlightPainter old) =>
      old.selection.base != selection.base ||
      old.selection.extent != selection.extent ||
      old.text != text;
}
