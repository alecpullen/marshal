package bridge

// This file pins where the owner trust action is served. The network listener's
// arm is gated on provisioning having enabled it; the local socket's caller is the
// owner, so the socket serves it directly.

import (
	"net/http"
	"testing"
)

// TestSocketHandlerRoutesTrustOwner: the socket serves the owner action even
// when the network listener's gate is off, because on the socket the caller is
// already the owner.
func TestSocketHandlerRoutesTrustOwner(t *testing.T) {
	root := trustProjectRoot(t)
	f, _ := trustFleet(t, root)
	s := NewServer(f)

	// The network listener does not serve it until provisioning enables it.
	network := viaHandler(t, s, http.MethodGet, trustOwnerPath+"?project="+root)
	if network.Code == http.StatusOK {
		t.Fatalf("the network listener served the owner action without enabling it: %d %s",
			network.Code, network.Body)
	}

	// The socket's caller is the owner, so it is served there.
	socket := viaHandler(t, s.SocketHandler(), http.MethodGet, trustOwnerPath+"?project="+root)
	if socket.Code != http.StatusOK {
		t.Fatalf("the socket answered the owner action %d %s, want it served",
			socket.Code, socket.Body)
	}
}
