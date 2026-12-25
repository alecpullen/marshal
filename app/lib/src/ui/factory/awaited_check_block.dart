import 'package:flutter/services.dart' show Clipboard, ClipboardData;

import '../../model/work_item_model.dart' show FactoryAwaitedCheck;
import '../kit/kit.dart';

/// The check outside Marshal that waits for the person: its name, its own words, and its
/// link with *Copy link* (spec W5).
class AwaitedCheckBlock extends StatelessWidget {
  const AwaitedCheckBlock({super.key, required this.check});

  final FactoryAwaitedCheck check;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final muted = e.small.tint(e.muted);
    final detail = check.detail.trim();
    final url = (check.url ?? '').trim();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text('Waiting for you', style: e.bodyStrong),
        const SizedBox(height: Space.s4),
        Text(check.name, style: e.body),
        if (detail.isNotEmpty) ...[
          const SizedBox(height: Space.s4),
          Text(detail, style: muted),
        ],
        if (url.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Row(
            children: [
              Expanded(child: Text(url, style: e.mono)),
              const SizedBox(width: Space.s8),
              Btn(
                'Copy link',
                icon: Glyphs.doc_on_doc,
                onTap: () => Clipboard.setData(ClipboardData(text: url)),
              ),
            ],
          ),
        ],
        const SizedBox(height: Space.s12),
        Text(
          'Approve it there. The factory carries on by itself.',
          style: muted,
        ),
      ],
    );
  }
}
