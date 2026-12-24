import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/place.dart';

import 'support/controls.dart';
import 'support/studio_app.dart';

/// Pressing every control on every place of the real Studio does something
/// (screens looked at, L4): it changes the screen, the address, the focus or
/// the clipboard, or it sends a request. A control wired to nothing fails the
/// test by name.
///
/// The shell's places, each the one a person can open from the sidebar, the
/// tab bar or a row. A control already chosen — the open tab, the selected
/// row — reports itself selected or toggled in its semantics and is expected
/// to change nothing.
void main() {
  final places = <String, Place>{
    'Now': const Place.now(),
    'Work': const Place.floor(),
    'a work item': Place.floorWithItem('local', 'item-1'),
    'Marshal': const Place.marshal(),
    'a thread': const Place(PlaceKind.thread, host: 'local', id: 'a-1'),
    'Agents': const Place(PlaceKind.chats),
    'an agent': const Place.conversation(host: 'local', id: '/home/u/marshal'),
    'Pull requests': const Place(PlaceKind.pulls),
    'Library': const Place(PlaceKind.library),
    'Automations': const Place(PlaceKind.automations),
    'Settings': const Place(PlaceKind.settings),
    'More': const Place(PlaceKind.more),
  };

  for (final MapEntry(key: name, value: place) in places.entries) {
    for (final width in const [390.0, 1440.0]) {
      testWidgets('every control on $name at ${width.toInt()} does something', (
        tester,
      ) async {
        tester.view.physicalSize = Size(width, 900);
        tester.view.devicePixelRatio = 1;
        addTearDown(tester.view.reset);
        final handle = tester.ensureSemantics();
        final studio = await StudioFixture.start(tester);
        addTearDown(() async {
          await tester.pumpWidget(const SizedBox.shrink());
          studio.dispose();
        });

        Future<void> open() async {
          // Start again from the same place: one press cannot hide the next
          // control, and a sheet or a menu it opened is gone.
          await tester.pumpWidget(const SizedBox.shrink());
          await tester.pumpWidget(
            studioRouted(services: studio.services, initialPlace: place),
          );
          for (var i = 0; i < 4; i++) {
            await tester.pump();
            await tester.runAsync(
              () => Future<void>.delayed(const Duration(milliseconds: 15)),
            );
          }
          await tester.pump();
        }

        await open();
        final controls = pressableControls(tester);
        final dead = <String>[];
        for (final control in controls) {
          await open();
          if (controlIsChosen(tester, control)) continue;
          final before = PressWitness.read(tester, studio);
          await tester.tapAt(control.at);
          for (var i = 0; i < 3; i++) {
            await tester.pump();
            await tester.runAsync(
              () => Future<void>.delayed(const Duration(milliseconds: 10)),
            );
          }
          await tester.pump();
          final after = PressWitness.read(tester, studio);
          if (!after.movedSince(before)) {
            dead.add(control.name);
          }
        }
        expect(
          dead,
          isEmpty,
          reason:
              'controls that do nothing on $name at ${width.toInt()}: '
              '${dead.join(', ')}',
        );
        handle.dispose();
      });
    }
  }
}
