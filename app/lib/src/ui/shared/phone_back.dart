import 'package:flutter/widgets.dart';

/// The way back from a page the phone shell pushed over a tab (Studio redesign
/// D18): where it returns to, in words, and the call that goes there.
///
/// The shell sets it around every page's content on a phone; a page that draws
/// its own header reads it. Null outside a phone and on a tab's own page.
class PhoneBack extends InheritedWidget {
  const PhoneBack({
    super.key,
    required this.label,
    required this.onBack,
    required super.child,
  });

  /// "Now", "Work", "PRs", "Agents", "More", or "Back".
  final String label;

  /// Null on a tab's own page, where there is nothing to go back to.
  final VoidCallback? onBack;

  static PhoneBack? maybeOf(BuildContext context) {
    final found = context.dependOnInheritedWidgetOfExactType<PhoneBack>();
    return found?.onBack == null ? null : found;
  }

  @override
  bool updateShouldNotify(PhoneBack old) =>
      old.label != label || (old.onBack == null) != (onBack == null);
}
