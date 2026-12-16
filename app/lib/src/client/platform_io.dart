import 'dart:io';

/// Whether this build is the phone app: it has `dart:io`, but no `marshal`
/// binary to run, no daemon socket to dial and no tray (native apps D6).
///
/// This is the one place the app asks a native platform what it is, and it
/// lives in the lane allowed to import `dart:io` — a `client/` file named
/// `_io.dart` (`test/boundary_test.dart`). Everything above reads it through
/// `platform.dart`, so the phone build is a fact the composition root knows
/// rather than a binary that fails to spawn when a menu is drawn.
bool get isPhone => Platform.isAndroid;

/// Whether this build runs Marshal on this machine: a native build that is not
/// the phone app has the binary, the socket and the tray.
bool get runsLocalDaemon => !Platform.isAndroid;
