import 'package:flutter/widgets.dart';

import 'package:marshal_app/src/model/crew_choices.dart';
import 'package:marshal_app/src/ui/factory/draft_review_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

/// The review page as the enforcement tests and the pictures draw it.

const reviewPools = FactoryOverviewRole(
  kind: 'pool',
  name: 'By priority',
  routes: ['openscale/deepseek-v4.1-flash', 'ollama/deepseek-v4.1-flash'],
  projectDefault: true,
);

const reviewCrew = FactoryOverviewCrew(
  implementer: reviewPools,
  reviewer: reviewPools,
  canChange: true,
);

/// A builder that cannot run now.
const reviewStuckCrew = FactoryOverviewCrew(
  implementer: FactoryOverviewRole(
    kind: 'agent',
    name: 'cursor',
    chosenByPerson: true,
  ),
  reviewer: reviewPools,
  canChange: true,
  problem: 'cursor is not signed in on this host',
  problemField: 'config.implementerRouting',
);

const reviewChoices = CrewChoices(
  pools: [
    CrewPool('By priority', [
      'openscale/deepseek-v4.1-flash',
      'ollama/deepseek-v4.1-flash',
    ]),
    CrewPool('Night lanes', []),
  ],
  providers: {'openscale', 'ollama'},
  models: [
    ModelChoice(
      ref: 'openscale/deepseek-v4.1-flash',
      provider: 'openscale',
      model: 'deepseek-v4.1-flash',
      thinkingLevels: ['low', 'medium', 'high'],
    ),
  ],
  agents: {},
);

const _plan = '''
## Task 1: compare names without accents

Fold accents when a product name or description is indexed and when a search is
read, so "cafe" finds "Café crème".

## Task 2: rebuild the search index

Rebuild it once after the update.
''';

Widget reviewScreen({
  StateKind? state,
  FactoryOverviewCrew? crew = reviewCrew,
  String? tab,
  bool picker = false,
  String? refusal,
  String? blocked,
  bool conversation = true,
  Future<void> Function()? onApprove,
  Future<void> Function(FactoryCrewCommand command)? onChoose,
}) => _ReviewSheetFrame(
  // The header draws steps whenever the state still has a draft on screen:
  // only the states that show no draft at all are offered none.
  steps: switch (state) {
    StateKind.empty || StateKind.unavailable || StateKind.unauthorized => null,
    _ => DraftReviewSteps(position: 1, count: 3, onNext: () {}),
  },
  child: DraftReviewScreen(
    draft: DraftOnReview(
      id: 'wo-9',
      title: 'Search finds names with and without accents',
      meta: 'From a thread · shop · 3h ago',
      plan: _plan,
      spec: '# Search\n\nTwo spellings of one name are the same name.\n',
      crew: crew,
      tasks: 2,
      planCheck: const PlanCheckWords('Every name it uses was found'),
    ),
    state: state,
    host: 'local',
    failure: state == null ? null : 'The daemon did not answer.',
    staleAge: '4m',
    onRetry: () {},
    onClose: () {},
    onApprove: onApprove ?? () async {},
    approveBlocked: blocked,
    onAskForChange: () {},
    onNotNow: () {},
    onDiscard: (_, _) async {},
    choices: () async => reviewChoices,
    onChooseCrew: onChoose ?? (_) async {},
    togetherLabel: 'Approve 3 drafts together',
    onTogether: () {},
    conversation: conversation
        ? (context) => const Center(child: Text('The conversation'))
        : null,
    initialTab: tab,
    pickerOpen: picker,
    refusal: refusal,
  ),
);

/// The review as the sheet draws it: the sheet's own frame at the window's
/// size, over a stand-in page dimmed by the scrim, so the pictures show what a
/// person sees.
class _ReviewSheetFrame extends StatelessWidget {
  const _ReviewSheetFrame({required this.steps, required this.child});

  final DraftReviewSteps? steps;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return LayoutBuilder(
      builder: (context, box) {
        final narrow = box.maxWidth < Layout.narrow;
        final gap = narrow ? 0.0 : Space.s24;
        final width = narrow
            ? box.maxWidth
            : (box.maxWidth - 2 * gap).clamp(0.0, Layout.reviewSheet);
        final height = narrow
            ? box.maxHeight - Space.s32
            : box.maxHeight - 2 * gap;
        return Stack(
          children: [
            const Positioned.fill(
              child: IgnorePointer(child: _ReviewBackdrop()),
            ),
            Positioned.fill(child: ColoredBox(color: e.scrim)),
            Align(
              alignment: narrow ? Alignment.bottomCenter : Alignment.center,
              child: SizedBox(
                width: width,
                height: height,
                child: DecoratedBox(
                  decoration: BoxDecoration(
                    color: e.bg,
                    border: Border.all(color: e.border, width: Sizes.border),
                    borderRadius: BorderRadius.circular(Radii.panel),
                  ),
                  child: ClipRRect(
                    borderRadius: BorderRadius.circular(Radii.panel),
                    child: DefaultTextStyle(
                      style: e.body,
                      child: Sheet(
                        title: draftReviewTitle,
                        headerTrailing: steps,
                        scrollable: false,
                        fullHeightNarrow: true,
                        fullHeightWide: true,
                        maxWidth: Layout.reviewSheet,
                        child: child,
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ],
        );
      },
    );
  }
}

/// The page behind the review sheet in the pictures: enough to see the sheet
/// sits over something the scrim dims.
class _ReviewBackdrop extends StatelessWidget {
  const _ReviewBackdrop();

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.all(Space.s24),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text('Work', style: e.heading),
          const SizedBox(height: Space.s16),
          for (final line in const [
            'Quiet capture mode',
            'Retry the flaky check',
            'Search finds names with and without accents',
          ]) ...[
            Text(line, style: e.bodyStrong),
            const SizedBox(height: Space.s4),
            Text('Needs you · local', style: e.small.tint(e.muted)),
            const SizedBox(height: Space.s16),
          ],
        ],
      ),
    );
  }
}
