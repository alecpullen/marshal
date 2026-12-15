import 'dart:convert';

import 'preference_store.dart';

/// A host the person added by its address: the name they gave it, and the URL
/// its proxy publishes (native apps D1).
///
/// It is the app's own host, not the daemon's: it is kept in this device's
/// preferences, beside the appearance and the transcript density, and never
/// written to a `fleet.toml`. That file belongs to the daemon's SSH tunnels,
/// and a host reached over HTTPS has no tunnel to name there.
class UrlHost {
  const UrlHost({required this.name, required this.url});

  final String name;
  final Uri url;

  /// This host as the preferences store it.
  Map<String, String> toJson() => {'name': name, 'url': url.toString()};

  /// The host [json] describes, or null when it does not describe one.
  static UrlHost? fromJson(Object? json) {
    if (json is! Map) return null;
    final name = json['name'];
    final address = json['url'];
    if (name is! String || address is! String) return null;
    final url = Uri.tryParse(address);
    if (name.trim().isEmpty || url == null || !url.hasAuthority) return null;
    return UrlHost(name: name, url: url);
  }

  @override
  String toString() => 'UrlHost($name, $url)';
}

/// The hosts this device reaches at an address of their own, kept in the
/// Studio's preferences (`studio.json` on a desktop, local storage in a
/// browser).
///
/// One key holds them all, as a JSON list, so a read is one lookup and a
/// removal is one write. A store this device does not have keeps nothing: the
/// list is empty, and adding a host changes nothing rather than failing the
/// screen (a refused write keeps the choice for this visit only, exactly as
/// the preference store does).
class UrlHosts {
  UrlHosts(this._store);

  /// The key the list is kept under.
  static const key = 'hosts.url';

  final PreferenceStore? _store;

  /// Whether this build can keep a host at all.
  bool get supported => _store != null;

  /// Every host this device holds, in the order they were added.
  List<UrlHost> read() {
    final text = _store?.read(key);
    if (text == null || text.trim().isEmpty) return const [];
    final Object? decoded;
    try {
      decoded = jsonDecode(text);
    } on FormatException {
      // A value this build did not write is no host it can reach. It is not a
      // reason to fail the screen that lists them.
      return const [];
    }
    if (decoded is! List) return const [];
    return [for (final entry in decoded) ?UrlHost.fromJson(entry)];
  }

  /// Adds [host], replacing one this device already holds under its name: a
  /// name has to mean one host for the switcher to reach it.
  void add(UrlHost host) {
    if (_store == null) return;
    write([
      for (final held in read())
        if (held.name != host.name) held,
      host,
    ]);
  }

  /// Forgets the host named [name]. It is this device's own: nothing is
  /// written to the daemon, and its daemon keeps running.
  void remove(String name) {
    if (_store == null) return;
    write([
      for (final held in read())
        if (held.name != name) held,
    ]);
  }

  /// Replaces the whole list, which is what every change is: the store keeps
  /// strings, so one key holds them all.
  void write(List<UrlHost> hosts) {
    _store?.write(key, jsonEncode([for (final h in hosts) h.toJson()]));
  }
}

/// [text] as the address of a host, or null when it is not one (native apps
/// D1).
///
/// The address is what a proxy publishes as the daemon's `[daemon] web_url`,
/// so it is `https://` followed by a host and, when the proxy mounts it under
/// one, a path. A bare host is completed to `https://` because that is the only
/// address a proxy publishes; a query or a fragment is not part of an address a
/// route is reached on.
Uri? urlHostAddress(String text) {
  final trimmed = text.trim();
  if (trimmed.isEmpty) return null;
  // An address is one token: a space is a person typing words, and dart's
  // parser is lenient enough to read `https://not an address` as a host called
  // `not`. It is refused here rather than saved as one.
  if (RegExp(r'\s').hasMatch(trimmed)) return null;
  final withScheme = trimmed.contains('://') ? trimmed : 'https://$trimmed';
  final url = Uri.tryParse(withScheme);
  if (url == null || url.scheme != 'https' || url.host.isEmpty) return null;
  if (url.hasQuery || url.hasFragment) return null;
  return url.replace(path: url.path.replaceFirst(RegExp(r'/+$'), ''));
}

/// What asking an address for its daemon document answered: the daemon's own
/// version and profile, or why nothing did, in words a form shows as they
/// stand (native apps D2).
class UrlHostAnswer {
  const UrlHostAnswer.answered({required this.version, this.profile = ''})
    : failure = null;

  const UrlHostAnswer.failed(String this.failure) : version = '', profile = '';

  /// The Marshal version that answered, or '' when nothing did.
  final String version;

  /// The profile the daemon reports, or '' when it named none.
  final String profile;

  /// Why nothing answered, in plain words, or null when a daemon did.
  final String? failure;

  /// Whether a Marshal daemon answered.
  bool get ok => failure == null;
}
