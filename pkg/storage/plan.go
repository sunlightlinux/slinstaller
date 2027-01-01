package storage

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Subvolume is a btrfs subvolume and where it is mounted.
type Subvolume struct {
	Name, Mountpoint string
}

// SubvolumeMounts maps each btrfs subvolume of the plan ("@boot", as
// the filesystem names it, without a leading /) to its mountpoint.
func (p *Plan) SubvolumeMounts() map[string]string {
	m := map[string]string{}
	for _, part := range p.Parts {
		for _, sv := range part.Subvolumes {
			if name := strings.Trim(sv.Name, "/"); name != "" && sv.Mountpoint != "" {
				m[name] = sv.Mountpoint
			}
		}
	}
	return m
}

// Partition is one partition to create on the target disk.
//
// Number and Device are the on-disk position and the device path the
// kernel gives it; the rest describes the filesystem to make there. The
// caller — pkg/config — fills these in from the install config.
type Partition struct {
	Number int
	Device string // e.g. /dev/sda1

	// Disk is the whole disk this physical partition sits on (e.g.
	// /dev/sda). It matters for a multi-disk layout (RAID), where each
	// disk is partitioned separately. Empty means the plan's primary Disk.
	Disk string

	Mountpoint string
	Filesystem string
	Label      string
	Options    []string // extra mkfs options, after slinstaller's own

	// MountOptions are the fstab options, comma-separated; "" means
	// "defaults". Subvolumes are the btrfs subvolumes made on the
	// filesystem, each mounted at its own mountpoint; Subvol is the one
	// mounted at Mountpoint.
	MountOptions string
	Subvol       string
	Subvolumes   []Subvolume

	// Size is a byte count, a human size such as "512M", or SizeRest for
	// the partition that takes whatever space is left.
	Size string

	// Preserve marks an existing partition to keep as-is: in a reuse
	// (no-wipe) install it is mounted but not reformatted, so its data
	// survives — a shared ESP or a /home kept across a reinstall. Only
	// meaningful when the plan does not wipe the disk.
	Preserve bool

	// Create marks a NEW partition to cut in unallocated space on a disk
	// that is NOT wiped — a Safe/alongside install, which adds Sunlight to a
	// disk's free space while leaving the existing partitions intact.
	// StartMiB/EndMiB are the region to cut it in.
	Create           bool
	StartMiB, EndMiB uint64

	// Optional particulars: extra crypttab options for an encrypted
	// volume; the GPT entry's type GUID, GUID and name; the filesystem's
	// UUID; and the fstab entry's fsck pass (nil: 1 for the root, 2
	// otherwise) and dump frequency.
	CryptOptions                 string
	PartType, PartUUID, PartName string
	FsUUID                       string
	Passno                       *int
	Freq                         int

	// RaidMetadata is an array's superblock format; "" means 1.2.
	RaidMetadata string

	// SpareESP marks a second EFI System Partition, on another disk than
	// the one that is mounted: flagged and formatted like it, never mounted,
	// and given a copy of the bootloader so the machine still boots when the
	// first disk is gone.
	SpareESP bool

	// CreateInFree marks a Create partition whose place is not known yet:
	// it goes in the disk's largest unallocated region, found by
	// PlaceInFree during the install. Until then EndMiB holds the largest
	// size it may take, or 0 for the whole region.
	CreateInFree bool

	// ResizeMiB, when not 0, shrinks this existing partition and its
	// ext2/3/4 filesystem to that many MiB, keeping its data.
	ResizeMiB uint64

	// Encrypted marks a LUKS partition. Its filesystem is made and
	// mounted on the mapper device, not the raw partition; MapName is the
	// mapper name (/dev/mapper/<MapName>).
	Encrypted bool
	MapName   string

	// LVM. IsPV marks a physical partition used as an LVM physical
	// volume: it is cut by parted and carries no filesystem — its volume
	// group (VGName) and logical volumes live on top. LV marks a logical
	// volume (not a physical partition): it is created by lvcreate in
	// VGName and named LVName, and its filesystem lives at
	// /dev/<VGName>/<LVName>.
	IsPV   bool
	VGName string
	LV     bool
	LVName string

	// RAID. IsRaidMember marks a physical partition that is a member of an
	// mdadm array: parted cuts it and flags it raid, and no filesystem is
	// made on it — the array carries that. RaidName is the array it joins.
	// Raid marks the array itself (not a physical partition): mdadm
	// assembles it from RaidMembers at RaidLevel, and its filesystem lives
	// at /dev/md/<RaidName>.
	IsRaidMember bool
	Raid         bool
	RaidName     string
	RaidLevel    string
	RaidMembers  []string
	// RaidSpare marks a member that is a hot spare; RaidSpares are an
	// array's spares, which hold no data until a member fails.
	RaidSpare  bool
	RaidSpares []string
}

// PlainSwaps are the swap areas the plan leaves unencrypted beside an
// encrypted root: what the kernel swaps out — pages of the encrypted
// filesystems' files, of programs holding keys and passwords — is
// written there in the clear, and outlives the power-off. Empty when the
// root is not encrypted, or every swap area is. A swap file lives on the
// root and shares its encryption; a logical volume has its group's.
func (pl *Plan) PlainSwaps() []string {
	encrypted := func(p Partition) bool {
		if p.Encrypted {
			return true
		}
		if p.LV {
			for _, pv := range pl.Parts {
				if pv.IsPV && pv.VGName == p.VGName && pv.Encrypted {
					return true
				}
			}
		}
		return false
	}
	rootEncrypted := false
	for _, p := range pl.Parts {
		if p.Mountpoint == "/" {
			rootEncrypted = encrypted(p)
		}
	}
	if !rootEncrypted {
		return nil
	}
	var plain []string
	for _, p := range pl.Parts {
		if p.Filesystem == "swap" && !encrypted(p) {
			plain = append(plain, p.EffectiveDevice())
		}
	}
	return plain
}

// EffectiveDevice is where the filesystem lives: the array device for a
// RAID array, a logical volume's path for an LV, the LUKS mapper for an
// encrypted partition, the raw partition otherwise.
func (p Partition) EffectiveDevice() string {
	switch {
	case p.LV:
		return "/dev/" + p.VGName + "/" + p.LVName
	case p.Encrypted: // also an encrypted array: what is on it is on the mapper
		return "/dev/mapper/" + p.MapName
	case p.Raid:
		return RaidDevice(p.RaidName)
	default:
		return p.Device
	}
}

// RaidDevice is the device path for an mdadm array named name: /dev/md0
// for a plain "mdN" name, /dev/md/<name> otherwise (mdadm creates that
// symlink).
func RaidDevice(name string) string {
	if isMdName(name) {
		return "/dev/" + name
	}
	return "/dev/md/" + name
}

func isMdName(s string) bool {
	if !strings.HasPrefix(s, "md") || len(s) == 2 {
		return false
	}
	for _, r := range s[2:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Plan is one or more disks laid out: the primary target (which holds the
// ESP), every disk to partition, whether they are being wiped, and the
// partitions and arrays to create, in on-disk order.
type Plan struct {
	Disk  string   // primary disk (holds the ESP / bootloader)
	Disks []string // every disk to partition (defaults to [Disk])
	Wipe  bool
	Parts []Partition

	// RaidDisks are the arrays that carry a partition table of their own:
	// cut like disks, but only once assembled (ArrayTableCommands), and
	// never among the disks the install is confirmed against.
	RaidDisks []string

	// DiskWipe is how a disk is erased before it is partitioned, when that
	// is more than removing old signatures: "zero", "random" or "discard".
	DiskWipe map[string]string
}

// WipeCommands returns the commands that erase the whole of each disk that
// asks for it, before its partition table is written. Each takes as long as
// the disk is large.
func (pl *Plan) WipeCommands() [][]string {
	var cmds [][]string
	for _, disk := range pl.DiskList() {
		switch pl.DiskWipe[disk] {
		case "zero":
			cmds = append(cmds, []string{"blkdiscard", "-f", "-z", disk})
		case "discard":
			cmds = append(cmds, []string{"blkdiscard", "-f", disk})
		case "random":
			cmds = append(cmds, []string{"shred", "-n", "1", disk})
		}
	}
	return cmds
}

// DiskList is every disk the plan partitions: Disks when set, else the
// single primary Disk.
func (pl *Plan) DiskList() []string {
	if len(pl.Disks) > 0 {
		return pl.Disks
	}
	return []string{pl.Disk}
}

// VGNames is the volume groups the plan creates, one per physical volume
// (a group on several is named as often).
func (pl *Plan) VGNames() []string {
	var out []string
	for _, p := range pl.Parts {
		if p.IsPV {
			out = append(out, p.VGName)
		}
	}
	return out
}

// FixedBytesByDisk sums, per disk, the bytes of the physical partitions
// with a fixed size — ignoring fill partitions (SizeRest, which take only
// what is left) and the logical volumes and RAID arrays that are not cut by
// parted. It lets the caller check a layout fits its disks before anything
// is wiped. A partition's disk is its Disk field, defaulting to the plan's
// primary disk. A size too big to count, or a sum that overflows, saturates
// at the largest value, so the fit check fails rather than wrapping to a
// small number that fits.
func (pl *Plan) FixedBytesByDisk() map[string]uint64 {
	out := map[string]uint64{}
	for _, p := range pl.Parts {
		if p.LV || p.Raid {
			continue
		}
		if p.Size == SizeRest || p.Size == "" {
			continue
		}
		n, err := ParseSize(p.Size)
		if errors.Is(err, errSizeOverflow) {
			n = math.MaxUint64
		} else if err != nil {
			continue
		}
		disk := p.Disk
		if disk == "" {
			disk = pl.Disk
		}
		if out[disk] > math.MaxUint64-n {
			out[disk] = math.MaxUint64
		} else {
			out[disk] += n
		}
	}
	return out
}

// FillMinByDisk gives, per disk, the smallest the partition that fills the
// rest of it (SizeRest) may be: rootMin for the root filesystem, the ESP
// minimum for an ESP, and MinPartitionSize (or its filesystem's minimum, if
// more) for anything else. A disk with no fill partition is not listed.
// With FixedBytesByDisk it tells whether what a disk has left is enough,
// before the disk is wiped.
func (pl *Plan) FillMinByDisk(rootMin uint64) map[string]uint64 {
	out := map[string]uint64{}
	for _, p := range pl.Parts {
		if p.LV || p.Raid || p.Size != SizeRest {
			continue
		}
		disk := p.Disk
		if disk == "" {
			disk = pl.Disk
		}
		switch {
		case p.Mountpoint == "/":
			out[disk] = rootMin
		case p.isESP() || p.SpareESP:
			out[disk] = MinESPSize
		default:
			// Or what its mkfs takes, where that is more.
			// An encrypted one's mkfs gets the LUKS header's less.
			fsMin, _ := MinFilesystemSize(p.Filesystem)
			if fsMin > 0 && p.Encrypted {
				fsMin += LUKSHeaderSize
			}
			out[disk] = max(MinPartitionSize, fsMin)
		}
	}
	return out
}

// CheckFit checks, before anything is wiped, that each disk the plan cuts
// holds its fixed-size partitions plus the GPT's own space, and leaves the
// partition that fills the rest at least its minimum (rootMin, said as
// rootLabel, for a root). sizeOf gives a disk's size; a disk it does not
// know is not checked. The installer checks this before it starts and the
// full-screen wizard before it lets Install be pressed.
func (pl *Plan) CheckFit(sizeOf func(disk string) (uint64, bool), rootMin uint64, rootLabel string) error {
	fixed, fillMin := pl.FixedBytesByDisk(), pl.FillMinByDisk(rootMin)
	for _, disk := range pl.DiskList() {
		size, ok := sizeOf(disk)
		if !ok {
			continue
		}
		need := fixed[disk] + GPTReserveBytes
		if need < fixed[disk] { // saturated: an absurd size
			need = math.MaxUint64
		}
		if need > size {
			return fmt.Errorf("layout needs %s on %s but the disk is only %s - reduce partition sizes, use a bigger disk, or pass --skip-validation-size",
				humanBytes(need), disk, humanBytes(size))
		}
		if min, ok := fillMin[disk]; ok && size-need < min {
			what := humanBytes(min)
			if min == rootMin {
				what = rootLabel
			}
			return fmt.Errorf("the fixed-size partitions leave %s on %s for the partition that fills it, below its %s minimum - reduce partition sizes, use a bigger disk, or pass --skip-validation-size",
				humanBytes(size-need), disk, what)
		}
	}
	return pl.checkVGFit(sizeOf, rootMin)
}

// parseLVSize reads an LV size as lvcreate takes it: ParseSize's forms, and
// a decimal one ("500.5G") the config passes through.
func parseLVSize(s string) (uint64, error) {
	if n, err := ParseSize(s); err == nil {
		return n, nil
	}
	num := strings.TrimRight(s, "bBkKmMgGtTpPeEiI")
	f, err := strconv.ParseFloat(num, 64)
	if err != nil || f < 0 || num == s {
		return 0, fmt.Errorf("storage: size %q", s)
	}
	unit, err := ParseSize("1" + s[len(num):])
	if err != nil {
		return 0, err
	}
	if f*float64(unit) >= math.MaxUint64 {
		return math.MaxUint64, nil
	}
	return uint64(f * float64(unit)), nil
}

// checkVGFit checks that each volume group's fixed-size logical volumes fit
// its physical volumes: CheckFit counted only partitions, so a 500G LV on a
// PV filling a 64G disk passed, and lvcreate failed after the wipe. A PV
// that fills its disk is taken at what the disk leaves it, less LVM's and
// (encrypted) LUKS's own space. A group on an array, or on a disk sizeOf
// does not know, is not checked.
func (pl *Plan) checkVGFit(sizeOf func(disk string) (uint64, bool), rootMin uint64) error {
	fixed := pl.FixedBytesByDisk()
	capacity, lvs := map[string]uint64{}, map[string]uint64{}
	unknown := map[string]bool{}
	for _, p := range pl.Parts {
		switch {
		case p.IsPV:
			if p.Raid {
				unknown[p.VGName] = true
				continue
			}
			disk := p.Disk
			if disk == "" {
				disk = pl.Disk
			}
			var n uint64
			if p.Size == SizeRest || p.Size == "" {
				size, ok := sizeOf(disk)
				if !ok || size < fixed[disk]+GPTReserveBytes {
					unknown[p.VGName] = true
					continue
				}
				n = size - fixed[disk] - GPTReserveBytes
			} else if v, err := ParseSize(p.Size); err == nil {
				n = v
			} else {
				unknown[p.VGName] = true
				continue
			}
			over := uint64(4 << 20) // LVM's label and metadata
			if p.Encrypted {
				over += LUKSHeaderSize
			}
			// A PV too small for LVM's own space holds nothing, but its
			// group is still one this check judges: with only such PVs,
			// every volume is too big for it.
			if _, seen := capacity[p.VGName]; !seen {
				capacity[p.VGName] = 0
			}
			if n > over {
				capacity[p.VGName] += n - over
			}
		case p.LV:
			// A volume that fills the rest needs room left for it too:
			// lvcreate -l 100%FREE fails on no free extents.
			fsMin, _ := MinFilesystemSize(p.Filesystem)
			v := max(uint64(MinPartitionSize), fsMin)
			if p.Mountpoint == "/" {
				v = rootMin
			}
			if p.Size != SizeRest && p.Size != "" {
				n, err := parseLVSize(p.Size)
				if err != nil {
					unknown[p.VGName] = true // not read here: not judged
					continue
				}
				v = n
			}
			if lvs[p.VGName] > math.MaxUint64-v {
				lvs[p.VGName] = math.MaxUint64
			} else {
				lvs[p.VGName] += v
			}
		}
	}
	for vg, need := range lvs {
		if have, ok := capacity[vg]; ok && !unknown[vg] && need > have {
			return fmt.Errorf("the logical volumes of %s need %s but its physical volumes hold about %s - reduce the volume sizes, or pass --skip-validation-size",
				vg, humanBytes(need), humanBytes(have))
		}
	}
	return nil
}

// humanBytes is a byte count in binary units, one decimal (1.5G).
func humanBytes(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%dB", b)
	}
	units := []string{"K", "M", "G", "T", "P", "E"}
	v, i := float64(b), -1
	for v >= unit && i < len(units)-1 {
		v /= unit
		i++
	}
	return fmt.Sprintf("%.1f%s", v, units[i])
}

// PartitionName returns the device path for partition n on disk:
// /dev/sda -> /dev/sda1, /dev/nvme0n1 -> /dev/nvme0n1p1.
//
// The "p" separator is used when the disk name ends in a digit, which
// is how the kernel names partitions on nvme, mmcblk and loop devices;
// a trailing digit on a plain name like /dev/sda would otherwise run
// into the partition number.
func PartitionName(disk string, n int) string {
	sep := ""
	if last := disk[len(disk)-1]; last >= '0' && last <= '9' {
		sep = "p"
	}
	return fmt.Sprintf("%s%s%d", disk, sep, n)
}

// isESP reports whether this partition is the EFI System Partition.
//
// clr-installer keyed the ESP off vfat mounted at /boot; Sunlight is
// UEFI-only and may mount it at /boot or /boot/efi, so both count.
func (p Partition) isESP() bool {
	return p.Filesystem == "vfat" && (p.Mountpoint == "/boot" || p.Mountpoint == "/boot/efi")
}

// ESPMountpoint returns where the EFI System Partition is mounted in the
// target (e.g. /boot), or "" if the plan has no ESP. The bootloader
// needs it to know which directory is the ESP.
func (pl *Plan) ESPMountpoint() string {
	for _, p := range pl.Parts {
		if p.isESP() {
			return p.Mountpoint
		}
	}
	return ""
}

// KeptESP is the device of an EFI System Partition the install keeps from
// before, which may hold another system's loader, or "".
func (pl *Plan) KeptESP() string {
	for _, p := range pl.Parts {
		if p.isESP() && p.Preserve {
			return p.Device
		}
	}
	return ""
}

// SpareESPs returns the plan's spare EFI System Partitions.
func (pl *Plan) SpareESPs() []Partition {
	var out []Partition
	for _, p := range pl.Parts {
		if p.SpareESP {
			out = append(out, p)
		}
	}
	return out
}
