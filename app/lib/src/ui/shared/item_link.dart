import '../../model/place.dart';
import '../kit/kit.dart';

/// Where a link to the work item [id] on [host] goes (studio-work-layout W6):
/// Work with that item open. A phone keeps the item's own page.
Place itemLink(BuildContext context, String host, String id) =>
    MediaQuery.sizeOf(context).width < Layout.narrow
    ? Place(PlaceKind.thread, host: host, id: id)
    : Place.work(host: host, id: id);
