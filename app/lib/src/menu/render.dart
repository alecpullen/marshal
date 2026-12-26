import 'package:flutter/services.dart' show MissingPluginException;
import 'package:tray_manager/tray_manager.dart';

import 'host.dart';
import 'model.dart';

/// RenderHost draws a [TrayMenu] in the OS tray. It is the only file allowed
/// to import `tray_manager`, so the plugin is one file that can be swapped
/// for the eventual app's own shell without touching the menu model.
///
/// The calls are the pinned plugin's (tray_manager 0.5.3, which re-exports
/// menu_base): `setIcon(path, isTemplate:)`, `setToolTip`, `setContextMenu`
/// with a `Menu` of `MenuItem`s, and `TrayListener.addListener`.
class RenderHost with TrayListener implements TrayHost {
  RenderHost({required this.onSelect, required this.log});

  /// onSelect receives a [TrayItem.id] the user clicked.
  final void Function(String id) onSelect;

  /// log writes a message somewhere the user can find it. The pinned plugin
  /// has no notification API, so this is where `notify` goes.
  final void Function(String message) log;

  bool _ready = false;

  /// The last menu that was set, so an unchanged menu is not sent again and
  /// a menu that was refused is tried again.
  TrayMenu? _last;

  /// The words last put beside the icon, or null when none have been set.
  String? _title;

  /// The numbers the plugin knows items by, kept for the life of the app: a
  /// click in a menu that was open across a rebuild is looked up in the new
  /// one, and the plugin gives every new item a new number of its own.
  final _numbers = <String, int>{};

  MenuItem _numbered(String key, MenuItem item) =>
      item..id = _numbers.putIfAbsent(key, () => 1024 + _numbers.length);

  @override
  Future<void> show(TrayMenu menu) async {
    await _ensureIcon();
    if (_last == menu) return;
    await trayManager.setContextMenu(Menu(items: _items(menu.entries)));
    _last = menu;
    final previous = _title;
    if (menu.iconText != previous &&
        !(menu.iconText.isEmpty && previous == null)) {
      _title = menu.iconText;
      try {
        await trayManager.setTitle(menu.iconText);
      } on MissingPluginException {
        // A platform with no words beside the icon still gets its menu.
      }
    }
  }

  List<MenuItem> _items(List<Object> entries, {String parent = ''}) {
    final out = <MenuItem>[];
    for (var index = 0; index < entries.length; index++) {
      final entry = entries[index];
      if (entry is TraySeparator) {
        out.add(_numbered('separator:$parent:$index', MenuItem.separator()));
      } else {
        final item = entry as TrayItem;
        out.add(_numbered(item.id, _item(item)));
      }
    }
    return out;
  }

  @override
  Future<void> notify(String message) async => log(message);

  /// A click on the icon opens the menu. On macOS the plugin attaches the menu
  /// to the status item only for the click that asks for it, so a menu set
  /// with `setContextMenu` alone never opens; Linux's AppIndicator opens its
  /// menu itself and has no pop-up to ask for, which is logged, not thrown.
  @override
  void onTrayIconMouseDown() => _popUp();

  @override
  void onTrayIconRightMouseDown() => _popUp();

  Future<void> _popUp() async {
    try {
      await trayManager.popUpContextMenu();
    } catch (error) {
      log('popUpContextMenu: $error');
    }
  }

  /// The icon is set once: `assets/tray.png` is a black-on-transparent
  /// template image, so macOS themes it for the menu bar's current
  /// appearance and a Linux host draws the same alpha.
  Future<void> _ensureIcon() async {
    if (_ready) return;
    await trayManager.setIcon('assets/tray.png', isTemplate: true);
    // The tooltip is decoration and the pinned plugin has no Linux
    // implementation of it (0.5.3's Linux side answers `setIcon`,
    // `setTitle` and `setContextMenu` and nothing else), so an unsupported
    // tooltip must not cost the menu: awaiting it here threw
    // MissingPluginException on every Linux desktop, and because the menu is
    // set after this call, the tray drew no menu at all.
    try {
      await trayManager.setToolTip('Marshal');
    } on MissingPluginException {
      // No tooltip on this platform; the icon and its menu are the tray.
    }
    // Registering is what makes a click reach the item's onClick: the
    // plugin dispatches menu events through its listener list.
    trayManager.addListener(this);
    _ready = true;
  }

  MenuItem _item(TrayItem item) {
    if (item.children.isNotEmpty) {
      // A row with children opens to them and is never itself an action.
      return MenuItem.submenu(
        key: item.id,
        label: item.label,
        disabled: !item.enabled,
        submenu: Menu(items: _items(item.children, parent: item.id)),
      );
    }
    // A disabled row gets no click handler at all, so the plugin cannot
    // deliver a click the app would have to ignore.
    void Function(MenuItem)? onClick;
    if (item.enabled) {
      // The plugin dispatches this from its own event handler, so an error
      // escaping it has no window to land in: it is logged instead, which is
      // the only surface the tray has for a message with no menu row.
      onClick = (MenuItem clicked) {
        try {
          onSelect(item.id);
        } catch (error) {
          log('$error');
        }
      };
    }

    if (item.checkbox) {
      return MenuItem.checkbox(
        key: item.id,
        label: item.label,
        checked: item.checked,
        disabled: !item.enabled,
        onClick: onClick,
      );
    }
    return MenuItem(
      key: item.id,
      label: item.label,
      disabled: !item.enabled,
      onClick: onClick,
    );
  }
}
