import '../kit/kit.dart';

/// The menu behind every New control: a conversation with an agent, or a work
/// item for the factory. [anchor] draws the icon button that opens it, and a
/// null [onWorkItem] leaves the second entry out.
Menu newMenu({
  required VoidCallback onConversation,
  required VoidCallback? onWorkItem,
  required Widget Function(BuildContext context, VoidCallback toggle) anchor,
}) => Menu(
  icon: true,
  choices: [
    MenuChoice(
      'New conversation',
      'Start an agent and talk to it',
      onSelect: onConversation,
    ),
    if (onWorkItem != null)
      MenuChoice(
        'New work item',
        'Hand a plan to the factory',
        onSelect: onWorkItem,
      ),
  ],
  anchor: anchor,
);
