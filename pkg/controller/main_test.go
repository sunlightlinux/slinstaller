package controller

import (
	"os"
	"testing"
)

// TestMain keeps the tests off the machine's firmware: efiBootList ran
// the host's efibootmgr, so a test's outcome hung on the boot entries of
// whatever machine ran it. By default the firmware lists an entry of
// ours, as after a grub-install it kept; a test that needs another list
// sets its own.
func TestMain(m *testing.M) {
	efiBootList = func() string {
		return "BootCurrent: 0001\nBootOrder: 0001\nBoot0001* Sunlight\tHD(1,GPT,...)/File(\\EFI\\Sunlight\\grubx64.efi)\n"
	}
	os.Exit(m.Run())
}
