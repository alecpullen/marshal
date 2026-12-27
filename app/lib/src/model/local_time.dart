/// [at] in the zone of the device the Studio runs on.
DateTime deviceTime(DateTime at) => at.toLocal();

/// An exact time as a person reads it in their own zone: "2026-12-28 11:00"
/// (design-system.md §8). It names no zone, because every time the Studio
/// shows is in the same one.
///
/// [zone] converts the instant; only a test passes one, since a test host in
/// UTC cannot tell a local time from a UTC one.
String exactTimeLabel(
  DateTime at, {
  DateTime Function(DateTime at) zone = deviceTime,
}) {
  final local = zone(at);
  String two(int value) => value.toString().padLeft(2, '0');
  return '${local.year}-${two(local.month)}-${two(local.day)} '
      '${two(local.hour)}:${two(local.minute)}';
}

final _stamp = RegExp(
  r'\d{4}-\d\d-\d\dT\d\d:\d\d(?::\d\d(?:\.\d+)?)?(?:Z|[+-]\d\d:\d\d)',
);

/// [text] with every full RFC 3339 stamp in it as [exactTimeLabel] says it.
/// The factory writes such stamps inside its own sentences; anything that is
/// not a whole date, time and offset is left as it is.
String localTimesIn(
  String text, {
  DateTime Function(DateTime at) zone = deviceTime,
}) => text.replaceAllMapped(_stamp, (match) {
  final raw = match.group(0)!;
  final at = DateTime.tryParse(raw);
  return at == null ? raw : exactTimeLabel(at, zone: zone);
});
