import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'agent_options_model.dart';
import 'backlog_picker_model.dart';
import 'backlog_picks.dart';
import 'agent_accounts_model.dart' show readSendingLimit;
import 'composer_model.dart';
import 'fleet_store.dart' show FleetStore;
import 'marshal_return.dart';
import 'marshal_watch_model.dart';
import 'nav_model.dart' show projectName;
import 'watch_box_model.dart';
import 'request_id.dart';
import 'session_access_model.dart';
import 'stack_store.dart';
import 'talk_start_model.dart';
import 'talk_permission.dart';
import 'thread_drafts.dart';
import 'thread_paper.dart';
import 'thread_press.dart';
import 'thread_progress.dart';
import 'thread_view_state.dart';
import 'threads_model.dart';

/// Everything the Marshal page talks through, kept for the life of the
/// window: the threads, the box of a thread not started, and the box and
/// transcript of each one that is.
class TalkDesk extends ChangeNotifier {
  TalkDesk({
    required this.store,
    required BridgeClient Function(String host) clientFor,
    ThreadsModel? threads,
    StackCache? stacks,
    this._pick,
    this.readPreference,
    this.writePreference,
  }) : _clientFor = clientFor,
       stacks = stacks ?? StackCache(),
       threads = threads ?? ThreadsModel.forFleet(store, clientFor);

  static const _draftKey = 'talk-draft';

  final FleetStore store;
  final BridgeClient Function(String host) _clientFor;
  final Future<({String name, Uint8List bytes})?> Function()? _pick;
  final String? Function(String key)? readPreference;
  final void Function(String key, String value)? writePreference;
  final ThreadsModel threads;

  /// What the Marshal page opens on (marshal-page P1 to P4).
  late final MarshalReturn returning = MarshalReturn(
    threads: threads,
    now: () => store.now,
    read: readPreference,
    write: writePreference,
  );

  /// Told the thread the first message made.
  void Function(String host, Thread thread)? onStarted;

  final _watches = <String, MarshalWatch>{};
  final _earlier = <String, List<CoordinatorTask>>{};
  final _watchAsked = <String, int>{};
  final _watchBoxes = <String, WatchBoxModel>{};
  final _boxWatches = <String, MarshalWatchModel>{};

  final _papers = <String, ThreadPaper>{};
  final _presses = <String, ThreadPress>{};
  final _progress = <String, ThreadProgressModel>{};
  final _permissions = <String, TalkPermission>{};

  /// The question of the thread not started.
  late final TalkPermission startPermission = TalkPermission(_allowProject);

  /// The question of one thread. It outlives the page.
  TalkPermission permissionFor(String host, String threadId) =>
      _permissions['$host/$threadId'] ??= TalkPermission(_allowProject);

  Future<void> _allowProject(String host, String root) =>
      _clientFor(host)
          .allowExternalAgents(ExternalAgentsAllow(root: root, allowed: true));

  /// Sends a thread's failed message again, asking for a permission first when the host
  /// needs one. Throws a [TalkRefusal] in words.
  Future<void> resend(String host, String threadId) async {
    final permission = permissionFor(host, threadId);
    try {
      await permission.guard(host, () => threads.resend(host, threadId));
    } on TalkRefusal {
      rethrow;
    } catch (error) {
      throw TalkRefusal(talkFailureWords(error));
    }
  }

  TalkStartModel? _start;
  ThreadViewState? _draft;
  ComposerModel? _blank;
  bool _disposed = false;

  /// What Marshal watches on [host], read again when the host says it
  /// changed; null until a daemon that can watch has answered.
  MarshalWatch? watch(String host) {
    _readWatch(host);
    return _watches[host];
  }

  /// The Factory watch box of [host], one for each host, disposed with the
  /// desk. Its watch is read once here and again whenever the host says it
  /// changed.
  WatchBoxModel watchBox(String host) {
    final existing = _watchBoxes[host];
    if (existing != null) return existing;
    final client = _clientFor(host);
    final watch = MarshalWatchModel(
      host: host,
      routes: MarshalWatchRoutes.forClient(client),
      fleet: store,
      read: readPreference,
      save: writePreference,
      now: () => store.now,
    );
    _boxWatches[host] = watch;
    unawaited(watch.refresh());
    return _watchBoxes[host] = WatchBoxModel(
      watch: watch,
      prompt: client.prompt,
      steer: client.steer,
      read: readPreference,
      write: writePreference,
    );
  }

  /// The read-only conversations [host] held before threads.
  List<CoordinatorTask> earlier(String host) {
    _readWatch(host);
    return _earlier[host] ?? const [];
  }

  void _readWatch(String host) {
    final version = store.marshalWatchVersion(host);
    if (_watchAsked[host] == version) return;
    _watchAsked[host] = version;
    final client = _clientFor(host);
    unawaited(() async {
      try {
        final watch = await client.marshalWatch();
        if (_disposed) return;
        _watches[host] = watch;
        notifyListeners();
      } catch (_) {
        // A daemon that cannot watch leaves the card on its plain line.
      }
      try {
        final list = await client.coordinatorTasks();
        if (_disposed) return;
        _earlier[host] = [
          for (final task in list.tasks)
            if (!(task.primary ?? false)) task,
        ];
        notifyListeners();
      } catch (_) {
        // No earlier conversations to offer.
      }
    }());
  }

  /// Every project of every host, and any project on each.
  List<TalkPlace> get places {
    final hosts = store.hosts;
    return [
      for (final host in hosts) ...[
        TalkPlace(
          host: host.name,
          name: hosts.length > 1
              ? 'Any project on ${host.name}'
              : 'Any project',
        ),
        for (final project in store.projects(host: host.name))
          if (SessionAccessModel.factoryId(project) case final id?)
            TalkPlace(
              host: host.name,
              root: project.root,
              projectId: id,
              name: hosts.length > 1
                  ? '${projectName(project.root)} on ${host.name}'
                  : projectName(project.root),
            ),
      ],
    ];
  }

  TalkRoutes _routes(String host) {
    final client = _clientFor(host);
    return TalkRoutes(
      models: client.models,
      usage: client.planUsage,
      externalAgents: () => client.externalAgents(),
      identity: () => store.identity(host),
      recipes: () async => [
        for (final recipe in await client.recipes())
          TalkFill(recipe.title ?? recipe.name, recipe.prompt),
      ],
      issues: (root) async {
        final repo = store
            .projects(host: host)
            .where((project) => project.root == root)
            .firstOrNull
            ?.repoID;
        if (repo == null || repo.isEmpty) return const [];
        return [
          for (final issue in await client.issues(repo))
            TalkFill(issue.title, issue.title),
        ];
      },
      backlog: (root) async =>
          (await client.writtenBacklog(root))
              .where((entry) => entry.state == 'open')
              .length,
    );
  }

  /// The chips of the thread not started. [host] and [root] name the project
  /// being looked at, which it takes when it is first built.
  TalkStartModel start({String? host, String? root}) {
    final existing = _start;
    if (existing != null) return existing;
    final model = TalkStartModel(
      places: places,
      routes: _routes,
      host: host,
      root: root,
      read: readPreference,
      write: writePreference,
    );
    store.addListener(_placesMoved);
    unawaited(model.load());
    return _start = model;
  }

  /// The chips follow the project a New was pressed on.
  void viewing(String? host, String? root) {
    if (root == null || root.isEmpty) return;
    final model = _start;
    if (model == null) {
      start(host: host, root: root);
      return;
    }
    for (final place in model.places) {
      if (place.root == root && (host == null || place.host == host)) {
        model.choosePlace(place);
        return;
      }
    }
  }

  void _placesMoved() {
    final model = _start;
    if (model == null) return;
    final next = places;
    final same =
        next.length == model.places.length &&
        [for (var i = 0; i < next.length; i++) i].every(
          (i) =>
              next[i].key == model.places[i].key &&
              next[i].projectId == model.places[i].projectId,
        );
    if (!same) model.setPlaces(next);
  }

  /// What was typed for a thread not started, kept on this device.
  ThreadViewState get draft {
    final existing = _draft;
    if (existing != null) return existing;
    final view = ThreadViewState()
      ..draft = readPreference?.call(_draftKey) ?? '';
    var saved = view.draft;
    view.addListener(() {
      if (view.draft == saved) return;
      saved = view.draft;
      writePreference?.call(_draftKey, saved);
    });
    return _draft = view;
  }

  /// The unsent text of every thread.
  late final ThreadDrafts drafts = ThreadDrafts(
    read: readPreference,
    write: writePreference,
  );

  /// The view of a thread's session, by host, thread and session.
  final _views = <String, ThreadViewState>{};

  /// The view each thread last asked for, by host and thread: the one whose
  /// text is the thread's. An earlier session's view can live on in [_views],
  /// and a send settling on it must not overwrite what was typed since the
  /// restart.
  final _current = <String, ThreadViewState>{};

  /// The view of one thread's session: its unsent text, the messages on their
  /// way, and where it was being read. The desk owns it, so it outlives the
  /// page; a caller never disposes it. A thread given a new session gets a new
  /// view, with the text the thread had.
  ThreadViewState viewFor(String host, String threadId, String sessionId) {
    final threadKey = '$host/$threadId';
    final key = '$threadKey/$sessionId';
    final existing = _views[key];
    if (existing != null) {
      _current[threadKey] = existing;
      return existing;
    }
    final view = ThreadViewState()..draft = drafts.of(host, threadId);
    var saved = view.draft;
    _current[threadKey] = view;
    view.addListener(() {
      if (view.draft == saved) return;
      final previous = saved;
      saved = view.draft;
      final current = _current[threadKey];
      if (!identical(current, view)) {
        // An earlier session's view settling. A send it posted was accepted
        // and cleared its text: the thread carried that text into the new
        // session's view, so the same text goes from there too — unless
        // something was typed since the restart, which is the person's next
        // message.
        if (saved.isEmpty && current != null && current.draft == previous) {
          current.draft = '';
        }
        return;
      }
      drafts.keep(host, threadId, saved);
    });
    return _views[key] = view;
  }

  /// The backlog entries chosen for the thread not started.
  late final BacklogPicks picks = BacklogPicks(
    read: readPreference,
    write: writePreference,
  );

  /// The picker over [root]'s backlog on [host], opened with what the thread
  /// already holds under [key].
  BacklogPickerModel backlogPicker(String host, String root, String key) =>
      BacklogPickerModel(
        _clientFor(host),
        projectRoot: root,
        picked: picks.of(key),
        onDropped: picks.removeAll,
      );

  /// The box of a thread not started: nothing reaches a daemon until its
  /// first message is sent.
  ComposerModel get blank => _blank ??= _composer(
    view: draft,
    send: (message) async {
      final chips = start();
      final host = chips.place?.host;
      if (host == null) {
        throw StateError('no host to start a thread on');
      }
      // Build the request once, before the guard, so a retry after allowing sends
      // the same project and runner even if the chips changed meanwhile.
      final request = chips.request(message);
      final thread = await startPermission.guard(
        host,
        () => threads.create(host, request),
      );
      // The next New starts a box of its own: this one is sending.
      _blank = null;
      _handOver(host, thread);
      onStarted?.call(host, thread);
    },
  );

  /// The first message of each thread just made, until its page takes it, and
  /// what was typed after it was sent.
  final _first = <String, ({Outgoing message, String typed})>{};

  /// Moves the first message, and what was typed while the thread was being
  /// made, from the box of a thread not started to [thread]'s page.
  void _handOver(String host, Thread thread) {
    final message = draft.outgoing.lastOrNull;
    if (message == null) return;
    final typed = draft.fieldText;
    if (typed.isNotEmpty) draft.draft = '';
    message
      // The thread was made, so the message was taken.
      ..state = OutgoingState.sent
      ..again = null;
    draft.outgoingArrived({message});
    _first['$host ${thread.id}'] = (message: message, typed: typed);
  }

  /// The first message of a thread just made, or null.
  Outgoing? firstOf(String? host, String id) => _first['$host $id']?.message;

  /// Takes the first message of a thread just made, for the view that draws
  /// it from now on.
  ({Outgoing message, String typed})? takeFirst(String host, String id) =>
      _first.remove('$host $id');

  /// The request IDs of unsettled sends, by content, for each host and thread.
  final _requestIds = <String, Map<String, String>>{};

  /// The box of a thread that has started.
  ComposerModel composerFor(String host, Thread thread, ThreadViewState view) {
    final sessionId = thread.sessionID ?? '';
    final client = _clientFor(host);
    final permission = permissionFor(host, thread.id);
    final composer = _composer(
      view: view,
      send: (message) => threads.send(host, thread.id, message),
      guard: (run) => permission.guard(host, run),
      steer: (text) => client.steer(sessionId, SteerRequest(text: text)),
      cancel: () => client.cancel(sessionId),
      running: thread.state == ThreadState.threadWorking,
      host: host,
      limitedTo: () => readSendingLimit(
        client,
        thread.runner ?? '',
        () => store.identity(host),
      ),
      requestIds: _requestIds['$host/${thread.id}'] ??= <String, String>{},
    );
    composer.takeOver();
    return composer;
  }

  ComposerModel _composer({
    required ThreadViewState view,
    required Future<void> Function(PromptRequest message) send,
    Future<void> Function(Future<void> Function() run)? guard,
    Future<void> Function(String text)? steer,
    Future<void> Function()? cancel,
    bool running = false,
    String host = '',
    Future<String?> Function()? limitedTo,
    Map<String, String>? requestIds,
  }) {
    // One request ID for one message, so a retry after a lost answer is the
    // same send rather than a second one, whatever was sent in between.
    final pending = requestIds ?? <String, String>{};
    Future<void> post(PromptRequest message) async {
      final content = message.toJson().toString();
      final request = PromptRequest(
        text: message.text,
        requestID: pending[content] ??= mintRequestId('talk'),
        links: message.links,
        attachments: message.attachments,
      );
      try {
        await (guard ?? (run) => run())(() => send(request));
      } on TalkRefusal {
        rethrow;
      } catch (error) {
        throw TalkRefusal(talkFailureWords(error));
      }
      pending.remove(content);
    }

    return ComposerModel(
      limitedTo: limitedTo,
      prompt: (text) => post(PromptRequest(text: text)),
      promptRequest: post,
      steer: steer ?? (text) => post(PromptRequest(text: text)),
      cancel: cancel ?? () async {},
      setMode: (_) async {},
      access: () async =>
          const AccessState(mode: '', auto: false, system: false, revision: 0),
      permissionMode: '',
      running: running,
      host: host,
      view: view,
      pick: _pick,
    );
  }

  /// The threads' transcripts as they were last shown. The window hands in
  /// the cache its warmer reads into, so a warmed thread is drawn at once.
  final StackCache stacks;

  /// The transcript of a thread. Its agent is started first, since an idle
  /// one is closed.
  StackStore storeFor(String host, String threadId, String sessionId) =>
      StackStore(
        _clientFor(host),
        sessionId,
        cache: stacks,
        host: host,
        saved: () => _clientFor(host).savedTranscript(sessionId),
        opener: () => threads.open(host, threadId),
      );

  /// The documents of a thread and the comments on them.
  ThreadProgressModel progressFor(String host, String threadId) =>
      _progress['$host/$threadId'] ??= ThreadProgressModel(
        threadId: threadId,
        clientFor: () => _clientFor(host),
      );

  ThreadPaper paperFor(String host, String threadId) =>
      _papers['$host/$threadId'] ??= ThreadPaper(
        host: host,
        threadId: threadId,
        clientFor: () => _clientFor(host),
        changes: store,
        version: () => store.threadsVersion(host),
        read: readPreference,
        write: writePreference,
        now: () => store.now,
      );

  /// The presses on a thread's card. It outlives the page, so leaving and
  /// coming back during a press cannot send a second one.
  ThreadPress pressFor(String host, String threadId) =>
      _presses['$host/$threadId'] ??= ThreadPress(
        host: host,
        threadId: threadId,
        clientFor: () => _clientFor(host),
        threads: threads,
      );

  AgentOptionsModel optionsFor(String host, String sessionId) =>
      AgentOptionsModel.forSession(_clientFor(host), sessionId);

  @override
  void dispose() {
    if (_disposed) return;
    super.dispose();
    _disposed = true;
    store.removeListener(_placesMoved);
    for (final each in _progress.values) {
      each.dispose();
    }
    for (final paper in _papers.values) {
      paper.dispose();
    }
    for (final press in _presses.values) {
      press.dispose();
    }
    for (final box in _watchBoxes.values) {
      box.dispose();
    }
    for (final watch in _boxWatches.values) {
      watch.dispose();
    }
    startPermission.dispose();
    for (final permission in _permissions.values) {
      permission.dispose();
    }
    _start?.dispose();
    _blank?.dispose();
    for (final view in _views.values) {
      view.dispose();
    }
    _draft?.dispose();
    threads.dispose();
  }
}
