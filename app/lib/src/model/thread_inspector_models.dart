import 'dart:async';

import '../client/bridge_client.dart';
import 'changes_model.dart';
import 'files_model.dart';
import 'inspect_model.dart';
import 'preview_model.dart';
import 'terminal_session.dart';

/// The five models an agent thread's inspector tabs read, owned by one object
/// so a rebuild does not rebuild them and closing the thread releases them.
class ThreadInspectorModels {
  ThreadInspectorModels(
    BridgeClient client, {
    required String agentId,
    required String sessionId,
    String root = '',
    this.subagentId = 0,
    this.opener,
  }) : changes = ChangesModel(client, agentId: agentId, sessionId: sessionId),
       files = FilesModel(client, agentId: agentId, root: root),
       terminal = TerminalSession(client, agentId: agentId),
       preview = PreviewModel(client, agentId: agentId),
       inspect = InspectModel(
         client,
         sessionId: sessionId,
         subagentId: subagentId,
         opener: opener,
       );

  final ChangesModel changes;
  final FilesModel files;
  final TerminalSession terminal;
  final PreviewModel preview;
  final InspectModel inspect;

  /// The child transcript this inspector shows, or 0 for the parent's: a
  /// child's Inspect has no scope on the session's last request.
  final int subagentId;

  /// Asks the bridge to open the session before a read, when this is a
  /// session's inspector: the opener is what a session has and an agent has
  /// not, so an ordinary session is the one without an agent.
  final Future<void> Function()? opener;

  bool _started = false;
  bool _disposed = false;

  /// Starts the reads the holder owns when a thread opens. Files and Terminal
  /// start from their own tab widgets, and Preview has no port source in this
  /// build, so it draws the state it is in rather than a fabricated one.
  void start() {
    if (_started) return;
    _started = true;
    // An ordinary session has no agent: the change set and the reads beside
    // it are agent routes the bridge does not answer for one, so only its
    // Inspect is started. An agent keeps its change set.
    if (opener == null) unawaited(changes.refresh());
    // The newest model request is the session's: a child's Inspect has no
    // scope on it, so the parent's is not read for one.
    if (subagentId == 0) unawaited(inspect.loadRequest());
  }

  /// Releases all five. It is called when the thread place closes, and a
  /// second call does nothing: a screen that closes twice is not a fault.
  void dispose() {
    if (_disposed) return;
    _disposed = true;
    changes.dispose();
    files.dispose();
    terminal.dispose();
    preview.dispose();
    inspect.dispose();
  }
}
