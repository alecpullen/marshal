import 'dart:math';

/// The exclusive upper bound of an ID's random salt: the largest range
/// `Random.nextInt` accepts.
///
/// A literal, never `1 << 32`. The Studio also runs as JavaScript, in browsers
/// without WebAssembly garbage collection, and a shift there is 32-bit: `1 <<
/// 32` is 0 and `nextInt` refuses it, so no ID is made and nothing is sent.
/// The VM and the WebAssembly build both accept the shift, so only
/// `boundary_test.dart` catches it.
const _saltMax = 0x100000000;

final _random = Random();
var _sequence = 0;

/// Mints the ID one send is known by, before its first attempt: opaque, unique
/// on this device, and made without asking the bridge. [prefix] says which part
/// of the Studio sent it.
String mintRequestId(String prefix) {
  _sequence++;
  final stamp = DateTime.now().microsecondsSinceEpoch;
  final salt = _random.nextInt(_saltMax).toRadixString(16).padLeft(8, '0');
  return '$prefix-$stamp-$_sequence-$salt';
}
