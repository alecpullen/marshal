/// The words a paused or limited model provider is described in: its name,
/// the provider's own sentence about the limit, and the time its pause lifts.
library;

import 'dart:convert';

/// A provider's name as a person reads it: the configuration's `ollama-cloud`
/// is "Ollama Cloud".
String providerDisplayName(String provider) {
  final words = provider
      .split(RegExp(r'[-_\s]+'))
      .where((word) => word.isNotEmpty)
      .map((word) => '${word[0].toUpperCase()}${word.substring(1)}');
  final name = words.join(' ');
  return name.isEmpty ? provider : name;
}

/// The words of a provider's limit as the bridge carries them
/// (`HTTP 429: {"error":"you have reached your weekly usage limit"}`): the
/// status prefix is dropped, a JSON body is read down to its message, and the
/// rest is clipped to a line. A body that is not JSON is shown as it is.
String providerLimitWords(String? reason, {int max = 90}) {
  var text = (reason ?? '').trim();
  text = text.replaceFirst(RegExp(r'^HTTP \d{3}:?\s*'), '');
  if (text.startsWith('{')) {
    try {
      final body = jsonDecode(text);
      if (body is Map) {
        final error = body['error'];
        final candidate = error is Map ? error['message'] : error;
        final message = candidate ?? body['message'];
        if (message is String && message.trim().isNotEmpty) {
          text = message.trim();
        }
      }
    } on FormatException {
      // Not JSON after all: the bridge's text is shown as it came.
    }
  }
  text = text.split('\n').first.trim();
  if (text.length > max) text = '${text.substring(0, max - 1).trimRight()}…';
  return text;
}

/// When something happens, as the clock on the wall of the person reading:
/// "01:10" for a time on [now]'s local day, with the date when it is another.
String localClockLabel(DateTime at, DateTime now) {
  final local = at.toLocal();
  final today = now.toLocal();
  String two(int value) => value.toString().padLeft(2, '0');
  final clock = '${two(local.hour)}:${two(local.minute)}';
  final sameDay =
      local.year == today.year &&
      local.month == today.month &&
      local.day == today.day;
  return sameDay
      ? clock
      : '${local.year}-${two(local.month)}-${two(local.day)} $clock';
}
