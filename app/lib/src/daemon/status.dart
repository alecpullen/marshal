/// The models in this file are pure Dart: no I/O library, no Flutter, no
/// plugin. They mirror `marshal daemon status --json`
/// (`internal/daemon/status.go`), and the test beside them parses the fixture
/// the Go test holds that document to.
library;

/// DaemonStatus is one `marshal daemon status --json` document.
class DaemonStatus {
  const DaemonStatus({
    required this.schemaVersion,
    required this.answering,
    required this.service,
    required this.linger,
    this.daemon,
  });

  /// The schema this app speaks. A document at another version is refused
  /// rather than guessed at.
  static const supportedSchema = 1;

  final int schemaVersion;

  /// Whether the daemon's socket answered. `daemon` is null when it did not,
  /// so this is the same fact explicitly, as the Go document carries it.
  final bool answering;

  final ServiceState service;
  final LingerState linger;
  final DaemonInfo? daemon;

  factory DaemonStatus.fromJson(Map<String, dynamic> json) {
    final version = _int(json['schemaVersion'], 'schemaVersion');
    if (version != supportedSchema) {
      throw FormatException(
        'daemon status schema $version, this app speaks $supportedSchema',
      );
    }
    final daemon = json['daemon'];
    return DaemonStatus(
      schemaVersion: version,
      answering: _bool(json['answering'], 'answering'),
      service: ServiceState.fromJson(_object(json['service'], 'service')),
      linger: LingerState.fromJson(_object(json['linger'], 'linger')),
      daemon: daemon == null
          ? null
          : DaemonInfo.fromJson(_object(daemon, 'daemon')),
    );
  }
}

/// Reads one field that must be a JSON object. A document this app cannot read
/// is refused as a [FormatException], never as the [TypeError] a bare cast
/// would throw from inside the tray's poll, where nothing catches it.
Map<String, dynamic> _object(Object? value, String field) {
  if (value == null) return const {};
  if (value is Map<String, dynamic>) return value;
  throw FormatException('daemon status: "$field" is not an object');
}

/// Reads one field that must be a JSON array of objects, each of which must be
/// one this app can read.
List<Map<String, dynamic>> _objects(Object? value, String field) {
  if (value == null) return const [];
  if (value is! List) {
    throw FormatException('daemon status: "$field" is not an array');
  }
  return [
    for (final entry in value)
      if (entry is Map<String, dynamic>)
        entry
      else
        throw FormatException('daemon status: "$field" holds a non-object'),
  ];
}

/// Reads one field that must be a JSON array of strings.
List<String> _strings(Object? value, String field) {
  if (value == null) return const [];
  if (value is! List) {
    throw FormatException('daemon status: "$field" is not an array');
  }
  return [
    for (final entry in value)
      if (entry is String)
        entry
      else
        throw FormatException('daemon status: "$field" holds a non-string'),
  ];
}

/// Reads one field that must be a string. Absent reads as empty; a mistyped
/// one is refused, so the menu never shows `Instance of ...` as a version.
String _string(Object? value, String field) {
  if (value == null) return '';
  if (value is String) return value;
  throw FormatException('daemon status: "$field" is not a string');
}

/// Reads one field that must be a boolean, defaulting to false when absent.
bool _bool(Object? value, String field) {
  if (value == null) return false;
  if (value is bool) return value;
  throw FormatException('daemon status: "$field" is not a boolean');
}

/// Reads one field that must be an integer, defaulting to 0 when absent. JSON
/// has one number type, so a whole-valued double is the same fact.
int _int(Object? value, String field) {
  if (value == null) return 0;
  if (value is int) return value;
  if (value is double && value == value.roundToDouble()) return value.toInt();
  throw FormatException('daemon status: "$field" is not an integer');
}

/// ServiceState is what the OS service manager reports for the daemon's unit.
class ServiceState {
  const ServiceState({
    required this.installed,
    required this.running,
    required this.pid,
  });

  final bool installed;
  final bool running;
  final int pid;

  factory ServiceState.fromJson(Map<String, dynamic> json) => ServiceState(
    installed: _bool(json['installed'], 'service.installed'),
    running: _bool(json['running'], 'service.running'),
    pid: _int(json['pid'], 'service.pid'),
  );
}

/// LingerState is whether the daemon survives logout. macOS has no such bit,
/// so [`supported`] is false there and the document still carries the object.
class LingerState {
  const LingerState({required this.supported, required this.enabled});

  final bool supported;
  final bool enabled;

  factory LingerState.fromJson(Map<String, dynamic> json) => LingerState(
    supported: _bool(json['supported'], 'linger.supported'),
    enabled: _bool(json['enabled'], 'linger.enabled'),
  );
}

/// DaemonInfo is the answering daemon's own report, the part of the document
/// the menu names.
class DaemonInfo {
  const DaemonInfo({
    required this.version,
    required this.projects,
    required this.children,
    this.socket = '',
    this.hosts = const [],
  });

  final String version;
  final List<String> projects;
  final List<DaemonChild> children;

  /// The daemon's socket, which a client dials to reach it (F1 decision 4:
  /// the app reads this rather than computing the path).
  final String socket;

  /// The hosts the daemon keeps a tunnel to, which is every host this app can
  /// reach beyond the daemon itself (one-daemon D9).
  final List<DaemonHost> hosts;

  factory DaemonInfo.fromJson(Map<String, dynamic> json) => DaemonInfo(
    version: _string(json['version'], 'daemon.version'),
    // The readers force the cast now: a lazy cast throws only when read,
    // which for projects is menu-build time, outside the poll's try —
    // an uncaught async error that would take the tray down.
    projects: _strings(json['projects'], 'daemon.projects'),
    children: [
      for (final child in _objects(json['children'], 'daemon.children'))
        DaemonChild.fromJson(child),
    ],
    socket: _string(json['socket'], 'daemon.socket'),
    hosts: [
      for (final host in _objects(json['hosts'], 'daemon.hosts'))
        DaemonHost.fromJson(host),
    ],
  );
}

/// DaemonChild is one project child of the daemon.
class DaemonChild {
  const DaemonChild({
    required this.root,
    required this.version,
    required this.pinned,
  });

  final String root;
  final String version;
  final bool pinned;

  factory DaemonChild.fromJson(Map<String, dynamic> json) => DaemonChild(
    root: json['root'] as String? ?? '',
    version: json['version'] as String? ?? '',
    pinned: json['pinned'] as bool? ?? false,
  );
}

/// DaemonHost is one host the daemon keeps a tunnel to, as its status document
/// lists it (one-daemon D7, D9).
///
/// [`socket`] is this machine's end of that tunnel, which is what a client
/// dials to reach the host; [`state`] is the tunnel's state in the daemon's own
/// words, and [`lastError`] is why it last failed, when it did.
///
/// [`previewPort`] is this machine's loopback port forwarded to the host's
/// preview listener, which is the origin a preview of work on that host is
/// opened through; 0 is a host that serves no previews.
class DaemonHost {
  const DaemonHost({
    required this.name,
    required this.ssh,
    required this.state,
    required this.socket,
    this.previewPort = 0,
    this.lastError = '',
    this.since = 0,
  });

  final String name;
  final String ssh;
  final String state;
  final String socket;
  final int previewPort;
  final String lastError;

  /// Unix milliseconds: when [`state`] last changed.
  final int since;

  factory DaemonHost.fromJson(Map<String, dynamic> json) => DaemonHost(
    name: json['name'] as String? ?? '',
    ssh: json['ssh'] as String? ?? '',
    state: json['state'] as String? ?? '',
    socket: json['socket'] as String? ?? '',
    previewPort: json['previewPort'] as int? ?? 0,
    lastError: json['lastError'] as String? ?? '',
    since: json['since'] as int? ?? 0,
  );
}
