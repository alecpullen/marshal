import 'dart:async';
import 'dart:math' as math;

import '../../model/session_overview.dart';
import '../../model/thread_ref.dart' as model;
import '../../model/tui_command.dart';
import '../inspector/session_overview.dart';
import '../kit/kit.dart';
import '../thread/transcript.dart' show Transcript;

/// The shared body of a worker's or a child's transcript modal: the
/// supervision the Overview draws, above the transcript and the composer the
/// caller hands in.
///
/// It is the one composition a live worker, a selected child and a parked
/// transcript share (design D5): the same [SessionOverviewPanel], the same
/// [Transcript] and the same rules for the space they share. A parked or
/// historical projection offers no live control and no composer — nothing in
/// the panel offers one for [SessionOverview.historical], and a caller with no
/// composer leaves the transcript the whole body. A child is opened from the
/// roster the same way from the worker's own roster and from the rack: both
/// hand its own id to `onOpenSubagent`.
class TranscriptBody extends StatelessWidget {
  const TranscriptBody({
    super.key,
    required this.overview,
    required this.transcript,
    this.session,
    this.status,
    this.now,
    this.composer,
    this.onOpenTask,
    this.onOpenSubagent,
  });

  /// The read-only projection from the conversation's own stack.
  final SessionOverview overview;

  /// The transcript the caller built, from its own store and view.
  final Widget transcript;

  /// The session this body belongs to: a different one resets the person's
  /// collapse of the subagent list.
  final Object? session;

  /// The thread's own reported status, when there is one.
  final model.ThreadStatus? status;

  /// What a relative age is measured against; null leaves one clock, and a
  /// historical projection never ticks.
  final DateTime? now;

  /// The composer under the transcript, when the caller has one. A parked
  /// transcript has none.
  final Widget? composer;

  /// Opens the first recorded beat for a work plan step's ref. Null leaves a
  /// step with no recorded beat plain text.
  final void Function(String ref)? onOpenTask;

  /// Opens a readable child beside its parent or in the transcript popup.
  /// Null leaves a child row a fact rather than a control that cannot work.
  final void Function(int subagentId)? onOpenSubagent;

  @override
  Widget build(BuildContext context) {
    // The overview takes the smaller share and the transcript the larger: the
    // panel scrolls its own sections and the transcript keeps its reading
    // place, so neither pushes the other out of the body.
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Flexible(
          flex: 2,
          child: SessionOverviewPanel(
            overview: overview,
            session: session,
            status: status,
            now: now,
            onOpenTask: onOpenTask,
            onOpenSubagent: onOpenSubagent,
            // The popup's plan is its compact four-row window, so the
            // transcript keeps its reading place; the way to every step and
            // its recorded timings stay in the window's footer.
            compact: true,
          ),
        ),
        const Hairline(),
        Expanded(flex: 3, child: transcript),
        if (composer != null) ...[
          const Hairline(),
          Padding(padding: const EdgeInsets.all(Space.s12), child: composer!),
        ],
      ],
    );
  }
}

/// Builds the popup transcript modal [Sheet] for inspecting an active worker
/// or work order transcript without leaving the Factory Floor.
Sheet buildTranscriptModalSheet({
  required String title,
  required String subtitle,
  required Status status,
  required TuiAttach? attach,
  required VoidCallback onCopyTui,
  required Widget transcript,
  Widget? composer,
  VoidCallback? onOpenFullPage,
  VoidCallback? onClose,
}) {
  return Sheet(
    title: title,
    maxWidth: Layout.pageList,
    scrollable: false,
    headerTrailing: attach == null
        ? null
        : _CopyTuiHeaderButton(command: attach.command, onCopyTui: onCopyTui),
    actions: [
      if (onOpenFullPage != null) Btn('Open full page', onTap: onOpenFullPage),
      if (onClose != null)
        Btn('Close', onTap: onClose)
      else
        Builder(
          builder: (context) =>
              Btn('Close', onTap: () => Navigator.of(context).maybePop()),
        ),
    ],
    child: _TranscriptModalContent(
      title: title,
      subtitle: subtitle,
      status: status,
      note: attach?.where,
      transcript: transcript,
      composer: composer,
    ),
  );
}

class _CopyTuiHeaderButton extends StatefulWidget {
  const _CopyTuiHeaderButton({required this.command, required this.onCopyTui});

  final String command;
  final VoidCallback onCopyTui;

  @override
  State<_CopyTuiHeaderButton> createState() => _CopyTuiHeaderButtonState();
}

class _CopyTuiHeaderButtonState extends State<_CopyTuiHeaderButton> {
  Timer? _timer;
  bool _copied = false;

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  void _handleTap() {
    widget.onCopyTui();
    _timer?.cancel();
    setState(() => _copied = true);
    _timer = Timer(const Duration(seconds: 2), () {
      if (!mounted) return;
      setState(() => _copied = false);
    });
  }

  @override
  Widget build(BuildContext context) {
    return TuiAttachBtn(
      command: widget.command,
      label: _copied ? 'Copied' : 'Copy TUI cmd',
      onTap: _handleTap,
    );
  }
}

class _TranscriptModalContent extends StatelessWidget {
  const _TranscriptModalContent({
    required this.title,
    required this.subtitle,
    required this.status,
    required this.note,
    required this.transcript,
    this.composer,
  });

  final String title;
  final String subtitle;
  final Status status;

  /// Where the copied attach command can be run: the owning host, or a client
  /// whose fleet.toml names the host (F11).
  final String? note;

  final Widget transcript;
  final Widget? composer;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final desiredHeight =
        (MediaQuery.sizeOf(context).height -
                Layout.topBar -
                Layout.rackHeight -
                Layout.rackHeight)
            .clamp(Layout.dagNodeHeight, Layout.pageList);

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Surface.flush(
          level: SurfaceLevel.surface,
          bordered: false,
          radius: Radii.bar,
          child: Padding(
            padding: const EdgeInsets.symmetric(
              horizontal: Space.s12,
              vertical: Space.s8,
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              mainAxisSize: MainAxisSize.min,
              children: [
                Row(
                  children: [
                    Dot(status, tooltip: status.word),
                    const SizedBox(width: Space.s8),
                    Expanded(
                      child: Text(
                        subtitle,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: e.monoSmall.tint(e.muted),
                      ),
                    ),
                  ],
                ),
                if (status == Status.running) ...[
                  const SizedBox(height: Space.s6),
                  RunningBar(tooltip: '$title running'),
                ],
                if (note case final note?) ...[
                  const SizedBox(height: Space.s6),
                  Text(
                    note,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: e.small.tint(e.muted),
                  ),
                ],
              ],
            ),
          ),
        ),
        const Hairline(),
        Flexible(
          child: LayoutBuilder(
            builder: (context, constraints) {
              final boundedHeight = constraints.hasBoundedHeight
                  ? math.min(desiredHeight, constraints.maxHeight)
                  : desiredHeight;
              return SizedBox(
                height: boundedHeight,
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Expanded(child: transcript),
                    if (composer != null) ...[
                      const Hairline(),
                      Padding(
                        padding: const EdgeInsets.all(Space.s12),
                        child: composer!,
                      ),
                    ],
                  ],
                ),
              );
            },
          ),
        ),
      ],
    );
  }
}
