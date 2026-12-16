/// One value per host, built on first use and kept (decision 4).
///
/// Automations, Library and Settings each read one host's bridge, so each
/// keeps one set of models per host: opening a place for a host builds its
/// models the first time and opening it again reads the same models, keeping
/// the rows they read and any edit in progress (F7 decision 3).
///
/// A host that leaves the fleet can be forgotten, which disposes its value and
/// drops it, so the next read of that host builds a fresh one. Nothing here
/// watches the fleet: the caller says which hosts are gone.
///
/// A disposed cache must not be used again: it holds nothing, and a value built
/// after it is one nothing would dispose.
class PerHost<T> {
  PerHost(T Function(String host) build, {void Function(T value)? dispose})
    : _build = build,
      _release = dispose;

  /// Builds one host's value, which is where a set of models is made.
  final T Function(String host) _build;

  /// Releases one host's value; absent when there is nothing to release.
  final void Function(T value)? _release;

  final _values = <String, T>{};

  /// [host]'s value, built the first time it is asked for and kept after.
  T of(String host) => _values.putIfAbsent(host, () => _build(host));

  /// Whether [host] already has a value.
  bool holds(String host) => _values.containsKey(host);

  /// Disposes [host]'s value and drops it, leaving every other host alone.
  void forget(String host) {
    if (!_values.containsKey(host)) return;
    final value = _values.remove(host) as T;
    _release?.call(value);
  }

  /// Disposes every value and clears the cache. A second call does nothing.
  void dispose() {
    final values = _values.values.toList(growable: false);
    _values.clear();
    for (final value in values) {
      _release?.call(value);
    }
  }
}

/// One value that needs a host's project, built when the project is known.
///
/// A place can be opened before its host's first read lists a project, and
/// [PerHost] keeps what it built then. The models that read a project are held
/// here inside that set, so they are built when the project arrives rather than
/// against none, and the models beside them keep their rows and any edit in
/// progress.
///
/// The value is kept for the project it was built for: a list that changes
/// afterwards must not drop an edit a person has open.
class ForProject<T extends Object> {
  ForProject(
    T Function(String project) build, {
    void Function(T value)? dispose,
  }) : _build = build,
       _release = dispose;

  /// Builds the value for one project.
  final T Function(String project) _build;

  /// Releases the value; absent when there is nothing to release.
  final void Function(T value)? _release;

  final _values = <String, T>{};

  /// The value for [project], built the first time that project is asked for
  /// and kept after, and null until [project] names one: an empty [project]
  /// is a host that lists none yet.
  ///
  /// Each project keeps its own value, so choosing another project shows that
  /// project's model rather than the first one built.
  T? of(String project) {
    if (project.isEmpty) return null;
    return _values.putIfAbsent(project, () => _build(project));
  }

  /// Disposes every value that was built. A second call does nothing.
  void dispose() {
    final values = _values.values.toList(growable: false);
    _values.clear();
    for (final value in values) {
      _release?.call(value);
    }
  }
}
