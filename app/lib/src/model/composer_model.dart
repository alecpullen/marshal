// The routes are named for what they do and their fields stay private, so the
// parameters cannot be initializing formals: Dart has no private named
// parameter.
// ignore_for_file: prefer_initializing_formals

import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'fleet_store.dart' show describeFailure;
import 'place.dart';
import 'request_id.dart';
import 'thread_view_state.dart';
import 'threads_model.dart' show TalkRefusal;

/// Where an independent send stands once the daemon has answered it, when the
/// answer was not a plain acceptance (durable restart, plan 6 task 3).
///
/// The distinction is the whole point of the receipt: a daemon that is
/// updating can either *record* the work durably and start it later, or
/// *refuse* it before its first side effect. Only the first may be called
/// queued, because only the first proves the work survived; the second leaves
/// the text exactly where it was, on this device.
enum DraftPlacement {
  /// The daemon durably recorded the submission (a persisted held entry) and
  /// will start it once the update finishes.
  queued,

  /// The daemon refused it before any side effect. Nothing was recorded.
  kept,
}

/// What became of the draft an independent send carried, as one line the
/// originating composer draws beside its own field (plan 6 task 3).
///
/// It names the host that answered, so a receipt recorded through one host is
/// never redrawn as another's: a composer is one thread on one daemon, and the
/// words it draws carry that daemon's name rather than whichever host the
/// window happens to have in scope now.
@immutable
class DraftReceipt {
  const DraftReceipt({
    required this.placement,
    required this.host,
    this.queuedID,
    this.drainID,
  });

  /// Where the send stands.
  final DraftPlacement placement;

  /// The host whose daemon answered. Empty when the composer was built without
  /// one, and the words then name no host rather than guessing.
  final String host;

  /// The daemon's own record of the work, for a send it durably queued. It is
  /// drawn once, so the same id cannot read as two receipts.
  final String? queuedID;

  /// The drain that deferred it, when the daemon named one.
  final String? drainID;

  /// Whether the daemon durably recorded the work.
  bool get queued => placement == DraftPlacement.queued;

  /// Whether the text never left this device.
  bool get kept => placement == DraftPlacement.kept;

  /// The line the composer draws. A queued send names its host because the
  /// person's next question is which machine is holding it; a kept draft is
  /// always this device's, and says so.
  String get words => !queued
      ? 'Draft kept on this device'
      : (host.isEmpty ? 'Queued' : 'Queued on $host');

  /// Where that host's own update detail is, for a composer that can leave its
  /// place. Null when this composer was built without a host to open.
  Place? get place => host.isEmpty
      ? null
      : Place(PlaceKind.settings, host: host, section: 'hosts');

  @override
  String toString() => queued
      ? 'DraftReceipt(queued $queuedID on $host)'
      : 'DraftReceipt(kept on $host)';
}

/// A command's answer as the composer draws it: paragraphs of text, or a panel
/// with a title, rows and a footer.
///
/// It is the model's own shape, not the wire's, because `lib/src/ui` reads
/// `model/` and never `client/` (`test/boundary_test.dart`). A command's
/// [CommandResult] is copied into this one when it runs.
@immutable
class CommandOutput {
  const CommandOutput({
    this.text,
    this.title,
    this.footer,
    this.rows = const [],
  });

  /// The command's text, if it answered with prose.
  final String? text;

  /// The panel's title, if it answered with a panel.
  final String? title;

  /// The panel's closing line.
  final String? footer;

  /// The panel's rows, in its own order.
  final List<CommandOutputRow> rows;

  bool get hasText => (text ?? '').trim().isNotEmpty;
  bool get hasPanel => title != null || footer != null || rows.isNotEmpty;
}

/// One row of a command's panel: a section header, or a title with its detail.
/// A row's action and drill-ins are the terminal's and are not carried here.
@immutable
class CommandOutputRow {
  const CommandOutputRow({this.header, this.text, this.detail});

  final String? header;
  final String? text;
  final String? detail;

  bool get isHeader => (header ?? '').isNotEmpty;
}

/// One line typed as a command: its name, without the slash, and the words
/// that followed it.
@immutable
class CommandLine {
  const CommandLine(this.name, this.args);

  final String name;
  final List<String> args;
}

/// Parses "/name arg arg" into its name and arguments, split as the terminal
/// splits them, or null when the text is not a command line.
CommandLine? parseCommandLine(String text) {
  final trimmed = text.trim();
  if (!trimmed.startsWith('/')) return null;
  final parts = [
    for (final part in trimmed.substring(1).split(RegExp(r'\s+')))
      if (part.isNotEmpty) part,
  ];
  if (parts.isEmpty) return null;
  return CommandLine(parts.first, parts.skip(1).toList());
}

/// What an open suggestion menu is offering (composer decision 2 and 3).
enum SuggestionSource {
  /// The session's slash commands, opened by a leading "/".
  command,

  /// The files in the thread's work, opened by "@".
  file,
}

/// One row of the open suggestion menu: what choosing it inserts or runs, and
/// the line that says what it is.
@immutable
class SuggestionItem {
  const SuggestionItem({required this.title, required this.value, this.detail});

  /// What the row shows, in mono: "/help", "lib/src/main.dart".
  final String title;

  /// What the row stands for: the command's name without its slash, or the
  /// file's path relative to the session's directory.
  final String value;

  /// What it is, one line, or null for none.
  final String? detail;
}

/// The suggestion menu's open state, or null when no menu is open.
///
/// It is derived from the text on every change and holds no state of its own
/// beyond the selected row, so the field's own text is always the authority
/// on what is offered.
@immutable
class Suggestions {
  const Suggestions({
    required this.source,
    required this.items,
    required this.query,
    this.selected = 0,
    this.error,
    this.loading = false,
  });

  final SuggestionSource source;
  final List<SuggestionItem> items;

  /// What was typed after the opening character, which the items matched.
  final String query;

  /// The selected row's index.
  final int selected;

  /// Why the list could not be read, in words. A list that failed says so
  /// where its rows would be, rather than opening an empty menu.
  final String? error;

  /// Whether a list is still being read. The menu says so rather than calling
  /// a list it does not hold yet "no matches".
  final bool loading;

  bool get isEmpty => items.isEmpty;

  /// The same list with another row selected, or this one when [index] is not
  /// a row it has.
  Suggestions withSelected(int index) => index < 0 || index >= items.length
      ? this
      : Suggestions(
          source: source,
          items: items,
          query: query,
          selected: index,
          error: error,
          loading: loading,
        );
}

/// One thread's composer: whether a turn is running, whether the session can
/// only be read, and the routes a send, a stop and a mode change post.
///
/// The routes are functions rather than a client so a test drives every
/// outcome — accepted, refused, read-only — with no socket (model/README.md).
/// The draft belongs to the thread, in [ThreadViewState], so it survives a
/// reconnect and a screen that rebuilds.
///
/// When the daemon records ordinary sends (the receipt routes are supplied and
/// it advertises them), a send carries a request ID the bridge admits under,
/// and its outcome is the bridge's receipt rather than a guess. The ID is kept
/// with the draft *before* the first attempt, so a reconnect can ask what
/// became of the send instead of inviting a second one (remote Studio F12).
class ComposerModel extends ChangeNotifier {
  ComposerModel({
    required Future<void> Function(String text) prompt,
    required Future<void> Function(String text) steer,
    required Future<void> Function() cancel,
    required Future<void> Function(String mode) setMode,
    required Future<AccessState> Function() access,
    required this.view,
    bool running = false,
    bool readOnly = false,
    String? readOnlyReason,
    String permissionMode = 'Ask',
    String? model,
    String host = '',
    Future<SendReply> Function(String text, String requestID)? recordPrompt,
    Future<SendReply> Function(String text, String requestID)? recordSteer,
    Future<SendReceipt?> Function(SendOperation operation, String requestID)?
    receipt,
    Future<bool> Function()? recordsSends,
    String Function()? newRequestID,
    Future<CommandList> Function()? commands,
    Future<CommandResult> Function(String name, List<String> args)? runCommand,
    Iterable<String> Function()? files,
    Future<void> Function(PromptRequest request)? promptRequest,
    Future<SendReply> Function(PromptRequest request, String requestID)?
    recordPromptRequest,
    Future<({String name, Uint8List bytes})?> Function()? pick,
    Future<String?> Function()? limitedTo,
  }) : _prompt = prompt,
       _readLimit = limitedTo,
       _steer = steer,
       _cancel = cancel,
       _setMode = setMode,
       _access = access,
       _recordPrompt = recordPrompt,
       _recordSteer = recordSteer,
       _receipt = receipt,
       _recordsSends = recordsSends,
       _newRequestID = newRequestID ?? (() => mintRequestId('send')),
       _commandsRoute = commands,
       _runCommandRoute = runCommand,
       _filesRoute = files,
       _promptRequestRoute = promptRequest,
       _recordPromptRequestRoute = recordPromptRequest,
       _pickRoute = pick,
       _host = host,
       _running = running,
       _readOnly = readOnly,
       _readOnlyReason = readOnlyReason,
       _permissionMode = permissionMode,
       _model = model {
    // A composer opened over a thread that still has a send outstanding is
    // what a reconnect builds, and it owes that send a reconciliation: this is
    // where "reconcile on reconnect" actually happens.
    if (_recordsSends != null || _receipt != null) _prime();
    unawaited(_refreshLimit());
  }

  /// The composer that drives one session's own routes.
  ///
  /// A daemon that keeps receipts answers a send with its receipt, and the
  /// composer records the request ID with the draft as it posts it. A daemon
  /// older than receipts advertises none, and the composer then sends exactly
  /// as it did before: one ID-less send, and a retry that is a new send.
  factory ComposerModel.forSession(
    BridgeClient client,
    String sessionId, {
    required ThreadViewState view,
    bool running = false,
    String host = '',
    Iterable<String> Function()? files,
    Future<({String name, Uint8List bytes})?> Function()? pick,
    Future<String?> Function()? limitedTo,
  }) {
    // The thread's draft is kept on the daemon too, so the same reply can be
    // finished on another device (remote Studio plan 3 task 2). A daemon
    // without the store answers nothing and the text stays local; the read is
    // started here, unawaited, so opening a thread is never blocked by it.
    unawaited(
      view.shareDraft(
        SharedDraftRoutes.forThread(
          client,
          workKind: 'session',
          workID: sessionId,
        ),
      ),
    );
    return ComposerModel(
      limitedTo: limitedTo,
      prompt: (text) => client.prompt(sessionId, PromptRequest(text: text)),
      steer: (text) => client.steer(sessionId, SteerRequest(text: text)),
      cancel: () => client.cancel(sessionId),
      setMode: (mode) => client.setMode(sessionId, ModeRequest(mode: mode)),
      access: () => client.access(sessionId),
      // A send that mentions files or carries attachments posts its whole
      // request; the text-only route stays for a composer wired without them.
      promptRequest: (request) => client.prompt(sessionId, request),
      recordPromptRequest: (request, requestID) => client.recordPrompt(
        sessionId,
        PromptRequest(
          text: request.text,
          requestID: requestID,
          links: request.links,
          attachments: request.attachments,
        ),
      ),
      recordPrompt: (text, requestID) => client.recordPrompt(
        sessionId,
        PromptRequest(text: text, requestID: requestID),
      ),
      recordSteer: (text, requestID) => client.recordSteer(
        sessionId,
        SteerRequest(text: text, requestID: requestID),
      ),
      receipt: (operation, requestID) =>
          client.sendReceipt(sessionId, operation, requestID),
      recordsSends: client.recordsSends,
      commands: () => client.commands(sessionId),
      runCommand: (name, args) => client.runCommand(sessionId, name, args),
      files: files,
      pick: pick,
      view: view,
      running: running,
      host: host,
    );
  }

  /// A composer holding what a caller gives it, for a test or the gallery: it
  /// posts nothing, and draws the receipt it was handed.
  factory ComposerModel.fixture({
    required ThreadViewState view,
    DraftReceipt? draftReceipt,
    bool running = false,
    bool readOnly = false,
    String host = '',
    CommandOutput? lastResult,
    String? lastResultCommand,
    String? failure,
    String? limitedTo,
  }) {
    final model = ComposerModel(
      prompt: (_) async {},
      steer: (_) async {},
      cancel: () async {},
      setMode: (_) async {},
      access: () async => const AccessState(
        mode: 'act',
        auto: false,
        system: false,
        revision: 1,
      ),
      view: view,
      running: running,
      readOnly: readOnly,
      host: host,
    );
    model
      .._draftReceipt = draftReceipt
      .._lastResult = lastResult
      .._lastResultCommand = lastResultCommand
      .._limitedTo = limitedTo
      .._failure = failure;
    return model;
  }

  /// The thread whose draft this composer keeps.
  final ThreadViewState view;

  final Future<void> Function(String text) _prompt;
  final Future<void> Function(String text) _steer;
  final Future<void> Function() _cancel;
  final Future<void> Function(String mode) _setMode;
  final Future<AccessState> Function() _access;

  /// The routes that record a send under a request ID, or null on a bridge
  /// built without receipts. They are separate from [_prompt] and [_steer] so
  /// the plain pair keeps working exactly as it did.
  final Future<SendReply> Function(String text, String requestID)?
  _recordPrompt;
  final Future<SendReply> Function(String text, String requestID)? _recordSteer;

  /// The lookup a reconnect reconciles a pending send with.
  final Future<SendReceipt?> Function(
    SendOperation operation,
    String requestID,
  )?
  _receipt;

  /// Whether the daemon advertises receipt support, asked once. Null while it
  /// has not been asked; a false answer keeps a retry from being offered as
  /// safe, because on such a bridge it is not.
  final Future<bool> Function()? _recordsSends;

  /// Mints the request ID a send is admitted under.
  final String Function() _newRequestID;

  /// The host whose daemon this composer posts to, as the fleet names it. The
  /// receipt names it, and a composer built for another host therefore cannot
  /// redraw this one's receipt as its own.
  final String _host;

  bool _running;
  bool _cancellationRequested = false;
  bool _readOnly;
  String? _readOnlyReason;
  String _permissionMode;
  String? _model;
  String? _failure;
  DraftReceipt? _draftReceipt;
  SendReceiptState? _lastReceiptState;
  bool? _receiptsAvailable;

  /// The route that lists the session's commands, and the one that runs one.
  /// Both are null on a composer built without them, which offers no command
  /// menu at all.
  final Future<CommandList> Function()? _commandsRoute;
  final Future<CommandResult> Function(String name, List<String> args)?
  _runCommandRoute;

  /// The paths a mention menu offers, read when the menu opens so a thread
  /// whose files were read after it opened still offers them. Null on a
  /// composer with no file list, which types "@" and offers nothing.
  Iterable<String> Function()? _filesRoute;

  /// The routes that carry a whole prompt — its text, the files the person
  /// mentioned and the text files they attached. Null on a composer wired only
  /// for text, which then sends exactly as it did before.
  final Future<void> Function(PromptRequest request)? _promptRequestRoute;
  final Future<SendReply> Function(PromptRequest request, String requestID)?
  _recordPromptRequestRoute;

  /// The files the person mentioned, as paths relative to the session's
  /// directory, in the order they were chosen.
  final List<String> _mentions = [];

  /// The picker the host supplies, or null on a build with none: a test and a
  /// build without a file dialog both still attach by name and bytes.
  final Future<({String name, Uint8List bytes})?> Function()? _pickRoute;

  /// The text files this send will carry, in the order they were attached.
  final List<PromptFile> _attachments = [];

  /// The commands this session offers. Asked once per thread, the first time
  /// the command menu opens.
  List<CommandInfo> _commands = const [];
  Future<void>? _commandsLoad;
  bool _commandsLoading = false;
  String? _commandsError;

  /// The open suggestion menu, or null when none is open.
  Suggestions? _suggestions;

  /// The field text the open menu was derived from. It is the model's own
  /// copy because the widget reports a change before it writes the thread's
  /// draft, so reading the draft here would rebuild the menu from the text the
  /// person has already moved past.
  String _menuText = '';

  /// The last command's output, shown under the composer until it is
  /// dismissed or another command runs.
  CommandOutput? _lastResult;

  /// The name of the command [lastResult] belongs to, so a panel can say which
  /// command produced it.
  String? _lastResultCommand;

  /// Whether a turn is running: a send steers, and Stop is offered.
  bool get running => _running;

  /// Whether a stop has been asked for and the session has not yet reported
  /// that the turn ended.
  ///
  /// Cancelling is a request, so Steer and Stop stay offered and the composer
  /// says it is waiting. Only [setRunning] with the session's own report
  /// confirms the stop.
  bool get cancellationRequested => _cancellationRequested;

  /// Whether the session can only be read. The composer is then one line
  /// saying why (spec decision 12).
  bool get readOnly => _readOnly;

  /// Whose account this conversation runs on, when only they may send a
  /// message on it and that is not the person here; null when they may.
  /// Stopping and answering stay theirs either way.
  String? get limitedTo => _limitedTo;
  String? _limitedTo;
  final Future<String?> Function()? _readLimit;

  Future<void> _refreshLimit() async {
    final read = _readLimit;
    if (read == null) return;
    final name = await read();
    if (_disposed || name == _limitedTo) return;
    _limitedTo = name;
    notifyListeners();
  }

  /// Why the session is read-only, in words.
  String? get readOnlyReason => _readOnlyReason;

  /// The permission mode chip's label.
  String get permissionMode => _permissionMode;

  /// The model chip's label, or null for no chip.
  String? get model => _model;

  /// Why the last send failed, in the bridge's words.
  String? get failure => _failure;

  /// The failure a transcript has drawn under its own message.
  String? _onMessage;

  /// Whether [failure] is already said under the message it is about.
  bool get failureOnMessage => _failure != null && _failure == _onMessage;

  /// What became of the last independent send when a daemon that is updating
  /// answered it (durable restart, plan 6 task 3), or null when the answer was
  /// an ordinary acceptance or no send has been made.
  ///
  /// Only a send the daemon durably recorded reads as queued; a refusal, a
  /// lost answer and a timeout keep the draft and say so instead. It belongs to
  /// this thread's host, so a composer built for another host never redraws it.
  DraftReceipt? get draftReceipt => _draftReceipt;

  /// How far the bridge last reported the draft's last send got (design.md
  /// D4), or null when the bridge reported none: a receipt's `dispatched` and
  /// `completed` are the send reaching the runtime, which a submission alone
  /// never says. It is the bridge's own state word, never a derived one.
  SendReceiptState? get lastReceiptState => _lastReceiptState;

  /// Whether the bridge's last report says the draft's last send reached the
  /// runtime (design.md D4): a receipt's `dispatched` or `completed` state,
  /// which an admission alone does not say. It is false when the bridge
  /// reported no receipt, an admission, a refusal or an unknown outcome.
  bool get sendDelivered =>
      _lastReceiptState == SendReceiptState.sendDispatched ||
      _lastReceiptState == SendReceiptState.sendCompleted;

  /// The commands this session offers, in the agent's order. Empty until the
  /// menu first opens, and on a composer built without the command routes.
  List<CommandInfo> get commands => _commands;

  /// Whether the command list is being read.
  bool get commandsLoading => _commandsLoading;

  /// Why the command list could not be read, in words. The menu says so where
  /// its rows would be rather than opening empty.
  String? get commandsError => _commandsError;

  /// The open suggestion menu, or null when none is open.
  Suggestions? get suggestions => _suggestions;

  /// The last command's output, drawn under the composer until it is
  /// dismissed.
  CommandOutput? get lastResult => _lastResult;

  /// The name of the command [lastResult] belongs to.
  String? get lastResultCommand => _lastResultCommand;

  /// Whether this composer offers a command menu at all.
  bool get offersCommands => _commandsRoute != null;

  /// Whether this composer offers a mention menu at all: a thread with no
  /// file list types "@" and offers nothing.
  bool get offersMentions => _filesRoute != null;

  /// Hands the composer the file paths its "@" menu searches.
  ///
  /// It is a supplier rather than a list because a thread's files are read
  /// lazily: the screen that owns the files model passes its own reader, and a
  /// directory opened after the composer was built is offered without the
  /// composer hearing about it.
  void setFiles(Iterable<String> Function()? paths) {
    _filesRoute = paths;
    notifyListeners();
  }

  /// The files the person mentioned, in the order they were chosen, as paths
  /// relative to the session's directory.
  List<String> get mentions => List.unmodifiable(_mentions);

  /// Removes one mention. The text is untouched: a chip is a reference to a
  /// file, not part of the sentence.
  void removeMention(String path) {
    if (!_mentions.remove(path)) return;
    notifyListeners();
  }

  /// The most one attached file may be: 256 KiB of text.
  static const int attachmentLimit = 256 * 1024;

  /// The most all attached files may be together: 1 MiB of text.
  static const int attachmentsLimit = 1024 * 1024;

  /// What a person reads when the file they chose is not text (decision 4).
  static const String notTextWords =
      'Only text files can be attached. Images come with external agents.';

  /// The text files this send will carry, in the order they were attached.
  List<PromptFile> get attachments => List.unmodifiable(_attachments);

  /// Removes one attachment by its place in the list, which is what its chip
  /// stands for: two files may be attached under one name.
  void removeAttachment(int index) {
    if (index < 0 || index >= _attachments.length) return;
    _attachments.removeAt(index);
    notifyListeners();
  }

  /// Attaches one chosen file, or refuses it and says why in [failure].
  ///
  /// A text file is one whose bytes decode as UTF-8 and hold no NUL: a binary
  /// that happened to decode would still put a NUL into the turn. The limits
  /// keep a turn a prompt rather than an upload — 256 KiB for one file and
  /// 1 MiB for all of them — and a refusal names the one it crossed.
  bool attach(String name, Uint8List bytes) {
    _failure = null;
    if (bytes.contains(0)) return _refuseAttachment(notTextWords);
    final String text;
    try {
      text = utf8.decode(bytes);
    } on FormatException {
      return _refuseAttachment(notTextWords);
    }
    if (bytes.length > attachmentLimit) {
      return _refuseAttachment(
        '$name is ${_size(bytes.length)}; a file may be at most '
        '${_size(attachmentLimit)}.',
      );
    }
    final total = _attachedBytes + bytes.length;
    if (total > attachmentsLimit) {
      return _refuseAttachment(
        'Attachments may total at most ${_size(attachmentsLimit)}; $name would '
        'make ${_size(total)}.',
      );
    }
    _attachments.add(PromptFile(name: name, text: text));
    notifyListeners();
    return true;
  }

  /// Opens the host's file dialog and attaches what it chose. A cancelled
  /// dialog attaches nothing and says nothing.
  Future<void> pickAndAttach() async {
    final pick = _pickRoute;
    if (pick == null || _readOnly) return;
    try {
      final chosen = await pick();
      // The dialog outlives the thread: a composer closed while it was open
      // must not attach into a model that is gone.
      if (_disposed || chosen == null) return;
      attach(chosen.name, chosen.bytes);
    } catch (error) {
      if (_disposed) return;
      _failure = _words(error);
      notifyListeners();
    }
  }

  /// The bytes the attachments hold, which is what the total limit counts.
  int get _attachedBytes =>
      _attachments.fold(0, (sum, file) => sum + utf8.encode(file.text).length);

  bool _refuseAttachment(String words) {
    _failure = words;
    notifyListeners();
    return false;
  }

  /// A size in the words a person reads: KiB under a mebibyte, MiB above it.
  static String sizeWords(int bytes) => _size(bytes);

  /// The bytes one attached file holds.
  ///
  /// It is the size the file was attached at: the text was decoded from exactly
  /// those bytes, and UTF-8 re-encodes to the same count. It is not
  /// [String.length], which counts UTF-16 code units and so understates any
  /// non-ASCII file beside the attachment limit that actually applies.
  static int attachmentBytes(PromptFile file) => utf8.encode(file.text).length;

  static String _size(int bytes) {
    // Rounded up, never to the nearest unit: a file one byte past a limit must
    // not read as exactly that limit in the words that refuse it, and a
    // person's only question about a refusal is which bound it crossed.
    if (bytes >= 1024 * 1024) {
      return '${(bytes / (1024 * 1024)).ceil()} MiB';
    }
    if (bytes >= 1024) return '${(bytes / 1024).ceil()} KiB';
    // A file smaller than a kibibyte is counted in bytes: "0 KiB" would be a
    // size nobody can act on.
    return '$bytes B';
  }

  /// Reads the session's commands, once per thread.
  ///
  /// It runs when the command menu first opens rather than when the thread
  /// opens: a person who never types "/" never pays for the list, and the
  /// agent is not asked the question it would have to answer at every attach.
  ///
  /// It is one future, kept, so a caller that needs the list — the menu opening
  /// and a typed command both — waits for the same read instead of starting a
  /// second one.
  Future<void> loadCommands() {
    return _commandsLoad ??= _readCommands();
  }

  Future<void> _readCommands() async {
    final route = _commandsRoute;
    if (route == null) return;
    _commandsLoading = true;
    _commandsError = null;
    // The menu says it is loading from this moment: rebuilding it here is what
    // replaces "No matches" with the loading words before the read returns.
    _refreshMenu();
    notifyListeners();
    try {
      final list = await route();
      if (_disposed) return;
      _commands = list.commands;
    } catch (error) {
      if (_disposed) return;
      _commandsError = _words(error);
    }
    _commandsLoading = false;
    _refreshMenu();
    notifyListeners();
  }

  /// The field's text changed: open, filter or close the suggestion menu.
  ///
  /// The menu is derived from the text alone, so the field's own draft stays
  /// the authority on what is offered and a reconnect that restores a draft
  /// restores its menu too.
  void draftChanged(String text) {
    _menuText = text;
    final before = _suggestions;
    final after = _menuFor(text);
    if (after == null && before == null) return;
    if (after != null &&
        before != null &&
        after.source == before.source &&
        after.query == before.query &&
        after.loading == before.loading) {
      return;
    }
    _suggestions = after;
    // The command list is asked for the first time the menu opens, which is
    // the first moment it is needed.
    if (after != null &&
        after.source == SuggestionSource.command &&
        _commandsLoad == null) {
      unawaited(loadCommands());
    }
    notifyListeners();
  }

  /// The menu for one text, or null when it offers nothing.
  Suggestions? _menuFor(String text) {
    // A command is only offered at the start of the field: a "/" mid-sentence
    // is part of the sentence, not the beginning of a command.
    if (text.startsWith('/') && offersCommands) {
      final word = text.split(RegExp(r'\s+')).first;
      final query = word.substring(1);
      final items = [
        for (final command in _commands)
          // `hidden` is the wire's own flag and is absent when false.
          if (command.hidden != true && command.name.startsWith(query))
            SuggestionItem(
              title: '/${command.name}',
              value: command.name,
              detail: command.description,
            ),
      ];
      return Suggestions(
        source: SuggestionSource.command,
        items: items,
        query: query,
        error: _commandsError,
        // A list still being read is not one that matched nothing: the menu
        // says it is loading rather than "No matches", and Enter falls back to
        // running the line the person typed.
        loading: _commandsLoading,
      );
    }
    return _fileMenu(text);
  }

  /// The mention menu for one text, or null when the "@" it holds is not being
  /// typed or there is nothing to offer.
  ///
  /// A mention is the last "@" with no whitespace after it, and it has to
  /// start a word: an address in a sentence is not a mention, and neither is
  /// an "@" the person has finished typing.
  Suggestions? _fileMenu(String text) {
    if (!offersMentions) return null;
    final at = text.lastIndexOf('@');
    if (at < 0) return null;
    if (at > 0 && !RegExp(r'\s').hasMatch(text[at - 1])) return null;
    final query = text.substring(at + 1);
    if (query.contains(RegExp(r'\s'))) return null;
    final paths = _filesRoute?.call() ?? const <String>[];
    if (paths.isEmpty) return null;
    final ranked = <String, int>{};
    for (final path in paths) {
      // The bridge refuses a link whose path holds ".." (the session refuses
      // such a file: URI itself), so offering one would let a person chip a
      // file and only then be turned away. Paths the work lists cannot
      // normally contain it; this is the menu agreeing with the bridge.
      if (path.contains('..')) continue;
      final base = path.split('/').last;
      final rank = base.startsWith(query)
          ? 0
          : (base.contains(query) ? 1 : (path.contains(query) ? 2 : -1));
      if (rank >= 0) ranked[path] = rank;
    }
    final ordered = ranked.keys.toList()
      ..sort((a, b) {
        final byRank = ranked[a]!.compareTo(ranked[b]!);
        return byRank != 0 ? byRank : a.compareTo(b);
      });
    return Suggestions(
      source: SuggestionSource.file,
      items: [
        for (final path in ordered.take(mentionLimit))
          SuggestionItem(title: path, value: path),
      ],
      query: query,
    );
  }

  /// The most paths a mention menu lists, however many match: a list longer
  /// than this is one the person narrows with another letter.
  static const int mentionLimit = 50;

  /// Rebuilds the open menu after what it lists changed, leaving it closed
  /// when it was closed.
  void _refreshMenu() {
    if (_suggestions == null) return;
    final menu = _menuFor(_menuText);
    _suggestions = menu?.withSelected(_suggestions!.selected);
    if (_suggestions == null) return;
    // A list that was reloaded keeps the row the keyboard had, unless the list
    // it now shows is shorter than that.
    final selected = _suggestions!.selected;
    if (selected >= _suggestions!.items.length &&
        _suggestions!.items.isNotEmpty) {
      _suggestions = _suggestions!.withSelected(0);
    }
  }

  /// Selects another row of the open menu.
  void moveSuggestion(int index) {
    final menu = _suggestions;
    if (menu == null || menu.items.isEmpty) return;
    final count = menu.items.length;
    final wrapped = ((index % count) + count) % count;
    _suggestions = menu.withSelected(wrapped);
    notifyListeners();
  }

  /// Closes the menu without choosing anything.
  void dismissSuggestions() {
    if (_suggestions == null) return;
    _suggestions = null;
    notifyListeners();
  }

  /// Chooses one row of the open menu.
  ///
  /// A prompt command is the person's own turn, so its body replaces the draft
  /// and nothing is run: they read it, change it if they want, and send it. A
  /// headless command runs, with the words that followed its name as
  /// arguments, and its output is drawn under the field.
  ///
  /// The words that follow a *partial* name still belong to the command they
  /// narrowed to: typing "/h models" and choosing /help runs help with
  /// "models", not help with nothing.
  Future<void> chooseSuggestion(int index) async {
    final menu = _suggestions;
    if (menu == null || menu.items.isEmpty) return;
    final item = menu.items[index.clamp(0, menu.items.length - 1)];
    dismissSuggestions();
    switch (menu.source) {
      case SuggestionSource.command:
        final command = _commandNamed(item.value);
        final body = command?.promptBody;
        if (body != null && body.isNotEmpty) {
          // The body is the turn, with the words typed after the name
          // appended as the terminal appends them.
          final tail = _argumentTail(_menuText);
          view.draft = tail.isEmpty ? body : '$body\n\n$tail';
          notifyListeners();
          return;
        }
        await runCommand(
          item.value,
          _argumentsAfter(_menuText, item.value),
          line: _menuText,
        );
      case SuggestionSource.file:
        // A chip is the reference: the "@query" that asked for the file is
        // removed from the text — the path itself is carried in the request,
        // so the sentence keeps its shape and the file keeps its path.
        final at = _menuText.lastIndexOf('@');
        view.draft = at < 0 ? '' : _menuText.substring(0, at).trimRight();
        if (!_mentions.contains(item.value)) _mentions.add(item.value);
        notifyListeners();
    }
  }

  /// A command's answer, as the composer draws it.
  static CommandOutput _outputOf(CommandResult result) {
    final doc = result.doc;
    return CommandOutput(
      text: result.text,
      title: doc?.title,
      footer: doc?.footer,
      rows: [
        for (final row in doc?.rows ?? const <WireRow>[])
          CommandOutputRow(
            header: row.header,
            text: row.text,
            detail: row.detail,
          ),
      ],
    );
  }

  /// The command of this name, or null when the list does not have it.
  CommandInfo? _commandNamed(String name) {
    for (final command in _commands) {
      if (command.name == name) return command;
    }
    return null;
  }

  /// Runs one of the session's commands and draws what it produced.
  ///
  /// A command refused because a turn is running is not a failure of the
  /// command: the bridge's own words say to wait, and they are drawn as the
  /// composer's failure line, which is where the person is looking.
  ///
  /// [line] is the text that asked for it, captured before the round trip: a
  /// command clears that line and only that line, so a sentence typed while it
  /// was running is not the command's to erase.
  Future<void> runCommand(
    String name,
    List<String> args, {
    String? line,
  }) async {
    final route = _runCommandRoute;
    if (route == null || _readOnly) return;
    // Captured before the await: the field may have moved on by the answer.
    final asked = line ?? view.draft;
    _failure = null;
    _lastResult = null;
    _lastResultCommand = null;
    _suggestions = null;
    notifyListeners();
    try {
      final result = await route(name, args);
      // The thread may have closed while the command ran: nothing is left to
      // draw its answer on.
      if (_disposed) return;
      _lastResult = _outputOf(result);
      _lastResultCommand = name;
      // Running a command clears the line that asked for it, so the field is
      // ready for what comes next. A command transmits no chips, so none are
      // consumed.
      _clearDraft(asked);
    } catch (error) {
      if (_disposed) return;
      _failure = _words(error);
    }
    notifyListeners();
  }

  /// Dismisses the last command's output.
  void dismissResult() {
    if (_lastResult == null && _lastResultCommand == null) return;
    _lastResult = null;
    _lastResultCommand = null;
    notifyListeners();
  }

  /// The words that followed a command's name on the line that ran it.
  ///
  /// The name as typed may be a prefix of the command it narrowed to ("/h
  /// models" choosing /help), and the arguments still belong to that command.
  static List<String> _argumentsAfter(String text, String name) {
    final rest = parseCommandLine(text);
    if (rest == null || !name.startsWith(rest.name)) return const [];
    return rest.args;
  }

  /// The words after the command's name as typed: whitespace and quoting kept,
  /// which is how the terminal appends them to a prompt command's body.
  static String _argumentTail(String text) {
    final trimmed = text.trim();
    if (!trimmed.startsWith('/')) return '';
    final body = trimmed.substring(1);
    final name = body.split(RegExp(r'\s+')).first;
    if (name.length >= body.length) return '';
    return body.substring(name.length).trim();
  }

  /// Takes the running flag from what the session reports, so a screen that
  /// reopens a live thread offers Steer and Stop.
  ///
  /// This is the only confirmation of a stop: taking the session's report
  /// clears any cancellation the composer asked for.
  void setRunning(bool running) {
    // A report that the turn is still running does not confirm a stop: only
    // the session saying it ended clears the request. An unchanged false
    // report may still be that confirmation, so it is not short-circuited.
    if (_running == running && (running || !_cancellationRequested)) return;
    _running = running;
    if (!running) _cancellationRequested = false;
    notifyListeners();
    // A turn starting or ending is when a limit set elsewhere is noticed.
    unawaited(_refreshLimit());
  }

  /// Sends the draft: a steer while a turn runs, a prompt otherwise.
  ///
  /// A prompt starts a turn, so the composer becomes a controller of it; the
  /// draft is cleared only once the bridge accepted it.
  ///
  /// When this daemon records sends, the draft's request ID is kept with the
  /// draft *before* the attempt and the answer is the bridge's receipt: an
  /// accepted send clears the draft, a send the bridge cannot prove keeps it,
  /// and a send refused as a conflict keeps it too. When it does not, the
  /// plain routes run exactly as they did before receipts existed.
  Future<void> send(String text) async {
    final typed = text.trim();
    // A send carrying only an attachment or a mentioned file has no words.
    // The bridge refuses a prompt whose text is empty, so chips alone carry
    // a sentence naming what the person picked beside them. A steer carries
    // words only (its chips stay for the next prompt), so a steer with no
    // words sends nothing rather than a sentence about chips it does not
    // carry.
    final carriesChips = _attachments.isNotEmpty || _mentions.isNotEmpty;
    final message = typed.isEmpty && carriesChips && !_running
        ? chipWords(
            attachments: _attachments.length,
            mentions: _mentions.length,
          )
        : typed;
    // One send at a time. Two taps a frame apart would both read `_running`
    // false and post two prompts, and the second is not a steer of the first.
    if (message.isEmpty || _readOnly || _limitedTo != null || _sending) {
      return;
    }
    _sending = true;
    try {
      // "/name args" is a command, not a turn: pressing Enter on it runs the
      // command, with the words after its name as its arguments, as the terminal
      // does. Which method runs it depends on its kind: a prompt command is a
      // turn the agent would refuse through session/command, so its body is the
      // turn's text and what followed its name is appended to it.
      final line = message.isEmpty ? null : parseCommandLine(message);
      if (line != null && offersCommands) {
        // The list is asked for if the menu has not loaded it yet: dispatching
        // by kind is only possible once the command is known.
        await loadCommands();
        final command = _commandNamed(line.name);
        final body = command?.promptBody;
        if (body != null && body.isNotEmpty) {
          final tail = _argumentTail(message);
          final goal = tail.isEmpty ? body : '$body\n\n$tail';
          await _sendMessage(goal, clearLine: message);
          return;
        }
        await runCommand(line.name, line.args, line: message);
        return;
      }
      await _sendMessage(message, clearLine: message);
    } finally {
      _sending = false;
    }
  }

  /// The words a send with chips and no typed text carries: the bridge
  /// refuses a prompt whose text is empty, and the chips travel beside it.
  ///
  /// It names what the person picked, so the turn reads as a sentence and the
  /// bubble that says the message was sent says the same words.
  static String chipWords({required int attachments, required int mentions}) {
    String files(int count) => count == 1 ? 'file' : 'files';
    if (attachments > 0 && mentions > 0) {
      return 'Look at the attached ${files(attachments)} and mentioned '
          '${files(mentions)}.';
    }
    if (attachments > 0) return 'Look at the attached ${files(attachments)}.';
    return 'Look at the mentioned ${files(mentions)}.';
  }

  /// Posts [message] as a turn or a steer, clearing [clearLine] once the bridge
  /// holds it.
  ///
  /// [clearLine] is what the person typed, which is not always what was sent: a
  /// prompt command's body is the turn, but the line that asked for it is what
  /// the field drew and what may be cleared.
  Future<void> _sendMessage(String message, {required String clearLine}) async {
    _failure = null;
    // A new send supersedes the last receipt: what a previous send became is
    // not what this one did, and a stale "Queued on …" must not outlive the
    // draft it described.
    _draftReceipt = null;
    _lastReceiptState = null;
    final request = _requestFor(message);
    // Drawn and taken out of the field before anything is waited for.
    final out = Outgoing(text: message, steer: _running, at: DateTime.now())
      ..line = clearLine
      ..request = request;
    _installAgain(out, request);
    _onMessage = null;
    view.addOutgoing(out);
    view.holdDraft();
    final revision = view.draftRevision;
    try {
      await _post(out, request, clearLine: clearLine, revision: revision);
    } finally {
      _settleOutgoing(out);
      view.releaseDraft();
    }
  }

  Future<void> _post(
    Outgoing out,
    PromptRequest request, {
    required String clearLine,
    required int revision,
  }) async {
    final message = request.text;
    if (await _records()) {
      await _sendRecorded(
        out,
        request,
        clearLine: clearLine,
        revision: revision,
      );
      return;
    }
    final steer = _running;
    try {
      if (steer) {
        await _steer(message);
      } else {
        // A prompt that mentions files or carries attachments goes through the
        // route that sends a whole request; a composer wired only for text
        // sends the text, exactly as it did before.
        final route = _promptRequestRoute;
        if (route != null) {
          await route(request);
        } else {
          await _prompt(message);
        }
        _running = true;
        // A new turn is not the cancelled one: no request is pending on it.
        _cancellationRequested = false;
      }
      // Only a prompt transmits the chips: a steer carries text alone, so its
      // chips stay for the send that will carry them.
      _clearDraft(clearLine, sent: steer ? null : request, revision: revision);
    } catch (error) {
      _failure = _words(error);
    }
    notifyListeners();
  }

  /// Whether a send is in flight, so a second one is a duplicate rather than a
  /// steer.
  bool _sending = false;

  /// Whether a message is on its way, so another would be dropped.
  bool get sending => _sending;

  /// Clears the draft once the bridge holds the send.
  ///
  /// The daemon's copy is cleared too, and only at the revision this device
  /// actually read: a draft another device typed since is newer than the send,
  /// so it becomes this thread's text instead of being deleted. A send made
  /// while the draft was never shared clears nothing.
  ///
  /// Only the text the daemon acknowledged is cleared. A person who typed a
  /// further sentence while the request was in flight has already moved past
  /// that revision, and their newer words are not the bridge's to take.
  ///
  /// [sent] is the payload a prompt actually transmitted. Only the mentions and
  /// attachments in that snapshot are consumed: a chip added while the request
  /// was in flight was not sent, and a chip on a line that never transmitted it
  /// — a steer, a headless command — is not the send's either.
  void _clearDraft(String acknowledged, {PromptRequest? sent, int? revision}) {
    // Compared without surrounding whitespace: a send trims what it posts, so
    // a draft that differs only by a trailing space is still the text the
    // daemon just acknowledged.
    // And only if nobody typed since: the same words typed again while the
    // first were on their way are the next message.
    if ((revision == null || view.draftRevision == revision) &&
        view.draft.trim() == acknowledged.trim()) {
      view.draft = '';
      unawaited(view.clearSharedDraft());
    }
    for (final link in sent?.links ?? const <PromptLink>[]) {
      _mentions.remove(link.path);
    }
    for (final file in sent?.attachments ?? const <PromptFile>[]) {
      _attachments.remove(file);
    }
  }

  /// Sends the draft under a request ID the bridge admits it under.
  ///
  /// The ID is minted and kept with the draft before the first attempt, which
  /// is what makes the record survive an answer that never arrives: a retry
  /// reuses the ID, so it resolves the send already made instead of making a
  /// second one.
  Future<void> _sendRecorded(
    Outgoing out,
    PromptRequest request, {
    required String clearLine,
    required int revision,
  }) async {
    final steer = _running;
    final record = steer ? _recordSteer : _recordPrompt;
    // A prompt that mentions files or carries attachments is recorded through
    // the route that sends a whole request, so the receipt names the send that
    // was actually made.
    final recordRequest = steer ? null : _recordPromptRequestRoute;
    if (record == null && recordRequest == null) {
      // A composer given receipt lookups but no record routes — a partial
      // wiring no screen builds — sends the plain way rather than failing.
      _failure = 'this agent cannot record a send';
      notifyListeners();
      return;
    }
    final message = request.text;
    // The whole request is kept with the ID: a retry posts what the ID was
    // admitted with, mentions and attachments included, rather than the text
    // alone with the chips already cleared. The line the field showed is kept
    // beside it, because a prompt command sends its body while the field holds
    // the slash line, and a retry must clear the line it can see.
    final pending = PendingSend(
      requestID: _newRequestID(),
      text: message,
      steer: steer,
      clearLine: clearLine,
      // A steer carries text alone, so its pending send names no chips.
      links: steer ? const [] : request.links ?? const [],
      attachments: steer ? const [] : request.attachments ?? const [],
    );
    out
      ..requestID = pending.requestID
      ..pending = pending;
    view.pendingSend = pending;
    notifyListeners();
    try {
      final reply = recordRequest != null
          ? await recordRequest(request, pending.requestID)
          : await record!(message, pending.requestID);
      if (_disposed) return;
      _takeReply(pending, reply, clearLine: clearLine, revision: revision);
    } catch (error) {
      if (_disposed) return;
      // The answer never arrived. Whether the bridge admitted the send is
      // exactly what cannot be told from here, so the ID stays with the draft
      // for a retry or a reconcile to resolve.
      _failure = _words(error);
      view.pendingSend = pending.withStanding(SendStanding.unknown);
    }
    if (_disposed) return;
    notifyListeners();
  }

  /// One send's whole request: the text, the files the person mentioned and
  /// the text files they attached.
  PromptRequest _requestFor(String text) => PromptRequest(
    text: text,
    links: [for (final path in _mentions) PromptLink(path: path)],
    attachments: [for (final file in _attachments) file],
  );

  /// Records what the bridge's answer to one send means for the draft.
  void _takeReply(
    PendingSend pending,
    SendReply reply, {
    required String clearLine,
    int? revision,
  }) {
    final receipt = reply.receipt;
    // Every answer supersedes the last receipt: what a previous send became is
    // not what this one did.
    _draftReceipt = null;
    _lastReceiptState = receipt?.state;
    if (reply.queued) {
      // The daemon durably recorded the submission and will start it when its
      // update finishes. This is the one answer a composer may call queued,
      // and the draft it acknowledged is the text it now owns.
      _draftReceipt = DraftReceipt(
        placement: DraftPlacement.queued,
        host: _host,
        queuedID: reply.queuedID,
        drainID: reply.drainID,
      );
      view.pendingSend = null;
      _clearDraft(clearLine, sent: pending.request, revision: revision);
      return;
    }
    if (reply.draining) {
      if (pending.steer) {
        // A steer joins work already admitted, so a fence has nothing to
        // defer; if a daemon answers the code all the same, nothing was
        // applied. The draft stays, and it is not a queued submission either.
        view.pendingSend = pending.withStanding(SendStanding.refused);
        _failure = reply.message;
        return;
      }
      // An independent send a drain deferred before its first side effect:
      // nothing was started, so nothing was recorded and the text is still the
      // operator's. It is *not* queued, and it does not read as a failure.
      _draftReceipt = DraftReceipt(
        placement: DraftPlacement.kept,
        host: _host,
        drainID: reply.drainID,
      );
      view.pendingSend = pending.withStanding(SendStanding.refused);
      _failure = null;
      return;
    }
    switch (reply.code) {
      case sendCodeRequestConflict:
        // The ID already names other text. The draft is the operator's, so it
        // stays; the next send mints a new ID.
        view.pendingSend = pending.withStanding(SendStanding.conflict);
        _failure = reply.message;
        return;
      case sendCodeTurnInFlight:
        // Nothing was recorded against the ID — the turn was someone else's —
        // so the ID is free and the draft may be sent again under it.
        view.pendingSend = pending.withStanding(SendStanding.refused);
        _failure = reply.message;
        return;
      case sendCodeAccountOwner:
      case sendCodeRefused:
        view.pendingSend = pending.withStanding(SendStanding.refused);
        _failure = receipt?.reason?.isNotEmpty == true
            ? receipt!.reason
            : reply.message;
        return;
      case sendCodeOutcomeUnknown:
        view.pendingSend = pending.withStanding(SendStanding.unknown);
        _failure = receipt?.reason?.isNotEmpty == true
            ? receipt!.reason
            : reply.message;
        return;
    }
    if (reply.code != null) {
      // A code this build does not know is not a success: the bridge stopped
      // this send for a reason this version cannot read, so the draft stays
      // and the outcome is unproved (SendStanding.unknown). Accepting it here
      // would clear a draft on the strength of an answer nobody understood.
      view.pendingSend = pending.withStanding(SendStanding.unknown);
      _failure = reply.message;
      return;
    }
    // Accepted: the bridge holds the send, and the draft is now its text.
    view.pendingSend = pending.withStanding(
      reply.replayed ? SendStanding.replayed : SendStanding.accepted,
    );
    _clearDraft(clearLine, sent: pending.request, revision: revision);
    if (!pending.steer) {
      _running = true;
      _cancellationRequested = false;
    }
  }

  /// Says what became of [out]: by its own request ID where the daemon
  /// records sends, and by the call's own end where it does not.
  void _settleOutgoing(Outgoing out) {
    final pending = view.pendingSend;
    final mine = out.requestID != null && pending?.requestID == out.requestID;
    out.mayArrive = true;
    out.why = null;
    if (mine) {
      out.pending = pending;
      switch (pending!.standing) {
        case SendStanding.sending:
          out.state = OutgoingState.sending;
        case SendStanding.accepted:
        case SendStanding.replayed:
          out.state = OutgoingState.sent;
        case SendStanding.refused:
        case SendStanding.conflict:
          out.state = OutgoingState.failed;
          out.mayArrive = false;
          final why = _failure ?? 'The daemon did not take it.';
          out.why = why.startsWith('Not sent.') ? why : 'Not sent. $why';
        case SendStanding.unknown:
          out.state = OutgoingState.failed;
          out.why =
              'Not confirmed. ${_failure ?? 'No answer says it arrived.'}';
      }
    } else if (out.requestID != null && _draftReceipt != null) {
      out.state = OutgoingState.queued;
    } else if (_failure != null) {
      out.state = OutgoingState.failed;
      // A refusal that already says so is not said to say so twice.
      final why = '$_failure';
      out.why = why.startsWith('Not sent.') ? why : 'Not sent. $why';
    } else {
      out.state = OutgoingState.sent;
    }
    if (out.failed && view.outgoingDrawn > 0) _onMessage = _failure;
    view.outgoingChanged();
  }

  /// Sends a failed [out] once more: through [retry], under the ID it was
  /// admitted with, where the daemon records sends, and as the same request
  /// where it does not. What the field holds now is left alone.
  Future<void> _sendAgain(Outgoing out, PromptRequest request) async {
    if (_disposed || _sending || _readOnly || _limitedTo != null) return;
    if (!out.failed) return;
    _sending = true;
    _onMessage = null;
    try {
      var pending = out.pending;
      if (pending != null) {
        if (pending.standing == SendStanding.conflict) {
          // That ID names other words: this one needs its own.
          pending = PendingSend(
            requestID: _newRequestID(),
            text: pending.text,
            steer: pending.steer,
            clearLine: pending.clearLine,
            links: pending.links,
            attachments: pending.attachments,
            standing: SendStanding.refused,
          );
          out
            ..requestID = pending.requestID
            ..pending = pending;
        }
        view.pendingSend = pending;
        await retry();
        return;
      }
      _failure = null;
      out
        ..state = OutgoingState.sending
        ..why = null
        ..mayArrive = true;
      view.outgoingChanged();
      notifyListeners();
      await _post(
        out,
        request,
        clearLine: out.line,
        revision: view.draftRevision,
      );
      if (_disposed) return;
      _settleOutgoing(out);
    } finally {
      _sending = false;
    }
  }

  /// Settles the message the pending send drew, after a retry or a reconcile.
  void _settlePending() {
    final id = view.pendingSend?.requestID;
    for (final out in view.outgoing) {
      if (id != null && out.requestID == id) {
        _settleOutgoing(out);
        return;
      }
    }
  }

  /// Retries the pending send under the ID it was admitted with.
  ///
  /// It is offered only where the bridge records receipts, because that is
  /// what makes a retry safe: a bridge that keeps none cannot tell a retry
  /// from a second send, so an operator there must decide for themselves.
  bool get canRetrySafely =>
      _receiptsAvailable == true && view.pendingSend != null;

  /// Retries the pending send, resolving it under its own request ID.
  ///
  /// An outcome nobody received is read back before it is written again: the
  /// bridge may already hold the send, and sending the text a second time
  /// would be a second one rather than a resolution. Only a read that proves
  /// nothing was admitted lets the retry post.
  Future<void> retry() async {
    final pending = view.pendingSend;
    if (pending == null || _readOnly) return;
    final record = pending.steer ? _recordSteer : _recordPrompt;
    // A retry posts the whole request the ID was admitted with, through the
    // same route the first attempt used: retrying a prompt with its text alone
    // would start a turn without the mentions and attachments, then clear
    // their chips as though they had been sent.
    final recordRequest = pending.steer ? null : _recordPromptRequestRoute;
    if (record == null && recordRequest == null) return;
    _failure = null;
    // A retry is a fresh attempt at the send: the last receipt described the
    // answer that made this retry necessary, and is superseded by this one.
    _draftReceipt = null;
    _lastReceiptState = null;
    if (pending.standing == SendStanding.unknown &&
        _receipt != null &&
        await _records()) {
      await reconcile();
      if (_disposed) return;
      final settled = view.pendingSend;
      if (settled == null) return;
      if (settled.standing != SendStanding.refused) {
        // Admitted, or still unproved: a retry would be a second send rather
        // than a resolution, so nothing is posted.
        notifyListeners();
        return;
      }
    }
    view.pendingSend = pending.withStanding(SendStanding.sending);
    _settlePending();
    notifyListeners();
    try {
      final reply = recordRequest != null
          ? await recordRequest(pending.request, pending.requestID)
          : await record!(pending.text, pending.requestID);
      if (_disposed) return;
      // The line the field showed is what this answer may clear, which for a
      // typed prompt command is the slash line rather than the body it sent.
      _takeReply(pending, reply, clearLine: pending.clearLine);
    } catch (error) {
      if (_disposed) return;
      _failure = _words(error);
      view.pendingSend = pending.withStanding(SendStanding.unknown);
    }
    if (_disposed) return;
    _settlePending();
    notifyListeners();
  }

  /// Reconciles a pending send with what the bridge holds, which is what a
  /// reconnect does: the answer may have been lost while the send itself was
  /// admitted, and asking is the only way to tell.
  ///
  /// A bridge that keeps no receipts, or a send that never reached admission,
  /// answers nothing, and the send stays pending — the draft is still the
  /// operator's to send again.
  Future<void> reconcile() async {
    final pending = view.pendingSend;
    final lookup = _receipt;
    if (pending == null || lookup == null || !await _records()) return;
    try {
      final receipt = await lookup(
        pending.steer
            ? SendOperation.sendOperationSteer
            : SendOperation.sendOperationPrompt,
        pending.requestID,
      );
      if (_disposed) return;
      if (receipt == null) {
        // No record of it: the bridge never admitted this send, so it cannot
        // have run. The draft is safe to send again.
        view.pendingSend = pending.withStanding(SendStanding.refused);
        _settlePending();
        return;
      }
      view.pendingSend = pending.withStanding(_standingOf(receipt));
      _lastReceiptState = receipt.state;
      switch (receipt.state) {
        case SendReceiptState.sendAccepted:
        case SendReceiptState.sendCompleted:
        case SendReceiptState.sendDispatched:
          // Admitted, so the bridge owns the text now. The line cleared is the
          // one the field showed, which a typed prompt command's body is not.
          if (view.draft == pending.clearLine) view.draft = '';
          if (!pending.steer) _running = true;
        case SendReceiptState.sendRefused:
          _failure = receipt.reason;
        case SendReceiptState.sendUnknown:
        case SendReceiptState.unknown:
          _failure = receipt.reason;
      }
    } catch (error) {
      if (_disposed) return;
      _failure = _words(error);
    }
    _settlePending();
    notifyListeners();
  }

  /// The composer's standing for one of the bridge's receipt states.
  static SendStanding _standingOf(SendReceipt receipt) {
    switch (receipt.state) {
      case SendReceiptState.sendAccepted:
      case SendReceiptState.sendDispatched:
      case SendReceiptState.sendCompleted:
        return SendStanding.accepted;
      case SendReceiptState.sendRefused:
        return SendStanding.refused;
      case SendReceiptState.sendUnknown:
      case SendReceiptState.unknown:
        return SendStanding.unknown;
    }
  }

  /// Settles what a freshly built composer owes its thread: the capability
  /// answer, and the reconciliation of a send the previous connection left
  /// outstanding.
  ///
  /// It runs unawaited, like [refreshAccess]: the screen that opens the thread
  /// does not wait for it, and a model disposed first is left alone. Nothing
  /// is dispatched here — reconcile only reads.
  void _prime() {
    unawaited(() async {
      final records = await _records();
      if (_disposed) return;
      final pending = view.pendingSend;
      // Only a send the bridge has not settled is worth asking about: one it
      // already answered is answered.
      if (records && pending != null && !pending.standing.settled) {
        await reconcile();
        return;
      }
      notifyListeners();
    }());
  }

  /// Whether this daemon records ordinary sends, asked once and kept.
  Future<bool> _records() async {
    if (_receiptsAvailable != null) return _receiptsAvailable!;
    final probe = _recordsSends;
    if (probe == null) {
      _receiptsAvailable = false;
      return false;
    }
    try {
      _receiptsAvailable = await probe();
    } catch (_) {
      _receiptsAvailable = false;
    }
    return _receiptsAvailable!;
  }

  /// Asks the session to stop the running turn.
  ///
  /// Cancelling is a request, not a confirmed stop: the composer says it is
  /// waiting and keeps Steer and Stop until the session reports the turn's
  /// state through [setRunning].
  Future<void> stop() async {
    _failure = null;
    try {
      await _cancel();
      _cancellationRequested = true;
    } catch (error) {
      _failure = _words(error);
    }
    notifyListeners();
  }

  /// Switches the permission mode and takes what the session committed.
  Future<void> selectMode(String mode) async {
    if (mode == _permissionMode) return;
    _failure = null;
    final before = _permissionMode;
    _permissionMode = mode;
    notifyListeners();
    try {
      await _setMode(mode);
      await refreshAccess();
    } catch (error) {
      _permissionMode = before;
      _failure = _words(error);
      notifyListeners();
    }
  }

  /// Reads the session's committed access tuple, which the mode chip names.
  ///
  /// The mode never makes the composer read-only: a session in plan or default
  /// mode can still be prompted, and the bridge asks for approval where it
  /// needs one, so this only reports the mode.
  ///
  /// It is started unawaited when a thread opens and at each turn boundary, so
  /// the answer can arrive after the thread's composer is gone: a disposed
  /// model is left alone rather than notified.
  Future<void> refreshAccess() async {
    try {
      final state = await _access();
      if (_disposed) return;
      _permissionMode = switch (state.mode) {
        'ask' => 'Ask',
        'act' => state.auto ? 'Act · Auto' : 'Act',
        _ => _permissionMode,
      };
    } catch (error) {
      if (_disposed) return;
      _failure = _words(error);
    }
    if (_disposed) return;
    notifyListeners();
  }

  /// Makes this composer the one that sends the view's unsettled messages
  /// again, in place of the closed composer that first sent them. A message
  /// with no [Outgoing.request] is left as it is.
  void takeOver() {
    for (final out in view.outgoing) {
      final request = out.request;
      if (request == null) continue;
      _installAgain(out, request);
    }
  }

  /// The retry handlers this composer installed on the view's messages, so a
  /// dispose that runs after a newer composer took the view over leaves the
  /// newer handler in place.
  final Map<Outgoing, Future<void> Function()> _retryHandlers = {};

  void _installAgain(Outgoing out, PromptRequest request) {
    Future<void> again() => _sendAgain(out, request);
    out.again = again;
    _retryHandlers[out] = again;
  }

  /// Whether [dispose] has run: a read this model started may still land.
  bool _disposed = false;

  /// A send, receipt read, stop or mode change can answer after the thread
  /// that owned this composer closed. Guard notifications here so every
  /// post-`await` site inherits the guard rather than repeating it, as the
  /// other `ChangeNotifier` models do.
  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    // A message this composer can no longer send again does not offer to.
    // A handler a newer composer has installed over this one's is left alone:
    // on a remount the new page takes the view over before the old page's
    // dispose runs.
    for (final entry in _retryHandlers.entries) {
      if (identical(entry.key.again, entry.value)) {
        entry.key.again = null;
      }
    }
    _retryHandlers.clear();
    super.dispose();
  }

  static String _words(Object error) =>
      error is TalkRefusal ? error.words : describeFailure(error);
}
