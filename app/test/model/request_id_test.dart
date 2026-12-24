import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/request_id.dart';

void main() {
  test('each ID is new and says which part of the Studio sent it', () {
    final ids = [for (var i = 0; i < 100; i++) mintRequestId('talk')];
    expect(ids.toSet(), hasLength(100));
    expect(ids, everyElement(startsWith('talk-')));
  });

  test('an ID is one the daemon accepts: printable, no spaces, short', () {
    expect(mintRequestId('studio'), matches(RegExp(r'^[!-~]{1,128}$')));
  });
}
