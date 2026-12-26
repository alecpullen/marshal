import 'dart:async';
import 'dart:math' as math;

import '../../model/age.dart';
import '../../model/factory_store.dart';
import '../../model/parked_transcript_store.dart';
import '../../model/session_overview.dart';
import '../../model/thread_view_state.dart';
import '../inspector/session_overview.dart';
import '../kit/kit.dart';
import '../thread/transcript.dart' show Transcript;

/// The body of the transcript modal for a factory worker with no running
/// agent: the transcript the bridge stored, under a marker that says the
/// worker is parked and the words are not live.
///
/// The read starts, resumes and attaches nothing, so opening it never runs a
/// worker behind its work item. A worker the bridge finds running after all is
/// drawn by [live], the way any live session is.
///
/// The transcript comes first, and *Details* opens what surrounds it. It
/// draws the same overview, plan and transcript components a live worker,
/// a selected child and a session use, projected from the retained stack in
/// historical mode (design D5): the recorded plan and the children with their
/// retained reports and timings, and nothing that claims work runs now. There
/// is no composer, no steer, no stop and no child link a person could
/// follow: opening a step moves this transcript's cursor over recorded beats,
/// and opening a child is not offered at all.
class ParkedTranscriptBody extends StatefulWidget {
  const ParkedTranscriptBody({
    super.key,
    required this.store,
    required this.density,
    required this.now,
    required this.live,
    required this.host,
    this.what = 'The saved transcript',
    this.unreachableHost,
    this.factory,
    this.onOpenChanges,
    this.home,
    this.view,
    this.stateWord = 'Parked',
    this.recordedLive = false,
  });

  /// Whether the item's record says the worker is working. While the first read
  /// is still running the body then draws [live] rather than placeholders.
  final bool recordedLive;

  /// The reading position this body shares with the live conversation, so a
  /// worker that starts or parks keeps the person's place. Null gives the
  /// body its own.
  final ThreadViewState? view;

  /// What the item records about the worker: Parked, Finished, Failed.
  final String stateWord;

  /// Where the worker's references are read, as [Transcript.home].
  final ({String host, String? project})? home;

  /// Where the worker's work item is read from, when the Studio's own is not
  /// above this widget.
  final FactoryStore? factory;

  /// Opens the work item whose changes the worker's card links to.
  final void Function(String host, String itemID)? onOpenChanges;

  final ParkedTranscriptStore store;
  final Density density;
  final DateTime now;

  /// Draws the worker's session when the bridge says it is running.
  final Widget Function() live;

  /// The host the worker lives on, named when the Studio is refused.
  final String host;

  /// What an unavailable message calls the transcript.
  final String what;

  /// The host the home cannot reach, when that is why the stored transcript
  /// is shown: it is the last the home can read, and it is stale (multi-host
  /// factory design H9, decision 3).
  final String? unreachableHost;

  @override
  State<ParkedTranscriptBody> createState() => _ParkedTranscriptBodyState();
}

class _ParkedTranscriptBodyState extends State<ParkedTranscriptBody> {
  late final ThreadViewState _view =
      widget.view ?? (ThreadViewState()..density = widget.density);

  /// Whether the loading branch has already drawn the live conversation. Once
  /// it has, the body keeps drawing it while the first read is in flight even
  /// if the item's record moves or goes away: the daemon's answer decides
  /// from then on.
  bool _latchedLive = false;

  @override
  void initState() {
    super.initState();
    // A store that already holds an answer is not read again until asked.
    if (widget.store.status == ParkedTranscriptStatus.loading) {
      widget.store.load();
    }
  }

  @override
  void dispose() {
    if (widget.view == null) _view.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: widget.store,
      builder: (context, _) {
        final store = widget.store;
        final padded = const EdgeInsets.all(Space.s16);
        // The latch lasts only while a read is in flight: once the store
        // leaves `loading` its answer has been given, and a later retry starts
        // afresh from the record as it then stands.
        if (store.status != ParkedTranscriptStatus.loading) {
          _latchedLive = false;
        }
        return switch (store.status) {
          ParkedTranscriptStatus.live => widget.live(),
          ParkedTranscriptStatus.loading => _loading(padded),
          ParkedTranscriptStatus.error => _message(
            padded,
            StateMessage.error(
              message: store.reason,
              retry: StateAction('Try again', onTap: store.load),
            ),
          ),
          ParkedTranscriptStatus.unavailable => _message(
            padded,
            StateMessage.unreadable(
              what: widget.what,
              reason: widget.stateWord == 'Parked'
                  ? '${store.reason} The worker is parked, not live.'
                  : '${store.reason} The worker is not running.',
              action: StateAction('Try again', onTap: store.load),
            ),
          ),
          ParkedTranscriptStatus.unauthorized => _message(
            padded,
            StateMessage.unauthorized(host: widget.host),
          ),
          ParkedTranscriptStatus.empty => _message(
            padded,
            StateMessage.empty(
              message: widget.stateWord == 'Parked'
                  ? 'This worker was parked before it said anything, so '
                        'there is no transcript to show.'
                  : 'This worker saved nothing it said, so there is no '
                        'transcript to show.',
              action: StateAction('Read again', onTap: store.load),
            ),
          ),
          ParkedTranscriptStatus.ready ||
          ParkedTranscriptStatus.stale => _held(context, store),
        };
      },
    );
  }

  Widget _message(EdgeInsets padding, Widget message) => Center(
    child: SingleChildScrollView(padding: padding, child: message),
  );

  /// The first read's frame: the live conversation once the record said the
  /// worker was working, and placeholders otherwise. Once it has drawn the
  /// live conversation it keeps drawing it while the read is in flight.
  Widget _loading(EdgeInsets padding) {
    if (widget.recordedLive) _latchedLive = true;
    if (_latchedLive) return widget.live();
    return Padding(
      padding: padding,
      child: const StateMessage.loading(lines: 4, shape: LoadingShape.task),
    );
  }

  Widget _held(BuildContext context, ParkedTranscriptStore store) {
    final e = Ember.of(context);
    final readAt = store.readAt;
    final age = readAt == null ? null : relativeAge(readAt, widget.now);
    final unreachable = widget.unreachableHost;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.symmetric(
            horizontal: Space.s12,
            vertical: Space.s8,
          ),
          child: Row(
            children: [
              if (unreachable == null)
                Pill(
                  '${widget.stateWord} · not live',
                  tooltip:
                      'This worker is not running. This is the transcript '
                      'it last saved.',
                )
              else
                Pill(
                  'Unreachable — stale',
                  tooltip:
                      'The home cannot reach $unreachable. This is the last '
                      'transcript it can read.',
                ),
              const SizedBox(width: Space.s8),
              Expanded(
                child: Text(
                  age == null ? 'Saved transcript' : 'Read $age ago',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.small.tint(e.muted),
                ),
              ),
              if (store.overview case final overview?) ...[
                const SizedBox(width: Space.s8),
                IconBtn(
                  Glyphs.info_circle,
                  tooltip: 'Details',
                  onTap: () => _showDetails(overview),
                ),
              ],
            ],
          ),
        ),
        if (unreachable != null)
          Padding(
            padding: const EdgeInsets.symmetric(
              horizontal: Space.s12,
              vertical: Space.s4,
            ),
            child: StateMessage.stale(
              age: age ?? 'a while',
              detail:
                  '$unreachable is unreachable, so this is the last '
                  'transcript the home can read.',
            ),
          ),
        if (store.status == ParkedTranscriptStatus.stale)
          Padding(
            padding: const EdgeInsets.symmetric(
              horizontal: Space.s12,
              vertical: Space.s4,
            ),
            child: StateMessage.stale(
              age: age ?? 'a while',
              detail: store.reason,
            ),
          ),
        const Hairline(),
        Expanded(
          child: Transcript(
            kind: TranscriptKind.worker,
            store: store.stack!,
            view: _view,
            now: widget.now,
            running: false,
            factory: widget.factory,
            onOpenChanges: widget.onOpenChanges,
            home: widget.home,
          ),
        ),
      ],
    );
  }

  /// The recorded plan, subagents and session facts, in a sheet: the
  /// transcript has the page, and these are one press away.
  void _showDetails(SessionOverview overview) {
    final store = widget.store;
    unawaited(
      Sheet.show<void>(
        context,
        Sheet(
          title: 'This run',
          scrollable: false,
          child: Builder(
            builder: (sheet) => SizedBox(
              height: math.min(
                Layout.inspector,
                MediaQuery.sizeOf(sheet).height * 0.6,
              ),
              // A held snapshot always answers an overview: the shared panel
              // draws the recorded plan and children in historical mode.
              // Nothing here is live.
              child: SessionOverviewPanel(
                overview: overview,
                session: (store.stack!.sessionId, store.stack!.subagentId),
                now: widget.now,
                onOpenTask: (ref) {
                  Navigator.of(sheet).maybePop();
                  _openTask(ref);
                },
                compact: true,
              ),
            ),
          ),
        ),
      ),
    );
  }

  /// Moves this transcript's browse cursor to a plan step's first recorded
  /// beat and unfolds what the person folded away: the transcript's own cursor
  /// and folds over the retained stack, and never a reopened or resumed
  /// worker. A step whose beat the snapshot does not hold is plain text and
  /// never reaches here (D2).
  void _openTask(String ref) {
    final stack = widget.store.stack;
    if (stack == null || stack.node(ref) == null) return;
    bool unfoldTo(String parentId) {
      final node = stack.node(parentId);
      if (node == null) return false;
      final children = node.children ?? const <String>[];
      if (children.contains(ref)) {
        if (_view.folded(parentId)) _view.toggleFold(parentId);
        return true;
      }
      for (final child in children) {
        if (unfoldTo(child)) {
          if (_view.folded(parentId)) _view.toggleFold(parentId);
          return true;
        }
      }
      return false;
    }

    for (final root in stack.roots) {
      if (root == ref) break;
      if (unfoldTo(root)) break;
    }
    _view.cursor = ref;
  }
}
