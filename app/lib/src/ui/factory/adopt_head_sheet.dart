import '../../model/work_item_model.dart' show adoptHeadLabel;
import '../kit/kit.dart';
import 'reason_sheet.dart';

/// What the adoption's sheet asks, and what sending it does: the head the pull
/// request stands on now becomes the item's own work, and the factory reads it
/// again. The reason is what the journal keeps beside the old head.
const adoptHeadSheetTitle = 'Adopt the pull request’s head?';
const adoptHeadExplains =
    'The head the pull request stands on now becomes the item’s own work, and '
    'its checks and review are read again.';
const adoptHeadReasonHint = 'How you resolved the conflict by hand';

/// Why an adoption with nothing to say is drawn disabled: the bridge takes the
/// person's reason, and an empty one is not worth the round trip.
const adoptHeadReasonRequired = 'An adoption needs a reason';

/// The sheet an adoption asks its reason in (web/bridge/factory_adopt_head.go).
///
/// It is the acceptance's sheet (`convergence_card.dart`, design C5) with the
/// adoption's own words: the reason is required, and it is offered again when
/// the bridge refuses, so deciding twice costs no retyping.
class AdoptHeadSheet extends StatelessWidget {
  const AdoptHeadSheet({super.key, this.reason = ''});

  /// The reason the person typed before this sheet opened.
  final String reason;

  @override
  Widget build(BuildContext context) => ReasonSheet(
    intro: adoptHeadExplains,
    hint: adoptHeadReasonHint,
    primary: adoptHeadLabel,
    required: adoptHeadReasonRequired,
    reason: reason,
  );
}
