package bridge

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestIssueRefNormalize(t *testing.T) {
	cases := []struct {
		name  string
		in    *FactoryIssueRef
		field string
		want  *FactoryIssueRef
	}{
		{name: "nil", in: nil},
		{
			name: "trims and fills the draft repository",
			in: &FactoryIssueRef{
				RepoID: "  ", Number: 12, Title: "  broken  ",
				URL: " https://example.test/issues/12 ", Digest: " abc ", Comments: 3, Closes: true,
			},
			want: &FactoryIssueRef{
				RepoID: "repo", Number: 12, Title: "broken",
				URL: "https://example.test/issues/12", Digest: "abc", Comments: 3, Closes: true,
			},
		},
		{
			name:  "another repository",
			in:    &FactoryIssueRef{RepoID: "other", Number: 12, Title: "t"},
			field: "issue.repoId",
		},
		{
			name:  "number below one",
			in:    &FactoryIssueRef{RepoID: "repo", Number: 0, Title: "t"},
			field: "issue.number",
		},
		{
			name:  "negative number",
			in:    &FactoryIssueRef{RepoID: "repo", Number: -2, Title: "t"},
			field: "issue.number",
		},
		{
			name:  "URL that is not http or https",
			in:    &FactoryIssueRef{RepoID: "repo", Number: 12, Title: "t", URL: "ftp://example.test/issues/12"},
			field: "issue.url",
		},
		{
			name:  "URL without a host",
			in:    &FactoryIssueRef{RepoID: "repo", Number: 12, Title: "t", URL: "https://"},
			field: "issue.url",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := factoryNormalizeIssue(tc.in, "repo")
			if tc.field != "" {
				refusal, ok := factoryRefusalOf(err)
				if !ok || refusal.Field != tc.field {
					t.Fatalf("err = %v, want refusal on %s", err, tc.field)
				}
				if !errors.Is(err, errFactoryInput) {
					t.Fatalf("err = %v, want errFactoryInput", err)
				}
				if got != nil {
					t.Fatalf("got %+v on refusal, want nil", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestIssueRefSurvivesARewrite(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFactoryStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	req := factoryReq()
	ref := &FactoryIssueRef{RepoID: req.Config.RepoID, Number: 12, Title: "broken", URL: "https://example.test/issues/12", Closes: true}
	req.Issue = ref
	item, err := s.Create(req, time.Now().UTC())
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if item.Draft.Issue == nil || item.Draft.Issue.Number != 12 || !item.Draft.Issue.Closes {
		t.Fatalf("stored issue = %+v", item.Draft.Issue)
	}
	rewrite := item.Draft
	rewrite.RequestID = "rewrite-1"
	rewrite.Plan = "a rewritten plan\n"
	rewrite.Issue = nil
	updated, err := s.ReplaceDraft(item.ID, "rewrite-1", item.Version, rewrite, rewrite, nil, briefTestPrincipal("rewrite-1"), time.Now().UTC())
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if !reflect.DeepEqual(updated.Draft.Issue, ref) {
		t.Fatalf("rewritten issue = %+v, want %+v", updated.Draft.Issue, ref)
	}
	summary := factorySummarize(updated)
	if summary.Draft.Issue == nil || !reflect.DeepEqual(summary.Draft.Issue, ref) {
		t.Fatalf("summary issue = %+v, want %+v", summary.Draft.Issue, ref)
	}
}

func TestIssueDigestIgnoresLineEndings(t *testing.T) {
	a := issueDigest("The title", "first line\r\nsecond line\r\n")
	b := issueDigest("  The title  ", "first line\nsecond line")
	if a != b {
		t.Fatalf("digests differ across trimming and line endings: %q != %q", a, b)
	}
	if a == issueDigest("The title", "first line\nsecond changed") {
		t.Fatal("digest ignored a changed body")
	}
	if a == issueDigest("Another title", "first line\nsecond line") {
		t.Fatal("digest ignored a changed title")
	}
	if issueDigest("A\r\ntitle", "body") != issueDigest("A\ntitle", "body") {
		t.Fatal("digest differs across line endings in the title")
	}
}

func TestPullRequestClosesItsIssue(t *testing.T) {
	for _, tc := range []struct {
		name  string
		issue *FactoryIssueRef
		want  string
	}{
		{
			name:  "closes",
			issue: &FactoryIssueRef{RepoID: "repo", Number: 12, Title: "t", Closes: true},
			want:  "Closes #12",
		},
		{
			name:  "part of",
			issue: &FactoryIssueRef{RepoID: "repo", Number: 12, Title: "t"},
			want:  "Part of #12",
		},
		{
			name:  "no issue",
			issue: nil,
			want:  "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := narratedItem("the issue")
			i.Draft.Issue = tc.issue
			forge := newRacingFactoryForge(i.PRs[0])
			effects := &factoryEffects{openForge: openForgeWith(forge, forge)}
			out, err := effects.Execute(context.Background(), i, FactoryEffect{ID: "ready", Kind: "set_ready", ExpectedHead: "old", ExpectedBase: "base"})
			if err != nil || !out.Confirmed || out.Error != "" {
				t.Fatalf("ready: %+v %v", out, err)
			}
			want, err := composeFactoryPRBody(i.Rounds, nil, "old")
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(forge.bodies) != 1 || forge.bodies[0] != want {
					t.Fatalf("body = %q, want unchanged %q", forge.bodies, want)
				}
				return
			}
			want = strings.TrimRight(want, "\n") + "\n\n" + tc.want
			if len(forge.bodies) != 1 || forge.bodies[0] != want {
				t.Fatalf("body = %q, want %q", forge.bodies, want)
			}
		})
	}
}
