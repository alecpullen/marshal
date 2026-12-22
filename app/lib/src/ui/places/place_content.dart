import 'dart:async';

import '../../model/nav_model.dart';
import '../../model/place.dart';
import '../../model/place_host.dart'
    show OwnerRead, OwnerResolution, OwnerState, resolveOwner;
import '../../model/run_model.dart';
import '../../model/thread_ref.dart' as model;
import '../factory/run_screen.dart';
import '../kit/kit.dart';
import '../scope/studio_scope.dart';
import '../shell/placeholder.dart';
import '../shell/shell.dart' show PlaceNavigation;

/// A typed destination (plan 3.1): a plan run that a link names by its id,
/// and that no fleet list carries.
///
/// A run outlives the agent row a fresh window never read, so the only way to
/// open one is to read the id from the hosts that may hold it. The four
/// answers are drawn as four different things — the work, that no host holds
/// it, that a host refused the read, or that no host answered — because a
/// person acts differently on each.
///
/// The services come from [StudioScope.of].
class TypedPlaceBuilder extends StatelessWidget {
  const TypedPlaceBuilder({
    super.key,
    required this.place,
    required this.nav,
    required this.navigation,
  });

  final Place place;
  final NavModel nav;
  final PlaceNavigation navigation;

  @override
  Widget build(BuildContext context) {
    final services = StudioScope.of(context);
    final read = services.marshal.ownerFor;
    final id = place.id;
    if (read == null || id == null) return plannedPlace(place, nav);
    final named = place.host;
    return TypedPlace(
      key: ValueKey('${place.kind.name}/$id/${named ?? ''}'),
      place: place,
      hosts: named != null
          ? [named]
          : [for (final host in services.fleet.store.hosts) host.name],
      read: read,
      now: services.fleet.store.now,
      build: (host, found) => TypedContentPlace(
        place: place,
        host: host,
        found: found,
        nav: nav,
        navigation: navigation,
      ),
    );
  }
}

/// The screen a typed destination opens, once one host holds it.
///
/// A run draws the digest the read carried, so it needs no second fetch of
/// what was just read. Recent work is runs only: the planner that used to
/// stand beside them was removed upstream.
///
/// The services come from [StudioScope.of].
class TypedContentPlace extends StatelessWidget {
  const TypedContentPlace({
    super.key,
    required this.place,
    required this.host,
    required this.found,
    required this.nav,
    required this.navigation,
  });

  final Place place;
  final String host;
  final OwnerRead found;
  final NavModel nav;
  final PlaceNavigation navigation;

  @override
  Widget build(BuildContext context) {
    final services = StudioScope.of(context);
    final id = place.id;
    if (id == null) return plannedPlace(place, nav);
    // A link that named no kind — a legacy `/thread/<id>` — is opened as what
    // the host said it is, which is the only thing that makes such a link
    // resolvable at all without guessing.
    final kind = found.kind ?? place.kind;
    if (kind != PlaceKind.run) return plannedPlace(place, nav);
    final digest = found.digest;
    final build = services.attention.runFor;
    if (digest == null && build == null) return plannedPlace(place, nav);
    final answerRun = services.attention.answerRunFor;
    return RunPlace(
      key: ValueKey('run/$host/$id'),
      thread: model.ThreadRef(
        host: host,
        id: id,
        project: found.project,
        title: found.title.isEmpty ? 'Plan run' : found.title,
        kind: model.ThreadKind.planRun,
        status: found.live
            ? model.ThreadStatus.running
            : model.ThreadStatus.idle,
        headline: '',
        lastActive: services.fleet.store.now,
      ),
      run: build?.call(host, id),
      digest: digest,
      answer: answerRun == null ? null : (words) => answerRun(host, id, words),
      roster: services.marshal.rosterFor == null
          ? null
          : () => services.marshal.rosterFor!(host, id),
      now: services.fleet.store.now,
    );
  }
}

/// What to say when the read found no one owner. Each answer is its own
/// state: absence, a refusal and a silence are acted on differently, and a
/// collision is a choice rather than a guess.
class RefusalPlace extends StatelessWidget {
  const RefusalPlace({
    super.key,
    required this.resolution,
    required this.place,
    required this.hosts,
    required this.onRetry,
  });

  final OwnerResolution resolution;
  final Place place;
  final List<String> hosts;

  /// Reads the id again: the typed place is asked once more.
  final VoidCallback onRetry;

  @override
  Widget build(BuildContext context) {
    final what = place.kind == PlaceKind.run ? 'run' : 'planner';
    final retry = StateAction('Read it again', onTap: onRetry);
    return switch (resolution.state) {
      OwnerState.inaccessible => const StateMessage.unauthorized(),
      OwnerState.offline => StateMessage.unavailable(
        host: place.host ?? hosts.join(', '),
        action: retry,
      ),
      OwnerState.ambiguous => StateMessage.error(
        message:
            'More than one host holds work with that id, so opening one of '
            'them would be a guess.',
        retry: retry,
      ),
      _ => StateMessage.error(
        message: 'No host in this fleet lists that $what.',
        retry: retry,
      ),
    };
  }
}

/// A typed destination's place (plan 3.1): a planner or a plan run a link
/// names, which the fleet's lists do not carry.
///
/// It reads every host that may hold the id and draws one of five things: a
/// quiet placeholder while the read is in flight, the work, or that no host
/// holds it, that a host refused the read, or that no host answered. It is
/// never drawn as an empty screen, and never as another place's content: a
/// fresh window that cannot find the work says so where the work would be.
class TypedPlace extends StatefulWidget {
  const TypedPlace({
    super.key,
    required this.place,
    required this.hosts,
    required this.read,
    required this.build,
    this.now,
  });

  final Place place;

  /// The hosts to ask: the one the link named, or every host the fleet reports.
  final List<String> hosts;

  /// Reads one host's answer for this place's id.
  final Future<OwnerRead> Function(String host, Place place) read;

  /// Draws the screen once exactly one host holds it.
  final Widget Function(String host, OwnerRead found) build;

  final DateTime? now;

  @override
  State<TypedPlace> createState() => TypedPlaceState();
}

class TypedPlaceState extends State<TypedPlace> {
  OwnerResolution? _resolution;
  bool _reading = true;

  @override
  void initState() {
    super.initState();
    unawaited(_resolve());
  }

  /// Asks every candidate host, then lets the fleet's answers decide.
  ///
  /// A read that throws is one host not answering, never the end of the
  /// attempt: the other hosts are still asked, which is what makes a link to
  /// an offline daemon say "offline" rather than "missing".
  Future<void> _resolve() async {
    final id = widget.place.id;
    if (id == null) {
      if (mounted) setState(() => _reading = false);
      return;
    }
    final reads = <String, OwnerRead>{};
    for (final host in widget.hosts) {
      try {
        reads[host] = await widget.read(host, widget.place);
      } catch (_) {
        reads[host] = const OwnerRead.unreachable();
      }
    }
    if (!mounted) return;
    setState(() {
      _resolution = resolveOwner(id, reads, named: widget.place.host);
      _reading = false;
    });
  }

  void _retry() {
    setState(() {
      _reading = true;
      _resolution = null;
    });
    unawaited(_resolve());
  }

  @override
  Widget build(BuildContext context) {
    final resolution = _resolution;
    if (_reading || resolution == null) {
      return const Padding(
        padding: EdgeInsets.all(Layout.pageSide),
        child: StateMessage.loading(),
      );
    }
    final host = resolution.host;
    final found = resolution.read;
    if (resolution.state == OwnerState.found && host != null && found != null) {
      return widget.build(host, found);
    }
    return Padding(
      padding: const EdgeInsets.all(Layout.pageSide),
      child: RefusalPlace(
        resolution: resolution,
        place: widget.place,
        hosts: widget.hosts,
        onRetry: _retry,
      ),
    );
  }
}

/// One plan run's place (F6 decision 11): the run's tasks as lanes, graph or
/// timeline, with the live step beneath and the question it stopped on pinned
/// above.
///
/// It takes either a model the app built ([run]) or the digest a project page
/// listed ([digest]), which it owns and disposes when the place goes.
class RunPlace extends StatefulWidget {
  const RunPlace({
    super.key,
    required this.thread,
    this.run,
    this.digest,
    this.answer,
    this.roster,
    this.now,
  }) : assert(
         run != null || digest != null,
         'a run place needs a model or a digest',
       );

  final model.ThreadRef thread;
  final RunModel? run;
  final Map<String, dynamic>? digest;

  /// Answers the question the run stopped on, when the app can post one.
  final Future<void> Function(String answer)? answer;

  /// Reads the session's roster, so the lanes name the roles they drew.
  final Future<Roster> Function()? roster;
  final DateTime? now;

  @override
  State<RunPlace> createState() => RunPlaceState();
}

class RunPlaceState extends State<RunPlace> {
  /// The model this place draws: the one it was given, or the one it built
  /// from the digest. It disposes only what it built.
  late final RunModel _model =
      widget.run ??
      RunModel.fromDigest(
        widget.thread.id,
        widget.digest!,
        answer: widget.answer,
        roster: widget.roster,
      );

  bool get _owned => widget.run == null;

  @override
  void dispose() {
    if (_owned) _model.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) =>
      RunScreen(model: _model, now: widget.now);
}
