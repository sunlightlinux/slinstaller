package tui

import (
	"os"
	"path/filepath"
	"testing"
)

// The tests must not follow the machine they run on: a developer's host
// running NetworkManager would turn networkManager on in every config the
// tests build. They start with no NetworkManager; the test below sets one.
func init() {
	liveNMRunDir = "/nonexistent/NetworkManager"
	liveDesktopBin = "/nonexistent/plasmashell"
}

func TestLiveRunsNetworkManager(t *testing.T) {
	old := liveNMRunDir
	defer func() { liveNMRunDir = old }()

	liveNMRunDir = filepath.Join(t.TempDir(), "NetworkManager")
	if liveRunsNetworkManager() {
		t.Error("NetworkManager seen with no run directory")
	}
	if err := os.WriteFile(liveNMRunDir, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if liveRunsNetworkManager() {
		t.Error("a file taken for NetworkManager's run directory")
	}
	os.Remove(liveNMRunDir)
	if err := os.Mkdir(liveNMRunDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if !liveRunsNetworkManager() {
		t.Error("NetworkManager's run directory not seen")
	}
}

// On a live system running NetworkManager the config hands the installed
// system NetworkManager, unless an interface was given a static address:
// that one is dhcpcd's, and NetworkManager would leave it unconfigured.
func TestBuildConfigNetworkManager(t *testing.T) {
	old := liveNMRunDir
	defer func() { liveNMRunDir = old }()

	m := readyModel()
	cfg, err := m.buildConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.NetworkManager {
		t.Error("networkManager set with no NetworkManager on the live system")
	}

	liveNMRunDir = t.TempDir()
	if cfg, _ = m.buildConfig(); !cfg.NetworkManager {
		t.Error("networkManager not set with NetworkManager on the live system")
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("the config refused: %v", err)
	}

	m.netIfaces = []netIfaceEntry{{Name: "eth0", Static: true, Addr: "192.168.1.20/24", Gateway: "192.168.1.1"}}
	if cfg, _ = m.buildConfig(); cfg.NetworkManager || len(cfg.NetworkInterfaces) != 1 {
		t.Errorf("static interface: networkManager=%v interfaces=%d", cfg.NetworkManager, len(cfg.NetworkInterfaces))
	}
}
