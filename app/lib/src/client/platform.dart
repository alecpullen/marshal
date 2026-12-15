import 'platform_stub.dart' if (dart.library.io) 'platform_io.dart' as impl;

/// Which kind of build this is, as the code above the platform needs it.
///
/// The app is one Studio on three platforms, and only the native one may run
/// Marshal itself: a desktop has the binary, the unix socket and the tray, and
/// the phone has none of them (native apps D6). This file is where that is
/// decided, exactly as `transport.dart` decides which transport a build got:
/// the `_io` implementation answers for a native build, and every other build
/// answers no. A screen never asks this — the composition root does.

/// Whether this build is the phone app: no `marshal` binary, no daemon socket
/// to dial, no tray.
bool get isPhone => impl.isPhone;

/// Whether this build runs Marshal on this machine: the tray, the local
/// daemon, the SSH tunnels it keeps. A phone never does; nor does a browser,
/// which reaches the daemon that served the page.
bool get runsLocalDaemon => !isPhone;
