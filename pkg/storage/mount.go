package storage

import (
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
)

// MountOrder returns the partitions that have a mountpoint, ordered so a
// parent is always mounted before anything beneath it: "/" before
// "/boot" before "/boot/efi". Swap and other unmounted partitions are
// left out.
//
// clr-installer orders by mountpoint prefix; sorting by path depth and
// then lexically is the same intent expressed so the result is total and
// stable. The order a config lists partitions in is the on-disk order,
// not a mountable one, so it cannot be relied on here.
func (pl *Plan) MountOrder() []Partition {
	out := make([]Partition, 0, len(pl.Parts))
	for _, p := range pl.Parts {
		if p.Mountpoint == "" {
			continue
		}
		if len(p.Subvolumes) == 0 {
			out = append(out, p)
			continue
		}
		// One mount per subvolume, all from the same filesystem.
		for _, sv := range p.Subvolumes {
			m := p
			m.Mountpoint, m.Subvol, m.Subvolumes = sv.Mountpoint, sv.Name, nil
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		di := strings.Count(path.Clean(out[i].Mountpoint), "/")
		dj := strings.Count(path.Clean(out[j].Mountpoint), "/")
		if di != dj {
			return di < dj
		}
		return out[i].Mountpoint < out[j].Mountpoint
	})
	return out
}

// Mounter mounts a plan's partitions under a root and remembers what it
// mounted so it can unmount in reverse. Like the partitioning it follows,
// this touches the real system: it runs as root, against real devices,
// and is exercised in a VM, never on hardware during development.
type Mounter struct {
	root    string
	mounted []string
	// meta are the bind mounts of the live system's /proc, /sys and /dev:
	// they hold no data of the install and carry submounts, so they are
	// detached rather than unmounted.
	meta map[string]bool
	// Lazy lists the filesystems the last UnmountAll could only detach
	// because something still held them open. They come off once the
	// last user lets go; the data was synced before.
	Lazy []string
}

// NewMounter returns a Mounter that mounts under root (the target tree,
// e.g. /mnt).
func NewMounter(root string) *Mounter {
	return &Mounter{root: root}
}

// MountAll mounts every partition with a mountpoint, parents first,
// creating each target directory. It must run after the filesystems
// exist (see Plan.Commands).
func (m *Mounter) MountAll(pl *Plan) error {
	for _, p := range pl.MountOrder() {
		target := filepath.Join(m.root, p.Mountpoint)
		// The deepest directory there already, first: MkdirAll follows
		// links, and made directories on the live system before the
		// check after it refused.
		if err := m.inside(existingParent(target)); err != nil {
			return err
		}
		if err := os.MkdirAll(target, 0o755); err != nil {
			return fmt.Errorf("storage: mkdir %s: %w", target, err)
		}
		if err := m.inside(target); err != nil {
			return err
		}
		if err := mountDevice(p.EffectiveDevice(), target, p.Filesystem, syscall.MS_RELATIME, p.mountData()); err != nil {
			return fmt.Errorf("storage: mount %s on %s: %w", p.EffectiveDevice(), target, err)
		}
		m.mounted = append(m.mounted, target)
	}
	return nil
}

// mountWait is how long mountDevice waits for a device that is not there.
var mountWait = 3 * time.Second

// mountDevice is mount(2), tried again for a moment while the device is
// not there. Whatever closes a disk it had open for writing, parted's print
// included, has udev read the partition table again, and the partitions'
// nodes are gone until it has; "udevadm settle" can return before udev has
// heard of it.
func mountDevice(device, target, fstype string, flags uintptr, data string) error {
	for end := time.Now().Add(mountWait); ; time.Sleep(50 * time.Millisecond) {
		err := syscall.Mount(device, target, fstype, flags, data)
		if (err != syscall.ENOENT && err != syscall.ENXIO) || time.Now().After(end) {
			return err
		}
	}
}

// metaMounts are the kernel filesystems bind-mounted into the target so
// commands can run chrooted during install.
var metaMounts = []string{"proc", "sys", "dev"}

// MountMeta bind-mounts /proc, /sys and /dev into the target tree. The
// target root must already be mounted.
//
// The bind is recursive (MS_REC), the way arch-chroot's `mount --rbind`
// is, because the submounts matter: efivarfs lives at
// /sys/firmware/efi/efivars as its own mount, and a plain bind of /sys
// would leave it behind — then grub-install's efibootmgr call fails with
// "EFI variables are not supported on this system". /dev/pts and
// /dev/shm come along for the same reason.
func (m *Mounter) MountMeta() error {
	for _, name := range metaMounts {
		src := "/" + name
		target := filepath.Join(m.root, name)
		// The deepest directory there already, first: MkdirAll follows
		// links, and made directories on the live system before the
		// check after it refused.
		if err := m.inside(existingParent(target)); err != nil {
			return err
		}
		if err := os.MkdirAll(target, 0o755); err != nil {
			return fmt.Errorf("storage: mkdir %s: %w", target, err)
		}
		if err := m.inside(target); err != nil {
			return err
		}
		// MS_BIND rebinds the live filesystem; MS_REC carries submounts.
		if err := syscall.Mount(src, target, "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
			return fmt.Errorf("storage: bind %s to %s: %w", src, target, err)
		}
		m.mounted = append(m.mounted, target)
		if m.meta == nil {
			m.meta = map[string]bool{}
		}
		m.meta[target] = true // detached, not unmounted, whatever follows
		// A slave of the live mounts (arch-chroot's --make-rslave): where
		// the live system's mounts are shared (systemd makes / shared),
		// taking the bind off again propagated back and unmounted the
		// live /dev/pts, /dev/shm, efivars, cgroups.
		if err := syscall.Mount("", target, "", syscall.MS_SLAVE|syscall.MS_REC, ""); err != nil {
			return fmt.Errorf("storage: make %s a slave: %w", target, err)
		}
	}
	return nil
}

// HasMeta reports whether MountMeta's binds are in place.
func (m *Mounter) HasMeta() bool { return len(m.meta) > 0 }

// UnmountMeta takes the /proc, /sys and /dev binds MountMeta made back off
// the target, leaving its filesystems mounted.
func (m *Mounter) UnmountMeta() error {
	var kept, failed []string
	for i := len(m.mounted) - 1; i >= 0; i-- {
		target := m.mounted[i]
		if !m.meta[target] {
			kept = append([]string{target}, kept...)
			continue
		}
		if err := syscall.Unmount(target, syscall.MNT_DETACH); err != nil {
			failed = append(failed, fmt.Sprintf("%s (%v)", target, err))
			kept = append([]string{target}, kept...)
			continue
		}
		delete(m.meta, target)
	}
	m.mounted = kept
	if len(failed) > 0 {
		return fmt.Errorf("storage: failed to unmount: %s", strings.Join(failed, ", "))
	}
	return nil
}

// UnmountAll unmounts everything this Mounter mounted, in reverse order
// so children come off before their parents. It reports the mounts it
// could not release rather than stopping at the first.
//
// Everything is synced first, and each filesystem of the install is
// unmounted properly, so its data is on the disk when this returns. A
// lazy detach alone returned at once and left the writeback for later:
// "Install complete." printed while the ESP was still dirty, and a
// machine switched off then booted into a damaged one. Only a filesystem
// something still holds (EBUSY) falls back to a detach, and is listed in
// Lazy so the caller can say so.
func (m *Mounter) UnmountAll() error {
	var failed []string
	m.Lazy = nil
	if len(m.mounted) > 0 {
		syscall.Sync()
	}
	for i := len(m.mounted) - 1; i >= 0; i-- {
		target := m.mounted[i]
		if m.meta[target] {
			if err := syscall.Unmount(target, syscall.MNT_DETACH); err != nil {
				failed = append(failed, fmt.Sprintf("%s (%v)", target, err))
			}
			continue
		}
		err := syscall.Unmount(target, 0)
		if err == syscall.EBUSY {
			if err = syscall.Unmount(target, syscall.MNT_DETACH); err == nil {
				m.Lazy = append(m.Lazy, target)
			}
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("%s (%v)", target, err))
		}
	}
	m.mounted, m.meta = nil, nil
	if len(failed) > 0 {
		return fmt.Errorf("storage: failed to unmount: %s", strings.Join(failed, ", "))
	}
	return nil
}

// vfsOptions are fstab options the kernel's mount layer or mount(8) itself
// handles, rather than the filesystem. The install mounts with its own
// flags, so these are left for the installed system's fstab.
var vfsOptions = map[string]bool{
	"defaults": true, "rw": true, "ro": true, "auto": true, "noauto": true, "nofail": true,
	"user": true, "nouser": true, "users": true, "owner": true, "group": true,
	"exec": true, "noexec": true, "suid": true, "nosuid": true, "dev": true, "nodev": true,
	"atime": true, "noatime": true, "diratime": true, "nodiratime": true, "relatime": true,
	"norelatime": true, "strictatime": true, "lazytime": true, "nolazytime": true,
	"sync": true, "async": true, "dirsync": true, "silent": true, "loud": true, "_netdev": true,
}

// mountData is what the install passes to the filesystem when mounting the
// partition: its subvolume and the filesystem's own options (compress=zstd,
// discard), so they already apply to what the install writes.
func (p Partition) mountData() string {
	var data []string
	if p.Subvol != "" {
		data = append(data, "subvol="+p.Subvol)
	}
	for _, o := range strings.Split(p.MountOptions, ",") {
		if o == "" || vfsOptions[o] || strings.HasPrefix(o, "x-") || strings.HasPrefix(o, "subvol") {
			continue
		}
		data = append(data, o)
	}
	return strings.Join(data, ",")
}

// fstabOptions is the options column of the partition's fstab entry.
func (p Partition) fstabOptions() string {
	opts := p.MountOptions
	if opts == "" {
		opts = "defaults"
	}
	if p.Subvol != "" {
		opts += ",subvol=" + p.Subvol
	}
	return opts
}

// CreateSubvolumes makes the btrfs subvolumes of every freshly made
// filesystem that has them: the filesystem is mounted on its own for a
// moment, `btrfs subvolume create` runs for each, and it is unmounted.
func CreateSubvolumes(pl *Plan, run func([]string) error) error {
	for _, p := range pl.Parts {
		if len(p.Subvolumes) == 0 || p.Preserve {
			continue
		}
		if err := createSubvolumes(p, run); err != nil {
			return err
		}
	}
	return nil
}

func createSubvolumes(p Partition, run func([]string) error) error {
	return WithMounted(p.EffectiveDevice(), p.Filesystem, func(top string) error {
		for _, sv := range p.Subvolumes {
			if err := run([]string{"btrfs", "subvolume", "create", filepath.Join(top, sv.Name)}); err != nil {
				return err
			}
		}
		return nil
	})
}

// WithMounted mounts a filesystem on a directory of its own for as long as
// f runs, and unmounts it after — for work that has to be done inside a
// filesystem the install does not otherwise mount.
func WithMounted(device, fstype string, f func(dir string) error) (err error) {
	top, err := os.MkdirTemp("", "slinstaller-mnt-")
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}
	defer os.Remove(top)
	if err := mountDevice(device, top, fstype, 0, ""); err != nil {
		return fmt.Errorf("storage: mount %s to work inside it: %w", device, err)
	}
	defer func() {
		if uerr := syscall.Unmount(top, 0); uerr != nil && err == nil {
			err = fmt.Errorf("storage: unmount %s: %w", top, uerr)
		}
	}()
	return f(top)
}

// ReadRootFile mounts the plan's root filesystem read-only at the mount
// root, reads rel from it, and unmounts it again: a look at a target before
// anything of it is mounted writable (a resume's check that the disk holds
// the install it resumes — mounting another system's filesystems
// read-write replays their journals).
func (m *Mounter) ReadRootFile(pl *Plan, rel string) ([]byte, error) {
	for _, p := range pl.MountOrder() {
		if p.Mountpoint != "/" {
			continue
		}
		if err := os.MkdirAll(m.root, 0o755); err != nil {
			return nil, err
		}
		// A read-only mount still writes: ext4 and xfs replay a dirty
		// journal, btrfs its log tree, f2fs rolls forward, and ext4 cleans
		// up orphans — on what may be the wrong disk, and with noload alone,
		// unjournaled. With the block device itself set read-only, none of
		// them writes; then the journal is skipped (noload, norecovery,
		// nologreplay), which a read-only device needs to mount a dirty one
		// at all. Where the device cannot be set read-only (not a block
		// device), it is a plain read-only mount, replay and all.
		flags := uintptr(syscall.MS_RDONLY | syscall.MS_NOEXEC | syscall.MS_NOSUID | syscall.MS_NODEV)
		dev, opts := p.EffectiveDevice(), p.mountData()
		restore := setBlockReadOnly(dev)
		if restore != nil {
			defer restore()
		}
		if err := syscall.Mount(dev, m.root, p.Filesystem, flags, lookOptions(p.Filesystem, opts, restore != nil)); err != nil {
			// %v, not %w: a device node not there is ENOENT, which
			// would read as the file not being there — "nothing to
			// resume" for a target that cannot be looked at.
			return nil, fmt.Errorf("storage: mount %s read-only on %s: %v", dev, m.root, err)
		}
		data, err := readLookedAt(filepath.Join(m.root, rel))
		if uerr := syscall.Unmount(m.root, 0); uerr != nil && err == nil {
			err = fmt.Errorf("storage: unmount %s: %w", m.root, uerr)
		}
		return data, err
	}
	return nil, fmt.Errorf("storage: the plan has no root filesystem")
}

// maxLookedAt bounds what ReadRootFile reads: the file it is for, the
// resume mark, is one line.
const maxLookedAt = 64 << 10

// readLookedAt reads a file of a disk being looked at: not through a link
// at its name (an absolute one, to /dev/zero, is the live system's from
// here, and was read until memory ran out) and no more than maxLookedAt.
func readLookedAt(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("storage: %s is not a file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxLookedAt+1))
	if err == nil && len(data) > maxLookedAt {
		return data[:maxLookedAt], fmt.Errorf("storage: %s is larger than %d bytes", path, maxLookedAt)
	}
	return data, err
}

// lookOptions is the mount data for a read-only look at a filesystem of
// type fs mounted with opts: on a device set read-only, with the option
// that skips its journal or log (without it a dirty one does not mount on
// a read-only device); elsewhere opts as they are.
func lookOptions(fs, opts string, roDevice bool) string {
	nr := map[string]string{"ext3": "noload", "ext4": "noload", "xfs": "norecovery", "btrfs": "rescue=nologreplay", "f2fs": "norecovery"}[fs]
	switch {
	case !roDevice || nr == "":
		return opts
	case opts == "":
		return nr
	}
	return opts + "," + nr
}

// setBlockReadOnly sets a block device read-only (BLKROSET) and returns
// what puts it back, or nil when dev is not a block device it can set.
func setBlockReadOnly(dev string) func() {
	f, err := os.Open(dev)
	if err != nil {
		return nil
	}
	fd := int(f.Fd())
	if _, err := unix.IoctlGetInt(fd, unix.BLKROGET); err != nil || unix.IoctlSetPointerInt(fd, unix.BLKROSET, 1) != nil {
		f.Close()
		return nil
	}
	// Back to read-write, not to what BLKROGET said before: a run killed
	// between the two left the flag set, the next look read it as the
	// device's own, "restored" it, and every mount after failed with
	// EACCES until a reboot. (A disk truly read-only cannot be installed
	// to anyway.)
	return func() {
		unix.IoctlSetPointerInt(fd, unix.BLKROSET, 0)
		f.Close()
	}
}

// FreezeThaw freezes the filesystem mounted at dir and thaws it at once:
// what is in its journal or log goes to its home on disk (a checkpoint), so
// a look that skips the journal finds it. Best effort.
func FreezeThaw(dir string) {
	const fifreeze, fithaw = 0xC0045877, 0xC0045878 // _IOWR('X', 119/120, int)
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	defer f.Close()
	if unix.IoctlSetInt(int(f.Fd()), fifreeze, 0) == nil {
		unix.IoctlSetInt(int(f.Fd()), fithaw, 0)
	}
}

// inside refuses a mountpoint that, its links followed, is not under the
// mount root: in a preserved root, /boot or /dev may be an absolute link,
// and mounted through, the target's /boot went onto the live system's (or
// /dev's bind over the live /dev).
func (m *Mounter) inside(target string) error {
	root, err := filepath.EvalSymlinks(m.root)
	if err != nil {
		root = m.root
	}
	real, err := filepath.EvalSymlinks(target)
	if err != nil {
		return fmt.Errorf("storage: %s: %w", target, err)
	}
	if real != root && !strings.HasPrefix(real, root+string(os.PathSeparator)) {
		return fmt.Errorf("storage: %s leads outside the target (to %s); not mounted on", target, real)
	}
	return nil
}

// existingParent is the deepest existing directory on the way to dir.
func existingParent(dir string) string {
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(d); err == nil || d == filepath.Dir(d) {
			return d
		}
	}
}
