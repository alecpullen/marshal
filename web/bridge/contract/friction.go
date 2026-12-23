package contract

// The harness friction wire types (ML-09): the JSON the agent's
// project/friction and project/friction_example calls exchange, and the bodies
// the bridge's friction routes carry. The bridge relays the agent's own
// encoding, so every key here matches internal/postmortem/friction.go field
// for field and omission for omission.
//
// FrictionSignal is a plain string here (one of the two FrictionSignal*
// constants) so a newer agent's unknown signal crosses the wire intact rather
// than being collapsed to an enum member.

const (
	FrictionSignalParseFailure = "tool_call_parse_failure"
	FrictionSignalOutputLimit  = "tool_call_output_limit"
)

// FrictionRef locates an exact saved report revision and raw section entry.
// It is a selector, not proof of ownership or permission. Scope names the
// receiving host and canonical project of an HTTP answer; the bridge strips
// it before forwarding to the agent.
type FrictionRef struct {
	SessionID string `json:"sessionId"`
	Revision  string `json:"revision"`
	Signal    string `json:"signal"`
	Index     int    `json:"index"`
	Scope     string `json:"scope,omitempty"`
}

// FrictionBucket reports per-signal coverage and counts. Examples are empty
// for a nonrecurring signal and never carry report text.
type FrictionBucket struct {
	Signal      string        `json:"signal"`
	Covered     int           `json:"covered"`
	Affected    int           `json:"affected"`
	Occurrences int64         `json:"occurrences"`
	Examples    []FrictionRef `json:"examples"`
}

// FrictionReview is one on-demand snapshot; a zero sample means no sessions.
type FrictionReview struct {
	ReviewedAt string           `json:"reviewedAt"`
	Sampled    int              `json:"sampled"`
	Buckets    []FrictionBucket `json:"buckets"`
}

// FrictionExcerpt returns only allowlisted fields. When Available is false,
// there is no verified report revision or entry and all other fields are empty.
type FrictionExcerpt struct {
	Available    bool   `json:"available"`
	SessionID    string `json:"sessionId,omitempty"`
	ReportedAt   string `json:"reportedAt,omitempty"`
	Signal       string `json:"signal,omitempty"`
	Count        int    `json:"count,omitempty"`
	Detail       string `json:"detail,omitempty"`
	Tool         string `json:"tool,omitempty"`
	FinishReason string `json:"finishReason,omitempty"`
}
