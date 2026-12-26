import 'dart:async';
import 'dart:io';

import 'link_opener.dart';
import 'platform.dart';

// A desktop hands the address to the system's own opener, never through a
// shell (spec D6): `open` on macOS and `xdg-open` elsewhere. The phone app has
// no opener, because it would need a platform plugin (spec D7).

/// Starts [command] with [arguments]; a test passes its own to record the
/// call without starting a process.
typedef ProcessStart = Future<Object?> Function(
  String command,
  List<String> arguments,
);

/// This build's opener, with [start] replacing `Process.start` when a test
/// supplies it.
OpenAddress? ioAddressOpener({ProcessStart? start}) {
  if (isPhone) return null;
  final launch = start ?? _defaultStart;
  final command = Platform.isMacOS ? 'open' : 'xdg-open';
  return (Uri address) {
    unawaited(_launchQuietly(launch, command, [address.toString()]));
  };
}

/// Starts the opener and swallows a failure to start: *Copy link* is still
/// there (spec D6, D7).
Future<void> _launchQuietly(
  ProcessStart launch,
  String command,
  List<String> arguments,
) async {
  try {
    await launch(command, arguments);
  } on ProcessException {
    // An opener that will not start is swallowed.
  }
}

Future<Object?> _defaultStart(String command, List<String> arguments) =>
    Process.start(command, arguments, mode: ProcessStartMode.detached);

/// The desktop's opener.
OpenAddress? addressOpener() => ioAddressOpener();
