@TestOn('browser')
library;

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/seen_watch.dart';
import 'package:web/web.dart' as web;

/// The browser watch, run in Chrome: a `storage` event for another key is
/// ignored, one for this key fires `storeChanged`, and the watch reports the
/// page's visibility.
void main() {
  void storage(String key) {
    web.window.dispatchEvent(
      web.StorageEvent(
        'storage',
        web.StorageEventInit(key: key, newValue: '{}'),
      ),
    );
  }

  test('a storage event for another key is ignored', () {
    final watch = openSeenWatch('floor.seen');
    addTearDown(watch.dispose);
    var fired = 0;
    watch.storeChanged = () => fired++;
    storage('marshal:studio:appearance');
    expect(fired, 0);
  });

  test('a storage event for this key fires storeChanged once', () {
    final watch = openSeenWatch('floor.seen');
    addTearDown(watch.dispose);
    var fired = 0;
    watch.storeChanged = () => fired++;
    storage('marshal:studio:floor.seen');
    expect(fired, 1);
  });

  test('the watch reports the visible page as foreground', () {
    final watch = openSeenWatch('floor.seen');
    addTearDown(watch.dispose);
    expect(watch.foreground, isTrue);
  });

  test('dispose leaves no callback firing', () {
    final watch = openSeenWatch('floor.seen');
    var fired = 0;
    watch.storeChanged = () => fired++;
    watch.dispose();
    storage('marshal:studio:floor.seen');
    expect(fired, 0);
  });
}
