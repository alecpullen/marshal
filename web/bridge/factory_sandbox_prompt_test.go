package bridge

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestReviewerPromptNamesTheSandbox: a Marshal reviewer is told that a command
// it cannot be checked for runs contained, with no network and discarded
// changes.
func TestReviewerPromptNamesTheSandbox(t *testing.T) {
	i := factoryReviewPromptItem()
	i.Approvals[0].Config.ReviewerRouting = json.RawMessage(`{"model":"test/cheap-review"}`)
	prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	const want = "A command Marshal cannot check first runs in a throwaway sandbox: no network, and its changes are discarded, so do in one command what must happen together."
	if !strings.Contains(prompt, want) {
		t.Fatalf("reviewer prompt does not name the sandbox: %s", prompt)
	}
}

// TestExternalReviewerPromptUnchanged: an external agent runs its own commands,
// so its prompt still says nothing of the throwaway sandbox (B9).
func TestExternalReviewerPromptUnchanged(t *testing.T) {
	i := factoryReviewPromptItem()
	i.Approvals[0].Config.ReviewerRouting = json.RawMessage(`{"agent":"claude","options":{"model":"opus"}}`)
	prompt, err := BuildFactoryPrompt(i, *factoryNext(&i, "review", "reviewer", 1, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, factoryExternalReviewerChecksPrompt) {
		t.Fatalf("external reviewer prompt lost its checks text: %s", prompt)
	}
	if strings.Contains(prompt, "throwaway sandbox") {
		t.Fatalf("external reviewer prompt names the sandbox: %s", prompt)
	}
}
