package controller

import (
	"bytes"
	"strings"
	"testing"

	"github.com/sunlightlinux/slinstaller/pkg/config"
)

// withBootList makes the firmware list list for the test's duration.
func withBootList(t *testing.T, list string) {
	t.Helper()
	saved := efiBootList
	t.Cleanup(func() { efiBootList = saved })
	efiBootList = func() string { return list }
}

const listWithoutOurs = "BootCurrent: 0000\nBootOrder: 0000\nBoot0000* UEFI QEMU HARDDISK\tPciRoot(0x0)\n"

// The firmware dropped the entry grub-install made: the loader goes to
// the removable-media path too, on the ESP this install formatted.
func TestBootloaderFallsBackWhenTheFirmwareKeptNoEntry(t *testing.T) {
	withBootList(t, listWithoutOurs)
	var r recorder
	var log bytes.Buffer
	in := stagedInstaller(t, twoPartConfig(), &r)
	in.opts.Log = &log
	mkTarget(t, in, "etc", "default")
	if err := in.bootloader(); err != nil {
		t.Fatal(err)
	}
	cmds := r.flat()
	if !strings.Contains(cmds, "grub-install --target=x86_64-efi --efi-directory=/boot --removable\n") {
		t.Errorf("no removable install:\n%s", cmds)
	}
	// After the menu was made, and only once.
	if strings.Count(cmds, "--removable") != 1 || strings.Index(cmds, "--removable") < strings.Index(cmds, "grub-mkconfig") {
		t.Errorf("removable install not once, after grub-mkconfig:\n%s", cmds)
	}
	if !strings.Contains(log.String(), `the firmware kept no boot entry "Sunlight"; the loader is installed at the removable-media path too`) {
		t.Errorf("log = %q", log.String())
	}
}

// On an ESP kept from before, the removable path may be another
// system's: it is not written, only warned about.
func TestBootloaderLeavesAKeptESPsFallbackAlone(t *testing.T) {
	withBootList(t, listWithoutOurs)
	var r recorder
	var log bytes.Buffer
	cfg := twoPartConfig()
	in := stagedInstaller(t, cfg, &r)
	for i := range in.plan.Parts {
		if in.plan.Parts[i].Mountpoint == "/boot" {
			in.plan.Parts[i].Preserve = true
		}
	}
	in.opts.Log = &log
	mkTarget(t, in, "etc", "default")
	if err := in.bootloader(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(r.flat(), "--removable") {
		t.Errorf("wrote the removable path of a kept ESP:\n%s", r.flat())
	}
	if !strings.Contains(log.String(), "is kept from before, so its removable-media path is left alone") {
		t.Errorf("log = %q", log.String())
	}
}

// A bootloader id of the config's own is used everywhere the loader is
// named: another Sunlight's entry is not taken for this install's, and
// verify looks for the loader where it was put.
func TestBootloaderID(t *testing.T) {
	withBootList(t, "BootOrder: 0002\nBoot0002* Sunlight\tHD(1,GPT,...)\n")
	var r recorder
	cfg := twoPartConfig()
	cfg.Bootloader = &config.Bootloader{ID: "Sunlight-test"}
	in := stagedInstaller(t, cfg, &r)
	mkTarget(t, in, "etc", "default")
	if err := in.bootloader(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.flat(), "--bootloader-id=Sunlight-test") || strings.Count(r.flat(), "--removable") != 1 {
		t.Errorf("grub-install:\n%s", r.flat())
	}

	in, _ = bootableTarget(t)
	in.cfg.Bootloader = cfg.Bootloader
	if err := in.verify(); err == nil || !strings.Contains(err.Error(), "EFI/Sunlight-test/grubx64.efi") {
		t.Errorf("verify without the loader at its id: %v", err)
	}
}

// Nothing is added when the entry is there, when the firmware list could
// not be read, when no entry was asked for, or when the removable copy is
// configured already (it is made once, by grub.Options.Commands).
func TestBootloaderNoFallbackNeeded(t *testing.T) {
	no := false
	for _, tc := range []struct {
		name string
		list string
		boot *config.Bootloader
		want int // --removable installs
	}{
		{"entry kept", "BootOrder: 0002\nBoot0002* Sunlight\tHD(1,GPT,...)\n", nil, 0},
		{"a label only like ours", "BootOrder: 0002\nBoot0002* Sunlight (sdb)\tHD(1,GPT,...)\n", nil, 1},
		{"list unreadable", "", nil, 0},
		{"no NVRAM", listWithoutOurs, &config.Bootloader{UpdateNVRAM: &no}, 0},
		{"removable configured", listWithoutOurs, &config.Bootloader{Removable: true}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withBootList(t, tc.list)
			var r recorder
			cfg := twoPartConfig()
			cfg.Bootloader = tc.boot
			in := stagedInstaller(t, cfg, &r)
			mkTarget(t, in, "etc", "default")
			if err := in.bootloader(); err != nil {
				t.Fatal(err)
			}
			if got := strings.Count(r.flat(), "--removable"); got != tc.want {
				t.Errorf("--removable installs = %d, want %d:\n%s", got, tc.want, r.flat())
			}
		})
	}
}
