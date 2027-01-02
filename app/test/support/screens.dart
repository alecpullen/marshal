import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:marshal_app/src/ui/factory/hold_sheets.dart';
import 'package:marshal_app/src/ui/floor/worker_page.dart';
import 'package:marshal_app/src/model/item_overview_store.dart';
import 'package:marshal_app/src/model/factory_hold.dart';
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/client/contract.g.dart'
    show
        Budgets,
        Credential,
        DaemonInfo,
        DiffFile,
        DiffResult,
        DiscoveredModel,
        EnvDoc,
        EnvListItem,
        EnvLoaded,
        EnvMeta,
        EnvNetwork,
        EnvPackages,
        EnvPolicy,
        EnvResources,
        EnvSetup,
        EnvWorkspace,
        FactoryItem,
        FactoryProviderBudget,
        FactoryProviderPool,
        FactoryProviderPoolRoute,
        FileEntry,
        GateResult,
        ModelOverride,
        ModelSlots,
        ModelsConfig,
        NetHostRow,
        ProviderView,
        PullCheck,
        PullOrigin,
        PullRecord,
        PullState,
        Recipe,
        Repo,
        Schedule,
        SecretsStatus,
        StackSnapshot,
        StepDiff,
        NotifyWebhook,
        NotifyTestResult,
        NotifyTestState,
        NotifyTestTarget,
        StatusLink,
        DiskStatus,
        WireBand,
        WireBandEntity,
        WireCall,
        WireChildSummary,
        WireCompletion,
        WireMessage,
        WireNode,
        WireReceipt,
        WireStep,
        WireTask,
        WireTool,
        SubagentCancelResult,
        SubagentSteerResult;
import 'package:marshal_app/src/client/app_mode.dart';
import 'package:marshal_app/src/client/fleet_profiles.dart';
import 'package:marshal_app/src/client/host.dart' show HostKind, HostReach;
import 'package:marshal_app/src/client/preference_store.dart';
import 'package:marshal_app/src/client/url_hosts.dart' show UrlHost, UrlHosts;
import 'package:marshal_app/src/model/attention.dart';
import 'package:marshal_app/src/model/backlog_picker_model.dart';
import 'package:marshal_app/src/model/bots_model.dart';
import 'package:marshal_app/src/model/clients_model.dart';
import 'package:marshal_app/src/model/connections_model.dart';
import 'package:marshal_app/src/model/environment_model.dart';
import 'package:marshal_app/src/model/environments_model.dart';
import 'package:marshal_app/src/model/fleet_recovery.dart'
    show
        RecoveryAction,
        RecoveryCapacity,
        RecoveryRow,
        RecoverySend,
        RecoverySendState,
        RecoveryState,
        TurnState;
import 'package:marshal_app/src/model/factory_review_stats_model.dart';
import 'package:marshal_app/src/model/factory_settings_model.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/factory_store.dart'
    show RouteChangeRefusal, RouteChangeReport;
import 'package:marshal_app/src/model/fleet_store.dart'
    show HostTunnel, HostView;
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/row_signals.dart';
import 'package:marshal_app/src/model/floor_seen_model.dart';
import 'package:marshal_app/src/model/floor_timeline_model.dart';
import 'package:marshal_app/src/model/plan_progress.dart';
import 'package:marshal_app/src/model/general_model.dart';
import 'package:marshal_app/src/model/host_grants_model.dart';
import 'package:marshal_app/src/model/hosts_model.dart';
import 'package:marshal_app/src/model/library_model.dart';
import 'package:marshal_app/src/model/preferences_model.dart' as preferences;
import 'package:marshal_app/src/model/suggestions_model.dart' as suggestions;
import 'package:marshal_app/src/model/marshal_blocker.dart';
import 'package:marshal_app/src/model/marshal_proposal.dart';
import 'package:marshal_app/src/model/marshal_work.dart';
import 'package:marshal_app/src/model/models_model.dart';
import 'package:marshal_app/src/model/network_model.dart';
import 'package:marshal_app/src/model/secrets_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as model;
import 'package:marshal_app/src/model/changes_model.dart';
import 'package:marshal_app/src/model/files_model.dart';
import 'package:marshal_app/src/model/inspect_model.dart';
import 'package:marshal_app/src/model/inspector_state.dart';
import 'package:marshal_app/src/model/item_pictures_model.dart';
import 'package:marshal_app/src/model/preview_model.dart';
import 'package:marshal_app/src/model/pulls_model.dart';
import 'package:marshal_app/src/model/project_friction_model.dart';
import 'package:marshal_app/src/model/project_recall_model.dart';
import 'package:marshal_app/src/model/recall_model.dart';
import 'package:marshal_app/src/model/terminal_session.dart';
import 'package:marshal_app/src/model/nav_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/now_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/plan_snapshot.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/model/run_model.dart';
import 'package:marshal_app/src/model/recipes_model.dart';
import 'package:marshal_app/src/model/schedules_model.dart';
import 'package:marshal_app/src/model/session_access_model.dart';
import 'package:marshal_app/src/model/factory_job.dart';
import 'package:marshal_app/src/model/parked_transcript_store.dart';
import 'package:marshal_app/src/model/stack_merge.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/ui/factory/stack_merge_sheet.dart';
import 'package:marshal_app/src/ui/factory/stack_progress_card.dart';
import 'package:marshal_app/src/model/thread_ref.dart' as model;
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/model/transcript_reading.dart'
    show stepKey, workKey;
import 'package:marshal_app/src/model/audit_log_model.dart';
import 'package:marshal_app/src/model/provider_usage_model.dart';
import 'package:marshal_app/src/model/notifications_model.dart';
import 'package:marshal_app/src/model/access_model.dart';
import 'package:marshal_app/src/model/agents_model.dart';
import 'package:marshal_app/src/model/agent_options_model.dart';
import 'package:marshal_app/src/model/agent_registry_model.dart';
import 'package:marshal_app/src/model/watches_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart' as wmodel;
import 'package:marshal_app/src/model/work_item_outline.dart';
import 'package:marshal_app/src/ui/automations/automations_place.dart';
import 'package:marshal_app/src/ui/automations/bots_tab.dart';
import 'package:marshal_app/src/ui/automations/recipes_tab.dart';
import 'package:marshal_app/src/ui/automations/schedules_tab.dart';
import 'package:marshal_app/src/ui/automations/watches_tab.dart';
import 'package:marshal_app/src/ui/debug/connection_check.dart';
import 'package:marshal_app/src/ui/first_run/first_run_screen.dart';
import 'package:marshal_app/src/ui/fleet/recovery_panel.dart';
import 'package:marshal_app/src/ui/floor/floor_item_view.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/floor/parked_transcript_body.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';
import 'package:marshal_app/src/ui/floor/work_desk.dart';
import 'package:marshal_app/src/ui/gallery/gallery.dart';
import 'package:marshal_app/src/ui/library/learn_tab.dart';
import 'package:marshal_app/src/ui/library/library_place.dart';
import 'package:marshal_app/src/ui/library/mcp_tab.dart';
import 'package:marshal_app/src/ui/library/memory_tab.dart';
import 'package:marshal_app/src/ui/library/plugins_tab.dart';
import 'package:marshal_app/src/ui/library/sessions_tab.dart';
import 'package:marshal_app/src/ui/library/skills_tab.dart';
import 'package:marshal_app/src/ui/library/preferences_section.dart';
import 'package:marshal_app/src/ui/library/suggestions_section.dart';
import 'package:marshal_app/src/ui/settings/connections_section.dart';
import 'package:marshal_app/src/model/subscription_sign_in_model.dart';
import 'package:marshal_app/src/ui/settings/subscription_sheet.dart';
import 'package:marshal_app/src/ui/settings/environment_designer.dart';
import 'package:marshal_app/src/ui/settings/environments_section.dart';
import 'package:marshal_app/src/ui/settings/order_add_sheet.dart';
import 'package:marshal_app/src/ui/settings/order_tier_sheet.dart';
import 'package:marshal_app/src/ui/settings/model_group_sheet.dart';
import 'package:marshal_app/src/ui/settings/default_role_sheet.dart';
import 'package:marshal_app/src/ui/settings/factory_section.dart';
import 'package:marshal_app/src/ui/settings/general_section.dart';
import 'package:marshal_app/src/ui/settings/host_grants_block.dart';

import 'inference.dart';
import 'fake_services.dart';

import 'package:marshal_app/src/ui/settings/hosts_section.dart';
import 'package:marshal_app/src/ui/settings/models_section.dart';
import 'package:marshal_app/src/ui/settings/network_section.dart';
import 'package:marshal_app/src/ui/settings/secrets_section.dart';
import 'package:marshal_app/src/model/disk_model.dart';
import 'package:marshal_app/src/model/inference_model.dart';
import 'package:marshal_app/src/model/order_model.dart';
import 'package:marshal_app/src/ui/inference/inference_button.dart';
import 'package:marshal_app/src/ui/settings/inference_section.dart';
import 'package:marshal_app/src/model/agent_accounts_model.dart';
import 'package:marshal_app/src/ui/settings/agent_accounts_page.dart';
import 'package:marshal_app/src/ui/settings/notifications_section.dart';
import 'package:marshal_app/src/ui/settings/access_section.dart';
import 'package:marshal_app/src/ui/settings/audit_section.dart';
import 'package:marshal_app/src/ui/settings/agents_section.dart';
import 'package:marshal_app/src/ui/settings/agent_registry_sheet.dart';
import 'package:marshal_app/src/ui/settings/settings_place.dart';
import 'package:marshal_app/src/ui/now/now_place.dart';
import 'package:marshal_app/src/ui/marshal/blocker_detail.dart';
import 'package:marshal_app/src/ui/marshal/proposal_review.dart';
import 'package:marshal_app/src/ui/marshal/worker_detail.dart';
import 'package:marshal_app/src/ui/inspector/changes_tab.dart';
import 'package:marshal_app/src/ui/inspector/files_tab.dart';
import 'package:marshal_app/src/ui/inspector/inspect_tab.dart';
import 'package:marshal_app/src/ui/inspector/preview_tab.dart';
import 'package:marshal_app/src/ui/inspector/terminal_tab.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shared/work_item_outline_view.dart';
import 'package:marshal_app/src/model/marshal_access_model.dart';
import 'package:marshal_app/src/model/merge_phase.dart';
import 'package:marshal_app/src/ui/project/backlog_tab.dart';
import 'package:marshal_app/src/ui/project/picture_review_sheet.dart';
import 'package:marshal_app/src/ui/project/project_page.dart';
import 'package:marshal_app/src/ui/project/health_tab.dart';
import 'package:marshal_app/src/model/hooks_model.dart';
import 'package:marshal_app/src/ui/thread/hooks_pane.dart';
import 'package:marshal_app/src/ui/thread/hook_turn.dart';
import 'package:marshal_app/src/ui/project/project_friction_view.dart';
import 'package:marshal_app/src/ui/project/project_recall_view.dart';
import 'package:marshal_app/src/model/remove_project_model.dart';
import 'package:marshal_app/src/ui/project/remove_project_sheet.dart';
import 'package:marshal_app/src/model/new_project_model.dart';
import 'package:marshal_app/src/ui/shell/new_project_sheet.dart';
import 'package:marshal_app/src/ui/pulls/pulls_place.dart';
import 'package:marshal_app/src/ui/recall/recall_panel.dart';
import 'package:marshal_app/src/ui/shell/first_run.dart';
import 'package:marshal_app/src/ui/places/talk_place.dart';
import 'package:marshal_app/src/ui/scope/studio_scope.dart';
import 'package:marshal_app/src/ui/shell/placeholder.dart';
import 'package:marshal_app/src/ui/shell/conversations.dart';
import 'package:marshal_app/src/ui/shell/sidebar.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';
import 'package:marshal_app/src/ui/thread/child_panel.dart';
import 'package:marshal_app/src/ui/thread/command_result.dart';
import 'package:marshal_app/src/ui/factory/approve_together_sheet.dart';
import 'package:marshal_app/src/ui/factory/checks_tab.dart';
import 'package:marshal_app/src/ui/factory/convergence_card.dart'
    show acceptLabel;
import 'package:marshal_app/src/ui/factory/edges_sheet.dart';
import 'package:marshal_app/src/ui/factory/handoff_sheet.dart';
import 'package:marshal_app/src/ui/factory/item_asks.dart' show ItemAsks;
import 'package:marshal_app/src/ui/factory/merge_run_sheet.dart';
import 'package:marshal_app/src/ui/factory/recovery_form.dart'
    show RecoveryChoice;
import 'package:marshal_app/src/ui/factory/route_change_sheet.dart';
import 'package:marshal_app/src/ui/factory/run_screen.dart';
import 'package:marshal_app/src/ui/factory/item_model_sheet.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/inbox/answerable_ask.dart';
import 'package:marshal_app/src/ui/thread/plan_handoff_sheet.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/client/bridge_client.dart'
    show BridgeClient, ProjectSettingsVersion;
import 'package:marshal_app/src/client/transport.dart'
    show BridgeFailure, Request, Response, Transport;
import 'package:marshal_app/src/model/backlog_model.dart';
import 'package:marshal_app/src/model/child_thread_model.dart';
import 'package:marshal_app/src/model/drafts_model.dart';
import 'package:marshal_app/src/model/handoff_choices.dart';
import 'package:marshal_app/src/model/handoff_model.dart';
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/model/plan_handoff_model.dart';
import 'package:marshal_app/src/model/project_model.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/ui/new_work/project_composer.dart';

import '../model/support.dart'
    show
        agent,
        factoryApproval,
        factoryCheck,
        factoryCI,
        factoryEffect,
        factoryEvent,
        factoryItem,
        factoryOcrRun,
        factoryPR,
        factoryRound,
        factoryWorker;
import '../ui/floor/rack_fixture.dart'
    show busyRackFloor, manyParkedRackFloor, partnerWaitFloor;
import 'floor_list.dart'
    show factoryStatusOf, floorGroupsOf, floorItemBuilder, floorItemFor;
import 'marshal_screens.dart';
import 'overview_fixtures.dart';
import 'review_screens.dart';
import 'pulls.dart' show pullView;
import 'queue_fixture.dart';
import 'reading_fixtures.dart';
import 'account_fixtures.dart';
import 'backlog_fixtures.dart';
import 'talk_items.dart';
import 'talk_screens.dart';

/// One screen the enforcement tests pump: its ready state with fixture data,
/// and one case for each §7 state it handles.
class ScreenCase {
  const ScreenCase({
    required this.name,
    required this.ready,
    required this.states,
  });

  final String name;

  /// The screen with fixture data and nothing wrong.
  final Widget Function() ready;

  /// The screen in each data state. design-system.md §7 requires loading,
  /// empty, stale, error and unavailable (`states_test.dart`).
  final Map<StateKind, Widget Function()> states;

  /// Every way the screen can be pumped, by name.
  Map<String, Widget Function()> get cases => {
    'ready': ready,
    for (final MapEntry(key: kind, value: build) in states.entries)
      kind.name: build,
  };
}

/// The hosts the connection check shows in the tests: one live host with
/// agents, and one unreachable host whose count could not be read.
final _checkHosts = [
  HostRow(
    name: 'local',
    kind: 'local',
    reach: HostReachView.live,
    lastContact: DateTime.utc(2026, 11, 17, 4, 8),
    agentCount: 3,
  ),
  HostRow(
    name: 'studio',
    kind: 'server',
    reach: HostReachView.unreachable,
    lastContact: DateTime.utc(2026, 11, 17, 3, 55),
    agentCount: null,
  ),
];

/// The setup checks the connection check's fixture shows: one of each status a
/// check can report, including the two a browser has to prove and one whose
/// remedy is the operator's next step. They are sanitized as the daemon's own
/// report is — a fact, never a credential.
final _checkSetup = [
  const CheckRow(
    label: 'Service identity and boot policy',
    status: 'unverified',
    detail:
        'installed (/home/u/.config/systemd/user/marshal-daemon.service) as this '
        "account's user service, with linger on: the boot policy is in place",
    remedy:
        'reboot this machine and run `marshal daemon check` before signing in: '
        'that is what proves the boot claim',
  ),
  const CheckRow(
    label: 'Web listener and socket ownership',
    status: 'ok',
    detail:
        'listening on /home/u/.local/share/marshal/daemon/web.sock, owned by the '
        "daemon's account, mode 0600",
  ),
  const CheckRow(
    label: 'Public Studio origin',
    status: 'ok',
    detail:
        'the listener answers https://marshal.example.com, the address the proxy '
        'publishes',
  ),
  const CheckRow(
    label: 'Proxy login',
    status: 'unverified',
    detail:
        "https://marshal.example.com is served behind your proxy's login: only a "
        'request through the proxy, from another device, proves it',
    remedy:
        'open the published address in a private window on another device: the '
        'proxy must ask you to sign in, and the Studio must appear after it',
    browser: true,
  ),
  const CheckRow(
    label: 'API stream heartbeat',
    status: 'ok',
    detail:
        'the listener answers GET /api/events as an event stream, with a '
        'heartbeat every 25s',
    browser: true,
  ),
  const CheckRow(
    label: 'Independent preview origin',
    status: 'ok',
    detail:
        'previews answer on https://p{token}.preview.example.com (an origin of '
        'its own per preview)',
  ),
  const CheckRow(
    label: 'Remote SSH readiness',
    status: 'fail',
    detail:
        '1 of 1 hosts are down: box (you@box): status document schema 1 is not '
        'the one this marshal reads',
    remedy:
        "Run `marshal daemon status --json` on box as the home daemon's service "
        'account and fix what it reports.',
  ),
  const CheckRow(
    label: 'Provider readiness',
    status: 'warn',
    detail:
        'no provider is configured: the daemon can be reached but cannot run an '
        'agent',
    remedy:
        'configure a local endpoint or an API key in Settings › Models, or sign '
        'in to a subscription from a terminal on this host',
  ),
];

/// The moment the shell's fixtures are measured against.
final shellNow = DateTime.utc(2026, 11, 17, 4, 12);

/// The hosts the shell's fixture lists: one answering, one away for four
/// minutes.
final shellHosts = [
  HostView(
    name: 'local',
    kind: HostKind.local,
    reach: HostReach.live,
    lastContact: shellNow,
  ),
  HostView(
    name: 'studio',
    kind: HostKind.server,
    reach: HostReach.unreachable,
    lastContact: shellNow.subtract(const Duration(minutes: 4)),
  ),
];

model.ThreadRef _shellThread(
  String id,
  String title,
  model.ThreadStatus status, {
  Duration age = const Duration(minutes: 8),
}) => model.ThreadRef(
  host: 'local',
  id: id,
  project: '/home/u/marshal',
  title: title,
  kind: model.ThreadKind.agent,
  status: status,
  headline: 'Reading internal/acp',
  lastActive: shellNow.subtract(const Duration(minutes: 8)),
);

/// The sidebar the shell's fixture draws, at [place].
NavModel shellNavFor(Place place, {int needsYou = 3}) => NavModel(
  fixed: [
    NavPlace(
      kind: PlaceKind.now,
      label: 'Now',
      count: needsYou,
      active: place.kind == PlaceKind.now,
    ),
    NavPlace(
      kind: PlaceKind.floor,
      label: 'Work',
      count: 4,
      active: place.kind == PlaceKind.floor,
    ),
    NavPlace(
      kind: PlaceKind.marshal,
      label: 'Marshal',
      active: place.kind == PlaceKind.marshal,
    ),
    NavPlace(
      kind: PlaceKind.chats,
      label: 'Agents',
      active: place.kind == PlaceKind.chats || place.kind == PlaceKind.thread,
    ),
    NavPlace(
      kind: PlaceKind.pulls,
      note: '1 ready',
      label: 'Pull requests',
      // F5: the place exists, so its row opens it and carries the ready count.
      count: 1,
      active: place.kind == PlaceKind.pulls,
    ),
    for (final kind in const [
      PlaceKind.library,
      PlaceKind.automations,
      PlaceKind.settings,
    ])
      NavPlace(
        kind: kind,
        label: switch (kind) {
          PlaceKind.automations => 'Automations',
          PlaceKind.library => 'Library',
          _ => 'Settings',
        },
        active: place.kind == kind,
      ),
  ],
  projects: [
    NavProject(
      id: '/home/u/marshal',
      name: 'marshal',
      current: [
        _shellThread(
          'a-1',
          'Reliable session recovery',
          model.ThreadStatus.running,
        ),
        _shellThread('a-2', 'Web studio contract', model.ThreadStatus.needsYou),
        _shellThread('a-3', 'Bump the gate', model.ThreadStatus.ready),
      ],
      earlierThreads: [
        _shellThread(
          'a-4',
          'Retire the old bridge',
          model.ThreadStatus.idle,
          age: const Duration(days: 3),
        ),
        _shellThread(
          'a-5',
          'Sort out the token sweep',
          model.ThreadStatus.idle,
          age: const Duration(days: 4),
        ),
      ],
      active: place.kind == PlaceKind.project && place.id == '/home/u/marshal',
      openItems: 4,
      running: true,
    ),
    const NavProject(
      id: '/home/u/widgets',
      name: 'acme/widgets',
      current: [],
      openItems: 1,
    ),
  ],
);

/// Settings at its General section, which the navigation fixtures open on.
const _settingsAt = Place(PlaceKind.settings, section: 'general');

/// The shell with its fixture data, in [state] when one is given.
Widget _shell({
  StateKind? state,
  Place place = const Place.floor(),
  // Null is the shell as it boots: a wide window opens the labelled sidebar.
  bool? expanded,
}) {
  final nav = shellNavFor(place);
  return Shell(
    nav: nav,
    hosts: shellHosts,
    place: place,
    state: state,
    now: shellNow,
    initiallyExpanded: expanded,
    onRetry: () {},
    onSelect: (_) {},
    onLeaveSettings: () {},
    onAddProject: () {},
    onNew: () {},
    content: (_) => place.kind == PlaceKind.floor
        ? _floorScreen(state: state)
        : plannedPlace(place, nav),
  );
}

/// The shell on Marshal's own pages (marshal-opens-on-watch W3–W6): Factory
/// watch, the list of threads on its own page, and an open thread, with the
/// phone bar's New thread, Threads count and gauge dot.
Widget _shellMarshal({StateKind? state, Place place = const Place.marshal()}) {
  final desk = talkFixtureDesk();
  final inference = inferenceFixture(shellNow);
  final nav = shellNavFor(place);
  return StudioScope(
    services: fakeServices(
      store: desk.store,
      talks: desk,
      inference: inference,
    ),
    child: Shell(
      nav: nav,
      hosts: shellHosts,
      place: place,
      state: state,
      now: shellNow,
      inference: inference,
      onRetry: () {},
      onSelect: (_) {},
      onLeaveSettings: () {},
      onAddProject: () {},
      onNew: () {},
      onNewThread: () {},
      content: (navigation) => TalkPlaceHost(
        place: place,
        desk: desk,
        navigation: navigation,
        watch: (at) => marshalPage(
          home: marshalHome(),
          watch: marshalWatch(),
          framed: false,
        ),
      ),
    ),
  );
}

/// The whole shell around Now, as the Studio boots it: the labelled sidebar,
/// the Now list and the detail pane, with the sidebar left at its default.
Widget _shellNow({StateKind? state, String? host, String? id}) {
  final place = Place.now(host: host, id: id);
  final nav = shellNavFor(place);
  return Shell(
    nav: nav,
    hosts: shellHosts,
    place: place,
    state: state,
    now: shellNow,
    onRetry: () {},
    onSelect: (_) {},
    onLeaveSettings: () {},
    onAddProject: () {},
    onNew: () {},
    hostLanes: const {'local': '1/3'},
    content: (_) => _now(state: state, host: host, id: id),
  );
}

/// One ask in the Overview's fixture.
model.Ask _overviewAsk(
  String id,
  String title,
  model.AskKind kind,
  Duration age, {
  AskSource source = AskSource.fleet,
  AskScope scope = AskScope.everyone,
}) => model.Ask(
  host: 'local',
  id: id,
  kind: kind,
  thread: _shellThread(
    'a-1',
    'Reliable session recovery',
    model.ThreadStatus.needsYou,
  ),
  title: title,
  body: kind == model.AskKind.approval ? 'The branch is ready' : '',
  actions: const [
    model.AskAction('Approve once', primary: true),
    model.AskAction('Deny'),
  ],
  since: shellNow.subtract(age),
  source: source,
  scope: scope,
);

/// One bridge status as the Now fixture writes it.
contract.FactoryItemStatus _nowStatus(
  String id, {
  String? waitingOn,
  String? cause,
  DateTime? since,
  List<String>? actions,
}) => contract.FactoryItemStatus(
  itemID: id,
  actions: actions,
  cause: cause,
  waitingOn: waitingOn,
  waitingSince: (since ?? shellNow).toIso8601String(),
  retryNeedsRounds: false,
  unpushed: 0,
  unpushedKnown: false,
  observedAt: shellNow.toIso8601String(),
);

/// A ready item at one step of its merge: `merging`, `waiting` its turn,
/// `merged` and settling, or `failed`.
contract.FactoryItem _mergeItem(String kind) {
  final (title, number, batch, step) = switch (kind) {
    'merging' => ('Search history reads plainly', 790, 'active', 'dispatched'),
    'waiting' => (
      'Threads on the phone, one row',
      789,
      'active',
      'unattempted',
    ),
    'merged' => ('Name the review round', 794, 'complete', 'confirmed'),
    _ => ('Reviewer on an external agent', 784, 'stopped', 'failed'),
  };
  final landed = kind == 'merged';
  return factoryItem(
    id: 'wo-merge-$kind',
    title: title,
    state: 'ready',
    prs: [factoryPR(number: number, state: landed ? 'merged' : 'open')],
    history: [
      factoryEvent(
        1,
        'effect_completed',
        'set_ready',
        at: shellNow.subtract(const Duration(hours: 2)).toIso8601String(),
      ),
    ],
    completion: contract.FactoryCompletion.fromJson({
      'status': landed ? 'complete' : 'open',
      'records': [
        if (landed)
          {
            'id': 'completion-1',
            'at': shellNow.toIso8601String(),
            'actor': 'you',
            'goal': title,
            'criteria': '',
            'links': <Object>[],
          },
      ],
      'batch': {
        'id': 'batch-$kind',
        'requestId': 'req-$kind',
        'state': batch,
        'completeAfter': true,
        'runChoice': '',
        'steps': [
          {
            'repoId': 'repo-1',
            'number': number,
            'nodeId': 'node-412',
            'headSha': 'head-412',
            'baseRef': 'main',
            'strategy': 'squash',
            'state': step,
            if (step == 'failed') 'result': 'a required check is failing',
          },
        ],
      },
    }),
  );
}

/// The page of a [_mergeItem].
Widget _mergeItemScreen(String kind, {StateKind? state}) => WorkItemScreen(
  item: wmodel.WorkItemView.of(
    'local',
    _mergeItem(kind),
    merge: switch (kind) {
      'waiting' => MergePhase.waiting,
      'merged' => MergePhase.merged,
      _ => null,
    },
  ),
  state: state,
  now: shellNow,
  onComplete: () async {},
  onMergeAndComplete: (_) async {},
  onReopen: () async {},
  onSetPriority: (_) {},
);

/// The items, asks and statuses the Now and Work fixtures share, so the two
/// screens draw the same items: a question, an approval, a stopped item with
/// its retry actions, a running item, one ready to merge and one done today.
({
  List<model.Ask> asks,
  FloorModel floor,
  Map<(String, String), contract.FactoryItemStatus> statuses,
})
_nowFixture({
  bool withQueued = false,
  bool withPaused = false,
  bool withMerges = false,
}) {
  // The stopped item carries the bridge's own decision, so its ask is the one
  // the item's page draws: Retry and Change rounds or profile.
  final stopped = factoryItem(
    id: 'wo-rebase',
    title: 'Restack after the rebase',
    state: 'needs_input',
    updatedAt: shellNow.subtract(const Duration(hours: 5)),
    decision: contract.FactoryDecision(
      id: 'dec-rebase',
      kind: 'restack_conflict',
      question: '',
      reason: 'main moved 3 commits since the plan was approved',
      effectID: 'effect-1',
      createdAt: shellNow.subtract(const Duration(hours: 5)).toIso8601String(),
    ),
    history: [
      for (final (index, (kind, message, minutes)) in const [
        ('created', 'created the draft', 400),
        ('implement_started', 'started the work', 340),
        ('review_completed', 'finished round 1', 310),
        (
          'restack_conflict',
          'hit a restack conflict: main moved 3 commits',
          300,
        ),
      ].indexed)
        contract.FactoryEvent(
          sequence: index + 1,
          at: shellNow.subtract(Duration(minutes: minutes)).toIso8601String(),
          kind: kind,
          message: message,
          effectID: '',
        ),
    ],
  );
  final stoppedStatus = _nowStatus(
    'wo-rebase',
    waitingOn: 'person',
    cause: 'restack_conflict',
    since: shellNow.subtract(const Duration(hours: 5)),
  );
  final asks = [
    ...wmodel.asksOf('local', stopped, status: stoppedStatus, now: shellNow),
    _overviewAsk(
      'tc-1',
      'git push',
      model.AskKind.approval,
      const Duration(minutes: 12),
    ),
    model.Ask(
      host: 'local',
      id: 'q-question',
      kind: model.AskKind.question,
      thread: model.ThreadRef(
        host: 'local',
        id: 'wo-checks',
        project: '/home/u/marshal',
        title: 'Checks station on the assembly line',
        kind: model.ThreadKind.workItem,
        status: model.ThreadStatus.running,
        headline: '2 of 3 checks passed',
        lastActive: shellNow.subtract(const Duration(minutes: 4)),
      ),
      title: 'Restack the capture branch',
      body:
          'Should the capture branch keep the old shim? The plan names both: '
          'keeping it means two code paths until 0.9; dropping it breaks the '
          'TUI attach on older daemons.',
      actions: const [
        model.AskAction('Drop it (recommended)', primary: true),
        model.AskAction('Keep the shim'),
        model.AskAction('Reply', kind: model.AskActionKind.reply),
      ],
      questions: const [
        model.AskQuestion(
          text: 'Should the capture branch keep the old shim?',
          options: [
            model.AskOption('Keep the shim'),
            model.AskOption('Drop it'),
          ],
        ),
      ],
      since: shellNow.subtract(const Duration(hours: 6)),
      source: AskSource.factory,
      project: '/home/u/marshal',
      scope: AskScope.everyone,
    ),
  ];
  final items = [
    (host: 'local', item: stopped),
    (
      host: 'local',
      item: factoryItem(
        id: 'wo-checks',
        title: 'Checks station on the assembly line',
        state: 'implementing',
        updatedAt: shellNow.subtract(const Duration(minutes: 12)),
      ),
    ),
    (
      host: 'local',
      item: factoryItem(
        id: 'wo-ready',
        title: 'Worker rack TUI attach handoff',
        state: 'ready',
        updatedAt: shellNow.subtract(const Duration(hours: 1)),
      ),
    ),
    // A paused item (state `stopped`): the bridge admits resume and close alone.
    if (withPaused)
      (
        host: 'local',
        item: factoryItem(
          id: 'wo-paused',
          title: 'Paused for the release freeze',
          state: 'stopped',
          updatedAt: shellNow.subtract(const Duration(hours: 4)),
          history: [
            contract.FactoryEvent(
              sequence: 1,
              at: shellNow.subtract(const Duration(hours: 4)).toIso8601String(),
              kind: 'stopped',
              message: 'release freeze until Thursday',
              effectID: '',
              provenance: const contract.FactoryProvenance(
                clientID: 'studio',
                projectID: 'p',
                action: 'stop',
                requestID: 'r',
                actor: contract.Actor(kind: 'person', name: 'alec'),
              ),
            ),
          ],
        ),
      ),
    if (withQueued)
      (
        host: 'local',
        item: factoryItem(
          id: 'wo-queued',
          title: 'Inbox filters keep their order',
          state: 'queued',
          needs: const ['wo-checks'],
          updatedAt: shellNow.subtract(const Duration(hours: 3)),
        ),
      ),
    if (withMerges)
      for (final kind in const ['merging', 'waiting', 'merged', 'failed'])
        (host: 'local', item: _mergeItem(kind)),
    (
      host: 'local',
      item: factoryItem(
        id: 'wo-done',
        title: 'Keep the list scroll position',
        state: 'ready',
        prs: [factoryPR(number: 104, state: 'merged')],
        updatedAt: shellNow.subtract(const Duration(hours: 2)),
      ),
    ),
  ];
  final statuses = {
    ('local', 'wo-rebase'): stoppedStatus,
    ('local', 'wo-checks'): _nowStatus(
      'wo-checks',
      waitingOn: 'worker',
      since: shellNow.subtract(const Duration(minutes: 12)),
    ),
    ('local', 'wo-ready'): _nowStatus(
      'wo-ready',
      waitingOn: 'person',
      since: shellNow.subtract(const Duration(hours: 1)),
    ),
    if (withMerges)
      for (final kind in const ['merging', 'waiting', 'merged', 'failed'])
        ('local', 'wo-merge-$kind'): _nowStatus(
          'wo-merge-$kind',
          waitingOn: kind == 'failed' ? 'person' : 'worker',
          since: shellNow.subtract(const Duration(minutes: 1)),
        ),
    if (withPaused)
      ('local', 'wo-paused'): _nowStatus(
        'wo-paused',
        since: shellNow.subtract(const Duration(hours: 4)),
        actions: const ['resume', 'close'],
      ),
    if (withQueued)
      ('local', 'wo-queued'): _nowStatus('wo-queued', waitingOn: 'need'),
  };
  final floor = buildFloorModel(
    items: items,
    independentAgents: const [],
    hosts: const [],
    needsYouCount: asks.length,
    readyPullCount: 1,
    statuses: statuses,
    // What the store knows beyond the items: one merge behind another, and
    // one just confirmed.
    merges: {
      if (withMerges) ('local', 'wo-merge-waiting'): MergePhase.waiting,
      if (withMerges) ('local', 'wo-merge-merged'): MergePhase.merged,
    },
    now: shellNow,
  );
  return (asks: asks, floor: floor, statuses: statuses);
}

/// The Now screen (Studio redesign D8, D9, D10): the fixture's entries, with
/// today's spend in the header. [host] and [id] select one entry's detail, and
/// [state] asks for a data state.
Widget _now({
  StateKind? state,
  String? host,
  String? id,
  bool triage = false,
  bool allClear = false,
  String mode = 'list',
}) {
  final (:asks, :floor, :statuses) = _nowFixture();
  return NowPlace(
    asks: allClear ? const [] : asks,
    orders: allClear
        ? [
            for (final order in floor.allOrders)
              if (order.item.id == 'wo-checks' ||
                  order.item.id == 'wo-ready' ||
                  order.item.id == 'wo-done')
                order,
          ]
        : floor.allOrders,
    statuses: statuses,
    now: shellNow,
    host: host,
    id: id,
    triage: triage,
    onTriage: () {},
    mode: mode,
    onMode: (_) {},
    spendToday: '\$4.20 today',
    state: state,
    onSelect: (_) {},
    onAnswer: (_, _, {reply, answers}) async {},
    itemAsksFor: (view, {required command, error}) => ItemAsks(
      item: view,
      now: shellNow,
      conflict: error,
      onRetryWork: (_) async {},
      onReconcile: ({bool stopped = false}) async {},
    ),
    onNewWork: () {},
    onRetry: () {},
    onOpenFullPage: (_) {},
    onOpenActivity: (_) {},
    onClose: () {},
    modelFor: (_) => 'claude-sonnet-5-5',
    spendFor: (entry) => entry.id == 'wo-rebase' ? '\$0.84' : '\$0.62',
  );
}

/// The command palette (R7) over Now with a stopped item selected: the
/// selected item's actions first, then the items on Now and the places.
Widget _paletteScreen({StateKind? state}) {
  void noop() {}
  return Stack(
    fit: StackFit.expand,
    children: [
      _shellNow(state: state, host: 'local', id: 'wo-rebase'),
      Positioned.fill(
        child: CommandPalette(
          entries: [
            PaletteEntry(
              'Retry',
              subtitle: 'Restack after the rebase',
              group: 'Actions',
              onRun: noop,
            ),
            PaletteEntry(
              'Change rounds or profile',
              subtitle: 'Restack after the rebase',
              group: 'Actions',
              onRun: noop,
            ),
            PaletteEntry(
              'Close',
              subtitle: 'Restack after the rebase',
              group: 'Actions',
              onRun: noop,
            ),
            PaletteEntry(
              'Restack after the rebase',
              subtitle:
                  'Stopped · main moved 3 commits since the plan was approved',
              group: 'Items',
              onRun: noop,
            ),
            PaletteEntry(
              'Now',
              subtitle: '/now',
              group: 'Places',
              shortcut: '⌘1',
              onRun: noop,
            ),
            PaletteEntry(
              'Work',
              subtitle: '/work',
              group: 'Places',
              shortcut: '⌘2',
              onRun: noop,
            ),
            PaletteEntry(
              'Pull requests',
              subtitle: '/pulls',
              group: 'Places',
              shortcut: '⌘3',
              onRun: noop,
            ),
            PaletteEntry(
              'Settings › Models and routing',
              subtitle: '/settings/models',
              group: 'Places',
              onRun: noop,
            ),
            PaletteEntry(
              'New agent',
              subtitle: 'Start an agent and talk to it',
              group: 'Commands',
              shortcut: '⌘N',
              onRun: noop,
            ),
            PaletteEntry(
              'New work item',
              subtitle: 'Hand a plan to the factory',
              group: 'Commands',
              onRun: noop,
            ),
            PaletteEntry(
              'Search agents for …',
              subtitle: 'Find a thread, project, work item or worker',
              group: 'Commands',
              onRun: noop,
            ),
          ],
          onClose: noop,
        ),
      ),
    ],
  );
}

/// Work with its outline open: one row of the list and the outline it rests
/// on, as the picture of the feature shows it.
Widget _workOutlineOpen({StateKind? state}) {
  if (state != null) {
    return PageBody(
      title: 'Work',
      children: [
        switch (state) {
          StateKind.loading => const StateMessage.loading(lines: 4),
          StateKind.empty => const StateMessage.empty(
            message: 'Nothing needs you',
          ),
          StateKind.error => StateMessage.error(
            message: 'The work list could not be read.',
            retry: StateAction('Try again', onTap: () {}),
          ),
          StateKind.unavailable => const StateMessage.unavailable(
            host: 'studio-box',
          ),
          StateKind.unauthorized => const StateMessage.unauthorized(
            host: 'studio-box',
          ),
          StateKind.stale => const StateMessage.stale(
            age: '4m',
            detail: 'The fleet has not answered; this is what it last said.',
          ),
          StateKind.planned => const StateMessage.planned(
            name: 'Outline',
            note: 'Outlines are not drawn yet.',
          ),
        },
      ],
    );
  }
  const outline = WorkItemOutline(
    title: 'Checks station on the assembly line',
    now: 'Implementing · 12m',
    goal:
        'The assembly line shows its checks as a station of their own, with '
        'each check’s name and state.',
    facts: [
      OutlineFact(
        'Builder',
        'deepseek-v4.1-flash',
        note: 'Openscale · low effort',
      ),
      OutlineFact(
        'Reviewer',
        'deepseek-v4.1-flash',
        note: 'Opencode Go · default effort',
      ),
      OutlineFact(
        'Plan',
        '4 of 6 steps done',
        note: 'Now: each page uses its shape',
      ),
      OutlineFact('Rounds', '4 of 10', note: 'Round 3 was sent back: 1 fault'),
      OutlineFact(
        'Pull request',
        '#857 draft · 6 of 6 checks passed',
        passed: true,
      ),
      OutlineFact('Holds up', '1 queued item'),
    ],
  );
  return PageBody(
    title: 'Work',
    children: [
      const SizedBox(height: Space.s8),
      LayoutBuilder(
        builder: (context, constraints) {
          final width = constraints.maxWidth < Layout.peek
              ? constraints.maxWidth
              : Layout.peek;
          return Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            crossAxisAlignment: WrapCrossAlignment.start,
            children: [
              if (constraints.maxWidth >= Layout.workList + Layout.peek)
                SizedBox(
                  width: Layout.workList,
                  child: WorkRow(
                    status: Status.running,
                    title: 'Checks station on the assembly line',
                    sentence: 'Implementing',
                    age: '12m',
                    ageTip: '2026-11-17 04:00',
                  ),
                ),
              SizedBox(
                width: width,
                child: const Surface(
                  level: SurfaceLevel.card,
                  child: WorkItemOutlineView(outline, status: Status.running),
                ),
              ),
            ],
          );
        },
      ),
    ],
  );
}

/// Work (Studio redesign D14): the Floor's list drawn as `WorkRow`s over the
/// Now fixture's items, with one queued item, and [host] and [id] selecting one
/// item's detail pane. [grouping] is how the list is grouped.
Widget _work({
  StateKind? state,
  String? host,
  String? id,
  FloorGrouping grouping = FloorGrouping.waitingOn,
  bool paused = false,
  // The whole page: each item's own page beside the list, as the Studio
  // builds it.
  bool pages = false,
  // Rows at every step of a merge, beside one still to be merged.
  bool merging = false,
}) {
  final (:asks, :floor, :statuses) = _nowFixture(
    withQueued: true,
    withPaused: paused,
    withMerges: merging,
  );
  final listed = [...floor.allOrders, ...floor.pausedOrders];
  return WorkDesk(
    orders: listed,
    statuses: statuses,
    asks: asks,
    now: shellNow,
    itemAsksFor: (view, {required command, error}) => ItemAsks(
      item: view,
      now: shellNow,
      conflict: error,
      onRetryWork: (_) async {},
      onReconcile: ({bool stopped = false}) async {},
      onResume: () async {},
      onClose: (reason, closePR) async {},
    ),
    onAnswer: (_, _, {reply, answers}) async {},
    onSelect: (_, _) {},
    onOpenFullPage: (_, _) {},
    modelFor: (_) => 'claude-sonnet-5-5',
    spendFor: (entry) => entry.id == 'wo-rebase' ? '\$0.84' : '\$0.62',
    builder: (context, tools) => FloorScreen(
      model: floor,
      now: shellNow,
      state: state,
      staleAge: state == StateKind.stale ? '4m' : null,
      groups: floorListGroups(listed, statuses, grouping, shellNow),
      // The paused group is shown open, so a render reads its rows.
      foldOverrides: const {'paused': false},
      itemPageFor: pages ? (_, id) => _workPage(listed, statuses, id) : null,
      rowMenu: tools.menu,
      health: const FloorHealthLine(
        scheduler: 'running',
        lostNow: 0,
        lanesBusy: 1,
        lanes: 3,
        lostRecent: Duration.zero,
      ),
      linkedItem: host == null || id == null ? null : (host: host, id: id),
      rowActions: tools.rowActions,
      onRetry: () {},
      onNewWorkOrder: () {},
      onSelectOrder: (_, _) {},
      onSelectProject: (_) {},
      onSelectHost: (_) {},
      onCloseOrder: () {},
    ),
  );
}

/// Work picking several rows to hold or release together (W4): [which] is
/// `picked` (three rows picked, *Hold…* offered), `mixed` (one row the factory
/// does not offer a hold on, so *Hold…* is disabled with its reason) or
/// `failed` (the one row that failed stays picked with its reason under
/// *Held 2 of 3*).
Widget _workSelecting(String which, {StateKind? state}) {
  final (:asks, :floor, :statuses) = _nowFixture(withQueued: true);
  final listed = [...floor.allOrders, ...floor.pausedOrders];
  final picked = switch (which) {
    'mixed' => {('local', 'wo-checks'), ('local', 'wo-ready')},
    'failed' => {('local', 'wo-checks')},
    _ => {
      ('local', 'wo-checks'),
      ('local', 'wo-ready'),
      ('local', 'wo-queued'),
    },
  };
  final failures = which == 'failed'
      ? {
          ('local', 'wo-checks'):
              'the bridge refused Checks station on the assembly line',
        }
      : const <(String, String), String>{};
  final byId = {for (final order in listed) (order.host, order.item.id): order};
  HoldCommands? holdFor(String host, String id) {
    final order = byId[(host, id)];
    if (order == null) return null;
    return HoldCommands(
      host: host,
      itemID: id,
      changes: ValueNotifier(0),
      read: () => HoldSubject(
        title: order.item.title,
        canHold: !(which == 'mixed' && id == 'wo-ready'),
      ),
      hold: ({required reason, until, stopStep = false}) async => null,
      extend: (_, _) async => null,
      release: (_, _) async => null,
      takeOver: (_, _) async => null,
    );
  }

  return WorkDesk(
    orders: listed,
    statuses: statuses,
    asks: asks,
    now: shellNow,
    holdFor: holdFor,
    onAnswer: (_, _, {reply, answers}) async {},
    onSelect: (_, _) {},
    onOpenFullPage: (_, _) {},
    modelFor: (_) => 'claude-sonnet-5-5',
    spendFor: (entry) => entry.id == 'wo-rebase' ? '\$0.84' : '\$0.62',
    builder: (context, tools) => FloorScreen(
      model: floor,
      now: shellNow,
      state: state,
      staleAge: state == StateKind.stale ? '4m' : null,
      groups: floorListGroups(
        listed,
        statuses,
        FloorGrouping.waitingOn,
        shellNow,
      ),
      foldOverrides: const {'paused': false},
      rowMenu: tools.menu,
      rowActions: tools.rowActions,
      allActions: tools.allActions,
      holdFor: holdFor,
      initialPicked: picked,
      initialPickFailures: failures,
      initialPickResult: which == 'failed' ? 'Held 2 of 3' : null,
      onRetry: () {},
      onNewWorkOrder: () {},
      onSelectOrder: (_, _) {},
      onSelectProject: (_) {},
      onSelectHost: (_) {},
      onCloseOrder: () {},
    ),
  );
}

/// One item's page as Work draws it beside the list: the stopped item with
/// its run's facts, any other with its own title.
Widget? _workPage(
  List<FloorOrderSummary> listed,
  Map<(String, String), contract.FactoryItemStatus> statuses,
  String id,
) {
  for (final order in listed) {
    if (order.item.id != id) continue;
    // A paused item's page offers Resume and Close.
    if (id == 'wo-paused') {
      return WorkItemScreen(
        item: wmodel.WorkItemView.of(
          order.host,
          order.item,
          status: statuses[(order.host, id)],
        ),
        now: shellNow,
        onResume: () async {},
        onClose: (_, _) async {},
      );
    }
    return _workItemScreen(
      id: id,
      title: order.item.title,
      decisionKind: 'restack_conflict',
      decisionText: 'main moved 3 commits since the plan was approved',
      progressed: true,
      cause: statuses[(order.host, id)]?.cause,
    );
  }
  return null;
}

/// The whole shell around Work, as the Studio boots it, with [host] and [id]
/// selecting one item's pane beside the list.
Widget _shellWork({
  StateKind? state,
  String? host,
  String? id,
  bool paused = false,
}) {
  final place = Place.work(host: host, id: id);
  final nav = shellNavFor(place);
  return Shell(
    nav: nav,
    hosts: shellHosts,
    place: place,
    state: state,
    now: shellNow,
    onRetry: () {},
    onSelect: (_) {},
    onLeaveSettings: () {},
    onAddProject: () {},
    onNew: () {},
    hostLanes: const {'local': '1/3'},
    content: (_) =>
        _work(state: state, host: host, id: id, paused: paused, pages: true),
  );
}

/// Marks the named items as moved, whatever the looks say: a fixture of the
/// dot needs no history behind it.
class _MovedItems extends FloorSeenModel {
  _MovedItems(this.ids);

  final Set<String> ids;

  @override
  MovedMark? movedFor(String host, String itemId) => ids.contains(itemId)
      ? const MovedMark(
          label: 'Moved · 5m ago',
          tooltip: 'Stage: Checks → Review',
        )
      : null;
}

/// Work items whose rows show every priority, moved or not, each warning, a
/// long title and a long sentence, for Work, Now and the phone.
({
  List<model.Ask> asks,
  FloorModel floor,
  Map<(String, String), contract.FactoryItemStatus> statuses,
  _MovedItems moved,
})
_rowsFixture() {
  const slow = FactorySignalInfo(
    kind: 'slow_turn',
    text: 'reviewer turn running 21m (usual 9m)',
    role: 'reviewer',
    elapsedMinutes: 21,
    usualMinutes: 9,
  );
  const slowBuild = FactorySignalInfo(
    kind: 'slow_turn',
    text: 'implementer turn running 82m (usual 19m)',
    role: 'implementer',
    elapsedMinutes: 82,
    usualMinutes: 19,
  );
  const repeat = FactorySignalInfo(
    kind: 'finding_repeat',
    text: '"Missing test" raised in 3 reviews',
    warn: true,
    reviews: 3,
  );
  const lastRound = FactorySignalInfo(
    kind: 'round_budget',
    text: '1 repair round left',
  );
  // id, title, state, priority, moved, signals, words
  const rows =
      <
        (String, String, String, String, bool, List<FactorySignalInfo>, String?)
      >[
        (
          'wo-ask',
          'Model and effort menus',
          'needs_input',
          'urgent',
          true,
          [],
          null,
        ),
        (
          'wo-stop',
          'Restack after the rebase',
          'needs_input',
          'high',
          false,
          [lastRound],
          null,
        ),
        (
          'wo-review',
          'Studio: seven faults seen in the live build',
          'implementing',
          'high',
          true,
          [slow],
          null,
        ),
        (
          'wo-checks',
          'Harness friction review',
          'implementing',
          'normal',
          true,
          [],
          null,
        ),
        (
          'wo-low',
          'A project follows the build',
          'implementing',
          'low',
          false,
          [],
          null,
        ),
        (
          'wo-repeat',
          'Capture branch keeps the shim',
          'implementing',
          'urgent',
          false,
          [repeat],
          null,
        ),
        (
          'wo-title',
          'A very long title that names every part of the change it makes',
          'implementing',
          'normal',
          false,
          [lastRound],
          null,
        ),
        (
          'wo-long',
          'Inbox filters keep order',
          'implementing',
          'high',
          true,
          [lastRound],
          'Paused while the release is cut and the notes are written',
        ),
        (
          'wo-build',
          'Worker rack attach',
          'implementing',
          'urgent',
          true,
          [slowBuild],
          null,
        ),
        ('wo-queued', 'Transcripts page', 'queued', 'low', true, [], null),
        (
          'wo-done',
          'Keep the list scroll position',
          'closed',
          'urgent',
          true,
          [],
          null,
        ),
      ];
  final items = [
    for (final (index, row) in rows.indexed)
      (
        host: 'local',
        item: factoryItem(
          id: row.$1,
          title: row.$2,
          state: row.$3,
          updatedAt: shellNow.subtract(Duration(minutes: 3 + index)),
          needs: row.$1 == 'wo-queued' ? const ['wo-checks'] : const [],
          prs: row.$1 == 'wo-done'
              ? [factoryPR(number: 104, state: 'merged')]
              : const [],
          decision: row.$3 != 'needs_input'
              ? null
              : contract.FactoryDecision(
                  id: 'dec-${row.$1}',
                  kind: row.$1 == 'wo-ask' ? 'question' : 'restack_conflict',
                  question: row.$1 == 'wo-ask'
                      ? 'Which effort levels should the menu offer?'
                      : '',
                  reason: 'main moved 3 commits since the plan was approved',
                  effectID: 'effect-1',
                  createdAt: shellNow
                      .subtract(const Duration(minutes: 6))
                      .toIso8601String(),
                ),
        ),
      ),
  ];
  final statuses = {
    for (final (index, row) in rows.indexed)
      ('local', row.$1): contract.FactoryItemStatus(
        itemID: row.$1,
        priority: row.$4,
        effectivePriority: row.$4,
        inheritedFrom: row.$1 == 'wo-repeat' ? 'wo-build' : null,
        cause: row.$1 == 'wo-stop' ? 'restack_conflict' : null,
        waitingOn: switch (row.$3) {
          'needs_input' => 'person',
          'queued' => 'need',
          'closed' => '',
          _ => 'worker',
        },
        waitingSince: shellNow
            .subtract(Duration(minutes: 3 + index))
            .toIso8601String(),
        retryNeedsRounds: false,
        unpushed: 0,
        unpushedKnown: false,
        observedAt: shellNow.toIso8601String(),
      ),
  };
  final asks = [
    for (final entry in items)
      if (entry.item.state == 'needs_input')
        ...wmodel.asksOf(
          'local',
          entry.item,
          status: statuses[('local', entry.item.id)],
          now: shellNow,
        ),
  ];
  final floor = buildFloorModel(
    items: items,
    independentAgents: const [],
    hosts: const [],
    needsYouCount: asks.length,
    readyPullCount: 0,
    statuses: statuses,
    pausedItems: {
      for (final row in rows)
        if (row.$7 != null) ('local', row.$1): row.$7!,
    },
    itemSignals: {for (final row in rows) ('local', row.$1): row.$6},
    now: shellNow,
  );
  return (
    asks: asks,
    floor: floor,
    statuses: statuses,
    moved: _MovedItems({
      for (final row in rows)
        if (row.$5) row.$1,
    }),
  );
}

/// The whole shell around Work over [_rowsFixture], one running item
/// selected.
Widget _rowsWork({StateKind? state}) {
  final (:asks, :floor, :statuses, :moved) = _rowsFixture();
  final place = Place.work(host: 'local', id: 'wo-review');
  return Shell(
    nav: shellNavFor(place),
    hosts: shellHosts,
    place: place,
    state: state,
    now: shellNow,
    onRetry: () {},
    onSelect: (_) {},
    onLeaveSettings: () {},
    onAddProject: () {},
    onNew: () {},
    content: (_) => FloorScreen(
      model: floor,
      now: shellNow,
      state: state,
      staleAge: state == StateKind.stale ? '4m' : null,
      groups: floorListGroups(
        floor.allOrders,
        statuses,
        FloorGrouping.waitingOn,
        shellNow,
      ),
      seen: moved,
      itemPageFor: (_, id) => _workPage(floor.allOrders, statuses, id),
      linkedItem: (host: 'local', id: 'wo-review'),
      onRetry: () {},
      onNewWorkOrder: () {},
      onSelectOrder: (_, _) {},
      onSelectProject: (_) {},
      onSelectHost: (_) {},
      onCloseOrder: () {},
    ),
  );
}

/// Now over [_rowsFixture] in the shell.
Widget _rowsNow({StateKind? state}) {
  final (:asks, :floor, :statuses, :moved) = _rowsFixture();
  const place = Place.now();
  return Shell(
    nav: shellNavFor(place),
    hosts: shellHosts,
    place: place,
    state: state,
    now: shellNow,
    onRetry: () {},
    onSelect: (_) {},
    onLeaveSettings: () {},
    onAddProject: () {},
    onNew: () {},
    content: (_) => NowPlace(
      asks: asks,
      orders: floor.allOrders,
      statuses: statuses,
      now: shellNow,
      state: state,
      moved: (entry) => entry.item == null
          ? null
          : moved.movedFor(entry.host, entry.item!.item.id),
      onSelect: (_) {},
      onAnswer: (_, _, {reply, answers}) async {},
      onNewWork: () {},
      onRetry: () {},
      onOpenFullPage: (_) {},
      onClose: () {},
    ),
  );
}

/// How many entries the Now fixture's *Needs you* holds.
int _nowNeedsYou() {
  final (:asks, :floor, :statuses) = _nowFixture();
  return nowGroups(
        asks: asks,
        orders: floor.allOrders,
        statuses: statuses,
        now: shellNow,
      )
      .where((group) => group.kind == NowGroupKind.needsYou)
      .fold(0, (total, group) => total + group.entries.length);
}

/// Every desktop place the one bar is drawn on, in the order the navigation
/// lists them.
const barPlaceNames = [
  'now',
  'work',
  'conversations',
  'conversation',
  'pulls',
  'marshal',
  'library',
  'automations',
  'project',
  'settings',
];

/// The Studio's whole frame at the place [name], one of [barPlaceNames], with
/// that place's own fixture page in it, a plan usage reading and today's
/// spend. Pumping one after another keeps the same shell, as going from place
/// to place does.
Widget barPlace(String name, {bool usage = true, StateKind? state}) {
  final place = switch (name) {
    'now' => const Place.now(),
    'work' => Place.work(host: 'local', id: 'wo-rebase'),
    'conversations' => const Place(PlaceKind.chats),
    'conversation' => const Place(PlaceKind.thread, host: 'local', id: 'a-1'),
    'pulls' => const Place(PlaceKind.pulls),
    'marshal' => const Place.marshal(),
    'library' => const Place(PlaceKind.library),
    'automations' => const Place(PlaceKind.automations),
    'project' => const Place.project(id: '/home/u/marshal'),
    'accounts' => const Place(PlaceKind.settings, section: 'agents'),
    _ => const Place(PlaceKind.settings, section: 'general'),
  };
  // The navigation's Now row badges what Now's own fixture says needs you.
  final nav = shellNavFor(place, needsYou: _nowNeedsYou());
  Widget content() => switch (name) {
    'now' => _now(),
    'work' => _work(host: 'local', id: 'wo-rebase', pages: true),
    'conversations' || 'conversation' => ConversationsFrame(
      list: Sidebar(
        nav: nav,
        hosts: shellHosts,
        place: place,
        column: true,
        onSelect: (_) {},
        onAddProject: () {},
        onNew: () {},
      ),
      page: name == 'conversation'
          ? screens.firstWhere((s) => s.name == 'thread').ready()
          : null,
    ),
    'pulls' => _pullsPlace(),
    'marshal' => marshalPage(framed: false),
    'library' => _library(tab: 0),
    'automations' => _automations(tab: 0),
    'project' => _projectScreen(),
    'accounts' => _accountsPage(state: state),
    _ => _settings(section: 10),
  };
  return Shell(
    nav: nav,
    hosts: shellHosts,
    place: place,
    now: shellNow,
    inference: usage
        ? inferenceFixture(shellNow, plans: inferencePlans(shellNow))
        : null,
    spendToday: r'$4.20 today',
    spendTooltip: r'Daily spend: $4.20 of $20.00',
    onRetry: () {},
    onSelect: (_) {},
    onLeaveSettings: () {},
    onAddProject: () {},
    onNew: () {},
    onNewWorkItem: (_) {},
    hostLanes: const {'local': '1/3'},
    automationsFor: (_, _, _) => content(),
    libraryFor: (_, _, _) => content(),
    settingsFor: (_, _, _) => content(),
    content: (_) => content(),
  );
}

/// The whole shell around Conversations: the list of every project's threads,
/// with the empty page or an open thread's beside it.
Widget _shellConversations({StateKind? state}) {
  const place = Place(PlaceKind.chats);
  final nav = shellNavFor(place);
  return Shell(
    nav: nav,
    hosts: shellHosts,
    place: place,
    state: state,
    now: shellNow,
    onRetry: () {},
    onSelect: (_) {},
    onLeaveSettings: () {},
    onAddProject: () {},
    onNew: () {},
    hostLanes: const {'local': '1/3'},
    content: (_) => ConversationsFrame(
      list: Sidebar(
        nav: nav,
        hosts: shellHosts,
        place: place,
        column: true,
        onSelect: (_) {},
        onAddProject: () {},
        onNew: () {},
      ),
    ),
  );
}

/// One proposal as the bridge holds it when no planner assessed it (revision
/// visibility D2): the candidate awaits the person with no judgement on it.
final Map<String, Object?> _planChangeProposal = {
  'id': 'rev-plan',
  'version': 3,
  'baseRevision': 1,
  'baseHash': 'hash-1',
  'plan':
      '## Task 1\nRead the plan change.\n## Task 2\nAuthorize it.\n'
      '## Task 3\nShip it.\n',
  'spec': 'Ship the work item thread.',
  'candidateHash': 'candidate-rev-plan',
  'createdBy': 'studio',
  'autoAssess': false,
  'status': 'proposed',
  'assessmentState': 'not_requested',
  'createdAt': '2026-11-17T04:10:00Z',
  'updatedAt': '2026-11-17T04:10:00Z',
};

/// What the bridge derives about one item whose plan change waits for the
/// person: the pending revision is the person's next move.
contract.FactoryItemStatus _planChangeStatus(String id) =>
    contract.FactoryItemStatus(
      itemID: id,
      retryNeedsRounds: false,
      unpushed: 0,
      unpushedKnown: false,
      observedAt: shellNow.toIso8601String(),
      waitingOn: 'person',
      waitingSince: shellNow
          .subtract(const Duration(minutes: 12))
          .toIso8601String(),
      pendingRevision: contract.FactoryPendingPlanChange.fromJson(
        _planChangeProposal,
      ),
    );

/// The ask one proposed plan change raises (revision visibility D1).
model.Ask _planChangeAsk() => wmodel
    .asksOf(
      'local',
      factoryItem(
        id: 'wo-plan',
        title: 'Ship the plan change',
        state: 'implementing',
        proposals: [
          contract.FactoryRevisionProposal.fromJson(_planChangeProposal),
        ],
      ),
      status: _planChangeStatus('wo-plan'),
      now: shellNow,
    )
    .single;

/// The Now screen over the one plan change waiting for the person
/// (revision visibility D1): the ask leads *Needs you*.
Widget _nowPlanChange({StateKind? state}) => NowPlace(
  asks: [_planChangeAsk()],
  orders: const [],
  statuses: const {},
  now: shellNow,
  spendToday: '\$4.20 today',
  state: state,
  onSelect: (_) {},
  onAnswer: (_, _, {reply, answers}) async {},
  onNewWork: () {},
  onRetry: () {},
  onOpenFullPage: (_) {},
  onOpenActivity: (_) {},
  modelFor: (_) => 'claude-sonnet-5-5',
  spendFor: (_) => null,
);

/// Now with a running stack selected: the pane draws its progress card in
/// place of the completion ask, as the item's page does (factory-merge-stack
/// M9).
Widget _nowStack({StateKind? state}) {
  const baseID = 'wo-base';
  const topID = 'wo-top';
  final items = [
    contract.FactoryStackMergeItem(
      itemID: baseID,
      title: 'Search remembers its filters',
      number: 16,
    ),
    contract.FactoryStackMergeItem(
      itemID: topID,
      title: 'Filters can be shared',
      number: 17,
    ),
  ];
  contract.FactoryCompletion completion(String stackState) =>
      contract.FactoryCompletion.fromJson({
        'status': 'open',
        'stack': {
          'id': 'stack-1',
          'by': 'alice',
          'at': shellNow.toIso8601String(),
          'strategy': 'squash',
          'items': [for (final each in items) each.toJson()],
          'revision': 1,
          'state': stackState,
        },
      });
  final checks = [
    for (var i = 0; i < 13; i++)
      factoryCheck(
        name: 'check-$i',
        conclusion: i < 11 ? 'success' : 'pending',
        status: i < 11 ? 'completed' : 'in_progress',
      ),
  ];
  final base = factoryItem(
    id: baseID,
    title: 'Search remembers its filters',
    state: 'closed',
    prs: [factoryPR(number: 16, headSHA: 'head-a', state: 'merged')],
    rounds: [factoryRound(number: 1, ci: factoryCI(checks: checks))],
    completion: completion('merged'),
    updatedAt: shellNow.subtract(const Duration(hours: 2)),
  );
  final top = factoryItem(
    id: topID,
    title: 'Filters can be shared',
    state: 'ready',
    needs: [baseID],
    stack: _stackOf([baseID]),
    prs: [
      factoryPR(
        number: 17,
        headSHA: 'head-b',
        baseRef: 'marshal/factory/8daf8119',
      ),
    ],
    rounds: [factoryRound(number: 1, ci: factoryCI(checks: checks))],
    completion: completion('waiting'),
    updatedAt: shellNow.subtract(const Duration(hours: 1)),
  );
  final statuses = {
    ('local', baseID): _nowStatus(baseID, waitingOn: 'none'),
    ('local', topID): _nowStatus(topID, waitingOn: 'checks'),
  };
  final floor = buildFloorModel(
    items: [(host: 'local', item: base), (host: 'local', item: top)],
    independentAgents: const [],
    hosts: const [],
    needsYouCount: 0,
    readyPullCount: 1,
    statuses: statuses,
    now: shellNow,
  );
  return NowPlace(
    asks: const [],
    orders: floor.allOrders,
    statuses: statuses,
    now: shellNow,
    host: 'local',
    id: topID,
    spendToday: '\$4.20 today',
    state: state,
    onSelect: (_) {},
    onAnswer: (_, _, {reply, answers}) async {},
    itemAsksFor: (view, {required command, error}) => ItemAsks(
      item: view,
      now: shellNow,
      conflict: error,
      stackProgress: view.stackProgress,
      onOpenItem: (_) {},
      onStopStack: (_) async {},
      onRetryWork: (_) async {},
      onReconcile: ({bool stopped = false}) async {},
    ),
    onNewWork: () {},
    onRetry: () {},
    onOpenFullPage: (_) {},
    onOpenActivity: (_) {},
    modelFor: (_) => 'claude-sonnet-5-5',
    spendFor: (_) => '\$0.62',
  );
}

/// The schedules the Automations fixture lists: one that ran on a project, one
/// paused on a registered repo, and one the bridge cannot run.
SchedulesModel _schedulesFixture() => SchedulesModel.fixture(const [
  Schedule(
    id: 's-1',
    name: 'nightly gate',
    recipe: 'gate',
    project: '/home/u/marshal',
    cron: '0 3 * * *',
    timezone: 'Australia/Sydney',
    enabled: true,
    nextRun: '2026-11-18T03:00:00Z',
    lastRun: '2026-11-17T03:00:00Z',
    lastRunAgent: 'a-1',
    lastResult: 'passed',
    ownerID: 'owner-1',
  ),
  Schedule(
    id: 's-2',
    name: 'weekly review',
    recipe: 'review',
    repoID: 'acme/widgets',
    ref: 'main',
    cron: '0 9 * * 1',
    enabled: false,
    ownerID: 'owner-1',
  ),
  Schedule(
    id: 's-3',
    name: 'broken gate',
    recipe: 'gate',
    project: '/home/u/marshal',
    cron: '0 3 * * *',
    enabled: true,
    diagnostic: 'The recipe "gate" is not stored.',
    ownerID: 'owner-1',
  ),
]);

/// The recipes the Automations fixture lists: one of the bridge's, one of the
/// user's.
RecipesModel _recipesFixture() => RecipesModel.fixture(
  const [
    Recipe(
      name: 'gate',
      title: 'The gate',
      description: 'Run the gate on a pull request',
      kind: 'prompt',
      mode: 'ask',
      prompt: 'Run the gate on {{ branch }}',
      inputs: [RecipeInput(name: 'branch', label: 'Branch', required: true)],
      limits: RecipeLimits(maxMinutes: 30),
      output: 'none',
      builtin: true,
    ),
    Recipe(
      name: 'nightly-gate',
      title: 'Nightly gate',
      kind: 'prompt',
      mode: 'act',
      auto: false,
      prompt: 'Run the gate',
      limits: RecipeLimits(maxUSD: 2.5),
      builtin: false,
    ),
  ],
  projects: const ['/home/u/marshal'],
  repos: const [
    Repo(
      id: 'acme/widgets',
      url: 'https://example.com/acme/widgets.git',
      ownerID: 'owner-1',
      forge: 'github',
    ),
  ],
);

/// The watches the Automations fixture lists: one that tripped with a
/// reroute, and one watching quietly from the bridge's own session.
WatchesModel _watchesFixture() => WatchesModel.fixture(
  [
    WatchInfo(
      agentID: 'a-1',
      id: 'w-1',
      name: 'the gate',
      kind: 'command',
      state: 'fired',
      condition: 'exit != 0',
      mode: 'interval',
      intervalMs: 5000,
      owner: 'a-1',
      fireCount: 2,
      lastSample: 'exit 1',
      createdAt: 1763352000000,
      lastFiredAt: shellNow.millisecondsSinceEpoch - 4 * 60 * 1000,
      samples: const [
        WatchSample(at: 1763352300000, value: 0, tripped: false),
        WatchSample(at: 1763352600000, value: 1, tripped: true),
      ],
      onTrip: const OnTrip(
        notify: true,
        resume: false,
        reroute: RerouteRule(
          slot: 'default',
          model: 'local/deepseek-v4.1-flash',
        ),
      ),
      notify: true,
      resume: false,
    ),
    WatchInfo(
      agentID: 'studio',
      id: 'w-2',
      name: 'the queue',
      kind: 'file',
      state: 'watching',
      condition: 'the file appears',
      mode: 'interval',
      intervalMs: 60000,
      fireCount: 0,
      createdAt: 1763352000000,
      samples: const [
        WatchSample(at: 1763352300000, value: 0, tripped: false),
        WatchSample(at: 1763352600000, value: 0, tripped: false),
      ],
    ),
  ],
  now: shellNow,
  host: 'local',
);

/// The bots the Automations fixture lists: the review bot with one held
/// review, and the CI fixer with one recent run.
BotsModel _botsFixture() => BotsModel.fixture(
  [
    const Bot.review(
      project: '/home/u/marshal',
      settings: ReviewBotSettings(
        enabled: true,
        repoID: 'acme/widgets',
        labels: ['ready'],
        skipDrafts: false,
        autoPost: true,
        holdSeverities: ['blocking'],
      ),
      drafts: [
        ReviewDraft(
          id: 'd-1',
          repoID: 'acme/widgets',
          number: 42,
          title: 'Make the scan report a file it cannot read',
          headSHA: '9f1ad475',
          findings: [
            Finding(
              id: 'f-1',
              severity: 'blocking',
              path: 'internal/repo/scan.go',
              line: 42,
              title: 'The scan drops a file it cannot read',
              body:
                  'A permission error ends the walk instead of being reported.',
            ),
          ],
          summary: 'One blocking finding.',
          status: 'draft',
          createdAt: '2026-11-17T03:00:00Z',
        ),
      ],
    ),
    Bot.fixer(
      project: '/home/u/marshal',
      settings: const CIFixerSettings(
        enabled: true,
        repoID: 'acme/widgets',
        branches: ['main', 'release/*'],
        push: true,
        pushBranches: ['release/*'],
      ),
      history: const [
        CIHistory(
          id: 'c-1',
          repoID: 'acme/widgets',
          branch: 'main',
          sha: '9f1ad475',
          check: 'go',
          status: 'fixed',
          reason: 'a nil dereference in the parser',
          costUSD: 0.42,
          createdAt: '2026-11-17T03:10:00Z',
        ),
      ],
    ),
    // A second project, whose bots were never set up.
    const Bot.review(project: '/home/u/gadgets'),
    Bot.fixer(project: '/home/u/gadgets'),
  ],
  repositories: const [
    Repo(
      id: 'acme/widgets',
      url: 'https://example.com/acme/widgets.git',
      ownerID: 'owner-1',
      forge: 'github',
    ),
  ],
  now: shellNow,
);

/// The Automations place, on [tab] (0 is Bots, 1 Schedules, 2 Watches,
/// 3 Recipes).
Widget _automations({StateKind? state, int tab = 1}) {
  final bots = _botsFixture();
  final schedules = _schedulesFixture();
  final watches = _watchesFixture();
  final recipes = _recipesFixture();
  return AutomationsPlace(
    bots: (tabs, state) => BotsTab(model: bots, tabs: tabs, state: state),
    schedules: (tabs, state) => SchedulesTab(
      model: schedules,
      tabs: tabs,
      state: state,
      projects: const ['/home/u/marshal'],
      recipes: recipes,
      onOpenAgent: (_) {},
    ),
    watches: (tabs, state) =>
        WatchesTab(model: watches, tabs: tabs, state: state),
    recipes: (tabs, state) =>
        RecipesTab(model: recipes, tabs: tabs, state: state),
    tab: tab,
    state: state,
  );
}

/// The Library fixture: one skill, one plugin, one client and one memory, with
/// the memory a promotion is suggested for.
/// The /learn drafts tab: one pending draft with a cited turn and a stale
/// file, so its evidence, stale warning, destination and shadowing preview
/// are all rendered.
Widget _learn({StateKind? state}) => LearnTab(
  model: LearnModel.fixture(const [
    SkillDraft(
      id: 1,
      revision: 2,
      status: 'pending',
      kind: 'new',
      type: 'troubleshooting',
      typeLabel: 'Troubleshooting',
      purpose: 'Fix a broken build',
      rationale: 'the turn showed the failure',
      turns: [
        SkillDraftCitation(ref: '1', text: 'the build failed', available: true),
      ],
      files: [
        SkillDraftCitation(
          path: 'internal/build.go',
          startLine: 1,
          endLine: 3,
          text: 'package build',
          stale: true,
        ),
      ],
      content: '+++\nname = "fix-build"\n+++\n\nBody.\n',
      targetScope: 'project',
      targetSource: 'fix-build.md',
      targetPath: '/repo/.marshal/skills/fix-build.md',
      shadowing: 'builtin copy brainstorming currently wins',
      stale: true,
      staleReason: 'internal/build.go changed since it was captured',
    ),
  ], scope: 'global'),
  state: state,
);

Widget _library({StateKind? state, int tab = 0}) {
  final skills = SkillsModel.fixture(const [
    SkillEntry(
      name: 'recovery',
      description: 'How this project recovers a lost session',
      risk: 'low',
      scope: 'global',
    ),
  ], scope: 'global');
  final plugins = PluginsModel.fixture(const [
    PluginEntry(
      name: 'acme-tools',
      source: 'github.com/acme/tools',
      commit: '9f1ad475',
      contentHash: 'sha256:ab',
      installedAt: '2026-11-17T03:00:00Z',
      scope: 'global',
    ),
  ], scope: 'global');
  final clients = ClientsModel.fixture(
    const [
      MCPClient(
        id: 'c-1',
        name: 'editor',
        allowedRepos: ['acme/widgets'],
        ownerID: 'owner-1',
        createdAt: '2026-11-17T03:00:00Z',
      ),
    ],
    projects: const [(root: '/home/u/marshal', id: '111986a217d85cb5')],
  );
  final memory = MemoryModel.fixture(
    const [
      MemoryEntry(
        id: 7,
        kind: 'fact',
        content: 'The gate runs on Go 1.24',
        confidence: 'confirmed',
        createdAt: '2026-11-17T03:00:00Z',
        updatedAt: '2026-11-17T03:05:00Z',
        scope: 'project',
        learnedAgent: 'a-1',
        learnedProjectRoot: '/home/u/marshal',
      ),
    ],
    project: '/home/u/marshal',
    suggestions: const [
      MemorySuggestion(
        memoryID: 7,
        matchProjectRoot: '/home/u/other',
        suggestedScope: 'global',
      ),
    ],
  );
  final sessions = SessionAccessModel.fixture(
    const [
      contract.ProjectStatus(
        root: '/home/u/marshal',
        available: true,
        trust: contract.TrustState.trustTrusted,
        isolation: 'available',
        mcpProjectID: '111986a217d85cb5',
      ),
    ],
    projectView: contract.MarshalAccessView(
      state: 'connected',
      projectID: '111986a217d85cb5',
      default_: contract.MarshalAccessLayer(
        access: contract.MarshalFactoryAccess(),
        version: 'v1',
      ),
      effective: const contract.MarshalFactoryAccess(
        read: true,
        createDraft: true,
        editDraft: false,
        answerQuestion: false,
        approveAndQueue: false,
        approvalAuthority: 'none',
        operate: false,
        operateAuthority: 'none',
      ),
      editable: true,
    ),
    sessions: const [
      contract.SessionSummary(sessionID: 'sess_1', title: 'A session'),
    ],
  );
  // One memory model per project, as `_Library` keeps: choosing another
  // project in the Memory tab lists, and writes, that project's own memory.
  unawaited(memory.load());
  final memories = <String, MemoryModel>{'/home/u/marshal': memory};
  MemoryModel memoryFor(String root) => memories.putIfAbsent(root, () {
    final model = MemoryModel.fixture(const [
      MemoryEntry(
        id: 8,
        kind: 'fact',
        content: 'The studio builds on Flutter 3.50',
        confidence: 'confirmed',
        createdAt: '2026-11-17T03:00:00Z',
        updatedAt: '2026-11-17T03:05:00Z',
        scope: 'project',
        learnedAgent: 'a-1',
        learnedProjectRoot: '/home/u/other',
      ),
    ], project: root);
    unawaited(model.load());
    return model;
  });
  return LibraryPlace(
    skills: (tabs, state) => SkillsTab(model: skills, tabs: tabs, state: state),
    plugins: (tabs, state) =>
        PluginsTab(model: plugins, tabs: tabs, state: state),
    mcp: (tabs, state) => McpTab(model: clients, tabs: tabs, state: state),
    memory: (tabs, state) => MemoryTab(
      model: memory,
      tabs: tabs,
      state: state,
      project: '/home/u/marshal',
      projects: const ['/home/u/marshal', '/home/u/other'],
      modelFor: memoryFor,
      suggestions: suggestions.SuggestionsModel.fixture(
        const [_pendingSuggestion],
        const [_approvedSuggestion],
        project: '/home/u/marshal',
      ),
      suggestionsFor: (root) => suggestions.SuggestionsModel.fixture(
        const [_pendingSuggestion],
        const [_approvedSuggestion],
        project: root,
      ),
    ),
    sessions: (tabs, state) =>
        SessionsTab(model: sessions, tabs: tabs, state: state),
    tab: tab,
    state: state,
  );
}

/// One pending suggestion: a cited turn that resolves, and an original lesson
/// the reviewer can edit without changing.
const _pendingSuggestion = suggestions.SuggestionEntry(
  id: 1,
  kind: 'fact',
  state: 'pending',
  originalLesson: 'check the package first',
  lesson: 'check the package first',
  revision: 1,
  sources: [
    suggestions.SuggestionSource(
      sessionID: 'sess-1',
      generation: 'gen-1',
      rationale: 'user asked and test passed',
      citations: [
        suggestions.SuggestionCitation(turn: 'Turns 1', accessible: true),
      ],
    ),
  ],
  sourceAvailable: true,
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

/// One pending suggestion whose every cited turn is gone.
const _unavailableSourceSuggestion = suggestions.SuggestionEntry(
  id: 2,
  kind: 'architecture',
  state: 'pending',
  originalLesson: 'run the tests twice',
  lesson: 'run the tests twice',
  revision: 1,
  sources: [
    suggestions.SuggestionSource(
      sessionID: 'sess-1',
      generation: 'gen-1',
      rationale: 'user asked and test passed',
      citations: [
        suggestions.SuggestionCitation(turn: 'Turns 2', accessible: false),
      ],
    ),
  ],
  sourceAvailable: false,
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

const _approvedSuggestion = suggestions.SuggestionEntry(
  id: 3,
  kind: 'decision',
  state: 'approved',
  originalLesson: 'use the shared cache',
  lesson: 'use the shared cache',
  revision: 2,
  memoryID: 9,
  memoryStatus: 'as_approved',
  sources: [
    suggestions.SuggestionSource(
      sessionID: 'sess-1',
      generation: 'gen-1',
      rationale: 'user asked and the test passed',
      citations: [
        suggestions.SuggestionCitation(turn: 'Turns 1', accessible: true),
      ],
      evidenceVerified: true,
    ),
  ],
  sourceAvailable: true,
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
  resolvedAt: '2026-11-17T03:06:00Z',
);

/// One resolved suggestion whose only cited turn is unavailable, with a
/// legacy rationale the model must not show.
const _unavailableResolvedSuggestion = suggestions.SuggestionEntry(
  id: 7,
  kind: 'fact',
  state: 'dismissed',
  originalLesson: 'remove the stale cache',
  lesson: 'remove the stale cache',
  revision: 2,
  sources: [
    suggestions.SuggestionSource(
      sessionID: 'sess-1',
      generation: 'gen-1',
      rationale: 'legacy rationale that must stay hidden',
      citations: [
        suggestions.SuggestionCitation(turn: 'Turns 2', accessible: false),
      ],
    ),
  ],
  sourceAvailable: false,
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
  resolvedAt: '2026-11-17T03:06:00Z',
);

const _dismissedSuggestion = suggestions.SuggestionEntry(
  id: 4,
  kind: 'fact',
  state: 'dismissed',
  originalLesson: 'keep the build cache warm',
  lesson: 'keep the build cache warm',
  revision: 2,
  sourceAvailable: true,
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
  resolvedAt: '2026-11-17T03:06:00Z',
);

const _coveredSuggestion = suggestions.SuggestionEntry(
  id: 5,
  kind: 'fact',
  state: 'covered',
  originalLesson: 'lock the toolchain version',
  lesson: 'lock the toolchain version',
  revision: 2,
  sourceAvailable: true,
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
  resolvedAt: '2026-11-17T03:06:00Z',
);

const _undoneSuggestion = suggestions.SuggestionEntry(
  id: 6,
  kind: 'fact',
  state: 'undone',
  originalLesson: 'pin the linter version',
  lesson: 'pin the linter version',
  revision: 3,
  memoryID: 10,
  sourceAvailable: true,
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
  resolvedAt: '2026-11-17T03:06:00Z',
);

/// The Suggestions section pumped inside the app, with one fixture.
Widget _suggestions({
  StateKind? state,
  List<suggestions.SuggestionEntry> pending = const [_pendingSuggestion],
  List<suggestions.SuggestionEntry> resolved = const [_approvedSuggestion],
  String? error,
  bool? fresh,
}) {
  final model = suggestions.SuggestionsModel.fixture(
    pending,
    resolved,
    project: '/home/u/marshal',
    error: error,
    // A failed read leaves the model unfresh unless a case says otherwise: a
    // refused mutation followed by a successful reload has an error and is
    // still fresh.
    fresh: fresh ?? error == null,
  );
  // The harness wraps every case in EmberApp(brightness: the shot's), so
  // returning the page itself keeps the dark pass dark.
  return SingleChildScrollView(
    padding: const EdgeInsets.all(Space.s20),
    child: SuggestionsSection(model: model, state: state),
  );
}

/// One registered Suggestions screen case, with every required state.
ScreenCase _suggestionsCase(
  String name, {
  List<suggestions.SuggestionEntry> pending = const [_pendingSuggestion],
  List<suggestions.SuggestionEntry> resolved = const [_approvedSuggestion],
  String? error,
  bool? fresh,
}) => ScreenCase(
  name: name,
  ready: () => _suggestions(
    pending: pending,
    resolved: resolved,
    error: error,
    fresh: fresh,
  ),
  states: {
    for (final kind in requiredStates)
      kind: () => _suggestions(
        state: kind,
        pending: pending,
        resolved: resolved,
        error: error,
        fresh: fresh,
      ),
  },
);

/// One approved suggestion whose linked memory has the given [status].
suggestions.SuggestionEntry _approvedWithStatus(String status, {int id = 31}) =>
    suggestions.SuggestionEntry(
      id: id,
      kind: 'decision',
      state: 'approved',
      originalLesson: 'use the shared cache',
      lesson: 'use the shared cache',
      revision: 2,
      memoryID: 9,
      memoryStatus: status,
      sourceAvailable: true,
      createdAt: '2026-11-17T03:00:00Z',
      updatedAt: '2026-11-17T03:05:00Z',
      resolvedAt: '2026-11-17T03:06:00Z',
    );

/// A section that opens one resolved suggestion's detail on its first frame,
/// so the registered case renders the sheet and its citation states.
class _OpenedSuggestion extends StatefulWidget {
  const _OpenedSuggestion({required this.model, required this.id});

  final suggestions.SuggestionsModel model;
  final int id;

  @override
  State<_OpenedSuggestion> createState() => _OpenedSuggestionState();
}

class _OpenedSuggestionState extends State<_OpenedSuggestion> {
  bool _opened = false;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || _opened) return;
      _opened = true;
      unawaited(showSuggestionDetail(context, widget.model, widget.id));
    });
  }

  @override
  Widget build(BuildContext context) => SuggestionsSection(model: widget.model);
}

suggestions.SuggestionsModel _detailModel({
  required List<suggestions.SuggestionEntry> resolved,
  bool fresh = true,
  suggestions.SuggestionEvidence? evidence,
  bool evidenceLoading = false,
  String? evidenceError,
  int? evidenceID,
}) => suggestions.SuggestionsModel.fixture(
  const [],
  resolved,
  project: '/home/u/marshal',
  fresh: fresh,
  evidence: evidence,
  evidenceLoading: evidenceLoading,
  evidenceError: evidenceError,
  evidenceID: evidenceID,
  evidenceSourceIndex: evidenceID == null ? null : 0,
  evidenceCitationIndex: evidenceID == null ? null : 0,
);

/// One registered resolved-detail case: the sheet opened with the given
/// citation state.
ScreenCase _suggestionDetailCase(
  String name, {
  required List<suggestions.SuggestionEntry> resolved,
  bool fresh = true,
  suggestions.SuggestionEvidence? evidence,
  bool evidenceLoading = false,
  String? evidenceError,
}) {
  final id = resolved.first.id;
  Widget ready() {
    final model = _detailModel(
      resolved: resolved,
      fresh: fresh,
      evidence: evidence,
      evidenceLoading: evidenceLoading,
      evidenceError: evidenceError,
      evidenceID: id,
    );
    return SingleChildScrollView(
      padding: const EdgeInsets.all(Space.s20),
      child: _OpenedSuggestion(model: model, id: id),
    );
  }

  Widget state(StateKind kind) => SingleChildScrollView(
    padding: const EdgeInsets.all(Space.s20),
    child: SuggestionsSection(
      model: _detailModel(resolved: resolved, fresh: fresh),
      state: kind,
    ),
  );

  return ScreenCase(
    name: name,
    ready: ready,
    states: {for (final kind in requiredStates) kind: () => state(kind)},
  );
}

/// One pending preference proposal: cited turns that resolve, with its
/// original model wording and rationale.
const _pendingPreference = preferences.PreferenceEntry(
  id: 'p-1',
  state: 'pending',
  origin: 'reflection',
  text: 'run the focused tests first',
  originalText: 'run the focused tests first',
  rationale: 'user asked and the test passed',
  revision: 1,
  sources: [
    preferences.PreferenceSource(
      origin: 'reflection',
      sessionID: 'sess-1',
      generation: 'gen-1',
      reflectionID: '7',
      rationale: 'user asked and the test passed',
      citations: [
        preferences.PreferenceCitation(turn: 'Turns 1', accessible: true),
      ],
    ),
  ],
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

/// One pending proposal whose every cited turn is gone.
const _unavailableSourcePreference = preferences.PreferenceEntry(
  id: 'p-2',
  state: 'pending',
  origin: 'reflection',
  text: 'name test files after the behaviour',
  originalText: 'name test files after the behaviour',
  rationale: 'user asked and the test passed',
  revision: 1,
  sources: [
    preferences.PreferenceSource(
      origin: 'reflection',
      sessionID: 'sess-1',
      generation: 'gen-1',
      reflectionID: '8',
      rationale: 'user asked and the test passed',
      citations: [
        preferences.PreferenceCitation(turn: 'Turns 2', accessible: false),
      ],
    ),
  ],
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

/// One active preference the person authored directly: no citations exist.
const _manualPreference = preferences.PreferenceEntry(
  id: 'p-3',
  state: 'active',
  origin: 'manual',
  text: 'keep commits small and focused',
  revision: 1,
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

/// One active preference confirmed from a reflection.
const _confirmedPreference = preferences.PreferenceEntry(
  id: 'p-4',
  state: 'active',
  origin: 'reflection',
  text: 'prefer short file names',
  originalText: 'prefer short file names',
  rationale: 'user asked and the test passed',
  revision: 2,
  sources: [
    preferences.PreferenceSource(
      origin: 'reflection',
      sessionID: 'sess-1',
      generation: 'gen-1',
      reflectionID: '7',
      rationale: 'user asked and the test passed',
      citations: [
        preferences.PreferenceCitation(turn: 'Turns 1', accessible: true),
      ],
    ),
  ],
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

/// One resolved preference in a given state.
preferences.PreferenceEntry _resolvedPreference(String id, String state) =>
    preferences.PreferenceEntry(
      id: id,
      state: state,
      origin: 'reflection',
      text: 'use the shared cache',
      originalText: 'use the shared cache',
      rationale: 'user asked and the test passed',
      revision: 2,
      resolvedAt: '2026-11-17T03:06:00Z',
      createdAt: '2026-11-17T03:00:00Z',
      updatedAt: '2026-11-17T03:05:00Z',
    );

/// One forgotten tombstone: no wording, rationale or citations kept.
const _forgottenPreference = preferences.PreferenceEntry(
  id: 'p-9',
  state: 'forgotten',
  origin: 'reflection',
  text: '',
  revision: 3,
  sources: [
    preferences.PreferenceSource(
      origin: 'reflection',
      sessionID: 'sess-1',
      generation: 'gen-1',
      reflectionID: '7',
    ),
  ],
  resolvedAt: '2026-11-17T03:06:00Z',
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

/// The Preferences section pumped inside the app, with one fixture.
Widget _preferences({
  StateKind? state,
  List<preferences.PreferenceEntry> entries = const [_pendingPreference],
  String? unavailable,
  String? error,
  bool stale = false,
}) {
  final model = preferences.PreferencesModel.fixture(
    entries,
    project: '/home/u/marshal',
    unavailable: unavailable,
    error: error,
    stale: stale,
  );
  // The harness wraps every case in EmberApp(brightness: the shot's), so
  // returning the page itself keeps the dark pass dark.
  return SingleChildScrollView(
    padding: const EdgeInsets.all(Space.s20),
    child: PreferencesSection(model: model, state: state),
  );
}

/// One registered Preferences screen case, with every required state.
ScreenCase _preferencesCase(
  String name, {
  List<preferences.PreferenceEntry> entries = const [_pendingPreference],
  String? unavailable,
  String? error,
  bool stale = false,
}) => ScreenCase(
  name: name,
  ready: () => _preferences(
    entries: entries,
    unavailable: unavailable,
    error: error,
    stale: stale,
  ),
  states: {
    for (final kind in requiredStates)
      kind: () => _preferences(
        state: kind,
        entries: entries,
        unavailable: unavailable,
        error: error,
      ),
  },
);

/// One pull request the enforcement tests draw: a record and the view a card
/// reads, so the place and the card are pumped together.
PullView _pull({
  required int number,
  required String title,
  required PullGroup group,
  String checkSummary = '2 of 2 checks passed',
  List<PullCheckView> checks = const [
    PullCheckView('build', PullCheckState.passed),
    PullCheckView('unit', PullCheckState.passed),
  ],
  String? failureTail,
  String? report,
  bool draft = false,
  bool sending = false,
  String? error,
}) => PullView(
  record: PullRecord(
    id: 'acme/widgets#$number',
    repoID: 'acme/widgets',
    projectRoot: '/home/u/marshal',
    number: number,
    url: 'https://forge.example/acme/widgets/pull/$number',
    title: title,
    headRef: 'agent/quiet-capture',
    baseRef: 'main',
    headSHA: 'a1b2c3d4',
    draft: draft,
    additions: 412,
    deletions: 96,
    origin: PullOrigin.pullOriginAgent,
    agentID: 'a-1',
    state: switch (group) {
      PullGroup.ready => PullState.pullReady,
      PullGroup.failing => PullState.pullFailing,
      PullGroup.beingFixed => PullState.pullBeingFixed,
      PullGroup.inProgress => PullState.pullInProgress,
      PullGroup.unavailable => PullState.pullChecksUnavailable,
    },
    checks: [
      for (final check in checks)
        PullCheck(name: check.name, state: _wireStateOf(check.state)),
    ],
    reviews: '2 reviews passed',
    report: report,
    observedAt: shellNow.millisecondsSinceEpoch,
    updatedAt: shellNow.millisecondsSinceEpoch - 26 * 60 * 1000,
  ),
  thread: _shellThread('a-1', 'Quiet capture mode', model.ThreadStatus.ready),
  group: group,
  checkSummary: checkSummary,
  checks: checks,
  failureTail: failureTail,
  sending: sending,
  error: error,
);

/// The wire check state a fixture's check state stands for. The kit's
/// `CheckState` is the drawn one, so the contract's is reached through its
/// prefix.
contract.CheckState _wireStateOf(PullCheckState state) => switch (state) {
  PullCheckState.passed => contract.CheckState.checkPassed,
  PullCheckState.failed => contract.CheckState.checkFailed,
  PullCheckState.running => contract.CheckState.checkRunning,
  PullCheckState.pending => contract.CheckState.checkPending,
};

/// The pull requests the place's fixture lists: one in every group.
Map<PullGroup, List<PullView>> _pullGroups() => {
  PullGroup.ready: [
    _pull(
      number: 118,
      title: 'CI-first change review',
      group: PullGroup.ready,
      checkSummary: '2 of 2 checks passed',
    ),
  ],
  PullGroup.failing: [
    _pull(
      number: 123,
      title: 'Voice planning: quiet capture mode',
      group: PullGroup.failing,
      checkSummary: '1 failing: unit',
      checks: const [
        PullCheckView('build', PullCheckState.passed),
        PullCheckView('unit', PullCheckState.failed),
      ],
      failureTail: '--- FAIL: TestScriptedRecorderQuietMode (4.21s)',
    ),
  ],
  PullGroup.beingFixed: [
    _pull(
      number: 122,
      title: 'Fix flaky calendar test',
      group: PullGroup.beingFixed,
      checkSummary: '1 failing: test',
      checks: const [
        PullCheckView('build', PullCheckState.passed),
        PullCheckView('test', PullCheckState.failed),
      ],
    ),
  ],
  PullGroup.inProgress: [
    _pull(
      number: 124,
      title: 'P6 plan 4: daemon upgrade',
      group: PullGroup.inProgress,
      checkSummary: '1 of 3 checks passed, the rest running',
      checks: const [
        PullCheckView('build', PullCheckState.passed),
        PullCheckView('test', PullCheckState.running),
        PullCheckView('lint', PullCheckState.pending),
      ],
      draft: true,
    ),
  ],
  PullGroup.unavailable: [
    _pull(
      number: 125,
      title: 'Release config: sign the binaries',
      group: PullGroup.unavailable,
      checkSummary:
          'Checks unavailable: the credential is an SSH key, which cannot '
          'call the API',
      checks: const [],
    ),
  ],
};

/// The Pull requests place with its fixture data.
Widget _pullsPlace({StateKind? state}) => PullsPlace(
  groups: _pullGroups(),
  now: shellNow,
  state: state,
  onRetry: () {},
  actionsFor: (context, pull) => const PrActions(),
);

/// The environment designer, on its fixture template.
Widget _designer({StateKind? state}) => EnvironmentDesigner(
  model: EnvironmentModel.fixture(
    name: 'go-service',
    source: _settingsEnvSource,
    builds: const EnvironmentBuilds(
      versions: [
        EnvironmentVersion(
          n: 3,
          detail: 'marshal-ws/go-service:3',
          state: 'ok',
        ),
      ],
      poolSize: 2,
      poolIdle: 1,
      poolStarting: 0,
      coldMs: 24000,
      warmMs: 1800,
      sizeBytes: 734003200,
    ),
  ),
  state: state,
);

/// The `marshal fleet` commands as a fixture: a build that can add and
/// remove, which runs nothing. A screen fixture draws the state a command
/// leaves behind; it never runs one.
class _FixtureFleetProfiles implements FleetProfiles {
  const _FixtureFleetProfiles();

  @override
  bool get supported => true;

  @override
  Future<void> add(String name, String destination) async {}

  @override
  Future<void> remove(String name) async {}
}

/// The Hosts add form, open with the failure an add comes back with: the
/// fields are kept, and the host it names is not written.
Widget _hostsAdd() => Sheet(
  title: 'Add a host',
  actions: [Btn('Cancel', onTap: () {})],
  child: HostForm(
    model: HostsModel.fixture(
      shellHosts,
      profiles: const _FixtureFleetProfiles(),
    ),
    initialFailure: 'box is already in fleet.toml',
  ),
);

/// An SSH host whose tunnel is down: the detail says the destination, the
/// tunnel's state and what ssh last said (D7), and — with the daemon's own
/// answer — when the profile was enrolled, why it is not carrying traffic, and
/// what preview reach this device has (plan 2, task 2).
Widget _hostsDown() {
  final box = HostView(
    name: 'box',
    kind: HostKind.server,
    reach: HostReach.unreachable,
    lastContact: shellNow.subtract(const Duration(minutes: 4)),
    destination: 'me@box',
    tunnel: HostTunnel(
      state: 'down',
      lastError: 'Permission denied (publickey).',
      since: shellNow.subtract(const Duration(minutes: 4)),
    ),
  );
  return SingleChildScrollView(
    // The section always opens a detail in a sheet, which scrolls its body
    // (kit/sheet.dart): the fixture does the same, so a taller detail — the
    // enrollment, the reason and its remedy — is judged as it is presented.
    child: HostDetail(
      model: HostsModel.fixture(
        [shellHosts.first, box],
        profiles: const _FixtureFleetProfiles(),
        document: _hostsDocument,
      ),
      host: box,
      now: shellNow,
    ),
  );
}

/// The daemon's answer about the fixture's hosts: enrolled profiles, one whose
/// tunnel is refused, and a preview reach that names no public origin — the
/// states Settings › Hosts has to say something useful about.
final _hostsDocument = contract.HostList(
  hosts: [
    contract.DaemonHost(
      name: 'box',
      ssh: 'me@box',
      state: contract.HostState.hostDown,
      socket: '/home/u/.local/share/marshal/daemon/hosts/box.sock',
      since: shellNow
          .subtract(const Duration(minutes: 4))
          .millisecondsSinceEpoch,
      enrolledAt: shellNow
          .subtract(const Duration(days: 2))
          .millisecondsSinceEpoch,
      problem: const contract.HostProblem(
        kind: contract.HostProblemKind.hostProblemAuthentication,
        detail: 'Permission denied (publickey).',
        remedy:
            'Accept me@box\'s host key, and its login, for the home '
            'daemon\'s service account: `ssh -o BatchMode=yes me@box true` '
            'must succeed as that account.',
      ),
    ),
    contract.DaemonHost(
      name: 'studio',
      ssh: 'me@studio',
      state: contract.HostState.hostDown,
      socket: '/home/u/.local/share/marshal/daemon/hosts/studio.sock',
      since: shellNow
          .subtract(const Duration(minutes: 4))
          .millisecondsSinceEpoch,
      enrolledAt: shellNow
          .subtract(const Duration(hours: 3))
          .millisecondsSinceEpoch,
      problem: const contract.HostProblem(
        kind: contract.HostProblemKind.hostProblemDaemonDown,
        detail:
            'the daemon on me@studio is not answering; start it there '
            'with marshal daemon start',
        remedy:
            'Start marshal\'s daemon on me@studio as the account that runs '
            'it there, or run `marshal daemon start` on that machine.',
      ),
    ),
  ],
  preview: const contract.PreviewCapability(
    available: false,
    local: true,
    reason:
        'no public preview origin is configured, so a preview link would '
        'name a port this device cannot reach',
    action:
        'Set [daemon] preview_url to the origin your proxy publishes '
        'previews on.',
  ),
);

/// A host the daemon forwards to: the detail says where it is reached through,
/// and where to it (spec D23, one-daemon D10).
Widget _hostsRelayed() {
  final laptop = HostView(
    name: 'laptop',
    kind: HostKind.server,
    reach: HostReach.live,
    lastContact: shellNow,
    via: 'hub',
    destination: 'me@laptop',
  );
  return HostDetail(
    model: HostsModel.fixture([
      shellHosts.first,
      laptop,
    ], profiles: const _FixtureFleetProfiles()),
    host: laptop,
    now: shellNow,
  );
}

/// This device's preference store, in memory, which is where a host added by
/// its address lives (native apps D1).
class _MemoryPreferences implements PreferenceStore {
  final Map<String, String> _values = {};

  @override
  String? read(String key) => _values[key];

  @override
  void write(String key, String value) => _values[key] = value;
}

/// The address the fixture's own host is reached at: the daemon's published
/// `web_url`, a tailnet name no test resolves.
final _strixUrl = Uri.parse('https://strix.tailnet.ts.net');

/// A host the person added by its address (native apps D1): its detail says it
/// is reached over HTTPS at that address, and what this app can reach of it.
///
/// [reach] is the one the fleet reports: a host that answers, one that has
/// stopped, and one whose proxy asked for a browser sign-in this app cannot
/// give it (D2).
Widget _hostsUrl({HostReach reach = HostReach.live}) {
  final strix = HostView(
    name: 'strix',
    kind: HostKind.server,
    reach: reach,
    lastContact: reach == HostReach.live
        ? shellNow
        : shellNow.subtract(const Duration(minutes: 4)),
    url: _strixUrl,
  );
  final urls = UrlHosts(_MemoryPreferences())
    ..add(UrlHost(name: 'strix', url: _strixUrl));
  return SingleChildScrollView(
    // The section always opens a detail in a sheet, which scrolls its body
    // (kit/sheet.dart): the fixture does the same.
    child: HostDetail(
      model: HostsModel.fixture(
        [shellHosts.first, strix],
        urlHosts: urls,
        probeUrl: _fixtureProbe,
      ),
      host: strix,
      now: shellNow,
    ),
  );
}

/// What the fixture's addresses answer: a Marshal daemon, as the real read
/// would report it. Nothing is dialled — a fixture draws the state a read
/// leaves behind, and the read itself is tested against a real server.
Future<UrlHostAnswer> _fixtureProbe(Uri url) async =>
    const UrlHostAnswer.answered(version: '0.9.1', profile: 'default');

/// The add-by-address sheet (native apps D1), as a person sees it before an
/// address is read: the name, the address, and the two things they can do.
Widget _hostsAddUrl() => Sheet(
  title: 'Add a host by its address',
  actions: [Btn('Cancel', onTap: () {})],
  child: HostUrlForm(
    model: HostsModel.fixture(
      shellHosts,
      urlHosts: UrlHosts(_MemoryPreferences()),
      probeUrl: _fixtureProbe,
    ),
  ),
);

/// The add-by-address sheet after an address that wanted a browser sign-in: the
/// words the read returned, and the fields kept (D2).
Widget _hostsAddUrlSignIn() => Sheet(
  title: 'Add a host by its address',
  actions: [Btn('Cancel', onTap: () {})],
  child: HostUrlForm(
    model: HostsModel.fixture(
      shellHosts,
      urlHosts: UrlHosts(_MemoryPreferences()),
      probeUrl: (url) async => const UrlHostAnswer.failed(
        'this address asks for a browser sign-in, which this app cannot do '
        'yet (it sent the app to https://authentik.example.com/start)',
      ),
    ),
    initialFailure:
        'this address asks for a browser sign-in, which this app cannot do '
        'yet (it sent the app to https://authentik.example.com/start)',
  ),
);

/// One host's daemon update, as its detail draws it (durable-restart-drain
/// § Marshal Studio): the build it runs and has staged, where the operation
/// stands, who still holds it, and the two things a host that lets this Studio
/// act offers.
///
/// The facts come from the daemon's own document, read through the real client,
/// so the fixture cannot draw a panel the app could not.
Widget _hostsUpdate({
  required Map<String, dynamic> document,
  String name = 'box',
  HostReach reach = HostReach.live,
  bool offline = false,
}) {
  final box = HostView(
    name: name,
    kind: HostKind.server,
    reach: reach,
    lastContact: shellNow.subtract(const Duration(minutes: 1)),
    destination: 'me@$name',
  );
  final bridge = _UpdateBridge(document, offline: offline);
  final model = HostsModel.fixture(
    [shellHosts.first, box],
    profiles: const _FixtureFleetProfiles(),
    drainClient: (_) => BridgeClient(bridge),
    // A fixture never leaves a timer behind, so a pending operation's refresh
    // is scheduled and never fired (see the widget tests).
    drainTimer: (_, _) => _FixtureTimer(),
  );
  unawaited(model.observeDrain(name));
  return SingleChildScrollView(
    child: HostDetail(
      model: model,
      host: box,
      now: shellNow,
      onOpenWork: (_) {},
    ),
  );
}

/// One host's bridge, as the gallery scripts it: GET /api/daemon answers with
/// [document], and a read fails entirely when [offline].
class _UpdateBridge implements Transport {
  _UpdateBridge(this.document, {this.offline = false});

  final Map<String, dynamic> document;
  final bool offline;

  @override
  Future<Response> send(Request request) async {
    if (request.path != '/api/daemon') {
      return const Response(status: 200, body: '{"error":""}');
    }
    if (offline) {
      throw StateError('the host did not answer');
    }
    return Response(status: 200, body: jsonEncode(document));
  }

  @override
  Stream<String> lines(Request request) =>
      throw StateError('the daemon document opens no stream');
}

/// A timer that is never scheduled and never fires: a fixture's pending
/// operation schedules its refresh against this, so no test inherits one.
class _FixtureTimer implements Timer {
  @override
  bool get isActive => false;

  @override
  int get tick => 0;

  @override
  void cancel() {}
}

/// A drain status as one host reports it (contract.DrainStatus).
Map<String, dynamic> _drainDocument({
  String instance = 'daemon-box',
  List<String> capabilities = const [
    'durableRestartDrain',
    'studioDrainControl',
  ],
  String? operation = 'op-4711',
  int revision = 7,
  String phase = 'draining',
  String running = '1.8.2',
  String? staged = '1.9.0',
  String? kind,
  List<Map<String, dynamic>> blockers = const [],
  List<Map<String, dynamic>>? rolling,
  String? reason,
  String? action,
  Map<String, dynamic>? restart,
}) => {
  'version': running,
  'profile': 'local',
  'pid': 4711,
  'startedAt': shellNow
      .subtract(const Duration(hours: 3))
      .millisecondsSinceEpoch,
  'socket': '/home/u/.local/share/marshal/daemon/web.sock',
  'instanceId': instance,
  'capabilities': capabilities,
  'projects': <String>[],
  'pinned': <String>[],
  'children': <Object?>[],
  'hosts': <Object?>[],
  if (staged != null || operation != null)
    'drain': {
      'instanceId': instance,
      'operationId': ?operation,
      'revision': revision,
      'phase': phase,
      'running': {'id': 'pair-running', 'version': running},
      if (staged != null) 'target': {'id': 'pair-staged', 'version': staged},
      if (staged != null) 'staged': {'id': 'pair-staged', 'version': staged},
      'observedAt': shellNow
          .subtract(const Duration(minutes: 1))
          .millisecondsSinceEpoch,
      'reason': ?reason,
      'action': ?action,
      'kind': ?kind,
      if (blockers.isNotEmpty) 'blockers': blockers,
    },
  'restart': ?restart,
  'rolling': ?rolling,
};

/// One owner holding a restart (contract.DrainBlocker), with the session a
/// person can open on that host.
Map<String, dynamic> _updateBlocker({
  required String owner,
  required String name,
  String? work,
  int waiting = 0,
}) => {
  'owner': owner,
  'name': name,
  'generation': 2,
  'running': 0,
  'waiting': waiting,
  if (work != null)
    'work': {
      'instanceId': 'daemon-box',
      'projectId': 'proj-$owner',
      'kind': 'session',
      'id': work,
    },
};

/// A build staged with nothing asked for it yet: the host offers the restart.
Widget _hostsStaged() => _hostsUpdate(
  document: _drainDocument(operation: null, phase: '', blockers: const []),
);

/// A restart waiting on two project runs, though the fleet lists no running
/// agent: the daemon's blocker list is what says so.
Widget _hostsDraining() => _hostsUpdate(
  document: _drainDocument(
    blockers: [
      _updateBlocker(owner: 'alpha', name: 'alpha', work: 'sess-1', waiting: 2),
      _updateBlocker(owner: 'beta', name: 'beta', work: 'sess-2', waiting: 1),
    ],
  ),
);

/// A restart that is installing its gates: "Preparing to drain", and nothing
/// for the operator to answer yet.
Widget _hostsInstalling() => _hostsUpdate(
  document: _drainDocument(
    phase: 'installing',
    operation: 'op-4711',
    blockers: [_updateBlocker(owner: 'alpha', name: 'alpha', work: 'sess-1')],
  ),
);

/// A restart that failed to activate: the reason and the recovery the host
/// names, and nothing to press.
Widget _hostsUpdateFailed() => _hostsUpdate(
  document: _drainDocument(
    phase: 'failed',
    operation: 'op-4711',
    staged: null,
    reason: 'the new build exited before it opened its socket',
    action: 'marshal daemon recover --drain op-4711 --target pair-staged',
  ),
);

/// A host that stopped answering with an operation still pending: the last
/// confirmed facts are kept, and marked with their age.
Widget _hostsReconnecting() => _hostsUpdate(
  document: _drainDocument(blockers: const []),
  offline: true,
  reach: HostReach.unreachable,
);

/// An older daemon, which reports its restart through its own field: its
/// waiting reason is the one it writes.
Widget _hostsLegacy() => _hostsUpdate(
  document: _drainDocument(
    operation: null,
    phase: '',
    staged: null,
    capabilities: const [],
    restart: const {
      'reasons': ['the fleet is restarting after the turn in flight'],
      'waitingFor': 'agent-7',
      'refused': '',
    },
  ),
);

/// A host that drains durably without letting this Studio ask: the operator
/// runs the socket command there instead.
Widget _hostsReadOnly() => _hostsUpdate(
  document: _drainDocument(
    capabilities: const ['durableRestartDrain'],
    operation: null,
    phase: '',
    blockers: const [],
  ),
);

/// An update that is over: the durable outcome, and nothing left to press.
Widget _hostsActive() => _hostsUpdate(
  document: _drainDocument(
    phase: 'active',
    operation: 'op-4711',
    running: '1.9.0',
    staged: null,
    blockers: const [],
  ),
);

/// A build staged after an earlier update finished. The daemon reports the
/// settled operation and the newly staged pair independently, so the second
/// update is offered while the first one's outcome is still shown.
Widget _hostsStagedAfterUpdate() => _hostsUpdate(
  document: _drainDocument(
    phase: 'active',
    operation: 'op-4711',
    running: '1.9.0',
    staged: '2.0.0',
    blockers: const [],
  ),
);

/// A hand-over that has activated, with two agents still on the old build: the
/// daemon's rolling list (fast restart, R4 decision 5), headed by the build
/// they move to, each with what holds its roll back.
Widget _hostsRolling() => _hostsUpdate(
  document: _drainDocument(
    phase: 'active',
    operation: 'op-4711',
    running: '1.9.0',
    staged: '1.9.0',
    kind: 'handover',
    blockers: const [],
    rolling: const [
      {
        'agentId': 'agent-7',
        'projectRoot': '/home/u/projects/alpha',
        'build': '1.8.2',
        'waiting': 'a viewer is typing',
      },
      {
        'agentId': 'agent-9',
        'projectRoot': '/home/u/projects/beta',
        'build': '1.8.2',
        'waiting': 'a turn is running',
      },
    ],
  ),
);

/// One row of the ACP registry in each state a machine can be in (plan 3,
/// task 9): the two Marshal already has, the one a press would install, and
/// the four it cannot.
final _registryRows = [
  RegistryRow(
    id: 'goose',
    name: 'goose',
    version: '1.3.0',
    description: 'A local coding agent that runs on your own machine',
    authors: const ['Block'],
    repository: 'https://github.com/block/goose',
    license: 'Apache-2.0',
    licenseURL: 'https://www.apache.org/licenses/LICENSE-2.0',
    state: RegistryRowState.update,
    archive:
        'https://cdn.agentclientprotocol.com/agents/goose/1.3.0/'
        'goose-x86_64-unknown-linux-gnu.tar.gz',
    sha256:
        '9f2c4b1e8a7d6055c3b2a1908f7e6d5c4b3a2918f7e6d5c4b3a29180'
        'f7e6d5c',
    installed: '1.2.0',
    previous: '1.1.0',
    agent: 'goose',
  ),
  RegistryRow(
    id: 'opencode',
    name: 'OpenCode',
    version: '0.9.4',
    description: 'An agent that runs in your terminal',
    authors: const ['SST'],
    repository: 'https://github.com/sst/opencode',
    license: 'MIT',
    licenseURL: 'https://opensource.org/license/mit',
    state: RegistryRowState.installed,
    archive:
        'https://cdn.agentclientprotocol.com/agents/opencode/0.9.4/'
        'opencode-linux-x64.zip',
    sha256:
        '4d3c2b1a0f9e8d7c6b5a4938271605f4e3d2c1b0a9f8e7d6c5b4a392'
        '81706f5e4',
    installed: '0.9.4',
    agent: 'opencode',
  ),
  RegistryRow(
    id: 'gemini',
    name: 'Gemini CLI',
    version: '2026.11.0',
    description: 'Gemini, driven over the protocol',
    authors: const ['Google'],
    repository: 'https://github.com/google-gemini/gemini-cli',
    license: 'Apache-2.0',
    licenseURL: 'https://www.apache.org/licenses/LICENSE-2.0',
    state: RegistryRowState.installable,
    archive:
        'https://cdn.agentclientprotocol.com/agents/gemini/2026.11.0/'
        'gemini-cli-linux-x64.tar.gz',
    sha256:
        'ab12cd34ef56ab78cd90ef12ab34cd56ef78ab90cd12ef34ab56cd78'
        '90ef12ab',
  ),
  RegistryRow(
    id: 'amp',
    name: 'Amp',
    version: '0.4.1',
    description: 'A command an agent runs from',
    state: RegistryRowState.byHand,
    command: 'npx @sourcegraph/amp-acp',
  ),
  RegistryRow(
    id: 'zed',
    name: 'Zed agent',
    version: '0.31.0',
    description: 'An archive with no checksum listed for it',
    authors: const ['Zed Industries'],
    repository: 'https://github.com/zed-industries/zed',
    state: RegistryRowState.noChecksum,
    archive:
        'https://cdn.agentclientprotocol.com/agents/zed/0.31.0/'
        'zed-agent-linux-x64.tar.gz',
  ),
  RegistryRow(
    id: 'aider',
    name: 'Aider',
    version: '0.88.0',
    description: 'Built for another machine',
    repository: 'https://github.com/Aider-AI/aider',
    state: RegistryRowState.noBuild,
  ),
  RegistryRow(
    id: 'claude',
    name: 'Claude Code',
    version: '2.0.5',
    description: 'Claude, signed in with your own subscription',
    authors: const ['Anthropic'],
    repository: 'https://github.com/anthropics/claude-code',
    state: RegistryRowState.signsInItself,
  ),
];

/// The registry sheet (plan 3, task 9), with [state] naming the §7 state it is
/// pumped in and [selected] the row whose detail is open.
Widget _agentRegistry({
  StateKind? state,
  String? selected,
  RegistryInstall? install,
  bool fetched = true,
}) {
  final model = AgentRegistryModel.fixture(
    _registryRows,
    fetched: fetched,
    fetchedAt: fetched ? shellNow.subtract(const Duration(minutes: 4)) : null,
    platform: 'linux-x86_64',
    install: install,
  );
  if (selected != null) {
    model.select(_registryRows.firstWhere((row) => row.id == selected));
  }
  return agentRegistrySheet(
    model: model,
    host: 'this machine',
    state: state,
    now: () => shellNow,
  );
}

/// One install in its state, for the sheet case that draws it.
RegistryInstall _installIn(String state) => switch (state) {
  'downloading' => const RegistryInstall(
    id: 'gemini',
    version: '2026.11.0',
    state: 'downloading',
    received: 4404019,
    total: 12582912,
  ),
  'checking' => const RegistryInstall(
    id: 'gemini',
    version: '2026.11.0',
    state: 'checking',
    received: 12582912,
    total: 12582912,
  ),
  'unpacking' => const RegistryInstall(
    id: 'gemini',
    version: '2026.11.0',
    state: 'unpacking',
    received: 12582912,
    total: 12582912,
  ),
  'done' => const RegistryInstall(
    id: 'gemini',
    version: '2026.11.0',
    state: 'done',
    received: 12582912,
    total: 12582912,
    agent: 'gemini',
  ),
  'failed' => const RegistryInstall(
    id: 'gemini',
    version: '2026.11.0',
    state: 'failed',
    received: 1048576,
    total: 12582912,
    error: 'The checksum did not match the file that arrived.',
  ),
  _ => const RegistryInstall(
    id: 'gemini',
    version: '2026.11.0',
    state: 'cancelled',
    received: 1048576,
    total: 12582912,
  ),
};

/// What the Settings fixture says the Studio holds for the audit fixture's
/// ids, so a record is worded with a title rather than an id.
class _FixtureAuditTitles implements AuditTitles {
  const _FixtureAuditTitles();

  @override
  String? item(String id) => switch (id) {
    'w-1' => 'Factory reliability 2',
    'w-2' => 'Nightly mirror sweep',
    _ => null,
  };

  @override
  String? session(String id) => null;

  @override
  String? project(String root) => root == '/srv/widgets' ? 'widgets' : null;
}

/// What the audit fixture says changed on this host, newest first, with a
/// record from every surface the daemon records (who-did-what plan 3, task 2):
/// a person approving work over the web listener, the owner adding a host over
/// the socket, an MCP client calling a tool, a project added, and one refusal
/// that says why.
final _auditRecords = <contract.AuditRecord>[
  const contract.AuditRecord(
    ts: '2026-11-17T04:10:00Z',
    actor: contract.Actor(kind: 'person', name: 'alice'),
    surface: 'web',
    method: 'POST',
    route: 'POST /api/factory/items/{id}/commands',
    iDs: {'id': 'w-1'},
    item: 'w-1',
    kind: 'approve',
    status: 200,
  ),
  const contract.AuditRecord(
    ts: '2026-11-17T04:02:00Z',
    actor: contract.Actor(kind: 'owner'),
    surface: 'socket',
    method: 'POST',
    route: 'POST /api/hosts',
    iDs: {'name': 'neararc'},
    status: 200,
  ),
  const contract.AuditRecord(
    ts: '2026-11-17T03:55:00Z',
    actor: contract.Actor(kind: 'client', name: 'neararc-cli'),
    surface: 'mcp',
    method: 'POST',
    route: 'POST /mcp',
    tool: 'marshal_work_item',
    status: 200,
  ),
  const contract.AuditRecord(
    ts: '2026-11-17T03:40:00Z',
    actor: contract.Actor(kind: 'person', name: 'bob'),
    surface: 'web',
    method: 'POST',
    route: 'POST /api/factory/items/{id}/commands',
    iDs: {'id': 'w-2'},
    item: 'w-2',
    kind: 'merge_pr',
    status: 409,
    reason: 'the item is not ready to merge',
  ),
  const contract.AuditRecord(
    ts: '2026-11-17T03:20:00Z',
    actor: contract.Actor(kind: 'person', name: 'alice'),
    surface: 'web',
    method: 'POST',
    route: 'POST /api/projects',
    project: '/srv/widgets',
    status: 201,
  ),
  // A settings write whose changed fields are on the allowlist: each carries
  // its new value (D8).
  const contract.AuditRecord(
    ts: '2026-11-17T03:05:00Z',
    actor: contract.Actor(kind: 'person', name: 'alice'),
    surface: 'web',
    method: 'PUT',
    route: 'PUT /api/factory/host-settings',
    changes: [
      contract.AuditChange(field: 'lanes', value: '16'),
      contract.AuditChange(field: 'checkoutGrace', value: '5m'),
    ],
    status: 200,
  ),
  // A settings write whose changed fields are not on the allowlist: the field's
  // name alone is recorded (D8).
  const contract.AuditRecord(
    ts: '2026-11-17T03:04:00Z',
    actor: contract.Actor(kind: 'person', name: 'bob'),
    surface: 'web',
    method: 'PUT',
    route: 'PUT /api/factory/host-settings',
    changes: [
      contract.AuditChange(field: 'maxRounds'),
      contract.AuditChange(field: 'attempts'),
    ],
    status: 200,
  ),
];

/// A log whose newest record is a refusal the transport answered 200: a
/// JSON-RPC tool call on `/mcp` that carried an error. It renders with the
/// refusal marker and its reason, which a status threshold alone would miss.
final _auditRefusedRecords = <contract.AuditRecord>[
  const contract.AuditRecord(
    ts: '2026-11-17T04:20:00Z',
    actor: contract.Actor(kind: 'client', name: 'neararc-cli'),
    surface: 'mcp',
    method: 'POST',
    route: 'POST /mcp',
    tool: 'marshal_merge',
    status: 200,
    reason: 'the item is not a draft',
  ),
  ..._auditRecords,
];

/// The plan readings the Connections, Usage and Floor fixtures draw (usage UI
/// design §2.6).
///
/// Three shapes the readers actually report: a legacy Ollama plan (two windows
/// and no balance), a current one (a balance out of an allowance, and the month
/// window it is spent from), and Codex's two windows. Every reading is taken
/// four minutes ago, so it is old enough to show its age and too fresh to be
/// stale.
String _planTime(DateTime at) => at.toUtc().toIso8601String();

List<HostPlanUsage> _planHosts({bool stale = false}) => [
  HostPlanUsage(
    host: 'local',
    answer: contract.ProviderUsageAnswer(
      providers: [
        contract.ProviderUsage(
          provider: 'ollama-cloud',
          observedAt: _planTime(
            shellNow.subtract(Duration(minutes: stale ? 12 : 4)),
          ),
          source: 'poll',
          windows: [
            contract.UsageWindow(
              label: '5 hours',
              used: .72,
              resetAt: _planTime(
                shellNow.add(const Duration(hours: 2, minutes: 18)),
              ),
            ),
            contract.UsageWindow(
              label: 'week',
              used: .31,
              resetAt: _planTime(shellNow.add(const Duration(days: 3))),
            ),
          ],
        ),
        contract.ProviderUsage(
          provider: 'ollama-cloud-pro',
          plan: 'pro',
          observedAt: _planTime(shellNow.subtract(const Duration(minutes: 4))),
          source: 'poll',
          windows: [
            contract.UsageWindow(
              label: 'month',
              used: .275,
              resetAt: _planTime(shellNow.add(const Duration(days: 19))),
            ),
          ],
          balances: [
            contract.UsageBalance(
              label: 'included',
              remaining: 72.5,
              allowance: 100,
              currency: 'USD',
            ),
            contract.UsageBalance(
              label: 'purchased',
              remaining: 25,
              currency: 'USD',
            ),
          ],
        ),
        contract.ProviderUsage(
          provider: 'chatgpt',
          plan: 'plus',
          observedAt: _planTime(shellNow.subtract(const Duration(minutes: 2))),
          source: 'response',
          windows: [
            contract.UsageWindow(
              label: '5 hours',
              used: .94,
              resetAt: _planTime(shellNow.add(const Duration(minutes: 41))),
            ),
            contract.UsageWindow(
              label: 'week',
              used: .5,
              resetAt: _planTime(shellNow.add(const Duration(days: 2))),
            ),
          ],
        ),
        contract.ProviderUsage(
          provider: 'agent:claude',
          plan: 'pro',
          observedAt: _planTime(shellNow.subtract(const Duration(minutes: 3))),
          source: 'poll',
          windows: [
            contract.UsageWindow(
              label: '5 hours',
              used: .48,
              resetAt: _planTime(shellNow.add(const Duration(hours: 7))),
            ),
            contract.UsageWindow(
              label: 'week',
              used: .341,
              resetAt: _planTime(shellNow.add(const Duration(days: 3))),
            ),
          ],
        ),
      ],
    ),
  ),
];

/// The plan readings as the sections hold them, with the clock pinned to
/// [shellNow] so an age and a reset read the same on every run.
ProviderUsageModel _plans() =>
    ProviderUsageModel.fixture(hosts: _planHosts(), now: () => shellNow);

/// The readings at the edges the design names, for the screen cases that draw
/// them: one old enough to be stale, one whose last attempt failed while its
/// numbers stand, a provider that reports nothing at all (which draws nothing),
/// and a plan name long enough to test the header's pill where it is narrowest.
///
/// [stale] is false for the state cases: a stale marker is a `StateMessage` of
/// its own, and states_test allows a case to show only the state it is
/// registered for. The stale rendering is drawn by the `ready` case, which is
/// the one every gauntlet pumps first.
ProviderUsageModel _edgePlans({bool stale = true}) =>
    ProviderUsageModel.fixture(
      hosts: [
        HostPlanUsage(
          host: 'local',
          answer: contract.ProviderUsageAnswer(
            providers: [
              contract.ProviderUsage(
                provider: 'ollama-cloud',
                observedAt: _planTime(
                  shellNow.subtract(Duration(minutes: stale ? 12 : 4)),
                ),
                source: 'poll',
                windows: [
                  contract.UsageWindow(
                    label: '5 hours',
                    used: .72,
                    resetAt: _planTime(shellNow.add(const Duration(hours: 2))),
                  ),
                ],
              ),
              contract.ProviderUsage(
                provider: 'chatgpt',
                plan: 'plus',
                observedAt: _planTime(
                  shellNow.subtract(const Duration(minutes: 2)),
                ),
                source: 'response',
                windows: [
                  contract.UsageWindow(
                    label: '5 hours',
                    used: .94,
                    resetAt: _planTime(
                      shellNow.add(const Duration(minutes: 41)),
                    ),
                  ),
                ],
                error:
                    'the balance endpoint answered 429: you have reached your session '
                    'usage limit',
              ),
              // A provider the bridge names and reports nothing about, and which the
              // local host has a row for: it must draw no meter at all.
              contract.ProviderUsage(
                provider: 'local',
                observedAt: _planTime(
                  shellNow.subtract(const Duration(minutes: 1)),
                ),
                source: 'poll',
              ),
              contract.ProviderUsage(
                provider: 'ollama-cloud-pro',
                plan: 'a plan name long enough that it has to be cut where it is drawn',
                observedAt: _planTime(
                  shellNow.subtract(const Duration(minutes: 3)),
                ),
                source: 'poll',
                windows: [
                  contract.UsageWindow(
                    label: 'month',
                    used: .34,
                    resetAt: _planTime(shellNow.add(const Duration(days: 19))),
                  ),
                ],
                balances: [
                  contract.UsageBalance(
                    label: 'included',
                    remaining: 66,
                    allowance: 100,
                    currency: 'USD',
                  ),
                ],
              ),
            ],
          ),
        ),
      ],
      now: () => shellNow,
    );

/// Today's share used: the panel offers the two ways on.
contract.ProviderDay _shareUsedDay() => shareDayFixture(
  used: true,
  today: .15,
  room: .15,
  share: .15,
  later: .12,
  daysLeft: 5,
);

/// A share added: today has twice its share, and about 11% a day is left.
contract.ProviderDay _shareAddedDay() => shareDayFixture(
  used: false,
  today: .15,
  room: .30,
  share: .15,
  added: 1,
  later: .11,
  daysLeft: 6,
);

/// The last day before the reset: no share at all, and nothing to ignore.
contract.ProviderDay _shareLastDay() => shareDayFixture(
  used: false,
  today: .10,
  room: .10,
  share: .10,
  later: 0,
  daysLeft: 1,
);

/// The *Inference* panel on its own, with the readings a case holds.
Widget _inferencePanel({StateKind? state, contract.ProviderDay? day}) {
  final model = inferenceFixture(
    shellNow,
    plans: day == null ? null : inferencePlans(shellNow, day: day),
  );
  final providers = [
    for (final p in model.providers)
      if (p.inUse)
        providerReading(
          p,
          shellNow,
          actions: shareActions(p, shellNow, onChoose: (_) {}),
        ),
  ];
  final panel = switch (state) {
    StateKind.loading => const InferencePanel(loading: true),
    StateKind.empty => const InferencePanel(),
    StateKind.stale => InferencePanel(providers: providers, staleAge: '12m'),
    StateKind.error => InferencePanel(
      error: 'the host did not answer',
      onRetry: () {},
    ),
    // A host that does not answer, or refuses the page, takes the whole
    // place with it, so these draw the kit's message in the panel's frame.
    StateKind.unavailable => const SizedBox(
      width: Layout.inference,
      child: Box(child: StateMessage.unavailable(host: 'local')),
    ),
    StateKind.unauthorized => const SizedBox(
      width: Layout.inference,
      child: Box(child: StateMessage.unauthorized(host: 'local')),
    ),
    _ => InferencePanel(
      providers: providers,
      unused: const [('Opencode go', '82% of the month')],
      updated: model.updatedWords,
      onAllUsage: () {},
      onOrder: () {},
    ),
  };
  return Align(
    alignment: Alignment.topRight,
    child: SingleChildScrollView(
      padding: const EdgeInsets.all(Space.s16),
      child: panel,
    ),
  );
}

/// The Settings place, with the sections this build has and the rest planned.
/// [section] is the index in the design's order: 0 Hosts … 9 General.
///
/// [plans] is the plan-usage readings the Connections and Usage sections draw
/// (usage UI design §2.6): null is a build with no plan reader, which must
/// draw no meter at all.

/// An agent's detail opened on its first frame, so a registered case renders
/// the sheet in one of its states: signed in, not signed in, or a sign-in
/// owned by someone else.
class _OpenedAgentDetail extends StatefulWidget {
  const _OpenedAgentDetail({
    required this.model,
    required this.row,
    this.result,
  });

  final AgentsModel model;
  final AgentRow row;
  final AgentTest? result;

  @override
  State<_OpenedAgentDetail> createState() => _OpenedAgentDetailState();
}

class _OpenedAgentDetailState extends State<_OpenedAgentDetail> {
  bool _opened = false;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || _opened) return;
      _opened = true;
      openAgentDetail(context, widget.model, widget.row);
      final result = widget.result;
      if (result != null) widget.model.seedResult(result);
    });
  }

  @override
  Widget build(BuildContext context) => AgentsSection(model: widget.model);
}

AgentRow _antigravityDetailRow({bool ownedByOther = false}) => AgentRow(
  kind: AgentRowKind.configured,
  id: 'antigravity',
  title: 'Antigravity',
  description: 'agy acp',
  value: 'Ready',
  commandLine: 'agy acp',
  askMode: 'default',
  actMode: 'default',
  signIn: 'agy acp --login',
  keys: const [],
  ownSignIn: true,
  personal: true,
  ownerOnly: ownedByOther,
  person: ownedByOther ? 'sam@example.com' : '',
);

Widget _agentDetailScreen(String which, {StateKind? state}) {
  final owned = which == 'owned by someone else';
  final row = _antigravityDetailRow(ownedByOther: owned);
  final result = which == 'not signed in'
      ? const AgentTest(
          name: 'Antigravity',
          version: '1.6.4',
          modes: [('default', 'Default'), ('auto', 'Auto')],
          needsSignIn: true,
          error: 'Run agy acp --login and sign in first.',
        )
      : const AgentTest(
          name: 'Antigravity',
          version: '1.6.4',
          programPath: '/usr/local/bin/agy',
          modes: [('default', 'Default'), ('auto', 'Auto')],
        );
  final model = AgentsModel.fixture([row], result: result);
  if (state != null) {
    return SingleChildScrollView(
      padding: const EdgeInsets.all(Space.s20),
      child: AgentsSection(model: model, state: state),
    );
  }
  return SingleChildScrollView(
    padding: const EdgeInsets.all(Space.s20),
    child: _OpenedAgentDetail(model: model, row: row, result: result),
  );
}

Widget _settings({
  int section = 0,
  StateKind? state,
  ProviderUsageModel? plans,
  contract.CallerIdentity? identity = _signedInAsAlice,
  AuditLogModel? auditLog,
  ModelsConfig modelsConfig = _settingsModels,
  FactoryReviewStatsModel? reviewStats,
  int inferenceTab = 0,
  AgentAccountsModel? accounts,
  InferenceRouting? routing,
  List<contract.FactoryPoolChoice>? choices,
  OrderSide? side,
  Map<String, contract.ExternalAgent> externalAgents = const {},
  NetworkModel? networkModel,
}) {
  final inference = inferenceFixture(shellNow, plans: plans, choices: choices);
  inference.tab.value = inferenceTab;
  final preferences = GeneralPreferences();
  final hosts = HostsModel.fixture(
    [
      HostView(
        name: 'local',
        kind: HostKind.local,
        reach: HostReach.live,
        lastContact: shellNow,
      ),
      HostView(
        name: 'studio',
        kind: HostKind.server,
        reach: HostReach.unreachable,
        lastContact: shellNow.subtract(const Duration(minutes: 4)),
        destination: 'me@studio',
      ),
    ],
    profiles: const _FixtureFleetProfiles(),
    document: _hostsDocument,
  );
  final general = GeneralModel.fixture(
    preferences: preferences,
    // The mode row (native apps D3): a desktop chose a mode, so the row is
    // drawn, and the state below is the one in force.
    mode: AppModeStore(_MemoryPreferences())..choose(AppMode.runHere),
    keyboard: [for (final key in threadKeys) (key.key, key.description)],
    daemon: _daemonInfo,
    now: () => shellNow,
  );
  // The lanes this host runs, against the eight agent slots it has, and the
  // provider pool and caps the pilot host configures (factory provider pools
  // design).
  final factoryLanes = FactorySettingsModel.fixture(
    lanes: 3,
    slotLimit: 8,
    providerPools: const [
      FactoryProviderPool(
        name: 'pilot',
        routes: [
          FactoryProviderPoolRoute(
            model: 'openscale/deepseek/deepseek-v4.1-flash',
            thinking: 'high',
          ),
          FactoryProviderPoolRoute(
            model: 'ollama-cloud/deepseek-v4.1-flash:1214',
          ),
        ],
      ),
    ],
    providerBudgets: const {
      'openscale': FactoryProviderBudget(
        turns: 8,
        requests: 8,
        capacityErrorCodes: ['plan_slots_busy'],
      ),
      'ollama-cloud': FactoryProviderBudget(turns: 4),
    },
  );
  final connections = ConnectionsModel.fixture(
    signIns: const {
      'chatgpt': ProviderSignIn(state: 'in', kept: 'file', plan: 'plus'),
    },
    repos: const [
      Repo(
        id: 'acme-widgets',
        url: 'github.com/acme/widgets',
        branch: 'main',
        credRef: 'deploy',
        ownerID: 'owner-1',
        forge: 'github',
      ),
      // A Forgejo instance that answers: the report says what it offers.
      Repo(
        id: 'acme-gitea-widgets',
        url: 'https://git.example.com/acme/widgets.git',
        apiBase: 'https://git.example.com/api/v1',
        credRef: 'deploy',
        ownerID: 'owner-1',
        forge: 'forgejo',
      ),
      // A Gitea instance missing an operation the factory needs.
      Repo(
        id: 'neararc-app',
        url: 'https://code.neararc.example/app.git',
        apiBase: 'https://code.neararc.example/api/v1',
        credRef: 'deploy',
        ownerID: 'owner-1',
        forge: 'gitea',
      ),
      // One that cannot push yet, so the section draws what needs the person.
      Repo(
        id: 'acme-internal-tools-with-a-long-name',
        url: 'github.com/acme/internal-tools',
        ownerID: 'owner-1',
        forge: 'github',
      ),
      // A self-hosted forge with no credential: it cannot be asked at all.
      Repo(
        id: 'mirror-only',
        url: 'https://git.example.com/acme/mirror.git',
        apiBase: 'https://git.example.com/api/v1',
        ownerID: 'owner-1',
        forge: 'gitea',
      ),
    ],
    credentials: const [
      Credential(
        id: 'deploy',
        kind: 'ssh',
        keyPath: '/home/u/.ssh/id_ed25519',
        set: true,
      ),
    ],
    models: _connectionsModels(),
    capabilities: const {
      'acme-gitea-widgets': ForgeCapabilityReport(
        forge: 'forgejo',
        product: 'Forgejo',
        version: '9.0.1',
        operations: [
          ForgeOperation(name: 'observe CI', supported: true, required: true),
          ForgeOperation(name: 'CI logs', supported: true, required: false),
          ForgeOperation(name: 'find', supported: true, required: true),
          ForgeOperation(name: 'read', supported: true, required: true),
          ForgeOperation(name: 'draft', supported: true, required: true),
          ForgeOperation(
            name: 'merge with head guard',
            supported: true,
            required: true,
          ),
        ],
      ),
      'neararc-app': ForgeCapabilityReport(
        forge: 'gitea',
        product: 'Gitea',
        version: '1.26.4',
        operations: [
          ForgeOperation(name: 'observe CI', supported: true, required: true),
          ForgeOperation(name: 'find', supported: true, required: true),
          ForgeOperation(name: 'read', supported: true, required: true),
          ForgeOperation(name: 'draft', supported: true, required: true),
          ForgeOperation(
            name: 'merge with head guard',
            supported: false,
            required: true,
            reason: 'merge is disabled on this instance',
          ),
        ],
      ),
      'mirror-only': ForgeCapabilityReport(
        forge: 'gitea',
        error: 'gitea credential unavailable',
      ),
    },
    usage: plans,
  );
  final models = ModelsModel.fixture(modelsConfig);
  final environments = EnvironmentsModel.fixture(
    items: const [
      EnvListItem(
        source: 'studio',
        name: 'go-service',
        published: 3,
        pool: 2,
        usage: 4,
        draftChanges: true,
      ),
    ],
    loaded: const {'go-service': _settingsEnvLoaded},
  );
  final usage = usageFixture(shellNow);
  // What changed on this host, from every surface (who-did-what plan 3, task
  // 2): a person approving work over the web listener, the owner adding a host
  // over the socket, an MCP client calling a tool, a project added, and one
  // refusal that says why.
  final audit =
      auditLog ??
      AuditLogModel.fixture(
        records: _auditRecords,
        titles: const _FixtureAuditTitles(),
        now: () => shellNow,
      );
  final notifications = NotificationsModel.fixture(
    webhooks: const [
      NotifyWebhook(
        id: 'wh-1',
        url: 'https://hooks.example.com/marshal',
        secretRef: 'vault:notify/signing',
        events: ['needs_you', 'run_finished'],
      ),
      NotifyWebhook(
        id: 'wh-2',
        url: 'https://hooks.example.com/second',
        events: ['budget'],
      ),
      // A destination someone unticked every event from: its row has to say
      // that it receives nothing.
      NotifyWebhook(
        id: 'wh-3',
        url: 'https://hooks.example.com/silent',
        events: [],
      ),
    ],
    secretRefs: const ['vault:notify/signing'],
    test: const NotifyTestResult(
      sent: 2,
      id: 'test-1',
      at: 1763352800000,
      targets: [
        NotifyTestTarget(
          webhookID: 'wh-1',
          state: NotifyTestState.notifyTestAccepted,
        ),
        NotifyTestTarget(
          webhookID: 'wh-2',
          state: NotifyTestState.notifyTestFailed,
          detail: 'the receiver answered 502',
        ),
      ],
    ),
  );
  final access = AccessModel.fixture(
    viaWebListener: true,
    links: const [
      StatusLink(
        id: 'sl-1',
        agentID: 'a-1',
        createdAt: '2026-11-17T03:00:00Z',
        expiresAt: '2026-11-18T03:00:00Z',
      ),
    ],
    identity: identity,
    now: () => shellNow,
  );
  final secrets = SecretsModel.fixture(
    status: const SecretsStatus(backend: 'local', healthy: true),
    refs: const ['vault:forge/github-token'],
    credentials: const [
      Credential(
        id: 'deploy',
        kind: 'vault',
        ref: 'vault:forge/github-token',
        set: true,
      ),
    ],
  );
  // Settings › Agents: one agent of each kind, a problem on one row, a long
  // command that has to ellipsize, and an agent that keeps no key.
  final agents = AgentsModel.fixture(const [
    AgentRow(
      kind: AgentRowKind.configured,
      id: 'claude',
      title: 'Claude Agent',
      description: 'claude-agent-acp',
      value: 'Ready',
      commandLine: 'claude-agent-acp',
      program: 'claude',
      programEnv: 'CLAUDE_CODE_EXECUTABLE',
      askMode: 'default',
      actMode: 'default',
      signIn: 'claude',
      keys: [],
      ownSignIn: true,
    ),
    AgentRow(
      kind: AgentRowKind.configured,
      id: 'gemini',
      title: 'Gemini CLI',
      description:
          'The agent answered with a version this build cannot speak: '
          '2026.11.0-preview.3',
      value: 'Needs attention',
      commandLine:
          'gemini --acp --experimental-acp-server --log-file '
          '/home/u/.local/state/marshal/logs/gemini-acp.log',
      envPass: 'GEMINI_API_KEY HTTPS_PROXY',
      askMode: 'plan',
      actMode: 'default',
      signIn: 'gemini',
      problem:
          'The agent answered with a version this build cannot speak: '
          '2026.11.0-preview.3',
      envNames: ['GEMINI_API_KEY', 'HTTPS_PROXY'],
      secrets: ['GEMINI_API_KEY'],
      keys: ['GEMINI_API_KEY'],
    ),
    AgentRow(
      kind: AgentRowKind.detected,
      id: 'codex',
      title: 'Codex',
      description: 'codex-acp',
      value: 'Found',
      commandLine: 'codex-acp',
      askMode: 'default',
      actMode: 'default',
      signIn: 'codex',
      docs: 'https://github.com/openai/codex',
    ),
    AgentRow(
      kind: AgentRowKind.detected,
      id: 'opencode',
      title: 'OpenCode',
      description: 'Missing opencode',
      value: 'Not installed',
      commandLine: 'opencode acp',
      askMode: 'plan',
      actMode: 'build',
      signIn: 'opencode auth login',
      docs: 'https://github.com/sst/opencode',
      installed: false,
    ),
    AgentRow(
      kind: AgentRowKind.project,
      id: '/home/u/marshal',
      title: 'marshal',
      description: '/home/u/marshal',
      value: 'Allowed',
    ),
  ]);
  final network =
      networkModel ??
      NetworkModel.fixture(
        hosts: const [
          NetHostRow(
            workspace: 'go-service',
            agentID: 'a-1',
            host: 'proxy.golang.org',
            rule: 'allowlisted',
            requests: 42,
            blocked: 0,
            bytesUp: 1024,
            bytesDown: 65536,
            lastSeen: 1763352800000,
            decision: 'allow',
          ),
          NetHostRow(
            host: 'registry.npmjs.org',
            rule: 'blocked',
            requests: 7,
            blocked: 7,
            bytesUp: 0,
            bytesDown: 0,
            lastSeen: 1763352400000,
            decision: 'block',
          ),
        ],
        environments: const ['go-service'],
        agents: const ['a-1'],
        now: () => shellNow,
      );
  return SettingsPlace(
    preferences: preferences,
    index: section,
    state: state,
    sections: {
      SettingsSectionKind.hosts: (state) =>
          HostsSection(model: hosts, state: state, now: shellNow),
      SettingsSectionKind.environments: (state) => EnvironmentsSection(
        model: environments,
        state: state,
        designer: (row) => EnvironmentDesigner(
          model: EnvironmentModel.fixture(
            name: row.name,
            source: _settingsEnvSource,
            builds: const EnvironmentBuilds(
              versions: [
                EnvironmentVersion(
                  n: 3,
                  detail: 'marshal-ws/go-service:3',
                  state: 'ok',
                ),
              ],
              poolSize: 2,
              poolIdle: 1,
              poolStarting: 0,
              coldMs: 24000,
              warmMs: 1800,
              sizeBytes: 734003200,
            ),
          ),
        ),
      ),
      SettingsSectionKind.connections: (state) =>
          ConnectionsSection(model: connections, state: state),
      SettingsSectionKind.models: (state) => ModelsSection(
        model: models,
        state: state,
        host: 'local',
        onAddProvider: (context) async {},
      ),
      SettingsSectionKind.agents: (state) => AgentsSection(
        model: agents,
        accounts: accounts,
        machine: accounts == null ? 'this machine' : 'strix',
        state: state,
        registry: AgentRegistryModel.fixture(
          _registryRows,
          fetchedAt: shellNow.subtract(const Duration(minutes: 4)),
          platform: 'linux-x86_64',
        ),
      ),
      SettingsSectionKind.secrets: (state) =>
          SecretsSection(model: secrets, state: state),
      SettingsSectionKind.network: (state) =>
          NetworkSection(model: network, state: state),
      SettingsSectionKind.inference: (state) => InferenceSection(
        model: inference,
        usage: usage,
        order: orderFixture(
          routing: routing,
          agents: externalAgents,
          side: side,
        ),
        host: 'local',
        state: state,
      ),
      SettingsSectionKind.notifications: (state) =>
          NotificationsSection(model: notifications, state: state),
      SettingsSectionKind.access: (state) =>
          AccessSection(model: access, state: state),
      SettingsSectionKind.factory: (state) => FactorySection(
        model: factoryLanes,
        state: state,
        reviewStats: reviewStats,
        disk: DiskModel.fixture(status: _settingsDisk),
      ),
      SettingsSectionKind.audit: (state) =>
          AuditSection(model: audit, state: state),
      SettingsSectionKind.general: (state) =>
          GeneralSection(model: general, state: state),
    },
  );
}

const _settingsDisk = DiskStatus(
  repos: 734003200,
  work: 209715200,
  total: 943718400,
  measuredAt: '2026-11-17T04:00:00Z',
  budgetMB: 4096,
  factoryLive: 419430400,
  factoryAwaiting: 104857600,
  floor: 5368709120,
  free: 21474836480,
  freeKnown: true,
);

/// The source the Settings fixture's designer shows: two layers and a setup
/// command, so the panel has facts to report.
const _settingsEnvSource = '''[workspace]
name = "go-service"
base = "ubuntu:24.04"
toolchains = ["go@1.24"]

[packages]
go = ["golang.org/x/tools/gopls@latest"]

[network]
mode = "allowlist"

[setup]
run = "go mod download"
''';

/// One template's parsed document, as the Environments fixture shows it.
const _settingsEnvLoaded = EnvLoaded(
  source: '[workspace]\nname = "go-service"\nbase = "ubuntu:24.04"\n',
  version: 0,
  doc: EnvDoc(
    workspace: EnvWorkspace(
      name: 'go-service',
      base: 'ubuntu:24.04',
      toolchains: ['go@1.24'],
    ),
    packages: EnvPackages(),
    network: EnvNetwork(mode: 'allowlist'),
    resources: EnvResources(),
    policy: EnvPolicy(),
    setup: EnvSetup(),
  ),
  sections: [],
  diagnostics: [],
  meta: EnvMeta(
    name: 'go-service',
    ownerID: 'owner-1',
    createdAt: '2026-11-16T09:00:00Z',
    published: 3,
    pool: 2,
    versions: [],
  ),
);

/// The global models config the Settings fixtures show.
const _settingsModels = ModelsConfig(
  providers: {
    'local': ProviderView(
      type: 'ollama',
      baseURL: 'http://127.0.0.1:11434',
      toolCalling: true,
      hasKey: false,
      keySource: 'none',
    ),
  },
  models: ModelSlots(
    default_: 'local/qwen3-coder',
    fast: 'local/qwen3-small',
    embedding: 'local/nomic-embed',
  ),
  overrides: {
    'local/qwen3-coder': ModelOverride(contextWindow: 131072, thinking: 'high'),
  },
  discovered: {
    'local': [
      DiscoveredModel(
        id: 'qwen3-coder',
        contextWindow: 131072,
        maxOutputTokens: 8192,
        thinkingLevels: ['low', 'high'],
      ),
    ],
  },
  customAgents: [],
  budgets: Budgets(
    dailyUSD: 5,
    perAgentUSD: 2,
    onDailyCap: 'warn',
    onAgentCap: 'block',
  ),
);

/// The Connections fixture adds one subscription provider to the local one,
/// so the row actions and facts are drawn.
ModelsConfig _connectionsModels() => ModelsConfig(
  providers: {
    ..._settingsModels.providers,
    'chatgpt': const ProviderView(
      type: 'openai_codex',
      baseURL: 'https://chatgpt.com/backend-api',
      toolCalling: true,
      template: 'openai-codex',
      auth: 'oauth',
      hasKey: false,
      keySource: 'none',
    ),
  },
  models: _settingsModels.models,
  overrides: _settingsModels.overrides,
  discovered: _settingsModels.discovered,
  customAgents: _settingsModels.customAgents,
  budgets: _settingsModels.budgets,
);

/// The global models config with no provider at all: the first-run Models
/// state, where the empty slots still make rows and Add provider is offered.
const _settingsNoProvider = ModelsConfig(
  providers: {},
  models: ModelSlots(),
  overrides: {},
  discovered: {},
  customAgents: [],
  budgets: Budgets(
    dailyUSD: 0,
    perAgentUSD: 0,
    onDailyCap: 'warn',
    onAgentCap: 'warn',
  ),
);

/// The daemon document General's fixture reports.
final _daemonInfo = DaemonInfo(
  version: '1.4.0',
  profile: 'local',
  pid: 4821,
  startedAt: shellNow
      .subtract(const Duration(hours: 3, minutes: 12))
      .millisecondsSinceEpoch,
  socket: '/home/u/.local/state/marshal/daemon.sock',
  projects: const ['/home/u/marshal'],
  pinned: const ['/home/u/widgets'],
  children: const [],
  hosts: const [],
);

/// The first-run question (native apps D3, task 2): the two ways in, drawn as a
/// person sees them before anything is chosen.
///
/// [failure] is the words a URL that failed the check comes back with, which is
/// the state a fixture pins: the fields are kept and the reason sits under
/// them.
Widget _firstRun({StateKind? state, String? failure}) => FirstRunScreen(
  onRunHere: () async {},
  onConnect: (name, address) async => failure == null
      ? const FirstRunAnswer.answered(version: '0.9.1')
      : FirstRunAnswer.failed(failure),
  state: state,
  initialFailure: failure,
);

/// Who the daemon attributes this caller to, as the three states read
/// (who-did-what D2): the proxy named someone and is believed, no identity
/// header is configured, and one is configured but not trusted here.
const _signedInAsAlice = contract.CallerIdentity(
  actor: contract.Actor(kind: 'person', name: 'alice'),
  configured: true,
  trusted: true,
);

const _noIdentityConfigured = contract.CallerIdentity(
  actor: contract.Actor(kind: 'unidentified'),
  configured: false,
  trusted: false,
  reason: 'no identity header is configured ([daemon] web_identity_header)',
);

const _identityNotTrusted = contract.CallerIdentity(
  actor: contract.Actor(kind: 'unidentified'),
  configured: true,
  trusted: false,
  reason:
      'the web listener is a loopback address and no proxy secret is set '
      '([daemon] web_proxy_secret)',
);

/// A loopback listener whose identity header is Tailscale's, with no proxy
/// secret: the listener cannot trust it, so Access suggests the unix web
/// listener tailscale serve can publish (who-did-what D9).
const _tailscaleNotTrusted = contract.CallerIdentity(
  actor: contract.Actor(kind: 'unidentified'),
  configured: true,
  trusted: false,
  reason:
      'the web listener is a loopback address and no proxy secret is set '
      '([daemon] web_proxy_secret)',
  header: 'Tailscale-User-Login',
);

/// The registry of screens. F0 has one, the gallery; each later phase adds
/// its screens here with fixture data, and `tooltips_test.dart`,
/// `states_test.dart` and `overflow_test.dart` then hold them to the design
/// system without being edited.
final screens = <ScreenCase>[
  ScreenCase(
    name: 'threads · list',
    ready: () => talkListScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => talkListScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · watch open',
    ready: () => talkListScreen(watchOpen: true),
    states: {
      for (final kind in requiredStates)
        kind: () => talkListScreen(state: kind, watchOpen: true),
    },
  ),
  ScreenCase(
    name: 'threads · watch answered',
    ready: () => talkListScreen(watchOpen: true, answered: true),
    states: {
      for (final kind in requiredStates)
        kind: () =>
            talkListScreen(state: kind, watchOpen: true, answered: true),
    },
  ),
  ScreenCase(
    name: 'threads · answer question',
    ready: () => talkListScreen(
      threads: talkAnswerThreads(),
      asks: [talkListQuestionAsk()],
      initialOpen: 'local/t-1',
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => talkListScreen(
          state: kind,
          threads: talkAnswerThreads(),
          asks: [talkListQuestionAsk()],
          initialOpen: 'local/t-1',
        ),
    },
  ),
  ScreenCase(
    name: 'threads · answer failed',
    ready: () =>
        talkListScreen(threads: talkAnswerThreads(), initialOpen: 'local/t-2'),
    states: {
      for (final kind in requiredStates)
        kind: () => talkListScreen(
          state: kind,
          threads: talkAnswerThreads(),
          initialOpen: 'local/t-2',
        ),
    },
  ),
  ScreenCase(
    name: 'threads · answer plans',
    ready: () =>
        talkListScreen(threads: talkAnswerThreads(), initialOpen: 'local/t-3'),
    states: {
      for (final kind in requiredStates)
        kind: () => talkListScreen(
          state: kind,
          threads: talkAnswerThreads(),
          initialOpen: 'local/t-3',
        ),
    },
  ),
  ScreenCase(
    name: 'backlog picker',
    ready: () => backlogPickerScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => backlogPickerScreen(state: kind),
      StateKind.unauthorized: () =>
          backlogPickerScreen(state: StateKind.unauthorized),
    },
  ),
  ScreenCase(
    name: 'threads · new',
    ready: () => newTalkScreen(),
    states: {
      for (final kind in requiredStates) kind: () => newTalkScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · new · sending',
    ready: newTalkSendingScreen,
    states: {
      for (final kind in requiredStates) kind: () => newTalkScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · new · limited provider',
    ready: () => newTalkScreen(
      models: const contract.ModelSlots(
        default_: 'deepseek/deepseek-chat',
        thread: 'ollama/qwen3-coder',
      ),
      usage: talkLimitedUsage(),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => newTalkScreen(
          state: kind,
          models: const contract.ModelSlots(
            default_: 'deepseek/deepseek-chat',
            thread: 'ollama/qwen3-coder',
          ),
          usage: talkLimitedUsage(),
        ),
    },
  ),
  ScreenCase(
    name: 'threads · one',
    ready: () => talkPageScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => talkPageScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · waiting one question',
    ready: () => talkWaitingScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => talkWaitingScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · waiting two questions',
    ready: () => talkWaitingScreen(questions: 2),
    states: {
      for (final kind in requiredStates)
        kind: () => talkWaitingScreen(questions: 2, state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · could not open',
    ready: () => talkFailedScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => talkFailedScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · failed message',
    ready: () => talkFailedMessageScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => talkFailedMessageScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · stopped by a restart',
    ready: () => talkRestartScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => talkRestartScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · asks to allow a project',
    ready: () => talkPermissionScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => talkPermissionScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · opening',
    ready: () => talkOpeningScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => talkOpeningScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · closed while idle',
    ready: () => talkGoneScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => talkGoneScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · reconnecting',
    ready: () => talkReconnectingScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => talkReconnectingScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · reconnecting · failed',
    ready: () => talkReconnectingScreen(failed: true),
    states: {
      for (final kind in requiredStates)
        kind: () => talkReconnectingScreen(failed: true, state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · no transcript',
    ready: () => talkNoTranscriptScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => talkNoTranscriptScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · documents',
    ready: () => talkPlansScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => talkPlansScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'threads · items',
    ready: () => talkItemsScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => talkItemsScreen(state: kind),
    },
  ),
  // A thread with a work item that waits on the person for a plan change: the
  // one card, drawn in the thread, saying why and linking to the thread only
  // when it came from elsewhere.
  ScreenCase(
    name: 'threads · a waiting plan change',
    ready: () => talkItemsScreen(planChange: true),
    states: {
      for (final kind in requiredStates)
        kind: () => talkItemsScreen(state: kind, planChange: true),
    },
  ),
  // What else a thread's items can look like, each in every state too.
  for (final (name, screen) in <(String, Widget Function({StateKind? state}))>[
    ('one item', ({state}) => talkItemsScreen(state: state, count: 1)),
    ('many items', ({state}) => talkItemsScreen(state: state, count: 12)),
    ('items done', ({state}) => talkItemsScreen(state: state, done: true)),
    ('items closed', ({state}) => talkItemsScreen(state: state, closed: true)),
    ('items unread', ({state}) => talkItemsScreen(state: state, progress: 500)),
    ('older daemon', ({state}) => talkItemsScreen(state: state, progress: 404)),
  ])
    ScreenCase(
      name: 'threads · $name',
      ready: screen,
      states: {
        for (final kind in requiredStates) kind: () => screen(state: kind),
      },
    ),
  // The card's other states: each has a way out, not just the open card.
  ScreenCase(
    name: 'threads · documents · changed card',
    ready: () => talkPlansScreen(
      card: talkCard(contract.ThreadReadyState.threadReadyChanged),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => talkPlansScreen(
          state: kind,
          card: talkCard(contract.ThreadReadyState.threadReadyChanged),
        ),
    },
  ),
  ScreenCase(
    name: 'threads · documents · partial card',
    ready: () => talkPlansScreen(
      card: talkCard(contract.ThreadReadyState.threadReadyPartial),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => talkPlansScreen(
          state: kind,
          card: talkCard(contract.ThreadReadyState.threadReadyPartial),
        ),
    },
  ),
  ScreenCase(
    name: 'threads · documents · partial card under moved settings',
    ready: () => talkPlansScreen(
      card: talkCard(
        contract.ThreadReadyState.threadReadyPartial,
        changed: ['settings'],
      ),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => talkPlansScreen(
          state: kind,
          card: talkCard(
            contract.ThreadReadyState.threadReadyPartial,
            changed: ['settings'],
          ),
        ),
    },
  ),
  // The Recall panel (ML-05): each state the panel draws has its own case,
  // built from a fixture instead of a call, so a screen test pumps it alone.
  ScreenCase(
    name: 'recall',
    ready: () => _recall(
      query: 'phrase',
      hits: [
        _recallHit(3, 'daemon reconnect'),
        _recallHit(7, 'later decision'),
      ],
      nextCursor: 'cursor-2',
    ),
    states: _recallStates(),
  ),
  ScreenCase(
    name: 'recall · opening',
    ready: () => _recall(),
    states: _recallStates(),
  ),
  ScreenCase(
    name: 'recall · partial',
    ready: () => _recall(
      query: 'phrase',
      hits: [_recallHit(3, 'daemon reconnect')],
      unavailable: const ['live'],
    ),
    states: _recallStates(),
  ),
  ScreenCase(
    name: 'recall · inspection',
    ready: () => _recall(
      query: 'phrase',
      hits: [_recallHit(3, 'daemon reconnect')],
      inspection: _recallContext(),
    ),
    states: _recallStates(),
  ),
  ScreenCase(
    name: 'recall · quote failed',
    ready: () => _recall(
      query: 'phrase',
      hits: [_recallHit(3, 'daemon reconnect')],
      quoteFailure: 'The draft has no room for a quote.',
    ),
    states: _recallStates(),
  ),
  // Project Recall (ML-08): the project page's read-only search and its turn
  // detail, each state seeded through the model fixture.
  ScreenCase(
    name: 'project recall',
    ready: () => _projectRecall(
      submitted: 'phrase',
      hits: [
        _projectRecallHit(3, 'daemon reconnect'),
        _projectRecallHit(7, 'later decision'),
      ],
      searched: true,
      nextCursor: 'cursor-2',
    ),
    states: _projectRecallStates(),
  ),
  ScreenCase(
    name: 'project recall · partial',
    ready: () => _projectRecall(
      submitted: 'phrase',
      hits: [_projectRecallHit(3, 'daemon reconnect')],
      unavailable: const ['live'],
      searched: true,
    ),
    states: _projectRecallStates(),
  ),
  ScreenCase(
    name: 'project recall · detail',
    ready: () => _projectRecall(
      submitted: 'phrase',
      hits: [_projectRecallHit(3, 'daemon reconnect')],
      searched: true,
      detail: _projectRecallContext(),
      detailRef: _projectRecallRef(3),
    ),
    states: _projectRecallStates(),
  ),
  ScreenCase(
    name: 'project recall · source unavailable',
    ready: () => _projectRecall(
      submitted: 'phrase',
      sourceUnavailable: true,
      searched: true,
    ),
    states: _projectRecallStates(),
  ),
  // Project harness friction review (ML-09): the project page's read-only
  // review and its example detail, each state seeded through the model
  // fixture, including a wide and a phone layout.
  ScreenCase(
    name: 'project friction',
    ready: () => _projectFriction(review: _projectFrictionReview()),
    states: _projectFrictionStates(),
  ),
  ScreenCase(
    name: 'project friction · partial',
    ready: () => _projectFriction(
      review: _projectFrictionReview(
        sampled: 12,
        parseCovered: 6,
        limitCovered: 4,
      ),
    ),
    states: _projectFrictionStates(),
  ),
  ScreenCase(
    name: 'project friction · detail',
    ready: () => _projectFriction(
      review: _projectFrictionReview(),
      detail: _projectFrictionExcerpt(),
      detailRef: _projectFrictionRef(session: 's-1'),
    ),
    states: _projectFrictionStates(),
  ),
  ScreenCase(
    name: 'project friction · source unavailable',
    ready: () => _projectFriction(
      review: _projectFrictionReview(),
      sourceUnavailable: true,
    ),
    states: _projectFrictionStates(),
  ),
  ScreenCase(
    name: 'project friction · wide',
    ready: () => SizedBox(
      width: Layout.reading,
      child: _projectFriction(review: _projectFrictionReview()),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => SizedBox(
          width: Layout.reading,
          child: _projectFriction(
            review: _projectFrictionReview(),
            state: kind,
          ),
        ),
    },
  ),
  ScreenCase(
    name: 'project friction · phone',
    ready: () => SizedBox(
      width: Layout.inspector,
      child: _projectFriction(review: _projectFrictionReview()),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => SizedBox(
          width: Layout.inspector,
          child: _projectFriction(
            review: _projectFrictionReview(),
            state: kind,
          ),
        ),
    },
  ),
  ScreenCase(
    name: 'gallery',
    ready: () => const Gallery(),
    states: {
      for (final kind in StateKind.values) kind: () => Gallery(state: kind),
    },
  ),
  ScreenCase(
    name: 'connection check',
    ready: () => ConnectionCheck(
      hosts: _checkHosts,
      checks: _checkSetup,
      now: DateTime.utc(2026, 11, 17, 4, 12),
      onRetry: () {},
    ),
    states: {
      for (final kind in StateKind.values)
        kind: () => ConnectionCheck(
          hosts: _checkHosts,
          checks: _checkSetup,
          now: DateTime.utc(2026, 11, 17, 4, 12),
          state: kind,
          onRetry: () {},
        ),
    },
  ),
  // Native apps D3, task 2: the one question a desktop asks on its first
  // start. The second case is a URL that failed the check, which is the state
  // a person meets when the address does not answer as a Marshal daemon.
  ScreenCase(
    name: 'first run',
    ready: () => _firstRun(),
    states: {
      for (final kind in requiredStates) kind: () => _firstRun(state: kind),
    },
  ),
  ScreenCase(
    name: 'first run · a URL that failed the check',
    ready: () => _firstRun(
      failure:
          'the proxy at box.tailnet.ts.net asked for a browser sign-in, which '
          'this app cannot do yet',
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _firstRun(
          state: kind,
          failure:
              'the proxy at box.tailnet.ts.net asked for a browser sign-in, '
              'which this app cannot do yet',
        ),
    },
  ),
  ScreenCase(
    name: 'now',
    ready: () => _now(),
    states: {for (final kind in requiredStates) kind: () => _now(state: kind)},
  ),
  ScreenCase(
    name: 'now · triage',
    ready: () => _now(triage: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _now(state: kind, triage: true),
    },
  ),
  ScreenCase(
    name: 'now · triage, stopped',
    ready: () => _now(triage: true, host: 'local', id: 'wo-rebase'),
    states: {
      for (final kind in requiredStates)
        kind: () =>
            _now(state: kind, triage: true, host: 'local', id: 'wo-rebase'),
    },
  ),
  ScreenCase(
    name: 'now · triage, all clear',
    ready: () => _now(triage: true, allClear: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _now(state: kind, triage: true, allClear: true),
    },
  ),
  ScreenCase(
    name: 'now · triage view',
    ready: () => _now(mode: 'triage'),
    states: {
      for (final kind in requiredStates)
        kind: () => _now(state: kind, mode: 'triage'),
    },
  ),
  // The detail pane (D10): a question, an approval and a stopped item
  // selected, each with its own pane beside the list at 1440.
  for (final (name, host, id) in const [
    ('question', 'local', 'q-question'),
    ('approval', 'local', 'tc-1'),
    ('stopped', 'local', 'wo-rebase'),
  ])
    ScreenCase(
      name: 'now · $name',
      ready: () => _now(host: host, id: id),
      states: {
        for (final kind in requiredStates)
          kind: () => _now(state: kind, host: host, id: id),
      },
    ),
  // The command palette (R7) over Now with an item selected: centred over a
  // dimmed page at 1440, full screen at 390, the selected item's actions first.
  ScreenCase(
    name: 'palette · an item selected',
    ready: () => _paletteScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _paletteScreen(state: kind),
    },
  ),
  // A plan change proposed for an item whose assessment never ran (revision
  // visibility D1, D2): the ask the bridge reports, which blocks the work
  // until the person decides the change.
  ScreenCase(
    name: 'now · a plan change proposed',
    ready: () => _nowPlanChange(),
    states: {
      for (final kind in requiredStates)
        kind: () => _nowPlanChange(state: kind),
    },
  ),
  // Now with a running stack selected: the progress card stands in place of
  // the completion ask on the pane, the work pane and the palette too (M9).
  ScreenCase(
    name: 'now · a running stack',
    ready: () => _nowStack(),
    states: {
      for (final kind in requiredStates) kind: () => _nowStack(state: kind),
    },
  ),
  // Work (D14): the whole shell with an item selected, and the plain list in
  // its groups. Timeline and the queue keep the Floor's own cases
  // ('floor · timeline', 'factory floor queue').
  ScreenCase(
    name: 'work · shell, nothing selected',
    ready: () => _shellWork(),
    states: {
      for (final kind in const [
        StateKind.loading,
        StateKind.empty,
        StateKind.stale,
        StateKind.error,
        StateKind.unavailable,
        StateKind.unauthorized,
      ])
        kind: () => _shellWork(state: kind),
    },
  ),
  ScreenCase(
    name: 'conversations · shell',
    ready: () => _shellConversations(),
    states: {
      for (final kind in const [
        StateKind.loading,
        StateKind.empty,
        StateKind.stale,
        StateKind.error,
        StateKind.unavailable,
        StateKind.unauthorized,
      ])
        kind: () => _shellConversations(state: kind),
    },
  ),
  ScreenCase(
    name: 'work · shell',
    ready: () => _shellWork(host: 'local', id: 'wo-rebase'),
    states: {
      for (final kind in requiredStates)
        kind: () => _shellWork(state: kind, host: 'local', id: 'wo-rebase'),
    },
  ),
  ScreenCase(
    name: 'work · outline open',
    ready: () => _workOutlineOpen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _workOutlineOpen(state: kind),
    },
  ),
  // A paused item selected: Resume and Close on its row and in its pane.
  ScreenCase(
    name: 'work · paused',
    ready: () => _shellWork(host: 'local', id: 'wo-paused', paused: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _shellWork(
          state: kind,
          host: 'local',
          id: 'wo-paused',
          paused: true,
        ),
    },
  ),
  ScreenCase(
    name: 'work · list',
    ready: () => _work(paused: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _work(state: kind, paused: true),
    },
  ),
  // Merging: two at once, one just merged and one that failed, on Work's list
  // and on the item's own page.
  ScreenCase(
    name: 'work · merging',
    ready: () => _work(merging: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _work(state: kind, merging: true),
    },
  ),
  for (final (kind, label) in const [
    ('merging', 'merging'),
    ('waiting', 'waiting its turn to merge'),
    ('merged', 'merged'),
    ('failed', 'a failed merge'),
  ])
    ScreenCase(
      name: 'work item · $label',
      ready: () => _mergeItemScreen(kind),
      states: {
        for (final state in requiredStates)
          state: () => _mergeItemScreen(kind, state: state),
      },
    ),
  // Work picking several rows at once (W4): the check before each row and the
  // bar with the count, the actions and *Done* — a plain pick, a mixed pick
  // whose *Hold…* is disabled with its reason, and a pick where one row failed.
  for (final (which, label) in const [
    ('picked', 'several picked'),
    ('mixed', 'a mixed pick'),
    ('failed', 'what failed stays picked'),
  ])
    ScreenCase(
      name: 'work · $label',
      ready: () => _workSelecting(which),
      states: {
        for (final kind in requiredStates)
          kind: () => _workSelecting(which, state: kind),
      },
    ),
  // The rows of a work item with their tail and warning, in every
  // combination.
  ScreenCase(
    name: 'rows · work',
    ready: _rowsWork,
    states: {
      for (final kind in requiredStates) kind: () => _rowsWork(state: kind),
    },
  ),
  ScreenCase(
    name: 'rows · now',
    ready: _rowsNow,
    states: {
      for (final kind in requiredStates) kind: () => _rowsNow(state: kind),
    },
  ),
  ScreenCase(
    name: 'review',
    ready: () => reviewScreen(),
    states: {
      for (final kind in requiredStates) kind: () => reviewScreen(state: kind),
    },
  ),
  for (final (name, build) in <(String, Widget Function({StateKind? state}))>[
    (
      'review · who does it',
      ({state}) => reviewScreen(state: state, tab: 'Checks and models'),
    ),
    (
      'review · choosing a builder',
      ({state}) =>
          reviewScreen(state: state, tab: 'Checks and models', picker: true),
    ),
    (
      'review · cannot run',
      ({state}) => reviewScreen(state: state, crew: reviewStuckCrew),
    ),
    (
      'review · refused approval',
      ({state}) => reviewScreen(
        state: state,
        refusal: 'The plan changed since you read it.',
      ),
    ),
  ])
    ScreenCase(
      name: name,
      ready: () => build(),
      states: {
        for (final kind in requiredStates) kind: () => build(state: kind),
      },
    ),
  ScreenCase(
    name: 'threads · documents · who does it',
    ready: () => talkPlansScreen(
      card: talkCard(
        contract.ThreadReadyState.threadReadyOpen,
        crew: reviewCrew,
      ),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => talkPlansScreen(
          state: kind,
          card: talkCard(
            contract.ThreadReadyState.threadReadyOpen,
            crew: reviewCrew,
          ),
        ),
    },
  ),
  ...marshalScreens,
  ScreenCase(
    name: 'marshal · blocker detail',
    ready: _blockerDetail,
    states: marshalStates(),
  ),
  ScreenCase(
    name: 'marshal · worker detail',
    ready: _workerDetail,
    states: marshalStates(),
  ),
  ScreenCase(
    name: 'marshal · proposal review',
    ready: () => _proposalReview(),
    states: marshalStates(),
  ),
  ScreenCase(
    name: 'marshal · proposal review · partial approval',
    ready: () => _proposalReview(partialApproval: true),
    states: marshalStates(),
  ),
  ScreenCase(
    name: 'factory floor',
    ready: () => _floorScreen(),
    states: {
      for (final kind in requiredStates) kind: () => _floorScreen(state: kind),
    },
  ),
  // Ready items that build on each other stand together with one *Merge stack*
  // button in the Work list (factory-merge-stack M13).
  ScreenCase(
    name: 'floor · a ready stack',
    ready: () => _floorStack(),
    states: {
      for (final kind in requiredStates) kind: () => _floorStack(state: kind),
    },
  ),
  // A Floor row with one signal, and one with three (the third folded into
  // "+2"), and the header with a host signal and with none.
  ScreenCase(
    name: 'floor · one signal',
    ready: () => _floorSignals(count: 1),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorWith(_floorModel(), state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · three signals',
    ready: () => _floorSignals(count: 3),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorWith(_floorModel(), state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · a wait that clears itself',
    ready: () => _floorSignals(health: _floorHostSignal),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorWith(_floorModel(), state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · host no signal',
    ready: () => _floorSignals(health: _floorHostNoSignals),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorWith(_floorModel(), state: kind),
    },
  ),
  // The plan changes waiting for the person, at the top of the Floor: one,
  // several in one card, and beside the drafts to approve.
  ScreenCase(
    name: 'floor · one plan change',
    ready: () => _floorPlanChanges(changes: 1),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorPlanChanges(changes: 1, state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · several plan changes',
    ready: () => _floorPlanChanges(changes: 7),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorPlanChanges(changes: 7, state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · drafts and plan changes',
    ready: () => _floorPlanChanges(changes: 2, drafts: 1),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorPlanChanges(changes: 2, drafts: 1, state: kind),
    },
  ),
  // The gauge button's *Inference* panel, open under the bar on a real place,
  // and the panel on its own in each of its states.
  ScreenCase(
    name: 'inference · panel on the bar',
    ready: () => _OpenInference(child: barPlace('now')),
    states: {
      for (final kind in requiredStates)
        kind: () => _inferencePanel(state: kind),
    },
  ),
  ScreenCase(
    name: 'inference · panel',
    ready: () => _inferencePanel(),
    states: {
      for (final kind in requiredStates)
        kind: () => _inferencePanel(state: kind),
    },
  ),
  for (final (name, day) in [
    ('share used', _shareUsedDay()),
    ('share added', _shareAddedDay()),
    ('last day', _shareLastDay()),
  ]) ...[
    ScreenCase(
      name: 'inference · panel · $name',
      ready: () => _inferencePanel(day: day),
      states: {
        for (final kind in requiredStates)
          kind: () => _inferencePanel(state: kind),
      },
    ),
    ScreenCase(
      name: 'settings · inference · usage · $name',
      ready: () =>
          _settings(section: 4, plans: inferencePlans(shellNow, day: day)),
      states: {
        for (final kind in requiredStates)
          kind: () => _settings(section: 4, state: kind),
      },
    ),
  ],
  // The Floor's Timeline view (floor-attention D8): every item's last twelve
  // hours on one axis, grouped by programme, at a desk and at 390.
  ScreenCase(
    name: 'floor · timeline',
    ready: () => _floorTimeline(),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorTimeline(state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · timeline (narrow)',
    ready: () => _floorTimeline(),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorTimeline(state: kind),
    },
  ),
  // A worker card's children (factory subagents, D5): the counts line, the rows
  // it discloses, and the line the bridge's own reason replaces it with.
  ScreenCase(
    name: 'floor · a worker with subagents',
    ready: () => _floorSubagents(),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorSubagents(state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · waiting for subagents',
    ready: () => _floorWaiting(),
    states: {
      for (final kind in requiredStates) kind: () => _floorWaiting(state: kind),
    },
  ),
  // Work is one list (work-one-list N1–N11): queued rows numbered and blocked,
  // a set filtered, the run order unread, a refused move, the Workers panel's
  // lanes, Factory view in every state, and the phone's list and menu.
  ScreenCase(
    name: 'work · queued rows numbered and blocked',
    ready: () => _workQueued(),
    states: {
      for (final kind in requiredStates) kind: () => _workQueued(state: kind),
    },
  ),
  ScreenCase(
    name: 'work · a set filtered',
    ready: () => _workSetFiltered(),
    states: {
      for (final kind in requiredStates)
        kind: () => _workSetFiltered(state: kind),
    },
  ),
  ScreenCase(
    name: 'work · the run order unread',
    ready: () => _workRunOrderUnread(),
    states: {
      for (final kind in requiredStates)
        kind: () => _workRunOrderUnread(state: kind),
    },
  ),
  ScreenCase(
    name: 'work · a refused move',
    ready: () => _workRefusedMove(),
    states: {
      for (final kind in requiredStates)
        kind: () => _workRefusedMove(state: kind),
    },
  ),
  ScreenCase(
    name: 'work · lanes busy',
    ready: () => _workLanesBusy(),
    states: {
      for (final kind in requiredStates)
        kind: () => _workLanesBusy(state: kind),
    },
  ),
  ScreenCase(
    name: 'work · lanes held',
    ready: () => _workLanesHeld(),
    states: {
      for (final kind in requiredStates)
        kind: () => _workLanesHeld(state: kind),
    },
  ),
  ScreenCase(
    name: 'work · lanes by host',
    ready: () => _workLanesByHost(),
    states: {
      for (final kind in requiredStates)
        kind: () => _workLanesByHost(state: kind),
    },
  ),
  ScreenCase(
    name: 'work · an old daemon numbers nothing',
    ready: () => _workOldDaemon(),
    states: {
      for (final kind in requiredStates)
        kind: () => _workOldDaemon(state: kind),
    },
  ),
  ScreenCase(
    name: 'work · phone',
    ready: () => _workPhone(),
    states: {
      for (final kind in requiredStates) kind: () => _workPhone(state: kind),
    },
  ),
  ScreenCase(
    name: 'work · phone menu',
    ready: () => _workPhoneMenu(),
    states: {
      for (final kind in requiredStates)
        kind: () => _workPhoneMenu(state: kind),
    },
  ),
  // The factory as a whole (work-one-list N7): the timeline and, under it,
  // what waits for what. The large graph and one-chain cases are here too.
  ScreenCase(
    name: 'floor · factory view',
    ready: () => _floorFactoryView(),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorFactoryView(state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · factory view · 45 items',
    ready: () => _floorQueueLarge(),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorQueueLarge(state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · factory view · the graph unread',
    ready: () => _floorFactoryView(queueState: StateKind.error),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorFactoryView(state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · factory view · one chain focused',
    ready: () => _floorQueueLarge(chainItem: 'wo-37'),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorQueueLarge(state: kind, chainItem: 'wo-37'),
    },
  ),
  ScreenCase(
    name: 'floor · factory view · a chain on a phone',
    ready: () => _floorQueueLarge(chainItem: 'wo-38'),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorQueueLarge(state: kind, chainItem: 'wo-38'),
    },
  ),
  // The strix incident of 13 December: an order whose review finished waits
  // for its not-alongside partner's lane. Its reviewer is idle, shown with its
  // last tool and when, and the card says what it waits for in words.
  ScreenCase(
    name: 'floor · an idle reviewer waiting on a partner',
    ready: () => _floorWith(partnerWaitFloor(now: shellNow)),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorWith(partnerWaitFloor(now: shellNow), state: kind),
    },
  ),
  // The worker rack folds (the rack's collapse): one summary line by default,
  // the running workers and lanes when opened, and the parked sessions in a
  // group of their own that is closed until it is opened.
  ScreenCase(
    name: 'floor · worker rack (collapsed)',
    ready: () => _floorWith(manyParkedRackFloor(now: shellNow)),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorWith(manyParkedRackFloor(now: shellNow), state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · worker rack (expanded)',
    ready: () => _floorWith(
      busyRackFloor(now: shellNow),
      foldOverrides: const {'rack': false},
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorWith(
          busyRackFloor(now: shellNow),
          state: kind,
          foldOverrides: const {'rack': false},
        ),
    },
  ),
  ScreenCase(
    name: 'floor · worker rack (many parked)',
    ready: () => _floorWith(
      manyParkedRackFloor(now: shellNow),
      foldOverrides: const {'rack': false},
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorWith(
          manyParkedRackFloor(now: shellNow),
          state: kind,
          foldOverrides: const {'rack': false},
        ),
    },
  ),
  ScreenCase(
    name: 'floor · worker rack (parked group opened)',
    ready: () => _floorWith(
      manyParkedRackFloor(now: shellNow),
      foldOverrides: const {'rack': false, 'rack:parked': false},
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorWith(
          manyParkedRackFloor(now: shellNow),
          state: kind,
          foldOverrides: const {'rack': false, 'rack:parked': false},
        ),
    },
  ),
  // The attention list (floor-attention D3): every item grouped by who has the
  // next move, with one health line, at a desk and at 390.
  ScreenCase(
    name: 'floor · attention list',
    ready: () => _floorAttention(),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorAttention(state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · attention list (narrow)',
    ready: () => _floorAttention(),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorAttention(state: kind),
    },
  ),
  // A worker turn the factory collected after a restart (fast restart, R2
  // decision 6): the row draws the bridge's reason under Running, the item
  // carries no decision, and Needs you does not count it.
  ScreenCase(
    name: 'floor · collecting a live turn',
    ready: () => _floorCollecting(),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorCollecting(state: kind),
    },
  ),
  // The Ready to merge group above Waiting on you, with an item stacked on
  // another that has to merge first, at a desk and at 390.
  ScreenCase(
    name: 'floor · attention list · ready to merge',
    ready: () => _floorAttention(withReady: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorAttention(withReady: true, state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · attention list · ready to merge (narrow)',
    ready: () => _floorAttention(withReady: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorAttention(withReady: true, state: kind),
    },
  ),
  // One item the Studio could not decode (self-resolving stops 8): one row
  // saying so, beside the readable orders.
  ScreenCase(
    name: 'floor · an unreadable item',
    ready: () => _floorUnreadable(),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorUnreadable(state: kind),
    },
  ),
  // A factory worker parked on a request for the person (the queue's `ask`):
  // the list's row says what is asked, and the item's panel answers it, for a
  // tool approval and for a question, at a desk and at 390.
  ScreenCase(
    name: 'floor · a reviewer asks for an approval',
    ready: () => _floorWorkerAsk(question: false),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorWorkerAsk(question: false, state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · a worker asks a question',
    ready: () => _floorWorkerAsk(question: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorWorkerAsk(question: true, state: kind),
    },
  ),
  // An item with a plan change waiting for the person (revision visibility
  // D1, D2): the bridge reports a pending revision for it, so the Floor row
  // says the change is theirs and the item's panel draws the ask.
  ScreenCase(
    name: 'floor · a plan change proposed',
    ready: () => _floorPlanChange(),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorPlanChange(state: kind),
    },
  ),
  ScreenCase(
    name: 'floor item panel · a reviewer asks for an approval',
    ready: () => _workerAskPanel(question: false),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorWorkerAsk(question: false, state: kind),
    },
  ),
  ScreenCase(
    name: 'floor item panel · a worker asks a question',
    ready: () => _workerAskPanel(question: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorWorkerAsk(question: true, state: kind),
    },
  ),
  // The one item surface (floor-attention D5, D6, D10): pinned beside the list,
  // as a wide modal in two columns, and as the phone's one-column sheet.
  ScreenCase(
    name: 'floor · an item pinned to the side',
    ready: () => _floorPinned(),
    states: {
      for (final kind in requiredStates) kind: () => _floorPinned(state: kind),
    },
  ),
  ScreenCase(
    name: 'floor item · a wide modal',
    ready: () => _floorItemModal(),
    states: {
      for (final kind in requiredStates) kind: () => _floorScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'floor item · a phone sheet',
    ready: () => _floorItemSheet(),
    states: {
      for (final kind in requiredStates) kind: () => _floorScreen(state: kind),
    },
  ),
  // The factory itself unwell (legibility plan 4): a stopped scheduler and a
  // new build waiting to load, above the assembly line.
  ScreenCase(
    name: 'floor · factory unwell',
    ready: () => _floorUnwell(),
    states: {
      for (final kind in requiredStates) kind: () => _floorUnwell(state: kind),
    },
  ),
  // Health cards (health cards H3): two items whose checks cannot be read, and
  // several troubles at once with the rest behind *Show 1 more*.
  ScreenCase(
    name: "floor · checks can't be read",
    ready: () => _floorChecksCantBeRead(),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorChecksCantBeRead(state: kind),
    },
  ),
  ScreenCase(
    name: 'floor · several troubles',
    ready: () => _floorSeveralTroubles(),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorSeveralTroubles(state: kind),
    },
  ),
  // A missed-problems warning whose card opens the three work items its
  // evidence names (review-escape-warning E5).
  ScreenCase(
    name: 'floor · review escape warning',
    ready: () => _floorReviewEscape(),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorReviewEscape(state: kind),
    },
  ),
  // A restart on its way (fast restart, R8): the Floor's health block says
  // what build it is moving to, how it ends and what it waits on, and offers
  // to pause the turns a full drain is waiting for.
  for (final drain in _floorDrainStates)
    ScreenCase(
      name: 'floor · restarting (${drain.name})',
      ready: () => _floorRestarting(drain),
      states: {
        for (final kind in requiredStates)
          kind: () => _floorRestarting(drain, state: kind),
      },
    ),
  // One scheduling pass has not returned (factory reliability finding 2): the
  // scheduler is inside it, so no work is being started, and the Floor says so
  // past the threshold the bridge warns at.
  ScreenCase(
    name: 'floor · a pass is stuck',
    ready: () => _floorPassStuck(),
    states: {
      for (final kind in requiredStates)
        kind: () => _floorPassStuck(state: kind),
    },
  ),
  // A host a person has halted (factory-pause): the standing banner naming who
  // and why, the resume control it carries, and the work a paused host holds.
  ScreenCase(
    name: 'floor · factory paused',
    ready: () => _floorPaused(),
    states: {
      for (final kind in requiredStates) kind: () => _floorPaused(state: kind),
    },
  ),
  // The same floor with the host running, where the pause control is offered.
  ScreenCase(
    name: 'floor · factory running',
    ready: () => _floorRunning(),
    states: {
      for (final kind in requiredStates) kind: () => _floorRunning(state: kind),
    },
  ),
  ScreenCase(
    name: 'edges sheet',
    ready: () => _edgesSheet(),
    states: {
      for (final kind in requiredStates) kind: () => _edgesSheet(state: kind),
    },
  ),
  // A parked factory worker's transcript, read without a runtime: the
  // transcript under a parked-not-live marker, and each state it can be in.
  ScreenCase(
    name: 'parked worker transcript',
    ready: () => _parkedTranscript(ParkedTranscriptStatus.ready),
    states: {
      StateKind.loading: () =>
          _parkedTranscript(ParkedTranscriptStatus.loading),
      StateKind.empty: () => _parkedTranscript(ParkedTranscriptStatus.empty),
      StateKind.stale: () => _parkedTranscript(ParkedTranscriptStatus.stale),
      StateKind.error: () => _parkedTranscript(ParkedTranscriptStatus.error),
      StateKind.unavailable: () =>
          _parkedTranscript(ParkedTranscriptStatus.unavailable),
      StateKind.unauthorized: () =>
          _parkedTranscript(ParkedTranscriptStatus.unauthorized),
    },
  ),
  // A factory worker opened as a page: its saved transcript, and each state
  // the read of it can be in.
  ScreenCase(
    name: 'factory worker page',
    ready: () => _workerPage(ParkedTranscriptStatus.ready),
    states: {
      StateKind.loading: () => _workerPage(ParkedTranscriptStatus.loading),
      StateKind.empty: () => _workerPage(ParkedTranscriptStatus.empty),
      StateKind.stale: () => _workerPage(ParkedTranscriptStatus.stale),
      StateKind.error: () => _workerPage(ParkedTranscriptStatus.error),
      StateKind.unavailable: () =>
          _workerPage(ParkedTranscriptStatus.unavailable),
      StateKind.unauthorized: () =>
          _workerPage(ParkedTranscriptStatus.unauthorized),
    },
  ),
  // The two layouts over one conversation (studio-transcripts §4.7): a chat
  // and a log, with a turn finished and one running.
  for (final layout in TranscriptLayout.values)
    ScreenCase(
      name: 'chat transcript · ${layout.name}',
      states: _transcriptFixtureStates,
      ready: () => _reading(
        inlineTranscriptSnapshot(),
        running: true,
        kind: TranscriptKind.chat,
        layout: layout,
      ),
    ),
  for (final layout in TranscriptLayout.values)
    ScreenCase(
      name: 'long answer transcript · ${layout.name}',
      states: _transcriptFixtureStates,
      ready: () => _reading(
        longAnswerSnapshot(),
        kind: TranscriptKind.chat,
        layout: layout,
      ),
    ),
  for (final layout in TranscriptLayout.values) ...[
    ScreenCase(
      name: 'finished turn transcript · ${layout.name}',
      states: _transcriptFixtureStates,
      ready: () => _reading(
        runningSnapshot(answered: true),
        kind: TranscriptKind.chat,
        layout: layout,
      ),
    ),
    ScreenCase(
      name: 'many steps transcript · ${layout.name}',
      states: _transcriptFixtureStates,
      ready: () => _reading(
        runningSnapshot(),
        running: true,
        kind: TranscriptKind.chat,
        layout: layout,
      ),
    ),
  ],
  // A steer the agent took up, one it has not, and a message that was not
  // sent (studio-transcripts §4.8).
  for (final layout in TranscriptLayout.values) ...[
    ScreenCase(
      name: 'steering transcript · ${layout.name}',
      states: _transcriptFixtureStates,
      ready: () => _sent(layout, [
        _outgoing('Also check the callers of the retry.', steer: true),
      ]),
    ),
    ScreenCase(
      name: 'pending message transcript · ${layout.name}',
      states: _transcriptFixtureStates,
      ready: () => _sent(layout, [_outgoing('Now write the test for it.')]),
    ),
    ScreenCase(
      name: 'waiting message transcript · ${layout.name}',
      states: _transcriptFixtureStates,
      ready: () => _waiting(layout, _waitingSnapshot(['Also check the phone'])),
    ),
    ScreenCase(
      name: 'failed message transcript · ${layout.name}',
      states: _transcriptFixtureStates,
      ready: () => _sent(layout, [
        _outgoing('Now write the test for it.')
          ..state = OutgoingState.failed
          ..why = 'Not sent. The daemon could not be reached.',
      ]),
    ),
  ],
  ScreenCase(
    name: 'worker transcript',
    ready: () => _reading(
      inlineTranscriptSnapshot(),
      running: true,
      kind: TranscriptKind.worker,
      openStep: 'step:verify-retry',
    ),
    states: _transcriptFixtureStates,
  ),
  ScreenCase(
    name: 'transcript · factory review',
    ready: () => _reading(reviewSnapshot(), job: reviewJob()),
    states: _transcriptFixtureStates,
  ),
  ScreenCase(
    name: 'transcript · a long prompt, folded',
    ready: () => _reading(reviewSnapshot(failing: true, edited: true)),
    states: {
      StateKind.loading: () =>
          _parkedTranscript(ParkedTranscriptStatus.loading),
      StateKind.empty: () => _parkedTranscript(ParkedTranscriptStatus.empty),
      StateKind.stale: () => _parkedTranscript(ParkedTranscriptStatus.stale),
      StateKind.error: () => _parkedTranscript(ParkedTranscriptStatus.error),
      StateKind.unavailable: () =>
          _parkedTranscript(ParkedTranscriptStatus.unavailable),
      StateKind.unauthorized: () =>
          _parkedTranscript(ParkedTranscriptStatus.unauthorized),
    },
  ),
  ScreenCase(
    name: 'transcript · stopped, with its work open',
    ready: () => _reading(
      reviewSnapshot(answered: false, endNote: 'Agent turn cancelled.'),
    ),
    states: {
      StateKind.loading: () =>
          _parkedTranscript(ParkedTranscriptStatus.loading),
      StateKind.empty: () => _parkedTranscript(ParkedTranscriptStatus.empty),
      StateKind.stale: () => _parkedTranscript(ParkedTranscriptStatus.stale),
      StateKind.error: () => _parkedTranscript(ParkedTranscriptStatus.error),
      StateKind.unavailable: () =>
          _parkedTranscript(ParkedTranscriptStatus.unavailable),
      StateKind.unauthorized: () =>
          _parkedTranscript(ParkedTranscriptStatus.unauthorized),
    },
  ),
  ScreenCase(
    name: 'transcript · a running turn',
    ready: () => _reading(runningSnapshot(), running: true),
    states: {
      StateKind.loading: () =>
          _parkedTranscript(ParkedTranscriptStatus.loading),
      StateKind.empty: () => _parkedTranscript(ParkedTranscriptStatus.empty),
      StateKind.stale: () => _parkedTranscript(ParkedTranscriptStatus.stale),
      StateKind.error: () => _parkedTranscript(ParkedTranscriptStatus.error),
      StateKind.unavailable: () =>
          _parkedTranscript(ParkedTranscriptStatus.unavailable),
      StateKind.unauthorized: () =>
          _parkedTranscript(ParkedTranscriptStatus.unauthorized),
    },
  ),
  // Thinking live under a status line, finished thinking inside an open work
  // line, and a worker's transcript whose live thinking is its last row.
  ScreenCase(
    name: 'transcript · thinking',
    ready: () => _reading(
      thinkingLiveSnapshot(),
      running: true,
      kind: TranscriptKind.chat,
      progress: const TranscriptProgress(),
    ),
    states: _transcriptFixtureStates,
  ),
  ScreenCase(
    name: 'transcript · finished thinking',
    ready: () => _reading(
      thinkingFinishedSnapshot(),
      kind: TranscriptKind.chat,
      openWork: true,
    ),
    states: _transcriptFixtureStates,
  ),
  ScreenCase(
    name: 'worker transcript · thinking',
    ready: () => _reading(
      thinkingLiveSnapshot(),
      running: true,
      kind: TranscriptKind.worker,
    ),
    states: _transcriptFixtureStates,
  ),
  // A worker's session on a host the home cannot reach: the last transcript
  // the home can read, marked stale, and each state it can be in
  // (multi-host factory design H9, decision 3).
  ScreenCase(
    name: 'parked worker transcript · unreachable host',
    ready: () => _parkedTranscript(
      ParkedTranscriptStatus.ready,
      unreachableHost: 'strix',
    ),
    states: {
      StateKind.loading: () => _parkedTranscript(
        ParkedTranscriptStatus.loading,
        unreachableHost: 'strix',
      ),
      StateKind.empty: () => _parkedTranscript(
        ParkedTranscriptStatus.empty,
        unreachableHost: 'strix',
      ),
      StateKind.stale: () => _parkedTranscript(
        ParkedTranscriptStatus.stale,
        unreachableHost: 'strix',
      ),
      StateKind.error: () => _parkedTranscript(
        ParkedTranscriptStatus.error,
        unreachableHost: 'strix',
      ),
      StateKind.unavailable: () => _parkedTranscript(
        ParkedTranscriptStatus.unavailable,
        unreachableHost: 'strix',
      ),
      StateKind.unauthorized: () => _parkedTranscript(
        ParkedTranscriptStatus.unauthorized,
        unreachableHost: 'strix',
      ),
    },
  ),
  // Settings › Factory's grants: the factory work this host's owner grants
  // other homes, per origin and project (multi-host factory design H4, H9).
  ScreenCase(
    name: 'host grants',
    ready: () => _hostGrants(),
    states: {
      for (final kind in requiredStates) kind: () => _hostGrants(state: kind),
    },
  ),
  ScreenCase(
    name: 'approve drafts together',
    ready: () => _approveTogetherSheet(),
    states: {
      for (final kind in requiredStates)
        kind: () => _approveTogetherSheet(state: kind),
    },
  ),
  // Changing the models on work already in flight (factory-model-routes): the
  // sheet a person opens, with its confirm disabled until a role moves, and
  // the same sheet once the bridge answered with one item refused.
  ScreenCase(
    name: 'change models',
    ready: () => _changeModelsSheet(),
    states: {
      for (final kind in requiredStates)
        kind: () => _changeModelsSheet(state: kind),
    },
  ),
  ScreenCase(
    name: 'change models · a refusal',
    ready: () => _changeModelsResult(),
    states: {
      for (final kind in requiredStates)
        kind: () => _changeModelsResult(state: kind),
    },
  ),
  ScreenCase(
    name: 'pull requests',
    ready: () => _pullsPlace(),
    states: {
      for (final kind in requiredStates) kind: () => _pullsPlace(state: kind),
    },
  ),
  ScreenCase(
    name: 'work item',
    ready: () => _workItemScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(state: kind),
    },
  ),
  // The priority menu says each tier's order, and ends with *Change the order*
  // (provider lists S7): the words are the Order tab's for this item's pool.
  ScreenCase(
    name: 'work item · priority menu open',
    ready: () => _priorityMenu(),
    states: {
      for (final kind in requiredStates) kind: () => _priorityMenu(state: kind),
    },
  ),
  ScreenCase(
    name: 'work item · priority order',
    ready: () => _workItemScreen(orderOf: _priorityWords, onOrder: () {}),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(
          state: kind,
          orderOf: (tier) => switch (tier) {
            FactoryPriority.urgent => '',
            FactoryPriority.high =>
              'Claude agent, then Ollama Cloud, then Openscale',
            FactoryPriority.normal => 'Openscale, then Ollama Cloud',
            FactoryPriority.low =>
              'On this machine, then Openscale, then Ollama Cloud',
          },
          onOrder: () {},
        ),
    },
  ),
  // A ready item whose pull request is on Forgejo or Gitea names only a forge
  // id: Merge and complete is enabled and sends it.
  ScreenCase(
    name: 'work item · a forge-id pull request',
    ready: () => _workItemScreen(
      itemState: 'ready',
      decisionKind: null,
      pull: true,
      pullForgeID: true,
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(
          state: kind,
          itemState: 'ready',
          decisionKind: null,
          pull: true,
          pullForgeID: true,
        ),
    },
  ),
  // A check outside Marshal that waits for the person (checks-waiting spec W5):
  // the item's page names the check, its own words and its link.
  ScreenCase(
    name: 'work item · a check waits for you',
    ready: () => _awaitedCheckScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _awaitedCheckScreen(state: kind),
    },
  ),
  // A pending check the plan does not expect, which is all the item waits for
  // (spec N3): the page names it and offers Don't wait for this check.
  ScreenCase(
    name: "work item · a check that isn't required",
    ready: () => _optionalCheckScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _optionalCheckScreen(state: kind),
    },
  ),
  // An item waiting for a provider's daily share (spec S20): the block says
  // why it waits and offers the three ways on.
  ScreenCase(
    name: 'work item · waiting for a share',
    ready: () => _shareWaitScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _shareWaitScreen(state: kind),
    },
  ),
  // The work item's Pictures part (pictures P5): the approved picture, then the
  // ready state at 390 and 1440 in the theme in force.
  ScreenCase(
    name: 'work item · pictures',
    ready: () => _workItemScreen(pictures: _workItemPictures(), tab: 2),
    states: {
      for (final kind in requiredStates)
        kind: () =>
            _workItemScreen(state: kind, pictures: _workItemPictures(), tab: 2),
    },
  ),
  // The quick look at a worker's screens (own screens V6): one picture to
  // check, nothing to check, and no changed picture at all.
  ScreenCase(
    name: 'work item · pictures · one fault',
    ready: () => _workItemScreen(
      pictures: _workItemPictures(
        screens: ItemScreensLookView(
          round: 1,
          changed: 28,
          looked: 28,
          faults: [
            ItemScreensFaultView(
              screen: 'work item',
              caseName: 'ready',
              width: 390,
              theme: 'light',
              problem:
                  'Text or a control is cut off by an edge or runs out of its '
                  'box.',
              sure: 'cut off: 96%',
            ),
          ],
        ),
      ),
      tab: 2,
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(
          state: kind,
          pictures: _workItemPictures(
            screens: ItemScreensLookView(
              round: 1,
              changed: 28,
              looked: 28,
              faults: [
                ItemScreensFaultView(
                  screen: 'work item',
                  caseName: 'ready',
                  width: 390,
                  theme: 'light',
                  problem:
                      'Text or a control is cut off by an edge or runs out of '
                      'its box.',
                  sure: 'cut off: 96%',
                ),
              ],
            ),
          ),
          tab: 2,
        ),
    },
  ),
  ScreenCase(
    name: 'work item · pictures · nothing to check',
    ready: () => _workItemScreen(
      pictures: _workItemPictures(
        screens: ItemScreensLookView(round: 1, changed: 28, looked: 28),
      ),
      tab: 2,
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(
          state: kind,
          pictures: _workItemPictures(
            screens: ItemScreensLookView(round: 1, changed: 28, looked: 28),
          ),
          tab: 2,
        ),
    },
  ),
  ScreenCase(
    name: 'work item · pictures · no pictures to check',
    ready: () => _workItemScreen(
      pictures: ItemPicturesModel.seeded(
        kind: ItemPicturesKind.none,
        screens: ItemScreensLookView(round: 1, changed: 0, looked: 0),
      ),
      tab: 2,
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(
          state: kind,
          pictures: ItemPicturesModel.seeded(
            kind: ItemPicturesKind.none,
            screens: ItemScreensLookView(round: 1, changed: 0, looked: 0),
          ),
          tab: 2,
        ),
    },
  ),
  // The page with the daemon's overview (work-item-overview): the read's own
  // loading, stale and error stand in the page; nothing to show and a host
  // that cannot serve the item are the page's.
  ScreenCase(
    name: 'work item · overview',
    ready: () => overviewScreen(OverviewStage.review),
    states: {
      StateKind.loading: () => _overviewAt(ItemOverviewStatus.loading),
      StateKind.stale: () => _overviewAt(ItemOverviewStatus.stale),
      StateKind.error: () => _overviewAt(ItemOverviewStatus.error),
      StateKind.empty: () =>
          overviewScreen(OverviewStage.review, state: StateKind.empty),
      StateKind.unavailable: () =>
          overviewScreen(OverviewStage.review, state: StateKind.unavailable),
      StateKind.unauthorized: () =>
          overviewScreen(OverviewStage.review, state: StateKind.unauthorized),
    },
  ),
  // The Review part (skip the review when everything passes): off, on with the
  // plan's own commands, skipped, reviewed anyway, and a long command that
  // wraps at 390.
  for (final (name, review) in [
    ('review option off', overviewReviewFixture(canChange: true)),
    (
      'review option on',
      overviewReviewFixture(
        skipIfClean: true,
        suggested: true,
        canChange: true,
        commands: ['go test ./pkg/...', 'go build ./...'],
      ),
    ),
    (
      'review option skipped',
      overviewReviewFixture(
        skipIfClean: true,
        canChange: true,
        line: 'Not reviewed, by your choice.',
      ),
    ),
    (
      'review option reviewed anyway',
      overviewReviewFixture(
        skipIfClean: true,
        canChange: true,
        line: 'Reviewed anyway: `app/main.py` is not named in the plan.',
      ),
    ),
    (
      'review option long command',
      overviewReviewFixture(
        skipIfClean: true,
        canChange: true,
        commands: [
          'go test ./web/bridge/contract/... ./web/bridge/... -run '
              'TestSomethingVeryLongIndeed -count=1 -timeout 10m',
          'go vet ./...',
        ],
        unrunnable: [
          'go test ./... && go vet ./... && go build ./cmd/marshal ./cmd/webbridge',
        ],
        line: 'Reviewed anyway: a changed file is not named in the plan.',
      ),
    ),
  ])
    ScreenCase(
      name: 'work item · $name',
      ready: () => overviewScreen(
        OverviewStage.building,
        review: review,
        onSetReview: (_) async {},
      ),
      states: {
        for (final kind in requiredStates)
          kind: () => overviewScreen(
            OverviewStage.building,
            review: review,
            onSetReview: (_) async {},
            state: kind,
          ),
      },
    ),
  // The draft's approval card carries the same Review switch as the page
  // (review option, task 6 step 5), so the card's copy of the switch, its
  // plan-suggested line and its commands are rendered too.
  ScreenCase(
    name: 'work item · review option draft card',
    ready: () => overviewScreen(
      OverviewStage.review,
      item: factoryItem(
        id: 'wo-overview',
        title: 'A thread follows its work items',
        state: 'draft',
        plan: '## Task 1: one\nDo it.\n',
      ),
      review: overviewReviewFixture(
        skipIfClean: true,
        suggested: true,
        canChange: true,
        commands: ['go test ./pkg/...'],
      ),
      onSetReview: (_) async {},
      onReview: () {},
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => overviewScreen(
          OverviewStage.review,
          item: factoryItem(
            id: 'wo-overview',
            title: 'A thread follows its work items',
            state: 'draft',
            plan: '## Task 1: one\nDo it.\n',
          ),
          review: overviewReviewFixture(
            skipIfClean: true,
            suggested: true,
            canChange: true,
            commands: ['go test ./pkg/...'],
          ),
          onSetReview: (_) async {},
          onReview: () {},
          state: kind,
        ),
    },
  ),
  // A held item's page (factory hold D18): who has it comes first, in each of
  // the ways it can be told.
  for (final (name, held) in const [
    ('held by you', _HeldCase()),
    ('held by another person', _HeldCase(caller: 'alex')),
    ('held by an agent', _HeldCase(owner: ('agent', 'release-bot'))),
    ('held with names off', _HeldCase(owner: ('unidentified', ''), caller: '')),
    ('a hold past its end time', _HeldCase(overdue: true)),
    ('a held branch that moved', _HeldCase(pushed: true, caller: 'alex')),
    ('a hold waiting for its step', _HeldCase(taking: true)),
  ])
    ScreenCase(
      name: 'work item · $name',
      ready: () => _heldScreen(held),
      states: {
        for (final state in requiredStates)
          state: () => _heldScreen(held, state: state),
      },
    ),
  // A held, ready item (W2): the hold's Release… is its page's one main button,
  // and the finish that is ready beside it is still offered without a primary
  // of its own.
  ScreenCase(
    name: 'work item · held, ready to finish',
    ready: () => _heldScreen(const _HeldCase()),
    states: {
      for (final state in requiredStates)
        state: () => _heldScreen(const _HeldCase(), state: state),
    },
  ),
  // A release onto a rewritten or missing branch is an ordinary question, with
  // both heads named (D11).
  ScreenCase(
    name: 'work item · released onto a rewritten branch',
    ready: () => _workItemScreen(
      decisionKind: 'conflict',
      decisionText:
          'The branch was rewritten while sam held it: 1a2b3c4 is not in '
          '9f8e7d6.',
    ),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(
          state: state,
          decisionKind: 'conflict',
          decisionText:
              'The branch was rewritten while sam held it: 1a2b3c4 is not in '
              'a branch that is still there.',
        ),
    },
  ),
  for (final (name, ask, mine, namesOff, refused) in const [
    ('hold', HoldAsk.take, false, false, ''),
    ('hold with names off', HoldAsk.take, false, true, ''),
    ('extend a hold', HoldAsk.extend, true, false, ''),
    ('release a hold', HoldAsk.release, true, false, ''),
    ('take over a hold', HoldAsk.takeOver, false, false, ''),
    (
      'take over, changed by someone else',
      HoldAsk.takeOver,
      false,
      false,
      'This item changed. Read it again and retry.',
    ),
  ])
    ScreenCase(
      name: 'sheet · $name',
      ready: () =>
          _holdSheet(ask, mine: mine, namesOff: namesOff, refused: refused),
      states: {
        for (final state in requiredStates)
          state: () => _workItemScreen(state: state),
      },
    ),
  // A stopped run with its progress: the pull request and the implementer's
  // model in the meta and the Agents table, a plan with a step done and one
  // where it stopped, and the failed tone for a stop that nobody decided.
  ScreenCase(
    name: 'work item · a stopped run with progress',
    ready: () => _workItemScreen(
      itemState: 'stopped',
      decisionKind: 'worker_failed',
      resumedWorker: true,
      progressed: true,
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(
          state: kind,
          itemState: 'stopped',
          decisionKind: 'worker_failed',
          resumedWorker: true,
          progressed: true,
        ),
    },
  ),
  // A stopped item nobody is asked about: the chip and the Why block take the
  // failed tone (red), not the attention one.
  ScreenCase(
    name: 'work item · a stopped run in the failed tone',
    ready: () => _workItemScreen(
      itemState: 'stopped',
      decisionKind: null,
      resumedWorker: true,
      progressed: true,
      failedStop: true,
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(
          state: kind,
          itemState: 'stopped',
          decisionKind: null,
          resumedWorker: true,
          progressed: true,
          failedStop: true,
        ),
    },
  ),
  // An implementer that was parked and then resumed and is working: its spawn
  // completed long ago, so the Studio reads its newest effect
  // (resumed-worker-transcript).
  ScreenCase(
    name: 'work item · a resumed worker',
    ready: () => _workItemScreen(
      itemState: 'implementing',
      decisionKind: null,
      resumedWorker: true,
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(
          state: kind,
          itemState: 'implementing',
          decisionKind: null,
          resumedWorker: true,
        ),
    },
  ),
  // The steps a worker could not do and left for a person (design D4): the
  // page lists them under their own heading, and a ready item counts them in
  // its Ready to merge row, so nothing is forgotten after the merge.
  ScreenCase(
    name: 'work item · left for a person',
    ready: () =>
        _workItemScreen(itemState: 'ready', leftForPerson: leftForPersonSteps),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(
          state: kind,
          itemState: 'ready',
          leftForPerson: leftForPersonSteps,
        ),
    },
  ),
  ScreenCase(
    name: 'work item · who does the work · default',
    ready: () => _itemModelScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _itemModelScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'work item · who does the work · chosen model',
    ready: () => _itemModelScreen(variant: 'chosen'),
    states: {
      for (final kind in requiredStates)
        kind: () => _itemModelScreen(state: kind, variant: 'chosen'),
    },
  ),
  ScreenCase(
    name: 'work item · who does the work · review waits for its provider',
    ready: () => _itemModelScreen(variant: 'review'),
    states: {
      for (final kind in requiredStates)
        kind: () => _itemModelScreen(state: kind, variant: 'review'),
    },
  ),
  ScreenCase(
    name: 'work item · who does the work · sheet',
    ready: () => _itemModelSheetScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _itemModelScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'work item · who does the work · sheet with a chosen model',
    ready: () => _itemModelSheetScreen(follows: false, currentThinking: 'low'),
    states: {
      for (final kind in requiredStates)
        kind: () => _itemModelScreen(state: kind, variant: 'chosen'),
    },
  ),
  // The same order with nothing left for a person: no heading and nothing
  // counted, which is the page every item drew before the list existed.
  ScreenCase(
    name: 'work item · nothing left for a person',
    ready: () => _workItemScreen(itemState: 'ready'),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(state: kind, itemState: 'ready'),
    },
  ),
  // A plan change waiting for the person (plan change review plan, task 2):
  // the approved plan against the proposed one as changed lines, the
  // assessment's state — "Not assessed", which is what the shipped daemon's
  // proposals carry — and who proposed it. The card's three commands are
  // wired, so the Authorize sheet, Reject and Withdraw are drawn.
  ScreenCase(
    name: 'work item · a plan change waiting',
    ready: () => _workItemScreen(
      itemState: 'implementing',
      decisionKind: null,
      proposals: [planProposal()],
      planChangeActions: true,
    ),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(
          state: state,
          itemState: 'implementing',
          decisionKind: null,
          proposals: [planProposal()],
          planChangeActions: true,
        ),
    },
  ),
  // The same change with a planner's judgement on it: the card says what the
  // assessment recommends, and the sheet's defaults follow it.
  ScreenCase(
    name: 'work item · a plan change assessed',
    ready: () => _workItemScreen(
      itemState: 'implementing',
      decisionKind: null,
      proposals: [
        planProposal(
          assessmentState: 'assessed',
          assessment: planChangeAssessment,
        ),
      ],
      planChangeActions: true,
    ),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(
          state: state,
          itemState: 'implementing',
          decisionKind: null,
          proposals: [
            planProposal(
              assessmentState: 'assessed',
              assessment: planChangeAssessment,
            ),
          ],
          planChangeActions: true,
        ),
    },
  ),
  // Authorized but not yet applied: the change applies at the item's next
  // step, and the decision the item is stopped on is Retry beside it.
  ScreenCase(
    name: 'work item · a plan change authorized',
    ready: () => _workItemScreen(
      itemState: 'needs_input',
      decisionKind: 'worker_failed',
      proposals: [planProposal(status: 'authorized')],
      planChangeActions: true,
    ),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(
          state: state,
          itemState: 'needs_input',
          decisionKind: 'worker_failed',
          proposals: [planProposal(status: 'authorized')],
          planChangeActions: true,
        ),
    },
  ),
  // A ready item whose merge waits on a need (factory reliability 10): the
  // card names the need by short id and title, opens it, and draws Merge and
  // complete disabled with the sentence that says what brings it.
  ScreenCase(
    name: 'work item · merges after a need',
    ready: _stackedFinish,
    states: {
      for (final kind in requiredStates)
        kind: () => _stackedFinish(state: kind),
    },
  ),
  // The retarget window: every need has merged and the bridge has not yet
  // moved the pull request onto the target branch, so the merge waits on that.
  ScreenCase(
    name: 'work item · waiting for the retarget',
    ready: () => _stackedFinish(retargeting: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _stackedFinish(state: kind, retargeting: true),
    },
  ),
  // The other direction: a need whose own finish says which work its merge
  // unblocks.
  ScreenCase(
    name: 'work item · a need others wait on',
    ready: () => _needWithDependents(),
    states: {
      for (final kind in requiredStates)
        kind: () => _needWithDependents(state: kind),
    },
  ),
  // A ready stack on the item built on another, and on the item at the bottom
  // (factory-merge-stack M11, M12).
  ScreenCase(
    name: 'work item · a ready stack',
    ready: () => _stackItemScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _stackItemScreen(screenState: kind),
    },
  ),
  ScreenCase(
    name: 'work item · the bottom of a stack',
    ready: () => _stackItemScreen(state: 'bottom'),
    states: {
      for (final kind in requiredStates)
        kind: () => _stackItemScreen(state: 'bottom', screenState: kind),
    },
  ),
  // Where a running and a stopped stack stand on every item it covers (M9).
  ScreenCase(
    name: 'work item · a running stack',
    ready: () => _stackItemScreen(state: 'running'),
    states: {
      for (final kind in requiredStates)
        kind: () => _stackItemScreen(state: 'running', screenState: kind),
    },
  ),
  ScreenCase(
    name: 'work item · a stopped stack',
    ready: () => _stackItemScreen(state: 'stopped'),
    states: {
      for (final kind in requiredStates)
        kind: () => _stackItemScreen(state: 'stopped', screenState: kind),
    },
  ),
  // The confirmation sheet for a ready stack, its blocked variant, and the
  // progress card in each state (M3, M9–M10).
  ScreenCase(
    name: 'factory · stack merge sheet',
    ready: () => _stackMergeSheet(),
    states: {
      for (final kind in requiredStates)
        kind: () => _stackMergeSheet(state: kind),
    },
  ),
  ScreenCase(
    name: 'factory · stack merge sheet · blocked',
    ready: () => _stackMergeSheet(blocked: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _stackMergeSheet(state: kind, blocked: true),
    },
  ),
  ScreenCase(
    name: 'factory · stack progress card',
    ready: () => _stackProgressCard(),
    states: {
      for (final kind in requiredStates)
        kind: () => _stackProgressCard(state: kind.name),
    },
  ),
  ScreenCase(
    name: 'factory · stack progress card · stopped',
    ready: () => _stackProgressCard(state: 'stopped'),
    states: {
      for (final kind in requiredStates)
        kind: () => _stackProgressCard(state: kind.name),
    },
  ),
  // A worker parked on a request for the person (factory reliability finding
  // 7): the item page draws the request where the item is shown, naming the
  // worker that waits, so a person told the item needs them has it to answer
  // there.
  ScreenCase(
    name: 'work item · a reviewer waits on a consent',
    ready: () => _workItemScreen(workerAsk: _reviewerConsent),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(state: kind, workerAsk: _reviewerConsent),
    },
  ),
  // Two workers parked at once — the implementer asks a question and the
  // reviewer waits on a consent. Both cards carry the same request id, which is
  // unique only within a session, so the page proves the keys do not collide.
  ScreenCase(
    name: 'work item · two workers wait',
    ready: () => _workItemScreen(workerAsk: _twoWorkerAsks),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(state: kind, workerAsk: _twoWorkerAsks),
    },
  ),
  // A draft with the action that ends it (factory-authoring 1 §4.3): the
  // control is offered on a draft alone, and a host that wired no action draws
  // a page that only reads.
  ScreenCase(
    name: 'work item · a draft to discard',
    ready: () => _workItemScreen(itemState: 'draft', discardable: true),
    states: {
      for (final kind in requiredStates)
        kind: () =>
            _workItemScreen(state: kind, itemState: 'draft', discardable: true),
    },
  ),
  // An item whose journal names who did each thing (who-did-what D3): the
  // timeline says "alice", and an event with no person reads as it did before.
  ScreenCase(
    name: 'work item · who did it',
    ready: () => _workItemScreen(named: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(state: kind, named: true),
    },
  ),
  // The item's whole history as the sheet the page opens behind "All
  // activity", over the legible-history item: the one surface a shot sees that
  // draws the timeline rows, the automatic mark included (factory auto-settle
  // R3). Its state cases are the page it is opened from, as the discard
  // confirmation's are.
  ScreenCase(
    name: 'work item · the activity sheet',
    ready: _activitySheet,
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(state: kind, legible: true),
    },
  ),
  // The confirmation that action opens, with the drafts that go with it: a
  // dependent that cannot travel is named with what to do about it. Its state
  // cases are the page it is opened from, which is where a state is shown — a
  // sheet has no data of its own to be loading.
  ScreenCase(
    name: 'work item · the discard confirmation',
    ready: _discardSheet,
    states: {
      for (final kind in requiredStates)
        kind: () =>
            _workItemScreen(state: kind, itemState: 'draft', discardable: true),
    },
  ),
  // The page a discarded draft is left as: it says who ended it and why, keeps
  // its plan, and offers no actions (factory-authoring 1 D4).
  ScreenCase(
    name: 'work item · discarded',
    ready: () => _workItemScreen(
      itemState: 'discarded',
      discardedReason: 'the plan was written for the wrong repository',
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(
          state: kind,
          itemState: 'discarded',
          discardedReason: 'the plan was written for the wrong repository',
        ),
    },
  ),
  // A draft built from files, whose Plan tab says where each came from and
  // offers to re-read them (factory-authoring 4 D2).
  ScreenCase(
    name: 'work item · a sourced spec',
    ready: () => _workItemScreen(itemState: 'draft', specFrom: _specSource),
    states: {
      for (final kind in requiredStates)
        kind: () => _workItemScreen(
          state: kind,
          itemState: 'draft',
          specFrom: _specSource,
        ),
    },
  ),
  // What a work item waits for, one case per decision kind (factory decision
  // 7): a failure it retries, and an outcome nobody knows that it reconciles.
  // The question it answers is the case above.
  for (final (name, kind) in const [('a failure', 'worker_failed')])
    ScreenCase(
      name: 'work item · $name',
      ready: () => _workItemScreen(decisionKind: kind),
      states: {
        for (final state in requiredStates)
          state: () => _workItemScreen(state: state, decisionKind: kind),
      },
    ),
  // A finding both sides disagree about, the implementer disputing it and the
  // reviewer rejecting the dispute: the person chooses which side is right
  // (factory finding dialogue D3).
  ScreenCase(
    name: 'work item · a finding dispute',
    ready: () => _workItemScreen(decisionKind: 'finding_dispute'),
    states: {
      for (final state in requiredStates)
        state: () =>
            _workItemScreen(state: state, decisionKind: 'finding_dispute'),
    },
  ),
  // A plan that requires checks its forge can never report: the person goes on
  // without them, or stops (checks the forge cannot report, F2).
  ScreenCase(
    name: 'work item · checks the forge cannot report',
    ready: () => _workItemScreen(decisionKind: 'checks_cannot_report'),
    states: {
      for (final state in requiredStates)
        state: () =>
            _workItemScreen(state: state, decisionKind: 'checks_cannot_report'),
    },
  ),
  // An unknown outcome after a worker's turn: the stop names the worker.
  ScreenCase(
    name: 'work item · an unknown outcome',
    ready: () =>
        _workItemScreen(decisionKind: 'recovery', uncertainStep: 'implement'),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(
          state: state,
          decisionKind: 'recovery',
          uncertainStep: 'implement',
        ),
    },
  ),
  // An unknown outcome at a bridge step: the stop names the step, and says no
  // worker is involved.
  ScreenCase(
    name: 'work item · a recovery at a restack',
    ready: () =>
        _workItemScreen(decisionKind: 'recovery', uncertainStep: 'restack'),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(
          state: state,
          decisionKind: 'recovery',
          uncertainStep: 'restack',
        ),
    },
  ),
  // An unknown outcome whose worker's runtime is still live: the attestation
  // would be refused, so the card offers to stop the worker and record it
  // stopped instead (web/bridge/factory_stop_worker.go).
  ScreenCase(
    name: 'work item · a live worker to stop',
    ready: () => _workItemScreen(
      decisionKind: 'recovery',
      stopWorker: true,
      status: _liveWorkerStatus(),
    ),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(
          state: state,
          decisionKind: 'recovery',
          stopWorker: true,
          status: _liveWorkerStatus(),
        ),
    },
  ),
  // A paused item (factory pause and close D1, D3): its card offers Resume
  // (primary) and Close, and Close asks for the reason and whether to close
  // the pull request through the same in-place form the retry uses.
  ScreenCase(
    name: 'work item · paused',
    ready: () => _workItemScreen(paused: true),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(state: state, paused: true),
    },
  ),
  // A delivery choice: the completion merged the delivery pull request, and
  // the person says what the continued run does next — finish here, keep going
  // in a new pull request, or hand over to a new item, the last two with a
  // brief. A host that cannot send one draws none of the three; this one can.
  ScreenCase(
    name: 'work item · a delivery choice',
    ready: () => _workItemScreen(
      decisionKind: 'delivery_decision',
      deliveryChoice: true,
    ),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(
          state: state,
          decisionKind: 'delivery_decision',
          deliveryChoice: true,
        ),
    },
  ),
  // A merged delivery waiting on its choice: the delivery pull request merged
  // and the run waits on the person, so the item reads as merged rather than
  // as work still going (factory reliability, finding 3).
  ScreenCase(
    name: 'work item · a merged delivery waiting on you',
    ready: () => _workItemScreen(
      decisionKind: 'delivery_decision',
      deliveryChoice: true,
      deliveryMerged: true,
    ),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(
          state: state,
          decisionKind: 'delivery_decision',
          deliveryChoice: true,
          deliveryMerged: true,
        ),
    },
  ),
  // The run kept going in a new pull request after its delivery merged: the
  // item holds the record of that choice and waits on nothing.
  ScreenCase(
    name: 'work item · a delivery chosen',
    ready: () => _workItemScreen(
      itemState: 'implementing',
      decisionKind: null,
      delivery: const contract.FactoryDeliveryRecord(
        choice: 'new_pr',
        brief: 'Add the docs the review asked for',
        at: '2026-11-17T04:10:00Z',
        branch: 'marshal/factory/item-8-r2',
      ),
    ),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(
          state: state,
          itemState: 'implementing',
          decisionKind: null,
          delivery: const contract.FactoryDeliveryRecord(
            choice: 'new_pr',
            brief: 'Add the docs the review asked for',
            at: '2026-11-17T04:10:00Z',
            branch: 'marshal/factory/item-8-r2',
          ),
        ),
    },
  ),
  // The merge of a reviewed item whose own run is still in a turn: the
  // confirmation asks what happens to that run, and stopping it is offered
  // first, because a merge finishes the item (factory reliability, finding 3).
  ScreenCase(
    name: 'work item · merge with an active run',
    ready: () => _mergeRunSheet(),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(state: state, activeRun: true),
    },
  ),
  // An ownership conflict: the pull request's head moved outside the factory's
  // journal, so the card offers adopting the head the forge reports beside its
  // retry (web/bridge/factory_adopt_head.go).
  ScreenCase(
    name: 'work item · an ownership conflict',
    ready: () => _workItemScreen(decisionKind: 'conflict', adoptHead: true),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(
          state: state,
          decisionKind: 'conflict',
          adoptHead: true,
        ),
    },
  ),
  // The three stops the bridge can explain in words (factory-legibility D3):
  // a report it could not read, a forge it cannot reach, and rounds it has
  // spent. Each is built with the status the card reads its copy from.
  ScreenCase(
    name: 'work item · a rejected report',
    ready: () => _workItemScreen(
      decisionKind: 'worker_failed',
      legible: true,
      status: _workItemStatus(
        cause: 'report_rejected',
        next: 'publish',
        unpushed: 2,
        unpushedKnown: true,
        worker: const contract.FactoryWorkerStatus(
          agentID: 'agent-imp',
          role: 'implementer',
          state: 'parked',
        ),
      ),
    ),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(
          state: state,
          decisionKind: 'worker_failed',
          legible: true,
          status: _workItemStatus(
            cause: 'report_rejected',
            next: 'publish',
            unpushed: 2,
            unpushedKnown: true,
            worker: const contract.FactoryWorkerStatus(
              agentID: 'agent-imp',
              role: 'implementer',
              state: 'parked',
            ),
          ),
        ),
    },
  ),
  ScreenCase(
    name: 'work item · GitHub unreachable',
    ready: () => _workItemScreen(
      decisionKind: 'ci_unavailable',
      legible: true,
      status: _workItemStatus(cause: 'forge_unreachable', next: 'publish'),
    ),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(
          state: state,
          decisionKind: 'ci_unavailable',
          legible: true,
          status: _workItemStatus(cause: 'forge_unreachable', next: 'publish'),
        ),
    },
  ),
  // A queued item whose repository can't be read: it has not started, and the
  // stop card names the repository and the token, never a pull request's
  // checks. The status carries the explain the bridge serves for it.
  ScreenCase(
    name: 'work item · repository unreadable',
    ready: () => _stoppedScreen(
      item: _unreadableRepositoryItem(),
      status: _repositoryUnreadableStatus(),
    ),
    states: {
      for (final state in requiredStates)
        state: () => _stoppedScreen(
          state: state,
          item: _unreadableRepositoryItem(),
          status: _repositoryUnreadableStatus(),
        ),
    },
  ),
  ScreenCase(
    name: 'work item · rounds used up',
    ready: () => _workItemScreen(
      decisionKind: 'exhausted',
      legible: true,
      status: _workItemStatus(
        next: 'implement',
        nextRound: 3,
        retryNeedsRounds: true,
      ),
    ),
    states: {
      for (final state in requiredStates)
        state: () => _workItemScreen(
          state: state,
          decisionKind: 'exhausted',
          legible: true,
          status: _workItemStatus(
            next: 'implement',
            nextRound: 3,
            retryNeedsRounds: true,
          ),
        ),
    },
  ),
  // A stop on known findings (design C5), the three states a person meets it
  // in: rounds that are not converging, the round allowance used up on a
  // finding no acceptance may pass, and a card whose acceptance the bridge
  // refused in its own words.
  ScreenCase(
    name: 'work item · not converging',
    ready: () => _stoppedScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(state: kind),
    },
  ),
  // A second look quick decisions took at a review's nits (spec O5, O6):
  // two raised nits among six, marked and listed first in the On mode, and
  // the same answers named in one line in Record only.
  ScreenCase(
    name: 'work item · second look at nits',
    ready: () => _stoppedScreen(
      item: _secondLookItem(),
      secondLook: _secondLookAnswer('on'),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(
          state: kind,
          item: _secondLookItem(),
          secondLook: _secondLookAnswer('on'),
        ),
    },
  ),
  ScreenCase(
    name: 'work item · second look at nits · record only',
    ready: () => _stoppedScreen(
      item: _secondLookItem(),
      secondLook: _secondLookAnswer('record'),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(
          state: kind,
          item: _secondLookItem(),
          secondLook: _secondLookAnswer('record'),
        ),
    },
  ),
  // The retry's reason pre-filled from the bridge's brief (retry guidance):
  // the form opens with the findings that keep the item from converging,
  // and opens with `Continue` when the bridge serves none.
  ScreenCase(
    name: 'work item · retry brief',
    ready: () => _stoppedScreen(
      status: _workItemStatus(
        retryNeedsRounds: true,
        retryBrief:
            'The reviews keep finding the following. Fix each one, and say '
            'in your report how each is fixed:\n'
            '- [should-fix] A finding the rounds kept finding '
            '(app/lib/src/ui/factory/item_asks.dart:130): the body.\n',
      ),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(
          state: kind,
          status: _workItemStatus(
            retryNeedsRounds: true,
            retryBrief:
                'The reviews keep finding the following. Fix each one, and '
                'say in your report how each is fixed:\n'
                '- [should-fix] A finding the rounds kept finding '
                '(app/lib/src/ui/factory/item_asks.dart:130): the body.\n',
          ),
        ),
    },
  ),
  ScreenCase(
    name: 'work item · no retry brief',
    ready: () =>
        _stoppedScreen(status: _workItemStatus(retryNeedsRounds: true)),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(
          state: kind,
          status: _workItemStatus(retryNeedsRounds: true),
        ),
    },
  ),
  // A stop told plainly (factory decision cards R1, R3): the explain is the
  // card's what, its cause a pill beside the wait, the tried list its body,
  // the recommended action the first primary, and the raw reason behind
  // Details. One case per cause, one waiting card, and one item without an
  // explain, which keeps the rendering it had.
  for (final (cause, what) in const [
    ('environment', 'The worker’s turn ended without finishing.'),
    ('model', 'The worker’s turn ended without finishing.'),
    ('code', 'Reviews keep finding the same kind of problem.'),
    ('plan', 'The worker asked a question.'),
    ('external', 'The item stopped.'),
    ('conflict', 'The pull request changed outside the factory.'),
    ('unknown', 'The item stopped.'),
  ])
    ScreenCase(
      name: 'work item · explain · $cause',
      ready: () => _stoppedScreen(
        status: _workItemStatus(
          explain: _workItemExplain(cause: cause, what: what),
        ),
      ),
      states: {
        for (final kind in requiredStates)
          kind: () => _stoppedScreen(
            state: kind,
            status: _workItemStatus(
              explain: _workItemExplain(cause: cause, what: what),
            ),
          ),
      },
    ),
  ScreenCase(
    name: 'work item · explain · waiting for a need',
    ready: () => _stoppedScreen(
      status: _workItemStatus(
        explain: _workItemExplain(
          what: 'Two of the work this item builds on conflict.',
          cause: 'conflict',
          tried: null,
          waiting: 'waiting for Parser rewrite (implementing)',
          detail: 'The needs conflict with each other.',
        ),
      ),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(
          state: kind,
          status: _workItemStatus(
            explain: _workItemExplain(
              what: 'Two of the work this item builds on conflict.',
              cause: 'conflict',
              tried: null,
              waiting: 'waiting for Parser rewrite (implementing)',
              detail: 'The needs conflict with each other.',
            ),
          ),
        ),
    },
  ),
  // A kind outside the plan's own eight still gets its own sentence and
  // primary action from the admitted commands (factory decision cards R1).
  ScreenCase(
    name: 'work item · explain · merge cap',
    ready: () => _stoppedScreen(
      item: _mergeCapItem(),
      status: _workItemStatus(
        retryNeedsMerges: true,
        explain: _workItemExplain(
          what: 'The work used all the conflict merges it was allowed.',
          cause: 'unknown',
          recommendReason: '',
          alternatives: const [
            ('stop', 'Pause', 'ends the item; its branch stays'),
            (
              'set_route',
              'Change the model',
              'changes the model for the next step',
            ),
          ],
          detail: 'main has moved 3 times; the conflict-merge cap is reached',
        ),
      ),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(
          state: kind,
          item: _mergeCapItem(),
          status: _workItemStatus(
            retryNeedsMerges: true,
            explain: _workItemExplain(
              what: 'The work used all the conflict merges it was allowed.',
              cause: 'unknown',
              recommendReason: '',
              alternatives: const [
                ('stop', 'Pause', 'ends the item; its branch stays'),
                (
                  'set_route',
                  'Change the model',
                  'changes the model for the next step',
                ),
              ],
              detail:
                  'main has moved 3 times; the conflict-merge cap is reached',
            ),
          ),
        ),
    },
  ),
  ScreenCase(
    name: 'work item · explain · no progress',
    ready: () => _stoppedScreen(
      status: _workItemStatus(
        explain: _workItemExplain(
          what: 'A repair attempt changed nothing.',
          cause: 'unknown',
          alternatives: const [
            ('stop', 'Pause', 'ends the item; its branch stays'),
          ],
          detail: 'repair did not change the tracked tree',
        ),
      ),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(
          state: kind,
          status: _workItemStatus(
            explain: _workItemExplain(
              what: 'A repair attempt changed nothing.',
              cause: 'unknown',
              alternatives: const [
                ('stop', 'Pause', 'ends the item; its branch stays'),
              ],
              detail: 'repair did not change the tracked tree',
            ),
          ),
        ),
    },
  ),
  // A refused command keeps its words under the explained card (the card's
  // own refusal feedback is not lost in the explain branch).
  ScreenCase(
    name: 'work item · explain · retry refused',
    ready: () => _RefusedRetry(
      item: _notConvergingItem(),
      status: _workItemStatus(explain: _workItemExplain()),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(
          state: kind,
          status: _workItemStatus(explain: _workItemExplain()),
        ),
    },
  ),
  ScreenCase(
    name: 'work item · stop without an explain',
    ready: () =>
        _stoppedScreen(status: _workItemStatus(retryNeedsRounds: true)),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(
          state: kind,
          status: _workItemStatus(retryNeedsRounds: true),
        ),
    },
  ),
  ScreenCase(
    name: 'work item · exhausted with a blocking finding',
    ready: () => _stoppedScreen(item: _exhaustedOnABlocker()),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(state: kind, item: _exhaustedOnABlocker()),
    },
  ),
  ScreenCase(
    name: 'work item · accept refused',
    ready: () => _refusedAcceptance(),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(state: kind),
    },
  ),
  // A stop at the conflict-merge cap (design D3, D7): the card says how many
  // merges main has cost, and its grant adds merges. Both stop cards carry
  // the screen's own states and the bridge's refusal of their retry.
  ScreenCase(
    name: 'work item · merge cap',
    ready: () => _stoppedScreen(
      item: _mergeCapItem(),
      status: _workItemStatus(retryNeedsMerges: true),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(
          state: kind,
          item: _mergeCapItem(),
          status: _workItemStatus(retryNeedsMerges: true),
        ),
    },
  ),
  ScreenCase(
    name: 'work item · merge cap refused',
    ready: () => _refusedRetry(
      _mergeCapItem(),
      status: _workItemStatus(retryNeedsMerges: true),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(
          state: kind,
          item: _mergeCapItem(),
          status: _workItemStatus(retryNeedsMerges: true),
        ),
    },
  ),
  ScreenCase(
    name: 'work item · rounds used up refused',
    ready: () => _refusedRetry(
      _exhaustedOnABlocker(),
      status: _workItemStatus(retryNeedsRounds: true),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(
          state: kind,
          item: _exhaustedOnABlocker(),
          status: _workItemStatus(retryNeedsRounds: true),
        ),
    },
  ),
  // The item panel's round list and the line summing what the rounds were
  // spent on (design D7): one row per round, each naming its causes.
  ScreenCase(
    name: 'work item · rounds',
    ready: () => _stoppedScreen(item: _roundsListItem()),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(state: kind, item: _roundsListItem()),
    },
  ),
  // A step that failed the same way three times (journal-size design J3).
  ScreenCase(
    name: 'work item · failing repeatedly',
    ready: () => _stoppedScreen(item: _repeatedFailureItem()),
    states: {
      for (final kind in requiredStates)
        kind: () => _stoppedScreen(state: kind, item: _repeatedFailureItem()),
    },
  ),
  // The plan a planning thread hands to the factory (external agents plan 5,
  // task 7): its form, the files it may carry, a newer answer, the paths a
  // capture refused, and a review refused because the branch moved.
  ScreenCase(
    name: 'plan handoff',
    ready: () => _planHandoffSheet(),
    states: {
      for (final kind in requiredStates)
        kind: () => _planHandoffSheet(state: kind),
    },
  ),
  ScreenCase(
    name: 'plan handoff · files',
    ready: () => _planHandoffSheet(files: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _planHandoffSheet(state: kind, files: true),
    },
  ),
  ScreenCase(
    name: 'plan handoff · a newer answer',
    ready: () => _planHandoffSheet(newer: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _planHandoffSheet(state: kind, newer: true),
    },
  ),
  ScreenCase(
    name: 'plan handoff · refused files',
    ready: () => _planRefusals(),
    states: {
      for (final kind in requiredStates)
        kind: () => _planHandoffSheet(state: kind),
    },
  ),
  ScreenCase(
    name: 'plan handoff · a moved branch',
    ready: () => _movedBranch(),
    states: {
      for (final kind in requiredStates)
        kind: () => _planHandoffSheet(state: kind),
    },
  ),
  // A handoff kept as a working draft (F6 decision 10, task 5): the sheet says
  // where the draft stands — saved, in conflict, refused by the bridge, or with
  // an outcome nobody knows — and the composer lists what a person can reopen.
  ScreenCase(
    name: 'handoff · a working draft',
    ready: () => _workingDraftSheet(),
    states: {
      for (final kind in requiredStates)
        kind: () => _workingDraftSheet(state: kind),
    },
  ),
  ScreenCase(
    name: 'handoff · a conflict',
    ready: () => _workingDraftSheet(conflict: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _workingDraftSheet(state: kind, conflict: true),
    },
  ),
  ScreenCase(
    name: 'handoff · a refused conversion',
    ready: () => _workingDraftSheet(refused: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _workingDraftSheet(state: kind, refused: true),
    },
  ),
  ScreenCase(
    name: 'handoff · an unknown outcome',
    ready: () => _workingDraftSheet(uncertain: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _workingDraftSheet(state: kind, uncertain: true),
    },
  ),
  ScreenCase(
    name: 'composer · drafts',
    ready: () => _composer(),
    states: {
      for (final kind in requiredStates) kind: () => _composer(state: kind),
    },
  ),
  ScreenCase(
    name: 'composer · no drafts',
    ready: () => _composer(drafts: false),
    states: {
      for (final kind in requiredStates)
        kind: () => _composer(state: kind, drafts: false),
    },
  ),
  ScreenCase(
    name: 'composer · external agent options',
    ready: () => _externalComposer(withOptions: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _externalComposer(withOptions: true, state: kind),
    },
  ),
  ScreenCase(
    name: 'composer · external agent without options',
    ready: () => _externalComposer(withOptions: false),
    states: {
      for (final kind in requiredStates)
        kind: () => _externalComposer(withOptions: false, state: kind),
    },
  ),
  ScreenCase(
    name: 'composer · marshal options',
    ready: () => _marshalComposer(),
    states: {
      for (final kind in requiredStates)
        kind: () => _marshalComposer(state: kind),
    },
  ),
  ScreenCase(
    name: 'composer · marshal model menu',
    ready: () => const _ComposerWithModelMenu(),
    states: {
      for (final kind in requiredStates)
        kind: () => _ComposerWithModelMenu(state: kind),
    },
  ),
  ScreenCase(
    name: 'plan run',
    ready: () => _runScreen(),
    states: {
      for (final kind in requiredStates) kind: () => _runScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'project · work',
    ready: () => _projectScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _projectScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'project · backlog',
    ready: () => _projectScreen(tab: 1),
    states: {
      for (final kind in requiredStates)
        kind: () => _projectScreen(tab: 1, state: kind),
    },
  ),
  ScreenCase(
    name: 'project · automations',
    ready: () => _projectScreen(tab: 2),
    states: {
      for (final kind in requiredStates)
        kind: () => _projectScreen(tab: 2, state: kind),
    },
  ),
  ScreenCase(
    name: 'project · defaults · marshal access',
    ready: () => _projectScreen(tab: 3),
    states: {
      for (final kind in requiredStates)
        kind: () => _projectScreen(tab: 3, state: kind),
    },
  ),
  ScreenCase(
    name: 'project · defaults · marshal access stale',
    ready: () =>
        _projectScreen(tab: 3, access: MarshalAccessModel.fixture(stale: true)),
    states: {
      for (final kind in requiredStates)
        kind: () => _projectScreen(tab: 3, state: kind),
    },
  ),
  ScreenCase(
    name: 'project · defaults · marshal access read-only',
    ready: () => _projectScreen(
      tab: 3,
      access: MarshalAccessModel.fixture(
        view: marshalAccessFixture(editable: false),
      ),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _projectScreen(tab: 3, state: kind),
    },
  ),
  ScreenCase(
    name: 'project · defaults · picture review off',
    ready: () => _pictureReviewSheet(opened: false),
    states: {
      for (final kind in requiredStates)
        kind: () => _pictureReviewSheet(opened: false, state: kind),
    },
  ),
  ScreenCase(
    name: 'project · defaults · picture review',
    ready: () => _pictureReviewSheet(),
    states: {
      for (final kind in requiredStates)
        kind: () => _pictureReviewSheet(state: kind),
    },
  ),
  ScreenCase(
    name: 'project · defaults · picture review · first look record',
    ready: () => _pictureReviewSheet(
      pictureReview: {
        'enabled': true,
        'projectUrl': 'https://app.argos-ci.com/team/site',
        'tokenRef': 'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
        'model': 'ollama-cloud/glm-5.4',
        'firstLook': 'record',
      },
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _pictureReviewSheet(
          state: kind,
          pictureReview: {
            'enabled': true,
            'projectUrl': 'https://app.argos-ci.com/team/site',
            'tokenRef': 'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
            'model': 'ollama-cloud/glm-5.4',
            'firstLook': 'record',
          },
        ),
    },
  ),
  ScreenCase(
    name: 'project · defaults · picture review token not stored',
    ready: () => _pictureReviewSheet(error: 'The token could not be stored.'),
    states: {
      for (final kind in requiredStates)
        kind: () => _pictureReviewSheet(
          error: 'The token could not be stored.',
          state: kind,
        ),
    },
  ),
  ScreenCase(
    name: 'project · defaults · marshal access without id',
    ready: () => _projectScreen(
      tab: 3,
      access: MarshalAccessModel(
        projectId: '',
        read: () async => marshalAccessFixture(),
        write: (_) async => marshalAccessFixture(),
      ),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _projectScreen(tab: 3, state: kind),
    },
  ),
  ScreenCase(
    name: 'project · health',
    ready: () => _projectScreen(tab: 4),
    states: {
      for (final kind in requiredStates)
        kind: () => _projectScreen(tab: 4, state: kind),
    },
  ),
  ScreenCase(
    name: 'project · health · folder trust',
    ready: () => _folderTrustScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _folderTrustScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'project · health · folder trust no commands',
    ready: () => _folderTrustScreen(noCommands: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _folderTrustScreen(noCommands: true, state: kind),
    },
  ),
  ScreenCase(
    name: 'thread · hooks',
    ready: () => _hooksScreen(),
    states: {
      for (final kind in requiredStates) kind: () => _hooksScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'thread · hooks · blocked recovery',
    ready: () => _hooksScreen(blocked: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _hooksScreen(blocked: true, state: kind),
    },
  ),
  ScreenCase(
    name: 'thread · hook evidence',
    ready: () => _hookEvidenceScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _hookEvidenceScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'thread · hooks header',
    ready: () => _threadHooksHeaderScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _threadHooksHeaderScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'shell',
    ready: () => _shell(),
    states: {
      for (final kind in requiredStates) kind: () => _shell(state: kind),
    },
  ),
  // The one navigation panel in each of its states (design-system.md
  // §Navigation): expanded, and slim, over the app's places and over
  // Settings' sections. Below `Layout.narrow` the expanded panel is the
  // drawer beneath the app bar.
  // The shell around Now at its boot default: the labelled sidebar, the list
  // and the detail pane side by side.
  // The phone's own tab pages: More, and the projects and threads of Chats.
  for (final (name, kind) in const [
    ('more', PlaceKind.more),
    ('chats', PlaceKind.chats),
  ])
    ScreenCase(
      name: 'shell · $name',
      ready: () => _shell(place: Place(kind)),
      states: {
        for (final state in requiredStates)
          state: () => _shell(state: state, place: Place(kind)),
      },
    ),
  ScreenCase(
    name: 'shell · now',
    ready: () => _shellNow(host: 'local', id: 'wo-rebase'),
    states: {
      for (final kind in requiredStates)
        kind: () => _shellNow(state: kind, host: 'local', id: 'wo-rebase'),
    },
  ),
  // Marshal's own pages inside the shell (marshal-opens-on-watch W3–W6,
  // marshal-page P1 to P5): Factory watch, the list as its own page and the
  // page while the threads that decide it are still being read, and an open
  // thread, with the phone's New thread, Threads count and gauge dot.
  for (final (name, place) in const [
    ('marshal', Place.marshal()),
    ('marshal waiting', Place.threads()),
    ('marshal thread', Place.talk(host: 'local', id: 't-1')),
  ])
    ScreenCase(
      name: 'shell · $name',
      ready: () => _shellMarshal(place: place),
      states: {
        for (final kind in requiredStates)
          kind: () => _shellMarshal(place: place, state: kind),
      },
    ),
  ScreenCase(
    name: 'shell · navigation expanded',
    ready: () => _shell(expanded: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _shell(state: kind, expanded: true),
    },
  ),
  ScreenCase(
    name: 'shell · settings expanded',
    ready: () => _shell(place: _settingsAt, expanded: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _shell(state: kind, place: _settingsAt, expanded: true),
    },
  ),
  ScreenCase(
    name: 'shell · settings collapsed',
    ready: () => _shell(place: _settingsAt, expanded: false),
    states: {
      for (final kind in requiredStates)
        kind: () => _shell(state: kind, place: _settingsAt, expanded: false),
    },
  ),
  ScreenCase(
    name: 'library · skills',
    ready: () => _library(tab: 0),
    states: {
      for (final kind in requiredStates)
        kind: () => _library(tab: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'library · learn',
    ready: () => _learn(),
    states: {
      for (final kind in requiredStates) kind: () => _learn(state: kind),
    },
  ),
  ScreenCase(
    name: 'library · plugins',
    ready: () => _library(tab: 1),
    states: {
      for (final kind in requiredStates)
        kind: () => _library(tab: 1, state: kind),
    },
  ),
  ScreenCase(
    name: 'library · mcp',
    ready: () => _library(tab: 2),
    states: {
      for (final kind in requiredStates)
        kind: () => _library(tab: 2, state: kind),
    },
  ),
  ScreenCase(
    name: 'library · memory',
    ready: () => _library(tab: 3),
    states: {
      for (final kind in requiredStates)
        kind: () => _library(tab: 3, state: kind),
    },
  ),
  ScreenCase(
    name: 'library · sessions',
    ready: () => _library(tab: 4),
    states: {
      for (final kind in requiredStates)
        kind: () => _library(tab: 4, state: kind),
    },
  ),
  _suggestionsCase('library · suggestions'),
  _suggestionsCase('library · suggestions · pending'),
  _suggestionsCase(
    'library · suggestions · empty',
    pending: const [],
    resolved: const [],
  ),
  _suggestionsCase(
    'library · suggestions · approved',
    pending: const [],
    resolved: const [_approvedSuggestion],
  ),
  _suggestionsCase(
    'library · suggestions · dismissed',
    pending: const [],
    resolved: const [_dismissedSuggestion],
  ),
  _suggestionsCase(
    'library · suggestions · covered',
    pending: const [],
    resolved: const [_coveredSuggestion],
  ),
  _suggestionsCase(
    'library · suggestions · undone',
    pending: const [],
    resolved: const [_undoneSuggestion],
  ),
  _suggestionsCase(
    'library · suggestions · unavailable source',
    pending: const [_unavailableSourceSuggestion],
    resolved: const [],
  ),
  _suggestionsCase(
    'library · suggestions · resolved source unavailable',
    pending: const [],
    resolved: const [_unavailableResolvedSuggestion],
  ),
  _suggestionsCase(
    'library · suggestions · stale claims',
    pending: const [],
    resolved: const [_approvedSuggestion],
    fresh: false,
  ),
  _suggestionsCase(
    'library · suggestions · approved changed memory',
    pending: const [],
    resolved: [_approvedWithStatus('changed')],
  ),
  _suggestionsCase(
    'library · suggestions · approved missing memory',
    pending: const [],
    resolved: [_approvedWithStatus('missing')],
  ),
  _suggestionsCase(
    'library · suggestions · approved unverified memory',
    pending: const [],
    resolved: [_approvedWithStatus('unverified')],
  ),
  _suggestionsCase(
    'library · suggestions · stale revision',
    error: 'suggestion revision is stale',
    fresh: true,
  ),
  _suggestionsCase(
    'library · suggestions · unavailable ledger',
    error: 'The daemon has no database for this project.',
  ),
  _suggestionDetailCase(
    'library · suggestions · resolved detail',
    resolved: const [_approvedSuggestion],
    evidence: const suggestions.SuggestionEvidence(
      available: true,
      role: 'user',
      text: 'remember to check the shared cache before reading the package',
    ),
  ),
  _suggestionDetailCase(
    'library · suggestions · resolved detail · citation loading',
    resolved: const [_approvedSuggestion],
    evidenceLoading: true,
  ),
  _suggestionDetailCase(
    'library · suggestions · resolved detail · citation error',
    resolved: const [_approvedSuggestion],
    evidenceError: 'The cited turn could not be read.',
  ),
  _suggestionDetailCase(
    'library · suggestions · resolved detail · source unavailable',
    resolved: const [_unavailableResolvedSuggestion],
    evidence: const suggestions.SuggestionEvidence(available: false),
  ),
  _suggestionDetailCase(
    'library · suggestions · resolved detail · stale memory',
    resolved: const [_approvedSuggestion],
    fresh: false,
  ),
  _preferencesCase('library · preferences'),
  _preferencesCase(
    'library · preferences · pending',
    entries: const [_pendingPreference],
  ),
  _preferencesCase(
    'library · preferences · active',
    entries: const [_manualPreference, _confirmedPreference],
  ),
  _preferencesCase('library · preferences · empty', entries: const []),
  _preferencesCase(
    'library · preferences · dismissed',
    entries: [_resolvedPreference('p-5', 'dismissed')],
  ),
  _preferencesCase(
    'library · preferences · covered',
    entries: [_resolvedPreference('p-6', 'covered')],
  ),
  _preferencesCase(
    'library · preferences · forgotten',
    entries: const [_forgottenPreference],
  ),
  _preferencesCase(
    'library · preferences · inaccessible source',
    entries: const [_unavailableSourcePreference],
  ),
  _preferencesCase('library · preferences · stale revision', stale: true),
  _preferencesCase(
    'library · preferences · unavailable ledger',
    unavailable: 'preferences unavailable: no host-local preference ledger',
  ),
  ScreenCase(
    name: 'settings · hosts',
    ready: () => _settings(section: 0),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · add',
    ready: () => _hostsAdd(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · relayed',
    ready: () => _hostsRelayed(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · down',
    ready: () => _hostsDown(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  // A host the person added by its address (native apps D1, D2): one that
  // answers, one that has stopped, and one whose proxy asked for a browser
  // sign-in this app cannot give it.
  ScreenCase(
    name: 'settings · hosts · address',
    ready: () => _hostsUrl(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · address unreachable',
    ready: () => _hostsUrl(reach: HostReach.unreachable),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · address sign-in',
    ready: () => _hostsUrl(reach: HostReach.unauthorized),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · add by address',
    ready: () => _hostsAddUrl(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · add by address · sign-in',
    ready: () => _hostsAddUrlSignIn(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · update staged',
    ready: () => _hostsStaged(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · update draining',
    ready: () => _hostsDraining(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · update preparing',
    ready: () => _hostsInstalling(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · update failed',
    ready: () => _hostsUpdateFailed(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · update reconnecting',
    ready: () => _hostsReconnecting(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · update legacy',
    ready: () => _hostsLegacy(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · update read-only',
    ready: () => _hostsReadOnly(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · update active',
    ready: () => _hostsActive(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · update staged after update',
    ready: () => _hostsStagedAfterUpdate(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · hosts · update rolling agents',
    ready: () => _hostsRolling(),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · environment designer',
    ready: () => _designer(),
    states: {
      for (final kind in requiredStates) kind: () => _designer(state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · environments',
    ready: () => _settings(section: 1),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 1, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · connections',
    ready: () => _settings(section: 2),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 2, state: kind),
    },
  ),
  // The subscription sign-in sheet (S1–S7): the code while it waits, the
  // approved subscription while its models are read and once they are, and
  // each way the sign-in can fail.
  for (final caseEntry in <String, Widget Function()>{
    'waiting': _signInWaiting,
    'signed in': _signInSignedIn,
    'reading its models': _signInReadingModels,
    'ran out': _signInRanOut,
    'refused': _signInRefused,
    'unavailable': _signInUnavailable,
    'offline': _signInOffline,
  }.entries)
    ScreenCase(
      name: 'settings · subscription · ${caseEntry.key}',
      ready: caseEntry.value,
      states: {
        for (final kind in requiredStates)
          kind: () => _settings(section: 2, state: kind),
      },
    ),
  // The subscription plans a host's providers report (subscription usage design
  // U5, decision 2): a legacy two-window plan, a current one with a balance and
  // its month window, and Codex's two windows, all drawn above the rows.
  ScreenCase(
    name: 'settings · connections · plans',
    ready: () => _settings(section: 2, plans: _plans()),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 2, state: kind, plans: _plans()),
    },
  ),
  // The same readers at the three edges decision 2 names (plan task 2): a
  // reading old enough to be stale, one whose last attempt failed while its
  // numbers stand, a provider that reports nothing, and a plan name long enough
  // to test the pillar the header draws it in where the window is narrowest.
  ScreenCase(
    name: 'settings · connections · plans · stale and failed',
    ready: () => _settings(section: 2, plans: _edgePlans()),
    states: {
      // The state cases carry the same readings but no stale one: a stale
      // marker is its own `StateMessage`, and a state case may show only the
      // state it is registered for.
      for (final kind in requiredStates)
        kind: () =>
            _settings(section: 2, state: kind, plans: _edgePlans(stale: false)),
    },
  ),
  ScreenCase(
    name: 'settings · models',
    ready: () => _settings(section: 3),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 3, state: kind),
    },
  ),
  // The first-run Models state: no provider configured, so the slots make the
  // list nonempty and the page says why they are empty and offers setup.
  ScreenCase(
    name: 'settings · models · no provider',
    ready: () => _settings(section: 3, modelsConfig: _settingsNoProvider),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(
          section: 3,
          state: kind,
          modelsConfig: _settingsNoProvider,
        ),
    },
  ),
  ScreenCase(
    name: 'settings · agents',
    ready: () => _settings(section: 5),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 5, state: kind),
    },
  ),
  for (final which in const [
    'signed in',
    'not signed in',
    'owned by someone else',
  ])
    ScreenCase(
      name: 'settings · agents detail · $which',
      ready: () => _agentDetailScreen(which),
      states: {
        for (final kind in requiredStates)
          kind: () => _agentDetailScreen(which, state: kind),
      },
    ),
  for (final (what, limited) in const [('', false), (' · limited', true)])
    ScreenCase(
      name: 'settings · agents · accounts$what',
      ready: () => _accountsPage(limited: limited),
      states: {
        for (final kind in requiredStates)
          kind: () => _accountsPage(limited: limited, state: kind),
      },
    ),
  ScreenCase(
    name: 'settings · agents · accounts · in the shell',
    ready: () => barPlace('accounts'),
    states: {
      for (final kind in requiredStates)
        kind: () => barPlace('accounts', state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · agents · accounts · sign in',
    ready: () => _signInSheet(),
    states: {
      for (final kind in requiredStates) kind: () => _signInSheet(state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · inference · order · people',
    ready: () => _peopleOrder(),
    states: {
      for (final kind in requiredStates) kind: () => _peopleOrder(state: kind),
    },
  ),
  ScreenCase(
    name: 'project · thread · only its owner sends',
    ready: () => _limitedThread(),
    states: {
      for (final kind in requiredStates)
        kind: () => _limitedThread(state: kind),
    },
  ),
  ScreenCase(
    name: 'new agent · who runs it',
    ready: () => _whoRunsIt(),
    states: {
      for (final kind in requiredStates) kind: () => _whoRunsIt(state: kind),
    },
  ),
  ScreenCase(
    name: 'project · defaults · work account',
    ready: () => _workAccount(),
    states: {
      for (final kind in requiredStates) kind: () => _workAccount(state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · agents registry',
    ready: () => _agentRegistry(),
    states: {
      for (final kind in requiredStates)
        kind: () => _agentRegistry(state: kind),
    },
  ),
  for (final (id, what) in const [
    ('goose', 'an update'),
    ('opencode', 'installed'),
    ('gemini', 'installable'),
    ('amp', 'run by hand'),
    ('zed', 'no checksum'),
    ('aider', 'not for this machine'),
    ('claude', 'signs in itself'),
  ])
    ScreenCase(
      name: 'settings · agents registry · $what',
      ready: () => _agentRegistry(selected: id),
      states: {
        for (final kind in requiredStates)
          kind: () => _agentRegistry(selected: id, state: kind),
      },
    ),
  for (final install in const [
    'downloading',
    'checking',
    'unpacking',
    'done',
    'failed',
    'cancelled',
  ])
    ScreenCase(
      name: 'settings · agents registry · install $install',
      ready: () => _agentRegistry(install: _installIn(install)),
      states: {
        for (final kind in requiredStates)
          kind: () => _agentRegistry(install: _installIn(install), state: kind),
      },
    ),
  ScreenCase(
    name: 'settings · secrets',
    ready: () => _settings(section: 6),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 6, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · network',
    ready: () => _settings(section: 7),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 7, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · network · proxy off',
    ready: () => _settings(
      section: 7,
      networkModel: NetworkModel.fixture(
        processMode: true,
        now: () => shellNow,
      ),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(
          section: 7,
          state: kind,
          networkModel: NetworkModel.fixture(
            processMode: true,
            now: () => shellNow,
          ),
        ),
    },
  ),
  ScreenCase(
    name: 'settings · network · nothing recorded',
    ready: () => _settings(
      section: 7,
      networkModel: NetworkModel.fixture(now: () => shellNow),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(
          section: 7,
          state: kind,
          networkModel: NetworkModel.fixture(now: () => shellNow),
        ),
    },
  ),
  ScreenCase(
    name: 'settings · inference · usage',
    ready: () => _settings(section: 4),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 4, state: kind),
    },
  ),
  ScreenCase(
    name: 'Inference order',
    ready: () => _inferenceOrder(agent: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _inferenceOrder(agent: true, state: kind),
    },
  ),
  // The add sheet over the Order tab (picture 3): opened from the High list.
  ScreenCase(
    name: 'Inference order · add sheet',
    ready: () => _addSheet(),
    states: {
      for (final kind in requiredStates) kind: () => _addSheet(state: kind),
    },
  ),
  // Picture 3: the sheet once a provider and its model are chosen.
  ScreenCase(
    name: 'Inference order · add sheet · provider chosen',
    ready: () => _addSheet(chosen: true),
    states: {
      for (final kind in requiredStates) kind: () => _addSheet(state: kind),
    },
  ),
  for (final (name, args) in const [
    (
      'reviews',
      (
        side: OrderSide.reviews,
        agent: false,
        full: false,
        allClosed: false,
        shared: false,
        older: false,
      ),
    ),
    (
      'agent full',
      (
        side: OrderSide.builds,
        agent: true,
        full: true,
        allClosed: false,
        shared: false,
        older: false,
      ),
    ),
    (
      'every row closed',
      (
        side: OrderSide.builds,
        agent: true,
        full: false,
        allClosed: true,
        shared: false,
        older: false,
      ),
    ),
    (
      'one shared pool',
      (
        side: OrderSide.builds,
        agent: false,
        full: false,
        allClosed: false,
        shared: true,
        older: false,
      ),
    ),
    (
      'older daemon',
      (
        side: OrderSide.builds,
        agent: false,
        full: false,
        allClosed: false,
        shared: false,
        older: true,
      ),
    ),
  ])
    ScreenCase(
      name: 'Inference order · $name',
      ready: () => _inferenceOrder(
        side: args.side,
        agent: args.agent,
        full: args.full,
        allClosed: args.allClosed,
        shared: args.shared,
        older: args.older,
      ),
      states: {
        for (final kind in requiredStates)
          kind: () => _inferenceOrder(
            side: args.side,
            agent: args.agent,
            full: args.full,
            allClosed: args.allClosed,
            shared: args.shared,
            older: args.older,
            state: kind,
          ),
      },
    ),
  ScreenCase(
    name: 'Inference order · spread the week out',
    ready: () => _inferenceOrder(day: _shareUsedDay()),
    states: {
      for (final kind in requiredStates)
        kind: () => _inferenceOrder(day: _shareUsedDay(), state: kind),
    },
  ),
  ScreenCase(
    name: 'Inference order · quick decisions',
    ready: () => _inferenceOrder(quick: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _inferenceOrder(quick: true, state: kind),
    },
  ),
  ScreenCase(
    name: 'Inference order · quick decisions · none chosen',
    ready: () => _inferenceOrder(quickNone: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _inferenceOrder(quickNone: true, state: kind),
    },
  ),
  ScreenCase(
    name: 'Inference order · quick decisions · no models',
    ready: () => _inferenceOrder(quickNoModels: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _inferenceOrder(quickNoModels: true, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · inference · order',
    ready: () => _settings(section: 4, inferenceTab: 1),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 4, state: kind, inferenceTab: 1),
    },
  ),
  ScreenCase(
    name: 'settings · inference · order · groups',
    ready: () => _groupOrder(),
    states: {
      for (final kind in requiredStates) kind: () => _groupOrder(state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · inference · order · build moved',
    ready: () => _groupOrder(moved: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _groupOrder(state: kind, moved: true),
    },
  ),
  ScreenCase(
    name: 'settings · inference · order · no groups',
    ready: () => _groupOrder(withGroup: false),
    states: {
      for (final kind in requiredStates)
        kind: () => _groupOrder(state: kind, withGroup: false),
    },
  ),
  ScreenCase(
    name: 'settings · inference · group sheet · new',
    ready: () => _groupSheet(),
    states: {
      for (final kind in requiredStates) kind: () => _groupOrder(state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · inference · group sheet · matches',
    ready: () => _groupSheet(matches: true),
    states: {
      for (final kind in requiredStates) kind: () => _groupOrder(state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · inference · group sheet · loading',
    ready: () => _groupSheet(loading: true),
    states: {
      for (final kind in requiredStates) kind: () => _groupOrder(state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · inference · group sheet · failed',
    ready: () => _groupSheet(failed: true),
    states: {
      for (final kind in requiredStates) kind: () => _groupOrder(state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · inference · default sheet · builds',
    ready: () => _defaultSheet(),
    states: {
      for (final kind in requiredStates) kind: () => _groupOrder(state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · inference · default sheet · reviews',
    ready: () => _defaultSheet(side: OrderSide.reviews),
    states: {
      for (final kind in requiredStates) kind: () => _groupOrder(state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · inference · tier sheet',
    ready: () => _tierSheet(),
    states: {
      for (final kind in requiredStates) kind: () => _groupOrder(state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · notifications',
    ready: () => _settings(section: 8),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 8, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · access',
    ready: () => _settings(section: 9),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 9, state: kind),
    },
  ),
  // The three things Access can say about who you are (who-did-what D2): the
  // proxy named you and is believed, it names nobody, and it names somebody
  // this listener cannot believe.
  ScreenCase(
    name: 'settings · access · signed in',
    ready: () => _settings(section: 9, identity: _signedInAsAlice),
    states: {
      for (final kind in requiredStates)
        kind: () =>
            _settings(section: 9, state: kind, identity: _signedInAsAlice),
    },
  ),
  ScreenCase(
    name: 'settings · access · identity not configured',
    ready: () => _settings(section: 9, identity: _noIdentityConfigured),
    states: {
      for (final kind in requiredStates)
        kind: () =>
            _settings(section: 9, state: kind, identity: _noIdentityConfigured),
    },
  ),
  ScreenCase(
    name: 'settings · access · identity not trusted',
    ready: () => _settings(section: 9, identity: _identityNotTrusted),
    states: {
      for (final kind in requiredStates)
        kind: () =>
            _settings(section: 9, state: kind, identity: _identityNotTrusted),
    },
  ),
  ScreenCase(
    name: 'settings · access · Tailscale header not trusted',
    ready: () => _settings(section: 9, identity: _tailscaleNotTrusted),
    states: {
      for (final kind in requiredStates)
        kind: () =>
            _settings(section: 9, state: kind, identity: _tailscaleNotTrusted),
    },
  ),
  ScreenCase(
    name: 'settings · general',
    ready: () => _settings(section: 10),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 10, state: kind),
    },
  ),
  ScreenCase(
    name: 'settings · factory',
    ready: () => _settings(section: 11),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 11, state: kind),
    },
  ),
  // The Settings › Factory review-stats table, with its data and each state.
  ScreenCase(
    name: 'settings · factory · review stats',
    ready: () => _settings(section: 11, reviewStats: _reviewStatsFixture()),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(
          section: 11,
          reviewStats: _reviewStatsFixture(state: kind),
        ),
    },
  ),
  // What changed on this host (who-did-what plan 3, task 2). The ready case is
  // a list with a record from every surface the daemon records.
  ScreenCase(
    name: 'settings · audit',
    ready: () => _settings(section: 12),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(section: 12, state: kind),
    },
  ),
  // The same log narrowed to one person: the filter in force is on the menu.
  ScreenCase(
    name: 'settings · audit · filtered',
    ready: () => _settings(
      section: 12,
      auditLog: AuditLogModel.fixture(
        records: _auditRecords,
        person: 'bob',
        now: () => shellNow,
      ),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(
          section: 12,
          state: kind,
          auditLog: AuditLogModel.fixture(
            records: _auditRecords,
            person: 'bob',
            now: () => shellNow,
          ),
        ),
    },
  ),
  // A refusal, which says why it was refused: the newest record is an MCP tool
  // call the bridge turned down on a 200, so its reason is read from the
  // record rather than from a status threshold.
  ScreenCase(
    name: 'settings · audit · refused',
    ready: () => _settings(
      section: 12,
      auditLog: AuditLogModel.fixture(
        records: _auditRefusedRecords,
        titles: const _FixtureAuditTitles(),
        now: () => shellNow,
      ),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(
          section: 12,
          state: kind,
          auditLog: AuditLogModel.fixture(
            records: _auditRefusedRecords,
            titles: const _FixtureAuditTitles(),
            now: () => shellNow,
          ),
        ),
    },
  ),
  // A host that keeps no audit log at all: an older daemon, which says so in
  // words rather than reporting a failed read.
  ScreenCase(
    name: 'settings · audit · no log',
    ready: () => _settings(
      section: 12,
      auditLog: AuditLogModel.fixture(noLog: true, now: () => shellNow),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _settings(
          section: 12,
          state: kind,
          auditLog: AuditLogModel.fixture(noLog: true, now: () => shellNow),
        ),
    },
  ),
  ScreenCase(
    name: 'automations · bots',
    ready: () => _automations(tab: 0),
    states: {
      for (final kind in requiredStates)
        kind: () => _automations(tab: 0, state: kind),
    },
  ),
  ScreenCase(
    name: 'automations · schedules',
    ready: () => _automations(),
    states: {
      for (final kind in requiredStates) kind: () => _automations(state: kind),
    },
  ),
  ScreenCase(
    name: 'automations · watches',
    ready: () => _automations(tab: 2),
    states: {
      for (final kind in requiredStates)
        kind: () => _automations(tab: 2, state: kind),
    },
  ),
  ScreenCase(
    name: 'automations · recipes',
    ready: () => _automations(tab: 3),
    states: {
      for (final kind in requiredStates)
        kind: () => _automations(tab: 3, state: kind),
    },
  ),
  ScreenCase(
    name: 'thread',
    ready: () => _threadScreen(),
    states: {
      for (final kind in requiredStates) kind: () => _threadScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'thread · reconnecting',
    ready: () => _reconnectingScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _reconnectingScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'thread · reconnecting · failed',
    ready: () => _reconnectingScreen(failed: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _reconnectingScreen(failed: true, state: kind),
    },
  ),
  ScreenCase(
    name: 'thread · external agent options',
    ready: () => _externalThreadScreen(withOptions: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _externalThreadScreen(withOptions: true, state: kind),
    },
  ),
  ScreenCase(
    name: 'thread · external agent without options',
    ready: () => _externalThreadScreen(withOptions: false),
    states: {
      for (final kind in requiredStates)
        kind: () => _externalThreadScreen(withOptions: false, state: kind),
    },
  ),
  ScreenCase(
    name: 'thread · external agent refused change',
    ready: () => _externalThreadScreen(withOptions: true, refused: true),
    states: {
      for (final kind in requiredStates)
        kind: () => _externalThreadScreen(
          withOptions: true,
          refused: true,
          state: kind,
        ),
    },
  ),
  ScreenCase(
    name: 'thread · marshal options',
    ready: () => _marshalThreadScreen(),
    states: {
      for (final kind in requiredStates)
        kind: () => _marshalThreadScreen(state: kind),
    },
  ),
  ScreenCase(
    name: 'thread with inspector',
    ready: () => _threadScreen(inspector: _inspectorState()),
    states: {
      for (final kind in requiredStates)
        kind: () => _threadScreen(state: kind, inspector: _inspectorState()),
    },
  ),
  ScreenCase(
    name: 'thread · overview with a work plan and five agents',
    ready: () => _threadScreen(
      store: StackStore.seeded(_overviewSnapshot()),
      inspector: _inspectorState(tab: InspectorTab.overview),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _threadScreen(
          state: kind,
          store: StackStore.seeded(_overviewSnapshot()),
          inspector: _inspectorState(tab: InspectorTab.overview),
        ),
    },
  ),
  // Session supervision (supervision plan 09): the real stack fixture in the
  // laptop layout, the plan opened for review, a child split beside its
  // parent, a parked transcript's report, missing evidence, an Inspect failure
  // and the attention variants. They share one filter for scripts/ui-shots.sh.
  _supervisionCase(
    'session supervision · overview',
    (state) => _supervisionScreen(state),
  ),
  _supervisionCase(
    'session supervision · expanded plan',
    (state) => _supervisionScreen(
      state,
      inspector: InspectorState(
        width: InspectorWidth.expanded,
        tab: InspectorTab.overview,
      ),
    ),
  ),
  _supervisionCase(
    'session supervision · split #10',
    (state) => _supervisionScreen(
      state,
      overview: false,
      side: _supervisionSidePanel(),
    ),
  ),
  _supervisionCase(
    'session supervision · historical report',
    (state) => _supervisionScreen(
      state,
      snapshot: supervisionSnapshot(historical: true),
      thread: supervisionThreadRef(closed: true),
    ),
  ),
  _supervisionCase(
    'session supervision · missing data',
    (state) =>
        _supervisionScreen(state, snapshot: supervisionSnapshot(missing: true)),
  ),
  _supervisionCase(
    'session supervision · Inspect failure',
    (state) => _supervisionScreen(
      state,
      snapshot: supervisionSnapshot(attention: true),
      thread: supervisionThreadRef(
        kind: model.ThreadKind.session,
        headline: 'A terminal is attached',
      ),
      inspector: _inspectorState(tab: InspectorTab.inspect),
      inspectorBody: (_) => InspectTab(model: _StaleInspectModel()),
    ),
  ),
  _supervisionCase(
    'session supervision · attention',
    (state) => _supervisionScreen(
      state,
      snapshot: supervisionSnapshot(attention: true),
      asks: [_supervisionAsk()],
    ),
  ),
  ScreenCase(
    name: 'thread with a review head',
    ready: () => _threadScreen(pull: _threadPull()),
    states: {
      for (final kind in requiredStates)
        kind: () => _threadScreen(state: kind, pull: _threadPull()),
    },
  ),
  // The two states a hold or a budget pause puts the thread in (agent control,
  // decisions 4 and 6): a banner above the composer, and the held line under
  // the header.
  ScreenCase(
    name: 'thread · stopped at its budget',
    ready: () => _threadScreen(asks: [_budgetAsk()]),
    states: {
      for (final kind in requiredStates)
        kind: () => _threadScreen(state: kind, asks: [_budgetAsk()]),
    },
  ),
  ScreenCase(
    name: 'thread · held',
    ready: () => _threadScreen(held: true, holdBy: 'person,terminal'),
    states: {
      for (final kind in requiredStates)
        kind: () =>
            _threadScreen(state: kind, held: true, holdBy: 'person,terminal'),
    },
  ),
  // A subagent's own screen, in each of the four states its parent's tree can
  // put it in (agent control, decisions 1–2).
  for (final childState in ChildState.values)
    ScreenCase(
      name: 'a subagent’s thread · ${childState.name}',
      ready: () => _childScreen(childState: childState),
      states: {
        for (final kind in requiredStates)
          kind: () => _childScreen(childState: childState, state: kind),
      },
    ),
  // A child read beside its parent (supervision D3): the parent's own
  // conversation and the child's panel, with its own messages and the two
  // controls it names by ID and assignment.
  for (final childState in ChildState.values)
    ScreenCase(
      name: 'a child beside its parent · ${childState.name}',
      ready: () => _childSideScreen(childState: childState),
      states: {
        for (final kind in requiredStates)
          kind: () => _childSideScreen(childState: childState, state: kind),
      },
    ),
  ScreenCase(
    name: 'thread · a send the drain queued',
    ready: () => _threadScreen(
      composer: _drainComposer(placement: DraftPlacement.queued),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _threadScreen(
          state: kind,
          composer: _drainComposer(placement: DraftPlacement.queued),
        ),
    },
  ),
  ScreenCase(
    name: 'thread · a draft the drain kept',
    ready: () =>
        _threadScreen(composer: _drainComposer(placement: DraftPlacement.kept)),
    states: {
      for (final kind in requiredStates)
        kind: () => _threadScreen(
          state: kind,
          composer: _drainComposer(placement: DraftPlacement.kept),
        ),
    },
  ),
  ScreenCase(
    name: 'thread · a command result',
    ready: () => _threadScreen(
      composer: _commandComposer(
        command: 'help',
        result: const CommandOutput(
          text: 'The commands are /help, /review and /model.',
        ),
      ),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _threadScreen(
          state: kind,
          composer: _commandComposer(
            command: 'help',
            result: const CommandOutput(
              text: 'The commands are /help, /review and /model.',
            ),
          ),
        ),
    },
  ),
  ScreenCase(
    name: 'thread · a command panel',
    ready: () => _threadScreen(
      composer: _commandComposer(
        command: 'help',
        result: const CommandOutput(
          title: 'Commands',
          footer: 'esc closes',
          rows: [
            CommandOutputRow(header: 'Chat'),
            CommandOutputRow(text: '/help', detail: 'Show the commands'),
            CommandOutputRow(
              text: '/review',
              detail: 'Review the working diff',
            ),
          ],
        ),
      ),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _threadScreen(
          state: kind,
          composer: _commandComposer(
            command: 'help',
            result: const CommandOutput(
              title: 'Commands',
              footer: 'esc closes',
              rows: [
                CommandOutputRow(header: 'Chat'),
                CommandOutputRow(text: '/help', detail: 'Show the commands'),
                CommandOutputRow(
                  text: '/review',
                  detail: 'Review the working diff',
                ),
              ],
            ),
          ),
        ),
    },
  ),
  ScreenCase(
    name: 'thread · a command refused',
    ready: () => _threadScreen(
      composer: _commandComposer(failure: 'Wait for the turn to finish.'),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _threadScreen(
          state: kind,
          composer: _commandComposer(failure: 'Wait for the turn to finish.'),
        ),
    },
  ),
  ScreenCase(
    name: 'session thread',
    ready: () => _threadScreen(
      thread: _sessionThreadRef,
      inspector: _inspectorState(tab: InspectorTab.inspect),
    ),
    states: {
      for (final kind in requiredStates)
        kind: () => _threadScreen(
          thread: _sessionThreadRef,
          inspector: _inspectorState(tab: InspectorTab.inspect),
          state: kind,
        ),
    },
  ),
  ScreenCase(
    name: 'inspector preview',
    ready: () =>
        PreviewTab(model: PreviewModel.seeded(ports: const [5173, 8080])),
    states: {
      for (final kind in requiredStates)
        kind: () => PreviewTab(
          model: PreviewModel.seeded(ports: const [5173, 8080]),
          state: kind,
        ),
    },
  ),
  ScreenCase(
    name: 'inspector inspect',
    ready: () => InspectTab(model: _inspectModel()),
    states: {
      for (final kind in requiredStates)
        kind: () => InspectTab(model: _inspectModel(), state: kind),
    },
  ),
  ScreenCase(
    name: 'inspector terminal',
    ready: () => TerminalTab(session: TerminalSession.seeded()),
    states: {
      for (final kind in requiredStates)
        kind: () => TerminalTab(session: TerminalSession.seeded(), state: kind),
    },
  ),
  ScreenCase(
    name: 'inspector files',
    ready: () => FilesTab(model: _filesModel()),
    states: {
      for (final kind in requiredStates)
        kind: () => FilesTab(model: _filesModel(), state: kind),
    },
  ),
  ScreenCase(
    name: 'inspector changes',
    ready: () => ChangesTab(model: _changesModel()),
    states: {
      for (final kind in requiredStates)
        kind: () => ChangesTab(model: _changesModel(), state: kind),
    },
  ),
  // A work item's Checks tab beside the reviewer's verdict (factory OCR D4):
  // the Open Code Review shadow section, its coverage and its findings.
  ScreenCase(
    name: 'work item checks · open code review',
    ready: () => _ocrChecksTab(),
    states: {
      for (final kind in requiredStates) kind: () => _ocrChecksTab(state: kind),
    },
  ),
  ScreenCase(
    name: 'fleet recovery',
    ready: () => _recoveryPanel(),
    states: {
      for (final kind in requiredStates)
        kind: () => _recoveryPanel(state: kind),
    },
  ),
];

/// The views that are not screens, and so have no §7 data state to handle.
///
/// They draw inside another screen — the add-a-host form the app opens on with
/// nothing reachable (native apps 3, task 1), and a command's output under the
/// composer — so they are registered here rather than in [screens]: the shape
/// loop pumps them at every width, scale and phone shape, which is what keeps
/// a layout regression in a band this small from passing quietly.
final views = <ScreenCase>[
  ScreenCase(
    name: 'backlog picker · an area',
    ready: () =>
        backlogPickerScreen(view: BacklogView.area, chosen: 6, expanded: 'n-1'),
    states: const {},
  ),
  ScreenCase(
    name: 'backlog picker · a search',
    ready: () => backlogPickerScreen(query: 'timeout', expanded: 'n-2'),
    states: const {},
  ),
  ScreenCase(
    name: 'backlog picker · nothing written',
    ready: () => backlogPickerScreen(nothingWritten: true),
    states: const {},
  ),
  ScreenCase(
    name: 'backlog picker · smaller areas',
    ready: () => backlogPickerScreen(view: BacklogView.smallerAreas),
    states: const {},
  ),
  ScreenCase(name: 'first run', ready: _firstRunScreen, states: const {}),
  ScreenCase(
    name: 'command result',
    ready: _commandResultView,
    states: const {},
  ),
  // The backlog with mixed priorities, and one entry's sheet with its
  // priority picker open (queue page D4).
  ScreenCase(
    name: 'project · backlog · priority picker',
    ready: _backlogPriorityPicker,
    states: const {},
  ),
  // Removing a project: its confirmation in each state, wide and narrow
  // through the shape loop's widths.
  for (final (name, model) in removeProjectSheetStates)
    ScreenCase(
      name: 'remove project · $name',
      ready: () => _removeProjectSheet(model: model),
      states: const {},
    ),
  ScreenCase(
    name: 'project · removed elsewhere',
    ready: () => _projectScreen(removed: true),
    states: const {},
  ),
  ScreenCase(
    name: 'add a project · with removed',
    ready: _newProjectWithRemoved,
    states: const {},
  ),
];

/// The add-a-project sheet when the host lists a project its people removed.
Widget _newProjectWithRemoved() => SingleChildScrollView(
  padding: const EdgeInsets.all(Space.s16),
  child: NewProjectForm(
    model: NewProjectModel.fixture(
      removed: const [
        RemovedProject(
          root: '/home/u/projects/kardexis',
          removedAt: '2026-12-29T09:00:00Z',
          items: 4,
          threads: 1,
        ),
      ],
    ),
  ),
);

/// One model per state of the removal confirmation, for the screen registry.
final removeProjectSheetStates = <(String, RemoveProjectModel)>[
  (
    'ready',
    RemoveProjectModel.fixture(removal: removalFixture(accessEnds: true)),
  ),
  (
    'ready · no repository',
    RemoveProjectModel.fixture(removal: removalFixture(repos: const [])),
  ),
  (
    'blocked',
    RemoveProjectModel.fixture(
      state: RemoveProjectState.blocked,
      removal: removalFixture(
        openItems: const [
          ProjectRemovalItem(
            id: 'i-1',
            title: 'Price-alert evaluation',
            state: 'implementing',
          ),
          ProjectRemovalItem(
            id: 'i-2',
            title: 'Pricing docs drift cleanup',
            state: 'draft',
          ),
        ],
      ),
    ),
  ),
  ('removing', RemoveProjectModel.fixture(state: RemoveProjectState.removing)),
  (
    'failed',
    RemoveProjectModel.fixture(
      state: RemoveProjectState.failed,
      failure: '“hello claude” did not stop in time. Nothing was changed.',
    ),
  ),
  ('loading', RemoveProjectModel.fixture(state: RemoveProjectState.loading)),
  (
    'unread',
    RemoveProjectModel.fixture(
      state: RemoveProjectState.unread,
      failure: 'The Studio could not reach the daemon.',
    ),
  ),
];

/// The removal confirmation drawn in place, as its sheet stands.
Widget _removeProjectSheet({required RemoveProjectModel model}) =>
    RemoveProjectSheet(model: model, name: 'kardexis');

/// One backlog entry's sheet with its priority picker open: the row menu a
/// person opens to set the entry's tier.
Widget _backlogPriorityPicker() => Builder(
  builder: (context) =>
      backlogEntrySheet(context, _backlogModel(), 'entry-1', now: shellNow),
);

/// The app with nothing reachable yet (native apps D3, D6): the add-a-host form
/// itself, which is what a phone with no host added opens on.
Widget _firstRunScreen() => FirstRun(
  model: HostsModel.fixture(
    const [],
    urlHosts: UrlHosts(_MemoryPreferences()),
    probeUrl: _fixtureProbe,
  ),
  onAdded: () {},
);

/// A command's answer under the composer: a panel of rows, which is the shape
/// whose height cap this change added (native apps 3, task 2).
Widget _commandResultView() => CommandResultView(
  name: 'status',
  result: const CommandOutput(
    title: '/status',
    footer: 'Read from the daemon the Studio is attached to.',
    rows: [
      CommandOutputRow(header: 'Session'),
      CommandOutputRow(text: 'a-1', detail: 'Clean up the test fixtures'),
      CommandOutputRow(text: 'step 3 of 7', detail: 'Removing the fixtures'),
      CommandOutputRow(header: 'Fleet'),
      CommandOutputRow(text: '3 agents', detail: '1 needs you'),
    ],
  ),
  onDismiss: () {},
);

/// The retained work the recovery screen shows: one record in each state the
/// operator has to tell apart (F02), the uncertain one carrying the checkout
/// whose unpublished work survived (F01).
///
/// The `empty` state is the mixed-version case: an older daemon omits the
/// recovery block entirely, so it reports no rows and no capacity, and nothing
/// is invented as "ready" (plan 1.3).
const _recoveryFixtureRows = [
  RecoveryRow(
    agentId: 'a-1',
    title: 'Retry the recovery',
    state: RecoveryState.recoveryNeedsIntervention,
    reason:
        'reattach agent a-1: restore session s-1 for agent a-1: the child no '
        'longer holds that session',
    checkout: '/home/u/.local/state/marshal/work/a-1',
    lastTurn: TurnState.turnInterrupted,
    action: RecoveryAction.recoveryActionResume,
  ),
  RecoveryRow(
    agentId: 'a-2',
    title: 'Web studio contract',
    state: RecoveryState.recoveryWaiting,
    reason: 'no agent slot was free when the daemon started',
    checkout: '/home/u/marshal',
    lastTurn: TurnState.turnUnknown,
    action: RecoveryAction.recoveryActionWait,
  ),
  RecoveryRow(
    agentId: 'a-3',
    title: 'Bump the gate',
    state: RecoveryState.recoveryRecovering,
    reason: 'restoring its session and its retained checkout',
    checkout: '/home/u/marshal',
    lastTurn: TurnState.turnUnknown,
    action: RecoveryAction.recoveryActionWait,
  ),
  RecoveryRow(
    agentId: 'a-4',
    title: 'Sort out the token sweep',
    state: RecoveryState.recoveryPaused,
    reason: 'paused by an explicit request, so recovery left it alone',
    checkout: '/home/u/marshal',
    action: RecoveryAction.recoveryActionResume,
  ),
  RecoveryRow(
    agentId: 'a-5',
    title: 'Retire the old bridge',
    state: RecoveryState.recoveryReady,
    reason: 'it was still running, so recovery reattached it',
    checkout: '/home/u/marshal',
  ),
];

const _recoveryFixtureCapacity = RecoveryCapacity(
  capacity: 2,
  running: 2,
  waiting: 1,
  recovering: 1,
  paused: 1,
  ready: 1,
  needsIntervention: 1,
);

Widget _recoveryPanel({StateKind? state}) => FleetRecoveryPanel(
  // A mixed-version daemon reports nothing: no rows and no summary.
  rows: state == StateKind.empty ? const [] : _recoveryFixtureRows,
  capacity: state == StateKind.empty ? null : _recoveryFixtureCapacity,
  state: state,
  staleAge: state == StateKind.stale ? '4m' : null,
  host: 'studio-box',
  lastSeen: state == StateKind.unavailable ? '4m' : null,
  // The daemon advertises the control, and the last resume it answered is a
  // refusal in its own words: the case that shows every line the card has.
  canControl: true,
  send: state == StateKind.stale
      ? const RecoverySend(
          agentId: 'a-1',
          pause: false,
          state: RecoverySendState.conflict,
          detail:
              'bridge: the lifecycle action does not apply to this agent: '
              'agent a-1 is waiting for a capacity slot, and the fleet admits '
              'it when one frees',
        )
      : null,
  onResume: (_) {},
  onPause: (_) {},
  onRetry: () {},
  onOpen: (_) {},
);

/// The inspector the screen cases show, with each tab's frame placeholder
/// until the task that builds that tab supplies its body.
InspectorState _inspectorState({InspectorTab tab = InspectorTab.overview}) =>
    InspectorState(tab: tab);

/// The node the inspector's Inspect tab shows.
InspectModel _inspectModel() => InspectModel.seeded(
  facts: const InspectFacts(
    title: 'edit  internal/viewmodel/testdata/index.json',
    kind: 'tool',
    actor: 'agent',
    why: 'Drop three index entries whose files no test loads',
    took: '300 ms',
    sandbox: 'restricted · network isolated',
    approval: 'auto',
    callId: 'call_8f21c0',
    output: 'Applied 1 edit. 9 lines removed.',
    arguments: '{\n  "path": "internal/viewmodel/testdata/index.json"\n}',
    thinking: ['The fold test loads stack_fold.json.'],
  ),
);

/// The workspace tree the inspector's Files tab shows.
FilesModel _filesModel() => FilesModel.seeded(
  changed: const {
    'internal/viewmodel/testdata/index.json',
    'internal/repo/symbols_test.go',
  },
  root: '/home/u/marshal',
  tree: const {
    '': [
      FileEntry(name: 'internal', dir: true, size: 0),
      FileEntry(name: 'scripts', dir: true, size: 0),
      FileEntry(name: 'AGENTS.md', dir: false, size: 900),
      FileEntry(name: 'go.mod', dir: false, size: 412),
    ],
    'internal': [
      FileEntry(name: 'repo', dir: true, size: 0),
      FileEntry(name: 'viewmodel', dir: true, size: 0),
    ],
    'internal/repo': [
      FileEntry(name: 'symbols.go', dir: false, size: 300),
      FileEntry(name: 'symbols_test.go', dir: false, size: 220),
    ],
    'internal/viewmodel': [FileEntry(name: 'detail.go', dir: false, size: 400)],
  },
  files: const {
    'internal/repo/symbols.go': 'package repo\n\nfunc Symbols() {}\n',
    'AGENTS.md': '# Marshal\n\nGuidance for agents.\n',
  },
);

/// The changes the inspector's Changes tab shows: a failed gate, two files,
/// one of them new, and the steps that changed them.
ChangesModel _changesModel() => ChangesModel.seeded(
  gate: const GateResult(
    ok: false,
    skipped: false,
    failedCommand: 'go test ./...',
    output: 'FAIL marshal/internal/app',
  ),
  gateRanAt: shellNow.subtract(const Duration(minutes: 2)),
  files: const [
    DiffFile(
      path: 'internal/viewmodel/testdata/index.json',
      added: 0,
      removed: 9,
    ),
    DiffFile(path: 'internal/repo/symbols_test.go', added: 3, removed: 11),
    DiffFile(path: 'internal/repo/fixtures.go', added: 7, removed: 0),
  ],
  diff:
      'diff --git a/internal/viewmodel/testdata/index.json '
      'b/internal/viewmodel/testdata/index.json\n'
      '--- a/internal/viewmodel/testdata/index.json\n'
      '+++ b/internal/viewmodel/testdata/index.json\n'
      '@@ -4,4 +4,1 @@\n'
      '     "fixtures": [\n'
      '-     "turn_legacy_v1.json",\n'
      '-     "turn_legacy_v2.json",\n'
      '-     "stack_old_fold.json",\n'
      '     "stack_fold.json"\n',
  steps: const [
    StepDiff(
      stepNode: 'step:1',
      turnNode: 'turn:1',
      headline: 'Removed the fixtures that are plainly dead',
      files: ['internal/viewmodel/testdata/index.json'],
      diff:
          '@@ -4,4 +4,1 @@\n     "fixtures": [\n'
          '-     "turn_legacy_v1.json",\n     "stack_fold.json"\n',
    ),
  ],
);

/// The states every screen that shows data must handle (§7). Planned is a
/// row, not a screen state, so it is not required here.
const requiredStates = {
  StateKind.loading,
  StateKind.empty,
  StateKind.stale,
  StateKind.error,
  StateKind.unavailable,
  StateKind.unauthorized,
};

/// A thread on an external agent, with the model and effort it answers on.
model.ThreadRef _externalAgentThread({
  String? modelName = 'Opus 5.6',
  String? effort = 'High',
}) => model.ThreadRef(
  host: 'local',
  id: 'a-ext',
  project: '/home/u/marshal',
  title: 'Fix the login bug',
  kind: model.ThreadKind.agent,
  status: model.ThreadStatus.idle,
  headline: 'Waiting for your next message',
  agent: 'Claude Agent',
  model: modelName,
  effort: effort,
  lastActive: DateTime.utc(2026, 11, 17, 4, 10),
);

contract.AgentOptions _agentOptions({String current = 'opus'}) =>
    contract.AgentOptions(
      options: [
        contract.AgentOption(
          id: 'model',
          category: 'model',
          name: 'Model',
          current: current,
          values: const [
            contract.AgentOptionValue(
              value: 'sonnet',
              name: 'Sonnet 5',
              description: 'Balanced',
            ),
            contract.AgentOptionValue(
              value: 'opus',
              name: 'Opus 5.6',
              description: 'Most capable',
            ),
          ],
        ),
        const contract.AgentOption(
          id: 'effort',
          category: 'thought_level',
          name: 'Effort',
          current: 'high',
          values: [
            contract.AgentOptionValue(
              value: 'low',
              name: 'Low',
              description: 'Answers quickly',
            ),
            contract.AgentOptionValue(
              value: 'high',
              name: 'High',
              description: 'Thinks more',
            ),
          ],
        ),
      ],
    );

/// An external agent's options for a fixture, read once it is built. A
/// [refused] fixture tries one change the daemon refuses, so the composer draws
/// the refusal under the field.
AgentOptionsModel _externalOptions({
  bool withOptions = true,
  bool refused = false,
}) {
  final model = AgentOptionsModel(
    read: () async => withOptions
        ? _agentOptions()
        : const contract.AgentOptions(options: []),
    set: (id, value) async => refused
        ? throw BridgeFailure(409, '{"error":"the agent no longer offers it"}')
        : _agentOptions(current: 'opus'),
  );
  if (refused) {
    unawaited(model.refresh().then((_) => model.choose('model', 'opus')));
  } else {
    unawaited(model.refresh());
  }
  return model;
}

Widget _externalThreadScreen({
  required bool withOptions,
  bool refused = false,
  StateKind? state,
}) {
  final view = ThreadViewState();
  final composer = ComposerModel.fixture(view: view);
  final options = _externalOptions(withOptions: withOptions, refused: refused);
  return _threadScreen(
    thread: _externalAgentThread(
      modelName: withOptions ? 'Opus 5.6' : null,
      effort: withOptions ? 'High' : null,
    ),
    view: view,
    state: state,
    composer: ThreadComposer(
      model: composer,
      view: view,
      agentOptions: options,
      agentTitle: 'Claude Agent',
    ),
    inspector: _inspectorState(tab: InspectorTab.overview),
  );
}

/// A host's models for a start on Marshal's own agent: thirty, so a long
/// menu has to scroll within the menu.
ModelsConfig _marshalModelsConfig() => ModelsConfig(
  providers: const {},
  models: const ModelSlots(default_: 'local/qwen3'),
  overrides: const {},
  discovered: {
    'local': [
      for (var i = 0; i < 30; i++)
        DiscoveredModel(id: 'model-$i', thinkingLevels: const ['low', 'high']),
      const DiscoveredModel(id: 'qwen3', thinkingLevels: ['low', 'high']),
    ],
  },
  customAgents: const [],
  budgets: const Budgets(
    dailyUSD: 0,
    perAgentUSD: 0,
    onDailyCap: 'warn',
    onAgentCap: 'warn',
  ),
);

/// Marshal's own session options, as the daemon reports them
/// (docs/session-model-choice): thirty models, so the menu is long.
contract.AgentOptions _marshalAgentOptions({
  String current = 'local/model-0',
}) => contract.AgentOptions(
  options: [
    contract.AgentOption(
      id: 'model',
      category: 'model',
      name: 'Model',
      current: current,
      values: [
        for (var i = 0; i < 30; i++)
          contract.AgentOptionValue(
            value: 'local/model-$i',
            name: 'model-$i',
            description: 'local',
          ),
      ],
    ),
    const contract.AgentOption(
      id: 'effort',
      category: 'thought_level',
      name: 'Effort',
      current: 'high',
      values: [
        contract.AgentOptionValue(value: '', name: 'Default'),
        contract.AgentOptionValue(value: 'low', name: 'Low'),
        contract.AgentOptionValue(value: 'high', name: 'High'),
      ],
    ),
  ],
);

/// Marshal's own session options for a fixture, read once it is built.
AgentOptionsModel _marshalOptions() {
  final model = AgentOptionsModel(
    read: () async => _marshalAgentOptions(),
    set: (id, value) async => _marshalAgentOptions(current: 'local/model-1'),
  );
  unawaited(model.refresh());
  return model;
}

/// A thread on Marshal's own agent with its model and effort chips.
Widget _marshalThreadScreen({StateKind? state}) {
  final view = ThreadViewState();
  final composer = ComposerModel.fixture(view: view);
  return _threadScreen(
    thread: model.ThreadRef(
      host: 'local',
      id: 'a-1',
      project: '/home/u/marshal',
      title: 'Clean up the test fixtures',
      kind: model.ThreadKind.agent,
      status: model.ThreadStatus.idle,
      headline: 'Removing the fixtures nobody reads',
      model: 'model-0',
      lastActive: DateTime.utc(2026, 11, 17, 4, 10),
    ),
    view: view,
    state: state,
    composer: ThreadComposer(
      model: composer,
      view: view,
      agentOptions: _marshalOptions(),
    ),
  );
}

/// A transport that never answers: a fixture store that reads through its own
/// seams sends nothing.
class _NoRequests implements Transport {
  @override
  Future<Response> send(Request request) async =>
      throw StateError('the reconnecting fixture sends no request');

  @override
  Stream<String> lines(Request request) =>
      throw StateError('the reconnecting fixture opens no stream');
}

/// A store that shows its saved messages while its session opens, so the page
/// draws the reconnecting line above the message box (spec F2). With [failed]
/// the open fails and the line says why, with Try again (spec F3).
StackStore _reconnectingStore({bool failed = false}) {
  final client = BridgeClient(_NoRequests());
  final opened = Completer<void>();
  final store = StackStore(
    client,
    's-1',
    events: () => client.sessionEvents('s-1'),
    saved: () async => contract.SavedTranscript(
      sessionID: 's-1',
      state: 'saved',
      stack: _threadSnapshot(),
    ),
    opener: () async {
      if (failed) {
        throw BridgeFailure(
          403,
          '{"error":"This session belongs to someone else."}',
        );
      }
      await opened.future;
    },
    fetcher: (_, _) => Completer<StackSnapshot>().future,
  );
  store.start();
  return store;
}

/// A conversation showing its saved messages while its session opens, with
/// the message box the line stands above (spec F1–F3). With [failed] the
/// opening refused.
Widget _reconnectingScreen({StateKind? state, bool failed = false}) {
  final view = ThreadViewState();
  final store = _reconnectingStore(failed: failed);
  return _threadScreen(
    state: state,
    store: store,
    view: view,
    composer: ThreadComposer(
      model: ComposerModel.fixture(view: view),
      view: view,
      connection: store,
    ),
  );
}

/// The thread the screen cases show.
model.ThreadRef get _threadRef => model.ThreadRef(
  host: 'local',
  id: 'a-1',
  project: '/home/u/marshal',
  title: 'Clean up the test fixtures',
  kind: model.ThreadKind.agent,
  status: model.ThreadStatus.running,
  headline: 'Removing the fixtures nobody reads',
  lastActive: DateTime.utc(2026, 11, 17, 4, 10),
);

/// One turn as the agent projects it: a prompt, a step with its call, and the
/// receipt that closes it.
StackSnapshot _threadSnapshot() => StackSnapshot(
  sessionID: 's-1',
  rev: 3,
  roots: const ['turn:1'],
  nodes: [
    const WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: ['msg:1', 'step:1', 'receipt:1'],
    ),
    const WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'user',
        content: 'Clean up the test fixtures nobody uses any more.',
      ),
    ),
    const WireNode(
      id: 'step:1',
      kind: 'step',
      parent: 'turn:1',
      live: true,
      children: ['tool:1'],
      step: WireStep(
        headline: 'Mapped the fixtures and who reads them',
        startedAt: 1000,
        endedAt: 42000,
      ),
    ),
    const WireNode(
      id: 'tool:1',
      kind: 'tool',
      parent: 'step:1',
      tool: WireTool(
        name: 'file.read',
        display: 'Read file',
        verb: 'read',
        calls: [
          WireCall(
            callID: 'c1',
            target: 'internal/acp/stack.go',
            summaryLine: '148 lines',
          ),
        ],
      ),
    ),
    const WireNode(
      id: 'receipt:1',
      kind: 'receipt',
      parent: 'turn:1',
      receipt: WireReceipt(
        durationMs: 95000,
        tasks: 2,
        steps: 4,
        tools: 3,
        files: 2,
      ),
    ),
  ],
);

/// The stack the Overview cases draw: a five-step work plan, a stale signal
/// and five children, one of them a job the projection never shows.
StackSnapshot _overviewSnapshot() => StackSnapshot(
  sessionID: 's-1',
  rev: 3,
  roots: const ['turn:1'],
  nodes: const [
    WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: ['msg:1', 'step:1', 'step:2'],
    ),
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'user',
        content: 'Clean up the test fixtures nobody uses any more.',
      ),
    ),
    WireNode(
      id: 'step:1',
      kind: 'step',
      parent: 'turn:1',
      step: WireStep(
        headline: 'Mapped the fixtures and who reads them',
        startedAt: 1000,
        endedAt: 42000,
      ),
    ),
    WireNode(
      id: 'step:2',
      kind: 'step',
      parent: 'turn:1',
      live: true,
      step: WireStep(
        headline: 'Removed the fixtures nobody reads',
        startedAt: 42000,
      ),
    ),
    WireNode(
      id: 'band',
      kind: 'band',
      band: WireBand(
        done: 1,
        total: 5,
        stale: true,
        staleAgeMs: 300000,
        staleSince: 1000,
        tasks: [
          WireTask(
            id: 't1',
            content: 'Map the fixtures and who reads them',
            status: 'completed',
            ref: 'step:1',
            startedAt: 1000,
            completedAt: 42000,
            workMs: 41000,
          ),
          WireTask(
            id: 't2',
            content: 'Remove the fixtures nobody reads',
            status: 'in_progress',
            ref: 'step:2',
            startedAt: 42000,
            workMs: 48000,
          ),
          WireTask(
            id: 't3',
            content: 'Run the gate and record its checks',
            status: 'pending',
          ),
          WireTask(
            id: 't4',
            content: 'Update the fixtures the gate named',
            status: 'pending',
          ),
          WireTask(
            id: 't5',
            content: 'Write down what changed',
            status: 'pending',
          ),
        ],
        children: [
          WireChildSummary(
            id: 1,
            status: 'running',
            label: 'ui',
            headline: 'Reading the layout',
            model: 'deepseek-v4.1-flash',
            provider: 'ollama-cloud',
            drillable: true,
          ),
          WireChildSummary(
            id: 2,
            status: 'running',
            label: 'api',
            headline: 'Checking the route',
            model: 'deepseek-v4.1-flash',
            provider: 'ollama-cloud',
            drillable: true,
          ),
          WireChildSummary(
            id: 3,
            status: 'done',
            label: 'tests',
            headline: 'Finished the suite',
            model: 'deepseek-v4.1-flash',
            provider: 'ollama-cloud',
          ),
          WireChildSummary(
            id: 4,
            status: 'done',
            label: 'docs',
            headline: 'Updated the guide',
          ),
          WireChildSummary(
            id: 5,
            status: 'failed',
            label: 'review',
            headline: 'The gate failed',
          ),
        ],
        entities: [
          WireBandEntity(ref: 'job-9', label: 'Build', detail: 'make'),
        ],
      ),
    ),
  ],
);

/// The pull request the review-head case draws: a ready one from the thread
/// the case shows.
PullView _threadPull() => _pull(
  number: 131,
  title: 'Quiet capture mode',
  group: PullGroup.ready,
  checkSummary: '2 of 2 checks passed',
  report: 'The clock crossed midnight in the test, so it is pinned now.',
);

/// The session the session thread's cases show: a thread of its own kind, with
/// no agent behind it.
model.ThreadRef get _sessionThreadRef => model.ThreadRef(
  host: 'local',
  id: 'sess_1',
  project: '/home/u/marshal',
  title: 'Fix the login bug',
  kind: model.ThreadKind.session,
  status: model.ThreadStatus.idle,
  headline: 'A terminal is attached',
  lastActive: DateTime.utc(2026, 11, 17, 4, 10),
);

Widget _threadScreen({
  StateKind? state,
  InspectorState? inspector,
  Widget Function(InspectorTab tab)? inspectorBody,
  PullView? pull,
  model.ThreadRef? thread,
  StackStore? store,
  ThreadViewState? view,
  Widget? composer,
  List<model.Ask> asks = const [],
  bool held = false,
  String holdBy = '',
  Widget? side,
  void Function(int subagentId)? onOpenSubagent,
  DateTime? now,
  HooksModel? hooks,
}) => ThreadScreen(
  thread: thread ?? _threadRef,
  store: store ?? StackStore.seeded(_threadSnapshot()),
  view: view ?? ThreadViewState(),
  hooks: hooks,
  inspector: inspector,
  inspectorBody: inspectorBody,
  pull: pull,
  state: state,
  composer: composer,
  // A loading fixture is a page before its data arrives: an ask is part of
  // that data, so it is not shown in the synthetic loading state.
  asks: state == StateKind.loading ? const [] : asks,
  held: held,
  holdBy: holdBy,
  side: side,
  onOpenSubagent: onOpenSubagent,
  now: now ?? _threadNow,
);

/// The clock the session supervision fixtures are read against.
final supervisionNow = DateTime.utc(2026, 12, 18, 10);

/// The thread the session supervision screens draw: an agent conversation
/// with five subagents, or — for the terminal-attached fixture — an ordinary
/// session whose headline is what is attached to it.
model.ThreadRef supervisionThreadRef({
  bool closed = false,
  model.ThreadKind kind = model.ThreadKind.agent,
  String headline = 'Wiring the supervision overview',
}) => model.ThreadRef(
  host: 'local',
  id: 'a-1',
  project: '/home/u/marshal',
  title: kind == model.ThreadKind.session
      ? 'Fix the login bug'
      : 'Ship session supervision',
  kind: kind,
  status: closed ? model.ThreadStatus.idle : model.ThreadStatus.running,
  headline: headline,
  lastActive: DateTime.utc(2026, 12, 18, 9, 58),
  closed: closed,
);

/// The five running subagents the supervision fixture reports, by their
/// assignment, in the roster's order.
const _supervisionLabels = [
  'HTTP',
  'Controller',
  'Lifecycle',
  'Recovery',
  'Studio UI',
];

/// What each of the five subagents is doing now.
const _supervisionHeadlines = [
  'Checking the session routes',
  'Wiring the supervision panel',
  'Reading the lifecycle state',
  'Retrying the failed read',
  'Building the supervision sheet',
];

/// The snapshot warning the supervision fixture reports twice: the rollback
/// loss stays on the notice's first line when both occurrences collapse.
const _supervisionSnapshotWarning =
    'snapshot not recorded for workspace /home/u/marshal (post-edit): '
    'no snapshot store was configured\n'
    'Rollback protection failed: the worktree cannot be undone\n'
    'recover: check the snapshot store';

/// The real stack fixture the session supervision screens draw: one of nine
/// steps complete, the second in progress, a stale plan 32m old, five running
/// subagents #6–10 (HTTP, controller, lifecycle, recovery and Studio UI), one
/// concurrent job, 38k of 1M context, a steering message and two snapshot
/// warnings.
///
/// [attention] adds a failed child and one waiting on a person, [historical]
/// retains a completion report, and [missing] drops the plan, the roster, the
/// route and the context, so missing evidence stays unknown.
StackSnapshot supervisionSnapshot({
  bool attention = false,
  bool historical = false,
  bool missing = false,
}) => StackSnapshot(
  sessionID: 'a-1',
  rev: 9,
  roots: const ['turn:1'],
  nodes: [
    WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: [
        'msg:1',
        'step:1',
        'step:2',
        if (!missing)
          for (var i = 6; i <= 10; i++) 'tool:launch:$i',
        'msg:steer',
        'msg:warn:1',
        'msg:warn:2',
        if (historical) 'completion:8',
        if (attention) 'completion:11',
      ],
    ),
    const WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'user',
        content: 'Clean up the test fixtures and wire session supervision.',
      ),
    ),
    const WireNode(
      id: 'step:1',
      kind: 'step',
      parent: 'turn:1',
      children: ['tool:r1', 'tool:r2'],
      step: WireStep(
        headline: 'Mapped the fixtures and who reads them',
        startedAt: 1000,
        endedAt: 42000,
      ),
    ),
    const WireNode(
      id: 'step:2',
      kind: 'step',
      parent: 'turn:1',
      live: true,
      step: WireStep(
        headline: 'Removed the fixtures nobody reads',
        startedAt: 42000,
      ),
    ),
    const WireNode(
      id: 'tool:r1',
      kind: 'tool',
      parent: 'step:1',
      tool: WireTool(
        name: 'file.read',
        display: 'Read file',
        verb: 'read',
        calls: [
          WireCall(
            callID: 'r1',
            target: 'internal/acp/stack.go',
            summaryLine: '148 lines',
          ),
        ],
      ),
    ),
    const WireNode(
      id: 'tool:r2',
      kind: 'tool',
      parent: 'step:1',
      tool: WireTool(
        name: 'file.read',
        display: 'Read file',
        verb: 'read',
        calls: [
          WireCall(
            callID: 'r2',
            target: 'internal/viewmodel/band.go',
            summaryLine: '96 lines',
          ),
        ],
      ),
    ),
    if (!missing)
      for (var i = 6; i <= 10; i++)
        WireNode(
          id: 'tool:launch:$i',
          kind: 'tool',
          parent: 'turn:1',
          tool: WireTool(
            name: 'agent.run',
            display: 'Subagent',
            verb: 'ran',
            subagentID: i,
            calls: [
              WireCall(
                callID: 'c$i',
                target: _supervisionLabels[i - 6],
                summaryLine: 'started as subagent $i',
              ),
            ],
          ),
        ),
    const WireNode(
      id: 'msg:steer',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'user',
        contentType: 'steering',
        content: '[user steering, mid-turn]: Keep the five agents listed while the plan stays open.',
      ),
    ),
    const WireNode(
      id: 'msg:warn:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'system',
        content: _supervisionSnapshotWarning,
      ),
    ),
    const WireNode(
      id: 'msg:warn:2',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(
        role: 'system',
        content: _supervisionSnapshotWarning,
      ),
    ),
    if (historical)
      const WireNode(
        id: 'completion:8',
        kind: 'completion',
        parent: 'turn:1',
        completion: WireCompletion(
          source: 'subagent',
          id: 'sub-8',
          subagentID: 8,
          label: 'Lifecycle',
          outcome: 'done',
          durationMs: 42000,
          report: 'Reviewed the lifecycle transitions.',
        ),
      ),
    if (attention)
      const WireNode(
        id: 'completion:11',
        kind: 'completion',
        parent: 'turn:1',
        completion: WireCompletion(
          source: 'subagent',
          id: 'sub-11',
          subagentID: 11,
          label: 'Review',
          outcome: 'failed',
          failed: true,
          error: 'The gate failed: go test ./app/...',
        ),
      ),
    if (!missing)
      WireNode(
        id: 'band',
        kind: 'band',
        band: WireBand(
          done: 1,
          total: 9,
          stale: true,
          staleAgeMs: 32 * 60 * 1000,
          staleSince: DateTime.utc(2026, 12, 18, 9, 28).millisecondsSinceEpoch,
          estimatedTokens: 38000,
          maxTokens: 1000000,
          model: 'glm-5.3',
          provider: 'ollama-cloud',
          tasks: [
            const WireTask(
              id: 't1',
              content: 'Map the fixtures and their readers',
              status: 'completed',
              ref: 'tool:r1',
              startedAt: 1000,
              completedAt: 42000,
              workMs: 41000,
            ),
            const WireTask(
              id: 't2',
              content: 'Remove the fixtures nobody reads',
              status: 'in_progress',
              ref: 'step:2',
              startedAt: 42000,
              workMs: 48000,
            ),
            for (var i = 3; i <= 9; i++)
              WireTask(
                id: 't$i',
                content: i == 7
                    ? 'Update the fixtures the gate named and write down '
                          'what changed'
                    : 'Follow-up step $i',
                status: 'pending',
              ),
          ],
          entities: [
            const WireBandEntity(
              ref: 'job-9',
              label: 'Build',
              detail: 'make check',
            ),
            for (var i = 6; i <= 10; i++)
              WireBandEntity(
                ref: 'sub:$i',
                label: '#$i ${_supervisionLabels[i - 6]}',
                detail: _supervisionHeadlines[i - 6],
              ),
          ],
          children: [
            for (var i = 6; i <= 10; i++)
              WireChildSummary(
                id: i,
                status: 'running',
                label: _supervisionLabels[i - 6],
                headline: _supervisionHeadlines[i - 6],
                model: 'glm-5.3',
                provider: 'ollama-cloud',
                drillable: true,
              ),
            if (attention) ...[
              const WireChildSummary(
                id: 11,
                status: 'failed',
                label: 'Review',
                headline: 'The gate failed',
                drillable: true,
              ),
              const WireChildSummary(
                id: 12,
                status: 'needs_you',
                label: 'Docs',
                headline: 'Waiting for an answer',
                drillable: true,
              ),
            ],
          ],
        ),
      ),
  ],
);

/// The child's own transcript for #10 (Studio UI) beside its parent: its own
/// work plan, its own narration and a live step.
StackSnapshot supervisionChildSnapshot({int id = 10}) => StackSnapshot(
  sessionID: 'a-1',
  subagentID: id,
  rev: 3,
  roots: const ['turn:10'],
  nodes: [
    const WireNode(
      id: 'turn:10',
      kind: 'turn',
      children: ['msg:10', 'step:10'],
    ),
    const WireNode(
      id: 'msg:10',
      kind: 'message',
      parent: 'turn:10',
      message: WireMessage(
        role: 'user',
        content: 'Build the supervision sheet for narrow windows.',
      ),
    ),
    const WireNode(
      id: 'step:10',
      kind: 'step',
      parent: 'turn:10',
      live: true,
      step: WireStep(
        headline: 'Building the supervision sheet',
        startedAt: 1000,
      ),
    ),
    const WireNode(
      id: 'band',
      kind: 'band',
      band: WireBand(
        done: 1,
        total: 3,
        tasks: [
          WireTask(
            id: 's1',
            content: 'Read the design tokens',
            status: 'completed',
          ),
          WireTask(
            id: 's2',
            content: 'Draw the Overview panel',
            status: 'in_progress',
          ),
          WireTask(
            id: 's3',
            content: 'Check the narrow sheet',
            status: 'pending',
          ),
        ],
      ),
    ),
  ],
);

/// One registration under the “session supervision” filter: the ready variant
/// and the §7 states every registered screen handles.
ScreenCase _supervisionCase(
  String name,
  Widget Function(StateKind? state) build,
) => ScreenCase(
  name: name,
  ready: () => build(null),
  states: {for (final kind in requiredStates) kind: () => build(kind)},
);

/// One session supervision screen: the real stack fixture under its thread
/// screen, with the running agent's composer and the inspector on Overview
/// unless [overview] is false.
Widget _supervisionScreen(
  StateKind? state, {
  StackSnapshot? snapshot,
  model.ThreadRef? thread,
  InspectorState? inspector,
  bool overview = true,
  Widget Function(InspectorTab tab)? inspectorBody,
  Widget? side,
  List<model.Ask> asks = const [],
}) {
  final view = ThreadViewState();
  return _threadScreen(
    state: state,
    thread: thread ?? supervisionThreadRef(),
    store: StackStore.seeded(snapshot ?? supervisionSnapshot()),
    view: view,
    inspector:
        inspector ??
        (overview ? _inspectorState(tab: InspectorTab.overview) : null),
    inspectorBody: inspectorBody,
    composer: ThreadComposer(
      model: ComposerModel.fixture(view: view, running: true),
      view: view,
    ),
    side: side,
    asks: asks,
    now: supervisionNow,
  );
}

/// The child #10 read beside its parent: its own plan, messages and the two
/// controls that name `#10 · Studio UI`.
Widget _supervisionSidePanel() {
  final parent = StackStore.seeded(supervisionSnapshot());
  final store = StackStore.seeded(supervisionChildSnapshot());
  final child = ChildThreadModel(
    sessionId: 'a-1',
    subagentId: 10,
    parent: parent,
    store: store,
    steer: (message, requestId) async =>
        SubagentSteerResult(requestID: requestId, status: 'accepted'),
    cancel: () async => const SubagentCancelResult(cancelled: true),
  );
  return ChildPanel(
    child: child,
    thread: supervisionThreadRef(),
    view: ThreadViewState(),
    now: supervisionNow,
  );
}

/// One approval waiting on the person, pinned to the second step: the compact
/// strip says it needs action before the current work.
model.Ask _supervisionAsk() => model.Ask(
  host: 'local',
  id: 'call-10',
  kind: model.AskKind.approval,
  thread: supervisionThreadRef(),
  title: 'Approve shell.run?',
  body: 'go test ./app/...',
  actions: const [
    model.AskAction('Approve once', primary: true),
    model.AskAction('Deny'),
  ],
  since: DateTime.utc(2026, 12, 18, 9, 57),
  source: AskSource.fleet,
  scope: AskScope.everyone,
  step: 'step:2',
);

/// An Inspect model whose last good detail stays on screen while the later
/// read failed: the failure stays inside Inspect, with the retry and the failed
/// read's technical details (supervision D1, plan 02).
class _StaleInspectModel extends InspectModel {
  _StaleInspectModel()
    : super.seeded(
        facts: const InspectFacts(
          title: 'Read internal/acp/stack.go',
          kind: 'tool',
          actor: 'agent',
          why: 'Check the supervision projection',
          took: '120 ms',
          sandbox: 'restricted · network isolated',
          approval: 'auto · read-only',
          callId: 'call_6c11d0',
          output: 'Read 148 lines.',
          arguments: '{\n  "path": "internal/acp/stack.go"\n}',
        ),
      );

  @override
  String? get nodeId => 'tool:r1';

  @override
  bool get loading => false;

  @override
  String? get error => 'the bridge faulted while reading the step';

  @override
  bool get stale => true;

  @override
  String? get staleAge => '4m';

  @override
  String? get technical =>
      'HTTP 502\ncode: bridge_faulted\n'
      'the bridge faulted while reading the step';
}

/// The clock the thread's asks are read against, so a registered ask is
/// waiting rather than future-dated.
final _threadNow = DateTime.utc(2026, 11, 17, 12);

/// The ask an agent stopped at its own budget raises on its thread (agent
/// control, decision 4): the same words the Inbox shows, above the composer.
model.Ask _budgetAsk() => model.Ask(
  host: 'local',
  id: model.budgetAskID(_threadRef.id),
  kind: model.AskKind.budgetPaused,
  thread: _threadRef,
  title: 'Clean up the fixtures stopped at its budget',
  body: 'Spent \$2.40 of \$2.00 per agent.',
  actions: const [
    model.AskAction(
      'Continue past the budget',
      primary: true,
      kind: model.AskActionKind.overrideBudget,
    ),
  ],
  since: DateTime.utc(2026, 11, 17, 11),
  source: AskSource.fleet,
  scope: AskScope.everyone,
);

/// The parent's transcript with the finished `agent.run` row that started
/// subagent 7, the band's running card for it while it is live, and — once
/// the child is past running — the completion that ended it (agent control,
/// decision 2: a child's state is read from the parent's tree, and the row
/// cannot say it — the call returned when the child started).
StackSnapshot _childParentSnapshot(
  ChildState state, {
  String summaryLine = 'started as subagent 7',
}) => StackSnapshot(
  sessionID: 's-1',
  rev: 4,
  roots: const ['turn:9'],
  nodes: [
    WireNode(
      id: 'turn:9',
      kind: 'turn',
      children: [
        'tool:9',
        if (state == ChildState.finished || state == ChildState.failed)
          'completion:9',
      ],
    ),
    WireNode(
      id: 'tool:9',
      kind: 'tool',
      parent: 'turn:9',
      tool: WireTool(
        name: 'agent.run',
        display: 'Subagent',
        verb: 'ran',
        subagentID: 7,
        calls: [
          WireCall(
            callID: 'c1',
            target: 'the callers scan',
            summaryLine: summaryLine,
          ),
        ],
      ),
    ),
    // The band lists the work still running; `sub:<id>` is a live child's
    // card. It is a projection, so it is deliberately not a root.
    WireNode(
      id: 'band',
      kind: 'band',
      band: contract.WireBand(
        done: 0,
        total: 0,
        entities: state == ChildState.running || state == ChildState.stopping
            ? const [
                contract.WireBandEntity(
                  ref: 'sub:7',
                  label: '#7 Subagent',
                  detail: 'Reading the callers',
                ),
              ]
            : null,
      ),
    ),
    if (state == ChildState.finished || state == ChildState.failed)
      WireNode(
        id: 'completion:9',
        kind: 'completion',
        parent: 'turn:9',
        completion: WireCompletion(
          source: 'subagent',
          id: 'sub-7',
          subagentID: 7,
          label: 'Subagent',
          outcome: state == ChildState.failed ? 'failed' : 'completed',
          failed: state == ChildState.failed,
        ),
      ),
  ],
);

/// The child's own transcript, as its own store holds it.
StackSnapshot _childSnapshot() => StackSnapshot(
  sessionID: 's-1',
  subagentID: 7,
  rev: 1,
  roots: const ['step:7'],
  nodes: const [
    WireNode(
      id: 'step:7',
      kind: 'step',
      live: true,
      step: WireStep(
        headline: 'Reading the callers of the changed symbol',
        startedAt: 1000,
      ),
    ),
  ],
);

/// A subagent's own screen in one of its four states (agent control,
/// decisions 1–3): the parent's header, the breadcrumb under it, Back, and the
/// child's transcript read from its own store. [state] is the transcript's
/// data state, which draws the state message in place of the conversation.
Widget _childScreen({required ChildState childState, StateKind? state}) {
  final parent = StackStore.seeded(_childParentSnapshot(childState));
  final store = StackStore.seeded(_childSnapshot());
  final child = ChildThreadModel(
    sessionId: 's-1',
    subagentId: 7,
    parent: parent,
    store: store,
    steer: (message, requestId) async =>
        SubagentSteerResult(requestID: requestId, status: 'accepted'),
    cancel: () async => const SubagentCancelResult(cancelled: true),
  );
  // Stopping is the model's own path: the cancel is acknowledged and the
  // completion has not arrived, which is exactly what the fixture asks for.
  if (childState == ChildState.stopping) unawaited(child.requestCancel());
  return ThreadScreen(
    thread: _threadRef,
    store: store,
    view: ThreadViewState(),
    state: state,
    child: child,
    parentTitle: 'Clean up the test fixtures',
    onBack: () {},
    onOpenSubagent: (_) {},
  );
}

/// A child read beside its parent (supervision D3): the parent's own
/// conversation, and the child's panel in the column beside it — its own
/// messages, its own work plan and the two controls it names by ID and
/// assignment.
Widget _childSideScreen({required ChildState childState, StateKind? state}) {
  final parent = StackStore.seeded(
    StackSnapshot(
      sessionID: 's-1',
      rev: 4,
      roots: const ['turn:9'],
      // The launch row's result is short enough for the narrow layout at text
      // ×2: the kit's tool row holds a long result at its natural width,
      // which this reference case does not need to repeat.
      nodes: _childParentSnapshot(childState, summaryLine: 'subagent 7').nodes,
    ),
  );
  final store = StackStore.seeded(_childSnapshot());
  final child = ChildThreadModel(
    sessionId: 's-1',
    subagentId: 7,
    parent: parent,
    store: store,
    steer: (message, requestId) async =>
        SubagentSteerResult(requestID: requestId, status: 'accepted'),
    cancel: () async => const SubagentCancelResult(cancelled: true),
  );
  // Stopping is the model's own path: the cancel is acknowledged and the
  // completion has not arrived, which is exactly what the fixture asks for.
  if (childState == ChildState.stopping) unawaited(child.requestCancel());
  return ThreadScreen(
    thread: _threadRef,
    store: parent,
    view: ThreadViewState(),
    state: state,
    onOpenSubagent: (_) {},
    side: ChildPanel(
      child: child,
      thread: _threadRef,
      view: ThreadViewState(),
      onExpand: () {},
      onClose: () {},
    ),
    onCloseSubagent: () {},
  );
}

/// A thread's composer as it draws what a daemon that is updating made of the
/// last send (durable restart, plan 6 task 3): the work it durably recorded and
/// will start once its update finishes, or the draft it refused before any side
/// effect and this device still holds.
///
/// The queued receipt names its host and opens that host's update; the kept
/// draft names no host to open, because nothing was recorded anywhere.
Widget _drainComposer({required DraftPlacement placement}) {
  final view = ThreadViewState()
    ..draft = placement == DraftPlacement.kept
        ? 'Run the login tests on this branch'
        : '';
  final model = ComposerModel.fixture(
    view: view,
    host: 'box',
    draftReceipt: DraftReceipt(
      placement: placement,
      host: 'box',
      queuedID: placement == DraftPlacement.queued ? 'hold-3f1a' : null,
      drainID: 'op-3f1a',
    ),
  );
  return ThreadComposer(model: model, view: view, onOpenHost: (_) {});
}

/// A thread's composer with a command's answer under it (composer decision 2):
/// the text it produced, the panel of rows it produced, or the bridge's
/// refusal — a command sent while a turn is running says to wait.
Widget _commandComposer({
  CommandOutput? result,
  String? command,
  String? failure,
}) {
  final view = ThreadViewState();
  final model = ComposerModel.fixture(
    view: view,
    lastResult: result,
    lastResultCommand: command,
    failure: failure,
  );
  return ThreadComposer(model: model, view: view);
}

/// The nine-plan proposal the acceptance fixture draws: the dependencies
/// 01→03, {02,03,04}→05 and 05→06→07→08→09 (supervisor plan 10, D6). With
/// [partialApproval] two plans were approved already, so the review offers the
/// remaining seven.
MarshalProposal _supervisionProposal({bool partialApproval = false}) {
  const needs = <String, List<String>>{
    '01': [],
    '02': [],
    '03': ['01'],
    '04': [],
    '05': ['02', '03', '04'],
    '06': ['05'],
    '07': ['06'],
    '08': ['07'],
    '09': ['08'],
  };
  return MarshalProposal(
    host: 'alpha',
    instance: 'd-a',
    projectId: 'p-a',
    projectRoot: '/home/u/alpha',
    submissionId: 'sub-1',
    title: 'Nine plans',
    steps: [
      for (final entry in needs.entries)
        MarshalProposalStep(
          id: entry.key,
          title: 'Plan ${entry.key}',
          version: 1,
          state: partialApproval && (entry.key == '08' || entry.key == '09')
              ? 'approved'
              : 'draft',
          position: int.parse(entry.key),
          priority: const PriorityInfo.normal(),
          needs: entry.value,
        ),
    ],
    externalNeeds: const [],
    cycles: const [],
    blockers: const [],
    partial: false,
    observedAt: shellNow,
  );
}

/// One proposal's review, as a link to its draft opens it beside Marshal.
Widget _proposalReview({bool partialApproval = false}) => ProposalReview(
  proposal: _supervisionProposal(partialApproval: partialApproval),
  now: shellNow,
  onApprove: (_) {},
  onOpen: (_) {},
);

/// One blocked work item's detail fixture: the failing check with a verified
/// source, its failure tail, age and two dependents, and the reviewable retry
/// the daemon offers.
Widget _blockerDetail() => BlockerDetail(
  blocker: MarshalBlocker(
    itemId: '05',
    instance: 'd-a',
    host: 'alpha',
    projectId: 'p-a',
    projectRoot: '/home/u/alpha',
    title: 'Ship the panel',
    state: MarshalBlockerState.failingCheck,
    head: MarshalBlockerHead.current,
    repo: 'acme/widgets',
    number: 559,
    recordedHeadSha: 'head-1',
    observedHeadSha: 'head-1',
    failingCheck: MarshalBlockerCheck(
      name: 'unit',
      state: PullCheckState.failed,
      logTail: '--- FAIL: TestUnit (0.12s)',
      source: Uri.parse('https://forge.example/acme/widgets/runs/2'),
    ),
    failureTail: '--- FAIL: TestUnit (0.12s)',
    at: shellNow.subtract(const Duration(minutes: 10)),
    ageWords: '10m',
    dependents: const [
      MarshalBlockerDependent(
        id: '06',
        instance: 'd-a',
        projectId: 'p-a',
        title: 'Run the acceptance',
        reason: 'Needs this item to finish',
        readiness: MarshalReadiness.queued,
        waiting: 'need',
      ),
      MarshalBlockerDependent(
        id: '07',
        instance: 'd-a',
        projectId: 'p-a',
        title: 'Update the docs',
        reason: 'Needs this item to finish',
        readiness: MarshalReadiness.queued,
        waiting: 'need',
      ),
    ],
    retry: const MarshalBlockerRetry(
      host: 'alpha',
      projectId: 'p-a',
      projectRoot: '/home/u/alpha',
      itemId: '05',
      itemTitle: 'Ship the panel',
      decisionId: 'decision-1',
      decisionKind: 'exhausted',
      decisionReason: 'The repair rounds are used up',
      effectId: 'effect-1',
      effectWords: 'Starts implementation round 2',
      expectedVersion: 3,
      rounds: 1,
      merges: 0,
      reason: 'Retry from the Studio',
    ),
    pullHost: 'alpha',
  ),
  onOpenCheck: (_) {},
  onDiscuss: () {},
  onOpenDependent: (_) {},
  onRetry: (_) async => const MarshalBlockerResult(
    outcome: MarshalBlockerOutcome.retried,
    words: 'Retry sent to the factory.',
  ),
  onReconcile: (_) async => const MarshalBlockerResult(
    outcome: MarshalBlockerOutcome.reconciled,
    words: 'The factory read the item again.',
  ),
);

/// One read-only worker beside Marshal: a parked worker's stored transcript,
/// with its route, owner, availability, recorded report and the host's actions.
Widget _workerDetail() => SingleChildScrollView(
  child: SizedBox(
    height: 900,
    child: WorkerDetail(
      worker: const MarshalWorkerRef(
        host: 'alpha',
        agentId: 'ag-impl',
        sessionId: 'sess-impl',
        role: 'implementer',
        itemId: '05',
        itemTitle: 'Ship the panel',
        projectRoot: '/home/u/alpha',
        availability: MarshalWorkerAvailability.parked,
        route: 'ollama-cloud/deepseek-v4.1-flash',
        recordedReport:
            'The worker changed the fixture and left the panel ready for '
            'review.',
      ),
      now: shellNow,
      parkedStoreFor: (_) => ParkedTranscriptStore.preset(
        status: ParkedTranscriptStatus.ready,
        snapshot: _threadSnapshot(),
        readAt: shellNow.subtract(const Duration(minutes: 4)),
      ),
      onOpenConversation: (_) {},
      onDiscuss: (_) {},
    ),
  ),
);

/// One work item as the enforcement tests pump it: a decision pending, one
/// worker, a round with a passing check and a review finding, and its history.
///
/// [decisionKind] is the kind of decision it waits on, which decides what its
/// ask offers (factory decision 7): a question is answered, a failure retried,
/// an unknown outcome reconciled, and a delivery choice answered one of three
/// ways. Null leaves it with no decision, as a run that went on after its
/// delivery choice is.
///
/// [pull] gives it one open pull request, which is what an adoption needs: the
/// bridge refuses a head adoption for an item with no pull request whose head it
/// could adopt (web/bridge/factory_adopt_head.go).
///
/// [delivery] is the record of the choice the person made once the delivery
/// pull request merged: the choice, when, the brief they gave, and for a new
/// pull request the branch the work continues on.
///
/// [activeRun] leaves a worker in a turn — an implement step dispatched — so
/// the item's merge asks what happens to that run (factory reliability,
/// finding 3). It holds an open pull request too, since a merge with nothing to
/// merge is not offered.
///
/// [deliveryMerged] is the item its delivery choice is asked on: its delivery
/// pull request merged and the run waits on the person, so the item holds that
/// merged pull request rather than an open one (factory reliability, finding 3).
///
/// [uncertainStep] is the newest effect, left uncertain by an interrupted
/// effect of that kind: a recovery decision names that step rather than the
/// worker when it is not a worker's turn.
contract.FactoryItem _workItem({
  String id = 'item-8',
  String title = 'Work item thread',
  String itemState = 'needs_input',
  String? decisionKind = 'question',
  bool pull = false,
  bool pullForgeID = false,
  String pullBaseRef = 'main',
  String pullState = 'open',
  contract.FactoryStack? stack,
  List<String> needs = const [],
  bool legible = false,
  bool activeRun = false,
  String? uncertainStep,
  bool deliveryMerged = false,
  bool reviewingBesideChecks = false,
  contract.FactoryDeliveryRecord? delivery,
  Map<String, Object?>? planFrom,
  Map<String, Object?>? specFrom,
  String? discardedReason,
  List<String> leftForPerson = const [],
  // Whether the history names who did each thing, as a journal written after
  // actors existed does (who-did-what D3).
  bool named = false,
  // Whether the implementer was parked and then resumed and is working now: its
  // spawn completed long ago, and the step it resumed into is dispatched
  // (resumed-worker-transcript).
  bool resumedWorker = false,
  // The plan changes the journal holds for this item (plan change review plan,
  // task 2): one proposal each, in the shape the bridge writes them.
  List<Map<String, Object?>> proposals = const [],
  // The newest round's Open Code Review shadow evidence (factory OCR D4): the
  // Checks tab draws it beside the verdict, and the legacy fixture carries none.
  contract.FactoryOCRRun? ocrRun,
  // A stop the factory itself recorded as failed (a merge that did not land),
  // which is the one stop that reads red.
  bool failedStop = false,
}) => contract.FactoryItem.fromJson({
  'id': id,
  'title': title,
  if (failedStop)
    'completion': {
      'status': 'failed',
      'links': <Object?>[],
      'records': <Object?>[],
      'stopState': 'failed',
    },
  'state': reviewingBesideChecks ? 'reviewing' : itemState,
  'stage': reviewingBesideChecks ? 'review' : 'implement',
  'repoId': 'repo-1',
  'projectRoot': '/home/u/alpha',
  'hostId': 'local',
  'branch': 'factory/item-8',
  'baseSha': 'base-1',
  'version': 4,
  'draft': {
    'requestId': 'req-1',
    'title': 'Work item thread',
    'plan': '## Task 1\nRead the item.\n## Task 2\nApprove it.\n',
    'spec': 'Ship the work item thread.',
    // Where the text was read from, when the draft was built from a file
    // (factory-authoring 4 D2): the Plan tab says so above the text.
    'planFrom': ?planFrom,
    'specFrom': ?specFrom,
    'config': {
      'repoId': 'repo-1',
      'projectRoot': '/home/u/alpha',
      'hostId': 'local',
      'targetBranch': 'main',
      'workspace': '',
      'native': true,
      'implementerRouting': null,
      'reviewerRouting': null,
      'reviewerInstructions': '',
      'implementerAuto': true,
      'expectedChecks': <Object?>[],
      'noRequiredCiAcknowledged': true,
      'maxRounds': 3,
      'ciPollSeconds': 30,
      'ciWaitSeconds': 900,
    },
  },
  'approvals': <Object?>[],
  'grants': <Object?>[],
  'rounds': <Object?>[
    {
      'number': 1,
      'approvalRevision': 1,
      'implementEffectId': 'effect-implementer',
      'baseSha': 'base-1',
      'headSha': 'head-1',
      'treeSha': 'tree-1',
      'ci': {
        'headSha': 'head-1',
        'checks': <Object?>[
          {
            'key': {'kind': 'check_run', 'name': 'test', 'appId': 7},
            'id': 'check-test',
            'sha': 'head-1',
            'status': 'completed',
            'conclusion': 'success',
            'url': '',
            'logTail': '',
            'observedAt': '2026-11-17T04:00:00Z',
          },
          // The reviewer starts when the factory pushes, so the checks of the
          // head it reads can still be running (design C3, decision 5).
          if (reviewingBesideChecks)
            {
              'key': {'kind': 'check_run', 'name': 'build', 'appId': 7},
              'id': 'check-build',
              'sha': 'head-1',
              'status': 'in_progress',
              'conclusion': '',
              'url': '',
              'logTail': '',
              'observedAt': '2026-11-17T04:00:00Z',
            },
        ],
        'complete': true,
        'observedAt': '2026-11-17T04:00:00Z',
      },
      'implementation': null,
      'review': reviewingBesideChecks
          ? null
          : {
              'operationId': 'effect-reviewer',
              'outcome': 'approved',
              'summary': 'One finding.',
              'question': '',
              'reason': '',
              'baseSha': 'base-1',
              'headSha': 'head-1',
              'inputsAccessible': true,
              'findings': <Object?>[
                {
                  'severity': 'minor',
                  'path': 'app/lib/src/ui/factory/work_item_screen.dart',
                  'line': 42,
                  'title': 'Name the stage in words',
                },
              ],
            },
      'startedAt': '2026-11-17T03:50:00Z',
      'finishedAt': '2026-11-17T04:00:00Z',
      'ocrRun': ?ocrRun?.toJson(),
    },
  ],
  'workers': <Object?>[
    {
      'agentId': 'agent-imp',
      'sessionId': 'sess-imp',
      'role': 'implementer',
      'spawnEffectId': 'effect-implementer',
      'parked': false,
      'subagents': {'enabled': false, 'concurrency': 0},
    },
  ],
  'prs': pull || deliveryMerged
      ? <Object?>[
          {
            'number': 412,
            'url': 'https://forge.test/o/r/pull/412',
            'nodeId': pullForgeID ? '' : 'node-412',
            if (pullForgeID) 'forgeId': '847',
            'headRef': 'factory/item-8',
            'baseRef': pullBaseRef,
            'headSha': 'head-412',
            'baseSha': 'base-1',
            'state': deliveryMerged ? 'merged' : pullState,
            'draft': false,
          },
        ]
      : <Object?>[],
  'effects': <Object?>[
    // A worker that was parked and then resumed and is working: its spawn
    // completed long ago, and the newest effect of its role is the step it
    // resumed into, dispatched (resumed-worker-transcript).
    if (resumedWorker) ...[
      {
        'id': 'effect-implementer',
        'kind': 'spawn',
        'status': 'completed',
        'workerRole': 'implementer',
        'round': 1,
        'approvalRevision': 1,
        'worker': null,
        'expectedHead': 'head-1',
        'expectedBase': 'base-1',
        'createdAt': '2026-11-17T03:50:00Z',
      },
      {
        'id': 'effect-park',
        'kind': 'park',
        'status': 'completed',
        'workerRole': 'implementer',
        'round': 1,
        'approvalRevision': 1,
        'worker': null,
        'expectedHead': 'head-1',
        'expectedBase': 'base-1',
        'createdAt': '2026-11-17T03:55:00Z',
      },
      {
        'id': 'effect-resume',
        'kind': 'resume',
        'status': 'completed',
        'workerRole': 'implementer',
        'round': 1,
        'approvalRevision': 1,
        'worker': null,
        'expectedHead': 'head-1',
        'expectedBase': 'base-1',
        'createdAt': '2026-11-17T04:00:00Z',
      },
      {
        'id': 'effect-working',
        'kind': 'implement',
        'status': 'dispatched',
        'workerRole': 'implementer',
        'round': 1,
        'approvalRevision': 1,
        'worker': null,
        'expectedHead': 'head-2',
        'expectedBase': 'base-1',
        'createdAt': '2026-11-17T04:10:00Z',
      },
    ],
    if (legible)
      {
        'id': 'effect-implementer',
        'kind': 'implement',
        'status': 'completed',
        'workerRole': 'implementer',
        'round': 1,
        'approvalRevision': 1,
        'worker': null,
        'expectedHead': 'head-1',
        'expectedBase': 'base-1',
        'createdAt': '2026-11-17T03:50:00Z',
      },
    // A step that starts a turn, dispatched: the run is working, so the item's
    // merge asks what happens to it (factory reliability, finding 3).
    if (activeRun)
      {
        'id': 'effect-run',
        'kind': 'implement',
        'status': 'dispatched',
        'workerRole': 'implementer',
        'round': 2,
        'approvalRevision': 1,
        'worker': null,
        'expectedHead': 'head-2',
        'expectedBase': 'base-1',
        'createdAt': '2026-11-17T04:10:00Z',
      },
    if (uncertainStep != null)
      {
        'id': 'effect-uncertain',
        'kind': uncertainStep,
        'status': 'uncertain',
        'workerRole': 'implementer',
        'round': 1,
        'approvalRevision': 1,
        'worker': null,
        'expectedHead': 'head-1',
        'expectedBase': 'base-1',
        'createdAt': '2026-11-17T04:05:00Z',
      },
  ],
  // The work this item builds on, and the base its pull request was made on
  // (queue spec §4.2): what a finish that waits on another merge reads.
  if (needs.isNotEmpty) 'needs': needs,
  'stack': ?stack?.toJson(),
  'decision': decisionKind == null
      ? null
      : {
          'id': 'decision-1',
          'kind': decisionKind,
          // A delivery decision is journalled with no question, only the
          // sentence naming the pull request that merged (factory_delivery.go).
          'question':
              decisionKind == 'delivery_decision' ||
                  decisionKind == 'finding_dispute' ||
                  decisionKind == 'checks_cannot_report'
              ? ''
              : 'Which inspection does the inspector show?',
          'reason': decisionKind == 'delivery_decision'
              ? 'the completion merged delivery pull request #412; decide '
                    'what the continued run does next'
              : decisionKind == 'finding_dispute'
              ? 'the gate lets it through (web/gate.go): the implementer '
                    'disputes it — the check is intended; the reviewer '
                    'keeps it — a real defect'
              : decisionKind == 'checks_cannot_report'
              ? 'This plan requires checks that this project\u2019s Git host '
                    'cannot report: check_run build. They can never arrive.'
              : 'the plan names both',
          'effectId': 'effect-implementer',
          'createdAt': '2026-11-17T04:05:00Z',
          if (decisionKind == 'checks_cannot_report') 'personOnly': true,
          // A question's choices are drawn as option buttons before the free
          // reply (factory-question-choices C6), which the narrow-width check
          // covers.
          if (decisionKind == 'question')
            'choices': <Object?>[
              {'label': 'The tree', 'detail': 'shows where the work sits'},
              {
                'label': 'The activity',
                'detail': 'shows what happened',
                'recommended': true,
              },
            ],
          if (decisionKind == 'finding_dispute')
            'choices': <Object?>[
              {'label': 'Side with the implementer'},
              {'label': 'Side with the reviewer'},
              {'label': 'Stop'},
            ],
          if (decisionKind == 'checks_cannot_report')
            'choices': <Object?>[
              {
                'label': 'Go on without these checks',
                'detail': 'Every other check still has to pass',
                'recommended': true,
              },
              {'label': 'Stop'},
            ],
        },
  if (delivery != null) 'delivery': delivery.toJson(),
  // The plan changes the journal holds, oldest first (plan change review plan,
  // task 2). An item with none is drawn exactly as it was before they existed.
  if (proposals.isNotEmpty) 'proposals': proposals,
  'history': legible
      ? _legibilityHistory(decisionKind ?? '')
      : <Object?>[
          {
            'sequence': 1,
            'at': '2026-11-17T03:40:00Z',
            'kind': 'created',
            'message': 'the draft was created',
            'effectId': '',
            if (named)
              'provenance': {
                'clientId': '',
                'projectId': '',
                'action': '',
                'requestId': 'req-1',
                'actor': {'kind': 'person', 'name': 'alice'},
              },
          },
          {
            'sequence': 2,
            'at': '2026-11-17T03:50:00Z',
            'kind': 'implement_started',
            'message': 'the implementer started',
            'effectId': 'effect-implementer',
          },
          if (named)
            {
              'sequence': 3,
              'at': '2026-11-17T04:00:00Z',
              'kind': 'approve',
              'message': 'draft approved and queued',
              'effectId': '',
              'provenance': {
                'clientId': '',
                'projectId': '',
                'action': '',
                'requestId': 'req-2',
                'actor': {'kind': 'person', 'name': 'alice'},
              },
            },
          // The event that ends a draft (factory-authoring 1 D1): the page a
          // discarded item is left as reads who ended it, when, and why from
          // here rather than from a field of its own.
          if (discardedReason != null)
            {
              'sequence': 4,
              'at': '2026-11-17T04:10:00Z',
              'kind': 'discarded',
              'message': discardedReason,
              'effectId': '',
              if (named)
                'provenance': {
                  'clientId': '',
                  'projectId': '',
                  'action': '',
                  'requestId': 'req-3',
                  'actor': {'kind': 'person', 'name': 'bob'},
                },
            },
        ],
  if (leftForPerson.isNotEmpty) 'leftForPerson': leftForPerson,
  'createdAt': '2026-11-17T03:40:00Z',
  'approvedAt': '2026-11-17T03:45:00Z',
  'updatedAt': '2026-11-17T04:05:00Z',
});

/// A work order whose reviewer reads the head while the forge still runs that
/// head's checks (design C3, decision 5): the item says both, because the
/// factory starts the reviewer when it pushes.
contract.FactoryItem reviewingBesideChecksItem() =>
    _workItem(reviewingBesideChecks: true);

/// A work item whose implementer was parked and then resumed and is working:
/// its spawn completed long ago and the step it resumed into is dispatched, so
/// the Studio reads its newest effect, not its spawn
/// (resumed-worker-transcript).
contract.FactoryItem resumedWorkerItem() => _workItem(
  itemState: 'implementing',
  decisionKind: null,
  resumedWorker: true,
);

/// The steps a worker could not do and left for a person (design D4): a
/// release tag, a machine and a registry token it has no access for.
const List<String> leftForPersonSteps = [
  'Push the release tag (needs a push token)',
  'Run the suite on Fedora (needs a Fedora machine)',
  'Publish the package (needs a registry token)',
];

/// One plan change as the journal holds it (plan change review plan, task 2):
/// the candidate, the approved revision it was written against, its state and
/// how its assessment ended.
///
/// The candidate differs from the draft's plan, so the card draws changed lines
/// rather than an empty comparison. `assessmentState` is `unavailable` by
/// default, which is what the shipped daemon's proposals carry: it wires no
/// plan-revision planner.
Map<String, Object?> planProposal({
  String id = 'rev-plan-change',
  int version = 3,
  String status = 'awaiting_authorization',
  String assessmentState = 'unavailable',
  String plan =
      '## Task 1\nRead the plan change.\n## Task 2\nAuthorize it.\n'
      '## Task 3\nShip it.\n',
  String createdBy = 'studio',
  Map<String, Object?>? assessment,
}) => {
  'id': id,
  'version': version,
  'baseRevision': 1,
  'baseHash': 'hash-1',
  'plan': plan,
  'spec': 'Ship the work item thread.',
  'candidateHash': 'candidate-$id',
  'createdBy': createdBy,
  'autoAssess': true,
  'status': status,
  'assessmentState': assessmentState,
  'assessment': ?assessment,
  'createdAt': '2026-11-17T04:10:00Z',
  'updatedAt': '2026-11-17T04:10:00Z',
};

/// A planner's recorded judgement, as an assessed proposal carries one: what
/// the change touches, the routing it recommends and when it should apply.
const Map<String, Object?> planChangeAssessment = {
  'classification': 'scope_change',
  'reason': 'the second task decides how the delivery is cut',
  'recommendation': 'amend',
  'strategy': 'wait_safe',
  'assessorId': 'planner-1',
  'candidateHash': 'candidate-rev-plan-change',
  'baseRevision': 1,
};

/// What the bridge wrote when [decisionKind] stopped the item, in the
/// fixture's own words: the evidence a stop card and an activity entry keep
/// beside their sentence (factory-legibility D7).
String _legibilityReason(String decisionKind) => switch (decisionKind) {
  'ci_unavailable' => 'forge API returned 502',
  'exhausted' => 'every allowed round finished without a clean review',
  _ => "the implementer's report was rejected: a narration is required",
};

/// A history long enough for the page to show five entries and offer Show all
/// (factory-legibility D6, D7), with the kinds D7 words among them: the draft,
/// the implementer's start, the step that finished, the pull request, the
/// conflict it met, the worker parked, and the decision the item stopped on.
List<Object?> _legibilityHistory(String decisionKind) => <Object?>[
  {
    'sequence': 1,
    'at': '2026-11-17T03:40:00Z',
    'kind': 'created',
    'message': 'the draft was created',
    'effectId': '',
  },
  {
    'sequence': 2,
    'at': '2026-11-17T03:50:00Z',
    'kind': 'implement_started',
    'message': 'the implementer started',
    'effectId': 'effect-implementer',
  },
  {
    'sequence': 3,
    'at': '2026-11-17T03:55:00Z',
    'kind': 'effect_completed',
    'message': 'implement',
    'effectId': 'effect-implementer',
  },
  {
    'sequence': 4,
    'at': '2026-11-17T03:56:00Z',
    'kind': 'pr_opened',
    'message': 'delivery pull request #412 opened',
    'effectId': 'effect-implementer',
  },
  {
    'sequence': 5,
    'at': '2026-11-17T03:57:00Z',
    'kind': 'pr_conflicting',
    'message':
        'delivery PR #412 conflicts with main; resuming the implementer '
        'to merge main',
    'effectId': 'effect-implementer',
  },
  {
    'sequence': 6,
    'at': '2026-11-17T04:00:00Z',
    'kind': 'parked_waiting',
    'message': 'publish',
    'effectId': 'effect-implementer',
  },
  {
    'sequence': 7,
    'at': '2026-11-17T04:05:00Z',
    'kind': decisionKind,
    'message': _legibilityReason(decisionKind),
    'effectId': 'effect-implementer',
  },
  {
    'sequence': 8,
    'at': '2026-11-17T04:10:00Z',
    'kind': 'auto_reconcile',
    'message': 'checked again automatically',
    'effectId': 'effect-implementer',
    'auto': true,
  },
];

/// Where the sourced-spec fixture's text was read from (factory-authoring 4
/// D2): a file at a commit on a branch, which the Plan tab names above the
/// text and offers to re-read.
const _specSource = <String, Object?>{
  'ref': 'docs/x',
  'path': 'docs/spec.md',
  'commit': '9f8e7d6c5b4a3210',
  'blob': 'blob-1',
};

/// The confirmation a discard of a draft with dependents is asked in
/// (factory-authoring 1 §4.3): the two drafts that go with it, and the note
/// nobody has to write.
Widget _discardSheet() => discardSheetFor(
  itemID: 'item-8',
  dependents: const [
    (id: 'item-9', title: 'Plan nine', isDraft: true),
    (id: 'item-10', title: 'Plan ten', isDraft: true),
  ],
);

/// The item's whole history in the sheet the page opens behind "All
/// activity": the legible-history item's timeline rows, the automatic mark
/// included, in the one surface every entry is drawn in.
Widget _activitySheet() => activitySheetFor(
  entries: wmodel.activityOf(_workItem(legible: true)),
  now: shellNow,
);

/// The work item's Checks tab with an Open Code Review shadow run (factory OCR
/// D4): the separate section a person reads beside the reviewer's verdict. It
/// sits in a scroll view because the page the tab lives on scrolls, so a long
/// coverage list at a large text scale grows rather than overflowing.
Widget _ocrChecksTab({StateKind? state}) => SingleChildScrollView(
  padding: const EdgeInsets.all(Space.s16),
  child: ChecksTab(
    item: wmodel.WorkItemView.of(
      'local',
      _workItem(
        itemState: 'checking',
        ocrRun: factoryOcrRun(
          state: 'complete',
          selected: 3,
          completed: 2,
          reused: 1,
          elapsedMs: 48000,
          usage: const {
            'inputTokens': 1200,
            'outputTokens': 400,
            'totalTokens': 1600,
          },
          findings: const [
            {
              'id': 'f1',
              'severity': 'high',
              'category': 'correctness',
              'path': 'app/lib/src/a.dart',
              'startLine': 12,
              'endLine': 18,
              'explanation': 'The change reads a field before checking it.',
            },
          ],
        ),
      ),
    ),
    state: state,
    onOpenOcrLocation: (_) {},
  ),
);

/// The work item's thread, or one of its §7 states.
///
/// [adoptHead] is the host's adoption: a host that cannot adopt draws none, so
/// the ownership-conflict case offers one and its item holds a pull request
/// whose head could be adopted (web/bridge/factory_adopt_head.go).
///
/// [deliveryChoice] is the host's answer to a delivery choice, which a host
/// that cannot send one draws none of, as it draws no adoption.
///
/// [activeRun] leaves a worker in a turn and an open pull request, so the merge
/// control asks what happens to that run (factory reliability, finding 3).
///
/// [deliveryMerged] is the item its delivery choice is asked on: its delivery
/// pull request merged, so the item reads as a merge waiting on the person
/// rather than as work still going (factory reliability, finding 3).
ItemPicturesModel _workItemPictures({ItemScreensLookView? screens}) {
  final png = Uint8List.fromList(
    base64Decode(
      'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg==',
    ),
  );
  return ItemPicturesModel.seeded(
    approved: const [
      ItemPictureView(
        name: 'mockup.png',
        about: 'The approved mockup',
        sha256: 'a1',
      ),
    ],
    shots: const [
      ItemShotView(
        screen: 'work item',
        caseName: 'ready',
        width: 390,
        theme: 'light',
        before: 'b1',
        after: 'b2',
      ),
      ItemShotView(
        screen: 'work item',
        caseName: 'ready',
        width: 1440,
        theme: 'light',
        before: 'b3',
        after: 'b4',
      ),
      ItemShotView(
        screen: 'work item',
        caseName: 'ready',
        width: 390,
        theme: 'dark',
        before: 'b5',
        after: 'b6',
      ),
      ItemShotView(
        screen: 'work item',
        caseName: 'empty',
        width: 390,
        theme: 'light',
        before: 'b7',
        after: 'b8',
      ),
    ],
    screens: screens,
    // Every digest the fixture names has real bytes, so no picture tile is
    // left loading or missing in the shot.
    bytes: {
      for (final sha in const [
        'a1',
        'b1',
        'b2',
        'b3',
        'b4',
        'b5',
        'b6',
        'b7',
        'b8',
      ])
        sha: png,
    },
  );
}

Widget _awaitedCheckScreen({StateKind? state}) => LinkOpener(
  open: (_) {},
  child: _workItemScreen(
    state: state,
    itemState: 'checking',
    decisionKind: null,
    status: contract.FactoryItemStatus(
      itemID: 'item-8',
      retryNeedsRounds: false,
      unpushed: 0,
      unpushedKnown: false,
      observedAt: '',
      waitingOn: 'person',
      waitingSince: '2026-12-12T09:00:00Z',
      awaitedCheck: const contract.FactoryAwaitedCheck(
        name: 'Approval within Argos',
        detail: '328 added — waiting for your decision',
        url: 'https://argos.example.com/projects/neararc/pictures/compare/approval/0123456789abcdef0123456789abcdef?view=all',
      ),
    ),
  ),
);

Widget _optionalCheckScreen({StateKind? state}) => _workItemScreen(
  state: state,
  itemState: 'checking',
  decisionKind: null,
  status: contract.FactoryItemStatus(
    itemID: 'item-8',
    retryNeedsRounds: false,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: '',
    waitingOn: 'checks',
    waitingSince: '2026-12-12T09:00:00Z',
    optionalCheck: contract.FactoryOptionalCheck(
      key: const contract.FactoryCheckKey(
        kind: 'commit_status',
        name: 'Delete preview Worker',
        appID: 0,
      ),
      url: 'https://argos.example.com/owner/repo/actions/runs/12/jobs/34',
      until: shellNow
          .add(const Duration(minutes: 24))
          .toUtc()
          .toIso8601String(),
    ),
  ),
);

/// An item waiting on today's share of a provider, with the three ways on.
Widget _shareWaitScreen({StateKind? state}) => _workItemScreen(
  state: state,
  itemState: 'queued',
  decisionKind: null,
  shareActions: true,
  status: contract.FactoryItemStatus(
    itemID: 'item-8',
    retryNeedsRounds: false,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: '',
    waitingOn: 'provider',
    waitingSince: '2026-12-12T09:00:00Z',
    held: contract.FactoryHold(
      reason: 'provider_limit',
      step: 'implement',
      provider: 'claude',
      until: shellNow.add(const Duration(hours: 12)).toUtc().toIso8601String(),
      share: true,
    ),
  ),
);

Widget _itemModelScreen({StateKind? state, String variant = 'default'}) {
  final raw = factoryItem(state: 'implementing').toJson();
  final config = (raw['draft'] as Map)['config'] as Map;
  if (variant == 'chosen') {
    config['implementerRouting'] = {
      'model': 'opencode-go/deepseek-v4.1-flash',
      'thinking': 'low',
    };
  } else if (variant == 'review') {
    config['reviewerFollows'] = true;
    config['reviewerPool'] = 'reviews';
    final approval = factoryApproval().toJson();
    final approvalConfig = approval['config'] as Map;
    approvalConfig['reviewerFollows'] = true;
    approvalConfig['reviewerPool'] = 'reviews';
    raw['approvals'] = [
      {
        ...approval,
        'reviewerPoolRoutes': [
          {'model': 'opencode-go/deepseek-v4.1-flash'},
        ],
      },
    ];
  } else {
    config['implementerFollows'] = true;
    config['implementerPool'] = 'builds';
    raw['effects'] = [
      factoryEffect(
        'implement',
        poolModel: 'opencode-go/deepseek-v4.1-flash',
        poolReason: 'normal priority',
      ).toJson(),
    ];
  }
  final item = contract.FactoryItem.fromJson(raw);
  return WorkItemScreen(
    item: wmodel.WorkItemView.of('local', item),
    state: state,
    now: shellNow,
    onChangeModel: (_, _) {},
    models: const [
      ModelChoice(
        ref: 'opencode-go/deepseek-v4.1-flash',
        provider: 'opencode-go',
        model: 'deepseek-v4.1-flash',
        thinkingLevels: ['low', 'high'],
      ),
      ModelChoice(
        ref: 'ollama-cloud/deepseek-v4.1-flash:1214',
        provider: 'ollama-cloud',
        model: 'deepseek-v4.1-flash:1214',
      ),
    ],
  );
}

Widget _itemModelSheetScreen({
  bool follows = true,
  String currentThinking = '',
}) => Opened(
  open: (context) {
    unawaited(
      showItemModelSheet(
        context,
        role: RouteRole.implementer,
        follows: follows,
        defaultWords: 'DeepSeek V4.1 Flash, default effort',
        current: 'opencode-go/deepseek-v4.1-flash',
        currentThinking: currentThinking,
        models: const [
          ModelChoice(
            ref: 'opencode-go/deepseek-v4.1-flash',
            provider: 'opencode-go',
            model: 'deepseek-v4.1-flash',
            thinkingLevels: ['low', 'high'],
          ),
          ModelChoice(
            ref: 'ollama-cloud/deepseek-v4.1-flash:1214',
            provider: 'ollama-cloud',
            model: 'deepseek-v4.1-flash:1214',
          ),
        ],
        onDefault: () async {},
        onModel: (_, _) async {},
      ),
    );
    return true;
  },
  child: _itemModelScreen(),
);

Widget _workItemScreen({
  StateKind? state,
  String id = 'item-8',
  String title = 'Work item thread',
  String itemState = 'needs_input',
  String? decisionKind = 'question',
  contract.FactoryItemStatus? status,
  bool adoptHead = false,
  bool pull = false,
  bool pullForgeID = false,
  String pullBaseRef = 'main',
  String pullState = 'open',
  contract.FactoryStack? stack,
  List<String> needs = const [],
  List<contract.FactoryItem> items = const [],
  bool openItem = false,
  bool deliveryChoice = false,
  bool deliveryMerged = false,
  bool stopWorker = false,
  bool legible = false,
  bool activeRun = false,
  String? uncertainStep,
  contract.FactoryDeliveryRecord? delivery,
  Map<String, Object?>? planFrom,
  Map<String, Object?>? specFrom,
  bool discardable = false,
  List<DiscardDependent> dependents = const [],
  String? discardedReason,
  bool named = false,
  bool resumedWorker = false,
  List<WorkerAskView> workerAsk = const [],
  List<String> leftForPerson = const [],
  List<Map<String, Object?>> proposals = const [],
  bool planChangeActions = false,
  bool paused = false,
  // A run the page can say a lot about: a pull request in the meta line, the
  // model the implementer runs on, a plan with one step done and the next one
  // where it stopped, and the files its branch changes.
  bool progressed = false,
  bool failedStop = false,
  String? decisionText,
  // The bridge's cause for a stop, on the facts [progressed] serves.
  String? cause,
  // A hold on the item, as the wire carries it, and who is reading.
  Map<String, Object?>? hold,
  List<Map<String, Object?>> history = const [],
  contract.Actor? caller,
  HoldCommands? holds,
  ItemPicturesModel? pictures,
  int tab = 0,
  String Function(FactoryPriority tier)? orderOf,
  VoidCallback? onOrder,
  bool shareActions = false,
}) {
  final resolvedStatus =
      status ??
      (paused
          ? _pausedStatus()
          : progressed
          ? contract.FactoryItemStatus(
              itemID: id,
              cause: cause,
              retryNeedsRounds: false,
              unpushed: 0,
              unpushedKnown: false,
              observedAt: '',
              waitingSince: DateTime.utc(1).toIso8601String(),
              route: const contract.FactoryProviderPoolRoute(
                model: 'claude-sonnet-5-5',
              ),
            )
          : factoryStatusOf(
              id,
              priority: 'normal',
              effectivePriority: 'urgent',
              inheritedFrom: 'wo-donor',
            ));
  return WorkItemScreen(
    holds: holds,
    pictures: pictures,
    initialTab: tab,
    orderOf: orderOf,
    onOrder: onOrder,
    shareWindow: 'week',
    shareUntil: 'the week resets',
    onShareMore: shareActions ? () async => null : null,
    onChangeShareModel: shareActions ? () {} : null,
    onShareIgnore: shareActions ? () async => null : null,
    item: wmodel.WorkItemView.of(
      'local',
      _withHold(
        hold,
        history,
        decisionText,
        _workItem(
          id: id,
          title: title,
          itemState: paused ? 'stopped' : itemState,
          // The bridge clears the decision when it stops the item (factory pause
          // and close D4): a paused item has none to answer, only Resume and
          // Close, which the status admits.
          decisionKind: paused ? null : decisionKind,
          pull: pull || adoptHead || activeRun,
          pullForgeID: pullForgeID,
          pullBaseRef: pullBaseRef,
          pullState: pullState,
          stack: stack,
          needs: needs,
          legible: legible,
          activeRun: activeRun,
          uncertainStep: uncertainStep,
          deliveryMerged: deliveryMerged,
          delivery: delivery,
          planFrom: planFrom,
          specFrom: specFrom,
          discardedReason: discardedReason,
          leftForPerson: leftForPerson,
          named: named,
          resumedWorker: resumedWorker,
          proposals: proposals,
          failedStop: failedStop,
        ),
      ),
      caller: caller,
      callerState: caller == null ? CallerState.loading : CallerState.known,
      held: resolvedStatus.held != null,
      hold: resolvedStatus.held,
      items: items.isNotEmpty
          ? items
          : [
              factoryItem(
                id: 'wo-donor',
                title: 'Urgent fix',
                state: 'queued',
                project: '/home/u/alpha',
                repo: 'repo-1',
              ),
            ],
      status: resolvedStatus,
      progress: progressed
          ? contract.FactoryWorkerProgress(
              itemID: id,
              known: true,
              tasksDone: const [1],
            )
          : null,
    ),
    state: state,
    now: shellNow,
    pulls: progressed
        ? [pullView(number: 108, draft: true, factoryItem: id)]
        : const [],
    changedFiles: progressed ? 12 : null,
    // The drafts a discard would carry with it, and the action itself: a host
    // that wired none gets a page that only reads (factory-authoring 1 §4.3).
    dependents: dependents,
    onDiscard: discardable ? (_, _) async {} : null,
    // The host's navigation: a card whose finish waits on another merge opens
    // that item, and a host that cannot navigate draws no such action.
    onOpenItem: openItem ? (_) {} : null,
    onSetPriority: (_) {},
    // What changed about this item, read from the audit log (who-did-what D5,
    // plan 3 task 3).
    onOpenAudit: () {},
    onRefreshSources: specFrom == null && planFrom == null
        ? null
        : () async => const <wmodel.WorkItemSourceRefresh>[],
    // The models a retry may route the implementer to, as its host serves
    // them (factory decision 7).
    models: [
      ModelChoice(ref: 'local/single', provider: 'local', model: 'single'),
      ModelChoice(ref: 'local/deep', provider: 'local', model: 'deep'),
    ],
    onAdoptHead: adoptHead ? (_) async {} : null,
    onStopWorker: stopWorker ? () async {} : null,
    onResume: paused ? () async {} : null,
    onClose: paused ? (reason, closePR) async {} : null,
    onDeliveryChoice: deliveryChoice ? (choice, brief) async {} : null,
    // The workers parked on a request for the person, as the item page draws
    // them (factory reliability finding 7).
    workerAsks: workerAsk,
    // The plan change waiting for the person, and the three commands a host
    // sends from its card (plan change review plan, tasks 2 and 3).
    onAuthorizePlanChange: planChangeActions
        ? (routing, strategy) async {}
        : null,
    onRejectPlanChange: planChangeActions ? () async {} : null,
    onWithdrawPlanChange: planChangeActions ? () async {} : null,
    onReproposePlanChange: planChangeActions ? () async {} : null,
    onAnswerWorkerAsk: workerAsk.isEmpty
        ? null
        : (ask, action, {reply, answers}) async {},
    onDoNotWait: () async {},
  );
}

/// [item] with a hold on it, the events of that hold, or other words for its
/// decision.
contract.FactoryItem _withHold(
  Map<String, Object?>? hold,
  List<Map<String, Object?>> history,
  String? decisionText,
  contract.FactoryItem item,
) {
  if (hold == null && decisionText == null) return item;
  final json = item.toJson();
  if (hold != null) {
    json['hold'] = hold;
    json.remove('decision');
    json['state'] = 'ready';
    json['history'] = [...?json['history'] as List?, ...history];
  }
  if (decisionText != null) {
    json['decision'] = {
      ...json['decision'] as Map<String, dynamic>,
      'reason': decisionText,
    };
  }
  return contract.FactoryItem.fromJson(json);
}

/// One way an item can be held: who holds it, who is reading, and what has
/// happened since.
class _HeldCase {
  const _HeldCase({
    this.owner = ('person', 'sam'),
    this.caller = 'sam',
    this.overdue = false,
    this.pushed = false,
    this.taking = false,
  });

  final (String, String) owner;

  /// The reader's name, or empty when names are off.
  final String caller;
  final bool overdue;
  final bool pushed;
  final bool taking;
}

Map<String, Object?> _holdJson(_HeldCase held) => {
  'id': 'hold-1',
  'state': held.taking ? 'taking' : 'in_force',
  'owner': {
    'kind': held.owner.$1,
    if (held.owner.$2.isNotEmpty) 'name': held.owner.$2,
  },
  'reason': 'finishing the settings screen by hand',
  'since': shellNow
      .subtract(const Duration(hours: 5))
      .toUtc()
      .toIso8601String(),
  'until':
      (held.overdue
              ? shellNow.subtract(const Duration(hours: 2))
              : shellNow.add(const Duration(hours: 19)))
          .toUtc()
          .toIso8601String(),
  'head': '1a2b3c4d5e',
  if (held.pushed) ...{
    'pushedAt': shellNow
        .subtract(const Duration(minutes: 40))
        .toUtc()
        .toIso8601String(),
    'pushedHead': '9f8e7d6c5b',
  },
  if (held.overdue)
    'askedAt': shellNow
        .subtract(const Duration(hours: 2))
        .toUtc()
        .toIso8601String(),
};

contract.Actor _actorOf(String name) => name.isEmpty
    ? const contract.Actor(kind: 'unidentified')
    : contract.Actor(kind: 'person', name: name);

/// Hold commands that answer nothing: a fixture presses no button.
HoldCommands _holdCommands(HoldSubject Function() read) => HoldCommands(
  changes: ValueNotifier(0),
  read: read,
  hold: ({required reason, until, stopStep = false}) async => null,
  extend: (_, _) async => null,
  release: (_, _) async => null,
  takeOver: (_, _) async => null,
);

Widget _heldScreen(_HeldCase held, {StateKind? state}) {
  const owner = [
    'extend_hold',
    'release_hold',
    'take_over',
    'set_priority',
    'stop',
  ];
  return _workItemScreen(
    state: state,
    title: 'Settings screen',
    pull: true,
    decisionKind: null,
    hold: _holdJson(held),
    history: [
      if (held.pushed)
        {
          'at': shellNow
              .subtract(const Duration(minutes: 40))
              .toUtc()
              .toIso8601String(),
          'sequence': 40,
          'effectId': '',
          'kind': 'hold_pushed',
          'message': 'sam pushed 3 commits',
        },
    ],
    caller: _actorOf(held.caller),
    holds: _holdCommands(() => const HoldSubject(title: 'Settings screen')),
    status: contract.FactoryItemStatus(
      itemID: 'item-8',
      retryNeedsRounds: false,
      unpushed: 0,
      unpushedKnown: false,
      observedAt: '2026-11-17T04:05:00Z',
      waitingOn: 'held',
      waitingSince: '2026-11-17T04:05:00Z',
      actions: const ['set_priority', 'take_over'],
      ownerActions: owner,
      handover: contract.FactoryHoldHandover(
        ready: !held.taking,
        wait: held.taking ? 'The implementer is still running' : null,
        branch: 'marshal/factory/8daf8119',
        head: '1a2b3c4d5e',
        base: 'main',
        prNumber: 108,
        checkout: 'git fetch origin && git switch marshal/factory/8daf8119',
      ),
    ),
  );
}

/// One of the hold sheets, over an item held by the reader or by someone else.
Widget _holdSheet(
  HoldAsk ask, {
  required bool mine,
  required bool namesOff,
  required String refused,
}) {
  final hold = ask == HoldAsk.take
      ? null
      : HoldView.of(
          _withHold(
            _holdJson(const _HeldCase(pushed: true)),
            const [],
            null,
            _workItem(decisionKind: null, pull: true),
          ),
          const contract.FactoryItemStatus(
            itemID: 'item-8',
            retryNeedsRounds: false,
            unpushed: 0,
            unpushedKnown: false,
            observedAt: '',
            waitingSince: '',
            actions: ['take_over'],
            ownerActions: ['extend_hold', 'release_hold', 'take_over'],
          ),
          caller: _actorOf(mine ? 'sam' : 'alex'),
          callerState: CallerState.known,
        );
  return holdSheetFor(
    ask,
    [
      _holdCommands(
        () => HoldSubject(
          title: 'Settings screen',
          hold: hold,
          stepRunning: ask == HoldAsk.take,
          hasRound: true,
          namesOff: namesOff,
        ),
      ),
    ],
    now: () => shellNow,
    reason: refused.isEmpty ? '' : 'sam is away',
    refused: refused,
  );
}

/// The need a finish waits on, as the list holds it (factory reliability 10):
/// a ready item with its own pull request on the target branch. The id is a
/// factory's own 32 characters, so the short form the card names is the first
/// eight.
const _needID = '8daf8119a0b1c2d3e4f5061728394a5b';

contract.FactoryItem _needItem({String state = 'ready'}) => _workItem(
  id: _needID,
  title: 'The base',
  itemState: state,
  decisionKind: null,
  pull: true,
  // A need whose work has landed is a closed item with a merged pull request:
  // a merge is what closes an item that succeeded (`factoryNeedStateOf`).
  pullState: state == 'closed' ? 'merged' : 'open',
);

/// A stack of [needs], with [merged] already landed, and the branch its
/// delivery pull request was made from.
contract.FactoryStack _stackOf(
  List<String> needs, {
  Set<String> merged = const {},
  String baseBranch = 'marshal/factory/8daf8119',
  String kind = 'need',
}) => contract.FactoryStack.fromJson({
  'baseBranch': baseBranch,
  'kind': kind,
  'state': 'stacked',
  'needs': [
    for (final need in needs)
      {
        'itemId': need,
        'headSha': 'head-$need',
        'merged': merged.contains(need),
      },
  ],
});

/// A ready item whose finish waits on the need it is stacked on.
///
/// [retargeting] is the window after every need has merged and before the
/// bridge has moved the pull request onto the target branch: the merge waits
/// on that instead of on another merge (spec §4.5).
Widget _stackedFinish({StateKind? state, bool retargeting = false}) =>
    _workItemScreen(
      state: state,
      itemState: 'ready',
      decisionKind: null,
      pull: true,
      pullBaseRef: 'marshal/factory/8daf8119',
      needs: [_needID],
      stack: retargeting
          ? _stackOf(
              [_needID],
              merged: {_needID},
              baseBranch: 'main',
              kind: 'target',
            )
          : _stackOf([_needID]),
      items: [_needItem(state: retargeting ? 'closed' : 'ready')],
      openItem: true,
    );

/// A ready stack's two rows for the sheet and the card fixtures.
contract.FactoryStackPreviewRow _stackPreviewRow(
  String id, {
  required String title,
  required int number,
  List<String>? needs,
  String? blocked,
  int findings = 0,
}) => contract.FactoryStackPreviewRow(
  itemID: id,
  title: title,
  version: 1,
  number: number,
  headSHA: 'head-$id',
  needs: needs,
  checks: 'passed',
  findings: findings,
  blocked: blocked,
);

contract.FactoryStackPreview _stackPreview({bool blocked = false}) =>
    contract.FactoryStackPreview(
      rows: [
        _stackPreviewRow(
          'wo-base',
          title: 'Search remembers its filters',
          number: 16,
        ),
        _stackPreviewRow(
          'wo-top',
          title: 'Filters can be shared',
          number: 17,
          needs: ['wo-base'],
          findings: 1,
          blocked: blocked ? 'Its checks failed.' : null,
        ),
      ],
    );

Widget _stackMergeSheet({StateKind? state, bool blocked = false}) {
  final available = switch (state) {
    StateKind.loading ||
    StateKind.stale ||
    StateKind.error ||
    StateKind.unavailable ||
    StateKind.unauthorized ||
    StateKind.empty => state,
    _ => null,
  };
  final Widget body;
  if (available != null) {
    body = switch (available) {
      StateKind.loading => StackMergeSheet(
        model: StackMergeModel(
          itemID: 'wo-top',
          initialLoading: true,
          preview: (_) async => _stackPreview(blocked: blocked),
          merge: (_) async =>
              const contract.FactoryStackMergeAnswer(id: 'stack-1', items: []),
        ),
      ),
      StateKind.stale => const Padding(
        padding: EdgeInsets.all(Space.s16),
        child: StateMessage.stale(age: '4m'),
      ),
      StateKind.error => StackMergeSheet(
        model: StackMergeModel(
          itemID: 'wo-top',
          initialFailure: 'The stack preview could not be read.',
          preview: (_) async => _stackPreview(blocked: blocked),
          merge: (_) async =>
              const contract.FactoryStackMergeAnswer(id: 'stack-1', items: []),
        ),
      ),
      StateKind.unavailable => const Padding(
        padding: EdgeInsets.all(Space.s16),
        child: StateMessage.unavailable(host: 'studio-box', lastSeen: '4m'),
      ),
      StateKind.unauthorized => const Padding(
        padding: EdgeInsets.all(Space.s16),
        child: StateMessage.unauthorized(host: 'studio-box'),
      ),
      StateKind.empty || StateKind.planned => Padding(
        padding: const EdgeInsets.all(Space.s16),
        child: StateMessage.empty(message: noStackMergeRoute),
      ),
    };
  } else {
    final model = StackMergeModel(
      itemID: 'wo-top',
      initialPreview: _stackPreview(blocked: blocked),
      preview: (_) async => _stackPreview(blocked: blocked),
      merge: (_) async =>
          const contract.FactoryStackMergeAnswer(id: 'stack-1', items: []),
    );
    body = StackMergeSheet(model: model);
  }
  return Center(
    child: ConstrainedBox(
      constraints: const BoxConstraints(
        maxWidth: Layout.reading,
        maxHeight: 760,
      ),
      child: Surface(
        level: SurfaceLevel.card,
        radius: Radii.panel,
        padding: EdgeInsets.zero,
        child: body,
      ),
    ),
  );
}

void _noop() {}

StackProgress _stackProgress({String state = 'running', String? reason}) {
  final stopped = state == 'stopped';
  final done = state == 'done';
  return StackProgress(
    id: 'stack-1',
    rows: [
      (
        itemID: 'wo-base',
        title: 'Search remembers its filters',
        number: 16,
        state: contract.FactoryStackMergeState.factoryStackMergeMerged,
        line: 'Merged',
      ),
      (
        itemID: 'wo-top',
        title: 'Filters can be shared',
        number: 17,
        state: stopped
            ? contract.FactoryStackMergeState.factoryStackMergeStopped
            : done
            ? contract.FactoryStackMergeState.factoryStackMergeMerged
            : contract.FactoryStackMergeState.factoryStackMergeWaiting,
        line: stopped
            ? (reason ?? 'The rebase met a conflict in filters.dart.')
            : done
            ? 'Merged'
            : 'Rebased without changes. 11 of 13 checks passed.',
      ),
    ],
    merged: done ? 2 : 1,
    state: stopped
        ? StackProgressState.stopped
        : done
        ? StackProgressState.done
        : StackProgressState.running,
    line: stopped
        ? 'The stack stopped after 1 of 2. #17 is reviewed again after the repair.'
        : done
        ? 'Both are merged.'
        : 'Merged 1 of 2. Waiting for checks on #17.',
    reason: reason ?? '',
  );
}

Widget _stackProgressCard({String state = 'running'}) {
  if (state == 'loading' ||
      state == 'stale' ||
      state == 'error' ||
      state == 'unavailable' ||
      state == 'unauthorized' ||
      state == 'empty') {
    return Padding(
      padding: const EdgeInsets.all(Space.s16),
      child: switch (state) {
        'loading' => const StateMessage.loading(shape: LoadingShape.lines),
        'stale' => const StateMessage.stale(age: '4m'),
        'error' => StateMessage.error(
          message: 'The stack could not be read.',
          retry: StateAction('Try again', onTap: _noop),
        ),
        'unavailable' => const StateMessage.unavailable(
          host: 'studio-box',
          lastSeen: '4m',
        ),
        'unauthorized' => const StateMessage.unauthorized(host: 'studio-box'),
        _ => StateMessage.empty(
          message: 'Nothing is part of a stack merge.',
          action: StateAction('Read it again', onTap: _noop),
        ),
      },
    );
  }
  return SingleChildScrollView(
    padding: const EdgeInsets.all(Space.s16),
    child: StackProgressCard(
      progress: _stackProgress(
        state: state == 'stopped'
            ? 'stopped'
            : state == 'done'
            ? 'done'
            : 'running',
      ),
      onOpenItem: (_) {},
      onStop: state == 'running' ? _noop : null,
    ),
  );
}

Widget _stackItemScreen({String state = 'ready', StateKind? screenState}) {
  const baseID = 'wo-base';
  const topID = 'wo-top';
  final items = [
    contract.FactoryStackMergeItem(
      itemID: baseID,
      title: 'Search remembers its filters',
      number: 16,
    ),
    contract.FactoryStackMergeItem(
      itemID: topID,
      title: 'Filters can be shared',
      number: 17,
    ),
  ];
  contract.FactoryCompletion completion(String stackState, {String? reason}) =>
      contract.FactoryCompletion.fromJson({
        'status': 'open',
        'stack': {
          'id': 'stack-1',
          'by': 'alice',
          'at': shellNow.toIso8601String(),
          'strategy': 'squash',
          'items': [for (final each in items) each.toJson()],
          'revision': 1,
          'state': stackState,
          'reason': ?reason,
        },
      });
  final checks = [
    for (var i = 0; i < 13; i++)
      factoryCheck(
        name: 'check-$i',
        conclusion: i < 11 ? 'success' : 'pending',
        status: i < 11 ? 'completed' : 'in_progress',
      ),
  ];
  final bottom = state == 'ready' || state == 'bottom';
  final base = factoryItem(
    id: baseID,
    title: 'Search remembers its filters',
    state: bottom ? 'ready' : 'closed',
    prs: [factoryPR(number: 16, headSHA: 'head-a')],
    rounds: [factoryRound(number: 1, ci: factoryCI(checks: checks))],
    completion: bottom ? null : completion('merged'),
  );
  final top = factoryItem(
    id: topID,
    title: 'Filters can be shared',
    state: 'ready',
    needs: [baseID],
    stack: _stackOf([baseID]),
    prs: [
      factoryPR(
        number: 17,
        headSHA: 'head-b',
        baseRef: 'marshal/factory/8daf8119',
      ),
    ],
    rounds: [factoryRound(number: 1, ci: factoryCI(checks: checks))],
    completion: switch (state) {
      'running' => completion('waiting'),
      'stopped' => completion(
        'stopped',
        reason: 'The rebase met a conflict in filters.dart.',
      ),
      _ => null,
    },
  );
  final all = [base, top];
  final view = wmodel.WorkItemView.of(
    'local',
    state == 'bottom' ? base : top,
    items: all,
    status: state == 'running'
        ? factoryStatusOf(topID, waitingOn: 'checks')
        : null,
  );
  return WorkItemScreen(
    item: view,
    state: screenState,
    now: shellNow,
    onOpenItem: (_) {},
    stackMergeFor: (id) => StackMergeModel(
      itemID: id,
      initialPreview: _stackPreview(),
      preview: (_) async => _stackPreview(),
      merge: (_) async =>
          const contract.FactoryStackMergeAnswer(id: 'stack-1', items: []),
    ),
    onStopStack: (_) async {},
  );
}

/// The need itself, whose own finish names the work its merge unblocks.
Widget _needWithDependents({StateKind? state}) => _workItemScreen(
  state: state,
  id: _needID,
  title: 'The base',
  itemState: 'ready',
  decisionKind: null,
  pull: true,
  items: [
    _workItem(
      title: 'The dependent',
      itemState: 'ready',
      decisionKind: null,
      pull: true,
      pullBaseRef: 'marshal/factory/8daf8119',
      needs: [_needID],
      stack: _stackOf([_needID]),
    ),
  ],
  openItem: true,
);

/// A reviewer parked on the subagent model-cost consent, as the item page draws
/// it: an approval on the worker's own session (factory reliability finding 7).
final List<WorkerAskView> _reviewerConsent = [
  (
    role: 'reviewer',
    ask: model.Ask(
      host: 'local',
      id: 'tc-9',
      sessionId: 'sess-rev',
      kind: model.AskKind.approval,
      thread: null,
      title: 'Subagent will use glm-5.3-flash. Approve?',
      body: '',
      actions: const [
        model.AskAction('Approve once', primary: true),
        model.AskAction('Deny'),
      ],
      since: shellNow.subtract(const Duration(minutes: 20)),
      source: AskSource.fleet,
      scope: AskScope.everyone,
    ),
  ),
];

/// Two workers parked at once, each on the same per-session counter id: the
/// implementer asks a question and the reviewer waits on a consent. The id is
/// deliberately shared, because a tool call's id is unique only within its
/// session (factory reliability finding 7).
final List<WorkerAskView> _twoWorkerAsks = [
  _reviewerConsent.single,
  (
    role: 'implementer',
    ask: model.Ask(
      host: 'local',
      id: 'tc-9',
      sessionId: 'sess-impl',
      kind: model.AskKind.question,
      thread: null,
      title: 'Which branch?',
      body: '',
      actions: const [
        model.AskAction('Reply', kind: model.AskActionKind.reply),
      ],
      questions: const [model.AskQuestion(text: 'Which branch?')],
      since: shellNow.subtract(const Duration(minutes: 8)),
      source: AskSource.fleet,
      scope: AskScope.everyone,
    ),
  ),
];

/// What the bridge derived about [_workItem], as a card reads it
/// (factory-legibility D1): its cause, the step it continues into, and whether
/// a retry must grant rounds.
contract.FactoryItemStatus _workItemStatus({
  String cause = '',
  String next = '',
  int nextRound = 0,
  bool retryNeedsRounds = false,
  bool retryNeedsMerges = false,
  String retryBrief = '',
  int unpushed = 0,
  bool unpushedKnown = false,
  String mergeable = '',
  contract.FactoryWorkerStatus? worker,
  List<String>? actions,
  contract.FactoryExplain? explain,
}) => contract.FactoryItemStatus(
  itemID: 'item-8',
  actions: actions,
  cause: cause,
  next: next,
  nextRound: nextRound,
  retryNeedsRounds: retryNeedsRounds,
  retryNeedsMerges: retryNeedsMerges,
  retryBrief: retryBrief,
  explain: explain,
  unpushed: unpushed,
  unpushedKnown: unpushedKnown,
  mergeable: mergeable,
  worker: worker,
  observedAt: '2026-11-17T04:05:00Z',
  waitingSince: '2026-11-17T04:05:00Z',
);

/// A stop told plainly, as the bridge serves it (factory decision cards
/// R1): what happened, its cause, the tried list, the one recommended
/// action and the raw reason behind Details.
///
/// [waiting] is set when the factory settles the stop itself, and neither a
/// recommendation nor an alternative is served then.
contract.FactoryExplain _workItemExplain({
  String what = 'The worker’s turn ended without finishing.',
  String cause = 'environment',
  List<String>? tried = const ['retried after a stall'],
  String? recommendKind = 'retry',
  String recommendLabel = 'Retry',
  String recommendReason = 'Fix the disk space, then retry.',
  List<(String, String, String)> alternatives = const [
    ('stop', 'Pause', 'ends the item; its branch stays'),
    ('set_route', 'Change the model', 'changes the model for the next step'),
  ],
  String detail =
      'synthesizer reported an incomplete turn: no space left on device',
  String? waiting,
}) => contract.FactoryExplain(
  what: what,
  cause: cause,
  tried: tried,
  recommend: waiting != null || recommendKind == null
      ? null
      : contract.FactoryExplainAction(
          kind: recommendKind,
          label: recommendLabel,
          consequence: 'starts the work again from where it stopped',
          reason: recommendReason.isEmpty ? null : recommendReason,
        ),
  alternatives: waiting != null
      ? null
      : [
          for (final (kind, label, consequence) in alternatives)
            contract.FactoryExplainAction(
              kind: kind,
              label: label,
              consequence: consequence,
            ),
        ],
  detail: detail,
  waiting: waiting,
);

/// The status of an item whose worker has a runtime the bridge cannot let the
/// person attest away: it names stop_worker among the actions it admits.
contract.FactoryItemStatus _liveWorkerStatus() => _workItemStatus(
  worker: const contract.FactoryWorkerStatus(
    agentID: 'agent-imp',
    role: 'implementer',
    state: 'live',
  ),
  actions: const ['retry', 'stop', 'reconcile', 'recover', 'stop_worker'],
);

/// The status of a paused item (factory pause and close D1, D3): the bridge
/// admits resume and close on it, and none of the other run controls.
contract.FactoryItemStatus _pausedStatus() =>
    _workItemStatus(actions: const ['resume', 'close']);

/// One finding a review recorded (design C5): the severity the bridge kept, the
/// file and line it names, and the reviewer's title.
Map<String, Object?> _stopFinding(
  String severity,
  String title,
  String path,
  int line,
) => {'severity': severity, 'title': title, 'path': path, 'line': line};

/// One reviewed round of a stopped item: a complete review of the head it
/// pushed, checks that passed on that head, and the findings it left open.
/// [causes] names what the round was for, omitted for a round journalled
/// before causes existed.
Map<String, Object?> _stopRound(
  int number,
  List<Object?> findings, {
  List<String>? causes,
}) {
  final head = 'head-$number';
  final at = '2026-11-17T04:0$number:00Z';
  return {
    'number': number,
    'approvalRevision': 1,
    'implementEffectId': 'effect-implementer',
    'baseSha': 'base-1',
    'headSha': head,
    'treeSha': 'tree-$number',
    'ci': {
      'headSha': head,
      'checks': <Object?>[
        {
          'key': {'kind': 'check_run', 'name': 'test', 'appId': 7},
          'id': 'check-test-$number',
          'sha': head,
          'status': 'completed',
          'conclusion': 'success',
          'url': '',
          'logTail': '',
          'observedAt': at,
        },
      ],
      'complete': true,
      'observedAt': at,
    },
    'implementation': null,
    'review': {
      'operationId': 'effect-reviewer',
      'outcome': 'complete',
      'summary': 'Round $number reviewed.',
      'question': '',
      'reason': '',
      'baseSha': 'base-1',
      'headSha': head,
      'inputsAccessible': true,
      'findings': findings,
    },
    'startedAt': '2026-11-17T03:5$number:00Z',
    'finishedAt': at,
    'causes': ?causes,
  };
}

/// A work item stopped on known findings (design C5): one approval, the rounds
/// it was implemented and reviewed in, and the decision that stopped it.
contract.FactoryItem _stoppedItem({
  required String kind,
  required String reason,
  required List<Object?> rounds,
  int maxRounds = 3,
}) => contract.FactoryItem.fromJson({
  'id': 'item-12',
  'title': 'Accept the findings the rounds left open',
  'state': 'needs_input',
  'stage': 'review',
  'repoId': 'repo-1',
  'projectRoot': '/home/u/alpha',
  'hostId': 'local',
  'branch': 'factory/item-12',
  'baseSha': 'base-1',
  'version': 9,
  'draft': {
    'requestId': 'req-12',
    'title': 'Accept the findings the rounds left open',
    'plan':
        '## Task 1\nShow the trend and the open findings.\n'
        '## Task 2\nAccept them and mark the item ready.\n',
    'spec': 'A stopped item can be read and accepted from its own thread.',
    'config': {
      'repoId': 'repo-1',
      'projectRoot': '/home/u/alpha',
      'hostId': 'local',
      'targetBranch': 'main',
      'workspace': '',
      'native': true,
      'implementerRouting': null,
      'reviewerRouting': null,
      'reviewerInstructions': '',
      'implementerAuto': true,
      'expectedChecks': <Object?>[],
      'noRequiredCiAcknowledged': true,
      'maxRounds': maxRounds,
      'ciPollSeconds': 30,
      'ciWaitSeconds': 900,
    },
  },
  'approvals': <Object?>[
    {
      'revision': 1,
      'plan':
          '## Task 1\nShow the trend and the open findings.\n'
          '## Task 2\nAccept them and mark the item ready.\n',
      'spec': 'A stopped item can be read and accepted from its own thread.',
      'planHash': 'hash-1',
      'config': {
        'repoId': 'repo-1',
        'projectRoot': '/home/u/alpha',
        'hostId': 'local',
        'targetBranch': 'main',
        'workspace': '',
        'native': true,
        'implementerRouting': null,
        'reviewerRouting': null,
        'reviewerInstructions': '',
        'implementerAuto': true,
        'expectedChecks': <Object?>[],
        'noRequiredCiAcknowledged': true,
        'maxRounds': maxRounds,
        'ciPollSeconds': 30,
        'ciWaitSeconds': 900,
      },
      'implementerSubagents': {'enabled': false, 'concurrency': 0},
      'reviewerSubagents': {'enabled': false, 'concurrency': 0},
      'approvedAt': '2026-11-17T03:45:00Z',
    },
  ],
  'grants': <Object?>[],
  'rounds': rounds,
  'workers': <Object?>[
    {
      'agentId': 'agent-imp',
      'sessionId': 'sess-imp',
      'role': 'implementer',
      'spawnEffectId': 'effect-implementer',
      'parked': true,
      'subagents': {'enabled': false, 'concurrency': 0},
    },
    {
      'agentId': 'agent-rev',
      'sessionId': 'sess-rev',
      'role': 'reviewer',
      'spawnEffectId': 'effect-reviewer',
      'parked': true,
      'subagents': {'enabled': false, 'concurrency': 0},
    },
  ],
  'prs': <Object?>[],
  'effects': <Object?>[],
  'decision': {
    'id': 'decision-2',
    'kind': kind,
    'question': '',
    'reason': reason,
    'effectId': 'effect-reviewer',
    'createdAt': '2026-11-17T04:05:00Z',
  },
  'history': <Object?>[
    {
      'sequence': 1,
      'at': '2026-11-17T03:40:00Z',
      'kind': 'created',
      'message': 'the draft was created',
      'effectId': '',
    },
    {
      'sequence': 2,
      'at': '2026-11-17T03:50:00Z',
      'kind': 'implement_started',
      'message': 'the implementer started',
      'effectId': 'effect-implementer',
    },
    {
      'sequence': 3,
      'at': '2026-11-17T04:01:00Z',
      'kind': 'review_completed',
      'message': 'the reviewer finished the round',
      'effectId': 'effect-reviewer',
    },
    {
      'sequence': 4,
      'at': '2026-11-17T04:05:00Z',
      // factoryDecision records the decision's own kind as the event's.
      'kind': kind,
      'message': reason,
      'effectId': '',
    },
  ],
  'createdAt': '2026-11-17T03:40:00Z',
  'approvedAt': '2026-11-17T03:45:00Z',
  'updatedAt': '2026-11-17T04:05:00Z',
});

/// A stop whose reviews stopped falling: the findings a repair has to answer
/// went 2 → 1 → 1 → 1, so the last three reviews do not fall and another round
/// buys the same repair again (design C3).
///
/// Its checks passed on the latest head and no finding blocks it, so the bridge
/// would take an acceptance: the card draws it as the one primary answer.
contract.FactoryItem _notConvergingItem() => _stoppedItem(
  kind: 'not_converging',
  reason:
      'should-fix and blocking per review: 2, 1, 1, 1; still open: The '
      'acceptance keeps the reason only while the screen lives',
  rounds: [
    _stopRound(1, [
      _stopFinding(
        'should-fix',
        'The trend counts a finding a repair answered',
        'app/lib/src/ui/factory/convergence_card.dart',
        41,
      ),
      _stopFinding(
        'should-fix',
        'The acceptance keeps the reason only while the screen lives',
        'app/lib/src/ui/factory/item_asks.dart',
        130,
      ),
    ]),
    _stopRound(2, [
      _stopFinding(
        'should-fix',
        'The acceptance keeps the reason only while the screen lives',
        'app/lib/src/ui/factory/item_asks.dart',
        130,
      ),
    ]),
    _stopRound(3, [
      _stopFinding(
        'should-fix',
        'The acceptance keeps the reason only while the screen lives',
        'app/lib/src/ui/factory/item_asks.dart',
        130,
      ),
      _stopFinding(
        'nit',
        'Name the round the trend starts at',
        'app/lib/src/ui/factory/convergence_card.dart',
        30,
      ),
      _stopFinding(
        'nit',
        'The findings list repeats the severity the trend counts',
        'app/lib/src/ui/factory/convergence_card.dart',
        146,
      ),
    ]),
    // The fourth review answers the third's should-fix and finds the same
    // count again: 1, 1, 1 in the window is what the stop is for.
    _stopRound(4, [
      _stopFinding(
        'should-fix',
        'The acceptance keeps the reason only while the screen lives',
        'app/lib/src/ui/factory/item_asks.dart',
        130,
      ),
    ]),
  ],
);

/// A stop whose latest review left six nits, the shape a second look marks
/// (spec O6): two raised nits among six.
contract.FactoryItem _secondLookItem() => _stoppedItem(
  kind: 'not_converging',
  reason: 'the rounds are not converging',
  rounds: [
    _stopRound(1, [
      _stopFinding(
        'nit',
        'Spell the flag clearly',
        'app/lib/src/model/work_item_model.dart',
        10,
      ),
      _stopFinding(
        'nit',
        'Drop the unused helper',
        'app/lib/src/model/work_item_model.dart',
        20,
      ),
      _stopFinding(
        'nit',
        'Name the timeout constant',
        'app/lib/src/model/work_item_model.dart',
        30,
      ),
      _stopFinding(
        'nit',
        'Close the dropped response',
        'app/lib/src/model/work_item_model.dart',
        40,
      ),
      _stopFinding(
        'nit',
        'Tidy the comment',
        'app/lib/src/ui/factory/convergence_card.dart',
        50,
      ),
      _stopFinding(
        'nit',
        'Keep the empty list',
        'app/lib/src/ui/factory/convergence_card.dart',
        60,
      ),
    ]),
  ],
);

/// What quick decisions said about [_secondLookItem]'s review: every nit in
/// review order, two of them raised, in [mode].
contract.FactorySecondLook _secondLookAnswer(String mode) {
  assert(
    mode == '' || mode == 'record' || mode == 'on',
    'mode must be off, record or on',
  );
  const titles = [
    'Spell the flag clearly',
    'Drop the unused helper',
    'Name the timeout constant',
    'Close the dropped response',
    'Tidy the comment',
    'Keep the empty list',
  ];
  return contract.FactorySecondLook(
    mode: mode,
    round: 1,
    nits: [
      for (var index = 0; index < titles.length; index++)
        contract.FactoryNitSecondLook(
          index: index,
          title: titles[index],
          serious: index == 1
              ? 0.82
              : index == 4
              ? 0.91
              : 0.2,
          raised: index == 1 || index == 4,
        ),
    ],
  );
}

/// A stop whose round allowance ran out with a blocking finding open: the
/// bridge would refuse an acceptance, so the card draws it disabled with the
/// reason in its tooltip (design C5). Its checks passed on the latest head, so
/// the blocking finding is the one reason an acceptance cannot be sent.
contract.FactoryItem _exhaustedOnABlocker() => _stoppedItem(
  kind: 'exhausted',
  reason: 'implementation round allowance exhausted',
  maxRounds: 2,
  rounds: [
    _stopRound(1, [
      _stopFinding(
        'should-fix',
        'A repair that changes nothing is counted as converging',
        'app/lib/src/model/work_item_model.dart',
        812,
      ),
      _stopFinding(
        'should-fix',
        'The retry keeps the rounds the item already spent',
        'app/lib/src/ui/factory/recovery_form.dart',
        149,
      ),
    ]),
    _stopRound(2, [
      _stopFinding(
        'blocking',
        'The retry starts a second implementer over the same branch',
        'internal/factory/recovery.go',
        88,
      ),
      _stopFinding(
        'should-fix',
        'The retry keeps the rounds the item already spent',
        'app/lib/src/ui/factory/recovery_form.dart',
        149,
      ),
    ]),
  ],
);

/// A stop at the conflict-merge cap (design D3, D7): main has cost three of
/// the six conflict merges the approval allows, and the bridge's own reason
/// says how many.
contract.FactoryItem _mergeCapItem() => _stoppedItem(
  kind: 'merge_cap',
  reason:
      'pull request #305 conflicts with main and this approval has used 3 of '
      'its 6 conflict merges; grant merges to have the conflict repaired, '
      'or resolve it by hand',
  rounds: [
    _stopRound(1, const [], causes: ['first']),
    _stopRound(2, const [], causes: ['conflict']),
    _stopRound(3, const [], causes: ['conflict']),
    _stopRound(4, const [], causes: ['conflict']),
  ],
);

/// One round per cause word (design D7): the item panel's round list names
/// each round's causes, and the line sums what the rounds were spent on —
/// four repairs of the five the approval allows, a merge, a question and a
/// resume.
contract.FactoryItem _roundsListItem() => _stoppedItem(
  kind: 'not_converging',
  reason: 'the rounds are not converging',
  maxRounds: 5,
  rounds: [
    _stopRound(1, const [], causes: ['first']),
    _stopRound(2, const [], causes: ['ci']),
    _stopRound(3, const [], causes: ['review']),
    _stopRound(4, const [], causes: ['continuation']),
    _stopRound(5, const [], causes: ['conflict']),
    _stopRound(6, const [], causes: ['question']),
    _stopRound(7, const [], causes: ['resume']),
  ],
);

/// A step that failed the same way three times in a row (journal-size design
/// J3): the card names the situation and the body is the bridge's own reason —
/// the step, the count and the error as the worker reported it.
contract.FactoryItem _repeatedFailureItem() => _stoppedItem(
  kind: 'repeated_failure',
  reason:
      'restack failed 3 times in a row with the same error: rebasing onto '
      '1f2e3d4 conflicts in app/lib/src/ui/factory/item_asks.dart',
  rounds: [
    _stopRound(1, [
      _stopFinding(
        'should-fix',
        'The loop that restacked the same conflict is not interrupted',
        'web/bridge/factory_controller.go',
        475,
      ),
    ]),
  ],
);

/// A queued item whose repository the bridge cannot read: it has not started
/// — one approval, and no base commit, round, worker, effect or pull request —
/// and holds the `ci_unavailable` decision the factory raised for it.
contract.FactoryItem _unreadableRepositoryItem() {
  final json = _workItem(
    id: 'item-8',
    title: 'Work item thread',
    itemState: 'needs_input',
    decisionKind: 'ci_unavailable',
  ).toJson();
  const reason = "the repository can't be read: forge API returned 404";
  json['baseSha'] = '';
  json['rounds'] = <Object?>[];
  json['workers'] = <Object?>[];
  json['prs'] = <Object?>[];
  json['effects'] = <Object?>[];
  json['approvals'] = <Object?>[
    {
      'revision': 1,
      'plan': '## Task 1\nRead the item.\n## Task 2\nApprove it.\n',
      'spec': 'Ship the work item thread.',
      'planHash': 'hash-1',
      'config': {
        'repoId': 'repo-1',
        'projectRoot': '/home/u/alpha',
        'hostId': 'local',
        'targetBranch': 'main',
        'workspace': '',
        'native': true,
        'implementerRouting': null,
        'reviewerRouting': null,
        'reviewerInstructions': '',
        'implementerAuto': true,
        'expectedChecks': <Object?>[],
        'noRequiredCiAcknowledged': true,
        'maxRounds': 3,
        'ciPollSeconds': 30,
        'ciWaitSeconds': 900,
      },
      'implementerSubagents': {'enabled': false, 'concurrency': 0},
      'reviewerSubagents': {'enabled': false, 'concurrency': 0},
      'approvedAt': '2026-11-17T03:45:00Z',
    },
  ];
  (json['decision'] as Map<String, Object?>)['reason'] = reason;
  json['history'] = <Object?>[
    {
      'sequence': 1,
      'at': '2026-11-17T03:40:00Z',
      'kind': 'created',
      'message': 'the draft was created',
      'effectId': '',
    },
    {
      'sequence': 2,
      'at': '2026-11-17T03:45:00Z',
      'kind': 'plan_approved',
      'message': 'draft approved and queued',
      'effectId': '',
    },
    {
      'sequence': 3,
      'at': '2026-11-17T04:05:00Z',
      'kind': 'ci_unavailable',
      'message': reason,
      'effectId': '',
    },
  ];
  return contract.FactoryItem.fromJson(json);
}

/// The status the bridge serves for [_unreadableRepositoryItem]: the cause is
/// `repository_unreadable`, and the explain names the repository rather than a
/// pull request's checks, with nothing tried yet.
contract.FactoryItemStatus _repositoryUnreadableStatus() => _workItemStatus(
  cause: 'repository_unreadable',
  next: 'spawn',
  explain: _workItemExplain(
    what: "The item's repository couldn't be read.",
    cause: 'external',
    tried: null,
    recommendKind: 'retry',
    recommendReason: '',
    alternatives: const [('stop', 'Pause', 'ends the item; its branch stays')],
    detail: "the repository can't be read: forge API returned 404",
  ),
);

/// A stopped item's thread, or one of its §7 states (design C5).
///
/// [onAccept] is the host's acceptance: a host that cannot accept draws none,
/// so every case here offers one. The others are the host's own answers, so a
/// person reading the shot sees the card a real item draws.
Widget _stoppedScreen({
  StateKind? state,
  contract.FactoryItem? item,
  contract.FactoryItemStatus? status,
  contract.FactorySecondLook? secondLook,
  Future<void> Function(String reason)? onAccept,
  Future<void> Function(RecoveryChoice choice)? onRetryWork,
}) => WorkItemScreen(
  item: wmodel.WorkItemView.of(
    'local',
    item ?? _notConvergingItem(),
    status: status,
    secondLook: secondLook,
  ),
  state: state,
  now: shellNow,
  models: [
    ModelChoice(ref: 'local/single', provider: 'local', model: 'single'),
    ModelChoice(ref: 'local/deep', provider: 'local', model: 'deep'),
  ],
  onAccept: onAccept ?? (_) async {},
  onRetryWork: onRetryWork ?? (_) async {},
  onStop: () async {},
);

/// The same card after the bridge refused the acceptance it was given (design
/// C5): its own words under the ask, and the reason the person typed still in
/// hand for the next attempt.
///
/// The refusal is the card's own state — it is what the bridge's answer becomes
/// — so this fixture reaches it as a person does: it presses the card's one
/// acceptance, answers its sheet with the reason typed, and lets the host
/// refuse. The card, the sheet and the words are the screen's own; only the
/// taps are made here, because a shot is a widget rather than a test's gestures.
class _RefusedAcceptance extends StatefulWidget {
  const _RefusedAcceptance();

  /// The reason the person typed into the acceptance's sheet.
  static const String reason =
      'Both findings are in code this change already touches, and the next '
      'plan rewrites them.';

  /// What the bridge answered: the conflict of an acceptance sent against a
  /// decision someone else answered while the sheet was open
  /// (web/bridge/factory_controller.go's factoryApplyAcceptance).
  static const String refusal =
      'factory conflict: the acceptance answers a decision this item is no '
      'longer stopped on';

  @override
  State<_RefusedAcceptance> createState() => _RefusedAcceptanceState();
}

class _RefusedAcceptanceState extends State<_RefusedAcceptance> {
  @override
  void initState() {
    super.initState();
    // The tap is made once the card is laid out: the acceptance is the card's
    // own control, found in the tree the screen built.
    WidgetsBinding.instance.addPostFrameCallback((_) => _refuse());
  }

  void _refuse() {
    if (!mounted) return;
    final accept = _control(acceptLabel, from: context);
    if (accept == null) return;
    // The acceptance, which opens its sheet and waits for the reason typed.
    accept();
    // The sheet's own accept answers it with the words (design C5), so the
    // reason is the one a person typed and the card is the one it draws.
    Navigator.of(context, rootNavigator: true).pop(_RefusedAcceptance.reason);
  }

  @override
  Widget build(BuildContext context) => _stoppedScreen(
    onAccept: (reason) async => throw BridgeFailure(
      409,
      jsonEncode({'error': _RefusedAcceptance.refusal, 'code': 'conflict'}),
    ),
  );
}

/// The first enabled control labelled [label] under [from], or null when the
/// tree it built offers none.
VoidCallback? _control(String label, {required BuildContext from}) {
  VoidCallback? found;
  void visit(Element element) {
    if (found != null) return;
    final widget = element.widget;
    if (widget is Btn && widget.label == label && widget.onTap != null) {
      found = widget.onTap;
      return;
    }
    element.visitChildren(visit);
  }

  (from as Element).visitChildren(visit);
  return found;
}

/// The stopped item's thread after the bridge refused an acceptance, with the
/// bridge's words under the card and the typed reason kept for the next
/// attempt.
Widget _refusedAcceptance() => const _RefusedAcceptance();

/// The same card after the bridge refused the retry it was given (design D7):
/// its own words under the card, and the decision still in hand for the next
/// attempt (the sheet's `refused state`).
///
/// The refusal is the card's own state — it is what the bridge's answer
/// becomes — so this fixture reaches it as a person does: it presses the
/// card's retry and lets the host refuse.
class _RefusedRetry extends StatefulWidget {
  const _RefusedRetry({required this.item, this.status});

  final contract.FactoryItem item;

  /// What the bridge derived about the item: the status that makes the form
  /// show and the retry send the grant it adds to.
  final contract.FactoryItemStatus? status;

  /// What the bridge answered: a retry answered against a decision that has
  /// moved on since the form was opened (factoryApplyCommand's conflict).
  static const String refusal =
      'factory conflict: the retry answers a decision this item is no '
      'longer stopped on';

  @override
  State<_RefusedRetry> createState() => _RefusedRetryState();
}

class _RefusedRetryState extends State<_RefusedRetry> {
  @override
  void initState() {
    super.initState();
    // The tap is made once the card is laid out: the retry is the card's own
    // control, found in the tree the screen built.
    WidgetsBinding.instance.addPostFrameCallback((_) => _refuse());
  }

  void _refuse() {
    if (!mounted) return;
    final retry = _control(wmodel.retryLabel, from: context);
    if (retry == null) return;
    retry();
  }

  @override
  Widget build(BuildContext context) => _stoppedScreen(
    item: widget.item,
    status: widget.status,
    onRetryWork: (_) async => throw BridgeFailure(
      409,
      jsonEncode({'error': _RefusedRetry.refusal, 'code': 'conflict'}),
    ),
  );
}

/// The stopped item's thread after the bridge refused its retry, with the
/// bridge's words under the card.
Widget _refusedRetry(
  contract.FactoryItem item, {
  contract.FactoryItemStatus? status,
}) => _RefusedRetry(item: item, status: status);

/// A plan run: two tasks, the first passed with a repair round, the second
/// running, and a question waiting on a person.
RunModel _runModel() => RunModel(
  agentID: 'a-1',
  run: contract.SDDRun.fromJson({
    'active': true,
    'planName': 'F6 plan 2',
    'branch': 'sdd/run-1',
    'totalTasks': 2,
    'doneTasks': 1,
    'currentTask': 2,
    'phase': 'verify',
    'detail': 'go test ./... is running',
    'fixRound': 0,
    'maxFixRounds': 3,
    'tokensUsed': 12000,
    'tokensMax': 200000,
    'finished': false,
    'succeeded': false,
    'startedAt': 1763351900000,
    'phaseStartedAt': 1763352000000,
    'tasks': [
      {
        'n': 1,
        'title': 'Read the item',
        'dependsOn': <int>[],
        'status': 'done',
        'startedAt': 1763351900000,
        'endedAt': 1763351990000,
        'fixRounds': 1,
        'commit': {'base': 'base-1', 'head': 'head-1'},
        'stages': [
          {'name': 'implement', 'state': 'done'},
          {'name': 'verify', 'state': 'done', 'detail': 'go test ./... passed'},
          {'name': 'review', 'state': 'done'},
          {'name': 'commit', 'state': 'done'},
        ],
      },
      {
        'n': 2,
        'title': 'Approve it',
        'dependsOn': [1],
        'status': 'active',
        'startedAt': 1763352000000,
        'fixRounds': 0,
        'stages': [
          {'name': 'implement', 'state': 'active'},
        ],
      },
    ],
    'gate': {
      'taskN': 2,
      'question': 'Should the fixtures be regenerated in the same commit?',
    },
  }),
  answer: (answer) async {},
);

/// The plan run, or one of its §7 states.
Widget _runScreen({StateKind? state}) =>
    RunScreen(model: _runModel(), state: state, now: shellNow);

/// The files the plan handoff's fixture thread changed: one edited, one new.
const _planFiles = [
  DiffFile(path: 'internal/repo/fixtures.go', added: 12, removed: 3),
  DiffFile(path: 'internal/repo/fixtures_test.go', added: 40, removed: 0),
];

/// The unified diff the same route reports, which a file's row opens.
const _planDiff =
    'diff --git a/internal/repo/fixtures.go b/internal/repo/fixtures.go\n'
    '--- a/internal/repo/fixtures.go\n'
    '+++ b/internal/repo/fixtures.go\n'
    '@@ -1,3 +1,4 @@\n'
    ' package repo\n'
    ' \n'
    '+// Fixtures are read by the scanner.\n'
    ' func Load() {}\n'
    'diff --git a/internal/repo/fixtures_test.go '
    'b/internal/repo/fixtures_test.go\n'
    '--- a/internal/repo/fixtures_test.go\n'
    '+++ b/internal/repo/fixtures_test.go\n'
    '@@ -0,0 +1,2 @@\n'
    '+package repo\n'
    '+// TestLoad covers the fixture reader.\n';

/// A planning thread's handoff (external agents plan 5, task 7), or one of its
/// §7 states: the plan the agent wrote, the specification the person may add,
/// the files it may carry ([files]) and a newer answer ([newer]).
Widget _planHandoffSheet({
  StateKind? state,
  bool files = false,
  bool newer = false,
}) {
  var answer =
      '## Task 1\nMap the fixtures and who reads them.\n\n'
      '## Task 2\nDelete the ones nothing reads.\n';
  final plan = PlanHandoffModel(
    agentID: 'a-1',
    lastAnswer: () => answer,
    changed: files
        ? () async => const DiffResult(files: _planFiles, diff: _planDiff)
        : null,
    capture: (request) async => contract.PlannerSnapshotReply(
      id: 'snap-9',
      sha256: 'a1b2c3d4e5f6',
      baseCommit: 'c0ffee1',
      artifacts: [
        contract.PlannerSnapshotArtifact(
          kind: 'plan',
          content: request.plan,
          sha256: 'p9',
        ),
        if (request.spec.isNotEmpty)
          contract.PlannerSnapshotArtifact(
            kind: 'spec',
            content: request.spec,
            sha256: 's9',
          ),
      ],
      files: const [],
      createdAt: '2026-12-01T04:00:00Z',
      rejected: const [],
    ),
  );
  // The thread answered again after the plan was taken from it: the answer is
  // offered, never taken by itself.
  if (newer) answer = '$answer\n## Task 3\nUpdate the docs that name them.\n';
  return planHandoffSheet(plan, state: state, host: 'studio-box');
}

/// The paths a capture refused, with each reason: the sheet that names them
/// rather than dropping them silently.
Widget _planRefusals() => planRefusalsSheet(
  const PlanSnapshot(
    id: 'snap-8',
    sha256: 'c0ffee1234',
    baseCommit: 'base-8',
    plan: '## Task 1\nMap the fixtures and who reads them.\n',
    spec: 'Nothing that reads them is left unbuilt.\n',
    rejected: [
      contract.PlannerRejection(
        path: 'internal/repo/fixtures_generated.go',
        reason: 'the file is generated',
      ),
      contract.PlannerRejection(
        path: '.env.local',
        reason: 'the capture refuses environment files',
      ),
    ],
  ),
);

/// The host's own choices for a handoff review: one repository and one profile.
const _handoffChoices = HandoffChoices(
  repositories: [
    HandoffRepository(
      id: 'repo-1',
      url: 'https://github.com/acme/marshal',
      branch: 'main',
      forge: 'github',
      credential: RepositoryCredential.ready,
    ),
  ],
  models: [
    ModelChoice(ref: 'local/single', provider: 'local', model: 'single'),
  ],
  defaultModel: 'local/single',
  reviewerModel: 'local/single',
  configuredProviders: {'local'},
);

/// A review whose files were changed against a commit the target branch has
/// moved past: the bridge refuses the handoff, and the sheet says so in its own
/// words with the plan's way out beside them.
Widget _movedBranch() =>
    handoffSheet(_movedBranchReview(), plansOffWithoutFiles: true);

HandoffModel _movedBranchReview() {
  final review = HandoffModel(
    defaults: const ProjectDefaults(repoID: 'repo-1', maxRounds: 3),
    projectRoot: '/home/u/marshal',
    title: 'Clean up the test fixtures',
    plan: '## Task 1\nMap the fixtures and who reads them.\n',
    spec: 'Nothing that reads them is left unbuilt.\n',
    choices: _handoffChoices,
    reviewedSnapshot: const PlanSnapshot(
      id: 'snap-7',
      sha256: 'b7b7b7b7',
      baseCommit: 'c0ffee1',
      plan: '## Task 1\nMap the fixtures and who reads them.\n',
      spec: 'Nothing that reads them is left unbuilt.\n',
      files: [
        contract.PlannerSnapshotFile(
          path: 'internal/repo/fixtures.go',
          operation: 'modify',
          baseSHA256: 'b1',
          contentSHA256: 'c1',
          executable: false,
          diff:
              '--- a/internal/repo/fixtures.go\n'
              '+++ b/internal/repo/fixtures.go\n',
        ),
      ],
    ),
    agentID: 'a-1',
    // The refusal the bridge sends when the target branch moved, so the
    // registered screen shows the way out it names, not just a plain review.
    failure:
        'These files were changed against c0ffee1, and main is now at '
        'deadbee. Bring the thread up to date and freeze it again, or '
        'hand off the plan without files.',
    create: (draft) async => throw StateError('the fixture creates nothing'),
    handoffSnapshot: (agent, snapshotID, request) async => throw BridgeFailure(
      409,
      jsonEncode({
        'error':
            'These files were changed against c0ffee1, and main is now at '
            'deadbee. Bring the thread up to date and freeze it again, or '
            'hand off the plan without files.',
        'code': 'plan_base_moved',
      }),
    ),
  );
  // The bridge needs a check or the acknowledgement before it stores an item.
  review.setNoRequiredCIAcknowledged(true);
  // The tier the review would author the draft at (factory queue priority D8).
  review.setPriority(FactoryPriority.urgent);
  // The refusal is what the sheet is showing: approving is how it is asked for.
  unawaited(review.approve());
  return review;
}

/// The project's factory defaults for a working draft's review: one repository,
/// no checks (the review acknowledges that), three rounds.
const _draftDefaults = ProjectDefaults(repoID: 'repo-1', maxRounds: 3);

/// One draft's stored content, as the Studio saves the review below: the
/// repository is left blank to follow the project, which states one, and the
/// checks are acknowledged rather than named.
const _draftContent = WorkingDraftContent(
  title: 'Clean up the test fixtures',
  plan: '## Task 1\nMap the fixtures and who reads them.\n',
  spec: 'Nothing that reads them is left unbuilt.\n',
  repoID: '',
  targetBranchOverride: '',
  workspaceOverride: '',
  implementerOverride: '',
  reviewerOverride: '',
  reviewerInstructions: '',
  maxRoundsOverride: '',
  ciPollOverride: '',
  ciWaitOverride: '',
  checksMode: 'none',
  expectedChecksText: '',
  native: true,
  nativeChosen: false,
  implementerAuto: true,
  noRequiredCIAcknowledged: true,
);

/// The draft the fixture's review is editing, as the bridge holds it.
const _heldDraft = WorkingDraft(
  id: 'd-1',
  projectRoot: '/home/u/marshal',
  version: 2,
  state: 'editing',
  content: _draftContent,
  updatedAt: '2026-11-17T04:00:00Z',
);

/// One project's drafts, in the state a fixture is about: a version the bridge
/// holds, and the routes that put it there. [conflict] is a save the bridge
/// refused, [conversion] a conversion it answered.
DraftsModel _fixtureDrafts({
  bool conflict = false,
  DraftConversion conversion = DraftConversion.none,
}) {
  final model = DraftsModel(
    projectRoot: _heldDraft.projectRoot,
    // Long enough never to fire on its own: the fixture is what writes.
    autosave: const Duration(seconds: 30),
    create: (request) async => _heldDraft,
    save: (id, request) async {
      if (conflict) throw BridgeFailure(409, 'conflict');
      return WorkingDraft(
        id: id,
        projectRoot: _heldDraft.projectRoot,
        version: _heldDraft.version + 1,
        state: 'editing',
        content: request.content,
        updatedAt: '2026-11-17T04:05:00Z',
      );
    },
    // The version the bridge holds after a refusal: `editing` with its reason
    // for a refusal, `converting` for an outcome it never established.
    read: (id) async => WorkingDraft(
      id: id,
      projectRoot: _heldDraft.projectRoot,
      version: _heldDraft.version + 2,
      state: conversion == DraftConversion.uncertain ? 'converting' : 'editing',
      content: _heldDraft.content,
      updatedAt: _heldDraft.updatedAt,
      error: conversion == DraftConversion.refused
          ? 'The factory refused it: the target branch has moved.'
          : '',
    ),
    list: (root) async => [_heldDraft],
    remove: (id, request) async {},
    convert: (id, request) async =>
        throw BridgeFailure(409, 'the factory refused it'),
  );
  model.adopt(_heldDraft);
  if (conflict) {
    model.scheduleSave(_draftContent);
    unawaited(model.saveNow());
  }
  return model;
}

/// A handoff kept as a working draft (F6 decision 10): the sheet a person
/// opened from the composer, with where its draft stands — saved, in
/// [conflict], [refused] by the bridge, or [uncertain].
Widget _workingDraftSheet({
  StateKind? state,
  bool conflict = false,
  bool refused = false,
  bool uncertain = false,
}) {
  final drafts = _fixtureDrafts(
    conflict: conflict,
    conversion: refused
        ? DraftConversion.refused
        : (uncertain ? DraftConversion.uncertain : DraftConversion.none),
  );
  final review = HandoffModel(
    defaults: _draftDefaults,
    projectRoot: _heldDraft.projectRoot,
    title: 'Clean up the test fixtures',
    plan: '## Task 1\nMap the fixtures and who reads them.\n',
    spec: 'Nothing that reads them is left unbuilt.\n',
    choices: _handoffChoices,
    drafts: drafts,
    settingsVersion: '"settings-1"',
    readSettingsVersion: (root) async => '"settings-1"',
    create: (draft) async => throw StateError('the fixture creates nothing'),
  );
  if (refused || uncertain) {
    // The bridge needs the acknowledgement before it stores an item.
    review.setNoRequiredCIAcknowledged(true);
    // The refusal or the unknown outcome is what the sheet is showing:
    // approving is how it is asked for.
    unawaited(review.approve());
  }
  return handoffSheet(review, state: state);
}

/// The composer's model for a fixture: a project that is trusted and available,
/// with no recent prompts, issues or recipes, so the Drafts menu is the
/// subject.
NewWorkModel _composerModel() => NewWorkModel(
  defaults: NewWorkDefaults.fromProject(
    const contract.ProjectStatus(
      root: '/home/u/marshal',
      available: true,
      trust: contract.TrustState.trustTrusted,
      isolation: 'available',
    ),
  ),
  recentPrompts: () async => const contract.RecentPrompts(prompts: []),
  issues: (project) async => const [],
  recipes: () async => const [],
  spawn: (request) async => const contract.SpawnResult(agentID: 'a-9'),
  options: const {},
  notes: const {},
  models: () async => _marshalModelsConfig(),
);

/// A start composer whose Agent chip holds an external agent: with the model
/// and effort it last offered ([withOptions]), or none yet, which leaves the
/// Model chip on the agent's own and its note naming where models appear.
NewWorkModel _externalComposerModel({required bool withOptions}) =>
    NewWorkModel(
      defaults: NewWorkDefaults.fromProject(
        const contract.ProjectStatus(
          root: '/home/u/marshal',
          available: true,
          trust: contract.TrustState.trustTrusted,
          isolation: 'available',
        ),
      ),
      recentPrompts: () async => const contract.RecentPrompts(prompts: []),
      issues: (project) async => const [],
      recipes: () async => const [],
      spawn: (request) async => const contract.SpawnResult(agentID: 'a-9'),
      options: const {},
      notes: const {},
      agents: (project) async => contract.ExternalAgents(
        agents: {
          'claude-agent': contract.ExternalAgent(
            command: 'claude-agent',
            title: 'Claude Agent',
            plans: true,
            options: withOptions ? _agentOptions().options : null,
          ),
        },
        detected: const [],
        projects: const [],
        keyStore: 'keychain',
        allowed: true,
      ),
      projectAgent: (project) async => 'claude-agent',
    );

/// The start composer with an external agent chosen and its overrides open,
/// so the Model and Effort chips are what the shot shows.
Widget _externalComposer({required bool withOptions, StateKind? state}) =>
    ProjectComposer(
      model: _externalComposerModel(withOptions: withOptions),
      project: '/home/u/marshal',
      host: 'local',
      now: shellNow,
      state: state,
      initialOptionsOpen: true,
    );

/// The start composer with Marshal's own agent chosen and its overrides open,
/// so the Model and Effort chips the host's models fill are what the shot
/// shows.
Widget _marshalComposer({StateKind? state}) => ProjectComposer(
  model: _composerModel(),
  project: '/home/u/marshal',
  host: 'local',
  now: shellNow,
  state: state,
  drafts: const [],
  initialOptionsOpen: true,
);

/// The start composer with Marshal's Model menu open, so the long list of
/// thirty models — scrolling within the menu — is what the shot shows. The
/// menu is opened as a person does, through the composer's own chip control,
/// found in the tree the composer built.
class _ComposerWithModelMenu extends StatefulWidget {
  const _ComposerWithModelMenu({this.state});

  final StateKind? state;

  @override
  State<_ComposerWithModelMenu> createState() => _ComposerWithModelMenuState();
}

class _ComposerWithModelMenuState extends State<_ComposerWithModelMenu> {
  bool _opened = false;
  int _frames = 0;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) => _open());
  }

  void _open() {
    if (_opened || !mounted) return;
    VoidCallback? toggle;
    void visit(Element element) {
      if (toggle != null) return;
      final widget = element.widget;
      if (widget is Btn &&
          widget.label.startsWith('Model:') &&
          widget.onTap != null) {
        toggle = widget.onTap;
        return;
      }
      element.visitChildren(visit);
    }

    (context as Element).visitChildren(visit);
    if (toggle == null) {
      // The composer reads its host's models over a frame or two: ask for
      // another frame and look again.
      if (_frames++ < 4) {
        WidgetsBinding.instance.addPostFrameCallback((_) => _open());
        WidgetsBinding.instance.scheduleFrame();
      }
      return;
    }
    _opened = true;
    toggle!();
  }

  @override
  Widget build(BuildContext context) => _marshalComposer(state: widget.state);
}

/// One project's composer (agent-first Studio, task 2) with its unfinished
/// [drafts] in the Options menu, or with none.
Widget _composer({StateKind? state, bool drafts = true}) => ProjectComposer(
  model: _composerModel(),
  project: '/home/u/marshal',
  host: 'local',
  now: shellNow,
  state: state,
  drafts: drafts
      ? [
          DraftVersion(
            id: 'd-1',
            version: 2,
            title: 'Clean up the test fixtures',
            plan: '## Task 1\nMap the fixtures and who reads them.\n',
            spec: '',
            state: 'editing',
            updatedAt: shellNow
                .subtract(const Duration(minutes: 5))
                .toIso8601String(),
          ),
          DraftVersion(
            id: 'd-2',
            version: 4,
            title: 'Waiting on the bridge',
            plan: '',
            spec: '',
            state: 'converting',
            updatedAt: shellNow
                .subtract(const Duration(minutes: 2))
                .toIso8601String(),
          ),
        ]
      : const [],
);

/// Settings › External agents › Claude Agent: its accounts.
Widget _accountsPage({
  bool limited = false,
  String? selected,
  StateKind? state,
}) => _settings(
  section: 5,
  state: state,
  accounts: accountsFixture(limited: limited, selected: selected),
);

/// The sheet that signs Sam in, over the page it opens from.
Widget _signInSheet({StateKind? state}) {
  final accounts = accountsFixture();
  return Opened(
    open: (context) {
      unawaited(
        showSignInSheet(
          context,
          model: accounts,
          account: accounts.accounts.last,
          machine: 'strix',
        ),
      );
      return true;
    },
    child: _settings(section: 5, state: state, accounts: accounts),
  );
}

/// The Order tab as the screen registry names it: [side] shown, Claude in the
/// factory pool when [agent], [full] or [allClosed] states its rows, a shared
/// pool when [shared], and no pool states when [older].
Widget _inferenceOrder({
  StateKind? state,
  OrderSide side = OrderSide.builds,
  bool agent = false,
  bool full = false,
  bool allClosed = false,
  bool shared = false,
  bool older = false,
  bool quick = false,
  bool quickNone = false,
  bool quickNoModels = false,
  contract.ProviderDay? day,
}) {
  // The reviews side has no model on this machine (picture 2); its pool is
  // named 'reviews' in the fixture, and 'factory' when the two share a pool.
  final reviews = side == OrderSide.reviews && !shared;
  final rows = [
    if (agent)
      ('agent:claude/haiku', allClosed ? 'paused' : (full ? 'full' : 'open')),
    ('openscale.so/deepseek-v4.1-flash', allClosed ? 'paused' : 'slower'),
    ('ollama-cloud/deepseek-v4.1-flash', allClosed ? 'full' : 'open'),
    if (!reviews) ('local/qwen3-coder', allClosed ? 'full' : 'open'),
  ];
  final next = rows.indexWhere((r) => r.$2 == 'open');
  final until = shellNow
      .add(const Duration(hours: 3))
      .toUtc()
      .toIso8601String();
  final choices = older
      ? null
      : [
          for (final tier in orderTiers)
            contract.FactoryPoolChoice(
              pool: reviews ? 'reviews' : 'factory',
              tier: tier,
              rows: [
                for (final (i, (model, state)) in rows.indexed)
                  contract.FactoryPoolChoiceRow(
                    model: model,
                    state: state,
                    next: i == next,
                    until: state == 'paused' ? until : null,
                  ),
              ],
            ),
        ];
  return _settings(
    section: 4,
    inferenceTab: 1,
    state: state,
    side: side,
    choices: choices,
    plans: day == null ? null : inferencePlans(shellNow, day: day),
    externalAgents: agent ? {'claude': claudeAgent} : const {},
    routing: quick || quickNone || quickNoModels
        ? _quickRouting(chosen: quick, withModels: !quickNoModels)
        : shared
        ? inferenceRouting(reviewerPool: 'factory')
        : agent
        ? inferenceRouting(settings: _agentSettings())
        : reviews
        ? inferenceRouting(settings: _reviewsSettings())
        : null,
  );
}

const _groupOllama = 'ollama-cloud/deepseek-v4.1-flash:1214';
const _groupOpencode = 'opencode-go/deepseek-v4.1-flash';
const _groupOpenscale = 'openscale.so/deepseek/deepseek-v4.1-flash';

InferenceRouting _groupRouting({bool moved = false, bool withGroup = true}) {
  final base = inferenceRouting();
  final baseState = base.settings!;
  final models = base.models!;
  final settings = contract.FactoryHostSettings.fromJson({
    ...inferenceSettings.toJson(),
    if (withGroup)
      'modelGroups': [
        {
          'name': 'DeepSeek V4.1 Flash',
          'models': [
            {'model': _groupOllama, 'build': '1214'},
            {'model': _groupOpencode, 'build': '1214'},
            {'model': _groupOpenscale},
          ],
        },
      ],
    'providerPools': [
      {
        'name': 'factory',
        'routes': [
          {'model': _groupOllama},
          {'model': _groupOpencode},
          {'model': _groupOpenscale},
        ],
        if (withGroup)
          'groups': [
            {'name': 'DeepSeek V4.1 Flash'},
          ],
      },
      {
        'name': 'reviews',
        'routes': [
          {'model': _groupOllama},
        ],
      },
    ],
    'defaultImplementerPool': 'factory',
    'defaultReviewerPool': 'reviews',
  });
  return InferenceRouting(
    settings: contract.FactoryHostSettingsState(
      settings: settings,
      slotLimit: baseState.slotLimit,
      effective: baseState.effective,
      laneCeiling: baseState.laneCeiling,
      effectiveReason: baseState.effectiveReason,
      eTag: baseState.eTag,
    ),
    models: ModelsConfig(
      budgets: models.budgets,
      customAgents: models.customAgents,
      providers: models.providers,
      models: const ModelSlots(default_: _groupOllama),
      overrides: models.overrides,
      discovered: {
        'ollama-cloud': const [
          DiscoveredModel(
            id: 'deepseek-v4.1-flash:1214',
            build: '1214',
            thinkingLevels: ['low', 'high'],
          ),
        ],
        'opencode-go': [
          DiscoveredModel(
            id: 'deepseek-v4.1-flash',
            build: moved ? '0105' : '1214',
            thinkingLevels: ['low', 'high'],
          ),
        ],
        'openscale.so': const [
          DiscoveredModel(
            id: 'deepseek/deepseek-v4.1-flash',
            thinkingLevels: ['low', 'high', 'max'],
          ),
        ],
      },
    ),
    defaults: base.defaults,
    unread: base.unread,
  );
}

final _groupChoices = [
  contract.FactoryPoolChoice(
    pool: 'factory',
    tier: 'normal',
    rows: const [
      contract.FactoryPoolChoiceRow(
        model: _groupOllama,
        state: 'open',
        left: .34,
      ),
      contract.FactoryPoolChoiceRow(
        model: _groupOpencode,
        state: 'open',
        left: .92,
        next: true,
      ),
      contract.FactoryPoolChoiceRow(model: _groupOpenscale, state: 'open'),
    ],
  ),
];

Widget _groupOrder({
  StateKind? state,
  bool moved = false,
  bool withGroup = true,
}) => _settings(
  section: 4,
  inferenceTab: 1,
  state: state,
  routing: _groupRouting(moved: moved, withGroup: withGroup),
  choices: _groupChoices,
);

Widget _groupSheet({
  StateKind? state,
  bool matches = false,
  bool loading = false,
  bool failed = false,
}) {
  final routing = _groupRouting();
  final order = orderFixture(routing: routing);
  final page = _groupOrder(state: state);
  if (state != null) return page;
  final group = matches || loading || failed
      ? contract.FactoryModelGroup(
          name: 'DeepSeek V4.1 Flash',
          models: const [contract.FactoryGroupModel(model: _groupOllama)],
        )
      : null;
  return Opened(
    open: (context) {
      unawaited(
        showModelGroupSheet(
          context,
          order: order,
          group: group,
          lookup: loading
              ? (_) => Completer<contract.ModelMatches>().future
              : failed
              ? (_) => Future<contract.ModelMatches>.error(
                  Exception('The bridge could not be reached'),
                )
              : matches
              ? (_) async => const contract.ModelMatches(
                  model: _groupOllama,
                  matches: [
                    contract.ModelMatch(
                      model: _groupOpencode,
                      name: 'DeepSeek V4.1 Flash',
                      build: '1214',
                      match: 'build',
                    ),
                    contract.ModelMatch(model: _groupOpenscale, match: 'name'),
                  ],
                )
              : null,
        ),
      );
      return true;
    },
    child: page,
  );
}

Widget _defaultSheet({StateKind? state, OrderSide side = OrderSide.builds}) {
  final order = orderFixture(routing: _groupRouting(), side: side);
  final page = _groupOrder(state: state);
  if (state != null) return page;
  return Opened(
    open: (context) {
      unawaited(
        showDefaultRoleSheet(
          context,
          order: order,
          side: side,
          reach: side == OrderSide.builds
              ? (working: 3, waiting: 8, own: 2)
              : null,
        ),
      );
      return true;
    },
    child: page,
  );
}

Widget _tierSheet({StateKind? state}) {
  final order = orderFixture(routing: _groupRouting());
  final inference = inferenceFixture(shellNow, choices: _groupChoices);
  final page = _groupOrder(state: state);
  if (state != null) return page;
  return Opened(
    open: (context) {
      unawaited(
        showOrderTierSheet(
          context,
          order: order,
          model: inference,
          tier: 'high',
        ),
      );
      return true;
    },
    child: page,
  );
}

/// The inference routing with decision models discovered, and optionally one
/// already chosen with a fallback.
InferenceRouting _quickRouting({
  required bool chosen,
  required bool withModels,
}) {
  final base = inferenceRouting();
  final baseState = base.settings!;
  final settings = contract.FactoryHostSettings.fromJson({
    ...inferenceSettings.toJson(),
    if (chosen)
      'quickDecisions': {
        'model': 'ollama-cloud/clef-2:35b-a3b',
        'fallback': 'opencode-go/jev-1.14',
      },
  });
  final models = base.models!;
  return InferenceRouting(
    settings: contract.FactoryHostSettingsState(
      settings: settings,
      slotLimit: baseState.slotLimit,
      effective: baseState.effective,
      laneCeiling: baseState.laneCeiling,
      effectiveReason: baseState.effectiveReason,
      eTag: baseState.eTag,
    ),
    models: ModelsConfig(
      budgets: models.budgets,
      customAgents: models.customAgents,
      providers: models.providers,
      models: models.models,
      overrides: models.overrides,
      discovered: withModels
          ? const {
              'ollama-cloud': [
                DiscoveredModel(id: 'clef-2:35b-a3b'),
                DiscoveredModel(id: 'deepseek-v4.1-flash'),
              ],
              'opencode-go': [DiscoveredModel(id: 'jev-1.14')],
            }
          : const {},
    ),
    defaults: base.defaults,
  );
}

/// The inference settings with the local model taken out of the reviewer pool,
/// as a host with no model on this machine to review with has it.
contract.FactoryHostSettings _reviewsSettings() {
  final json = inferenceSettings.toJson();
  final pools = [
    for (final pool in json['providerPools'] as List)
      if ((pool as Map)['name'] == 'reviews')
        {
          ...Map<String, dynamic>.from(pool),
          'routes': [
            for (final route in pool['routes'] as List)
              if ((route as Map)['model'] != 'local/qwen3-coder') route,
          ],
        }
      else
        pool,
  ];
  return contract.FactoryHostSettings.fromJson({
    ...json,
    'providerPools': pools,
  });
}

/// The providers the add sheet offers on the builds side, with one of each
/// state the sheet draws: a chosen-able agent, a provider with how full it is,
/// one already in the list, and one that cannot be used now.
List<OrderAddition> _orderAdditions() => [
  OrderAddition(
    id: 'agent:claude',
    name: 'Claude agent',
    fact: '',
    agent: true,
    models: [
      ModelChoice(
        ref: 'agent:claude/haiku',
        provider: 'agent:claude',
        model: 'haiku',
        thinkingLevels: const ['low', 'high'],
      ),
    ],
  ),
  OrderAddition(
    id: 'openscale.so',
    name: 'Openscale',
    fact: '20% of the week used',
    models: [
      ModelChoice(
        ref: 'openscale.so/deepseek-v4.1-flash',
        provider: 'openscale.so',
        model: 'deepseek-v4.1-flash',
        thinkingLevels: const ['high'],
      ),
    ],
  ),
  OrderAddition(
    id: 'ollama-cloud',
    name: 'Ollama Cloud',
    fact: '',
    listed: true,
    models: [
      ModelChoice(
        ref: 'ollama-cloud/deepseek-v4.1-flash',
        provider: 'ollama-cloud',
        model: 'deepseek-v4.1-flash',
      ),
    ],
  ),
  const OrderAddition(
    id: 'local',
    name: 'This machine',
    fact: '',
    models: [],
    problem: 'Its model is not running',
  ),
];

/// Each priority's order in words, as the item's pool states it (picture 6).
String _priorityWords(FactoryPriority tier) => switch (tier) {
  FactoryPriority.urgent => '',
  FactoryPriority.high => 'Claude agent, then Ollama Cloud, then Openscale',
  FactoryPriority.normal => 'Openscale, then Ollama Cloud',
  FactoryPriority.low => 'On this machine, then Openscale, then Ollama Cloud',
};

/// The item's priority menu opened from its priority button (picture 6).
Widget _priorityMenu({StateKind? state}) => Opened(
  open: (context) => pressButton(context, 'Urgent'),
  child: _workItemScreen(state: state, orderOf: _priorityWords, onOrder: () {}),
);

/// The add sheet opened over the Order tab, for High on the builds side. Only
/// the ready page has an Add button, so the other states show the page alone.
Widget _addSheet({StateKind? state, bool chosen = false}) {
  final page = _settings(section: 4, inferenceTab: 1, state: state);
  if (state != null) return page;
  if (chosen) return _addSheetChosen(page);
  return Opened(
    open: (context) {
      unawaited(
        showOrderSheet(
          context,
          list: 'High',
          side: OrderSide.builds,
          additions: _orderAdditions(),
        ),
      );
      return true;
    },
    child: page,
  );
}

/// The add sheet after a provider is chosen (picture 3): the provider row is
/// selected, and the model, effort and note rows show under it. The sheet is
/// drawn above the page, so the row is pressed from the root, once its frame
/// has drawn it; a press that finds nothing is retried.
Widget _addSheetChosen(Widget page) {
  var opened = false;
  return Opened(
    open: (context) {
      if (!opened) {
        opened = true;
        unawaited(
          showOrderSheet(
            context,
            list: 'High',
            side: OrderSide.builds,
            additions: _orderAdditions(),
          ),
        );
        return false;
      }
      return pressRowWhere((text) => text == 'Claude agent');
    },
    child: page,
  );
}

/// The inference settings with Claude's haiku added to the factory pool, at
/// low effort, on a metered budget of its own.
contract.FactoryHostSettings _agentSettings() {
  final json = inferenceSettings.toJson();
  final pools = [
    for (final pool in json['providerPools'] as List)
      if ((pool as Map)['name'] == 'factory')
        {
          ...Map<String, dynamic>.from(pool),
          'routes': [
            ...pool['routes'] as List,
            {'model': 'agent:claude/haiku', 'thinking': 'low'},
          ],
        }
      else
        pool,
  ];
  return contract.FactoryHostSettings.fromJson({
    ...json,
    'providerPools': pools,
    'providerBudgets': {
      ...Map<String, dynamic>.from(json['providerBudgets'] as Map),
      'agent:claude': {'turns': 2, 'kind': 'metered'},
    },
  });
}

/// Inference › Order with a provider kept to one person.
Widget _peopleOrder({StateKind? state}) => _settings(
  section: 4,
  inferenceTab: 1,
  state: state,
  routing: inferenceRouting(
    settings: contract.FactoryHostSettings.fromJson({
      ...inferenceSettings.toJson(),
      'providerBudgets': {
        for (final MapEntry(:key, :value)
            in inferenceSettings.providerBudgets!.entries)
          key: {
            ...value.toJson(),
            if (key == 'openscale.so') 'people': ['sam@example.com'],
          },
      },
    }),
  ),
);

/// A working thread on Sam's account, which only Sam sends messages on.
Widget _limitedThread({StateKind? state}) {
  final view = ThreadViewState();
  final composer = ComposerModel.fixture(
    view: view,
    running: true,
    limitedTo: 'Sam',
  );
  return _threadScreen(
    state: state,
    view: view,
    composer: ThreadComposer(model: composer, view: view),
  );
}

/// A new agent with *Who runs it* open.
Widget _whoRunsIt({StateKind? state}) => Opened(
  open: (context) => pressMenu(context, 'Who runs it'),
  child: ProjectComposer(
    model: accountWorkModel(),
    project: '/home/u/marshal',
    host: 'local',
    now: shellNow,
    state: state,
    drafts: const [],
    initialOptionsOpen: true,
  ),
);

/// Project settings with *Work on Claude uses*, its menu open.
Widget _workAccount({StateKind? state}) => Opened(
  open: (context) => pressMenu(context, 'Work on Claude uses'),
  child: ProjectPage(
    model: _projectModel(agents: accountAgents()),
    backlog: _backlogModel(),
    access: MarshalAccessModel.fixture(),
    items: const [],
    agents: const [],
    initialTab: 3,
    state: state,
  ),
);

/// One project's page state as the enforcement tests pump it: settings with an
/// inherited factory role, a health report, one plan run and a discovery report
/// the person can ask for.
ProjectModel _projectModel({Map<String, contract.ExternalAgent>? agents}) =>
    ProjectModel(
      root: '/home/u/alpha',
      name: 'alpha',
      now: () => shellNow,
      read: () async => ProjectSettingsVersion(
        settings: contract.ProjectSettings.fromJson({
          'routing': {'profile': 'balanced'},
          'mode': 'act',
          'auto': true,
          'shipTarget': 'merge',
          'intake': {
            'repoId': 'repo-1',
            'labels': ['studio'],
          },
          'factoryDefaults': {
            'targetBranch': 'main',
            'maxRounds': 3,
            'ciPollSeconds': 30,
            'ciWaitSeconds': 900,
            'reviewerInstructions': 'Look for missing tests.',
          },
          'automations': {
            'reviewBot': {
              'enabled': true,
              'repoId': 'repo-1',
              'skipDrafts': false,
              'autoPost': false,
            },
            'ciFixer': {
              'enabled': false,
              'repoId': 'repo-1',
              'branches': ['main'],
              'push': false,
            },
          },
        }),
        etag: 'v1',
      ),
      write: (next, etag) async =>
          ProjectSettingsVersion(settings: next, etag: 'v2'),
      readAgents: agents == null
          ? null
          : () async => contract.ExternalAgents(
              agents: agents,
              detected: const [],
              projects: const [],
              keyStore: 'keychain',
              allowed: true,
            ),
      readHealth: () async => contract.ProjectHealth.fromJson({
        'gateRunnable': 'yes',
        'mirrorFresh': [
          {
            'repoId': 'repo-1',
            'present': true,
            'ageSeconds': 480,
            'head': 'abc1234',
          },
        ],
        'orphanWorktrees': <Object?>[],
        'trust': 'trusted',
        'workspaceResolves': {
          'ref': 'repo:alpha',
          'resolves': true,
          'built': true,
        },
        'verify': {'build': 'go build ./...', 'test': 'go test ./...'},
      }),
      readRuns: () async => [
        contract.RunListEntry.fromJson({
          'agentId': 'a-run',
          'name': 'Plan run',
          'project': '/home/u/alpha',
          'run': {
            'active': true,
            'planName': 'F6 plan 2',
            'branch': 'sdd/run-1',
            'totalTasks': 3,
            'doneTasks': 1,
            'fixRound': 0,
            'maxFixRounds': 3,
            'tokensUsed': 0,
            'tokensMax': 200000,
            'finished': false,
            'succeeded': false,
            'tasks': <Object?>[],
          },
          'at': 1763352000000,
        }),
      ],
      discover: (repoID) async => contract.DiscoveryReport.fromJson({
        'repoId': repoID,
        'forge': 'github',
        'status': 'ok',
        'branch': 'main',
        'revision': 'abc1234f',
        'capabilities': [
          {
            'key': 'forge_metadata',
            'state': 'supported',
            'detail': 'The forge answered',
          },
        ],
        'facts': [
          {
            'origin': 'detected',
            'section': 'checkout_instructions',
            'kind': 'file',
            'value': 'present',
            'source': 'checkout:AGENTS.md',
          },
        ],
        'recommended': <Object?>[],
        'gaps': <Object?>[],
      }),
    );

/// The bridge's answer for the fixture's backlog, as JSON: two entries the
/// person and a client added, one started, one finished, and one the bridge
/// filed from a review finding — with mixed priorities, so one row shows each
/// tier and a normal row stays silent.
const _backlogEntries =
    '{"entries":['
    '{"id":"entry-1","projectRoot":"/home/u/alpha","title":"Tidy the docs",'
    '"notes":"The readme first.","tags":["docs"],"rank":"a0","state":"open",'
    '"priority":"high",'
    '"source":{"kind":"person"},"version":1,'
    '"createdAt":"2026-11-16T04:00:00Z","updatedAt":"2026-11-16T04:00:00Z"},'
    '{"id":"entry-2","projectRoot":"/home/u/alpha","title":"Add a lint rule",'
    '"tags":["ci"],"rank":"a1","state":"open","priority":"low",'
    '"source":{"kind":"client","clientId":"Claude Code"},"version":1,'
    '"createdAt":"2026-11-16T05:00:00Z","updatedAt":"2026-11-16T05:00:00Z"},'
    '{"id":"entry-3","projectRoot":"/home/u/alpha",'
    '"title":"Drop the old panel","rank":"a2","state":"started",'
    '"priority":"urgent",'
    '"source":{"kind":"person"},"started":{"draftId":"draft-1"},"version":2,'
    '"createdAt":"2026-11-15T04:00:00Z","updatedAt":"2026-11-16T04:00:00Z"},'
    '{"id":"entry-4","projectRoot":"/home/u/alpha","title":"Ship the intake",'
    '"rank":"a3","state":"done","source":{"kind":"person"},"version":3,'
    '"createdAt":"2026-11-14T04:00:00Z","updatedAt":"2026-11-16T04:00:00Z"},'
    '{"id":"entry-5","projectRoot":"/home/u/alpha","title":"Name it plainly",'
    '"notes":"call it done\\n\\n- Where: internal/x.go:42\\n- Severity: nit\\n'
    '- Item: Draft the intake (item-1)\\n- Round: 1, head head-1",'
    '"tags":["review","nit"],"rank":"a4","state":"open","priority":"urgent",'
    '"links":[{"kind":"finding","ref":"item-1/1/0","title":"Name it plainly"},'
    '{"kind":"item","ref":"item-1","title":"Draft the intake"}],'
    '"source":{"kind":"factory"},"version":1,'
    '"createdAt":"2026-11-16T06:00:00Z","updatedAt":"2026-11-16T06:00:00Z"}'
    ']}';

/// A transport that answers the backlog route and nothing else: the fixture's
/// list is the bridge's, so the tab draws the rows it would in the app.
class _BacklogTransport implements Transport {
  @override
  Future<Response> send(Request request) async => const Response(
    status: 200,
    headers: {'content-type': 'application/json'},
    body: _backlogEntries,
  );

  @override
  Stream<String> lines(Request request) =>
      throw StateError('the backlog opens no stream');
}

/// A project's backlog, as the project page lists it.
BacklogModel _backlogModel() => BacklogModel(
  BridgeClient(_BacklogTransport()),
  projectRoot: '/home/u/alpha',
  now: () => shellNow,
);

/// The picture review sheet opened over a page, with a state message behind
/// it for the §7 states the registry requires.
Widget _pictureReviewSheet({
  bool opened = true,
  String? error,
  StateKind? state,
  Map<String, Object?>? pictureReview,
  bool quickModel = true,
}) {
  final review =
      pictureReview ??
      (opened
          ? {
              'enabled': true,
              'projectUrl': 'https://app.argos-ci.com/team/site',
              'tokenRef': 'vault:argos/app-2e-argos-2d-ci-2e-com/team/site',
              'model': 'ollama-cloud/glm-5.4',
            }
          : null);
  final model = ProjectModel(
    root: '/home/u/alpha',
    name: 'alpha',
    now: () => shellNow,
    read: () async => ProjectSettingsVersion(
      settings: contract.ProjectSettings.fromJson({
        'routing': {'profile': 'balanced'},
        'mode': 'act',
        'intake': {'repoId': 'repo-1'},
        'factoryDefaults': {'targetBranch': 'main', 'maxRounds': 3},
        'pictureReview': ?review,
      }),
      etag: 'v1',
    ),
    write: (next, etag) async =>
        ProjectSettingsVersion(settings: next, etag: 'v2'),
    readModels: () async => const [
      ModelChoice(
        ref: 'ollama-cloud/glm-5.4',
        provider: 'ollama-cloud',
        model: 'glm-5.4',
      ),
    ],
    readQuickDecisions: () async => quickModel ? 'ollama-cloud/clef:27b' : null,
  );
  return _PictureReviewSheetOpener(model: model, error: error, state: state);
}

class _PictureReviewSheetOpener extends StatefulWidget {
  const _PictureReviewSheetOpener({
    required this.model,
    this.error,
    this.state,
  });

  final ProjectModel model;
  final String? error;
  final StateKind? state;

  @override
  State<_PictureReviewSheetOpener> createState() =>
      _PictureReviewSheetOpenerState();
}

class _PictureReviewSheetOpenerState extends State<_PictureReviewSheetOpener> {
  bool _opened = false;

  @override
  void initState() {
    super.initState();
    unawaited(_open());
  }

  Future<void> _open() async {
    await widget.model.load();
    if (!mounted) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || _opened) return;
      _opened = true;
      unawaited(
        showPictureReviewSheet(
          context,
          widget.model,
          initialError: widget.error,
        ),
      );
    });
    WidgetsBinding.instance.scheduleFrame();
  }

  @override
  void dispose() {
    widget.model.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final state = widget.state;
    if (state == null) return const SizedBox.expand();
    final message = switch (state) {
      StateKind.loading => const StateMessage.loading(lines: 3),
      StateKind.empty => StateMessage.empty(message: 'Nothing yet.'),
      StateKind.error => StateMessage.error(
        message: 'Could not read.',
        retry: StateAction('Try again', onTap: () {}),
      ),
      StateKind.unauthorized => const StateMessage.unauthorized(),
      StateKind.unavailable => StateMessage.unavailable(host: 'local'),
      StateKind.stale => StateMessage.stale(age: '0m'),
      StateKind.planned => StateMessage.planned(name: 'x', note: 'y'),
    };
    return Center(child: message);
  }
}

/// The project's page, or one of its §7 states, on one tab.
Widget _projectScreen({
  int tab = 0,
  StateKind? state,
  MarshalAccessModel? access,
  bool removed = false,
}) => ProjectPage(
  model: _projectModel(),
  backlog: _backlogModel(),
  access: access ?? MarshalAccessModel.fixture(),
  removeProjectFor: () => RemoveProjectModel.fixture(),
  onRemoved: (_) {},
  onOpenWork: () {},
  removed: removed,
  items: [
    for (final item in [
      factoryItem(id: 'item-1', title: 'Draft the intake', state: 'queued'),
      factoryItem(
        id: 'item-2',
        title: 'Reliable session recovery',
        state: 'implementing',
      ),
      factoryItem(
        id: 'item-3',
        title: 'Review the inspector',
        state: 'reviewing',
      ),
      factoryItem(id: 'item-4', title: 'Ready to land', state: 'ready'),
    ])
      wmodel.WorkItemView.of('local', item),
  ],
  agents: [
    model.threadFor(
      'local',
      agent(
        id: 'a-1',
        name: 'Recovery',
        project: '/home/u/alpha',
        status: contract.AgentState.agentRunning,
        activity: 'Reading internal/acp',
      ),
    ),
  ],
  sessions: [
    model.threadOfSession(
      'local',
      '/home/u/alpha',
      contract.SessionRow(
        sessionID: 'sess_1',
        title: 'Fix the login bug',
        updatedAt: shellNow
            .subtract(const Duration(minutes: 12))
            .millisecondsSinceEpoch,
        messageCount: 18,
        open: true,
        viewers: 0,
        busy: false,
      ),
    ),
    model.threadOfSession(
      'local',
      '/home/u/alpha',
      contract.SessionRow(
        sessionID: 'sess_2',
        title: 'Tidy the parser',
        updatedAt: shellNow
            .subtract(const Duration(days: 2))
            .millisecondsSinceEpoch,
        open: false,
        viewers: 0,
        busy: false,
      ),
    ),
  ],
  state: state,
  now: shellNow,
  initialTab: tab,
);

FloorModel _floorModel({
  List<contract.WorkerSubagent>? subagents,
  bool waiting = false,
  List<HealthRow> health = const [],
  List<contract.FactoryQueueNext>? queueNext,
  int? queueFree,
  bool paused = false,
  String pausedBy = '',
  String pausedReason = '',
  Map<(String, String), String> pausedItems = const {},
}) {
  final planItem = factoryItem(
    id: 'wo-15',
    title: 'Prioritize intake queue labels',
    state: 'queued',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
  );
  final multiPrItem = factoryItem(
    id: 'wo-12',
    title: 'Factory floor DAG & conduits',
    state: 'implementing',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    workers: [
      factoryWorker(
        agentId: 'ag-impl-1',
        sessionId: 'sess-impl-1',
        role: 'implementer',
        spawnEffectId: 'effect-1',
      ),
    ],
    rounds: [
      factoryRound(
        number: 1,
        ci: factoryCI(checks: [factoryCheck(name: 'flutter_test')]),
      ),
    ],
    prs: [
      contract.FactoryPR.fromJson({
        'number': 101,
        'url': 'https://forge.test/acme/marshal/pull/101',
        'nodeId': 'node-101',
        'headRef': 'factory/wo-12-tokens',
        'baseRef': 'main',
        'headSha': 'sha101a',
        'baseSha': 'base-1',
        'state': 'merged',
        'draft': false,
      }),
      contract.FactoryPR.fromJson({
        'number': 102,
        'url': 'https://forge.test/acme/marshal/pull/102',
        'nodeId': 'node-102',
        'headRef': 'factory/wo-12-kit',
        'baseRef': 'factory/wo-12-tokens',
        'headSha': 'head-1',
        'baseSha': 'sha101a',
        'state': 'open',
        'draft': false,
      }),
      contract.FactoryPR.fromJson({
        'number': 103,
        'url': 'https://forge.test/acme/marshal/pull/103',
        'nodeId': 'node-103',
        'headRef': 'factory/wo-12-screen',
        'baseRef': 'factory/wo-12-kit',
        'headSha': 'sha103c',
        'baseSha': 'head-1',
        'state': 'open',
        'draft': true,
      }),
    ],
    // A delegated turn the bridge has launched and not proven settled: the
    // card's line says why its report is held back.
    effects: waiting
        ? [
            contract.FactoryEffect.fromJson({
              'id': 'effect-1',
              'kind': 'implement',
              'status': 'dispatched',
              'workerRole': 'implementer',
              'round': 1,
              'approvalRevision': 1,
              'worker': null,
              'expectedHead': 'head-1',
              'expectedBase': 'base-1',
              'createdAt': '2026-11-17T09:10:00Z',
              'outcome': null,
              'delegated': {
                'effectId': 'effect-1',
                'workerId': 'ag-impl-1',
                'sessionId': 'sess-impl-1',
                'parentTurnId': 'turn-1',
                'childIds': [3, 4],
                'state': 'waiting',
              },
            }),
          ]
        : const [],
    decision: contract.FactoryDecision.fromJson({
      'id': 'dec-1',
      'kind': 'question',
      'question': 'Keep the inspector docked at 1080px?',
      'reason': 'Medium breakpoint opens the inspector inside a sheet.',
      'effectId': 'effect-1',
      'createdAt': '2026-11-17T04:02:00Z',
    }),
  );
  final reviewItem = factoryItem(
    id: 'wo-13',
    title: 'Telemetry host reachability chips',
    state: 'reviewing',
    project: '/home/u/widgets',
    repo: 'acme/widgets',
    // The queue's need edge (queue spec §4): this order waits for wo-12, so the
    // Floor's canvas draws the conduit and the queue row says why it waits.
    needs: const ['wo-12'],
    workers: [
      factoryWorker(
        agentId: 'ag-rev-1',
        sessionId: 'sess-rev-1',
        role: 'reviewer',
      ),
    ],
  );
  // Waiting on CI: two of three checks passed, one still running.
  final checkingItem = factoryItem(
    id: 'wo-16',
    title: 'Checks station on the assembly line',
    state: 'checking',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    rounds: [
      factoryRound(
        number: 1,
        ci: factoryCI(
          checks: [
            factoryCheck(name: 'flutter_test'),
            factoryCheck(name: 'flutter_analyze'),
            factoryCheck(
              name: 'go_test',
              status: 'in_progress',
              conclusion: '',
            ),
          ],
        ),
      ),
    ],
  );
  final readyItem = factoryItem(
    id: 'wo-14',
    title: 'Worker rack TUI attach handoff',
    state: 'ready',
    project: '/home/u/widgets',
    repo: 'acme/widgets',
    // The queue's not-alongside edge (queue spec §3.4): the canvas draws it too,
    // and the row says it in words.
    notAlongside: const ['wo-12'],
    workers: [
      factoryWorker(
        agentId: 'ag-impl-2',
        sessionId: 'sess-impl-2',
        role: 'implementer',
      ),
    ],
    prs: [
      contract.FactoryPR.fromJson({
        'number': 104,
        'url': 'https://forge.test/acme/widgets/pull/104',
        'nodeId': 'node-104',
        'headRef': 'factory/wo-14-rack',
        'baseRef': 'main',
        'headSha': 'sha104d',
        'baseSha': 'base-1',
        'state': 'open',
        'draft': false,
      }),
    ],
  );

  // One submission's drafts, as the bridge reports a call that carried a
  // feature's plans (queue spec §5.4): the Floor asks for them together.
  final submittedFirst = _submittedDraft(
    id: 'wo-20',
    title: 'Reliable capture: the stream',
    submission: const {
      'id': 'sub-9',
      'title': 'Reliable capture',
      'position': 1,
      'size': 3,
    },
  );
  final submittedSecond = _submittedDraft(
    id: 'wo-21',
    title: 'Reliable capture: the recorder',
    submission: const {
      'id': 'sub-9',
      'title': 'Reliable capture',
      'position': 2,
      'size': 3,
    },
    needs: const ['wo-20'],
  );

  final floor = buildFloorModel(
    items: [
      (host: 'studio-box', item: planItem),
      (host: 'studio-box', item: multiPrItem),
      (host: 'studio-box', item: checkingItem),
      (host: 'mac-mini', item: reviewItem),
      (host: 'studio-box', item: readyItem),
      (host: 'studio-box', item: submittedFirst),
      (host: 'studio-box', item: submittedSecond),
    ],
    queueRows: [
      QueueRow(
        entry: contract.FactoryQueueEntry.fromJson({
          'itemId': multiPrItem.id,
          'rank': 'a0',
          'lane': true,
          'priority': 'urgent',
          'effectivePriority': 'urgent',
        }),
        item: multiPrItem,
        on: const [],
      ),
      QueueRow(
        entry: contract.FactoryQueueEntry.fromJson({
          'itemId': planItem.id,
          'rank': 'a1',
          'lane': false,
          'waiting': 'lane',
          'priority': 'urgent',
          'effectivePriority': 'urgent',
        }),
        item: planItem,
        on: const [],
      ),
      QueueRow(
        entry: contract.FactoryQueueEntry.fromJson({
          'itemId': reviewItem.id,
          'rank': 'a2',
          'lane': false,
          'waiting': 'need',
          'on': [multiPrItem.id],
        }),
        item: reviewItem,
        on: [multiPrItem.id],
      ),
      QueueRow(
        entry: contract.FactoryQueueEntry.fromJson({
          'itemId': readyItem.id,
          'rank': 'a3',
          'lane': false,
          'waiting': 'not_alongside',
          'on': [multiPrItem.id],
          'priority': 'low',
          'effectivePriority': 'low',
        }),
        item: readyItem,
        on: [multiPrItem.id],
      ),
    ],
    lanes: 2,
    held: 1,
    queueHost: 'studio-box',
    queueNext: queueNext,
    queueFree: queueFree,
    statuses: {
      ('studio-box', multiPrItem.id): factoryStatusOf(
        multiPrItem.id,
        waitingOn: 'worker',
        since: shellNow.subtract(const Duration(minutes: 12)),
        priority: 'urgent',
        effectivePriority: 'urgent',
      ),
    },
    now: shellNow,
    // The implementers report what they are doing, their todos and their
    // route; wo-12's plan has five tasks of which two are committed, and
    // wo-14's commits could not be read.
    workerAgents: [
      model.threadFor(
        'studio-box',
        agent(
          id: 'ag-impl-1',
          project: '/home/u/marshal',
          status: contract.AgentState.agentRunning,
          activity: 'file.edit app/lib/src/ui/kit/worker_rack.dart',
          lastActive: shellNow.subtract(const Duration(minutes: 2)),
          todosDone: 3,
          todosTotal: 7,
          todoCurrent: 'Draw the progress bar',
          model: 'deepseek-v4.1-flash:1017',
          provider: 'ollama-cloud',
          preset: 'ollama-cloud/deepseek-v4.1-flash:1017',
          subagents: subagents,
        ),
      ),
      model.threadFor(
        'mac-mini',
        agent(
          id: 'ag-rev-1',
          project: '/home/u/widgets',
          status: contract.AgentState.agentRunning,
          activity: 'shell.run go test ./...',
          lastActive: shellNow.subtract(const Duration(seconds: 40)),
          model: 'gpt-x',
          provider: 'openai',
        ),
      ),
    ],
    planProgress: const {
      ('studio-box', 'wo-12'): PlanTaskProgress(total: 5, done: 2),
      ('studio-box', 'wo-14'): PlanTaskProgress(total: 4),
    },
    independentAgents: [
      model.threadFor(
        'mac-mini',
        agent(
          id: 'ag-coord-1',
          name: 'Floor coordinator',
          project: '/home/u/marshal',
          status: contract.AgentState.agentRunning,
          activity: 'Balancing host queues',
        ),
      ),
    ],
    hosts: [
      HostCapacity(
        host: 'studio-box',
        reach: HostReach.live,
        lastContact: shellNow,
        threads: 3,
        needsYou: 1,
      ),
      HostCapacity(
        host: 'mac-mini',
        reach: HostReach.live,
        lastContact: shellNow,
        threads: 2,
        needsYou: 0,
      ),
      HostCapacity(
        host: 'build-arm',
        reach: HostReach.unreachable,
        lastContact: shellNow.subtract(const Duration(minutes: 6)),
        threads: 0,
        needsYou: 0,
      ),
    ],
    needsYouCount: 1,
    readyPullCount: 1,
    spend: const SpendSummary(
      day: '2026-11-17',
      spentUSD: 4.2,
      capUSD: 10,
      blocked: false,
    ),
    selectedItemId: multiPrItem.id,
    health: health,
    paused: paused,
    pausedBy: pausedBy,
    pausedReason: pausedReason,
    pausedItems: pausedItems,
  );
  assert(floor.rack.length == 4);
  return floor;
}

/// One draft of a submission, as the bridge reports it: the submission's id,
/// title and the draft's place in it, and the edges it was submitted with.
FactoryItem _submittedDraft({
  required String id,
  required String title,
  required Map<String, Object?> submission,
  List<String> needs = const [],
}) {
  final json = factoryItem(
    id: id,
    title: title,
    state: 'draft',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
  ).toJson();
  json['submission'] = submission;
  if (needs.isNotEmpty) json['needs'] = needs;
  return FactoryItem.fromJson(json);
}

/// The attention list of the morning of 12 December (floor-attention D3): a
/// question a person must answer, a restack the factory could not read, the
/// plan queued behind the question and today's two merges — grouped by who has
/// the next move, with one health line.
///
/// The folded groups are the width's own defaults, resolved by the screen: the
/// narrow registration is drawn narrower, so it opens what a phone opens.
/// [state] draws the §7 data state around the list.
///
/// [withReady] adds two ready items, one stacked on the other, which make the
/// *Ready to merge* group: the stacked one has waited longest and sorts after
/// the base it stands on.
Widget _floorAttention({StateKind? state, bool withReady = false}) {
  FactoryItem decided(
    String id,
    String title,
    contract.FactoryDecision decision,
  ) => factoryItem(
    id: id,
    title: title,
    state: 'needs_input',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    decision: decision,
  );

  /// An item today merged: its pull request is merged, and it last changed an
  /// hour before the pinned clock, so it belongs in *Merged today* and nowhere
  /// else.
  FactoryItem mergedToday(String id, String title, int number) => factoryItem(
    id: id,
    title: title,
    state: 'closed',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    updatedAt: shellNow.subtract(const Duration(hours: 1)),
    prs: [
      contract.FactoryPR.fromJson({
        'number': number,
        'url': 'https://forge.test/acme/marshal/pull/$number',
        'nodeId': 'node-$number',
        'headRef': 'factory/$id',
        'baseRef': 'main',
        'headSha': 'sha$number',
        'baseSha': 'sha${number - 1}',
        'state': 'merged',
        'draft': false,
      }),
    ],
  );

  // The bridge's derived statuses, including the priority fields (factory
  // queue priority D2): wo-chain is urgent, wo-answer inherits it, and wo-lost
  // is low.
  final statuses = {
    ('strix', 'wo-answer'): factoryStatusOf(
      'wo-answer',
      waitingOn: 'person',
      since: shellNow.subtract(const Duration(hours: 6)),
      priority: 'normal',
      effectivePriority: 'urgent',
      inheritedFrom: 'wo-chain',
    ),
    ('strix', 'wo-lost'): factoryStatusOf(
      'wo-lost',
      waitingOn: 'person',
      since: shellNow.subtract(const Duration(hours: 5)),
      priority: 'low',
      effectivePriority: 'low',
    ),
    ('strix', 'wo-chain'): factoryStatusOf(
      'wo-chain',
      waitingOn: 'need',
      since: shellNow.subtract(const Duration(hours: 4)),
      priority: 'urgent',
      effectivePriority: 'urgent',
    ),
    if (withReady) ...{
      ('strix', 'wo-top'): factoryStatusOf(
        'wo-top',
        waitingOn: 'person',
        since: shellNow.subtract(const Duration(hours: 3)),
        priority: 'high',
        effectivePriority: 'high',
      ),
      ('strix', 'wo-base'): factoryStatusOf(
        'wo-base',
        waitingOn: 'person',
        since: shellNow.subtract(const Duration(hours: 1)),
      ),
    },
    ('strix', 'wo-merged-1'): factoryStatusOf('wo-merged-1', waitingOn: 'none'),
    ('strix', 'wo-merged-2'): factoryStatusOf('wo-merged-2', waitingOn: 'none'),
  };

  final model = buildFloorModel(
    items: [
      (
        host: 'strix',
        item: decided(
          'wo-answer',
          'Restack the capture branch',
          contract.FactoryDecision.fromJson({
            'id': 'dec-answer',
            'kind': 'question',
            'question': 'Should the capture branch keep the old shim?',
            'reason': '',
            'effectId': '',
            'createdAt': shellNow
                .subtract(const Duration(hours: 6))
                .toIso8601String(),
          }),
        ),
      ),
      (
        host: 'strix',
        item: decided(
          'wo-lost',
          'Restack after the rebase',
          contract.FactoryDecision.fromJson({
            'id': 'dec-lost',
            'kind': 'recovery',
            'question': '',
            'reason': 'factory effect outcome uncertain: restack',
            'effectId': 'restack-2',
            'createdAt': shellNow
                .subtract(const Duration(hours: 5))
                .toIso8601String(),
          }),
        ),
      ),
      (
        host: 'strix',
        item: factoryItem(
          id: 'wo-chain',
          title: 'Chain the capture plans',
          state: 'queued',
          project: '/home/u/marshal',
          repo: 'acme/marshal',
          needs: const ['wo-answer'],
        ),
      ),
      if (withReady) ...[
        (
          host: 'strix',
          item: factoryItem(
            id: 'wo-top',
            title: 'Show the capture mode',
            state: 'ready',
            project: '/home/u/marshal',
            repo: 'acme/marshal',
            stack: contract.FactoryStack.fromJson({
              'baseBranch': 'factory/wo-base',
              'kind': 'need',
              'state': 'stacked',
              'needs': [
                {'itemId': 'wo-base', 'headSha': 'sha-base', 'merged': false},
              ],
            }),
          ),
        ),
        (
          host: 'strix',
          item: factoryItem(
            id: 'wo-base',
            title: 'Add the capture mode',
            state: 'ready',
            project: '/home/u/marshal',
            repo: 'acme/marshal',
          ),
        ),
      ],
      (
        host: 'strix',
        item: mergedToday('wo-merged-1', 'Capture the shim', 288),
      ),
      (
        host: 'strix',
        item: mergedToday('wo-merged-2', 'Retire the old capture path', 289),
      ),
    ],
    independentAgents: const [],
    hosts: const <HostCapacity>[],
    needsYouCount: 0,
    readyPullCount: 0,
    lanes: 3,
    held: 1,
    queueHost: 'strix',
    statuses: statuses,
    now: shellNow,
  );

  return FloorScreen(
    model: model,
    now: shellNow,
    state: state,
    staleAge: state == StateKind.stale ? '4m' : null,
    groups: floorListGroups(
      model.allOrders,
      statuses,
      FloorGrouping.waitingOn,
      shellNow,
    ),
    health: const FloorHealthLine(
      scheduler: 'running',
      lostNow: 1,
      lanesBusy: 1,
      lanes: 3,
      lostRecent: Duration.zero,
    ),
    onRetry: () {},
    onNewWorkOrder: () {},
    onSelectOrder: (_, _) {},
    onSelectProject: (_) {},
    onSelectHost: (_) {},
    onAttachTui: (_) {},
    onOpenTranscript: (_, _) {},
  );
}

/// A worker turn that kept running through a restart (fast restart, R2 decision
/// 6): the recovery pass is collecting it, so the bridge's status says the item
/// waits on its worker with a reason, and the row draws that under Running
/// rather than the worker's last activity. The item carries no decision, so it is
/// not counted as needing the person.
Widget _floorCollecting({StateKind? state}) {
  final item = factoryItem(
    id: 'wo-collecting',
    title: 'Collect the live turn',
    state: 'implementing',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    effects: [factoryEffect('implement')],
  );
  final statuses = {
    ('strix', 'wo-collecting'): factoryStatusOf(
      'wo-collecting',
      waitingOn: 'worker',
      waitingReason: 'the turn kept running through a restart; collecting it',
      since: shellNow.subtract(const Duration(minutes: 2)),
    ),
  };
  final model = buildFloorModel(
    items: [(host: 'strix', item: item)],
    independentAgents: const [],
    hosts: const <HostCapacity>[],
    needsYouCount: 0,
    readyPullCount: 0,
    lanes: 3,
    held: 1,
    queueHost: 'strix',
    statuses: statuses,
    now: shellNow,
  );
  return FloorScreen(
    model: model,
    now: shellNow,
    state: state,
    staleAge: state == StateKind.stale ? '4m' : null,
    groups: floorListGroups(
      model.allOrders,
      statuses,
      FloorGrouping.waitingOn,
      shellNow,
    ),
    health: const FloorHealthLine(
      scheduler: 'running',
      lostNow: 0,
      lanesBusy: 1,
      lanes: 3,
      lostRecent: Duration.zero,
    ),
    onRetry: () {},
    onNewWorkOrder: () {},
    onSelectOrder: (_, _) {},
    onSelectProject: (_) {},
    onSelectHost: (_) {},
    onAttachTui: (_) {},
    onOpenTranscript: (_, _) {},
  );
}

/// "Factory reliability 2" (PR #444) with its reviewer parked on a request for
/// the person, as the bridge's queue reports it: the attention list's row says
/// what is asked, and the item's panel draws the request as an ask card with its
/// actions. [question] makes the request a question rather than a tool approval.
///
({FloorModel model, FloorOrderSummary order}) _workerAskFloor({
  required bool question,
}) {
  final item = factoryItem(
    id: 'wo-rel2',
    title: 'Factory reliability 2',
    state: 'reviewing',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    workers: [
      factoryWorker(agentId: 'ag-rev', sessionId: 'sess-rev', role: 'reviewer'),
    ],
    prs: [
      contract.FactoryPR.fromJson({
        'number': 444,
        'url': 'https://forge.test/acme/marshal/pull/444',
        'nodeId': 'node-444',
        'headRef': 'factory/wo-rel2',
        'baseRef': 'main',
        'headSha': 'sha444',
        'baseSha': 'sha443',
        'state': 'open',
        'draft': false,
      }),
    ],
  );
  final model = buildFloorModel(
    items: [(host: 'strix', item: item)],
    independentAgents: const [],
    hosts: const <HostCapacity>[],
    needsYouCount: 1,
    readyPullCount: 0,
    lanes: 3,
    held: 1,
    queueHost: 'strix',
    selectedItemId: item.id,
    now: shellNow,
    queueRows: [
      QueueRow(
        entry: contract.FactoryQueueEntry.fromJson({
          'itemId': item.id,
          'rank': 'a0',
          'lane': true,
          'waiting': 'person',
          'ask': {
            'agentId': 'ag-rev',
            'role': 'reviewer',
            'kind': question ? 'question' : 'approval',
            'requestId': question ? 'q-4' : 'tc-4',
            'text': question
                ? 'Should the capture branch keep the old shim?'
                : 'Subagent will use glm-5.3-flash. Approve?',
            'since': shellNow
                .subtract(const Duration(minutes: 38))
                .toIso8601String(),
          },
        }),
        item: item,
        on: const [],
      ),
    ],
  );
  return (model: model, order: model.allOrders.single);
}

/// The ask the inbox gives that request: the same card, actions and words an
/// agent's own request has there.
model.Ask _workerAskCard(FloorOrderSummary order, {required bool question}) {
  final asked = order.workerAsk!;
  return model.Ask(
    host: order.host,
    id: asked.requestID,
    kind: question ? model.AskKind.question : model.AskKind.approval,
    thread: null,
    title: asked.text ?? '',
    body: '',
    actions: question
        ? const [model.AskAction('Reply', kind: model.AskActionKind.reply)]
        : const [
            model.AskAction('Approve once', primary: true),
            model.AskAction('Deny'),
          ],
    questions: question
        ? [model.AskQuestion(text: asked.text ?? '')]
        : const [],
    since: DateTime.parse(asked.since),
    source: AskSource.fleet,
    scope: AskScope.everyone,
  );
}

FloorItemView _workerAskPanelView(
  FloorOrderSummary order, {
  required bool question,
}) => FloorItemView(
  order: order,
  status: FloorWaitGroup.you,
  now: shellNow,
  pinned: false,
  itemView: wmodel.WorkItemView.of(order.host, order.item),
  workerAsk: _workerAskCard(order, question: question),
  workerAskRole: 'reviewer',
  onAnswerWorkerAsk: (ask, action, {reply, answers}) {},
  onAttachTui: (_) {},
  onOpenTranscript: () {},
  onOpenFullPage: () {},
);

/// One item whose plan change waits for the person: the bridge reports a
/// pending revision for it, and its item view carries the ask the plan change
/// raises (revision visibility D1, D2).
Widget _floorPlanChange({StateKind? state}) {
  final item = factoryItem(
    id: 'wo-plan',
    title: 'Ship the plan change',
    state: 'implementing',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    proposals: [contract.FactoryRevisionProposal.fromJson(_planChangeProposal)],
  );
  final statuses = {('local', item.id): _planChangeStatus(item.id)};
  final model = buildFloorModel(
    items: [(host: 'local', item: item)],
    independentAgents: const [],
    hosts: const <HostCapacity>[],
    needsYouCount: 1,
    readyPullCount: 0,
    now: shellNow,
  );
  return FloorScreen(
    model: model,
    now: shellNow,
    state: state,
    staleAge: state == StateKind.stale ? '4m' : null,
    groups: floorGroupsOf(model, shellNow, statuses: statuses),
    health: const FloorHealthLine(
      scheduler: 'running',
      lostNow: 0,
      lanesBusy: 0,
      lanes: 0,
      lostRecent: Duration.zero,
    ),
    itemBuilder:
        (
          order, {
          required status,
          required pinned,
          required twoColumns,
          required scrollToAsk,
          required showTitle,
          required onOpenItem,
          onTogglePin,
          onClose,
          planChangeThreadTitle,
          onOpenPlanChangeThread,
          insideThreadID,
        }) => floorItemFor(
          order,
          now: shellNow,
          status: statuses[(order.host, order.item.id)],
          twoColumns: twoColumns,
          pinned: pinned,
          onOpenItem: onOpenItem,
        ),
    onRetry: () {},
    onNewWorkOrder: () {},
    onSelectOrder: (_, _) {},
    onSelectProject: (_) {},
    onSelectHost: (_) {},
    onAttachTui: (_) {},
    onOpenTranscript: (_, _) {},
  );
}

Widget _floorWorkerAsk({required bool question, StateKind? state}) {
  final (:model, :order) = _workerAskFloor(question: question);
  final statuses = {
    ('strix', order.item.id): factoryStatusOf(
      order.item.id,
      waitingOn: 'person',
      since: shellNow.subtract(const Duration(minutes: 38)),
    ),
  };
  return FloorScreen(
    model: model,
    now: shellNow,
    state: state,
    staleAge: state == StateKind.stale ? '4m' : null,
    groups: floorListGroups(
      model.allOrders,
      statuses,
      FloorGrouping.waitingOn,
      shellNow,
    ),
    health: const FloorHealthLine(
      scheduler: 'running',
      lostNow: 0,
      lanesBusy: 1,
      lanes: 3,
      lostRecent: Duration.zero,
    ),
    itemBuilder: (
      order, {
      required status,
      required pinned,
      required twoColumns,
      required scrollToAsk,
      required showTitle,
      required onOpenItem,
      onTogglePin,
      onClose,
      planChangeThreadTitle,
      onOpenPlanChangeThread,
      insideThreadID,
    }) => _workerAskPanelView(order, question: question),
    onRetry: () {},
    onNewWorkOrder: () {},
    onSelectOrder: (_, _) {},
    onSelectProject: (_) {},
    onSelectHost: (_) {},
    onAttachTui: (_) {},
    onOpenTranscript: (_, _) {},
  );
}

/// The item's panel on its own, as the sheet and the pinned modal draw it. The
/// panel reads nothing of its own, so its §7 states are the Floor's around it.
Widget _workerAskPanel({required bool question}) {
  final (:model, :order) = _workerAskFloor(question: question);
  return SingleChildScrollView(
    child: _workerAskPanelView(order, question: question),
  );
}

Widget _floorScreen({StateKind? state}) =>
    _floorWith(_floorModel(), state: state);

/// A Work list whose Ready group holds one ready stack, in its box with the
/// one *Merge stack* button (factory-merge-stack M13).
Widget _floorStack({StateKind? state}) {
  final base = factoryItem(
    id: 'wo-base',
    title: 'Search remembers its filters',
    state: 'ready',
    project: '/home/u/marshal',
    prs: [factoryPR(number: 16, headSHA: 'head-a')],
    updatedAt: shellNow.subtract(const Duration(hours: 2)),
  );
  final top = factoryItem(
    id: 'wo-top',
    title: 'Filters can be shared',
    state: 'ready',
    project: '/home/u/marshal',
    needs: const ['wo-base'],
    stack: _stackOf(['wo-base']),
    prs: [
      factoryPR(
        number: 17,
        headSHA: 'head-b',
        baseRef: 'marshal/factory/8daf8119',
      ),
    ],
    updatedAt: shellNow.subtract(const Duration(hours: 1)),
  );
  final statuses = {
    ('strix', base.id): factoryStatusOf(
      base.id,
      waitingOn: 'person',
      since: shellNow.subtract(const Duration(hours: 2)),
    ),
    ('strix', top.id): factoryStatusOf(
      top.id,
      waitingOn: 'person',
      since: shellNow.subtract(const Duration(hours: 1)),
    ),
  };
  final model = buildFloorModel(
    items: [(host: 'strix', item: base), (host: 'strix', item: top)],
    independentAgents: const [],
    hosts: const <HostCapacity>[],
    needsYouCount: 0,
    readyPullCount: 0,
    queueHost: 'strix',
    statuses: statuses,
    now: shellNow,
  );
  return _floorWith(
    model,
    state: state,
    statuses: statuses,
    health: const FloorHealthLine(
      scheduler: 'running',
      lostNow: 0,
      lanesBusy: 0,
      lanes: 3,
      lostRecent: Duration.zero,
    ),
    stackMergeFor: (host, id) => StackMergeModel(
      itemID: id,
      initialPreview: _stackPreview(),
      preview: (_) async => _stackPreview(),
      merge: (_) async =>
          const contract.FactoryStackMergeAnswer(id: 'stack-1', items: []),
    ),
  );
}

/// A Floor row carrying [count] signals, for the signal-chip fixtures.
Widget _floorSignals({int count = 1, FloorHealthLine? health}) {
  final item = factoryItem(
    id: 'wo-signal',
    title: 'Signals on the row',
    state: 'implementing',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
  );
  final signals = [
    if (count >= 1)
      const FactorySignalInfo(
        kind: 'slow_turn',
        text: 'implementer turn running 11m (usual 5m)',
        role: 'implementer',
        elapsedMinutes: 11,
        usualMinutes: 5,
      ),
    if (count >= 2)
      const FactorySignalInfo(
        kind: 'finding_repeat',
        text: '"Missing test" raised in 2 reviews',
        warn: true,
        reviews: 2,
      ),
    if (count >= 3)
      const FactorySignalInfo(
        kind: 'round_budget',
        text: '1 repair round left',
      ),
  ];
  final model = buildFloorModel(
    items: [(host: 'strix', item: item)],
    independentAgents: const [],
    hosts: const <HostCapacity>[],
    needsYouCount: 0,
    readyPullCount: 0,
    queueHost: 'strix',
    itemSignals: {('strix', 'wo-signal'): signals},
    now: shellNow,
  );
  return _floorWith(model, health: health);
}

const _floorHostSignal = FloorHealthLine(
  scheduler: 'running',
  lostNow: 0,
  lanesBusy: 1,
  lanes: 3,
  lostRecent: Duration.zero,
  waits: ['Checks resume at 02:51'],
);

const _floorHostNoSignals = FloorHealthLine(
  scheduler: 'running',
  lostNow: 0,
  lanesBusy: 1,
  lanes: 3,
  lostRecent: Duration.zero,
);

List<contract.FactoryReviewStats> _reviewStatsData() => const [
  contract.FactoryReviewStats(
    model: 'anthropic/claude-sonnet',
    reviews: 12,
    sendBackPerReview: 0.25,
    cleanRate: 0.75,
    fixedRate: 1,
    ciEscapes: 2,
    medianSeconds: 300,
    p90Seconds: 600,
  ),
  contract.FactoryReviewStats(
    model: 'openai/gpt',
    reviews: 8,
    sendBackPerReview: 0.5,
    cleanRate: 0.5,
    fixedRate: 0.5,
    ciEscapes: 1,
    medianSeconds: 420,
    p90Seconds: 900,
  ),
];

FactoryReviewStatsModel _reviewStatsFixture({StateKind? state}) =>
    FactoryReviewStatsModel.fixture(
      stats: state == null ? _reviewStatsData() : const [],
      state: switch (state) {
        StateKind.loading => FactoryReviewStatsState.loading,
        StateKind.empty => FactoryReviewStatsState.empty,
        StateKind.stale => FactoryReviewStatsState.stale,
        StateKind.error => FactoryReviewStatsState.error,
        StateKind.unavailable => FactoryReviewStatsState.unavailable,
        StateKind.unauthorized => FactoryReviewStatsState.unauthorized,
        StateKind.planned => FactoryReviewStatsState.planned,
        null => null,
      },
    );

/// The Floor with [changes] items whose plan change waits for the person and
/// [drafts] drafts to approve. The items carry no proposals, as the summaries
/// the Floor reads carry none: the bridge's status names each change.
Widget _floorPlanChanges({
  required int changes,
  int drafts = 0,
  StateKind? state,
}) {
  const titles = [
    'Ship the plan change',
    'Move the composer attachments behind one upload queue, and keep the '
        'draft when a send fails',
    'Show the queue order on a phone',
    'Name the host on each worker card',
    'Keep the search popover open while it reads',
    'Retry a refused push once',
    'Fold the finished programmes',
  ];
  final statuses = {
    for (var n = 0; n < changes; n++)
      ('local', 'wo-plan-$n'): _planChangeStatus('wo-plan-$n'),
  };
  final model = buildFloorModel(
    items: [
      for (var n = 0; n < drafts; n++)
        (
          host: 'local',
          item: factoryItem(
            id: 'wo-draft-$n',
            title: 'Group the settings by host',
            state: 'draft',
            project: '/home/u/marshal',
          ),
        ),
      for (var n = 0; n < changes; n++)
        (
          host: 'local',
          item: factoryItem(
            id: 'wo-plan-$n',
            title: titles[n],
            state: 'implementing',
            project: '/home/u/marshal',
          ),
        ),
    ],
    independentAgents: const [],
    hosts: const <HostCapacity>[],
    needsYouCount: changes + drafts,
    readyPullCount: 0,
    statuses: statuses,
    queueHost: 'local',
    now: shellNow,
  );
  return _floorWith(
    model,
    state: state,
    groups: floorListGroups(
      model.allOrders,
      statuses,
      FloorGrouping.waitingOn,
      shellNow,
    ),
    onApproveTogether: (_) {},
  );
}

/// The Floor with one item the Studio could not decode (self-resolving stops
/// 8): a readable running item beside a row that says it cannot be read.
Widget _floorUnreadable({StateKind? state}) => _floorWith(
  buildFloorModel(
    items: [
      (
        host: 'strix',
        item: factoryItem(
          id: 'wo-running',
          title: 'Running item',
          state: 'implementing',
          project: '/home/u/marshal',
          repo: 'acme/marshal',
        ),
      ),
    ],
    unreadable: const [
      FloorUnreadableRow(
        host: 'strix',
        id: 'wo-bad',
        title: 'Legacy approval',
        error: "type 'Null' is not a subtype of type 'String'",
      ),
    ],
    independentAgents: const [],
    hosts: const <HostCapacity>[],
    needsYouCount: 0,
    readyPullCount: 0,
    now: shellNow,
  ),
  state: state,
);

/// The Floor with an item pinned to the side (floor-attention D5, D6): one
/// column beside the list, and the list still usable beside it.
Widget _floorPinned({StateKind? state}) =>
    _floorWith(_floorModel(), state: state, pinned: true, itemBuilder: true);

/// The item alone, as the wide modal draws it (D5): two columns, the activity
/// on the right. Below `Layout.medium` the host never opens the item in two
/// columns — a phone gets the one-column sheet — so the fixture asks the width
/// the way `FloorScreen` does rather than pinning the flag on.
Widget _floorItemModal() {
  final model = _floorModel();
  final order = model.selectedOrder!;
  return SingleChildScrollView(
    child: Padding(
      padding: const EdgeInsets.all(Space.s16),
      child: Builder(
        builder: (context) => floorItemFor(
          order,
          now: shellNow,
          items: [for (final o in model.allOrders) o.item],
          status: factoryStatusOf(
            order.item.id,
            priority: 'normal',
            effectivePriority: 'urgent',
            inheritedFrom: 'wo-15',
          ),
          onSetPriority: (_) {},
          twoColumns: MediaQuery.sizeOf(context).width >= Layout.medium,
        ),
      ),
    ),
  );
}

/// The item alone, as the phone's sheet draws it (D10): one column, the ask
/// first.
Widget _floorItemSheet() {
  final model = _floorModel();
  final order = model.selectedOrder!;
  return SingleChildScrollView(
    child: Padding(
      padding: const EdgeInsets.all(Space.s16),
      child: floorItemFor(
        order,
        now: shellNow,
        items: [for (final o in model.allOrders) o.item],
        status: factoryStatusOf(
          order.item.id,
          priority: 'normal',
          effectivePriority: 'urgent',
          inheritedFrom: 'wo-15',
        ),
        onSetPriority: (_) {},
      ),
    ),
  );
}

/// One Floor over [model], with the callbacks every Floor fixture wires.
Widget _floorWith(
  FloorModel model, {
  StateKind? state,
  Set<String> openChildren = const {},
  Map<String, bool>? foldOverrides,
  bool pinned = false,
  bool itemBuilder = false,
  FloorSeenModel? seen,
  InferenceModel? inference,
  bool pauseWired = false,
  List<FloorListGroup>? groups,
  FloorHealthLine? health,
  void Function(String? submissionID)? onApproveTogether,
  StateKind? queueState,
  String? queueDetail,
  String? queueStaleAge,
  String? moveFailure,
  VoidCallback? onRetryQueue,
  FloorSet? initialSet,
  Map<(String, String), FactoryItemStatus> statuses = const {},
  bool factoryView = false,
  List<(String, List<FloorTimelineRow>)> timelineGroups = const [],
  StateKind? timelineState,
  String? timelineDetail,
  String? timelineStaleAge,
  FloorRange timelineRange = FloorRange.twelveHours,
  VoidCallback? onRetryTimeline,
  String? chainItem,
  StackMergeModel? Function(String host, String itemID)? stackMergeFor,
}) => FloorScreen(
  model: model,
  now: shellNow,
  seen: seen,
  inference: inference,
  groups: groups ?? floorGroupsOf(model, shellNow, statuses: statuses),
  stackMergeFor: stackMergeFor,
  onApproveTogether: onApproveTogether,
  foldOverrides: foldOverrides,
  health:
      health ??
      const FloorHealthLine(
        scheduler: 'unknown',
        lostNow: 0,
        lanesBusy: 0,
        lanes: 0,
        lostRecent: Duration.zero,
      ),
  state: state,
  staleAge: state == StateKind.stale ? '4m' : null,
  queueState: queueState,
  queueDetail: queueDetail,
  queueStaleAge: queueStaleAge,
  queueMoveFailure: moveFailure,
  onRetryQueue: onRetryQueue,
  queueChainItem: chainItem,
  initialSet: initialSet,
  factoryView: factoryView,
  timelineGroups: timelineGroups,
  timelineRange: timelineRange,
  onTimelineRange: (_) {},
  timelineState: timelineState,
  timelineDetail: timelineDetail,
  timelineStaleAge: timelineStaleAge,
  onRetryTimeline: onRetryTimeline,
  openChildren: openChildren,
  pinned: pinned,
  itemBuilder: itemBuilder
      ? floorItemBuilder(
          now: shellNow,
          items: [for (final o in model.allOrders) o.item],
          statusFor: (order) => order.item.id == 'wo-12'
              ? factoryStatusOf(
                  order.item.id,
                  priority: 'normal',
                  effectivePriority: 'urgent',
                  inheritedFrom: 'wo-15',
                )
              : null,
          onSetPriority: (_) {},
        )
      : null,
  onPinned: (_) {},
  onCloseOrder: () {},
  onRetry: () {},
  onNewWorkOrder: () {},
  // A paused floor offers resuming, and an unpaused one pausing; a fixture that
  // is about the pause wires both so the controls are drawn.
  onPause: pauseWired ? (_) async {} : null,
  onResume: pauseWired ? (_) async {} : null,
  onSelectOrder: (_, _) {},
  onSelectProject: (_) {},
  onSelectHost: (_) {},
  onAttachTui: (_) {},
  onOpenTranscript: (_, _) {},
  onMoveQueueRow: (_, {before, after}) {},
  onSetQueuePriority: (_, _) {},
  onMoveQueueRowTop: (_) {},
  onMoveQueueRowBottom: (_) {},
);

/// The Floor's Timeline view on the morning of 12 December (floor-attention
/// D8): the span the factory lost overnight, a person who has not answered, an
/// item working now and one queued behind it — in one programme and one item
/// standing alone, so both a programme heading and *Other work items* are
/// drawn, with the axis above them.
///
/// The shapes are the real morning's: a lost span several hours long, and a
/// person span still open at the right edge.
Widget _floorTimeline({StateKind? state}) {
  final now = DateTime.utc(2026, 12, 12, 11, 30);
  final programme = contract.FactorySubmissionRef.fromJson({
    'id': 'sub-intake',
    'title': 'Intake labels',
    'position': 1,
    'size': 3,
  });
  final items = [
    factoryItem(
      id: 'fa-lost',
      title: 'Restack the config loader',
      state: 'needs_input',
      project: '/home/u/marshal',
      repo: 'acme/marshal',
      submission: programme,
      updatedAt: now,
    ),
    factoryItem(
      id: 'fa-person',
      title: 'Answer the reviewer about the retry',
      state: 'needs_input',
      project: '/home/u/marshal',
      repo: 'acme/marshal',
      submission: programme,
      updatedAt: now,
    ),
    factoryItem(
      id: 'fa-work',
      title: 'Draw the attention list',
      state: 'implementing',
      project: '/home/u/marshal',
      repo: 'acme/marshal',
      submission: programme,
      workers: [
        factoryWorker(
          agentId: 'ag-work',
          sessionId: 'sess-work',
          role: 'implementer',
        ),
      ],
      updatedAt: now,
    ),
    factoryItem(
      id: 'fa-alone',
      title: 'Tidy the build scripts',
      state: 'queued',
      project: '/home/u/widgets',
      repo: 'acme/widgets',
      updatedAt: now,
    ),
  ];
  final model = buildFloorModel(
    items: [for (final item in items) (host: 'studio-box', item: item)],
    independentAgents: const [],
    hosts: const [],
    needsYouCount: 0,
    readyPullCount: 0,
    now: now,
  );
  contract.FactoryTimeline timeline(
    String id,
    List<Map<String, Object?>> spans,
    Map<String, int> totals,
  ) => contract.FactoryTimeline.fromJson({
    'itemId': id,
    'since': '2026-12-11T23:30:00Z',
    'until': '2026-12-12T11:30:00Z',
    'spans': spans,
    'totals': totals,
  });
  const open = '0001-01-01T00:00:00Z';
  final timelines = <String, contract.FactoryTimeline>{
    'fa-lost': timeline(
      'fa-lost',
      [
        {
          'kind': 'lost',
          'start': '2026-12-11T23:35:00Z',
          'end': '2026-12-12T08:55:00Z',
        },
        {
          'kind': 'working',
          'start': '2026-12-12T08:55:00Z',
          'end': '2026-12-12T09:20:00Z',
        },
        {
          'kind': 'checks',
          'start': '2026-12-12T09:20:00Z',
          'end': '2026-12-12T10:05:00Z',
        },
        {'kind': 'lost', 'start': '2026-12-12T10:05:00Z', 'end': open},
      ],
      {'lost': 33600, 'working': 1500, 'checks': 2700},
    ),
    'fa-person': timeline(
      'fa-person',
      [
        {
          'kind': 'reviewing',
          'start': '2026-12-12T01:00:00Z',
          'end': '2026-12-12T02:10:00Z',
        },
        {'kind': 'person', 'start': '2026-12-12T02:10:00Z', 'end': open},
      ],
      {'reviewing': 4200, 'person': 33600},
    ),
    'fa-work': timeline(
      'fa-work',
      [
        {
          'kind': 'queued',
          'start': '2026-12-11T23:30:00Z',
          'end': '2026-12-12T10:40:00Z',
        },
        {'kind': 'working', 'start': '2026-12-12T10:40:00Z', 'end': open},
      ],
      {'queued': 40200, 'working': 3000},
    ),
    'fa-alone': timeline(
      'fa-alone',
      [
        {'kind': 'queued', 'start': '2026-12-12T09:00:00Z', 'end': open},
      ],
      {'queued': 9000},
    ),
  };
  return FloorScreen(
    model: model,
    now: now,
    factoryView: true,
    groups: floorListGroups(
      model.allOrders,
      const {},
      FloorGrouping.waitingOn,
      now,
    ),
    timelineGroups: floorTimelineRows(
      model.allOrders,
      (_, id) => timelines[id],
      FloorRange.twelveHours,
      now,
      (_, _) {},
    ),
    timelineRange: FloorRange.twelveHours,
    timelineState: state,
    // Only a failure says why it failed: the empty case says there is nothing
    // to trace, in its own words, rather than a route error.
    timelineDetail: switch (state) {
      null || StateKind.loading || StateKind.empty => null,
      _ =>
        'The item timelines could not be read: the bridge said no such route.',
    },
    timelineStaleAge: '4m',
    onTimelineRange: (_) {},
    onRetryTimeline: () {},
    onNewWorkOrder: () {},
    onSelectOrder: (_, _) {},
    onSelectProject: (_) {},
    onSelectHost: (_) {},
    onAttachTui: (_) {},
    onOpenTranscript: (_, _) {},
    onPinned: (_) {},
    onCloseOrder: () {},
    onRetry: () {},
  );
}

/// The Floor while a person has halted the factory (factory-pause): the banner
/// naming who and why, the resume control beside it, and the work-starting
/// action of a paused host.
Widget _floorPaused({StateKind? state}) => _floorWith(
  _floorModel(
    paused: true,
    pausedBy: 'operator',
    pausedReason: 'the forge is rate limiting',
    pausedItems: const {
      ('studio-box', 'wo-12'): 'Paused by operator: the forge is rate limiting',
    },
  ),
  state: state,
  pauseWired: true,
);

/// The Floor reading a host that is not paused, where the pause control is what
/// a person reaches for.
Widget _floorRunning({StateKind? state}) =>
    _floorWith(_floorModel(), state: state, pauseWired: true);

/// The children an implementer reports, as its card lists them: a failed child
/// first, one that finished and was merged, and two still running with the
/// model each answers on and the last thing each said. The failed child has the
/// lowest id because the list is in id order, so the row that needs a person is
/// the one the eye lands on.
List<contract.WorkerSubagent> _workerChildren() => [
  contract.WorkerSubagent.fromJson({
    'id': 1,
    'label': 'docs',
    'status': 'failed',
    'model': 'gpt-oss:120b',
    'provider': 'ollama-cloud',
    'headline': 'The docs build refused the page.',
    'drillable': true,
    'integration': 'discarded',
  }),
  contract.WorkerSubagent.fromJson({
    'id': 2,
    'label': 'verify',
    'status': 'done',
    'model': 'deepseek-v4.1-flash:1017',
    'provider': 'ollama-cloud',
    'drillable': true,
    'mode': 'isolated',
    'integration': 'integrated',
  }),
  contract.WorkerSubagent.fromJson({
    'id': 3,
    'label': 'scout',
    'status': 'running',
    'model': 'gpt-oss:120b',
    'provider': 'ollama-cloud',
    'headline': 'Reading the config loader.',
    'drillable': true,
    'mode': 'isolated',
    'integration': 'ready',
  }),
  contract.WorkerSubagent.fromJson({
    'id': 4,
    'label': 'tests',
    'status': 'running',
    'model': 'deepseek-v4.1-flash:1017',
    'provider': 'ollama-cloud',
    'headline': 'Writing the failing test.',
    'drillable': true,
    'mode': 'isolated',
    'integration': 'ready',
  }),
];

/// The Floor with the implementer's children open: the counts line, then a row
/// per child.
Widget _floorSubagents({StateKind? state}) => _floorWith(
  _floorModel(subagents: _workerChildren()),
  state: state,
  openChildren: const {'studio-box/ag-impl-1'},
);

/// The Floor while a delegated turn waits on two children: the card's line says
/// why the bridge is holding the worker's report back.
Widget _floorWaiting({StateKind? state}) => _floorWith(
  _floorModel(subagents: _workerChildren(), waiting: true),
  state: state,
  openChildren: const {'studio-box/ag-impl-1'},
);

/// One Work list fixture over [model], with the queue's reads and moves wired
/// as the shell wires them.
Widget _workList(
  FloorModel model, {
  StateKind? state,
  String? chainItem,
  Map<(String, String), FactoryItemStatus> statuses = const {},
  bool factoryView = false,
  List<(String, List<FloorTimelineRow>)> timelineGroups = const [],
  FloorSet? initialSet,
  StateKind? queueState,
  String? moveFailure,
  VoidCallback? onRetryQueue,
}) => _floorWith(
  model,
  state: state,
  statuses: statuses,
  queueState: queueState,
  queueDetail: queueState == StateKind.error
      ? 'The queue could not be read.'
      : null,
  queueStaleAge: queueState == StateKind.stale ? '2m' : null,
  moveFailure: moveFailure,
  onRetryQueue: onRetryQueue,
  initialSet: initialSet,
  factoryView: factoryView,
  timelineGroups: timelineGroups,
  timelineState: state,
  timelineDetail: switch (state) {
    null || StateKind.loading || StateKind.empty => null,
    _ => 'The item timelines could not be read.',
  },
  timelineStaleAge: '4m',
  chainItem: chainItem,
);

/// One queue entry for the section fixtures.
QueueRow _queueRow(
  FactoryItem item, {
  required String rank,
  bool lane = false,
  String? waiting,
  List<String> on = const [],
  String? priority,
  String? effectivePriority,
  Map<String, Object?> extra = const {},
}) => QueueRow(
  entry: contract.FactoryQueueEntry.fromJson({
    'itemId': item.id,
    'rank': rank,
    'lane': lane,
    'waiting': ?waiting,
    'on': on,
    'priority': ?priority,
    'effectivePriority': ?effectivePriority,
    ...extra,
  }),
  item: item,
  on: on,
);

/// One queue page model over [items] and [rows], with the bridge's statuses
/// and claim order.
FloorModel _queuePageModel({
  required List<({String host, FactoryItem item})> items,
  required List<QueueRow> rows,
  required int lanes,
  required int held,
  List<contract.FactoryQueueNext>? next,
  int? free,
  Map<(String, String), contract.FactoryItemStatus> statuses = const {},
}) => buildFloorModel(
  items: items,
  independentAgents: const [],
  hosts: [
    HostCapacity(
      host: 'studio-box',
      reach: HostReach.live,
      lastContact: shellNow,
      threads: items.length,
      needsYou: 0,
    ),
  ],
  needsYouCount: 0,
  readyPullCount: 0,
  queueRows: rows,
  lanes: lanes,
  held: held,
  queueHost: 'studio-box',
  queueNext: next,
  queueFree: free,
  statuses: statuses,
  now: shellNow,
);

/// The queue page with every lane busy and a long Up next.
Widget _workLanesBusy({StateKind? state}) {
  final held = [
    factoryItem(
      id: 'wo-lane-1',
      title: 'Factory floor DAG & conduits',
      state: 'implementing',
      project: '/home/u/marshal',
      repo: 'acme/marshal',
    ),
    factoryItem(
      id: 'wo-lane-2',
      title: 'Telemetry host reachability chips',
      state: 'reviewing',
      project: '/home/u/widgets',
      repo: 'acme/widgets',
    ),
    factoryItem(
      id: 'wo-lane-3',
      title: 'Reclaim abandoned checkouts after a crash',
      state: 'repairing',
      project: '/home/u/widgets',
      repo: 'acme/widgets',
    ),
  ];
  final queued = [
    for (var i = 1; i <= 5; i++)
      factoryItem(
        id: 'wo-next-$i',
        title: 'Queued order $i: a long enough title to wrap on a phone',
        state: 'queued',
        project: '/home/u/marshal',
        repo: 'acme/marshal',
      ),
  ];
  final rows = [
    _queueRow(held[0], rank: 'a0', lane: true, effectivePriority: 'urgent'),
    _queueRow(held[1], rank: 'a1', lane: true),
    _queueRow(held[2], rank: 'a2', lane: true),
    for (var i = 0; i < queued.length; i++)
      _queueRow(
        queued[i],
        rank: 'b$i',
        waiting: 'lane',
        priority: i == 0 ? 'urgent' : 'normal',
        effectivePriority: i == 0 ? 'urgent' : 'normal',
      ),
  ];
  final model = _queuePageModel(
    items: [
      for (final item in [...held, ...queued]) (host: 'studio-box', item: item),
    ],
    rows: rows,
    lanes: 3,
    held: 3,
    free: 0,
    next: [
      for (var i = 0; i < queued.length; i++)
        contract.FactoryQueueNext.fromJson({
          'itemId': queued[i].id,
          'step': i.isEven ? 'spawn_implementer' : 'resume_reviewer',
          'started': i.isOdd,
          'effectivePriority': i == 0 ? 'urgent' : 'normal',
        }),
    ],
    statuses: {
      ('studio-box', held[0].id): factoryStatusOf(
        held[0].id,
        waitingOn: 'worker',
        since: shellNow.subtract(const Duration(minutes: 12)),
      ),
      ('studio-box', held[1].id): factoryStatusOf(
        held[1].id,
        waitingOn: 'worker',
        since: shellNow.subtract(const Duration(minutes: 40)),
      ),
      ('studio-box', held[2].id): factoryStatusOf(
        held[2].id,
        waitingOn: 'worker',
        since: shellNow.subtract(const Duration(hours: 1, minutes: 5)),
      ),
    },
  );
  return _workList(model, state: state);
}

/// The queue page with free lanes: one held, two free, and the first two
/// claim-order rows starting on the next pass.
Widget _workLanesHeld({StateKind? state}) {
  final held = factoryItem(
    id: 'wo-lane-1',
    title: 'Factory floor DAG & conduits',
    state: 'needs_input',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    decision: contract.FactoryDecision.fromJson({
      'id': 'dec-lane',
      'kind': 'question',
      'question': 'Keep the old shim?',
      'reason': '',
      'effectId': 'effect-lane',
      'createdAt': '2026-12-12T09:20:00Z',
    }),
  );
  final nextA = factoryItem(
    id: 'wo-free-1',
    title: 'Prioritize intake queue labels',
    state: 'queued',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
  );
  final nextB = factoryItem(
    id: 'wo-free-2',
    title: 'Telemetry host reachability chips',
    state: 'queued',
    project: '/home/u/widgets',
    repo: 'acme/widgets',
  );
  final nextC = factoryItem(
    id: 'wo-free-3',
    title: 'Reap inherited children',
    state: 'queued',
    project: '/home/u/widgets',
    repo: 'acme/widgets',
  );
  final model = _queuePageModel(
    items: [
      for (final item in [held, nextA, nextB, nextC])
        (host: 'studio-box', item: item),
    ],
    rows: [
      _queueRow(held, rank: 'a0', lane: true),
      _queueRow(nextA, rank: 'a1', waiting: 'lane'),
      _queueRow(nextB, rank: 'a2', waiting: 'lane'),
      _queueRow(nextC, rank: 'a3', waiting: 'lane'),
    ],
    lanes: 3,
    held: 1,
    free: 2,
    next: [
      contract.FactoryQueueNext.fromJson({
        'itemId': nextA.id,
        'step': 'spawn_implementer',
        'started': false,
        'effectivePriority': 'normal',
      }),
      contract.FactoryQueueNext.fromJson({
        'itemId': nextB.id,
        'step': 'resume_reviewer',
        'started': true,
        'effectivePriority': 'normal',
      }),
      contract.FactoryQueueNext.fromJson({
        'itemId': nextC.id,
        'step': 'spawn_implementer',
        'started': false,
        'effectivePriority': 'normal',
      }),
    ],
    statuses: {
      ('studio-box', held.id): factoryStatusOf(
        held.id,
        waitingOn: 'worker',
        since: shellNow.subtract(const Duration(minutes: 8)),
      ),
    },
  );
  return _workList(model, state: state);
}

/// The queue page with a Blocked list naming every blocking reason.
Widget _workQueued({StateKind? state}) {
  final needed = factoryItem(
    id: 'wo-needed',
    title: 'Native apps 1',
    state: 'ready',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
  );
  final partner = factoryItem(
    id: 'wo-partner',
    title: 'Journal size 3',
    state: 'implementing',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
  );
  final need = factoryItem(
    id: 'wo-need',
    title: 'Wire the intake labels',
    state: 'queued',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
  );
  final alone = factoryItem(
    id: 'wo-alone',
    title: 'Runs beside the journal work',
    state: 'queued',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
  );
  final disk = factoryItem(
    id: 'wo-disk',
    title: 'Reclaim old checkouts',
    state: 'queued',
    project: '/home/u/widgets',
    repo: 'acme/widgets',
  );
  final slot = factoryItem(
    id: 'wo-slot',
    title: 'Reap inherited children',
    state: 'queued',
    project: '/home/u/widgets',
    repo: 'acme/widgets',
  );
  final provider = factoryItem(
    id: 'wo-provider',
    title: 'Retry the weekly summary',
    state: 'queued',
    project: '/home/u/widgets',
    repo: 'acme/widgets',
  );
  final ci = factoryItem(
    id: 'wo-ci',
    title: 'Wait for its checks',
    state: 'queued',
    project: '/home/u/widgets',
    repo: 'acme/widgets',
  );
  final until = shellNow.add(const Duration(hours: 1));
  final model = _queuePageModel(
    items: [
      for (final item in [
        needed,
        partner,
        need,
        alone,
        disk,
        slot,
        provider,
        ci,
      ])
        (host: 'studio-box', item: item),
    ],
    rows: [
      _queueRow(needed, rank: 'a0'),
      _queueRow(partner, rank: 'a1', lane: true),
      _queueRow(need, rank: 'a2', waiting: 'need', on: [needed.id]),
      _queueRow(alone, rank: 'a3', waiting: 'not_alongside', on: [partner.id]),
      _queueRow(disk, rank: 'a4', waiting: 'disk'),
      _queueRow(slot, rank: 'a5', waiting: 'slot'),
      _queueRow(
        provider,
        rank: 'a6',
        waiting: 'provider',
        extra: {'provider': 'ollama-cloud', 'until': until.toIso8601String()},
      ),
      _queueRow(ci, rank: 'a7', waiting: 'ci'),
    ],
    lanes: 2,
    held: 1,
    free: 1,
    next: [
      contract.FactoryQueueNext.fromJson({
        'itemId': need.id,
        'step': 'spawn_implementer',
        'started': false,
        'effectivePriority': 'normal',
      }),
    ],
  );
  final statuses = {
    ('studio-box', need.id): factoryStatusOf(need.id, waitingOn: 'need'),
    ('studio-box', alone.id): factoryStatusOf(
      alone.id,
      waitingOn: 'not_alongside',
    ),
    ('studio-box', disk.id): factoryStatusOf(disk.id, waitingOn: 'disk'),
    ('studio-box', slot.id): factoryStatusOf(slot.id, waitingOn: 'slot'),
    ('studio-box', provider.id): factoryStatusOf(
      provider.id,
      waitingOn: 'provider',
    ),
    ('studio-box', ci.id): factoryStatusOf(ci.id, waitingOn: 'ci'),
    ('studio-box', partner.id): factoryStatusOf(
      partner.id,
      waitingOn: 'worker',
    ),
  };
  return _workList(model, state: state, statuses: statuses);
}

/// A Work list with a queued row kept down by a move the bridge refused
/// (work-one-list N5): the refusal is said under Queued.
Widget _workRefusedMove({StateKind? state}) {
  final base = factoryItem(
    id: 'wo-base',
    title: 'Base order',
    state: 'ready',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
  );
  final stacked = factoryItem(
    id: 'wo-stacked',
    title: 'Stacked order',
    state: 'queued',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    needs: const ['wo-base'],
  );
  final apart = factoryItem(
    id: 'wo-apart',
    title: 'Apart order',
    state: 'queued',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    notAlongside: const ['wo-base'],
  );
  final model = _queuePageModel(
    items: [
      for (final item in [base, stacked, apart])
        (host: 'studio-box', item: item),
    ],
    rows: [
      _queueRow(base, rank: 'a0', lane: true),
      _queueRow(stacked, rank: 'a1', waiting: 'need', on: [base.id]),
      _queueRow(apart, rank: 'a2', waiting: 'not_alongside', on: [base.id]),
    ],
    lanes: 2,
    held: 1,
    free: 1,
    next: [
      contract.FactoryQueueNext.fromJson({
        'itemId': stacked.id,
        'step': 'spawn_implementer',
        'started': false,
        'effectivePriority': 'normal',
      }),
    ],
  );
  return _workList(
    model,
    state: state,
    moveFailure: 'the stacked order moved while you were deciding',
  );
}

/// A Work list over an older daemon that reports no claim order: the queued
/// rows stay unnumbered in rank order, with no notice (work-one-list states).
Widget _workOldDaemon({StateKind? state}) {
  final item = factoryItem(
    id: 'wo-old',
    title: 'Prioritize intake queue labels',
    state: 'queued',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
  );
  final model = _queuePageModel(
    items: [(host: 'studio-box', item: item)],
    rows: [_queueRow(item, rank: 'a0', waiting: 'lane')],
    lanes: 2,
    held: 0,
    free: 2,
    next: null,
  );
  return _workList(model, state: state);
}

/// A Work list over a daemon whose queue read failed: the rows stay, with no
/// numbers and no handles, and a line under Queued says so with *Try again*.
Widget _workRunOrderUnread({StateKind? state}) {
  final item = factoryItem(
    id: 'wo-old',
    title: 'Prioritize intake queue labels',
    state: 'queued',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
  );
  final model = _queuePageModel(
    items: [(host: 'studio-box', item: item)],
    rows: [_queueRow(item, rank: 'a0', waiting: 'lane')],
    lanes: 2,
    held: 0,
    free: 2,
    next: null,
  );
  return _workList(
    model,
    state: state,
    queueState: StateKind.error,
    onRetryQueue: () {},
  );
}

/// A Work list filtered to a submission's set (work-one-list N3): the line
/// under the head names the set and what is still open, and the rows are the
/// set's alone.
Widget _workSetFiltered({StateKind? state}) {
  final programme = contract.FactorySubmissionRef.fromJson({
    'id': 'sub-9',
    'title': 'Intake labels',
    'position': 1,
    'size': 3,
  });
  final first = factoryItem(
    id: 'wo-set-1',
    title: 'Wire the intake labels',
    state: 'implementing',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    submission: programme,
    updatedAt: shellNow.subtract(const Duration(minutes: 12)),
  );
  final second = factoryItem(
    id: 'wo-set-2',
    title: 'Draw the intake labels',
    state: 'queued',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    submission: contract.FactorySubmissionRef.fromJson({
      'id': 'sub-9',
      'title': 'Intake labels',
      'position': 2,
      'size': 3,
    }),
    updatedAt: shellNow.subtract(const Duration(minutes: 30)),
  );
  final other = factoryItem(
    id: 'wo-other',
    title: 'Tidy the build scripts',
    state: 'queued',
    project: '/home/u/widgets',
    repo: 'acme/widgets',
    updatedAt: shellNow.subtract(const Duration(minutes: 5)),
  );
  final model = _queuePageModel(
    items: [
      (host: 'studio-box', item: first),
      (host: 'studio-box', item: second),
      (host: 'studio-box', item: other),
    ],
    rows: [
      _queueRow(first, rank: 'a0', lane: true),
      _queueRow(second, rank: 'a1', waiting: 'lane'),
      _queueRow(other, rank: 'a2', waiting: 'lane'),
    ],
    lanes: 2,
    held: 1,
    free: 1,
    next: [
      contract.FactoryQueueNext.fromJson({
        'itemId': second.id,
        'step': 'spawn_implementer',
        'started': false,
        'effectivePriority': 'normal',
      }),
      contract.FactoryQueueNext.fromJson({
        'itemId': other.id,
        'step': 'spawn_implementer',
        'started': true,
        'effectivePriority': 'normal',
      }),
    ],
    statuses: {
      ('studio-box', first.id): factoryStatusOf(
        first.id,
        waitingOn: 'worker',
        since: shellNow.subtract(const Duration(minutes: 12)),
      ),
    },
  );
  final sets = floorSetsOf([...model.allOrders, ...model.pausedOrders]);
  return _workList(
    model,
    state: state,
    initialSet: sets.isEmpty ? null : sets.first,
  );
}

/// Work on a phone (work-one-list N8): the title, the count under it, the
/// list, and its `⋯` menu with Filter, Factory view and Factory controls.
Widget _workPhone({StateKind? state}) => _workList(_floorModel(), state: state);

Widget _workPhoneMenu({StateKind? state}) => Opened(
  open: (context) => pressFromRoot((widget) {
    if (widget is TitleButton &&
        widget.tooltip == 'More floor actions' &&
        widget.onTap != null) {
      return widget.onTap;
    }
    return null;
  }),
  child: _workPhone(state: state),
);

/// Factory view (work-one-list N7): the timeline, then what waits for what,
/// each part with its own states.
Widget _floorFactoryView({StateKind? state, StateKind? queueState}) {
  final base = factoryItem(
    id: 'wo-base',
    title: 'Base order',
    state: 'ready',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
  );
  final stacked = factoryItem(
    id: 'wo-stacked',
    title: 'Stacked order',
    state: 'queued',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    needs: const ['wo-base'],
  );
  final apart = factoryItem(
    id: 'wo-apart',
    title: 'Apart order',
    state: 'queued',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    notAlongside: const ['wo-base'],
  );
  final model = _queuePageModel(
    items: [
      for (final item in [base, stacked, apart])
        (host: 'studio-box', item: item),
    ],
    rows: [
      _queueRow(base, rank: 'a0', lane: true),
      _queueRow(stacked, rank: 'a1', waiting: 'need', on: [base.id]),
      _queueRow(apart, rank: 'a2', waiting: 'not_alongside', on: [base.id]),
    ],
    lanes: 2,
    held: 1,
    free: 1,
    next: [
      contract.FactoryQueueNext.fromJson({
        'itemId': stacked.id,
        'step': 'spawn_implementer',
        'started': false,
        'effectivePriority': 'normal',
      }),
    ],
  );
  final timelineGroups = floorTimelineRows(
    model.allOrders,
    (_, _) => null,
    FloorRange.twelveHours,
    shellNow,
    (_, _) {},
  );
  return _workList(
    model,
    state: state,
    factoryView: true,
    timelineGroups: timelineGroups,
    queueState: queueState,
  );
}

/// The 45-item queue, shaped like strix's queue on 14 December (factory queue
/// page D3): 25 roots, 11 of them linked to nothing, and 20 orders standing
/// on the rest in three columns, with the order graph open.
Widget _floorQueueLarge({StateKind? state, String? chainItem}) {
  final orders = strixQueueFixture();
  final items = [
    for (final order in orders)
      factoryItem(
        id: order.id,
        title: order.title,
        state: order.state,
        project: '/home/u/marshal',
        repo: 'acme/marshal',
        needs: order.needs,
        notAlongside: order.notAlongside,
      ),
  ];
  final rows = [
    for (final (i, order) in orders.indexed)
      _queueRow(
        items[i],
        rank: 'a${i.toString().padLeft(2, '0')}',
        lane: order.lane,
        waiting: order.waiting,
        on: order.on,
      ),
  ];
  final waitingLane = [
    for (final order in orders)
      if (!order.lane && order.waiting == 'lane') order,
  ];
  final model = _queuePageModel(
    items: [for (final item in items) (host: 'studio-box', item: item)],
    rows: rows,
    lanes: 2,
    held: 2,
    free: 0,
    next: [
      for (final (i, order) in waitingLane.take(6).indexed)
        contract.FactoryQueueNext.fromJson({
          'itemId': order.id,
          'step': i.isEven ? 'spawn_implementer' : 'resume_reviewer',
          'started': i.isOdd,
          'effectivePriority': i == 0 ? 'high' : 'normal',
        }),
    ],
    statuses: {
      ('studio-box', 'wo-01'): factoryStatusOf(
        'wo-01',
        waitingOn: 'worker',
        since: shellNow.subtract(const Duration(minutes: 12)),
      ),
      ('studio-box', 'wo-15'): factoryStatusOf(
        'wo-15',
        waitingOn: 'worker',
        since: shellNow.subtract(const Duration(minutes: 40)),
      ),
    },
  );
  final timelineGroups = floorTimelineRows(
    model.allOrders,
    (_, _) => null,
    FloorRange.twelveHours,
    shellNow,
    (_, _) {},
  );
  return _workList(
    model,
    state: state,
    factoryView: true,
    timelineGroups: timelineGroups,
    chainItem: chainItem,
  );
}

/// The Floor with the factory itself unwell (legibility plan 4): a stopped
/// scheduler and a new build waiting to load, above the assembly line.
Widget _floorUnwell({StateKind? state}) => FloorScreen(
  model: _floorModel(
    health: const [
      HealthRow(
        'The factory has stopped',
        'Nothing moves until Marshal restarts. Run this on studio-box:',
        tone: HealthTone.stopped,
        command: 'marshal daemon restart',
      ),
      HealthRow(
        'A new build is ready',
        'It loads when nothing is running (waiting for: a running turn). '
            'To load it now, run this on studio-box:',
        tone: HealthTone.note,
        command: 'marshal daemon restart',
      ),
    ],
  ),
  now: shellNow,
  state: state,
  staleAge: state == StateKind.stale ? '4m' : null,
  onRetry: () {},
  onNewWorkOrder: () {},
  onSelectOrder: (_, _) {},
  onSelectProject: (_) {},
  onSelectHost: (_) {},
  onAttachTui: (_) {},
  onOpenTranscript: (_, _) {},
);

/// The Floor with two items whose checks cannot be read (health cards H3).
Widget _floorChecksCantBeRead({StateKind? state}) => FloorScreen(
  model: _floorModel(
    health: factoryHealthRows(
      'studio-box',
      contract.FactoryHealth(
        scheduler: 'running',
        lastPassAt: shellNow.toIso8601String(),
        failures: 0,
        lastErrorAt: '',
        forgePausedTil: '',
        failingItems: 2,
        idleItems: 0,
      ),
      shellNow,
    ),
  ),
  now: shellNow,
  state: state,
  staleAge: state == StateKind.stale ? '4m' : null,
  onRetry: () {},
  onOpenHostUpdate: (_) {},
  onNewWorkOrder: () {},
  onSelectOrder: (_, _) {},
  onSelectProject: (_) {},
  onSelectHost: (_) {},
  onAttachTui: (_) {},
  onOpenTranscript: (_, _) {},
);

/// The Floor with several troubles at once (health cards H4): a stopped
/// scheduler, a full temporary disk and two items whose checks cannot be read,
/// with the third card behind *Show 1 more*.
Widget _floorSeveralTroubles({StateKind? state}) => FloorScreen(
  model: _floorModel(
    health: factoryHealthRows(
      'studio-box',
      contract.FactoryHealth(
        scheduler: 'stopped',
        lastPassAt: shellNow.toIso8601String(),
        failures: 0,
        lastErrorAt: '',
        forgePausedTil: '',
        failingItems: 2,
        idleItems: 0,
        signals: const [
          contract.FactorySignal(
            kind: 'tmp_space',
            text: 'Temporary storage is 91% full',
            severity: 'warn',
          ),
        ],
      ),
      shellNow,
    ),
  ),
  now: shellNow,
  state: state,
  staleAge: state == StateKind.stale ? '4m' : null,
  onRetry: () {},
  onOpenHostUpdate: (_) {},
  onNewWorkOrder: () {},
  onSelectOrder: (_, _) {},
  onSelectProject: (_) {},
  onSelectHost: (_) {},
  onAttachTui: (_) {},
  onOpenTranscript: (_, _) {},
);

/// The Floor with a missed-problems warning whose card opens the three work
/// items the reviews were about (review-escape-warning E5), one title longer
/// than a phone is wide.
Widget _floorReviewEscape({StateKind? state}) => FloorScreen(
  model: _floorModel(
    health: factoryHealthRows(
      'studio-box',
      contract.FactoryHealth(
        scheduler: 'running',
        lastPassAt: shellNow.toIso8601String(),
        failures: 0,
        lastErrorAt: '',
        forgePausedTil: '',
        failingItems: 0,
        idleItems: 0,
        signals: const [
          contract.FactorySignal(
            kind: 'review_escape',
            text:
                '4 of 12 reviews by ollama-cloud/deepseek-v4.1-flash passed '
                'work that then failed its checks',
            severity: 'warn',
            model: 'ollama-cloud/deepseek-v4.1-flash',
            reviews: 12,
            escapes: 4,
            items: [
              contract.FactorySignalItem(
                id: 'wo-1',
                title: 'Retry a failed forge read',
              ),
              contract.FactorySignalItem(
                id: 'wo-2',
                title:
                    'Show the work item title in full when it is longer than '
                    'a phone screen is wide',
              ),
              contract.FactorySignalItem(
                id: 'wo-3',
                title: 'Pause the factory from the Floor',
              ),
            ],
          ),
        ],
      ),
      shellNow,
    ),
  ),
  now: shellNow,
  state: state,
  staleAge: state == StateKind.stale ? '4m' : null,
  onRetry: () {},
  onOpenHostUpdate: (_) {},
  onNewWorkOrder: () {},
  onSelectOrder: (_, _) {},
  onSelectProject: (_) {},
  onSelectHost: (_) {},
  onAttachTui: (_) {},
  onOpenTranscript: (_, _) {},
);

/// One drain state the Floor can draw a restart row for (fast restart, R8):
/// its name for the gallery, and the drain the row is built from.
class _FloorDrainCase {
  const _FloorDrainCase(this.name, this.drain);
  final String name;
  final HostDrain drain;
}

/// The drain states the Floor's restart row is drawn for: installing, a
/// hand-over draining, a full drain waiting on turns, one asked to yield,
/// activating, and an older daemon reporting no kind.
final _floorDrainStates = <_FloorDrainCase>[
  _FloorDrainCase(
    'installing',
    _floorDrain(kind: 'handover', phase: 'installing'),
  ),
  _FloorDrainCase('handover draining', _floorDrain(kind: 'handover')),
  _FloorDrainCase(
    'full draining',
    _floorDrain(
      kind: 'full',
      fullReason: 'these agents are not socket-served',
      blockers: [
        contract.DrainBlocker(
          owner: 'agent:worker-a',
          name: 'worker-a',
          running: 2,
        ),
      ],
    ),
  ),
  _FloorDrainCase(
    'yield requested',
    _floorDrain(
      kind: 'full',
      blockers: [
        contract.DrainBlocker(
          owner: 'agent:worker-a',
          name: 'worker-a',
          running: 2,
        ),
      ],
      yieldAsked: true,
    ),
  ),
  _FloorDrainCase(
    'activating',
    _floorDrain(kind: 'handover', phase: 'activating'),
  ),
  _FloorDrainCase(
    'active with rolling agents',
    _floorDrain(
      kind: 'handover',
      phase: 'active',
      staged: null,
      version: '1.1.0',
      rolling: [
        contract.DaemonRolling(
          agentID: 'agent-7',
          projectRoot: '/home/u/projects/alpha',
          build: '1.0.0',
          waiting: 'a viewer is typing',
        ),
      ],
    ),
  ),
  _FloorDrainCase('older daemon', _floorDrain(kind: '')),
];

/// One host's daemon update as the Floor reads it, four minutes into a
/// restart. The timing is [shellNow]'s, so the row's trailing value is "4m".
HostDrain _floorDrain({
  required String kind,
  String phase = 'draining',
  String? fullReason,
  List<contract.DrainBlocker> blockers = const [],
  bool yieldAsked = false,
  HostDrainControl control = HostDrainControl.permitted,
  String version = '1.1.0',
  String? staged = '1.1.0',
  List<contract.DaemonRolling> rolling = const [],
}) => HostDrain(
  host: 'studio-box',
  instanceId: 'instance-1',
  control: control,
  yieldAsked: yieldAsked,
  confirmedAt: shellNow,
  reachable: true,
  version: version,
  rolling: rolling,
  status: contract.DrainStatus(
    instanceID: 'instance-1',
    operationID: kind.isEmpty ? null : 'op-1',
    revision: 4,
    phase: contract.DrainPhase.fromWire(phase),
    running: const contract.DrainPair(id: 'pair-0', version: '1.0.0'),
    target: const contract.DrainPair(id: 'pair-1', version: '1.1.0'),
    observedAt: shellNow.millisecondsSinceEpoch,
    requestedAt: shellNow
        .subtract(const Duration(minutes: 4))
        .millisecondsSinceEpoch,
    kind: kind,
    fullReason: fullReason,
    yield: false,
    blockers: blockers.isEmpty ? null : blockers,
  ),
);

/// The Floor while a host's daemon restarts (fast restart, R8): the health
/// block draws the restart row from a real [HostDrain] through
/// [factoryHealthRows], so the row cannot drift from what the Floor draws.
Widget _floorRestarting(_FloorDrainCase drain, {StateKind? state}) =>
    FloorScreen(
      model: _floorModel(
        health: factoryHealthRows(
          'studio-box',
          contract.FactoryHealth(
            scheduler: 'running',
            lastPassAt: shellNow.toIso8601String(),
            failures: 0,
            lastErrorAt: '',
            forgePausedTil: '',
            failingItems: 0,
            idleItems: 0,
          ),
          shellNow,
          drain: drain.drain,
          workerAgents: const {'worker-a'},
        ),
      ),
      now: shellNow,
      state: state,
      staleAge: state == StateKind.stale ? '4m' : null,
      onRetry: () {},
      onOpenHostUpdate: (_) {},
      onPauseRunningWork: (_) async {},
      onNewWorkOrder: () {},
      onSelectOrder: (_, _) {},
      onSelectProject: (_) {},
      onSelectHost: (_) {},
      onAttachTui: (_) {},
      onOpenTranscript: (_, _) {},
    );

/// The Floor while one scheduling pass has run far past the time a pass takes
/// (factory reliability finding 2): the scheduler is inside that pass, so no
/// work is being started.
///
/// The row is built by [factoryHealthRows] from a real health answer rather
/// than written out here, so it cannot drift from what the Floor draws: the
/// pass began at 01:50 UTC, two hours and twenty-two minutes before
/// [shellNow], and the sentence and its age are whatever the model makes of
/// that.
Widget _floorPassStuck({StateKind? state}) => FloorScreen(
  model: _floorModel(
    health: factoryHealthRows(
      'studio-box',
      contract.FactoryHealth(
        scheduler: 'running',
        lastPassAt: '',
        passStartedAt: shellNow
            .subtract(const Duration(hours: 2, minutes: 22))
            .toIso8601String(),
        failures: 0,
        lastErrorAt: '',
        forgePausedTil: '',
        failingItems: 0,
        idleItems: 0,
      ),
      shellNow,
    ),
  ),
  now: shellNow,
  state: state,
  staleAge: state == StateKind.stale ? '4m' : null,
  onRetry: () {},
  onNewWorkOrder: () {},
  onSelectOrder: (_, _) {},
  onSelectProject: (_) {},
  onSelectHost: (_) {},
  onAttachTui: (_) {},
  onOpenTranscript: (_, _) {},
);

/// The parked-worker transcript in [status]. A held transcript is the thread
/// fixture's, read 4m before the screen's clock.
///
/// [unreachableHost] names the host the home cannot reach, when that is why
/// the saved transcript is shown: it is marked stale and says so
/// (multi-host factory design H9, decision 3).
Widget _parkedTranscript(
  ParkedTranscriptStatus status, {
  String? unreachableHost,
}) {
  final held =
      status == ParkedTranscriptStatus.ready ||
      status == ParkedTranscriptStatus.stale;
  return SizedBox(
    height: 520,
    child: ParkedTranscriptBody(
      store: ParkedTranscriptStore.preset(
        status: status,
        snapshot: held ? _threadSnapshot() : null,
        reason: switch (status) {
          ParkedTranscriptStatus.error => 'The bridge could not be read.',
          ParkedTranscriptStatus.stale => 'The bridge could not be read.',
          ParkedTranscriptStatus.unavailable =>
            'The worker ran in a container, and its history stays inside it '
                'while it is not running.',
          _ => '',
        },
        readAt: held ? DateTime.utc(2026, 12, 10, 9, 26) : null,
      ),
      density: Density.reading,
      now: DateTime.utc(2026, 12, 10, 9, 30),
      host: 'studio-box',
      unreachableHost: unreachableHost,
      live: () => const SizedBox.shrink(),
    ),
  );
}

/// [WorkerPage] with its transcript route in [status].
Widget _workerPage(ParkedTranscriptStatus status) {
  final held =
      status == ParkedTranscriptStatus.ready ||
      status == ParkedTranscriptStatus.stale;
  return SizedBox(
    height: 520,
    child: WorkerPage(
      host: 'studio-box',
      id: 'ag-impl',
      view: ThreadViewState(),
      density: Density.reading,
      now: DateTime.utc(2026, 12, 10, 9, 30),
      parkedTranscriptFor: (_, _) => ParkedTranscriptStore.preset(
        status: status,
        snapshot: held ? _threadSnapshot() : null,
        reason: 'The bridge could not be read.',
        readAt: held ? DateTime.utc(2026, 12, 10, 9, 26) : null,
      ),
    ),
  );
}

Map<StateKind, Widget Function()> get _transcriptFixtureStates => {
  StateKind.loading: () => _parkedTranscript(ParkedTranscriptStatus.loading),
  StateKind.empty: () => _parkedTranscript(ParkedTranscriptStatus.empty),
  StateKind.stale: () => _parkedTranscript(ParkedTranscriptStatus.stale),
  StateKind.error: () => _parkedTranscript(ParkedTranscriptStatus.error),
  StateKind.unavailable: () =>
      _parkedTranscript(ParkedTranscriptStatus.unavailable),
  StateKind.unauthorized: () =>
      _parkedTranscript(ParkedTranscriptStatus.unauthorized),
};

/// A transcript in the Reading view (studio-transcripts).
Widget _reading(
  StackSnapshot snapshot, {
  bool running = false,
  FactoryJob? job,
  TranscriptKind kind = TranscriptKind.coding,
  TranscriptLayout? layout,
  String? openStep,
  bool openWork = false,
  TranscriptProgress? progress,
}) => SizedBox(
  height: 700,
  child: Transcript(
    store: readingStore(snapshot),
    view: (ThreadViewState()..transcriptLayout = layout)
      ..revealOpen(openStep == null ? 'none' : stepKey(openStep))
      ..revealOpen(openWork ? workKey('turn:1') : 'none'),
    kind: kind,
    running: running,
    job: job,
    progress: progress,
    onOpenChanges: (_, _) {},
    now: DateTime.utc(2026, 12, 10, 9, 30),
  ),
);

Outgoing _outgoing(String text, {bool steer = false}) =>
    Outgoing(text: text, steer: steer, at: DateTime.utc(2026, 12, 10, 9, 29));

/// A running turn that was steered, with [messages] still on their way.
Widget _sent(TranscriptLayout layout, List<Outgoing> messages) {
  final view = ThreadViewState()..transcriptLayout = layout;
  messages.forEach(view.addOutgoing);
  return SizedBox(
    height: 700,
    child: Transcript(
      store: readingStore(steeredSnapshot()),
      view: view,
      kind: TranscriptKind.chat,
      running: true,
      now: DateTime.utc(2026, 12, 10, 9, 30),
    ),
  );
}

/// [snapshot] with a band carrying the messages [waiting] the agent has not
/// read yet.
StackSnapshot _waitingSnapshot(List<String> waiting) {
  final base = inlineTranscriptSnapshot();
  return StackSnapshot(
    sessionID: base.sessionID,
    rev: base.rev,
    roots: base.roots,
    nodes: [
      ...base.nodes,
      WireNode(
        id: 'band',
        kind: 'band',
        band: WireBand(done: 0, total: 0, waiting: waiting),
      ),
    ],
  );
}

/// A transcript drawing the messages the band says are waiting.
Widget _waiting(
  TranscriptLayout layout,
  StackSnapshot snapshot, {
  bool running = true,
}) {
  final view = ThreadViewState()..transcriptLayout = layout;
  return SizedBox(
    height: 700,
    child: Transcript(
      store: readingStore(snapshot),
      view: view,
      kind: TranscriptKind.chat,
      running: running,
      now: DateTime.utc(2026, 12, 10, 9, 30),
    ),
  );
}

/// Settings › Factory's grants (multi-host factory design H4, H9): the factory
/// work this host's owner grants other homes, per origin and project, in each
/// state a screen shows.
Widget _hostGrants({StateKind? state}) {
  final loading = state == StateKind.loading;
  final error = state == StateKind.error;
  final unavailable = state == StateKind.unavailable;
  final unauthorized = state == StateKind.unauthorized;
  final empty = state == StateKind.empty;
  final noRows = loading || empty || error || unavailable || unauthorized;
  final model = HostGrantsModel.fixture(
    rows: noRows
        ? const []
        : const [
            HostGrantRow(
              id: 'g-1',
              origin: 'home-instance',
              projectID: '/home/u/alpha',
              factoryWorker: true,
              revoked: false,
            ),
            HostGrantRow(
              id: 'g-2',
              origin: 'other-home',
              projectID: '/home/u/alpha',
              factoryWorker: true,
              revoked: true,
            ),
          ],
    loaded: !(loading || error || unavailable || unauthorized),
    unavailable: unavailable,
    error: error ? 'The grants could not be read.' : null,
  );
  return SingleChildScrollView(
    child: SizedBox(
      width: 720,
      child: HostGrantsBlock(model: model, state: state),
    ),
  );
}

/// The Floor's rack with two hosts, one of them unreachable (multi-host
/// factory design H9): the lanes are grouped by host, each group is headed by
/// its host's name, reachability and capacity, and the unreachable host's
/// items wait.
Widget _workLanesByHost({StateKind? state}) {
  FactoryItem placed(String id, String host, String title) =>
      FactoryItem.fromJson({
        ...factoryItem(id: id, title: title, state: 'implementing').toJson(),
        'placement': {
          'instanceId': 'inst-$host',
          'name': host,
          'at': '2026-12-20T09:00:00Z',
        },
      });
  final strix = placed('wo-41', 'strix', 'Strix order');
  final mac = placed('wo-42', 'mac', 'Mac order');
  final model = buildFloorModel(
    items: [(host: 'studio-box', item: strix), (host: 'studio-box', item: mac)],
    independentAgents: const [],
    hosts: [
      HostCapacity(
        host: 'studio-box',
        reach: HostReach.live,
        lastContact: shellNow,
        threads: 2,
        needsYou: 0,
      ),
      HostCapacity(
        host: 'strix',
        reach: HostReach.live,
        lastContact: shellNow,
        threads: 1,
        needsYou: 0,
      ),
      HostCapacity(
        host: 'mac',
        reach: HostReach.unreachable,
        lastContact: shellNow,
        threads: 1,
        needsYou: 0,
      ),
    ],
    needsYouCount: 0,
    readyPullCount: 0,
    queueRows: [
      QueueRow(
        entry: contract.FactoryQueueEntry.fromJson({
          'itemId': 'wo-41',
          'rank': 'a0',
          'lane': true,
        }),
        item: strix,
        on: const [],
      ),
      QueueRow(
        entry: contract.FactoryQueueEntry.fromJson({
          'itemId': 'wo-42',
          'rank': 'a1',
          'lane': false,
          'waiting': 'unreachable',
          'hostReach': {'host': 'mac', 'since': '2026-12-20T11:00:00Z'},
        }),
        item: mac,
        on: const [],
      ),
    ],
    lanes: 3,
    held: 1,
    queueHost: 'studio-box',
    hostLanes: const {'strix': 1, 'mac': 2},
    hostCapacities: [
      contract.FactoryHostCapacity.fromJson({
        'host': 'strix',
        'instanceId': 'inst-strix',
        'slotLimit': 4,
        'freeSlots': 2,
        'freeDisk': 12 * 1024 * 1024 * 1024,
        'diskKnown': true,
        'memoryAvailable': 8 * 1024 * 1024 * 1024,
        'observedAt': '2026-12-20T10:00:00Z',
      }),
    ],
    statuses: {
      ('studio-box', 'wo-42'): contract.FactoryItemStatus.fromJson({
        'itemId': 'wo-42',
        'waitingOn': 'unreachable',
        'waitingSince': '2026-12-20T11:00:00Z',
        'retryNeedsRounds': false,
        'unpushed': 0,
        'unpushedKnown': false,
        'observedAt': '2026-12-20T11:00:00Z',
        'hostReach': {'host': 'mac', 'since': '2026-12-20T11:00:00Z'},
      }),
    },
    now: shellNow,
  );
  return _workList(model, state: state);
}

/// The edges sheet's fixture: a draft setting its needs among the other orders
/// of its repository (queue spec §5.1). It is wrapped in the vertical scroll
/// the sheet's frame gives every body, so the fixture is sized as it is shown.
Widget _edgesSheet({StateKind? state}) => SingleChildScrollView(
  padding: const EdgeInsets.all(Space.s16),
  child: EdgesSheet(
    subject: const EdgesSubject(
      id: 'wo-12',
      title: 'Factory floor DAG & conduits',
      needs: ['wo-15'],
    ),
    candidates: const [
      EdgeCandidate(id: 'wo-15', title: 'Prioritize intake queue labels'),
      EdgeCandidate(id: 'wo-13', title: 'Telemetry host reachability chips'),
      EdgeCandidate(id: 'wo-14', title: 'Worker rack TUI attach handoff'),
    ],
    onSave: (edges) async => null,
    state: state,
    stateDetail: switch (state) {
      StateKind.error => 'The other orders could not be read.',
      StateKind.unavailable => 'studio-box',
      StateKind.unauthorized => 'studio-box',
      _ => null,
    },
    staleAge: state == StateKind.stale ? '3m' : null,
    onRetry: () {},
  ),
);

/// The merge confirmation's fixture: the question a reviewed item's merge asks
/// while its own run is still in a turn (factory reliability, finding 3), with
/// stopping the run offered first.
Widget _mergeRunSheet() =>
    mergeRunSheet(number: 412, base: 'main', onStop: () {}, onKeepGoing: () {});

/// The approve-together sheet's fixture: one submission of two drafts and one
/// draft made alone (queue spec §5.3, §5.4).
Widget _approveTogetherSheet({StateKind? state}) => SingleChildScrollView(
  padding: const EdgeInsets.all(Space.s16),
  child: ApproveTogetherSheet(
    drafts: const [
      ApproveDraft(
        id: 'wo-12',
        title: 'Factory floor DAG & conduits',
        needs: ['Prioritize intake queue labels'],
        submission: ApproveSubmission(
          id: 'sub-1',
          title: 'Reliable capture',
          position: 1,
          size: 3,
        ),
        priority: PriorityInfo(
          own: FactoryPriority.urgent,
          effective: FactoryPriority.urgent,
        ),
      ),
      ApproveDraft(
        id: 'wo-13',
        title: 'Telemetry host reachability chips',
        submission: ApproveSubmission(
          id: 'sub-1',
          title: 'Reliable capture',
          position: 2,
          size: 3,
        ),
        priority: PriorityInfo(
          own: FactoryPriority.normal,
          effective: FactoryPriority.high,
          inheritedFrom: 'wo-12',
          inheritedFromTitle: 'Factory floor DAG & conduits',
        ),
      ),
      ApproveDraft(
        id: 'wo-14',
        title: 'Worker rack TUI attach handoff',
        notAlongside: ['Factory floor DAG & conduits'],
        priority: PriorityInfo(
          own: FactoryPriority.low,
          effective: FactoryPriority.low,
        ),
      ),
    ],
    approve: (ids) async* {
      for (final id in ids) {
        yield ProgrammeStep(itemID: id, state: ProgrammeStepState.approved);
      }
    },
    onEditEdges: (id) async => null,
    onSetSubmissionPriority: (ids, priority) async => null,
    state: state,
    stateDetail: switch (state) {
      StateKind.error => 'The drafts could not be read.',
      StateKind.unavailable => 'studio-box',
      StateKind.unauthorized => 'studio-box',
      _ => null,
    },
    staleAge: state == StateKind.stale ? '3m' : null,
    onRetry: () {},
  ),
);

/// The Recall panel's fixture source: none of these run, because every case
/// seeds the panel's own view state instead of calling a bridge.
final _recallSource = RecallSource(
  search: (query, cursor) async => const contract.RecallResponse(total: 0),
  inspect: (ref, loadMore) async => contract.RecallContextResponse(ref: ref),
  quote: (refs, existing) async => contract.RecallQuoteResponse(text: existing),
);

contract.RecallRef _recallRef(int turnSeq) => contract.RecallRef(
  sessionID: 's-1',
  generationID: 'g-1',
  generationSeq: 2,
  turnSeq: turnSeq,
  role: 'user',
  createdAt: '2026-12-21T10:00:00Z',
  title: 'Daemon reconnect decision',
);

contract.RecallHit _recallHit(int turnSeq, String match) => contract.RecallHit(
  ref: _recallRef(turnSeq),
  snippet: contract.RecallSnippet(
    before: 'we ',
    match: match,
    after: ' again',
    omittedBefore: true,
    omittedAfter: true,
  ),
  score: 1,
);

contract.RecallContextResponse _recallContext() =>
    contract.RecallContextResponse(
      ref: _recallRef(3),
      turns: [
        contract.RecallTurn(ref: _recallRef(2), content: 'before the phrase'),
        contract.RecallTurn(
          ref: _recallRef(3),
          content: 'the matching turn',
          matched: true,
        ),
        contract.RecallTurn(ref: _recallRef(4), content: 'after the phrase'),
      ],
      moreBefore: true,
      moreAfter: true,
    );

Widget _recall({
  StateKind? state,
  String query = '',
  List<contract.RecallHit> hits = const [],
  List<String> unavailable = const [],
  String? nextCursor,
  bool loading = false,
  String? failure,
  contract.RecallContextResponse? inspection,
  String? quoteFailure,
}) => RecallPanel(
  source: _recallSource,
  draft: () => 'prior text',
  onQuote: (_) {},
  fixture: RecallFixture(
    query: query,
    hits: hits,
    unavailable: unavailable,
    nextCursor: nextCursor,
    loading: loading,
    failure: failure,
    inspection: inspection,
    quoteFailure: quoteFailure,
  ),
  state: state,
  now: DateTime.utc(2026, 12, 21, 10, 5),
);

Map<StateKind, Widget Function()> _recallStates() => {
  for (final kind in requiredStates) kind: () => _recall(state: kind),
};

/// One eligible project Recall turn.
RecallRef _projectRecallRef(int turnSeq) => RecallRef(
  sessionID: 's-1',
  generationID: 'g-1',
  generationSeq: 2,
  turnSeq: turnSeq,
  role: 'user',
  createdAt: '2026-12-21T10:00:00Z',
  title: 'Daemon reconnect decision',
);

RecallHit _projectRecallHit(int turnSeq, String match) => RecallHit(
  ref: _projectRecallRef(turnSeq),
  snippet: RecallSnippet(
    before: 'we ',
    match: match,
    after: ' again',
    omittedBefore: true,
    omittedAfter: true,
  ),
  score: 1,
);

RecallContextResponse _projectRecallContext() => RecallContextResponse(
  ref: _projectRecallRef(3),
  turns: [
    RecallTurn(ref: _projectRecallRef(2), content: 'before the phrase'),
    RecallTurn(
      ref: _projectRecallRef(3),
      content: 'the matching turn',
      matched: true,
    ),
    RecallTurn(ref: _projectRecallRef(4), content: 'after the phrase'),
  ],
  moreBefore: true,
  moreAfter: true,
);

Widget _projectRecall({
  StateKind? state,
  String submitted = '',
  List<RecallHit> hits = const [],
  List<String> unavailable = const [],
  String? nextCursor,
  bool searched = false,
  bool loadingInitial = false,
  bool loadingPage = false,
  bool loadingDetail = false,
  String? searchFailure,
  String? pageFailure,
  RecallContextResponse? detail,
  RecallRef? detailRef,
  String? detailFailure,
  bool sourceUnavailable = false,
  bool accessDenied = false,
  bool featureUnavailable = false,
  bool disconnected = false,
}) => ProjectRecallView(
  model: ProjectRecallModel.fixture(
    project: '/home/u/alpha',
    seed: ProjectRecallSeed(
      submitted: submitted,
      hits: hits,
      unavailable: unavailable,
      nextCursor: nextCursor,
      searched: searched,
      loadingInitial: loadingInitial,
      loadingPage: loadingPage,
      loadingDetail: loadingDetail,
      searchFailure: searchFailure,
      pageFailure: pageFailure,
      detail: detail,
      detailRef: detailRef,
      detailFailure: detailFailure,
      sourceUnavailable: sourceUnavailable,
      accessDenied: accessDenied,
      featureUnavailable: featureUnavailable,
      disconnected: disconnected,
    ),
  ),
  hostLabel: 'local',
  projectLabel: 'alpha',
  state: state,
  now: DateTime.utc(2026, 12, 21, 10, 5),
);

Map<StateKind, Widget Function()> _projectRecallStates() => {
  for (final kind in requiredStates) kind: () => _projectRecall(state: kind),
};

/// One inspectable friction example selector.
FrictionRef _projectFrictionRef({String session = 's-1'}) => FrictionRef(
  sessionID: session,
  revision: 'rev-1',
  signal: 'tool_call_parse_failure',
  index: 0,
  scope: 'local\n/home/u/alpha',
);

FrictionReview _projectFrictionReview({
  int sampled = 12,
  int parseCovered = 12,
  int parseAffected = 2,
  int parseOccurrences = 5,
  int limitCovered = 12,
  int limitAffected = 0,
}) => FrictionReview(
  reviewedAt: '2026-12-23T10:00:00Z',
  sampled: sampled,
  buckets: [
    FrictionBucket(
      signal: 'tool_call_parse_failure',
      covered: parseCovered,
      affected: parseAffected,
      occurrences: parseOccurrences,
      examples: parseAffected >= 2
          ? [
              _projectFrictionRef(session: 's-1'),
              if (parseAffected >= 3) _projectFrictionRef(session: 's-2'),
            ]
          : const [],
    ),
    FrictionBucket(
      signal: 'tool_call_output_limit',
      covered: limitCovered,
      affected: limitAffected,
      occurrences: limitAffected > 0 ? 3 : 0,
      examples: const [],
    ),
  ],
);

FrictionExcerpt _projectFrictionExcerpt() => const FrictionExcerpt(
  available: true,
  sessionID: 's-1',
  reportedAt: '2026-12-23T09:30:00Z',
  signal: 'tool_call_parse_failure',
  count: 3,
  detail: 'tool-call parse failure',
);

Widget _projectFriction({
  StateKind? state,
  FrictionReview? review,
  bool started = true,
  bool loadingReview = false,
  String? reviewFailure,
  bool accessDenied = false,
  bool featureUnavailable = false,
  bool disconnected = false,
  FrictionExcerpt? detail,
  FrictionRef? detailRef,
  bool loadingDetail = false,
  String? detailFailure,
  bool sourceUnavailable = false,
}) => ProjectFrictionView(
  model: ProjectFrictionModel.fixture(
    project: '/home/u/alpha',
    seed: ProjectFrictionSeed(
      review: review,
      started: started,
      loadingReview: loadingReview,
      reviewFailure: reviewFailure,
      accessDenied: accessDenied,
      featureUnavailable: featureUnavailable,
      disconnected: disconnected,
      detail: detail,
      detailRef: detailRef,
      loadingDetail: loadingDetail,
      detailFailure: detailFailure,
      sourceUnavailable: sourceUnavailable,
    ),
  ),
  hostLabel: 'local',
  projectLabel: 'alpha',
  state: state,
);

Map<StateKind, Widget Function()> _projectFrictionStates() => {
  for (final kind in requiredStates) kind: () => _projectFriction(state: kind),
};

/// The change-models sheet as a person opens it (factory-model-routes): the
/// routes the floor's orders run on now, three of them in flight, and the
/// primary action disabled because no role has moved yet.
Widget _changeModelsSheet({StateKind? state}) => SingleChildScrollView(
  padding: const EdgeInsets.all(Space.s16),
  child: RouteChangeSheet(
    current: const {
      RouteRole.implementer: RouteSpec(model: 'local/qwen3-coder'),
      RouteRole.reviewer: RouteSpec(
        model: 'local/qwen3-small',
        thinking: 'high',
      ),
      RouteRole.followUpReviewer: RouteSpec(),
    },
    itemCount: 3,
    models: const [
      ModelChoice(
        ref: 'local/qwen3-coder',
        provider: 'local',
        model: 'qwen3-coder',
        contextWindow: 131072,
      ),
      ModelChoice(
        ref: 'local/qwen3-small',
        provider: 'local',
        model: 'qwen3-small',
        contextWindow: 32768,
      ),
    ],
    onSubmit: (roles) async => _routeChangeReport(),
    state: state,
  ),
);

/// The same sheet once the change answered: three work items moved and one
/// refused, in the bridge's own words.
Widget _changeModelsResult({StateKind? state}) => SingleChildScrollView(
  padding: const EdgeInsets.all(Space.s16),
  child: RouteChangeSheet(
    current: const {
      RouteRole.implementer: RouteSpec(model: 'local/qwen3-coder'),
      RouteRole.reviewer: RouteSpec(model: 'local/qwen3-small'),
      RouteRole.followUpReviewer: RouteSpec(),
    },
    itemCount: 4,
    models: const [],
    onSubmit: (roles) async => _routeChangeReport(),
    report: _routeChangeReport(),
    state: state,
  ),
);

/// What a bulk model change answered: three items moved, one refused on its
/// own with the sentence the bridge gives an unsettled step.
RouteChangeReport _routeChangeReport() => const RouteChangeReport(
  changed: 3,
  unchanged: 0,
  skipped: 0,
  refused: 1,
  refusals: [
    RouteChangeRefusal(
      itemID: 'wo-17',
      reason:
          'the implement step effect-9 is uncertain, so its outcome is not '
          'settled; check the item again before you retry it',
    ),
  ],
);

/// Opens the first menu anchor below it once the first frame is drawn, so a
/// case shows a popover open on the real screen, under the real control that
/// opens it. A popover drawn alone cannot show where it lands or what is
/// behind it.
class _OpenInference extends StatefulWidget {
  const _OpenInference({required this.child});

  final Widget child;

  @override
  State<_OpenInference> createState() => _OpenInferenceState();
}

class _OpenInferenceState extends State<_OpenInference> {
  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      void visit(Element element) {
        if (element.widget is GaugeButton) {
          (element.widget as GaugeButton).onTap?.call();
          return;
        }
        element.visitChildren(visit);
      }

      context.visitChildElements(visit);
    });
  }

  @override
  Widget build(BuildContext context) => widget.child;
}

Widget _overviewAt(ItemOverviewStatus status) => overviewScreen(
  OverviewStage.review,
  overview: overviewView(OverviewStage.review, status: status),
);

/// The sign-in sheet's frame for a fixture: what the route draws, over a
/// plain surface.
Widget _signInFrame({
  required SubscriptionSignInModel signIn,
  ProbeAnswer? fixedProbe,
  bool fixedProbing = false,
}) {
  final model = ConnectionsModel.fixture();
  return LinkOpener(
    open: (_) {},
    child: Center(
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: Layout.reading),
        child: Builder(
          builder: (context) => Surface(
            level: SurfaceLevel.card,
            padding: EdgeInsets.zero,
            child: buildSubscriptionSignInSheet(
              context,
              model: model,
              signIn: signIn,
              name: 'openai-codex',
              host: '127.0.0.1',
              fixedProbe: fixedProbe,
              fixedProbing: fixedProbing,
            ),
          ),
        ),
      ),
    ),
  );
}

final _signInNow = DateTime.utc(2026, 12, 26, 10);

SubscriptionSignInModel _waitingSignIn() => SubscriptionSignInModel.fixture(
  signIn: ProviderSignIn(
    state: 'waiting',
    url: 'https://auth.openai.com/codex/device',
    code: 'WXKT-4R9QZ',
    expiresAt: _signInNow
        .add(const Duration(minutes: 14, seconds: 32))
        .toIso8601String(),
    kept: 'file',
  ),
  now: () => _signInNow,
);

Widget _signInWaiting() => _signInFrame(signIn: _waitingSignIn());

Widget _signInSignedIn() => _signInFrame(
  signIn: SubscriptionSignInModel.fixture(
    signIn: const ProviderSignIn(state: 'in', kept: 'file', plan: 'plus'),
    now: () => _signInNow,
  ),
  fixedProbe: const ProbeAnswer(
    models: [
      ('gpt-6-astra', null),
      ('gpt-5.6-sol', null),
      ('gpt-5.6-terra', null),
      ('gpt-5.6-luna', null),
      ('gpt-5.6-nova', null),
      ('gpt-5.6-vega', null),
    ],
  ),
);

Widget _signInReadingModels() => _signInFrame(
  signIn: SubscriptionSignInModel.fixture(
    signIn: const ProviderSignIn(state: 'in', kept: 'file', plan: 'plus'),
    now: () => _signInNow,
  ),
  fixedProbing: true,
);

Widget _signInFailed(String reason, String message) => _signInFrame(
  signIn: SubscriptionSignInModel.fixture(
    signIn: ProviderSignIn(
      state: 'failed',
      reason: reason,
      message: message,
      kept: 'file',
    ),
    now: () => _signInNow,
  ),
);

Widget _signInRanOut() => _signInFailed('expired', 'The sign-in code ran out');

Widget _signInRefused() =>
    _signInFailed('refused', 'ChatGPT refused the sign-in');

Widget _signInUnavailable() =>
    _signInFailed('unavailable', 'ChatGPT did not offer a sign-in code');

Widget _signInOffline() => _signInFrame(
  signIn: SubscriptionSignInModel.fixture(
    failure: 'The Studio could not reach the daemon.',
    now: () => _signInNow,
  ),
);

/// The owner's folder-trust review with two executable hooks, or with none.
Widget _folderTrustScreen({StateKind? state, bool noCommands = false}) {
  final hooks = noCommands
      ? const <HookInfo>[]
      : [
          _hookInfoFixture(
            source: 'project',
            id: 'fmt',
            name: 'Format Go files',
            state: 'needs_approval',
            fingerprint: 'hfp-1',
            command: '.marshal/hooks/fmt.sh',
          ),
          _hookInfoFixture(
            source: 'project',
            id: 'lint',
            name: 'Lint changed files',
            state: 'needs_approval',
            fingerprint: 'hfp-2',
            command: '.marshal/hooks/lint.sh',
            event: 'post_tool_use',
          ),
        ];
  // The bridge's review shape: files carry `kind` and `sha256`, and the
  // executable hooks ride in the same payload the model derives them from.
  final review = {
    'project': '/home/u/alpha',
    'daemon': 'unix:/home/u/.local/share/marshal/daemon/daemon.sock',
    'state': 'untrusted',
    'hasConfig': true,
    'needsReview': true,
    'fingerprint': 'a1b2c3d4e5f6a7b8',
    'files': [
      {'path': 'AGENTS.md', 'kind': 'config', 'sha256': '1111aaaa2222bbbb'},
      {
        'path': '.marshal/config.toml',
        'kind': 'config',
        'sha256': '3333cccc4444dddd',
      },
    ],
    'hooks': [for (final hook in hooks) hook.toJson()],
  };
  final model = ProjectModel.fixture(
    root: '/home/u/alpha',
    name: 'alpha',
    now: () => shellNow,
    health: ProjectHealthView(
      gateRunnable: 'yes',
      mirrors: const [
        ProjectMirror(
          repoID: 'repo-1',
          present: true,
          ageSeconds: 480,
          head: 'abc1234',
        ),
      ],
      orphans: const [],
      trust: 'untrusted',
      verifyBuild: 'go build ./...',
      verifyTest: 'go test ./...',
    ),
    trustReview: review,
    trustError: state == StateKind.error
        ? 'The review could not be read.'
        : null,
  );
  return SingleChildScrollView(
    padding: const EdgeInsets.all(Layout.pageSide),
    child: HealthTab(model: model, state: state, now: shellNow),
  );
}

Map<String, dynamic> _hookInfoJson({
  String source = 'project',
  String id = 'fmt',
  String name = 'Format Go files',
  String state = 'enabled',
  String event = 'post_tool_use',
  String command = '.marshal/hooks/fmt.sh',
  String? fingerprint,
  Map<String, dynamic>? previous,
  String? scriptDiff,
  String? scriptDigest,
  String approval = 'approved',
}) => {
  'source': source,
  'id': id,
  'state': state,
  'reason': state == 'changed' ? 'The command changed since approval' : '',
  'preferenceSource': source,
  'approval': approval,
  'fingerprint': fingerprint ?? 'fp-$id',
  'sourceFile': source == 'project' ? '.marshal/config.toml' : 'config.toml',
  'scriptPath': command.endsWith('.sh') ? command : '',
  'scriptDigest': scriptDigest ?? 'digest-$id',
  'scriptDiff': scriptDiff,
  'category': 'automation',
  'behaviour': 'automation',
  'trigger': 'After a tool succeeds',
  'silence': 'When the event does not match',
  'sideEffects': 'Runs a repository script',
  'workingDirectory': '/home/u/alpha',
  'compatibility': '',
  'configured': true,
  'effective': state == 'enabled',
  'default': source == 'builtin',
  'canRun': true,
  'canWrite': source == 'project',
  'limit': 1,
  'settings': source == 'builtin' ? ['enabled'] : <String>[],
  'definition': {
    'id': id,
    'name': name,
    'event': event,
    'matcher': 'file.edit|file.write',
    'command': command,
    'dataAccess': 'summary',
    'onError': 'warn',
    'timeoutMs': 3000,
    'enabled': true,
  },
  'previous': ?previous,
};

HookInfo _hookInfoFixture({
  String source = 'project',
  String id = 'fmt',
  String name = 'Format Go files',
  String state = 'enabled',
  String event = 'post_tool_use',
  String command = '.marshal/hooks/fmt.sh',
  String? fingerprint,
  Map<String, dynamic>? previous,
  String? scriptDiff,
  String? scriptDigest,
  String approval = 'approved',
}) => HookInfo.fromJson(
  _hookInfoJson(
    source: source,
    id: id,
    name: name,
    state: state,
    event: event,
    command: command,
    fingerprint: fingerprint,
    previous: previous,
    scriptDiff: scriptDiff,
    scriptDigest: scriptDigest,
    approval: approval,
  ),
);

HooksReply _hooksListingFixture({
  List<HookInfo>? items,
  String visibility = 'normal',
}) => HooksReply.fromJson({
  'revision': 'r-fixture',
  'visibility': visibility,
  'enabled': true,
  'maxContinuations': 1,
  'items': [for (final hook in items ?? const <HookInfo>[]) hook.toJson()],
});

/// An activity reply as the host shapes it: retained activity and, only when
/// a turn id was named, the blocked completion for that turn.
HooksReply _hooksActivityFixture({
  Map<String, dynamic>? blocked,
  String visibility = 'normal',
}) => HooksReply.fromJson({
  'revision': 'r-fixture',
  'visibility': visibility,
  'enabled': true,
  'maxContinuations': 1,
  'activity': <Object?>[],
  'totals': {
    'count': 0,
    'failures': 0,
    'timeouts': 0,
    'subsequentlyVerified': 0,
  },
  'blockedCompletion': ?blocked,
});

Widget _hooksScreen({StateKind? state, bool blocked = false}) {
  final baseItems = [
    _hookInfoFixture(
      source: 'project',
      id: 'lint',
      name: 'Lint changed files',
      state: 'changed',
      fingerprint: 'fp-lint-new',
      approval: 'needs review',
      command: '.marshal/hooks/lint.sh',
      previous: {
        'id': 'lint',
        'name': 'Lint changed files',
        'event': 'post_tool_use',
        'matcher': 'file.edit|file.write',
        'command': '.marshal/hooks/lint-old.sh',
        'dataAccess': 'summary',
        'onError': 'warn',
        'timeoutMs': 3000,
      },
      scriptDiff:
          '--- a/.marshal/hooks/lint.sh\n'
          '+++ b/.marshal/hooks/lint.sh\n'
          '@@ -1,2 +1,3 @@\n'
          ' #!/bin/sh\n'
          '-gofmt -w .\n'
          '+gofmt -w . && go vet ./...\n',
    ),
    _hookInfoFixture(
      source: 'builtin',
      id: 'verification-reminder',
      name: 'Verification reminder',
      state: 'enabled',
      event: 'turn_end',
      command: '',
      approval: 'built in',
    ),
    _hookInfoFixture(
      source: 'global',
      id: 'notify',
      name: 'Notify desktop',
      state: 'disabled',
      event: 'turn_end',
      command: '/usr/local/bin/notify.sh',
    ),
    _hookInfoFixture(
      source: 'project',
      id: 'fmt',
      name: 'Format Go files',
      state: 'enabled',
      command: '.marshal/hooks/fmt.sh',
    ),
  ];
  final blockedJson = blocked
      ? {
          'turnId': 'turn-4',
          'cause': 'project:lint timed out',
          'draft': 'I changed the parser and updated the tests.',
          'freshness': 'changed',
          'failed': [
            {'source': 'project', 'id': 'lint', 'fingerprint': 'fp-lint-new'},
          ],
          'preservedChanges': ['internal/parser.go', 'internal/parser_test.go'],
          'changesKnown': true,
          'canRetry': true,
        }
      : null;
  late HooksModel model;
  switch (state) {
    case StateKind.loading:
      model = HooksModel.fixture(busy: true);
    case StateKind.empty:
      model = HooksModel.fixture(listing: _hooksListingFixture(items: []));
    case StateKind.stale:
      model = HooksModel.fixture(
        listing: _hooksListingFixture(items: baseItems),
        result: blockedJson == null
            ? null
            : _hooksActivityFixture(blocked: blockedJson),
        stale: true,
        error: 'hook configuration changed since it was read',
      );
    case StateKind.error:
      model = HooksModel.fixture(error: 'The hooks could not be read.');
    case StateKind.unavailable:
      model = HooksModel.fixture(
        unavailable: true,
        error: 'a containerized agent cannot manage hooks',
      );
    case StateKind.unauthorized:
      model = HooksModel.fixture(
        error: 'signed out',
        errorCode: 'unauthorized',
      );
    case StateKind.planned:
      model = HooksModel.fixture(
        listing: _hooksListingFixture(items: baseItems),
        result: blockedJson == null
            ? null
            : _hooksActivityFixture(blocked: blockedJson),
      );
    case null:
      model = HooksModel.fixture(
        listing: _hooksListingFixture(items: baseItems),
        result: blockedJson == null
            ? null
            : _hooksActivityFixture(blocked: blockedJson),
      );
  }
  return HooksPane(model: model);
}

/// A thread whose header carries the Hooks action and its review count.
Widget _threadHooksHeaderScreen({StateKind? state}) => _threadScreen(
  state: state,
  hooks: HooksModel.fixture(
    listing: _hooksListingFixture(
      items: [
        _hookInfoFixture(
          source: 'project',
          id: 'lint',
          name: 'Lint changed files',
          state: 'needs_approval',
          approval: 'needs review',
          fingerprint: 'fp-lint',
          command: '.marshal/hooks/lint.sh',
        ),
      ],
    ),
  ),
);

Widget _hookEvidenceScreen({StateKind? state}) {
  final turn = WireNode.fromJson({
    'id': 'turn-3',
    'kind': 'turn',
    'children': ['m-1'],
    'hookEvidence': {
      'summary': 'failed',
      'freshness': 'stale',
      'changesKnown': true,
      'changesSince': ['internal/parser.go'],
      'checks': [
        {
          'tool': 'shell.run',
          'identity': 'go-test-parser',
          'displayCommand': 'go test ./internal/parser',
          'directory': '/home/u/alpha',
          'outcome': 'failed',
          'step': 4,
          'durationMs': 1820,
          'exitCode': 1,
          'superseded': false,
          'pathsKnown': true,
          'paths': ['internal/parser.go'],
        },
        {
          'tool': 'shell.run',
          'identity': 'go-test-other',
          'displayCommand': 'go test ./internal/util',
          'directory': '/home/u/alpha',
          'outcome': 'passed',
          'step': 5,
          'durationMs': 640,
          'exitCode': 0,
          'superseded': false,
          'pathsKnown': true,
        },
        {
          'tool': 'test.run',
          'identity': 'go-test-incomplete',
          'displayCommand': 'go test ./internal/acp',
          'outcome': 'cancelled',
          'step': 6,
          'durationMs': null,
          'exitCode': null,
          'superseded': false,
          'pathsKnown': false,
        },
      ],
    },
    'hookActivity': [
      {
        'turnId': 'turn-3',
        'id': 'verification-reminder',
        'source': 'builtin',
        'event': 'turn_end',
        'time': '2026-11-17T04:10:00Z',
        'category': 'warn',
        'reason': 'No check followed the last edit.',
        'intervention': true,
        'step': 7,
        'durationMs': 2,
        'used': 1,
        'limit': 1,
      },
      {
        'turnId': 'turn-3',
        'id': 'fmt',
        'source': 'project',
        'event': 'post_tool_use',
        'time': '2026-11-17T04:10:02Z',
        'category': 'pass',
        'reason': 'Formatted internal/parser.go',
        'intervention': false,
        'step': 2,
        'durationMs': 34,
        'used': 0,
        'limit': 1,
      },
    ],
    'blockedCompletion': {
      'turnId': 'turn-3',
      'cause': 'project:lint timed out',
      'draft': 'I changed the parser and updated the tests.',
      'freshness': 'changed',
      'failed': [
        {'source': 'project', 'id': 'lint', 'fingerprint': 'fp-lint'},
      ],
      'preservedChanges': ['internal/parser.go'],
      'changesKnown': true,
      'canRetry': true,
    },
  });
  if (state != null && state != StateKind.planned) {
    final Widget message = switch (state) {
      StateKind.loading => const StateMessage.loading(lines: 3),
      StateKind.empty => const StateMessage.empty(
        message: 'Nothing has been recorded for this turn yet.',
      ),
      StateKind.stale => StateMessage.stale(age: '4m'),
      StateKind.error => StateMessage.error(
        message: 'The turn could not be read.',
        retry: StateAction('Try again', onTap: () {}),
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: 'local',
        lastSeen: '4m',
      ),
      StateKind.unauthorized => const StateMessage.unauthorized(),
      StateKind.planned => const StateMessage.planned(
        name: 'Hook evidence',
        note: 'Not built yet',
      ),
    };
    return Padding(
      padding: const EdgeInsets.all(Space.s16),
      child: Align(alignment: Alignment.topLeft, child: message),
    );
  }
  final model = HooksModel.fixture(
    listing: _hooksListingFixture(
      items: [
        _hookInfoFixture(
          source: 'project',
          id: 'lint',
          name: 'Lint changed files',
          state: 'changed',
          approval: 'needs review',
        ),
      ],
    ),
  );
  return SingleChildScrollView(
    padding: const EdgeInsets.all(Space.s16),
    child: Align(
      alignment: Alignment.topLeft,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: Layout.reading),
        child: HookTurn(turn: turn, hooks: model),
      ),
    ),
  );
}
