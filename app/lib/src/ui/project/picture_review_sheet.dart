import 'dart:async';

import '../../model/fleet_store.dart' show describeFailure;
import '../../model/model_choices.dart';
import '../../model/project_model.dart';
import '../kit/kit.dart';

/// Opens the picture review settings sheet for [model]'s project.
Future<void> showPictureReviewSheet(
  BuildContext context,
  ProjectModel model, {
  String? initialError,
}) async {
  final state = _PictureReviewState(model);
  state.error = initialError;
  try {
    await Sheet.showLive<void>(
      context,
      listenable: Listenable.merge([model, state]),
      build: (context) => _sheet(context, state),
    );
  } finally {
    state.dispose();
  }
}

Sheet _sheet(BuildContext context, _PictureReviewState state) {
  final done = state.blockingPart == null && !state.saving;
  return Sheet(
    title: 'Picture review',
    actions: [
      Btn.primary(
        'Done',
        onTap: done ? () => unawaited(state.done(context)) : null,
      ),
      Btn(
        'Cancel',
        onTap: state.saving ? null : () => Navigator.maybePop(context),
      ),
    ],
    child: _PictureReviewBody(state: state),
  );
}

/// The sheet's local state: what is typed, whether it is on, and which part is
/// still missing. The token is held only until Done stores it, and never
/// enters the draft, a log or an error.
class _PictureReviewState extends ChangeNotifier {
  _PictureReviewState(this.model) {
    final draft = model.draft;
    enabled = draft?.pictureReviewEnabled ?? false;
    projectUrl = draft?.pictureReviewProjectUrl ?? '';
    modelRef = draft?.pictureReviewModel ?? '';
    firstLook = _firstLookOf(draft?.pictureReviewFirstLook ?? '');
    url.text = projectUrl;
  }

  /// Only the three modes the bridge accepts; anything else is off.
  static String _firstLookOf(String mode) =>
      mode == 'record' || mode == 'decide' ? mode : '';

  final ProjectModel model;
  bool enabled = false;
  String projectUrl = '';
  String modelRef = '';
  String firstLook = '';
  bool saving = false;
  bool replacing = false;
  bool _disposed = false;
  String? error;

  final url = TextEditingController();
  final token = TextEditingController();

  String get storedTokenRef => model.draft?.pictureReviewTokenRef.trim() ?? '';

  /// The stored token reference, when it belongs to the project the address
  /// names now. An address changed to another project leaves the old token
  /// stale, so the sheet asks for the new project's token.
  String get tokenRef {
    final held = storedTokenRef;
    if (held.isEmpty) return '';
    return held == pictureReviewTokenRef(projectUrl) ? held : '';
  }

  /// Whether the token field is shown: when no token belongs to the address,
  /// or the person chose to replace the stored one.
  bool get showTokenField => tokenRef.isEmpty || replacing;

  /// Tells the sheet's listeners that a local field changed.
  void changed() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    url.dispose();
    token.dispose();
    super.dispose();
  }

  String? get missingPart {
    if (pictureReviewSite(projectUrl) == null) {
      return 'The Argos project address is not an https project page.';
    }
    if (tokenRef.isEmpty && token.text.trim().isEmpty) {
      return 'The Argos token is missing.';
    }
    final modelRef_ = modelRef.trim();
    if (modelRef_.isEmpty) {
      return 'The model that looks at the pictures is missing.';
    }
    final (provider, name) = ModelChoice.split(modelRef_);
    if (provider.isEmpty || name.isEmpty) {
      return 'The model must be named provider/model.';
    }
    return null;
  }

  /// What still stands between the sheet and *Done*, if anything. Off, only an
  /// address that is set and unreadable blocks: the bridge refuses one — and a
  /// typed token needs the project it belongs to, so it can be stored under a
  /// reference rather than silently dropped.
  String? get blockingPart {
    if (enabled) return missingPart;
    if (projectUrl.trim().isNotEmpty && pictureReviewSite(projectUrl) == null) {
      return 'The Argos project address is not an https project page.';
    }
    if (showTokenField &&
        token.text.trim().isNotEmpty &&
        pictureReviewTokenRef(projectUrl).isEmpty) {
      return 'The Argos token needs the project address it belongs to.';
    }
    return null;
  }

  Future<void> done(BuildContext context) async {
    if (saving) return;
    // Capture what Done saves before the store awaits, so a field edited, or
    // the sheet dismissed, during the store cannot rewrite what was chosen.
    final wantEnabled = enabled;
    final wantUrl = projectUrl.trim();
    final wantModel = modelRef.trim();
    final wantFirstLook = _firstLookOf(firstLook);
    final wantRef = pictureReviewTokenRef(wantUrl);
    final startDraft = model.draft;
    final storedRef = startDraft?.pictureReviewTokenRef.trim() ?? '';
    final typed = showTokenField ? token.text.trim() : '';
    // A stored token belongs to the project it was stored for: an address
    // changed to another project (or cleared) drops it, so one project's
    // token is never sent to another.
    var wantTokenRef = storedRef == wantRef ? storedRef : '';
    saving = true;
    error = null;
    changed();
    try {
      if (typed.isNotEmpty && wantRef.isNotEmpty) {
        final stored = await model.storePictureReviewToken(
          typed,
          projectUrl: wantUrl,
          applyToDraft: false,
        );
        // Dismissed while the store awaited: cancelling cancels.
        if (_disposed) return;
        if (!stored || !identical(model.draft, startDraft)) {
          if (context.mounted) _storeConflict(context);
          return;
        }
        token.clear();
        wantTokenRef = wantRef;
      }
      if (_disposed) return;
      final current = model.draft;
      if (current == null) {
        if (context.mounted) Navigator.maybePop(context);
        return;
      }
      if (typed.isEmpty && !identical(current, startDraft)) {
        // A reload or project switch replaced the draft while we waited.
        if (context.mounted) Navigator.maybePop(context);
        return;
      }
      // Only what differs is set, so opening the sheet and pressing Done
      // without a change leaves the project clean.
      if (current.pictureReviewEnabled != wantEnabled) {
        model.setPictureReviewEnabled(wantEnabled);
      }
      if (current.pictureReviewProjectUrl != wantUrl) {
        model.setPictureReviewProjectUrl(wantUrl);
      }
      if (current.pictureReviewTokenRef != wantTokenRef) {
        model.setPictureReviewTokenRef(wantTokenRef);
      }
      if (current.pictureReviewModel != wantModel) {
        model.setPictureReviewModel(wantModel);
      }
      if (current.pictureReviewFirstLook != wantFirstLook) {
        model.setPictureReviewFirstLook(wantFirstLook);
      }
      if (context.mounted) Navigator.maybePop(context);
    } catch (cause) {
      if (_disposed) return;
      error = describeFailure(cause);
      saving = false;
      changed();
    }
  }

  void _storeConflict(BuildContext context) {
    if (_disposed || !context.mounted) return;
    error =
        'The project changed while the token was being stored. '
        'Open the sheet and try again.';
    saving = false;
    changed();
  }

  Future<void> pickModel(BuildContext context) async {
    final chosen = await _pickModel(context, modelRef, model.modelChoices);
    if (chosen == null) return;
    modelRef = chosen;
    changed();
  }
}

class _PictureReviewBody extends StatelessWidget {
  const _PictureReviewBody({required this.state});

  final _PictureReviewState state;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final showField = state.showTokenField;
    final missing = state.blockingPart;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Rows([
          RowItem(
            name: 'Look at the screens Argos took',
            description: 'Check changed screens for clear faults',
            value: state.enabled ? 'On' : 'Off',
            trailing: Toggle(
              value: state.enabled,
              tooltip: 'Look at the screens Argos took',
              onChanged: (value) {
                state.enabled = value;
                state.changed();
              },
            ),
          ),
        ]),
        const SizedBox(height: Space.s16),
        Field(
          label: 'Argos project address',
          hint: 'https://argos.example.com/team/site',
          controller: state.url,
          onChanged: (value) {
            final next = value.trim();
            final before = pictureReviewTokenRef(state.projectUrl);
            final after = pictureReviewTokenRef(next);
            if (before.isNotEmpty && before != after) {
              // A token typed for the old project must not ride along to the
              // new one, and a stored token for the new one is shown again.
              // An address typed from empty is the new project itself, so a
              // token typed first is kept.
              state.token.clear();
              state.replacing = false;
            }
            state.projectUrl = next;
            state.changed();
          },
        ),
        const SizedBox(height: Space.s16),
        if (showField)
          Field.secret(
            label: 'Read-only project token',
            controller: state.token,
            hint: 'The token Argos issued for this project',
            onChanged: (_) => state.changed(),
          )
        else
          Row(
            children: [
              Expanded(child: Text('Token: Stored', style: e.body)),
              Btn(
                'Replace',
                onTap: () {
                  state.replacing = true;
                  state.changed();
                },
              ),
            ],
          ),
        const SizedBox(height: Space.s16),
        Rows([
          RowItem(
            name: 'Model',
            description: 'What looks at the pictures',
            value: state.modelRef.trim().isEmpty ? 'Not set' : state.modelRef,
            onTap: () => unawaited(state.pickModel(context)),
          ),
        ]),
        const SizedBox(height: Space.s12),
        Text(
          'Sends each changed screen to this model. It never approves anything '
          'in Argos.',
          style: e.small.tint(e.muted),
        ),
        if (state.enabled) ...[
          const SizedBox(height: Space.s16),
          const Label('First look by quick decisions'),
          const SizedBox(height: Space.s8),
          Segmented(
            labels: const ['Off', 'Record only', 'On'],
            index: switch (state.firstLook) {
              'record' => 1,
              'decide' => 2,
              _ => 0,
            },
            onChanged: (i) {
              state.firstLook = const ['', 'record', 'decide'][i];
              state.changed();
            },
          ),
          const SizedBox(height: Space.s8),
          Text(switch (state.firstLook) {
            'record' =>
              'Quick decisions answer too, and only the check\u2019s words '
                  'change.',
            'decide' =>
              'Quick decisions look first. The model above checks what they '
                  'flag.',
            _ => 'The model above looks at every picture.',
          }, style: e.small.tint(e.muted)),
          if (!state.model.hasQuickDecisionsModel) ...[
            const SizedBox(height: Space.s8),
            Text(
              'Choose a quick decisions model in Settings \u203a Inference '
              'first.',
              style: e.small.tint(e.warn),
            ),
          ],
        ],
        if (missing != null) ...[
          const SizedBox(height: Space.s8),
          Text(missing, style: e.small.tint(e.warn)),
        ],
        if (state.error != null) ...[
          const SizedBox(height: Space.s8),
          Text(state.error!, style: e.small.tint(e.err)),
        ],
      ],
    );
  }
}

/// Picks one provider/model reference: the models the host serves, with a
/// field that filters them or names one outright, the same shape the Default
/// model row's picker uses. A tap chooses a row; Save stores the chosen one.
Future<String?> _pickModel(
  BuildContext context,
  String current,
  List<ModelChoice> models,
) async {
  final filter = TextEditingController();
  try {
    var chosen = current;
    final answer = await Sheet.show<String>(
      context,
      Sheet(
        title: 'Picture review model',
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
            final (provider, model) = ModelChoice.split(typed);
            final useTyped =
                provider.isNotEmpty &&
                    model.isNotEmpty &&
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
                    'No model matches. Type one as provider/model above.',
                    style: e.small.tint(e.muted),
                  )
                else
                  Rows([
                    if (useTyped != null)
                      RowItem(
                        name: useTyped,
                        description: 'Use this model as typed',
                        mono: true,
                        value: useTyped == chosen ? 'Current' : null,
                        selected: useTyped == chosen,
                        onTap: () => setSheet(() => chosen = useTyped),
                      ),
                    for (final choice in visible)
                      RowItem(
                        name: choice.ref,
                        description: choice.thinkingLevels.isEmpty
                            ? 'No thinking levels reported'
                            : 'thinking ${choice.thinkingLevels.join(', ')}',
                        mono: true,
                        value: choice.ref == chosen ? 'Current' : null,
                        selected: choice.ref == chosen,
                        onTap: () => setSheet(() => chosen = choice.ref),
                      ),
                  ]),
              ],
            );
          },
        ),
      ),
    );
    return answer;
  } finally {
    filter.dispose();
  }
}
