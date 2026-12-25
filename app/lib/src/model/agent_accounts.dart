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

/// [preferredAccount], except that an account [agents] reports a problem for on
/// this host is not suggested: [agent] itself is answered instead, so a picker
/// or route does not settle on a sign-in that cannot start.
String preferredRunnableAccount(
  Map<String, ExternalAgent> agents,
  String agent,
  String? person,
) {
  final base = agent.trim();
  final name = preferredAccount(agents, agent, person);
  if (name == base) return name;
  final entry = agents[name];
  if (entry != null && (entry.problem ?? '').trim().isNotEmpty) return base;
  return name;
}

/// The login of the person a caller identity names, or null when the caller is
/// the daemon's owner or the identity is not trusted or names nobody.
String? callerPerson(CallerIdentity? identity) {
  if (identity == null || !identity.trusted) return null;
  if (identity.actor.kind == 'owner') return null;
  final name = (identity.actor.name ?? '').trim();
  return name.isEmpty ? null : name;
}

/// The name usage readings of the agent or account [name] are reported under.
String agentUsageProvider(String name) => 'agent:$name';

/// The share of the week [name] has used, or null when nothing says.
double? weekUsed(ProviderUsageAnswer? usage, String name) {
  for (final entry in usage?.providers ?? const <ProviderUsage>[]) {
    if (entry.provider != agentUsageProvider(name)) continue;
    for (final window in entry.windows ?? const <UsageWindow>[]) {
      if (window.label == 'week') return window.used;
    }
  }
  return null;
}

/// "45% of the week".
String weekWords(double used) => '${(used * 100).round()}% of the week';

bool _sameLogin(String? a, String? b) {
  final left = (a ?? '').trim().toLowerCase();
  return left.isNotEmpty && left == (b ?? '').trim().toLowerCase();
}

/// Whether [login] names the person asking.
bool isCaller(CallerIdentity? identity, String? login) =>
    _sameLogin(callerPerson(identity), login);

/// The name an account was given: the words in brackets the daemon put after
/// the agent's own title, or the account's key when it put none.
String accountLabel(Map<String, ExternalAgent> agents, String name) {
  final entry = agents[name];
  final at = name.indexOf('@');
  if (at < 0) return name;
  final base = agents[name.substring(0, at)]?.title ?? '';
  final title = entry?.title ?? '';
  final prefix = '$base (';
  if (base.isNotEmpty && title.startsWith(prefix) && title.endsWith(')')) {
    return title.substring(prefix.length, title.length - 1);
  }
  return name.substring(at + 1);
}

/// What the person whose sign-in [name] is gets called: their account's name,
/// else the name of another account of theirs, else their login.
String? accountOwnerName(Map<String, ExternalAgent> agents, String name) {
  final entry = agents[name];
  if (entry == null) return null;
  if (name.contains('@')) return accountLabel(agents, name);
  final login = (entry.person ?? '').trim();
  if (login.isEmpty) return null;
  for (final MapEntry(:key, :value) in agents.entries) {
    if (key.contains('@') && _sameLogin(value.person, login)) {
      return accountLabel(agents, key);
    }
  }
  return login;
}

/// Who alone may send messages on [agent], when that is not the caller: the
/// name to say, or null when the caller may send.
///
/// [agent] is an entry's name (`claude@sam`) or the title a session carries.
/// A caller this cannot judge is not locked out: the daemon refuses what it
/// has to, in its own words.
String? sendingLimitedTo(
  Map<String, ExternalAgent> agents,
  String agent,
  CallerIdentity? identity,
) {
  if (agent.isEmpty || identity == null || identity.actor.kind == 'owner') {
    return null;
  }
  var name = agent;
  if (!agents.containsKey(name)) {
    final titled = [
      for (final MapEntry(:key, :value) in agents.entries)
        if (value.title == agent) key,
    ];
    if (titled.length != 1) return null;
    name = titled.single;
  }
  final entry = agents[name]!;
  if (!(entry.ownerOnly ?? false) || isCaller(identity, entry.person)) {
    return null;
  }
  return accountOwnerName(agents, name);
}

/// What a picker says of the sign-in [name]: whose it is and its week, and
/// whether only its owner sends on it. Null when there is nothing to say.
String? accountWords(
  Map<String, ExternalAgent> agents,
  String name, {
  CallerIdentity? identity,
  String? person,
  ProviderUsageAnswer? usage,
}) {
  final entry = agents[name];
  if (entry == null) return null;
  final caller = person ?? callerPerson(identity);
  final owner = (entry.person ?? '').trim();
  final mine = _sameLogin(owner, caller);
  final used = weekUsed(usage, name);
  final ownerName = accountOwnerName(agents, name);
  final words = [
    if (mine)
      'Yours'
    else if (ownerName != null && (owner.isNotEmpty || name.contains('@')))
      '$ownerName’s',
    if (used != null) weekWords(used),
    if ((entry.ownerOnly ?? false) && !mine && ownerName != null)
      'only $ownerName sends messages on it',
  ];
  return words.isEmpty ? null : words.join(' · ');
}

/// Whether Marshal can keep more than one sign-in for [agent]: the daemon's
/// own rule, the program that runs it being `claude`.
bool supportsAccounts(ExternalAgent agent) {
  final program = (agent.program ?? '').isNotEmpty
      ? agent.program!
      : agent.command;
  return program.split(RegExp(r'[/\\]')).last == 'claude';
}

/// An account's key made from the name a person typed: lower-case letters,
/// digits and dashes, at most 32. Empty when the name holds none.
String accountKey(String label) {
  final key = label
      .toLowerCase()
      .replaceAll(RegExp('[^a-z0-9]+'), '-')
      .replaceAll(RegExp(r'^-+|-+$'), '');
  return key.length <= 32 ? key : key.substring(0, 32);
}
