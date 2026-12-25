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
  final missing = state.missingPart;
  final done = (!state.enabled || missing == null) && !state.saving;
  return Sheet(
    title: 'Picture review',
    actions: [
      Btn.primary(
        'Done',
        onTap: done ? () => unawaited(state.done(context)) : null,
      ),
      Btn('Cancel', onTap: () => Navigator.maybePop(context)),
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
    url.text = projectUrl;
  }

  final ProjectModel model;
  bool enabled = false;
  String projectUrl = '';
  String modelRef = '';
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

  Future<void> done(BuildContext context) async {
    if (saving) return;
    // Capture what Done saves before the store awaits, so a field edited or a
    // sheet dismissed during the store cannot rewrite what was chosen.
    final wantEnabled = enabled;
    final wantUrl = projectUrl;
    final wantModel = modelRef;
    var baseDraft = model.draft;
    final typed = showTokenField ? token.text.trim() : '';
    saving = true;
    error = null;
    changed();
    try {
      if (typed.isNotEmpty &&
          (wantEnabled || pictureReviewTokenRef(wantUrl).isNotEmpty)) {
        final stored = await model.storePictureReviewToken(
          typed,
          projectUrl: wantUrl,
        );
        if (!stored) {
          if (!_disposed && context.mounted) {
            error =
                'The project changed while the token was being stored. '
                'Open the sheet and try again.';
            saving = false;
            changed();
          }
          return;
        }
        token.clear();
        // The store put the reference into a fresh copy of the draft.
        baseDraft = model.draft;
      }
      if (baseDraft == null ||
          model.draft == null ||
          !identical(model.draft, baseDraft)) {
        if (!_disposed && context.mounted) Navigator.maybePop(context);
        return;
      }
      model.setPictureReviewEnabled(wantEnabled);
      model.setPictureReviewProjectUrl(wantUrl);
      model.setPictureReviewModel(wantModel);
      if (context.mounted) Navigator.maybePop(context);
    } catch (cause) {
      error = describeFailure(cause);
      saving = false;
      changed();
    }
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
    final missing = state.missingPart;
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
            if (pictureReviewTokenRef(next) !=
                pictureReviewTokenRef(state.projectUrl)) {
              // A token typed for the old project must not ride along to the
              // new one, and a stored token for the new one is shown again.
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
        if (state.enabled && missing != null) ...[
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
/// model row's picker uses.
Future<String?> _pickModel(
  BuildContext context,
  String current,
  List<ModelChoice> models,
) async {
  final filter = TextEditingController(text: current);
  try {
    final answer = await Sheet.show<String>(
      context,
      Sheet(
        title: 'Picture review model',
        actions: [
          Btn.primary(
            'Save',
            onTap: () => Navigator.maybePop(context, filter.text.trim()),
          ),
        ],
        child: _ModelPicker(filter: filter, current: current, models: models),
      ),
    );
    return answer;
  } finally {
    filter.dispose();
  }
}

class _ModelPicker extends StatefulWidget {
  const _ModelPicker({
    required this.filter,
    required this.current,
    required this.models,
  });

  final TextEditingController filter;
  final String current;
  final List<ModelChoice> models;

  @override
  State<_ModelPicker> createState() => _ModelPickerState();
}

class _ModelPickerState extends State<_ModelPicker> {
  @override
  void initState() {
    super.initState();
    widget.filter.addListener(_changed);
  }

  @override
  void dispose() {
    widget.filter.removeListener(_changed);
    super.dispose();
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final typed = widget.filter.text.trim();
    final needle = typed.toLowerCase();
    final visible = [
      for (final choice in widget.models)
        if (needle.isEmpty || choice.ref.toLowerCase().contains(needle)) choice,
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
          controller: widget.filter,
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
                value: useTyped == widget.current ? 'Current' : null,
                onTap: () => Navigator.maybePop(context, useTyped),
              ),
            for (final choice in visible)
              RowItem(
                name: choice.ref,
                description: choice.thinkingLevels.isEmpty
                    ? 'No thinking levels reported'
                    : 'thinking ${choice.thinkingLevels.join(', ')}',
                mono: true,
                value: choice.ref == widget.current ? 'Current' : null,
                onTap: () => Navigator.maybePop(context, choice.ref),
              ),
          ]),
      ],
    );
  }
}
