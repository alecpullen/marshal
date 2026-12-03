import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/tui_command.dart';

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

  test('tuiFleetCommand handles null, local, and remote host', () {
    expect(tuiFleetCommand(), 'marshal fleet');
    expect(tuiFleetCommand(host: ''), 'marshal fleet');
    expect(tuiFleetCommand(host: '  local  '), 'marshal fleet');
    expect(tuiFleetCommand(host: 'studio-box'), 'marshal fleet --host studio-box');
    expect(
      tuiFleetCommand(host: 'box one'),
      "marshal fleet --host 'box one'",
    );
  });
}
