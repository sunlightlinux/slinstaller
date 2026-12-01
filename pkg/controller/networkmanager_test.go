package controller

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sunlightlinux/slinstaller/pkg/system"
)

// nmTarget is a staged slinit install with networkManager set, the named
// packaged services in the target, and a live profile directory holding
// one Wi-Fi network.
func nmTarget(t *testing.T, services ...string) (*installer, *bytes.Buffer) {
	t.Helper()
	saved := liveNMConnections
	t.Cleanup(func() { liveNMConnections = saved })
	live := filepath.Join(t.TempDir(), "system-connections")
	if err := os.Mkdir(live, 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(live, "home.nmconnection"), []byte("[wifi-security]\npsk=secret\n"), 0o600)
	liveNMConnections = live

	cfg := twoPartConfig()
	cfg.NetworkManager = true
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	dir := mkTarget(t, in, strings.TrimPrefix(system.SlinitServicesDir, "/"))
	for _, s := range append([]string{"boot"}, services...) {
		os.WriteFile(filepath.Join(dir, s), []byte("type = internal\n"), 0o644)
	}
	var log bytes.Buffer
	in.opts.Log = &log
	return in, &log
}

func TestNetworkManagerReplacesDhcpcd(t *testing.T) {
	in, _ := nmTarget(t, "NetworkManager", "dhcpcd", "sshd")
	if err := in.network(); err != nil {
		t.Fatal(err)
	}
	root := in.opts.Root

	// The Wi-Fi profile, password and all, keeps its private modes.
	prof := filepath.Join(root, nmConnectionsDir, "home.nmconnection")
	if got := readTarget(t, in, nmConnectionsDir, "home.nmconnection"); !strings.Contains(got, "psk=secret") {
		t.Errorf("profile = %q", got)
	}
	if fi, err := os.Stat(prof); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("profile mode: %v %v", fi, err)
	}
	if fi, err := os.Stat(filepath.Dir(prof)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("profile directory mode: %v %v", fi, err)
	}

	if dst, err := os.Readlink(filepath.Join(root, "etc/slinit.d/boot.d/NetworkManager")); err != nil || dst != "/usr/lib/slinit.d/NetworkManager" {
		t.Errorf("NetworkManager not enabled: %q %v", dst, err)
	}
	if got := readTarget(t, in, "etc/slinit.d/dhcpcd"); !strings.Contains(got, "type = internal") {
		t.Errorf("dhcpcd not turned off:\n%s", got)
	}
}

// With no NetworkManager service in the target, turning dhcpcd off would
// leave the system with no network: it is kept, with a warning.
func TestNetworkManagerMissingKeepsDhcpcd(t *testing.T) {
	in, log := nmTarget(t, "dhcpcd")
	if err := in.network(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(in.opts.Root, "etc/slinit.d/dhcpcd")); err == nil {
		t.Error("dhcpcd turned off with no NetworkManager to replace it")
	}
	if !strings.Contains(log.String(), "no NetworkManager service; dhcpcd is kept") {
		t.Errorf("log = %q", log.String())
	}
}

// A target without dhcpcd gets no dhcpcd file, and a live system with no
// profiles is not a failure.
func TestNetworkManagerWithoutDhcpcdOrProfiles(t *testing.T) {
	in, _ := nmTarget(t, "NetworkManager")
	liveNMConnections = filepath.Join(t.TempDir(), "absent")
	if err := in.network(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(in.opts.Root, "etc/slinit.d/dhcpcd")); err == nil {
		t.Error("a dhcpcd override written for a target with no dhcpcd")
	}
	if _, err := os.Stat(filepath.Join(in.opts.Root, nmConnectionsDir)); err == nil {
		t.Error("a profile directory made from nothing")
	}
}

// networkManager is set up for slinit only; a runit target keeps dhcpcd
// and says so.
func TestNetworkManagerOnRunitTarget(t *testing.T) {
	cfg := twoPartConfig()
	cfg.NetworkManager = true
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	var log bytes.Buffer
	in.opts.Log = &log
	in.network() // runit's dhcpcd service is not in this bare target
	if !strings.Contains(log.String(), "does not boot slinit; networkManager is not set up") {
		t.Errorf("log = %q", log.String())
	}
}

// A profile directory that cannot be read fails the stage rather than
// installing a system that silently lost its Wi-Fi.
func TestNetworkManagerUnreadableProfiles(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a 0000 directory")
	}
	in, _ := nmTarget(t, "NetworkManager", "dhcpcd")
	os.Chmod(liveNMConnections, 0o000)
	defer os.Chmod(liveNMConnections, 0o700)
	if err := in.network(); err == nil || !strings.Contains(err.Error(), "networkManager: copy") {
		t.Errorf("err = %v", err)
	}
}
