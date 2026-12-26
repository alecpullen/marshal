import 'link_opener_stub.dart'
    if (dart.library.js_interop) 'link_opener_web.dart'
    if (dart.library.io) 'link_opener_io.dart'
    as impl;

// The client seam that opens an address outside the Studio (open-link D1, D7),
// shaped like `seen_watch.dart`: the browser opens a new tab in `_web`, a
// desktop hands the address to its opener in `_io`, and a test build has
// neither in `_stub`, so no browser API or `dart:io` reaches `ui/` or the
// model and `test/boundary_test.dart` holds.

/// Opens [address] outside the Studio.
typedef OpenAddress = void Function(Uri address);

/// This build's way of opening an address outside the Studio, or null when it
/// has none (spec D7): a new tab in a browser, the default browser from the
/// desktop app, nothing on Android.
OpenAddress? addressOpener() => impl.addressOpener();
