package bridge

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestFactoryGitHubCheckRecordsTheRunsBase is design D6's first rule of
// fresh-ci-run at the wire: a failed check whose run is a pull_request run
// records the base the run merged the item's head with, and a forge that cannot
// say — a push run, or a commit status — leaves it empty, which is the stale
// case.
func TestFactoryGitHubCheckRecordsTheRunsBase(t *testing.T) {
	for _, tc := range []struct {
		name      string
		checkRuns string
		statuses  string
		runBase   string
	}{
		{
			name:      "a pull_request run",
			checkRuns: `{"total_count":1,"check_runs":[{"id":7,"name":"build","head_sha":"head","status":"completed","conclusion":"failure","app":{"id":1},"pull_requests":[{"number":472,"base":{"ref":"main","sha":"old-main"}}]}]}`,
			statuses:  `[]`,
			runBase:   "old-main",
		},
		{
			name:      "a push run cannot say",
			checkRuns: `{"total_count":1,"check_runs":[{"id":7,"name":"build","head_sha":"head","status":"completed","conclusion":"failure","app":{"id":1}}]}`,
			statuses:  `[]`,
			runBase:   "",
		},
		{
			name:      "a commit status cannot say",
			checkRuns: `{"total_count":0,"check_runs":[]}`,
			statuses:  `[{"id":8,"context":"build","state":"failure","created_at":"2026-12-15T09:00:00Z"}]`,
			runBase:   "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "/check-runs/") {
					fmt.Fprint(w, `{"output":{"text":"boom"}}`)
					return
				}
				if strings.HasSuffix(r.URL.Path, "/check-runs") {
					fmt.Fprint(w, tc.checkRuns)
					return
				}
				fmt.Fprint(w, tc.statuses)
			}))
			defer srv.Close()
			ci, err := (&githubForge{srv.Client()}).ObserveFactoryCI(context.Background(), Repo{URL: "https://github.com/o/r", APIBase: srv.URL}, "head", Credential{})
			if err != nil || !ci.Complete || len(ci.Checks) != 1 {
				t.Fatalf("ci=%+v err=%v", ci, err)
			}
			if got := ci.Checks[0].RunBase; got != tc.runBase {
				t.Fatalf("run base = %q, want %q", got, tc.runBase)
			}
		})
	}
}
