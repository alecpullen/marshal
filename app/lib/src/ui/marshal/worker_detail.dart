import 'dart:async';

import '../../model/factory_store.dart';
import '../../model/parked_transcript_store.dart';
import '../../model/stack_store.dart';
import '../../model/thread_view_state.dart';
import '../floor/parked_transcript_body.dart';
import '../kit/kit.dart';
import '../thread/transcript.dart' show Transcript;

/// One selected worker beside Marshal (supervisor design D4, plan 07-blocker
/// task 2): a read-only view of its route, owner, availability and recorded
/// report, with its transcript drawn through the shared [Transcript].
///
/// It accepts the selected worker identity and the host's live or parked store
/// builders. A live worker is read through its session; a parked or finished
/// worker is read through the stored transcript without a runtime, and a lost
/// host keeps the last stored transcript and the recorded report marked stale.
/// Opening it never sends worker input, and nothing reaches the parent's draft or
/// conversation: *Open full conversation* and *Discuss with Marshal* are the
/// host's callbacks. The one selected Factory item is held open and balanced
/// with its close, and an answer for a worker the person switched away from is
/// discarded rather than drawn for the new one.
class WorkerDetail extends StatefulWidget {
  const WorkerDetail({
    super.key,
    required this.worker,
    this.liveStoreFor,
    this.parkedStoreFor,
    this.factory,
    this.now,
    this.density = Density.reading,
    this.onOpenConversation,
    this.onDiscuss,
  });

  /// The worker the person selected.
  final MarshalWorkerRef worker;

  /// Builds the live session's transcript store for [worker]. Null leaves a
  /// live worker without a transcript this Studio can read.
  final StackStore Function(MarshalWorkerRef worker)? liveStoreFor;

  /// Builds the parked or stored transcript store for [worker]. The store is
  /// read without a runtime and starts, resumes and attaches nothing.
  final ParkedTranscriptStore Function(MarshalWorkerRef worker)? parkedStoreFor;

  /// The Factory store whose single selected item is held open while this
  /// detail shows a worker that belongs to one. Null holds nothing.
  final FactoryStore? factory;

  /// What relative ages are measured against.
  final DateTime? now;

  /// The transcript density. The view's own cursor and scroll are this detail's
  /// and never the conversation's.
  final Density density;

  /// Opens the worker's full conversation on its host. Null leaves the control
  /// out rather than drawing one that goes nowhere.
  final void Function(MarshalWorkerRef worker)? onOpenConversation;

  /// Opens Marshal about the worker's item. Null leaves *Discuss with Marshal*
  /// out.
  final void Function(MarshalWorkerRef worker)? onDiscuss;

  @override
  State<WorkerDetail> createState() => _WorkerDetailState();
}

class _WorkerDetailState extends State<WorkerDetail> {
  StackStore? _live;
  ParkedTranscriptStore? _parked;
  ThreadViewState? _view;

  /// The one Factory item held open, and the store it was opened on.
  (String, String)? _held;
  FactoryStore? _heldOn;

  /// The worker selection this state's stores were built for.
  bool _built = false;

  /// What the built stores belong to: the worker's identity, the session and
  /// availability it was read at, and whether a builder exists at all. The
  /// builders are named by presence rather than by closure identity, so a fresh
  /// closure on each parent rebuild does not rebuild the stores, while a builder
  /// that appears or disappears does.
  String get _buildKey =>
      '${widget.worker.key}|${widget.worker.sessionId}|'
      '${widget.worker.availability.name}|'
      '${widget.worker.unreachableHost}|'
      '${widget.liveStoreFor != null}|${widget.parkedStoreFor != null}';

  String? _shownFor;

  @override
  void initState() {
    super.initState();
    _sync();
  }

  @override
  void didUpdateWidget(WorkerDetail old) {
    super.didUpdateWidget(old);
    if (old.worker.key != widget.worker.key ||
        old.worker.sessionId != widget.worker.sessionId ||
        old.worker.availability != widget.worker.availability ||
        old.worker.unreachableHost != widget.worker.unreachableHost ||
        (old.liveStoreFor == null) != (widget.liveStoreFor == null) ||
        (old.parkedStoreFor == null) != (widget.parkedStoreFor == null)) {
      _sync();
      return;
    }
    // The density is the open view's own, not the stores': a density change
    // keeps the built transcript and its cursor and just redraws the rows.
    if (old.density != widget.density) _view?.density = widget.density;
    if (old.factory != widget.factory) _syncHold();
  }

  /// Builds the stores for the selected worker and moves the single Factory
  /// item hold when the worker's item changed. A store built for the worker
  /// the person left is disposed, so its late answer is discarded.
  void _sync() {
    if (_built && _shownFor == _buildKey) {
      _syncHold();
      return;
    }
    _shownFor = _buildKey;
    _built = true;
    _disposeStores();
    _syncHold();
    final worker = widget.worker;
    if (worker.availability == MarshalWorkerAvailability.live) {
      final build = widget.liveStoreFor;
      if (build != null) {
        _view = ThreadViewState()..density = widget.density;
        _live = build(worker)..start();
      }
      // A live worker can still fall back to the stored transcript when the
      // bridge finds it parked after all.
      final parked = widget.parkedStoreFor;
      if (parked != null) {
        _parked = parked(worker);
        unawaited(_parked!.load());
      }
      return;
    }
    final parked = widget.parkedStoreFor;
    if (parked != null) {
      _parked = parked(worker);
      unawaited(_parked!.load());
    }
  }

  /// Holds only the selected worker's Factory item, releasing the previous
  /// hold before opening the next, so no two items are held at once.
  void _syncHold() {
    final factory = widget.factory;
    final host = widget.worker.host.trim();
    final item = widget.worker.itemId.trim();
    final want = factory != null && host.isNotEmpty && item.isNotEmpty
        ? (host, item)
        : null;
    if (_held == want && (want == null || identical(_heldOn, factory))) {
      return;
    }
    final held = _held;
    final heldOn = _heldOn;
    _held = null;
    _heldOn = null;
    if (held != null) heldOn?.close(held.$1, held.$2);
    if (want != null) {
      factory!.open(want.$1, want.$2);
      _held = want;
      _heldOn = factory;
    }
  }

  void _disposeStores() {
    _live
      ?..stop()
      ..dispose();
    _live = null;
    _parked?.dispose();
    _parked = null;
    _view?.dispose();
    _view = null;
  }

  /// Whether a store exists that this detail can read again. A worker with no
  /// live and no parked store has nothing to re-read, so no control is drawn.
  bool get _canReread =>
      _parked != null ||
      _live != null ||
      widget.liveStoreFor != null ||
      widget.parkedStoreFor != null;

  /// Reads the selected worker's transcript again after a failed read.
  void _reread() {
    final parked = _parked;
    if (parked != null) {
      unawaited(parked.load());
      return;
    }
    if (_live != null) {
      _sync();
      return;
    }
    // No store is held yet: rebuild from the builders when there is one, so
    // the read again is never inert.
    if (widget.liveStoreFor == null && widget.parkedStoreFor == null) return;
    setState(() {
      _built = false;
      _shownFor = null;
      _sync();
    });
  }

  @override
  void dispose() {
    final held = _held;
    final heldOn = _heldOn;
    _held = null;
    _heldOn = null;
    if (held != null) heldOn?.close(held.$1, held.$2);
    _disposeStores();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final worker = widget.worker;
    final report = worker.recordedReport.trim();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(
            Space.s12,
            Space.s12,
            Space.s12,
            Space.s8,
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(
                '${worker.roleWord} · ${worker.owner}',
                style: e.heading,
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
              ),
              const SizedBox(height: Space.s4),
              Wrap(
                spacing: Space.s8,
                runSpacing: Space.s4,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  Pill(worker.host, tooltip: 'The host that owns the worker'),
                  Pill(
                    worker.availabilityWords,
                    tooltip: worker.recordedOnly
                        ? 'Only recorded evidence remains'
                        : 'Where this worker can be read now',
                  ),
                  if (worker.stale)
                    const Pill(
                      'Earlier approval',
                      tooltip: 'Started under an earlier approval revision',
                    ),
                  if (worker.unreachableHost.isNotEmpty)
                    Pill(
                      worker.unreachableHost,
                      tooltip: 'The host the home cannot reach',
                    ),
                ],
              ),
            ],
          ),
        ),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: Space.s12),
          child: Rows([
            RowItem(
              name: 'Route',
              description: 'The model route it runs on',
              value: worker.route.isEmpty ? 'Not reported' : worker.route,
            ),
            RowItem(
              name: 'Owner',
              description: worker.owner,
              value: worker.itemId,
            ),
            RowItem(
              name: 'Availability',
              description: 'Where the worker stands now',
              value: worker.availabilityWords,
            ),
          ]),
        ),
        if (report.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: Space.s12),
            child: Label('Recorded report'),
          ),
          const SizedBox(height: Space.s4),
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: Space.s12),
            child: Surface(
              level: SurfaceLevel.surface,
              radius: Radii.control,
              padding: const EdgeInsets.all(Space.s12),
              child: Text(report, style: e.small.tint(e.muted)),
            ),
          ),
        ],
        const SizedBox(height: Space.s12),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: Space.s12),
          child: Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              if (widget.onOpenConversation != null &&
                  worker.canOpenConversation)
                Btn(
                  'Open full transcript',
                  icon: Glyphs.arrow_up_right,
                  onTap: () => widget.onOpenConversation!(worker),
                ),
              if (widget.onDiscuss != null)
                Btn(
                  'Discuss with Marshal',
                  onTap: () => widget.onDiscuss!(worker),
                ),
            ],
          ),
        ),
        const SizedBox(height: Space.s12),
        const Hairline(),
        Expanded(child: _transcript(context)),
      ],
    );
  }

  /// The read-only transcript: the selected worker's own live session or its
  /// stored transcript. No composer and no input control is ever drawn here,
  /// and opening the detail sends no command to the worker or to the parent's
  /// draft.
  Widget _transcript(BuildContext context) {
    final worker = widget.worker;
    final live = _live;
    if (worker.availability == MarshalWorkerAvailability.live &&
        live != null &&
        _view != null) {
      return Transcript(
        key: ValueKey('worker-live:${worker.key}:$_buildKey'),
        store: live,
        view: _view!,
        now: widget.now,
        running: true,
        home: (host: worker.host, project: worker.projectRoot),
      );
    }
    final parked = _parked;
    if (parked != null) {
      return ParkedTranscriptBody(
        key: ValueKey('worker-parked:${worker.key}:$_buildKey'),
        store: parked,
        density: widget.density,
        now: widget.now ?? DateTime.now(),
        host: worker.host,
        what: 'The worker’s transcript',
        home: (host: worker.host, project: worker.projectRoot),
        factory: widget.factory,
        unreachableHost: worker.unreachableHost.isEmpty
            ? null
            : worker.unreachableHost,
        live: () => _liveBody(context),
      );
    }
    if (worker.unreachableHost.isNotEmpty) {
      return Center(
        child: SingleChildScrollView(
          padding: const EdgeInsets.all(Space.s16),
          child: StateMessage.unavailable(
            host: worker.unreachableHost,
            action: _canReread
                ? StateAction('Read again', onTap: _reread)
                : null,
          ),
        ),
      );
    }
    return Center(
      child: SingleChildScrollView(
        padding: const EdgeInsets.all(Space.s16),
        child: StateMessage.unreadable(
          what: 'The worker’s transcript',
          reason: worker.drillable
              ? 'This Studio cannot read this worker’s transcript.'
              : 'Only the recorded evidence is available for this worker.',
          action: _canReread ? StateAction('Read again', onTap: _reread) : null,
        ),
      ),
    );
  }

  /// What a store that answers `live` after all is drawn as: its session's
  /// transcript when the host built a live store, otherwise the reason this
  /// detail cannot read it. It has no composer: this detail is read-only.
  Widget _liveBody(BuildContext context) {
    final live = _live;
    final view = _view;
    if (live != null && view != null) {
      return Transcript(
        key: ValueKey('worker-live:${widget.worker.key}:$_buildKey'),
        store: live,
        view: view,
        now: widget.now,
        running: true,
        home: (host: widget.worker.host, project: widget.worker.projectRoot),
      );
    }
    return Center(
      child: SingleChildScrollView(
        padding: const EdgeInsets.all(Space.s16),
        child: StateMessage.unreadable(
          what: 'The worker’s transcript',
          reason: 'This Studio has no live transcript to read for this worker.',
        ),
      ),
    );
  }
}
