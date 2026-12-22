package acpwire

// Preference methods (ML-03). A new-only method group: no older peer serves
// them, so they have no marshalOr branch.
const (
	MethodPreferencesList    = "session/preferences_list"
	MethodPreferencesCreate  = "session/preferences_create"
	MethodPreferencesEdit    = "session/preferences_edit"
	MethodPreferencesApprove = "session/preferences_approve"
	MethodPreferencesDismiss = "session/preferences_dismiss"
	MethodPreferencesForget  = "session/preferences_forget"
	MethodPreferencesConvert = "session/preferences_convert"
)

// PreferenceCitation is one cited source turn, with whether the agent side
// could recheck it just now.
type PreferenceCitation struct {
	Generation string `json:"generation,omitempty"`
	Turn       string `json:"turn"`
	Accessible bool   `json:"accessible"`
}

// PreferenceSource is one record's provenance. Rationale is untrusted display
// text; a forgotten tombstone carries no rationale and no citations.
type PreferenceSource struct {
	Origin       string               `json:"origin"`
	SessionID    string               `json:"sessionId,omitempty"`
	Generation   string               `json:"generation,omitempty"`
	ReflectionID string               `json:"reflectionId,omitempty"`
	SuggestionID int64                `json:"suggestionId,omitempty"`
	Rationale    string               `json:"rationale,omitempty"`
	Citations    []PreferenceCitation `json:"citations,omitempty"`
}

// PreferenceEntry is one ledger record on the wire. Text, OriginalText and
// Rationale are empty for a forgotten tombstone.
type PreferenceEntry struct {
	ID           string             `json:"id"`
	State        string             `json:"state"`
	Origin       string             `json:"origin"`
	Text         string             `json:"text"`
	OriginalText string             `json:"originalText,omitempty"`
	Rationale    string             `json:"rationale,omitempty"`
	Revision     int64              `json:"revision"`
	Sources      []PreferenceSource `json:"sources,omitempty"`
	// Times are RFC 3339 strings, as the Studio's preference contract
	// declares them (web/bridge/contract/library.go): the bridge relays this
	// answer unchanged, so a millisecond count here would fail the Dart
	// mirror's String cast.
	CreatedAt  string `json:"createdAt,omitempty"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
	ResolvedAt string `json:"resolvedAt,omitempty"`
}

// PreferencesResult is session/preferences_list's result. Unavailable names why
// the ledger or a reconciliation could not be read ("" when complete).
type PreferencesResult struct {
	Entries     []PreferenceEntry `json:"entries"`
	Unavailable string            `json:"unavailable,omitempty"`
}

// PreferenceMutationResult is every preference mutation's result.
type PreferenceMutationResult struct {
	Entry   PreferenceEntry `json:"entry"`
	Created bool            `json:"created"`
	// Covered reports an approval resolved as covered by an identical active
	// preference, which was left unchanged.
	Covered bool `json:"covered"`
}

// PreferencesCreateParams is session/preferences_create's params.
type PreferencesCreateParams struct {
	SessionID string `json:"sessionId"`
	Text      string `json:"text"`
}

// PreferencesEditParams is session/preferences_edit's params.
type PreferencesEditParams struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id"`
	Revision  int64  `json:"revision"`
	Text      string `json:"text"`
}

// PreferencesApproveParams is session/preferences_approve's params.
type PreferencesApproveParams struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id"`
	Revision  int64  `json:"revision"`
	Text      string `json:"text,omitempty"`
}

// PreferencesDecisionParams is session/preferences_dismiss and
// session/preferences_forget's params.
type PreferencesDecisionParams struct {
	SessionID string `json:"sessionId"`
	ID        string `json:"id"`
	Revision  int64  `json:"revision"`
}

// PreferencesConvertParams is session/preferences_convert's params.
type PreferencesConvertParams struct {
	SessionID    string `json:"sessionId"`
	SuggestionID int64  `json:"suggestionId"`
}
