import 'package:flutter/widgets.dart';

import 'icon_btn.dart';
import 'large_title.dart';
import 'menu.dart';
import 'vocabulary.dart';

/// A phone's New: one button with a plus that opens [choices], the page's own
/// default first. It is drawn as the buttons beside it are: round in a large
/// title's row ([large]), an icon button in an ordinary bar.
class NewButton extends StatelessWidget {
  const NewButton(this.choices, {super.key, this.large = false});

  final List<MenuChoice> choices;
  final bool large;

  @override
  Widget build(BuildContext context) => Menu(
    icon: true,
    wide: true,
    alignEnd: true,
    choices: choices,
    anchor: (context, toggle) => large
        ? TitleButton(Glyphs.plus, tooltip: 'New', onTap: toggle)
        : IconBtn(Glyphs.plus, tooltip: 'New', onTap: toggle),
  );
}

/// A phone's New where one thing is by far the likeliest: it starts that thing
/// at once, with no menu.
@immutable
class NewDirect {
  const NewDirect(this.label, {required this.onTap, this.words = false});

  /// "New thread": the button's words, or its tooltip when only a plus fits.
  final String label;
  final VoidCallback onTap;

  /// Draws [label] beside the plus.
  final bool words;
}

/// Carries what a phone's New offers to the pages that draw their own header.
/// A `LargeTitleScaffold` under it ends its title's row with the button.
class NewScope extends InheritedWidget {
  const NewScope({
    super.key,
    required this.choices,
    this.direct,
    required super.child,
  });

  final List<MenuChoice> choices;

  /// Where New starts the page's one thing at once, in place of the menu.
  final NewDirect? direct;

  static List<MenuChoice>? maybeOf(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<NewScope>()?.choices;

  static NewDirect? directOf(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<NewScope>()?.direct;

  @override
  bool updateShouldNotify(NewScope old) => true;
}
