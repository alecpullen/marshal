package bridge

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// The issues route answers with contract.RepoIssue through repoIssueOf, so its
// JSON keys and shapes match the contract type a client outside this process
// decodes. This test holds the conversion to what the route encodes, so a
// reshaped key fails here rather than in the app.
func TestListRepoIssuesAnswerIsContractRepoIssue(t *testing.T) {
	updated := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		issue Issue
		want  contract.RepoIssue
	}{
		{
			name:  "with labels",
			issue: Issue{Number: 42, Title: "the login redirect", Body: "steps", URL: "https://example.test/issues/42", Labels: []string{"bug"}},
			want:  contract.RepoIssue{Number: 42, Title: "the login redirect", Body: "steps", URL: "https://example.test/issues/42", Labels: []string{"bug"}},
		},
		{
			name:  "without labels",
			issue: Issue{Number: 7, Title: "no labels", Body: "", URL: "u"},
			want:  contract.RepoIssue{Number: 7, Title: "no labels", URL: "u"},
		},
		{
			name: "with every new field",
			issue: Issue{
				Number: 9, Title: "broken", Body: "details", URL: "https://example.test/issues/9",
				Author: "carol", UpdatedAt: updated, Comments: 3, Closed: true,
			},
			want: contract.RepoIssue{
				Number: 9, Title: "broken", Body: "details", URL: "https://example.test/issues/9",
				Author: "carol", UpdatedAt: &updated, Comments: 3, Closed: true,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire, err := json.Marshal([]contract.RepoIssue{repoIssueOf(tc.issue)})
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			var got []contract.RepoIssue
			if err := json.Unmarshal(wire, &got); err != nil {
				t.Fatalf("decode %s into contract.RepoIssue: %v", wire, err)
			}
			if len(got) != 1 {
				t.Fatalf("got %d issues, want 1", len(got))
			}
			if !reflect.DeepEqual(got[0], tc.want) {
				t.Fatalf("got %#v, want %#v", got[0], tc.want)
			}
		})
	}
}
