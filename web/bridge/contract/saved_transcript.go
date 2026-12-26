package contract

// SavedTranscript is a session's transcript as its project's database holds it,
// read without starting, resuming or attaching anything.
type SavedTranscript struct {
	// SessionID is the session the answer is for.
	SessionID string `json:"sessionId"`
	// State is "live" (the session is open: read its stack instead), "saved"
	// (Stack is the stored transcript) or "unavailable" (Reason says why).
	State string `json:"state"`
	// Stack is the stored transcript, as session/stack would answer it, for
	// State "saved". Its revision means nothing to the live transcript's.
	Stack *StackSnapshot `json:"stack,omitempty"`
	// Reason is the bridge's words for State "unavailable".
	Reason string `json:"reason,omitempty"`
}
