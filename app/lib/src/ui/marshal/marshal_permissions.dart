import 'dart:async';

import '../../model/fleet_store.dart' show describeFailure;
import '../../model/marshal_access_model.dart'
    show marshalAccessFields, marshalAuthorityField;
import '../../model/marshal_model.dart';
import '../kit/kit.dart';

/// What the open task's session may do in the factory: the read-only
/// effective access, with each field's value and whether it comes from the
/// project or from the session, and a read that failed without disturbing
/// the rest of the task.
///
/// Nothing here writes: a session override is set from the session, and this
/// is a report of what is in force (access decision 2).
class MarshalPermissions extends StatefulWidget {
  const MarshalPermissions({super.key, required this.model});

  final MarshalModel model;

  @override
  State<MarshalPermissions> createState() => _MarshalPermissionsState();
}

class _MarshalPermissionsState extends State<MarshalPermissions> {
  bool _reading = true;
  String? _failure;
  MarshalAccessView? _view;

  @override
  void initState() {
    super.initState();
    unawaited(_read());
  }

  @override
  void didUpdateWidget(MarshalPermissions old) {
    super.didUpdateWidget(old);
    if (old.model != widget.model) {
      _view = null;
      _failure = null;
      _reading = true;
      unawaited(_read());
    }
  }

  Future<void> _read() async {
    try {
      final view = await widget.model.readAccess();
      if (!mounted) return;
      setState(() {
        _view = view;
        _failure = null;
        _reading = false;
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _failure = describeFailure(error);
        _reading = false;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final view = _view;
    final failure = _failure;
    if (_reading) return const StateMessage.loading(lines: 2);
    if (failure != null) {
      // The failure is this sheet's alone: the conversation behind it is as it
      // was.
      return Text(failure, style: e.small.tint(e.err));
    }
    if (view == null) {
      return Text(
        'What this task may do in the factory is not reported.',
        style: e.small.tint(e.muted),
      );
    }
    if (view.state != 'connected') {
      // The bridge answers 200 in every state, and a view that is not
      // connected carries an unresolved effective layer (a host-local task
      // with no candidates, an ambiguous enrollment, a project the session is
      // not associated with). Drawing those as denials would be a report the
      // bridge never made.
      return Text(_stateWords(view.state), style: e.small.tint(e.muted));
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Rows([
          for (final (field, label) in marshalAccessFields)
            RowItem(
              name: label,
              description: _sourceWords(field, view),
              value: _fieldWords(field, view),
            ),
          RowItem(
            name: 'Approve on its own authority',
            description: _sourceWords(marshalAuthorityField, view),
            value: _fieldWords(marshalAuthorityField, view),
          ),
        ]),
        if (view.override != null) ...[
          const SizedBox(height: Space.s8),
          Text(
            'This session has its own access. It is set from the session, '
            'not here.',
            style: e.small.tint(e.muted),
          ),
        ],
      ],
    );
  }

  /// Where one field's value comes from: the session's own layer when it
  /// carries the field, and the project's otherwise.
  static String _sourceWords(String field, MarshalAccessView view) {
    final override = view.override;
    final fromSession =
        override != null && _set(override.access, field) != _unset;
    return fromSession ? 'From this session' : 'From the project';
  }

  /// Why a view that is not connected reports no access: the bridge's own
  /// state in a person's words, and never a denial it did not compute.
  static String _stateWords(String state) => switch (state) {
    'unavailable' =>
      'This session has no project the daemon tracks yet, so what it may do '
          'in the factory is not known.',
    'ambiguous' =>
      'This session could be on more than one project, so what it may do in '
          'the factory is not resolved.',
    'unauthorized' =>
      'This session is not associated with the project it named, so what it '
          'may do in the factory is not known.',
    'unsupported' =>
      'This daemon has no Studio connection, so what this session may do in '
          'the factory is not reported.',
    _ =>
      'This session is not connected, so what it may do in the factory is '
          'not known.',
  };

  /// A field's effective value in words. The bridge resolves `effective`, so
  /// the row reports it rather than recomputing another surface's policy.
  static String _fieldWords(String field, MarshalAccessView view) {
    if (field == marshalAuthorityField) {
      return switch (view.effective.approvalAuthority) {
        'standing' => 'Standing',
        'user_directed' => 'When you direct it',
        _ => 'None',
      };
    }
    return _bool(view.effective, field) == true ? 'Allowed' : 'Not allowed';
  }

  /// Whether a layer states this field at all, as a sentinel distinct from
  /// false: an explicit false is a denial, and an unset field inherits.
  static int get _unset => 2;

  static int _set(MarshalFactoryAccess access, String field) {
    if (field == marshalAuthorityField) {
      return access.approvalAuthority == null ? _unset : 1;
    }
    final value = _bool(access, field);
    if (value == null) return _unset;
    return value ? 1 : 0;
  }

  static bool? _bool(MarshalFactoryAccess access, String field) =>
      switch (field) {
        'read' => access.read,
        'createDraft' => access.createDraft,
        'editDraft' => access.editDraft,
        'answerQuestion' => access.answerQuestion,
        'approveAndQueue' => access.approveAndQueue,
        'operate' => access.operate,
        'merge' => access.merge,
        _ => null,
      };
}
