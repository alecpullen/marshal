package interaction

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type Mode string

var ErrQuestionsDisabled = errors.New("Full Auto is enabled; proceed with reasonable assumptions without asking questions")

const (
	ModeAsk Mode = "ask"
	ModeAct Mode = "act"
)

type Defaults struct {
	Mode Mode
	Auto bool
}

type State struct {
	Mode   Mode `json:"mode"`
	Auto   bool `json:"auto"`
	System bool `json:"system_access"`
	// Verify is the grant that lets an Ask session run build and test
	// commands whose writes land outside the workspace. It widens Ask's
	// shell ceiling and nothing else: the file tools stay Act-only, and
	// Act's own behaviour is unchanged by it. Omitted when false so a
	// stored state written before the grant existed is unchanged.
	Verify   bool   `json:"verify,omitempty"`
	Revision uint64 `json:"access_revision"`
}

type Patch struct {
	Mode   *Mode `json:"mode,omitempty"`
	Auto   *bool `json:"auto,omitempty"`
	System *bool `json:"system_access,omitempty"`
	Verify *bool `json:"verify,omitempty"`
}

type Ceiling struct {
	Act, Auto, System, Verify bool
}

type Snapshot struct {
	OwnerSessionID string
	ActorSessionID string
	WorkspaceRoot  string
	Access         State
}

type AdmissionLease interface {
	Release()
}

type Authority interface {
	Snapshot() Snapshot
	BeginAdmission(context.Context, Snapshot) (AdmissionLease, error)
}

func Default() Defaults { return Defaults{Mode: ModeAct} }

func ParseMode(raw string) (Mode, error) {
	switch Mode(strings.ToLower(strings.TrimSpace(raw))) {
	case ModeAsk:
		return ModeAsk, nil
	case ModeAct:
		return ModeAct, nil
	default:
		return "", fmt.Errorf("invalid interaction mode %q: use ask or act", raw)
	}
}

// ModeHasEditing reports whether a mode carries editing authority. Canonical
// Act does; the retired editing spellings still count where an unmigrated
// boundary has not translated them yet. A blank or unrecognized mode is
// read-only, so it never counts.
//
// This is the single definition of "this mode can edit": the session's
// capability bookkeeping and the runtime's access-commit validation both ask
// it rather than keeping their own lists, which would silently diverge.
func ModeHasEditing(mode string) bool {
	switch Mode(strings.ToLower(strings.TrimSpace(mode))) {
	case ModeAct, "edit", "copilot", "auto":
		return true
	}
	return false
}

func ValidateDefaults(d Defaults) error {
	if d.Mode != ModeAsk && d.Mode != ModeAct {
		return fmt.Errorf("invalid interaction mode %q", d.Mode)
	}
	if d.Mode == ModeAsk && d.Auto {
		return errors.New("Ask cannot enable Auto")
	}
	return nil
}

func ValidateState(s State) error {
	if err := ValidateDefaults(Defaults{Mode: s.Mode, Auto: s.Auto}); err != nil {
		return err
	}
	if s.Revision == 0 {
		return errors.New("interaction authority is not initialized")
	}
	return nil
}

func Apply(s State, p Patch) (State, error) {
	if err := ValidateState(s); err != nil {
		return s, err
	}
	if p.Mode == nil && p.Auto == nil && p.System == nil && p.Verify == nil {
		return s, errors.New("empty interaction patch")
	}
	next := s
	if p.Mode != nil {
		if *p.Mode != ModeAsk && *p.Mode != ModeAct {
			return s, fmt.Errorf("invalid interaction mode %q", *p.Mode)
		}
		next.Mode, next.Auto = *p.Mode, false
	}
	if p.Auto != nil {
		if *p.Auto && p.Mode != nil && *p.Mode == ModeAsk {
			return s, errors.New("Ask cannot enable Auto")
		}
		next.Auto = *p.Auto
		if *p.Auto {
			next.Mode = ModeAct
		}
	}
	if p.System != nil {
		next.System = *p.System
	}
	// Verify is granted to an Ask actor and refused by a ceiling, but it is
	// not an Act grant: it never changes the mode, and Act ignores it.
	if p.Verify != nil {
		next.Verify = *p.Verify
	}
	// Full Auto preauthorizes broader access as part of the same transaction.
	// Turning Auto off leaves the session's System grant under /system control.
	if next.Auto {
		next.System = true
	}
	if err := ValidateState(next); err != nil {
		return s, err
	}
	return next, nil
}

func Bound(s State, c Ceiling) State {
	if !c.Act {
		s.Mode = ModeAsk
	}
	s.Auto = s.Auto && c.Auto && s.Mode == ModeAct
	s.System = s.System && c.System
	s.Verify = s.Verify && c.Verify
	return s
}

func Intersect(a, b Ceiling) Ceiling {
	return Ceiling{
		Act:    a.Act && b.Act,
		Auto:   a.Auto && b.Auto,
		System: a.System && b.System,
		Verify: a.Verify && b.Verify,
	}
}

func LegacyDefaults(raw string) (Defaults, string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "plan", "default":
		return Defaults{Mode: ModeAsk}, "replaced with Ask; planning remains a skill workflow", nil
	case "edit":
		return Defaults{Mode: ModeAsk}, "replaced with Ask; approval for every file change was retired", nil
	case "copilot":
		return Defaults{Mode: ModeAct}, "replaced with Act", nil
	case "auto":
		return Defaults{Mode: ModeAct, Auto: true}, "replaced with Act + Auto; Auto now preauthorizes destructive workspace commands", nil
	default:
		return Defaults{}, "", fmt.Errorf("invalid legacy interaction mode %q", raw)
	}
}
