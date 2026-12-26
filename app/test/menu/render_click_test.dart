import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/menu/model.dart';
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

  RenderHost host(List<String> logged, {void Function(String id)? onSelect}) =>
      RenderHost(onSelect: onSelect ?? (_) {}, log: logged.add);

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

  test(
    'a click in a menu that was open across a rebuild still lands',
    () async {
      final sent = <Map<String, dynamic>>[];
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(channel, (call) async {
            calls.add(call.method);
            if (call.method == 'setContextMenu') {
              sent.add(
                (call.arguments['menu'] as Map).map(
                  (key, value) => MapEntry(key.toString(), value),
                ),
              );
            }
            return true;
          });
      final selected = <String>[];
      final tray = host([], onSelect: selected.add);

      const first = TrayMenu(
        title: 'Marshal',
        entries: [
          TrayItem(
            id: 'group',
            label: 'Group',
            children: [TrayItem(id: 'inner', label: 'Inner')],
          ),
        ],
      );
      await tray.show(first);
      final kept = _idOf(sent.last, 'inner');

      const second = TrayMenu(
        title: 'Marshal',
        entries: [
          TrayItem(id: 'other', label: 'Other'),
          TrayItem(
            id: 'group',
            label: 'Group',
            children: [TrayItem(id: 'inner', label: 'Inner')],
          ),
        ],
      );
      await tray.show(second);
      expect(_idOf(sent.last, 'inner'), kept);

      await TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .handlePlatformMessage(
            'tray_manager',
            const StandardMethodCodec().encodeMethodCall(
              MethodCall('onTrayMenuItemClick', {'id': kept}),
            ),
            (_) {},
          );
      await pumpEventQueue();

      expect(selected, ['inner']);
    },
  );
}

Map<String, dynamic> _map(Object? raw) =>
    (raw as Map).map((key, value) => MapEntry(key.toString(), value));

int? _findIn(Map<String, dynamic> item, String key) {
  if (item['key'] == key) return item['id'] as int;
  if (item['submenu'] == null) return null;
  for (final raw in (_map(item['submenu'])['items'] as List? ?? const [])) {
    final found = _findIn(_map(raw), key);
    if (found != null) return found;
  }
  return null;
}

int _idOf(Map<String, dynamic> menu, String key) {
  for (final raw in (menu['items'] as List? ?? const [])) {
    final found = _findIn(_map(raw), key);
    if (found != null) return found;
  }
  throw StateError('no item with key $key');
}
