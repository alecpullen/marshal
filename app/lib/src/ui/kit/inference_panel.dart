import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'hairline.dart';
import 'press.dart';
import 'provider_block.dart';
import 'state_message.dart';
import 'surface.dart';

/// The *Inference* panel the gauge button opens (design-system.md §5): every
/// provider in use, then those not in use, and the two ways on.
///
/// Wide, it is a card under its button; in a `Sheet` it is [framed] false,
/// and the sheet says the title.
class InferencePanel extends StatelessWidget {
  const InferencePanel({
    super.key,
    this.providers = const [],
    this.unused = const [],
    this.updated,
    this.loading = false,
    this.error,
    this.onRetry,
    this.staleAge,
    this.onAllUsage,
    this.onOrder,
    this.framed = true,
    this.maxHeight,
  });

  final List<ProviderReading> providers;

  /// Each provider nothing is routed to: its name and one short fact.
  final List<(String, String)> unused;

  /// "Updated just now".
  final String? updated;
  final bool loading;
  final String? error;
  final VoidCallback? onRetry;

  /// How old the readings are, when too old to be current.
  final String? staleAge;
  final VoidCallback? onAllUsage;
  final VoidCallback? onOrder;
  final bool framed;

  /// The room under the button; the providers scroll inside it.
  final double? maxHeight;

  @override
  Widget build(BuildContext context) {
    final body = _body(context);
    if (!framed) return body;
    return SizedBox(
      width: Layout.inference,
      child: ConstrainedBox(
        constraints: BoxConstraints(maxHeight: maxHeight ?? double.infinity),
        child: Surface(
          level: SurfaceLevel.card,
          padding: const EdgeInsets.all(Space.s20),
          radius: Radii.panel,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [Flexible(child: SingleChildScrollView(child: body))],
          ),
        ),
      ),
    );
  }

  Widget _body(BuildContext context) {
    final e = Ember.of(context);
    final updated = this.updated;
    final error = this.error;
    final staleAge = this.staleAge;
    final empty = providers.isEmpty && unused.isEmpty;
    final Widget list;
    if (loading && empty) {
      list = const StateMessage.loading(lines: 3);
    } else if (empty && error != null && error.isNotEmpty) {
      list = onRetry == null
          ? StateMessage.empty(message: error)
          : StateMessage.error(
              message: error,
              retry: StateAction('Try again', onTap: onRetry!),
            );
    } else if (empty) {
      list = const StateMessage.empty(message: 'No provider is set up yet.');
    } else {
      list = Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (staleAge != null) ...[
            StateMessage.stale(age: staleAge),
            const SizedBox(height: Space.s12),
          ],
          for (final (i, provider) in providers.indexed) ...[
            if (i > 0) ..._divider,
            ProviderBlock(provider),
          ],
          if (unused.isNotEmpty) ...[
            if (providers.isNotEmpty) ..._divider,
            Text('Not in use', style: e.small.tint(e.faint)),
            for (final (name, fact) in unused) ...[
              const SizedBox(height: Space.s8),
              Row(
                children: [
                  Expanded(
                    child: Text(
                      name,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: e.body.tint(e.muted),
                    ),
                  ),
                  const SizedBox(width: Space.s8),
                  ConstrainedBox(
                    constraints: const BoxConstraints(
                      maxWidth: Space.s32 * 6,
                    ),
                    child: Text(
                      fact,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: e.monoSmall.tint(e.muted),
                    ),
                  ),
                ],
              ),
            ],
          ],
        ],
      );
    }
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (framed || updated != null) ...[
          Row(
            children: [
              Expanded(
                child: framed
                    ? Text('Inference', style: e.title)
                    : const SizedBox.shrink(),
              ),
              if (updated != null) Text(updated, style: e.small.tint(e.muted)),
            ],
          ),
          const SizedBox(height: Space.s16),
        ],
        list,
        if (onAllUsage != null || onOrder != null) ...[
          const SizedBox(height: Space.s16),
          const Hairline(),
          const SizedBox(height: Space.s12),
          Wrap(
            alignment: WrapAlignment.spaceBetween,
            spacing: Space.s16,
            runSpacing: Space.s8,
            children: [
              if (onAllUsage != null) _link(context, 'All usage', onAllUsage!),
              if (onOrder != null) _link(context, 'Change the order', onOrder!),
            ],
          ),
        ],
      ],
    );
  }

  static const _divider = [
    SizedBox(height: Space.s16),
    Hairline(),
    SizedBox(height: Space.s16),
  ];

  Widget _link(BuildContext context, String label, VoidCallback onTap) => Press(
    onTap: onTap,
    builder: (context, state) {
      final e = Ember.of(context);
      return Text(label, style: e.bodyStrong.tint(e.accent));
    },
  );
}
