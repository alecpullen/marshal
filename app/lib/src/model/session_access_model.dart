import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart' show BridgeFailure;
import 'section_model.dart';

export '../client/contract.g.dart'
    show
        MarshalAccessLayer,
        MarshalAccessView,
        MarshalFactoryAccess,
        ProjectStatus,
        SessionSummary;

/// What one save left behind: the view the bridge holds now, and whether the
/// bridge refused the write because the layer changed underneath.
class MarshalAccessSave {
  const MarshalAccessSave({required this.stored, required this.conflicted});

  final MarshalAccessView stored;
  final bool conflicted;
}

/// The Sessions tab's projects, each one's default access and sessions, and
/// each session's own override (docs/studio-session-access/design.md §4).
class SessionAccessModel extends SectionModel<ProjectStatus> {
  SessionAccessModel(BridgeClient bridge)
    : _bridge = bridge,
      _fixture = null,
      _projectView = null,
      _sessionViews = const {},
      _sessions = const [];

  /// A section with rows and no bridge, for the gallery and the screens the
  /// enforcement tests pump. [projectView] and [sessionViews] are what the
  /// access reads answer; [sessions] is what every project's list answers.
  SessionAccessModel.fixture(
    List<ProjectStatus> rows, {
    MarshalAccessView? projectView,
    Map<String, MarshalAccessView> sessionViews = const {},
    List<SessionSummary> sessions = const [],
  }) // Dart has no private named parameter.
    // ignore: prefer_initializing_formals
    : _bridge = null,
       _fixture = rows,
       // ignore: prefer_initializing_formals
       _projectView = projectView,
       // ignore: prefer_initializing_formals
       _sessionViews = sessionViews,
       // ignore: prefer_initializing_formals
       _sessions = sessions;

  final BridgeClient? _bridge;
  final List<ProjectStatus>? _fixture;
  final MarshalAccessView? _projectView;
  final Map<String, MarshalAccessView> _sessionViews;
  final List<SessionSummary> _sessions;

  @override
  Future<List<ProjectStatus>> fetch() async =>
      _fixture ?? await _requireBridge().projects();

  @override
  Object keyOf(ProjectStatus project) => project.root;

  @override
  bool isNew(ProjectStatus project) => false;

  @override
  Future<ProjectStatus> persist(ProjectStatus project) =>
      throw StateError('a project is registered elsewhere, not here');

  /// The factory id the access routes key a project by, or null when the
  /// bridge reports none for it.
  static String? factoryId(ProjectStatus project) {
    final id = project.mcpProjectID;
    return id == null || id.isEmpty ? null : id;
  }

  /// GET /api/marshal/access with `projectId` set to the project's factory id:
  /// the project's default layer.
  Future<MarshalAccessView> projectAccess(ProjectStatus project) async {
    final id = factoryId(project);
    if (id == null) throw StateError('this project has no factory id');
    final fixture = _projectView;
    if (fixture != null) return fixture;
    return _requireBridge().marshalAccess(projectId: id);
  }

  /// GET /api/marshal/access with `sessionId` set: one session's view.
  Future<MarshalAccessView> sessionAccess(String sessionId) async {
    final fixture = _sessionViews[sessionId];
    if (fixture != null) return fixture;
    return _requireBridge().marshalAccess(sessionId: sessionId);
  }

  /// GET /api/sessions with `cwd` set to the project root: the project's
  /// sessions.
  Future<List<SessionSummary>> sessionsOf(ProjectStatus project) async =>
      _bridge == null ? _sessions : await _bridge.sessions(project.root);

  /// PUT /api/marshal/access/default against the version the page read. A
  /// 409 means the layer changed underneath: the stored value is read again
  /// and reported beside the edit the person keeps.
  Future<MarshalAccessSave> saveDefault(
    ProjectStatus project,
    MarshalAccessView view,
    MarshalFactoryAccess access,
  ) async {
    final id = factoryId(project);
    if (id == null) throw StateError('this project has no factory id');
    final request = PutMarshalAccessDefaultRequest(
      projectID: id,
      access: access,
      version: view.default_.version,
    );
    return _save(
      () => _requireBridge().putMarshalAccessDefault(request),
      () => projectAccess(project),
    );
  }

  /// PUT /api/marshal/access/override for one session, against the version
  /// the page read. A 409 is handled as [saveDefault] handles it.
  Future<MarshalAccessSave> saveOverride(
    String sessionId,
    MarshalAccessView view,
    MarshalFactoryAccess access,
  ) async {
    final request = PutMarshalAccessOverrideRequest(
      projectID: view.projectID ?? '',
      sessionID: sessionId,
      workerID: '',
      access: access,
      version: view.overrideVersion ?? '',
    );
    return _save(
      () => _requireBridge().putMarshalAccessOverride(request),
      () => sessionAccess(sessionId),
    );
  }

  /// PUT /api/marshal/access/selection: the project a person chose for an
  /// ambiguous session. An empty [projectId] clears the choice.
  Future<MarshalAccessSave> selectProject(
    String sessionId,
    MarshalAccessView view,
    String projectId,
  ) async {
    final request = PutMarshalSelectionRequest(
      sessionID: sessionId,
      projectID: projectId,
      version: view.selectionVersion ?? '',
    );
    return _save(
      () => _requireBridge().putMarshalSelection(request),
      () => sessionAccess(sessionId),
    );
  }

  Future<MarshalAccessSave> _save(
    Future<MarshalAccessView> Function() write,
    Future<MarshalAccessView> Function() reread,
  ) async {
    try {
      return MarshalAccessSave(stored: await write(), conflicted: false);
    } on BridgeFailure catch (failure) {
      if (failure.status != 409) rethrow;
      return MarshalAccessSave(stored: await reread(), conflicted: true);
    }
  }

  BridgeClient _requireBridge() {
    final bridge = _bridge;
    if (bridge == null) {
      throw StateError('a fixture section has no bridge');
    }
    return bridge;
  }
}
