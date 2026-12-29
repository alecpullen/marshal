import '../../model/place.dart';
import '../../model/talk_desk.dart';
import '../kit/kit.dart';
import '../marshal/talk_items.dart';
import '../marshal/talk_list.dart';
import '../marshal/talk_page.dart';
import '../scope/studio_scope.dart';
import '../shell/shell.dart' show PlaceNavigation;

/// The Marshal page (marshal-threads T11, marshal-page P1 to P5): the list,
/// beside the thread, Factory watch or new thread that is open. A window
/// without room for both draws the list alone at [Place.threads], as a phone
/// opens on it. While the threads that decide what the bare place opens on are
/// still being read, the place is [Place.threads] too, and the list stands
/// beside the loading message where it has room.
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

  @override
  Widget build(BuildContext context) {
    final services = StudioScope.of(context);
    final store = services.fleet.store;
    return LayoutBuilder(
      builder: (context, box) {
        final split = SplitFrame.fits(box.maxWidth);
        final threadsPage = place.threadList;
        final watchHost =
            place.host != null && place.talk == null && !threadsPage
            ? place.host!
            : navigation.host ?? store.hosts.firstOrNull?.name ?? '';
        final inbox = services.attention.inbox;
        final list = ListenableBuilder(
          listenable: inbox,
          builder: (context, _) => TalkList(
            desk: desk,
            place: place,
            now: store.now,
            watchHost: watchHost,
            onOpen: navigation.go,
            onWarm: services.fleet.warm,
            asks: inbox.asks,
            onAnswer: inbox.answer,
            watchedItems: services.factory.factory
                ?.items(host: watchHost)
                .where((i) => i.state != 'closed' && i.state != 'discarded')
                .length,
          ),
        );
        if (threadsPage) {
          // The list is the page on a phone. Where it stands beside what opens
          // there, it opens on what the bare place opens on (marshal-page P1
          // to P4); while those threads are still being read, it says so.
          if (split) {
            final replace = navigation.replace;
            final next = replace == null ? null : desk.returning.destination();
            if (replace != null && next != null) {
              WidgetsBinding.instance.addPostFrameCallback((_) {
                if (place == const Place.threads()) replace(next);
              });
              return const SizedBox.shrink();
            }
            return SplitFrame(
              list: list,
              page: const Padding(
                padding: EdgeInsets.all(Layout.pageSide),
                child: StateMessage.loading(),
              ),
            );
          }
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
        final Widget open = switch (place.talk) {
          '' => NewTalkPage(desk: desk, onOpen: navigation.go),
          final id? => TalkPage(
            key: ValueKey('talk/${place.host}/$id'),
            desk: desk,
            host: place.host,
            id: id,
            documents: place.documents,
            work: work,
            onOpen: navigation.go,
            asks: services.attention.inbox.asks,
            onAnswer: services.attention.inbox.answer,
            now: store.now,
          ),
          null => watch(place),
        };
        // Another thread fades in, and so does the thread a new one's box
        // becomes.
        final page = FadeOnChange(on: (place.talk, place.id), child: open);
        if (split) return SplitFrame(list: list, page: page);
        return page;
      },
    );
  }
}
