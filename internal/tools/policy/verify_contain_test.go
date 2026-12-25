package policy

import (
	"context"
	"errors"
	"strings"
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/interaction"
)

// evalVerifyCommandContained evaluates one command with the shell tool's
// containment flag set or clear.
func evalVerifyCommandContained(t *testing.T, pe *PolicyEngine, state interaction.State, root, cmd string, contain bool) Evaluation {
	t.Helper()
	a, err := AnalyzeShell(ShellInput{
		Command:       cmd,
		WorkspaceRoot: root,
		Dir:           root,
		ScratchRoots:  []string{t.TempDir()},
		Contain:       contain,
	})
	if err != nil {
		t.Fatalf("AnalyzeShell(%q): %v", cmd, err)
	}
	ev, err := pe.EvaluateInput(Input{
		ToolName:      "shell.run",
		ActorState:    state,
		Shell:         &a,
		WorkspaceRoot: root,
	})
	if err != nil {
		t.Fatalf("EvaluateInput(%q): %v", cmd, err)
	}
	return ev
}

func verifyContainedWorkspace(t *testing.T) string {
	t.Helper()
	root := verifyGrantTestWorkspace(t)
	writeVerifyScript(t, root, "scripts/cleanup.sh", `#!/usr/bin/env bash
set -euo pipefail
d=/tmp/cleanup-target
rm -rf "$d"
`)
	return root
}

var verifyContainedCommands = []struct {
	cmd      string
	wantText string
}{
	{"node --version", "cannot be analyzed"},
	{"node --test x", "cannot be analyzed"},
	{"awk '{print $1}' f.txt", "cannot be analyzed"},
	{"scripts/cleanup.sh", "deletes or restores"},
	{"sed -i s/a/b/ f.go", "writes into the workspace"},
	{"cp a b", "writes into the workspace"},
}

// TestVerifyContainsWhatItRefused: a command verify refuses runs contained
// when the shell tool can contain it.
func TestVerifyContainsWhatItRefused(t *testing.T) {
	root := verifyContainedWorkspace(t)
	pe := verifyGrantTestEngine(t)
	granted := verifyGrantState(interaction.ModeAsk, true)

	for _, tc := range verifyContainedCommands {
		t.Run(tc.cmd, func(t *testing.T) {
			got := evalVerifyCommandContained(t, pe, granted, root, tc.cmd, true)
			if got.Decision != DecisionAllow || !got.Contained {
				t.Fatalf("ask+verify %q = %s (contained=%v, reasons=%+v), want allow contained", tc.cmd, got.Decision, got.Contained, got.Reasons)
			}
		})
	}
}

// TestVerifyNeverContains: publishing, changing the environment, privilege, and
// deny or confirm rules stay refused.
func TestVerifyNeverContains(t *testing.T) {
	root := verifyContainedWorkspace(t)
	cfg := config.Default()
	cfg.Tools.Shell.Deny.Patterns = []string{"denied-cmd"}
	cfg.Tools.Shell.Confirm.Commands = []string{"confirmed-cmd"}
	pe := NewEngine(&cfg, nil)
	granted := verifyGrantState(interaction.ModeAsk, true)

	for _, cmd := range []string{"git push", "npm i -g x", "sudo x", "denied-cmd --x", "confirmed-cmd"} {
		got := evalVerifyCommandContained(t, pe, granted, root, cmd, true)
		if got.Decision != DecisionDeny || got.Contained {
			t.Fatalf("ask+verify %q = %s (contained=%v, reasons=%+v), want deny without containment", cmd, got.Decision, got.Contained, got.Reasons)
		}
	}
}

// TestAdmittedStaysUncontained: a command verify already admits runs as it does
// today.
func TestAdmittedStaysUncontained(t *testing.T) {
	root := verifyContainedWorkspace(t)
	pe := verifyGrantTestEngine(t)
	granted := verifyGrantState(interaction.ModeAsk, true)

	got := evalVerifyCommandContained(t, pe, granted, root, "go test ./x", true)
	if got.Decision != DecisionAllow || got.Contained {
		t.Fatalf("ask+verify go test ./x = %s (contained=%v), want allow uncontained", got.Decision, got.Contained)
	}
}

// TestNoContainFlagKeepsTheRefusal: without the containment flag every refusal
// is the one made today, with today's message.
func TestNoContainFlagKeepsTheRefusal(t *testing.T) {
	root := verifyContainedWorkspace(t)
	pe := verifyGrantTestEngine(t)
	granted := verifyGrantState(interaction.ModeAsk, true)

	for _, tc := range verifyContainedCommands {
		t.Run(tc.cmd, func(t *testing.T) {
			got := evalVerifyCommandContained(t, pe, granted, root, tc.cmd, false)
			if got.Decision != DecisionDeny || got.Contained {
				t.Fatalf("ask+verify %q = %s (contained=%v), want deny uncontained", tc.cmd, got.Decision, got.Contained)
			}
			if !hasReason(got, ReasonVerifyRefused) {
				t.Fatalf("ask+verify %q reasons = %+v, want a verify refusal", tc.cmd, got.Reasons)
			}
			var messages []string
			for _, reason := range got.Reasons {
				messages = append(messages, reason.Message)
			}
			if !strings.Contains(strings.Join(messages, " / "), tc.wantText) {
				t.Fatalf("ask+verify %q reasons = %+v, want one mentioning %q", tc.cmd, got.Reasons, tc.wantText)
			}
		})
	}
}

// TestActIsNeverContained: Act never asks for the sandbox.
func TestActIsNeverContained(t *testing.T) {
	root := verifyContainedWorkspace(t)
	pe := verifyGrantTestEngine(t)
	act := verifyGrantState(interaction.ModeAct, true)

	for _, tc := range verifyContainedCommands {
		got := evalVerifyCommandContained(t, pe, act, root, tc.cmd, true)
		if got.Contained {
			t.Fatalf("act %q was contained", tc.cmd)
		}
		if got.Decision == DecisionDeny {
			t.Fatalf("act %q = deny (%+v), want its ordinary decision", tc.cmd, got.Reasons)
		}
	}
}

// TestAdmissionCarriesContained: the admission keeps BeginTool's own answer,
// and a proof whose evaluation differs is stale.
func TestAdmissionCarriesContained(t *testing.T) {
	root := verifyContainedWorkspace(t)
	cfg := config.Default()
	cfg.Tools.Shell.Deny.Patterns = nil
	pe := NewEngine(&cfg, nil)
	authority := &fakeAuthority{
		snap:  interaction.Snapshot{Access: interaction.State{Mode: interaction.ModeAsk, Verify: true, Revision: 1}},
		lease: &fakeLease{},
	}
	az := NewAuthorizer(pe, authority)

	input := ShellInput{
		Command:       "sed -i s/a/b/ f.go",
		WorkspaceRoot: root,
		Dir:           root,
		ScratchRoots:  []string{t.TempDir()},
		Contain:       true,
	}
	call := Call{InvocationID: "inv-contained", ToolName: "shell.run", Shell: &input}
	proof, ev, err := az.Evaluate(context.Background(), call)
	if err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if ev.Decision != DecisionAllow || !ev.Contained {
		t.Fatalf("evaluation = %s (contained=%v), want allow contained", ev.Decision, ev.Contained)
	}
	ctx := WithAuthorization(context.Background(), proof)
	admission, err := az.BeginTool(ctx, call)
	if err != nil {
		t.Fatalf("BeginTool: %v", err)
	}
	defer admission.Release()
	if !admission.Contained() {
		t.Fatal("the admission lost the contained answer")
	}

	// A live evaluation that now refuses containment must not reuse the proof.
	input.Contain = false
	changed := call
	changed.Shell = &input
	if _, err := az.BeginTool(ctx, changed); !errors.Is(err, ErrStaleAdmission) && !errors.Is(err, ErrApprovalRequired) {
		t.Fatalf("changed containment admission = %v, want a stale or unapproved refusal", err)
	}
}
