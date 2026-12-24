import 'dart:ui' show Offset, Tristate;

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/kit/press.dart';

import 'studio_app.dart';

/// One enabled control of the pumped tree: its words or tooltip, and where it is.
typedef PressableControl = ({String name, Offset at});

/// Every enabled control on screen that a pointer reaches, top to bottom. A
/// text field is not one, and neither is anything under a modal barrier.
List<PressableControl> pressableControls(WidgetTester tester) {
  final found = <PressableControl>[];
  for (final element in _tapElements(tester)) {
    final box = element.renderObject;
    if (box is! RenderBox || !box.hasSize || !box.attached) continue;
    final center = box.localToGlobal(box.size.center(Offset.zero));
    if (!_reaches(tester, box, center)) continue;
    found.add((name: _controlName(element), at: center));
  }
  found.sort((a, b) {
    final byRow = a.at.dy.compareTo(b.at.dy);
    if (byRow != 0) return byRow;
    return a.at.dx.compareTo(b.at.dx);
  });
  return found;
}

/// Every enabled tap gesture on the tree that is not a text field's.
///
/// Found the way `untipped` in `tooltips_test.dart` finds a control: a
/// `GestureDetector` with a tap. The kit's one pressable wraps one, so a
/// button, an icon button and a row are each one; a text field's own gesture
/// is not.
Iterable<Element> _tapElements(WidgetTester tester) sync* {
  for (final element in find.byType(GestureDetector).evaluate()) {
    final gesture = element.widget as GestureDetector;
    if (gesture.onTap == null) continue;
    if (_inTextInput(element)) continue;
    if (_disabled(element)) continue;
    yield element;
  }
}

/// Whether [element] belongs to a text input: a field's own gesture, or a
/// gesture inside one. A text field is not a control the test presses.
bool _inTextInput(Element element) {
  if (_nearestAncestor<EditableText>(element) != null) return true;
  var inside = false;
  void visit(Element e) {
    if (inside) return;
    if (e.widget is EditableText) {
      inside = true;
      return;
    }
    e.visitChildren(visit);
  }

  element.visitChildren(visit);
  return inside;
}

/// Whether a press above [element] is disabled: a `Press` with no `onTap`, or
/// an `IgnorePointer`/`AbsorbPointer` that stops the pointer before it.
bool _disabled(Element element) {
  var off = false;
  element.visitAncestorElements((ancestor) {
    final w = ancestor.widget;
    if (w is Press) {
      off = w.onTap == null;
      return false;
    }
    if (w is IgnorePointer && w.ignoring) {
      off = true;
      return false;
    }
    if (w is AbsorbPointer && w.absorbing) {
      off = true;
      return false;
    }
    return true;
  });
  return off;
}

/// Whether a pointer at [center] reaches [box]: the hit test lands in its
/// subtree. A control under a modal barrier, clipped out of its viewport, or
/// covered by another widget is not reached.
bool _reaches(WidgetTester tester, RenderBox box, Offset center) {
  final result = tester.hitTestOnBinding(center);
  for (final entry in result.path) {
    final target = entry.target;
    RenderObject? node = target is RenderObject ? target : null;
    while (node != null) {
      if (identical(node, box)) return true;
      node = node.parent;
    }
  }
  return false;
}

String _controlName(Element element) {
  final label = _nearestAncestor<Press>(element)?.semanticLabel?.trim() ?? '';
  if (label.isNotEmpty) return label;
  final words = <String>[];
  final rich = <String>[];
  void visit(Element e) {
    final w = e.widget;
    if (w is Text) {
      final data = w.data?.trim() ?? '';
      if (data.isNotEmpty) words.add(data);
    } else if (w is RichText) {
      // An icon is drawn as a RichText of one glyph; it is not a word.
      if (_nearestAncestor<Icon>(e) == null) {
        final text = w.text.toPlainText().trim();
        if (text.isNotEmpty) rich.add(text);
      }
    }
    e.visitChildren(visit);
  }

  element.visitChildren(visit);
  if (words.isNotEmpty) return words.join(' ');
  if (rich.isNotEmpty) return rich.join(' ');
  final tip = _nearestAncestor<Tip>(element);
  final message = tip?.message.trim() ?? '';
  return message.isNotEmpty ? message : 'unnamed control';
}

T? _nearestAncestor<T extends Widget>(Element from) {
  T? found;
  from.visitAncestorElements((ancestor) {
    if (ancestor.widget is T) {
      found = ancestor.widget as T;
      return false;
    }
    return true;
  });
  return found;
}

/// Whether the control at [control] reports itself already chosen in the
/// semantics tree: `selected` or `toggled`. A chosen tab or row is expected to
/// change nothing when pressed, and it is recognised this way rather than by
/// its name.
bool controlIsChosen(WidgetTester tester, PressableControl control) {
  for (final element in _tapElements(tester)) {
    final box = element.renderObject;
    if (box is! RenderBox || !box.hasSize || !box.attached) continue;
    final center = box.localToGlobal(box.size.center(Offset.zero));
    if ((center - control.at).distance > 0.5) continue;
    final node = tester.getSemantics(
      find.byElementPredicate((e) => identical(e, element)),
    );
    final flags = node.getSemanticsData().flagsCollection;
    return flags.isSelected == Tristate.isTrue ||
        flags.isToggled == Tristate.isTrue;
  }
  return false;
}

/// What a press may change, read before and after it.
class PressWitness {
  const PressWitness._({
    required this.semantics,
    required this.address,
    required this.focus,
    required this.clipboard,
    required this.requests,
  });

  /// The semantics tree, so a menu opening or a label changing is seen.
  final String semantics;

  /// The address the router last wrote, or "" before one.
  final String address;

  /// The primary focus node, described: a field taking the keyboard is a
  /// change even when no label moved.
  final String focus;

  /// How many clipboard writes the platform channel has carried.
  final int clipboard;

  /// How many requests the fake bridge has had.
  final int requests;

  /// Reads the semantics tree, the address, the focus, the clipboard writes
  /// and how many requests the fake bridge has had.
  static PressWitness read(WidgetTester tester, StudioFixture studio) {
    final views = tester.binding.renderViews;
    final owner = views.isEmpty ? null : views.first.owner?.semanticsOwner;
    final semantics =
        owner?.rootSemanticsNode?.toStringDeep() ?? '<no semantics>';
    final primary = FocusManager.instance.primaryFocus;
    final focus = primary == null
        ? ''
        : '${primary.debugLabel ?? ''}|${identityHashCode(primary)}|'
              '${primary.context?.widget.runtimeType}';
    return PressWitness._(
      semantics: semantics,
      address: studio.address,
      focus: focus,
      clipboard: studio.clipboardWrites,
      requests: studio.requests,
    );
  }

  /// Whether anything differs from [before].
  bool movedSince(PressWitness before) =>
      semantics != before.semantics ||
      address != before.address ||
      focus != before.focus ||
      clipboard != before.clipboard ||
      requests != before.requests;
}
