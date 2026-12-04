import 'fleet_store.dart' show HostView;

/// The host a per-host place reads (spec D2).
///
/// A place that reads one bridge — Automations, Library, Settings (F7) — draws
/// the host the [scope] names, which is the shell's switcher. "All hosts" is
/// the scope that names none, and it is answered rather than refused: the
/// first host that is answering now, so opening a place under it reads the
/// host a person is most likely to mean.
///
/// [scope] naming a host this fleet does not list reads as "All hosts": a
/// remembered name that discovery no longer finds is not an error, and the
/// place still opens. Nothing is known at all only when nothing is listed,
/// which is the one null answer.
String? placeHost(List<HostView> hosts, String? scope) {
  if (hosts.isEmpty) return null;
  if (scope != null) {
    for (final host in hosts) {
      if (host.name == scope) return host.name;
    }
  }
  for (final host in hosts) {
    if (host.live) return host.name;
  }
  return hosts.first.name;
}

/// One project as a host lists it: the host and the project's key (remote-studio
/// F06).
typedef ProjectListing = ({String host, String root});

/// Every host that lists the project at [root], in the fleet's order.
///
/// It is the host-qualified choices a project selection offers: one is the
/// answer, several mean the person chooses the daemon before anything that
/// writes opens on one of them, and none means no host lists it.
List<String> projectHosts(Iterable<ProjectListing> listed, String root) => [
  for (final entry in listed)
    if (entry.root == root) entry.host,
];

/// The one host a project place may open on without asking: the only host that
/// lists [root], or null when several do — or none, which the caller reports as
/// the project not being there.
///
/// [named] is the host the place itself names: a place that names one is
/// answered by it when the fleet still lists the project there, and by the
/// choice when it does not, because a remembered host is not a reason to open
/// on the wrong daemon (F06).
String? soleProjectHost(
  Iterable<ProjectListing> listed,
  String root, {
  String? named,
}) {
  final hosts = projectHosts(listed, root);
  if (named != null) return hosts.contains(named) ? named : null;
  return hosts.length == 1 ? hosts.single : null;
}
