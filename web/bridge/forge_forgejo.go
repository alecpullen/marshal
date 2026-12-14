package bridge

// Forgejo is Gitea's fork: it keeps the /api/v1 shape the Gitea family has, and
// has diverged since — most of all in Actions, where the run and job listings
// and the job logs differ (design finding 3). Both kinds are served by one
// Gitea-family implementation (giteaForge), and this file is the Forgejo part
// of it: the small readers whose endpoints are shaped differently from
// Gitea's. The shared code never guesses at a field, so a divergent endpoint
// is read here or not at all.

const (
	// ForgeProductGitea and ForgeProductForgejo are what a probe can find an
	// instance to be. They are the same words the forge kinds use, so a
	// notice that tells a person which kind to declare needs no translation.
	ForgeProductGitea   = "gitea"
	ForgeProductForgejo = "forgejo"
)

// forgejoProduct reports whether an instance found to be this product should be
// read with Forgejo's readers for an endpoint whose shape differs.
func forgejoProduct(product string) bool {
	return product == ForgeProductForgejo
}
