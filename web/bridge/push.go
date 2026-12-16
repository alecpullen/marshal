package bridge

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// urlPattern finds candidate URLs in push output. Matching any URL
// rather than a per-forge message is deliberate: GitHub, GitLab, Gitea
// and Forgejo all print different wording, and wording changes between
// versions. A URL is a URL.
var urlPattern = regexp.MustCompile(`https?://[^\s"'<>]+`)

// Push sends the session's HEAD to a branch on origin and returns the
// combined output, which carries the forge's pull-request URL.
//
// There is deliberately no force flag. A first push onto an occupied
// branch is rejected by git as a non-fast-forward, which is exactly the
// wanted behaviour: never overwrite someone else's work. A send-back
// re-push onto this agent's own branch is a fast-forward and succeeds.
func (g *gitRunner) Push(dir, branch string, cred Credential) (string, error) {
	if strings.TrimSpace(branch) == "" {
		return "", fmt.Errorf("bridge: push requires a branch name")
	}
	out, err := g.run(dir, cred, "push", "origin", "HEAD:refs/heads/"+branch)
	if err != nil {
		return string(out), pushFailure(branch, out, err)
	}
	return string(out), nil
}

// PushLease sends the session's HEAD to a branch on origin, rewriting the
// branch only while the remote still holds the exact commit the caller expects.
//
// It is the one forcing push the factory makes. The lease is what keeps a
// rewrite safe: a remote that moved since the item published — someone else's
// push, a merge, a hand edit — no longer matches the expected commit, and git
// refuses the update instead of overwriting work the factory never saw. Its
// callers are the factory's publications of a rewritten branch: a restack
// replays the item's own commits onto a new base, and a publish whose head is
// not built on the published one follows an implementer that rewrote history.
// Either way the published head may only move from the head this item
// published (spec §4.3).
func (g *gitRunner) PushLease(dir, branch, expected string, cred Credential) (string, error) {
	if strings.TrimSpace(branch) == "" {
		return "", fmt.Errorf("bridge: push requires a branch name")
	}
	if strings.TrimSpace(expected) == "" {
		return "", fmt.Errorf("bridge: a lease requires the expected remote commit")
	}
	lease := "--force-with-lease=refs/heads/" + branch + ":" + expected
	out, err := g.run(dir, cred, "push", lease, "origin", "HEAD:refs/heads/"+branch)
	if err != nil {
		return string(out), pushFailure(branch, out, err)
	}
	return string(out), nil
}

// PushRef sends one local ref to a branch on origin. It is Push for a
// repository whose working tree is not what is being published: the home's
// mirror, which has no checkout, pushes a result bundle's head from there
// (multi-host factory design H3).
//
// The mirror's own origin is configured with remote.origin.mirror, which makes
// git refuse an explicit refspec, so the push turns that config off for this
// one command. No other push passes it: a checkout's publication is unchanged.
func (g *gitRunner) PushRef(dir, ref, branch string, cred Credential) (string, error) {
	if strings.TrimSpace(branch) == "" {
		return "", fmt.Errorf("bridge: push requires a branch name")
	}
	if strings.TrimSpace(ref) == "" {
		return "", fmt.Errorf("bridge: push requires a source ref")
	}
	out, err := g.run(dir, cred, "-c", "remote.origin.mirror=false", "push", "origin", ref+":refs/heads/"+branch)
	if err != nil {
		return string(out), pushFailure(branch, out, err)
	}
	return string(out), nil
}

// PushRefLease is PushRef with PushLease's lease: the branch moves only while
// the remote still holds the exact commit the caller expects.
func (g *gitRunner) PushRefLease(dir, ref, branch, expected string, cred Credential) (string, error) {
	if strings.TrimSpace(branch) == "" {
		return "", fmt.Errorf("bridge: push requires a branch name")
	}
	if strings.TrimSpace(ref) == "" {
		return "", fmt.Errorf("bridge: push requires a source ref")
	}
	if strings.TrimSpace(expected) == "" {
		return "", fmt.Errorf("bridge: a lease requires the expected remote commit")
	}
	lease := "--force-with-lease=refs/heads/" + branch + ":" + expected
	out, err := g.run(dir, cred, "-c", "remote.origin.mirror=false", "push", lease, "origin", ref+":refs/heads/"+branch)
	if err != nil {
		return string(out), pushFailure(branch, out, err)
	}
	return string(out), nil
}

// pushFailureLimit bounds what a failed push contributes to its error: enough
// for git's rejection lines, not a hostile server's whole reply.
const pushFailureLimit = 600

var pushUserinfo = regexp.MustCompile(`(https?://)[^/\s@]+@`)

// pushFailure wraps a failed push with what git said. "exit status 1" alone
// cannot tell a rejected non-fast-forward from a refused lease or a dead
// network, and the person reading a stopped item has only the error to go on.
// The output is untrusted and may name the remote, so userinfo is dropped,
// hint lines and the "To <url>" line are left out, and the rest is one bounded
// line.
func pushFailure(branch string, out []byte, err error) error {
	var kept []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "hint:") || strings.HasPrefix(line, "To ") {
			continue
		}
		kept = append(kept, pushUserinfo.ReplaceAllString(line, "$1"))
	}
	detail := strings.Join(kept, " | ")
	if len(detail) > pushFailureLimit {
		detail = detail[:pushFailureLimit] + "..."
	}
	if detail == "" {
		return fmt.Errorf("push %s: %w", branch, err)
	}
	return fmt.Errorf("push %s: %w: %s", branch, err, detail)
}

// extractPRURL pulls a pull-request URL out of push output, or returns
// "" when the forge printed none.
//
// The output is UNTRUSTED. A read-only agent may target an arbitrary
// remote, so a hostile server can print whatever it likes. Two checks
// apply: the scheme must be http or https, so a javascript: or data:
// URL can never reach a rendered link; and the host must match the
// remote's, so a hostile server cannot make the UI display a phishing
// link inside a trusted "open pull request" affordance.
func extractPRURL(pushOutput, remoteURL string) string {
	want := remoteHost(remoteURL)
	if want == "" {
		return ""
	}
	for _, candidate := range urlPattern.FindAllString(pushOutput, -1) {
		candidate = strings.TrimRight(candidate, ".,);")
		u, err := url.Parse(candidate)
		if err != nil {
			continue
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			continue
		}
		if u.Host != want {
			continue
		}
		return candidate
	}
	return ""
}

// remoteHost extracts the host from a git remote URL, handling both
// URL forms and the scp-like SSH shorthand (git@host:owner/repo.git),
// which url.Parse does not understand.
func remoteHost(remoteURL string) string {
	remoteURL = strings.TrimSpace(remoteURL)
	if remoteURL == "" {
		return ""
	}
	if strings.Contains(remoteURL, "://") {
		u, err := url.Parse(remoteURL)
		if err != nil {
			return ""
		}
		return u.Host
	}
	// scp-like: [user@]host:path
	at := strings.LastIndex(remoteURL, "@")
	rest := remoteURL[at+1:]
	colon := strings.Index(rest, ":")
	if colon < 0 {
		return ""
	}
	return rest[:colon]
}
