import 'package:flutter/foundation.dart' show immutable;

import '../client/bridge_client.dart';
import '../client/transport.dart' show BridgeFailure, Unauthorized;
import 'fleet_store.dart' show HostView;
import 'place.dart';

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

/// What one host answered when a typed link asked it for work no fleet list
/// carries (plan 3.1): a planner or a plan run, named by its id alone.
///
/// The four answers are the four things a host can really say, and they are
/// kept apart because they mean different things to the person: absence is
/// "this is not here", a refusal is "sign in again", and silence is "that
/// machine is not answering" — which is not the same as either.
enum OwnerAnswer {
  /// The host holds it.
  found,

  /// The host answered that it does not hold it.
  missing,

  /// The host refused the read: the page is not signed in for it.
  refused,

  /// The host did not answer at all.
  unreachable,
}

/// One host's answer, and what it answered with (plan 3.1).
///
/// A run's digest rides along because the run screen draws from it: a fresh
/// window that just found the run should not read it twice.
@immutable
class OwnerRead {
  const OwnerRead.found({
    this.project = '',
    this.title = '',
    this.digest,
    this.live = false,
    this.kind,
  }) : answer = OwnerAnswer.found;

  const OwnerRead.missing()
    : answer = OwnerAnswer.missing,
      project = '',
      title = '',
      digest = null,
      live = false,
      kind = null;

  const OwnerRead.refused()
    : answer = OwnerAnswer.refused,
      project = '',
      title = '',
      digest = null,
      live = false,
      kind = null;

  const OwnerRead.unreachable()
    : answer = OwnerAnswer.unreachable,
      project = '',
      title = '',
      digest = null,
      live = false,
      kind = null;

  final OwnerAnswer answer;

  /// The project the work belongs to, when the host said: the place a person
  /// returns to.
  final String project;

  /// What the work calls itself — a run's agent name. A planner has none of
  /// its own, so it is empty for one.
  final String title;

  /// A run's last digest, when the host answered with one: what the run screen
  /// draws, so a fresh window does not read it twice.
  final Map<String, dynamic>? digest;

  /// Whether the host reports the work running now. A planner's record and a
  /// run's digest both say; nothing here infers it.
  final bool live;

  /// Which kind of work the host said it holds. It is set for a legacy link,
  /// which named an id without saying what it is: the answer is what says
  /// whether the planning screen or the run screen opens.
  final PlaceKind? kind;

  @override
  String toString() =>
      'OwnerRead(${answer.name}${digest == null ? '' : ', digest'})';
}

/// Where a typed link's work is, as the fleet's answers add up (plan 3.1).
enum OwnerState {
  /// Exactly one host holds it, and [OwnerResolution.host] names it.
  found,

  /// Every host that answered said it does not hold it.
  missing,

  /// A host refused the read. The work may be there; this page may not see it.
  inaccessible,

  /// No host answered at all.
  offline,

  /// Several hosts hold work under that id, so opening one would be a guess.
  ambiguous,
}

/// What a typed link's owner read found (plan 3.1).
@immutable
class OwnerResolution {
  const OwnerResolution(this.state, {this.host, this.read});

  /// The one host that holds it, when exactly one does.
  final String? host;

  /// What that host answered, when one did.
  final OwnerRead? read;

  final OwnerState state;

  @override
  String toString() =>
      'OwnerResolution(${state.name}${host == null ? '' : ', $host'})';
}

/// Reads one host's answer for the work a typed link names (plan 3.1).
///
/// The route is the work's own: a planner's record, or the run list the bridge
/// keeps. What comes back is the four things a host can really say, kept apart
/// — a refusal is never reported as absence, and a transport failure is never
/// reported as either, because a person acts differently on each.
///
/// A link that names neither kind is a legacy one — `/thread/<id>`, or the
/// Svelte Studio's `#planner/<id>` — which said an id and nothing about what
/// it was. It is answered only when one kind claims it: a planner is read
/// first, because a planner's id is minted from sixteen random bytes and a
/// run's is an agent's, so the two cannot both hold the same id by accident.
Future<OwnerRead> readOwner(BridgeClient client, Place place) async {
  final id = place.id ?? '';
  final kind = place.kind == PlaceKind.run ? PlaceKind.run : PlaceKind.planner;
  final legacy = place.kind != PlaceKind.planner && place.kind != PlaceKind.run;
  try {
    if (kind == PlaceKind.planner) {
      try {
        final view = await client.planner(id);
        return OwnerRead.found(
          project: view.projectRoot,
          live: view.live,
          kind: PlaceKind.planner,
        );
      } on BridgeFailure catch (failure) {
        // Only "not a planner here" falls through to the run read: a refusal
        // or a broken answer is the host's whole answer about this id.
        if (!legacy || failure.status != 404) rethrow;
      }
    }
    for (final run in await client.runs()) {
      if (run.agentID != id) continue;
      final digest = run.run;
      return OwnerRead.found(
        project: run.project,
        title: run.name ?? '',
        digest: digest is Map<String, dynamic> ? digest : null,
        live: (run.error ?? '').isEmpty,
        kind: PlaceKind.run,
      );
    }
    return const OwnerRead.missing();
  } on Unauthorized {
    return const OwnerRead.refused();
  } on BridgeFailure catch (failure) {
    if (failure.status == 404) return const OwnerRead.missing();
    return const OwnerRead.unreachable();
  } catch (_) {
    // A transport that never answered, or a body this build cannot read: both
    // are "no answer", never "not there".
    return const OwnerRead.unreachable();
  }
}

/// What [reads] add up to: the one host that holds [id], or what to say when
/// none does (plan 3.1).
///
/// The rule is the one a project place already follows ([soleProjectHost]):
/// exactly one host opens without asking, and [named] — the host the link
/// itself named — is answered by it when it still holds the work. Several
/// hosts holding one id is not resolved: opening one of them would be a guess,
/// and the id being a run's agent id makes a collision possible rather than
/// theoretical.
///
/// When none holds it, a refusal outranks silence and silence outranks
/// absence: a page that is signed out for a host cannot call work absent there,
/// and a host that did not answer cannot either.
OwnerResolution resolveOwner(
  String id,
  Map<String, OwnerRead> reads, {
  String? named,
}) {
  final listed = [
    for (final entry in reads.entries)
      if (entry.value.answer == OwnerAnswer.found) (host: entry.key, root: id),
  ];
  final host = soleProjectHost(listed, id, named: named);
  if (host != null) {
    return OwnerResolution(OwnerState.found, host: host, read: reads[host]);
  }
  if (listed.length > 1) return const OwnerResolution(OwnerState.ambiguous);
  final answers = reads.values.map((read) => read.answer).toSet();
  if (answers.contains(OwnerAnswer.refused)) {
    return const OwnerResolution(OwnerState.inaccessible);
  }
  if (answers.contains(OwnerAnswer.unreachable)) {
    return const OwnerResolution(OwnerState.offline);
  }
  return const OwnerResolution(OwnerState.missing);
}
