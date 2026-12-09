// Package tui is the interactive front-end: it asks a few questions and
// builds a config, which the controller then installs.
//
// Like every front-end, it only produces a config.Config (and, for an
// encrypted layout, the passphrase) — it performs no installation step
// itself. It is a plain prompt flow rather than a full-screen UI: that is
// enough to choose a disk, a layout and the basics, it has no
// dependencies, and it works over a serial console, where a full-screen
// TUI would not. The config it produces is the same one a file would.
package tui

import (
	"bufio"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"

	"github.com/sunlightlinux/slinstaller/pkg/blockdev"
	"github.com/sunlightlinux/slinstaller/pkg/config"
	"github.com/sunlightlinux/slinstaller/pkg/storage"
	"github.com/sunlightlinux/slinstaller/pkg/system"
)

// rootFilesystems are the choices offered for the root partition.
var rootFilesystems = []string{"ext4", "btrfs", "xfs", "f2fs"}

// Run asks the operator for a target disk and a layout and returns the
// config to install, plus the LUKS passphrase when the root is encrypted
// (empty otherwise). Prompts go to w; answers are read from in.
func Run(in *bufio.Reader, w io.Writer) (*config.Config, string, error) {
	return RunText(in, w, TextOptions{})
}

// TextOptions are the command-line flags the text flow's checks follow.
type TextOptions struct {
	// Force is --force-destructive: without it, a disk whose wipe would
	// break an array, pool or volume group that also uses another disk is
	// refused when it is picked, as the installer refuses it after the
	// questions.
	Force bool
	// SkipSize is --skip-validation-size or --skip-validation-all: without
	// it, a swap that leaves the root less than its minimum is asked
	// again, as the installer's fit check refuses it after the questions.
	SkipSize bool
	// Edition is --edition: what is installed, "" for Minimal Server.
	// This flow does not ask (a serial harness answers by order); it says
	// it in the summary.
	Edition string
}

// RunText is Run with the command line's options.
func RunText(in *bufio.Reader, w io.Writer, opts TextOptions) (*config.Config, string, error) {
	disks, err := listDisks(w)
	if err != nil {
		return nil, "", err
	}
	var disk blockdev.Device
	for {
		n, err := promptIndex(in, w, "Install to which disk", len(disks))
		if err != nil {
			return nil, "", err
		}
		disk = disks[n-1]
		if opts.Force {
			break
		}
		devs, vgs, known := machineVolumes()
		shared := blockdev.Shared(devs, disk.Path, []string{disk.Path}, vgs)
		shared = append(shared, blockdev.SharedMembers(devs, []string{disk.Path})...)
		if !known {
			// As the installer refuses it after the questions.
			shared = append(shared, blockdev.UnknownGroups(devs, []string{disk.Path})...)
		}
		if len(shared) == 0 {
			break
		}
		fmt.Fprintf(w, "  wiping %s would break other disks: %s - choose another disk, or start the installer with --force-destructive\n",
			disk.Path, strings.Join(shared, "; "))
	}
	fmt.Fprintf(w, "\nSelected %s (%s %s) - it will be ERASED.\n\n", disk.Path, gib(disk.Size), disk.Model)

	fs := promptChoice(in, w, "Root filesystem", rootFilesystems, "ext4")

	encrypt := promptYesNo(in, w, "Encrypt the root partition?", false)
	passphrase := ""
	if encrypt {
		if passphrase, err = PromptNewPassphrase(in, w); err != nil {
			return nil, "", err
		}
	}

	swap := promptChoice(in, w, "Swap", []string{"partition", "file", "none"}, "partition")
	swapSize := ""
	// Size and hostname are checked here, asked again until right: checked
	// only once everything had been asked, a typo ended the flow. (An ended
	// input gives the default, which is valid, so these loops end.)
	// And that the swap leaves the root its minimum of the disk, as the
	// installer's fit check wants: refused there, after the password.
	validSwap := func(size string) error {
		if err := config.ValidSwapSize(size); err != nil || opts.SkipSize {
			return err
		}
		c := assemble(assembly{Disk: disk.Name, RootFS: fs, Encrypt: encrypt, Swap: swap, SwapSize: size, Edition: opts.Edition})
		plan, err := c.Plan()
		if err != nil {
			return nil // the installer's validation says what is wrong
		}
		rootMin, rootLabel := c.RootMinimum()
		return plan.CheckFit(func(d string) (uint64, bool) { return disk.Size, d == disk.Path }, rootMin, rootLabel)
	}
	// (The default need not fit a small disk: an ended input ends the flow
	// here, or the default was asked again for ever.)
	if swap != "none" {
		var rerr error
		swapSize, rerr = promptDefaultErr(in, w, "Swap size", "2G")
		for err := validSwap(swapSize); err != nil; err = validSwap(swapSize) {
			if rerr != nil {
				return nil, "", ErrNoInput
			}
			fmt.Fprintf(w, "  %v, try again\n", err)
			swapSize, rerr = promptDefaultErr(in, w, "Swap size", "2G")
		}
	}

	hostname := promptDefault(in, w, "Hostname", "sunlight")
	for err := config.ValidHostname(hostname); err != nil; err = config.ValidHostname(hostname) {
		fmt.Fprintf(w, "  %v, try again\n", err)
		hostname = promptDefault(in, w, "Hostname", "sunlight")
	}
	// The account is checked as the full-screen form checks it.
	login := promptDefault(in, w, "Username", "user")
	for err := config.ValidLogin(login); err != nil; err = config.ValidLogin(login) {
		fmt.Fprintf(w, "  %v, try again\n", err)
		login = promptDefault(in, w, "Username", "user")
	}
	pw, err := promptValidSecret(in, w, "Password for "+login, func(s string) error {
		if err := config.ValidPassword(s); err != nil {
			return err
		}
		return config.WeakSecret(s, login, hostname)
	})
	if err != nil {
		return nil, "", err
	}
	hash, err := cryptHash(pw)
	if err != nil {
		return nil, "", err
	}

	// The live system's settings, as the full-screen installer starts
	// from them; this flow does not ask (a serial harness answers its
	// questions by their order), so they are shown in the summary.
	tz, keymap, lang := liveLocale()
	cfg := assemble(assembly{
		Disk: disk.Name, RootFS: fs, Encrypt: encrypt,
		Swap: swap, SwapSize: swapSize,
		Hostname: hostname, Login: login, PassHash: hash,
		Timezone: tz, Keyboard: keymap, Language: lang, Edition: opts.Edition,
	})

	// Keep the live system's consoles for the installed one, as the
	// full-screen wizard does. This flow is the one that runs over a serial
	// console, where an install without console= comes up with no console.
	consoles := system.DetectConsoles()
	mirrorConsoles(cfg, consoles)

	summarise(w, disk, fs, encrypt, swap, swapSize, hostname, login)
	fmt.Fprintf(w, "  Locale:      %s, keyboard %s, %s (as this system)\n", cfg.Language, cfg.Keyboard, cfg.Timezone)
	fmt.Fprintf(w, "  Edition:     %s\n", editionTitle(cfg.Edition))
	fmt.Fprintf(w, "  Kernel:      %s profile\n", cfg.KernelProfile)
	if len(consoles) > 0 {
		fmt.Fprintf(w, "  Console:     %s (kept from this system)\n", strings.Join(consoles, " "))
	}
	fmt.Fprintln(w)
	if !promptYesNo(in, w, "Proceed with this layout?", false) {
		return nil, "", fmt.Errorf("cancelled")
	}
	return cfg, passphrase, nil
}

func listDisks(w io.Writer) ([]blockdev.Device, error) {
	devs, err := blockdev.List()
	if err != nil {
		return nil, err
	}
	// Only disks nothing on the running system uses: not the live medium,
	// nothing mounted, no active swap.
	disks := blockdev.Available(devs)
	if len(disks) == 0 {
		return nil, fmt.Errorf("tui: no disk to install to (disks that are mounted, in use as swap or the live medium are not offered)")
	}
	fmt.Fprintln(w, "Disks:")
	for i, d := range disks {
		// The size too: a virtio disk has no model, and two alike are
		// told apart by it.
		fmt.Fprintf(w, "  %d) %-14s %-8s %s\n", i+1, d.Path, gib(d.Size), d.Model)
	}
	return disks, nil
}

// assembly is the answers Run collected; assemble turns it into a config.
type assembly struct {
	Disk, RootFS    string
	Encrypt         bool
	Swap, SwapSize  string
	Hostname, Login string
	PassHash        string
	// Timezone, Keyboard and Language; empty is UTC, us and en_US.UTF-8.
	Timezone, Keyboard, Language string
	Edition                      string // "" is the default edition
}

// partDevName is the bare partition name for partition n on a disk
// (sda -> sda1, nvme0n1 -> nvme0n1p1).
func partDevName(disk string, n int) string {
	return strings.TrimPrefix(storage.PartitionName("/dev/"+disk, n), "/dev/")
}

// assemble builds the config for the chosen layout: an ESP, an optional
// swap partition, and a root (encrypted or not) that fills the disk, plus
// the identity and a single admin account. Separate from the prompting so
// it can be tested.
func assemble(a assembly) *config.Config {
	n := 0
	part := func() string {
		n++
		return strings.TrimPrefix(storage.PartitionName("/dev/"+a.Disk, n), "/dev/")
	}

	children := []*config.Media{
		{Name: part(), Type: "part", FsType: "vfat", Mountpoint: "/boot", Size: storage.DefaultESPSize},
	}
	// With encryption the swap partition is encrypted too: plain, it
	// held in the clear what the encrypted root keeps from the disk. It
	// is unlocked at boot with a key on the root, without a second prompt.
	rootType := "part"
	if a.Encrypt {
		rootType = "crypt"
	}
	if a.Swap == "partition" {
		children = append(children, &config.Media{Name: part(), Type: rootType, FsType: "swap", Size: a.SwapSize})
	}
	children = append(children, &config.Media{Name: part(), Type: rootType, FsType: a.RootFS, Mountpoint: "/"})

	cfg := &config.Config{
		TargetMedia: []*config.Media{{Name: a.Disk, Type: "disk", Children: children}},
		Hostname:    a.Hostname,
		Keyboard:    orDefault(a.Keyboard, defaultKeymap),
		Language:    orDefault(a.Language, defaultLanguage),
		Timezone:    orDefault(a.Timezone, defaultTimezone),
		Users:       []*config.User{{Login: a.Login, Password: a.PassHash, Admin: true}},
		// The same kernel command line the full-screen wizard starts from:
		// this flow has no kernel section, so the default is all it offers.
		KernelProfile: defaultKernelProfile,
		KernelArguments: &config.KernelArguments{
			Add: strings.Fields(kernelProfileByName(defaultKernelProfile).args),
		},
	}
	if a.Swap == "file" {
		cfg.SwapFileSize = a.SwapSize
	}
	if a.Edition != config.EditionMinimalServer {
		cfg.Edition = a.Edition
	}
	return cfg
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// mirrorConsoles adds the live system's console= arguments to the config's
// kernel command line, skipping any it already has.
func mirrorConsoles(cfg *config.Config, consoles []string) {
	if len(consoles) == 0 {
		return
	}
	if cfg.KernelArguments == nil {
		cfg.KernelArguments = &config.KernelArguments{}
	}
	for _, c := range consoles {
		if !containsStr(cfg.KernelArguments.Add, c) {
			cfg.KernelArguments.Add = append(cfg.KernelArguments.Add, c)
		}
	}
}

func summarise(w io.Writer, disk blockdev.Device, fs string, encrypt bool, swap, swapSize, hostname, login string) {
	enc := "no"
	if encrypt {
		enc = "yes (LUKS)"
	}
	sw := "none"
	switch swap {
	case "partition":
		sw = swapSize + " partition"
		if encrypt {
			sw += " (LUKS, unlocked with the root)"
		}
	case "file":
		sw = swapSize + " file"
	}
	fmt.Fprintf(w, "\n  Disk:        %s, %s %s (ERASED)\n", disk.Path, gib(disk.Size), disk.Model)
	fmt.Fprintf(w, "  Root:        %s, fills the disk\n", fs)
	fmt.Fprintf(w, "  Encryption:  %s\n", enc)
	fmt.Fprintf(w, "  Swap:        %s\n", sw)
	fmt.Fprintf(w, "  Hostname:    %s\n", hostname)
	fmt.Fprintf(w, "  Admin user:  %s\n", login)
}

// cryptHash turns a plaintext password into a crypt(3) SHA-512 hash with
// openssl, feeding it on stdin so it never appears in the process list.
// CryptHash returns the SHA-512 crypt(3) hash of a password, the form a
// config's users carry (--genpass prints it).
func CryptHash(pass string) (string, error) { return cryptHash(pass) }

func cryptHash(pass string) (string, error) {
	cmd := exec.Command("openssl", "passwd", "-6", "-stdin")
	cmd.Stdin = strings.NewReader(pass + "\n")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("tui: hashing password with openssl: %w", storage.WithStderr(err))
	}
	return strings.TrimSpace(string(out)), nil
}

func promptDefault(in *bufio.Reader, w io.Writer, label, def string) string {
	s, _ := promptDefaultErr(in, w, label, def)
	return s
}

// promptDefaultErr is promptDefault that also says when the input failed
// or ended.
func promptDefaultErr(in *bufio.Reader, w io.Writer, label, def string) (string, error) {
	fmt.Fprintf(w, "%s [%s]: ", label, def)
	line, err := in.ReadString('\n')
	if s := strings.TrimSpace(line); s != "" {
		return s, err
	}
	return def, err
}

// PromptNewPassphrase reads a new LUKS passphrase, twice, until it is valid
// and the two entries match. It returns ErrNoInput if the input ends first.
func PromptNewPassphrase(in *bufio.Reader, w io.Writer) (string, error) {
	return promptValidSecret(in, w, "LUKS passphrase", func(s string) error {
		if err := config.ValidPassphrase(s); err != nil {
			return err
		}
		return config.WeakSecret(s)
	})
}

// promptValidSecret asks for a secret until valid accepts it, saying why
// each refused one was refused. It gives up with ErrNoInput when the input
// ends, rather than re-asking an input that will never answer.
func promptValidSecret(in *bufio.Reader, w io.Writer, label string, valid func(string) error) (string, error) {
	for {
		s, err := promptSecret(in, w, label)
		if err != nil {
			return "", err
		}
		if err := valid(s); err != nil {
			fmt.Fprintf(w, "  %v, try again\n", err)
			continue
		}
		return s, nil
	}
}

// promptSecret reads a value twice and requires the two to match, so a
// mistyped password or passphrase is caught here, not at the login prompt.
func promptSecret(in *bufio.Reader, w io.Writer, label string) (string, error) {
	for {
		a, err := readSecret(in, w, label)
		if err != nil {
			return "", err
		}
		b, err := readSecret(in, w, label+" (again)")
		if err != nil {
			return "", err
		}
		if a == b {
			return a, nil
		}
		fmt.Fprintln(w, "  they do not match, try again")
	}
}

// promptChoice accepts one of opts, or the default on an empty line; an
// unrecognised answer falls back to the default with a note.
func promptChoice(in *bufio.Reader, w io.Writer, label string, opts []string, def string) string {
	for {
		fmt.Fprintf(w, "%s (%s) [%s]: ", label, strings.Join(opts, "/"), def)
		line, err := in.ReadString('\n')
		s := strings.TrimSpace(line)
		if s == "" {
			return def
		}
		for _, o := range opts {
			if strings.EqualFold(s, o) { // "EXT4", "Btrfs": the choice, as listed
				return o
			}
		}
		// Asked again: a typo ("btfrs") taken as the default installed
		// what was not asked for, with one line of notice in the scroll.
		// An input that has ended gets the default.
		if err != nil {
			fmt.Fprintf(w, "  not one of %s - using %s\n", strings.Join(opts, "/"), def)
			return def
		}
		fmt.Fprintf(w, "  not one of %s - try again\n", strings.Join(opts, "/"))
	}
}

func promptYesNo(in *bufio.Reader, w io.Writer, label string, def bool) bool {
	hint := "y/N"
	if def {
		hint = "Y/n"
	}
	for {
		fmt.Fprintf(w, "%s [%s]: ", label, hint)
		line, err := in.ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "":
			return def
		case "y", "yes":
			return true
		case "n", "no":
			return false
		}
		// Neither: asked again. Taken as no, a typo ("ys") at "Encrypt?"
		// installed an unencrypted root. An input that has ended gets the
		// default — no, at "Proceed?".
		if err != nil {
			return def
		}
		fmt.Fprintln(w, "  answer y or n")
	}
}

// promptIndex asks for a number in 1..max, repeating until it gets one.
func promptIndex(in *bufio.Reader, w io.Writer, label string, max int) (int, error) {
	for {
		fmt.Fprintf(w, "%s (1-%d): ", label, max)
		line, err := in.ReadString('\n')
		if n, perr := strconv.Atoi(strings.TrimSpace(line)); perr == nil && n >= 1 && n <= max {
			return n, nil
		}
		// Any read error ends it — not only EOF: a serial hangup (EIO)
		// re-asked millions of times a second. And an ended input picks no
		// disk: it used to pick the first, which is then erased.
		if err != nil {
			return 0, ErrNoInput
		}
		fmt.Fprintf(w, "  %q is not a number from 1 to %d\n", strings.TrimSpace(line), max)
	}
}
