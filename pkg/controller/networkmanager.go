package controller

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/sunlightlinux/slinstaller/pkg/system"
)

// nmConnectionsDir is where NetworkManager keeps its connection profiles,
// Wi-Fi passwords included, on the live system and on the target alike.
const nmConnectionsDir = "/etc/NetworkManager/system-connections"

// liveNMConnections is the live system's profile directory, copied into
// the target's nmConnectionsDir; tests point it elsewhere.
var liveNMConnections = nmConnectionsDir

// dhcpcdOff is the override that keeps the target's dhcpcd from starting.
// dhcpcd's package enables it through /usr/lib/slinit.d/boot.d, which
// `slinitctl disable` cannot undo; a service of the same name in
// /etc/slinit.d wins over the package's, and an internal one runs nothing.
const dhcpcdOff = `# Written by slinstaller: NetworkManager configures the network on this
# system, and it and dhcpcd must not both run on one interface. To go
# back to dhcpcd, delete this file, then:
#   slinitctl disable NetworkManager
#   slinitctl reload dhcpcd && slinitctl start dhcpcd
type = internal
`

// networkManager makes NetworkManager the target's network: it carries
// the live system's connection profiles over, so a laptop installed over
// Wi-Fi comes up on that Wi-Fi, enables NetworkManager and keeps dhcpcd
// from starting beside it. It is for a slinit target; the package itself
// is added to the install by the command.
func (in *installer) networkManager() error {
	root := in.opts.Root
	if fi, err := os.Lstat(liveNMConnections); err == nil && fi.IsDir() {
		// The profiles hold the Wi-Fi passwords: copyPath keeps their
		// modes (0600, root's), and the directory's (0700).
		dst, err := system.TargetPath(root, nmConnectionsDir)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("networkManager: mkdir %s: %w", filepath.Dir(dst), err)
		}
		if err := copyPath(root, liveNMConnections, dst, fi); err != nil {
			return fmt.Errorf("networkManager: copy %s: %w", liveNMConnections, err)
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("networkManager: stat %s: %w", liveNMConnections, err)
	}

	if err := system.EnableSlinitService(root, "NetworkManager"); errors.Is(err, fs.ErrNotExist) {
		// The target has no NetworkManager service: dhcpcd is left as it
		// is, or the system would boot with no network at all.
		in.warnf("the target has no NetworkManager service; dhcpcd is kept")
		return nil
	} else if err != nil {
		return err
	}

	// Only a target with a dhcpcd service has one to turn off.
	for _, dir := range []string{"/etc/slinit.d", system.SlinitServicesDir} {
		path, err := system.TargetPath(root, filepath.Join(dir, "dhcpcd"))
		if err != nil {
			return err
		}
		if _, err := os.Stat(path); err == nil {
			return writeTargetFile(root, "etc/slinit.d/dhcpcd", []byte(dhcpcdOff), 0o644)
		}
	}
	return nil
}
