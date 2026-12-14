package bridge_test

import (
	"testing"

	"marshal/web/bridge"
	"marshal/web/bridge/factoryforgetest"
)

// TestForgejoSatisfiesTheFactoryForgeSuite runs the one behaviour suite every
// factory forge must satisfy over Forgejo's own forge in each configuration of
// its Actions API: full, partial, and none (design F8, decision 4).
//
// One suite, not three: the statements are plan 1's, unchanged, and the three
// configurations are the same forge meeting an instance that serves more or
// less of Actions. A behaviour Forgejo cannot show in one of them is a finding
// about that configuration, not a suite of its own.
func TestForgejoSatisfiesTheFactoryForgeSuite(t *testing.T) {
	for _, actions := range []string{forgejoActionsFull, forgejoActionsPartial, forgejoActionsNone} {
		actions := actions
		t.Run(actions, func(t *testing.T) {
			fake := newForgejoFake(t, actions)
			repo := fake.repo()
			// The probe caches its answer per repository, api base and kind, and
			// this suite lives in package bridge_test, which cannot reset that
			// cache. A distinct id per configuration keeps one subtest's answer
			// out of the next one's, even if the ephemeral port is reused.
			repo.ID = "forgejo-" + actions
			factoryforgetest.Run(t, factoryforgetest.Suite{
				Forge:  fake.forge(t),
				Repo:   repo,
				Cred:   bridge.Credential{Kind: "pat"},
				Server: fake,
			})
		})
	}
}
