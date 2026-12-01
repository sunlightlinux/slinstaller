package controller

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sunlightlinux/slinstaller/pkg/lvm"
	"github.com/sunlightlinux/slinstaller/pkg/mdadm"
	"github.com/sunlightlinux/slinstaller/pkg/storage"
	"github.com/sunlightlinux/slinstaller/pkg/system"
)

// The files a hostonly install writes into the target. Each says it was
// written by slinstaller and how to undo it.
const (
	hostonlyDracutConf = "etc/dracut.conf.d/20-slinstaller-hostonly.conf"
	genericInstallHook = "etc/kernel.d/post-install/21-slinstaller-generic-initramfs"
	genericRemoveHook  = "etc/kernel.d/post-remove/21-slinstaller-generic-initramfs"
	genericGrubScript  = "etc/grub.d/11_slinstaller_generic"
)

// hostonlyDracut is the drop-in that has dracut build an initramfs for
// this machine alone. dracut 112's default hostonly mode, sloppy, keeps
// nearly every module (606 of 606 on a Sunlight VM); strict keeps the ones
// the machine uses (133, 25 MB down to 11 MB, 0.2 s less to boot).
const hostonlyDracut = `# Written by slinstaller: the initramfs is built for this machine alone,
# with only the drivers and filesystems it boots from, so it is smaller
# and faster to load. A generic one, for any hardware, is kept beside it
# as /boot/initramfs-<version>-generic.img with its own boot menu entry.
# To go back to generic images, delete this file and rebuild them:
#   dracut --regenerate-all --force
hostonly="yes"
hostonly_mode="strict"
# root= comes from the boot loader's command line; none is written in.
hostonly_cmdline="no"
`

// genericDracutArgs are dracut's arguments for a generic initramfs, at
// install and in the kernel hook alike. --omit drm leaves out the graphics
// drivers and their firmware: on Sunlight's 7.3 kernel they were 157 of
// 219 MB (NVIDIA's GSP firmware alone 106), 206 MB on disk against 49
// without them, in an ESP of 512 MB. The image still holds every storage
// driver; the graphics driver loads from the root once it is mounted, and
// until then the console is the firmware's framebuffer (efifb).
var genericDracutArgs = []string{"--no-hostonly", "--omit", "drm"}

// genericInstall builds a generic initramfs for each kernel installed
// later, after 20-initramfs built the hostonly one and before 50-grub
// lists both. Like the other kernel hooks it runs from the root, with
// paths relative to it.
var genericInstall = `#!/bin/sh
# Written by slinstaller: build a generic initramfs as well for each new
# kernel, for the boot menu's "generic initramfs" entry. The one
# 20-initramfs builds is for this machine only
# (/etc/dracut.conf.d/20-slinstaller-hostonly.conf). Graphics drivers are
# left out (--omit drm): they load from the root once it is mounted.
PKGNAME="$1"
VERSION="$2"
[ -x usr/bin/dracut ] || exit 0
usr/bin/dracut ` + strings.Join(genericDracutArgs, " ") + ` --force "boot/initramfs-${VERSION}-generic.img" "${VERSION}"
`

// genericRemove removes a kernel's generic initramfs with the kernel.
const genericRemove = `#!/bin/sh
# Written by slinstaller: remove a kernel's generic initramfs with it.
PKGNAME="$1"
VERSION="$2"
rm -f "boot/initramfs-${VERSION}-generic.img"
`

// genericGrub is a grub-mkconfig script with a menu entry per kernel that
// has a generic initramfs: Void's 10_linux knows of no such image. It
// uses the functions 10_linux uses to reach /boot and name the root.
const genericGrub = `#!/bin/sh
# Written by slinstaller: a boot menu entry per kernel with its generic
# initramfs (/boot/initramfs-<version>-generic.img), for when the
# hostonly one no longer finds the root: after a disk or controller
# change, or with the disk in another machine.
set -e
prefix="/usr"
exec_prefix="/usr"
datarootdir="/usr/share"
. "${pkgdatadir}/grub-mkconfig_lib"

if [ "x${GRUB_DEVICE_UUID}" = "x" ] || [ "x${GRUB_DISABLE_LINUX_UUID}" = "xtrue" ]; then
	root_device="${GRUB_DEVICE}"
else
	root_device="UUID=${GRUB_DEVICE_UUID}"
fi
os="${GRUB_DISTRIBUTOR:-Linux}"
dir=$(make_system_path_relative_to_its_root /boot)
for linux in /boot/vmlinuz-*; do
	[ -f "${linux}" ] || continue
	version="${linux#/boot/vmlinuz-}"
	initrd="initramfs-${version}-generic.img"
	[ -f "/boot/${initrd}" ] || continue
	gettext_printf "Found generic initramfs image: %s\n" "/boot/${initrd}" >&2
	title=$(echo "${os}, with Linux ${version} (generic initramfs)" | grub_quote)
	echo "menuentry '${title}' --class gnu-linux --class gnu --class os {"
	prepare_grub_to_access_device "${GRUB_DEVICE_BOOT}" | grub_add_tab
	echo "	linux	${dir}/vmlinuz-${version} root=${root_device} ro ${GRUB_CMDLINE_LINUX} ${GRUB_CMDLINE_LINUX_DEFAULT}"
	echo "	initrd	${dir}/${initrd}"
	echo "}"
done
`

// hostonlyApplies reports whether the install builds a hostonly
// initramfs: asked for (the default), on a plain root, with dracut in the
// target. An encrypted, LVM or RAID root keeps the generic one — dracut in
// the chroot cannot see all of what such a root needs, and an encrypted
// one asks for its passphrase through a keyboard driver a strict image
// may leave out — and so does an install with a DKMS module, which the
// initramfs is rebuilt for anyway.
func (in *installer) hostonlyApplies(encrypted bool) bool {
	if in.cfg.Initramfs == "generic" || encrypted || lvm.Used(in.plan) ||
		mdadm.Used(in.plan) || in.installsDKMS() {
		return false
	}
	return exists(filepath.Join(in.opts.Root, "usr", "bin", "dracut"))
}

// hostonlyInitramfs rebuilds a plain install's initramfs for this machine
// alone, with a generic one beside it as initramfs-<version>-generic.img,
// built as the kernel hook builds it for every later kernel, and a boot
// menu entry for each. (The image base-install left is not generic: dracut's
// sloppy hostonly default kept 606 modules on a Sunlight VM, where the
// generic image holds 846: most SCSI and RAID controllers were missing. It
// is the generic image only when dracut cannot build one.) It runs
// before grub-mkconfig, which lists those entries. A rebuild that fails
// puts the generic images back and leaves dracut's configuration as it
// was: the install goes on, with a warning, as it would have before.
func (in *installer) hostonlyInitramfs(encrypted bool) error {
	if !in.hostonlyApplies(encrypted) {
		return nil
	}
	root := in.opts.Root
	boot, err := system.TargetPath(root, "boot")
	if err != nil {
		return err
	}
	images, _ := filepath.Glob(filepath.Join(boot, "initramfs-*.img")) // the pattern is fixed
	type image struct {
		path string
		data []byte
		mode os.FileMode
	}
	var kept []image
	for _, path := range images {
		if strings.HasSuffix(path, "-generic.img") {
			continue
		}
		fi, err := os.Lstat(path)
		if err != nil || !fi.Mode().IsRegular() {
			continue // not an image base-install built
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("read %s: %w", path, err)
		}
		kept = append(kept, image{path, data, fi.Mode().Perm()})
	}
	if len(kept) == 0 {
		in.warnf("the target has no initramfs in /boot; it is left generic")
		return nil
	}

	for _, img := range kept {
		generic := strings.TrimSuffix(img.path, ".img") + "-generic.img"
		if exists(generic) {
			continue // an install resumed here: the generic one is already kept
		}
		version := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(img.path), "initramfs-"), ".img")
		cmd := append([]string{"chroot", root, "dracut"}, genericDracutArgs...)
		cmd = append(cmd, "--force", "/boot/"+filepath.Base(generic), version)
		err := storage.RunCommands([][]string{cmd}, in.opts.Runner)
		if err == nil && exists(generic) {
			continue
		}
		if err == nil {
			err = fmt.Errorf("dracut made no %s", filepath.Base(generic))
		}
		in.warnf("the generic initramfs for %s could not be built (%v); base-install's image is kept as the generic one", version, err)
		if err := writeInTarget(root, generic, img.data, img.mode); err != nil {
			return fmt.Errorf("write %s: %w", generic, err)
		}
	}
	for _, f := range []struct {
		rel     string
		content string
		mode    os.FileMode
	}{
		{genericInstallHook, genericInstall, 0o755},
		{genericRemoveHook, genericRemove, 0o755},
		{genericGrubScript, genericGrub, 0o755},
		{hostonlyDracutConf, hostonlyDracut, 0o644},
	} {
		if err := writeTargetFile(root, f.rel, []byte(f.content), f.mode); err != nil {
			return err
		}
	}

	if err := storage.RunCommands([][]string{in.initramfsCommand()}, in.opts.Runner); err != nil {
		// Back to what base-install left: the generic images under their
		// own names, and no hostonly drop-in for a later rebuild to read.
		for _, img := range kept {
			if werr := writeInTarget(root, img.path, img.data, img.mode); werr != nil {
				return fmt.Errorf("hostonly initramfs: %v; restoring %s: %w", err, img.path, werr)
			}
		}
		conf, perr := system.TargetPath(root, hostonlyDracutConf)
		if perr == nil {
			perr = os.Remove(conf)
		}
		if perr != nil {
			return fmt.Errorf("hostonly initramfs: %v; removing %s: %w", err, hostonlyDracutConf, perr)
		}
		in.warnf("the hostonly initramfs could not be built (%v); the generic one is kept", err)
	}
	return nil
}

// writeTargetFile writes rel, a path in the target, through writeInTarget,
// making its directory first: resolved as the installed system resolves
// it, links in the target taken inside it.
func writeTargetFile(root, rel string, data []byte, perm os.FileMode) error {
	path, err := system.TargetPath(root, rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
	}
	if err := writeInTarget(root, path, data, perm); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// warnf writes a warning to the install log, when there is one.
func (in *installer) warnf(format string, a ...any) {
	if in.opts.Log != nil {
		fmt.Fprintf(in.opts.Log, "warning: "+format+"\n", a...)
	}
}
