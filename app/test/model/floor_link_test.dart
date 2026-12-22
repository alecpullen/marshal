import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/routing/redirects.dart';

/// The other half of the link format (factory-manager design D10): the Floor
/// links the bridge writes are the links this parser reads, pinned against the
/// same fixture web/bridge/factory_floor_link_test.go checks the writer with. A
/// change to either side that the other cannot read fails one of the two.
void main() {
  test('a floor link from the bridge parses', () {
    final raw = File('../web/bridge/testdata/floor_links.json')
        .readAsStringSync();
    final doc = jsonDecode(raw) as Map<String, dynamic>;
    final links = doc['links'] as List<dynamic>;
    expect(links, isNotEmpty, reason: 'the shared link fixture is empty');

    for (final entry in links) {
      final c = entry as Map<String, dynamic>;
      final host = c['host'] as String;
      final id = c['id'] as String;
      final link = c['link'] as String;

      final place = parsePlace(link);
      expect(place.kind, PlaceKind.floor, reason: link);
      final item = place.floorItem;
      expect(item, isNotNull, reason: '$link names no item');
      expect(item!.id, id, reason: link);
      // An empty host is this machine's: the parser names it rather than
      // leaving the item's host absent.
      expect(item.host, host.isEmpty ? floorLocalHost : host, reason: link);

      // The bridge still writes `/floor?item=<host>/<id>`: Work reads it, writes
      // the item into its path, and what it wrote reads back as the same
      // place, so a link survives a reload and a Back button.
      final written = formatPlace(place);
      expect(parsePlace(written), place, reason: link);
      expect(Place.floorWithItem(host, id), place, reason: link);
      // The router redirects the old link to the very path Work writes, with
      // the same host and item.
      expect(legacyRedirect(Uri.parse(link)), written, reason: link);
    }
  });
}
