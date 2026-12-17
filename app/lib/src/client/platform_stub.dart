/// Whether this build is the phone app: a native build with no `marshal`
/// binary, no daemon socket and no tray (native apps D6).
///
/// A build with no `dart:io` is not one: a browser reaches its daemon through
/// the page that served it, which the page's own transport answers.
library;

/// Whether this build is the phone app.
bool get isPhone => false;

/// Whether this build runs Marshal on this machine.
///
/// A browser reaches the daemon that served the page, so it runs none: the
/// answer is no, not `!isPhone`.
bool get runsLocalDaemon => false;
