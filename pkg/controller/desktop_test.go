package controller

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sunlightlinux/slinstaller/pkg/config"
)

// kdeTarget is a staged slinit install of the KDE edition whose target
// ships the packaged services and the sound files the edition links.
func kdeTarget(t *testing.T, soundFiles ...string) (*installer, *bytes.Buffer) {
	t.Helper()
	saved := liveNMConnections
	t.Cleanup(func() { liveNMConnections = saved })
	liveNMConnections = filepath.Join(t.TempDir(), "absent")

	cfg := twoPartConfig()
	cfg.Edition = config.EditionKDEMinimal
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	dir := mkTarget(t, in, "usr", "lib", "slinit.d")
	for _, s := range []string{"boot", "sshd", "dhcpcd", "NetworkManager", "polkitd", "sddm"} {
		os.WriteFile(filepath.Join(dir, s), []byte("type = internal\n"), 0o644)
	}
	for _, f := range soundFiles {
		p := filepath.Join(in.opts.Root, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x\n"), 0o644)
	}
	var log bytes.Buffer
	in.opts.Log = &log
	return in, &log
}

func allSoundFiles() []string {
	var out []string
	for _, l := range soundLinks {
		out = append(out, l.target)
	}
	return out
}

// The KDE edition: SDDM and polkit enabled, NetworkManager in place of
// dhcpcd, SDDM's Plasma theme and PipeWire set up for the user's session.
func TestKDEEditionTarget(t *testing.T) {
	in, _ := kdeTarget(t, allSoundFiles()...)
	if err := in.network(); err != nil {
		t.Fatal(err)
	}
	root := in.opts.Root
	for _, svc := range []string{"sddm", "polkitd", "NetworkManager", "sshd"} {
		if dst, err := os.Readlink(filepath.Join(root, "etc/slinit.d/boot.d", svc)); err != nil || dst != "/usr/lib/slinit.d/"+svc {
			t.Errorf("%s not enabled: %q %v", svc, dst, err)
		}
	}
	if got := readTarget(t, in, "etc/slinit.d/dhcpcd"); !strings.Contains(got, "type = internal") {
		t.Error("dhcpcd not turned off")
	}
	if got := readTarget(t, in, "etc/sddm.conf.d/10-sunlight.conf"); !strings.Contains(got, "Current=breeze") {
		t.Errorf("sddm theme = %q", got)
	}
	for _, l := range soundLinks {
		if dst, err := os.Readlink(filepath.Join(root, l.link)); err != nil || dst != l.target {
			t.Errorf("%s -> %q %v", l.link, dst, err)
		}
	}
}

// A sound file the target lacks is a warning and no dangling link; a link
// already there (the operator's) is kept.
func TestDesktopMissingAndExistingLinks(t *testing.T) {
	in, log := kdeTarget(t, soundLinks[0].target)
	own := filepath.Join(in.opts.Root, soundLinks[0].link)
	os.MkdirAll(filepath.Dir(own), 0o755)
	os.Symlink("/elsewhere", own)
	if err := in.desktop(); err != nil {
		t.Fatal(err)
	}
	if dst, _ := os.Readlink(own); dst != "/elsewhere" {
		t.Errorf("the operator's link replaced: %q", dst)
	}
	if _, err := os.Lstat(filepath.Join(in.opts.Root, soundLinks[2].link)); err == nil {
		t.Error("a link made to a file the target does not have")
	}
	if !strings.Contains(log.String(), "the target has no "+soundLinks[2].target) {
		t.Errorf("log = %q", log.String())
	}
}

// A server edition is no desktop: no theme, no sound links.
func TestServerEditionHasNoDesktop(t *testing.T) {
	in, _ := kdeTarget(t, allSoundFiles()...)
	in.cfg.Edition = config.EditionServer
	if err := in.network(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"etc/sddm.conf.d/10-sunlight.conf", "etc/slinit.d/boot.d/sddm", "etc/slinit.d/dhcpcd"} {
		if _, err := os.Lstat(filepath.Join(in.opts.Root, p)); err == nil {
			t.Errorf("%s made for a server", p)
		}
	}
}

// A runit target enables none of the edition's services, and says so.
func TestKDEEditionOnRunitTarget(t *testing.T) {
	cfg := twoPartConfig()
	cfg.Edition = config.EditionKDEMinimal
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	var log bytes.Buffer
	in.opts.Log = &log
	in.network()
	if !strings.Contains(log.String(), "services (polkitd, sddm) are not enabled") {
		t.Errorf("log = %q", log.String())
	}
}
