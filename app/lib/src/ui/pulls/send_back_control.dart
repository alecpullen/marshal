import '../../model/pulls_model.dart';
import '../kit/kit.dart';
import 'merge_control.dart';

/// Sends a pull request back to the agent that shipped it (F5 decision 13):
/// asks for the words, then posts them. They reach a turn in flight as
/// steering, and an idle agent as the next thing it is asked to do.
///
/// A message the bridge refused never reached the agent, so the refusal is
/// said in a sheet, in the bridge's own words, where the person sent it from.
Future<void> sendBackToAgent(
  BuildContext context, {
  required PullView pull,
  required PullsModel model,
}) async {
  final e = Ember.of(context);
  final controller = TextEditingController();
  final words = await Sheet.show<String>(
    context,
    Sheet(
      title: 'Send back to the agent',
      actions: [
        Btn.primary(
          'Send it',
          onTap: () => Navigator.maybePop(context, controller.text.trim()),
        ),
      ],
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Field(
            label: 'What should change?',
            controller: controller,
            hint: 'Pin the clock in the fixture rather than widening it',
          ),
          const SizedBox(height: Space.s8),
          Text(
            'The agent that shipped this pull request reads it in its '
            'transcript.',
            style: e.small.tint(e.muted),
          ),
        ],
      ),
    ),
  );
  final text = words?.trim() ?? '';
  controller.dispose();
  if (text.isEmpty) return;
  try {
    await model.sendBack(pull, text: text);
  } catch (error) {
    if (!context.mounted) return;
    await showPullRefusal(context, 'The message did not go through', error);
  }
}
