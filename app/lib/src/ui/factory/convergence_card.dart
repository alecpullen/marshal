import '../../model/work_item_model.dart';
import '../kit/kit.dart';

/// The headline a stop on known findings is titled with (design C5), in the
/// bridge's own words where the model has them: an item whose rounds stopped
/// falling apart says something different from one that used them up.
///
/// The model builds every one of these decisions a generic ask title
/// ([failedAskTitle]); the card names the situation instead, because the
/// findings below it are only worth reading against the reason the bridge
/// stopped the work. The spelling is the model's, so the thread this card is
/// reached from names the same stop the same way.
String convergenceHeadline(String kind) => stopHeadline(kind) ?? failedAskTitle;

/// The trend of the rounds, as one line (design C5): the findings a repair has
/// to answer in each complete review under the current approval, oldest first,
/// as the model counted them. Null when the item has no such review yet, so
/// the card says nothing it cannot support.
///
/// The count is every finding but a nit, blocking included, which is what the
/// bridge's own reason says: the line must not read lower than what is open.
String? convergenceTrend(List<int> trend) {
  if (trend.isEmpty) return null;
  return 'Should-fix and blocking per review: ${trend.join(' → ')}';
}

/// What the card says when a review recorded nothing: a stop on findings whose
/// list this build could not read is still a stop, and an empty list is the
/// truth about it.
const noOpenFindings = 'The review recorded no findings';

/// The one primary answer a stop on known findings offers when the bridge
/// would take it (design C5).
const acceptLabel = 'Accept and mark ready';

/// What the acceptance's sheet asks the person for, and why it is required:
/// the findings stay open, and the reason is what the pull request carries.
const acceptSheetTitle = 'Accept the open findings?';
const acceptListsOnPullRequest =
    'The findings stay open, and they are listed on the pull request.';
const acceptReasonLabel = 'Reason';
const acceptReasonHint = 'Why these findings can ship';

/// Why an acceptance with nothing to say is drawn disabled: the bridge takes
/// a reason, and an empty one is not worth the round trip.
const acceptReasonRequired = 'An acceptance needs a reason';

/// The sheet an acceptance asks its reason in (design C5): the reason is
/// required, and the sheet states what the acceptance does with the findings
/// it leaves open.
///
/// It answers the reason the person typed, or null when they closed it without
/// accepting. A reason typed before is offered again, so a refusal by the
/// bridge never loses it.
class AcceptSheet extends StatefulWidget {
  const AcceptSheet({super.key, required this.findings, this.reason = ''});

  /// How many findings the acceptance leaves open, or 0 when this build could
  /// not read the review's list.
  final int findings;

  /// The reason the person typed before this sheet opened.
  final String reason;

  @override
  State<AcceptSheet> createState() => _AcceptSheetState();
}

class _AcceptSheetState extends State<AcceptSheet> {
  late final _reason = TextEditingController(text: widget.reason);

  @override
  void dispose() {
    _reason.dispose();
    super.dispose();
  }

  /// The reason, trimmed: what the command carries, and what decides whether
  /// the acceptance can be sent at all.
  String get _words => _reason.text.trim();

  void _accept() {
    if (_words.isEmpty) return;
    Navigator.maybePop(context, _words);
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final ready = _words.isNotEmpty;
    final findings = widget.findings;
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(acceptListsOnPullRequest, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s12),
        Field(
          label: acceptReasonLabel,
          controller: _reason,
          hint: acceptReasonHint,
          onChanged: (_) => setState(() {}),
          onSubmitted: (_) => _accept(),
        ),
        const SizedBox(height: Space.s12),
        Text(
          findings == 0
              ? 'No open findings were read for this stop.'
              : '$findings ${findings == 1 ? 'finding stays' : 'findings stay'} '
                    'open.',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s16),
        Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            _primary(ready),
            const SizedBox(width: Space.s8),
            Btn('Cancel', onTap: () => Navigator.maybePop(context)),
          ],
        ),
      ],
    );
  }

  /// The one primary action: drawn disabled, with its reason, until there are
  /// words to send (§7, §9).
  Widget _primary(bool ready) {
    final button = Btn.primary(acceptLabel, onTap: ready ? _accept : null);
    return ready ? button : Tip(message: acceptReasonRequired, child: button);
  }
}

/// The open findings a stopped item's card lists, and the trend of its rounds
/// (design C5).
///
/// It is a fact about the stop, not a control: the answers it is read against
/// are the ask card's own actions. Findings come in the model's order —
/// blocking, then should-fix, then nit — and the list keeps the first three in
/// view, with the rest behind one disclosure, because a review's tail is where
/// the nits are and a person deciding is reading the top of the list.
class ConvergenceFindings extends StatefulWidget {
  const ConvergenceFindings({super.key, required this.view});

  final ConvergenceView view;

  @override
  State<ConvergenceFindings> createState() => _ConvergenceFindingsState();
}

class _ConvergenceFindingsState extends State<ConvergenceFindings> {
  /// Whether the folded findings are open: the person asked for the rest.
  bool _all = false;

  @override
  void didUpdateWidget(ConvergenceFindings old) {
    super.didUpdateWidget(old);
    // A stop this build is reading again (a retry, a restack) starts from the
    // top of its list rather than on whatever was unfolded before. The parent
    // rebuilds the view on every build — a store notification, a keystroke — so
    // identity is not the test: what the list carries is.
    if (_stopOf(old.view) != _stopOf(widget.view)) _all = false;
  }

  /// What a view says about the stop, as one string: the findings it lists and
  /// the rounds behind them. Two views with the same signature are the same
  /// stop, however fresh the object.
  String _stopOf(ConvergenceView view) => [
    for (final finding in view.findings)
      '${finding.severity}\u0000${finding.title}\u0000${finding.path}',
    ...view.trend.map((count) => '#$count'),
  ].join('\n');

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final findings = widget.view.findings;
    final trend = convergenceTrend(widget.view.trend);
    // Every finding a repair has to answer stays in view: a person deciding
    // readiness must be able to read the blocking and should-fix ones. The nits
    // are a review's tail, so the ones past the third fold behind one disclosure
    // (design C5).
    final nits = findings.where((finding) => finding.severity == 'nit').length;
    final foldable = nits > 3 ? nits - 3 : 0;
    final folded = !_all && foldable > 0;
    final shown = findings.length - foldable;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (trend != null) ...[
          Text(trend, style: e.monoSmall.tint(e.muted)),
          const SizedBox(height: Space.s8),
        ],
        if (findings.isEmpty)
          Text(noOpenFindings, style: e.small.tint(e.muted))
        else
          Box.flush(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                for (final (index, finding) in findings.indexed)
                  if (!folded || index < shown) ...[
                    if (index > 0) const Hairline(),
                    Padding(
                      padding: const EdgeInsets.symmetric(
                        horizontal: Space.s16,
                        vertical: Space.s8,
                      ),
                      child: _finding(e, finding),
                    ),
                  ],
              ],
            ),
          ),
        if (foldable > 0) ...[
          const SizedBox(height: Space.s8),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              _all
                  ? 'Show fewer nits'
                  : 'Show $foldable more ${foldable == 1 ? 'nit' : 'nits'}',
              onTap: () => setState(() => _all = !_all),
            ),
          ),
        ],
      ],
    );
  }

  /// One finding: its title, the file it names in `mono` (§3: paths are mono),
  /// and the severity the reviewer stated when the bridge capped it.
  Widget _finding(Ember e, ConvergenceFinding finding) => Column(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      Text(finding.title, style: e.bodyStrong),
      if (finding.path.isNotEmpty) ...[
        const SizedBox(height: Space.s2),
        Text(finding.path, style: e.monoSmall.tint(e.muted)),
      ],
      if (finding.detail.isNotEmpty) ...[
        const SizedBox(height: Space.s2),
        Text(finding.detail, style: e.small.tint(e.muted)),
      ],
    ],
  );
}
