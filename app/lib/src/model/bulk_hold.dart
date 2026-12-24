/// Holding or releasing several items at once: each item answers for itself
/// (W4).
library;

import 'fleet_store.dart' show describeFailure;

/// What became of one item of a bulk hold or release.
typedef BulkHoldResult = ({String host, String itemID, String? failure});

/// Runs [act] for each item, one at a time and in list order, and answers for
/// each. One failure does not stop the rest.
Future<List<BulkHoldResult>> holdEach(
  List<({String host, String itemID})> items,
  Future<void> Function(String host, String itemID) act,
) async {
  final results = <BulkHoldResult>[];
  for (final item in items) {
    try {
      await act(item.host, item.itemID);
      results.add((host: item.host, itemID: item.itemID, failure: null));
    } catch (error) {
      results.add((
        host: item.host,
        itemID: item.itemID,
        failure: describeFailure(error),
      ));
    }
  }
  return results;
}
