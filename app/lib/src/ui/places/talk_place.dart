import '../../model/place.dart';
import '../../model/talk_desk.dart';
import '../kit/kit.dart';
import '../marshal/talk_items.dart';
import '../marshal/talk_list.dart';
import '../marshal/talk_page.dart';
import '../scope/studio_scope.dart';
import '../shell/shell.dart' show PlaceNavigation;

/// Where the Marshal page's last open entry is kept on this device.
const talkLastOpenKey = 'marshal-last';

/// The Marshal page (marshal-threads T11, T14): the list, beside the thread or
/// Factory watch that is open. A window without room for both draws the list
/// for the bare place, as a phone opens on it.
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
      place.draft == null;

  @override
  Widget build(BuildContext context) {
    final services = StudioScope.of(context);
    final preferences = services.preferences;
    final store = services.fleet.store;
    return LayoutBuilder(
      builder: (context, box) {
        final split = SplitFrame.fits(box.maxWidth);
        var shown = place;
        if (_bare(place) && split) {
          final last = preferences.readPreference?.call(talkLastOpenKey);
          if (last != null && last.startsWith('/marshal')) {
            shown = parsePlace(last);
          }
        }
        if (!_bare(shown) && shown.draft == null) {
          preferences.writePreference?.call(
            talkLastOpenKey,
            formatPlace(shown),
          );
        }
        final watchHost = shown.host != null && shown.talk == null
            ? shown.host!
            : navigation.host ?? store.hosts.firstOrNull?.name ?? '';
        final list = TalkList(
          desk: desk,
          place: shown,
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
        if (!_bare(shown)) return page;
        final compact = MediaQuery.sizeOf(context).width < Layout.narrow;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            TopBarScope.maybeOf(context)?.bar(title: 'Marshal') ??
                TopBar(title: 'Marshal', compact: compact),
            Expanded(child: list),
          ],
        );
      },
    );
  }
}
