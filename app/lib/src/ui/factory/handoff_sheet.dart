import 'dart:async';

import '../../model/drafts_model.dart';
import '../../model/expected_checks.dart';
import '../../model/factory_priority.dart';
import '../../model/handoff_choices.dart';
import '../../model/handoff_model.dart';
import '../../model/model_choices.dart';
import '../automations/confirm_action.dart';
import '../kit/kit.dart';
import 'draft_conflict.dart';
import 'priority_control.dart';

/// What a review answered when its sheet closed.
sealed class HandoffAnswer {
  const HandoffAnswer();
}

/// Approving created this item.
final class HandoffCreated extends HandoffAnswer {
  const HandoffCreated(this.id);

  final String id;
}

/// The person chose to hand the same plan off without files, because the
/// bridge refused the ones it carried: its target branch had moved past the
/// commit they were changed against (`contract.PlanBaseMoved`). The sheet that
/// opened the review is the one that can freeze the plan again with none.
final class HandoffWithoutFiles extends HandoffAnswer {
  const HandoffWithoutFiles();
}

/// Shows the handoff review (F6 decision 8) and returns the item it created,
/// if approving created one.
///
/// One sheet, fields in the order the plan states them, each marked as
/// inherited from the project or overridden here, and one primary action that
/// is disabled — with a tooltip saying why — while a blocker stands.
Future<String?> showHandoffSheet(
  BuildContext context,
  HandoffModel model,
) async {
  final answer = await Sheet.show<HandoffAnswer>(context, handoffSheet(model));
  return answer is HandoffCreated ? answer.id : null;
}

/// The handoff review as the kit's `Sheet`, ready for `Sheet.show`.
///
/// [plansOffWithoutFiles] offers the way out of a refusal this sheet cannot
/// resolve by itself: a capture whose files the target branch has moved past
/// can still be handed off as documents alone, which is the sheet that owns
/// the plan's to do. The plan handoff sheet asks for it; a review that no plan
/// backs — the new-work dialog's, a working draft's — leaves it off.
///
/// [state] is the data state a fixture pumps the sheet in (§7); a sheet opened
/// for a person has none, and the model is what it says.
Sheet handoffSheet(
  HandoffModel model, {
  bool plansOffWithoutFiles = false,
  StateKind? state,
}) => Sheet(
  title: 'Hand to the factory',
  actions: [
    _ApproveAction(model: model),
    _CheckAgainAction(model: model),
    _CloseAction(model: model),
  ],
  child: HandoffForm(
    model: model,
    plansOffWithoutFiles: plansOffWithoutFiles,
    state: state,
  ),
);

/// Approves the review and closes it once there is something to open.
///
/// A refusal or an unknown outcome leaves the sheet where it is, so the person
/// reads the bridge's reason rather than a closed sheet that said nothing. The
/// last edit is written before the sheet goes: whoever opened the review
/// disposes its store when the sheet is gone, and a store disposed before the
/// flush lands would lose an edit.
Future<void> _approveAndClose(BuildContext context, HandoffModel model) async {
  // What approving produced: a created item, or the id a kept draft converted
  // into. The model's approvedItemID is that one question, so a caller never
  // has to know which route answered.
  await model.approve();
  final opened = model.approvedItemID;
  if (opened == null) return;
  await model.flush();
  if (context.mounted) Navigator.of(context).maybePop(HandoffCreated(opened));
}

/// The sheet's one primary action: creating the factory draft, disabled while
/// the model says what stops it, and saying that in its tooltip.
class _ApproveAction extends StatelessWidget {
  const _ApproveAction({required this.model});

  final HandoffModel model;

  @override
  Widget build(BuildContext context) => AnimatedBuilder(
    animation: model,
    builder: (context, _) => _build(context),
  );

  Widget _build(BuildContext context) {
    // An unknown outcome is settled by asking the bridge again, not by
    // creating: the primary would send the same request under a second label,
    // and two live controls for one replay invite a double press of what the
    // model treats as a deliberate retry. So the primary keeps its place and
    // is disabled, with the model's own words as the reason: a sheet whose
    // primary vanished would read as "there is nothing left to do", and the
    // review's own failure line already says where the conversion stands.
    // "Check again" is the one control that replays.
    if (model.conversionOutcome == DraftConversion.uncertain) {
      return Btn.primary(
        'Create the factory draft',
        reason:
            model.failure ??
            'The bridge has not said whether this became a work item. '
                'Check again settles it.',
      );
    }
    final blocker = model.blockers.isEmpty ? null : model.blockers.first;
    return Btn.primary(
      // Creating a factory item is not starting work: the item runs when it is
      // approved in the factory, so the label says what the request does.
      'Create the factory draft',
      onTap: blocker != null
          ? null
          : () => unawaited(_approveAndClose(context, model)),
      reason: blocker,
    );
  }
}

/// Asking the bridge again after an outcome it could not establish.
///
/// The same draft version replays its conversion, so pressing this can never
/// make a second item; it is offered only while the outcome is unknown.
class _CheckAgainAction extends StatelessWidget {
  const _CheckAgainAction({required this.model});

  final HandoffModel model;

  @override
  Widget build(BuildContext context) => AnimatedBuilder(
    animation: model,
    builder: (context, _) =>
        model.conversionOutcome == DraftConversion.uncertain
        ? Btn(
            'Check again',
            onTap: () => unawaited(_approveAndClose(context, model)),
          )
        : const SizedBox.shrink(),
  );
}

/// Leaving the review: "Keep as a draft" once the bridge holds one, and
/// "Cancel" when nothing has been written.
class _CloseAction extends StatelessWidget {
  const _CloseAction({required this.model});

  final HandoffModel model;

  @override
  Widget build(BuildContext context) => AnimatedBuilder(
    animation: model,
    builder: (context, _) => Btn(
      model.keepsDraft && model.drafts?.draft != null
          ? 'Keep as a draft'
          : 'Cancel',
      onTap: () async {
        await model.flush();
        if (context.mounted) Navigator.of(context).maybePop();
      },
    ),
  );
}

/// The sheet's body: every field in order, the blockers, the consequence, and
/// the failure the bridge last gave.
class HandoffForm extends StatefulWidget {
  const HandoffForm({
    super.key,
    required this.model,
    this.plansOffWithoutFiles = false,
    this.state,
  });

  final HandoffModel model;

  /// Offers the way out of a handoff its files were refused for: the same plan
  /// frozen again with none, which the sheet that owns the plan does.
  final bool plansOffWithoutFiles;

  /// The data state a fixture pumps this sheet in (§7). Null is the sheet a
  /// person opened, which says what its model says.
  final StateKind? state;

  @override
  State<HandoffForm> createState() => _HandoffFormState();
}

class _HandoffFormState extends State<HandoffForm> {
  late final Map<String, TextEditingController> _controllers = {
    for (final field in const [HandoffField.branch, HandoffField.checks])
      field: TextEditingController(text: _text(field)),
    HandoffField.rounds: TextEditingController(
      text: '${widget.model.valueOf(HandoffField.rounds)}',
    ),
  };

  /// One assertion controller per criterion, created and disposed as criteria
  /// are added and removed.
  final Map<String, TextEditingController> _criterionControllers = {};

  void _syncCriterionControllers() {
    final criteria = widget.model.acceptanceCriteria;
    final ids = {for (final criterion in criteria) criterion.id};
    for (final id in _criterionControllers.keys.toList(growable: false)) {
      if (!ids.contains(id)) _criterionControllers.remove(id)?.dispose();
    }
    for (final criterion in criteria) {
      final existing = _criterionControllers[criterion.id];
      if (existing == null) {
        _criterionControllers[criterion.id] = TextEditingController(
          text: criterion.assertion,
        );
      } else if (existing.text != criterion.assertion) {
        existing.text = criterion.assertion;
      }
    }
  }

  /// The text a field's controller holds.
  ///
  /// The expected checks are shown as the person typed them — text the parser
  /// refuses included — rather than as the checks that happened to parse.
  String _text(String field) {
    if (field == HandoffField.checks) return widget.model.checksText;
    final value = widget.model.valueOf(field);
    if (value is List<ExpectedCheck>) return formatExpectedChecks(value);
    return '$value';
  }

  /// Whether the store refuses writes, so the fields must not take them.
  ///
  /// A draft the bridge holds as `converting` or `converted`, or one deleted
  /// elsewhere, takes no write: text typed into it could never be stored, and
  /// converting would freeze the version from before it. Leaving the controls
  /// live would let the form hold edits nothing can save — so they are locked,
  /// and [DraftPersistenceLine] above says which state and why.
  bool get _locked =>
      widget.model.keepsDraft && widget.model.drafts?.editable == false;

  @override
  void initState() {
    super.initState();
    _syncCriterionControllers();
    widget.model.addListener(_changed);
    // The settings a review is bound to move without this page reloading, so
    // the version is read here and read again at approval: an approval that
    // would freeze settings nobody read is a conflict, not a failure.
    unawaited(widget.model.checkSettings());
  }

  @override
  void dispose() {
    // The sheet flushes before it pops (see _approveAndClose and
    // _CloseAction), so the last edit is written while the store is still
    // alive; nothing is written from here, where nobody could wait for it.
    widget.model.removeListener(_changed);
    for (final controller in _controllers.values) {
      controller.dispose();
    }
    for (final controller in _criterionControllers.values) {
      controller.dispose();
    }
    super.dispose();
  }

  void _changed() {
    if (!mounted) return;
    // A reset puts the project's value back, and the field follows it.
    for (final entry in _controllers.entries) {
      final next = _text(entry.key);
      if (entry.value.text != next) entry.value.text = next;
    }
    _syncCriterionControllers();
    setState(() {});
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final model = widget.model;
    final state = widget.state;
    if (state != null && state != StateKind.stale) {
      return _stateMessage(state);
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (state == StateKind.stale) ...[
          _staleNote(),
          const SizedBox(height: Space.s16),
        ],
        Text('Scope', style: e.strong),
        const SizedBox(height: Space.s4),
        Text(
          model.title.trim().isEmpty ? 'Untitled work' : model.title.trim(),
          style: e.body,
        ),
        const SizedBox(height: Space.s4),
        Text(_planSummary(model), style: e.small.tint(e.muted)),
        if (model.keepsDraft && model.drafts != null) ...[
          const SizedBox(height: Space.s8),
          // Where the draft stands: whether another device sees this text, and
          // that a review which is never approved is still kept.
          DraftPersistenceLine(drafts: model.drafts!),
        ],
        const SizedBox(height: Space.s16),
        _evidence(context, model),
        if (model.keepsDraft && model.drafts != null) ...[
          const SizedBox(height: Space.s16),
          // A save the bridge refused: both versions, and the choice between
          // them. Taking theirs replaces the form with what the bridge holds.
          DraftConflictBar(
            drafts: model.drafts!,
            onDecision: (choice) {
              switch (choice) {
                case DraftConflictDecision.takeTheirs:
                  // Only taking theirs replaces the form: it is the version
                  // that won, and leaving the person's overrides in place
                  // would keep showing values the bridge no longer holds and
                  // write them back on the next autosave.
                  final content = model.drafts!.draft?.content;
                  if (content != null) model.restore(content);
                case DraftConflictDecision.discard:
                  // The local work is gone and the draft behind it was deleted
                  // elsewhere: there is nothing left to review, and a form left
                  // on screen would look editable while every write to it is
                  // refused.
                  Navigator.of(context).maybePop();
                case DraftConflictDecision.keepMine:
                case DraftConflictDecision.saveAsNew:
                  // The form already shows the version that was kept, so it
                  // needs no restoring.
                  break;
              }
            },
          ),
        ],
        const SizedBox(height: Space.s16),
        Box.flush(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              for (final (index, field) in _fields(context).entries.indexed)
                _row(context, field.key, field.value, first: index == 0),
              _priorityRow(context),
            ],
          ),
        ),
        const SizedBox(height: Space.s16),
        _criteriaSection(context),
        if (model.blockers.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Label('What stops approval', count: model.blockers.length),
          const SizedBox(height: Space.s4),
          for (final blocker in model.blockers)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s2),
              child: Text(blocker, style: e.small.tint(e.err)),
            ),
        ],
        const SizedBox(height: Space.s12),
        Label('What creating the draft does'),
        const SizedBox(height: Space.s4),
        Text(model.consequence, style: e.body),
        if (model.failure != null &&
            rowOfField(model.failureField) == null) ...[
          const SizedBox(height: Space.s8),
          Text(model.failure!, style: e.small.tint(e.err)),
          if (widget.plansOffWithoutFiles && _baseMoved(model)) ...[
            const SizedBox(height: Space.s8),
            Align(
              alignment: Alignment.centerLeft,
              child: Builder(
                builder: (context) => Btn(
                  // The bridge's own refusal names this way out, and the sheet
                  // that owns the plan is the one that can take it: the same
                  // text, frozen again with no files.
                  'Hand off without files',
                  onTap: () =>
                      Navigator.of(context)
                          .maybePop(const HandoffWithoutFiles()),
                ),
              ),
            ),
          ],
        ],
        if (model.keepsDraft && model.drafts?.draft != null) ...[
          const SizedBox(height: Space.s12),
          _DiscardDraft(model: model),
        ],
      ],
    );
  }

  /// Whether this review's refusal is the bridge refusing its files because
  /// the target branch has moved past the commit they were changed against
  /// (`contract.PlanBaseMoved`), which it sends with those words.
  ///
  /// The model keeps the bridge's sentence rather than the code beside it, so
  /// the sentence is what is read here. It is pinned by the bridge's own test
  /// (`TestAFilesHandoffOnAMovedBranchIsRefused`), and it names this way out.
  static bool _baseMoved(HandoffModel model) =>
      model.editSnapshot != null &&
      (model.failure ?? '').contains('hand off the plan without files');

  /// What the capture froze, or the plan an unbound review will send: the
  /// evidence the person is reviewing, taken from the capture alone (the sheet
  /// edits no evidence and selects no files).
  Widget _evidence(BuildContext context, HandoffModel model) {
    final e = Ember.of(context);
    final snapshot = model.reviewedSnapshot;
    final plan = model.planToSend.trim();
    final spec = model.specToSend.trim();
    // The text that travels, shown rather than described: a sentence promising
    // "the plan text shown here" is false if the plan text is never drawn.
    final documents = Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (plan.isEmpty)
          Text('No plan text to send.', style: e.small.tint(e.muted))
        else
          OutputBlock(text: plan),
        if (spec.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text('Specification', style: e.bodyStrong),
          const SizedBox(height: Space.s4),
          OutputBlock(text: spec),
        ],
      ],
    );
    if (!model.boundToSnapshot || snapshot == null) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Label('What will be sent'),
          const SizedBox(height: Space.s4),
          Text(
            'No capture is bound to this review, so this plan text is what the '
            'factory is sent.',
            style: e.small.tint(e.muted),
          ),
          const SizedBox(height: Space.s8),
          documents,
        ],
      );
    }
    final files = snapshot.files;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Label('The frozen capture', count: files.isEmpty ? null : files.length),
        const SizedBox(height: Space.s4),
        Text(
          'Snapshot ${_short(snapshot.id)} · digest ${_short(snapshot.sha256)}',
          style: e.monoSmall.tint(e.muted),
        ),
        const SizedBox(height: Space.s2),
        Text(
          'Base commit ${_short(snapshot.baseCommit)}',
          style: e.monoSmall.tint(e.muted),
        ),
        const SizedBox(height: Space.s8),
        Label('The plan'),
        const SizedBox(height: Space.s4),
        documents,
        const SizedBox(height: Space.s8),
        if (files.isEmpty)
          Text(
            'No files selected: this capture froze the documents only.',
            style: e.small.tint(e.muted),
          )
        else
          for (final file in files) ...[
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s6),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  // A path is an identifier, so it is set in mono (§3).
                  Text(file.path, style: e.monoSmall),
                  const SizedBox(height: Space.s2),
                  Text(
                    _operationWords(file.operation),
                    style: e.small.tint(e.muted),
                  ),
                  const SizedBox(height: Space.s4),
                  OutputBlock(
                    text: file.diff.isEmpty
                        ? 'No difference recorded for this file.'
                        : file.diff,
                  ),
                ],
              ),
            ),
          ],
        if (snapshot.rejected.isNotEmpty) ...[
          const SizedBox(height: Space.s6),
          Label('Not captured', count: snapshot.rejected.length),
          const SizedBox(height: Space.s4),
          for (final rejected in snapshot.rejected)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s4),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(rejected.path, style: e.monoSmall),
                  const SizedBox(height: Space.s2),
                  Text(rejected.reason, style: e.small.tint(e.muted)),
                ],
              ),
            ),
        ],
        const SizedBox(height: Space.s6),
        Text(
          'The draft is built from these frozen bytes: the bridge rewrites the '
          'plan and the specification from the capture and checks every file '
          'against its recorded hash. Changing the evidence needs a fresh '
          'capture.',
          style: e.small.tint(e.muted),
        ),
      ],
    );
  }

  /// A captured file's operation in the sheet's words.
  static String _operationWords(String operation) => switch (operation) {
    'create' => 'Created',
    'modify' => 'Modified',
    'delete' => 'Deleted',
    _ => operation.isEmpty ? 'Captured' : operation,
  };

  /// An id, a digest or a commit, short enough for one line.
  static String _short(String value) =>
      value.length <= 8 ? value : value.substring(0, 8);

  /// The fields the sheet states itself: the scope is drawn above, and each of
  /// the rest is a control the person can change — the repository and both
  /// passes' models and thinking levels from what the host offers, the branch
  /// and the allowance typed.
  ///
  /// A host that defines implementer pools offers one here (factory provider
  /// pools design): a selected pool chooses the implementer's route at each
  /// admitted turn, so the model controls are replaced by the routes the pool
  /// will try in order. A bridge that omits pool support draws neither the
  /// pool row nor the pool's routes, and the model row stays as it was.
  Map<String, Widget> _fields(BuildContext context) {
    final model = widget.model;
    final pools = model.choices.providerPools;
    final pooled = model.implementerPool.isNotEmpty;
    return {
      HandoffField.repository: _repositories(),
      HandoffField.branch: _field(HandoffField.branch, hint: 'main'),
      HandoffField.environment: _environment(),
      if (pools.isNotEmpty) HandoffField.implementerPool: _poolField(),
      HandoffField.implementer: pooled
          ? _poolRoutes(context)
          : _modelField(HandoffField.implementer),
      if (!pooled)
        HandoffField.implementerThinking: _thinkingField(
          HandoffField.implementer,
          HandoffField.implementerThinking,
        ),
      HandoffField.reviewer: _modelField(HandoffField.reviewer),
      HandoffField.reviewerThinking: _thinkingField(
        HandoffField.reviewer,
        HandoffField.reviewerThinking,
      ),
      HandoffField.checks: _checksField(context),
      HandoffField.rounds: _field(HandoffField.rounds, hint: '3'),
      HandoffField.ocr: _ocrField(context),
    };
  }

  /// The host's implementer pools, as a menu: each offers its name and, under
  /// it, the ordered routes it will try, the primary first and the overflow
  /// after it.
  ///
  /// "No pool" leaves the implementer on the model chosen below it, which is
  /// what a host that defines no pool always did.
  Widget _poolField() {
    final choices = widget.model.choices;
    return _menu(HandoffField.implementerPool, [
      MenuChoice(
        'No pool — choose a model',
        'The implementer runs on the model below',
        onSelect: () => widget.model.set(HandoffField.implementerPool, ''),
      ),
      for (final pool in choices.providerPools)
        MenuChoice(
          pool.name,
          pool.routes.isEmpty
              ? 'This pool has no routes'
              : 'Then: ${poolRoutesWords(pool.routes)}',
          onSelect: () =>
              widget.model.set(HandoffField.implementerPool, pool.name),
        ),
    ]);
  }

  /// The routes a selected pool will try, in order: the sheet names them
  /// rather than offering a model menu the pool would ignore.
  Widget _poolRoutes(BuildContext context) {
    final e = Ember.of(context);
    final model = widget.model;
    final pool = model.choices.pool(model.implementerPool);
    final routes = pool?.routes ?? const [];
    if (routes.isEmpty) {
      return Text(
        'The host defines no routes for ${model.implementerPool}.',
        style: e.small.tint(e.err),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          'The pool chooses the first route with room: the primary first, '
          'then the overflow.',
          style: e.small.tint(e.muted),
        ),
        for (final route in routes) ...[
          const SizedBox(height: Space.s4),
          Text(poolRouteWords(route), style: e.body),
        ],
      ],
    );
  }

  /// The Open Code Review destination this handoff would send the change to
  /// (factory OCR D1-D4): the project's choice, shown with what leaves the
  /// machine before the person approves. The sheet states it rather than
  /// choosing it: a project names a profile, the host resolves the
  /// destination, and a working draft carries no OCR setting of its own.
  Widget _ocrField(BuildContext context) {
    final e = Ember.of(context);
    final model = widget.model;
    final profile = model.ocrProfile;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(model.words(HandoffField.ocr), style: e.body),
        if (profile != null && profile.usable) ...[
          const SizedBox(height: Space.s4),
          Text(
            'Sends the change to ${profile.origin} with ${profile.model}',
            style: e.small.tint(e.muted),
          ),
        ],
        if (model.ocrDisclosure.isNotEmpty) ...[
          const SizedBox(height: Space.s4),
          Text(model.ocrDisclosure, style: e.small.tint(e.muted)),
        ],
      ],
    );
  }

  /// The structured acceptance criteria (design D4): each row shows the
  /// criterion's assertion and the host-advertised profile, stable case and
  /// mode it selects. A host with no profile declaring a case says so instead
  /// of offering a button that can add nothing.
  Widget _criteriaSection(BuildContext context) {
    final e = Ember.of(context);
    final model = widget.model;
    final criteria = model.acceptanceCriteria;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Expanded(
              child: Label(
                'Acceptance criteria',
                count: criteria.isEmpty ? null : criteria.length,
              ),
            ),
            if (model.canAddCriterion)
              Btn(
                'Add criterion',
                onTap: _locked ? null : model.addCriterion,
                reason: _locked ? 'This draft can no longer be changed' : null,
              ),
          ],
        ),
        const SizedBox(height: Space.s4),
        if (criteria.isEmpty)
          Text(
            'No structured criteria: this plan stays prose-only. A profile the '
            'host advertises can add one.',
            style: e.small.tint(e.muted),
          )
        else ...[
          Text(
            'Observe records evidence only; required must pass before the work '
            'is ready. A criterion names a host profile, one of its cases and '
            'a mode.',
            style: e.small.tint(e.muted),
          ),
          const SizedBox(height: Space.s8),
          for (final criterion in criteria) ...[
            _criterionCard(context, criterion),
            const SizedBox(height: Space.s8),
          ],
        ],
      ],
    );
  }

  Widget _criterionCard(
    BuildContext context,
    FactoryAcceptanceCriterion criterion,
  ) {
    final e = Ember.of(context);
    final model = widget.model;
    final profile = model.profileNamed(criterion.profile);
    final cases = profile?.cases ?? const <String>[];
    return Box.flush(
      child: Padding(
        padding: const EdgeInsets.all(Space.s12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Field(
              label: 'Assertion',
              controller: _criterionControllers[criterion.id],
              hint: 'What must be observably true',
              enabled: !_locked,
              onChanged: (text) =>
                  model.updateCriterion(criterion.id, assertion: text),
            ),
            const SizedBox(height: Space.s8),
            Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                _criterionMenu(context, 'Profile: ${criterion.profile}', [
                  for (final choice in model.verificationProfiles)
                    MenuChoice(
                      choice.name,
                      choice.available
                          ? '${(choice.cases ?? const <String>[]).length} '
                                '${(choice.cases ?? const <String>[]).length == 1 ? 'case' : 'cases'} declared'
                          : 'Unavailable on this host',
                      onSelect: () => model.updateCriterion(
                        criterion.id,
                        profile: choice.name,
                      ),
                    ),
                ]),
                _criterionMenu(context, 'Case: ${criterion.caseID}', [
                  for (final caseID in cases)
                    MenuChoice(
                      caseID,
                      caseID == criterion.caseID
                          ? 'The case in force'
                          : 'Select $caseID',
                      onSelect: () =>
                          model.updateCriterion(criterion.id, caseID: caseID),
                    ),
                ]),
                _criterionMenu(
                  context,
                  'Mode: ${_criterionModeWord(criterion.mode)}',
                  [
                    MenuChoice(
                      'Observe',
                      criterion.mode == 'observe'
                          ? 'The mode in force'
                          : 'Record evidence only; never blocks readiness',
                      onSelect: () =>
                          model.updateCriterion(criterion.id, mode: 'observe'),
                    ),
                    if (model.canUseRequiredMode(criterion.profile))
                      MenuChoice(
                        'Required',
                        criterion.mode == 'required'
                            ? 'The mode in force'
                            : 'Must pass before the work is ready',
                        onSelect: () => model.updateCriterion(
                          criterion.id,
                          mode: 'required',
                        ),
                      ),
                  ],
                ),
                Btn(
                  'Remove',
                  onTap: _locked
                      ? null
                      : () => model.removeCriterion(criterion.id),
                  reason: _locked
                      ? 'This draft can no longer be changed'
                      : null,
                ),
              ],
            ),
            if (profile != null && !profile.available) ...[
              const SizedBox(height: Space.s4),
              Text(
                'This profile is unavailable on this host; only observe is '
                'accepted in a draft.',
                style: e.small.tint(e.muted),
              ),
            ],
          ],
        ),
      ),
    );
  }

  /// A criterion's small menu; a single choice is shown as its value rather
  /// than a menu that opens on nothing.
  Widget _criterionMenu(
    BuildContext context,
    String label,
    List<MenuChoice> choices,
  ) {
    if (choices.isEmpty) {
      return Text(label, style: Ember.of(context).body);
    }
    return Menu(
      choices: choices,
      anchor: (context, toggle) => Btn(
        label,
        icon: choices.length > 1 ? Glyphs.chevron_down : null,
        onTap: _locked || choices.length < 2 ? null : toggle,
        reason: _locked
            ? 'This draft can no longer be changed'
            : choices.length < 2
            ? 'There is only one choice'
            : null,
      ),
    );
  }

  static String _criterionModeWord(String mode) =>
      mode == 'required' ? 'Required' : 'Observe';

  /// The host's repositories, as a menu: each offers the id it is registered
  /// as and, underneath, what choosing it means — why the factory cannot use
  /// it, or the URL it points at.
  ///
  /// A host with none says where one is connected rather than drawing a menu
  /// that offers nothing. A host that could not be read says that instead:
  /// the list is empty for both reasons, and only one of them is the person's
  /// to fix (design-system.md §7, unavailable is not empty).
  Widget _repositories() {
    final choices = widget.model.choices;
    if (choices.failure != null) {
      return Text(
        'Unavailable until the host can be read.',
        style: Ember.of(context).body,
      );
    }
    final repositories = choices.repositories;
    if (repositories.isEmpty) {
      return Text(
        'No repository is connected. Connect one in Settings, under '
        'Connections.',
        style: Ember.of(context).body,
      );
    }
    return _menu(HandoffField.repository, [
      for (final repository in repositories)
        MenuChoice(
          repository.id,
          // Why the factory cannot use it says more than its URL does.
          repository.problem ?? repository.url,
          onSelect: () =>
              widget.model.set(HandoffField.repository, repository.id),
        ),
    ]);
  }

  /// Where the work runs: a menu only when the project has both places to run
  /// it, and otherwise the one it has, stated rather than offered.
  Widget _environment() {
    final options = widget.model.environmentOptions;
    if (options.length < 2) {
      return Text(
        widget.model.words(HandoffField.environment),
        style: Ember.of(context).body,
      );
    }
    return _menu(
      HandoffField.environment,
      _options(HandoffField.environment, options),
    );
  }

  /// A pass's model, chosen from what the host serves. A host that reported no
  /// model says so in the field's own words rather than drawing a menu that
  /// offers nothing.
  Widget _modelField(String field) {
    final models = widget.model.choices.models;
    if (models.isEmpty) {
      return _field(field, hint: 'provider/model, as Settings names it');
    }
    return _menu(field, [
      for (final choice in models)
        MenuChoice(
          choice.ref,
          choice.contextWindow > 0
              ? '${choice.contextWindow} tokens of context'
              : 'The host reports no limits for it',
          onSelect: () => widget.model.set(field, choice.ref),
        ),
    ]);
  }

  /// A pass's thinking level: the levels its model advertises, with the model's
  /// own default first, because sending nothing is the answer that changes
  /// least.
  Widget _thinkingField(String modelField, String thinkingField) {
    final modelRef = (widget.model.valueOf(modelField) as String? ?? '').trim();
    final levels = thinkingLevelsFor(widget.model.choices.models, modelRef);
    return _menu(thinkingField, [
      MenuChoice(
        'The model’s default',
        'Send no effort and let the model decide',
        onSelect: () => widget.model.set(thinkingField, ''),
      ),
      for (final level in levels)
        MenuChoice(
          level,
          'Ask for $level effort',
          onSelect: () => widget.model.set(thinkingField, level),
        ),
    ]);
  }

  /// The menu's choices for a field whose values are plain words.
  List<MenuChoice> _options(String field, List<String> options) {
    final current = widget.model.valueOf(field);
    return [
      for (final option in options)
        MenuChoice(
          option,
          option == current ? 'The value in force' : 'Use $option',
          onSelect: () => widget.model.set(field, option),
        ),
    ];
  }

  /// The expected checks: the raw lines the person types, the parser's own
  /// words under text it refuses, and the one control that acknowledges the
  /// work needs no check at all. Text the parser refuses is kept as typed,
  /// exactly as the project editor keeps it.
  Widget _checksField(BuildContext context) {
    final e = Ember.of(context);
    final model = widget.model;
    final acknowledged = model.noRequiredCIAcknowledged;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // The checks are a document, one per line, so this is the kit's
        // multiline field in `mono` — the same field the project editor's raw
        // mode uses — rather than a single line that would join them.
        Field.multiline(
          // The row names it; a label here would say the name twice.
          label: null,
          controller: _controllers[HandoffField.checks],
          hint: 'One per line, e.g. check_run:build:42',
          mono: true,
          enabled: !acknowledged && !_locked,
          error: model.checksError,
          onChanged: model.setChecksText,
        ),
        const SizedBox(height: Space.s8),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            acknowledged
                ? 'Withdraw the acknowledgement'
                : 'Acknowledge no check is required',
            onTap: _locked
                ? null
                : () => model.setNoRequiredCIAcknowledged(!acknowledged),
            reason: _locked ? 'This draft can no longer be changed' : null,
          ),
        ),
        if (acknowledged) ...[
          const SizedBox(height: Space.s4),
          Text(
            'This work needs no CI check to pass; acknowledging clears the '
            'stated checks.',
            style: e.small.tint(e.muted),
          ),
        ],
      ],
    );
  }

  /// The sheet row a refusal's field names, or null when it names none the
  /// sheet draws a control for (factory-authoring 2 D2).
  ///
  /// The bridge names a request field as a JSON path; the sheet's rows are the
  /// controls a person edits. A path that matches no control — a plan or spec
  /// refusal, which the sheet draws as text above rather than as a field — keeps
  /// its reason in the notice.
  static String? rowOfField(String? field) => switch (field) {
    'config.repoId' => HandoffField.repository,
    'config.targetBranch' => HandoffField.branch,
    'config.workspace' => HandoffField.environment,
    'config.implementerPool' => HandoffField.implementerPool,
    'config.expectedChecks' => HandoffField.checks,
    'config.implementerRouting' => HandoffField.implementer,
    'config.reviewerRouting' => HandoffField.reviewer,
    _ => null,
  };

  /// The refusal's reason when it is about [field], else null: what the row
  /// shows under its control rather than the sheet in its notice.
  String? _refusalFor(String field) =>
      rowOfField(widget.model.failureField) == field
      ? widget.model.failure
      : null;

  /// One row of the sheet: the field's name, its control, and where its value
  /// came from.
  Widget _row(
    BuildContext context,
    String field,
    Widget control, {
    required bool first,
  }) {
    final e = Ember.of(context);
    final overridden = widget.model.isOverridden(field);
    final refusal = _refusalFor(field);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (!first) const Hairline(),
        Padding(
          padding: const EdgeInsets.all(Space.s12),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Expanded(child: Text(field, style: e.bodyStrong)),
                  Text(
                    widget.model.sourceOf(field).word,
                    style: e.caption.tint(e.muted),
                  ),
                  if (overridden) ...[
                    const SizedBox(width: Space.s6),
                    Btn(
                      'Reset',
                      icon: Glyphs.arrow_counterclockwise,
                      onTap: _locked ? null : () => widget.model.reset(field),
                      reason: _locked
                          ? 'This draft can no longer be changed'
                          : null,
                    ),
                  ],
                ],
              ),
              const SizedBox(height: Space.s6),
              control,
              // The bridge's refusal of this very field, where it has one: the
              // person reads why beside the control that caused it
              // (factory-authoring 2 D2).
              if (refusal != null) ...[
                const SizedBox(height: Space.s4),
                Text(refusal, style: e.small.tint(e.err)),
              ],
            ],
          ),
        ),
      ],
    );
  }

  /// The priority row (factory queue priority D8): the tier the draft is
  /// authored at, defaulting to Normal, bound to the model's own
  /// [HandoffModel.setPriority] so changing it records the override and travels
  /// with the create.
  Widget _priorityRow(BuildContext context) {
    final e = Ember.of(context);
    final tier = widget.model.priority;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const Hairline(),
        Padding(
          padding: const EdgeInsets.all(Space.s12),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text('Priority', style: e.bodyStrong),
              const SizedBox(height: Space.s6),
              PriorityPickerMenu(
                info: PriorityInfo(own: tier, effective: tier),
                onSelect: _locked ? null : widget.model.setPriority,
              ),
            ],
          ),
        ),
      ],
    );
  }

  /// A field the person types into.
  ///
  /// The row that holds it already names it, so the field draws no label of
  /// its own: two of them in one row read as the same name twice.
  Widget _field(String field, {required String hint}) => Field(
    label: null,
    controller: _controllers[field],
    hint: hint,
    enabled: !_locked,
    onChanged: (text) => widget.model.set(field, _valueOf(field, text)),
  );

  /// A field with a fixed set of values, as the kit's menu, labelled with the
  /// value in force.
  ///
  /// A field the host offers nothing for is drawn as that value rather than as
  /// a menu that opens on nothing: the row's blockers say what is missing.
  Widget _menu(String field, List<MenuChoice> choices) {
    if (choices.isEmpty) {
      return Text(widget.model.words(field), style: Ember.of(context).body);
    }
    return Menu(
      choices: choices,
      anchor: (context, toggle) => Btn(
        widget.model.words(field),
        icon: Glyphs.chevron_down,
        onTap: _locked ? null : toggle,
        reason: _locked ? 'This draft can no longer be changed' : null,
      ),
    );
  }

  /// The value a typed field means: the round allowance is a number, and
  /// everything else is its own text.
  ///
  /// The expected checks are not here: [_checksField] types them through
  /// [HandoffModel.setChecksText], which keeps the text as typed.
  Object _valueOf(String field, String text) => switch (field) {
    HandoffField.rounds => int.tryParse(text.trim()) ?? 0,
    _ => text.trim(),
  };

  /// The plan in one line: how many tasks it holds.
  static String _planSummary(HandoffModel model) {
    final text = model.plan.trim();
    if (text.isEmpty) return 'No plan text';
    final tasks = RegExp(
      r'^#{2,3} Task \d+',
      multiLine: true,
    ).allMatches(text).length;
    if (tasks == 0) return 'A plan without numbered tasks';
    return '$tasks ${tasks == 1 ? 'task' : 'tasks'}';
  }

  /// The note a stale review draws above fields it can still use, or the whole
  /// message when a fixture asks for that state.
  ///
  /// One description, drawn from both places: a stale review is usable and a
  /// stale state is that same note, so there is no second wording to drift.
  Widget _staleNote() => const StateMessage.stale(
    age: '4m',
    detail: 'The project may have moved since this review was read',
  );

  /// One §7 state, shown where the fields would be: a review whose project,
  /// host or choices could not be read has nothing to fill in, and a fixture
  /// pumps it here rather than inventing fields.
  Widget _stateMessage(StateKind state) {
    final back = StateAction(
      'Cancel',
      onTap: () => Navigator.of(context).maybePop(),
    );
    return switch (state) {
      StateKind.loading => const StateMessage.loading(lines: 5),
      StateKind.empty => StateMessage.empty(
        message: 'This project has nothing to hand off yet.',
        action: back,
      ),
      StateKind.stale => _staleNote(),
      StateKind.error => StateMessage.error(
        message: widget.model.failure ?? 'The review could not be read.',
        retry: StateAction('Read it again', onTap: widget.model.checkSettings),
      ),
      StateKind.unauthorized => const StateMessage.unauthorized(),
      StateKind.unavailable => StateMessage.unavailable(
        host: 'the host',
        lastSeen: '4m',
        action: back,
      ),
      StateKind.planned => StateMessage.planned(
        name: 'Hand to the factory',
        note: 'Not built yet',
      ),
    };
  }
}

/// Deleting the draft behind the review, which confirms in place and names
/// what it costs (design-system.md §9: a destructive action is plain, and its
/// confirmation says what will be lost).
///
/// It is only drawn once the bridge holds a draft: before the first autosave
/// there is nothing to discard, and cancelling leaves nothing behind.
class _DiscardDraft extends StatefulWidget {
  const _DiscardDraft({required this.model});

  final HandoffModel model;

  @override
  State<_DiscardDraft> createState() => _DiscardDraftState();
}

class _DiscardDraftState extends State<_DiscardDraft> {
  bool _confirming = false;

  /// Why the bridge refused the last delete, or null while none has been
  /// refused.
  String? _refusal;

  Future<void> _discard() async {
    final drafts = widget.model.drafts;
    await drafts?.delete();
    if (!mounted) return;
    // A delete the bridge refused leaves the draft where it was: the model
    // records the reason rather than throwing, so the draft is still held. The
    // confirmation closes and the reason is drawn here, beside the control the
    // person just used. Closing the sheet would report a destructive action as
    // done that was not (design-system.md §9) and take away the words that
    // explained it.
    if (drafts?.draft != null) {
      setState(() {
        _confirming = false;
        _refusal =
            drafts?.failure ?? 'The bridge refused to delete this draft.';
      });
      return;
    }
    await widget.model.flush();
    if (!mounted) return;
    Navigator.of(context).maybePop();
  }

  @override
  Widget build(BuildContext context) {
    final controls = _confirming
        ? ConfirmAction(
            question: 'Discard this draft?',
            loss: 'The plan and its settings are deleted from the bridge.',
            confirmLabel: 'Discard draft',
            onConfirm: () => unawaited(_discard()),
            onCancel: () => setState(() {
              _confirming = false;
              _refusal = null;
            }),
          )
        : Btn(
            'Discard draft',
            onTap: () => setState(() {
              _confirming = true;
              _refusal = null;
            }),
          );
    final refusal = _refusal;
    if (refusal == null) return controls;
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        controls,
        const SizedBox(height: Space.s6),
        Text(refusal, style: e.small.tint(e.err)),
      ],
    );
  }
}
