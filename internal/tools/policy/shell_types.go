package policy

import (
	"errors"

	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/interaction"
	"marshal/internal/tools/registry"
)

// ShellInput is everything the analyzer needs to resolve one command.
//
// It is the registry's prepared CommandFacts rather than a second description
// of the same command: native preparation, policy evaluation and launch must
// judge one value, so a field added for preparation is a field the analyzer
// reads. The captured Environment rides along for launch but is excluded from
// the evaluation fingerprint (json:"-"); only the analyzed Env is bound.
type ShellInput = registry.CommandFacts

// ShellWord is one decoded shell word. Text is the printed form; Value is the
// decoded literal when Known. SingleField reports whether the word expands to
// exactly one field (no unquoted glob or word splitting).
type ShellWord struct {
	Text        string
	Value       string
	Known       bool
	SingleField bool
}

// ShellFlag is one parsed flag with an optional value.
type ShellFlag struct {
	Name     string
	Value    ShellWord
	HasValue bool
}

// ShellScope classifies where a target lives relative to the actor workspace.
type ShellScope string

const (
	ShellScopeNone      ShellScope = "none"
	ShellScopeWorkspace ShellScope = "workspace"
	ShellScopeReadRoot  ShellScope = "read_root"
	ShellScopeScratch   ShellScope = "scratch"
	ShellScopeExternal  ShellScope = "external"
	ShellScopeUnknown   ShellScope = "unknown"
)

// ShellEffect is the bit set of effects one operation can have.
type ShellEffect uint16

const (
	ShellRead ShellEffect = 1 << iota
	ShellWrite
	ShellDestructive
	ShellEnvironment
	ShellPublish
	ShellPrivilege
	ShellUnknown
	ShellCatastrophic
	// ShellBuildTest marks a build or test run whose writes are caches and
	// artifacts rather than the sources it reads. It is set beside ShellWrite
	// so nothing else about the operation's classification moves, and the Ask
	// ceiling with a verify grant is what reads it.
	ShellBuildTest
)

// ShellTarget is one resolved path target of an operation.
type ShellTarget struct {
	Word           ShellWord
	Path           string
	Scope          ShellScope
	Effect         ShellEffect
	WorkspaceRoot  bool
	EntireRootHome bool
	RawDisk        bool
	// Validated reports that the caller resolved this target with the tool's
	// own path resolver (registry.Tool.ResolvePath), so Path is exactly the
	// file the tool would touch and the operation is one the tool permits.
	// Policy honors a validated target instead of re-deriving a scope from the
	// argument spelling: an approved additional write root and a read-only
	// reference are indistinguishable from the path text alone, and only the
	// tool knows which of them it may write.
	Validated bool
}

// ReasonCode is a stable policy reason identifier. Message wording never
// controls policy.
type ReasonCode string

const (
	ReasonRead                ReasonCode = "shell.read"
	ReasonEdit                ReasonCode = "shell.edit"
	ReasonBuildTest           ReasonCode = "shell.build_test"
	ReasonLocalInstall        ReasonCode = "shell.local_install"
	ReasonDestructive         ReasonCode = "shell.destructive"
	ReasonEnvironment         ReasonCode = "shell.environment"
	ReasonPublishing          ReasonCode = "shell.publishing"
	ReasonWorkspaceRootDelete ReasonCode = "shell.workspace_root_delete"
	ReasonFloorFormat         ReasonCode = "shell.floor.format"
	ReasonFloorRawDisk        ReasonCode = "shell.floor.raw_disk"
	ReasonFloorRootHome       ReasonCode = "shell.floor.root_home"
	ReasonFloorShutdown       ReasonCode = "shell.floor.shutdown"
	ReasonPrivilegeWrapper    ReasonCode = "shell.privilege_wrapper"
	ReasonUnknownExecutable   ReasonCode = "shell.unknown_executable"
	ReasonUnknownFlags        ReasonCode = "shell.unknown_flags"
	ReasonUnknownTarget       ReasonCode = "shell.unknown_target"
	ReasonUnknownPayload      ReasonCode = "shell.unknown_payload"
	ReasonDepthLimit          ReasonCode = "shell.depth_limit"
	ReasonExplicitDeny        ReasonCode = "rule.deny"
	ReasonExplicitAllow       ReasonCode = "rule.allow"
	ReasonExplicitConfirm     ReasonCode = "rule.confirm"
	ReasonToolApproval        ReasonCode = "tool.approval"
	ReasonRequiresAct         ReasonCode = "access.requires_act"
	ReasonRequiresSystem      ReasonCode = "access.requires_system"
	// ReasonSideEffectWrite marks a command whose write is a side effect of
	// running it rather than a target the caller named: a test run asked to
	// rewrite its fixtures, a generator, a formatter's write flag. It is a
	// workspace write, so a verify grant does not admit it.
	ReasonSideEffectWrite ReasonCode = "shell.side_effect_write"
	// ReasonVerifyRefused is the refusal a verify grant gives for a command it
	// does not admit. Its message names the effect that refused it, so a
	// reviewer learns why rather than being told the mode is wrong.
	ReasonVerifyRefused ReasonCode = "access.verify_refused"
)

// PolicyReason is one reason attached to an operation or evaluation.
type PolicyReason struct {
	Code        ReasonCode
	OperationID int
	Rule        string
	Message     string
}

// ShellOperation is one executable operation found in a command.
type ShellOperation struct {
	ID          int
	Start       uint
	End         uint
	Executable  ShellWord
	Subcommand  string
	Argv        []ShellWord
	Flags       []ShellFlag
	Operands    []ShellWord
	Directories []string
	Targets     []ShellTarget
	// WriteTargets are the paths this operation writes on purpose, kept
	// apart from Targets because an operand of a read-and-write command is
	// not always a write: `go test ./pkg` reads ./pkg and writes only caches.
	// Only redirect targets are recorded here; a named write operand stays in
	// Targets, so a policy that must see both checks both (see
	// verifyAdmitsOperation).
	WriteTargets []ShellTarget
	Effects      ShellEffect
	Reasons      []PolicyReason
	// SideEffectWrite marks a write the command makes because of how it was
	// invoked rather than because the caller named a target: a test run asked
	// to rewrite its fixtures, a generator, an UPDATE_* assignment. It is a
	// workspace write, so a verify grant refuses it.
	SideEffectWrite bool
	// Redirect marks an operation that is only a write redirect (a statement
	// with no command word). It has no executable to classify; its Effects are
	// already ShellWrite and its Operands hold the redirect targets.
	Redirect bool
}

// ShellAnalysis is the full parse of one command.
type ShellAnalysis struct {
	Input      ShellInput
	Operations []ShellOperation
	// NoStatements reports a parsed command with nothing to execute: empty, or
	// comments only. Every other command must analyze to at least one
	// operation; an empty Operations list for a command with statements is a
	// gap in the walker, and evaluation fails closed on it.
	NoStatements bool
}

// CapabilityRequirement is the interaction capability an evaluation needs.
type CapabilityRequirement struct {
	Act    bool
	System bool
}

// Evaluation is the outcome of evaluating one tool input.
type Evaluation struct {
	Decision             Decision
	Required             CapabilityRequirement
	Reasons              []PolicyReason
	ExactCommandApproval bool
	// Contained allows the command only inside the throwaway sandbox.
	Contained bool
}

// ConfigSource returns the current config, session rules, session permission
// grants and access revision.
type ConfigSource func() (config.Config, []string, []session.PermissionGrant, uint64)

// Input is one tool invocation to evaluate.
type Input struct {
	ToolName   string
	Args       map[string]any
	ActorState interaction.State
	Shell      *ShellAnalysis
	Targets    []ShellTarget
	// WorkspaceRoot is the active workspace a non-shell tool writes into. It
	// scopes the Act edit allowance: a routine edit inside the workspace needs
	// no approval, one outside it needs System first. Empty means the root is
	// unknown, so an absolute target cannot be placed and fails closed.
	WorkspaceRoot string
}

// ErrStalePolicy reports that the policy snapshot changed under an evaluation.
var ErrStalePolicy = errors.New("policy snapshot changed")
