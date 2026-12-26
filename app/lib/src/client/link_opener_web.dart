import 'package:web/web.dart' as web;

import 'link_opener.dart';

// A browser opens a new tab. The call happens in the press's own moment with
// nothing awaited before it, because Safari blocks a tab opened later (spec
// D6), and `noopener,noreferrer` leaves the new page no hold on the Studio's
// own (spec D6).

/// The browser's opener: a new tab, without a hold on this page.
OpenAddress? addressOpener() => (Uri address) {
  web.window.open(address.toString(), '_blank', 'noopener,noreferrer');
};
