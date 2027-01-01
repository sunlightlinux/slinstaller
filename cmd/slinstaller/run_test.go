package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sunlightlinux/slinstaller/pkg/config"
	"github.com/sunlightlinux/slinstaller/pkg/system"
	"golang.org/x/sys/unix"
)

// testDisk is the install target in these tests: a device that does not
// exist, so nothing here could reach a real disk even by mistake.
const (
	testName = "slitest0"
	testDisk = "/dev/" + testName
)

// runWith calls run with stdin, stdout and stderr replaced by files.
func runWith(t *testing.T, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	dir := t.TempDir()
	open := func(name, content string) *os.File {
		p := filepath.Join(dir, name)
		if werr := os.WriteFile(p, []byte(content), 0o600); werr != nil {
			t.Fatal(werr)
		}
		f, oerr := os.OpenFile(p, os.O_RDWR, 0)
		if oerr != nil {
			t.Fatal(oerr)
		}
		return f
	}
	in, out, errf := open("in", stdin), open("out", ""), open("err", "")
	savedIn, savedOut, savedErr := os.Stdin, os.Stdout, os.Stderr
	os.Stdin, os.Stdout, os.Stderr = in, out, errf
	err = run(args)
	os.Stdin, os.Stdout, os.Stderr = savedIn, savedOut, savedErr
	in.Close()
	out.Close()
	errf.Close()
	o, _ := os.ReadFile(filepath.Join(dir, "out"))
	e, _ := os.ReadFile(filepath.Join(dir, "err"))
	return string(o), string(e), err
}

// plainConfig is the template's layout on testDisk: ESP, swap, root.
func plainConfig() *config.Config {
	return &config.Config{TargetMedia: []*config.Media{{Name: testName, Type: "disk", Children: []*config.Media{
		{Name: testName + "p1", Type: "part", FsType: "vfat", Mountpoint: "/boot", Size: "512M"},
		{Name: testName + "p2", Type: "part", FsType: "swap", Size: "2G"},
		{Name: testName + "p3", Type: "part", FsType: "ext4", Mountpoint: "/", Size: "0"},
	}}}}
}

func writeConfig(t *testing.T, dir string, cfg *config.Config) string {
	t.Helper()
	f, err := os.CreateTemp(dir, "cfg-*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := config.Save(f.Name(), cfg); err != nil {
		t.Fatal(err)
	}
	return f.Name()
}

var catPath string

// (The stand-ins record with printf, not echo: an argument such as -e has to
// be recorded, not taken as echo's own option.)
//
// onlyTools makes PATH a directory holding nothing but stand-ins: each named
// tool records its arguments in <dir>/<name>.args and succeeds. lsblk and
// pvs print <dir>/lsblk.json and <dir>/pvs.out. No real tool is reachable.
func onlyTools(t *testing.T, dir string, names ...string) string {
	t.Helper()
	// Looked up once: after the first call PATH holds only the stand-ins.
	if catPath == "" {
		p, err := exec.LookPath("cat")
		if err != nil {
			t.Skip("no cat to build stand-in tools with")
		}
		catPath = p
	}
	cat := catPath
	bin, err := os.MkdirTemp(dir, "bin-")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range append(names, "lsblk", "pvs") {
		body := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"" + bin + "/" + n + ".args\"\n"
		switch n {
		case "lsblk":
			// lsblk.2.json, when there, from the call after the count in
			// lsblk.switch on: a disk that changes under a prompt.
			body += "i=0; while read -r _; do i=$((i+1)); done < \"" + bin + "/lsblk.args\"\n" +
				"if [ -f \"" + bin + "/lsblk.2.json\" ] && [ \"$i\" -gt \"$(" + cat + " \"" + bin + "/lsblk.switch\")\" ]; then exec " + cat + " \"" + bin + "/lsblk.2.json\"; fi\n" +
				"exec " + cat + " \"" + bin + "/lsblk.json\"\n"
		case "pvs":
			body += "[ -f \"" + bin + "/pvs.out\" ] && exec " + cat + " \"" + bin + "/pvs.out\"\nexit 0\n"
		case "cryptsetup":
			body += cat + " > /dev/null\n"
		case "setsid":
			// Runs the command it is given, as setsid -w does (in a
			// session of its own), so that command's stand-in is seen.
			body += "[ \"$1\" = -w ] && shift\nexec \"$@\"\n"
		}
		if err := os.WriteFile(filepath.Join(bin, n), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	setListing(t, bin, `{"name":"slitest0","path":"`+testDisk+`","size":64000000000,"type":"disk","model":"Test"}`)
	t.Setenv("PATH", bin)
	return bin
}

func setListing(t *testing.T, bin string, devices string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(bin, "lsblk.json"), []byte(`{"blockdevices":[`+devices+`]}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func wantRunErr(t *testing.T, what string, err error, part string) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: no error, want %q", what, part)
	} else if !strings.Contains(err.Error(), part) {
		t.Errorf("%s: error %q does not say %q", what, err, part)
	}
}

func TestRunInformationalFlags(t *testing.T) {
	out, _, err := runWith(t, "", "--version")
	if err != nil || out != "slinstaller "+version+"\n" {
		t.Errorf("--version: %q, %v", out, err)
	}

	// --genpass prints a crypt hash a config's user can carry; "-" reads the
	// password from the input instead of the command line.
	for _, tc := range [][2]string{{"correct horse", ""}, {"-", "correct horse\n"}} {
		out, _, err = runWith(t, tc[1], "--genpass", tc[0])
		if err != nil || !strings.HasPrefix(out, "$6$") || strings.Contains(out, "correct horse") {
			t.Errorf("--genpass %s: %q, %v", tc[0], out, err)
		}
	}

	_, errOut, err := runWith(t, "", "--no-such-flag")
	if err == nil || !strings.Contains(errOut, "usage: slinstaller") {
		t.Errorf("unknown flag: %v\n%s", err, errOut)
	}
	_, errOut, err = runWith(t, "", "a.yaml", "b.yaml")
	wantRunErr(t, "two configs", err, "at most one config file")
	if !strings.Contains(errOut, "usage: slinstaller") {
		t.Errorf("two configs: usage not shown:\n%s", errOut)
	}
	_, _, err = runWith(t, "", "-b", "nocolon", "x.yaml")
	wantRunErr(t, "bad --block-device", err, "want name:file")
	_, _, err = runWith(t, "", filepath.Join(t.TempDir(), "absent.yaml"))
	if err == nil {
		t.Error("a missing config file was accepted")
	}

	a := aliasFlag{{Name: "disk", File: "/dev/sda"}, {Name: "data", File: "/dev/sdb"}}
	if a.String() != "disk:/dev/sda,data:/dev/sdb" {
		t.Errorf("aliasFlag.String = %q", a.String())
	}
	_, _, err = runWith(t, "", "--template", filepath.Join(t.TempDir(), "no-such-dir", "t.yaml"))
	if err == nil {
		t.Error("a template in a missing directory was reported as written")
	}
}

func TestListDisks(t *testing.T) {
	dir := t.TempDir()
	bin := onlyTools(t, dir)
	setListing(t, bin, `{"name":"sda","path":"/dev/sda","size":64000000000,"type":"disk","model":"Fast SSD","children":[
		{"name":"sda1","path":"/dev/sda1","size":1000000000,"type":"part","mountpoint":"/boot"}]},
		{"name":"sr0","path":"/dev/sr0","size":1000,"type":"rom"}`)
	out, _, err := runWith(t, "", "--list-disks")
	if err != nil {
		t.Fatal(err)
	}
	// The disk with its model and partitions, and why it cannot be a target;
	// the optical drive is not a disk.
	for _, want := range []string{"/dev/sda", "Fast SSD", "/dev/sda1", "(not installable: /dev/sda1 is mounted at /boot)"} {
		if !strings.Contains(out, want) {
			t.Errorf("--list-disks missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "sr0") {
		t.Errorf("--list-disks shows a non-disk:\n%s", out)
	}

	setListing(t, bin, "")
	if out, _, err = runWith(t, "", "--list-disks"); err != nil || out != "no disks found\n" {
		t.Errorf("no disks: %q, %v", out, err)
	}
	os.Remove(filepath.Join(bin, "lsblk.json"))
	_, _, err = runWith(t, "", "--list-disks")
	wantRunErr(t, "lsblk failing", err, "lsblk")
}

func TestDryRun(t *testing.T) {
	dir := t.TempDir()
	bin := onlyTools(t, dir)
	path := writeConfig(t, dir, plainConfig())

	// A dry run prints the plan and what would be released first, and says
	// what --apply would destroy. Nothing runs.
	setListing(t, bin, `{"name":"slitest0","path":"`+testDisk+`","size":64000000000,"type":"disk","children":[
		{"name":"slitest0p1","path":"`+testDisk+`p1","size":1000,"type":"part","mountpoint":"/mnt/data"}]}`)
	out, errOut, err := runWith(t, "", path)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if !strings.Contains(out, "parted") || !strings.Contains(out, testDisk) {
		t.Errorf("the plan was not printed:\n%s", out)
	}
	for _, want := range []string{
		"Before partitioning " + testDisk, "wipefs -a " + testDisk + "p1",
		"(it will refuse: " + testDisk + "p1 is mounted at /mnt/data)",
		// Not "Re-run with --apply" after saying --apply would refuse.
		"As it stands, --apply would refuse this",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("dry run missing %q:\n%s", want, errOut)
		}
	}
	if strings.Contains(errOut, "Re-run with --apply") {
		t.Errorf("invited to --apply what it would refuse:\n%s", errOut)
	}
	if _, err := os.Stat(filepath.Join(bin, "parted.args")); err == nil {
		t.Error("a dry run ran parted")
	}

	// A target the machine does not have, or a listing that fails: the plan
	// is still shown.
	setListing(t, bin, "")
	if _, errOut, err = runWith(t, "", path); err != nil || !strings.Contains(errOut, "it will refuse: target disk "+testDisk+" is not among") || strings.Contains(errOut, "Re-run with --apply") {
		t.Errorf("dry run for an absent disk: %v\n%s", err, errOut)
	}
	os.Remove(filepath.Join(bin, "lsblk.json"))
	if _, _, err = runWith(t, "", path); err != nil {
		t.Errorf("dry run without a listing: %v", err)
	}

	// Reusing partitions keeps the table, and the message says so.
	reuse := plainConfig()
	reuse.ReusePartitions = true
	_, errOut, err = runWith(t, "", writeConfig(t, dir, reuse))
	if err != nil || !strings.Contains(errOut, "Dry run (reusePartitions)") || !strings.Contains(errOut, "the table is kept") {
		t.Errorf("reuse dry run: %v\n%s", err, errOut)
	}
	// On a disk in use it says --apply would refuse, not "Re-run with --apply".
	setListing(t, bin, `{"name":"slitest0","path":"`+testDisk+`","size":64000000000,"type":"disk","children":[
		{"name":"slitest0p1","path":"`+testDisk+`p1","size":1000,"type":"part","mountpoint":"/boot/efi"}]}`)
	_, errOut, _ = runWith(t, "", writeConfig(t, dir, reuse))
	if !strings.Contains(errOut, "it will refuse: "+testDisk+" is in use") || strings.Contains(errOut, "Re-run with --apply") {
		t.Errorf("reuse dry run on a disk in use:\n%s", errOut)
	}
	os.Remove(filepath.Join(bin, "lsblk.json"))

	// The flags that stand for config fields are accepted together.
	if _, _, err = runWith(t, "", "--offline", "--skip-validation-size", "--skip-validation-all", "--reboot",
		"--copy-network", "--allow-insecure-http", "--swap-file-size", "1G", path); err != nil {
		t.Errorf("dry run with the config flags: %v", err)
	}
	// --swap-file-size is validated like the config's own field.
	_, _, err = runWith(t, "", "--swap-file-size", "lots", path)
	if err == nil {
		t.Error("an unparseable --swap-file-size was accepted")
	}

	// A key nothing reads is warned about, and the dry run goes on.
	typo := filepath.Join(dir, "typo.yaml")
	data, _ := os.ReadFile(path)
	if err := os.WriteFile(typo, append(data, "encryptd: true\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	_, errOut, err = runWith(t, "", typo)
	if err != nil || !strings.Contains(errOut, "warning: config key encryptd is not one slinstaller knows") {
		t.Errorf("unknown key: %v\n%s", err, errOut)
	}

	// A config that cannot be planned is refused.
	bad := plainConfig()
	bad.TargetMedia[0].Children[2].FsType = "ntfs"
	if _, _, err = runWith(t, "", writeConfig(t, dir, bad)); err == nil {
		t.Error("a layout with an unsupported filesystem was planned")
	}

	// A mistyped timezone, keymap or language is caught here, from the
	// config's own values — and not at all with --skip-validation-all.
	// (What the live system knows is system.CheckLocale's to check, with
	// data of its own; here it is a stand-in, so this runs on any host.)
	saved := checkLocale
	defer func() { checkLocale = saved }()
	var asked []string
	checkLocale = func(tz, keymap, lang string) error {
		asked = append(asked, tz+"|"+keymap+"|"+lang)
		if tz == "Mars/Olympus" || keymap == "zz-nokeys" {
			return errors.New("not known here")
		}
		return nil
	}
	for _, set := range []func(*config.Config){
		func(c *config.Config) { c.Timezone = "Mars/Olympus" },
		func(c *config.Config) { c.Keyboard = "zz-nokeys" },
	} {
		c := plainConfig()
		set(c)
		c.Language = "ro_RO.UTF-8"
		p := writeConfig(t, dir, c)
		asked = nil
		_, _, err = runWith(t, "", p)
		wantRunErr(t, "a bad timezone or keymap", err, "not known here")
		if want := c.Timezone + "|" + c.Keyboard + "|ro_RO.UTF-8"; len(asked) != 1 || asked[0] != want {
			t.Errorf("checked %q, want %q", asked, want)
		}
		asked = nil
		if _, _, err = runWith(t, "", "--skip-validation-all", p); err != nil || len(asked) != 0 {
			t.Errorf("with validation off: %v, checked %q", err, asked)
		}
	}
}

func TestApplyNeedsRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	dir := t.TempDir()
	onlyTools(t, dir)
	path := writeConfig(t, dir, plainConfig())
	log := filepath.Join(dir, "install.log")

	os.WriteFile(log, []byte("a failed install's log\n"), 0o600)
	_, _, err := runWith(t, "", "--apply", "--log", log, path)
	wantRunErr(t, "--apply as a user", err, "--apply must run as root")
	if got, _ := os.ReadFile(log); string(got) != "a failed install's log\n" {
		t.Errorf("the log was truncated before the refusal: %q", got)
	}
	_, _, err = runWith(t, "")
	wantRunErr(t, "interactive as a user", err, "interactive install must run as root")

	// A --log that cannot be written is an error: it was asked for. (As
	// root: a user is refused before the log is opened, which appends to it, after a mark.)
	asRoot := func() { geteuid = func() int { return 0 } }
	defer func() { geteuid = os.Geteuid }()
	defer func(p string) { lockPath = p }(lockPath)
	lockPath = filepath.Join(dir, "slinstaller.lock") // taken before the log now
	asRoot()
	_, _, err = runWith(t, "", "--apply", "--log", filepath.Join(dir, "no-such-dir", "x.log"), path)
	wantRunErr(t, "unwritable --log", err, "--log:")
	geteuid = os.Geteuid

	// A local repository under the target root would vanish when the target
	// is mounted over it.
	root := filepath.Join(dir, "mnt")
	repo := filepath.Join(root, "repo")
	os.MkdirAll(repo, 0o755)
	os.WriteFile(filepath.Join(repo, "x86_64-repodata"), nil, 0o644)
	_, _, err = runWith(t, "", "--apply", "--log", log, "--root", root, "--local-repo", repo, path)
	wantRunErr(t, "repo under the root", err, "is under the target root")

	// The config's mirror, and offline, pass the same gate.
	mirror := plainConfig()
	mirror.SwupdMirror = "https://mirror.example/current"
	_, _, err = runWith(t, "", "--apply", "--log", log, writeConfig(t, dir, mirror))
	wantRunErr(t, "config mirror", err, "--apply must run as root")
	_, _, err = runWith(t, "", "--apply", "--offline", "--repo", "https://repo.example", "--log", log, path)
	wantRunErr(t, "offline", err, "--apply must run as root")

	// Without a place to seed the mirror's signing key the install stops:
	// it would otherwise fetch packages it cannot verify.
	extra := plainConfig()
	extra.Packages = []string{"vim", "vim"}
	t.Setenv("TMPDIR", filepath.Join(dir, "no-such-dir"))
	asRoot()
	_, _, err = runWith(t, "", "--apply", "--log", log, writeConfig(t, dir, extra))
	wantRunErr(t, "no temp directory for the keys", err, "seed the Sunlight repo key")
}

func TestSeedSunlightKeyCopiesOnlyKeyFiles(t *testing.T) {
	live := t.TempDir()
	os.WriteFile(filepath.Join(live, "void.plist"), []byte("void"), 0o644)
	os.Mkdir(filepath.Join(live, "subdir"), 0o755)
	dir, err := seedSunlightKey(live)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if _, err := os.Stat(filepath.Join(dir, "subdir")); err == nil {
		t.Error("a directory was copied into the keys")
	}
	if _, err := os.Stat(filepath.Join(dir, "void.plist")); err != nil {
		t.Errorf("the live key was not copied: %v", err)
	}

	// A key that cannot be read fails the seeding and leaves no directory
	// behind. (A dangling link is unreadable for root too.)
	os.Symlink(filepath.Join(live, "gone"), filepath.Join(live, "broken.plist"))
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	if _, err := seedSunlightKey(live); err == nil {
		t.Error("an unreadable key was not reported")
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("a failed seeding left %d entries behind", len(left))
	}
	// Nowhere to make the directory.
	t.Setenv("TMPDIR", filepath.Join(tmp, "no-such-dir"))
	if _, err := seedSunlightKey(live); err == nil {
		t.Error("seeding without a temp directory succeeded")
	}
}

func TestFullScreenOnlyOnATerminalWithASize(t *testing.T) {
	savedIn, savedOut := os.Stdin, os.Stdout
	defer func() { os.Stdin, os.Stdout = savedIn, savedOut }()
	t.Setenv("TERM", "xterm")

	// A file or pipe is not a terminal.
	f, err := os.Create(filepath.Join(t.TempDir(), "f"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	os.Stdin, os.Stdout = f, f
	if isTerminal(f) || fullScreenCapable() {
		t.Error("a regular file was taken for a terminal")
	}
	if _, _, ok := terminalSize(f); ok {
		t.Error("a regular file reported a window size")
	}

	// A pseudo-terminal that has not been given a size is what a serial
	// console looks like: the full-screen interface is not used there.
	pty, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	defer pty.Close()
	os.Stdin, os.Stdout = pty, pty
	if !isTerminal(pty) {
		t.Fatal("a pseudo-terminal is a terminal")
	}
	if fullScreenCapable() {
		t.Error("full-screen chosen on a terminal with no size")
	}
	// With a size it is used …
	if err := unix.IoctlSetWinsize(int(pty.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Col: 80, Row: 24}); err != nil {
		t.Skipf("cannot size the pseudo-terminal: %v", err)
	}
	if c, r, ok := terminalSize(pty); !ok || c != 80 || r != 24 {
		t.Errorf("terminalSize = %dx%d, %v", c, r, ok)
	}
	if !fullScreenCapable() {
		t.Error("full-screen not chosen on a sized terminal")
	}
	// … unless TERM says the terminal cannot draw it.
	for _, term := range []string{"dumb", ""} {
		t.Setenv("TERM", term)
		if fullScreenCapable() {
			t.Errorf("full-screen chosen with TERM=%q", term)
		}
	}
}

// A config that names its disk by serial is planned for whatever that disk
// is called on this machine, and refused when the disk is not here.
func TestDryRunResolvesADiskBySerial(t *testing.T) {
	dir := t.TempDir()
	bin := onlyTools(t, dir)
	setListing(t, bin, `{"name":"sda","path":"/dev/sda","size":64000000000,"type":"disk","serial":"OTHER"},
		{"name":"nvme0n1","path":"/dev/nvme0n1","size":64000000000,"type":"disk","serial":"NV42","wwn":"eui.0025"}`)
	cfg := plainConfig()
	cfg.TargetMedia[0].Match = &config.DiskMatch{Serial: "NV42"}
	path := writeConfig(t, dir, cfg)

	out, errOut, err := runWith(t, "", path)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if !strings.Contains(errOut, "disk with serial NV42 is /dev/nvme0n1") {
		t.Errorf("the resolved disk is not shown:\n%s", errOut)
	}
	if !strings.Contains(out, "/dev/nvme0n1 mklabel gpt") || !strings.Contains(out, "/dev/nvme0n1p3") || strings.Contains(out, testDisk) {
		t.Errorf("the plan is not for the matched disk:\n%s", out)
	}

	cfg.TargetMedia[0].Match.Serial = "NOT-HERE"
	_, _, err = runWith(t, "", writeConfig(t, dir, cfg))
	wantRunErr(t, "absent serial", err, "no disk on this machine matches serial NOT-HERE")

	os.Remove(filepath.Join(bin, "lsblk.json"))
	_, _, err = runWith(t, "", path)
	wantRunErr(t, "no listing", err, "cannot list the disks")
}

// A swap sized "auto" is given a size for this machine before the plan is
// shown, so what a dry run prints is what --apply would do.
func TestDryRunSizesAutoSwap(t *testing.T) {
	dir := t.TempDir()
	onlyTools(t, dir)
	cfg := plainConfig()
	cfg.TargetMedia[0].Children[1].Size = "auto"
	out, _, err := runWith(t, "", writeConfig(t, dir, cfg))
	if err != nil {
		t.Fatalf("dry run with an auto swap: %v", err)
	}
	want := config.SuggestedSwap(system.MemTotalBytes()) >> 20
	if !strings.Contains(out, fmt.Sprintf("mkpart linux-swap linux-swap 512MiB %dMiB", 512+want)) {
		t.Errorf("swap partition not sized for this machine (%d MiB):\n%s", want, out)
	}
}

// --genpass - at a terminal asks for the password twice, and two that
// differ are refused rather than one of them hashed: typed unseen, a typo
// became a hash nobody could log in with.
func TestGenpassAtATerminalAsksTwice(t *testing.T) {
	ptm, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	defer ptm.Close()
	if err := unix.IoctlSetPointerInt(int(ptm.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Skipf("cannot unlock the pseudo-terminal: %v", err)
	}
	n, err := unix.IoctlGetInt(int(ptm.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Skipf("no pseudo-terminal number: %v", err)
	}
	pts, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR, 0)
	if err != nil {
		t.Skipf("cannot open the pseudo-terminal's other end: %v", err)
	}
	defer pts.Close()
	// What is written to one end is read from the other: the terminal the
	// password is read from is the multiplexer side.
	if _, err := pts.WriteString("correct horse\ncorrect horsf\n"); err != nil {
		t.Fatal(err)
	}
	savedIn, savedErr := os.Stdin, os.Stderr
	devnull, _ := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	defer devnull.Close()
	os.Stdin, os.Stderr = ptm, devnull
	err = run([]string{"--genpass", "-"})
	os.Stdin, os.Stderr = savedIn, savedErr
	if err == nil || !strings.Contains(err.Error(), "the passwords do not match") {
		t.Errorf("two passwords that differ: %v", err)
	}
}

// A plain swap beside an encrypted root is said in the dry run, not
// refused: a clr-installer config with that layout still installs.
func TestDryRunWarnsOfPlainSwapBesideEncryptedRoot(t *testing.T) {
	dir := t.TempDir()
	bin := onlyTools(t, dir)
	cfg := plainConfig()
	cfg.TargetMedia[0].Children[2].Type = "crypt"
	path := writeConfig(t, dir, cfg)
	setListing(t, bin, `{"name":"slitest0","path":"`+testDisk+`","size":64000000000,"type":"disk"}`)
	_, errOut, err := runWith(t, "", path)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if !strings.Contains(errOut, "warning: the root is encrypted but the swap on "+testDisk+"p2 is not") {
		t.Errorf("no warning of the plain swap:\n%s", errOut)
	}
	// Encrypted too, nothing is said.
	cfg.TargetMedia[0].Children[1].Type = "crypt"
	path = writeConfig(t, dir, cfg)
	if _, errOut, _ = runWith(t, "", path); strings.Contains(errOut, "swap on") {
		t.Errorf("warned of an encrypted swap:\n%s", errOut)
	}
}

// bootloader: removable on a kept ESP is said with the plan, and only there.
func TestDryRunWarnsOfReplacedRemovableLoader(t *testing.T) {
	dir := t.TempDir()
	bin := onlyTools(t, dir)
	setListing(t, bin, `{"name":"slitest0","path":"`+testDisk+`","size":64000000000,"type":"disk"}`)
	for _, kept := range []bool{true, false} {
		cfg := plainConfig()
		cfg.Bootloader = &config.Bootloader{Removable: true}
		cfg.ReusePartitions, cfg.TargetMedia[0].Children[0].Preserve = kept, kept
		_, errOut, err := runWith(t, "", writeConfig(t, dir, cfg))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(errOut, "removable replaces EFI/BOOT/BOOTX64.EFI on "+testDisk+"p1"); got != kept {
			t.Errorf("kept %v, warned %v:\n%s", kept, got, errOut)
		}
	}
}

// slinit: lts takes the base set of that line, without slpam.
func TestDryRunSlinitLTS(t *testing.T) {
	dir := t.TempDir()
	bin := onlyTools(t, dir)
	setListing(t, bin, `{"name":"slitest0","path":"`+testDisk+`","size":64000000000,"type":"disk"}`)
	cfg := plainConfig()
	cfg.Slinit = "lts"
	_, errOut, err := runWith(t, "", writeConfig(t, dir, cfg))
	if err != nil || !strings.Contains(errOut, ": sunlight-base-lts grub-x86_64-efi") || strings.Contains(errOut, "slpam") {
		t.Errorf("%v\n%s", err, errOut)
	}
}

// tpm2-unlock is refused where it cannot work: a layout with nothing for it
// to open, and, before the disk is touched, a machine with no TPM 2.0.
func TestTPM2UnlockRefusals(t *testing.T) {
	dir := t.TempDir()
	bin := onlyTools(t, dir)
	setListing(t, bin, `{"name":"slitest0","path":"`+testDisk+`","size":64000000000,"type":"disk"}`)
	saved := hasTPM2
	defer func() { hasTPM2 = saved }()
	cfg := plainConfig()
	cfg.TPM2Unlock = true
	if _, _, err := runWith(t, "", writeConfig(t, dir, cfg)); err == nil || !strings.Contains(err.Error(), "the root is not encrypted") {
		t.Errorf("plain root: %v", err)
	}
	cfg.TargetMedia[0].Children[2].Type = "crypt"
	path := writeConfig(t, dir, cfg)
	for _, has := range []bool{false, true} {
		hasTPM2 = func() bool { return has }
		_, errOut, err := runWith(t, "", path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(errOut, "has no TPM 2.0") == has || !strings.Contains(errOut, " clevis ") {
			t.Errorf("TPM %v:\n%s", has, errOut)
		}
	}
	hasTPM2 = func() bool { return false }
	if _, _, err := runWith(t, "", "--apply", path); err == nil || !strings.Contains(err.Error(), "no TPM 2.0") {
		t.Errorf("--apply without a TPM: %v", err)
	}
}

// After "Install complete.": where, how long, the log, and the medium out
// before the restart, whoever makes it.
func TestCompletionSummary(t *testing.T) {
	for _, tc := range []struct {
		logSaved bool
		power    string
		want     []string
		not      []string
	}{
		{true, "", []string{"Sunlight is installed on /dev/sda, /dev/sdb (7m42s).", "/root/slinstaller.log", "Remove the installation medium, then reboot"}, nil},
		{false, "reboot", []string{"Remove the installation medium now: the machine will restart."}, []string{"slinstaller.log"}},
		{false, "poweroff", []string{"the machine will power off."}, nil},
		{false, "halt", []string{"the machine will halt."}, nil},
		{false, "kexec", nil, []string{"installation medium"}},
	} {
		got := completionSummary([]string{"/dev/sda", "/dev/sdb"}, 7*time.Minute+42*time.Second+300*time.Millisecond, tc.logSaved, tc.power)
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%+v: missing %q:\n%s", tc, w, got)
			}
		}
		for _, n := range tc.not {
			if strings.Contains(got, n) {
				t.Errorf("%+v: has %q:\n%s", tc, n, got)
			}
		}
	}
}

// --edition: a name it does not know is refused before anything; on a
// config file it replaces the config's edition, and the dry run says what
// the edition installs.
func TestEditionFlag(t *testing.T) {
	if _, _, err := runWith(t, "", "--edition", "kde"); err == nil || !strings.Contains(err.Error(), `--edition "kde" is not one of minimal-server, server, kde-minimal`) {
		t.Errorf("unknown edition: %v", err)
	}
	dir := t.TempDir()
	bin := onlyTools(t, dir)
	path := writeConfig(t, dir, plainConfig())
	setListing(t, bin, `{"name":"slitest0","path":"`+testDisk+`","size":64000000000,"type":"disk"}`)
	_, errOut, err := runWith(t, "", path)
	if err != nil || !strings.Contains(errOut, "Installs Sunlight Linux Minimal Server: sunlight-base ") {
		t.Errorf("default edition: %v\n%s", err, errOut)
	}
	_, errOut, err = runWith(t, "", "--edition", "server", path)
	if err != nil || !strings.Contains(errOut, "Installs Sunlight Linux Server: sunlight-base ") || !strings.Contains(errOut, " linux-firmware") {
		t.Errorf("--edition server: %v\n%s", err, errOut)
	}
}
