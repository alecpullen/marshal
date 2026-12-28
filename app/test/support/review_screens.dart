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
}) => DraftReviewScreen(
  draft: DraftOnReview(
    id: 'wo-9',
    title: 'Search finds names with and without accents',
    meta: 'From a conversation · shop · 3h ago',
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
  onBack: () {},
  position: 1,
  count: 3,
  onNext: () {},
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
);
