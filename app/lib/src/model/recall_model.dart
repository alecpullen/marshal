import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';

/// The recall routes' wire types as the UI names them. `ui/` reads `model/`
/// and never reaches into `client/` (test/boundary_test.dart), so the types
/// the Recall panel draws are re-exported here rather than imported there.
export '../client/contract.g.dart'
    show
        RecallContextResponse,
        RecallHit,
        RecallQuoteResponse,
        RecallRef,
        RecallResponse,
        RecallSnippet,
        RecallTurn;

/// What the Recall panel asks the bridge: the three recall routes bound to
/// one session. The thread screen supplies them from its `BridgeClient`, so
/// the panel holds no client and never sends a prompt.
@immutable
class RecallSource {
  const RecallSource({
    required this.search,
    required this.inspect,
    required this.quote,
  });

  /// GET /api/sessions/{id}/recall: one literal phrase, or the next page
  /// after [cursor].
  final Future<RecallResponse> Function(String query, String? cursor) search;

  /// POST /api/sessions/{id}/recall/context: the matching turn and its
  /// eligible neighbours, or five more on [loadMore] ("before" or "after").
  final Future<RecallContextResponse> Function(
    RecallRef ref,
    String? loadMore,
  ) inspect;

  /// POST /api/sessions/{id}/recall/quote: the whole new draft text, the
  /// cited turns appended to [existingDraft].
  final Future<RecallQuoteResponse> Function(
    List<RecallRef> refs,
    String existingDraft,
  ) quote;
}

/// What a fixture seeds the panel with, without a bridge: the screens in
/// test/support/screens.dart build each state from one.
@immutable
class RecallFixture {
  const RecallFixture({
    this.query = '',
    this.hits = const [],
    this.unavailable = const [],
    this.nextCursor,
    this.loading = false,
    this.failure,
    this.inspection,
    this.quoteFailure,
  });

  /// The phrase already in the search field.
  final String query;

  /// The results a search already returned.
  final List<RecallHit> hits;

  /// The corpora the search could not read ("live", "archived").
  final List<String> unavailable;

  /// The page cursor the last search returned.
  final String? nextCursor;

  /// A search still in flight.
  final bool loading;

  /// A search that failed: no corpus was readable.
  final String? failure;

  /// The matching turn and its neighbours, already inspected.
  final RecallContextResponse? inspection;

  /// A quote the bridge refused: the failure line shows, the draft stays.
  final String? quoteFailure;
}
