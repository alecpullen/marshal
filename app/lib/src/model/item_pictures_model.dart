import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'fleet_store.dart' show describeFailure;

/// One approved picture an item's plan was built from, as a screen draws it.
@immutable
class ItemPictureView {
  const ItemPictureView({
    required this.name,
    required this.sha256,
    this.about = '',
  });

  final String name;
  final String about;
  final String sha256;
}

/// One rendered screen a round left behind: the screen, state, width and
/// theme it was rendered at, and the digests of its before and after pictures.
@immutable
class ItemShotView {
  const ItemShotView({
    required this.screen,
    required this.caseName,
    required this.width,
    required this.theme,
    this.before = '',
    this.after = '',
  });

  final String screen;
  final String caseName;
  final int width;
  final String theme;
  final String before;
  final String after;
}

/// One confirmed fault in a changed picture, as the item shows it.
@immutable
class ItemScreensFaultView {
  const ItemScreensFaultView({
    required this.screen,
    required this.caseName,
    required this.width,
    required this.theme,
    required this.problem,
    this.sure = '',
    this.after = '',
  });

  final String screen;
  final String caseName;
  final int width;
  final String theme;
  final String problem;
  final String sure;
  final String after;

  /// Whether this fault is about [shot].
  bool isAbout(ItemShotView shot) =>
      shot.screen == screen &&
      shot.caseName == caseName &&
      shot.width == width &&
      shot.theme == theme &&
      (after.isEmpty || shot.after == after);
}

/// What the quick look at a round's changed pictures said (own screens V6).
@immutable
class ItemScreensLookView {
  ItemScreensLookView({
    required this.round,
    required this.changed,
    required this.looked,
    List<ItemScreensFaultView> faults = const [],
  }) : _faults = List.unmodifiable(faults);

  final int round;
  final int changed;
  final int looked;
  final List<ItemScreensFaultView> _faults;

  List<ItemScreensFaultView> get faults => _faults;
}

/// What an item's picture read is doing (pictures P5).
enum ItemPicturesKind {
  /// The route has not answered yet.
  loading,

  /// The route answered, and the item has no pictures. An older daemon that
  /// does not serve the route lands here too: the screen draws nothing.
  none,

  /// The item has pictures.
  ready,

  /// The route could not be read.
  error,
}

/// The pictures one work item shows: its approved pictures and the before and
/// after screens its last round left behind (pictures P5).
///
/// A screen never fetches: this model reads the route when the Changes tab
/// opens and again when the item's round changes, and loads each picture's
/// bytes by digest. A failed read keeps the last pictures and says why; an
/// item with none, or an older daemon, holds nothing the screen draws.
class ItemPicturesModel extends ChangeNotifier {
  ItemPicturesModel.withClient(BridgeClient client, {required this.itemId})
    : _client = client,
      _read = null,
      _readPicture = null,
      _readSecondLook = null;

  /// A model whose reads are the caller's own, for a test or a fixture.
  ItemPicturesModel.fromReads({
    required Future<FactoryPictures?> Function() read,
    required Future<Uint8List> Function(String sha) readPicture,
    Future<FactorySecondLook?> Function()? readSecondLook,
    this.itemId = '',
  }) : _client = null,
       // ignore: prefer_initializing_formals
       _read = read,
       // ignore: prefer_initializing_formals
       _readPicture = readPicture,
       // ignore: prefer_initializing_formals
       _readSecondLook = readSecondLook;

  /// A model holding what a caller gives it, for a test or the gallery.
  ItemPicturesModel.seeded({
    this.itemId = '',
    List<ItemPictureView> approved = const [],
    List<ItemShotView> shots = const [],
    Map<String, Uint8List> bytes = const {},
    Map<String, String> failures = const {},
    ItemScreensLookView? screens,
    this.kind = ItemPicturesKind.ready,
    this.failure,
    this.round = 0,
  }) : _client = null,
       _read = null,
       _readPicture = null,
       _readSecondLook = null,
       _approved = [...approved],
       _shots = [...shots],
       // ignore: prefer_initializing_formals
       _screens = screens {
    _bytes.addAll(bytes);
    _failures.addAll(failures);
  }

  final String itemId;
  final BridgeClient? _client;
  final Future<FactoryPictures?> Function()? _read;
  final Future<Uint8List> Function(String sha)? _readPicture;
  final Future<FactorySecondLook?> Function()? _readSecondLook;

  ItemPicturesKind kind = ItemPicturesKind.loading;
  String? failure;
  int round = 0;

  List<ItemPictureView> _approved = const [];
  List<ItemShotView> _shots = const [];
  ItemScreensLookView? _screens;

  /// The approved pictures, in the draft's order.
  List<ItemPictureView> get approved => List.unmodifiable(_approved);

  /// The shots the last round left behind.
  List<ItemShotView> get shots => List.unmodifiable(_shots);

  /// What the quick look at the round's changed pictures said, or null when
  /// it did not run or its read failed.
  ItemScreensLookView? get screens => _screens;

  /// The one line above the rendered pictures saying what was looked at, or
  /// null when no look ran (own screens V6).
  String? get screensLine {
    final look = _screens;
    if (look == null) return null;
    if (look.changed == 0) return 'No pictures to check';
    final faults = look.faults.length;
    final tail = faults == 0 ? 'nothing to check' : '$faults to check';
    if (look.looked < look.changed) {
      return 'Looked at ${look.looked} of ${look.changed} changed pictures: '
          '$tail';
    }
    return 'Looked at ${look.changed} changed pictures: $tail';
  }

  /// The confirmed fault in [shot], or null.
  ItemScreensFaultView? faultOf(ItemShotView shot) {
    for (final fault in _screens?.faults ?? const <ItemScreensFaultView>[]) {
      if (fault.isAbout(shot)) return fault;
    }
    return null;
  }

  final _bytes = <String, Uint8List>{};
  final _failures = <String, String>{};
  final _loading = <String>{};
  final _requested = <String>{};
  bool _disposed = false;
  bool _reading = false;
  bool _reread = false;

  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }

  /// The bytes loaded for [sha], or null while they are still loading or could
  /// not be read.
  Uint8List? bytesOf(String sha) => _bytes[sha];

  /// Whether [sha]'s bytes are being read.
  bool isLoading(String sha) => _loading.contains(sha);

  /// Why [sha]'s bytes could not be read, or null.
  String? failureOf(String sha) => _failures[sha];

  /// Whether [sha] was asked for and the bridge answered nothing: the picture
  /// is missing rather than still loading or failed.
  bool isMissing(String sha) =>
      sha.isNotEmpty &&
      _requested.contains(sha) &&
      !_loading.contains(sha) &&
      !_bytes.containsKey(sha) &&
      !_failures.containsKey(sha);

  /// Reads the item's pictures again. A 404 is an older daemon and draws
  /// nothing; any other failure is an error the screen offers to retry.
  Future<void> read() async {
    if (_disposed) return;
    // A seeded model has no route to read: it keeps what it was given.
    if (_read == null && _client == null) return;
    if (_reading) {
      // A read is already in flight: run once more when it lands, so a round
      // that moved while it was awaiting is not dropped.
      _reread = true;
      return;
    }
    _reading = true;
    kind = ItemPicturesKind.loading;
    failure = null;
    notifyListeners();
    try {
      final body = await _fetch();
      if (_disposed) return;
      if (body == null) {
        _approved = const [];
        _shots = const [];
        _screens = null;
        round = 0;
        kind = ItemPicturesKind.none;
      } else {
        _approved = [
          for (final p in body.approved)
            ItemPictureView(
              name: p.name,
              about: p.about ?? '',
              sha256: p.sha256,
            ),
        ];
        _shots = [
          for (final s in body.shots)
            ItemShotView(
              screen: s.screen,
              caseName: s.case_,
              width: s.width,
              theme: s.theme,
              before: s.before ?? '',
              after: s.after ?? '',
            ),
        ];
        round = body.round ?? 0;
        kind = _approved.isEmpty && _shots.isEmpty
            ? ItemPicturesKind.none
            : ItemPicturesKind.ready;
        // A look kept from an earlier round is not this round's: drop it even
        // if the second-look read then fails. The comparison is monotonic:
        // the pictures' round is the shots record's round, so a look whose
        // review round is newer than the last round that left pictures (a
        // round that changed no screens) is still this item's look and stays.
        if (_screens != null && _screens!.round < round) _screens = null;
        await _readScreens();
      }
      _prune();
    } catch (error) {
      if (_disposed) return;
      failure = describeFailure(error);
      kind = ItemPicturesKind.error;
    } finally {
      _reading = false;
    }
    if (_disposed) return;
    notifyListeners();
    if (_reread) {
      _reread = false;
      await read();
      return;
    }
    if (kind == ItemPicturesKind.ready) {
      for (final sha in _digests()) {
        unawaited(ensure(sha));
      }
    }
  }

  /// Drops the bytes, failures and bookkeeping of digests the item no longer
  /// names, so loaded pictures do not accumulate across rounds.
  void _prune() {
    final live = _digests().toSet();
    _bytes.removeWhere((sha, _) => !live.contains(sha));
    _failures.removeWhere((sha, _) => !live.contains(sha));
    _requested.removeWhere((sha) => !live.contains(sha));
    _loading.removeWhere((sha) => !live.contains(sha));
  }

  Future<FactoryPictures?> _fetch() {
    final read = _read;
    if (read != null) return read();
    final client = _client;
    if (client == null) return Future.value(null);
    return client.factoryItemPictures(itemId);
  }

  /// Reads the second look beside the pictures (own screens V6). A failure is
  /// no opinion: the pictures and whatever look was held stay as they are.
  Future<void> _readScreens() async {
    final read = _readSecondLook;
    final client = _client;
    if (read == null && client == null) return;
    final FactorySecondLook? answer;
    try {
      answer = read != null
          ? await read()
          : await client!.factorySecondLook(itemId);
    } catch (_) {
      return;
    }
    if (_disposed) return;
    final screens = answer?.screens;
    if (screens == null) {
      _screens = null;
      return;
    }
    _screens = ItemScreensLookView(
      round: screens.round,
      changed: screens.changed,
      looked: screens.looked,
      faults: [
        for (final fault in screens.faults)
          ItemScreensFaultView(
            screen: fault.shot.screen,
            caseName: fault.shot.case_,
            width: fault.shot.width,
            theme: fault.shot.theme,
            problem: fault.problem,
            sure: fault.sure ?? '',
            after: fault.shot.after ?? '',
          ),
      ],
    );
  }

  /// The digests the current pictures hold, approved first, then the shots'.
  Iterable<String> _digests() sync* {
    for (final picture in _approved) {
      if (picture.sha256.isNotEmpty) yield picture.sha256;
    }
    for (final shot in _shots) {
      if (shot.before.isNotEmpty) yield shot.before;
      if (shot.after.isNotEmpty) yield shot.after;
    }
  }

  /// Loads [sha]'s bytes once, coalescing an in-flight read. A digest that was
  /// already read is not read again.
  Future<void> ensure(String sha) async {
    if (sha.isEmpty || _disposed) return;
    if (_bytes.containsKey(sha) || _loading.contains(sha)) return;
    final read = _readPicture;
    final client = _client;
    if (read == null && client == null) return;
    _requested.add(sha);
    _loading.add(sha);
    _failures.remove(sha);
    notifyListeners();
    try {
      final bytes = read != null
          ? await read(sha)
          : await client!.factoryItemPicture(itemId, sha);
      if (_disposed) return;
      // The item may have moved to another round while the bytes were read; a
      // digest it no longer names is dropped rather than kept for nothing.
      if (!_digests().contains(sha)) return;
      _bytes[sha] = bytes;
    } catch (error) {
      if (_disposed) return;
      _failures[sha] = describeFailure(error);
    } finally {
      _loading.remove(sha);
    }
    if (!_disposed) notifyListeners();
  }

  /// Tries one picture again after its read failed.
  Future<void> retry(String sha) {
    _failures.remove(sha);
    return ensure(sha);
  }
}
