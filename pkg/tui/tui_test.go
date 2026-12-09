package tui

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/sunlightlinux/slinstaller/pkg/config"
)

func TestAssemblePlain(t *testing.T) {
	cfg := assemble(assembly{
		Disk: "nvme0n1", RootFS: "ext4", Swap: "partition", SwapSize: "2G",
		Hostname: "box", Login: "ion", PassHash: "$6$abc$def",
	})

	if cfg.Hostname != "box" || cfg.Keyboard != "us" || cfg.Language != "en_US.UTF-8" {
		t.Errorf("identity = %q/%q/%q", cfg.Hostname, cfg.Keyboard, cfg.Language)
	}
	if len(cfg.Users) != 1 || cfg.Users[0].Login != "ion" || !cfg.Users[0].Admin ||
		cfg.Users[0].Password != "$6$abc$def" {
		t.Fatalf("user = %+v", cfg.Users)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("assembled config invalid: %v", err)
	}

	plan, err := cfg.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	// ESP, swap partition, root — with nvme partition naming.
	wantDev := []string{"/dev/nvme0n1p1", "/dev/nvme0n1p2", "/dev/nvme0n1p3"}
	if len(plan.Parts) != 3 {
		t.Fatalf("got %d partitions, want 3", len(plan.Parts))
	}
	for i, p := range plan.Parts {
		if p.Device != wantDev[i] {
			t.Errorf("part %d = %q, want %q", i, p.Device, wantDev[i])
		}
	}
	if plan.Parts[2].Encrypted {
		t.Error("root should not be encrypted")
	}
}

func TestAssembleEncryptedSwapFile(t *testing.T) {
	cfg := assemble(assembly{
		Disk: "sda", RootFS: "btrfs", Encrypt: true, Swap: "file", SwapSize: "4G",
		Hostname: "box", Login: "ion", PassHash: "$6$abc$def",
	})

	if cfg.SwapFileSize != "4G" {
		t.Errorf("SwapFileSize = %q, want 4G", cfg.SwapFileSize)
	}
	plan, err := cfg.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	// No swap partition: just ESP + root.
	if len(plan.Parts) != 2 {
		t.Fatalf("got %d partitions, want 2 (ESP + root, no swap)", len(plan.Parts))
	}
	root := plan.Parts[1]
	if !root.Encrypted || root.MapName != "cryptroot" || root.Filesystem != "btrfs" {
		t.Errorf("root = %+v, want encrypted btrfs cryptroot", root)
	}
	if root.EffectiveDevice() != "/dev/mapper/cryptroot" {
		t.Errorf("EffectiveDevice = %q", root.EffectiveDevice())
	}
}

func TestAssembleNoSwap(t *testing.T) {
	cfg := assemble(assembly{
		Disk: "sda", RootFS: "ext4", Swap: "none",
		Hostname: "box", Login: "ion", PassHash: "$6$abc$def",
	})
	plan, _ := cfg.Plan()
	if len(plan.Parts) != 2 {
		t.Fatalf("got %d partitions, want 2", len(plan.Parts))
	}
	for _, p := range plan.Parts {
		if p.Filesystem == "swap" {
			t.Error("no-swap layout has a swap partition")
		}
	}
	// Root fills the disk.
	cmds, _ := plan.Commands()
	flat := ""
	for _, c := range cmds {
		flat += strings.Join(c, " ") + "\n"
	}
	if !strings.Contains(flat, " 100%") {
		t.Errorf("root does not fill the disk:\n%s", flat)
	}
}

func TestMirrorConsoles(t *testing.T) {
	// A serial install keeps its serial console on the installed system.
	cfg := &config.Config{}
	mirrorConsoles(cfg, []string{"console=tty0", "console=ttyS0,115200n8"})
	if cfg.KernelArguments == nil || len(cfg.KernelArguments.Add) != 2 ||
		cfg.KernelArguments.Add[1] != "console=ttyS0,115200n8" {
		t.Fatalf("kernel arguments = %+v", cfg.KernelArguments)
	}
	// Already present: not added twice. Other arguments are kept.
	cfg = &config.Config{KernelArguments: &config.KernelArguments{Add: []string{"quiet", "console=tty0"}}}
	mirrorConsoles(cfg, []string{"console=tty0", "console=ttyS0,115200n8"})
	if got := strings.Join(cfg.KernelArguments.Add, " "); got != "quiet console=tty0 console=ttyS0,115200n8" {
		t.Errorf("kernel arguments = %q", got)
	}
	// No console detected: the config is left without kernel arguments.
	cfg = &config.Config{}
	mirrorConsoles(cfg, nil)
	if cfg.KernelArguments != nil {
		t.Errorf("kernel arguments created for no consoles: %+v", cfg.KernelArguments)
	}
}

func TestPromptFlowStartsFromTheWizardsKernelProfile(t *testing.T) {
	cfg := assemble(assembly{Disk: "sda", RootFS: "ext4", Swap: "none", Hostname: "box", Login: "ion", PassHash: "$6$x"})
	if cfg.KernelProfile != defaultKernelProfile {
		t.Errorf("kernel profile = %q, want %q", cfg.KernelProfile, defaultKernelProfile)
	}
	// Whatever the wizard would install untouched, this flow installs too.
	wizard, err := func() (*config.Config, error) {
		m := newModel(oneDisk())
		m.users = []userEntry{{Login: "ion", Password: "pw", Admin: true}}
		return m.buildConfig()
	}()
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(cfg.KernelArguments.Add, " ")
	if want := strings.Join(wizard.KernelArguments.Add, " "); got != want || got == "" {
		t.Errorf("prompt flow kernel arguments = %q, wizard default = %q", got, want)
	}
}

// answers is an input holding the given lines.
func answers(lines ...string) *bufio.Reader {
	text := ""
	for _, l := range lines {
		text += l + "\n"
	}
	return bufio.NewReader(strings.NewReader(text))
}

func TestSecretPromptsGiveUpWhenTheInputEnds(t *testing.T) {
	// An ended input reads as an empty answer every time. A prompt that
	// re-asks on an invalid answer must stop, not re-ask forever.
	var out bytes.Buffer
	if _, err := PromptNewPassphrase(answers(), &out); !errors.Is(err, ErrNoInput) {
		t.Errorf("passphrase on ended input: %v, want ErrNoInput", err)
	}
	// Ended after the first entry, before it could be confirmed.
	if _, err := PromptNewPassphrase(answers("a long enough passphrase"), &out); !errors.Is(err, ErrNoInput) {
		t.Errorf("passphrase with no confirmation: %v, want ErrNoInput", err)
	}
	// Refused answers, then the input ends.
	if _, err := PromptNewPassphrase(answers("x", "x", "y", "z"), &out); !errors.Is(err, ErrNoInput) {
		t.Errorf("only refused answers: %v, want ErrNoInput", err)
	}
}

func TestPromptNewPassphraseAsksUntilValidAndMatching(t *testing.T) {
	var out bytes.Buffer
	good := "correct horse battery staple"
	got, err := PromptNewPassphrase(answers(
		"short", "short", // too short: refused with the reason
		good, "a typo instead", // do not match
		good, good,
	), &out)
	if err != nil || got != good {
		t.Fatalf("passphrase = %q, %v", got, err)
	}
	if log := out.String(); !strings.Contains(log, "try again") || !strings.Contains(log, "they do not match") {
		t.Errorf("the refusals were not explained:\n%s", log)
	}
	// A last line without its newline is still an answer.
	in := bufio.NewReader(strings.NewReader(good + "\n" + good))
	if got, err := PromptNewPassphrase(in, &out); err != nil || got != good {
		t.Errorf("unterminated last line: %q, %v", got, err)
	}
}

func TestPromptChoices(t *testing.T) {
	var out bytes.Buffer
	opts := []string{"ext4", "btrfs", "xfs"}
	if got := promptChoice(answers("btrfs"), &out, "Root filesystem", opts, "ext4"); got != "btrfs" {
		t.Errorf("choice = %q", got)
	}
	// Empty, unrecognised or ended input: the default, never a guess.
	for _, in := range []*bufio.Reader{answers(""), answers("ntfs"), answers("EXT4"), answers()} {
		if got := promptChoice(in, &out, "Root filesystem", opts, "ext4"); got != "ext4" {
			t.Errorf("choice = %q, want the default", got)
		}
	}
	// A typo is asked again, not replaced by the default.
	if got := promptChoice(answers("btfrs", "btrfs"), &out, "Root filesystem", opts, "ext4"); got != "btrfs" {
		t.Errorf("after a typo: %q", got)
	}
	if got := promptDefault(answers("  box  "), &out, "Hostname", "sunlight"); got != "box" {
		t.Errorf("promptDefault = %q", got)
	}
	if got := promptDefault(answers(""), &out, "Hostname", "sunlight"); got != "sunlight" {
		t.Errorf("promptDefault empty = %q", got)
	}
}

func TestPromptYesNoOnlyYesMeansYes(t *testing.T) {
	var out bytes.Buffer
	for _, yes := range []string{"y", "Y", "yes", "YES", " yes "} {
		if !promptYesNo(answers(yes), &out, "Proceed?", false) {
			t.Errorf("%q should be yes", yes)
		}
	}
	// "Proceed with this layout?" defaults to no: anything that is not a
	// clear yes — including nothing typed and an ended input — is no.
	for _, in := range []*bufio.Reader{answers(""), answers("n"), answers("maybe"), answers("ye"), answers("1"), answers()} {
		if promptYesNo(in, &out, "Proceed?", false) {
			t.Error("a non-yes answer proceeded")
		}
	}
	// Neither yes nor no is asked again: "ys" at "Encrypt?" is not a no.
	if !promptYesNo(answers("ys", "y"), &out, "Encrypt?", false) {
		t.Error("a typo, then yes, was not yes")
	}
	// With a yes default, only an explicit other answer is no.
	if !promptYesNo(answers(""), &out, "Encrypt?", true) || promptYesNo(answers("n"), &out, "Encrypt?", true) {
		t.Error("yes-default prompt")
	}
}

func TestPromptIndex(t *testing.T) {
	var out bytes.Buffer
	// Out-of-range and non-numeric answers are asked again, saying why.
	if got, err := promptIndex(answers("0", "9", "two", "2"), &out, "Install to which disk", 3); got != 2 || err != nil {
		t.Errorf("index = %d %v, want 2", got, err)
	}
	if n := strings.Count(out.String(), "Install to which disk"); n != 4 {
		t.Errorf("asked %d times, want 4", n)
	}
	if !strings.Contains(out.String(), `"two" is not a number from 1 to 3`) {
		t.Errorf("no reason given:\n%s", out.String())
	}
	// It ends rather than spinning when the input does, and picks no disk.
	if got, err := promptIndex(answers("9"), &out, "Install to which disk", 3); err != ErrNoInput || got != 0 {
		t.Errorf("ended input: %d %v", got, err)
	}
	// Any read error ends it, not only EOF.
	if _, err := promptIndex(bufio.NewReader(iotest.ErrReader(errors.New("EIO"))), &out, "Install to which disk", 3); err != ErrNoInput {
		t.Errorf("read error: %v", err)
	}
}

// A choice is taken whatever its case, and returned as listed.
func TestPromptChoiceIgnoresCase(t *testing.T) {
	var out bytes.Buffer
	if got := promptChoice(answers("BTRFS"), &out, "Root filesystem", rootFilesystems, "ext4"); got != "btrfs" {
		t.Errorf("got %q", got)
	}
}

// A swap size the prompt takes is one the install takes: the prompt is
// asked again until right, but a size it let through and Validate then
// refused ended the whole flow after every question had been answered —
// "512K" for a swap file, since swapFileSize has a 1 MiB floor.
func TestPromptedSwapSizePassesValidate(t *testing.T) {
	for _, swap := range []string{"file", "partition"} {
		for _, size := range []string{"512K", "1023K", "0.5M", "100", "1M", "2G"} {
			if config.ValidSwapSize(size) != nil {
				continue
			}
			cfg := assemble(assembly{Disk: "sda", RootFS: "ext4", Swap: swap, SwapSize: size,
				Hostname: "box", Login: "ion", PassHash: "$6$abc$def"})
			if err := cfg.Validate(); err != nil {
				t.Errorf("swap %s %q: the prompt took it, Validate: %v", swap, size, err)
			}
		}
	}
}

// An encrypted install encrypts its swap partition too: plain, it held in
// the clear what the root keeps encrypted.
func TestAssembleEncryptedSwapPartition(t *testing.T) {
	cfg := assemble(assembly{
		Disk: "sda", RootFS: "ext4", Encrypt: true, Swap: "partition", SwapSize: "2G",
		Hostname: "box", Login: "ion", PassHash: "$6$abc$def",
	})
	if err := cfg.Validate(); err != nil {
		t.Fatalf("assembled config invalid: %v", err)
	}
	plan, err := cfg.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if len(plan.Parts) != 3 || !plan.Parts[1].Encrypted || plan.Parts[1].Filesystem != "swap" || !plan.Parts[2].Encrypted {
		t.Fatalf("parts = %+v", plan.Parts)
	}
	if plain := plan.PlainSwaps(); len(plain) != 0 {
		t.Errorf("plain swap beside an encrypted root: %v", plain)
	}
	// Unencrypted, the swap stays a plain partition.
	cfg = assemble(assembly{Disk: "sda", RootFS: "ext4", Swap: "partition", SwapSize: "2G", Hostname: "box", Login: "ion", PassHash: "$6$a$b"})
	if plan, _ := cfg.Plan(); plan.Parts[1].Encrypted {
		t.Error("swap encrypted on a plain install")
	}
}

// Both front-ends start from the live system's time zone, keymap and
// language; what it does not set is UTC, us and en_US.UTF-8.
func TestFrontEndsStartFromTheLiveLocale(t *testing.T) {
	saved := liveRoot
	t.Cleanup(func() { liveRoot = saved })
	liveRoot = t.TempDir()
	os.MkdirAll(filepath.Join(liveRoot, "etc"), 0o755)
	if tz, km, lang := liveLocale(); tz != "UTC" || km != "us" || lang != "en_US.UTF-8" {
		t.Errorf("defaults = %q %q %q", tz, km, lang)
	}
	os.WriteFile(filepath.Join(liveRoot, "etc", "rc.conf"), []byte("KEYMAP=\"de\"\n"), 0o644)
	os.WriteFile(filepath.Join(liveRoot, "etc", "locale.conf"), []byte("LANG=de_DE.UTF-8\n"), 0o644)
	os.Symlink("/usr/share/zoneinfo/Europe/Berlin", filepath.Join(liveRoot, "etc", "localtime"))

	m := newModel(nil)
	if m.timezone != "Europe/Berlin" || m.keyboard != "de" || m.language != "de_DE.UTF-8" {
		t.Errorf("wizard starts from %q %q %q", m.timezone, m.keyboard, m.language)
	}
	tz, km, lang := liveLocale()
	cfg := assemble(assembly{Disk: "sda", RootFS: "ext4", Swap: "none", Hostname: "box", Login: "ion", PassHash: "$6$a$b",
		Timezone: tz, Keyboard: km, Language: lang})
	if cfg.Timezone != "Europe/Berlin" || cfg.Keyboard != "de" || cfg.Language != "de_DE.UTF-8" {
		t.Errorf("text flow config %q %q %q", cfg.Timezone, cfg.Keyboard, cfg.Language)
	}
	// Not given, assemble keeps the defaults it always had, and a time zone.
	cfg = assemble(assembly{Disk: "sda", RootFS: "ext4", Swap: "none", Hostname: "box", Login: "ion", PassHash: "$6$a$b"})
	if cfg.Timezone != "UTC" || cfg.Keyboard != "us" || cfg.Language != "en_US.UTF-8" {
		t.Errorf("assemble defaults %q %q %q", cfg.Timezone, cfg.Keyboard, cfg.Language)
	}
}
