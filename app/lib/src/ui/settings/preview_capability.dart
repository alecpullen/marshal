import '../../client/contract.g.dart' as contract;
import '../kit/kit.dart';

/// What preview links this daemon can issue for the device this Studio is
/// running on (plan 2, task 2), as one row of the Settings › Hosts section.
///
/// A preview listener binds loopback, so a link only opens where the listener
/// is: a caller on this machine reaches it, and a device anywhere else needs an
/// origin the operator published for it. When there is none the row says why
/// and what sets one up — before anyone is handed a link that does not open.
///
/// It draws nothing at all when the daemon does not say: a daemon older than
/// the field keeps the behaviour it had, and this section does not invent a
/// reach it cannot promise.
class PreviewCapabilityRow extends StatelessWidget {
  const PreviewCapabilityRow({super.key, required this.capability});

  /// The daemon's answer, or null when it does not give one.
  final contract.PreviewCapability? capability;

  @override
  Widget build(BuildContext context) {
    final capability = this.capability;
    if (capability == null) return const SizedBox.shrink();
    if (!capability.available) {
      // An unavailable preview is a setup step, not a failure: the reason and
      // the action are one sentence the operator acts on.
      return Rows([
        RowItem(
          name: 'Previews',
          description: _sentence(capability),
          value: 'unavailable',
        ),
      ]);
    }
    final origin = capability.origin;
    return Rows([
      RowItem(
        name: 'Previews',
        description: origin == null
            ? 'A preview link opens on this device'
            : 'Preview links open on $origin',
        value: capability.templated == true ? 'per origin' : 'live',
      ),
    ]);
  }

  /// The reason and the action as one sentence, so a reader who stops at the
  /// first line still has the next step.
  static String _sentence(contract.PreviewCapability capability) {
    final reason = capability.reason?.trim() ?? '';
    final action = capability.action?.trim() ?? '';
    if (reason.isEmpty) return action;
    if (action.isEmpty) return reason;
    return '$reason. $action';
  }
}

/// Why a host is not carrying traffic, as the row beside its tunnel: the
/// daemon's kind in the operator's words, the tunnel's own detail, and the one
/// thing to do next.
///
/// The remedy is the daemon's, not this file's: it names the service account
/// the home daemon runs as, which is what decides whether a key, a binary or a
/// daemon is in reach.
class HostProblemLines extends StatelessWidget {
  const HostProblemLines({super.key, required this.problem});

  final contract.HostProblem problem;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(kindWords(problem.kind), style: e.body),
        const SizedBox(height: Space.s4),
        Text(problem.remedy, style: e.small.tint(e.muted)),
        if (problem.detail != null && problem.detail!.trim().isNotEmpty) ...[
          const SizedBox(height: Space.s4),
          Notice(text: problem.detail!),
        ],
      ],
    );
  }

  /// The kind in the words an operator uses, for the row that names it without
  /// quoting ssh. A kind this build does not know reads as the daemon's own.
  static String kindWords(contract.HostProblemKind kind) => switch (kind) {
    contract.HostProblemKind.hostProblemStatusProbe =>
      'The host answered, but its daemon status did not',
    contract.HostProblemKind.hostProblemMarshalPath =>
      'No marshal on the host, or one it cannot run',
    contract.HostProblemKind.hostProblemAuthentication =>
      'The host key or the login was refused',
    contract.HostProblemKind.hostProblemDaemonDown =>
      'The daemon on the host is not running',
    contract.HostProblemKind.hostProblemForwarding =>
      'The tunnel is up and nothing answers through it',
    _ => 'The tunnel to the host failed',
  };
}
