package contract

import (
	"encoding/json"
	"time"
)

// The factory family of the peer interface (multi-host factory design H4).
//
// A home daemon runs its factory's workers on a worker host by calling this
// family on the host's socket, under a grant that host's owner issued for the
// home's origin and one project on the host. The family's authority is
// CoordinatorPeerGrant.FactoryWorker, independent of the three assignment
// authorities, and its routes are under CoordinatorPeerFactoryPrefix: the
// assignment interface's own prefix, so the browser forwarding surface refuses
// them and no containerized viewer may call them.
//
// Every request is keyed by (origin, item, effect) and fingerprinted: its
// receipt is written before the operation has any side effect, so a repeated or
// reconciled request reads the receipt rather than running the operation a
// second time, and a changed payload under one key is a conflict. Observe is
// read-only and keyless.

// CapabilityCoordinatorFactory is the additive capability a daemon that serves
// the factory family advertises on its hello and its grant list.
const CapabilityCoordinatorFactory = "coordinatorFactory"

// CoordinatorPeerFactoryPrefix is the factory family's path prefix on the
// daemon's socket: one route per factoryHost operation is registered under it.
const CoordinatorPeerFactoryPrefix = "/api/coordinator/peers/factory/"

// The states a factory receipt can stand in. Dispatched is written before the
// operation's side effect; done, refused and uncertain are written after it;
// revoked is set when the grant that admitted the operation was revoked.
const (
	CoordinatorPeerFactoryDispatched = "dispatched"
	CoordinatorPeerFactoryDone       = "done"
	CoordinatorPeerFactoryRefused    = "refused"
	CoordinatorPeerFactoryUncertain  = "uncertain"
	CoordinatorPeerFactoryRevoked    = "revoked"
)

// CoordinatorPeerFactoryRequest is one factory host operation the home asks a
// peer host to perform for one of its items.
type CoordinatorPeerFactoryRequest struct {
	// Origin is the home daemon's instance identity; Host is the worker host's,
	// as the home believes it. A daemon that is not that instance refuses
	// the request rather than running work meant for another daemon.
	Origin string `json:"origin"`
	Host   string `json:"host"`
	// ProjectID is the host's project the grant covers. The operation runs
	// under the host's own trust, sandbox, workspaces and slot limit for it.
	ProjectID string `json:"projectId"`
	// ItemID and EffectID are the home's identities for the item and the
	// effect whose operation this is. They key the durable receipt with the
	// origin, so two homes may reuse both without colliding.
	ItemID   string `json:"itemId"`
	EffectID string `json:"effectId,omitempty"`
	// Operation names the factoryHost operation; the route names it too, and
	// the host refuses a request that disagrees with its route.
	Operation string `json:"operation,omitempty"`
	// Item is the item as the home's journal holds it.
	Item json.RawMessage `json:"item,omitempty"`
	// Payload is the operation's own arguments.
	Payload json.RawMessage `json:"payload,omitempty"`
}

// CoordinatorPeerFactoryReceipt is a worker host's durable answer for one
// factory operation: what it decided, and the operation's own result.
type CoordinatorPeerFactoryReceipt struct {
	Origin    string `json:"origin"`
	Host      string `json:"host"`
	ProjectID string `json:"projectId"`
	ItemID    string `json:"itemId"`
	EffectID  string `json:"effectId,omitempty"`
	Operation string `json:"operation,omitempty"`
	// State is CoordinatorPeerFactoryDispatched, Done, Refused, Uncertain or
	// Revoked.
	State string `json:"state"`
	// Result is the operation's own result, when the state is done.
	Result json.RawMessage `json:"result,omitempty"`
	// Failure is the machine-readable reason when the state is refused or
	// uncertain.
	Failure string `json:"failure,omitempty"`
	// Revoked is set once the grant that admitted this operation is revoked:
	// the origin's worker is stopped and its checkout follows the release
	// rule (design H4, decision 5).
	Revoked   bool      `json:"revoked,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// CoordinatorPeerFactoryBundle is the header of one streamed bundle transfer
// between a home and a worker host (design H4, decision 3). The bundle's bytes
// follow the header in the same stream, bounded by the host's bundleLimit, and
// the transfer's time bound is scaled to that limit rather than the ten-second
// call bound.
//
// Upload to the host and result download from the host use the same header:
// Offer, Size and SHA256 are what the receiving side verifies before anything
// is fetched, and a partial transfer leaves nothing applied.
type CoordinatorPeerFactoryBundle struct {
	Origin    string `json:"origin"`
	Host      string `json:"host"`
	ProjectID string `json:"projectId"`
	ItemID    string `json:"itemId"`
	EffectID  string `json:"effectId,omitempty"`
	Operation string `json:"operation,omitempty"`
	// Offer is plan 3's bundle offer: the ref each wanted commit must end up
	// on, the receiver's prerequisites, and whether the bundle is full.
	Offer json.RawMessage `json:"offer,omitempty"`
	// Size and SHA256 are the bundle's length and checksum.
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	// Worker and Base name the worker and the base a result bundle is made
	// from; HeadSHA and TreeSHA are the result it carries.
	Worker  *FactoryWorker `json:"worker,omitempty"`
	Base    string         `json:"base,omitempty"`
	HeadSHA string         `json:"headSha,omitempty"`
	TreeSHA string         `json:"treeSha,omitempty"`
}
