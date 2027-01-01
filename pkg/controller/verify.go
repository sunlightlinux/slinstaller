package controller

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sunlightlinux/slinstaller/pkg/grub"
	"github.com/sunlightlinux/slinstaller/pkg/system"
)

// verify is the install's last stage: it reads back what the stages left
// on the target and checks the chain the firmware will follow at the first
// boot — the loader on the ESP, the default entry of grub.cfg, the kernel
// and initramfs it names, the root it mounts and the init it starts. Every
// stage before it checked its own commands; this checks their sum, after
// the config's post-install hooks too, which can undo any of it.
//
// It touches nothing and runs no command: it only reads files in the
// mounted target. A failure names everything missing at once, and
// "Install complete." is not printed over a system that would stop at
// the firmware or at the initramfs. The install is then left unfinished,
// so it can be resumed: from bootloader, which writes the boot chain
// again, or from verify alone after a fix made with --in-target.
func (in *installer) verify() error {
	root := in.opts.Root
	var problems []string
	add := func(format string, a ...any) { problems = append(problems, fmt.Sprintf(format, a...)) }

	esp := in.plan.ESPMountpoint()
	if esp == "" {
		add("no EFI System Partition in the plan")
	} else {
		g := grub.Options{ID: in.bootID()}
		if b := in.cfg.Bootloader; b != nil {
			g.Removable = b.Removable
		}
		for _, f := range g.LoaderFiles() {
			if !nonEmptyFile(filepath.Join(root, esp, f)) {
				add("the boot loader %s is not on the EFI System Partition (%s)", f, esp)
			}
		}
	}

	e, err := grub.DefaultEntry(root, in.plan.SubvolumeMounts())
	if err != nil {
		add("the boot menu: %v", err)
	} else {
		if !nonEmptyFile(e.Kernel) {
			add("the default boot entry's kernel %s is empty", in.rel(e.Kernel))
		}
		if e.Initrd == "" {
			add("the default boot entry loads no initramfs")
		} else if !nonEmptyFile(e.Initrd) {
			add("the default boot entry's initramfs %s is empty", in.rel(e.Initrd))
		}
		// The root the kernel is told to mount must be the filesystem the
		// target's fstab mounts at /: a grub-mkconfig that probed the live
		// system, or a hook that made a filesystem again, leaves a UUID
		// nothing has, and the boot waits for it in the initramfs forever.
		if want := fstabRoot(root); strings.HasPrefix(want, "UUID=") {
			if got := cmdlineArg(e.Cmdline, "root"); strings.HasPrefix(got, "UUID=") && !strings.EqualFold(got, want) {
				add("the boot entry mounts root=%s, but the fstab's / is %s", got, want)
			}
		}
		// The init the kernel is told to start, inside the target: the
		// kernel panics without it.
		if init := cmdlineArg(e.Cmdline, "init"); init != "" {
			if p, err := system.TargetPath(root, init); err != nil || !executableFile(p) {
				add("the boot entry starts init=%s, which is not a program in the installed system", init)
			}
		} else if p, err := system.TargetPath(root, "/sbin/init"); err != nil || !executableFile(p) {
			// Without init=, the kernel and the initramfs start /sbin/init.
			add("the boot entry names no init=, and /sbin/init is not a program in the installed system")
		}
	}

	// A volume /etc/crypttab opens with a key file needs that file in the
	// installed system: missing, the volume stays shut and what is on it
	// (/home, the swap) is not there. And root alone should read it:
	// whoever can read it can open every volume it unlocks. That is said,
	// not refused: the key slinstaller makes is root's alone, so a wider
	// mode came with an image, and the system boots with it.
	for _, key := range crypttabKeys(root) {
		p, err := system.TargetPath(root, key)
		var fi os.FileInfo
		if err == nil {
			fi, err = os.Stat(p)
		}
		switch {
		case err != nil || !fi.Mode().IsRegular() || fi.Size() == 0:
			add("/etc/crypttab opens a volume with %s, which is not a key file in the installed system", key)
		case fi.Mode().Perm()&0o077 != 0:
			if in.opts.Log != nil {
				fmt.Fprintf(in.opts.Log, "warning: the key file %s can be read by users other than root (mode %04o): chmod 0400 it\n", key, fi.Mode().Perm())
			}
		}
	}

	if len(problems) > 0 {
		return fmt.Errorf("the installed system would not boot:\n  - %s\n(the boot chain is written again by --apply --resume-from bootloader)", strings.Join(problems, "\n  - "))
	}
	if in.opts.Log != nil {
		fmt.Fprintf(in.opts.Log, "verify: boots %s with %s (%s)\n", in.rel(e.Kernel), in.rel(e.Initrd), e.Cmdline)
	}
	return nil
}

// rel is a path in the target as the installed system will see it.
func (in *installer) rel(path string) string {
	r, err := filepath.Rel(in.opts.Root, path)
	if err != nil || strings.HasPrefix(r, "..") {
		return path
	}
	return "/" + r
}

// nonEmptyFile reports whether path is a regular file with something in it.
func nonEmptyFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Size() > 0
}

// executableFile reports whether path is a regular file someone may run.
func executableFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}

// cmdlineArg is the value of the last name=value on a kernel command line
// (the kernel takes the last), or "".
func cmdlineArg(cmdline, name string) string {
	v := ""
	for _, f := range strings.Fields(cmdline) {
		if s, ok := strings.CutPrefix(f, name+"="); ok {
			v = s
		}
	}
	return v
}

// crypttabKeys are the key files the target's /etc/crypttab names: the
// third field, when it is a path in the installed system. "none" and "-"
// ask for a passphrase; a device (/dev/urandom for a swap keyed afresh at
// every boot, a key on a stick) and a key on another device
// (path:device) are not files of the target.
func crypttabKeys(root string) []string {
	data, err := os.ReadFile(filepath.Join(root, "etc", "crypttab"))
	if err != nil {
		return nil
	}
	var keys []string
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || strings.HasPrefix(f[0], "#") {
			continue
		}
		k := f[2]
		if strings.HasPrefix(k, "/") && !strings.HasPrefix(k, "/dev/") && !strings.Contains(k, ":") && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	return keys
}

// fstabRoot is the source the target's /etc/fstab mounts at /, or "".
func fstabRoot(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "etc", "fstab"))
	if err != nil {
		return ""
	}
	src := ""
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && !strings.HasPrefix(f[0], "#") && f[1] == "/" {
			src = f[0]
		}
	}
	return src
}
