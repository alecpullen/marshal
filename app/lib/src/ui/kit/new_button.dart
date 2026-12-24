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

/// Carries what a phone's New offers to the pages that draw their own header.
/// A `LargeTitleScaffold` under it ends its title's row with the button.
class NewScope extends InheritedWidget {
  const NewScope({super.key, required this.choices, required super.child});

  final List<MenuChoice> choices;

  static List<MenuChoice>? maybeOf(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<NewScope>()?.choices;

  @override
  bool updateShouldNotify(NewScope old) => true;
}
