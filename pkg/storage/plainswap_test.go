package storage

import (
	"strings"
	"testing"
)

func TestPlainSwaps(t *testing.T) {
	esp := Partition{Device: "/dev/sda1", Filesystem: "vfat", Mountpoint: "/boot"}
	for _, tc := range []struct {
		name  string
		parts []Partition
		want  string
	}{
		{"plain root, plain swap", []Partition{esp,
			{Device: "/dev/sda2", Filesystem: "swap"},
			{Device: "/dev/sda3", Filesystem: "ext4", Mountpoint: "/"}}, ""},
		{"encrypted root, plain swap", []Partition{esp,
			{Device: "/dev/sda2", Filesystem: "swap"},
			{Device: "/dev/sda3", Filesystem: "ext4", Mountpoint: "/", Encrypted: true, MapName: "cryptroot"}}, "/dev/sda2"},
		{"encrypted root, encrypted swap", []Partition{esp,
			{Device: "/dev/sda2", Filesystem: "swap", Encrypted: true, MapName: "cryptswap"},
			{Device: "/dev/sda3", Filesystem: "ext4", Mountpoint: "/", Encrypted: true, MapName: "cryptroot"}}, ""},
		{"root and swap LVs on an encrypted group", []Partition{esp,
			{Device: "/dev/sda2", IsPV: true, VGName: "vg0", Encrypted: true, MapName: "cryptvg0"},
			{Filesystem: "swap", LV: true, VGName: "vg0", LVName: "swap"},
			{Filesystem: "ext4", Mountpoint: "/", LV: true, VGName: "vg0", LVName: "root"}}, ""},
		{"encrypted group root, plain swap partition beside it", []Partition{esp,
			{Device: "/dev/sda2", Filesystem: "swap"},
			{Device: "/dev/sda3", IsPV: true, VGName: "vg0", Encrypted: true, MapName: "cryptvg0"},
			{Filesystem: "ext4", Mountpoint: "/", LV: true, VGName: "vg0", LVName: "root"}}, "/dev/sda2"},
		{"encrypted root, swap LV on a plain group", []Partition{esp,
			{Device: "/dev/sda2", IsPV: true, VGName: "vg1"},
			{Filesystem: "swap", LV: true, VGName: "vg1", LVName: "swap"},
			{Device: "/dev/sda3", Filesystem: "ext4", Mountpoint: "/", Encrypted: true, MapName: "cryptroot"}}, "/dev/vg1/swap"},
		{"root on an encrypted group, swap LV on a plain one", []Partition{esp,
			{Device: "/dev/sda2", IsPV: true, VGName: "vg0", Encrypted: true, MapName: "cryptvg0"},
			{Device: "/dev/sda3", IsPV: true, VGName: "vg1"},
			{Filesystem: "swap", LV: true, VGName: "vg1", LVName: "swap"},
			{Filesystem: "ext4", Mountpoint: "/", LV: true, VGName: "vg0", LVName: "root"}}, "/dev/vg1/swap"},
		{"encrypted root array, plain swap array", []Partition{esp,
			{Device: "/dev/sda2", IsRaidMember: true, RaidName: "md1"},
			{Filesystem: "swap", Raid: true, RaidName: "md1"},
			{Filesystem: "ext4", Mountpoint: "/", Raid: true, RaidName: "md0", Encrypted: true, MapName: "cryptroot"}}, "/dev/md1"},
	} {
		pl := &Plan{Parts: tc.parts}
		if got := strings.Join(pl.PlainSwaps(), " "); got != tc.want {
			t.Errorf("%s: PlainSwaps = %q, want %q", tc.name, got, tc.want)
		}
	}
}
