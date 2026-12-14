package contract

// MarshalFactoryAccess is a built-in principal's factory authority, in the
// shape both the store and the connection status report it. Every field is a
// pointer because "unset" and an explicit false are different answers: an
// unset field inherits the layer beneath it, while an explicit false is a
// denial that stays one until it is reset.
type MarshalFactoryAccess struct {
	Read              *bool   `json:"read,omitempty"`
	CreateDraft       *bool   `json:"createDraft,omitempty"`
	EditDraft         *bool   `json:"editDraft,omitempty"`
	AnswerQuestion    *bool   `json:"answerQuestion,omitempty"`
	ApproveAndQueue   *bool   `json:"approveAndQueue,omitempty"`
	ApprovalAuthority *string `json:"approvalAuthority,omitempty"` // none, user_directed, standing
	Operate           *bool   `json:"operate,omitempty"`
	OperateAuthority  *string `json:"operateAuthority,omitempty"` // none, user_directed, standing
	// Merge is the business-outcome capability — merging an item's reviewed
	// pull requests, completing it and reopening it — with an authority of its
	// own (factory-manager design D6). MergeStanding is the record a standing
	// authority is made of: it is read only from a layer that also names
	// MergeAuthority, so a layer naming none drops it and takes the one
	// beneath, and the zero record is what a layer naming a non-standing
	// authority holds.
	Merge          *bool               `json:"merge,omitempty"`
	MergeAuthority *string             `json:"mergeAuthority,omitempty"` // none, user_directed, standing
	MergeStanding  *MergeStandingGrant `json:"mergeStanding,omitempty"`
}

// MarshalAccessLayer is one level's stored built-in access and the opaque
// version a write to it must name. A level is the project's defaults when it
// carries no session, and one session's (or worker's) override when it does.
type MarshalAccessLayer struct {
	Access  MarshalFactoryAccess `json:"access"`
	Version string               `json:"version"`
}

// MarshalAccessView is one session's Studio connection and effective built-in
// access, as the user-side surface reads it and as every write answers. State
// is connected, ambiguous, unavailable, unsupported or unauthorized.
type MarshalAccessView struct {
	State                 string               `json:"state"`
	InstanceID            string               `json:"instanceId,omitempty"`
	Generation            string               `json:"generation,omitempty"`
	ProjectID             string               `json:"projectId,omitempty"`
	SessionID             string               `json:"sessionId,omitempty"`
	WorkerID              string               `json:"workerId,omitempty"`
	Candidates            []string             `json:"candidates,omitempty"`
	SelectedProjectID     string               `json:"selectedProjectId,omitempty"`
	SelectionVersion      string               `json:"selectionVersion,omitempty"`
	Default               MarshalAccessLayer   `json:"default"`
	Override              *MarshalAccessLayer  `json:"override,omitempty"`
	OverrideVersion       string               `json:"overrideVersion,omitempty"`
	Effective             MarshalFactoryAccess `json:"effective"`
	Source                map[string]string    `json:"source,omitempty"`
	Editable              bool                 `json:"editable"`
	CredentialIssuedAt    string               `json:"credentialIssuedAt,omitempty"`
	CredentialPresentedAt string               `json:"credentialPresentedAt,omitempty"`
}

// PutMarshalAccessDefaultRequest is the body of PUT /api/marshal/access/default.
type PutMarshalAccessDefaultRequest struct {
	ProjectID string               `json:"projectId"`
	Access    MarshalFactoryAccess `json:"access"`
	Version   string               `json:"version"`
	// Surface names the screen that made the change: "tui" or "studio". A
	// standing merge authority is recorded with it, so a grant can say
	// afterwards who enabled it (factory-manager design D6). It is optional:
	// a body that omits it is the Studio's.
	Surface string `json:"surface,omitempty"`
}

// PutMarshalAccessOverrideRequest is the body of PUT /api/marshal/access/override.
type PutMarshalAccessOverrideRequest struct {
	ProjectID string               `json:"projectId"`
	SessionID string               `json:"sessionId"`
	WorkerID  string               `json:"workerId"`
	Access    MarshalFactoryAccess `json:"access"`
	Version   string               `json:"version"`
	// Surface names the screen that made the change, as in the default
	// route: "tui" or "studio".
	Surface string `json:"surface,omitempty"`
}

// PutMarshalSelectionRequest is the body of PUT /api/marshal/access/selection.
type PutMarshalSelectionRequest struct {
	SessionID string `json:"sessionId"`
	ProjectID string `json:"projectId"`
	Version   string `json:"version"`
}
