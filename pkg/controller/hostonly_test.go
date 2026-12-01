package controller

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// hostonlyTarget is a staged plain install whose base-install left dracut
// and a generic initramfs for one kernel in the target.
func hostonlyTarget(t *testing.T, r *recorder) (*installer, string) {
	t.Helper()
	in := stagedInstaller(t, twoPartConfig(), r)
	os.WriteFile(filepath.Join(mkTarget(t, in, "usr", "bin"), "dracut"), nil, 0o755)
	os.WriteFile(filepath.Join(mkTarget(t, in, "etc", "default"), "grub"), nil, 0o644)
	boot := mkTarget(t, in, "boot")
	os.WriteFile(filepath.Join(boot, "vmlinuz-7.3.0_1"), []byte("KERNEL"), 0o644)
	if err := os.WriteFile(filepath.Join(boot, "initramfs-7.3.0_1.img"), []byte("GENERIC"), 0o600); err != nil {
		t.Fatal(err)
	}
	return in, boot
}

// genericBuilt is the target path dracut is asked to write a generic
// image to, "" for any other command.
func genericBuilt(in *installer, args []string) string {
	for i, a := range args {
		if a == "--force" && i+1 < len(args) && strings.HasSuffix(args[i+1], "-generic.img") {
			return filepath.Join(in.opts.Root, args[i+1])
		}
	}
	return ""
}

func TestHostonlyInitramfsOnAPlainInstall(t *testing.T) {
	var r recorder
	in, _ := hostonlyTarget(t, &r)
	in.opts.Runner = func(args []string) error {
		if path := genericBuilt(in, args); path != "" {
			os.WriteFile(path, []byte("BUILT"), 0o600)
		}
		return r.run(args)
	}
	if err := in.bootloader(); err != nil {
		t.Fatal(err)
	}

	// The generic image is built by dracut as the kernel hook builds it,
	// not base-install's image copied.
	if got := readTarget(t, in, "boot/initramfs-7.3.0_1-generic.img"); got != "BUILT" {
		t.Errorf("generic image = %q, want the one dracut built", got)
	}
	want := "chroot " + in.opts.Root + " dracut --no-hostonly --omit drm --force /boot/initramfs-7.3.0_1-generic.img 7.3.0_1"
	if !strings.Contains(r.flat(), want+"\n") {
		t.Errorf("no generic build %q in:\n%s", want, r.flat())
	}
	if g, h := strings.Index(r.flat(), want), strings.Index(r.flat(), "--regenerate-all"); g > h {
		t.Errorf("generic built at %d, after the hostonly rebuild at %d: it would be built from the hostonly drop-in's machine", g, h)
	}

	conf := readTarget(t, in, hostonlyDracutConf)
	for _, want := range []string{`hostonly="yes"`, `hostonly_mode="strict"`, `hostonly_cmdline="no"`} {
		if !strings.Contains(conf, want) {
			t.Errorf("dracut drop-in lacks %s:\n%s", want, conf)
		}
	}
	for _, rel := range []string{genericInstallHook, genericRemoveHook, genericGrubScript} {
		fi, err := os.Stat(filepath.Join(in.opts.Root, rel))
		if err != nil || fi.Mode().Perm() != 0o755 {
			t.Errorf("%s: %v %v", rel, fi, err)
			continue
		}
		if out, err := exec.Command("sh", "-n", filepath.Join(in.opts.Root, rel)).CombinedOutput(); err != nil {
			t.Errorf("%s does not parse: %v %s", rel, err, out)
		}
	}

	// The rebuild comes before grub-mkconfig, which lists the generic entry.
	flat := r.flat()
	re, mk := strings.Index(flat, "dracut --regenerate-all --force"), strings.Index(flat, "grub-mkconfig")
	if re < 0 || mk < 0 || re > mk {
		t.Errorf("rebuild at %d, grub-mkconfig at %d:\n%s", re, mk, flat)
	}
}

// An install resumed at the bootloader keeps the generic image it kept
// the first time: the image under the plain name is the hostonly one by
// then, and must not take its place.
func TestHostonlyInitramfsResumedKeepsTheGeneric(t *testing.T) {
	var r recorder
	in, boot := hostonlyTarget(t, &r)
	os.WriteFile(filepath.Join(boot, "initramfs-7.3.0_1-generic.img"), []byte("KEPT"), 0o600)
	if err := in.bootloader(); err != nil {
		t.Fatal(err)
	}
	if got := readTarget(t, in, "boot/initramfs-7.3.0_1-generic.img"); got != "KEPT" {
		t.Errorf("generic image replaced: %q", got)
	}
}

// Asked for generic, or on a root hostonly does not apply to, nothing of
// it is written and the initramfs is not rebuilt for it.
func TestHostonlyInitramfsNotApplied(t *testing.T) {
	for name, set := range map[string]func(*installer){
		"generic": func(in *installer) { in.cfg.Initramfs = "generic" },
		"dkms":    func(in *installer) { in.opts.Packages = []string{"base-system", "nvidia-dkms"} },
		"no dracut": func(in *installer) {
			os.Remove(filepath.Join(in.opts.Root, "usr", "bin", "dracut"))
		},
	} {
		var r recorder
		in, boot := hostonlyTarget(t, &r)
		set(in)
		if err := in.bootloader(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, rel := range []string{hostonlyDracutConf, genericInstallHook, genericGrubScript} {
			if _, err := os.Stat(filepath.Join(in.opts.Root, rel)); err == nil {
				t.Errorf("%s: %s written", name, rel)
			}
		}
		if _, err := os.Stat(filepath.Join(boot, "initramfs-7.3.0_1-generic.img")); err == nil {
			t.Errorf("%s: generic copy made", name)
		}
	}
	in := &installer{cfg: twoPartConfig()}
	if in.hostonlyApplies(true) {
		t.Error("applied to an encrypted root")
	}
}

// No initramfs in /boot: nothing to keep generic, so nothing is changed,
// and the log says so.
func TestHostonlyInitramfsWithoutAnImage(t *testing.T) {
	var r recorder
	in, boot := hostonlyTarget(t, &r)
	os.Remove(filepath.Join(boot, "initramfs-7.3.0_1.img"))
	var log bytes.Buffer
	in.opts.Log = &log
	if err := in.bootloader(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(in.opts.Root, hostonlyDracutConf)); err == nil {
		t.Error("dracut drop-in written with no image")
	}
	if !strings.Contains(log.String(), "no initramfs") {
		t.Errorf("log = %q", log.String())
	}
}

// A generic image dracut cannot build is base-install's image instead,
// with a warning: the boot menu's generic entry still boots this machine.
func TestHostonlyInitramfsGenericBuildFails(t *testing.T) {
	var r recorder
	in, boot := hostonlyTarget(t, &r)
	in.opts.Runner = r.failOn("--no-hostonly")
	var log bytes.Buffer
	in.opts.Log = &log
	if err := in.bootloader(); err != nil {
		t.Fatalf("a failed generic build failed the install: %v", err)
	}
	if got := readTarget(t, in, "boot/initramfs-7.3.0_1-generic.img"); got != "GENERIC" {
		t.Errorf("generic image = %q, want base-install's", got)
	}
	if fi, err := os.Stat(filepath.Join(boot, "initramfs-7.3.0_1-generic.img")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("generic image mode: %v %v", fi, err)
	}
	if !strings.Contains(log.String(), "warning: the generic initramfs for 7.3.0_1 could not be built") {
		t.Errorf("log = %q", log.String())
	}
	// The hostonly rebuild still runs.
	if !strings.Contains(r.flat(), "--regenerate-all") {
		t.Errorf("no hostonly rebuild:\n%s", r.flat())
	}
}

// A rebuild that fails leaves the system as base-install did: the generic
// image under its own name, no drop-in for a later rebuild to read, and a
// warning; the install goes on.
func TestHostonlyInitramfsRebuildFails(t *testing.T) {
	var r recorder
	in, boot := hostonlyTarget(t, &r)
	// A dracut that wrote part of the image before it failed.
	fail := r.failOn("--regenerate-all")
	in.opts.Runner = func(args []string) error {
		if strings.Contains(strings.Join(args, " "), "--regenerate-all") {
			os.WriteFile(filepath.Join(boot, "initramfs-7.3.0_1.img"), []byte("HALF"), 0o600)
		}
		return fail(args)
	}
	var log bytes.Buffer
	in.opts.Log = &log
	if err := in.bootloader(); err != nil {
		t.Fatalf("a failed hostonly rebuild failed the install: %v", err)
	}
	if got := readTarget(t, in, "boot/initramfs-7.3.0_1.img"); got != "GENERIC" {
		t.Errorf("image = %q, want the generic one back", got)
	}
	if _, err := os.Stat(filepath.Join(in.opts.Root, hostonlyDracutConf)); err == nil {
		t.Error("dracut drop-in left behind")
	}
	if !strings.Contains(log.String(), "warning: the hostonly initramfs could not be built") {
		t.Errorf("log = %q", log.String())
	}
	if !strings.Contains(r.flat(), "grub-mkconfig") {
		t.Errorf("the install stopped:\n%s", r.flat())
	}
}

// The kernel hooks, run as Void runs them: from the root, with the
// package name and version. The install hook builds a generic image with
// dracut's hostonly turned off; the remove hook takes it away.
func TestGenericInitramfsKernelHooks(t *testing.T) {
	root := t.TempDir()
	for _, f := range []struct{ rel, content string }{
		{genericInstallHook, genericInstall},
		{genericRemoveHook, genericRemove},
	} {
		if err := writeTargetFile(root, f.rel, []byte(f.content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.MkdirAll(filepath.Join(root, "usr", "bin"), 0o755)
	os.MkdirAll(filepath.Join(root, "boot"), 0o755)
	// A dracut that records its arguments.
	os.WriteFile(filepath.Join(root, "usr", "bin", "dracut"),
		[]byte("#!/bin/sh\necho \"$@\" > dracut.args\n"), 0o755)

	run := func(rel string) {
		t.Helper()
		cmd := exec.Command(filepath.Join(root, rel), "linux7.3", "7.3.0_1")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", rel, err, out)
		}
	}
	run(genericInstallHook)
	args, _ := os.ReadFile(filepath.Join(root, "dracut.args"))
	if got := strings.TrimSpace(string(args)); got != "--no-hostonly --omit drm --force boot/initramfs-7.3.0_1-generic.img 7.3.0_1" {
		t.Errorf("dracut %s", got)
	}

	img := filepath.Join(root, "boot", "initramfs-7.3.0_1-generic.img")
	os.WriteFile(img, nil, 0o600)
	run(genericRemoveHook)
	if _, err := os.Stat(img); err == nil {
		t.Error("generic image left after the kernel was removed")
	}
}

func TestWriteTargetFileRefusesAFileForADirectory(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "etc"), nil, 0o644) // etc is a file
	if err := writeTargetFile(root, "etc/grub.d/x", nil, 0o644); err == nil {
		t.Error("wrote under a file")
	}
}
