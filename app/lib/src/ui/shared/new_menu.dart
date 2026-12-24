import '../../model/place.dart';
import '../kit/kit.dart';

/// Whether a New pressed on [kind]'s page starts an agent rather than a thread
/// (marshal-threads T4): the Agents page and a project's page do, and an
/// agent's transcript is part of Agents.
bool newStartsAgent(PlaceKind kind) =>
    kind == PlaceKind.chats ||
    kind == PlaceKind.project ||
    kind == PlaceKind.thread;

MenuChoice _thread(VoidCallback onSelect, {bool selected = false}) =>
    MenuChoice(
      'New thread',
      'Talk a feature through with Marshal',
      onSelect: onSelect,
      selected: selected,
    );

MenuChoice _agent(VoidCallback onSelect, {bool selected = false}) => MenuChoice(
  'New agent',
  'A coding agent working in a project',
  onSelect: onSelect,
  selected: selected,
);

/// The choice that opens the work item form.
MenuChoice newWorkItemChoice(VoidCallback onSelect) => MenuChoice(
  'New work item',
  'Hand a plan to the factory',
  onSelect: onSelect,
);

/// What a phone's `NewButton` offers: a thread and an agent, the page's own
/// first, then a work item. Each is left out where it cannot be started.
List<MenuChoice> phoneNewChoices({
  required bool agentFirst,
  required VoidCallback? onThread,
  required VoidCallback? onAgent,
  VoidCallback? onWorkItem,
}) {
  final thread = onThread == null ? null : _thread(onThread);
  final agent = onAgent == null ? null : _agent(onAgent);
  return [
    if (agentFirst) ?agent,
    ?thread,
    if (!agentFirst) ?agent,
    if (onWorkItem != null) newWorkItemChoice(onWorkItem),
  ];
}

/// The New control of a wide window's bar: a split button whose main part
/// starts what the page is for, and whose arrow offers both (T4). Where one of
/// the two is not offered, the other is all it does. [short] reads *New*, with
/// the full name in the tooltip, as a bar short of room does.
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
      if (onThread != null) _thread(onThread, selected: !agent),
      if (onAgent != null) _agent(onAgent, selected: agent),
    ],
  );
}
