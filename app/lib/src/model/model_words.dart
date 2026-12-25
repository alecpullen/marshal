import 'inference_model.dart';
import 'order_model.dart' show effectiveOrder;

/// Words a model id has that a person would write differently.
const _spelling = {
  'deepseek': 'DeepSeek',
  'minimax': 'MiniMax',
  'glm': 'GLM',
  'gpt': 'GPT',
  'qwen': 'Qwen',
};

final _version = RegExp(r'^v\d');

/// A model id as a person reads it: "deepseek/deepseek-v4.1-flash" and
/// "deepseek-v4.1-flash:1214" are "DeepSeek V4.1 Flash", "haiku" is "Haiku". An
/// id it cannot improve is answered as it is, never cut.
String modelDisplayName(String id) {
  var name = id.substring(id.lastIndexOf('/') + 1);
  final tag = name.indexOf(':');
  if (tag >= 0) name = name.substring(0, tag);
  final words = <String>[];
  for (final part in name.split(RegExp(r'[-_]'))) {
    if (part.isEmpty) continue;
    final lower = part.toLowerCase();
    if (_spelling.containsKey(lower)) {
      words.add(_spelling[lower]!);
    } else if (_version.hasMatch(lower)) {
      words.add('V${part.substring(1)}');
    } else {
      words.add('${part[0].toUpperCase()}${part.substring(1)}');
    }
  }
  return words.isEmpty ? id : words.join(' ');
}

/// The priority menu's order words for an item on [pool]: null when the host's
/// routing has not been read or the item has no pool (its menu then keeps the
/// plain explanations); otherwise the words for a tier name.
String Function(String tier)? priorityOrderWords(
  InferenceRouting? routing,
  String pool,
) {
  if (routing == null || pool.isEmpty) return null;
  return (tier) => orderWords(routing, pool, tier);
}

/// The words of a priority's order: "Claude agent, then Ollama Cloud, then
/// Openscale". "" when [pool] is not known on the host.
String orderWords(InferenceRouting routing, String pool, String tier) {
  final settings = routing.settings?.settings;
  if (settings == null) return '';
  for (final candidate in settings.providerPools ?? const []) {
    if (candidate.name != pool) continue;
    final order = effectiveOrder(
      candidate,
      settings.providerBudgets ?? const {},
      tier == 'urgent' ? 'high' : tier,
    );
    final names = <String>[];
    for (final model in order) {
      final name = inferenceProviderName(
        providerOfModel(model),
        routing.models,
      );
      if (!names.contains(name)) names.add(name);
    }
    return names.join(', then ');
  }
  return '';
}
