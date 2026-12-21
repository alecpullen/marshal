import 'dart:async';

import 'package:flutter/foundation.dart';

import 'package:marshal_app/src/client/seen_watch.dart';

/// A clock a test moves: pass `clock.call` as the model's `now`.
class FakeClock {
  FakeClock(this.now);

  DateTime now;

  DateTime call() => now;
}

/// A watch a test drives: flips `foreground` and fires the two callbacks.
class FakeSeenWatch implements SeenWatch {
  @override
  bool foreground = true;

  VoidCallback? _storeChanged;
  VoidCallback? _foregroundChanged;

  @override
  set storeChanged(VoidCallback? on) => _storeChanged = on;

  @override
  set foregroundChanged(VoidCallback? on) => _foregroundChanged = on;

  @override
  void dispose() {
    _storeChanged = null;
    _foregroundChanged = null;
  }

  /// Another tab wrote the store.
  void store() => _storeChanged?.call();

  /// The document went behind another window.
  void behind() {
    foreground = false;
    _foregroundChanged?.call();
  }

  /// The document came back to the front.
  void front() {
    foreground = true;
    _foregroundChanged?.call();
  }
}
