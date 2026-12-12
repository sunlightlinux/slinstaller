package controller

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sunlightlinux/slinstaller/pkg/config"
	"github.com/sunlightlinux/slinstaller/pkg/storage"
)

// bootableTarget lays down, under a temporary root, what a finished
// install of twoPartConfig leaves for the firmware: the loader on the ESP
// (/boot), a grub.cfg whose default entry boots the kernel with its
// initramfs, the root the fstab mounts, and slinit as init.
func bootableTarget(t *testing.T) (*installer, *bytes.Buffer) {
	t.Helper()
	root := t.TempDir()
	put := func(rel, content string, mode os.FileMode) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	put("boot/EFI/Sunlight/grubx64.efi", "GRUB", 0o644)
	put("boot/vmlinuz-7.3.0_1", "KERNEL", 0o644)
	put("boot/initramfs-7.3.0_1.img", "INITRAMFS", 0o644)
	put("boot/grub/grub.cfg", "set default=0\nmenuentry 'Sunlight OS' {\n"+
		"\tlinux /vmlinuz-7.3.0_1 root=UUID=aaaa-bbbb ro init=/usr/bin/slinit quiet\n"+
		"\tinitrd /intel-ucode.img /initramfs-7.3.0_1.img\n}\n", 0o600)
	put("boot/intel-ucode.img", "UCODE", 0o644)
	put("etc/fstab", "# made by slinstaller\nUUID=aaaa-bbbb / ext4 defaults 0 1\nUUID=CCCC /boot vfat defaults 0 2\n", 0o644)
	put("usr/bin/slinit", "#!/bin/sh\n", 0o755)
	// /sbin is /usr/bin, and init is slinit, as on Sunlight.
	if err := os.Symlink("usr/bin", filepath.Join(root, "sbin")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("slinit", filepath.Join(root, "usr/bin/init")); err != nil {
		t.Fatal(err)
	}

	cfg := twoPartConfig()
	plan, err := cfg.Plan()
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	return &installer{cfg: cfg, plan: plan, opts: Options{Root: root, Log: &log}}, &log
}

func TestVerifyBootableTarget(t *testing.T) {
	in, log := bootableTarget(t)
	if err := in.verify(); err != nil {
		t.Fatalf("verify: %v", err)
	}
	// What it found is said, with the paths as the installed system has
	// them, and the last initrd (not the microcode) as the initramfs.
	if got := log.String(); !strings.Contains(got, "verify: boots /boot/vmlinuz-7.3.0_1 with /boot/initramfs-7.3.0_1.img") {
		t.Errorf("log = %q", got)
	}
}

// Each break of the boot chain is named; all of them at once.
func TestVerifyNamesEveryBreak(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		breakIt    func(root string)
	}{
		{"no loader", "boot loader EFI/Sunlight/grubx64.efi is not on the EFI System Partition", func(r string) {
			os.Remove(filepath.Join(r, "boot/EFI/Sunlight/grubx64.efi"))
		}},
		{"empty loader", "boot loader EFI/Sunlight/grubx64.efi", func(r string) {
			os.WriteFile(filepath.Join(r, "boot/EFI/Sunlight/grubx64.efi"), nil, 0o644)
		}},
		{"no grub.cfg", "the boot menu: grub:", func(r string) {
			os.Remove(filepath.Join(r, "boot/grub/grub.cfg"))
		}},
		{"no kernel", "vmlinuz-7.3.0_1, named by", func(r string) {
			os.Remove(filepath.Join(r, "boot/vmlinuz-7.3.0_1"))
		}},
		{"empty kernel", "kernel /boot/vmlinuz-7.3.0_1 is empty", func(r string) {
			os.WriteFile(filepath.Join(r, "boot/vmlinuz-7.3.0_1"), nil, 0o644)
		}},
		{"no initramfs", "initramfs-7.3.0_1.img, named by", func(r string) {
			os.Remove(filepath.Join(r, "boot/initramfs-7.3.0_1.img"))
		}},
		{"empty initramfs", "initramfs /boot/initramfs-7.3.0_1.img is empty", func(r string) {
			os.WriteFile(filepath.Join(r, "boot/initramfs-7.3.0_1.img"), nil, 0o644)
		}},
		{"no initrd line", "loads no initramfs", func(r string) {
			os.WriteFile(filepath.Join(r, "boot/grub/grub.cfg"), []byte("menuentry x {\n\tlinux /vmlinuz-7.3.0_1 root=UUID=aaaa-bbbb\n}\n"), 0o600)
		}},
		{"root of another filesystem", "mounts root=UUID=dead-beef, but the fstab's / is UUID=aaaa-bbbb", func(r string) {
			os.WriteFile(filepath.Join(r, "etc/fstab"), []byte("UUID=aaaa-bbbb / ext4 defaults 0 1\n"), 0o644)
			os.WriteFile(filepath.Join(r, "boot/grub/grub.cfg"), []byte("menuentry x {\n\tlinux /vmlinuz-7.3.0_1 root=UUID=dead-beef\n\tinitrd /initramfs-7.3.0_1.img\n}\n"), 0o600)
		}},
		{"no init", "init=/usr/bin/slinit, which is not a program", func(r string) {
			os.Remove(filepath.Join(r, "usr/bin/slinit"))
		}},
		{"init not executable", "init=/usr/bin/slinit, which is not a program", func(r string) {
			os.Chmod(filepath.Join(r, "usr/bin/slinit"), 0o644)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, _ := bootableTarget(t)
			tc.breakIt(in.opts.Root)
			err := in.verify()
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "would not boot") {
				t.Errorf("verify = %v, want %q", err, tc.want)
			}
		})
	}

	in, _ := bootableTarget(t)
	os.Remove(filepath.Join(in.opts.Root, "boot/EFI/Sunlight/grubx64.efi"))
	os.Remove(filepath.Join(in.opts.Root, "usr/bin/slinit"))
	err := in.verify()
	if err == nil || strings.Count(err.Error(), "\n  - ") != 2 || !strings.Contains(err.Error(), "--resume-from bootloader") {
		t.Errorf("two breaks: %v", err)
	}
}

// What verify leaves alone: a root named by device (LVM's
// /dev/mapper/...), a case difference in a UUID, an fstab without a /, no
// init= (the system's own /sbin/init), and the removable path when the
// config did not ask for it.
func TestVerifyAccepts(t *testing.T) {
	in, _ := bootableTarget(t)
	r := in.opts.Root
	os.WriteFile(filepath.Join(r, "boot/grub/grub.cfg"), []byte("menuentry x {\n\tlinux /vmlinuz-7.3.0_1 root=/dev/mapper/vg0-root ro\n\tinitrd /initramfs-7.3.0_1.img\n}\n"), 0o600)
	if err := in.verify(); err != nil {
		t.Errorf("root by device: %v", err)
	}
	os.WriteFile(filepath.Join(r, "boot/grub/grub.cfg"), []byte("menuentry x {\n\tlinux /vmlinuz-7.3.0_1 root=UUID=AAAA-BBBB ro\n\tinitrd /initramfs-7.3.0_1.img\n}\n"), 0o600)
	if err := in.verify(); err != nil {
		t.Errorf("UUID case: %v", err)
	}
	os.WriteFile(filepath.Join(r, "etc/fstab"), []byte("# nothing at /\n#UUID=x / ext4 defaults 0 1\n"), 0o644)
	if err := in.verify(); err != nil {
		t.Errorf("fstab without /: %v", err)
	}
}

// Without init=, the kernel starts /sbin/init: it has to be a program in
// the installed system.
func TestVerifyInitWithoutArgument(t *testing.T) {
	in, _ := bootableTarget(t)
	r := in.opts.Root
	os.WriteFile(filepath.Join(r, "boot/grub/grub.cfg"), []byte("menuentry x {\n\tlinux /vmlinuz-7.3.0_1 root=UUID=aaaa-bbbb ro\n\tinitrd /initramfs-7.3.0_1.img\n}\n"), 0o600)
	if err := in.verify(); err != nil {
		t.Errorf("/sbin/init is slinit: %v", err)
	}
	os.Remove(filepath.Join(r, "usr/bin/init"))
	if err := in.verify(); err == nil || !strings.Contains(err.Error(), "names no init=, and /sbin/init is not a program") {
		t.Errorf("no /sbin/init passed: %v", err)
	}
	// A link out of the target leads nowhere there.
	os.Symlink("/bin/sh", filepath.Join(r, "usr/bin/init"))
	if err := in.verify(); err == nil || !strings.Contains(err.Error(), "/sbin/init is not a program") {
		t.Errorf("a link out of the target passed: %v", err)
	}
}

// The init= is looked for in the installed system: an absolute link there
// leads to the target's own file, never the live system's.
func TestVerifyInitThroughTargetLink(t *testing.T) {
	in, _ := bootableTarget(t)
	r := in.opts.Root
	os.Remove(filepath.Join(r, "usr/bin/slinit"))
	// /usr/bin/slinit -> /bin/sh: on the live system /bin/sh exists; in
	// the target it does not.
	if err := os.Symlink("/bin/sh", filepath.Join(r, "usr/bin/slinit")); err != nil {
		t.Fatal(err)
	}
	if err := in.verify(); err == nil || !strings.Contains(err.Error(), "init=/usr/bin/slinit") {
		t.Errorf("a link out of the target passed: %v", err)
	}
	os.MkdirAll(filepath.Join(r, "bin"), 0o755)
	os.WriteFile(filepath.Join(r, "bin/sh"), []byte("#!"), 0o755)
	if err := in.verify(); err != nil {
		t.Errorf("a link inside the target: %v", err)
	}
}

// The removable copy is checked when the config asks for it.
func TestVerifyRemovableLoader(t *testing.T) {
	in, _ := bootableTarget(t)
	in.cfg.Bootloader = &config.Bootloader{Removable: true}
	if err := in.verify(); err == nil || !strings.Contains(err.Error(), "EFI/BOOT/BOOTX64.EFI") {
		t.Errorf("removable missing: %v", err)
	}
	os.MkdirAll(filepath.Join(in.opts.Root, "boot/EFI/BOOT"), 0o755)
	os.WriteFile(filepath.Join(in.opts.Root, "boot/EFI/BOOT/BOOTX64.EFI"), []byte("GRUB"), 0o644)
	if err := in.verify(); err != nil {
		t.Errorf("removable present: %v", err)
	}
}

func TestCmdlineArgTakesTheLast(t *testing.T) {
	if got := cmdlineArg("root=UUID=a init=/x ro init=/y initrd=z", "init"); got != "/y" {
		t.Errorf("init = %q", got)
	}
	if got := cmdlineArg("rootwait ro", "root"); got != "" {
		t.Errorf("root = %q", got)
	}
}

// A key file /etc/crypttab names must be in the installed system, and be
// root's alone; "none", a device and a key on another device are not
// files of the target.
func TestVerifyCrypttabKeys(t *testing.T) {
	in, _ := bootableTarget(t)
	root := in.opts.Root
	tab := "# comment\n#old UUID=9 /etc/old.key luks\nluks-home UUID=1111 /etc/cryptkeys/slinstaller.key luks\n" +
		"luks-data UUID=2222 none luks\nswap /dev/sda2 /dev/urandom swap\n" +
		"usb UUID=3333 /key.bin:UUID=4444 luks\n"
	if err := os.WriteFile(filepath.Join(root, "etc/crypttab"), []byte(tab), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := crypttabKeys(root); !slices.Equal(got, []string{"/etc/cryptkeys/slinstaller.key"}) {
		t.Errorf("crypttabKeys = %q", got)
	}
	err := in.verify()
	if err == nil || !strings.Contains(err.Error(), "/etc/crypttab opens a volume with /etc/cryptkeys/slinstaller.key, which is not a key file") {
		t.Fatalf("missing key: %v", err)
	}
	key := filepath.Join(root, "etc/cryptkeys/slinstaller.key")
	os.MkdirAll(filepath.Dir(key), 0o700)
	if err := os.WriteFile(key, []byte("KEY"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A key others can read is said, not refused.
	log := in.opts.Log.(*bytes.Buffer)
	if err := in.verify(); err != nil || !strings.Contains(log.String(), "warning: the key file /etc/cryptkeys/slinstaller.key can be read by users other than root (mode 0644)") {
		t.Fatalf("readable key: %v\n%s", err, log)
	}
	log.Reset()
	if err := os.Chmod(key, 0o640); err != nil { // the group's read is a reader too
		t.Fatal(err)
	}
	if err := in.verify(); err != nil || !strings.Contains(log.String(), "(mode 0640)") {
		t.Fatalf("group-readable key: %v\n%s", err, log)
	}
	log.Reset()
	if err := os.Chmod(key, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := in.verify(); err != nil || strings.Contains(log.String(), "warning") {
		t.Fatalf("root's key: %v\n%s", err, log)
	}
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, nil, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := in.verify(); err == nil {
		t.Error("an empty key file passed")
	}
}

// /boot on a btrfs subvolume of its own: grub.cfg names /@boot/…, which
// verify finds where the plan mounts that subvolume.
func TestVerifyBootSubvolume(t *testing.T) {
	in, _ := bootableTarget(t)
	cfgPath := filepath.Join(in.opts.Root, "boot/grub/grub.cfg")
	b, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(strings.ReplaceAll(string(b), " /", " /@boot/")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := in.verify(); err == nil {
		t.Fatal("verify passed without the subvolume in the plan")
	}
	for i := range in.plan.Parts {
		if in.plan.Parts[i].Mountpoint == "/" {
			in.plan.Parts[i].Subvolumes = []storage.Subvolume{{Name: "@", Mountpoint: "/"}, {Name: "@boot", Mountpoint: "/boot"}}
		}
	}
	if err := in.verify(); err != nil {
		t.Fatalf("verify: %v", err)
	}
}
