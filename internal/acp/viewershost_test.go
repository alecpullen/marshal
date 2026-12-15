package acp

import (
	"io"
	"log/slog"
	"testing"

	"marshal/internal/app"
	"marshal/internal/trust"
)

// TestViewerHostRunConfigKeepsTheHoldAndWake pins the shape a viewer-serving host
// keeps when it is not a container (fast restart, R1): the hold methods, the
// trust root it answers for and its own detached wake resume, which every
// `--viewers` host had before host agents moved onto a control socket. Only a
// project child additionally keeps a start record.
//
// Narrowing those four to project children silently took them from a fleet
// agent's own child, which is socket-served and unmarked — a behaviour change
// nothing asked for.
func TestViewerHostRunConfigKeepsTheHoldAndWake(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	home := t.TempDir()
	store := trust.NewStore(t.TempDir())
	hosts := app.NewHosts()

	host := viewerHostRunConfig(log, home, store, hosts, false)
	if host.hold == nil {
		t.Error("a viewer-serving host has no project hold, want the pinned hold it always had")
	}
	if host.projectRoot == "" {
		t.Error("a viewer-serving host answers no project/trust, want its own directory")
	}
	if host.dataDir == "" {
		t.Error("a viewer-serving host names no data dir for its trust store")
	}
	if !host.resumeDetached {
		t.Error("a viewer-serving host does not resume its own detached wakes")
	}
	if host.record != nil {
		t.Error("a non-project viewer-serving host keeps a start record, want none")
	}

	child := viewerHostRunConfig(log, home, store, hosts, true)
	if child.record == nil {
		t.Error("a project child keeps no start record")
	}
	if child.hold == nil || child.projectRoot == "" || child.dataDir == "" || !child.resumeDetached {
		t.Error("a project child lost part of the shape every viewer-serving host keeps")
	}
}
