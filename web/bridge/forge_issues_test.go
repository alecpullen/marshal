package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestGitHubIssuesLeaveOutPullRequests(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		var out []map[string]any
		if page == 1 {
			for i := 1; i <= 100; i++ {
				out = append(out, map[string]any{
					"number":       i,
					"title":        fmt.Sprintf("pr %d", i),
					"pull_request": map[string]any{"url": "https://api.github.com/pulls/1"},
				})
			}
		} else {
			out = append(out, map[string]any{"number": 101, "title": "real issue"})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	f := newGitHubForge(srv.Client())
	repo := Repo{URL: "https://github.com/you/r.git", APIBase: srv.URL}
	issues, err := f.ListIssues(context.Background(), repo, IssueQuery{Label: "marshal"}, Credential{Kind: "pat", literal: "x"})
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(issues) != 1 || issues[0].Number != 101 {
		t.Fatalf("issues = %+v, want only #101", issues)
	}
}

func TestGitHubIssuesReadEveryPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		var out []map[string]any
		switch page {
		case 1:
			for i := 1; i <= 100; i++ {
				out = append(out, map[string]any{"number": i, "title": "issue"})
			}
		case 2:
			for i := 101; i <= 102; i++ {
				out = append(out, map[string]any{"number": i, "title": "issue"})
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	f := newGitHubForge(srv.Client())
	repo := Repo{URL: "https://github.com/you/r.git", APIBase: srv.URL}
	issues, err := f.ListIssues(context.Background(), repo, IssueQuery{}, Credential{Kind: "pat", literal: "x"})
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(issues) != 102 {
		t.Fatalf("got %d issues, want 102", len(issues))
	}
}

func TestGiteaIssuesReadEveryPage(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		// A server that never answers more than 20 issues, though 50 are asked.
		start := (page-1)*20 + 1
		var out []map[string]any
		for i := start; i <= start+19 && i <= 45; i++ {
			out = append(out, map[string]any{"number": i, "title": "issue"})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	f := newGiteaForge(srv.Client())
	repo := Repo{URL: "https://code.example.com/you/r.git", APIBase: srv.URL + "/api/v1"}
	issues, err := f.ListIssues(context.Background(), repo, IssueQuery{}, Credential{Kind: "pat", literal: "x"})
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(issues) != 45 {
		t.Fatalf("got %d issues, want 45", len(issues))
	}
	for _, q := range queries {
		if !containsSubstring(q, "type=issues") || !containsSubstring(q, "limit=50") {
			t.Errorf("query %q missing type=issues or limit=50", q)
		}
		if containsSubstring(q, "per_page") {
			t.Errorf("query %q sends per_page", q)
		}
	}
}

func containsSubstring(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestGitHubCommentsAreTheNewest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/you/r/issues/5/comments" {
			t.Errorf("path = %q", r.URL.Path)
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		start := (page-1)*100 + 1
		end := start + 99
		if end > 130 {
			end = 130
		}
		var out []map[string]any
		for i := start; i <= end; i++ {
			out = append(out, map[string]any{
				"user":       map[string]any{"login": "alice"},
				"body":       fmt.Sprintf("c%d", i),
				"created_at": time.Date(2026, 1, 1, 0, 0, i, 0, time.UTC).Format(time.RFC3339),
			})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	f := newGitHubForge(srv.Client())
	repo := Repo{URL: "https://github.com/you/r.git", APIBase: srv.URL}
	comments, err := f.ListIssueComments(context.Background(), repo, Issue{Number: 5, Comments: 130}, 50, Credential{Kind: "pat", literal: "x"})
	if err != nil {
		t.Fatalf("ListIssueComments: %v", err)
	}
	if len(comments) != 50 {
		t.Fatalf("got %d comments, want 50", len(comments))
	}
	for i, c := range comments {
		want := fmt.Sprintf("c%d", 81+i)
		if c.Body != want || c.Author != "alice" {
			t.Fatalf("comment %d = %+v, want body %q", i, c, want)
		}
	}
}

func TestGiteaCommentsAreTheNewest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/repos/you/r/issues/5/comments" {
			t.Errorf("path = %q", r.URL.Path)
		}
		// Like the real server, answer at most 50 per page and paginate.
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 50 {
			limit = 50
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page < 1 {
			page = 1
		}
		// Newest first from the server, to prove the client orders by created_at.
		var out []map[string]any
		for i := 130 - (page-1)*limit; i >= 1 && i > 130-page*limit; i-- {
			out = append(out, map[string]any{
				"user":       map[string]any{"login": "bob"},
				"body":       fmt.Sprintf("c%d", i),
				"created_at": time.Date(2026, 1, 1, 0, 0, i, 0, time.UTC).Format(time.RFC3339),
			})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	f := newGiteaForge(srv.Client())
	repo := Repo{URL: "https://code.example.com/you/r.git", APIBase: srv.URL + "/api/v1"}
	comments, err := f.ListIssueComments(context.Background(), repo, Issue{Number: 5, Comments: 130}, 50, Credential{Kind: "pat", literal: "x"})
	if err != nil {
		t.Fatalf("ListIssueComments: %v", err)
	}
	if len(comments) != 50 {
		t.Fatalf("got %d comments, want 50", len(comments))
	}
	for i, c := range comments {
		want := fmt.Sprintf("c%d", 81+i)
		if c.Body != want || c.Author != "bob" {
			t.Fatalf("comment %d = %+v, want body %q", i, c, want)
		}
	}
}

func TestGiteaCommentsReadPastTenPages(t *testing.T) {
	const total = 450
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A server that caps its page below the 50 asked for, so 450 comments
		// take 23 pages: more than a hard-coded ten-page walk would read.
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 20 {
			limit = 20
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page < 1 {
			page = 1
		}
		start := (page-1)*limit + 1
		end := start + limit - 1
		if end > total {
			end = total
		}
		var out []map[string]any
		for i := start; i <= end; i++ {
			out = append(out, map[string]any{
				"user":       map[string]any{"login": "bob"},
				"body":       fmt.Sprintf("c%d", i),
				"created_at": time.Date(2026, 1, 1, 0, 0, i, 0, time.UTC).Format(time.RFC3339),
			})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	f := newGiteaForge(srv.Client())
	repo := Repo{URL: "https://code.example.com/you/r.git", APIBase: srv.URL + "/api/v1"}
	comments, err := f.ListIssueComments(context.Background(), repo, Issue{Number: 5, Comments: total}, 50, Credential{Kind: "pat", literal: "x"})
	if err != nil {
		t.Fatalf("ListIssueComments: %v", err)
	}
	if len(comments) != 50 {
		t.Fatalf("got %d comments, want 50", len(comments))
	}
	for i, c := range comments {
		want := fmt.Sprintf("c%d", total-50+1+i)
		if c.Body != want || c.Author != "bob" {
			t.Fatalf("comment %d = %+v, want body %q", i, c, want)
		}
	}
}

func TestIssueCarriesAuthorAndState(t *testing.T) {
	updated := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	body := map[string]any{
		"number":     12,
		"title":      "broken",
		"body":       "details",
		"html_url":   "https://example.test/issues/12",
		"user":       map[string]any{"login": "carol"},
		"updated_at": updated.Format(time.RFC3339),
		"comments":   3,
		"state":      "closed",
		"labels":     []map[string]any{{"name": "bug"}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(body)
	}))
	defer srv.Close()

	for _, tc := range []struct {
		name string
		f    Forge
		repo Repo
	}{
		{"github", newGitHubForge(srv.Client()), Repo{URL: "https://github.com/you/r.git", APIBase: srv.URL}},
		{"gitea", newGiteaForge(srv.Client()), Repo{URL: "https://code.example.com/you/r.git", APIBase: srv.URL + "/api/v1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i, err := tc.f.GetIssue(context.Background(), tc.repo, 12, Credential{Kind: "pat", literal: "x"})
			if err != nil {
				t.Fatalf("GetIssue: %v", err)
			}
			if i.Author != "carol" || i.Comments != 3 || !i.Closed || !i.UpdatedAt.Equal(updated) {
				t.Fatalf("issue = %+v", i)
			}
			if len(i.Labels) != 1 || i.Labels[0] != "bug" {
				t.Fatalf("labels = %v", i.Labels)
			}
			if i.Number != 12 || i.Title != "broken" || i.Body != "details" || i.URL != "https://example.test/issues/12" {
				t.Fatalf("core fields = %+v", i)
			}
		})
	}
}
