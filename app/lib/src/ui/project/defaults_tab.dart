import 'dart:async';

import '../../model/age.dart';
import '../../model/expected_checks.dart';
import '../../model/model_choices.dart';
import '../../model/project_model.dart';
import '../../model/section_model.dart' show SaveState;
import '../../model/marshal_access_model.dart';
import '../kit/kit.dart';
import 'picture_review_sheet.dart';

/// A project's defaults (F6 decision 12): what new agents of the project run
/// as, and the factory settings a handoff inherits, with the inheritance shown
/// on the row that follows it.
///
/// Every edit is local until Save: the page sends one conditional write naming
/// the ETag it read, so a change another surface made in between is never
/// overwritten. A stale refusal keeps the edit, says so, and offers a reload.
/// The screen draws what the model holds and never fetches (§5).
class DefaultsTab extends StatelessWidget {
  const DefaultsTab({
    super.key,
    required this.model,
    this.state,
    this.now,
    this.observedChecks = const <ObservedCheck>[],
    this.access,
    this.onRemove,
  });

  final ProjectModel model;

  /// What Marshal's own session may do in this project's factory, and the
  /// project's stored default for it. Null leaves the section out rather than
  /// drawing controls whose read could only fail.
  final MarshalAccessModel? access;

  /// Removes this project from the Studio, from the last section of the tab.
  /// Null draws the button disabled, saying removing is not available here.
  final VoidCallback? onRemove;

  /// The tab's data state, when it is not ready (§7).
  final StateKind? state;

  /// What a relative age is measured against.
  final DateTime? now;

  /// The checks this project's recorded work has observed, from the factory
  /// store: evidence the checks editor may offer when asked, never a
  /// requirement and never filled in for the person.
  final List<ObservedCheck> observedChecks;

  /// The sentinel a sheet returns for "put this field back".
  static const reset = Object();

  @override
  Widget build(BuildContext context) {
    final state = this.state;
    if (state != null && state != StateKind.stale) {
      return _stateMessage(state);
    }
    final draft = model.draft;
    if (draft == null) {
      // A stale tab says so even before the document it is stale against has
      // arrived: the state is what it knows.
      if (state == StateKind.stale) {
        return StateMessage.stale(age: relativeAge(model.lastRead, _now));
      }
      if (model.loading) {
        return const StateMessage.loading(shape: LoadingShape.fields, lines: 5);
      }
      final error = model.error;
      if (error != null) {
        return StateMessage.error(
          message: error,
          retry: StateAction('Read the settings again', onTap: _load),
        );
      }
      return StateMessage.empty(
        message: 'The settings have not been read yet.',
        action: StateAction('Read the settings', onTap: _load),
      );
    }
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (state == StateKind.stale || model.stale) ...[
          StateMessage.stale(age: relativeAge(model.lastRead, _now)),
          const SizedBox(height: Space.s8),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Reload the stored settings',
              icon: Glyphs.arrow_clockwise,
              onTap: () => unawaited(model.reloadAfterStale()),
            ),
          ),
          const SizedBox(height: Space.s16),
        ],
        if (model.saveState == SaveState.failed && model.saveError != null) ...[
          Text(model.saveError!, style: e.small.tint(e.err)),
          const SizedBox(height: Space.s8),
        ],
        Label('Agent defaults'),
        const SizedBox(height: Space.s8),
        Rows([
          RowItem(
            name: 'Agent',
            description: 'The program a new agent starts on',
            value: _agentWords(model.shownAgent),
            onTap: () => _agent(context, model.shownAgent),
          ),
          RowItem(
            name: 'Default model',
            description: 'What new agents of this project run on',
            value: _routeWords(draft.agentRoute),
            onTap: () => _route(
              context,
              title: 'Default model',
              own: draft.agentRoute,
              models: model.modelChoices,
              onSaved: model.setAgentRoute,
              onReset: () => model.reset(ProjectField.agentModel),
            ),
          ),
          RowItem(
            name: 'Default thinking',
            description: 'The effort new agents of this project start at',
            value: _thinkingWords(draft.agentRoute.thinking),
            onTap: () => _thinking(
              context,
              title: 'Default thinking',
              own: draft.agentRoute.thinking,
              modelRef: draft.agentRoute.model,
              models: model.modelChoices,
              onSaved: (level) => model.setAgentRoute(
                draft.agentRoute.copyWith(thinking: level),
              ),
            ),
          ),
          RowItem(
            name: 'Interaction mode',
            description: 'What a new agent may do without asking',
            value: _words(draft.mode),
            onTap: () => _choose(
              context,
              title: 'Interaction mode',
              current: draft.mode,
              choices: [
                for (final mode in projectModes)
                  (mode == 'ask' ? 'Ask first' : 'Act', mode),
              ],
              onChosen: model.setMode,
              onReset: () => model.reset(ProjectField.mode),
            ),
          ),
          RowItem(
            name: 'Auto',
            description: 'Whether a new agent starts approving its own work',
            value: _autoWords(draft.auto),
            onTap: () => _choose(
              context,
              title: 'Auto',
              current: _autoWords(draft.auto),
              choices: const [
                ('Inherited', 'inherit'),
                ('On', 'on'),
                ('Off', 'off'),
              ],
              onChosen: (value) => model.setAuto(switch (value) {
                'on' => AutoChoice.on,
                'off' => AutoChoice.off,
                _ => AutoChoice.inherit,
              }),
              onReset: () => model.reset(ProjectField.auto),
            ),
          ),
          RowItem(
            name: 'Isolation',
            description: 'Where a new agent runs',
            value: _isolationWords(draft.isolation),
            onTap: () => _choose(
              context,
              title: 'Isolation',
              current: _isolationWords(draft.isolation),
              choices: const [
                ('Inherited', 'inherit'),
                ('Isolated', 'isolated'),
                ('Shared', 'shared'),
              ],
              onChosen: (value) => model.setIsolation(switch (value) {
                'isolated' => IsolationChoice.isolated,
                'shared' => IsolationChoice.shared,
                _ => IsolationChoice.inherit,
              }),
              onReset: () => model.reset(ProjectField.isolation),
            ),
          ),
          RowItem(
            name: 'Ship target',
            description: 'Where a finished change lands',
            value: _words(draft.shipTarget),
            onTap: () => _choose(
              context,
              title: 'Ship target',
              current: draft.shipTarget,
              choices: [
                for (final target in projectShipTargets) (target, target),
              ],
              onChosen: model.setShipTarget,
              onReset: () => model.reset(ProjectField.shipTarget),
            ),
          ),
        ]),
        const SizedBox(height: Space.s20),
        Label('Factory defaults'),
        const SizedBox(height: Space.s8),
        if (model.offersAgentAccount) ...[
          _AgentAccountRow(model: model, value: draft.agentAccount),
          const SizedBox(height: Space.s12),
        ],
        Rows([
          _routeRow(
            context,
            name: 'Implementer pass',
            own: draft.implementerRoute,
            effective: draft.effectiveImplementer,
            agentDefault: draft.agentRoute,
            models: model.modelChoices,
            onSaved: model.setImplementerRoute,
            onReset: () => model.reset(ProjectField.implementerRoute),
          ),
          _routeRow(
            context,
            name: 'Reviewer pass',
            own: draft.reviewerRoute,
            effective: draft.effectiveReviewer,
            agentDefault: draft.agentRoute,
            models: model.modelChoices,
            onSaved: model.setReviewerRoute,
            onReset: () => model.reset(ProjectField.reviewerRoute),
          ),
          RowItem(
            name: 'Target branch',
            description: 'What a work item\'s pull request lands on',
            value: _words(draft.targetBranch),
            onTap: () => _text(
              context,
              title: 'Target branch',
              label: 'Branch',
              value: draft.targetBranch,
              hint: 'main',
              onSaved: model.setTargetBranch,
              onReset: () => model.reset(ProjectField.targetBranch),
            ),
          ),
          RowItem(
            name: 'Expected checks',
            description:
                'The checks an item must pass; none stated follows the app\'s',
            value: _checksWords(draft),
            onTap: () => _checks(context),
          ),
          RowItem(
            name: "Checks it doesn't wait for",
            description:
                'Checks the factory skips while they are pending; a plan\'s '
                'expected checks still hold',
            value: _notWaitedWords(draft),
            onTap: () => _notWaited(context),
          ),
          RowItem(
            name: 'Rounds',
            description: 'How many repair rounds an item may take',
            value: _words(draft.rounds),
            onTap: () => _text(
              context,
              title: 'Rounds',
              label: 'Repair rounds',
              value: draft.rounds,
              hint: '3',
              onSaved: model.setRounds,
              onReset: () => model.reset(ProjectField.rounds),
            ),
          ),
          RowItem(
            name: 'CI poll',
            description: 'How often the item reads its checks',
            value: draft.ciPoll.isEmpty ? 'Not set' : '${draft.ciPoll}s',
            onTap: () => _text(
              context,
              title: 'CI poll',
              label: 'Seconds between reads',
              value: draft.ciPoll,
              hint: '30',
              onSaved: model.setCIPoll,
              onReset: () => model.reset(ProjectField.ciPoll),
            ),
          ),
          RowItem(
            name: 'CI wait',
            description: 'How long it waits for the checks before stopping',
            value: draft.ciWait.isEmpty ? 'Not set' : '${draft.ciWait}s',
            onTap: () => _text(
              context,
              title: 'CI wait',
              label: 'Seconds to wait',
              value: draft.ciWait,
              hint: '900',
              onSaved: model.setCIWait,
              onReset: () => model.reset(ProjectField.ciWait),
            ),
          ),
          RowItem(
            name: 'Reviewer instructions',
            description: 'What the reviewer is told on every item',
            value: draft.reviewerInstructions.trim().isEmpty
                ? 'Not set'
                : 'Set',
            onTap: () => _text(
              context,
              title: 'Reviewer instructions',
              label: 'Instructions',
              value: draft.reviewerInstructions,
              hint: 'What the reviewer should look for',
              multiline: true,
              onSaved: model.setReviewerInstructions,
              onReset: () => model.reset(ProjectField.reviewerInstructions),
            ),
          ),
          RowItem(
            name: 'Answer its own recommendations',
            description:
                'Whether a worker\'s recommended choice is taken instead of '
                'waiting for you, unless it says only you can decide',
            value: draft.answerRecommendation ? 'On' : 'Off',
            onTap: () =>
                model.setAnswerRecommendation(!draft.answerRecommendation),
          ),
          RowItem(
            name: 'Open Code Review',
            description: _ocrDescription(draft),
            value: _ocrWords(draft),
            onTap: () => _ocr(context),
          ),
          RowItem(
            name: 'Second look at nits',
            description:
                'A quick decisions model points out small notes that may '
                'matter. It never sends work back.',
            value: _quickChecksWords(draft),
            onTap: () => _quickChecks(context),
          ),
          RowItem(
            name: "Look at a worker's screens",
            description:
                'Quick decisions look at the pictures a worker made and tell '
                'the reviewer where to look.',
            value: _screensLookWords(draft),
            onTap: () => _screensLook(context),
          ),
          RowItem(
            name: 'Picture review',
            description: _pictureReviewDescription(draft),
            value: _pictureReviewWords(draft),
            onTap: () => unawaited(showPictureReviewSheet(context, model)),
          ),
        ]),
        const SizedBox(height: Space.s20),
        ..._marshalAccess(context),
        const SizedBox(height: Space.s20),
        Label('Planning'),
        const SizedBox(height: Space.s8),
        Rows([
          RowItem(
            name: 'Planner delegation',
            description:
                'Whether one MCP client may answer this project\'s planner',
            value: draft.plannerDelegation ? 'On' : 'Off',
            onTap: () {
              model.setPlannerDelegation(!draft.plannerDelegation);
            },
          ),
          if (draft.plannerDelegation)
            RowItem(
              name: 'Designated client',
              description: 'The one client that may answer while delegated',
              value: _words(draft.designatedClient),
              onTap: () => _text(
                context,
                title: 'Designated client',
                label: 'Client id',
                value: draft.designatedClient,
                hint: 'The MCP client that may answer',
                onSaved: model.setDesignatedClient,
              ),
            ),
        ]),
        const SizedBox(height: Space.s20),
        const Label('This project'),
        const SizedBox(height: Space.s8),
        _removeProjectRow(context),
      ],
    );
  }

  /// The last section of the tab: removing this project from the Studio,
  /// keeping its folder and files. On a narrow screen the button goes under
  /// the words.
  Widget _removeProjectRow(BuildContext context) {
    final e = Ember.of(context);
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final words = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text('Remove from Studio', style: e.bodyStrong),
        const SizedBox(height: Space.s4),
        Text(
          'Takes it off every page, for everyone. The folder and its files '
          'stay on this computer.',
          style: e.small.tint(e.muted),
        ),
      ],
    );
    final button = Btn(
      'Remove…',
      onTap: onRemove,
      reason: onRemove == null
          ? 'Removing a project is not available here'
          : null,
    );
    return Box(
      child: narrow
          ? Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                words,
                const SizedBox(height: Space.s12),
                button,
              ],
            )
          : Row(
              children: [
                Expanded(child: words),
                const SizedBox(width: Space.s12),
                button,
              ],
            ),
    );
  }

  /// What Marshal's own session may do in this project's factory
  /// (access findings 1-4): one row per capability, and the approval
  /// authority.
  ///
  /// Every row shows the project's stored choice and, beside it, what that
  /// resolves to, so a field left to inherit says what it inherits rather than
  /// looking unset. A view the bridge reports as not editable draws the same
  /// rows disabled, with one tooltip naming the state, instead of a control
  /// whose write would only be refused.
  List<Widget> _marshalAccess(BuildContext context) {
    final access = this.access;
    if (access == null) return const [];
    final e = Ember.of(context);
    final heading = [
      Label('What Marshal may do here'),
      const SizedBox(height: Space.s8),
      Text(
        'Marshal acts within these on its own page. Anything left to '
        'inherit is read only.',
        style: e.small.tint(e.muted),
      ),
      const SizedBox(height: Space.s8),
    ];
    // A project the daemon has minted no id for cannot key the route at all,
    // so the section says that rather than drawing eight controls that could
    // only fail.
    if (!access.hasProjectId) {
      return [
        ...heading,
        Text(
          'This project has no id on its host yet, so Marshal\'s access '
          'cannot be set.',
          style: e.small.tint(e.muted),
        ),
      ];
    }
    final failure = access.failure;
    if (!access.loaded) {
      if (failure != null) {
        return [
          ...heading,
          StateMessage.error(
            message: failure,
            retry: StateAction(
              'Read the access again',
              onTap: () => unawaited(access.load()),
            ),
          ),
        ];
      }
      return [
        ...heading,
        const StateMessage.loading(shape: LoadingShape.fields, lines: 3),
      ];
    }

    final rows = <RowItem>[
      for (final (field, label) in marshalAccessFields)
        RowItem(
          name: label,
          description: _accessChoiceWords(access.choiceOf(field)),
          value: access.effectiveWords(field),
          onTap: access.editable
              ? () => _accessChoice(context, access, field, label)
              : null,
        ),
      RowItem(
        name: 'Approve on its own authority',
        description: access.authority == null
            ? 'Inherited'
            : _authorityWords(access.authority),
        value: access.effectiveWords(marshalAuthorityField),
        onTap: access.editable ? () => _accessAuthority(context, access) : null,
      ),
    ];

    return [
      ...heading,
      if (access.stale) ...[
        Text(
          'Someone else changed this project\'s access. Your choice'
          '${access.pendingWords == null ? '' : ' (${access.pendingWords})'} '
          'was kept.',
          style: e.small.tint(e.attention),
        ),
        const SizedBox(height: Space.s8),
        Row(
          children: [
            Btn(
              access.saving ? 'Applying…' : 'Apply my choice',
              onTap: access.saving
                  ? null
                  : () => unawaited(access.applyPending()),
            ),
            const SizedBox(width: Space.s8),
            Btn('Discard it', onTap: access.dismissPending),
          ],
        ),
        const SizedBox(height: Space.s8),
      ],
      if (failure != null) ...[
        Text(failure, style: e.small.tint(e.err)),
        const SizedBox(height: Space.s8),
      ],
      if (access.editable)
        Rows(rows)
      else
        Tip(
          message:
              'This project\'s access cannot be changed from here: the '
              'bridge reports it as ${access.view?.state ?? 'unavailable'}.',
          onTapOwned: false,
          child: Rows(rows),
        ),
    ];
  }

  /// One capability's three values, in the tab's sheet: inherit, allow, deny.
  Future<void> _accessChoice(
    BuildContext context,
    MarshalAccessModel access,
    String field,
    String label,
  ) => _choose(
    context,
    title: label,
    // The sheet marks an option by its wire value, so the current choice is
    // given as one: the words the row shows are for the row.
    current: access.choiceOf(field).name,
    choices: const [
      ('Inherit', 'inherit'),
      ('Allow', 'allow'),
      ('Deny', 'deny'),
    ],
    onChosen: (value) =>
        unawaited(access.set(field, AccessChoice.values.byName(value))),
    onReset: () => unawaited(access.set(field, AccessChoice.inherit)),
    note:
        'Anything left to inherit is read only. Deny is a decision that stays '
        'one until it is reset.',
  );

  /// The approval authority: its three values, or inherit.
  Future<void> _accessAuthority(
    BuildContext context,
    MarshalAccessModel access,
  ) => _choose(
    context,
    title: 'Approve on its own authority',
    current: access.authority ?? 'inherit',
    choices: const [
      ('Inherit', 'inherit'),
      ('None', 'none'),
      ('When you direct it', 'user_directed'),
      ('Standing', 'standing'),
    ],
    onChosen: (value) =>
        unawaited(access.setAuthority(value == 'inherit' ? null : value)),
    onReset: () => unawaited(access.setAuthority(null)),
    note:
        'Standing approves without asking each time; a directed approval '
        'still needs you.',
  );

  /// A stored boolean as the row says it.
  static String _accessChoiceWords(AccessChoice choice) => switch (choice) {
    AccessChoice.inherit => 'Inherited',
    AccessChoice.allow => 'Allowed',
    AccessChoice.deny => 'Denied',
  };

  /// An approval authority as the row says it.
  static String _authorityWords(String? authority) => switch (authority) {
    'standing' => 'Standing',
    'user_directed' => 'When you direct it',
    _ => 'None',
  };

  DateTime get _now => now ?? DateTime.now();

  /// One factory pass, with what it resolves to and where that came from.
  RowItem _routeRow(
    BuildContext context, {
    required String name,
    required RouteSpec own,
    required RouteSpec effective,
    required RouteSpec agentDefault,
    required List<ModelChoice> models,
    required ValueChanged<RouteSpec> onSaved,
    required VoidCallback onReset,
  }) {
    final follows = own.isEmpty;
    return RowItem(
      name: name,
      description: follows
          ? 'Following the agent default'
                '${agentDefault.isEmpty ? ' (not set)' : ': ${agentDefault.label}'}'
          : 'Its own choice',
      value: _routeWords(effective),
      onTap: () => _route(
        context,
        title: name,
        own: own,
        effective: effective,
        models: models,
        onSaved: onSaved,
        onReset: follows ? null : onReset,
      ),
    );
  }

  /// A route as a row says it: the model, and the thinking level when it names
  /// one.
  static String _routeWords(RouteSpec route) =>
      route.isEmpty ? 'Not set' : route.label;

  /// A thinking level as a row says it.
  static String _thinkingWords(String level) =>
      level.isEmpty ? 'Model default' : level;

  /// A route edit in the kit's sheet: the models the host serves, with a field
  /// that filters them or names one outright, and the thinking levels under
  /// them. One sheet, so a person chooses the model and its effort together
  /// and nothing appears over anything else.
  ///
  /// [own] is what the project itself states; [effective] is what the route
  /// resolves to after inheritance. The sheet opens on the effective route, so
  /// a person sees what is in force, but an untouched Save saves nothing: it
  /// would otherwise pin an inherited pass as its own choice.
  Future<void> _route(
    BuildContext context, {
    required String title,
    required RouteSpec own,
    RouteSpec? effective,
    required List<ModelChoice> models,
    required ValueChanged<RouteSpec> onSaved,
    VoidCallback? onReset,
  }) async {
    final filter = TextEditingController();
    final initial = own.isEmpty ? (effective ?? own) : own;
    var chosen = initial;
    final answer = await Sheet.show<Object>(
      context,
      Sheet(
        title: title,
        actions: [
          Btn.primary('Save', onTap: () => Navigator.maybePop(context, chosen)),
          if (onReset != null)
            Btn('Reset', onTap: () => Navigator.maybePop(context, reset)),
        ],
        child: StatefulBuilder(
          builder: (context, setSheet) {
            final e = Ember.of(context);
            final typed = filter.text.trim();
            final needle = typed.toLowerCase();
            final visible = [
              for (final choice in models)
                if (needle.isEmpty || choice.ref.toLowerCase().contains(needle))
                  choice,
            ];
            // A ref the person typed that the list does not hold, so a host
            // whose cache is empty (or stale) still lets them name a model.
            final (typedProvider, typedModel) = ModelChoice.split(typed);
            final useTyped =
                typedProvider.isNotEmpty &&
                    typedModel.isNotEmpty &&
                    !visible.any((choice) => choice.ref == typed)
                ? typed
                : null;
            final levels = thinkingLevelsFor(models, chosen.model);
            return Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Field(
                  label: 'Model',
                  hint: 'provider/model',
                  controller: filter,
                  onChanged: (_) => setSheet(() {}),
                ),
                const SizedBox(height: Space.s12),
                if (visible.isEmpty && useTyped == null)
                  Text(
                    'No model matches. The list is what the host last '
                    'reported; type one as provider/model above, or pick one '
                    'from Settings, under Models.',
                    style: e.small.tint(e.muted),
                  )
                else
                  Rows([
                    if (useTyped != null)
                      RowItem(
                        name: useTyped,
                        description: 'Use this model as typed',
                        value: useTyped == chosen.model ? 'Current' : null,
                        mono: true,
                        selected: useTyped == chosen.model,
                        onTap: () => setSheet(
                          () => chosen = chosen.copyWith(model: useTyped),
                        ),
                      ),
                    for (final choice in visible)
                      RowItem(
                        name: choice.ref,
                        description: choice.thinkingLevels.isEmpty
                            ? 'No thinking levels reported'
                            : 'thinking ${choice.thinkingLevels.join(', ')}',
                        value: choice.ref == chosen.model ? 'Current' : null,
                        mono: true,
                        selected: choice.ref == chosen.model,
                        onTap: () => setSheet(
                          () => chosen = chosen.copyWith(model: choice.ref),
                        ),
                      ),
                  ]),
                const SizedBox(height: Space.s20),
                Label('Thinking'),
                const SizedBox(height: Space.s8),
                Rows([
                  RowItem(
                    name: 'Model default',
                    description: 'Send no effort and let the model decide',
                    value: chosen.thinking.isEmpty ? 'Current' : null,
                    selected: chosen.thinking.isEmpty,
                    onTap: () =>
                        setSheet(() => chosen = chosen.copyWith(thinking: '')),
                  ),
                  for (final level in levels)
                    RowItem(
                      name: level,
                      description: level == chosen.thinking
                          ? 'In force now'
                          : 'Ask for $level effort',
                      value: level == chosen.thinking ? 'Current' : null,
                      selected: level == chosen.thinking,
                      onTap: () => setSheet(
                        () => chosen = chosen.copyWith(thinking: level),
                      ),
                    ),
                ]),
              ],
            );
          },
        ),
      ),
    );
    filter.dispose();
    if (answer == reset) {
      onReset?.call();
    } else if (answer is RouteSpec) {
      // An inherited pass opens on its effective route; saving that value
      // unchanged would pin the inheritance as the pass's own choice.
      if (answer != initial || !own.isEmpty) onSaved(answer);
    }
  }

  /// A thinking-only edit: the levels the model advertises, with the model's
  /// own default first.
  Future<void> _thinking(
    BuildContext context, {
    required String title,
    required String own,
    required String modelRef,
    required List<ModelChoice> models,
    required ValueChanged<String> onSaved,
  }) async {
    final levels = thinkingLevelsFor(models, modelRef);
    final answer = await Sheet.show<Object>(
      context,
      Sheet(
        title: title,
        actions: [
          Btn(
            'Save',
            onTap: () => Navigator.maybePop(context, _ThinkingAnswer(own)),
          ),
        ],
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Rows([
              RowItem(
                name: 'Model default',
                description: 'Send no effort and let the model decide',
                value: own.isEmpty ? 'Current' : null,
                selected: own.isEmpty,
                onTap: () =>
                    Navigator.maybePop(context, const _ThinkingAnswer('')),
              ),
              for (final level in levels)
                RowItem(
                  name: level,
                  description: level == own ? 'In force now' : 'Ask for $level',
                  value: level == own ? 'Current' : null,
                  selected: level == own,
                  onTap: () =>
                      Navigator.maybePop(context, _ThinkingAnswer(level)),
                ),
            ]),
          ],
        ),
      ),
    );
    if (answer is _ThinkingAnswer) onSaved(answer.level);
  }

  /// A text edit in the kit's sheet, with Reset as its second action.
  Future<void> _text(
    BuildContext context, {
    required String title,
    required String label,
    required String value,
    required String hint,
    required ValueChanged<String> onSaved,
    VoidCallback? onReset,
    bool multiline = false,
  }) async {
    final controller = TextEditingController(text: value);
    final answer = await Sheet.show<Object>(
      context,
      Sheet(
        title: title,
        actions: [
          Btn.primary(
            'Save',
            onTap: () => Navigator.maybePop(context, controller.text.trim()),
          ),
          if (onReset != null)
            Btn('Reset', onTap: () => Navigator.maybePop(context, reset)),
        ],
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (multiline)
              Field.multiline(label: label, controller: controller, hint: hint)
            else
              Field(label: label, controller: controller, hint: hint),
            const SizedBox(height: Space.s8),
            Text(
              'Saving writes the project\'s settings and nothing else.',
              style: Ember.of(context).small.tint(Ember.of(context).muted),
            ),
          ],
        ),
      ),
    );
    controller.dispose();
    if (answer == reset) {
      onReset?.call();
    } else if (answer is String) {
      onSaved(answer);
    }
  }

  /// A choice in the kit's sheet: one row per option, the current one marked,
  /// and the note that holds for the whole choice beneath them.
  Future<void> _choose(
    BuildContext context, {
    required String title,
    required String current,
    required List<(String, String)> choices,
    required ValueChanged<String> onChosen,
    VoidCallback? onReset,
    String? note,
  }) async {
    final e = Ember.of(context);
    final answer = await Sheet.show<Object>(
      context,
      Sheet(
        title: title,
        actions: [
          Btn('Cancel', onTap: () => Navigator.maybePop(context)),
          if (onReset != null)
            Btn('Reset', onTap: () => Navigator.maybePop(context, reset)),
        ],
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Rows([
              for (final (label, value) in choices)
                RowItem(
                  name: label,
                  description: '',
                  value: value == current ? 'Current' : null,
                  onTap: () => Navigator.maybePop(context, value),
                ),
            ]),
            if (note != null) ...[
              const SizedBox(height: Space.s8),
              Text(note, style: e.small.tint(e.muted)),
            ],
          ],
        ),
      ),
    );
    if (answer == reset) {
      onReset?.call();
    } else if (answer is String) {
      onChosen(answer);
    }
  }

  /// The Agent row's choice: Marshal's own, then every agent this host
  /// configures, and a stored default it does not configure shown as it
  /// stores it, so the person can see it and put it back.
  void _agent(BuildContext context, String current) {
    final configured = model.configuredAgents;
    final stored = current.trim();
    final known = configured.any((agent) => agent.name == stored);
    _choose(
      context,
      title: 'Agent',
      current: stored,
      choices: [
        ('Marshal', ''),
        for (final agent in configured) (agent.title, agent.name),
        if (stored.isNotEmpty && !known) (stored, stored),
      ],
      onChosen: model.setAgent,
      onReset: () => model.reset(ProjectField.agent),
      // The one thing an agent default does not reach: work nobody started
      // from a conversation is always Marshal's own.
      note:
          'Recipes, schedules, watches, intake and the factory always use '
          'Marshal\'s own.',
    );
  }

  /// What the Agent row says the draft holds: Marshal's own, the title of the
  /// agent it names, or a stored name this host does not configure, as it is.
  String _agentWords(String agent) {
    final name = agent.trim();
    if (name.isEmpty) return 'Marshal';
    for (final configured in model.configuredAgents) {
      if (configured.name == name) return configured.title;
    }
    return name;
  }

  /// The expected-checks editor: one draft, seen as rows or as raw lines.
  void _checks(BuildContext context) => unawaited(
    Sheet.show<Object>(
      context,
      Sheet(
        title: 'Expected checks',
        actions: [Btn('Done', onTap: () => Navigator.maybePop(context))],
        child: _ChecksSheet(
          model: model,
          observedChecks: observedChecks,
          now: _now,
        ),
      ),
    ),
  );

  /// The sheet listing the checks the factory does not wait for, where each
  /// can be removed from the project's settings (spec N4).
  void _notWaited(BuildContext context) => unawaited(
    Sheet.show<Object>(
      context,
      Sheet(
        title: "Checks it doesn't wait for",
        actions: [Btn('Done', onTap: () => Navigator.maybePop(context))],
        child: _NotWaitedSheet(model: model),
      ),
    ),
  );

  /// What the Checks it doesn't wait for row says the draft holds.
  static String _notWaitedWords(ProjectDraft draft) {
    final count = draft.checksNotWaited.length;
    if (count == 0) return 'None';
    return '$count ${count == 1 ? 'check' : 'checks'}';
  }

  /// What the Expected checks row says the draft holds: whether it follows the
  /// app, cannot be saved as typed, or states this many checks.
  static String _checksWords(ProjectDraft draft) {
    if (draft.expectedChecksChoice == ExpectedChecksChoice.inherit) {
      return 'Following the defaults';
    }
    if (parseExpectedChecks(draft.expectedChecksText).error != null) {
      return 'Not valid';
    }
    final count = draft.expectedChecks.length;
    if (count == 0) return 'None stated';
    return '$count ${count == 1 ? 'check' : 'checks'}';
  }

  /// What the Open Code Review row says the draft holds: off, or shadow with
  /// the profile it names — kept visible even where the host no longer offers
  /// it, so a saved choice is never silently switched to another endpoint
  /// (factory OCR D2).
  String _ocrWords(ProjectDraft draft) {
    if (draft.ocrMode != 'shadow' && draft.ocrMode != 'assisted') return 'Off';
    final alias = draft.ocrProfile.trim();
    final mode = draft.ocrMode == 'assisted' ? 'Assisted' : 'Shadow';
    return alias.isEmpty ? mode : '$mode \u00b7 $alias';
  }

  /// What the Open Code Review row says beneath it: the destination the choice
  /// would send the change to, or the profile itself while the host cannot
  /// offer it.
  String _ocrDescription(ProjectDraft draft) {
    final problem = model.ocrProblem;
    if (problem != null) return problem;
    if (draft.ocrMode != 'shadow' && draft.ocrMode != 'assisted') {
      return 'A second reviewer in shadow; off sends nothing off this machine';
    }
    final destination = model.ocrDestination;
    if (destination == null) {
      return 'No destination is named for this profile';
    }
    if (draft.ocrMode == 'assisted') {
      return 'Supplies quoted evidence to the reviewer; sends the change to '
          '$destination';
    }
    return 'Sends the change to $destination';
  }

  /// What the Picture review row says the draft holds: off, or the model's
  /// name.
  String _pictureReviewWords(ProjectDraft draft) {
    if (!draft.pictureReviewEnabled) return 'Off';
    final name = pictureReviewModelNameOf(draft.pictureReviewModel);
    return name.isEmpty ? 'Off' : name;
  }

  /// What the Picture review row says beneath it: what it looks for, or the
  /// Argos project it reads.
  String _pictureReviewDescription(ProjectDraft draft) {
    if (!draft.pictureReviewEnabled) {
      return 'Look for clear faults in the screens Argos took';
    }
    final project = pictureReviewProjectName(draft.pictureReviewProjectUrl);
    final site = pictureReviewSite(draft.pictureReviewProjectUrl);
    if (project == null || site == null) {
      return 'Reads the Argos project it names';
    }
    return 'Reads $project on $site';
  }

  /// What the Second look at nits row says the draft holds: Off, Record only
  /// or On.
  String _quickChecksWords(ProjectDraft draft) =>
      switch (draft.quickChecksNits.trim()) {
        'record' => 'Record only',
        'on' => 'On',
        _ => 'Off',
      };

  /// The Second look at nits sheet: Off, Record only or On (spec O3). It only
  /// ever points out small notes and never sends work back (spec O2).
  Future<void> _quickChecks(BuildContext context) async {
    final e = Ember.of(context);
    final draft = model.draft;
    if (draft == null) return;
    final current = draft.quickChecksNits.trim();
    final answer = await Sheet.show<String>(
      context,
      Sheet(
        title: 'Second look at nits',
        actions: [Btn('Cancel', onTap: () => Navigator.maybePop(context))],
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Rows([
              RowItem(
                name: 'Off',
                description: 'Quick decisions do not read review nits',
                value: current != 'record' && current != 'on'
                    ? 'Current'
                    : null,
                onTap: () => Navigator.maybePop(context, ''),
              ),
              RowItem(
                name: 'Record only',
                description:
                    'Keeps the answers; the item names the nits they would '
                    'raise',
                value: current == 'record' ? 'Current' : null,
                onTap: () => Navigator.maybePop(context, 'record'),
              ),
              RowItem(
                name: 'On',
                description:
                    'Marks raised nits and tells an implementer repairing '
                    'anyway',
                value: current == 'on' ? 'Current' : null,
                onTap: () => Navigator.maybePop(context, 'on'),
              ),
            ]),
            const SizedBox(height: Space.s8),
            Text(
              'A quick decisions model points out small notes that may '
              'matter. It never sends work back.',
              style: e.small.tint(e.muted),
            ),
          ],
        ),
      ),
    );
    if (answer is String) model.setQuickChecksNits(answer);
  }

  /// What the Look at a worker's screens row says the draft holds: Off,
  /// Record only or On.
  String _screensLookWords(ProjectDraft draft) =>
      switch (draft.quickChecksScreens.trim()) {
        'record' => 'Record only',
        'on' => 'On',
        _ => 'Off',
      };

  /// The Look at a worker's screens sheet: Off, Record only or On, and the
  /// model that takes the second look (own screens V4). A mode is not saved
  /// without a model, and the sheet says so.
  Future<void> _screensLook(BuildContext context) async {
    final e = Ember.of(context);
    final draft = model.draft;
    if (draft == null) return;
    var needModel = false;
    // The picked model is held here until the sheet is answered, so Cancel
    // discards it along with the mode.
    String? picked;
    final answer = await Sheet.show<String>(
      context,
      Sheet(
        title: "Look at a worker's screens",
        actions: [Btn('Cancel', onTap: () => Navigator.maybePop(context))],
        child: StatefulBuilder(
          builder: (context, setSheet) {
            final latest = model.draft ?? draft;
            final current = latest.quickChecksScreens.trim();
            final modelRef = (picked ?? latest.quickChecksScreensModel).trim();
            void choose(String mode) {
              if (mode.isNotEmpty && modelRef.isEmpty) {
                setSheet(() => needModel = true);
                return;
              }
              Navigator.maybePop(context, mode);
            }

            return Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Rows([
                  RowItem(
                    name: 'Off',
                    description:
                        'Quick decisions do not look at a worker\'s '
                        'screens',
                    value: current != 'record' && current != 'on'
                        ? 'Current'
                        : null,
                    onTap: () => choose(''),
                  ),
                  RowItem(
                    name: 'Record only',
                    description:
                        'Keeps the answers; the item shows what was looked at',
                    value: current == 'record' ? 'Current' : null,
                    onTap: () => choose('record'),
                  ),
                  RowItem(
                    name: 'On',
                    description:
                        'Tells the reviewer where to look in the changed '
                        'screens',
                    value: current == 'on' ? 'Current' : null,
                    onTap: () => choose('on'),
                  ),
                ]),
                const SizedBox(height: Space.s8),
                Rows([
                  RowItem(
                    name: 'Second look model',
                    description:
                        'The provider/model that confirms a flagged '
                        'picture',
                    value: modelRef.isEmpty ? 'Not set' : modelRef,
                    mono: modelRef.isNotEmpty,
                    onTap: () async {
                      final choice = await _screensModelPicker(
                        context,
                        models: model.modelChoices,
                        current: modelRef,
                      );
                      if (choice != null) {
                        setSheet(() {
                          picked = choice;
                          needModel = false;
                        });
                      }
                    },
                  ),
                ]),
                const SizedBox(height: Space.s8),
                if (needModel) ...[
                  Text(
                    'Choose a second look model first.',
                    style: e.small.tint(e.warn),
                  ),
                  const SizedBox(height: Space.s8),
                ],
                Text(
                  'Quick decisions look at the pictures a worker made and tell '
                  'the reviewer where to look.',
                  style: e.small.tint(e.muted),
                ),
              ],
            );
          },
        ),
      ),
    );
    if (answer == null) return;
    if (picked != null) model.setQuickChecksScreensModel(picked!);
    model.setQuickChecksScreens(answer);
  }

  /// The model picker of the Default model row, for the screens look's second
  /// look: the models the host serves, with a field that filters them or names
  /// one outright.
  Future<String?> _screensModelPicker(
    BuildContext context, {
    required List<ModelChoice> models,
    required String current,
  }) async {
    final filter = TextEditingController();
    var chosen = RouteSpec(model: current);
    final answer = await Sheet.show<Object>(
      context,
      Sheet(
        title: 'Second look model',
        actions: [
          Btn.primary('Save', onTap: () => Navigator.maybePop(context, chosen)),
        ],
        child: StatefulBuilder(
          builder: (context, setSheet) {
            final e = Ember.of(context);
            final typed = filter.text.trim();
            final needle = typed.toLowerCase();
            final visible = [
              for (final choice in models)
                if (needle.isEmpty || choice.ref.toLowerCase().contains(needle))
                  choice,
            ];
            final (typedProvider, typedModel) = ModelChoice.split(typed);
            final useTyped =
                typedProvider.isNotEmpty &&
                    typedModel.isNotEmpty &&
                    !visible.any((choice) => choice.ref == typed)
                ? typed
                : null;
            return Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Field(
                  label: 'Model',
                  hint: 'provider/model',
                  controller: filter,
                  onChanged: (_) => setSheet(() {}),
                ),
                const SizedBox(height: Space.s12),
                if (visible.isEmpty && useTyped == null)
                  Text(
                    'No model matches. The list is what the host last '
                    'reported; type one as provider/model above, or pick one '
                    'from Settings, under Models.',
                    style: e.small.tint(e.muted),
                  )
                else
                  Rows([
                    if (useTyped != null)
                      RowItem(
                        name: useTyped,
                        description: 'Use this model as typed',
                        value: useTyped == chosen.model ? 'Current' : null,
                        mono: true,
                        selected: useTyped == chosen.model,
                        onTap: () => setSheet(
                          () => chosen = chosen.copyWith(model: useTyped),
                        ),
                      ),
                    for (final choice in visible)
                      RowItem(
                        name: choice.ref,
                        description: choice.thinkingLevels.isEmpty
                            ? 'No thinking levels reported'
                            : 'thinking ${choice.thinkingLevels.join(', ')}',
                        value: choice.ref == chosen.model ? 'Current' : null,
                        mono: true,
                        selected: choice.ref == chosen.model,
                        onTap: () => setSheet(
                          () => chosen = chosen.copyWith(model: choice.ref),
                        ),
                      ),
                  ]),
              ],
            );
          },
        ),
      ),
    );
    filter.dispose();
    if (answer is RouteSpec && answer.model.isNotEmpty) return answer.model;
    return null;
  }

  /// The Open Code Review sheet: Off, or shadow with one of the profiles the
  /// host offers, each showing the destination it would send the change to.
  /// A profile the host offers nothing for is stated rather than offered, and
  /// a choice the host can no longer resolve is shown as it is stored so the
  /// person chooses again instead of the page switching endpoints for them.
  Future<void> _ocr(BuildContext context) async {
    final e = Ember.of(context);
    final draft = model.draft;
    final offered = model.ocrProfiles;
    if (draft == null) return;
    final answer = await Sheet.show<Object>(
      context,
      Sheet(
        title: 'Open Code Review',
        actions: [
          Btn('Cancel', onTap: () => Navigator.maybePop(context)),
          Btn('Reset', onTap: () => Navigator.maybePop(context, reset)),
        ],
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Rows([
              RowItem(
                name: 'Off',
                description: 'The reviewer reads the change alone',
                value: draft.ocrMode != 'shadow' && draft.ocrMode != 'assisted'
                    ? 'Current'
                    : null,
                onTap: () => Navigator.maybePop(context, ''),
              ),
              for (final profile in offered)
                RowItem(
                  name: 'Shadow \u00b7 ${profile.alias}',
                  description: profile.usable
                      ? 'Sends the change to ${profile.origin} with '
                            '${profile.model}'
                      : (profile.available
                            ? 'Names no destination to send the change to'
                            : 'Not available on this host now'),
                  value:
                      draft.ocrMode == 'shadow' &&
                          draft.ocrProfile == profile.alias
                      ? 'Current'
                      : null,
                  onTap: () => Navigator.maybePop(context, profile.alias),
                ),
              for (final profile in offered)
                RowItem(
                  name: 'Assisted \u00b7 ${profile.alias}',
                  description: profile.usable
                      ? 'Supplies quoted evidence from ${profile.origin} with '
                            '${profile.model} to the reviewer'
                      : (profile.available
                            ? 'Names no destination to send the change to'
                            : 'Not available on this host now'),
                  value:
                      draft.ocrMode == 'assisted' &&
                          draft.ocrProfile == profile.alias
                      ? 'Current'
                      : null,
                  onTap: () =>
                      Navigator.maybePop(context, 'assisted:${profile.alias}'),
                ),
              // A stored choice the host no longer offers stays visible as it
              // is: choosing it again is the person's, never this page's.
              if (draft.ocrMode == 'shadow' &&
                  draft.ocrProfile.isNotEmpty &&
                  model.ocrOffered == null)
                RowItem(
                  name: 'Shadow \u00b7 ${draft.ocrProfile}',
                  description: 'Not offered by this host',
                  value: 'Current',
                  onTap: () =>
                      Navigator.maybePop(context, draft.ocrProfile.trim()),
                ),
              if (draft.ocrMode == 'assisted' &&
                  draft.ocrProfile.isNotEmpty &&
                  model.ocrOffered == null)
                RowItem(
                  name: 'Assisted \u00b7 ${draft.ocrProfile}',
                  description: 'Not offered by this host',
                  value: 'Current',
                  onTap: () => Navigator.maybePop(
                    context,
                    'assisted:${draft.ocrProfile.trim()}',
                  ),
                ),
            ]),
            if (offered.isEmpty) ...[
              const SizedBox(height: Space.s8),
              Text(
                'This host offers no Open Code Review profile, so it can only '
                'stay off.',
                style: e.small.tint(e.muted),
              ),
            ],
            if (model.ocrDisclosure.isNotEmpty) ...[
              const SizedBox(height: Space.s8),
              Text(model.ocrDisclosure, style: e.small.tint(e.muted)),
            ],
          ],
        ),
      ),
    );
    if (answer == reset) {
      model.reset(ProjectField.ocr);
    } else if (answer is String) {
      final text = answer.trim();
      if (text.isEmpty) {
        model.setOcrOff();
      } else if (text.startsWith('assisted:')) {
        model.setOcrAssisted(text.substring('assisted:'.length));
      } else {
        model.setOcrShadow(text);
      }
    }
  }

  void _load() => unawaited(model.load());

  static String _words(String value) =>
      value.trim().isEmpty ? 'Not set' : value;

  static String _autoWords(AutoChoice choice) => switch (choice) {
    AutoChoice.inherit => 'Inherited',
    AutoChoice.on => 'On',
    AutoChoice.off => 'Off',
  };

  static String _isolationWords(IsolationChoice choice) => switch (choice) {
    IsolationChoice.inherit => 'Inherited',
    IsolationChoice.isolated => 'Isolated',
    IsolationChoice.shared => 'Shared',
  };

  Widget _stateMessage(StateKind state) {
    final retry = StateAction('Read the settings again', onTap: _load);
    return switch (state) {
      StateKind.loading => const StateMessage.loading(
        shape: LoadingShape.fields,
        lines: 5,
      ),
      StateKind.empty => StateMessage.empty(
        message:
            'This project has no defaults yet: every field follows the '
            'app\'s own.',
        action: retry,
      ),
      StateKind.error => StateMessage.error(
        message: model.error ?? 'The settings could not be read.',
        retry: retry,
      ),
      StateKind.unauthorized => const StateMessage.unauthorized(),
      StateKind.unavailable => StateMessage.unavailable(
        host: model.name,
        lastSeen: relativeAge(model.lastRead, _now),
        action: retry,
      ),
      StateKind.stale => StateMessage.stale(
        age: relativeAge(model.lastRead, _now),
      ),
      StateKind.planned => StateMessage.planned(
        name: 'Project defaults',
        note: 'Not built yet',
      ),
    };
  }
}

/// The expected-checks editor: the same draft seen as one row per check or as
/// the raw lines it stores, with what this project's recorded work observed
/// offered last and only when the person asks.
///
/// Every render reads [ProjectModel.draft], and every edit is one model call,
/// so switching from one mode to the other never drops a keystroke and raw
/// mode always shows the draft's own text. Rows mode can only show what that
/// text parses to: while it cannot be read as any check at all, rows mode
/// states the parser's reason and offers the way back to the text instead of
/// a list and an add form, which would rewrite the text from what parsed and
/// lose the rest. The sheet listens to the model itself because it lives in
/// an overlay route, outside the tab's rebuild.
///
/// The recorded checks are evidence, never the requirement: each is listed
/// with the round that saw it and how long ago, it is added only when chosen,
/// and a project with nothing recorded says so instead of looking for any.
class _ChecksSheet extends StatefulWidget {
  const _ChecksSheet({
    required this.model,
    required this.observedChecks,
    required this.now,
  });

  final ProjectModel model;

  /// The checks the project's recorded work observed, as the factory store
  /// reported them; empty when it observed none.
  final List<ObservedCheck> observedChecks;

  /// What a relative age is measured against.
  final DateTime now;

  @override
  State<_ChecksSheet> createState() => _ChecksSheetState();
}

class _ChecksSheetState extends State<_ChecksSheet> {
  /// Whether the editor shows the raw lines rather than one row per check. It
  /// is this sheet's view of the one draft, not a second copy of it.
  bool _raw = false;

  /// Whether the person asked to see what earlier work recorded.
  bool _showSuggestions = false;

  /// The add form's kind, the two fields behind it and what stops it adding.
  String _kind = ExpectedCheck.checkRunKind;
  final _name = TextEditingController();
  final _appID = TextEditingController();
  String? _addError;

  /// The raw lines the field edits: refilled from the draft whenever rows mode
  /// hands over, so what raw mode shows is what the draft holds.
  final _rawText = TextEditingController();

  @override
  void initState() {
    super.initState();
    widget.model.addListener(_changed);
    // Which kind of check this project can state is the forge's answer, so it
    // is read when the editor opens rather than assumed.
    unawaited(widget.model.loadRepo());
  }

  @override
  void dispose() {
    widget.model.removeListener(_changed);
    _name.dispose();
    _appID.dispose();
    _rawText.dispose();
    super.dispose();
  }

  void _changed() {
    if (!mounted) return;
    // A Gitea or Forgejo repository reports CI as commit statuses, so a form
    // that was opened offering both kinds narrows to the one the forge has.
    setState(() {
      if (widget.model.commitStatusesOnly &&
          _kind == ExpectedCheck.checkRunKind) {
        _kind = ExpectedCheck.commitStatusKind;
      }
    });
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final draft = widget.model.draft;
    if (draft == null) {
      return Text(
        'The settings have not been read yet, so no check can be edited here.',
        style: e.small.tint(e.muted),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: Menu(
            choices: [
              MenuChoice(
                'Rows',
                'One row per check',
                onSelect: () => _mode(raw: false),
              ),
              MenuChoice(
                'Raw text',
                'One check per line, as it is stored',
                onSelect: () => _mode(raw: true),
              ),
            ],
            anchor: (context, toggle) => Btn(
              _raw ? 'Raw text' : 'Rows',
              icon: Glyphs.chevron_down,
              onTap: toggle,
            ),
          ),
        ),
        const SizedBox(height: Space.s12),
        if (_raw) _rawMode(context, draft) else _rowsMode(context, draft),
        // Text that cannot be read offers no mutation: adding a check here
        // would rewrite it from the empty parse and lose what was typed.
        if (_raw || !_unreadable(draft)) ...[
          const SizedBox(height: Space.s20),
          ..._suggestions(context),
          const SizedBox(height: Space.s20),
          ..._contextSuggestions(context, draft),
        ],
      ],
    );
  }

  /// Whether the draft states its own checks in text that cannot be read as
  /// any check. Rows mode has nothing to list for it and nothing safe to add
  /// to it.
  static bool _unreadable(ProjectDraft draft) =>
      draft.expectedChecksChoice == ExpectedChecksChoice.custom &&
      parseExpectedChecks(draft.expectedChecksText).error != null;

  /// Switches how the one draft is shown. Nothing is reset: rows mode reads
  /// the draft's checks and raw mode reads its text, and both are the draft.
  void _mode({required bool raw}) {
    setState(() {
      _raw = raw;
      if (raw) _rawText.text = widget.model.draft?.expectedChecksText ?? '';
    });
  }

  /// The draft's checks as rows, then the form that adds one. Text that cannot
  /// be read as any check is stated in the parser's own words instead, with
  /// the one way back to the text that would fix it.
  Widget _rowsMode(BuildContext context, ProjectDraft draft) {
    final e = Ember.of(context);
    final unreadable = _unreadable(draft);
    if (unreadable) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            'The stored text cannot be read as checks:',
            style: e.small.tint(e.muted),
          ),
          const SizedBox(height: Space.s4),
          Text(
            parseExpectedChecks(draft.expectedChecksText).error!,
            style: e.small.tint(e.err),
          ),
          const SizedBox(height: Space.s8),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Edit the text as raw lines',
              onTap: () => _mode(raw: true),
            ),
          ),
        ],
      );
    }
    final checks = draft.expectedChecks;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (checks.isEmpty)
          Text('No check is stated.', style: e.small.tint(e.muted))
        else
          Rows([
            for (final (at, check) in checks.indexed)
              RowItem(
                name: check.words,
                description: check.kind == ExpectedCheck.checkRunKind
                    ? 'A check run'
                    : 'A commit status',
                value: 'Remove',
                onTap: () => widget.model.setExpectedChecks([
                  for (final (i, each) in checks.indexed)
                    if (i != at) each,
                ]),
              ),
          ]),
        if (draft.expectedChecksChoice == ExpectedChecksChoice.custom) ...[
          const SizedBox(height: Space.s8),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Follow the defaults instead',
              onTap: widget.model.clearExpectedChecks,
            ),
          ),
        ],
        const SizedBox(height: Space.s16),
        _addForm(context),
      ],
    );
  }

  /// The draft's checks as the canonical lines it stores, and the rule they
  /// follow or the line that breaks it.
  Widget _rawMode(BuildContext context, ProjectDraft draft) {
    final e = Ember.of(context);
    final error = parseExpectedChecks(draft.expectedChecksText).error;
    final statusesOnly = widget.model.commitStatusesOnly;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Field.multiline(
          label: 'Checks',
          controller: _rawText,
          mono: true,
          hint: statusesOnly
              ? 'commit_status:ci/lint\ncommit_status:ci/build'
              : 'check_run:build:42\ncommit_status:ci/lint',
          onChanged: widget.model.setExpectedChecksText,
        ),
        const SizedBox(height: Space.s8),
        Text(
          error ??
              (statusesOnly
                  ? 'One check per line: commit_status:<context>. This forge '
                        'reports CI as commit statuses.'
                  : 'One check per line: check_run:<name>:<app id>, or '
                        'commit_status:<context>.'),
          style: e.small.tint(error == null ? e.muted : e.err),
        ),
      ],
    );
  }

  /// The form that adds one check: its kind, its name and, for a check run,
  /// the app that runs it. A Gitea or Forgejo repository reports CI as commit
  /// statuses, so it offers that one kind and asks for no app id.
  Widget _addForm(BuildContext context) {
    final e = Ember.of(context);
    final statusesOnly = widget.model.commitStatusesOnly;
    final checkRun = _kind == ExpectedCheck.checkRunKind;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (statusesOnly)
          Text(
            'This forge reports CI as commit statuses, so a check is one of '
            'its contexts.',
            style: e.small.tint(e.muted),
          )
        else
          Menu(
            choices: [
              MenuChoice(
                _kindWords(ExpectedCheck.checkRunKind),
                'An app check, told apart by the app that runs it',
                onSelect: () => setState(() {
                  _kind = ExpectedCheck.checkRunKind;
                  _addError = null;
                }),
              ),
              MenuChoice(
                _kindWords(ExpectedCheck.commitStatusKind),
                'A status the forge reports under its own context',
                onSelect: () => setState(() {
                  _kind = ExpectedCheck.commitStatusKind;
                  _addError = null;
                }),
              ),
            ],
            anchor: (context, toggle) => Btn(
              _kindWords(statusesOnly ? ExpectedCheck.commitStatusKind : _kind),
              icon: Glyphs.chevron_down,
              onTap: toggle,
            ),
          ),
        const SizedBox(height: Space.s12),
        Field(
          label: statusesOnly ? 'Context' : 'Name',
          controller: _name,
          hint: statusesOnly ? 'ci/test' : 'build',
          onChanged: (_) => _clearAddError(),
        ),
        if (checkRun && !statusesOnly) ...[
          const SizedBox(height: Space.s12),
          Field(
            label: 'App id',
            controller: _appID,
            hint: '42',
            onChanged: (_) => _clearAddError(),
          ),
          const SizedBox(height: Space.s6),
          Text(
            'Two apps can run a check of the same name; the app id tells them '
            'apart.',
            style: e.small.tint(e.muted),
          ),
        ],
        if (_addError != null) ...[
          const SizedBox(height: Space.s6),
          Text(_addError!, style: e.small.tint(e.err)),
        ],
        const SizedBox(height: Space.s12),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn('Add the check', onTap: _add),
        ),
      ],
    );
  }

  void _clearAddError() {
    if (_addError != null) setState(() => _addError = null);
  }

  /// The words a check's kind is chosen by. The wire's spelling stays in
  /// [_kind], which is what the check stores.
  static String _kindWords(String kind) =>
      kind == ExpectedCheck.commitStatusKind ? 'Commit status' : 'Check run';

  /// Adds the form's check, or says why it cannot be added: nothing reaches
  /// the draft until the check is one the project can store.
  void _add() {
    final name = _name.text.trim();
    final statusesOnly = widget.model.commitStatusesOnly;
    final checkRun = !statusesOnly && _kind == ExpectedCheck.checkRunKind;
    final appID = checkRun ? int.tryParse(_appID.text.trim()) ?? 0 : 0;
    final error = name.isEmpty
        ? 'A check needs a name.'
        : checkRun && appID <= 0
        ? 'A check run needs the app id that runs it, as a positive number.'
        : null;
    if (error != null) {
      setState(() => _addError = error);
      return;
    }
    final draft = widget.model.draft;
    if (draft == null) return;
    final check = ExpectedCheck(kind: _kind, name: name, appID: appID);
    _name.clear();
    _appID.clear();
    setState(() => _addError = null);
    widget.model.setExpectedChecks([...draft.expectedChecks, check]);
  }

  /// What earlier work recorded, offered only when asked for: the evidence
  /// with its provenance, or the words for having none.
  List<Widget> _suggestions(BuildContext context) {
    final e = Ember.of(context);
    if (!_showSuggestions) {
      return [
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            'Show checks observed in this project',
            onTap: () => setState(() => _showSuggestions = true),
          ),
        ),
      ];
    }
    if (widget.observedChecks.isEmpty) {
      return [
        Text(
          'No check has been observed in this project yet, so add them by '
          'hand.',
          style: e.small.tint(e.muted),
        ),
      ];
    }
    return [
      Label('Previously observed'),
      const SizedBox(height: Space.s8),
      Rows([
        for (final observed in widget.observedChecks)
          RowItem(
            name: observed.check.words,
            description: observed.provenance(widget.now),
            value: 'Add',
            onTap: () => _addObserved(observed.check),
          ),
      ]),
      const SizedBox(height: Space.s8),
      Text(
        'These were recorded by earlier work; they are not a complete list of '
        'what the forge requires.',
        style: e.small.tint(e.muted),
      ),
    ];
  }

  /// Adds the one recorded check the person chose, and nothing else.
  void _addObserved(ExpectedCheck check) {
    final draft = widget.model.draft;
    if (draft == null) return;
    final checks = [...draft.expectedChecks];
    if (!checks.contains(check)) checks.add(check);
    widget.model.setExpectedChecks(checks);
  }

  /// The commit status contexts the target branch's recent commits carry,
  /// offered for the person to pick from (decision 3). The forge is asked only
  /// when the person asks; what it answered is offered as evidence, and each
  /// context is added only when chosen.
  List<Widget> _contextSuggestions(BuildContext context, ProjectDraft draft) {
    final e = Ember.of(context);
    if (!widget.model.canDiscoverContexts) return const [];
    final branch = draft.targetBranch;
    if (widget.model.contextsLoading) {
      return [
        Text(
          'Asking the forge which contexts its recent commits carry…',
          style: e.small.tint(e.muted),
        ),
      ];
    }
    if (widget.model.contextsError case final error?) {
      return [
        Text(error, style: e.small.tint(e.err)),
        const SizedBox(height: Space.s8),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            'Ask the forge again',
            onTap: () => unawaited(widget.model.loadStatusContexts(branch)),
          ),
        ),
      ];
    }
    if (!widget.model.contextsAsked) {
      return [
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            'Show the contexts this branch’s commits carry',
            onTap: () => unawaited(widget.model.loadStatusContexts(branch)),
          ),
        ),
      ];
    }
    final contexts = widget.model.observedContexts;
    if (contexts.isEmpty) {
      return [
        Text(
          'No commit status context has appeared on this branch’s recent '
          'commits yet. Add the ones you expect by hand.',
          style: e.small.tint(e.muted),
        ),
      ];
    }
    return [
      Label(
        branch.isEmpty
            ? 'Seen on the branch’s recent commits'
            : 'Seen on $branch’s recent commits',
      ),
      const SizedBox(height: Space.s8),
      Rows([
        for (final context in contexts)
          RowItem(
            name: context,
            description: 'A commit status context',
            value: 'Add',
            onTap: () => _addContext(context),
          ),
      ]),
      const SizedBox(height: Space.s8),
      Text(
        'These are the contexts the forge reported; they are what the branch '
        'was seen to carry, not a promise of what it requires.',
        style: e.small.tint(e.muted),
      ),
    ];
  }

  /// Adds one context the forge reported, and nothing else.
  void _addContext(String context) {
    _addObserved(
      ExpectedCheck(kind: ExpectedCheck.commitStatusKind, name: context),
    );
  }
}

/// The checks the factory does not wait for, by name, each removable.
class _NotWaitedSheet extends StatefulWidget {
  const _NotWaitedSheet({required this.model});

  final ProjectModel model;

  @override
  State<_NotWaitedSheet> createState() => _NotWaitedSheetState();
}

class _NotWaitedSheetState extends State<_NotWaitedSheet> {
  @override
  void initState() {
    super.initState();
    widget.model.addListener(_changed);
  }

  @override
  void dispose() {
    widget.model.removeListener(_changed);
    super.dispose();
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final draft = widget.model.draft;
    if (draft == null) {
      return Text(
        'The settings have not been read yet, so no check can be edited here.',
        style: e.small.tint(e.muted),
      );
    }
    final checks = draft.checksNotWaited;
    if (checks.isEmpty) {
      return Text(
        'The factory adds nothing here by itself. You can add a check from an '
        'item that is waiting for it.',
        style: e.small.tint(e.muted),
      );
    }
    return Rows([
      for (final (at, check) in checks.indexed)
        RowItem(
          name: check.words,
          description: check.kind == ExpectedCheck.checkRunKind
              ? 'A check run'
              : 'A commit status',
          value: 'Remove',
          onTap: () => widget.model.setChecksNotWaited([
            for (final (i, each) in checks.indexed)
              if (i != at) each,
          ]),
        ),
    ]);
  }
}

/// What the thinking sheet answers: the level chosen.
@immutable
class _ThinkingAnswer {
  const _ThinkingAnswer(this.level);

  final String level;
}

/// Whose Claude account approved work runs on (docs/team-accounts, T10).
class _AgentAccountRow extends StatelessWidget {
  const _AgentAccountRow({required this.model, required this.value});

  final ProjectModel model;

  /// `''` for the account the work names, `approver` for the approver's own.
  final String value;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final approver = value == 'approver';
    final words = approver
        ? 'The approver’s own account'
        : 'The account it names';
    final menu = Menu(
      alignEnd: true,
      wide: true,
      sheetTitle: 'Work on Claude uses',
      choices: [
        MenuChoice(
          'The account it names',
          'Whoever approves it',
          selected: !approver,
          onSelect: () => model.setAgentAccount(''),
        ),
        MenuChoice(
          'The approver’s own account',
          'Someone with none is told, and it does not start',
          selected: approver,
          onSelect: () => model.setAgentAccount('approver'),
        ),
      ],
      anchor: (context, toggle) => Btn(
        words,
        opens: true,
        semanticLabel: 'Work on Claude uses: $words',
        onTap: toggle,
      ),
    );
    return Box(
      child: Wrap(
        alignment: WrapAlignment.spaceBetween,
        crossAxisAlignment: WrapCrossAlignment.center,
        spacing: Space.s12,
        runSpacing: Space.s8,
        children: [
          Text('Work on Claude uses', style: e.bodyStrong),
          menu,
        ],
      ),
    );
  }
}
