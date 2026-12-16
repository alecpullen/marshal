import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/menu/render.dart';

/// On macOS the tray plugin attaches its menu to the status item only when the
/// app asks for it from a click (`popUpContextMenu`); a menu set with
/// `setContextMenu` alone never opens. The renderer is the one file that talks
/// to the plugin, so it answers the icon's clicks.
void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  const channel = MethodChannel('tray_manager');
  late List<String> calls;

  setUp(() {
    calls = [];
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(channel, (call) async {
          calls.add(call.method);
          return true;
        });
  });

  tearDown(() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(channel, null);
  });

  RenderHost host(List<String> logged) =>
      RenderHost(onSelect: (_) {}, log: logged.add);

  test('a click on the icon opens the menu', () async {
    host([]).onTrayIconMouseDown();
    await pumpEventQueue();
    expect(calls, contains('popUpContextMenu'));
  });

  test('a right click on the icon opens the menu', () async {
    host([]).onTrayIconRightMouseDown();
    await pumpEventQueue();
    expect(calls, contains('popUpContextMenu'));
  });

  test('a platform that cannot pop a menu up is logged, not thrown', () async {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(channel, (call) async {
          throw MissingPluginException('no popUpContextMenu here');
        });
    final logged = <String>[];
    host(logged).onTrayIconMouseDown();
    await pumpEventQueue();
    expect(logged.single, contains('popUpContextMenu'));
  });
}
