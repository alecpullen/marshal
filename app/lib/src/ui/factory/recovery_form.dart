import '../kit/kit.dart';

/// What a person retries a failure with (factory decision 7): the profile the
/// implementer alone runs on, how many more rounds it may take, and the note
/// the retry carries as its reason.
class RecoveryChoice {
  const RecoveryChoice({
    this.profile = '',
    this.rounds = 1,
    this.note = 'Continue',
  });

  /// The profile to run the implementer on, or empty to keep the one the item
  /// already has.
  final String profile;

  /// How many more rounds to allow.
  final int rounds;

  /// Why the work goes on, in the person's own words: the retry's reason.
  final String note;

  @override
  String toString() =>
      'RecoveryChoice('
      '${profile.isEmpty ? 'current profile' : profile}, +$rounds, "$note")';
}

/// Why [choice] cannot be sent, in words, or null when it can.
String? retryProblem(RecoveryChoice choice) {
  if (choice.rounds < 1) return needsRoundsNote;
  if (choice.note.trim().isEmpty) return needsNoteNote;
  return null;
}

/// Why a retry with no round is drawn disabled.
const needsRoundsNote = 'A retry needs at least one round';

/// Why a retry with nothing to say is drawn disabled.
const needsNoteNote = 'A retry needs a note';

/// The profile choice that keeps the routing the item already has.
const keepProfileLabel = 'Keep the current profile';

/// A retry's settings, inline in its ask card: the profile the implementer
/// runs on, how many more rounds to allow, and the note that says why.
///
/// The card carries them because a retry is a decision about *how* the work
/// goes on, and a person who has to open another screen to make it has lost
/// the failure they were reading. What the person chose is reported as they
/// choose it: the card's one action is the retry, and it sends these fields.
class RecoveryForm extends StatefulWidget {
  const RecoveryForm({
    super.key,
    required this.profiles,
    required this.onChanged,
    this.enabled = true,
  });

  /// The profiles the host serves, offered under [keepProfileLabel]. Empty
  /// leaves the current profile as the only choice, which is what an
  /// unreadable list is worth rather than a menu that offers nothing.
  final List<String> profiles;

  /// Reports what the fields hold now, on every change.
  final ValueChanged<RecoveryChoice> onChanged;

  /// Whether the fields can be used now: false while the retry is in flight.
  final bool enabled;

  @override
  State<RecoveryForm> createState() => _RecoveryFormState();
}

class _RecoveryFormState extends State<RecoveryForm> {
  final _rounds = TextEditingController(text: '1');
  final _note = TextEditingController(text: 'Continue');

  /// The profile chosen, or empty for the one the item already has.
  String _profile = '';

  @override
  void dispose() {
    _rounds.dispose();
    _note.dispose();
    super.dispose();
  }

  /// The choice the fields hold now: what the retry sends, and what decides
  /// whether it can be sent at all.
  RecoveryChoice get _choice => RecoveryChoice(
    profile: _profile,
    rounds: int.tryParse(_rounds.text.trim()) ?? 0,
    note: _note.text.trim(),
  );

  void _report() => widget.onChanged(_choice);

  void _choose(String profile) {
    setState(() => _profile = profile);
    _report();
  }

  /// The profile menu: the current profile first, because keeping it is the
  /// answer that changes nothing else.
  Widget _profileMenu() {
    final e = Ember.of(context);
    final keep = _profile.isEmpty;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text('Profile', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Align(
          alignment: Alignment.centerLeft,
          child: Menu(
            choices: [
              MenuChoice(
                keepProfileLabel,
                'The routing it already has',
                onSelect: () => _choose(''),
              ),
              for (final profile in widget.profiles)
                MenuChoice(
                  profile,
                  profile == _profile ? 'The profile in force' : 'Use $profile',
                  onSelect: () => _choose(profile),
                ),
            ],
            anchor: (context, toggle) => Btn(
              keep ? keepProfileLabel : _profile,
              icon: Glyphs.chevron_down,
              onTap: widget.enabled ? toggle : null,
            ),
          ),
        ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _profileMenu(),
        const SizedBox(height: Space.s12),
        Field(
          label: 'Extra rounds',
          controller: _rounds,
          hint: '1',
          enabled: widget.enabled,
          onChanged: (_) => _report(),
        ),
        const SizedBox(height: Space.s12),
        Field(
          label: 'Note',
          controller: _note,
          hint: 'Why the work goes on',
          enabled: widget.enabled,
          onChanged: (_) => _report(),
        ),
      ],
    );
  }
}
