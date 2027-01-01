package controller

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sunlightlinux/slinstaller/pkg/config"
	"github.com/sunlightlinux/slinstaller/pkg/storage"
)

// tpm2-unlock binds the root's volume, with the passphrase on stdin and not
// among the arguments, puts clevis in the initramfs before it is rebuilt,
// and does not bind again what a first attempt bound.
func TestTPM2Unlock(t *testing.T) {
	for _, bound := range []bool{false, true} {
		dir := t.TempDir()
		list := ""
		if bound {
			list = `echo "1: tpm2 '{}'"`
		}
		fakeCryptsetup(t)
		fakeBin(t, map[string]string{"chroot": `case "$*" in *"luks list"*) ` + list + `;; *) echo "$*" >> "` + dir + `/args"; cat >> "` + dir + `/stdin";; esac; :`})
		home := &config.Media{Name: "sda3", Type: "crypt", FsType: "ext4", Mountpoint: "/home"}
		cfg := cryptConfig("/boot", home)
		cfg.TPM2Unlock = true
		var r recorder
		in := stagedInstaller(t, cfg, &r)
		in.opts.Passphrase = "the passphrase"
		mkTarget(t, in, "etc", "default")
		if err := in.bootloader(); err != nil {
			t.Fatal(err)
		}
		args, _ := os.ReadFile(filepath.Join(dir, "args"))
		stdin, _ := os.ReadFile(filepath.Join(dir, "stdin"))
		want := in.opts.Root + ` clevis luks bind -y -k - -d /dev/sda2 tpm2 {"pcr_bank":"sha256","pcr_ids":"7"}` + "\n"
		if bound {
			want = ""
		}
		if string(args) != want {
			t.Errorf("bound %v: ran %q, want %q", bound, args, want)
		}
		if !bound && string(stdin) != "the passphrase" {
			t.Errorf("stdin = %q", stdin)
		}
		if got := readTarget(t, in, "etc", "dracut.conf.d", "10-slinstaller-clevis-pin-tpm2.conf"); !strings.Contains(got, `add_dracutmodules+=" clevis-pin-tpm2 "`) {
			t.Errorf("dracut: %q", got)
		}
		if !strings.Contains(r.flat(), "xbps-reconfigure -fa") { // no dracut in this target
			t.Errorf("the initramfs was not rebuilt:\n%s", r.flat())
		}
	}
}

func TestCheckTPM2Layout(t *testing.T) {
	esp := storage.Partition{Device: "/dev/sda1", Filesystem: "vfat", Mountpoint: "/boot"}
	espOnly := esp
	espOnly.Mountpoint = "/boot/efi"
	root := storage.Partition{Device: "/dev/sda2", Filesystem: "ext4", Mountpoint: "/", Encrypted: true}
	plain := root
	plain.Encrypted = false
	for _, tc := range []struct {
		parts []storage.Partition
		want  string
	}{
		{[]storage.Partition{esp, root}, ""},
		{[]storage.Partition{esp, plain}, "root is not encrypted"},
		{[]storage.Partition{espOnly, root}, "/boot is encrypted"},
	} {
		if got := CheckTPM2Layout(&storage.Plan{Parts: tc.parts}); (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%+v: %q, want %q", tc.parts, got, tc.want)
		}
	}
}
