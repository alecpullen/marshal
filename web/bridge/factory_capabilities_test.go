package bridge

import (
	"context"
	"errors"
	"testing"
)

// TestGitHubReportsEveryFactoryCapability: GitHub performs every operation the
// factory can ask a forge for, and says so for a repository and credential
// rather than because of its name. A forge that reported less would be used
// for what it has and refused for the rest, so the report is what the
// preflight reads in place of "is this GitHub".
func TestGitHubReportsEveryFactoryCapability(t *testing.T) {
	g := &githubForge{}
	report, err := g.FactoryCapabilities(context.Background(), Repo{URL: "https://github.com/owner/repo", Forge: "github"}, Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("GitHub reports its capabilities: %v", err)
	}
	if len(report) != len(FactoryForgeOperations) {
		t.Fatalf("GitHub reports %d operations, the factory asks for %d", len(report), len(FactoryForgeOperations))
	}
	reported := map[FactoryForgeOperation]bool{}
	for _, c := range report {
		reported[c.Operation] = true
		if !c.Supported {
			t.Fatalf("GitHub reports %q unsupported: %s", c.Operation, c.Reason)
		}
	}
	for _, op := range FactoryForgeOperations {
		if !reported[op] {
			t.Fatalf("GitHub does not report %q", op)
		}
	}
	set, err := FactoryCapabilities(context.Background(), g, Repo{URL: "https://github.com/owner/repo", Forge: "github"}, Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("read GitHub's report: %v", err)
	}
	if missing, ok := set.FirstMissing(FactoryRequiredOperations); ok {
		t.Fatalf("GitHub is missing the required operation %q", missing)
	}
	if _, ok := set.FirstMissing(FactoryForgeOperations); ok {
		t.Fatal("GitHub cannot run the whole factory lifecycle")
	}
}

// factoryCoreForge is the required factory interface and nothing else: the
// forge a test asks "what can this do" about without any optional capability.
type factoryCoreForge struct{ factoryForgeStubs }

func (factoryCoreForge) ObserveFactoryCI(context.Context, Repo, string, Credential) (FactoryCI, error) {
	return FactoryCI{}, nil
}

func (factoryCoreForge) FindFactoryPR(context.Context, Repo, string, string, Credential) (*FactoryPR, error) {
	return nil, nil
}

func (factoryCoreForge) GetFactoryPR(context.Context, Repo, int, Credential) (FactoryPR, error) {
	return FactoryPR{}, nil
}

func (factoryCoreForge) SetFactoryDraft(context.Context, Repo, FactoryPR, bool, Credential) error {
	return nil
}

// factoryOptionalForge is the core forge plus every optional capability, which
// is the most a forge without a report can claim.
type factoryOptionalForge struct{ factoryCoreForge }

func (factoryOptionalForge) UpdateFactoryPRDescription(context.Context, Repo, int, string, Credential) error {
	return nil
}

func (factoryOptionalForge) SetFactoryPRBase(context.Context, Repo, int, string, Credential) error {
	return nil
}

func (factoryOptionalForge) DeleteFactoryBranch(context.Context, Repo, string, Credential) error {
	return nil
}

func (factoryOptionalForge) MergeFactoryPR(context.Context, Repo, FactoryPRMergeRequest, Credential) error {
	return nil
}

func (factoryOptionalForge) ReRunFactoryCheck(context.Context, Repo, CheckInfo, Credential) error {
	return nil
}

func (factoryOptionalForge) ReadFactoryCheck(context.Context, Repo, string, FactoryCheckKey, Credential) (string, bool, error) {
	return "", false, nil
}

// TestFactoryCapabilitiesFromJudgesTheInterfaces: a forge without a report is
// judged by the interfaces it implements, and only those. The set can
// under-claim but never over-claim, which is why a forge that implements the
// optional interfaces reaches the whole list and one that implements only the
// required interface is left short of the merge the factory needs.
func TestFactoryCapabilitiesFromJudgesTheInterfaces(t *testing.T) {
	core := FactoryCapabilitiesFrom(factoryCoreForge{})
	for _, op := range []FactoryForgeOperation{FactoryOperationObserveCI, FactoryOperationCILogs, FactoryOperationFind, FactoryOperationRead, FactoryOperationDraft} {
		if !core.Supports(op) {
			t.Fatalf("a factory forge without options does not support %q", op)
		}
	}
	for _, op := range []FactoryForgeOperation{FactoryOperationDescription, FactoryOperationRetarget, FactoryOperationDeleteBranch, FactoryOperationMerge, FactoryOperationMergeHeadGuard, FactoryOperationReRunCheck, FactoryOperationReadCheck} {
		if core.Supports(op) {
			t.Fatalf("a factory forge without options claims %q", op)
		}
		if _, ok := core.Reason(op); ok {
			t.Fatalf("%q is named by a set that never saw it", op)
		}
	}
	if missing, ok := core.FirstMissing(FactoryRequiredOperations); !ok || missing != FactoryOperationMergeHeadGuard {
		t.Fatalf("the first missing required operation is %q, %v", missing, ok)
	}

	full := FactoryCapabilitiesFrom(factoryOptionalForge{})
	if missing, ok := full.FirstMissing(FactoryForgeOperations); ok {
		t.Fatalf("a forge implementing every optional interface is missing %q", missing)
	}
}

// TestFactoryCapabilitySetIgnoresAnOperationItWasNotGiven: a report that names
// no reason and no operation leaves the operation unsupported, because a forge
// that says nothing has not claimed it.
func TestFactoryCapabilitySetIgnoresAnOperationItWasNotGiven(t *testing.T) {
	set := FactoryCapabilitySet{FactoryOperationObserveCI: "no CI API on this instance"}
	if set.Supports(FactoryOperationObserveCI) {
		t.Fatal("an unsupported operation reads as supported")
	}
	if reason, ok := set.Reason(FactoryOperationObserveCI); !ok || reason == "" {
		t.Fatalf("the reason is %q, %v", reason, ok)
	}
	if set.Supports(FactoryOperationMerge) {
		t.Fatal("an operation the report never named reads as supported")
	}
}

// TestFactoryBranchDeleterForAsksTheInterface: branch delete is asked for
// through the same typed helper as every other optional capability, so a forge
// without it is refused with the sentinel rather than simulated — and the
// behaviour suite can hold a forge to it.
func TestFactoryBranchDeleterForAsksTheInterface(t *testing.T) {
	if _, err := FactoryBranchDeleterFor(factoryCoreForge{}); !errors.Is(err, ErrFactoryBranchDeleteUnsupported) {
		t.Fatalf("a forge with no branch delete answered %v, want %v", err, ErrFactoryBranchDeleteUnsupported)
	}
	deleter, err := FactoryBranchDeleterFor(factoryOptionalForge{})
	if err != nil {
		t.Fatalf("a forge that deletes branches was refused: %v", err)
	}
	if err := deleter.DeleteFactoryBranch(context.Background(), Repo{}, "branch", Credential{Kind: "pat"}); err != nil {
		t.Fatalf("delete a branch: %v", err)
	}
}
