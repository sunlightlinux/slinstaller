package controller

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/sunlightlinux/slinstaller/pkg/system"
)

// sddmTheme makes SDDM's greeter Plasma's own: with no theme set it shows
// its bare built-in one.
const sddmTheme = `# Written by slinstaller: the Plasma look for the login screen.
[Theme]
Current=breeze
CursorTheme=breeze_cursors
`

// soundLinks set PipeWire up the way Void documents it: PipeWire starts in
// the user's session (its autostart entry) and starts WirePlumber, its
// session manager, and its PulseAudio server itself; ALSA programs go
// through it. Without WirePlumber PipeWire runs with no devices: no sound.
// Each is a link in the target to a file its package ships, made only when
// that file is there.
var soundLinks = []struct{ link, target string }{
	{"/etc/pipewire/pipewire.conf.d/10-wireplumber.conf", "/usr/share/examples/wireplumber/10-wireplumber.conf"},
	{"/etc/pipewire/pipewire.conf.d/20-pipewire-pulse.conf", "/usr/share/examples/pipewire/20-pipewire-pulse.conf"},
	{"/etc/xdg/autostart/pipewire.desktop", "/usr/share/applications/pipewire.desktop"},
	{"/etc/alsa/conf.d/50-pipewire.conf", "/usr/share/alsa/alsa.conf.d/50-pipewire.conf"},
	{"/etc/alsa/conf.d/99-pipewire-default.conf", "/usr/share/alsa/alsa.conf.d/99-pipewire-default.conf"},
}

// darkColors is the color scheme the dark default is made from, as the
// target's breeze package ships it.
const darkColors = "/usr/share/color-schemes/BreezeDark.colors"

// darkHead is the part of the system kdeglobals that names the dark look:
// Breeze Dark's look-and-feel package, its color scheme and its icons.
const darkHead = `# Written by slinstaller: Plasma's default look is Breeze Dark. A user's
# own choice (System Settings > Colors & Themes) is written to
# ~/.config/kdeglobals and wins over this file.
[General]
ColorScheme=BreezeDark

[Icons]
Theme=breeze-dark

[KDE]
LookAndFeelPackage=org.kde.breezedark.desktop
`

// gtkDark asks GTK programs for their dark variant.
const gtkDark = `# Written by slinstaller: GTK programs follow Plasma's dark default.
[Settings]
gtk-application-prefer-dark-theme=true
`

// darkKdeglobals is the system kdeglobals for a dark default: darkHead,
// then every group of the color scheme but its [General] (its name, in
// every language) and its [KDE] keys moved under darkHead's [KDE]. The
// scheme's name alone is not enough: KDE programs read the colors from
// the [Colors:*] groups, and with none they draw their built-in light
// colors under a dark window frame, white text on white.
func darkKdeglobals(scheme []byte) []byte {
	var kde, rest strings.Builder
	group := ""
	for _, line := range strings.Split(string(scheme), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "[") {
			group = line
			if group != "[General]" && group != "[KDE]" {
				rest.WriteString("\n" + line + "\n")
			}
			continue
		}
		switch {
		case strings.TrimSpace(line) == "", group == "[General]", group == "":
		case group == "[KDE]":
			kde.WriteString(line + "\n")
		default:
			rest.WriteString(line + "\n")
		}
	}
	return []byte(darkHead + kde.String() + rest.String())
}

// darkDefault makes Breeze Dark the system's default look, for every user
// who has not chosen another: kdeglobals in /etc/xdg (the system layer of
// KDE's config) and GTK's settings.ini. A file already there is the
// operator's and is kept.
func (in *installer) darkDefault() error {
	root := in.opts.Root
	exists := func(rel string) (bool, error) {
		p, err := system.TargetPath(root, rel)
		if err != nil {
			return false, err
		}
		if _, err := os.Lstat(p); err == nil {
			return true, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return false, fmt.Errorf("desktop: %w", err)
		}
		return false, nil
	}
	if ok, err := exists("etc/xdg/kdeglobals"); err != nil {
		return err
	} else if !ok {
		src, err := system.TargetPath(root, darkColors)
		if err != nil {
			return err
		}
		scheme, err := os.ReadFile(src)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			in.warnf("the target has no %s; Plasma keeps its light default", darkColors)
		case err != nil:
			return fmt.Errorf("desktop: %w", err)
		default:
			if err := writeTargetFile(root, "etc/xdg/kdeglobals", darkKdeglobals(scheme), 0o644); err != nil {
				return err
			}
		}
	}
	for _, rel := range []string{"etc/gtk-3.0/settings.ini", "etc/gtk-4.0/settings.ini"} {
		if ok, err := exists(rel); err != nil {
			return err
		} else if ok {
			continue
		}
		if err := writeTargetFile(root, rel, []byte(gtkDark), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// desktop finishes a desktop edition's target: SDDM's theme, the dark
// default look and the user's sound. Its display manager and polkit are
// enabled with the edition's services.
func (in *installer) desktop() error {
	root := in.opts.Root
	if err := writeTargetFile(root, "etc/sddm.conf.d/10-sunlight.conf", []byte(sddmTheme), 0o644); err != nil {
		return err
	}
	if err := in.darkDefault(); err != nil {
		return err
	}
	for _, l := range soundLinks {
		src, err := system.TargetPath(root, l.target)
		if err != nil {
			return err
		}
		if _, err := os.Stat(src); errors.Is(err, fs.ErrNotExist) {
			in.warnf("the target has no %s; %s is not linked", l.target, l.link)
			continue
		} else if err != nil {
			return fmt.Errorf("desktop: %w", err)
		}
		dst, err := system.TargetPath(root, l.link)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(dst); err == nil {
			continue // the operator's (or a package's) own, kept
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("desktop: %w", err)
		}
		if err := os.Symlink(l.target, dst); err != nil {
			return fmt.Errorf("desktop: %w", err)
		}
	}
	return nil
}
