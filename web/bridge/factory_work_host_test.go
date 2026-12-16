package bridge

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestJournalWithoutHostReadsLocal pins design H2 decision 4: a worker
// journalled before FactoryWorker.Host existed has no host and reads as the
// local host, while its record replays byte-identical. A worker that names a
// host keeps it on the wire.
func TestJournalWithoutHostReadsLocal(t *testing.T) {
	legacy := `{"agentId":"a1","sessionId":"s1","role":"implementer","spawnEffectId":"spawn-1","parked":false}`
	var worker FactoryWorker
	if err := json.Unmarshal([]byte(legacy), &worker); err != nil {
		t.Fatalf("decode a legacy worker: %v", err)
	}
	if worker.Host != "" {
		t.Fatalf("a legacy worker decoded host %q, want none", worker.Host)
	}
	if got := factoryWorkerHost(worker); got != factoryHostLocal {
		t.Fatalf("a legacy worker reads host %q, want %q", got, factoryHostLocal)
	}
	raw, err := json.Marshal(worker)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != legacy {
		t.Fatalf("a legacy worker replayed as %s, want %s", raw, legacy)
	}

	// The host on a worker is the one the seam resolves: a worker with no host
	// still reaches the local host, and one recorded on another host resolves
	// that host.
	local := &publishRecordingHost{}
	fx := &factoryEffects{hosts: map[string]factoryHost{factoryHostLocal: local}}
	host, err := fx.hostForWorker(FactoryItem{}, &worker)
	if err != nil || host != local {
		t.Fatalf("legacy worker host = %v, %v; want the local host", host, err)
	}
	peer := FactoryWorker{AgentID: "a2", SessionID: "s2", Role: "implementer", SpawnEffectID: "spawn-2", Host: "peer-a"}
	if got := factoryWorkerHost(peer); got != "peer-a" {
		t.Fatalf("a recorded worker reads host %q, want peer-a", got)
	}
	raw, err = json.Marshal(peer)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"host":"peer-a"`) {
		t.Fatalf("a recorded worker wrote %s, want its host on the wire", raw)
	}
	// The fake host is reached through the worker's own host id when it is
	// registered.
	peerHost := &publishRecordingHost{}
	fx.hosts["peer-a"] = peerHost
	fx.hosts[factoryHostLocal] = local
	host, err = fx.hostForWorker(FactoryItem{}, &peer)
	if err != nil || host != peerHost {
		t.Fatalf("recorded worker host = %v, %v; want the peer host", host, err)
	}
}

// TestFactoryWorkerHostResolutionUsesRecordedHost proves the seam selects the
// worker's own host rather than always the item's.
func TestFactoryWorkerHostResolutionUsesRecordedHost(t *testing.T) {
	peer := &publishRecordingHost{}
	fx := &factoryEffects{hosts: map[string]factoryHost{"peer-a": peer}}
	worker := FactoryWorker{AgentID: "a1", Host: "peer-a"}
	host, err := fx.hostForWorker(FactoryItem{HostID: factoryHostLocal}, &worker)
	if err != nil || host != peer {
		t.Fatalf("resolve peer host: %v", err)
	}
	// The item's local host still answers for a worker that names none.
	local := &publishRecordingHost{}
	fx.hosts = map[string]factoryHost{factoryHostLocal: local}
	host, err = fx.hostForWorker(FactoryItem{HostID: factoryHostLocal}, &FactoryWorker{})
	if err != nil || host != local {
		t.Fatalf("resolve local host: %v", err)
	}
}
