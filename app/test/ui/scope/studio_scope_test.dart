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

    // The parameters Studio took before R1 moved them onto the seven service
    // classes; every one must still be a field of exactly one of them.
    const expected = {
      'store',
      'inbox',
      'pulls',
      'factory',
      'outline',
      'drainFor',
      'observeDrain',
      'pauseRunningWork',
      'drainUpdates',
      'queueFor',
      'read',
      'seen',
      'readAudit',
      'readAuditRecords',
      'readUsage',
      'threadStore',
      'subagentStore',
      'childThreadFor',
      'deleteSessionFor',
      'parkedTranscriptFor',
      'composerFor',
      'agentOptionsFor',
      'newWorkFor',
      'marshalFor',
      'canAskMarshal',
      'canApproveMarshal',
      'memory',
      'shareFor',
      'inspectorFor',
      'newProjectFor',
      'removeProjectFor',
      'handoffFor',
      'draftsFor',
      'planHandoffFor',
      'sourceHandoffFor',
      'runFor',
      'answerRunFor',
      'rosterFor',
      'ownerFor',
      'projectFor',
      'marshalAccessFor',
      'backlogFor',
      'recallFor',
      'frictionFor',
      'automationsFor',
      'libraryFor',
      'settingsFor',
      'onNavigation',
      'onOpenAuditFor',
      'signals',
      'plans',
      'inference',
      'density',
      'onResumed',
      'readPreference',
      'writePreference',
      // Added after R1: the device's preferences a screen listens to.
      'general',
      // Added for transcript-opens-fast: reads a conversation ahead of its page.
      'warm',
      // Added for hooks: builds a thread's Hooks model on its host.
      'hooksFor',
    };

    final fields = RegExp(
      r'^\s*final\s+[^;]+?\s(\w+);',
      multiLine: true,
    ).allMatches(services).map((m) => m.group(1)!).toList();

    for (final name in expected) {
      expect(
        fields.where((field) => field == name).length,
        1,
        reason: '$name must be a field of exactly one service',
      );
    }
    for (final field in fields) {
      expect(
        expected,
        contains(field),
        reason: '$field is not one of Studio\'s parameters',
      );
    }

    final ctor = RegExp(
      r'class Studio extends StatefulWidget \{\s*const Studio\(\{(.*?)\n  \}\);',
      dotAll: true,
    ).firstMatch(shell)!;
    final parameters = RegExp(
      r'this\.(\w+)',
    ).allMatches(ctor.group(1)!).map((m) => m.group(1)!).toList()..sort();
    expect(
      parameters,
      equals(['initialPlace', 'routed', 'services', 'startPage']),
    );
  });
}
