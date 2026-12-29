import 'dart:async';
import 'dart:typed_data';

import 'package:file_selector/file_selector.dart';
import 'package:flutter/foundation.dart' show Listenable, kIsWeb;
import 'package:flutter_web_plugins/url_strategy.dart';

import 'src/client/app_mode.dart';
import 'src/client/bridge_client.dart';
import 'src/client/contract.g.dart';
import 'src/client/fleet_profiles.dart';
import 'src/client/host.dart';
import 'src/client/link_opener.dart';
import 'src/client/host_discovery_stub.dart'
    if (dart.library.io) 'src/client/host_discovery_io.dart';
import 'src/client/platform.dart' show isPhone, runsLocalDaemon;
import 'src/client/preference_store.dart';
import 'src/client/push.dart';
import 'src/client/seen_watch.dart';
import 'src/client/transport.dart';
import 'src/client/url_hosts.dart';
import 'src/menu/desktop_stub.dart'
    if (dart.library.io) 'src/menu/desktop.dart';
import 'src/menu/model.dart'
    show TrayHostLine, TrayReach, trayUnavailablePreference;
import 'src/model/access_model.dart';
import 'src/model/agent_options_model.dart';
import 'src/model/agent_accounts_model.dart';
import 'src/model/agents_model.dart';
import 'src/model/agent_registry_model.dart';
import 'src/model/audit_log_model.dart';
import 'src/model/backlog_model.dart';
import 'src/model/bots_model.dart';
import 'src/model/child_thread_model.dart';
import 'src/model/clients_model.dart';
import 'src/model/connections_model.dart';
import 'src/model/device_push.dart';
import 'src/model/environment_model.dart';
import 'src/model/environments_model.dart';
import 'src/model/factory_review_stats_model.dart';
import 'src/model/factory_store.dart';
import 'src/model/factory_settings_model.dart';
import 'src/model/fleet_store.dart';
import 'src/model/floor_seen_model.dart';
import 'src/model/general_model.dart';
import 'src/model/handoff_choices.dart';
import 'src/model/handoff_model.dart';
import 'src/model/composer_model.dart';
import 'src/model/drafts_model.dart';
import 'src/model/host_grants_model.dart';
import 'src/model/hosts_model.dart';
import 'src/model/inbox_model.dart';
import 'src/model/inspector_state.dart';
import 'src/model/library_model.dart';
import 'src/model/suggestions_model.dart';
import 'src/model/marshal_access_model.dart';
import 'src/model/marshal_model.dart';
import 'src/model/models_model.dart';
import 'src/model/network_model.dart';
import 'src/model/queue_model.dart';
import 'src/model/notifications_model.dart';
import 'src/model/new_project_model.dart';
import 'src/model/remove_project_model.dart';
import 'src/model/new_work_model.dart';
import 'src/model/parked_transcript_store.dart';
import 'src/model/per_host.dart';
import 'src/model/place.dart';
import 'src/model/now_data.dart';
import 'src/model/now_model.dart' show nowGroups;
import 'src/model/place_host.dart' show placeHost, readOwner;
import 'src/model/tray_glance.dart';
import 'src/model/plan_handoff_model.dart';
import 'src/model/hooks_model.dart';
import 'src/model/project_friction_model.dart';
import 'src/model/project_model.dart';
import 'src/model/project_recall_model.dart';
import 'src/model/provider_usage_model.dart';
import 'src/model/pulls_model.dart';
import 'src/model/pulls_store.dart';
import 'src/model/recipes_model.dart';
import 'src/model/route_translation.dart';
import 'src/model/schedules_model.dart';
import 'src/model/secrets_model.dart';
import 'src/model/section_model.dart';
import 'src/model/selection.dart' show ProjectMemory, SharedPlaces;
import 'src/model/session_access_model.dart';
import 'src/model/share_model.dart';
import 'src/model/signals_store.dart';
import 'src/model/stack_store.dart';
import 'src/model/transcript_warmer.dart';
import 'src/model/thread_inspector_models.dart';
import 'src/model/talk_desk.dart';
import 'src/model/thread_ref.dart' as threads;
import 'src/model/disk_model.dart';
import 'src/model/inference_model.dart';
import 'src/model/model_choices.dart';
import 'src/model/order_model.dart';
import 'src/model/usage_model.dart';
import 'src/model/watches_model.dart';
import 'src/model/work_item_model.dart' show retryModelChoices;
import 'src/model/work_item_outline.dart';
import 'src/model/nav_model.dart' show projectName;
import 'src/model/overview_model.dart'
    show readFleetAudit, readFleetAuditRecords, readFleetUsage;
import 'src/ui/automations/automations_place.dart';
import 'src/ui/automations/bots_tab.dart';
import 'src/ui/automations/placeholder.dart';
import 'src/ui/automations/recipes_tab.dart';
import 'src/ui/automations/schedules_tab.dart';
import 'src/ui/automations/watch_form.dart';
import 'src/ui/automations/watches_tab.dart';
import 'src/ui/inspector/host.dart';
import 'src/ui/first_run/first_run_screen.dart';
import 'src/ui/kit/kit.dart';
import 'src/ui/routing/router.dart';
import 'src/ui/library/library_place.dart';
import 'src/ui/library/mcp_tab.dart';
import 'src/ui/library/memory_tab.dart';
import 'src/ui/library/plugins_tab.dart';
import 'src/ui/library/placeholder.dart';
import 'src/ui/library/sessions_tab.dart';
import 'src/ui/library/skills_tab.dart';
import 'src/ui/settings/access_section.dart';
import 'src/ui/settings/agents_section.dart';
import 'src/ui/settings/audit_section.dart';
import 'src/ui/settings/connection_forms.dart'
    show providerSetupWritable, showProviderSheet;
import 'src/ui/settings/connections_section.dart';
import 'src/ui/settings/environment_designer.dart';
import 'src/ui/settings/environments_section.dart';
import 'src/ui/settings/factory_section.dart';
import 'src/ui/settings/general_section.dart';
import 'src/ui/settings/hosts_section.dart';
import 'src/ui/settings/models_section.dart';
import 'src/ui/settings/network_section.dart';
import 'src/ui/settings/notifications_section.dart';
import 'src/ui/settings/secrets_section.dart';
import 'src/ui/settings/settings_place.dart';
import 'src/ui/settings/inference_section.dart';
import 'src/ui/shell/first_run.dart';
import 'src/ui/scope/services.dart';
import 'src/ui/scope/studio_scope.dart';
import 'src/ui/shell/shell.dart';
import 'src/ui/thread/thread_screen.dart' show threadKeys;

/// The one entry point (F2 decision 2).
///
/// The Studio is a Flutter app on every platform, so it is always started, on
/// the fleet the platform can reach: the local daemon and every server profile
/// of a desktop, and the bridge that served the page in a browser. On a
/// desktop the window starts hidden and the menu-bar item opens it; in a
/// browser the page is the window, and [startTray] is the stub.
/// The entry point, with the arguments the UnifiedPush connector passes.
///
/// On Android the connector starts this engine in the background for a
/// message or an endpoint change while the app is closed, passing
/// `--unifiedpush-bg` (native apps 4, task 2). Only the phone's push runs
/// then; the Studio is not built and no daemon is run.
Future<void> main([List<String> args = const []]) async {
  WidgetsFlutterBinding.ensureInitialized();
  if (args.contains('--unifiedpush-bg')) {
    await runPushBackground();
    return;
  }
  // This device's own preferences: a build with a store keeps them (browser
  // storage on the web, `studio.json` on a desktop) and a test build keeps
  // none. It is opened before the hosts because the addresses the person
  // added are kept in it (native apps D1), and before the fleet store because
  // the store remembers in it which hosts were set up once, so the Overview's
  // "Getting set up" card does not come back for a host that was ready before.
  final preferenceStore = await openPreferenceStore();
  // The Floor's "Moved" bookkeeping (spec B.2): what this browser last saw
  // of each item is kept under `floor.seen`, and the watch says when another
  // tab writes it and when the document goes behind.
  final seenWatch = openSeenWatch('floor.seen');
  final seen = FloorSeenModel(
    read: preferenceStore?.read,
    write: preferenceStore?.write,
  );
  seenWatch
    ..storeChanged = seen.reread
    ..foregroundChanged = () => seen.setForeground(seenWatch.foreground);
  seen.setForeground(seenWatch.foreground);
  final urlHosts = UrlHosts(preferenceStore);
  // Whether this desktop app runs Marshal here or reaches one elsewhere (D3).
  // It is this device's choice, kept beside the addresses it added, and
  // discovery reads it on every pass: *connect* answers only those addresses
  // and never runs the marshal binary at all.
  final appMode = AppModeStore(preferenceStore);
  final hosts = HostRegistry(
    discovery: () => discoverHosts(
      urls: urlHosts,
      mode: appMode.runsHere ? AppMode.runHere : AppMode.connect,
    ),
  );
  // One in-flight open per session binding: a cold open that races the
  // stack's own read sends one `openSession`, and a later one starts again
  // once the first has settled.
  final sessionOpens = _SessionOpens();
  final store = FleetStore(
    hosts,
    setupMemory: SetupMemory(
      read: preferenceStore?.read,
      write: preferenceStore?.write,
    ),
  );
  // The work items: the one poller of the factory's list (F6 decision 14).
  final factory = FactoryStore(hosts);
  // The overviews a Work or Now row's outline adds when the pointer rests on
  // it (spec O7, O8), kept beside the factory store.
  final outline = OutlineReader(factory: factory);
  // This window's appearance and transcript density: Settings' General
  // section sets them, and the sections F7 built read them back. They are this
  // device's own, so a reload or a reopened window opens on the choice last
  // made.
  final preferences = GeneralPreferences(
    appearance: preferenceStore?.read('appearance'),
    density: preferenceStore?.read('density'),
    chatLayout: preferenceStore?.read('layout.talks'),
    codingLayout: preferenceStore?.read('layout.coding'),
    save: preferenceStore?.write,
  );
  // What this window remembers about where a person was working (agent-first
  // Studio, task 2): the project selected last, and the thread read there
  // last, per host and project. It is this device's, kept through the same
  // store appearance and density use, so a reload or a reopened window comes
  // back to the conversation it left.
  //
  // Beside it is the daemon's own record of the same thing (remote Studio plan
  // 3, task 2), which is what offers a device that has never opened this
  // project the place the person was last in.
  final memory = studioMemory(
    hosts: hosts,
    store: store,
    read: preferenceStore?.read,
    save: preferenceStore?.write,
  );
  // Every host's tripped watches, blocked requests and held drafts (spec D4).
  // It is built after the inbox so an answer can ask for a re-read of the host
  // it answered on, and its reads are what the Overview's card and the inbox's
  // network and draft asks come from.
  late final SignalsStore signals;
  // Transcripts as they were last shown, so one opened again is drawn at once.
  // The warmer and every page share this one cache: what was read ahead is
  // what the page reads (spec F5).
  final stacks = StackCache();
  // The threads with Marshal on every host, and the boxes they are written in.
  final talks = TalkDesk(
    store: store,
    clientFor: (name) => _clientFor(hosts, name),
    stacks: stacks,
    pick: pickTextFile,
    readPreference: preferenceStore?.read,
    writePreference: preferenceStore?.write,
  );
  final inbox = InboxModel(
    store,
    client: (name) => _clientFor(hosts, name),
    threads: talks.threads,
    factory: factory,
    onAnswered: (host) => signals.refresh(host),
  );
  signals = SignalsStore(hosts, inbox: inbox, now: () => DateTime.now());
  // A dismissal the operator made on another device follows them here (remote
  // Studio plan 3, task 2): the daemon keeps it, so the fleet read adopts what
  // it holds. The read is what makes the hosts known, so it is the fleet read
  // — after discovery — that asks, never the inbox's own construction.
  Future<void> readFleet() async {
    await hosts.discover();
    unawaited(inbox.adoptSharedDismissals());
  }

  // The pull requests read the same hosts, follow the same fleet streams, and
  // post through the same clients (F5).
  final pulls = PullsModel(
    PullsStore(hosts, store),
    client: (name) => _clientFor(hosts, name),
  );

  // Each host's daemon update, read through that host's own client (fast
  // restart, R8): the Floor's restart row says what the drain is moving to and
  // what it waits on, and offers *Pause running work now* while it waits.
  final drains = HostsModel(
    () => store.hosts,
    fleet: store,
    drainClient: (host) => _clientNamed(hosts, host),
  );
  // The one question a first start asks (native apps D3): a machine with no
  // choice saved and no daemon already answering is offered the two ways in
  // before anything else. A saved choice, or a daemon already answering here,
  // never sees it — which is what keeps somebody who uses the app today from
  // meeting a question they never had.
  // Both the question and the probe it is read against are a build that runs
  // Marshal here, and only that build (native apps D3, D6): the probe spawns
  // `marshal daemon status --json`, which a phone has no binary for, so asking
  // it there is a spawn that cannot work — and the two answers the question
  // offers are ones a phone cannot take, since *run here* would install a
  // daemon it cannot run. A phone therefore makes no probe and asks nothing,
  // falling through to the add-a-host form below.
  final start = startOf(
    saved: appMode.mode,
    localDaemonAnswers:
        probesDaemon(saved: appMode.mode, runsLocally: runsLocalDaemon) &&
        await localDaemonAnswers(),
  );
  // The home switch below reads this, never its own comparison: a build that
  // cannot keep a choice asks nothing, because the answer would be forgotten,
  // and the rule that a start which resolved already never asks lives in
  // `asksFirst` beside `startOf` where it is tested (task 1).
  final askFirst = asksFirstHere(
    start: start,
    saved: appMode.mode,
    supported: appMode.supported,
    runsLocally: runsLocalDaemon,
  );

  // Automations, Library and Settings (F7): their sections read one bridge,
  // so each keeps one set of models per host, built when a person first opens
  // that host's place. A browser was served by the daemon it reaches, so the
  // mode row — and the question behind it — is a desktop's alone (D3).
  //
  // The plan-usage readings the gauge button, Settings › Inference and
  // Connections read (usage UI design §2.6). One model for the window: it reads
  // every host in the shell's scope on construction, when a host is first
  // listed, and each minute, and a host that is not listed yet answers with the
  // same failing client every other read uses, which the model keeps as that
  // host's failure rather than taking the window down.
  final planUsage = ProviderUsageModel(
    clientFor: (name) => _maybeClientFor(hosts, name),
    allHosts: () => [for (final host in hosts.hosts) host.name],
    hostsChanged: hosts,
  );
  // What the bar's gauge button and *Inference* show: those readings, the
  // factory's count of running turns and what each host routes where.
  final inference = InferenceModel(
    usage: planUsage,
    healthFor: factory.healthOf,
    projectsFor: (host) => [
      for (final project in store.projects(host: host)) project.root,
    ],
    clientFor: (name) => _maybeClientFor(hosts, name),
    hosts: () => [for (final host in hosts.hosts) host.name],
    changes: Listenable.merge([factory, store, hosts]),
  );
  // The phone's push adapter, made once: a UnifiedPush distributor reaches
  // the daemon the way a browser's worker does (native apps D4, plan 4 task
  // 2). A desktop Studio has none, so this is null there.
  final push = openPushAdapter(preferences: preferenceStore);
  final sections = _Sections(
    hosts: hosts,
    store: store,
    // The work items, so an audit record names an item by its title rather
    // than by its id (who-did-what plan 3, task 2).
    factory: factory,
    preferences: preferences,
    signals: signals,
    memory: memory,
    plans: planUsage,
    inference: inference,
    urlHosts: urlHosts,
    push: push,
    // The mode row — and the question behind it — is a build that runs
    // Marshal here or can choose not to: a browser was served by the daemon it
    // reaches, and a phone has no daemon to run or stop, so neither is
    // offered a choice it cannot honour (native apps D3, D6).
    mode: runsLocalDaemon ? appMode : null,
    stopDaemon: runsLocalDaemon ? stopLocalDaemon : null,
    trayUnavailable: runsLocalDaemon
        ? () => preferenceStore?.read(trayUnavailablePreference)
        : null,
  );
  // The phone's push across the hosts it reaches (native apps 4, tasks
  // 2-3): a new endpoint replaces every host's subscription, a message is
  // shown in the channel of its event kind, and a tap opens the place its
  // link names. A desktop has no adapter, so nothing is started there.
  if (push case final adapter?) {
    final devicePush = DevicePush(
      push: adapter,
      hosts: () => pushHosts(preferenceStore),
      open: sections.openFromNotification,
      answer: (host, id, label) {
        unawaited(inbox.answerChoice(host, id, label));
      },
    );
    unawaited(devicePush.install());
  }
  // The appearance and density General sets are the window's, so the root is
  // what listens: every screen is drawn under the theme the person chose, not
  // only the one they chose it on.
  //
  // A first start that finds no daemon and no saved choice gets one question
  // instead of the Studio (native apps D3): the app listens to the mode too, so
  // the answer replaces the question with the Studio it chose.
  // A phone opens on the add-a-host form when it has no host yet (native apps
  // D6): it has no daemon of its own to list the hosts for it, so with nothing
  // added there is no fleet behind the Studio at all. The model is the form's
  // own — this device's store of hosts by address, the read that checks one,
  // and nothing of a daemon's.
  final firstRunHosts = HostsModel(
    () => store.hosts,
    urlHosts: urlHosts,
    probeUrl: probeUrlHost,
    rediscover: hosts.discover,
    fleet: store,
  );
  final page = kIsWeb ? startPlaceFromPage(Uri.base) : null;
  final warmer = TranscriptWarmer(
    cache: stacks,
    saved: (host, sessionId) =>
        _clientFor(hosts, host).savedTranscript(sessionId),
    stack: (host, sessionId) => _clientFor(hosts, host).stackRead(sessionId),
  );
  final services = StudioServices(
    talks: talks,
    fleet: FleetServices(
      store: store,
      warm: warmer.warm,
      // A thread place opens its own session's transcript on the client
      // that reaches its host (F3): the same client the inbox answers with.
      // A session is opened on the bridge before it is followed, because a
      // session the project no longer holds is closed and reopened rather
      // than read (P7 decision 5); an agent's is followed as it is.
      threadStore: (thread) {
        final client = _clientFor(hosts, thread.host);
        return StackStore(
          client,
          thread.id,
          cache: stacks,
          host: thread.host,
          saved: () => client.savedTranscript(thread.id),
          opener: thread.kind == threads.ThreadKind.session
              ? () => sessionOpens.open(
                  thread.host,
                  thread.id,
                  () => client.openSession(thread.id),
                )
              : null,
        );
      },
      // A factory worker's child is read by its own id on the worker's
      // client. It passes no opener: opening a child's transcript is a
      // read, and never reopens or resumes the worker's session (the
      // bridge refuses to start a factory worker from a read anyway).
      subagentStore: (thread, subagentId) {
        final client = _clientFor(hosts, thread.host);
        return StackStore(
          client,
          thread.id,
          subagentId: subagentId,
          cache: stacks,
          host: thread.host,
        );
      },
      // A subagent's own screen (agent control, decisions 1–3): the model
      // reads the parent's tree for the child's state, and steers or
      // cancels it on the host's client.
      childThreadFor: (thread, subagentId, parent, child) {
        final client = hosts.hosts
            .firstWhere((host) => host.name == thread.host)
            .client;
        return ChildThreadModel(
          sessionId: thread.id,
          subagentId: subagentId,
          parent: parent,
          store: child,
          steer: (message, requestId) => client.steerSubagent(
            thread.id,
            subagentId,
            SubagentSteerRequest(requestID: requestId, message: message),
          ),
          cancel: () => client.cancelSubagent(thread.id, subagentId),
        );
      },
      // Deleting a conversation is the bridge's own route (agent control,
      // decision 5): the client of the host that holds it removes the
      // session, and the shell leaves for the project.
      deleteSessionFor: (host, sessionID) => hosts.hosts
          .firstWhere((candidate) => candidate.name == host)
          .client
          .deleteSession(sessionID),
      // A factory worker with no running agent has no session to follow:
      // the bridge refuses that read so it cannot start the worker behind
      // its item. Its stored transcript is read another way, and starts
      // nothing.
      parkedTranscriptFor: (host, agentId) {
        final client = _clientFor(hosts, host);
        return ParkedTranscriptStore(
          () => client.factoryWorkerTranscript(agentId),
        );
      },
      // A thread's Share mints a read-only status link for its agent on
      // the client that reaches its host (F7 decision 7): a running
      // thread's id is its agent id, which the route takes.
      shareFor: (host, agentId) =>
          ShareModel(_clientFor(hosts, host), agentId: agentId),
      // A thread's Hooks pane manages its agent's hooks on the client that
      // reaches its host: one model per (host, agent), so two hosts with the
      // same agent ID never share approvals.
      hooksFor: (host, agentId) =>
          HooksModel(_clientFor(hosts, host), agentId),
      // A thread's inspector reads the five models its tabs draw on the
      // client that reaches its host (F9 decision 4). A thread's id is
      // both its agent id and its session id, and the root is the project
      // its files are read under.
      //
      // A session's Inspect reopens it before reading again, as its
      // transcript does: the bridge answers a node only for a session it
      // tracks (P7 decision 5).
      inspectorFor: (host, thread, subagentId) {
        final client = _clientFor(hosts, host);
        final models = ThreadInspectorModels(
          client,
          agentId: thread.id,
          sessionId: thread.id,
          root: thread.project,
          subagentId: subagentId,
          opener: thread.kind == threads.ThreadKind.session
              ? () => sessionOpens.open(
                  thread.host,
                  thread.id,
                  () => client.openSession(thread.id),
                )
              : null,
        );
        return ThreadInspector(
          state: InspectorState(kind: thread.kind),
          body: (tab) => inspectorBody(models, tab),
          start: models.start,
          // The composer's "@" menu searches the same files this tab
          // draws, so a mention is a path the person can see.
          files: () => models.files.knownFiles,
          dispose: () {
            models.dispose();
          },
        );
      },
    ),
    factory: FactoryServices(
      factory: factory,
      outline: outline,
      drainFor: drains.drainFor,
      observeDrain: drains.observeDrain,
      pauseRunningWork: drains.pauseRunningWork,
      // The Floor follows the drain model, so a host's answered
      // status rebuilds the restart row it draws (fast restart,
      // R8).
      drainUpdates: drains,
      // The Floor's queue, one per host (queue spec §8): its lanes, the
      // ranked waiting list and the edges the view draws and its ranking
      // and approval actions write. The shell keeps the model for the
      // screen's lifetime.
      queueFor: (host) => QueueModel(hosts, factory, host: host),
      // A project thread's handoff (agent-first Studio, tasks 7-8): the
      // coordinated task its work was handed to, the assignments and the
      // result reported back. The route is keyed by the project's canonical
      // daemon id, which the fleet's project list is what carries, so a
      // project this host does not list draws no band rather than a link
      // that could not resolve.
      sourceHandoffFor: (host, thread) {
        final client = _clientFor(hosts, host);
        for (final project in store.projects(host: host)) {
          if (project.root != thread.project) continue;
          final projectID = project.mcpProjectID;
          if (projectID == null || projectID.isEmpty) {
            return null;
          }
          return SourceHandoffModel.forClient(
            client,
            host: host,
            projectId: projectID,
            threadId: thread.id,
          );
        }
        return null;
      },
      // The handoff review of a plan (F6 decision 8): what it inherits is
      // the project's factory defaults, read from the project's settings —
      // the document the project page edits — when the person hands the
      // plan off. A project that cannot be read still opens the sheet on
      // the host alone, because the review must open rather than fail: its
      // fields then say the project states them not, and the person
      // chooses the rest. The action creates the item through the one store
      // that reads the factory.
      //
      // A review opened from a planning thread brings the capture it was
      // reviewed from: the sheet shows that evidence, and the draft is
      // posted through the snapshot's handoff route, so the bridge's frozen
      // bytes and verified hashes are what the item is built from. The
      // new-work dialog passes no capture and keeps the create route.
      handoffFor:
          (host, project, title, plan, spec, {agentID, snapshot, draft}) async {
            final client = _clientFor(hosts, host);
            var defaults = const ProjectDefaults();
            try {
              final settings = await client.projectSettings(project);
              defaults = ProjectDefaults.fromSettings(settings.settings);
            } catch (_) {
              // The sheet opens stating what the project does not; a
              // settings read must not leave the plan unhanded.
            }
            // The version this review is bound to: the combined one the
            // bridge composes, so a settings change made while the review
            // is open is noticed at approval rather than frozen unread. A
            // read that fails leaves the review unbound, never blocked.
            String? version;
            try {
              version = await client.factorySettingsVersion(project);
            } catch (_) {
              version = null;
            }
            // What the host offers a handoff: its repositories, the
            // credentials they are reached with, the profiles it
            // serves and the implementer pools it defines, read
            // together because each is a shape the choices join the
            // others to. A read that fails still opens the sheet,
            // which says what could not be read and blocks approval: a
            // review that refuses to open states nothing.
            HandoffChoices choices;
            try {
              final answers = await Future.wait<Object>([
                client.repos(),
                client.credentials(),
                client.models(),
                client.factoryHostSettings(),
              ]);
              final host = answers[3] as FactoryHostSettingsState;
              var profiles = const <FactoryVerificationProfileView>[];
              try {
                final defaultsView = await client.factoryDefaults(project);
                profiles = defaultsView.verificationProfiles ?? const [];
              } catch (_) {
                // A host that serves no catalog (or could not be
                // read) still opens the sheet; it simply offers no
                // profile.
              }
              choices = HandoffChoices.of(
                repos: answers[0] as List<Repo>,
                credentials: answers[1] as List<Credential>,
                models: answers[2] as ModelsConfig,
                pools:
                    host.settings.providerPools ??
                    const <FactoryProviderPool>[],
                verificationProfiles: profiles,
              );
            } catch (error) {
              choices = HandoffChoices(failure: describeFailure(error));
            }
            // A review that is not bound to a capture is kept as a working
            // draft: it autosaves into the project's drafts, and approving
            // converts that draft rather than posting a second handoff
            // beside it. A capture-bound review keeps its own route and
            // saves nothing, because its plan and spec are the capture's.
            final DraftsModel? drafts = snapshot == null
                ? draftsOn(client, project)
                : null;
            // Reopening a draft from the composer's menu adopts exactly
            // the version the bridge holds, so the sheet's edits go back to
            // that draft rather than to a new one.
            if (drafts != null && draft != null) {
              drafts.adopt(draft);
            }
            var agents = const <String, ExternalAgent>{};
            try {
              agents = Map.unmodifiable((await client.externalAgents()).agents);
            } catch (_) {
              // A host whose agents cannot be read suggests none.
            }
            final person = await store.person(host);
            return HandoffModel(
              agents: agents,
              person: person,
              defaults: defaults,
              projectRoot: project,
              title: title,
              plan: plan,
              spec: spec,
              choices: choices,
              drafts: drafts,
              restoring: draft?.content,
              settingsVersion: version,
              readSettingsVersion: (root) =>
                  client.factorySettingsVersion(root),
              create: (request) => factory.create(host, request),
              reviewedSnapshot: snapshot,
              agentID: agentID,
              handoffSnapshot: (agent, snapshotID, request) =>
                  factory.handoff(host, agent, snapshotID, request),
            );
          },
      // One project's working drafts, for the composer's Drafts menu: the
      // same store a review opened from that composer autosaves into.
      draftsFor: (host, project) => draftsOn(_clientFor(hosts, host), project),
      // A planning thread's plan handoff (external agents plan 5, task 7):
      // the plan begins as the thread's newest answer, the files offered
      // are its own worktree's change, and the freeze is the capture route
      // that reads that worktree. A thread with no worktree offers no
      // files — its plan can still go, as documents alone — and a thread
      // that is not planning never builds a handoff at all.
      planHandoffFor: (host, thread, lastAnswer) {
        final client = _clientFor(hosts, host);
        var isolated = false;
        for (final agent in store.agents(host: host)) {
          if (agent.id == thread.id) {
            isolated = agent.isolated ?? false;
          }
        }
        return PlanHandoffModel(
          agentID: thread.id,
          lastAnswer: lastAnswer,
          changed: isolated ? () => client.diff(thread.id) : null,
          capture: (request) => client.freezePlan(thread.id, request),
        );
      },
      // A project's backlog (queue spec §8): the ranked work that is not a
      // plan yet, read and written through the same host's client.
      backlogFor: (host, root) =>
          BacklogModel(_clientFor(hosts, host), projectRoot: root),
      // A project's read-only past-conversation search (ML-08), read through
      // the same host's client without opening a session.
      recallFor: (host, root) =>
          ProjectRecallModel(client: _clientFor(hosts, host), project: root),
      // A project's harness friction review (ML-09): the saved postmortems of
      // the recent session sample, read through the same host's client.
      frictionFor: (host, root) =>
          ProjectFrictionModel(client: _clientFor(hosts, host), project: root),
    ),
    attention: AttentionServices(
      inbox: inbox,
      pulls: pulls,
      signals: signals,
      // The subscription-plan readings the Overview warns about and
      // Settings draws: one model for the window, read only while a
      // view is open (subscription usage design decision 1).
      plans: planUsage,
      inference: inference,
      // Answers a plan run's question, for a run opened from a project
      // page's list (F6 decision 12).
      answerRunFor: (host, agentID, answer) =>
          _clientFor(hosts, host).answerRun(agentID, answer),
    ),
    compose: ComposeServices(
      memory: memory,
      composerFor: (thread, view) => ComposerModel.forSession(
        _clientFor(hosts, thread.host),
        thread.id,
        view: view,
        // The composer posts to this thread's own host, and a receipt a
        // daemon that is updating answers names that host (durable
        // restart, plan 6 task 3). Without it the receipt drew "Queued"
        // with no machine named and nothing to open.
        host: thread.host,
        // The paperclip opens the host's own file dialog. The composer
        // decides whether what came back is text: a filter would refuse a
        // text file that has no extension and offer a binary named .txt.
        pick: pickTextFile,
        limitedTo: () => readSendingLimit(
          _clientFor(hosts, thread.host),
          thread.agent ?? '',
          () => store.identity(thread.host),
        ),
      ),
      // An external agent's model and effort for one session, read and
      // changed through that thread's own host (docs/external-agent-options).
      agentOptionsFor: (thread) => AgentOptionsModel.forSession(
        _clientFor(hosts, thread.host),
        thread.id,
      ),
      // The new-work dialog starts on the thread's own host and may start
      // on any other that answers with a project (spec D10, P8 plan 2
      // decision 6).
      newWorkFor: (host, project) {
        final routes = _newWorkRoutes(hosts, store);
        // What each host still needs before its first agent can run, read
        // from the store: the composer blocks Start on a host that cannot
        // run one and names the step, instead of starting a thread that
        // would sit idle (first run, decision 3).
        final setups = {
          for (final name in routes.keys) name: store.setup(name),
        };
        if (routes.isEmpty) {
          // Nothing answers with a project: the dialog still opens on the
          // thread's own host, which is what F6 built.
          return NewWorkModel.forProject(
            _newWorkProject(store, host, project),
            _clientFor(hosts, host),
            host: host,
            setup: store.setup(host),
            setupOf: store.setup,
            person: () => store.person(host),
          );
        }
        // The thread's host opens it, then the first live host — which is
        // what All hosts reads — then the first host that answers with a
        // project. The shell's own scope is not plumbed into this closure,
        // so a scope naming a later host still opens on the first live
        // one.
        final scope = placeHost(store.hosts, null);
        final open = routes.containsKey(host)
            ? host
            : (scope != null && routes.containsKey(scope)
                  ? scope
                  : routes.keys.first);
        return NewWorkModel.forHosts(
          host: open,
          routes: routes,
          project: _newWorkProject(store, open, project),
          setups: setups,
          setupOf: store.setup,
        );
      },
      // Makes a project from the sidebar's plus (new-project.md): it
      // starts on one host and may move to any other, so the model holds
      // every host's client.
      newProjectFor: (host) => NewProjectModel(
        clients: {for (final owner in hosts.hosts) owner.name: owner.client},
        host: host,
      ),
      // Removing a project (docs/remove-project/feature-spec.md): one model
      // for the host that holds it, over that host's own client.
      removeProjectFor: (host, root) =>
          RemoveProjectModel.forClient(_clientFor(hosts, host), root: root),
    ),
    marshal: MarshalServices(
      // Marshal's destination (agent-first Studio, task 5): one model per
      // host, reading that host's coordinated tasks and attention over its
      // own client. The task it read last is remembered through the same
      // preference store the project memory uses, so the sidebar entry
      // resumes it after a reload. The catalogue of host-qualified projects
      // is the fleet's, read when a draft's picker first offers it
      // (federation plan 4, task 4).
      marshalFor: (host) => studioMarshalModel(
        hosts: hosts,
        host: host,
        read: preferenceStore?.read,
        save: preferenceStore?.write,
      ),
      // Whether this session may read one project's factory work, which is
      // what offers the Floor's *Ask Marshal* on an item (factory-manager
      // design D10): the project's Marshal access `read`, which GET
      // /api/marshal/access answers. A project this host does not list, an
      // identity it does not carry, and a read that fails all offer nothing
      // rather than a conversation that could not answer.
      canAskMarshal: (host, root) async {
        BridgeClient? client;
        for (final owner in hosts.hosts) {
          if (owner.name == host) {
            client = owner.client;
            break;
          }
        }
        if (client == null) return false;
        for (final project in store.projects(host: host)) {
          if (project.root != root) continue;
          final projectID = project.mcpProjectID;
          if (projectID == null || projectID.isEmpty) {
            return false;
          }
          try {
            final view = await client.marshalAccess(projectId: projectID);
            return view.effective.read ?? false;
          } catch (_) {
            return false;
          }
        }
        return false;
      },
      // Whether this session may approve work in one project's
      // factory, which is what the proposal review and the
      // approval's recheck read (supervisor design D4, plan
      // 06-proposals task 1 step 9 and task 2 step 3): the
      // project's Marshal access `approveAndQueue`, which GET
      // /api/marshal/access answers. A project this host does
      // not list, an identity it does not carry, and a read that
      // fails all deny it rather than approving work nobody
      // granted.
      canApproveMarshal: (host, root) async {
        BridgeClient? client;
        for (final owner in hosts.hosts) {
          if (owner.name == host) {
            client = owner.client;
            break;
          }
        }
        if (client == null) return false;
        for (final project in store.projects(host: host)) {
          if (project.root != root) continue;
          final projectID = project.mcpProjectID;
          if (projectID == null || projectID.isEmpty) {
            return false;
          }
          try {
            final view = await client.marshalAccess(projectId: projectID);
            return view.effective.approveAndQueue ?? false;
          } catch (_) {
            return false;
          }
        }
        return false;
      },
      // A plan run's lanes name the roles they drew, read from the same
      // session's roster (F6 decision 11). The bridge resolves an agent id
      // to its session, so the run's thread id is what the route takes.
      rosterFor: (host, agentID) =>
          _clientFor(hosts, host).sessionRoster(agentID),
      // A typed link (plan 3.1): a planner or a plan run, named by its id
      // alone, which no fleet list carries. The read and its four answers
      // live in the model, so the screen and the tests share one
      // implementation of "found, missing, refused, or no answer".
      ownerFor: (host, place) => readOwner(_clientFor(hosts, host), place),
      // What Marshal's own session may do in one project's factory
      // (access findings 1-4): the project's default layer, keyed by the
      // daemon's opaque id rather than by the path. A project whose id the
      // host has not reported yet is built with none, so its section says
      // so instead of reading a route it cannot name.
      marshalAccessFor: (host, root) {
        final client = _clientFor(hosts, host);
        final id = store.projectId(host, root) ?? '';
        return MarshalAccessModel(
          projectId: id,
          read: () => client.marshalAccess(projectId: id),
          write: client.putMarshalAccessDefault,
        );
      },
    ),
    places: PlaceServices(
      read: readFleet,
      seen: seen,
      // The Overview's activity feed and the spend figures, read from the
      // selected set of hosts — the switcher's scope, or the whole fleet —
      // one request per host over that host's own client, which a browser
      // reaches through the daemon's forwarded `/api/hosts/<name>/…`
      // route (remote-studio F06). Each figure keeps its source and the
      // time it was read; two aliases that reach one daemon contribute
      // once; a host that could not answer leaves the total labelled
      // partial rather than silently smaller.
      readAudit: (selected) => readFleetAudit(hosts, selected),
      // The supervisor's Activity view draws the who-did-what audit
      // log beside its own rows: the same selected hosts, one bounded
      // page each, through the same proven daemon.
      readAuditRecords: (selected) => readFleetAuditRecords(hosts, selected),
      readUsage: (selected, {String by = 'project'}) =>
          readFleetUsage(hosts, selected, by: by),
      // The app coming back to the foreground dials what the background
      // dropped — one stream per host — and then the Studio reads the
      // fleet once, so the Floor is not the one it left minutes ago
      // (native apps 3, task 2).
      onResumed: () async {
        for (final host in hosts.hosts) {
          host.reconnect();
        }
      },
      automationsFor: sections.automations,
      libraryFor: sections.library,
      settingsFor: sections.settings,
      // The screen's one way of opening a place, offered to the sections
      // it builds here: a blocker in Settings › Hosts opens its work on
      // the host that owns it, through the same guard every place asks
      // (durable restart, plan 6 task 2).
      onNavigation: sections.attachNavigation,
      // An item's page asks what changed about it: the same leave,
      // with the Audit section already filtered to that item
      // (who-did-what D5, plan 3 task 3).
      onOpenAuditFor: sections.openAuditFor,
      // The project page (F6 decision 12): its settings are one document
      // read with the ETag that names it, so a save that names a tag the
      // bridge no longer holds is refused rather than overwriting a change
      // the person has not seen. Its runs are the runs of this project, read
      // from the same client.
      projectFor: (host, root) {
        final client = _clientFor(hosts, host);
        return ProjectModel(
          root: root,
          name: projectName(root),
          read: () => client.projectSettings(root),
          write: (settings, etag) =>
              client.putProjectSettings(root, settings, etag: etag),
          readHealth: () => client.projectHealth(root),
          readTrust: () => client.projectTrust(root),
          writeTrust: client.decideProjectTrust,
          readRuns: () async => [
            for (final run in await client.runs())
              if (run.project == root) run,
          ],
          discover: (repoID) => client.discoverRepo(repoID),
          // The Automations tab lists what this project actually has: its
          // own schedules, and the watches its agents started. The fleet
          // already knows which project an agent belongs to.
          readSchedules: client.schedules,
          readWatches: client.watches,
          // The Defaults tab's Agent row offers this host's configured
          // agents, read from the same client as the rest of the page.
          readAgents: () => client.externalAgents(root: root),
          // The identity Access reads, shared once for the app, for
          // suggesting the person's own account.
          person: () => store.person(host),
          // The Defaults tab's model pickers offer the refs this host
          // serves, read the same way the retry card reads them.
          readModels: () => retryModelChoices(client),
          readQuickDecisions: () async => (await client.factoryHostSettings())
              .settings
              .quickDecisions
              ?.model,
          // The expected-checks editor writes checks for the project's own
          // forge: its repository says which one, and a Gitea or Forgejo
          // repository reports CI as commit statuses.
          readRepos: client.repos,
          readStatusContexts: (repoID, branch) =>
              client.statusContexts(repoID, branch: branch),
          putSecret: client.putSecret,
          projectOfAgent: (agentID) {
            for (final agent in store.agents()) {
              if (agent.id == agentID) return agent.project;
            }
            return null;
          },
        );
      },
    ),
    preferences: Preferences(
      density: preferences.density,
      general: preferences,
      // The Floor's grouping and its folded groups are this device's own
      // (floor-attention D4, D10): they go through the same store the
      // appearance and density do, so a reload opens on the same list.
      readPreference: preferenceStore?.read,
      writePreference: preferenceStore?.write,
    ),
  );
  final router = studioRouter(
    // The start page is Now (Studio redesign D4), whichever build opens it.
    initial: page?.place ?? const Place.now(),
    buildPlace: (context, place) => FirstRunGate(
      enabled: isPhone && urlHosts.read().isEmpty,
      model: firstRunHosts,
      studio: Studio(
        services: services,
        initialPlace: place,
        startPage: page,
        // The router owns the address: a start page it redirected away from
        // (`/overview` is Now) is not adopted over the place it opened.
        routed: true,
      ),
    ),
  );
  usePathUrlStrategy();
  runApp(
    LinkOpener(
      open: addressOpener(),
      child: AnimatedBuilder(
        animation: Listenable.merge([preferences, appMode]),
        builder: (context, _) => askFirst
            ? EmberApp(
                brightness: preferences.brightness,
                home: FirstRunScreen(
                  onRunHere: () async {
                    await installLocalDaemon();
                    appMode.choose(AppMode.runHere);
                  },
                  onConnect: (name, address) async {
                    final url = urlHostAddress(address);
                    if (url == null) {
                      return const FirstRunAnswer.failed(
                        'That is not an address. Use the one the daemon’s proxy '
                        'publishes, such as https://box.tailnet.ts.net',
                      );
                    }
                    final answer = await probeUrlHost(url);
                    final failure = answer.failure;
                    if (failure != null) return FirstRunAnswer.failed(failure);
                    final given = name.trim();
                    urlHosts.add(
                      UrlHost(name: given.isEmpty ? url.host : given, url: url),
                    );
                    appMode.choose(AppMode.connect);
                    return FirstRunAnswer.answered(version: answer.version);
                  },
                ),
              )
            : EmberApp.router(
                brightness: preferences.brightness,
                routerConfig: router,
              ),
      ),
    ),
  );
  factory.start();
  signals.start();
  // A phone runs no Marshal: it has no `marshal` binary, no daemon socket
  // and no menu-bar item, so the tray is never started there (native apps
  // D6). The split is decided here, by the build, rather than by a tray
  // that fails on a binary the platform does not have.
  if (runsLocalDaemon) {
    // The tray follows the mode (native apps D3): run here keeps the menu it
    // always had, and connect reports what this app can reach of each address it
    // holds and runs no daemon command at all. A desktop with no menu-bar item —
    // a Linux session without AppIndicator — keeps running as the window, and
    // the reason is written once for Settings to say.
    await startTray(
      mode: kIsWeb ? null : appMode,
      hosts: () => trayHostLines(hosts),
      glances: () => trayGlancesOf(
        hosts: hosts,
        store: store,
        inbox: inbox,
        factory: factory,
        inference: inference,
      ),
      openPlace: sections.openFromNotification,
      setPaused: (host, paused) =>
          paused ? factory.pause(host) : factory.resume(host),
      onTrayUnavailable: (reason) =>
          preferenceStore?.write(trayUnavailablePreference, reason),
    );
  }
}

/// What this app can reach of each address it holds, in the tray's four words
/// (native apps D3).
///
/// It is read from the fleet's own reach — the stream each host follows — so
/// the tray and the Studio never disagree about whether a host is answering.
List<TrayHostLine> trayHostLines(HostRegistry hosts) => [
  for (final host in hosts.hosts)
    TrayHostLine(name: host.name, reach: _trayReach(host.reach)),
];

/// Every host as the tray's menu shows it, from what the Studio already holds.
///
/// It is the app's own read, handed to the tray so the tray opens no socket
/// for it: Now's groups for what needs a person and what runs, the
/// Inference panel's providers, and each host's factory health for its pause.
List<TrayHostGlance> trayGlancesOf({
  required HostRegistry hosts,
  required FleetStore store,
  required InboxModel inbox,
  required FactoryStore factory,
  required InferenceModel inference,
}) {
  final hostStates = <TrayHostState>[
    for (final host in hosts.hosts)
      (
        name: host.name,
        connected: host.reach == HostReach.live,
        state: TrayHostLine(
          name: host.name,
          reach: _trayReach(host.reach),
        ).words,
      ),
  ];
  final (:floor, :statuses) = nowDataOf(
    store: store,
    inbox: inbox,
    factory: factory,
  );
  final groups = nowGroups(
    asks: inbox.asks,
    orders: floor.allOrders,
    statuses: statuses,
    now: store.now,
  );
  return trayGlances(
    hosts: hostStates,
    groups: groups,
    orders: floor.allOrders,
    statuses: statuses,
    providersOn: inference.providersOn,
    healthOf: factory.healthOf,
    now: store.now,
  );
}

/// The fleet's reach in the tray's words. A host still dialling has not
/// answered, which is the same thing the menu can say of one that has stopped:
/// nothing is reachable at that address just now.
TrayReach _trayReach(HostReach reach) => switch (reach) {
  HostReach.live => TrayReach.connected,
  HostReach.stale => TrayReach.stale,
  HostReach.unauthorized => TrayReach.signedOut,
  HostReach.unreachable || HostReach.connecting => TrayReach.unreachable,
};

/// The place the page at [page] names, as this build reads it (F8 decision 2).
///
/// The Studio is mounted at `/` once F8 lands, and at `/next/` during the
/// trial; either way the place is what follows the mount point.
StartPlace startPlaceFromPage(Uri page) {
  var path = page.path;
  for (final mount in const ['/next']) {
    if (path == mount || path.startsWith('$mount/')) {
      path = path.substring(mount.length);
      break;
    }
  }
  return startPlace(
    path: path,
    hash: page.hasFragment ? '#${page.fragment}' : '',
  );
}

/// The client that reaches [name], or a client that answers every request with
/// "no such host".
///
/// A screen can ask for a host discovery has not listed — a remembered thread
/// on a host since removed from `fleet.toml`, a click that lands before the
/// first discovery answers. The old lookup here threw `StateError`, which took
/// the window down; a failing client keeps the screen drawn and shows the
/// failure in the place that already reports a bridge failure.
BridgeClient _clientFor(HostRegistry hosts, String name) =>
    _maybeClientFor(hosts, name) ?? BridgeClient(_MissingHostTransport(name));

/// The client that reaches [name], or null when no host by that name is known.
BridgeClient? _maybeClientFor(HostRegistry hosts, String name) {
  for (final host in hosts.hosts) {
    if (host.name == name) return host.client;
  }
  return null;
}

/// One in-flight open per session binding: a cold open that races the stack's
/// own read sends one `openSession`, and a later one starts again once the
/// first has settled. A failed open is the caller's answer, as it was before.
class _SessionOpens {
  final _inflight = <String, Future<void>>{};

  Future<void> open(
    String host,
    String sessionID,
    Future<void> Function() open,
  ) {
    final key = '$host\u0000$sessionID';
    final pending = _inflight[key];
    if (pending != null) return pending;
    final started = Future<void>.sync(open);
    late final Future<void> shared;
    shared = started.whenComplete(() {
      if (identical(_inflight[key], shared)) _inflight.remove(key);
    });
    _inflight[key] = shared;
    return shared;
  }
}

/// The transport of a host this app cannot reach: every request fails with the
/// same sentence, which each caller already knows how to show.
class _MissingHostTransport implements Transport {
  _MissingHostTransport(this.name);

  final String name;

  BridgeFailure get _failure =>
      BridgeFailure(404, 'Host "$name" is not available');

  @override
  Future<Response> send(Request request) async => throw _failure;

  @override
  Stream<String> lines(Request request) async* {
    throw _failure;
  }
}

/// The client that reaches [name], or a failure the model above it swallows:
/// a host can leave the fleet between a destination being written and read
/// back, and every caller of this treats "no such host" as "nothing to say".
BridgeClient _clientNamed(HostRegistry hosts, String name) =>
    _clientFor(hosts, name);

/// The memory this window keeps of where a person was working: this device's
/// own record of the project and thread it selected last (agent-first Studio,
/// task 2), and — beside it — the daemon's record of the same places, which is
/// what offers a device that has never opened this project the place the
/// person was last in (remote Studio plan 3, task 2).
///
/// The shared half is best-effort in both directions: a daemon that keeps no
/// operator state, or that cannot answer, leaves the device's own memory to
/// answer the reload and offers no Continue. [read] and [save] are the
/// device's own store, handed in rather than reached for, so `model/` holds no
/// socket and a test keeps its memory in a map.
ProjectMemory studioMemory({
  required HostRegistry hosts,
  required FleetStore store,
  String? Function(String key)? read,
  void Function(String key, String value)? save,
}) => ProjectMemory(
  read: read,
  save: save,
  shared: SharedPlaces.forHosts(
    (name) => _clientNamed(hosts, name),
    // The daemon this Studio opens on: the first host that answers, which is
    // this machine's own daemon (or, in a browser, the one that served the
    // page). Its places are the ones a cold start offers.
    home: () => placeHost(store.hosts, null) ?? '',
  ),
);

/// Settings' Hosts section's model for the daemon [client] reaches (F7
/// decision 7, plan 2 task 2): the fleet's rows from the store, the commands
/// that edit `fleet.toml`, the tunnels the local daemon keeps, and the daemon's
/// own account of those hosts — why one is not carrying traffic, since when it
/// was enrolled, and what preview links this device can open.
///
/// The host document is an extra, never a precondition: the model keeps a
/// failed read as "nothing new to say", so a daemon older than the document
/// leaves the panel exactly as it drew it before.
HostsModel studioHostsModel({
  required FleetStore store,
  required HostRegistry registry,
  required BridgeClient client,
  required UrlHosts urlHosts,
}) => HostsModel(
  () => store.hosts,
  // A host that stops answering, or answers again, moves its row without the
  // person asking: the section and a detail open on it follow the store.
  fleet: store,
  // Hosts are added and removed on the daemon that keeps the tunnels — the one
  // this app runs beside, never a host reached through a forward (one-daemon
  // D15, plan 7). The first host is that daemon.
  profiles: _hostsCommands(registry),
  rediscover: registry.discover,
  forget: registry.forget,
  // The hosts the person added by their address are this device's own, kept in
  // its preferences rather than in the daemon's fleet file (native apps D1).
  urlHosts: urlHosts,
  // What answers at an address is read before a host is kept there: the add
  // form shows the daemon's version and profile, or why nothing answered (D2).
  probeUrl: probeUrlHost,
  // The tunnels the local daemon keeps, as `GET /api/daemon` reports them. A
  // browser has no daemon of its own to ask (D7), and neither has a phone: the
  // hosts it reaches are the addresses its person added, reached over HTTPS
  // rather than through an SSH forward on another machine (native apps D6).
  tunnels: kIsWeb || isPhone
      ? null
      : () async => {
          for (final host in (await client.daemon()).hosts)
            host.name: HostTunnel(
              state: host.state.wire,
              lastError: host.lastError ?? '',
              since: host.since > 0
                  ? DateTime.fromMillisecondsSinceEpoch(host.since, isUtc: true)
                  : null,
            ),
        },
  // The daemon's own host document: enrollment, a problem and its remedy, and
  // this device's preview reach. A host the document does not name keeps the
  // row it already had.
  hosts: client.hosts,
  // Each host's own client, so a host's daemon update is read and acted on
  // where it is: the selected host's operation, never another's
  // (durable-restart-drain § Marshal Studio).
  drainClient: (host) => _clientNamed(registry, host),
);

/// The hosts commands as the daemon this app runs beside reports them, or null
/// when discovery found no host to run them on.
FleetProfiles? _hostsCommands(HostRegistry registry) =>
    registry.hosts.isEmpty ? null : fleetProfiles(registry.hosts.first.client);

/// Every host-qualified project a Marshal task may name, read from each host
/// the fleet lists (federation plan 4, task 4).
///
/// A target names its owner by the daemon's stable instance identity and the
/// project by that daemon's own opaque id, never by a path: two daemons can
/// hold one path, and the host is half of what a project is. The serving
/// daemon itself is named by no host at all — empty is that daemon, which is
/// what a create carrying this scope means by it.
///
/// A host that cannot answer contributes nothing, and a project the daemon has
/// not minted an id for cannot be named: a task then stays host-local, which
/// is a valid scope rather than an error to clear.
Future<List<MarshalTarget>> readMarshalTargets(
  HostRegistry hosts, {
  required String serving,
}) async {
  final targets = <MarshalTarget>[];
  for (final host in hosts.hosts) {
    final List<ProjectStatus> projects;
    try {
      projects = await host.client.projects();
    } catch (_) {
      continue;
    }
    var owner = '';
    if (host.name != serving) {
      try {
        owner = (await host.client.daemon()).instanceID ?? '';
      } catch (_) {
        continue;
      }
      // A daemon that names no identity cannot own a target: an empty host
      // means the serving daemon, which would name the wrong one.
      if (owner.isEmpty) continue;
    }
    for (final project in projects) {
      final id = project.mcpProjectID;
      if (id == null || id.isEmpty) continue;
      targets.add(
        MarshalTarget(
          host: owner,
          projectId: id,
          projectName: projectName(project.root),
        ),
      );
    }
  }
  return targets;
}

/// Marshal's model for [host], as the composition root builds it: the host's
/// own tasks, drafts and attention over its own client, and the fleet's
/// catalogue of host-qualified projects — what lets one task reach work on
/// more than one daemon (federation plan 4, task 4).
MarshalModel studioMarshalModel({
  required HostRegistry hosts,
  required String host,
  String? Function(String key)? read,
  void Function(String key, String value)? save,
}) => MarshalModel.forClient(
  host,
  _clientNamed(hosts, host),
  read: read,
  save: save,
  targets: () => readMarshalTargets(hosts, serving: host),
);

/// The new-work routes of every host the dialog may start on: the ones that are
/// live and list at least one project, in discovery order (P8 plan 2 decision
/// 6). Each is built from that host's client and its first project, as a
/// single-host dialog always has been.
Map<String, NewWorkRoutes> _newWorkRoutes(
  HostRegistry hosts,
  FleetStore store,
) {
  final routes = <String, NewWorkRoutes>{};
  for (final owner in hosts.hosts) {
    final live = store.hosts.any(
      (host) => host.name == owner.name && host.live,
    );
    if (!live) continue;
    final projects = store.projects(host: owner.name);
    if (projects.isEmpty) continue;
    routes[owner.name] = NewWorkRoutes.forProject(
      projects.first,
      owner.client,
      person: () => store.person(owner.name),
    );
  }
  return routes;
}

/// The project a new-work dialog opens on, on [host]: the thread's own project
/// when that host lists it, else the first project the host lists, and — on a
/// host that lists none — the thread's project, which is what F6 opened on.
ProjectStatus _newWorkProject(FleetStore store, String host, String root) {
  final projects = store.projects(host: host);
  for (final project in projects) {
    if (project.root == root) return project;
  }
  if (projects.isNotEmpty) return projects.first;
  return ProjectStatus(
    root: root,
    available: true,
    trust: TrustState.trustNA,
    isolation: 'available',
  );
}

/// One project's working drafts on [client] (F6 decision 10): the store a
/// review started from the composer autosaves into, and the list its Drafts
/// menu reopens.
///
/// Every route is the bridge's own, so the draft a review keeps and the draft
/// it converts are the same document: the autosave writes the editor's
/// choices, and approving converts exactly the version the sheet displayed.
DraftsModel draftsOn(BridgeClient client, String project) => DraftsModel(
  projectRoot: project,
  create: client.createWorkingDraft,
  save: client.saveWorkingDraft,
  read: client.workingDraft,
  list: client.workingDrafts,
  remove: client.deleteWorkingDraft,
  convert: client.convertWorkingDraft,
);

/// The three sectioned places F7 built, each built for the host that answers.
///
/// Each place reads one bridge, so it reads the host the Studio's switcher
/// names — the host [placeHost] resolves (spec D1). A place's models are built
/// the first time a person opens that host's place and kept for the life of the
/// window: its rows are read once, and an edit in progress survives moving
/// around the Studio. Two hosts are two sets of models, holding that host's
/// rows (spec D2: a section merges nothing across hosts).
///
/// The fleet's own host list comes from the store, so the Hosts section is
/// the one section that is not a bridge read — and it reads the same store
/// under every host, as General reads this window's preferences.
/// The hosts this phone can reach, as the push needs them: the addresses the
/// person added, kept in the Studio's preferences (native apps D1), each with
/// the HTTPS client that reaches it. A phone runs no local daemon (D6), so the
/// daemons found through SSH tunnels on a desktop are never here.
Iterable<DevicePushHost> pushHosts(PreferenceStore? preferences) sync* {
  for (final host in UrlHosts(preferences).read()) {
    yield DevicePushHost(
      name: host.name,
      url: host.url,
      client: urlBridgeClient(host.url),
    );
  }
}

/// The background entry the UnifiedPush connector starts for a message or an
/// endpoint change while the app is closed (native apps 4, task 2): only the
/// push runs, and a message is shown as a notification. A tap on that
/// notification launches the app itself, which reads its link then.
Future<void> runPushBackground() async {
  final preferenceStore = await openPreferenceStore();
  final push = openPushAdapter(preferences: preferenceStore);
  if (push == null) return;
  await DevicePush(
    push: push,
    hosts: () => pushHosts(preferenceStore),
    open: (_) {},
  ).install(openOnTap: false);
}

class _Sections {
  _Sections({
    required this.hosts,
    required this.store,
    required this.factory,
    required this.preferences,
    required this.signals,
    this.memory,
    required this.plans,
    required this.inference,
    required this.urlHosts,
    required this.mode,
    required this.stopDaemon,
    required this.trayUnavailable,
    required this.push,
  }) {
    _automations = PerHost<_Automations>(
      (host) => _Automations(
        _clientFor(host)!,
        projects: _rootsOf(host),
        host: host,
        now: store.now,
        // A write in a section is a change the host's signals read: the
        // Overview's card and the inbox say so again (spec D4).
        onWrote: () => signals.refresh(host),
      ),
      dispose: (models) => models.dispose(),
    );
    _library = PerHost<_Library>(
      (host) => _Library(_clientFor(host)!, projects: _grantProjectsOf(host)),
      dispose: (models) => models.dispose(),
    );
    _settings = PerHost<_Settings>(
      (host) => _Settings(
        _clientFor(host)!,
        host: host,
        store: store,
        factoryStore: factory,
        preferences: preferences,
        registry: hosts,
        urlHosts: urlHosts,
        mode: mode,
        stopDaemon: stopDaemon,
        trayUnavailable: trayUnavailable,
        push: push,
        plans: plans,
        inference: inference,
      ),
      dispose: (models) => models.dispose(),
    );
    // A host whose profile was removed is forgotten from all three (spec D9).
    hosts.addListener(_hostsChanged);
    _hostsChanged();
    // The projects a section lists are the host's as the fleet knows it now:
    // a place opened before the first read, and a project added while it is
    // open, are both told here.
    store.addListener(_projectsChanged);
    store.addSchedulesListener(_schedulesChanged);
  }

  /// A host sent a schedules delta: a schedule was saved or deleted, or a
  /// scheduled run's result changed. A Schedules tab that has read the list
  /// reads it again, and one nobody opened pays nothing.
  void _schedulesChanged(String host) {
    if (!_automations.holds(host)) return;
    unawaited(_automations.of(host).schedules.refreshIfLoaded());
  }

  final HostRegistry hosts;
  final FleetStore store;

  /// The work items, so the Audit section names one by its title rather than
  /// by its id (who-did-what plan 3, task 2).
  final FactoryStore factory;

  final GeneralPreferences preferences;

  /// Where this window remembers the project a person was last in, per host.
  /// Library's Memory opens on that project rather than on whichever the host
  /// happens to list first (access finding 6).
  final ProjectMemory? memory;

  /// The hosts this device reaches at an address of their own, kept in its
  /// preferences (native apps D1). One store under every host, as the fleet's
  /// host list is one.
  final UrlHosts urlHosts;

  /// Whether this app runs Marshal here or connects elsewhere (native apps
  /// D3), or null in a browser, which never chose. One store under every host,
  /// as the fleet's host list is one.
  final AppModeStore? mode;

  /// Stops this machine's daemon, or null in a build that runs none. Settings'
  /// mode row asks before leaving *run here*, and this is what acts on the
  /// answer.
  final Future<void> Function()? stopDaemon;

  /// Why this desktop shows no menu-bar item, or null when it has one (native
  /// apps D3, task 3). Read when Settings builds its rows, so a reason the tray
  /// only learned at startup is what the section says.
  final String? Function()? trayUnavailable;

  /// Every host's signals, re-read whenever an Automations section writes:
  /// the Overview's card and the inbox's asks are that read's (spec D4).
  final SignalsStore signals;

  /// The plan-usage readings every host reported (usage UI design §2.6). One
  /// model for the window, not one per host: the gauge button, Settings ›
  /// Inference and Connections all read it, scoped by the shell's host scope.
  final ProviderUsageModel plans;

  /// What the bar's gauge button and *Inference* show, over those readings.
  final InferenceModel inference;

  /// Where this window opens a place, offered by the shell when it mounts.
  ///
  /// Settings' sections are built here rather than by the screen, so the one
  /// way out of the screen reaches a section that opens work — Settings ›
  /// Hosts' blocker rows — through this (durable restart, plan 6 task 2). It
  /// stays null until the shell offers one, and a section built before then
  /// draws its blocker as a fact rather than as a link that goes nowhere.
  void Function(Place place)? _open;

  /// Offers the window's one way of opening a place.
  ///
  /// A notification tap that launched the app arrives before the shell mounts
  /// and offers its navigation, so the place it names is queued here and
  /// opened as soon as the shell offers one (native apps 4, task 3).
  void attachNavigation(void Function(Place place) go) {
    _open = go;
    final pending = _pendingNotification;
    if (pending != null) {
      _pendingNotification = null;
      go(pending);
    }
  }

  /// Opens a place a notification tap names. A tap can arrive before the
  /// shell has offered its navigation, so it waits here for that.
  void openFromNotification(Place place) {
    final open = _open;
    if (open != null) {
      open(place);
      return;
    }
    _pendingNotification = place;
  }

  /// The place a notification tap named before the shell mounted.
  Place? _pendingNotification;

  /// The phone's push adapter, or null in a build that has none (the desktop
  /// Studio). Settings' Notifications section reads the device's own state
  /// through it (native apps 4, task 2).
  final PushAdapter? push;

  /// Opens Settings' Audit section filtered to one work item: what an item's
  /// page asks when a person wants to know what changed about it
  /// (who-did-what D5, plan 3 task 3).
  ///
  /// The filter is set before the place opens, so the read the section makes
  /// is the item's own; the rows the previous read left are replaced when it
  /// answers, as any filter change in a section replaces them.
  void openAuditFor(String host, String itemID) {
    final models = _settings.of(host);
    unawaited(models.audit.filterItem(itemID));
    _open?.call(Place(PlaceKind.settings, section: 'audit', host: host));
  }

  late final PerHost<_Automations> _automations;
  late final PerHost<_Library> _library;
  late final PerHost<_Settings> _settings;

  /// The hosts the three caches were last built for: the ones the registry
  /// listed when it last changed.
  final _known = <String>{};

  /// The registry changed: a host it no longer lists is forgotten from all
  /// three caches, so its models are disposed and a host of that name, added
  /// again, is built afresh (spec D9).
  void _hostsChanged() {
    final listed = {for (final host in hosts.hosts) host.name};
    for (final name in _known.difference(listed)) {
      _automations.forget(name);
      _library.forget(name);
      _settings.forget(name);
    }
    _forgetDesigners(listed);
    _known
      ..clear()
      ..addAll(listed);
  }

  /// The fleet changed: the sections that list a host's projects are given the
  /// ones it has now. A host whose place was never opened has none to give.
  void _projectsChanged() {
    for (final host in hosts.hosts) {
      final name = host.name;
      if (_automations.holds(name)) {
        unawaited(_automations.of(name).bots.setProjects(_rootsOf(name)));
        _automations.of(name).recipes.setProjects(_rootsOf(name));
      }
      if (_library.holds(name)) {
        _library.of(name).clients.setProjects(_grantProjectsOf(name));
      }
    }
  }

  List<String> _rootsOf(String host) => [
    for (final project in store.projects(host: host)) project.root,
  ];

  /// The projects a new schedule starts on: the one this window was last in
  /// on [host] first, then the rest the host lists.
  List<String> _scheduleProjectsOf(String host) {
    final current = _projectFor(host);
    final roots = _rootsOf(host);
    if (current.isEmpty) return roots;
    return [
      current,
      for (final root in roots)
        if (root != current) root,
    ];
  }

  /// The projects of [host] a grant can be keyed by: the bridge names each by
  /// an id of its own, and one it has not minted yet cannot be granted.
  List<GrantProject> _grantProjectsOf(String host) => [
    for (final project in store.projects(host: host))
      if (project.mcpProjectID case final id? when id.isNotEmpty)
        (root: project.root, id: id),
  ];

  /// The client that reaches [host], or null when this fleet no longer lists
  /// it: a host can go away between the shell's build and this call.
  BridgeClient? _clientFor(String host) {
    for (final owner in hosts.hosts) {
      if (owner.name == host) return owner.client;
    }
    return null;
  }

  /// The environment designer's models, one per (host, template).
  ///
  /// The designer is rebuilt whenever its section draws again, so a model made
  /// inline in the builder would be a new, never-disposed notifier every frame
  /// — and the designer's own listener, bound in `initState`, would keep
  /// pointing at the model nobody reads any more.
  final _designers = <String, EnvironmentModel>{};

  /// The designer model for [name] on [host], built once and kept.
  ///
  /// A published version that moved on rebuilds the model — but only when
  /// there is nothing unsaved to lose, so an edit in progress is never thrown
  /// away by a refresh of the list behind it.
  EnvironmentModel _designerFor(
    String host,
    String name,
    int published,
    BridgeClient client,
  ) {
    final key = '$host\u0000$name';
    final existing = _designers[key];
    if (existing != null &&
        (existing.published == published || existing.hasUnsavedEdits)) {
      return existing;
    }
    existing?.dispose();
    return _designers[key] = EnvironmentModel(
      name: name,
      source: _settings.of(host).environments.loadedOf(name)?.source ?? '',
      client: client,
      published: published,
    );
  }

  /// Disposes and forgets the designer models of a host the fleet no longer
  /// lists, so a removed host's notifiers do not outlive it.
  void _forgetDesigners(Set<String> listed) {
    for (final key in _designers.keys.toList(growable: false)) {
      final host = key.split('\u0000').first;
      if (listed.contains(host)) continue;
      _designers.remove(key)?.dispose();
    }
  }

  /// Whether [host] is the daemon on this machine. A host this fleet does not
  /// list reads as another machine's, which is what the sections' words
  /// assume when they say where a person signs in.
  bool _isLocal(String host) {
    for (final known in hosts.hosts) {
      if (known.name == host) return known.kind == HostKind.local;
    }
    return false;
  }

  /// The project a section that is scoped to one starts at: the one this
  /// window last opened on [host], when the host still lists it, and [host]'s
  /// first otherwise — in the order the fleet lists them, and none where it
  /// lists none.
  String _projectFor(String host) => projectForHost(
    store.projects(host: host),
    host: host,
    last: memory?.lastProject,
  );

  /// The three places, each built for [host] — the host the Studio's switcher
  /// names, or the first live host under "All hosts" (spec D1).
  Widget? automations(String host, int section, StateKind? state) {
    final client = _clientFor(host);
    if (client == null) return null;
    final models = _automations.of(host);
    final bots = models.bots;
    return AutomationsPlace(
      // Each section is read after its place is drawn, so the tabs' counts
      // follow the models rather than the fleet that drew them.
      changes: Listenable.merge([
        bots,
        models.schedules,
        models.watches,
        models.recipes,
      ]),
      bots: (tabs, state) => bots.projects.isEmpty
          ? PlannedTab(
              name: 'Bots',
              note:
                  'The review bot and the CI fixer are set per project, and '
                  'this fleet lists none yet.',
              tabs: tabs,
            )
          : BotsTab(
              model: bots,
              tabs: tabs,
              state: state,
              onOpenAgent: (id) =>
                  _open?.call(Place(PlaceKind.thread, host: host, id: id)),
            ),
      schedules: (tabs, state) => SchedulesTab(
        model: models.schedules,
        tabs: tabs,
        state: state,
        projects: _scheduleProjectsOf(host),
        recipes: models.recipes,
        onOpenAgent: (agent) =>
            _open?.call(Place(PlaceKind.thread, host: host, id: agent)),
      ),
      watches: (tabs, state) => WatchesTab(
        model: models.watches,
        tabs: tabs,
        state: state,
        onOpenAgent: (id) =>
            _open?.call(Place(PlaceKind.thread, host: host, id: id)),
      ),
      recipes: (tabs, state) => RecipesTab(
        model: models.recipes,
        tabs: tabs,
        state: state,
        onOpenAgent: (id) =>
            _open?.call(Place(PlaceKind.thread, host: host, id: id)),
      ),
      tab: section,
      state: state,
      // Each tab says how many entries it holds, from the model that already
      // holds them (F9 B4). Bots counts the project's forge rows; a fleet with
      // no project draws the planned tab, which has nothing to count.
      counts: () => {
        0: bots.projects.isEmpty ? null : bots.items.length,
        1: models.schedules.items.length,
        2: models.watches.items.length,
        3: models.recipes.items.length,
      },
      // New automation starts the kind it names (F9 B4), in the tab that owns
      // that form.
      onNew: (tab, context) async {
        switch (tab) {
          case 1:
            SchedulesTab.create(
              context,
              models.schedules,
              projects: _scheduleProjectsOf(host),
              recipes: models.recipes,
              onOpenAgent: (agent) =>
                  _open?.call(Place(PlaceKind.thread, host: host, id: agent)),
            );
          case 2:
            await showWatchForm(context, models.watches);
          case 3:
            RecipesTab.create(
              context,
              models.recipes,
              onOpenAgent: (id) =>
                  _open?.call(Place(PlaceKind.thread, host: host, id: id)),
            );
        }
      },
    );
  }

  Widget? library(String host, int section, StateKind? state) {
    final client = _clientFor(host);
    if (client == null) return null;
    final models = _library.of(host);
    final project = _projectFor(host);
    final memory = models.memory.of(project);
    return LibraryPlace(
      skills: (tabs, state) =>
          SkillsTab(model: models.skills, tabs: tabs, state: state),
      plugins: (tabs, state) =>
          PluginsTab(model: models.plugins, tabs: tabs, state: state),
      mcp: (tabs, state) =>
          McpTab(model: models.clients, tabs: tabs, state: state),
      memory: (tabs, state) => memory == null
          ? PlannedLibraryTab(
              name: 'Memory',
              note:
                  'Memory is kept per project, and this fleet lists none yet.',
              tabs: tabs,
            )
          : MemoryTab(
              model: memory,
              tabs: tabs,
              state: state,
              projects: [
                for (final listed in store.projects(host: host)) listed.root,
              ],
              project: project,
              modelFor: models.memory.of,
              suggestions: models.suggestions.of(project),
              suggestionsFor: models.suggestions.of,
            ),
      sessions: (tabs, state) =>
          SessionsTab(model: models.sessions, tabs: tabs, state: state),
      tab: section,
      state: state,
    );
  }

  Widget? settings(String host, int section, StateKind? state) {
    final client = _clientFor(host);
    if (client == null) return null;
    final models = _settings.of(host);
    return SettingsPlace(
      preferences: preferences,
      index: section,
      state: state,
      sections: {
        SettingsSectionKind.hosts: (state) => HostsSection(
          model: models.hosts,
          state: state,
          now: store.now,
          // A blocker row names work on the host that owns it, and opening it
          // is the same leave any place asks the one guard for (durable
          // restart, plan 6 task 2). Null until the shell offers a way out.
          onOpenWork: _open,
        ),
        SettingsSectionKind.environments: (state) => EnvironmentsSection(
          model: models.environments,
          state: state,
          designer: (row) => EnvironmentDesigner(
            model: _designerFor(host, row.name, row.version, client),
            state: state,
          ),
        ),
        SettingsSectionKind.connections: (state) => ConnectionsSection(
          model: models.connections,
          state: state,
          onChanged: () => unawaited(models.models.load()),
        ),
        // The one setup sheet both sections open, on this host's shared
        // Connections model: the Connections section opens it from there, and
        // Models and routing is handed the same action here, on the same host's
        // models. Creating or discovering reads the Models rows again, so the
        // key row and the discovered models appear on this host alone, and
        // the pickers (the model sheet, the Factory handoff) read the host's
        // config anew rather than a stale copy.
        SettingsSectionKind.models: (state) => ModelsSection(
          model: models.models,
          state: state,
          host: host,
          onAddProvider: (context) async {
            await showProviderSheet(
              context,
              models.connections,
              host: host,
              enabled: providerSetupWritable(
                canWrite: models.models.canWrite,
                state: state,
              ),
              onChanged: () => unawaited(models.models.load()),
            );
          },
        ),
        SettingsSectionKind.agents: (state) => AgentsSection(
          model: models.agents,
          accounts: models.accounts,
          // The registry this host installs from, which its one sheet reads
          // (plan 3 Task 9). Opening it fetches nothing: a person asks.
          registry: models.agentRegistry,
          state: state,
          // A person signs in where the daemon runs, so the words name that
          // machine: this one, or the host the section is open on.
          machine: _isLocal(host) ? 'this machine' : host,
        ),
        SettingsSectionKind.secrets: (state) =>
            SecretsSection(model: models.secrets, state: state),
        SettingsSectionKind.network: (state) =>
            NetworkSection(model: models.network, state: state),
        SettingsSectionKind.inference: (state) => InferenceSection(
          model: inference,
          usage: models.usage,
          order: models.order,
          host: host,
          state: state,
          onOpenProject: (root) => _open?.call(
            Place(
              PlaceKind.project,
              host: host,
              id: root,
              query: const {'tab': 'defaults'},
            ),
          ),
          reachFor: (side, except) => models.factoryStore.defaultReach(
            host,
            side == OrderSide.builds
                ? RouteRole.implementer
                : RouteRole.reviewer,
            except: except,
          ),
        ),
        SettingsSectionKind.notifications: (state) =>
            NotificationsSection(model: models.notifications, state: state),
        SettingsSectionKind.access: (state) =>
            AccessSection(model: models.access, state: state),
        SettingsSectionKind.factory: (state) => FactorySection(
          model: models.factory,
          state: state,
          reviewStats: models.reviewStats,
          grants: models.hostGrants,
          disk: models.disk,
        ),
        SettingsSectionKind.audit: (state) => AuditSection(
          model: models.audit,
          state: state,
          // A record names the item, session or project it changed; opening
          // one is the same leave any place asks (who-did-what D5). A build
          // with no way out draws the record as a fact.
          onOpenItem: (id) =>
              _open?.call(Place(PlaceKind.thread, host: host, id: id)),
          onOpenSession: (id) =>
              _open?.call(Place(PlaceKind.thread, host: host, id: id)),
          onOpenProject: (root) =>
              _open?.call(Place.conversation(host: host, id: root)),
        ),
        SettingsSectionKind.general: (state) =>
            GeneralSection(model: models.general, state: state),
      },
    );
  }
}

/// Automations' four sections' models (F7 decision 4), read once.
class _Automations {
  _Automations(
    BridgeClient client, {
    required List<String> projects,
    required String host,
    required DateTime now,
    void Function()? onWrote,
  }) : bots = BotsModel(client, projects: projects, now: now, onWrote: onWrote),
       schedules = SchedulesModel(client),
       watches = WatchesModel(client, host: host, now: now, onWrote: onWrote),
       recipes = RecipesModel(client, projects: projects) {
    for (final model in <SectionModel<Object>>[
      bots,
      schedules,
      watches,
      recipes,
    ]) {
      unawaited(model.load());
    }
  }

  final BotsModel bots;
  final SchedulesModel schedules;
  final WatchesModel watches;
  final RecipesModel recipes;

  /// Disposes the four models this set built, and nothing that is not its own.
  void dispose() {
    for (final model in <SectionModel<Object>>[
      bots,
      schedules,
      watches,
      recipes,
    ]) {
      model.dispose();
    }
  }
}

/// Library's five sections' models (F7 decision 5), read once.
class _Library {
  _Library(BridgeClient client, {required List<GrantProject> projects})
    : skills = SkillsModel(client, scope: 'global'),
      plugins = PluginsModel(client, scope: 'global'),
      clients = ClientsModel(client, projects: projects),
      sessions = SessionAccessModel(client),
      memory = ForProject<MemoryModel>((project) {
        final model = MemoryModel(client, project: project);
        unawaited(model.load());
        return model;
      }, dispose: (model) => model.dispose()),
      suggestions = ForProject<SuggestionsModel>((project) {
        final model = SuggestionsModel(client: client, project: project);
        unawaited(model.load());
        return model;
      }, dispose: (model) => model.dispose()) {
    for (final model in <SectionModel<Object>>[
      skills,
      plugins,
      clients,
      sessions,
    ]) {
      unawaited(model.load());
    }
  }

  final SkillsModel skills;
  final PluginsModel plugins;
  final ClientsModel clients;

  /// The daemon's own agent sessions' Studio access: the projects it holds,
  /// each one's default, and each session's override.
  final SessionAccessModel sessions;

  /// Memory is kept per project, so it waits for the host to list one.
  final ForProject<MemoryModel> memory;

  /// The project suggestions to review, kept per project as memory is.
  final ForProject<SuggestionsModel> suggestions;

  /// Disposes the models this set built, and nothing that is not its own.
  void dispose() {
    memory.dispose();
    suggestions.dispose();
    for (final model in <SectionModel<Object>>[
      skills,
      plugins,
      clients,
      sessions,
    ]) {
      model.dispose();
    }
  }
}

/// Settings' ten sections' models (F7 decision 7), read once.
class _Settings {
  _Settings(
    BridgeClient client, {
    required this.host,
    required this.store,
    required this.factoryStore,
    required this.preferences,
    required HostRegistry registry,
    required UrlHosts urlHosts,
    required AppModeStore? mode,
    required Future<void> Function()? stopDaemon,
    required this.trayUnavailable,
    required PushAdapter? push,
    required ProviderUsageModel plans,
    required InferenceModel inference,
  }) : hosts = studioHostsModel(
         store: store,
         registry: registry,
         client: client,
         urlHosts: urlHosts,
       ),
       hostGrants = HostGrantsModel(client),
       environments = EnvironmentsModel(client),
       connections = ConnectionsModel(client, host: host, usage: plans),
       models = ModelsModel(client),
       secrets = SecretsModel(client),
       network = NetworkModel(client),
       usage = UsageModel(client),
       disk = DiskModel(client),
       order = OrderModel(
         client: client,
         host: host,
         projects: () => store.projectsKnown(host)
             ? [for (final project in store.projects(host: host)) project.root]
             : null,
         projectsError: () => store.failure(host),
         changes: store,
         onStored: (routing) => inference.adopt(host, routing),
       ),
       notifications = NotificationsModel(
         client,
         push: push,
         host: host,
         // Every host the app reaches: turning notifications off for one
         // host drops the distributor registration only when no other host
         // still holds this device's row (native apps 4, task 2).
         peers: () => [for (final known in registry.hosts) known.name],
       ),
       access = AccessModel(
         client,
         // A phone reaches its daemon through the web listener its proxy
         // publishes, exactly as a browser does, so the words that say the
         // proxy admits this device are the true ones there too (native apps
         // D1, D2).
         viaWebListener: kIsWeb || isPhone,
       ),
       agents = AgentsModel(client),
       accounts = AgentAccountsModel(
         client,
         usage: () => plans.usageFor(host)?.answer,
         usageChanges: plans,
       ),
       audit = AuditLogModel(
         client,
         titles: _SettingsTitles(
           host: host,
           store: store,
           factory: factoryStore,
         ),
       ),
       factory = FactorySettingsModel(client),
       reviewStats = FactoryReviewStatsModel(client),
       general = GeneralModel(
         preferences: preferences,
         // The mode row is a desktop's (native apps D3): a browser was served
         // by the daemon it reaches, so it never chose and has nothing to
         // choose. The stop is the tray's own Stop, so the mode row runs the
         // command the menu runs and nothing else.
         mode: mode,
         stopDaemon: stopDaemon,
         // Choosing *connect* is what drops the hosts a daemon found: the
         // choice is this machine running none, so the sockets it listed are
         // not ones the app can reach (native apps D3).
         dropDaemonHosts: registry.forgetDaemonHosts,
         trayUnavailable: trayUnavailable,
         keyboard: [for (final key in threadKeys) (key.key, key.description)],
         daemonReader: client.daemon,
       ) {
    // The registry an install reads, beside the section that browses it: a
    // finished install reveals the agent it made (plan 3 Task 9).
    agentRegistry = AgentRegistryModel(client, agents: agents);
    for (final model in <SectionModel<Object>>[
      hosts,
      environments,
      connections,
      models,
      secrets,
      network,
      notifications,
      access,
      agents,
      audit,
      general,
    ]) {
      unawaited(model.load());
    }
    // The lanes are one setting, not a list of rows, so they load beside the
    // sections rather than in their loop.
    unawaited(factory.load());
    // The Factory page's disk. The Inference page reads its own on each visit.
    unawaited(disk.load());
    // The review statistics are a read-only table beside the lanes.
    unawaited(reviewStats.load());
    // The factory work this host's owner grants other homes is its own read
    // too, beside the sections (multi-host factory design H9, decision 4).
    unawaited(hostGrants.load());
  }

  final FleetStore store;

  /// The factory store the *Who does the work* sheet counts live items in.
  final FactoryStore factoryStore;
  final GeneralPreferences preferences;
  final HostsModel hosts;

  /// The factory work this host's owner grants other homes, per origin and
  /// project (multi-host factory design H4, H9).
  final HostGrantsModel hostGrants;
  final EnvironmentsModel environments;
  final ConnectionsModel connections;
  final ModelsModel models;
  final SecretsModel secrets;
  final NetworkModel network;
  final UsageModel usage;
  final DiskModel disk;
  final OrderModel order;
  final NotificationsModel notifications;
  final AccessModel access;
  final AgentsModel agents;
  final AgentAccountsModel accounts;

  /// What changed on this host, newest first (who-did-what D5, plan 3).
  final AuditLogModel audit;

  /// The host these models answer for, so a record's ids are looked up where
  /// they live: this host's items, sessions and projects.
  final String host;

  /// The ACP registry this host installs from, built beside the section that
  /// browses it (plan 3 Task 9).
  late final AgentRegistryModel agentRegistry;

  final FactorySettingsModel factory;
  final FactoryReviewStatsModel reviewStats;
  final GeneralModel general;

  /// Why this desktop shows no menu-bar item, or null when it has one (native
  /// apps D3, task 3). It is read when General's rows are built, so the reason
  /// the tray learned at startup is what the section says.
  final String? Function()? trayUnavailable;

  /// Disposes the eleven models this set built, and nothing that is not its
  /// own: the store, the preferences and the host registry are the window's.
  void dispose() {
    for (final model in <SectionModel<Object>>[
      hosts,
      environments,
      connections,
      models,
      secrets,
      network,
      notifications,
      access,
      agents,
      audit,
      general,
    ]) {
      model.dispose();
    }
    agentRegistry.dispose();
    accounts.dispose();
    factory.dispose();
    reviewStats.dispose();
    hostGrants.dispose();
    usage.dispose();
    order.dispose();
    disk.dispose();
  }
}

/// What the Studio already holds about the things an audit record names, on
/// one host: an item's title, a session's, a project's.
///
/// It reads the stores the window already polls rather than fetching
/// anything: a record is written by the daemon and outlives the screen that
/// reads it, so the row names what is loaded and falls back to a short id for
/// everything else (who-did-what plan 3, task 1).
class _SettingsTitles implements AuditTitles {
  _SettingsTitles({
    required this.host,
    required this.store,
    required this.factory,
  });

  final String host;
  final FleetStore store;
  final FactoryStore factory;

  @override
  String? item(String id) {
    final held = factory.byId(host, id);
    final title = held?.title.trim() ?? '';
    return title.isEmpty ? null : title;
  }

  @override
  String? session(String id) {
    for (final hosted in store.sessions(host: host)) {
      if (hosted.row.sessionID != id) continue;
      final title = hosted.row.title?.trim() ?? '';
      if (title.isNotEmpty) return title;
    }
    return null;
  }

  @override
  String? project(String root) => null;
}

/// The composer's paperclip: the host's own file dialog, and the bytes of the
/// file it chose. Null when the person closed it without choosing.
///
/// The dialog offers every file rather than filtering by extension. Whether a
/// file is text is decided from its bytes — a text file may have no extension,
/// and a binary may be named `.txt` — and the composer is where that rule
/// lives, so a filter here would only be a second, disagreeing opinion.
Future<({String name, Uint8List bytes})?> pickTextFile() async {
  const group = XTypeGroup(label: 'Text files');
  final file = await openFile(acceptedTypeGroups: const [group]);
  if (file == null) return null;
  return (name: file.name, bytes: await file.readAsBytes());
}
