package contract

import (
	"time"
)

// The plan handoff's wire types: what a planning thread freezes for the
// factory's review, and what a review answers.
//
// The declarations are the bridge's own (web/bridge/plan_snapshot.go), moved
// here so both clients are generated from one source; the bridge aliases each
// name to the type below. Two shapes are flattened rather than embedded: a Go
// embedded field has no mapping in either generated module, and flattening
// changes no JSON byte — the wire shape was already flat, because an embedded
// struct's fields are inlined by encoding/json.
//
// The selection a snapshot freezes — EditSnapshot and SelectedFile — is
// declared in factory.go with the factory's approval, which carries the same
// hashed core.

// PlannerSnapshotArtifact is one piece of text a snapshot froze: the plan or
// the spec the user approved. Its content is stored with the snapshot record
// and its SHA256 is verified on every read, so a review never shows bytes that
// differ from the hash it reports.
type PlannerSnapshotArtifact struct {
	Kind    string `json:"kind"`
	Content string `json:"content"`
	SHA256  string `json:"sha256"`
}

// PlannerSnapshotRequest is the capture's body: the exact plan and spec text
// the user approved, and the repository-relative paths they selected. An empty
// Paths list is a documents-only snapshot.
type PlannerSnapshotRequest struct {
	Plan  string   `json:"plan"`
	Spec  string   `json:"spec"`
	Paths []string `json:"paths"`
}

// PlannerRejection names one path a capture refused and why. A selected path
// is either captured or reported here; it is never silently dropped.
type PlannerRejection struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// PlannerSnapshotFile is one captured file as a review reports it: the frozen
// metadata plus its diff against the base commit. The diff is the text that
// was built at capture time, so the review still works after the workspace it
// came from is gone.
//
// It flattens SelectedFile, which the bridge embeds: the wire shape is
// SelectedFile's fields followed by Diff.
type PlannerSnapshotFile struct {
	Path          string `json:"path"`
	Operation     string `json:"operation"`
	BaseSHA256    string `json:"baseSha256,omitempty"`
	ContentSHA256 string `json:"contentSha256,omitempty"`
	Executable    bool   `json:"executable"`
	Diff          string `json:"diff"`
}

// PlannerSnapshotView is a snapshot as the routes report it. It carries no
// absolute host path: every path in it is the repository-relative one the
// caller selected.
type PlannerSnapshotView struct {
	ID         string                    `json:"id"`
	SHA256     string                    `json:"sha256"`
	BaseCommit string                    `json:"baseCommit"`
	Artifacts  []PlannerSnapshotArtifact `json:"artifacts"`
	Files      []PlannerSnapshotFile     `json:"files"`
	CreatedAt  time.Time                 `json:"createdAt"`
}

// PlannerSnapshotReply is what a capture answers: the snapshot it froze and
// the paths it refused.
//
// It flattens PlannerSnapshotView, which the bridge embeds: the wire shape is
// the view's fields followed by Rejected.
type PlannerSnapshotReply struct {
	ID         string                    `json:"id"`
	SHA256     string                    `json:"sha256"`
	BaseCommit string                    `json:"baseCommit"`
	Artifacts  []PlannerSnapshotArtifact `json:"artifacts"`
	Files      []PlannerSnapshotFile     `json:"files"`
	CreatedAt  time.Time                 `json:"createdAt"`
	Rejected   []PlannerRejection        `json:"rejected"`
}

// PlanBaseMoved is the code of a handoff refused because its files were
// changed against a commit the target branch no longer is. Such a handoff
// creates nothing; the person resolves it by freezing the thread again or by
// handing off the plan without files.
const PlanBaseMoved = "plan_base_moved"
