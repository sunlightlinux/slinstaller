package controller

import (
	"slices"
	"strings"

	"github.com/sunlightlinux/slinstaller/pkg/grub"
	"github.com/sunlightlinux/slinstaller/pkg/storage"
)

// keepBootable makes sure the firmware has a way to the installed loader
// after grub-install registered it. Some firmware does not take what
// efibootmgr writes (its variable store full or write-protected), and
// with no entry and no loader at the removable-media path the disk does
// not boot at all, although every command succeeded. An entry taken now
// and forgotten at the next start (a VM whose variables are not kept)
// reads as there and cannot be seen here: bootloader: removable is for
// such machines.
//
// When the firmware's list can be read and holds no entry of ours, the
// loader is also installed at the removable-media path (EFI/BOOT), which
// firmware starts by itself — but only on an ESP this install formatted:
// on a kept ESP that path may be another system's (Windows' own fallback),
// and it is not overwritten; that case is only warned about.
func (in *installer) keepBootable(esp string, g grub.Options) error {
	if g.NoNVRAM || g.Removable {
		return nil // no entry asked for, or the fallback is there already
	}
	list := efiBootList()
	if !strings.Contains(list, "BootOrder") && !strings.Contains(list, "BootCurrent") {
		return nil // efibootmgr could not read the firmware: nothing known
	}
	if len(efiEntriesLabelled(in.bootID())) > 0 {
		return nil
	}
	if !in.formattedHere(esp) {
		in.warnf("the firmware kept no boot entry %q, and the EFI System Partition is kept from before, so its removable-media path is left alone: choose \\EFI\\%s\\grubx64.efi in the firmware's boot menu, or set bootloader: removable",
			in.bootID(), in.bootID())
		return nil
	}
	in.warnf("the firmware kept no boot entry %q; the loader is installed at the removable-media path too, which the firmware starts by itself", in.bootID())
	g.Removable = true
	cmds, err := g.Commands()
	if err != nil {
		return err
	}
	// The removable install alone: the one grub-install that registers
	// nothing, without the menu again.
	for _, c := range cmds {
		if slices.Contains(c, "--removable") {
			return storage.RunCommands([][]string{c}, in.opts.Runner)
		}
	}
	return nil
}

// bootID is the loader's directory on the ESP and its firmware entry's
// label: the config's bootloader id, or grub.DefaultID.
func (in *installer) bootID() string {
	if b := in.cfg.Bootloader; b != nil && b.ID != "" {
		return b.ID
	}
	return grub.DefaultID
}

// formattedHere reports whether the filesystem mounted at mountpoint was
// made by this install, so nothing of another system can be on it.
func (in *installer) formattedHere(mountpoint string) bool {
	for _, p := range in.plan.Parts {
		if p.Mountpoint == mountpoint {
			return !p.Preserve
		}
	}
	return false
}
