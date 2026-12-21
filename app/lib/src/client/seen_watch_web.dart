import 'dart:js_interop';

import 'package:flutter/foundation.dart' show VoidCallback;
import 'package:web/web.dart' as web;

import 'seen_watch.dart';

// A browser watches two things: another tab's write of the store, through the
// window's `storage` event, and its own document going behind through
// `visibilitychange`. Both listeners are wrapped: a browser that refuses to
// register one keeps a foreground watch with no events rather than failing.

/// What a Studio store key starts with in local storage — the same prefix
/// `preference_store_web.dart` uses.
const _prefix = 'marshal:studio:';

/// The browser's watch: one key under `marshal:studio:`, and the document's
/// visibility.
class WebSeenWatch implements SeenWatch {
  WebSeenWatch(this._key);

  final String _key;

  String get _storageKey => '$_prefix$_key';

  VoidCallback? _storeChanged;
  VoidCallback? _foregroundChanged;
  bool _attached = false;
  JSFunction? _onStorage;
  JSFunction? _onVisibility;

  @override
  bool get foreground => web.document.visibilityState != 'hidden';

  @override
  set storeChanged(VoidCallback? on) {
    _storeChanged = on;
    _attach();
  }

  @override
  set foregroundChanged(VoidCallback? on) {
    _foregroundChanged = on;
    _attach();
  }

  /// Registers the two listeners once, on the first callback assigned.
  void _attach() {
    if (_attached) return;
    if (_storeChanged == null && _foregroundChanged == null) return;
    _attached = true;
    try {
      final onStorage = ((web.Event event) {
        final storage = event as web.StorageEvent;
        if (storage.key != _storageKey) return;
        _storeChanged?.call();
      }).toJS;
      _onStorage = onStorage;
      web.window.addEventListener('storage', onStorage);
      final onVisibility = ((web.Event event) {
        _foregroundChanged?.call();
      }).toJS;
      _onVisibility = onVisibility;
      web.document.addEventListener('visibilitychange', onVisibility);
    } catch (_) {
      // A browser that refuses the listener keeps a foreground watch with no
      // events: the store's own try/catch contract.
    }
  }

  @override
  void dispose() {
    _storeChanged = null;
    _foregroundChanged = null;
    if (!_attached) return;
    _attached = false;
    try {
      final onStorage = _onStorage;
      if (onStorage != null) {
        web.window.removeEventListener('storage', onStorage);
      }
      final onVisibility = _onVisibility;
      if (onVisibility != null) {
        web.document.removeEventListener('visibilitychange', onVisibility);
      }
    } catch (_) {
      // Nothing to remove when the browser refused the listener.
    }
    _onStorage = null;
    _onVisibility = null;
  }
}

/// The browser's watch over [key].
SeenWatch openSeenWatch(String key) => WebSeenWatch(key);
