import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/menu/model.dart';
import 'package:marshal_app/src/menu/render.dart';

/// The pinned tray_manager's Linux side answers `setIcon`, `setTitle` and
/// `setContextMenu` and nothing else, so `setToolTip` throws
/// MissingPluginException there. A MethodChannel handler that returns null for
/// a method is exactly what an unimplemented platform method looks like to
/// Dart, so these cases run the real channel code.
///
/// A `Menu`'s `toJson` needs a binding (it reads the device pixel ratio on
/// macOS paths only), and this file's tests never lay out a widget, so the
/// binding is initialised once here.
void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  const fixture = TrayMenu(
    title: 'Marshal',
    entries: [
      TrayItem(id: 'studio', label: 'Open Studio'),
      TraySeparator(),
      TrayItem(id: 'start', label: 'Start Daemon'),
    ],
  );

  late List<String> calls;

  setUp(() {
    calls = <String>[];
  });

  tearDown(() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(const MethodChannel('tray_manager'), null);
  });

  /// answers records every call and refuses the methods in [unimplemented],
  /// which is what a platform without them does.
  void answers({Set<String> unimplemented = const {}}) {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(const MethodChannel('tray_manager'), (
          MethodCall call,
        ) async {
          calls.add(call.method);
          if (unimplemented.contains(call.method)) return null;
          return true;
        });
  }

  test('a platform without a tooltip still gets its menu', () async {
    answers(unimplemented: {'setToolTip'});
    final host = RenderHost(onSelect: (_) {}, log: (_) {});

    await host.show(fixture);

    expect(
      calls,
      contains('setIcon'),
      reason: 'the icon is what a menu hangs off',
    );
    expect(
      calls,
      contains('setContextMenu'),
      reason:
          'a Linux desktop has no setToolTip, and awaiting it before the '
          'menu left the tray with no menu at all',
    );
    expect(
      calls.indexOf('setContextMenu'),
      greaterThan(calls.indexOf('setIcon')),
      reason: 'the menu is set on the icon the app just installed',
    );
  });

  test('a platform with a tooltip still asks for it', () async {
    answers();
    final host = RenderHost(onSelect: (_) {}, log: (_) {});

    await host.show(fixture);

    expect(calls, contains('setToolTip'));
    expect(calls, contains('setContextMenu'));
  });

  test('the labels the model built reach the menu the tray is given', () async {
    String? menuJson;
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(const MethodChannel('tray_manager'), (
          MethodCall call,
        ) async {
          calls.add(call.method);
          if (call.method == 'setContextMenu') {
            menuJson = call.arguments['menu'].toString();
          }
          if (call.method == 'setToolTip') return null;
          return true;
        });

    await RenderHost(onSelect: (_) {}, log: (_) {}).show(fixture);

    expect(menuJson, isNotNull);
    expect(menuJson, contains('Open Studio'));
    expect(menuJson, contains('Start Daemon'));
  });
}
