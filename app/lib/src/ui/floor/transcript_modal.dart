import 'dart:async';
import 'dart:math' as math;

import '../../model/tui_command.dart';
import '../kit/kit.dart';

/// Builds the popup transcript modal [Sheet] for inspecting an active worker
/// or work order transcript without leaving the Factory Floor.
Sheet buildTranscriptModalSheet({
  required String title,
  required String subtitle,
  required Status status,
  required TuiAttach attach,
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
    headerTrailing: _CopyTuiHeaderButton(
      command: attach.command,
      onCopyTui: onCopyTui,
    ),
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
      note: attach.where,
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
  final String note;

  final Widget transcript;
  final Widget? composer;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final desiredHeight =
        (MediaQuery.sizeOf(context).height -
                Layout.telemetryBar -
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
                const SizedBox(height: Space.s6),
                Text(
                  note,
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: e.small.tint(e.muted),
                ),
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
