import '../../model/model_choices.dart';
import '../kit/kit.dart';
import '../shared/model_picker_sheet.dart';

/// What a person retries a failure with (factory decision 7): the
/// `{model, thinking}` the implementer alone runs on, how many more rounds it
/// may take, and the note the retry carries as its reason.
class RecoveryChoice {
  const RecoveryChoice({
    this.route = const RouteSpec(),
    this.rounds = 1,
    this.note = 'Continue',
  });

  /// The implementer's own route, or empty to keep the routing the item
  /// already has.
  final RouteSpec route;

  /// How many more rounds to allow.
  final int rounds;

  /// Why the work goes on, in the person's own words: the retry's reason.
  final String note;

  @override
  String toString() =>
      'RecoveryChoice('
      '${route.isEmpty ? 'current route' : route.label}, +$rounds, "$note")';
}

/// Why [choice] cannot be sent, in words, or null when it can.
String? retryProblem(RecoveryChoice choice) {
  if (choice.rounds < 1) return needsRoundsNote;
  if (choice.note.trim().isEmpty) return needsNoteNote;
  return null;
}

/// Why a retry with no round is drawn disabled.
const needsRoundsNote = 'A retry needs at least one round';

/// Why a retry with nothing to say is drawn disabled.
const needsNoteNote = 'A retry needs a note';

/// The model choice that keeps the routing the item already has.
const keepModelLabel = 'Keep the current model';

/// The thinking choice that keeps the level in force.
const keepThinkingLabel = 'Keep the current thinking';

/// A retry's settings, inline in its ask card: the model and thinking the
/// implementer runs on, how many more rounds to allow, and the note that says
/// why.
///
/// The card carries them because a retry is a decision about *how* the work
/// goes on, and a person who has to open another screen to make it has lost
/// the failure they were reading. What the person chose is reported as they
/// choose it: the card's one action is the retry, and it sends these fields.
class RecoveryForm extends StatefulWidget {
  const RecoveryForm({
    super.key,
    required this.models,
    required this.onChanged,
    this.enabled = true,
  });

  /// The models the host serves, offered to the picker and to the thinking
  /// menu. Empty leaves the current model as the only choice, which is what an
  /// unreadable list is worth rather than a picker that offers nothing.
  final List<ModelChoice> models;

  /// Reports what the fields hold now, on every change.
  final ValueChanged<RecoveryChoice> onChanged;

  /// Whether the fields can be used now: false while the retry is in flight.
  final bool enabled;

  @override
  State<RecoveryForm> createState() => _RecoveryFormState();
}

class _RecoveryFormState extends State<RecoveryForm> {
  final _rounds = TextEditingController(text: '1');
  final _note = TextEditingController(text: 'Continue');

  /// The model chosen, or empty for the one the item already runs.
  String _model = '';

  /// The thinking level chosen, or empty to keep the one in force. Offered
  /// only while the model is the person's own: a level on the item's existing
  /// route would be a second, contradictory answer.
  String _thinking = '';

  @override
  void dispose() {
    _rounds.dispose();
    _note.dispose();
    super.dispose();
  }

  /// The choice the fields hold now: what the retry sends, and what decides
  /// whether it can be sent at all.
  RecoveryChoice get _choice => RecoveryChoice(
    route: RouteSpec(model: _model, thinking: _thinking),
    rounds: int.tryParse(_rounds.text.trim()) ?? 0,
    note: _note.text.trim(),
  );

  void _report() => widget.onChanged(_choice);

  void _chooseModel(String model) {
    setState(() {
      _model = model;
      // A level belongs to a model: keeping one while the model changes would
      // send a level the new model may not offer.
      _thinking = '';
    });
    _report();
  }

  void _chooseThinking(String thinking) {
    setState(() => _thinking = thinking);
    _report();
  }

  Future<void> _pick(BuildContext context) async {
    final ref = await showModelPickerSheet(
      context,
      title: 'Implementer model for the retry',
      current: _model,
      choices: widget.models,
      allowClear: true,
      clearLabel: keepModelLabel,
    );
    if (ref == null) return;
    _chooseModel(ref);
  }

  /// The thinking menu: the level in force first, because keeping it is the
  /// answer that changes nothing else. Offered only once the model is the
  /// person's own: a level alone is a route the bridge refuses, since it names
  /// neither a model nor a profile.
  Widget _thinkingMenu() {
    final e = Ember.of(context);
    final keeping = _thinking.isEmpty;
    final levels = thinkingLevelsFor(widget.models, _model);
    final usable = widget.enabled && _model.isNotEmpty;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text('Thinking', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Align(
          alignment: Alignment.centerLeft,
          child: Menu(
            choices: [
              MenuChoice(
                keepThinkingLabel,
                "The model's own effort",
                onSelect: () => _chooseThinking(''),
              ),
              for (final level in levels)
                MenuChoice(
                  level,
                  level == _thinking ? 'In force now' : 'Use $level',
                  onSelect: () => _chooseThinking(level),
                ),
            ],
            anchor: (context, toggle) => Btn(
              keeping ? keepThinkingLabel : _thinking,
              icon: Glyphs.chevron_down,
              onTap: usable ? toggle : null,
            ),
          ),
        ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text('Model', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            _model.isEmpty ? keepModelLabel : _model,
            icon: Glyphs.chevron_down,
            onTap: widget.enabled ? () => _pick(context) : null,
          ),
        ),
        const SizedBox(height: Space.s12),
        _thinkingMenu(),
        const SizedBox(height: Space.s12),
        Field(
          label: 'Extra rounds',
          controller: _rounds,
          hint: '1',
          enabled: widget.enabled,
          onChanged: (_) => _report(),
        ),
        const SizedBox(height: Space.s12),
        Field(
          label: 'Note',
          controller: _note,
          hint: 'Why the work goes on',
          enabled: widget.enabled,
          onChanged: (_) => _report(),
        ),
      ],
    );
  }
}
