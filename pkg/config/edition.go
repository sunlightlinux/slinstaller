package config

import "slices"

// The editions an install can be: what the installed system is for, as a
// set of packages and services on top of the base system (sunlight-base,
// the bootloader, slpam), which every edition has.
const (
	EditionMinimalServer = "minimal-server"
	EditionServer        = "server"
	EditionKDEMinimal    = "kde-minimal"
)

// Edition is one of them. Title and Desc are what the installer shows.
type Edition struct {
	Name, Title, Desc string
	// Packages are installed on top of the base system.
	Packages []string
	// Services are slinit services enabled in the target, as the config's
	// services are.
	Services []string
	// UserGroups are groups the config's users join: what only their
	// members may use (bluez's D-Bus policy lets the bluetooth group talk
	// to bluetoothd; /dev/kvm is the kvm group's, and without it a user's
	// own virtual machines run emulated, many times slower).
	UserGroups []string
	// NetworkManager is the edition's network: networkManager is implied.
	NetworkManager bool
	// Desktop is a graphical edition: the installer sets up its display
	// manager's theme and the user's sound server.
	Desktop bool
}

// Editions, the default first.
var Editions = []Edition{
	{
		Name:  EditionMinimalServer,
		Title: "Sunlight Linux Minimal Server",
		Desc: "The base system alone: slinit, OpenSSH (enabled), chrony, cronie, " +
			"dhcpcd and wpa_supplicant, xbps and the core tools. The smallest install.",
	},
	{
		Name:  EditionServer,
		Title: "Sunlight Linux Server",
		Desc: "Minimal Server plus the tools a server is run with: editors, " +
			"monitoring and tracing, storage (LVM, RAID, LUKS, SMART, NVMe), " +
			"networking (nftables, tcpdump, mtr, DNS tools) and all firmware.",
		Packages: []string{
			// Shell and editing.
			"bash-completion", "bc", "jq", "nano", "vim", "tmux", "screen",
			"man-pages", "mdocml", "patch", "time", "unzip", "zip",
			// Fetching and syncing.
			"curl", "wget", "git", "rsync",
			// Watching and tracing the system.
			"htop", "lsof", "lshw", "psmisc", "strace", "sysstat", "numactl",
			"lm_sensors", "logrotate",
			// Storage.
			"cryptsetup", "lvm2", "mdadm", "parted", "gptfdisk", "exfatprogs",
			"ntfs-3g", "smartmontools", "nvme-cli", "hdparm",
			// Network.
			"nftables", "tcpdump", "mtr", "bind-utils",
			// Every NIC's and controller's firmware, not just the network's.
			"linux-firmware",
		},
	},
	{
		Name:  EditionKDEMinimal,
		Title: "Sunlight Linux Minimal KDE",
		Desc: "A Plasma desktop (Wayland) with SDDM, NetworkManager for wired " +
			"and Wi-Fi, Bluetooth, PipeWire sound, Firefox, Konsole, Dolphin, " +
			"an editor and viewers for images and PDFs, and all firmware.",
		Packages: []string{
			"plasma-desktop", "kwin", "sddm", "sddm-kcm", "breeze",
			"konsole", "dolphin", "kscreen", "powerdevil",
			"plasma-nm", "plasma-pa", "xdg-desktop-portal-kde", "polkit", "libei",
			// The KDE daemon. Void's kde-plasma meta pulls it in, but none of
			// the packages above depend on it, and without it its modules
			// never load: no volume keys (plasma-pa's audioshortcutsservice),
			// no Plasma Wi-Fi password prompt, no automount.
			"kf6-kded",
			// The SDDM greeter runs on X.
			"xorg-minimal", "xorg-fonts", "mesa-dri",
			"pipewire", "wireplumber", "alsa-pipewire",
			// Settings pages and small tools: About this System, the GTK
			// theme, disk health, the system monitor, screenshots,
			// archives and a text editor.
			"kinfocenter", "kde-gtk-config", "plasma-disks", "plasma-systemmonitor",
			"spectacle", "ark", "kwrite",
			// Viewers: images and PDFs.
			"gwenview", "okular",
			// A browser.
			"firefox",
			// Bluetooth, with Plasma's applet.
			"bluez", "bluedevil",
			// The power profiles (Performance, Balanced, Power Saver) of
			// Plasma's battery applet: without the daemon it shows none.
			"power-profiles-daemon",
			// The Wi-Fi regulatory database. Without it the kernel logs
			// "failed to load regulatory.db" and the card stays on the
			// world domain: fewer channels, lower power.
			"linux-firmware", "wireless-regdb",
			// The wallet's settings, its password among them.
			"kwalletmanager",
			// Kernel limits a desktop needs higher: memory mappings
			// (games under Wine), inotify watches (editors, file sync).
			"sunlight-desktop-sysctl",
			// Keeps the session responsive under heavy disk writes.
			// Its service is the user's to enable: it is not in Services.
			"io-tune",
		},
		Services:       []string{"polkitd", "sddm", "bluetoothd", "power-profiles-daemon"},
		UserGroups:     []string{"bluetooth", "kvm"},
		NetworkManager: true,
		Desktop:        true,
	},
}

// EditionNames are the editions' names, the default first.
func EditionNames() []string {
	out := make([]string, len(Editions))
	for i, e := range Editions {
		out[i] = e.Name
	}
	return out
}

// LookupEdition finds an edition by name; "" is the default.
func LookupEdition(name string) (Edition, bool) {
	if name == "" {
		return Editions[0], true
	}
	for _, e := range Editions {
		if e.Name == name {
			return e, true
		}
	}
	return Edition{}, false
}

// EditionInfo is the config's edition (the default for an unknown name,
// which Validate refuses).
func (c *Config) EditionInfo() Edition {
	e, ok := LookupEdition(c.Edition)
	if !ok {
		return Editions[0]
	}
	return e
}

// UsesNetworkManager reports whether the installed system's network is
// NetworkManager's: networkManager set, or an edition that brings it.
func (c *Config) UsesNetworkManager() bool {
	return c.NetworkManager || c.EditionInfo().NetworkManager
}

// AllServices are the services to enable: the edition's, then the
// config's own, each once.
func (c *Config) AllServices() []string {
	var out []string
	for _, s := range append(slices.Clone(c.EditionInfo().Services), c.Services...) {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}
