package bridge

import (
	"context"
	"fmt"
)

// The bundle a worker host sends back: the commits from the base the home named
// up to the worker's head (multi-host factory design H3, decision 2). The home
// verifies it, fetches it into its own mirror and pushes from there, so no
// forge credential ever reaches the host.

// factoryResultRef is the ref a result bundle names the worker's head under.
// Nothing fetches it by that name: the home fetches the head it verified, and
// the name only says what the bundle is.
func factoryResultRef(head string) string { return "refs/marshal/factory/result/" + head }

// factoryHostResultBundle makes the bundle a host sends back for one result:
// the commits from the base the home named up to the worker's head, created in
// the worker's checkout. The bundle's one prerequisite is that base, so the
// home is asked to prove it already holds it before anything is fetched.
func factoryHostResultBundle(ctx context.Context, g *gitRunner, checkout, base, head string, limit int64, dir string) (factoryBundleResult, error) {
	if !factoryCommitPattern.MatchString(head) {
		return factoryBundleResult{}, fmt.Errorf("factory: result names %q, not a full commit", head)
	}
	if !factoryCommitPattern.MatchString(base) {
		return factoryBundleResult{}, fmt.Errorf("factory: result base %q is not a full commit", base)
	}
	for _, sha := range []string{base, head} {
		if _, err := g.runCtx(ctx, checkout, Credential{}, "cat-file", "-e", sha+"^{commit}"); err != nil {
			return factoryBundleResult{}, fmt.Errorf("factory: the checkout does not hold %s", sha)
		}
	}
	offer := factoryBundleOffer{
		Refs:    map[string]string{factoryResultRef(head): head},
		Prereqs: []string{base},
		Limit:   limit,
	}
	return factoryWriteBundle(ctx, g, checkout, offer, dir)
}
