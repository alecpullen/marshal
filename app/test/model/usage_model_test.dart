import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/usage_model.dart';

import '../support/inference.dart';

void main() {
  final now = DateTime(2026, 12, 14, 12);

  test('days, totals and shares', () {
    final model = usageFixture(now);
    addTearDown(model.dispose);
    expect(spokenTokens(model.totalTokens), '8.4 billion');
    expect(model.paidUSD, 97.98);
    expect(model.days.length, 7);
    expect(model.days.last.label, 'Today');
    expect(model.days.first.label, 'Tue');
    expect(model.shares.first.name, 'deepseek-v4.1-flash');
    expect(model.shares.first.fraction, 1);
    expect(shortTokens(model.shares.first.tokens), '5.50 bn');
  });

  test('today is the reader\'s day, not UTC\'s', () {
    // Half a day ahead of UTC: it is already the 15th here.
    final model = usageFixture(_Ahead(DateTime.utc(2026, 12, 14, 20)));
    addTearDown(model.dispose);
    expect(model.days.length, 7);
    expect(model.days.last.date, '2026-12-14');
    expect(
      model.days.last.label,
      isNot('Today'),
      reason: 'today is the 15th in the reader\'s zone, not the 14th',
    );
  });

  test(
    'the days are asked for with the reader\'s offset, and the split is not',
    () async {
      final transport = _Scripted();
      final clock = _Ahead(DateTime.utc(2026, 12, 14, 20));
      final model = UsageModel(BridgeClient(transport), now: () => clock);
      addTearDown(model.dispose);
      await model.load();

      final day = transport.requests.singleWhere(
        (request) => request.query['by'] == 'day',
      );
      expect(day.query['offset'], '${clock.timeZoneOffset.inMinutes}');
      for (final request in transport.requests.where(
        (request) => request.query['by'] != 'day',
      )) {
        expect(
          request.query.containsKey('offset'),
          isFalse,
          reason: 'a split is not grouped by day',
        );
      }
    },
  );
}

/// A transport that answers the usage route with an empty report and records
/// what was asked of it.
class _Scripted implements Transport {
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    return Response(
      status: 200,
      body: jsonEncode({
        'range': '7d',
        'totals': {
          'costUsd': 0,
          'promptTokens': 0,
          'completionTokens': 0,
          'agentHours': 0,
          'prsShipped': 0,
        },
        'series': <Object>[],
      }),
    );
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// A clock in a zone ahead of UTC.
class _Ahead implements DateTime {
  _Ahead(this.utc);

  final DateTime utc;

  DateTime get _local => utc.add(const Duration(hours: 12));

  @override
  DateTime toUtc() => utc;
  @override
  int get year => _local.year;
  @override
  int get month => _local.month;
  @override
  int get day => _local.day;
  @override
  Duration get timeZoneOffset => const Duration(hours: 12);

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}
