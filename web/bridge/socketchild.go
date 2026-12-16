package bridge

import "marshal/web/bridge/contract"

// SetAgentTransport picks how a host agent and a project child are run: "socket"
// serves ACP on a unix socket of its own, so the agent outlives a daemon re-exec,
// and "pipe" keeps the stdio pipes of before (fast restart, R1 decision 9).
//
// It is a setting rather than a constructor argument because NewFleet's signature
// is already long and because a fleet that never starts a host child — a test
// double, a registry-only run — has nothing to decide.
//
// Any value other than "pipe" means "socket", which is the default: a daemon
// that cannot read its config must still get the behaviour the release intends.
func (f *Fleet) SetAgentTransport(mode string) { f.agentTransport = mode }

// socketServed reports whether this fleet runs host agents and project children
// on the socket transport.
//
// Two things turn it off: the "pipe" setting, and a platform where the kernel
// cannot name the peer's process, without which a reattach could not tell its own
// agent from a stranger that bound the same path. Both fall back to pipes, which
// is exactly what the release did before (R1 decision 9).
func (f *Fleet) socketServed() bool {
	if f == nil || f.stateDir == "" || !peerPIDSupported {
		return false
	}
	return f.agentTransport != agentTransportPipe
}

// agentTransportPipe is the setting's "pipe" value. It is a literal because
// everything under web/ is standard-library only and so may not import the
// config package that declares it; the config-side test pins the name.
const agentTransportPipe = "pipe"

// socketOptions is the SocketServeOptions for one key — an agent ID or a project
// root — or nil when this fleet is not socket-serving.
func (f *Fleet) socketOptions(key string) *SocketServeOptions {
	if !f.socketServed() {
		return nil
	}
	return &SocketServeOptions{
		StateDir: f.stateDir,
		Key:      key,
		Version:  f.buildVersion,
		// The agent runs this daemon's own marshal binary, and a pair is one
		// build: the level it speaks is this daemon's level. Recording it lets a
		// later daemon decide a hand-over without running that build again
		// (fast restart, R3); a reattach refreshes it from the process itself,
		// which is what makes an agent left on an older build honest.
		ControlLevel: contract.ControlProtocolLevel,
	}
}
