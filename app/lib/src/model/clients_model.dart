import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'section_model.dart';

// A client's own types reach their screens through the model, so `ui/` reads
// `model/` and never `client/` (test/boundary_test.dart).
export '../client/contract.g.dart'
    show
        ApprovalAuthority,
        CreateClientResult,
        FactoryGrantState,
        MCPClient,
        MCPFactoryProjectGrant,
        MergeStandingGrant;

/// A project a grant can be written for: the root a person knows it by, and the
/// opaque id the bridge keys its grants by. They are not interchangeable: the
/// grant routes know nothing of a root.
typedef GrantProject = ({String root, String id});

/// The MCP tab's clients and their factory grants (F7 decision 5).
///
/// A client's token is shown once, by [create], and never stored here: the
/// section has no way to read one back because the bridge never sends one
/// again.
class ClientsModel extends SectionModel<MCPClient> {
  ClientsModel(BridgeClient bridge, {List<GrantProject> projects = const []})
    : _bridge = bridge,
      _projects = List.unmodifiable(projects),
      _fixture = null;

  /// A section with rows and no bridge, for the gallery and the screens the
  /// enforcement tests pump.
  ClientsModel.fixture(
    List<MCPClient> rows, {
    List<GrantProject> projects = const [],
  }) : _bridge = null,
       _projects = List.unmodifiable(projects),
       _fixture = rows;

  final BridgeClient? _bridge;
  final List<MCPClient>? _fixture;

  List<GrantProject> _projects;

  /// The projects a grant can be written for, as the fleet reports them.
  List<GrantProject> get projects => _projects;

  /// The host's projects are now [next]. An open detail lists them at once,
  /// and nothing else about it changes.
  void setProjects(List<GrantProject> next) {
    if (listEquals(next, _projects)) return;
    _projects = List.unmodifiable(next);
    notifyListeners();
  }

  @override
  Future<List<MCPClient>> fetch() async =>
      _fixture ?? await _requireBridge().clients();

  @override
  Object keyOf(MCPClient client) => client.id;

  @override
  bool isNew(MCPClient client) => false;

  @override
  Future<MCPClient> persist(MCPClient client) =>
      throw StateError('a client is registered through its create form');

  /// The row a "New client" action opens: an empty one, whose detail is the
  /// create form.
  static MCPClient blank() =>
      const MCPClient(id: '', name: '', ownerID: '', createdAt: '');

  /// POST /api/clients: registers a client and answers its token, which is
  /// the only time the bridge sends one.
  Future<CreateClientResult> create(String name) async {
    final created = await _requireBridge().createClient(
      CreateClientRequest(name: name),
    );
    await load();
    return created;
  }

  /// DELETE /api/clients/{id}.
  Future<void> remove(MCPClient client) async {
    await _requireBridge().deleteClient(client.id);
    removed(client);
  }

  /// GET one pair's grant, with the version a write must name.
  ///
  /// A pair nothing was ever saved for has no approval authority on the wire.
  /// The bridge means none by that, and it is said here: an edit of it would
  /// otherwise write an authority the bridge refuses.
  Future<FactoryGrantState> grant(
    MCPClient client,
    GrantProject project,
  ) async {
    final state = await _requireBridge().factoryGrant(client.id, project.id);
    final grant = state.grant;
    if (grant.rawEnums['approvalAuthority'] != '') return state;
    return FactoryGrantState(
      clientID: state.clientID,
      projectID: state.projectID,
      version: state.version,
      grant: MCPFactoryProjectGrant(
        projectID: grant.projectID,
        read: grant.read,
        createDraft: grant.createDraft,
        editDraft: grant.editDraft,
        answerQuestion: grant.answerQuestion,
        approveAndQueue: grant.approveAndQueue,
        approvalAuthority: ApprovalAuthority.approvalAuthorityNone,
        assessPlanChanges: grant.assessPlanChanges,
        approveRoutineRevision: grant.approveRoutineRevision,
        backlog: grant.backlog,
        // Merge is carried for the same reason: the editor writes the whole
        // grant, so a field it dropped here would be revoked by saving any
        // other (factory-manager design D6).
        merge: grant.merge,
        mergeAuthority: grant.mergeAuthority,
        mergeStanding: grant.mergeStanding,
      ),
    );
  }

  /// PUT the whole grant plus the version it was edited from. The bridge
  /// refuses a stale version with 409 and sends the state that won, which
  /// [SectionModel] would keep: a grant editor shows that refusal in place.
  Future<FactoryGrantState> saveGrant(
    MCPClient client,
    FactoryGrantState state,
    MCPFactoryProjectGrant grant,
  ) => _requireBridge().putFactoryGrant(
    client.id,
    state.projectID,
    PutGrantRequest(grant: grant, version: state.version),
  );

  BridgeClient _requireBridge() {
    final bridge = _bridge;
    if (bridge == null) {
      throw StateError('a fixture section has no bridge');
    }
    return bridge;
  }
}
