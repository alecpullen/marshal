import '../../model/nav_model.dart';
import '../../model/place.dart';
import '../../model/thread_ref.dart' as model;
import '../kit/kit.dart';

/// A place that cannot be drawn, as §7 requires: a disabled row where it
/// will live, with one line saying why. It is never drawn as working.
///
/// Under a [TopBarScope] the bar above it carries its name; with no scope it
/// draws as it always did.
Widget plannedPlace(Place place, NavModel nav) {
  final (name, note) = _about(place, nav);
  return Builder(
    builder: (context) {
      final content = SingleChildScrollView(
        padding: const EdgeInsets.all(Layout.pageSide),
        child: StateMessage.planned(name: name, note: note),
      );
      final scope = TopBarScope.maybeOf(context);
      if (scope == null) return content;
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          scope.bar(title: name),
          Expanded(child: content),
        ],
      );
    },
  );
}

/// What a place is called, wherever its name is written.
String placeTitle(Place place, NavModel nav) => _about(place, nav).$1;

/// The name of [place], and why it is not on screen.
(String, String) _about(Place place, NavModel nav) {
  switch (place.kind) {
    case PlaceKind.floor:
      return ('Work', 'Work opens once a host is connected.');
    case PlaceKind.now:
      return ('Now', 'Now opens once a host is connected.');
    case PlaceKind.overview:
      return ('Overview', 'The overview is not available yet.');
    case PlaceKind.inbox:
      return ('Needs you', 'Needs you opens once a host is connected.');
    case PlaceKind.pulls:
      return ('Pull requests', 'Pull requests open once a host is connected.');
    case PlaceKind.marshal:
      // A place that falls here names no host to read: none is connected.
      return ('Marshal', 'This opens once a host is connected.');
    case PlaceKind.automations:
      return ('Automations', 'Automations open once a host is connected.');
    case PlaceKind.library:
      return ('Library', 'The library opens once a host is connected.');
    case PlaceKind.settings:
      return ('Settings', 'Settings open once a host is connected.');
    case PlaceKind.review:
      return ('Review', 'Drafts are reviewed once a host is connected.');
    case PlaceKind.project:
      final id = place.id ?? '';
      final name = _projectName(id, nav);
      return (
        name,
        'This project has no page yet; its agents are in the sidebar.',
      );
    case PlaceKind.chats:
      return ('Agents', 'Agents open once a host is connected.');
    case PlaceKind.more:
      return ('More', 'More opens once a host is connected.');
    case PlaceKind.run:
      return (
        place.id ?? 'Plan run',
        'This run opens once its host is connected.',
      );
    case PlaceKind.thread:
      final thread = _thread(place, nav);
      // A hostless link or legacy `#runs/<id>` can name an id no host
      // answers for: the honest line is that nothing lists it.
      if (thread == null) {
        return (place.id ?? '', 'No host in this fleet lists that agent');
      }
      return (thread.title, 'This agent opens once its host is connected.');
  }
}

/// What a project is called, when the fleet still reports it.
String _projectName(String id, NavModel nav) {
  for (final project in nav.projects) {
    if (project.id == id) return project.name;
  }
  return id;
}

/// The thread a place names, when the sidebar's fleet lists it.
///
/// A place that carries no host of its own — a link written for the one-bridge
/// Studio (F8 decision 2) — is answered by whichever host lists the id, as the
/// shell's own lookup does.
model.ThreadRef? _thread(Place place, NavModel nav) {
  for (final project in nav.projects) {
    for (final thread in project.current) {
      if (thread.id != place.id) continue;
      if (place.host == null || thread.host == place.host) return thread;
    }
  }
  return null;
}
