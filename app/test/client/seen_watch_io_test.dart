import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/seen_watch_io.dart';

/// The desktop's watch: one window, always in front, no store events.
void main() {
  test('the desktop watch reports foreground and drops its callbacks', () {
    final watch = openSeenWatch('floor.seen');
    var fired = 0;
    watch.storeChanged = () => fired++;
    watch.foregroundChanged = () => fired++;
    expect(watch.foreground, isTrue);
    expect(fired, 0);
    watch.dispose();
  });
}
