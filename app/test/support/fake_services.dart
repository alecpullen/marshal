import 'dart:async';

import 'package:flutter/foundation.dart' show Listenable;
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/host.dart' show HostRegistry;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/backlog_model.dart';
import 'package:marshal_app/src/model/agent_options_model.dart';
import 'package:marshal_app/src/model/project_recall_model.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/work_item_outline.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/model/floor_seen_model.dart';
import 'package:marshal_app/src/model/hosts_model.dart' show HostDrain;
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/marshal_access_model.dart';
import 'package:marshal_app/src/model/marshal_activity.dart'
    show MarshalAuditSource;
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/new_project_model.dart';
import 'package:marshal_app/src/model/remove_project_model.dart';
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/model/overview_model.dart'
    show FleetAudit, FleetUsage;
import 'package:marshal_app/src/model/parked_transcript_store.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/place_host.dart' show OwnerRead;
import 'package:marshal_app/src/model/inference_model.dart';
import 'package:marshal_app/src/model/provider_usage_model.dart';
import 'package:marshal_app/src/model/project_model.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/model/run_model.dart' show Roster, RunModel;
import 'package:marshal_app/src/model/selection.dart' show ProjectMemory;
import 'package:marshal_app/src/model/share_model.dart';
import 'package:marshal_app/src/model/signals_store.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/scope/services.dart';
import 'package:marshal_app/src/ui/scope/studio_scope.dart';
import 'package:marshal_app/src/ui/shell/shell.dart'
    show
        ChildThreadBuilder,
        DraftsBuilder,
        HandoffBuilder,
        HostPlaceBuilder,
        InspectorBuilder,
        PlanHandoffBuilder;

/// A transport that answers nothing, for the inert stores a fake service
/// scope builds when a test supplies none.
class _InertTransport implements Transport {
  @override
  Future<Response> send(Request request) async =>
      throw StateError('a fake StudioServices sends nothing');

  @override
  Stream<String> lines(Request request) =>
      throw StateError('a fake StudioServices opens no stream');
}

/// Builds a [StudioServices] for tests: every field defaults to null or to the
/// inert value the screen fixtures use, so a test names only what it drives.
StudioServices fakeServices({
  FleetStore? store,
  InboxModel? inbox,
  PullsModel? pulls,
  FactoryStore? factory,
  OutlineReader? outline,
  HostDrain Function(String host)? drainFor,
  Future<void> Function(String host)? observeDrain,
  Future<void> Function(String host)? pauseRunningWork,
  Listenable? drainUpdates,
  QueueModel Function(String host)? queueFor,
  Future<void> Function()? read,
  FloorSeenModel? seen,
  Future<void> Function()? onResumed,
  Future<FleetAudit> Function(Set<String> hosts)? readAudit,
  Future<List<MarshalAuditSource>> Function(Set<String> hosts)?
  readAuditRecords,
  Future<FleetUsage> Function(Set<String> hosts, {String by})? readUsage,
  StackStore Function(model.ThreadRef thread)? threadStore,
  StackStore Function(model.ThreadRef thread, int subagentId)? subagentStore,
  ChildThreadBuilder? childThreadFor,
  Future<void> Function(String host, String sessionID)? deleteSessionFor,
  ParkedTranscriptStore Function(String host, String agentId)?
  parkedTranscriptFor,
  ComposerModel Function(model.ThreadRef thread, ThreadViewState view)?
  composerFor,
  AgentOptionsModel Function(model.ThreadRef thread)? agentOptionsFor,
  NewWorkModel Function(String host, String project)? newWorkFor,
  MarshalModel Function(String host)? marshalFor,
  Future<bool> Function(String host, String projectRoot)? canAskMarshal,
  Future<bool> Function(String host, String projectRoot)? canApproveMarshal,
  ProjectMemory? memory,
  NewProjectModel Function(String host)? newProjectFor,
  RemoveProjectModel Function(String host, String root)? removeProjectFor,
  ShareModel Function(String host, String agentId)? shareFor,
  InspectorBuilder? inspectorFor,
  HandoffBuilder? handoffFor,
  DraftsBuilder? draftsFor,
  PlanHandoffBuilder? planHandoffFor,
  SourceHandoffModel? Function(String host, model.ThreadRef thread)?
  sourceHandoffFor,
  RunModel Function(String host, String agentID)? runFor,
  Future<void> Function(String host, String agentID, String answer)?
  answerRunFor,
  Future<Roster> Function(String host, String agentID)? rosterFor,
  Future<OwnerRead> Function(String host, Place place)? ownerFor,
  ProjectModel Function(String host, String root)? projectFor,
  MarshalAccessModel Function(String host, String root)? marshalAccessFor,
  BacklogModel Function(String host, String root)? backlogFor,
  ProjectRecallModel Function(String host, String root)? recallFor,
  HostPlaceBuilder? automationsFor,
  HostPlaceBuilder? libraryFor,
  HostPlaceBuilder? settingsFor,
  void Function(void Function(Place place) go)? onNavigation,
  void Function(String host, String itemID)? onOpenAuditFor,
  SignalsStore? signals,
  ProviderUsageModel? plans,
  InferenceModel? inference,
  Density density = Density.reading,
  String? Function(String key)? readPreference,
  void Function(String key, String value)? writePreference,
  TalkDesk? talks,
}) {
  final fleetStore =
      store ?? FleetStore(HostRegistry(discovery: () async => const []));
  final inboxModel =
      inbox ??
      InboxModel(fleetStore, client: (_) => BridgeClient(_InertTransport()));
  return StudioServices(
    talks: talks,
    fleet: FleetServices(
      store: fleetStore,
      threadStore: threadStore,
      subagentStore: subagentStore,
      childThreadFor: childThreadFor,
      deleteSessionFor: deleteSessionFor,
      parkedTranscriptFor: parkedTranscriptFor,
      shareFor: shareFor,
      inspectorFor: inspectorFor,
    ),
    factory: FactoryServices(
      factory: factory,
      outline: outline,
      queueFor: queueFor,
      drainFor: drainFor,
      observeDrain: observeDrain,
      pauseRunningWork: pauseRunningWork,
      drainUpdates: drainUpdates,
      handoffFor: handoffFor,
      draftsFor: draftsFor,
      planHandoffFor: planHandoffFor,
      sourceHandoffFor: sourceHandoffFor,
      backlogFor: backlogFor,
      recallFor: recallFor,
    ),
    attention: AttentionServices(
      inbox: inboxModel,
      pulls: pulls,
      signals: signals,
      plans: plans,
      inference: inference,
      answerRunFor: answerRunFor,
      runFor: runFor,
    ),
    compose: ComposeServices(
      composerFor: composerFor,
      agentOptionsFor: agentOptionsFor,
      newWorkFor: newWorkFor,
      newProjectFor: newProjectFor,
      removeProjectFor: removeProjectFor,
      memory: memory,
    ),
    marshal: MarshalServices(
      marshalFor: marshalFor,
      canAskMarshal: canAskMarshal,
      canApproveMarshal: canApproveMarshal,
      marshalAccessFor: marshalAccessFor,
      rosterFor: rosterFor,
      ownerFor: ownerFor,
    ),
    places: PlaceServices(
      projectFor: projectFor,
      automationsFor: automationsFor,
      libraryFor: libraryFor,
      settingsFor: settingsFor,
      read: read,
      seen: seen,
      onResumed: onResumed,
      readAudit: readAudit,
      readAuditRecords: readAuditRecords,
      readUsage: readUsage,
      onNavigation: onNavigation,
      onOpenAuditFor: onOpenAuditFor,
    ),
    preferences: Preferences(
      readPreference: readPreference,
      writePreference: writePreference,
      density: density,
    ),
  );
}
