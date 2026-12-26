@TestOn('browser')
library;

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/link_opener.dart';

/// The browser opener, run in Chrome: a browser build has one.
void main() {
  test('a browser build has an opener', () {
    expect(addressOpener(), isNotNull);
  });
}
