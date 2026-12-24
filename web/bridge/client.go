package bridge

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"time"

	"marshal/web/bridge/contract"
)

// MCPClient is one registered MCP consumer.
//
// The token is shown once at creation and stored only as a hash: a
// readable fleet.json must not yield working credentials. Client
// identity exists because per-client autonomy is impossible without it,
// and because a client holding the shared API bearer could bypass MCP
// and drive the REST API directly.
type MCPClient struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Person is whose client this is, when the operator named them: a hold the
	// client makes then shows it as the hold's For, so a team can tell whose
	// hold it is. An existing client has none and works as before.
	Person    string `json:"person,omitempty"`
	TokenHash string `json:"tokenHash"`
	// Autonomous skips the confirmation gate for this client.
	Autonomous bool `json:"autonomous,omitempty"`
	// MaxConcurrent and MaxPerDay bound this client specifically, so a
	// runaway loop in someone's editor cannot spawn fifty agents
	// overnight. Zero means unbounded.
	MaxConcurrent int `json:"maxConcurrent,omitempty"`
	MaxPerDay     int `json:"maxPerDay,omitempty"`
	// AllowedRepos restricts which registered repos this client may
	// target. Empty means every registered repo.
	AllowedRepos []string `json:"allowedRepos,omitempty"`
	// FactoryGrants are this client's explicit factory authority, one
	// record per project. It is additive and optional: a client
	// registered before grants existed holds none, and holding none is
	// the same as holding no authority at all.
	FactoryGrants []MCPFactoryProjectGrant `json:"factoryGrants,omitempty"`
	OwnerID       string                   `json:"ownerId"`
	CreatedAt     time.Time                `json:"createdAt"`
}

// MCPFactoryProjectGrant is one client's factory authority over one
// project. Every capability is independent and defaults to refused, so a
// grant that exists but names nothing grants nothing. Nothing here is
// implied by Autonomous or AllowedRepos: those are fleet-spawn policy, and
// a client that may spawn agents may still propose no factory work.
type MCPFactoryProjectGrant struct {
	ProjectID       string `json:"projectId"`
	Read            bool   `json:"read"`
	CreateDraft     bool   `json:"createDraft"`
	EditDraft       bool   `json:"editDraft"`
	AnswerQuestion  bool   `json:"answerQuestion"`
	ApproveAndQueue bool   `json:"approveAndQueue"`
	// AssessPlanChanges and ApproveRoutineRevision are the plan-revision
	// capabilities. Zero values grant nothing, and omitempty keeps a grant
	// that holds neither marshalling exactly as it always did. Both are
	// checked by the authorizer like every capability above: the first admits
	// a claim on one proposal's assessment and the result its claimant
	// delivers, and the second is one of the facts rechecked under the policy
	// lock before a routine clarification is authorized.
	AssessPlanChanges      bool `json:"assessPlanChanges,omitempty"`
	ApproveRoutineRevision bool `json:"approveRoutineRevision,omitempty"`
	// Backlog admits reading and writing this project's backlog entries: the
	// ranked list of work that is not a plan yet. It is optional and zero
	// grants nothing, so a grant written before it existed marshals exactly as
	// it always did and round trips unchanged.
	Backlog           bool   `json:"backlog,omitempty"`
	ApprovalAuthority string `json:"approvalAuthority"` // none, user_directed, standing
	// Operate admits the run controls: retry, stop, reconcile, drop a need,
	// adopt a head, recover an item and discard a draft's run, through
	// factory_act (factory-manager design D4). It is its own authority on
	// purpose: a grant that may approve work may not thereby restart or stop
	// what is already running, so approval's authority never implies this one.
	// Zero values grant nothing, and omitempty keeps a grant written before
	// both existed marshalling exactly as it always did.
	Operate          bool   `json:"operate,omitempty"`
	OperateAuthority string `json:"operateAuthority,omitempty"` // none, user_directed, standing
	// Merge admits merging an item's reviewed pull requests and declaring the
	// business outcome: merge_pr, merge_and_complete, complete and reopen
	// (factory-manager design D6, plan 6). It is a grant of its own, and nothing
	// implies it — not standing approval, not standing operate, not Autonomous.
	// MergeAuthority is its own authority choice, and standing merge authority
	// is only ever honoured while MergeStanding records who enabled it and when.
	Merge          bool                `json:"merge,omitempty"`
	MergeAuthority string              `json:"mergeAuthority,omitempty"` // none, user_directed, standing
	MergeStanding  *MergeStandingGrant `json:"mergeStanding,omitempty"`
}

// MergeStandingGrant is contract.MergeStandingGrant: the bridge's own name for
// the record a standing merge authority is made of (factory-manager design D6,
// decision 2). One record type serves both grant shapes, so "standing" cannot
// mean two different things in the two places it is stored.
//
// Standing merge authority is not a flag: it is this record, and a stored
// `standing` value without one is treated as user_directed. That is what makes
// "Marshal may merge without asking" something a person had to choose on a
// surface, even if the file is edited by hand afterwards. GrantedBy names the
// surface — "studio" or "tui" — and GrantedAt is the bridge's clock as RFC3339
// text: the form the record travels in through the contract and the wire type.
type MergeStandingGrant = contract.MergeStandingGrant

// factoryMergeGrantedBy is the set of surfaces that may make a standing merge
// grant. A record naming anything else is not a grant this bridge made, so a
// hand-edited value cannot widen anyone's authority.
var factoryMergeGrantedBy = map[string]bool{"studio": true, "tui": true}

// factoryMergeAuthority is the authority a stored merge value really carries:
// standing only when a record says a surface made it, user_directed when the
// value asks for standing without one, and none for nothing configured.
//
// This is the one rule the grant, the built-in access and every admission read,
// so "standing" cannot mean different things in different places.
func factoryMergeAuthority(authority string, standing *MergeStandingGrant) string {
	switch authority {
	case factoryAuthorityUserDirected:
		return factoryAuthorityUserDirected
	case factoryAuthorityStanding:
		if standing == nil || standing.GrantedAt == "" || !factoryMergeGrantedBy[standing.GrantedBy] {
			return factoryAuthorityUserDirected
		}
		return factoryAuthorityStanding
	}
	return factoryAuthorityNone
}

// factoryMergeSurface validates the surface a standing merge grant names: the
// TUI's access frame or the Studio's MCP tab, and nothing else. It is the value
// a grant records, never a claim a caller may widen.
func factoryMergeSurface(surface string) (string, error) {
	if factoryMergeGrantedBy[surface] {
		return surface, nil
	}
	return "", fmt.Errorf("%w: surface must be tui or studio", errFactoryGrantInvalid)
}

// factoryMergeSurfaceOrStudio is factoryMergeSurface for a request that may
// leave the field out. A write that names no surface is the Studio's, which is
// where every access layer was edited before the field existed, so an older
// client keeps working; a value it does name must be a known one.
func factoryMergeSurfaceOrStudio(surface string) (string, error) {
	if surface == "" {
		return "studio", nil
	}
	return factoryMergeSurface(surface)
}

// factoryMergeSurfaceOrDefault reads the optional surface a management write
// carries. A write that names none is the Studio's, which is where a client's
// grants have always been edited; the access routes always name theirs.
func factoryMergeSurfaceOrDefault(surfaces []string) string {
	if len(surfaces) > 0 && surfaces[0] != "" {
		return surfaces[0]
	}
	return "studio"
}

// stampMergeStanding settles the record a client grant's standing merge
// authority is made of. The caller holds the policy lock, and current is the
// grant the store holds, so the transition it detects is the one this write
// makes.
//
// A write that asks for standing when the store already did is not the choice
// that made the grant: the record stays exactly as stored, so an unrelated edit
// does not move its date and a hand-written `standing` with no record stays
// user_directed rather than being stamped into authority here.
func stampMergeStanding(grant, current MCPFactoryProjectGrant, surface string, now time.Time) MCPFactoryProjectGrant {
	if grant.MergeAuthority != factoryAuthorityStanding {
		// Leaving standing clears the record: a value that no longer asks for
		// standing must not keep the evidence that once did (decision 2).
		grant.MergeStanding = nil
		return grant
	}
	if current.MergeAuthority == factoryAuthorityStanding {
		grant.MergeStanding = copyMergeStanding(current.MergeStanding)
		return grant
	}
	grant.MergeStanding = &MergeStandingGrant{GrantedAt: now.UTC().Format(time.RFC3339), GrantedBy: surface}
	return grant
}

// stampMarshalMergeStanding is stampMergeStanding for one built-in access layer.
// A layer that names a non-standing authority stores the zero record, so the
// stored value says this layer holds no standing grant. What stops it borrowing
// the record beneath is the authority it names, not that marker: the resolver
// takes a record only from the layer that also names the authority (decision 2).
func stampMarshalMergeStanding(incoming, current MarshalFactoryAccess, surface string, now time.Time) MarshalFactoryAccess {
	out := incoming
	if out.MergeAuthority == nil {
		// The layer leaves the choice to the one beneath it, and the record
		// with it: a record kept here — the zero one an earlier explicit denial
		// stored, or a grant the layer once made — would override the record of
		// the layer it now inherits (decision 2). What a client echoes back from
		// its own read is not a statement about this layer.
		out.MergeStanding = nil
		return out
	}
	if *incoming.MergeAuthority != factoryAuthorityStanding {
		out.MergeStanding = &MergeStandingGrant{}
		return out
	}
	if current.MergeAuthority != nil && *current.MergeAuthority == factoryAuthorityStanding {
		out.MergeStanding = copyMergeStanding(current.MergeStanding)
		return out
	}
	out.MergeStanding = &MergeStandingGrant{GrantedAt: now.UTC().Format(time.RFC3339), GrantedBy: surface}
	return out
}

// FactoryGrantState is one client/project pair's stored grant and the
// opaque version that guards writes to it. Version is a hash of the
// canonical grant JSON, so an editor that writes from a stale read is
// refused rather than silently overwriting someone else's edit.
type FactoryGrantState struct {
	ClientID  string                 `json:"clientId"`
	ProjectID string                 `json:"projectId"`
	Grant     MCPFactoryProjectGrant `json:"grant"`
	Version   string                 `json:"version"`
}

// MarshalFactoryAccess is contract.MarshalFactoryAccess: the bridge's own name
// for the access type stored and reported here. Its merge fields are the
// business-outcome capability's own authority and the record a standing grant
// is made of (factory-manager design D6).
type MarshalFactoryAccess = contract.MarshalFactoryAccess

// marshalAuthorityFor is the authority this access carries for one
// capability: the run controls' own, merge's own, or approval's for every
// other. It is the same choice marshalAccessAllows and grantAllows make, kept
// here so an operation is journalled under the authority that admitted it
// rather than under another capability's.
func marshalAuthorityFor(a MarshalFactoryAccess, capability string) *string {
	switch capability {
	case factoryCapabilityOperate:
		return a.OperateAuthority
	case factoryCapabilityMerge:
		return a.MergeAuthority
	}
	return a.ApprovalAuthority
}

// cloneMarshalFactoryAccess returns a copy that shares no storage with a.
// Every field is a pointer, so without it a caller could reach into a stored
// value through the one it was handed.
func cloneMarshalFactoryAccess(a MarshalFactoryAccess) MarshalFactoryAccess {
	out := a
	out.Read = copyBool(a.Read)
	out.CreateDraft = copyBool(a.CreateDraft)
	out.EditDraft = copyBool(a.EditDraft)
	out.AnswerQuestion = copyBool(a.AnswerQuestion)
	out.ApproveAndQueue = copyBool(a.ApproveAndQueue)
	out.Operate = copyBool(a.Operate)
	out.Merge = copyBool(a.Merge)
	if a.ApprovalAuthority != nil {
		authority := *a.ApprovalAuthority
		out.ApprovalAuthority = &authority
	}
	if a.OperateAuthority != nil {
		authority := *a.OperateAuthority
		out.OperateAuthority = &authority
	}
	if a.MergeAuthority != nil {
		authority := *a.MergeAuthority
		out.MergeAuthority = &authority
	}
	out.MergeStanding = copyMergeStanding(a.MergeStanding)
	return out
}

// copyMergeStanding is a fresh record, or nil. A nil pointer stays nil (unset,
// so the layer takes the one beneath it), and a pointer to the zero grant stays
// a stored "no record" beside a non-standing authority.
func copyMergeStanding(g *MergeStandingGrant) *MergeStandingGrant {
	if g == nil {
		return nil
	}
	record := *g
	return &record
}

// copyBool is a fresh pointer to the same bool, or nil.
func copyBool(b *bool) *bool {
	if b == nil {
		return nil
	}
	return boolPtr(*b)
}

// MarshalSessionBinding is the server-owned association between one
// authenticated built-in session and the project it may act on. It is
// established by the control plane's trusted session association and never by
// a tool argument or a request body. Generation changes on a restart or an
// owner change, so credentials and verified receipts cannot cross one.
type MarshalSessionBinding struct {
	InstanceID string `json:"instanceId"`
	ProjectID  string `json:"projectId"`
	SessionID  string `json:"sessionId"`
	WorkerID   string `json:"workerId,omitempty"`
	ItemID     string `json:"itemId,omitempty"`
	Role       string `json:"role,omitempty"`
	Generation string `json:"generation"`
	// CoordinatorTaskID is the host's one Marshal conversation whose task
	// this binding belongs to. A binding that names none is a project
	// session's.
	CoordinatorTaskID string `json:"coordinatorTaskId,omitempty"`
	// ThreadID is the Marshal thread whose session this binding belongs to. A
	// binding that names one has no CoordinatorTaskID and reaches only the
	// thread's own projects.
	ThreadID string `json:"threadId,omitempty"`
	// External says an external agent runs this session. It only narrows the
	// access: an external binding is held to externalTools and never carries
	// the person's decisions.
	External bool `json:"external,omitempty"`
}

// MarshalConnectionStatus is what the control plane reports about one built-in
// session's factory connection: the state it reached, the identities it
// verified, and the effective access every pointer of which has been resolved.
//
// Source names the layers that contributed and whether each was the stored
// override or the default beneath it; it names no paths and no authority.
type MarshalConnectionStatus struct {
	State      string               `json:"state"` // connected, unavailable, ambiguous, unsupported, stale
	InstanceID string               `json:"instanceId,omitempty"`
	ProjectID  string               `json:"projectId,omitempty"`
	SessionID  string               `json:"sessionId,omitempty"`
	VerifiedAt string               `json:"verifiedAt,omitempty"` // RFC3339 UTC
	Access     MarshalFactoryAccess `json:"access"`
	Source     map[string]string    `json:"source,omitempty"` // project or session
}

// marshalStateConnected is the one connection state this task reports. The
// enrollment states — unavailable, ambiguous, unsupported, stale — belong to
// the session association that establishes a binding.
const marshalStateConnected = "connected"

// marshalFactoryAccessDefault is the effective access of a verified built-in
// session nothing has been stored for: it may read the project's factory and
// create a draft for a person to review, and may change nothing else.
func marshalFactoryAccessDefault() MarshalFactoryAccess {
	none := factoryAuthorityNone
	return MarshalFactoryAccess{
		Read:              boolPtr(true),
		CreateDraft:       boolPtr(true),
		EditDraft:         boolPtr(false),
		AnswerQuestion:    boolPtr(false),
		ApproveAndQueue:   boolPtr(false),
		ApprovalAuthority: &none,
		Operate:           boolPtr(false),
		OperateAuthority:  &none,
		Merge:             boolPtr(false),
		MergeAuthority:    &none,
	}
}

// marshalCoordinatorFactoryAccessDefault is the base access of this host's one
// Marshal conversation (marshal-always-on D10): the read-only default plus the
// two capabilities its own acts need, each still under a person's direction,
// and never a merge.
//
// It is a base, not a grant: the project's own stored defaults and any session
// override are applied over it exactly as they are over the read-only default,
// so a project that denies Marshal keeps denying it. And a person's direction is
// what the authority names, so anything outside the limits still owes its
// receipt.
func marshalCoordinatorFactoryAccessDefault() MarshalFactoryAccess {
	directed := factoryAuthorityUserDirected
	access := marshalFactoryAccessDefault()
	access.ApproveAndQueue = boolPtr(true)
	access.ApprovalAuthority = &directed
	access.Operate = boolPtr(true)
	access.OperateAuthority = &directed
	return access
}

// resolveMarshalFactoryAccess is the effective access of one built-in
// principal: the read-only default, then each layer in the order it is given —
// project defaults first, the session/worker override second. A field a layer
// leaves unset inherits the layer beneath it; an explicit false is a denial and
// stays one.
func resolveMarshalFactoryAccess(layers ...MarshalFactoryAccess) MarshalFactoryAccess {
	return resolveMarshalFactoryAccessFrom(marshalFactoryAccessDefault(), layers...)
}

// resolveMarshalFactoryAccessFrom is resolveMarshalFactoryAccess over a base
// other than the read-only default: the host's one Marshal conversation resolves
// over its own base (marshalCoordinatorFactoryAccessDefault), and every other
// binding over the default. The layers decide the same way either way.
func resolveMarshalFactoryAccessFrom(base MarshalFactoryAccess, layers ...MarshalFactoryAccess) MarshalFactoryAccess {
	effective := base
	for _, layer := range layers {
		if layer.Read != nil {
			effective.Read = copyBool(layer.Read)
		}
		if layer.CreateDraft != nil {
			effective.CreateDraft = copyBool(layer.CreateDraft)
		}
		if layer.EditDraft != nil {
			effective.EditDraft = copyBool(layer.EditDraft)
		}
		if layer.AnswerQuestion != nil {
			effective.AnswerQuestion = copyBool(layer.AnswerQuestion)
		}
		if layer.ApproveAndQueue != nil {
			effective.ApproveAndQueue = copyBool(layer.ApproveAndQueue)
		}
		if layer.ApprovalAuthority != nil {
			authority := *layer.ApprovalAuthority
			effective.ApprovalAuthority = &authority
		}
		if layer.Operate != nil {
			effective.Operate = copyBool(layer.Operate)
		}
		if layer.OperateAuthority != nil {
			authority := *layer.OperateAuthority
			effective.OperateAuthority = &authority
		}
		if layer.Merge != nil {
			effective.Merge = copyBool(layer.Merge)
		}
		if layer.MergeAuthority != nil {
			authority := *layer.MergeAuthority
			effective.MergeAuthority = &authority
			// The record travels with the authority that is made of it: a layer
			// that names no standing clears it rather than lending the one
			// beneath a record it did not grant (decision 2). So a `standing`
			// beneath a layer that reset to inherit is user_directed again.
			effective.MergeStanding = copyMergeStanding(layer.MergeStanding)
		}
	}
	return effective
}

// clone returns a copy that shares no mutable storage with c, so a caller
// cannot reach into the store through the value it was handed.
func (c MCPClient) clone() MCPClient {
	out := c
	out.AllowedRepos = append([]string(nil), c.AllowedRepos...)
	out.FactoryGrants = append([]MCPFactoryProjectGrant(nil), c.FactoryGrants...)
	return out
}

// tokenBytes is the entropy in a client token. 32 bytes is well beyond
// guessing range and keeps the hex form a manageable 64 characters.
const tokenBytes = 32

// NewClientToken mints a token, returning the plaintext to show the
// operator once and the hash to persist.
func NewClientToken() (plain, hash string, err error) {
	var b [tokenBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", "", fmt.Errorf("bridge: generate client token: %w", err)
	}
	plain = hex.EncodeToString(b[:])
	return plain, HashToken(plain), nil
}

// HashToken is the one-way transform applied before storage.
func HashToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// MatchClient finds the client a presented token belongs to.
//
// Every candidate is compared even after a match, and the comparison is
// constant-time, so neither the elapsed time nor the position in the
// list reveals which client matched — or whether any did.
func MatchClient(clients []MCPClient, presented string) (MCPClient, bool) {
	want := []byte(HashToken(presented))
	var found MCPClient
	matched := 0
	for _, c := range clients {
		if subtle.ConstantTimeCompare([]byte(c.TokenHash), want) == 1 {
			found = c
			matched++
		}
	}
	return found, matched == 1
}
