//go:build forgelive

package bridge_test

import (
	"testing"

	"marshal/web/bridge/factoryforgetest"
)

// This file is how a live run is started: the one behaviour suite every factory
// forge must satisfy, held against a real Gitea or Forgejo instance instead of a
// fake. It is behind the forgelive build tag, so the ordinary `go test ./web/...`
// needs no server, no container and no network (design F8).
//
// The instance is named entirely by the environment — MARSHAL_FORGE_LIVE_URL,
// _TOKEN, _PRODUCT and optionally _OWNER and _INSECURE — never by the
// developer's config. scripts/forge-conformance.sh sets them for a by-hand run
// and the "Forge conformance" CI job sets them for a container.

// TestLiveForgeConformance runs the behaviour suite against the instance the
// environment names. It creates a scratch repository and removes it afterwards.
//
//	MARSHAL_FORGE_LIVE_URL=https://git.example.com \
//	MARSHAL_FORGE_LIVE_PRODUCT=gitea \
//	MARSHAL_FORGE_LIVE_OWNER=alice \
//	MARSHAL_FORGE_LIVE_TOKEN=... \
//	  go test -tags forgelive ./web/bridge -run TestLiveForgeConformance -v -count=1
func TestLiveForgeConformance(t *testing.T) {
	factoryforgetest.Run(t, factoryforgetest.LiveSuite(t))
}

// TestLiveForgeJobLogs checks the one thing the suite cannot arrange: that a
// failed commit status carries the log of the Actions job behind it (design F2,
// plan decision 3). It needs a runner registered with the instance, so it is off
// unless MARSHAL_FORGE_LIVE_WORKFLOW=1, and it says so when it is off rather
// than passing quietly.
func TestLiveForgeJobLogs(t *testing.T) {
	factoryforgetest.LiveJobLogs(t)
}
