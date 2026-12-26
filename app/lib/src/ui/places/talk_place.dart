import '../../model/place.dart';
import '../../model/talk_desk.dart';
import '../kit/kit.dart';
import '../marshal/talk_items.dart';
import '../marshal/talk_list.dart';
import '../marshal/talk_page.dart';
import '../scope/studio_scope.dart';
import '../shell/shell.dart' show PlaceNavigation;

/// The Marshal page (marshal-threads T11, T14): the list, beside the thread or
/// Factory watch that is open. The bare place opens on Factory watch at every
/// width; a window without room for both draws the list alone at
/// [Place.threads], as a phone opens on it.
class TalkPlaceHost extends StatelessWidget {
  const TalkPlaceHost({
    super.key,
    required this.place,
    required this.desk,
    required this.navigation,
    required this.watch,
    this.work,
  });

  /// The work items the open thread shows as its own.
  final TalkWork? work;

  final Place place;
  final TalkDesk desk;
  final PlaceNavigation navigation;

  /// Factory watch, or an earlier conversation, as [Place] names it.
  final Widget Function(Place place) watch;

  static bool _bare(Place place) =>
      place.host == null &&
      place.id == null &&
      place.talk == null &&
      place.draft == null &&
      !place.threadList;

  @override
  Widget build(BuildContext context) {
    final services = StudioScope.of(context);
    final store = services.fleet.store;
    return LayoutBuilder(
      builder: (context, box) {
        final split = SplitFrame.fits(box.maxWidth);
        final bare = _bare(place);
        final threadsPage = place.threadList;
        // The bare place always opens on Factory watch, and so does the list
        // page where the list has room beside it.
        final onWatch = bare || (threadsPage && split);
        final watchHost =
            place.host != null && place.talk == null && !threadsPage
            ? place.host!
            : navigation.host ?? store.hosts.firstOrNull?.name ?? '';
        final shown = onWatch
            ? Place.marshal(host: watchHost.isEmpty ? null : watchHost)
            : place;
        final list = TalkList(
          desk: desk,
          place: onWatch ? const Place.marshal() : place,
          now: store.now,
          watchHost: watchHost,
          onOpen: navigation.go,
          onWarm: services.fleet.warm,
          watchedItems: services.factory.factory
              ?.items(host: watchHost)
              .where((i) => i.state != 'closed' && i.state != 'discarded')
              .length,
        );
        final Widget open = switch (shown.talk) {
          '' => NewTalkPage(desk: desk, onOpen: navigation.go),
          final id? => TalkPage(
            key: ValueKey('talk/${shown.host}/$id'),
            desk: desk,
            host: shown.host,
            id: id,
            documents: shown.documents,
            work: work,
            onOpen: navigation.go,
            asks: services.attention.inbox.asks,
            onAnswer: services.attention.inbox.answer,
            now: store.now,
          ),
          null => watch(shown),
        };
        // Another thread fades in, and so does the thread a new one's box
        // becomes.
        final page = FadeOnChange(on: (shown.talk, shown.id), child: open);
        if (split) return SplitFrame(list: list, page: page);
        if (bare) return page;
        if (threadsPage) {
          final compact = MediaQuery.sizeOf(context).width < Layout.narrow;
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              TopBarScope.maybeOf(context)?.bar(title: 'Threads') ??
                  TopBar(title: 'Threads', compact: compact),
              Expanded(child: list),
            ],
          );
        }
        return page;
      },
    );
  }
}
