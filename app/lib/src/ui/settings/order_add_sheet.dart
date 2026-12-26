import 'dart:async';

import '../../model/model_choices.dart';
import '../../model/model_words.dart';
import '../../model/order_model.dart';
import '../kit/kit.dart';
import '../shared/model_picker_sheet.dart';

/// Asks what to add to a list, or, with [editing], which model and effort one of
/// its rows runs. Answers the reference and the effort ("" for the model's
/// own), or null when it was closed.
Future<({String model, String thinking})?> showOrderSheet(
  BuildContext context, {
  required String list,
  required OrderSide side,
  required List<OrderAddition> additions,
  OrderAddition? editing,
}) => Sheet.show<({String model, String thinking})>(
  context,
  Sheet(
    title: editing?.name ?? 'Add to $list',
    child: _OrderSheet(
      list: list,
      side: side,
      additions: additions,
      editing: editing,
    ),
  ),
);

/// The body of the add sheet: a provider, a model of it, and an effort. The
/// confirm is inside the body, because its state is the body's.
class _OrderSheet extends StatefulWidget {
  const _OrderSheet({
    required this.list,
    required this.side,
    required this.additions,
    this.editing,
  });

  final String list;
  final OrderSide side;
  final List<OrderAddition> additions;
  final OrderAddition? editing;

  @override
  State<_OrderSheet> createState() => _OrderSheetState();
}

class _OrderSheetState extends State<_OrderSheet> {
  /// The provider chosen: the row being edited, or one picked from the list.
  String? _provider;
  String _model = '';
  String _thinking = '';

  @override
  void initState() {
    super.initState();
    final editing = widget.editing;
    if (editing != null) {
      _provider = editing.id;
      _model = editing.model;
      _thinking = editing.thinking;
    }
  }

  OrderAddition? get _chosen {
    for (final addition in widget.additions) {
      if (addition.id == _provider) return addition;
    }
    return widget.editing;
  }

  /// The models of the chosen provider, in the order the host gives them.
  List<ModelChoice> get _models => _chosen?.models ?? const [];

  ModelChoice? get _choice {
    for (final choice in _models) {
      if (choice.ref == _model) return choice;
    }
    return null;
  }

  void _pickProvider(OrderAddition addition) {
    setState(() {
      _provider = addition.id;
      // A provider has one model for a whole side: the one another list of
      // this side already gives it, when there is one.
      _model = addition.model;
      _thinking = addition.thinking;
    });
  }

  Future<void> _pickModel() async {
    final ref = await showModelPickerSheet(
      context,
      title: 'Model',
      current: _model,
      choices: _models,
    );
    if (ref == null || !mounted) return;
    // The picker also answers a typed "provider/model". Only one of the chosen
    // provider's own models is taken: a typed ref for another provider (or an
    // agent under Reviews) would add that provider, not the one chosen here.
    if (!_models.any((m) => m.ref == ref)) return;
    setState(() {
      _model = ref;
      _thinking = '';
    });
  }

  void _confirm() {
    if (_provider == null || _model.isEmpty) return;
    Navigator.of(context).maybePop((model: _model, thinking: _thinking));
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final editing = widget.editing;
    final chosen = _chosen;
    final primaryLabel = editing == null ? 'Add to ${widget.list}' : 'Save';
    final ready = _provider != null && _model.isNotEmpty;
    final choice = _choice;
    final notes = [
      if (widget.side == OrderSide.builds && (chosen?.agent ?? false))
        'Runs commands without asking you.',
      if (chosen != null && chosen.model.isNotEmpty && !chosen.listed)
        'It runs this model in High, Normal and Low.',
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          widget.side == OrderSide.builds
              ? 'Builds. It goes at the end, and you can drag it up.'
              : 'Reviews. It goes at the end, and you can drag it up.',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s16),
        if (editing == null)
          Rows([
            for (final addition in widget.additions)
              RowItem(
                name: addition.name,
                description: '',
                value: addition.listed
                    ? 'already here'
                    : addition.problem.isNotEmpty
                    ? addition.problem
                    : addition.fact,
                selected: addition.id == _provider,
                onTap: addition.listed || addition.problem.isNotEmpty
                    ? null
                    : () => _pickProvider(addition),
              ),
          ]),
        if (_provider != null) ...[
          const SizedBox(height: Space.s16),
          Text('Model', style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s6),
          Menu(
            choices: [
              for (final model in _models)
                MenuChoice(
                  modelDisplayName(model.model),
                  '',
                  selected: model.ref == _model,
                  onSelect: () => setState(() {
                    _model = model.ref;
                    _thinking = '';
                  }),
                ),
            ],
            anchor: (context, toggle) => Btn(
              choice == null
                  ? 'Choose a model'
                  : modelDisplayName(choice.model),
              opens: true,
              expand: true,
              onTap: _models.length > 12
                  ? () => unawaited(_pickModel())
                  : toggle,
            ),
          ),
          const SizedBox(height: Space.s16),
          Text('Effort', style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s6),
          Menu(
            choices: [
              MenuChoice(
                "The model's own",
                '',
                selected: _thinking.isEmpty,
                onSelect: () => setState(() => _thinking = ''),
              ),
              for (final level in choice?.thinkingLevels ?? const <String>[])
                MenuChoice(
                  level,
                  '',
                  selected: level == _thinking,
                  onSelect: () => setState(() => _thinking = level),
                ),
            ],
            anchor: (context, toggle) => Btn(
              _thinking.isEmpty ? "The model's own" : _thinking,
              opens: true,
              expand: true,
              onTap: toggle,
            ),
          ),
        ],
        for (final note in notes) ...[
          const SizedBox(height: Space.s16),
          Text(note, style: e.small.tint(e.muted)),
        ],
        const SizedBox(height: Space.s24),
        Wrap(
          alignment: WrapAlignment.end,
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn('Cancel', onTap: () => Navigator.of(context).maybePop()),
            // A disabled primary says what it waits for, as the other sheets do.
            ready
                ? Btn.primary(primaryLabel, onTap: _confirm)
                : Tip(
                    message: _provider == null
                        ? 'Choose a provider first'
                        : 'Choose a model first',
                    child: Btn.primary(primaryLabel),
                  ),
          ],
        ),
      ],
    );
  }
}
