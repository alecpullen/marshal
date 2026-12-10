package contract

// FactoryWorkerTranscript is a factory worker's transcript read without a
// runtime, for a worker that is not running: parked, or its item finished.
//
// The read starts, resumes, loads and attaches nothing and takes no agent
// slot, so it can never run a worker behind its work item. A worker with a
// running agent is State "live" and carries no transcript: it is read through
// its session, as any live session is.
type FactoryWorkerTranscript struct {
	// AgentID is the worker's agent.
	AgentID string `json:"agentId"`
	// State is "live" (read the session instead), "parked" (Stack is the
	// stored transcript) or "unavailable" (Reason says why there is none).
	State string `json:"state"`
	// Stack is the stored transcript, as session/stack would answer it, for
	// State "parked". It is the transcript as of the session's last write.
	Stack *StackSnapshot `json:"stack,omitempty"`
	// ReadAt is when the bridge read it, RFC 3339.
	ReadAt string `json:"readAt,omitempty"`
	// Reason is the bridge's words for State "unavailable".
	Reason string `json:"reason,omitempty"`
}
