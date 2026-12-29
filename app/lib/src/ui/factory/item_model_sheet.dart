import 'dart:async';

import '../../model/fleet_store.dart' show describeFailure;
import '../../model/inference_model.dart' show modelName;
import '../../model/model_choices.dart';
import '../../model/model_words.dart';
import '../kit/kit.dart';
import '../shared/model_picker_sheet.dart';

/// Who builds or reviews one approved item (model groups G6, G10).
Future<void> showItemModelSheet(
  BuildContext context, {
  required RouteRole role,
  required bool follows,
  required String defaultWords,
  required String current,
  String currentThinking = '',
  required List<ModelChoice> models,
  required Future<void> Function() onDefault,
  required Future<void> Function(String model, String thinking) onModel,
}) => Sheet.show<void>(
  context,
  Sheet(
    title: role == RouteRole.reviewer ? 'Who reviews' : 'Who builds',
    child: _ItemModelSheetBody(
      role: role,
      follows: follows,
      defaultWords: defaultWords,
      current: current,
      currentThinking: currentThinking,
      models: models,
      onDefault: onDefault,
      onModel: onModel,
    ),
  ),
);

class _ItemModelSheetBody extends StatefulWidget {
  const _ItemModelSheetBody({
    required this.role,
    required this.follows,
    required this.defaultWords,
    required this.current,
    required this.currentThinking,
    required this.models,
    required this.onDefault,
    required this.onModel,
  });

  final RouteRole role;
  final bool follows;
  final String defaultWords;
  final String current;
  final String currentThinking;
  final List<ModelChoice> models;
  final Future<void> Function() onDefault;
  final Future<void> Function(String model, String thinking) onModel;

  @override
  State<_ItemModelSheetBody> createState() => _ItemModelSheetBodyState();
}

class _ItemModelSheetBodyState extends State<_ItemModelSheetBody> {
  late bool _follows;
  late String _model;
  late String _thinking;
  bool _saving = false;
  String? _refusal;

  @override
  void initState() {
    super.initState();
    _follows = widget.follows;
    _model = widget.follows ? '' : widget.current;
    // A stored effort the chosen model no longer offers is not seeded, so
    // the sheet never shows *Default* while saving a stale level.
    final levels = _model.isEmpty
        ? const <String>[]
        : thinkingLevelsFor(widget.models, _model);
    _thinking = !widget.follows && levels.contains(widget.currentThinking)
        ? widget.currentThinking
        : '';
  }

  List<String> get _levels => _model.isEmpty
      ? const <String>[]
      : thinkingLevelsFor(widget.models, _model);

  Future<void> _pickModel() async {
    final picked = await showModelPickerSheet(
      context,
      title: 'Another model',
      current: _model,
      choices: widget.models,
    );
    if (picked == null || picked.isEmpty || !mounted) return;
    setState(() {
      final same = picked == _model;
      _model = picked;
      final levels = thinkingLevelsFor(widget.models, picked);
      if (!same || !levels.contains(_thinking)) _thinking = '';
    });
  }

  Future<void> _save() async {
    if (_saving) return;
    if (!_follows && _model.isEmpty) return;
    setState(() {
      _saving = true;
      _refusal = null;
    });
    try {
      if (_follows) {
        await widget.onDefault();
      } else {
        await widget.onModel(_model, _thinking);
      }
    } catch (failure) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _refusal = describeFailure(failure);
      });
      return;
    }
    if (!mounted) return;
    Navigator.of(context).maybePop();
  }

  static String _capital(String word) =>
      word.isEmpty ? word : '${word[0].toUpperCase()}${word.substring(1)}';

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final levels = _levels;
    final canSave = !_saving && (_follows || _model.isNotEmpty);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        OptionList(
          options: [
            OptionItem('Project default', description: widget.defaultWords),
            OptionItem('Another model', description: _follows ? '' : _model),
          ],
          chosen: {_follows ? 0 : 1},
          onChoose: _saving
              ? null
              : (i) => setState(() {
                  _follows = i == 0;
                  _refusal = null;
                }),
        ),
        const SizedBox(height: Space.s12),
        Text(
          _follows
              ? 'Follows the default when it changes'
              : 'Chosen for this item. A new default does not change it.',
          style: e.small.tint(e.muted),
        ),
        if (!_follows) ...[
          const SizedBox(height: Space.s12),
          Btn(
            _model.isEmpty
                ? 'Choose a model'
                : modelDisplayName(modelName(_model)),
            opens: true,
            expand: true,
            semanticLabel: 'Another model',
            onTap: _saving ? null : () => unawaited(_pickModel()),
          ),
          if (_model.isNotEmpty && levels.isNotEmpty) ...[
            const SizedBox(height: Space.s12),
            Text('Effort', style: e.small.tint(e.muted)),
            const SizedBox(height: Space.s6),
            Segmented(
              labels: ['Default', for (final level in levels) _capital(level)],
              index: levels.indexOf(_thinking) + 1,
              onChanged: (i) {
                if (_saving) return;
                setState(() {
                  _thinking = i == 0 ? '' : levels[i - 1];
                });
              },
            ),
          ],
        ],
        if (_refusal case final refusal?) ...[
          const SizedBox(height: Space.s12),
          Text('Not saved: $refusal', style: e.small.tint(e.err)),
        ],
        const SizedBox(height: Space.s24),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          alignment: WrapAlignment.end,
          children: [
            Btn(
              'Cancel',
              onTap: _saving ? null : () => Navigator.of(context).maybePop(),
            ),
            Btn.primary(
              _follows ? 'Follow the default' : 'Change the model',
              onTap: canSave ? () => _save() : null,
              reason: !canSave && !_saving ? 'Choose a model' : null,
            ),
          ],
        ),
      ],
    );
  }
}
