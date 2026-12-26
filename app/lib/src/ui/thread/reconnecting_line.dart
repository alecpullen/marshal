import 'dart:async';

import 'package:flutter/widgets.dart';

import '../../model/age.dart';
import '../../model/stack_store.dart';
import '../kit/kit.dart';

/// The line above a message box while saved messages are shown and the session
/// is not open yet (spec F2, F3). It draws nothing in any other state.
class ReconnectingLine extends StatelessWidget {
  const ReconnectingLine({
    super.key,
    required this.store,
    required this.lastActive,
    required this.now,
  });

  final StackStore store;

  /// When the conversation last did something, or null when nobody knows.
  final DateTime? lastActive;
  final DateTime now;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return ListenableBuilder(
      listenable: store,
      builder: (context, _) {
        if (store.roots.isEmpty) return const SizedBox.shrink();
        if (store.connecting) {
          const words = 'Reconnecting… You can start typing.';
          final ago = lastActive == null ? null : relativeAge(lastActive!, now);
          final age = switch (ago) {
            null => null,
            'now' => 'Saved just now',
            _ => 'Saved $ago ago',
          };
          return LayoutBuilder(
            builder: (context, constraints) {
              final style = e.small.tint(e.muted);
              // The age gives way to the sentence when both do not fit.
              final room = constraints.maxWidth - Dot.size - Space.s6;
              final withAge =
                  age != null &&
                  room >=
                      _widthOf(context, words, style) +
                          Space.s8 +
                          _widthOf(context, age, style);
              return Padding(
                padding: const EdgeInsets.only(bottom: Space.s8),
                child: Row(
                  children: [
                    const Dot(Status.idle, pulse: false),
                    const SizedBox(width: Space.s6),
                    Expanded(
                      child: Text(
                        words,
                        style: style,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                    if (withAge) ...[
                      const SizedBox(width: Space.s8),
                      Text(age, style: style, maxLines: 1),
                    ],
                  ],
                ),
              );
            },
          );
        }
        final reason = switch (store.status) {
          StackStatus.gone => 'This agent was closed while idle.',
          StackStatus.error =>
            store.failure ?? 'The agent could not be reached.',
          _ => null,
        };
        if (reason == null) return const SizedBox.shrink();
        return Padding(
          padding: const EdgeInsets.only(bottom: Space.s8),
          child: Row(
            children: [
              Expanded(child: Text(reason, style: e.small.tint(e.err))),
              const SizedBox(width: Space.s8),
              Btn(
                store.status == StackStatus.gone ? 'Reopen' : 'Try again',
                onTap: () => unawaited(store.reopen()),
              ),
            ],
          ),
        );
      },
    );
  }

  /// The drawn width of one line of [text] in [style], at this context's text
  /// scale.
  static double _widthOf(BuildContext context, String text, TextStyle style) {
    final painter = TextPainter(
      text: TextSpan(text: text, style: style),
      textDirection: Directionality.of(context),
      textScaler: MediaQuery.textScalerOf(context),
      maxLines: 1,
    )..layout();
    final width = painter.width;
    painter.dispose();
    return width;
  }
}
