import 'package:flutter/foundation.dart' show Listenable;

import '../../model/backlog_model.dart';
import '../../model/agent_options_model.dart';
import '../../model/composer_model.dart';
import '../../model/factory_store.dart';
import '../../model/fleet_store.dart';
import '../../model/floor_seen_model.dart';
import '../../model/general_model.dart';
import '../../model/hooks_model.dart';
import '../../model/hosts_model.dart' show HostDrain;
import '../../model/inference_model.dart';
import '../../model/inbox_model.dart';
import '../../model/marshal_access_model.dart';
import '../../model/marshal_activity.dart' show MarshalAuditSource;
import '../../model/marshal_model.dart';
import '../../model/new_project_model.dart';
import '../../model/remove_project_model.dart';
import '../../model/new_work_model.dart';
import '../../model/overview_model.dart' show FleetAudit, FleetUsage;
import '../../model/parked_transcript_store.dart';
import '../../model/place.dart';
import '../../model/place_host.dart' show OwnerRead;
import '../../model/provider_usage_model.dart';
import '../../model/project_friction_model.dart';
import '../../model/project_model.dart';
import '../../model/project_recall_model.dart';
import '../../model/pulls_model.dart';
import '../../model/queue_model.dart';
import '../../model/run_model.dart' show Roster, RunModel;
import '../../model/selection.dart' show ProjectMemory;
import '../../model/share_model.dart';
import '../../model/signals_store.dart';
import '../../model/stack_store.dart';
import '../../model/thread_ref.dart' as model;
import '../../model/thread_view_state.dart';
import '../../model/work_item_outline.dart' show OutlineReader;
import '../shell/shell.dart'
    show
        ChildThreadBuilder,
        DraftsBuilder,
        HandoffBuilder,
        HostPlaceBuilder,
        InspectorBuilder,
        PlanHandoffBuilder;

/// The fleet's reads and writes: what the Studio reads the fleet into, and
/// what a thread place reads its session and its subagents from.
///
/// Each field keeps the name, type and nullability it had on `Studio`
/// (architecture.md §1).
class FleetServices {
  const FleetServices({
    required this.store,
    this.threadStore,
    this.warm,
    this.subagentStore,
    this.childThreadFor,
    this.deleteSessionFor,
    this.parkedTranscriptFor,
    this.shareFor,
    this.hooksFor,
    this.inspectorFor,
  });

  final FleetStore store;
  final StackStore Function(model.ThreadRef thread)? threadStore;

  /// Reads a conversation's transcript ahead of its page (spec F5). Null reads
  /// none.
  final Future<void> Function(String host, String sessionId)? warm;
  final StackStore Function(model.ThreadRef thread, int subagentId)?
  subagentStore;
  final ChildThreadBuilder? childThreadFor;
  final Future<void> Function(String host, String sessionID)? deleteSessionFor;
  final ParkedTranscriptStore Function(String host, String agentId)?
  parkedTranscriptFor;
  final ShareModel Function(String host, String agentId)? shareFor;

  /// Builds a thread's hook management model on the host that owns it. Null
  /// leaves the thread without a Hooks pane.
  final HooksModel Function(String host, String agentId)? hooksFor;
  final InspectorBuilder? inspectorFor;
}

/// The factory's reads and writes: the work items and their queue, the
/// durable drain, the handoff and draft builders, and the backlog.
class FactoryServices {
  const FactoryServices({
    this.factory,
    this.outline,
    this.queueFor,
    this.drainFor,
    this.observeDrain,
    this.pauseRunningWork,
    this.drainUpdates,
    this.handoffFor,
    this.draftsFor,
    this.planHandoffFor,
    this.sourceHandoffFor,
    this.backlogFor,
    this.recallFor,
    this.frictionFor,
  });

  final FactoryStore? factory;

  /// Reads and keeps the overviews a work item's outline adds (spec O7, O8).
  final OutlineReader? outline;

  final QueueModel Function(String host)? queueFor;
  final HostDrain Function(String host)? drainFor;
  final Future<void> Function(String host)? observeDrain;
  final Future<void> Function(String host)? pauseRunningWork;
  final Listenable? drainUpdates;
  final HandoffBuilder? handoffFor;
  final DraftsBuilder? draftsFor;
  final PlanHandoffBuilder? planHandoffFor;
  final SourceHandoffModel? Function(String host, model.ThreadRef thread)?
  sourceHandoffFor;
  final BacklogModel Function(String host, String root)? backlogFor;

  /// Builds one project's read-only Recall model (ML-08). Null leaves the
  /// project page without "Search past work".
  final ProjectRecallModel Function(String host, String root)? recallFor;

  /// Builds one project's harness friction review model (ML-09). Null leaves
  /// the project page without "Review harness friction".
  final ProjectFrictionModel Function(String host, String root)? frictionFor;
}

/// The things that need a person: the inbox, the pull requests, the tripped
/// signals and plans, and the run the answer goes to.
class AttentionServices {
  const AttentionServices({
    required this.inbox,
    this.pulls,
    this.signals,
    this.plans,
    this.inference,
    this.answerRunFor,
    this.runFor,
  });

  final InboxModel inbox;
  final PullsModel? pulls;
  final SignalsStore? signals;
  final ProviderUsageModel? plans;

  /// The providers the bar's gauge button and *Inference* show, over the same
  /// readings.
  final InferenceModel? inference;
  final Future<void> Function(String host, String agentID, String answer)?
  answerRunFor;
  final RunModel Function(String host, String agentID)? runFor;
}

/// The models a new conversation or project is built from, and the window's
/// memory of the project it selected last.
class ComposeServices {
  const ComposeServices({
    this.composerFor,
    this.agentOptionsFor,
    this.newWorkFor,
    this.newProjectFor,
    this.removeProjectFor,
    this.memory,
  });

  final ComposerModel Function(model.ThreadRef thread, ThreadViewState view)?
  composerFor;
  final AgentOptionsModel Function(model.ThreadRef thread)? agentOptionsFor;
  final NewWorkModel Function(String host, String project)? newWorkFor;
  final NewProjectModel Function(String host)? newProjectFor;

  /// Builds one project's removal model on the host that holds it. Null leaves
  /// the Studio with no way to remove a project.
  final RemoveProjectModel Function(String host, String root)? removeProjectFor;
  final ProjectMemory? memory;
}

/// Marshal's own model and what a session may ask or approve.
class MarshalServices {
  const MarshalServices({
    this.marshalFor,
    this.canAskMarshal,
    this.canApproveMarshal,
    this.marshalAccessFor,
    this.rosterFor,
    this.ownerFor,
  });

  final MarshalModel Function(String host)? marshalFor;
  final Future<bool> Function(String host, String projectRoot)? canAskMarshal;
  final Future<bool> Function(String host, String projectRoot)?
  canApproveMarshal;
  final MarshalAccessModel Function(String host, String root)? marshalAccessFor;
  final Future<Roster> Function(String host, String agentID)? rosterFor;
  final Future<OwnerRead> Function(String host, Place place)? ownerFor;
}

/// What builds and opens a place: the per-host place builders, the fleet
/// reads that feed them, navigation back into the screen, and the background
/// resume read.
class PlaceServices {
  const PlaceServices({
    this.projectFor,
    this.automationsFor,
    this.libraryFor,
    this.settingsFor,
    this.read,
    this.seen,
    this.onResumed,
    this.readAudit,
    this.readAuditRecords,
    this.readUsage,
    this.onNavigation,
    this.onOpenAuditFor,
  });

  final ProjectModel Function(String host, String root)? projectFor;
  final HostPlaceBuilder? automationsFor;
  final HostPlaceBuilder? libraryFor;
  final HostPlaceBuilder? settingsFor;
  final Future<void> Function()? read;

  /// What the person last saw of each Floor item (spec B.2). Null draws no
  /// `Moved` marks.
  final FloorSeenModel? seen;
  final Future<void> Function()? onResumed;
  final Future<FleetAudit> Function(Set<String> hosts)? readAudit;
  final Future<List<MarshalAuditSource>> Function(Set<String> hosts)?
  readAuditRecords;
  final Future<FleetUsage> Function(Set<String> hosts, {String by})? readUsage;
  final void Function(void Function(Place place) go)? onNavigation;
  final void Function(String host, String itemID)? onOpenAuditFor;
}

/// This device's own remembered preferences, and the density a thread opens
/// at.
class Preferences {
  const Preferences({
    this.readPreference,
    this.writePreference,
    this.density = Density.reading,
    this.general,
  });

  final String? Function(String key)? readPreference;
  final void Function(String key, String value)? writePreference;
  final Density density;

  /// The device's preferences a screen listens to, such as the transcript
  /// layouts. Null keeps a choice for the open transcript only.
  final GeneralPreferences? general;
}
