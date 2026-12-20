/// The legacy links the router redirects to their new place, or null when the
/// link needs no redirect.
///
/// R2 fills this with the D4 redirects; today every link keeps its path.
String? legacyRedirect(Uri uri) => null;
