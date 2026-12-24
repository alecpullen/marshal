import '../client/contract.g.dart';

/// The account a picker should start on for [agent] when [person] has not
/// chosen one here before: the entry of that agent whose person is [person],
/// without case, and otherwise the agent's own.
///
/// The result is a name such as `claude@sam`, or [agent] itself when no
/// account belongs to the person. An [agent] that already names an account is
/// answered as it is.
String preferredAccount(
  Map<String, ExternalAgent> agents,
  String agent,
  String? person,
) {
  final base = agent.trim();
  if (base.isEmpty) return base;
  final login = (person ?? '').trim().toLowerCase();
  if (login.isEmpty) return base;
  // The agent's own sign-in belongs to whoever it is recorded for.
  final own = agents[base];
  if (own != null && (own.person ?? '').trim().toLowerCase() == login) {
    return base;
  }
  for (final MapEntry(key: name, value: entry) in agents.entries) {
    if ((entry.accountOf ?? '') != base) continue;
    if ((entry.person ?? '').trim().toLowerCase() == login) return name;
  }
  return base;
}

/// The login of the person a caller identity names, or null when the caller is
/// the daemon's owner or the identity is not trusted or names nobody.
String? callerPerson(CallerIdentity? identity) {
  if (identity == null || !identity.trusted) return null;
  if (identity.actor.kind == 'owner') return null;
  final name = (identity.actor.name ?? '').trim();
  return name.isEmpty ? null : name;
}
