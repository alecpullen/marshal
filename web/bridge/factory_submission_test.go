package bridge

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// submissionPlan is one plan of a test submission: a key, and the edges written
// against the call's other plans.
func submissionPlan(key string, needs, notAlongside []string) factorySubmissionPlan {
	return factorySubmissionPlan{
		Key:          key,
		Create:       FactoryCreate{RequestID: "req-" + key, Title: "plan " + key},
		Needs:        needs,
		NotAlongside: notAlongside,
	}
}

// submissionOf is a well-formed submission around the plans given, so a test
// varies only what it is about.
func submissionOf(plans ...factorySubmissionPlan) factorySubmission {
	return factorySubmission{
		ID:        "sub-1",
		RequestID: "req-1",
		Title:     "One feature in three plans",
		Plans:     plans,
	}
}

// TestFactorySubmissionShapeRefusesAForwardNeed proves a key need may name only
// an earlier plan: the list is the approval order, so a need that points at
// itself or forwards is an order that cannot exist.
func TestFactorySubmissionShapeRefusesAForwardNeed(t *testing.T) {
	// The well-formed case: the second plan needs the first.
	if err := factoryCheckSubmissionShape(submissionOf(
		submissionPlan("alpha", nil, nil),
		submissionPlan("beta", []string{"key:alpha"}, nil),
	)); err != nil {
		t.Fatalf("a backwards need was refused: %v", err)
	}

	for _, tc := range []struct {
		name  string
		plans []factorySubmissionPlan
		key   string
	}{
		{
			name: "a need on itself",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", []string{"key:alpha"}, nil),
			},
			key: "alpha",
		},
		{
			name: "a need on the next plan",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", []string{"key:beta"}, nil),
				submissionPlan("beta", nil, nil),
			},
			key: "alpha",
		},
		{
			name: "a need on a later plan",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", []string{"key:gamma"}, nil),
				submissionPlan("beta", nil, nil),
				submissionPlan("gamma", nil, nil),
			},
			key: "alpha",
		},
		{
			name: "a need naming no plan of the submission",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", []string{"key:nowhere"}, nil),
			},
			key: "alpha",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := factoryCheckSubmissionShape(submissionOf(tc.plans...))
			if !errors.Is(err, ErrFactoryConflict) {
				t.Fatalf("the need was accepted: %v", err)
			}
			if !strings.Contains(err.Error(), fmt.Sprintf("%q", tc.key)) {
				t.Fatalf("the refusal does not name the plan's key %q: %v", tc.key, err)
			}
		})
	}
}

// TestFactorySubmissionShapeRefusesDuplicateKeys proves a key names one plan:
// two plans under one key would make every "key:" edge into that key ambiguous.
func TestFactorySubmissionShapeRefusesDuplicateKeys(t *testing.T) {
	err := factoryCheckSubmissionShape(submissionOf(
		submissionPlan("alpha", nil, nil),
		submissionPlan("beta", nil, nil),
		submissionPlan("alpha", nil, nil),
	))
	if !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("a repeated key was accepted: %v", err)
	}
	if !strings.Contains(err.Error(), `"alpha"`) {
		t.Fatalf("the refusal does not name the repeated key: %v", err)
	}
}

// TestFactorySubmissionShapeAllowsNotAlongsideEitherWay proves a not-alongside
// key need not point backwards: sharing a lane is a fact about a pair, not
// about an order, so either end may state it — but it still must name a plan of
// the submission, and not the plan itself.
func TestFactorySubmissionShapeAllowsNotAlongsideEitherWay(t *testing.T) {
	for _, tc := range []struct {
		name  string
		plans []factorySubmissionPlan
	}{
		{
			name: "backwards",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", nil, nil),
				submissionPlan("beta", nil, []string{"key:alpha"}),
			},
		},
		{
			name: "forwards",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", nil, []string{"key:beta"}),
				submissionPlan("beta", nil, nil),
			},
		},
		{
			name: "both ways at once",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", nil, []string{"key:beta"}),
				submissionPlan("beta", nil, []string{"key:alpha"}),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := factoryCheckSubmissionShape(submissionOf(tc.plans...)); err != nil {
				t.Fatalf("a not-alongside key was refused: %v", err)
			}
		})
	}

	for _, tc := range []struct {
		name  string
		plans []factorySubmissionPlan
		key   string
	}{
		{
			name: "naming no plan of the submission",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", nil, []string{"key:nowhere"}),
			},
			key: "alpha",
		},
		{
			name: "on the plan itself",
			plans: []factorySubmissionPlan{
				submissionPlan("alpha", nil, []string{"key:alpha"}),
			},
			key: "alpha",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := factoryCheckSubmissionShape(submissionOf(tc.plans...))
			if !errors.Is(err, ErrFactoryConflict) {
				t.Fatalf("the not-alongside key was accepted: %v", err)
			}
			if !strings.Contains(err.Error(), fmt.Sprintf("%q", tc.key)) {
				t.Fatalf("the refusal does not name the plan's key %q: %v", tc.key, err)
			}
		})
	}
}

// TestFactorySubmissionShapeLimits proves the call's limits: at least one plan,
// at most factorySubmissionMaxPlans, keys within their length and characters,
// and a title.
func TestFactorySubmissionShapeLimits(t *testing.T) {
	t.Run("no plans", func(t *testing.T) {
		if err := factoryCheckSubmissionShape(submissionOf()); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("an empty submission was accepted: %v", err)
		}
	})

	t.Run("the maximum number of plans is accepted", func(t *testing.T) {
		plans := make([]factorySubmissionPlan, 0, factorySubmissionMaxPlans)
		for n := 0; n < factorySubmissionMaxPlans; n++ {
			plans = append(plans, submissionPlan(fmt.Sprintf("plan-%d", n), nil, nil))
		}
		if err := factoryCheckSubmissionShape(submissionOf(plans...)); err != nil {
			t.Fatalf("%d plans were refused: %v", len(plans), err)
		}
	})

	t.Run("one plan too many", func(t *testing.T) {
		plans := make([]factorySubmissionPlan, 0, factorySubmissionMaxPlans+1)
		for n := 0; n <= factorySubmissionMaxPlans; n++ {
			plans = append(plans, submissionPlan(fmt.Sprintf("plan-%d", n), nil, nil))
		}
		if err := factoryCheckSubmissionShape(submissionOf(plans...)); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("%d plans were accepted: %v", len(plans), err)
		}
	})

	t.Run("keys", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			key  string
		}{
			{"empty", ""},
			{"too long", strings.Repeat("a", factorySubmissionKeyLimit+1)},
			{"upper case", "Alpha"},
			{"underscore", "al_pha"},
			{"a space", "al pha"},
			{"a colon", "al:pha"},
			{"non-ASCII", "älpha"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if err := factoryCheckSubmissionShape(submissionOf(submissionPlan(tc.key, nil, nil))); !errors.Is(err, ErrFactoryConflict) {
					t.Fatalf("the key %q was accepted: %v", tc.key, err)
				}
			})
		}

		// The longest key a plan may carry, and every character one may hold.
		longest := strings.Repeat("a", factorySubmissionKeyLimit)
		if err := factoryCheckSubmissionShape(submissionOf(submissionPlan(longest, nil, nil))); err != nil {
			t.Fatalf("a %d-character key was refused: %v", len(longest), err)
		}
		if err := factoryCheckSubmissionShape(submissionOf(submissionPlan("a-z-0-9", nil, nil))); err != nil {
			t.Fatalf("a key of the allowed characters was refused: %v", err)
		}
	})

	t.Run("title", func(t *testing.T) {
		sub := submissionOf(submissionPlan("alpha", nil, nil))
		sub.Title = "   "
		if err := factoryCheckSubmissionShape(sub); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("a submission without a title was accepted: %v", err)
		}
	})
}

// TestFactorySubmissionIDIsStable proves a repeat names the same submission:
// the digest depends on the client, the project and the request, and on nothing
// else, so a client retrying one call finds the drafts the first attempt wrote.
func TestFactorySubmissionIDIsStable(t *testing.T) {
	first := factorySubmissionID("client-1", "project-1", "req-1")
	if again := factorySubmissionID("client-1", "project-1", "req-1"); again != first {
		t.Fatalf("the same call named two submissions: %q and %q", first, again)
	}
	if !strings.HasPrefix(first, "sub-") {
		t.Fatalf("the submission id %q does not carry the sub- prefix", first)
	}
	if len(first) == len("sub-") {
		t.Fatalf("the submission id %q carries no digest", first)
	}

	// Every part of the identity is in the digest: moving any one of them names
	// a different submission.
	for _, tc := range []struct {
		name                           string
		clientID, projectID, requestID string
	}{
		{"another client", "client-2", "project-1", "req-1"},
		{"another project", "client-1", "project-2", "req-1"},
		{"another request", "client-1", "project-1", "req-2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if other := factorySubmissionID(tc.clientID, tc.projectID, tc.requestID); other == first {
				t.Fatalf("%s named the same submission %q", tc.name, first)
			}
		})
	}

	// NUL separation keeps a part from sliding into its neighbour: these two
	// calls name different submissions even though their parts concatenate to
	// the same bytes.
	a := factorySubmissionID("client", "project", "req")
	b := factorySubmissionID("clientproject", "", "req")
	if a == b {
		t.Fatalf("two different calls named one submission %q", a)
	}
}
