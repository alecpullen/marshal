package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestFactoryGitHubEvidence(t *testing.T) {
	for _, conclusion := range []string{"success", "failure", "skipped", "neutral", "cancelled", "timed_out", "action_required", ""} {
		t.Run(conclusion, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "check-runs") {
					if r.URL.Query().Get("page") == "2" {
						fmt.Fprintf(w, `{"total_count":3,"check_runs":[{"id":3,"name":"build","head_sha":"sha","status":"completed","conclusion":%q,"app":{"id":1}}]}`, conclusion)
						return
					}
					w.Header().Set("Link", "<http://"+r.Host+r.URL.Path+"?page=2>; rel=\"next\"")
					fmt.Fprint(w, `{"total_count":3,"check_runs":[{"id":1,"name":"build","head_sha":"sha","status":"completed","conclusion":"success","app":{"id":1}},{"id":2,"name":"build","head_sha":"sha","status":"completed","conclusion":"success","app":{"id":2}}]}`)
					return
				}
				if strings.Contains(r.URL.Path, "/check-runs/") {
					fmt.Fprint(w, `{"output":{"text":"failed log"}}`)
					return
				}
				if r.URL.Query().Get("page") == "2" {
					fmt.Fprint(w, `[{"id":1,"context":"legacy","state":"failure"}]`)
					return
				}
				w.Header().Set("Link", "<http://"+r.Host+r.URL.Path+"?page=2>; rel=\"next\"")
				fmt.Fprint(w, `[{"id":2,"context":"legacy","state":"success"}]`)
			}))
			defer srv.Close()
			g := &githubForge{client: srv.Client()}
			ci, err := g.ObserveFactoryCI(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, "sha", Credential{})
			if err != nil || !ci.Complete || len(ci.Checks) != 3 {
				t.Fatalf("ci=%+v err=%v", ci, err)
			}
			state, _ := EvaluateFactoryCI(ci, []FactoryCheckKey{{Kind: "check_run", Name: "build", AppID: 1}}, false)
			if (state == "passed") != (conclusion == "success") {
				t.Fatalf("%s: %s", conclusion, state)
			}
		})
	}
	for _, code := range []int{403, 429, 500} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
			defer srv.Close()
			ci, err := (&githubForge{srv.Client()}).ObserveFactoryCI(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, "sha", Credential{})
			state, _ := EvaluateFactoryCI(ci, nil, true)
			if err == nil || state == "passed" {
				t.Fatal(ci, err, state)
			}
		})
	}
	ci := FactoryCI{HeadSHA: "sha", Complete: true}
	if s, _ := EvaluateFactoryCI(ci, nil, false); s != "blocked" {
		t.Fatal(s)
	}
	if s, _ := EvaluateFactoryCI(ci, []FactoryCheckKey{{Kind: "check_run", Name: "missing"}}, false); s != "waiting" {
		t.Fatal(s)
	}
}

func TestFactoryGitHubQueuedAttemptOutranksSuccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "check-runs") {
			fmt.Fprint(w, `{"total_count":2,"check_runs":[{"id":10,"name":"build","head_sha":"sha","status":"completed","conclusion":"success","started_at":"2026-01-01T00:00:00Z","app":{"id":1}},{"id":11,"name":"build","head_sha":"sha","status":"queued","conclusion":null,"started_at":null,"app":{"id":1}}]}`)
			return
		}
		fmt.Fprint(w, `[]`)
	}))
	defer srv.Close()
	ci, err := (&githubForge{srv.Client()}).ObserveFactoryCI(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, "sha", Credential{})
	if err != nil || !ci.Complete || len(ci.Checks) != 1 || ci.Checks[0].ID != "11" {
		t.Fatalf("ci=%+v err=%v", ci, err)
	}
	if state, _ := EvaluateFactoryCI(ci, []FactoryCheckKey{{Kind: "check_run", Name: "build", AppID: 1}}, false); state != "waiting" {
		t.Fatalf("newest queued attempt gave state %q", state)
	}
}

func TestFactoryGitHubDraftMutationRejectsMismatchedConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		draft          bool
	}{
		{"wrong_node", `{"data":{"mutation":{"pullRequest":{"id":"other","isDraft":true}}}}`, true},
		{"wrong_draft_state", `{"data":{"mutation":{"pullRequest":{"id":"node","isDraft":false}}}}`, true},
		{"wrong_ready_state", `{"data":{"mutation":{"pullRequest":{"id":"node","isDraft":true}}}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, tc.response) }))
			defer srv.Close()
			err := (&githubForge{srv.Client()}).SetFactoryDraft(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, FactoryPR{NodeID: "node"}, tc.draft, Credential{})
			if err == nil {
				t.Fatal("accepted mismatched mutation confirmation")
			}
		})
	}
}

func TestFactoryGitHubPRLifecycle(t *testing.T) {
	creates := 0
	mutations := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" && r.URL.Path == "/graphql" {
			var p map[string]any
			json.NewDecoder(r.Body).Decode(&p)
			if !strings.Contains(p["query"].(string), "PullRequest") {
				t.Error(p)
			}
			mutations++
			draft := strings.Contains(p["query"].(string), "convertPullRequestToDraft")
			fmt.Fprintf(w, `{"data":{"mutation":{"pullRequest":{"id":"node","isDraft":%t}}}}`, draft)
			return
		}
		if r.Method == "POST" {
			creates++
			var p PRRequest
			var raw map[string]any
			json.NewDecoder(r.Body).Decode(&raw)
			_ = p
			if raw["draft"] != true {
				t.Error(raw)
			}
			fmt.Fprint(w, `{"number":7,"html_url":"pr"}`)
			return
		}
		pr := `{"number":7,"node_id":"node","state":"open","draft":true,"head":{"ref":"branch","sha":"h"},"base":{"ref":"main","sha":"b"}}`
		if strings.HasSuffix(r.URL.Path, "/7") {
			fmt.Fprint(w, pr)
			return
		}
		if r.URL.Query().Get("page") == "2" {
			fmt.Fprint(w, "["+pr+"]")
			return
		}
		w.Header().Set("Link", "<http://"+r.Host+r.URL.Path+"?page=2>; rel=\"next\"")
		fmt.Fprint(w, `[]`)
	}))
	defer srv.Close()
	g := &githubForge{srv.Client()}
	repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
	ctx := context.Background()
	if _, err := g.CreatePR(ctx, repo, PRRequest{Draft: true}, Credential{}); err != nil {
		t.Fatal(err)
	}
	pr, err := g.FindFactoryPR(ctx, repo, "branch", "main", Credential{})
	if err != nil || pr == nil || pr.Number != 7 {
		t.Fatal(pr, err)
	}
	full, err := g.GetFactoryPR(ctx, repo, 7, Credential{})
	if err != nil || full.NodeID != "node" || full.BaseSHA != "b" {
		t.Fatal(full, err)
	}
	for _, draft := range []bool{false, true} {
		if err := g.SetFactoryDraft(ctx, repo, full, draft, Credential{}); err != nil {
			t.Fatal(err)
		}
	}
	if creates != 1 || mutations != 2 {
		t.Fatal(creates, mutations)
	}
}

func TestFactoryGitHubIncompleteAndAmbiguous(t *testing.T) {
	for _, mode := range []string{"truncated", "bad_second_page", "ambiguous", "closed", "merged", "graphql_error"} {
		t.Run(mode, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/graphql" {
					fmt.Fprint(w, `{"errors":[{"message":"denied"}]}`)
					return
				}
				if strings.Contains(r.URL.Path, "check-runs") {
					if r.URL.Query().Get("page") == "2" {
						fmt.Fprint(w, `{`)
						return
					}
					if mode == "bad_second_page" {
						w.Header().Set("Link", "<http://"+r.Host+r.URL.Path+"?page=2>; rel=\"next\"")
					}
					fmt.Fprint(w, `{"total_count":2,"check_runs":[{"id":1,"name":"build","head_sha":"sha","status":"completed","conclusion":"success","app":{"id":1}}]}`)
					return
				}
				merged := "null"
				if mode == "merged" {
					merged = `"2026-01-01T00:00:00Z"`
				}
				pr := fmt.Sprintf(`{"number":1,"node_id":"node","state":"closed","merged_at":%s,"head":{"ref":"branch","sha":"sha"},"base":{"ref":"main","sha":"base"}}`, merged)
				if mode == "ambiguous" {
					fmt.Fprint(w, "["+pr+","+pr+"]")
				} else {
					fmt.Fprint(w, "["+pr+"]")
				}
			}))
			defer srv.Close()
			g := &githubForge{srv.Client()}
			repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
			ctx := context.Background()
			switch mode {
			case "truncated", "bad_second_page":
				ci, err := g.ObserveFactoryCI(ctx, repo, "sha", Credential{})
				if err == nil || ci.Complete {
					t.Fatal(ci, err)
				}
			case "graphql_error":
				if g.SetFactoryDraft(ctx, repo, FactoryPR{NodeID: "node"}, false, Credential{}) == nil {
					t.Fatal("accepted GraphQL errors")
				}
			default:
				pr, err := g.FindFactoryPR(ctx, repo, "branch", "main", Credential{})
				if mode == "ambiguous" {
					if err == nil {
						t.Fatal("accepted ambiguous PR")
					}
				} else if err != nil || pr == nil || pr.State != mode {
					t.Fatal(pr, err)
				}
			}
		})
	}
}

func TestFactoryGitHubLostCreateResponse(t *testing.T) {
	creates := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			creates++
			fmt.Fprint(w, `{`)
			return
		}
		fmt.Fprint(w, `[{"number":1,"head":{"ref":"branch"},"base":{"ref":"main"}}]`)
	}))
	defer srv.Close()
	g := &githubForge{srv.Client()}
	repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
	ctx := context.Background()
	// A controller reconciles uncertain creation by lookup, never blindly repeating creation.
	if _, err := g.CreatePR(ctx, repo, PRRequest{Draft: true}, Credential{}); err == nil {
		t.Fatal("expected lost response")
	}
	pr, err := g.FindFactoryPR(ctx, repo, "branch", "main", Credential{})
	if err != nil || pr == nil || creates != 1 {
		t.Fatal(pr, err, creates)
	}
}

func TestFactoryGitHubRejectsMissingEvidence(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "check-runs") {
			fmt.Fprint(w, `{}`)
		} else {
			fmt.Fprint(w, `[]`)
		}
	}))
	defer srv.Close()
	ci, err := (&githubForge{srv.Client()}).ObserveFactoryCI(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, "sha", Credential{})
	if err == nil || ci.Complete {
		t.Fatal(ci, err)
	}
}

func TestFactoryGitHubEvaluation(t *testing.T) {
	key := FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}
	for _, tc := range []struct {
		name, status, conclusion, want string
		required                       bool
	}{
		{"pending", "queued", "", "waiting", true},
		{"optional_skipped", "completed", "skipped", "passed", false},
		{"optional_neutral", "completed", "neutral", "passed", false},
		{"optional_failure", "completed", "failure", "failed", false},
		{"optional_timeout", "completed", "timed_out", "blocked", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var expected []FactoryCheckKey
			if tc.required {
				expected = []FactoryCheckKey{key}
			}
			ci := FactoryCI{HeadSHA: "sha", Complete: true, Checks: []FactoryCheck{{Key: key, SHA: "sha", Status: tc.status, Conclusion: tc.conclusion}}}
			if s, _ := EvaluateFactoryCI(ci, expected, true); s != tc.want {
				t.Fatal(s, tc.want)
			}
		})
	}
	ci := FactoryCI{HeadSHA: "sha", Complete: true, Checks: []FactoryCheck{{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 2}, SHA: "sha", Status: "completed", Conclusion: "success"}}}
	if s, _ := EvaluateFactoryCI(ci, []FactoryCheckKey{key}, false); s != "waiting" {
		t.Fatal(s)
	}
	ci.Checks[0].SHA = "old"
	if s, _ := EvaluateFactoryCI(ci, nil, true); s != "unavailable" {
		t.Fatal(s)
	}
	f, _ := ForgeFor(Repo{Forge: "gitea"}, http.DefaultClient)
	// A forge with no factory lifecycle is refused rather than simulated.
	var plain Forge = struct{ Forge }{f}
	if _, err := FactoryForgeFor(plain); err != ErrFactoryForgeUnsupported {
		t.Fatal(err)
	}
	// Gitea carries the whole lifecycle (plan 2), so it is a factory forge now.
	if _, err := FactoryForgeFor(f); err != nil {
		t.Fatalf("gitea is a factory forge: %v", err)
	}
}

func TestFactoryGitHubUpdatesPRDescription(t *testing.T) {
	var method, path string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&body)
		fmt.Fprint(w, `{"number":7,"node_id":"node","state":"open","draft":true,"head":{"ref":"branch","sha":"h"},"base":{"ref":"main","sha":"b"}}`)
	}))
	defer srv.Close()
	g := &githubForge{srv.Client()}
	err := g.UpdateFactoryPRDescription(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, 7, "## CI\n\nbody", Credential{})
	if err != nil {
		t.Fatal(err)
	}
	if method != "PATCH" || path != "/repos/o/r/pulls/7" || body["body"] != "## CI\n\nbody" {
		t.Fatalf("method=%s path=%s body=%v", method, path, body)
	}
}

func TestFactoryGitHubDescriptionUpdateRejectsFailure(t *testing.T) {
	repo := Repo{URL: "https://github.com/o/r"}
	for _, code := range []int{403, 422, 500} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(code)
				fmt.Fprint(w, `{"message":"denied"}`)
			}))
			defer srv.Close()
			repo.APIBase = srv.URL
			if err := (&githubForge{srv.Client()}).UpdateFactoryPRDescription(context.Background(), repo, 7, "body", Credential{}); err == nil {
				t.Fatalf("accepted %d", code)
			}
		})
	}
	t.Run("mismatched pull request", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"number":8,"node_id":"node"}`)
		}))
		defer srv.Close()
		repo.APIBase = srv.URL
		if err := (&githubForge{srv.Client()}).UpdateFactoryPRDescription(context.Background(), repo, 7, "body", Credential{}); err == nil {
			t.Fatal("accepted a mismatched pull request number")
		}
	})
}

func TestFactoryPRDescriptionCapability(t *testing.T) {
	d, err := FactoryPRDescriptionFor(&githubForge{http.DefaultClient})
	if err != nil || d == nil {
		t.Fatalf("GitHub forge lost the description capability: %v", err)
	}
	f, _ := ForgeFor(Repo{Forge: "gitea"}, http.DefaultClient)
	// A forge with no description capability is refused rather than simulated.
	var plain Forge = struct{ Forge }{f}
	if _, err := FactoryPRDescriptionFor(plain); !errors.Is(err, ErrFactoryPRDescriptionUnsupported) {
		t.Fatalf("forge without the capability reported %v", err)
	}
	// Gitea writes descriptions now (plan 2).
	if d, err := FactoryPRDescriptionFor(f); err != nil || d == nil {
		t.Fatalf("gitea lost the description capability: %v", err)
	}
}

// TestFactoryGitHubPRMergeability maps what GitHub's REST pull request says
// about merging into FactoryPR.Mergeable. GitHub computes mergeability lazily:
// the field is null until it has, and a null is "unknown", never "conflicting".
func TestFactoryGitHubPRMergeability(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields string
		want   string
	}{
		{"conflicts", `"mergeable":false,"mergeable_state":"dirty"`, "conflicting"},
		{"conflicts without a state", `"mergeable":false`, "conflicting"},
		{"dirty state alone", `"mergeable":null,"mergeable_state":"dirty"`, "conflicting"},
		{"clean", `"mergeable":true,"mergeable_state":"clean"`, "clean"},
		{"mergeable but blocked by checks", `"mergeable":true,"mergeable_state":"blocked"`, "clean"},
		{"mergeable but behind", `"mergeable":true,"mergeable_state":"behind"`, "clean"},
		{"not yet computed", `"mergeable":null,"mergeable_state":"unknown"`, "unknown"},
		{"field absent", `"x":1`, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"number":7,"node_id":"node","state":"open","draft":true,%s,"head":{"ref":"branch","sha":"h"},"base":{"ref":"main","sha":"b"}}`, tc.fields)
			}))
			defer srv.Close()
			g := &githubForge{srv.Client()}
			repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
			got, err := g.GetFactoryPR(context.Background(), repo, 7, Credential{})
			if err != nil {
				t.Fatal(err)
			}
			if got.Mergeable != tc.want {
				t.Fatalf("Mergeable = %q, want %q", got.Mergeable, tc.want)
			}
		})
	}
}

// TestFactoryGitHubPRListLeavesMergeabilityUnsaid proves a pull request found by
// listing, which GitHub answers without a mergeability, records none: only a
// direct read says anything about it.
func TestFactoryGitHubPRListLeavesMergeabilityUnsaid(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"number":7,"node_id":"node","state":"open","draft":true,"head":{"ref":"branch","sha":"h"},"base":{"ref":"main","sha":"b"}}]`)
	}))
	defer srv.Close()
	g := &githubForge{srv.Client()}
	repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
	pr, err := g.FindFactoryPR(context.Background(), repo, "branch", "main", Credential{})
	if err != nil || pr == nil {
		t.Fatal(pr, err)
	}
	if pr.Mergeable != "" {
		t.Fatalf("a listed pull request carries Mergeable %q", pr.Mergeable)
	}
}

// A required job that needs a failed job is skipped by the forge. On December
// 14 the factory read that skip as a block and stopped four items as "CI
// evidence unavailable or blocked" instead of giving them a repair round for
// the failure. The failure decides; a skip with nothing failed still blocks.
func TestFactoryCIRequiredSkipAfterAFailureIsTheFailure(t *testing.T) {
	goKey := FactoryCheckKey{Kind: "check_run", Name: "Go tests and vet", AppID: 1}
	planKey := FactoryCheckKey{Kind: "check_run", Name: "Remote operator acceptance (plan 7)", AppID: 1}
	check := func(k FactoryCheckKey, conclusion string) FactoryCheck {
		return FactoryCheck{Key: k, SHA: "sha", Status: "completed", Conclusion: conclusion}
	}
	expected := []FactoryCheckKey{goKey, planKey}

	ci := FactoryCI{HeadSHA: "sha", Complete: true, Checks: []FactoryCheck{check(planKey, "skipped"), check(goKey, "failure")}}
	state, actionable := EvaluateFactoryCI(ci, expected, false)
	if state != "failed" {
		t.Fatalf("a skip caused by a failure gave %q, want failed", state)
	}
	if len(actionable) != 1 || actionable[0].Key != goKey {
		t.Fatalf("actionable = %+v, want only the failed check", actionable)
	}

	ci.Checks = []FactoryCheck{check(goKey, "success"), check(planKey, "skipped")}
	if state, _ := EvaluateFactoryCI(ci, expected, false); state != "blocked" {
		t.Fatalf("a required skip with nothing failed gave %q, want blocked", state)
	}

	ci.Checks = []FactoryCheck{check(goKey, "failure"), check(planKey, "cancelled")}
	if state, _ := EvaluateFactoryCI(ci, expected, false); state != "blocked" {
		t.Fatalf("a cancelled required check gave %q, want blocked", state)
	}
}

// TestFactoryGitHubReRunsFailedCheck holds the GitHub adapter's re-run to the
// two ways GitHub re-runs: the Actions rerun-failed-jobs endpoint when the
// check's link names a workflow run, and the check-run re-request endpoint when
// all the check carries is its own id. A check with neither is refused rather
// than silently treated as re-run (design D6).
func TestFactoryGitHubReRunsFailedCheck(t *testing.T) {
	for _, tc := range []struct {
		name     string
		check    CheckInfo
		wantPath string
	}{
		{"actions run", CheckInfo{Name: "build", URL: "https://github.com/o/r/actions/runs/77/job/42"}, "/repos/o/r/actions/runs/77/rerun-failed-jobs"},
		{"check run", CheckInfo{ID: 9, Name: "lint", URL: "https://ci.example/checks/9"}, "/repos/o/r/check-runs/9/rerequest"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotMethod, gotPath string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod, gotPath = r.Method, r.URL.Path
				fmt.Fprint(w, `{}`)
			}))
			defer srv.Close()
			g := &githubForge{srv.Client()}
			repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
			if err := g.ReRunFactoryCheck(context.Background(), repo, tc.check, Credential{Kind: "pat"}); err != nil {
				t.Fatalf("re-run the failed check: %v", err)
			}
			if gotMethod != http.MethodPost || gotPath != tc.wantPath {
				t.Fatalf("re-run sent %s %s, want POST %s", gotMethod, gotPath, tc.wantPath)
			}
		})
	}
	err := (&githubForge{http.DefaultClient}).ReRunFactoryCheck(context.Background(), Repo{URL: "https://github.com/o/r"}, CheckInfo{Name: "build"}, Credential{Kind: "pat"})
	if !errors.Is(err, ErrFactoryCheckReRunUnsupported) {
		t.Fatalf("a check with no run to re-run answered %v, want %v", err, ErrFactoryCheckReRunUnsupported)
	}
}

// TestFactoryGitHubReadsCheckCompletionTime proves the GitHub adapter carries a
// completed check's completed_at, which tells a re-run that completed in place
// (same check id) apart from the report it replaced (design D6).
func TestFactoryGitHubReadsCheckCompletionTime(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "check-runs") {
			fmt.Fprint(w, `{"total_count":1,"check_runs":[{"id":7,"name":"build","head_sha":"sha","status":"completed","conclusion":"failure","completed_at":"2026-12-16T09:00:00Z","app":{"id":1}}]}`)
			return
		}
		if strings.Contains(r.URL.Path, "/check-runs/") {
			fmt.Fprint(w, `{"output":{"text":"failed log"}}`)
			return
		}
		fmt.Fprint(w, `[]`)
	}))
	defer srv.Close()
	ci, err := (&githubForge{client: srv.Client()}).ObserveFactoryCI(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, "sha", Credential{})
	if err != nil || len(ci.Checks) != 1 || ci.Checks[0].CompletedAt == nil {
		t.Fatalf("ci=%+v err=%v, want the check's completed_at", ci, err)
	}
	if want := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC); !ci.Checks[0].CompletedAt.Equal(want) {
		t.Fatalf("completedAt = %v, want %v", *ci.Checks[0].CompletedAt, want)
	}
}

// TestFactoryGitHubReadsCheckOnAnotherCommit proves the GitHub adapter reads a
// check's conclusion on a commit that is not the item's head, taking the newest
// report for the check, and reports a check with no report there as absent
// (design D6).
func TestFactoryGitHubReadsCheckOnAnotherCommit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/check-runs"):
			fmt.Fprint(w, `{"total_count":3,"check_runs":[
				{"id":1,"name":"build","head_sha":"target","status":"completed","conclusion":"success","app":{"id":7}},
				{"id":3,"name":"build","head_sha":"target","status":"completed","conclusion":"failure","app":{"id":7}},
				{"id":2,"name":"lint","head_sha":"target","status":"completed","conclusion":"failure","app":{"id":7}}]}`)
		case strings.HasSuffix(r.URL.Path, "/statuses"):
			fmt.Fprint(w, `[{"id":1,"context":"ci/build","state":"success","created_at":"2026-01-01T00:00:00Z"},{"id":2,"context":"ci/build","state":"failure","created_at":"2026-01-01T00:01:00Z"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	g := &githubForge{srv.Client()}
	repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
	ctx := context.Background()

	conclusion, found, err := g.ReadFactoryCheck(ctx, repo, "target", FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 7}, Credential{Kind: "pat"})
	if err != nil || !found || conclusion != "failure" {
		t.Fatalf("check run on target = %q found=%v err=%v, want the newest report's failure", conclusion, found, err)
	}
	if _, found, err := g.ReadFactoryCheck(ctx, repo, "target", FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 8}, Credential{Kind: "pat"}); err != nil || found {
		t.Fatalf("another app's check read as found=%v err=%v, want absent", found, err)
	}
	conclusion, found, err = g.ReadFactoryCheck(ctx, repo, "target", FactoryCheckKey{Kind: "commit_status", Name: "ci/build"}, Credential{Kind: "pat"})
	if err != nil || !found || conclusion != "failure" {
		t.Fatalf("commit status on target = %q found=%v err=%v, want failure", conclusion, found, err)
	}
	if _, found, err := g.ReadFactoryCheck(ctx, repo, "target", FactoryCheckKey{Kind: "check_run", Name: "never", AppID: 7}, Credential{Kind: "pat"}); err != nil || found {
		t.Fatalf("an absent check read as found=%v err=%v, want absent", found, err)
	}
}

// TestObserveFactoryCIStableOrder proves the GitHub adapter returns the same
// checks in the same order on every read: it collects them in Go maps, and a
// map's order is randomized, so a list appended in map order would rewrite an
// unchanged item on every pass (design D1).
func TestObserveFactoryCIStableOrder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "check-runs") {
			fmt.Fprint(w, `{"total_count":3,"check_runs":[
				{"id":1,"name":"test","head_sha":"sha","status":"completed","conclusion":"success","app":{"id":2}},
				{"id":2,"name":"lint","head_sha":"sha","status":"completed","conclusion":"success","app":{"id":1}},
				{"id":3,"name":"build","head_sha":"sha","status":"completed","conclusion":"success","app":{"id":1}}]}`)
			return
		}
		fmt.Fprint(w, `[{"id":1,"context":"zeta","state":"success"},{"id":2,"context":"alpha","state":"success"}]`)
	}))
	defer srv.Close()
	g := &githubForge{srv.Client()}
	repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
	want := []FactoryCheckKey{
		{Kind: "check_run", Name: "build", AppID: 1},
		{Kind: "check_run", Name: "lint", AppID: 1},
		{Kind: "check_run", Name: "test", AppID: 2},
		{Kind: "commit_status", Name: "alpha"},
		{Kind: "commit_status", Name: "zeta"},
	}
	for n := 0; n < 20; n++ {
		ci, err := g.ObserveFactoryCI(context.Background(), repo, "sha", Credential{})
		if err != nil || !ci.Complete || len(ci.Checks) != len(want) {
			t.Fatalf("read %d: ci=%+v err=%v", n, ci, err)
		}
		var got []FactoryCheckKey
		for _, c := range ci.Checks {
			got = append(got, c.Key)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("read %d gave %v, want the fixed order %v", n, got, want)
		}
	}
}

// TestGitHubStatusWaitingForAPersonIsPending: a failed commit status whose words
// say a person has to decide is read as pending with its words and its time by
// both the observation and the single-check read.
func TestGitHubStatusWaitingForAPersonIsPending(t *testing.T) {
	const words = "328 added — waiting for your decision"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "check-runs") {
			fmt.Fprint(w, `{"total_count":0,"check_runs":[]}`)
			return
		}
		fmt.Fprintf(w, `[{"id":7,"context":"argos","state":"failure","description":%q,"target_url":"https://argos.example.com/a/7","created_at":"2026-12-12T09:00:00Z"}]`, words)
	}))
	defer srv.Close()
	g := &githubForge{client: srv.Client()}
	repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}

	ci, err := g.ObserveFactoryCI(context.Background(), repo, "sha", Credential{})
	if err != nil || !ci.Complete || len(ci.Checks) != 1 {
		t.Fatalf("ci=%+v err=%v", ci, err)
	}
	c := ci.Checks[0]
	if c.Status != "pending" || c.Conclusion != "" || c.Awaits != words {
		t.Fatalf("status=%q conclusion=%q awaits=%q, want pending with no conclusion and the words", c.Status, c.Conclusion, c.Awaits)
	}
	if c.StartedAt == nil || c.StartedAt.IsZero() {
		t.Fatalf("startedAt=%v, want the status's creation time", c.StartedAt)
	}
	if c.URL != "https://argos.example.com/a/7" {
		t.Fatalf("url=%q", c.URL)
	}

	got, found, err := g.ReadFactoryCheck(context.Background(), repo, "target", FactoryCheckKey{Kind: "commit_status", Name: "argos"}, Credential{})
	if err != nil || !found || got != "" {
		t.Fatalf("waiting status on target = %q found=%v err=%v, want empty conclusion and found", got, found, err)
	}
}

// factoryActionsCIServer serves one commit's checks and, on refusal, the
// Actions jobs GitHub makes for them.
func factoryActionsCIServer(t *testing.T, refused bool, conclusion string, actionsRuns *atomic.Int64) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/actions/runs") && actionsRuns != nil {
			actionsRuns.Add(1)
		}
		switch r.URL.Path {
		case "/repos/o/r/commits/sha/check-runs":
			if refused {
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"message":"Resource not accessible by personal access token"}`)
				return
			}
			fmt.Fprintf(w, `{"total_count":1,"check_runs":[{"id":777,"name":"build","head_sha":"sha","status":"completed","conclusion":%q,"started_at":"2026-01-02T03:04:05Z","completed_at":"2026-01-02T03:05:05Z","details_url":"https://github.com/o/r/actions/runs/50/job/777","app":{"id":15368},"pull_requests":[{"number":1,"base":{"ref":"main","sha":"base-sha"}}]}]}`, conclusion)
		case "/repos/o/r/commits/sha/statuses":
			fmt.Fprint(w, `[]`)
		case "/repos/o/r/actions/runs":
			fmt.Fprint(w, `{"total_count":1,"workflow_runs":[{"id":50,"head_sha":"sha","pull_requests":[{"number":1,"base":{"ref":"main","sha":"base-sha"}}]}]}`)
		case "/repos/o/r/actions/runs/50/jobs":
			fmt.Fprintf(w, `{"total_count":1,"jobs":[{"id":777,"name":"build","head_sha":"sha","status":"completed","conclusion":%q,"html_url":"https://github.com/o/r/actions/runs/50/job/777","started_at":"2026-01-02T03:04:05Z","completed_at":"2026-01-02T03:05:05Z"}]}`, conclusion)
		case "/repos/o/r/actions/jobs/777/logs":
			fmt.Fprint(w, "the failure tail")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestObserveFactoryCIReadsActionsWhenChecksAreRefused(t *testing.T) {
	refusedSrv := factoryActionsCIServer(t, true, "failure", nil)
	readSrv := factoryActionsCIServer(t, false, "failure", nil)
	ctx := context.Background()
	refused, err := (&githubForge{client: refusedSrv.Client()}).ObserveFactoryCI(ctx, Repo{URL: "https://github.com/o/r", APIBase: refusedSrv.URL}, "sha", Credential{})
	if err != nil || !refused.Complete {
		t.Fatalf("refused read: ci=%+v err=%v", refused, err)
	}
	if refused.ChecksRefused == nil {
		t.Fatal("the refusal was not recorded")
	}
	readable, err := (&githubForge{client: readSrv.Client()}).ObserveFactoryCI(ctx, Repo{URL: "https://github.com/o/r", APIBase: readSrv.URL}, "sha", Credential{})
	if err != nil || !readable.Complete {
		t.Fatalf("check-run read: ci=%+v err=%v", readable, err)
	}
	if readable.ChecksRefused != nil {
		t.Fatal("a readable check-run answer carried a refusal")
	}
	if len(refused.Checks) != len(readable.Checks) || len(refused.Checks) == 0 {
		t.Fatalf("checks = %+v, want the same keys as %+v", refused.Checks, readable.Checks)
	}
	for i := range readable.Checks {
		if refused.Checks[i].Key != readable.Checks[i].Key ||
			refused.Checks[i].Status != readable.Checks[i].Status ||
			refused.Checks[i].Conclusion != readable.Checks[i].Conclusion ||
			refused.Checks[i].URL != readable.Checks[i].URL ||
			refused.Checks[i].RunBase != readable.Checks[i].RunBase ||
			refused.Checks[i].LogTail != readable.Checks[i].LogTail {
			t.Fatalf("actions check = %+v\ncheck run = %+v", refused.Checks[i], readable.Checks[i])
		}
	}
}

func TestObserveFactoryCIAsksActionsNothingWhenChecksAreReadable(t *testing.T) {
	var actionsRuns atomic.Int64
	srv := factoryActionsCIServer(t, false, "success", &actionsRuns)
	ci, err := (&githubForge{client: srv.Client()}).ObserveFactoryCI(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, "sha", Credential{})
	if err != nil || !ci.Complete || ci.ChecksRefused != nil {
		t.Fatalf("ci=%+v err=%v", ci, err)
	}
	if got := actionsRuns.Load(); got != 0 {
		t.Fatalf("actions runs asked %d times, want none when checks are readable", got)
	}
}

func TestObserveFactoryCIReadsAFailedActionsJobsLog(t *testing.T) {
	srv := factoryActionsCIServer(t, true, "failure", nil)
	ci, err := (&githubForge{client: srv.Client()}).ObserveFactoryCI(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, "sha", Credential{})
	if err != nil || len(ci.Checks) != 1 {
		t.Fatalf("ci=%+v err=%v", ci, err)
	}
	if !strings.Contains(ci.Checks[0].LogTail, "the failure tail") {
		t.Fatalf("log tail = %q, want the job's log", ci.Checks[0].LogTail)
	}
}

func TestObserveFactoryCIKeepsARateLimit(t *testing.T) {
	var actionsRuns atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/actions/runs") {
			actionsRuns.Add(1)
		}
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message":"API rate limit exceeded for user"}`)
	}))
	defer srv.Close()
	_, err := (&githubForge{client: srv.Client()}).ObserveFactoryCI(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, "sha", Credential{})
	if err == nil {
		t.Fatal("a rate limit was read as success")
	}
	var fae *forgeAPIError
	if !errors.As(err, &fae) || fae.statusCode != http.StatusForbidden {
		t.Fatalf("err = %v, want the 403 rate limit", err)
	}
	if got := actionsRuns.Load(); got != 0 {
		t.Fatalf("actions runs asked %d times after a rate limit, want none", got)
	}
}

func TestObserveFactoryCIKeepsTheRefusalOffGitHubDotCom(t *testing.T) {
	var actionsRuns atomic.Int64
	srv := factoryActionsCIServer(t, true, "failure", &actionsRuns)
	_, err := (&githubForge{client: srv.Client()}).ObserveFactoryCI(context.Background(), Repo{URL: "https://code.example.com/o/r", APIBase: srv.URL}, "sha", Credential{})
	if err == nil {
		t.Fatal("a refusal off github.com was read as success")
	}
	var fae *forgeAPIError
	if !errors.As(err, &fae) || fae.statusCode != http.StatusForbidden {
		t.Fatalf("err = %v, want the 403 refusal", err)
	}
	if got := actionsRuns.Load(); got != 0 {
		t.Fatalf("actions runs asked %d times off github.com, want none", got)
	}
}

func TestReadFactoryCheckReadsActionsWhenChecksAreRefused(t *testing.T) {
	srv := factoryActionsCIServer(t, true, "failure", nil)
	got, found, err := (&githubForge{client: srv.Client()}).ReadFactoryCheck(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, "sha", FactoryCheckKey{Kind: "check_run", Name: "build", AppID: githubActionsAppID}, Credential{})
	if err != nil || !found || got != "failure" {
		t.Fatalf("check = %q found=%v err=%v, want failure from Actions", got, found, err)
	}
}

func TestGitHubFactoryPRCarriesItsSize(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"number":7,"node_id":"node","state":"open","head":{"ref":"branch","sha":"h"},"base":{"ref":"main","sha":"b"},"additions":12,"deletions":3}`)
	}))
	defer srv.Close()
	g := &githubForge{client: srv.Client()}
	pr, err := g.GetFactoryPR(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, 7, Credential{})
	if err != nil {
		t.Fatalf("GetFactoryPR: %v", err)
	}
	if pr.Additions != 12 || pr.Deletions != 3 {
		t.Fatalf("size = +%d -%d, want +12 -3", pr.Additions, pr.Deletions)
	}
}
