import 'package:flutter/services.dart' show Clipboard, ClipboardData;
import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'btn.dart';
import 'vocabulary.dart';

/// How the widgets beneath it open an address outside the Studio. The app
/// provides it above its navigator, so a sheet has it too. Without one, or with
/// a null [open], this build cannot open an address.
class LinkOpener extends InheritedWidget {
  const LinkOpener({super.key, required this.open, required super.child});

  final void Function(Uri address)? open;

  /// The [LinkOpener] above [context], or null when there is none.
  static LinkOpener? maybeOf(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<LinkOpener>();

  /// What opens [address], or null when this build cannot open an address
  /// or [address] is not a full http or https address with a host (spec D5,
  /// D7).
  static VoidCallback? forAddress(BuildContext context, String? address) {
    final open = maybeOf(context)?.open;
    if (open == null) return null;
    final uri = _addressUri(address);
    if (uri == null) return null;
    return () => open(uri);
  }

  @override
  bool updateShouldNotify(LinkOpener oldWidget) => open != oldWidget.open;
}

/// The one rule for an address: a full http or https address with a host.
/// Anything else is no link rather than a guessed destination (spec D5).
Uri? _addressUri(String? raw) {
  final text = raw?.trim() ?? '';
  if (text.isEmpty) return null;
  final uri = Uri.tryParse(text);
  if (uri == null || !uri.isAbsolute) return null;
  if (uri.scheme != 'http' && uri.scheme != 'https') return null;
  if (uri.host.trim().isEmpty) return null;
  return uri;
}

/// An outside address and what a person does with it: the address in `mono` on
/// its own line, then *Open link* and *Copy link* (spec D1, D3).
class LinkActions extends StatelessWidget {
  const LinkActions({
    super.key,
    required this.address,
    this.openLabel = 'Open link',
  });

  final String address;

  /// The label of the button that opens [address]: *Open link* unless the
  /// caller names it for what the address is.
  final String openLabel;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final open = LinkOpener.forAddress(context, address);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(address, style: e.mono),
        const SizedBox(height: Space.s8),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            if (open != null)
              Btn(openLabel, icon: Glyphs.arrow_up_right, onTap: open),
            Btn(
              'Copy link',
              icon: Glyphs.doc_on_doc,
              onTap: () => Clipboard.setData(ClipboardData(text: address)),
            ),
          ],
        ),
      ],
    );
  }
}
