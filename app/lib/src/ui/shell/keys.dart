import 'package:flutter/foundation.dart'
    show TargetPlatform, defaultTargetPlatform;
import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

/// The shell's keys (f9-parity decision 6): its own, above the place, so `⌘N`
/// and `⌘1/⌘2/⌘3` work wherever a person is rather than only inside a thread.
///
/// The intents are declared here and the mapping is one table, so a test can
/// check the keys without pumping a widget, and the tooltip that explains a key
/// and the behaviour it describes cannot disagree.
class NewWorkIntent extends Intent {
  const NewWorkIntent();
}

class GoNowIntent extends Intent {
  const GoNowIntent();
}

class GoFloorIntent extends Intent {
  const GoFloorIntent();
}

class GoInboxIntent extends Intent {
  const GoInboxIntent();
}

class GoPullsIntent extends Intent {
  const GoPullsIntent();
}

/// `⌘K`: the command palette (R7), wherever the person is — including inside
/// another text field, so the palette is one key away from a half-typed draft.
class OpenPaletteIntent extends Intent {
  const OpenPaletteIntent();
}

/// The old meaning of `⌘K`, kept so a caller that focuses the bar's search
/// still compiles: the sidebar's search, wherever the person is.
class FocusSearchIntent extends Intent {
  const FocusSearchIntent();
}

/// The list keys (R7): `j`/`k` or the arrows move the selection, Enter opens
/// the full page, Escape closes the detail pane, and `a` takes the selected
/// row's primary action when it is not destructive.
class NextRowIntent extends Intent {
  const NextRowIntent();
}

class PreviousRowIntent extends Intent {
  const PreviousRowIntent();
}

class OpenRowIntent extends Intent {
  const OpenRowIntent();
}

class CloseDetailIntent extends Intent {
  const CloseDetailIntent();
}

class PrimaryActionIntent extends Intent {
  const PrimaryActionIntent();
}

/// The list's shortcuts, around a list that holds the keyboard (R7). A text
/// field keeps its own letters: the list's `Focus` answers these only when it
/// itself holds the primary focus.
const Map<ShortcutActivator, Intent> listShortcuts = {
  SingleActivator(LogicalKeyboardKey.keyJ): NextRowIntent(),
  SingleActivator(LogicalKeyboardKey.arrowDown): NextRowIntent(),
  SingleActivator(LogicalKeyboardKey.keyK): PreviousRowIntent(),
  SingleActivator(LogicalKeyboardKey.arrowUp): PreviousRowIntent(),
  SingleActivator(LogicalKeyboardKey.enter): OpenRowIntent(),
  SingleActivator(LogicalKeyboardKey.numpadEnter): OpenRowIntent(),
  SingleActivator(LogicalKeyboardKey.escape): CloseDetailIntent(),
  SingleActivator(LogicalKeyboardKey.keyA): PrimaryActionIntent(),
};

/// The list intent [event] triggers, or null when no list shortcut matches.
///
/// The list's `Focus` handles a key only while the list itself holds the
/// primary focus, and ignores it otherwise, so a focused row button keeps
/// Enter, the arrows and Escape for its own behaviour (R7).
Intent? listIntentFor(KeyEvent event) {
  for (final entry in listShortcuts.entries) {
    if (entry.key.accepts(event, HardwareKeyboard.instance)) {
      return entry.value;
    }
  }
  return null;
}

/// The shell's shortcuts (f9-parity.md decision 6): ⌘N, ⌘1 for Now, ⌘2 for
/// Work, ⌘3 for Pull requests, and ⌘K for the command palette (R7).
///
/// `GoInboxIntent` keeps its name for a caller that still asks for it, but
/// ⌘2 now opens Work (the Floor) as R7 specifies. `⌘K` is Ctrl+K off macOS, so
/// a browser on another system opens the palette with the key it expects.
final Map<ShortcutActivator, Intent> shellShortcuts = {
  const SingleActivator(LogicalKeyboardKey.keyN, meta: true):
      const NewWorkIntent(),
  const SingleActivator(LogicalKeyboardKey.digit1, meta: true):
      const GoNowIntent(),
  const SingleActivator(LogicalKeyboardKey.digit2, meta: true):
      const GoFloorIntent(),
  const SingleActivator(LogicalKeyboardKey.digit3, meta: true):
      const GoPullsIntent(),
  const SingleActivator(LogicalKeyboardKey.keyK, meta: true):
      const OpenPaletteIntent(),
  if (defaultTargetPlatform != TargetPlatform.macOS &&
      defaultTargetPlatform != TargetPlatform.iOS)
    const SingleActivator(LogicalKeyboardKey.keyK, control: true):
        const OpenPaletteIntent(),
};
