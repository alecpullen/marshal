package contract

// Marshal's built-in factory access, as its user-side surface reads and writes
// it: `GET /api/marshal/access`, `PUT /api/marshal/access/default` and
// `PUT /api/marshal/access/override`.
//
// The declarations are the bridge's own, moved here unchanged so both clients
// are generated from one source; `web/bridge` aliases each name to the type
// below, so no bridge code changed with the move. The bridge keeps the two
// helpers that act on a layer — copying one and reading its authority — beside
// its own resolution logic, because they are policy and this package is wire.

// MarshalFactoryAccess is a built-in principal's factory authority, in the
// shape both the store and the connection status report it. Every field is a
// pointer because "unset" and an explicit false are different answers: an
// unset field inherits the layer beneath it, while an explicit false is a
// denial that stays one until it is reset.
//
// The effective default is read-only — read on, every mutation off, no
// approval authority — and a project default then a session/worker override
// replace each field they carry. Nothing here is widened by a role: a worker's
// role and item are recorded, never consulted.
type MarshalFactoryAccess struct {
	Read              *bool   `json:"read,omitempty"`
	CreateDraft       *bool   `json:"createDraft,omitempty"`
	EditDraft         *bool   `json:"editDraft,omitempty"`
	AnswerQuestion    *bool   `json:"answerQuestion,omitempty"`
	ApproveAndQueue   *bool   `json:"approveAndQueue,omitempty"`
	ApprovalAuthority *string `json:"approvalAuthority,omitempty"` // none, user_directed, standing
	// Operate is the run controls' capability — retry, stop, reconcile, drop a
	// need, adopt a head, recover, discard — and OperateAuthority is its own
	// authority choice, separate from approval's on purpose: a session allowed
	// to approve work is not thereby allowed to restart or stop what runs
	// (factory-manager design D4, decision 4). Both are optional, so a stored
	// access written before them resolves and round trips exactly as it did.
	Operate          *bool   `json:"operate,omitempty"`
	OperateAuthority *string `json:"operateAuthority,omitempty"` // none, user_directed, standing
}

// MarshalAccessLayer is one level's stored built-in access and the opaque
// version a write to it must name. A level is the project's defaults when it
// carries no session, and one session's (or worker's) override when it does.
// Unset fields inherit the level beneath; an explicit false is a denial that
// stays one until it is reset.
type MarshalAccessLayer struct {
	Access  MarshalFactoryAccess `json:"access"`
	Version string               `json:"version"`
}

// MarshalAccessView is one session's Studio connection and effective built-in
// access, as the user-side surface reads it and as every write answers.
//
// State is the connection the surface reports: connected, ambiguous,
// unavailable, unsupported or unauthorized. The layers, the effective access
// and its Source are the policy, which is stored whether or not a connection
// is up: an offline state never implies an unreadable or unwritable policy.
type MarshalAccessView struct {
	State      string   `json:"state"`
	InstanceID string   `json:"instanceId,omitempty"`
	Generation string   `json:"generation,omitempty"`
	ProjectID  string   `json:"projectId,omitempty"`
	SessionID  string   `json:"sessionId,omitempty"`
	WorkerID   string   `json:"workerId,omitempty"`
	Candidates []string `json:"candidates,omitempty"`
	// SelectedProjectID is the project a person chose for a session whose
	// enrollment named more than one. SelectionVersion is the opaque version
	// a selection write must name.
	SelectedProjectID string              `json:"selectedProjectId,omitempty"`
	SelectionVersion  string              `json:"selectionVersion,omitempty"`
	Default           MarshalAccessLayer  `json:"default"`
	Override          *MarshalAccessLayer `json:"override,omitempty"`
	// OverrideVersion is the version a session-layer write must name. It is
	// present even when no override is stored: that level reports the stable
	// version of the absent value, so the first write from an editor that has
	// read it is conditional on exactly what it was shown.
	OverrideVersion string               `json:"overrideVersion,omitempty"`
	Effective       MarshalFactoryAccess `json:"effective"`
	Source          map[string]string    `json:"source,omitempty"`
	// Editable says the surface may write both layers. It follows the policy
	// the server will actually store, not the connection state.
	Editable bool `json:"editable"`
	// CredentialIssuedAt and CredentialPresentedAt are the enrollment's
	// timestamps, RFC 3339. Present is the distinction the state cannot draw:
	// a connected session with no CredentialPresentedAt has enrolled, and its
	// runtime has not presented the credential — no built-in tools.
	CredentialIssuedAt    string `json:"credentialIssuedAt,omitempty"`
	CredentialPresentedAt string `json:"credentialPresentedAt,omitempty"`
}

// MarshalAccessDefaultWrite is PUT /api/marshal/access/default's body: the
// whole project-default layer, and the version the editor read before
// changing it. A version that no longer matches is refused as a conflict, so a
// write never silently replaces someone else's edit.
type MarshalAccessDefaultWrite struct {
	ProjectID string               `json:"projectId"`
	Access    MarshalFactoryAccess `json:"access"`
	Version   string               `json:"version"`
}
