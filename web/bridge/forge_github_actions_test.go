package bridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func actionsTestPage(t *testing.T, srv *httptest.Server, repo Repo) githubPageFunc {
	t.Helper()
	g := &githubForge{client: srv.Client()}
	return func(ctx context.Context, path string, out any) (string, error) {
		return g.factoryPage(ctx, repo, path, Credential{}, out)
	}
}

func TestGitHubActionsRunsReadsJobsAsCheckRuns(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/o/r/actions/runs":
			if r.URL.Query().Get("head_sha") != "sha" {
				t.Errorf("head_sha = %q", r.URL.Query().Get("head_sha"))
			}
			fmt.Fprint(w, `{"total_count":1,"workflow_runs":[{"id":50,"head_sha":"sha","pull_requests":[]}]}`)
		case "/repos/o/r/actions/runs/50/jobs":
			fmt.Fprint(w, `{"total_count":1,"jobs":[{"id":777,"name":"build","head_sha":"sha","status":"completed","conclusion":"failure","html_url":"https://github.com/o/r/actions/runs/50/job/777","started_at":"2026-01-02T03:04:05Z","completed_at":"2026-01-02T03:05:05Z"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
	runs, err := githubActionsRuns(context.Background(), actionsTestPage(t, srv, repo), "/repos/o/r", "sha")
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs = %+v, want one", runs)
	}
	r := runs[0]
	if r.ID != 777 || r.Name != "build" || r.SHA != "sha" || r.Status != "completed" || r.Conclusion != "failure" {
		t.Fatalf("run = %+v", r)
	}
	if r.URL != "https://github.com/o/r/actions/runs/50/job/777" {
		t.Fatalf("url = %q", r.URL)
	}
	if r.App.ID != githubActionsAppID {
		t.Fatalf("app id = %d, want %d", r.App.ID, githubActionsAppID)
	}
	if !r.Started.Equal(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) {
		t.Fatalf("started = %v", r.Started)
	}
	if r.Completed == nil || !r.Completed.Equal(time.Date(2026, 1, 2, 3, 5, 5, 0, time.UTC)) {
		t.Fatalf("completed = %v", r.Completed)
	}
}

func TestGitHubActionsRunsKeepsTheRunsBase(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/repos/o/r/actions/runs":
			fmt.Fprint(w, `{"total_count":1,"workflow_runs":[{"id":50,"head_sha":"sha","pull_requests":[{"number":7,"base":{"ref":"main","sha":"base-sha"}}]}]}`)
		case "/repos/o/r/actions/runs/50/jobs":
			fmt.Fprint(w, `{"total_count":1,"jobs":[{"id":777,"name":"build","head_sha":"sha","status":"completed","conclusion":"success","html_url":"https://github.com/o/r/actions/runs/50/job/777"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
	runs, err := githubActionsRuns(context.Background(), actionsTestPage(t, srv, repo), "/repos/o/r", "sha")
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].factoryRunBase() != "base-sha" {
		t.Fatalf("runs = %+v, want the run's base", runs)
	}
}

func TestGitHubActionsRunsFollowsPages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		page := r.URL.Query().Get("page")
		switch r.URL.Path {
		case "/repos/o/r/actions/runs":
			if page == "" || page == "1" {
				w.Header().Set("Link", "<http://"+r.Host+r.URL.Path+"?per_page=100&head_sha=sha&page=2>; rel=\"next\"")
				fmt.Fprint(w, `{"total_count":2,"workflow_runs":[{"id":50,"head_sha":"sha","pull_requests":[]}]}`)
				return
			}
			fmt.Fprint(w, `{"total_count":2,"workflow_runs":[{"id":51,"head_sha":"sha","pull_requests":[]}]}`)
		case "/repos/o/r/actions/runs/50/jobs", "/repos/o/r/actions/runs/51/jobs":
			base := int64(1000)
			if strings.Contains(r.URL.Path, "/51/") {
				base = 2000
			}
			if page == "" || page == "1" {
				w.Header().Set("Link", "<http://"+r.Host+r.URL.Path+"?per_page=100&filter=latest&page=2>; rel=\"next\"")
				fmt.Fprintf(w, `{"total_count":2,"jobs":[{"id":%d,"name":"one","head_sha":"sha","status":"completed","conclusion":"success","html_url":"https://github.com/o/r/actions/runs/50/job/701"}]}`, base+1)
				return
			}
			fmt.Fprintf(w, `{"total_count":2,"jobs":[{"id":%d,"name":"two","head_sha":"sha","status":"completed","conclusion":"success","html_url":"https://github.com/o/r/actions/runs/50/job/702"}]}`, base+2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
	runs, err := githubActionsRuns(context.Background(), actionsTestPage(t, srv, repo), "/repos/o/r", "sha")
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 4 {
		t.Fatalf("runs = %d, want 4 (two runs, two job pages each)", len(runs))
	}
	seen := map[int64]bool{}
	for _, r := range runs {
		seen[r.ID] = true
	}
	if len(seen) != 4 {
		t.Fatalf("job ids = %v, want four distinct jobs across both pages", seen)
	}
}

func TestGitHubActionsRunsRefusesATruncatedList(t *testing.T) {
	t.Run("runs", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path != "/repos/o/r/actions/runs" {
				fmt.Fprint(w, `{"total_count":1,"jobs":[{"id":777,"name":"build","head_sha":"sha"}]}`)
				return
			}
			fmt.Fprint(w, `{"total_count":3,"workflow_runs":[{"id":50,"head_sha":"sha"}]}`)
		}))
		defer srv.Close()
		repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
		_, err := githubActionsRuns(context.Background(), actionsTestPage(t, srv, repo), "/repos/o/r", "sha")
		if err == nil || !strings.Contains(err.Error(), "truncated") {
			t.Fatalf("err = %v, want truncated", err)
		}
	})
	t.Run("jobs", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/repos/o/r/actions/runs" {
				fmt.Fprint(w, `{"total_count":1,"workflow_runs":[{"id":50,"head_sha":"sha"}]}`)
				return
			}
			fmt.Fprint(w, `{"total_count":3,"jobs":[{"id":777,"name":"build","head_sha":"sha"}]}`)
		}))
		defer srv.Close()
		repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
		_, err := githubActionsRuns(context.Background(), actionsTestPage(t, srv, repo), "/repos/o/r", "sha")
		if err == nil || !strings.Contains(err.Error(), "truncated") {
			t.Fatalf("err = %v, want truncated", err)
		}
	})
}

func TestGitHubActionsRunsNamesBothWhenActionsIsRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message":"Resource not accessible by personal access token"}`)
	}))
	defer srv.Close()
	repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
	_, err := githubActionsRuns(context.Background(), actionsTestPage(t, srv, repo), "/repos/o/r", "sha")
	if err == nil {
		t.Fatal("a refusal was read as success")
	}
	if !errors.Is(err, errGitHubChecksRefused) {
		t.Fatalf("err = %v, want the checks refusal", err)
	}
	for _, want := range []string{"checks", "Actions", "read access to Actions"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %q, want %q named", err, want)
		}
	}
}

func TestGitHubChecksRefusedIsNotARateLimit(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"refusal", &forgeAPIError{statusCode: 403, message: "Resource not accessible by personal access token"}, true},
		{"rate limit", &forgeAPIError{statusCode: 403, message: "API rate limit exceeded for user", rateRemaining: "0"}, false},
		{"not found", &forgeAPIError{statusCode: 404, message: "Resource not accessible by personal access token"}, false},
		{"another forbidden", &forgeAPIError{statusCode: 403, message: "Forbidden"}, false},
		{"wrapped refusal", fmt.Errorf("wrapped: %w", &forgeAPIError{statusCode: 403, message: "resource NOT accessible by personal access token"}), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := githubChecksRefused(tc.err); got != tc.want {
				t.Fatalf("githubChecksRefused(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
