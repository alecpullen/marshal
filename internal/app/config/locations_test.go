package config

import (
	"path/filepath"
	"testing"
)

func TestUserDirHonoursMarshalConfigDir(t *testing.T) {
	t.Setenv("MARSHAL_CONFIG_DIR", "/custom/cfg")
	if got := UserDir("/home/u"); got != "/custom/cfg" {
		t.Errorf("UserDir = %q", got)
	}
}

func TestUserDirHonoursXDGConfigHome(t *testing.T) {
	t.Setenv("MARSHAL_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "/xdg/cfg")
	if got := UserDir("/home/u"); got != filepath.Join("/xdg/cfg", "marshal") {
		t.Errorf("UserDir = %q", got)
	}
}

func TestUserDirFallsBackToHome(t *testing.T) {
	t.Setenv("MARSHAL_CONFIG_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	if got := UserDir("/home/u"); got != "/home/u/.config/marshal" {
		t.Errorf("UserDir = %q", got)
	}
}

func TestDataDirHonoursMarshalDataDir(t *testing.T) {
	t.Setenv("MARSHAL_DATA_DIR", "/custom/data")
	if got := DataDir("/home/u"); got != "/custom/data" {
		t.Errorf("DataDir = %q", got)
	}
}

func TestDataDirHonoursXDGDataHome(t *testing.T) {
	t.Setenv("MARSHAL_DATA_DIR", "")
	t.Setenv("XDG_DATA_HOME", "/xdg/data")
	if got := DataDir("/home/u"); got != filepath.Join("/xdg/data", "marshal") {
		t.Errorf("DataDir = %q", got)
	}
}

func TestDataDirFallsBackToHome(t *testing.T) {
	t.Setenv("MARSHAL_DATA_DIR", "")
	t.Setenv("XDG_DATA_HOME", "")
	if got := DataDir("/home/u"); got != "/home/u/.local/share/marshal" {
		t.Errorf("DataDir = %q", got)
	}
}

func TestDaemonDirIsUnderTheDataDir(t *testing.T) {
	t.Setenv("MARSHAL_DATA_DIR", "/custom/data")
	if got := DaemonDir("/home/u"); got != "/custom/data/daemon" {
		t.Errorf("DaemonDir = %q", got)
	}
	if got := DaemonSocketPath("/home/u"); got != "/custom/data/daemon/marshal.sock" {
		t.Errorf("DaemonSocketPath = %q", got)
	}
}

func TestPreferenceLedgerPathIsUnderTheDataDir(t *testing.T) {
	t.Setenv("MARSHAL_DATA_DIR", "/custom/data")
	if got := PreferenceLedgerPath("/home/u"); got != "/custom/data/preferences/ledger.db" {
		t.Errorf("PreferenceLedgerPath = %q", got)
	}
	t.Setenv("MARSHAL_DATA_DIR", "")
	t.Setenv("XDG_DATA_HOME", "/xdg/data")
	if got := PreferenceLedgerPath("/home/u"); got != filepath.Join("/xdg/data", "marshal", "preferences", "ledger.db") {
		t.Errorf("PreferenceLedgerPath = %q", got)
	}
	t.Setenv("XDG_DATA_HOME", "")
	if got := PreferenceLedgerPath("/home/u"); got != "/home/u/.local/share/marshal/preferences/ledger.db" {
		t.Errorf("PreferenceLedgerPath = %q", got)
	}
}

func TestDaemonDirFollowsXDGDataHome(t *testing.T) {
	t.Setenv("MARSHAL_DATA_DIR", "")
	t.Setenv("XDG_DATA_HOME", "/xdg/data")
	if got := DaemonDir("/home/u"); got != filepath.Join("/xdg/data", "marshal", "daemon") {
		t.Errorf("DaemonDir = %q", got)
	}
	if got := DaemonSocketPath("/home/u"); got != filepath.Join("/xdg/data", "marshal", "daemon", "marshal.sock") {
		t.Errorf("DaemonSocketPath = %q", got)
	}
}

func TestDaemonDirFallsBackToHome(t *testing.T) {
	t.Setenv("MARSHAL_DATA_DIR", "")
	t.Setenv("XDG_DATA_HOME", "")
	if got := DaemonDir("/home/u"); got != "/home/u/.local/share/marshal/daemon" {
		t.Errorf("DaemonDir = %q", got)
	}
	if got := DaemonSocketPath("/home/u"); got != "/home/u/.local/share/marshal/daemon/marshal.sock" {
		t.Errorf("DaemonSocketPath = %q", got)
	}
}
