import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'section_model.dart';

// A section's own type reaches its screens through the model, so `ui/` reads
// `model/` and never `client/` (test/boundary_test.dart).
export '../client/contract.g.dart' show Repo, Schedule;

/// The Schedules section of Automations (F7 decision 4): the cron entries
/// that start a recipe without anyone asking.
///
/// It extends [SectionModel], so save, stale-save and unsaved-edit behaviour
/// are the shared ones; what it adds is the two actions a schedule has beyond
/// an edit — run it now, and delete it — and the registered repos a schedule
/// can run on.
class SchedulesModel extends SectionModel<Schedule> {
  SchedulesModel(this._bridge) : _fixture = null;

  /// A section with rows and no bridge, for the gallery and the screens the
  /// enforcement tests pump. A write on it says so rather than pretending.
  SchedulesModel.fixture(List<Schedule> rows) : _bridge = null, _fixture = rows;

  final BridgeClient? _bridge;
  final List<Schedule>? _fixture;

  /// Whether a read has answered: a schedules delta reads the list again only
  /// for a section that has already shown it.
  var _fetched = false;

  /// A schedule nobody has filled in yet: the bridge assigns its id, so an
  /// empty one is what a save creates. [project] is the project a new one
  /// starts on, when the host lists one.
  static Schedule blank({String? project}) => Schedule(
    id: '',
    name: '',
    recipe: '',
    project: project,
    cron: '',
    enabled: true,
    ownerID: '',
  );

  @override
  Future<List<Schedule>> fetch() async {
    final rows = _fixture ?? await _requireBridge().schedules();
    _fetched = true;
    return rows;
  }

  @override
  Object keyOf(Schedule schedule) => schedule.id;

  @override
  bool isNew(Schedule schedule) =>
      schedule.id.isEmpty || !items.any((held) => held.id == schedule.id);

  /// A schedule's next run, last run and diagnostic are facts the bridge
  /// computes, so an unedited detail follows its row when the list reads
  /// again — and an edit in progress is never replaced.
  @override
  bool get followsRows => true;

  @override
  Future<Schedule> persist(Schedule schedule) =>
      _requireBridge().saveSchedule(schedule);

  /// GET /api/repos: the repos a schedule can run on, read when a person
  /// picks one. A fixture section has no bridge, so it lists none.
  Future<List<Repo>> repos() async {
    if (_fixture != null) return const [];
    return _requireBridge().repos();
  }

  /// Reads the list again when it has been read already: a schedules delta
  /// says a row changed, and a section nobody opened pays nothing for it.
  /// [load] keeps an unsaved edit, and an unedited detail follows its row
  /// ([followsRows]).
  Future<void> refreshIfLoaded() async {
    if (!_fetched) return;
    await load();
  }

  /// POST /api/schedules/{id}/run: starts the schedule now, then reads the
  /// list again so the row carries the run it just started. The bridge
  /// refuses with 409 while the previous run is still going, and the caller
  /// says so in the bridge's own words.
  Future<void> runNow(Schedule schedule) async {
    await _requireBridge().runSchedule(schedule.id);
    await load();
  }

  /// DELETE /api/schedules/{id}, then drop the row: the list is what the
  /// bridge said it holds, never a guess.
  Future<void> delete(Schedule schedule) async {
    await _requireBridge().deleteSchedule(schedule.id);
    removed(schedule);
  }

  BridgeClient _requireBridge() {
    final bridge = _bridge;
    if (bridge == null) {
      throw StateError('a fixture section has no bridge');
    }
    return bridge;
  }
}
