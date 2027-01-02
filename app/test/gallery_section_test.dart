import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/gallery/gallery.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

void main() {
  test('a section\'s file name is its words joined by hyphens', () {
    expect(gallerySlug('RowMotion, Announcer'), 'rowmotion-announcer');
    expect(gallerySlug('Factory Floor'), 'factory-floor');
    expect(gallerySlug('Btn'), 'btn');
  });

  testWidgets('every section has its own file name', (tester) async {
    await tester.pumpWidget(const EmberApp(home: Gallery()));
    final sections = tester
        .widgetList<GallerySection>(find.byType(GallerySection))
        .toList();
    expect(sections, isNotEmpty);
    final slugs = [for (final section in sections) gallerySlug(section.name)];
    expect(slugs.where((slug) => slug.isEmpty), isEmpty);
    expect(slugs.toSet().length, slugs.length, reason: 'duplicate: $slugs');
  });
}
