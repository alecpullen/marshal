import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/tui_command.dart';

/// The three commands the Factory Floor hands out, and where each one may be
/// run. `cmd/marshal/main_test.go` carries the same table — Dart and Go cannot
/// share a literal, so the two are kept in step by hand.
///
/// Each row names the ID's kind (an agent) and the daemon that owns it, so a
/// command is only claimed as an exact attachment when the host is the daemon
/// the agent runs on or a profile that resolves to it (F11).
const examples =
    <
      ({
        String name,
        String agentId,
        String host,
        bool hostIsProfile,
        String command,
        TuiAttachScope scope,
      })
    >[
      (
        name: 'an agent on the home daemon',
        agentId: 'ag-home',
        host: 'local',
        hostIsProfile: false,
        command: 'marshal attach ag-home',
        scope: TuiAttachScope.owningHost,
      ),
      (
        name: 'a named remote host',
        agentId: 'ag-box',
        host: 'studio-box',
        hostIsProfile: true,
        command: 'marshal attach ag-box --host studio-box',
        scope: TuiAttachScope.matchingProfile,
      ),
      (
        name: 'a browser hostname with no matching local profile',
        agentId: 'ag-web',
        host: 'studio.example.com',
        hostIsProfile: false,
        command: 'marshal attach ag-web',
        scope: TuiAttachScope.owningHost,
      ),
    ];

void main() {
  test('tuiAttachCommand omits --host for local or empty host', () {
    expect(
      tuiAttachCommand(agentId: 'agent-1', host: 'local'),
      'marshal attach agent-1',
    );
    expect(
      tuiAttachCommand(agentId: ' agent-2 ', host: ' '),
      'marshal attach agent-2',
    );
  });

  test('tuiAttachCommand appends --host for remote host', () {
    expect(
      tuiAttachCommand(agentId: 'agent-1', host: 'studio-box'),
      'marshal attach agent-1 --host studio-box',
    );
  });

  test('tuiAttachCommand single-quotes whitespace and special characters', () {
    expect(
      tuiAttachCommand(agentId: 'agent 1', host: "dev'box"),
      r"marshal attach 'agent 1' --host 'dev'\''box'",
    );
    expect(
      tuiAttachCommand(agentId: r'id$(whoami)', host: 'host;rm'),
      r"marshal attach 'id$(whoami)' --host 'host;rm'",
    );
  });

  for (final example in examples) {
    test('${example.name}: ${example.command}', () {
      final attach = tuiAttachFor(
        agentId: example.agentId,
        host: example.host,
        hostIsProfile: example.hostIsProfile,
      );
      expect(attach.command, example.command);
      expect(
        attach.scope,
        example.scope,
        reason: 'a command may only claim the scope its host supports',
      );
    });
  }

  test('a browser hostname never becomes --host', () {
    // The page's address is no fleet.toml profile on any machine, so a command
    // that named it would resolve nowhere; the owning-host form is the one
    // that runs where the agent's daemon does (F11).
    final attach = tuiAttachFor(
      agentId: 'ag-web',
      host: 'studio.example.com',
      hostIsProfile: false,
    );
    expect(attach.command, isNot(contains('--host')));
    expect(attach.where, contains('studio.example.com'));
    expect(attach.where, isNot(contains('fleet.toml')));
  });

  test('a named profile says which client can run it', () {
    final attach = tuiAttachFor(
      agentId: 'ag-box',
      host: 'studio-box',
      hostIsProfile: true,
    );
    expect(attach.where, 'Run on a client whose fleet.toml names studio-box.');
  });

  test('the home daemon runs its own command', () {
    final attach = tuiAttachFor(
      agentId: 'ag-home',
      host: 'local',
      hostIsProfile: false,
    );
    expect(attach.where, 'Run on this machine, where the daemon runs.');
  });

  test('tuiFleetCommand handles null, local, and remote host', () {
    expect(tuiFleetCommand(), 'marshal fleet');
    expect(tuiFleetCommand(host: ''), 'marshal fleet');
    expect(tuiFleetCommand(host: '  local  '), 'marshal fleet');
    expect(
      tuiFleetCommand(host: 'studio-box'),
      'marshal fleet --host studio-box',
    );
    expect(tuiFleetCommand(host: 'box one'), "marshal fleet --host 'box one'");
  });
}
