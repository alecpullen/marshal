// The factory queue's four priority tiers (factory queue priority D1), and
// what one item's own and derived priority mean together (D2).
//
// The bridge derives the effective tier and the item it was inherited from on
// every read; nothing here recomputes either. A screen reads the three fields
// the bridge served and words them: the tiers themselves, the label a chip
// carries, and the sentence a tooltip gives for an inherited priority.

import 'package:flutter/foundation.dart';

/// One of the queue's four closed priority tiers, best first.
enum FactoryPriority {
  urgent(
    'urgent',
    'Urgent',
    'Takes the next free lane ahead of all lower tiers',
  ),
  high('high', 'High', 'Runs ahead of normal and low work'),
  normal('normal', 'Normal', 'Standard queue order'),
  low('low', 'Low', 'Runs when no higher-priority work needs a lane');

  const FactoryPriority(this.wire, this.label, this.explanation);

  /// The canonical word the bridge stores and answers with.
  final String wire;

  /// The word a person reads, capitalised.
  final String label;

  /// One line saying when the tier runs, for a menu choice or a tip.
  final String explanation;

  /// The tier [raw] names, defaulting to [normal] for null, empty or an
  /// unknown word — the same reading the bridge gives `""`.
  static FactoryPriority parse(String? raw) {
    final value = (raw ?? '').trim().toLowerCase();
    for (final tier in values) {
      if (tier.wire == value) return tier;
    }
    return FactoryPriority.normal;
  }

  /// Whether this tier is worth drawing: [normal] is silent on a row, keeping
  /// an unprioritized queue calm (D8).
  bool get isNotable => this != FactoryPriority.normal;
}

/// One item's own priority and the effective priority the scheduler uses,
/// which may be better through an item that needs it (D2).
@immutable
class PriorityInfo {
  const PriorityInfo({
    required this.own,
    required this.effective,
    this.inheritedFrom,
    this.inheritedFromTitle,
  });

  /// A tier and nothing else: the quiet default an item with no priority
  /// carries.
  const PriorityInfo.normal()
    : own = FactoryPriority.normal,
      effective = FactoryPriority.normal,
      inheritedFrom = null,
      inheritedFromTitle = null;

  /// Reads the bridge's derived priority fields for one item: its own tier,
  /// the effective tier, and the donor it was inherited from when one raised
  /// it.
  ///
  /// An absent [effectivePriority] falls back to the item's own tier, so an
  /// older bridge that serves only one of the two still reads as itself rather
  /// than as `normal`.
  factory PriorityInfo.fromWire({
    String? priority,
    String? effectivePriority,
    String? inheritedFrom,
    String? inheritedFromTitle,
  }) {
    final own = FactoryPriority.parse(priority);
    final derived = (effectivePriority ?? '').trim();
    final effective = derived.isEmpty ? own : FactoryPriority.parse(derived);
    final donor = (inheritedFrom ?? '').trim();
    return PriorityInfo(
      own: own,
      effective: effective,
      inheritedFrom: donor.isEmpty ? null : donor,
      inheritedFromTitle: inheritedFromTitle,
    );
  }

  /// The item's own tier, as stored.
  final FactoryPriority own;

  /// The tier the scheduler uses: the better of [own] and every live item that
  /// needs this one.
  final FactoryPriority effective;

  /// The id of the item whose priority raised [effective], or null when
  /// nothing did.
  final String? inheritedFrom;

  /// That donor's title, when the caller could resolve it.
  final String? inheritedFromTitle;

  /// Whether [effective] is better than [own] because another item needs this
  /// one: only then is the priority drawn as inherited.
  bool get inherited => inheritedFrom != null && effective != own;

  /// Whether the effective tier is worth drawing at all: [normal] is silent.
  bool get isNotable => effective != FactoryPriority.normal;

  /// The sentence a tip carries for this priority: the donor's title and the
  /// item's own tier when it is inherited, else the tier's own explanation.
  String tooltip() {
    if (inherited) {
      final title = (inheritedFromTitle ?? '').trim();
      final from = title.isNotEmpty ? title : (inheritedFrom ?? '').trim();
      return '${effective.label} — inherited from $from. '
          'Own priority: ${own.label}.';
    }
    return effective.explanation;
  }
}
