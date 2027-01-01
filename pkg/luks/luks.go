// Package luks encrypts partitions with LUKS, via cryptsetup.
//
// clr-installer does the same thing with cryptsetup; the parameters here
// are cryptsetup's modern defaults (LUKS2, aes-xts-plain64) rather than
// clr's pinned older ones. The passphrase is always fed on stdin, so it
// never appears in a process's argument list.
//
// The mechanism: luksFormat the raw partition, luksOpen it to a mapper
// device, and from then on the filesystem is made and mounted on that
// mapper (storage.Partition.EffectiveDevice). The installed system
// unlocks it from /etc/crypttab (CrypttabLine), and for the root device
// also from a rd.luks.uuid kernel argument.
package luks

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/sunlightlinux/slinstaller/pkg/storage"
)

// FormatArgs and OpenArgs build the cryptsetup commands. The trailing
// "-" tells cryptsetup to read the passphrase from stdin.
//
// grubCompat formats with pbkdf2 instead of the LUKS2 argon2id default:
// GRUB can only unlock a container whose key derivation is pbkdf2, so the
// volume GRUB itself must open to read the kernel (an encrypted /boot) is
// formatted that way. Other volumes keep the stronger argon2id default.
func FormatArgs(device string, grubCompat bool) []string {
	args := []string{"cryptsetup", "--batch-mode", "luksFormat"}
	if grubCompat {
		args = append(args, "--pbkdf", "pbkdf2")
	}
	return append(args, device, "-")
}

func OpenArgs(device, name string) []string {
	return []string{"cryptsetup", "--batch-mode", "luksOpen", device, name, "-"}
}

// Format creates a LUKS volume on device with the given passphrase. out
// receives the command echo and cryptsetup's output (nil means stderr); a
// front-end that renders the install itself passes its own writer so the
// output does not leak onto the terminal. grubCompat selects a GRUB-
// readable key derivation (see FormatArgs).
func Format(device, passphrase string, out io.Writer, grubCompat bool) error {
	return run(FormatArgs(device, grubCompat), passphrase, out)
}

// Open unlocks device to /dev/mapper/<name> with the passphrase. See
// Format for out.
func Open(device, name, passphrase string, out io.Writer) error {
	return run(OpenArgs(device, name), passphrase, out)
}

// AddKey adds keyfile as a second key slot on device, authenticating with
// the existing passphrase (read from stdin). It lets the initramfs unlock
// the volume with the keyfile instead of a second passphrase prompt, when
// /boot is encrypted and the keyfile rides inside the (encrypted) initramfs.
//
// The new slot uses pbkdf2 at the fewest iterations cryptsetup allows. The
// key is 2048 random bytes, which no key derivation makes any harder to
// guess, while argon2id's cost — seconds and up to a gigabyte of memory —
// was paid on every volume at install and again at every boot.
func AddKey(device, keyfile, passphrase string, out io.Writer) error {
	args := []string{"cryptsetup", "--batch-mode", "--key-file=-",
		"--pbkdf=pbkdf2", "--pbkdf-force-iterations=1000", "luksAddKey", device, keyfile}
	return run(args, passphrase, out)
}

// BindTPM2 adds a key slot on device that the machine's TPM 2.0 opens while
// the PCRs named ("7", "0,7") hold what they hold now. It is clevis's, run
// in the installed system at root, and its dracut module unlocks the volume
// at boot. The passphrase's own slot stays.
func BindTPM2(root, device, pcrs, passphrase string, out io.Writer) error {
	return run([]string{"chroot", root, "clevis", "luks", "bind", "-y", "-k", "-", "-d", device,
		"tpm2", `{"pcr_bank":"sha256","pcr_ids":"` + pcrs + `"}`}, passphrase, out)
}

// BoundToTPM2 reports whether device has such a slot already.
func BoundToTPM2(root, device string) bool {
	out, err := exec.Command("chroot", root, "clevis", "luks", "list", "-d", device).Output()
	return err == nil && strings.Contains(string(out), " tpm2 ")
}

// KeyOpens reports whether keyfile opens the LUKS volume on device, by a
// test open that maps nothing.
func KeyOpens(device, keyfile string) bool {
	return exec.Command("cryptsetup", "open", "--test-passphrase", "--key-file", keyfile, device).Run() == nil
}

func run(args []string, passphrase string, out io.Writer) error {
	if out == nil {
		out = os.Stderr
	}
	fmt.Fprintf(out, "    + %s\n", strings.Join(args, " "))
	c := exec.Command(args[0], args[1:]...)
	c.Stdin = strings.NewReader(passphrase)
	c.Stdout = out
	c.Stderr = out
	if err := c.Run(); err != nil {
		return fmt.Errorf("luks: %s: %w", subcommand(args), err)
	}
	return nil
}

// subcommand is the cryptsetup action in a command line — the first argument
// that is not an option — so a failure names what failed (luksFormat,
// luksOpen, luksAddKey) rather than a flag.
func subcommand(args []string) string {
	if args[0] == "chroot" {
		return "clevis luks bind"
	}
	for _, a := range args[1:] {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return args[0]
}

// UUID reads the LUKS UUID of a volume — the partition's UUID, which is
// what crypttab and the kernel rd.luks.uuid argument reference.
func UUID(device string) (string, error) {
	out, err := exec.Command("cryptsetup", "luksUUID", device).Output()
	if err != nil {
		return "", fmt.Errorf("luks: luksUUID %s: %w", device, storage.WithStderr(err))
	}
	return strings.TrimSpace(string(out)), nil
}

// CrypttabLine renders an /etc/crypttab entry that unlocks the volume at
// boot by its LUKS UUID. keyfile is the key source: a path when a keyfile
// unlocks it (an encrypted /boot, so the initramfs does not re-prompt), or
// empty for "none" (the passphrase is entered at boot).
func CrypttabLine(name, uuid, keyfile string) string {
	return CrypttabLineWith(name, uuid, keyfile, "")
}

// CrypttabLineWith is CrypttabLine with extra options (comma-separated,
// e.g. "discard") after "luks".
func CrypttabLineWith(name, uuid, keyfile, options string) string {
	key := "none"
	if keyfile != "" {
		key = keyfile
	}
	opts := "luks"
	if options != "" {
		opts += "," + options
	}
	return fmt.Sprintf("%s UUID=%s %s %s\n", name, uuid, key, opts)
}
