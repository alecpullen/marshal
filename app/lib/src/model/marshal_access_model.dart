import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import '../client/transport.dart';
import 'fleet_store.dart' show describeFailure;

/// What a person may choose for one part of Marshal's factory access.
///
/// Three values, not two: a field left to `inherit` follows the layer beneath
/// it, which is the read-only default for a project and the project's own
/// value for a session. An explicit `deny` is a decision that stays one until
/// it is reset, so it is never the same answer as "nothing said".
enum AccessChoice { inherit, allow, deny }

/// The boolean fields of Marshal's factory access, in the order the section
/// shows them: the wire name, and the label a person reads.
const marshalAccessFields = <(String, String)>[
  ('read', 'Read the factory'),
  ('createDraft', 'Create drafts'),
  ('editDraft', 'Edit drafts'),
  ('answerQuestion', 'Answer questions'),
  ('approveAndQueue', 'Approve and queue'),
];

/// The one field that is a choice of authority rather than a yes or no.
const marshalAuthorityField = 'approvalAuthority';

/// One project's default factory access for Marshal's own session: read from
/// the bridge by the daemon's opaque project id, written back as the whole
/// layer with the version it was read with.
///
/// The write is the whole layer because that is the route's shape: every field
/// is a pointer, and unset inherits. [set] therefore sends the layer that was
/// read with exactly one field changed, so an edit to one row cannot silently
/// clear another — a field this build does not know travels back as it came.
///
/// A write answered `409` is a conflict rather than a failure: the bridge
/// holds a version this screen has not seen, so the model reads the winning
/// value again and keeps the person's choice for them to apply to it.
class MarshalAccessModel extends ChangeNotifier {
  MarshalAccessModel({
    required this.projectId,
    required this.read,
    required this.write,
  });

  /// One loaded view, for a test or the gallery, which reads back what it was
  /// built with and writes nothing.
  ///
  /// [stale] starts it as a write the bridge refused as stale leaves it: the
  /// kept choice drawn above the layer that won, and nothing in flight.
  MarshalAccessModel.fixture({
    this.projectId = 'p-1',
    MarshalAccessView? view,
    bool stale = false,
  }) : _view = view ?? marshalAccessFixture(),
       _loaded = true,
       read = (() async => view ?? marshalAccessFixture()),
       write = ((_) async => view ?? marshalAccessFixture()) {
    if (stale) {
      _stale = true;
      _pendingField = 'createDraft';
      _pendingBool = true;
    }
  }

  /// The daemon's opaque id for the project whose access this edits. Never a
  /// path: the route is keyed by the id alone.
  final String projectId;

  /// GET /api/marshal/access for this project.
  final Future<MarshalAccessView> Function() read;

  /// PUT /api/marshal/access/default.
  final Future<MarshalAccessView> Function(PutMarshalAccessDefaultRequest)
  write;

  MarshalAccessView? _view;
  String? _failure;
  bool _stale = false;
  bool _loading = false;
  bool _saving = false;
  bool _loaded = false;

  /// The one change a refused write tried to make: the field, and the value it
  /// would set it to. [applyPending] reapplies that field to the layer that
  /// won, so the winner's changes to other fields survive.
  String? _pendingField;
  bool? _pendingBool;
  String? _pendingAuthority;

  /// The view the bridge last answered, or null before it has answered.
  MarshalAccessView? get view => _view;

  /// Why the last read or write failed, in the bridge's words.
  String? get failure => _failure;

  /// The last write was refused because the layer had moved. [pending] holds
  /// what the person chose, and [applyPending] writes it onto the new version.
  bool get stale => _stale;

  /// The field whose choice a refused write kept, or null when none is kept.
  String? get pendingField => _pendingField;

  /// The kept choice applied to the layer that won: the layer [applyPending]
  /// would write. Null when there is no kept choice to apply.
  MarshalFactoryAccess? get pending {
    final field = _pendingField;
    final current = _view;
    if (field == null || current == null) return null;
    final base = current.default_.access;
    return field == marshalAuthorityField
        ? _withAuthority(base, _pendingAuthority)
        : _withField(base, field, _pendingBool);
  }

  /// The kept choice in the section's own words: the field's label and the
  /// value it was set to. Null when none is kept.
  String? get pendingWords {
    final field = _pendingField;
    if (field == null) return null;
    final value = field == marshalAuthorityField
        ? _authorityChoiceWords(_pendingAuthority)
        : _boolChoiceWords(_pendingBool);
    return '${_fieldLabel(field)}: $value';
  }

  /// Whether the view has been read at least once.
  bool get loaded => _loaded;

  /// A read is in flight.
  bool get loading => _loading;

  /// A write is in flight.
  bool get saving => _saving;

  /// Whether the bridge lets this surface write at all. It follows the policy
  /// the bridge stores, not the connection state.
  bool get editable => _view?.editable ?? false;

  /// Whether this project has an id to key the route by. A project the
  /// daemon has not minted one for cannot be read or written at all.
  bool get hasProjectId => projectId.trim().isNotEmpty;

  /// The project's stored choice for one boolean field: unset inherits,
  /// true allows and false denies.
  AccessChoice choiceOf(String field) {
    final access = _view?.default_.access;
    final value = _valueOf(access, field);
    if (value == null) return AccessChoice.inherit;
    return value ? AccessChoice.allow : AccessChoice.deny;
  }

  /// The stored authority, or null when it inherits.
  String? get authority => _view?.default_.access.approvalAuthority;

  /// What one field resolves to once every layer is applied, in words.
  ///
  /// It reads the view's `effective`, which the bridge has already resolved,
  /// so the section never recomputes another surface's policy.
  String effectiveWords(String field) {
    final effective = _view?.effective;
    if (field == marshalAuthorityField) {
      return _authorityWords(effective?.approvalAuthority);
    }
    return (_valueOf(effective, field) ?? false) ? 'Allowed' : 'Not allowed';
  }

  /// Reads the project's default layer and what it resolves to.
  Future<void> load() async {
    if (!hasProjectId || _loading) return;
    _loading = true;
    _failure = null;
    notifyListeners();
    try {
      _apply(await read());
    } catch (error) {
      _failure = describeFailure(error);
    } finally {
      _loading = false;
      notifyListeners();
    }
  }

  /// Sets one boolean field, sending the whole layer with that field changed.
  Future<void> set(String field, AccessChoice choice) async {
    final current = _view;
    if (current == null) return;
    final value = _boolOf(choice);
    await _writeLayer(
      _withField(current.default_.access, field, value),
      field: field,
      boolValue: value,
    );
  }

  /// Sets the approval authority, or null to inherit it.
  ///
  /// A null is written as a null rather than kept, because inheriting is a
  /// choice: it hands the field back to the layer beneath.
  Future<void> setAuthority(String? authorityValue) async {
    final base = _view?.default_.access;
    if (base == null) return;
    await _writeLayer(
      _withAuthority(base, authorityValue),
      field: marshalAuthorityField,
      authorityValue: authorityValue,
    );
  }

  /// Writes the choice a stale write kept, rebased on the version that won.
  ///
  /// Only the field the person changed is written: the winner's changes to
  /// other fields survive, rather than being reverted by replaying the layer
  /// the person last saw.
  Future<void> applyPending() async {
    final field = _pendingField;
    final current = _view;
    if (field == null || current == null) return;
    final base = current.default_.access;
    await _writeLayer(
      field == marshalAuthorityField
          ? _withAuthority(base, _pendingAuthority)
          : _withField(base, field, _pendingBool),
      field: field,
      boolValue: _pendingBool,
      authorityValue: _pendingAuthority,
    );
  }

  /// Drops a kept choice without writing it.
  void dismissPending() {
    if (_pendingField == null) return;
    _pendingField = null;
    _pendingBool = null;
    _pendingAuthority = null;
    _stale = false;
    notifyListeners();
  }

  Future<void> _writeLayer(
    MarshalFactoryAccess access, {
    String? field,
    bool? boolValue,
    String? authorityValue,
  }) async {
    final current = _view;
    if (current == null || _saving || !hasProjectId) return;
    if (!editable) {
      _failure = 'This project\'s access cannot be changed from here.';
      notifyListeners();
      return;
    }
    _saving = true;
    _failure = null;
    notifyListeners();
    try {
      _apply(
        await write(
          PutMarshalAccessDefaultRequest(
            projectID: projectId,
            access: access,
            version: current.default_.version,
          ),
        ),
      );
      _stale = false;
      _pendingField = null;
      _pendingBool = null;
      _pendingAuthority = null;
    } on BridgeFailure catch (failure) {
      if (failure.status == 409) {
        // The layer moved. Keep the person's choice, and read what won, so
        // the retry is theirs to make against the value they now see.
        _stale = true;
        _pendingField = field;
        _pendingBool = boolValue;
        _pendingAuthority = authorityValue;
        try {
          _apply(await read());
        } catch (error) {
          _failure = describeFailure(error);
        }
      } else {
        _failure = describeFailure(failure);
      }
    } catch (error) {
      _failure = describeFailure(error);
    } finally {
      _saving = false;
      notifyListeners();
    }
  }

  void _apply(MarshalAccessView view) {
    _view = view;
    _loaded = true;
  }

  static bool? _valueOf(MarshalFactoryAccess? access, String field) {
    if (access == null) return null;
    return switch (field) {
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

  static bool? _boolOf(AccessChoice choice) => switch (choice) {
    AccessChoice.inherit => null,
    AccessChoice.allow => true,
    AccessChoice.deny => false,
  };

  /// A field's label as the section draws it, for [pendingWords].
  static String _fieldLabel(String field) {
    if (field == marshalAuthorityField) return 'Approve on its own authority';
    for (final (wire, label) in marshalAccessFields) {
      if (wire == field) return label;
    }
    return field;
  }

  /// A kept boolean choice in the section's words.
  static String _boolChoiceWords(bool? value) => switch (value) {
    null => 'Inherited',
    true => 'Allowed',
    false => 'Denied',
  };

  /// A kept authority choice in the section's words.
  static String _authorityChoiceWords(String? authority) => switch (authority) {
    'standing' => 'Standing',
    'user_directed' => 'When you direct it',
    'none' => 'None',
    null => 'Inherited',
    _ => authority,
  };

  static String _authorityWords(String? authority) => switch (authority) {
    'standing' => 'Standing',
    'user_directed' => 'When you direct it',
    'none' => 'None',
    _ => 'None',
  };

  /// [access] with one boolean field replaced and every other field exactly as
  /// it was read — including the ones this build draws no control for.
  ///
  /// The comparison is per field rather than a `??` default, because `null` is
  /// a value here: it is the inherit a person chooses, and defaulting it to the
  /// stored field would make "Inherit" impossible to set.
  static MarshalFactoryAccess _withField(
    MarshalFactoryAccess base,
    String field,
    bool? value,
  ) => MarshalFactoryAccess(
    read: field == 'read' ? value : base.read,
    createDraft: field == 'createDraft' ? value : base.createDraft,
    editDraft: field == 'editDraft' ? value : base.editDraft,
    answerQuestion: field == 'answerQuestion' ? value : base.answerQuestion,
    approveAndQueue: field == 'approveAndQueue' ? value : base.approveAndQueue,
    approvalAuthority: base.approvalAuthority,
    operate: field == 'operate' ? value : base.operate,
    operateAuthority: base.operateAuthority,
    merge: base.merge,
    mergeAuthority: base.mergeAuthority,
    mergeStanding: base.mergeStanding,
  );

  /// [base] with its approval authority replaced and every other field exactly
  /// as it was read.
  static MarshalFactoryAccess _withAuthority(
    MarshalFactoryAccess base,
    String? authority,
  ) => MarshalFactoryAccess(
    read: base.read,
    createDraft: base.createDraft,
    editDraft: base.editDraft,
    answerQuestion: base.answerQuestion,
    approveAndQueue: base.approveAndQueue,
    approvalAuthority: authority,
    operate: base.operate,
    operateAuthority: base.operateAuthority,
    merge: base.merge,
    mergeAuthority: base.mergeAuthority,
    mergeStanding: base.mergeStanding,
  );
}

/// One view with nothing stored for it: the read-only default as the bridge
/// resolves it, editable, on project `p-1`.
///
/// It is what a test and the gallery start from, and it lives here rather than
/// as a constructor on the generated class so the contract module stays
/// generated.
MarshalAccessView marshalAccessFixture({
  String projectId = 'p-1',
  MarshalFactoryAccess? stored,
  MarshalFactoryAccess? effective,
  bool editable = true,
  String version = 'v1',
}) => MarshalAccessView(
  state: 'connected',
  projectID: projectId,
  default_: MarshalAccessLayer(
    access: stored ?? const MarshalFactoryAccess(),
    version: version,
  ),
  effective: effective ?? _resolved(stored ?? const MarshalFactoryAccess()),
  editable: editable,
);

/// The read-only default with [stored] applied on top, as the bridge resolves
/// a project's layer: a field the layer leaves unset keeps the default.
MarshalFactoryAccess _resolved(MarshalFactoryAccess stored) =>
    MarshalFactoryAccess(
      read: stored.read ?? true,
      createDraft: stored.createDraft ?? false,
      editDraft: stored.editDraft ?? false,
      answerQuestion: stored.answerQuestion ?? false,
      approveAndQueue: stored.approveAndQueue ?? false,
      approvalAuthority: stored.approvalAuthority ?? 'none',
      operate: stored.operate ?? false,
      operateAuthority: stored.operateAuthority ?? 'none',
      merge: stored.merge ?? false,
      mergeAuthority: stored.mergeAuthority ?? 'none',
      mergeStanding: stored.mergeStanding,
    );
