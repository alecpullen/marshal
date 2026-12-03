/// Formats the exact CLI command to attach a terminal TUI to a worker or
/// fleet. Uses single-quoted shell escaping only when host or id needs it.
String tuiAttachCommand({
  required String agentId,
  required String host,
}) {
  final id = agentId.trim();
  final targetHost = host.trim();
  if (targetHost.isEmpty || targetHost == 'local') {
    return 'marshal attach ${_shellArg(id)}';
  }
  return 'marshal attach ${_shellArg(id)} --host ${_shellArg(targetHost)}';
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
