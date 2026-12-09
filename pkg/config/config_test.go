package config

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sunlightlinux/slinstaller/pkg/storage"
	"gopkg.in/yaml.v3"
)

// These fixtures are real clr-installer config files, copied unchanged
// from its test suite. That they load and plan here is the compatibility
// claim, tested rather than asserted.

func TestParseSize(t *testing.T) {
	cases := map[string]uint64{
		"157286400":  157286400,                                         // byte count
		"2147483648": 2147483648,                                        // byte count
		"150M":       150 << 20,                                         // integer + unit
		"2G":         2 << 30,                                           // integer + unit
		"1.364G":     uint64(math.Round(1.364 * float64(int64(1)<<30))), // decimal + unit
		"512B":       512,
	}
	for in, want := range cases {
		got, err := parseSize(in)
		if err != nil {
			t.Errorf("parseSize(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("parseSize(%q) = %d, want %d", in, got, want)
		}
	}
	for _, bad := range []string{"", "abc", "12Q5", "-1G", "inf", "nan", "NaN", "Infinity", "1e30", "1e30M", "16777216T", "18446744073709551616"} {
		if _, err := parseSize(bad); err == nil {
			t.Errorf("parseSize(%q) = nil error, want failure", bad)
		}
	}
}

// clr-installer documents (scripts/InstallerYAMLSyntax.md) and parses
// (storage.ParseVolumeSize) a unit with a B or iB after it, and P, all
// powers of 1024: its own syntax example says "150MiB" and "2.6GiB". A
// clr config written that way was refused here.
func TestParseSizeClrUnits(t *testing.T) {
	cases := map[string]uint64{
		"150MiB": 150 << 20, "2.6GiB": uint64(math.Round(2.6 * (1 << 30))), "64MiB": 64 << 20,
		"1GB": 1 << 30, "512KB": 512 << 10, "512kib": 512 << 10, "2TB": 2 << 40, "1TiB": 1 << 40,
		"1P": 1 << 50, "1PB": 1 << 50, "1pib": 1 << 50, "10gb": 10 << 30,
	}
	for in, want := range cases {
		if got, err := parseSize(in); err != nil || got != want {
			t.Errorf("parseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	// A unit with no number before it ("B", "iB") is refused, not a panic:
	// with the B or iB taken off nothing was left to take a unit from.
	for _, bad := range []string{"1iB", "1Gi", "1GiBB", "GiB", "1BB", "1Bi", "B", "b", "iB", "ib", " B "} {
		if _, err := parseSize(bad); err == nil {
			t.Errorf("parseSize(%q) = nil error, want failure", bad)
		}
	}
	// The whole way: Validate and Plan take clr's syntax example's sizes.
	c := &Config{TargetMedia: []*Media{{Name: "sda", Type: "disk", Children: []*Media{
		{Name: "sda1", Type: "part", FsType: "vfat", Mountpoint: "/boot", Size: "150MiB"},
		{Name: "sda2", Type: "part", FsType: "swap", Size: "1GB"},
		{Name: "sda3", Type: "part", FsType: "ext4", Mountpoint: "/", Size: "2.6GiB"},
	}}}, SwapFileSize: "64MiB"}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	pl, err := c.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if pl.Parts[0].Size != "157286400" || pl.Parts[1].Size != "1073741824" {
		t.Errorf("sizes in the plan: %q %q", pl.Parts[0].Size, pl.Parts[1].Size)
	}
}

func TestPartNumber(t *testing.T) {
	cases := []struct {
		name string
		want int
	}{
		{"sda1", 1}, {"sda3", 3}, {"nvme0n1p2", 2}, {"mmcblk0p10", 10}, {"sda", 99},
	}
	for _, c := range cases {
		if got := partNumber(c.name, 99); got != c.want {
			t.Errorf("partNumber(%q) = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestLoadMinimalClrConfig(t *testing.T) {
	c, err := Load("testdata/valid-minimal.yaml")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// Fields beyond the disk still parse.
	if c.Keyboard != "us" || c.Language != "en_US.UTF-8" || c.Kernel != "kernel-native" {
		t.Errorf("identity fields = %q/%q/%q", c.Keyboard, c.Language, c.Kernel)
	}
	if len(c.Bundles) != 2 {
		t.Errorf("bundles = %v, want 2", c.Bundles)
	}

	plan, err := c.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if plan.Disk != "/dev/sda" || !plan.Wipe {
		t.Fatalf("plan disk/wipe = %q/%v", plan.Disk, plan.Wipe)
	}
	if len(plan.Parts) != 3 {
		t.Fatalf("got %d partitions, want 3", len(plan.Parts))
	}
	want := []struct {
		dev, fs, mnt string
	}{
		{"/dev/sda1", "vfat", "/boot"},
		{"/dev/sda2", "swap", ""},
		{"/dev/sda3", "ext4", "/"},
	}
	for i, w := range want {
		p := plan.Parts[i]
		if p.Device != w.dev || p.Filesystem != w.fs || p.Mountpoint != w.mnt {
			t.Errorf("part %d = %q/%q/%q, want %q/%q/%q",
				i, p.Device, p.Filesystem, p.Mountpoint, w.dev, w.fs, w.mnt)
		}
	}

	// The plan drives the storage layer we already have.
	cmds, err := plan.Commands()
	if err != nil {
		t.Fatalf("Commands: %v", err)
	}
	out := strings.Join([]string{}, "")
	for _, cmd := range cmds {
		out += strings.Join(cmd, " ") + "\n"
	}
	for _, line := range []string{
		"parted -s /dev/sda mklabel gpt",
		"mkfs.vfat", "mkswap /dev/sda2", "mkfs.ext4",
		"parted -s /dev/sda set 1 esp on",
	} {
		if !strings.Contains(out, line) {
			t.Errorf("command list missing %q\n%s", line, out)
		}
	}
}

func TestProbeFieldsIgnored(t *testing.T) {
	// real-example.yaml carries lsblk probe fields (model, majMin, ro,
	// rm, state) on every device. They must not break parsing.
	c, err := Load("testdata/real-example.yaml")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	plan, err := c.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if plan.Disk != "/dev/sdc" {
		t.Errorf("plan disk = %q, want /dev/sdc", plan.Disk)
	}
}

func TestLoadUsersAndNetwork(t *testing.T) {
	c, err := Load("testdata/user-sshkeys.yaml")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(c.Users) != 1 || c.Users[0].Login != "foobar" || len(c.Users[0].SSHKeys) != 2 {
		t.Errorf("users parsed wrong: %+v", c.Users)
	}

	n, err := Load("testdata/valid-network.yaml")
	if err != nil {
		t.Fatalf("Load network: %v", err)
	}
	if len(n.NetworkInterfaces) != 1 || n.NetworkInterfaces[0].Name != "enp57s0u1u2" {
		t.Fatalf("network parsed wrong: %+v", n.NetworkInterfaces)
	}
	if len(n.NetworkInterfaces[0].Addrs) != 2 {
		t.Errorf("addrs = %d, want 2", len(n.NetworkInterfaces[0].Addrs))
	}
}

func TestLoadHooks(t *testing.T) {
	c, err := Load("testdata/valid-with-pre-post-hooks.yaml")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(c.PreInstall) != 1 || c.PreInstall[0].Cmd == "" {
		t.Errorf("pre-install parsed wrong: %+v", c.PreInstall)
	}
	if len(c.PostInstall) != 2 || !c.PostInstall[1].Chroot {
		t.Errorf("post-install parsed wrong: %+v", c.PostInstall)
	}
}

func TestBasicFourPartitions(t *testing.T) {
	c, err := Load("testdata/basic-valid-descriptor.yaml")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	plan, err := c.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if len(plan.Parts) != 4 {
		t.Fatalf("got %d partitions, want 4", len(plan.Parts))
	}
	// 1.364G swap, resolved via the fractional-size path.
	if plan.Parts[1].Filesystem != "swap" {
		t.Errorf("part 2 fs = %q, want swap", plan.Parts[1].Filesystem)
	}
}

func TestPlanFillLastPartition(t *testing.T) {
	// Root with no size fills the disk → SizeRest → parted end 100%.
	c := &Config{TargetMedia: []*Media{{
		Name: "sda", Type: "disk",
		Children: []*Media{
			{Name: "sda1", Type: "part", FsType: "vfat", Mountpoint: "/boot", Size: "512M"},
			{Name: "sda2", Type: "part", FsType: "ext4", Mountpoint: "/"}, // no size = fill
		},
	}}}
	plan, err := c.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	cmds, _ := plan.Commands()
	out := ""
	for _, cmd := range cmds {
		out += strings.Join(cmd, " ") + "\n"
	}
	if !strings.Contains(out, "mkpart / 512MiB 100%") {
		t.Errorf("fill partition did not run to 100%%:\n%s", out)
	}
}

func TestPlanFillMustBeLast(t *testing.T) {
	c := &Config{TargetMedia: []*Media{{
		Name: "sda", Type: "disk",
		Children: []*Media{
			{Name: "sda1", Type: "part", FsType: "ext4", Mountpoint: "/", Size: "0"}, // fill, not last
			{Name: "sda2", Type: "part", FsType: "ext4", Mountpoint: "/home", Size: "5G"},
		},
	}}}
	if _, err := c.Plan(); err == nil {
		t.Fatal("fill partition not last should error")
	}
}

func TestPlanEncrypted(t *testing.T) {
	c := &Config{TargetMedia: []*Media{{
		Name: "sda", Type: "disk",
		Children: []*Media{
			{Name: "sda1", Type: "part", FsType: "vfat", Mountpoint: "/boot", Size: "512M"},
			{Name: "sda2", Type: "crypt", FsType: "ext4", Mountpoint: "/"}, // encrypted root
		},
	}}}
	plan, err := c.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	root := plan.Parts[1]
	if !root.Encrypted || root.MapName != "cryptroot" {
		t.Fatalf("root = %+v, want encrypted cryptroot", root)
	}
	if root.EffectiveDevice() != "/dev/mapper/cryptroot" {
		t.Errorf("EffectiveDevice = %q", root.EffectiveDevice())
	}
	// mkfs targets the mapper, not the raw partition.
	mkfs, _ := plan.MkfsCommands()
	flat := ""
	for _, c := range mkfs {
		for _, a := range c {
			flat += a + " "
		}
		flat += "\n"
	}
	if !strings.Contains(flat, "mkfs.ext4") || !strings.Contains(flat, "/dev/mapper/cryptroot") {
		t.Errorf("mkfs does not target the mapper:\n%s", flat)
	}
	if strings.Contains(flat, "/dev/sda2 ") {
		t.Errorf("mkfs targets the raw partition:\n%s", flat)
	}
}

func TestValidateCollectsProblems(t *testing.T) {
	c := &Config{
		Hostname:     "bad_host!",
		SwapFileSize: "notasize",
		TargetMedia: []*Media{{
			Name: "sda", Type: "disk",
			Children: []*Media{
				{Name: "sda1", Type: "crypt", FsType: "vfat", Mountpoint: "/boot"}, // encrypted ESP
				{Name: "sda2", Type: "part", FsType: "zfs", Mountpoint: "/"},       // unsupported fs
				{Name: "sda3", Type: "part", FsType: "ext4", Mountpoint: "/"},      // second root
				{Name: "sda4", Type: "part", FsType: "ext4", Mountpoint: "rel"},    // not absolute
			},
		}},
	}
	err := c.Validate()
	if err == nil {
		t.Fatal("Validate = nil, want problems")
	}
	msg := err.Error()
	for _, want := range []string{
		"EFI System Partition cannot be encrypted",
		`"zfs" is not supported`,
		"2 partitions mount /",
		"not absolute",
		"hostname",
		"swapFileSize",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error missing %q:\n%s", want, msg)
		}
	}
}

func TestValidateAcceptsMinimalClrConfig(t *testing.T) {
	// A clr config with no users / no hostname must still validate — we
	// stay compatible and do not require fields clr allows to be absent.
	c, err := Load("testdata/valid-minimal.yaml")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := c.Validate(); err != nil {
		t.Errorf("minimal clr config rejected: %v", err)
	}
}

func TestValidateUsers(t *testing.T) {
	c := &Config{
		Hostname: "ok",
		TargetMedia: []*Media{{
			Name: "sda", Type: "disk",
			Children: []*Media{
				{Name: "sda1", Type: "part", FsType: "vfat", Mountpoint: "/boot"},
				{Name: "sda2", Type: "part", FsType: "ext4", Mountpoint: "/"},
			},
		}},
		Users: []*User{
			{Login: "Bad Name", Password: "$6$a$b"},    // invalid login
			{Login: "joe", Password: "plaintext"},      // plaintext, not a hash
			{Login: "joe"},                             // duplicate login
			{Login: "ok", SSHKeys: []string{"ssh..."}}, // fine: ssh-key, no password
		},
	}
	err := c.Validate()
	if err == nil {
		t.Fatal("Validate = nil, want user problems")
	}
	msg := err.Error()
	for _, want := range []string{"valid Unix name", "crypt(3) hash", "used more than once"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q:\n%s", want, msg)
		}
	}
}

func TestValidateNetwork(t *testing.T) {
	base := func(ifaces []*Interface) *Config {
		return &Config{
			TargetMedia: []*Media{{
				Name: "sda", Type: "disk",
				Children: []*Media{
					{Name: "sda1", Type: "part", FsType: "vfat", Mountpoint: "/boot"},
					{Name: "sda2", Type: "part", FsType: "ext4", Mountpoint: "/"},
				},
			}},
			NetworkInterfaces: ifaces,
		}
	}

	// A static interface with a bad IP, a bad netmask and a bad gateway.
	err := base([]*Interface{{
		Name:    "eth0",
		Addrs:   []*Address{{IP: "nope", Netmask: "255.255.255.0"}, {IP: "10.0.0.5", Netmask: "junk"}},
		Gateway: "not-an-ip",
	}}).Validate()
	if err == nil {
		t.Fatal("Validate = nil, want network problems")
	}
	for _, want := range []string{"invalid IP", "invalid netmask", "gateway"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q:\n%s", want, err.Error())
		}
	}

	// A DHCP interface (dhcp:true) with no addresses is fine, and so is a
	// clean static one.
	if err := base([]*Interface{
		{Name: "eth0", DHCP: "true"},
		{Name: "eth1", Addrs: []*Address{{IP: "192.168.0.2", Netmask: "255.255.255.0"}}, Gateway: "192.168.0.1"},
	}).Validate(); err != nil {
		t.Errorf("valid interfaces rejected: %v", err)
	}
}

func TestPlanLVM(t *testing.T) {
	c := &Config{
		Hostname: "box",
		Users:    []*User{{Login: "me", Password: "$6$a$b", Admin: true}},
		TargetMedia: []*Media{{
			Name: "sda", Type: "disk",
			Children: []*Media{
				{Name: "sda1", Type: "part", FsType: "vfat", Mountpoint: "/boot", Size: "512M"},
				{Name: "sda2", Type: "lvm", Size: "rest", VolumeGroup: "vg0", Children: []*Media{
					{Name: "root", FsType: "ext4", Mountpoint: "/", Size: "30G"},
					{Name: "home", FsType: "ext4", Mountpoint: "/home"}, // fill
				}},
			},
		}},
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	plan, err := c.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	// ESP + PV + 2 LVs.
	if len(plan.Parts) != 4 {
		t.Fatalf("got %d parts, want 4", len(plan.Parts))
	}
	pv := plan.Parts[1]
	if !pv.IsPV || pv.VGName != "vg0" || pv.Device != "/dev/sda2" {
		t.Fatalf("PV = %+v", pv)
	}
	root := plan.Parts[2]
	if !root.LV || root.LVName != "root" || root.EffectiveDevice() != "/dev/vg0/root" {
		t.Fatalf("root LV = %+v", root)
	}
	if plan.Parts[3].Size != "rest" { // fill LV keeps SizeRest
		t.Errorf("home LV size = %q, want rest", plan.Parts[3].Size)
	}
}

func TestPlanEncryptedLVM(t *testing.T) {
	// LVM-on-LUKS: the lvm partition is encrypted, so its PV is a LUKS
	// container and pvcreate/mkfs target the mapper.
	c := &Config{
		Hostname: "box",
		Users:    []*User{{Login: "me", Password: "$6$a$b", Admin: true}},
		TargetMedia: []*Media{{
			Name: "vda", Type: "disk",
			Children: []*Media{
				{Name: "vda1", Type: "part", FsType: "vfat", Mountpoint: "/boot/efi", Size: "512M"},
				{Name: "vda2", Type: "lvm", Encrypted: true, Size: "rest", VolumeGroup: "vg0", Children: []*Media{
					{Name: "root", FsType: "ext4", Mountpoint: "/", Size: "20G"},
					{Name: "home", FsType: "xfs", Mountpoint: "/home"}, // fill
				}},
			},
		}},
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	plan, err := c.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	pv := plan.Parts[1]
	if !pv.IsPV || !pv.Encrypted {
		t.Fatalf("PV should be an encrypted physical volume: %+v", pv)
	}
	if pv.MapName != "cryptvg0" {
		t.Errorf("PV MapName = %q, want cryptvg0", pv.MapName)
	}
	// The PV's effective device (what pvcreate uses) is the LUKS mapper.
	if pv.EffectiveDevice() != "/dev/mapper/cryptvg0" {
		t.Errorf("PV EffectiveDevice = %q, want /dev/mapper/cryptvg0", pv.EffectiveDevice())
	}
	// The raw partition is still what gets luksFormat'd.
	if pv.Device != "/dev/vda2" {
		t.Errorf("PV Device = %q, want /dev/vda2", pv.Device)
	}
}

func raidConfig() *Config {
	return &Config{
		Hostname: "box",
		Users:    []*User{{Login: "me", Password: "$6$a$b", Admin: true}},
		TargetMedia: []*Media{
			{Name: "vda", Type: "disk", Children: []*Media{
				{Name: "vda1", Type: "part", FsType: "vfat", Mountpoint: "/boot/efi", Size: "512M"},
				{Name: "vda2", Type: "raid", Raid: "root", Size: "rest"},
			}},
			{Name: "vdb", Type: "disk", Children: []*Media{
				{Name: "vdb1", Type: "raid", Raid: "root", Size: "rest"},
			}},
		},
		Raid: []*RaidArray{{Name: "root", Level: "1", FsType: "ext4", Mountpoint: "/"}},
	}
}

func TestPlanRaid(t *testing.T) {
	c := raidConfig()
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	plan, err := c.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	// Both disks are partitioned, and the ESP disk (vda) is primary.
	if len(plan.Disks) != 2 || plan.Disk != "/dev/vda" {
		t.Fatalf("Disks=%v Disk=%q, want [vda vdb], /dev/vda", plan.Disks, plan.Disk)
	}

	var members, array *storage.Partition
	for i := range plan.Parts {
		p := &plan.Parts[i]
		if p.IsRaidMember && p.Device == "/dev/vdb1" {
			members = p
		}
		if p.Raid {
			array = p
		}
	}
	if members == nil || members.Disk != "/dev/vdb" {
		t.Errorf("vdb1 member not mapped to its disk: %+v", members)
	}
	if array == nil {
		t.Fatal("no RAID array pseudo-partition in the plan")
	}
	if array.RaidLevel != "1" || array.Mountpoint != "/" || array.Filesystem != "ext4" {
		t.Errorf("array = %+v", array)
	}
	if len(array.RaidMembers) != 2 || array.RaidMembers[0] != "/dev/vda2" || array.RaidMembers[1] != "/dev/vdb1" {
		t.Errorf("array members = %v, want [/dev/vda2 /dev/vdb1]", array.RaidMembers)
	}
	if array.EffectiveDevice() != "/dev/md/root" {
		t.Errorf("array device = %q", array.EffectiveDevice())
	}
}

func TestValidateRaid(t *testing.T) {
	// Unknown level, too few members, undeclared array, ESP on RAID.
	c := &Config{
		TargetMedia: []*Media{
			{Name: "vda", Type: "disk", Children: []*Media{
				{Name: "vda1", Type: "part", FsType: "vfat", Mountpoint: "/boot/efi", Size: "512M"},
				{Name: "vda2", Type: "raid", Raid: "root", Size: "rest"},  // only one member for raid1
				{Name: "vda3", Type: "raid", Raid: "stray", Size: "100M"}, // undeclared array
			}},
		},
		Raid: []*RaidArray{
			{Name: "root", Level: "9", FsType: "ext4", Mountpoint: "/"}, // bad level
		},
	}
	err := c.Validate()
	if err == nil {
		t.Fatal("Validate = nil, want RAID problems")
	}
	for _, want := range []string{
		"level \"9\" is not supported",
		"undeclared array \"stray\"",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q:\n%s", want, err.Error())
		}
	}

	// A valid raid1 across two disks passes.
	if err := raidConfig().Validate(); err != nil {
		t.Errorf("valid raid1 rejected: %v", err)
	}

	// raid1 with only one member fails on the member count.
	one := raidConfig()
	one.TargetMedia = one.TargetMedia[:1] // drop vdb, so root has one member
	if err := one.Validate(); err == nil || !strings.Contains(err.Error(), "at least 2 members") {
		t.Errorf("one-member raid1 should fail on member count, got: %v", err)
	}
}

func TestExpandAliases(t *testing.T) {
	cases := []struct {
		name      string
		file      string
		wantDisk  string
		wantPart1 string
	}{
		{"sata", "/dev/sda", "sda", "sda1"},
		{"nvme", "/dev/nvme0n1", "nvme0n1", "nvme0n1p1"},
		{"mmc", "/dev/mmcblk0", "mmcblk0", "mmcblk0p1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &Config{
				BlockDevices: []*StorageAlias{{Name: "bdev", File: tc.file}},
				TargetMedia: []*Media{{
					Name: "${bdev}", Type: "disk",
					Children: []*Media{
						{Name: "${bdev}1", Type: "part", FsType: "vfat", Mountpoint: "/boot", Size: "512M"},
						{Name: "${bdev}2", Type: "part", FsType: "ext4", Mountpoint: "/"},
					},
				}},
			}
			c.expandAliases()
			if got := c.TargetMedia[0].Name; got != tc.wantDisk {
				t.Errorf("disk name = %q, want %q", got, tc.wantDisk)
			}
			if got := c.TargetMedia[0].Children[0].Name; got != tc.wantPart1 {
				t.Errorf("part1 name = %q, want %q", got, tc.wantPart1)
			}
			// A plan should build device paths from the expanded names.
			plan, err := c.Plan()
			if err != nil {
				t.Fatalf("Plan: %v", err)
			}
			if plan.Disks[0] != "/dev/"+tc.wantDisk {
				t.Errorf("plan disk = %q, want /dev/%s", plan.Disks[0], tc.wantDisk)
			}
			if plan.Parts[0].Device != "/dev/"+tc.wantPart1 {
				t.Errorf("plan part1 device = %q, want /dev/%s", plan.Parts[0].Device, tc.wantPart1)
			}
		})
	}
}

func TestExpandAliasesDollarForm(t *testing.T) {
	// clr accepts the bare $name form as well as ${name}.
	c := &Config{
		BlockDevices: []*StorageAlias{{Name: "d", File: "/dev/vda"}},
		TargetMedia: []*Media{{
			Name: "$d", Type: "disk",
			Children: []*Media{{Name: "${d}1", Type: "part", FsType: "vfat", Mountpoint: "/boot"}},
		}},
	}
	c.expandAliases()
	if c.TargetMedia[0].Name != "vda" || c.TargetMedia[0].Children[0].Name != "vda1" {
		t.Errorf("dollar-form expansion wrong: disk=%q part=%q",
			c.TargetMedia[0].Name, c.TargetMedia[0].Children[0].Name)
	}
}

func TestKernelPackage(t *testing.T) {
	cases := map[string]string{
		"":               "",
		"kernel-native":  "linux",
		"kernel-kvm":     "linux",
		"kernel":         "linux",
		"kernel-lts":     "linux-lts",
		"kernel-lts2018": "linux-lts",
		"linux6.6":       "linux6.6", // already a package name: passed through
		// A package name with "lts" in it is still a package name; any
		// value containing "lts" used to become linux-lts.
		"linux-lts":     "linux-lts",
		"linux6.12-lts": "linux6.12-lts",
		"my-lts-kernel": "my-lts-kernel",
	}
	for in, want := range cases {
		c := &Config{Kernel: in}
		if got := c.KernelPackage(); got != want {
			t.Errorf("KernelPackage(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateMinimumSizes(t *testing.T) {
	// ESP too small, root too small, and a sub-MiB partition.
	c := &Config{
		Hostname: "box",
		Users:    []*User{{Login: "me", Password: "$6$a$b", Admin: true}},
		TargetMedia: []*Media{{
			Name: "sda", Type: "disk",
			Children: []*Media{
				{Name: "sda1", Type: "part", FsType: "vfat", Mountpoint: "/boot", Size: "10M"},
				{Name: "sda2", Type: "part", FsType: "ext4", Mountpoint: "/", Size: "500M"},
				{Name: "sda3", Type: "part", FsType: "ext4", Mountpoint: "/data", Size: "512K"},
			},
		}},
	}
	err := c.Validate()
	if err == nil {
		t.Fatal("expected size problems, got nil")
	}
	for _, want := range []string{"100 MB", "2 GB", "1 MiB"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in: %v", want, err)
		}
	}
	// skipValidationSize must silence exactly those.
	c.SkipValidationSize = true
	if err := c.Validate(); err != nil {
		t.Errorf("skipValidationSize should pass, got: %v", err)
	}
}

func TestValidateSkipAll(t *testing.T) {
	// A layout with no root and no ESP is invalid, but skipValidationAll
	// bypasses everything.
	c := &Config{
		SkipValidationAll: true,
		TargetMedia: []*Media{{
			Name: "sda", Type: "disk",
			Children: []*Media{{Name: "sda1", Type: "part", FsType: "ext4", Mountpoint: "/x", Size: "1G"}},
		}},
	}
	if err := c.Validate(); err != nil {
		t.Errorf("skipValidationAll should pass, got: %v", err)
	}
}

func TestPlanReuse(t *testing.T) {
	c := &Config{
		ReusePartitions: true,
		Hostname:        "box",
		Users:           []*User{{Login: "me", Password: "$6$a$b", Admin: true}},
		TargetMedia: []*Media{{
			Name: "sda", Type: "disk",
			Children: []*Media{
				{Name: "sda1", Type: "part", FsType: "vfat", Mountpoint: "/boot", Preserve: true},
				{Name: "sda2", Type: "part", FsType: "ext4", Mountpoint: "/"},
			},
		}},
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	plan, err := c.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if plan.Wipe {
		t.Error("reuse plan must not wipe")
	}
	if !plan.Parts[0].Preserve || plan.Parts[1].Preserve {
		t.Errorf("preserve flags wrong: %+v", plan.Parts)
	}
	// No parted commands; mkfs only for the non-preserved partition.
	if tc := plan.TableCommands(); len(tc) != 0 {
		t.Errorf("reuse emitted %d table commands, want 0: %v", len(tc), tc)
	}
	mkfs, _ := plan.MkfsCommands()
	if len(mkfs) != 1 {
		t.Fatalf("reuse mkfs = %d commands, want 1 (sda2 only)", len(mkfs))
	}
	if got := strings.Join(mkfs[0], " "); !strings.Contains(got, "/dev/sda2") {
		t.Errorf("mkfs should target sda2: %s", got)
	}
}

func TestValidateReuseRejectsNonPlain(t *testing.T) {
	c := &Config{
		ReusePartitions: true,
		Users:           []*User{{Login: "me", Password: "$6$a$b", Admin: true}},
		TargetMedia: []*Media{{
			Name: "sda", Type: "disk",
			Children: []*Media{
				{Name: "sda1", Type: "part", FsType: "vfat", Mountpoint: "/boot"},
				{Name: "sda2", Type: "crypt", FsType: "ext4", Mountpoint: "/"},
			},
		}},
	}
	err := c.Validate()
	if err == nil || !strings.Contains(err.Error(), "only plain partitions") {
		t.Fatalf("reuse+crypt should be rejected, got: %v", err)
	}
}

func TestSaveRoundTrip(t *testing.T) {
	c := &Config{
		Hostname: "box", Timezone: "UTC", Keyboard: "us",
		TargetMedia: []*Media{{
			Name: "sda", Type: "disk",
			Children: []*Media{
				{Name: "sda1", Type: "part", FsType: "vfat", Mountpoint: "/boot", Size: "512M"},
				{Name: "sda2", Type: "part", FsType: "ext4", Mountpoint: "/"},
			},
		}},
		Users: []*User{{Login: "me", Password: "$6$a$b", Admin: true}},
	}
	path := filepath.Join(t.TempDir(), "out.yaml")
	if err := Save(path, c); err != nil {
		t.Fatalf("Save: %v", err)
	}
	back, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := back.Validate(); err != nil {
		t.Fatalf("saved config does not validate: %v", err)
	}
	if back.Hostname != "box" || len(back.Users) != 1 || back.Users[0].Login != "me" {
		t.Errorf("round-trip lost data: %+v", back)
	}
}

// A clr config's label and options reach mkfs: the label with the flag
// each filesystem takes, cut to its limit, and the options after
// slinstaller's own, before the device.
func TestLabelAndOptionsReachMkfs(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.yaml")
	if err := os.WriteFile(path, []byte(`
targetMedia:
- name: sda
  type: disk
  children:
  - {name: sda1, type: part, fstype: vfat, mountpoint: /boot, size: 512M, label: SUNLIGHT_BOOT_ESP}
  - {name: sda2, type: part, fstype: ext4, mountpoint: /, size: 0, label: root, options: "-m 1 -O ^metadata_csum"}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := cfg.Plan()
	if err != nil {
		t.Fatal(err)
	}
	cmds, err := plan.Commands()
	if err != nil {
		t.Fatal(err)
	}
	flat := storage.FormatCommands(cmds)
	for _, want := range []string{
		"mkfs.vfat -n SUNLIGHT_BO -F32 /dev/sda1\n",
		"mkfs.ext4 -L root -v -F -b 4096 -m 1 -O ^metadata_csum /dev/sda2\n",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("missing %q in:\n%s", want, flat)
		}
	}
}

func TestValidLoginAndPassword(t *testing.T) {
	for login, ok := range map[string]bool{
		"ionut": true, "_svc": true, "a-b_c1": true,
		"": false, "Ionut": false, "1abc": false, "root": false, "wheel": false, "users": false,
		strings.Repeat("a", 31): true, strings.Repeat("a", 32): false,
	} {
		if err := ValidLogin(login); (err == nil) != ok {
			t.Errorf("ValidLogin(%q) = %v, want ok=%v", login, err, ok)
		}
	}
	for pw, ok := range map[string]bool{"1234567": false, "12345678": true, strings.Repeat("x", 255): true, strings.Repeat("x", 256): false} {
		if err := ValidPassword(pw); (err == nil) != ok {
			t.Errorf("ValidPassword(len %d) = %v, want ok=%v", len(pw), err, ok)
		}
	}
}

// An alias naming an image file (clr-installer's image install) is
// refused by name, not mistaken for a device.
func TestImageAliasRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(path, []byte(`
block-devices: [{name: release, file: release.img}]
targetMedia:
- name: ${release}
  type: disk
  children:
  - {name: "${release}1", type: part, fstype: vfat, mountpoint: /boot, size: 512M}
  - {name: "${release}2", type: part, fstype: ext4, mountpoint: /, size: 0}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "installing into an image is not supported") {
		t.Errorf("Validate = %v", err)
	}
}

// clr-installer keeps only the aliases targetMedia uses: one naming an
// image file that nothing refers to (a template's other target) does not
// make the config an image install, and was refused here as one.
func TestUnusedImageAliasIsNotRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(path, []byte(`
block-devices: [{name: img, file: release.img}, {name: disk, file: /dev/sda}]
targetMedia:
- name: ${disk}
  type: disk
  children:
  - {name: "${disk}1", type: part, fstype: vfat, mountpoint: /boot, size: 512M}
  - {name: "${disk}2", type: part, fstype: ext4, mountpoint: /, size: 0}
users: [{login: ion, admin: true, password: $6$s$h}]
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate = %v", err)
	}
	// Used by a partition of another disk, it is refused.
	cfg.TargetMedia[0].Children[1].Name = "release.img1"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "installing into an image is not supported") {
		t.Errorf("used by a partition: Validate = %v", err)
	}
}

// autoUpdate is on unless a config turns it off, as in clr-installer.
func TestAutoUpdatesDefaultsOn(t *testing.T) {
	off, on := false, true
	for _, c := range []struct {
		v    *bool
		want bool
	}{{nil, true}, {&on, true}, {&off, false}} {
		if got := (&Config{AutoUpdate: c.v}).AutoUpdates(); got != c.want {
			t.Errorf("AutoUpdate %v: AutoUpdates = %v, want %v", c.v, got, c.want)
		}
	}
}

// A clr-installer config's telemetry keys load and are ignored: Sunlight
// has no telemetry, and the config must still run.
func TestTelemetryKeysAreIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.yaml")
	if err := os.WriteFile(path, []byte(`
telemetry: true
telemetryURL: https://example.invalid/
telemetryTID: abc
telemetryPolicy: text
targetMedia:
- name: sda
  type: disk
  children:
  - {name: sda1, type: part, fstype: vfat, mountpoint: /boot, size: 512M}
  - {name: sda2, type: part, fstype: ext4, mountpoint: /, size: 0}
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.Plan(); err != nil {
		t.Errorf("Plan: %v", err)
	}
}

func TestValidPassphrase(t *testing.T) {
	for p, ok := range map[string]bool{
		"1234567": false, "12345678": true, strings.Repeat("x", 94): true, strings.Repeat("x", 95): false,
		"parolă12345": false, "with space ok": true, "tab\there1": false,
	} {
		if err := ValidPassphrase(p); (err == nil) != ok {
			t.Errorf("ValidPassphrase(%q) = %v, want ok=%v", p, err, ok)
		}
	}
}

func TestPlanSafeAlongside(t *testing.T) {
	c := &Config{
		ReusePartitions: true,
		Hostname:        "box",
		Users:           []*User{{Login: "me", Password: "$6$a$b", Admin: true}},
		TargetMedia: []*Media{{
			Name: "sda", Type: "disk",
			Children: []*Media{
				{Name: "sda1", Type: "part", FsType: "vfat", Mountpoint: "/boot/efi", Preserve: true},
				{Name: "sda3", Type: "part", FsType: "ext4", Mountpoint: "/", Create: true, Start: "20480M", Size: "25000M"},
			},
		}},
	}
	if err := c.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	plan, err := c.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if plan.Wipe {
		t.Error("Safe plan must not wipe")
	}
	var esp, root *storage.Partition
	for i := range plan.Parts {
		switch plan.Parts[i].Device {
		case "/dev/sda1":
			esp = &plan.Parts[i]
		case "/dev/sda3":
			root = &plan.Parts[i]
		}
	}
	if esp == nil || !esp.Preserve {
		t.Fatalf("ESP should be preserved: %+v", esp)
	}
	if root == nil || !root.Create || root.StartMiB != 20480 || root.EndMiB != 20480+25000 {
		t.Fatalf("root create/offsets wrong: %+v", root)
	}
	// TableCommands cut only the new root (no mklabel), mkfs only the root.
	flat := ""
	for _, cmd := range plan.TableCommands() {
		flat += strings.Join(cmd, " ") + "\n"
	}
	if strings.Contains(flat, "mklabel") || !strings.Contains(flat, "20480MiB 45480MiB") {
		t.Errorf("Safe table commands wrong:\n%s", flat)
	}
}

func TestConsoleLogLevelRoundTrip(t *testing.T) {
	// Absent in YAML -> nil.
	var c Config
	if err := yaml.Unmarshal([]byte("hostname: x\n"), &c); err != nil {
		t.Fatal(err)
	}
	if c.ConsoleLogLevel != nil {
		t.Errorf("absent console-log-level should be nil, got %v", *c.ConsoleLogLevel)
	}
	// Present -> parsed; marshals back under the same key.
	if err := yaml.Unmarshal([]byte("console-log-level: 3\n"), &c); err != nil {
		t.Fatal(err)
	}
	if c.ConsoleLogLevel == nil || *c.ConsoleLogLevel != 3 {
		t.Fatalf("console-log-level = %v", c.ConsoleLogLevel)
	}
	out, err := yaml.Marshal(&c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "console-log-level: 3") {
		t.Errorf("marshaled config missing console-log-level:\n%s", out)
	}
}

func TestKernelProfileRoundTrip(t *testing.T) {
	var c Config
	if err := yaml.Unmarshal([]byte("kernel-profile: Telco/RAN\n"), &c); err != nil {
		t.Fatal(err)
	}
	if c.KernelProfile != "Telco/RAN" {
		t.Fatalf("KernelProfile = %q", c.KernelProfile)
	}
	out, _ := yaml.Marshal(&c)
	if !strings.Contains(string(out), "kernel-profile: Telco/RAN") {
		t.Errorf("marshaled config missing kernel-profile:\n%s", out)
	}
	// Absent -> empty, omitted on marshal.
	var c2 Config
	yaml.Unmarshal([]byte("hostname: x\n"), &c2)
	if out, _ := yaml.Marshal(&c2); strings.Contains(string(out), "kernel-profile") {
		t.Errorf("empty kernel-profile should be omitted:\n%s", out)
	}
}

func TestValidateConsoleLogLevelRange(t *testing.T) {
	c, err := Load("testdata/valid-minimal.yaml")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	bad, ok := 9, 3
	c.ConsoleLogLevel = &bad
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "console-log-level") {
		t.Errorf("log level 9 accepted: %v", err)
	}
	c.ConsoleLogLevel = &ok
	if err := c.Validate(); err != nil {
		t.Errorf("log level 3 rejected: %v", err)
	}
}

func TestWeakSecret(t *testing.T) {
	for _, tc := range []struct {
		secret  string
		context []string
		weak    bool
	}{
		{"aaaaaaaa", nil, true},
		{"        ", nil, true},
		{"12345678", nil, true},
		{"87654321", nil, true},
		{"abcdefgh", nil, true},
		{"HGFEDCBA", nil, true},
		{"qwertyui", nil, true},
		{"poiuytre", nil, true},
		{"asdfghjk", nil, true},
		{"1234567890", nil, true},
		{"Password", nil, true},
		{"PASSWORD1", nil, true},
		{"iloveyou", nil, true},
		{"SunLight", nil, true},
		{"sunlight1", nil, true},
		{"trustno1", nil, true},
		{"myionutpw1", []string{"ionut"}, true},
		{"x-SUNBOX-9z", []string{"sunbox"}, true},
		{"bob12345", []string{"bob"}, true},  // 3 characters: at the start
		{"12345Bob", []string{"bob"}, true},  // or at the end
		{"xxbobxx9", []string{"bob"}, false}, // but not inside
		{"lionheart", []string{"ion"}, false},
		{"x-sunb-9z", []string{"sunb"}, true}, // 4: anywhere
		{"1234567x", nil, false},
		{"12345679", nil, false},
		{"abcdefgz", nil, false},
		{"aaaaaaab", nil, false},
		{"qwertyux", nil, false},
		{"correct horse", nil, false},
		{"tr0ub4dor&3", nil, false},
		{"password-is-long-enough", nil, false},
		{"myionutpw1", []string{"io"}, false}, // under 3 characters: skipped
		{"myionutpw1", []string{"", "other"}, false},
		{"", nil, false}, // length is ValidPassword's business
		{"a", nil, false},
	} {
		err := WeakSecret(tc.secret, tc.context...)
		if (err != nil) != tc.weak {
			t.Errorf("WeakSecret(%q, %q) = %v, want weak=%v", tc.secret, tc.context, err, tc.weak)
		}
		if err != nil && !strings.Contains(err.Error(), "too easy to guess") {
			t.Errorf("WeakSecret(%q) reason = %q", tc.secret, err)
		}
	}
}
