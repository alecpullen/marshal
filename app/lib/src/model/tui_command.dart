import 'package:flutter/foundation.dart';

/// Where a generated attach command is valid (F11).
///
/// A command names either the machine that runs the agent's daemon or a
/// fleet.toml profile some client has, and the two are not interchangeable:
/// `--host` resolves a profile on the machine it is typed on, so a browser's
/// own address never becomes one.
enum TuiAttachScope {
  /// Run it on the machine that runs the agent's daemon: the command carries
  /// no `--host`, because this client knows no profile for that host.
  owningHost,

  /// Run it on a client whose fleet.toml names the host: the command carries
  /// `--host NAME`, and a client without that profile cannot resolve it.
  matchingProfile,
}

/// One attach command, and where it can be run.
@immutable
class TuiAttach {
  const TuiAttach({
    required this.command,
    required this.scope,
    required this.host,
  });

  /// The exact command to copy.
  final String command;

  /// Where [command] is valid.
  final TuiAttachScope scope;

  /// The host as the Studio labels it, and "" for this machine.
  final String host;

  /// One sentence saying where to run [command], for the sheet that copies it.
  String get where => switch (scope) {
    TuiAttachScope.owningHost =>
      host.isEmpty || host == 'local'
          ? 'Run on this machine, where the daemon runs.'
          : 'Run on $host, where the agent’s daemon runs.',
    TuiAttachScope.matchingProfile =>
      'Run on a client whose fleet.toml names $host.',
  };
}

/// Formats the exact CLI command to attach a terminal TUI to a worker or
/// fleet. Uses single-quoted shell escaping only when host or id needs it.
String tuiAttachCommand({required String agentId, required String host}) {
  final id = agentId.trim();
  final targetHost = host.trim();
  if (targetHost.isEmpty || targetHost == 'local') {
    return 'marshal attach ${_shellArg(id)}';
  }
  return 'marshal attach ${_shellArg(id)} --host ${_shellArg(targetHost)}';
}

/// The attach command for [agentId], and where it can be run.
///
/// [hostIsProfile] says whether [host] is a fleet.toml profile this client can
/// name with `--host` — an SSH destination the daemon itself reported, never
/// the address the page was served from. A host this client knows no profile
/// for still has the agent: the command then names no host, and must be run
/// where that daemon runs (F11).
TuiAttach tuiAttachFor({
  required String agentId,
  required String host,
  required bool hostIsProfile,
}) {
  final id = agentId.trim();
  final label = host.trim();
  final local = label.isEmpty || label == 'local';
  if (local) {
    // This machine's own daemon: the command already runs where it belongs.
    return TuiAttach(
      command: tuiAttachCommand(agentId: id, host: label),
      scope: TuiAttachScope.owningHost,
      host: '',
    );
  }
  if (hostIsProfile) {
    return TuiAttach(
      command: tuiAttachCommand(agentId: id, host: label),
      scope: TuiAttachScope.matchingProfile,
      host: label,
    );
  }
  // A label with no profile behind it: a browser's page hostname, say. The
  // agent's daemon is there, so the command is the one that runs on it.
  return TuiAttach(
    command: tuiAttachCommand(agentId: id, host: 'local'),
    scope: TuiAttachScope.owningHost,
    host: label,
  );
}

/// Formats `marshal fleet [--host <host>]` for the rail footer shortcut.
String tuiFleetCommand({String? host}) {
  final targetHost = host?.trim() ?? '';
  if (targetHost.isEmpty || targetHost == 'local') {
    return 'marshal fleet';
  }
  return 'marshal fleet --host ${_shellArg(targetHost)}';
}

final _bareArgPattern = RegExp(r'^[A-Za-z0-9._:/@-]+$');

String _shellArg(String value) {
  if (_bareArgPattern.hasMatch(value)) return value;
  return "'${value.replaceAll("'", r"'\''")}'";
}
