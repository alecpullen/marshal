import 'dart:io';

import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/scope/studio_scope.dart';

import '../../support/fake_services.dart';

void main() {
  testWidgets('of returns the nearest services', (tester) async {
    final services = fakeServices();
    final other = fakeServices();
    late StudioServices found;
    await tester.pumpWidget(
      StudioScope(
        services: other,
        child: StudioScope(
          services: services,
          child: Builder(
            builder: (context) {
              found = StudioScope.of(context);
              return const SizedBox.shrink();
            },
          ),
        ),
      ),
    );
    expect(identical(found, services), isTrue);
  });

  testWidgets('of without a scope asserts', (tester) async {
    await tester.pumpWidget(
      Builder(
        builder: (context) {
          StudioScope.of(context);
          return const SizedBox.shrink();
        },
      ),
    );
    expect(
      tester.takeException(),
      isA<AssertionError>().having(
        (e) => e.message,
        'message',
        'No StudioScope above this widget',
      ),
    );
  });

  test('every Studio parameter is in exactly one service', () {
    final shell = File('lib/src/ui/shell/shell.dart').readAsStringSync();
    final services = File('lib/src/ui/scope/services.dart').readAsStringSync();

    final ctor = RegExp(
      r'class Studio extends StatefulWidget \{\s*const Studio\(\{(.*?)\n  \}\);',
      dotAll: true,
    ).firstMatch(shell)!;
    final parameters = RegExp(
      r'this\.(\w+)',
    ).allMatches(ctor.group(1)!).map((m) => m.group(1)!).toList();

    final fields = RegExp(
      r'^\s*final\s+[^;]+?\s(\w+);',
      multiLine: true,
    ).allMatches(services).map((m) => m.group(1)!).toList();

    // initialPlace and startPage stay on Studio itself: they are the root's
    // opening position, not a service.
    const rootOnly = {'initialPlace', 'startPage'};
    final serviceParameters = parameters
        .where((name) => !rootOnly.contains(name))
        .toList();

    for (final name in serviceParameters) {
      expect(
        fields.where((field) => field == name).length,
        1,
        reason: '$name must be a field of exactly one service',
      );
    }
    for (final field in fields) {
      expect(
        serviceParameters,
        contains(field),
        reason: '$field is not a Studio parameter any more',
      );
    }
  });
}
