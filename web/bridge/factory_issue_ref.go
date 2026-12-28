package bridge

import (
	"fmt"
	"net/url"
	"strings"
)

// factoryCloneIssue answers a copy of an issue reference, so a draft and a
// record made from it never share a pointer.
func factoryCloneIssue(ref *FactoryIssueRef) *FactoryIssueRef {
	if ref == nil {
		return nil
	}
	copied := *ref
	return &copied
}

// factoryNormalizeIssue answers a trimmed copy, or a refusal: a repository other
// than the draft's, a number below 1, or a URL that is not http or https.
func factoryNormalizeIssue(ref *FactoryIssueRef, repoID string) (*FactoryIssueRef, error) {
	if ref == nil {
		return nil, nil
	}
	out := *ref
	out.RepoID = strings.TrimSpace(out.RepoID)
	out.Title = strings.TrimSpace(out.Title)
	out.URL = strings.TrimSpace(out.URL)
	out.Digest = strings.TrimSpace(out.Digest)
	if out.RepoID == "" {
		out.RepoID = repoID
	}
	if out.RepoID != repoID {
		return nil, factoryInputRefusal("issue.repoId", "issue repository must be the draft's repository")
	}
	if out.Number < 1 {
		return nil, factoryInputRefusal("issue.number", "issue number must be 1 or more")
	}
	if out.URL != "" {
		parsed, err := url.Parse(out.URL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, factoryInputRefusal("issue.url", "issue URL must be http or https")
		}
	}
	return &out, nil
}

// factoryIssueLine is the last line of a pull request's description:
// "Closes #12", "Part of #12", or "" for an item that is for no issue.
func factoryIssueLine(item FactoryItem) string {
	ref := item.Draft.Issue
	if ref == nil || ref.Number < 1 {
		return ""
	}
	if ref.Closes {
		return fmt.Sprintf("Closes #%d", ref.Number)
	}
	return fmt.Sprintf("Part of #%d", ref.Number)
}
