import 'dart:async';

import 'package:flutter/semantics.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  testWidgets('each message is announced once, politely', (tester) async {
    final messages = StreamController<String>.broadcast(sync: true);
    addTearDown(messages.close);
    await pumpKit(
      tester,
      Announcer(messages: messages.stream, child: const SizedBox()),
    );

    messages.add('Merging Search history');
    await tester.pump();

    final said = tester.takeAnnouncements();
    expect(said.map((each) => each.message), ['Merging Search history']);
    expect(said.single.assertiveness, Assertiveness.polite);
  });
}
