import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/thread_blocks.dart';
import 'package:marshal_app/src/model/thread_saves.dart';

void main() {
  test('a document is cut into headings, paragraphs, items and code', () {
    expect(
      splitBlocks(
        '# Title\n\nOne line\nand its second.\n\n- first\n- second\n\n'
        '```\ncode\n\nmore\n```\n',
      ),
      [
        '# Title',
        'One line\nand its second.',
        '- first',
        '- second',
        '```\ncode\n\nmore\n```',
      ],
    );
  });

  test('only the rewritten and added blocks are marked', () {
    final diff = diffBlocks(['a', 'b', 'c'], ['a', 'B', 'c', 'd']);
    expect(diff.changed, {1, 3});
    expect(diff.removed, 0);
  });

  test('a place that only lost words is counted', () {
    final diff = diffBlocks(['a', 'b', 'c'], ['a', 'c']);
    expect(diff.changed, isEmpty);
    expect(diff.removed, 1);
  });

  WireNode tool(String name, List<WireCall> calls) => WireNode(
    id: 'n',
    kind: 'tool',
    tool: WireTool(name: name, display: name, calls: calls),
  );

  test(
    'saves are read from the calls of the save tool, whatever its prefix',
    () {
      expect(
        savedDocuments([
          tool('mcp__marshal__thread_save_document', const [
            WireCall(
              callID: 'c1',
              output: '{"document":{"id":"d","version":2}}',
            ),
            WireCall(
              callID: 'c2',
              output: '{"document":{"id":"d","version":3}}',
            ),
          ]),
          tool('file.read', const [
            WireCall(callID: 'c3', output: '{"id":"x","version":1}'),
          ]),
        ]),
        [(document: 'd', version: 2)],
      );
    },
  );

  test('a failed or cut-off save names nothing', () {
    expect(
      savedDocuments([
        tool('thread_save_document', const [
          WireCall(
            callID: 'c1',
            failed: true,
            output: '{"document":{"id":"d","version":2}}',
          ),
          WireCall(callID: 'c2', output: '{"document":{"id":'),
        ]),
      ]),
      isEmpty,
    );
  });
}
