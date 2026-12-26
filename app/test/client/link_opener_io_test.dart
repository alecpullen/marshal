import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/link_opener_io.dart';

void main() {
  test('the desktop hands the address to the opener as one argument', () {
    final calls = <(String, List<String>)>[];
    final opener = ioAddressOpener(
      start: (command, arguments) async {
        calls.add((command, arguments));
        return null;
      },
    );
    expect(opener, isNotNull);

    opener!(Uri.parse('https://argos.example/compare?a=1&b=two%20words'));

    expect(calls, hasLength(1));
    expect(calls.single.$1, anyOf('open', 'xdg-open'));
    expect(calls.single.$2, [
      'https://argos.example/compare?a=1&b=two%20words',
    ]);
  });

  test('an opener that will not start does not throw', () {
    final opener = ioAddressOpener(
      start: (command, arguments) async {
        throw const ProcessException('xdg-open', [], 'No such file');
      },
    );
    expect(opener, isNotNull);

    expect(
      () => opener!(Uri.parse('https://argos.example/compare')),
      returnsNormally,
    );

    final throwing = ioAddressOpener(
      start: (command, arguments) {
        throw const ProcessException('xdg-open', [], 'No such file');
      },
    );
    expect(
      () => throwing!(Uri.parse('https://argos.example/compare')),
      returnsNormally,
    );
  });
}
