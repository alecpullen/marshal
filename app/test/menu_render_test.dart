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
  late List<Map<String, dynamic>> sentMenus;
  late List<String> titles;

  setUp(() {
    calls = <String>[];
    sentMenus = <Map<String, dynamic>>[];
    titles = <String>[];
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
          if (call.method == 'setContextMenu') {
            sentMenus.add(_map(call.arguments['menu']));
          }
          if (call.method == 'setTitle') {
            titles.add(call.arguments['title'] as String);
          }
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

  test('an unchanged menu is not sent again', () async {
    answers();
    final host = RenderHost(onSelect: (_) {}, log: (_) {});

    await host.show(fixture);
    await host.show(fixture);
    expect(calls.where((c) => c == 'setContextMenu'), hasLength(1));

    await host.show(
      const TrayMenu(
        title: 'Marshal',
        entries: [
          TrayItem(id: 'studio', label: 'Open Studio!'),
          TraySeparator(),
          TrayItem(id: 'start', label: 'Start Daemon'),
        ],
      ),
    );
    expect(calls.where((c) => c == 'setContextMenu'), hasLength(2));
  });

  test('a menu that was refused is sent again', () async {
    var attempts = 0;
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(const MethodChannel('tray_manager'), (
          MethodCall call,
        ) async {
          calls.add(call.method);
          if (call.method == 'setContextMenu') {
            attempts++;
            if (attempts == 1) {
              throw PlatformException(code: 'refused');
            }
          }
          return true;
        });
    final host = RenderHost(onSelect: (_) {}, log: (_) {});

    await expectLater(host.show(fixture), throwsA(isA<PlatformException>()));
    await host.show(fixture);
    expect(attempts, 2);
  });

  test('an item keeps its number when the menu around it changes', () async {
    answers();
    final host = RenderHost(onSelect: (_) {}, log: (_) {});

    await host.show(fixture);
    final first = _idOf(sentMenus.last, 'studio');

    await host.show(
      const TrayMenu(
        title: 'Marshal',
        entries: [
          TrayItem(id: 'needs', label: '1 thing needs you'),
          TrayItem(id: 'studio', label: 'Open Studio'),
          TraySeparator(),
          TrayItem(id: 'start', label: 'Start Daemon'),
        ],
      ),
    );
    final second = _idOf(sentMenus.last, 'studio');
    expect(second, first);
  });

  test('every number in a menu is different', () async {
    answers();
    final host = RenderHost(onSelect: (_) {}, log: (_) {});
    const menu = TrayMenu(
      title: 'Marshal',
      entries: [
        TrayItem(id: 'studio', label: 'Open Studio'),
        TraySeparator(),
        TrayItem(
          id: 'marshal',
          label: 'Marshal is running',
          children: [
            TrayItem(id: 'status', label: 'Marshal', enabled: false),
            TraySeparator(),
            TrayItem(id: 'stop', label: 'Stop Daemon'),
          ],
        ),
        TraySeparator(),
        TrayItem(id: 'quit', label: 'Quit'),
      ],
    );

    await host.show(menu);

    final ids = _idsOf(sentMenus.last);
    expect(ids, hasLength(8));
    expect(ids.toSet(), hasLength(ids.length));
  });

  test('a row with children is sent as a submenu', () async {
    answers();
    final host = RenderHost(onSelect: (_) {}, log: (_) {});
    const menu = TrayMenu(
      title: 'Marshal',
      entries: [
        TrayItem(
          id: 'needs',
          label: '2 things need you',
          children: [
            TrayItem(id: 'need:a', label: 'One'),
            TrayItem(id: 'need:b', label: 'Two'),
          ],
        ),
      ],
    );

    await host.show(menu);

    final item = _map(_itemsOf(sentMenus.last).single);
    expect(item['type'], 'submenu');
    expect(item['label'], '2 things need you');
    final children = _submenuItems(item);
    expect(children.map((child) => child['label']), ['One', 'Two']);
  });

  test('the words beside the icon are set once and cleared', () async {
    answers();
    final host = RenderHost(onSelect: (_) {}, log: (_) {});
    const withWords = TrayMenu(
      title: 'Marshal',
      entries: [TrayItem(id: 'studio', label: 'Open Studio')],
      iconText: 'Claude full',
    );

    await host.show(withWords);
    await host.show(withWords);
    expect(titles, ['Claude full']);

    await host.show(
      const TrayMenu(
        title: 'Marshal',
        entries: [TrayItem(id: 'studio', label: 'Open Studio')],
      ),
    );
    expect(titles, ['Claude full', '']);
  });

  test(
    'a platform with no words beside the icon still gets its menu',
    () async {
      answers(unimplemented: {'setToolTip', 'setTitle'});
      final host = RenderHost(onSelect: (_) {}, log: (_) {});

      await host.show(fixture);

      expect(calls, contains('setContextMenu'));
      expect(sentMenus, hasLength(1));
    },
  );
}

Map<String, dynamic> _map(Object? raw) =>
    (raw as Map).map((key, value) => MapEntry(key.toString(), value));

List<Object?> _itemsOf(Map<String, dynamic> menu) =>
    (menu['items'] as List? ?? const []).cast<Object?>();

List<Map<String, dynamic>> _submenuItems(Map<String, dynamic> item) {
  final submenu = _map(item['submenu']);
  return [for (final raw in _itemsOf(submenu)) _map(raw)];
}

int _idOf(Map<String, dynamic> menu, String key) {
  for (final raw in _itemsOf(menu)) {
    final item = _map(raw);
    if (item['key'] == key) return item['id'] as int;
    if (item['submenu'] != null) {
      final nested = _findId(item, key);
      if (nested != null) return nested;
    }
  }
  throw StateError('no item with key $key');
}

int? _findId(Map<String, dynamic> item, String key) {
  if (item['submenu'] == null) return null;
  for (final child in _submenuItems(item)) {
    if (child['key'] == key) return child['id'] as int;
    final nested = _findId(child, key);
    if (nested != null) return nested;
  }
  return null;
}

List<int> _idsOf(Map<String, dynamic> menu) {
  final out = <int>[];
  void visit(List<Object?> items) {
    for (final raw in items) {
      final item = _map(raw);
      out.add(item['id'] as int);
      if (item['submenu'] != null) visit(_itemsOf(_map(item['submenu'])));
    }
  }

  visit(_itemsOf(menu));
  return out;
}
