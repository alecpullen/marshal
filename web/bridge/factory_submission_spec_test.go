package bridge

import (
	"os/exec"
	"strings"
	"testing"
)

// submissionSpecPlan is one plan of a submission that states no spec of its
// own, so the call's own spec is the one it inherits.
func submissionSpecPlan(f *mcpFactoryToolFixture, key string, extra map[string]any) map[string]any {
	plan := f.submittedPlan(key, extra)
	delete(plan, "spec")
	return plan
}

// submissionItem reads back one plan of a submission's answer.
func submissionItem(t *testing.T, api FactoryAPI, plan map[string]any) FactoryItem {
	t.Helper()
	id, _ := plan["itemId"].(string)
	if id == "" {
		t.Fatalf("the plan answered no item: %v", plan)
	}
	item, err := api.Get(id)
	if err != nil {
		t.Fatalf("read item %s: %v", id, err)
	}
	return item
}

// TestSubmissionSpecIsInherited proves a submission's own spec reaches every
// plan that states none: the text is sent once, and each draft is written with
// it, so the payload that carried five copies of one design document carries
// one (spec 4 D4).
func TestSubmissionSpecIsInherited(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	config := f.submitConfig()

	args := f.submitArgs("inherited-spec",
		submissionSpecPlan(f, "api", map[string]any{"config": config}),
		submissionSpecPlan(f, "ui", map[string]any{"config": config, "needs": []string{"key:api"}}),
	)
	args["spec"] = "the feature's design document"
	result := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args)

	plans := submittedPlans(t, result)
	if len(plans) != 2 {
		t.Fatalf("the call answered %d plans, want 2", len(plans))
	}
	for at, plan := range plans {
		item := submissionItem(t, f.api, plan)
		if item.Draft.Spec != "the feature's design document" {
			t.Fatalf("plan %d stored spec %q, want the submission's", at, item.Draft.Spec)
		}
		if item.Draft.SpecFrom != nil {
			t.Fatalf("plan %d recorded a source for a spec given as text: %+v", at, *item.Draft.SpecFrom)
		}
	}
}

// TestPlanSpecOverridesTheSubmissions proves the inheritance is a default and
// not a rule: a plan that states its own spec keeps it, and only the plans that
// state none take the submission's.
func TestPlanSpecOverridesTheSubmissions(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	config := f.submitConfig()

	own := f.submittedPlan("api", map[string]any{"config": config})
	own["spec"] = "this plan's own note"
	args := f.submitArgs("own-spec",
		own,
		submissionSpecPlan(f, "ui", map[string]any{"config": config}),
	)
	args["spec"] = "the feature's design document"
	result := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, args)

	plans := submittedPlans(t, result)
	if len(plans) != 2 {
		t.Fatalf("the call answered %d plans, want 2", len(plans))
	}
	if got := submissionItem(t, f.api, plans[0]).Draft.Spec; got != "this plan's own note" {
		t.Fatalf("the plan with its own spec stored %q, want its own", got)
	}
	if got := submissionItem(t, f.api, plans[1]).Draft.Spec; got != "the feature's design document" {
		t.Fatalf("the plan with no spec stored %q, want the submission's", got)
	}
}

// TestSubmissionSpecSourceIsReadOncePerPlan proves a submission's spec may be a
// file, read through the same reader a plan's own source uses: each plan that
// inherits reads it once — the mirror holds the commit after the first — and
// every draft is stored with the file's text and the record of where it came
// from (spec 4 D1, D4).
func TestSubmissionSpecSourceIsReadOncePerPlan(t *testing.T) {
	fx := newSourceSubmitFixture(t)
	commit := fx.remote.commit(t, "docs/x", map[string]string{
		"docs/spec.md": "the feature's design document\n",
	})

	// The reader is one git invocation per read: counting the "show" that reads
	// the file counts the reads, whatever else the mirror does around it.
	reads := 0
	orig := fx.fleet.git.exec
	fx.fleet.git.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		if n := len(args); n >= 2 && args[n-2] == "show" && strings.HasSuffix(args[n-1], ":docs/spec.md") {
			reads++
		}
		if orig != nil {
			return orig(dir, env, args...)
		}
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = env
		return cmd.CombinedOutput()
	}

	config := fx.submitConfig()
	args := fx.submitArgs("sourced-spec",
		submissionSpecPlan(fx.mcpFactoryToolFixture, "api", map[string]any{"config": config}),
		submissionSpecPlan(fx.mcpFactoryToolFixture, "ui", map[string]any{"config": config}),
	)
	args["specSource"] = map[string]any{"ref": "docs/x", "path": "docs/spec.md"}
	result := factoryToolOK(t, fx.srv, fx.token, factoryToolSubmitPlans, args)

	plans := submittedPlans(t, result)
	if len(plans) != 2 {
		t.Fatalf("the call answered %d plans, want 2", len(plans))
	}
	for at, plan := range plans {
		item := submissionItem(t, fx.api, plan)
		if item.Draft.Spec != "the feature's design document\n" {
			t.Fatalf("plan %d stored spec %q, want the file's text", at, item.Draft.Spec)
		}
		from := item.Draft.SpecFrom
		if from == nil {
			t.Fatalf("plan %d recorded no source for its spec", at)
		}
		if from.Ref != "docs/x" || from.Path != "docs/spec.md" || from.Commit != commit {
			t.Fatalf("plan %d recorded %+v, want the ref, path and commit that were read", at, *from)
		}
	}
	if reads != len(plans) {
		t.Fatalf("the submission's spec was read %d times for %d plans, want once per plan", reads, len(plans))
	}
}

// TestEveryStoredDraftIsCompleteAlone proves a draft read without the call that
// made it is whole: the text each draft ends up with is stored on the draft
// itself, so nothing has to be re-read from the submission to know what a
// worker would be given.
func TestEveryStoredDraftIsCompleteAlone(t *testing.T) {
	fx := newSourceSubmitFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/spec.md": "the feature's design document\n"})

	config := fx.submitConfig()
	own := fx.submittedPlan("docs", map[string]any{"config": config})
	own["spec"] = "the docs plan's own note"
	args := fx.submitArgs("complete-alone",
		submissionSpecPlan(fx.mcpFactoryToolFixture, "api", map[string]any{"config": config}),
		submissionSpecPlan(fx.mcpFactoryToolFixture, "ui", map[string]any{"config": config}),
		own,
	)
	args["specSource"] = map[string]any{"ref": "docs/x", "path": "docs/spec.md"}
	result := factoryToolOK(t, fx.srv, fx.token, factoryToolSubmitPlans, args)

	plans := submittedPlans(t, result)
	if len(plans) != 3 {
		t.Fatalf("the call answered %d plans, want 3", len(plans))
	}
	// Each draft is read on its own, with no reference to the call's answer but
	// its id: the draft is the whole record of what its worker would receive.
	for at, plan := range plans[:2] {
		item := submissionItem(t, fx.api, plan)
		if item.Draft.Spec != "the feature's design document\n" {
			t.Fatalf("plan %d stored spec %q, want the inherited text", at, item.Draft.Spec)
		}
		if item.Draft.SpecFrom == nil || item.Draft.SpecFrom.Path != "docs/spec.md" {
			t.Fatalf("plan %d lost the record of where its spec came from: %+v", at, item.Draft.SpecFrom)
		}
	}
	// The plan that stated its own spec keeps it, and records no source for it:
	// a stale record beside text it does not describe is exactly what a draft
	// read alone must never show.
	ownItem := submissionItem(t, fx.api, plans[2])
	if ownItem.Draft.Spec != "the docs plan's own note" {
		t.Fatalf("the plan with its own spec stored %q", ownItem.Draft.Spec)
	}
	if ownItem.Draft.SpecFrom != nil {
		t.Fatalf("the plan with its own spec recorded a source: %+v", *ownItem.Draft.SpecFrom)
	}
}

// TestSubmissionRepeatWithInheritedSpecReplays proves a repeated submission is
// answered by the call as sent, inheritance and all: the same call twice names
// the same drafts and writes nothing a second time (spec 4 D3).
func TestSubmissionRepeatWithInheritedSpecReplays(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	config := f.submitConfig()

	call := func() map[string]any {
		args := f.submitArgs("replayed-spec",
			submissionSpecPlan(f, "api", map[string]any{"config": config}),
			submissionSpecPlan(f, "ui", map[string]any{"config": config, "needs": []string{"key:api"}}),
		)
		args["spec"] = "the feature's design document"
		return args
	}
	first := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, call())
	before := len(f.store.List())

	again := factoryToolOK(t, f.srv, f.token, factoryToolSubmitPlans, call())
	if after := len(f.store.List()); after != before {
		t.Fatalf("the repeat wrote %d items, want the %d the first call made", after-before, 0)
	}
	if again["submissionId"] != first["submissionId"] {
		t.Fatalf("the repeat answered submission %v, want %v", again["submissionId"], first["submissionId"])
	}
	firstPlans, againPlans := submittedPlans(t, first), submittedPlans(t, again)
	if len(againPlans) != len(firstPlans) {
		t.Fatalf("the repeat answered %d plans, want %d", len(againPlans), len(firstPlans))
	}
	for at := range firstPlans {
		if againPlans[at]["itemId"] != firstPlans[at]["itemId"] {
			t.Fatalf("plan %d replayed as %v, want %v", at, againPlans[at]["itemId"], firstPlans[at]["itemId"])
		}
	}
}
