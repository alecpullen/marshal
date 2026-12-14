import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/transport.dart';

void main() {
  // A factory refusal names its reason and, where it has one, the field at
  // fault, in a body whose `error` member older clients still read (spec 2
  // D2). The transport is the one place that may look inside a body, so the
  // reason becomes the failure's message and a sheet shows the bridge's own
  // sentence instead of a JSON blob.
  test('a factory refusal\u2019s reason becomes the message', () {
    final failure = bridgeFailure(
      422,
      jsonEncode({
        'error': 'configuration unsupported: factory config: ',
        'code': 'unsupported',
        'reason': 'explicit implementer model required',
        'field': 'config.implementerRouting',
      }),
    );

    expect(failure.message, 'explicit implementer model required');
    expect(failure.reason, 'explicit implementer model required');
  });

  test('a refusal keeps its field', () {
    final failure = bridgeFailure(
      400,
      jsonEncode({
        'error': 'invalid request',
        'code': 'invalid_input',
        'reason': 'plans[2].spec exceeds 1 MiB',
        'field': 'plans[2].spec',
      }),
    );

    expect(failure.field, 'plans[2].spec');
    expect(failure.reason, 'plans[2].spec exceeds 1 MiB');
  });

  test('a refusal without a field names none', () {
    final failure = bridgeFailure(
      409,
      jsonEncode({
        'error': 'factory conflict',
        'code': 'conflict',
        'reason': 'the item is recovering',
      }),
    );

    expect(failure.reason, 'the item is recovering');
    expect(failure.field, isNull);
  });

  test('a body without a reason is the message as before', () {
    // An older bridge, and every non-factory route: no reason member, so the
    // body's own error is what a screen already showed.
    final failure = bridgeFailure(
      500,
      jsonEncode({'error': 'the disk is out of room', 'code': 'unavailable'}),
    );

    expect(failure.message, 'the disk is out of room');
    expect(failure.reason, isNull);
    expect(failure.field, isNull);
  });

  test('a body that is not JSON stays the message', () {
    final failure = bridgeFailure(500, 'the bridge fell over\n');

    expect(failure.message, 'the bridge fell over');
    expect(failure.reason, isNull);
  });

  test('an empty body falls back to the status', () {
    final failure = bridgeFailure(503, '   ');

    expect(failure.message, 'the bridge answered HTTP 503');
  });

  test('a stale conflict carries the flag the store reads', () {
    final failure = bridgeFailure(
      409,
      jsonEncode({
        'error': 'factory conflict: the item changed',
        'code': 'conflict',
        'reason': 'version 3 is not 4',
        'stale': true,
      }),
    );

    expect(failure.stale, isTrue);
  });

  test('a conflict that is not stale says so', () {
    final failure = bridgeFailure(
      409,
      jsonEncode({
        'error': 'factory conflict',
        'code': 'conflict',
        'reason': 'only a draft can be discarded',
      }),
    );

    expect(failure.stale, isFalse);
  });

  test('a refused token is still its own failure', () {
    final failure = bridgeFailure(401, '');

    expect(failure, isA<Unauthorized>());
    expect(failure.status, 401);
    expect(failure.message, 'the bridge refused the token');
  });
}
