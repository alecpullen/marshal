import '../../model/nav_model.dart' show projectName;
import '../kit/kit.dart';

/// The question a start or a message refused for a project's permission asks.
class AgentPermissionBox extends StatelessWidget {
  const AgentPermissionBox({
    super.key,
    required this.projects, // folders, never empty
    required this.agent, // the agent's title
    required this.action, // 'Allow and start' or 'Allow and send'
    required this.busy,
    required this.onAllow,
    required this.onDecline,
  });

  final List<String> projects;
  final String agent;
  final String action;
  final bool busy;
  final VoidCallback onAllow;
  final VoidCallback onDecline;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final heading = projects.length == 1
        ? 'Allow external agents in ${projectName(projects.first)}?'
        : 'Allow external agents in ${projects.length} projects?';
    return Box(
      tone: BoxTone.attention,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(heading, style: e.bodyStrong),
          if (projects.length > 1) ...[
            const SizedBox(height: Space.s4),
            Text(
              projects.map(projectName).join(', '),
              style: e.small.tint(e.muted),
            ),
          ],
          const SizedBox(height: Space.s4),
          Text(
            '$agent reads this project\'s own agent settings and '
            'hooks, and runs on this machine as you. Allow it only in a '
            'project you trust.',
            style: e.small.tint(e.muted),
          ),
          const SizedBox(height: Space.s12),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Btn.primary(action, onTap: busy ? null : onAllow),
              Btn('Not now', onTap: busy ? null : onDecline),
            ],
          ),
        ],
      ),
    );
  }
}
