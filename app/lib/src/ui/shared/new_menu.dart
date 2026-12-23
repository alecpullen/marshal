import 'package:flutter/widgets.dart';

import '../../model/place.dart';
import '../kit/kit.dart';

/// Whether a New pressed on [kind]'s page starts an agent rather than a thread
/// (marshal-threads T4): the Agents page and a project's page do, and an
/// agent's transcript is part of Agents.
bool newStartsAgent(PlaceKind kind) =>
    kind == PlaceKind.chats ||
    kind == PlaceKind.project ||
    kind == PlaceKind.thread;

/// The New control of every bar: a split button whose main part starts what
/// the page is for, and whose arrow offers both (T4). Where one of the two is
/// not offered, the other is all it does. [short] reads *New*, with the full
/// name in the tooltip, as a phone's bar does.
Widget newSplit({
  required bool agentFirst,
  required VoidCallback? onThread,
  required VoidCallback? onAgent,
  bool short = false,
}) {
  final agent = (agentFirst && onAgent != null) || onThread == null;
  final name = agent ? 'New agent' : 'New thread';
  return SplitBtn(
    label: short ? 'New' : name,
    tooltip: short ? name : null,
    icon: Glyphs.plus,
    onTap: agent ? onAgent : onThread,
    menuTooltip: 'What to start',
    choices: [
      if (onThread != null)
        MenuChoice(
          'New thread',
          'Talk a feature through with Marshal',
          onSelect: onThread,
          selected: !agent,
        ),
      if (onAgent != null)
        MenuChoice(
          'New agent',
          'A coding agent working in a project',
          onSelect: onAgent,
          selected: agent,
        ),
    ],
  );
}

/// Carries a phone's New control to the pages that draw their own header.
class NewControlScope extends InheritedWidget {
  const NewControlScope({
    super.key,
    required this.control,
    required super.child,
  });

  final Widget control;

  static Widget? maybeOf(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<NewControlScope>()?.control;

  @override
  bool updateShouldNotify(NewControlScope old) => true;
}
