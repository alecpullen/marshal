import 'dart:async';

import '../../model/factory_store.dart' show DefaultReach;
import '../../model/inference_model.dart';
import '../../model/model_choices.dart';
import '../../model/model_words.dart';
import '../../model/order_model.dart';
import '../kit/kit.dart';
import '../shared/model_picker_sheet.dart';

/// Chooses who does a role by default: a group, or one exact model, and the
/// effort its work starts at (model groups G5, G7).
Future<void> showDefaultRoleSheet(
  BuildContext context, {
  required OrderModel order,
  required OrderSide side,
  required DefaultReach? reach,
}) => Sheet.show<void>(
  context,
  Sheet(
    title: side == OrderSide.builds
        ? 'Who builds by default'
        : 'Who reviews by default',
    child: _DefaultRoleSheetBody(order: order, side: side, reach: reach),
  ),
);

class _DefaultRoleSheetBody extends StatefulWidget {
  const _DefaultRoleSheetBody({
    required this.order,
    required this.side,
    required this.reach,
  });

  final OrderModel order;
  final OrderSide side;
  final DefaultReach? reach;

  @override
  State<_DefaultRoleSheetBody> createState() => _DefaultRoleSheetBodyState();
}

class _DefaultRoleSheetBodyState extends State<_DefaultRoleSheetBody> {
  String _group = '';
  String _model = '';
  String _thinking = '';
  bool _exact = false;
  bool _saving = false;
  String? _refusal;

  OrderModel get _order => widget.order;

  @override
  void initState() {
    super.initState();
    final role = _order.defaultFor(widget.side);
    if (role.group.isNotEmpty) {
      _group = role.group;
      _thinking = role.thinking;
    } else if (role.model.isNotEmpty) {
      _exact = true;
      _model = role.model;
      _thinking = role.thinking;
    }
    // An unset default, or one naming a plain pool, keeps nothing selected: a
    // group is chosen only when the person chooses one.
    if (!_levels.contains(_thinking)) _thinking = '';
  }

  List<ModelChoice> get _choices {
    final config = _order.models;
    return config == null ? const [] : modelChoicesOf(config);
  }

  List<String> get _levels {
    if (_group.isNotEmpty) {
      final group = _order.groups.where((g) => g.name == _group).firstOrNull;
      if (group == null || group.models.isEmpty) return const [];
      List<String>? common;
      for (final model in group.models) {
        final levels = thinkingLevelsFor(_choices, model.model);
        if (common == null) {
          common = [...levels];
        } else {
          common = [
            for (final level in common)
              if (levels.contains(level)) level,
          ];
        }
      }
      return common ?? const [];
    }
    if (_exact && _model.isNotEmpty) {
      return thinkingLevelsFor(_choices, _model);
    }
    return const [];
  }

  Future<void> _pickModel() async {
    final picked = await showModelPickerSheet(
      context,
      title: 'One exact model',
      current: _model,
      choices: _choices,
    );
    if (picked == null || picked.isEmpty || !mounted) return;
    setState(() {
      _exact = true;
      _group = '';
      _model = picked;
      final levels = thinkingLevelsFor(_choices, picked);
      if (!levels.contains(_thinking)) _thinking = '';
    });
  }

  Future<void> _save() async {
    if (_saving) return;
    final group = _exact ? '' : _group;
    final model = _exact ? _model : '';
    if (group.isEmpty && model.isEmpty) return;
    setState(() {
      _saving = true;
      _refusal = null;
    });
    await _order.setDefault(
      widget.side,
      group: group,
      model: model,
      thinking: _thinking,
    );
    if (!mounted) return;
    final refused = _order.refusal ?? _order.note;
    if (refused != null) {
      setState(() {
        _saving = false;
        _refusal = refused;
      });
      return;
    }
    Navigator.of(context).maybePop();
  }

  String _reachWords(DefaultReach r) {
    final follow = r.working + r.waiting;
    final items = follow == 1 ? '1 item follows' : '$follow items follow';
    final working = r.working == 1
        ? '1 is working and changes at its next turn'
        : '${r.working} are working and change at their next turn';
    final waiting = r.waiting == 1
        ? '1 is waiting'
        : '${r.waiting} are waiting';
    final own = r.own == 1
        ? '1 item has a model of its own and stays as it is'
        : '${r.own} items have a model of their own and stay as they are';
    return '$items this default. $working, and $waiting. $own.';
  }

  static String _capital(String word) =>
      word.isEmpty ? word : '${word[0].toUpperCase()}${word.substring(1)}';

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final groups = _order.groups;
    final exact = 0;
    final options = <OptionItem>[
      for (final group in groups)
        OptionItem(
          group.name,
          description: [
            for (final model in group.models)
              inferenceProviderName(
                providerOfModel(model.model),
                _order.models,
              ),
          ].join(', '),
        ),
      const OptionItem(
        'One exact model',
        description: 'No sharing between providers',
      ),
    ];
    final chosen = _exact
        ? {groups.length + exact}
        : {
            for (final (i, group) in groups.indexed)
              if (group.name == _group) i,
          };
    final levels = _levels;
    final reach = widget.reach;
    final canSave =
        !_saving &&
        ((_exact && _model.isNotEmpty) || (!_exact && _group.isNotEmpty));
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        OptionList(
          options: options,
          chosen: chosen,
          onChoose: _saving
              ? null
              : (i) {
                  setState(() {
                    _refusal = null;
                    if (i < groups.length) {
                      _group = groups[i].name;
                      _exact = false;
                      _model = '';
                    } else {
                      _exact = true;
                      _group = '';
                    }
                    if (!_levels.contains(_thinking)) _thinking = '';
                  });
                },
        ),
        if (_exact) ...[
          const SizedBox(height: Space.s12),
          Btn(
            _model.isEmpty
                ? 'Choose a model'
                : modelDisplayName(modelName(_model)),
            opens: true,
            expand: true,
            semanticLabel: 'One exact model',
            onTap: _saving ? null : () => unawaited(_pickModel()),
          ),
        ],
        if (levels.isNotEmpty || _group.isNotEmpty || _exact) ...[
          const SizedBox(height: Space.s16),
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
        if (reach != null) ...[
          const SizedBox(height: Space.s16),
          Text('What changes', style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s4),
          Text(_reachWords(reach), style: e.body),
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
              'Change the default',
              onTap: canSave ? () => _save() : null,
              reason: !canSave && !_saving ? 'Choose a group or a model' : null,
            ),
          ],
        ),
      ],
    );
  }
}
