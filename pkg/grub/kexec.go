package grub

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// KexecCommand returns the command that loads the installed system's kernel
// for kexec — the kernel, initramfs and command line of the default entry
// in the target's grub.cfg — so the machine can go straight into the new
// system without a trip through the firmware.
func KexecCommand(root string, subvols map[string]string) ([]string, error) {
	e, err := DefaultEntry(root, subvols)
	if err != nil {
		return nil, err
	}
	cmd := []string{"kexec", "-l", e.Kernel}
	if e.Initrd != "" {
		cmd = append(cmd, "--initrd="+e.Initrd)
	}
	return append(cmd, "--append="+e.Cmdline), nil
}

// Entry is what a boot menu entry of the target's grub.cfg loads, its
// files as paths in the mounted target.
type Entry struct {
	Kernel  string
	Initrd  string // the last initrd image (the initramfs); "" when none
	Cmdline string
}

// DefaultEntry reads the default entry of the target's grub.cfg: what the
// machine boots when nobody touches the menu. Its kernel and initramfs
// must be files in the target, or it is an error.
//
// The paths in grub.cfg are relative to the filesystem that holds /boot:
// "/boot/vmlinuz-…" when /boot is part of the root, "/vmlinuz-…" when it is
// a partition of its own. Both are looked for under the target.
//
// subvols maps each btrfs subvolume of the target ("@boot") to where it
// is mounted ("/boot"): GRUB names a file by its path in the filesystem,
// the subvolume first (/@boot/vmlinuz-…), and the file is under that
// mountpoint in the target.
func DefaultEntry(root string, subvols map[string]string) (Entry, error) {
	cfg := filepath.Join(root, "boot", "grub", "grub.cfg")
	data, err := os.ReadFile(cfg)
	if err != nil {
		return Entry{}, fmt.Errorf("grub: %w", err)
	}
	def := 0
	var entries [][]string // each menu entry's lines
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		switch {
		case f[0] == "set" && len(f) > 1 && strings.HasPrefix(f[1], "default="):
			// Only a plain number picks an entry here; a saved or named
			// default is left at the first.
			n := 0
			if _, err := fmt.Sscanf(strings.Trim(strings.TrimPrefix(f[1], "default="), `"'`), "%d", &n); err == nil {
				def = n
			}
		case f[0] == "menuentry":
			entries = append(entries, nil)
		case len(entries) > 0:
			entries[len(entries)-1] = append(entries[len(entries)-1], line)
		}
	}
	if len(entries) == 0 {
		return Entry{}, fmt.Errorf("grub: %s has no menu entry", cfg)
	}
	if def < 0 || def >= len(entries) {
		def = 0
	}
	find := func(rel string) (string, error) {
		candidates := []string{filepath.Join(root, rel), filepath.Join(root, "boot", rel)}
		// On a btrfs root mounted from a subvolume, GRUB names files by
		// their path in the filesystem (/@/boot/vmlinuz-…), the subvolume
		// first; the target is mounted from it, so the path is the rest.
		if parts := strings.SplitN(strings.TrimPrefix(rel, "/"), "/", 2); len(parts) == 2 {
			if mnt, ok := subvols[parts[0]]; ok {
				candidates = append(candidates, filepath.Join(root, mnt, parts[1]))
			}
			candidates = append(candidates, filepath.Join(root, parts[1]))
		}
		for _, p := range candidates {
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
				return p, nil
			}
		}
		return "", fmt.Errorf("grub: %s, named by %s, is not in the target", rel, cfg)
	}
	var kernel, initrd, cmdline string
	for _, line := range entries[def] {
		f := strings.Fields(line)
		switch {
		case len(f) >= 2 && (f[0] == "linux" || f[0] == "linuxefi") && kernel == "":
			if kernel, err = find(f[1]); err != nil {
				return Entry{}, err
			}
			cmdline = strings.Join(f[2:], " ")
		case len(f) >= 2 && (f[0] == "initrd" || f[0] == "initrdefi") && initrd == "":
			// The last image is the initramfs: GRUB lists early ones (CPU
			// microcode) before it, and kexec takes a single initrd —
			// given the microcode alone, the kernel had no root to mount.
			if initrd, err = find(f[len(f)-1]); err != nil {
				return Entry{}, err
			}
		}
	}
	if kernel == "" {
		return Entry{}, fmt.Errorf("grub: the default entry of %s loads no kernel", cfg)
	}
	return Entry{Kernel: kernel, Initrd: initrd, Cmdline: cmdline}, nil
}
