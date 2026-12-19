package controller

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sunlightlinux/slinstaller/pkg/config"
	"github.com/sunlightlinux/slinstaller/pkg/storage"
	"github.com/sunlightlinux/slinstaller/pkg/system"
)

// These tests run the stages after partitioning one at a time against a
// temporary target tree, with the commands recorded rather than run. mount
// and fstab are left out: they make real mount(2) and blkid calls, which only
// a VM install exercises honestly.

// stagedInstaller builds an installer over a temp root for cfg, the way
// Install does, without running anything.
func stagedInstaller(t *testing.T, cfg *config.Config, r *recorder) *installer {
	t.Helper()
	plan, err := cfg.Plan()
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	root := t.TempDir()
	return &installer{
		cfg:  cfg,
		plan: plan,
		// The host's own disks are never this test's.
		opts: Options{Root: root, Runner: r.run, Devices: noDevices},
		mnt:  storage.NewMounter(root),
	}
}

// readTarget returns a file from the target tree, failing the test if it is
// missing.
func readTarget(t *testing.T, in *installer, rel ...string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{in.opts.Root}, rel...)...))
	if err != nil {
		t.Fatalf("read %s: %v", filepath.Join(rel...), err)
	}
	return string(data)
}

// mkTarget creates a directory in the target tree, as the base install would
// have.
func mkTarget(t *testing.T, in *installer, rel ...string) string {
	t.Helper()
	dir := filepath.Join(append([]string{in.opts.Root}, rel...)...)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// grubCmdline pulls the kernel command line out of the target's
// /etc/default/grub: GRUB_CMDLINE_LINUX (what every entry gets) then
// GRUB_CMDLINE_LINUX_DEFAULT, as a normal boot entry has them.
func grubCmdline(t *testing.T, in *installer) string {
	t.Helper()
	var always, normal string
	for _, line := range strings.Split(readTarget(t, in, "etc", "default", "grub"), "\n") {
		if v, ok := strings.CutPrefix(line, "GRUB_CMDLINE_LINUX="); ok {
			always = strings.Trim(v, `"`)
		}
		if v, ok := strings.CutPrefix(line, "GRUB_CMDLINE_LINUX_DEFAULT="); ok {
			normal = strings.Trim(v, `"`)
		}
	}
	return strings.TrimSpace(always + " " + normal)
}

func TestBootloaderWritesKernelCommandLine(t *testing.T) {
	cfg := twoPartConfig()
	cfg.KernelArguments = &config.KernelArguments{
		Add:    []string{"quiet", "loglevel=7", "nomodeset", "console=ttyS0,115200"},
		Remove: []string{"nomodeset"},
	}
	lv := 3
	cfg.ConsoleLogLevel = &lv

	var r recorder
	in := stagedInstaller(t, cfg, &r)
	mkTarget(t, in, "etc", "default")
	// The base install put slinit in the target, and its boot service.
	bin := mkTarget(t, in, "usr", "bin")
	if err := os.WriteFile(filepath.Join(bin, "slinit"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(mkTarget(t, in, "usr", "lib", "slinit.d"), "boot"), nil, 0o644)

	if err := in.bootloader(); err != nil {
		t.Fatalf("bootloader: %v", err)
	}

	args := strings.Fields(grubCmdline(t, in))
	has := func(a string) bool {
		for _, x := range args {
			if x == a {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"quiet", "console=ttyS0,115200", "loglevel=3", slinitInitArg} {
		if !has(want) {
			t.Errorf("kernel command line missing %q: %v", want, args)
		}
	}
	// A removed argument is not written, and the configured log level
	// replaces the one among the arguments.
	for _, not := range []string{"nomodeset", "loglevel=7"} {
		if has(not) {
			t.Errorf("kernel command line still has %q: %v", not, args)
		}
	}
	// A plain layout has nothing for the initramfs to unlock or assemble.
	for _, a := range args {
		if strings.HasPrefix(a, "rd.") {
			t.Errorf("plain layout got initramfs argument %q", a)
		}
	}

	flat := r.flat()
	for _, want := range []string{"grub-install", "grub-mkconfig"} {
		if !strings.Contains(flat, want) {
			t.Errorf("bootloader commands missing %q\n%s", want, flat)
		}
	}
	// No crypt, LVM or RAID: the initramfs from base-install stands.
	if strings.Contains(flat, "xbps-reconfigure") {
		t.Errorf("plain layout rebuilt the initramfs:\n%s", flat)
	}
}

// Where /sbin/init is slinit already, the command line names no init:
// one there would outlast a switch of the "init" group to runit-void.
func TestBootloaderLeavesInitOutWhenInitIsSlinit(t *testing.T) {
	var r recorder
	in := stagedInstaller(t, twoPartConfig(), &r)
	mkTarget(t, in, "etc", "default")
	bin := mkTarget(t, in, "usr", "bin")
	if err := os.WriteFile(filepath.Join(bin, "slinit"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.Symlink("slinit", filepath.Join(bin, "init"))
	os.Symlink("usr/bin", filepath.Join(in.opts.Root, "sbin"))
	os.WriteFile(filepath.Join(mkTarget(t, in, "usr", "lib", "slinit.d"), "boot"), nil, 0o644)
	if err := in.bootloader(); err != nil {
		t.Fatalf("bootloader: %v", err)
	}
	if got := grubCmdline(t, in); strings.Contains(got, "init=") {
		t.Errorf("init= written though /sbin/init is slinit: %q", got)
	}
}

func TestBootloaderLeavesSlinitOutWhenAbsentOrRemoved(t *testing.T) {
	// No slinit in the target: the argument is not forced.
	var r recorder
	in := stagedInstaller(t, twoPartConfig(), &r)
	mkTarget(t, in, "etc", "default")
	if err := in.bootloader(); err != nil {
		t.Fatalf("bootloader: %v", err)
	}
	if got := grubCmdline(t, in); strings.Contains(got, "init=") {
		t.Errorf("init= written without slinit in the target: %q", got)
	}

	// slinit present, but the config removes the argument.
	cfg := twoPartConfig()
	cfg.KernelArguments = &config.KernelArguments{Add: []string{"quiet"}, Remove: []string{slinitInitArg}}
	in = stagedInstaller(t, cfg, &r)
	mkTarget(t, in, "etc", "default")
	bin := mkTarget(t, in, "usr", "bin")
	if err := os.WriteFile(filepath.Join(bin, "slinit"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := in.bootloader(); err != nil {
		t.Fatalf("bootloader: %v", err)
	}
	if got := grubCmdline(t, in); strings.Contains(got, "init=") || !strings.Contains(got, "quiet") {
		t.Errorf("removed init= argument was written, or quiet lost: %q", got)
	}
}

func TestBootloaderAppendsToThePackagedGrubDefault(t *testing.T) {
	// /etc/default/grub comes from the grub package; the installer's lines
	// are appended so they win, and the package's are kept.
	var r recorder
	cfg := twoPartConfig()
	cfg.KernelArguments = &config.KernelArguments{Add: []string{"quiet"}}
	in := stagedInstaller(t, cfg, &r)
	dir := mkTarget(t, in, "etc", "default")
	if err := os.WriteFile(filepath.Join(dir, "grub"), []byte("GRUB_TIMEOUT=5\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := in.bootloader(); err != nil {
		t.Fatalf("bootloader: %v", err)
	}
	got := readTarget(t, in, "etc", "default", "grub")
	if !strings.HasPrefix(got, "GRUB_TIMEOUT=5\n") {
		t.Errorf("packaged grub default was not kept at the top:\n%s", got)
	}
	if !strings.Contains(got, "GRUB_DISTRIBUTOR=") || !strings.Contains(got, `GRUB_CMDLINE_LINUX_DEFAULT="quiet"`) {
		t.Errorf("installer lines missing:\n%s", got)
	}
}

func TestBaseInstallPassesRepoPackagesAndProxy(t *testing.T) {
	cfg := twoPartConfig()
	cfg.HTTPSProxy = "http://proxy.example:3128"
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	in.opts.Repo = "https://repo.example/current"
	in.opts.Packages = []string{"sunlight-base", "grub-x86_64-efi"}

	if err := in.baseInstall(); err != nil {
		t.Fatalf("baseInstall: %v", err)
	}
	flat := r.flat()
	for _, want := range []string{
		"xbps-install", in.opts.Root, "https://repo.example/current",
		"sunlight-base", "grub-x86_64-efi", "proxy.example:3128",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("base install commands missing %q\n%s", want, flat)
		}
	}
}

func TestBaseInstallWritesTheSunlightMirrorRepo(t *testing.T) {
	var r recorder
	in := stagedInstaller(t, twoPartConfig(), &r)
	in.opts.Repo = "https://repo.example/current"
	in.opts.ExtraRepos = []string{"http://repo-default.ionutnechita.ro/current"}
	in.opts.Packages = []string{"sunlight-base"}

	if err := in.baseInstall(); err != nil {
		t.Fatalf("baseInstall: %v", err)
	}
	// The mirror is recorded in the target so a later `xbps-install -Su`
	// reaches Sunlight, not only Void.
	got := readTarget(t, in, "etc", "xbps.d", "10-sunlight.conf")
	if !strings.Contains(got, "repository=http://repo-default.ionutnechita.ro/current") {
		t.Errorf("target repo config missing the mirror\n%s", got)
	}
}

func TestBaseInstallWithoutExtraReposWritesNoSunlightRepo(t *testing.T) {
	var r recorder
	in := stagedInstaller(t, twoPartConfig(), &r)
	in.opts.Repo = "https://repo.example/current"
	in.opts.Packages = []string{"sunlight-base"}

	if err := in.baseInstall(); err != nil {
		t.Fatalf("baseInstall: %v", err)
	}
	if _, err := os.Stat(filepath.Join(in.opts.Root, "etc", "xbps.d", "10-sunlight.conf")); !os.IsNotExist(err) {
		t.Errorf("wrote a sunlight repo config with no ExtraRepos (err=%v)", err)
	}
}

func TestSaveConfigWritesAPrivateReplayableCopy(t *testing.T) {
	cfg := twoPartConfig()
	cfg.Hostname = "sunlight"
	cfg.KernelProfile = "Server"
	var r recorder
	in := stagedInstaller(t, cfg, &r)

	if err := in.saveConfig(); err != nil {
		t.Fatalf("saveConfig: %v", err)
	}
	path := filepath.Join(in.opts.Root, "root", "slinstaller.yaml")
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// It names the accounts' password hashes: root only.
	if st.Mode().Perm() != 0o600 {
		t.Errorf("saved config mode = %v, want 0600", st.Mode().Perm())
	}
	got := readTarget(t, in, "root", "slinstaller.yaml")
	for _, want := range []string{"# Written by slinstaller", "hostname: sunlight", "kernel-profile: Server", "name: sda"} {
		if !strings.Contains(got, want) {
			t.Errorf("saved config missing %q\n%s", want, got)
		}
	}
	// It loads back as a config, which is the point of saving it.
	if _, err := config.Load(path); err != nil {
		t.Errorf("saved config does not load: %v", err)
	}
}

// swapFileSize reaches fallocate as the bytes the config check read it as.
// Passed as written, a size Validate accepts and fallocate does not
// ("2e9", "1048576.5", "0") failed the install after the wipe and the
// base install, and "1GB" was 10^9 bytes to fallocate but 2^30 to the
// config. "0" is no swap file, as clr-installer documents it.
func TestSwapfileSizeIsBytes(t *testing.T) {
	for size, want := range map[string]string{"2e9": "2000000000", "1GB": "1073741824", "1.5M": "1572864", "64MiB": "67108864"} {
		cfg := twoPartConfig()
		cfg.SwapFileSize = size
		var r recorder
		in := stagedInstaller(t, cfg, &r)
		mkTarget(t, in, "etc")
		if err := in.swapfile(); err != nil {
			t.Fatalf("%s: swapfile: %v", size, err)
		}
		if flat := r.flat(); !strings.Contains(flat, "fallocate -l "+want+" ") {
			t.Errorf("%s: want fallocate -l %s, ran:\n%s", size, want, flat)
		}
	}
	cfg := twoPartConfig()
	cfg.SwapFileSize = "0"
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	if err := in.swapfile(); err != nil || len(r.cmds) != 0 {
		t.Errorf("swapFileSize 0: %v, ran:\n%s", err, r.flat())
	}
	if _, err := os.Stat(filepath.Join(in.opts.Root, "etc", "fstab")); err == nil {
		t.Error("fstab written for swapFileSize 0")
	}
}

func TestSwapfileStage(t *testing.T) {
	// No swap file asked for: nothing runs and fstab is not touched.
	var r recorder
	in := stagedInstaller(t, twoPartConfig(), &r)
	if err := in.swapfile(); err != nil {
		t.Fatalf("swapfile: %v", err)
	}
	if len(r.cmds) != 0 {
		t.Errorf("swapfile ran commands with no swapFileSize: %s", r.flat())
	}
	if _, err := os.Stat(filepath.Join(in.opts.Root, "etc", "fstab")); err == nil {
		t.Error("fstab created with no swap file")
	}

	// With a size: the file is made, and fstab gains its line after what
	// the fstab stage wrote.
	cfg := twoPartConfig()
	cfg.SwapFileSize = "2G"
	r = recorder{}
	in = stagedInstaller(t, cfg, &r)
	etc := mkTarget(t, in, "etc")
	if err := os.WriteFile(filepath.Join(etc, "fstab"), []byte("UUID=abc / ext4 defaults 0 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := in.swapfile(); err != nil {
		t.Fatalf("swapfile: %v", err)
	}
	if flat := r.flat(); !strings.Contains(flat, "mkswap") || !strings.Contains(flat, in.opts.Root) {
		t.Errorf("swap file commands wrong:\n%s", flat)
	}
	fstab := readTarget(t, in, "etc", "fstab")
	if !strings.HasPrefix(fstab, "UUID=abc / ext4") || !strings.Contains(fstab, storage.SwapFileFstab) {
		t.Errorf("fstab after swapfile:\n%s", fstab)
	}
}

func TestCrypttabStageIsANoOpWithoutEncryption(t *testing.T) {
	var r recorder
	in := stagedInstaller(t, twoPartConfig(), &r)
	if err := in.crypttab(); err != nil {
		t.Fatalf("crypttab: %v", err)
	}
	if _, err := os.Stat(filepath.Join(in.opts.Root, "etc", "crypttab")); err == nil {
		t.Error("crypttab written for an unencrypted layout")
	}
	if in.keyfile != "" || len(r.cmds) != 0 {
		t.Errorf("unencrypted layout set up a keyfile (%q) or ran commands: %s", in.keyfile, r.flat())
	}
}

func TestStageNamesMatchTheStages(t *testing.T) {
	names := StageNames()
	if len(names) == 0 || names[0] != "pre-install" || names[len(names)-1] != "verify" {
		t.Fatalf("stage names = %v", names)
	}
	// The destructive step comes before anything is mounted or installed.
	idx := map[string]int{}
	for i, n := range names {
		idx[n] = i
	}
	for _, pair := range [][2]string{
		{"partition", "mount"}, {"mount", "base-install"}, {"base-install", "fstab"},
		{"fstab", "bootloader"}, {"bootloader", "first-boot"}, {"network", "save-config"},
		{"post-install", "verify"},
	} {
		a, aok := idx[pair[0]]
		b, bok := idx[pair[1]]
		if !aok || !bok || a >= b {
			t.Errorf("stage %q must come before %q: %v", pair[0], pair[1], names)
		}
	}
}

func TestFirstBootConfiguresTheTarget(t *testing.T) {
	cfg := twoPartConfig()
	cfg.Hostname = "ceres"
	cfg.Timezone = "Europe/Bucharest"
	cfg.Keyboard = "us"
	cfg.Language = "en_US.UTF-8"
	lv := 3
	cfg.ConsoleLogLevel = &lv
	cfg.Users = []*config.User{
		{Login: "ion", UserName: "Ion", Password: "$6$hash", Admin: true, SSHKeys: []string{"ssh-ed25519 AAAA ion@host"}},
		{Login: "guest", Password: "$6$other"},
		nil,         // tolerated, as a hand-written config may carry one
		{Login: ""}, // skipped: Validate reports it
	}

	var r recorder
	in := stagedInstaller(t, cfg, &r)
	// A glibc target lists its locales commented out.
	def := mkTarget(t, in, "etc", "default")
	if err := os.WriteFile(filepath.Join(def, "libc-locales"), []byte("#en_US.UTF-8 UTF-8\n#ro_RO.UTF-8 UTF-8\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := in.firstBoot(); err != nil {
		t.Fatalf("firstBoot: %v", err)
	}

	if got := readTarget(t, in, "etc", "hostname"); got != "ceres\n" {
		t.Errorf("hostname = %q", got)
	}
	if id := strings.TrimSpace(readTarget(t, in, "etc", "machine-id")); len(id) != 32 {
		t.Errorf("machine-id = %q, want 32 hex digits", id)
	}
	if link, err := os.Readlink(filepath.Join(in.opts.Root, "etc", "localtime")); err != nil || link != "/usr/share/zoneinfo/Europe/Bucharest" {
		t.Errorf("localtime -> %q, %v", link, err)
	}
	if got := readTarget(t, in, "etc", "rc.conf"); !strings.Contains(got, `KEYMAP="us"`) {
		t.Errorf("rc.conf:\n%s", got)
	}
	if got := readTarget(t, in, "etc", "locale.conf"); got != "LANG=en_US.UTF-8\n" {
		t.Errorf("locale.conf = %q", got)
	}
	// Only the chosen locale is enabled.
	if got := readTarget(t, in, "etc", "default", "libc-locales"); got != "en_US.UTF-8 UTF-8\n#ro_RO.UTF-8 UTF-8\n" {
		t.Errorf("libc-locales:\n%s", got)
	}
	if got := readTarget(t, in, "etc", "sysctl.d", "10-printk.conf"); !strings.Contains(got, "kernel.printk = 3 4 1 7") {
		t.Errorf("printk sysctl:\n%s", got)
	}
	if got := readTarget(t, in, "home", "ion", ".ssh", "authorized_keys"); got != "ssh-ed25519 AAAA ion@host\n" {
		t.Errorf("authorized_keys = %q", got)
	}
	if got := readTarget(t, in, "etc", "sudoers.d", "00-wheel"); !strings.Contains(got, "%wheel") {
		t.Errorf("sudoers wheel:\n%s", got)
	}

	flat := r.flat()
	root := in.opts.Root
	for _, want := range []string{
		// The enabled locale has to be generated.
		"chroot " + root + " xbps-reconfigure -f glibc-locales",
		"chroot " + root + " useradd -m -G wheel -c Ion -p $6$hash ion",
		"chroot " + root + " useradd -m -p $6$other guest",
		"chroot " + root + " chown ion:ion /home/ion/.ssh /home/ion/.ssh/authorized_keys",
		// An administrator exists, so root's password login is locked.
		"chroot " + root + " usermod --lock root",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("first-boot commands missing %q\n%s", want, flat)
		}
	}
	if n := strings.Count(flat, "useradd"); n != 2 {
		t.Errorf("useradd ran %d times, want 2 (nil and nameless users skipped)\n%s", n, flat)
	}
}

// sudo reads sudoers.d in lexical order and the last rule that matches
// decides: the wheel group's comes before any account's own.
func TestWheelRuleComesBeforeTheConfigsOwn(t *testing.T) {
	for _, login := range []string{"demo", "ops", "zed", "_svc", "Ion"} {
		cfg := twoPartConfig()
		cfg.Users = []*config.User{{Login: login, Admin: true}}
		rule := login + " ALL=(ALL) NOPASSWD: ALL\n"
		cfg.WriteFiles = []*config.WriteFile{{Path: "/etc/sudoers.d/" + login, Content: rule, Permissions: "0440"}}
		var r recorder
		in := stagedInstaller(t, cfg, &r)
		if err := in.firstBoot(); err != nil {
			t.Fatalf("firstBoot: %v", err)
		}
		// ReadDir sorts by name, as sudo does.
		ents, err := os.ReadDir(filepath.Join(in.opts.Root, "etc", "sudoers.d"))
		if err != nil || len(ents) != 2 {
			t.Fatalf("%s: sudoers.d has %v, %v", login, ents, err)
		}
		if ents[1].Name() != login {
			t.Errorf("%s's own rule is read before the wheel group's: %v", login, ents)
		}
	}
}

// A config that replaces or removes sudoers.d/wheel means the installer's
// rule: a copy under another name would go on allowing what it takes away.
func TestConfigsOwnWheelRuleReplacesTheInstallers(t *testing.T) {
	const strict = "%wheel ALL=(ALL) /usr/bin/xbps-install\n"
	for name, set := range map[string]func(*config.Config){
		"write-files": func(c *config.Config) {
			c.WriteFiles = []*config.WriteFile{{Path: "/etc//sudoers.d/wheel", Content: strict, Permissions: "0440"}}
		},
		"post-install": func(c *config.Config) {
			c.PostInstall = []*config.Hook{nil, {Chroot: true, Cmd: "rm /etc/sudoers.d/wheel"}}
		},
		"stage hook": func(c *config.Config) {
			c.StageHooks = map[string][]*config.Hook{"first-boot": {{Cmd: "rm $chrootDir/etc/sudoers.d/wheel"}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := twoPartConfig()
			cfg.Users = []*config.User{{Login: "ops", Admin: true, Password: "$6$x"}}
			set(cfg)
			var r recorder
			in := stagedInstaller(t, cfg, &r)
			if got := in.wheelSudoers(); got != "wheel" {
				t.Errorf("the rule is written as %s", got)
			}
			if name == "write-files" && os.Geteuid() != 0 {
				t.Skip("only root writes over the 0440 file")
			}
			if err := in.firstBoot(); err != nil {
				t.Fatalf("firstBoot: %v", err)
			}
			ents, err := os.ReadDir(filepath.Join(in.opts.Root, "etc", "sudoers.d"))
			if err != nil || len(ents) != 1 || ents[0].Name() != "wheel" {
				t.Fatalf("sudoers.d has %v (%v), want only wheel", ents, err)
			}
			if got := readTarget(t, in, "etc", "sudoers.d", "wheel"); name == "write-files" && got != strict {
				t.Errorf("sudoers wheel = %q, want the config's", got)
			}
		})
	}
}

func TestFirstBootWithoutAnAdminKeepsRootUsable(t *testing.T) {
	// With no administrator there is nobody to reach root through sudo, so
	// root must not be locked and no sudoers drop-in is written.
	cfg := twoPartConfig()
	cfg.Users = []*config.User{{Login: "guest", Password: "$6$x"}}
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	if err := in.firstBoot(); err != nil {
		t.Fatalf("firstBoot: %v", err)
	}
	if flat := r.flat(); strings.Contains(flat, "usermod --lock root") {
		t.Errorf("root locked with no administrator:\n%s", flat)
	}
	if ents, _ := os.ReadDir(filepath.Join(in.opts.Root, "etc", "sudoers.d")); len(ents) > 0 {
		t.Errorf("sudoers drop-in written with no administrator: %v", ents)
	}
	// Nothing was configured, so nothing optional is written either.
	for _, rel := range []string{"etc/hostname", "etc/localtime", "etc/locale.conf", "etc/sysctl.d/10-printk.conf"} {
		if _, err := os.Lstat(filepath.Join(in.opts.Root, rel)); err == nil {
			t.Errorf("%s written though the config left it unset", rel)
		}
	}
}

func TestNetworkStageOnARunitTarget(t *testing.T) {
	cfg := twoPartConfig()
	cfg.NetworkInterfaces = []*config.Interface{{
		Name:    "eth0",
		Addrs:   []*config.Address{{IP: "192.168.1.10", Netmask: "255.255.255.0"}},
		Gateway: "192.168.1.1",
		DNS:     "1.1.1.1",
	}}
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	etc := mkTarget(t, in, "etc")
	if err := os.WriteFile(filepath.Join(etc, "dhcpcd.conf"), []byte("# packaged default\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := in.network(); err != nil {
		t.Fatalf("network: %v", err)
	}
	conf := readTarget(t, in, "etc", "dhcpcd.conf")
	if !strings.HasPrefix(conf, "# packaged default\n") {
		t.Errorf("packaged dhcpcd.conf was not kept:\n%s", conf)
	}
	for _, want := range []string{"interface eth0", "192.168.1.10", "192.168.1.1", "1.1.1.1"} {
		if !strings.Contains(conf, want) {
			t.Errorf("dhcpcd.conf missing %q\n%s", want, conf)
		}
	}
	// No slinit boot services in the target: runit's dhcpcd is enabled.
	link, err := os.Readlink(filepath.Join(in.opts.Root, "etc", "runit", "runsvdir", "default", "dhcpcd"))
	if err != nil || link != "/etc/sv/dhcpcd" {
		t.Errorf("dhcpcd service link -> %q, %v", link, err)
	}
}

func TestNetworkStageOnASlinitTarget(t *testing.T) {
	enabled := func(in *installer, name string) bool {
		_, err := os.Lstat(filepath.Join(in.opts.Root, "etc", "slinit.d", "boot.d", name))
		return err == nil
	}
	slinitTarget := func(cfg *config.Config) *installer {
		var r recorder
		in := stagedInstaller(t, cfg, &r)
		dir := mkTarget(t, in, "usr", "lib", "slinit.d")
		for _, svc := range []string{"boot", "sshd"} {
			if err := os.WriteFile(filepath.Join(dir, svc), []byte("type = internal\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return in
	}

	// Default: sshd and the daily update are enabled; runit is not touched.
	in := slinitTarget(twoPartConfig())
	if err := in.network(); err != nil {
		t.Fatalf("network: %v", err)
	}
	if !enabled(in, "sshd") || !enabled(in, "sunlight-autoupdate") {
		t.Error("sshd or the update service not enabled on a slinit target")
	}
	if _, err := os.Lstat(filepath.Join(in.opts.Root, "etc", "runit")); err == nil {
		t.Error("runit service enabled on a slinit target")
	}

	// autoUpdate: false installs the service but leaves it disabled.
	cfg := twoPartConfig()
	off := false
	cfg.AutoUpdate = &off
	in = slinitTarget(cfg)
	if err := in.network(); err != nil {
		t.Fatalf("network: %v", err)
	}
	if enabled(in, "sunlight-autoupdate") {
		t.Error("update service enabled though autoUpdate is false")
	}
	if _, err := os.Stat(filepath.Join(in.opts.Root, "etc", "slinit.d", "sunlight-autoupdate")); err != nil {
		t.Errorf("update service not installed: %v", err)
	}
}

// A btrfs root gets a No_COW swap file; an ext4 one a plain one.
func TestSwapfileOnBtrfs(t *testing.T) {
	cfg := twoPartConfig()
	cfg.SwapFileSize = "2G"
	cfg.TargetMedia[0].Children[1].FsType = "btrfs"
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	mkTarget(t, in, "etc")
	if err := in.swapfile(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.flat(), "chattr +C "+filepath.Join(in.opts.Root, "swapfile")) {
		t.Errorf("btrfs root, swap file not No_COW:\n%s", r.flat())
	}
	cfg.TargetMedia[0].Children[1].FsType = "ext4"
	r = recorder{}
	in = stagedInstaller(t, cfg, &r)
	mkTarget(t, in, "etc")
	if err := in.swapfile(); err != nil || strings.Contains(r.flat(), "chattr") {
		t.Errorf("ext4 root: %v\n%s", err, r.flat())
	}
}

// A dhcpcd.conf that ends inside an interface block (one carried over from
// the live system) still gets the bond's members excluded: the global
// option goes before the first block, where dhcpcd reads it. Written
// twice (a resume), nothing is repeated.
func TestDhcpcdGlobalGoesBeforeTheBlocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dhcpcd.conf")
	os.WriteFile(path, []byte("hostname\noption rapid_commit\ninterface wlan0\nenv ifwireless=1\n"), 0o644)
	global := "\n# members of a bond or bridge, configured by slinstaller\ndenyinterfaces eth0 eth1\n"
	conf := global + "\n# static interfaces configured by slinstaller\ninterface bond0\nstatic ip_address=10.0.0.2/24\n"
	for i := 0; i < 2; i++ {
		if err := writeDhcpcdConf(path, global, conf); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := os.ReadFile(path)
	text := string(got)
	deny, block := strings.Index(text, "denyinterfaces eth0 eth1"), strings.Index(text, "interface wlan0")
	if deny < 0 || deny > block || strings.Count(text, "denyinterfaces") != 1 || strings.Count(text, "interface bond0") != 1 {
		t.Errorf("dhcpcd.conf:\n%s", text)
	}
	if !strings.HasSuffix(text, "interface bond0\nstatic ip_address=10.0.0.2/24\n") {
		t.Errorf("the stanzas are not at the end:\n%s", text)
	}
}

// Whatever the file looked like — absent, empty, starting with a block,
// ending without a newline — writing twice gives what writing once does,
// and no line is glued to another.
func TestDhcpcdConfIsWrittenOnce(t *testing.T) {
	global := "\n# members of a bond or bridge, configured by slinstaller\ndenyinterfaces eth0 eth1\n"
	conf := global + "\n# static interfaces configured by slinstaller\ninterface bond0\nstatic ip_address=10.0.0.2/24\n"
	for name, start := range map[string]*string{
		"absent": nil, "empty": new(string),
		"a block first":   ptr("interface wlan0\nenv ifwireless=1\n"),
		"no last newline": ptr("hostname\nslaac private"),
	} {
		path := filepath.Join(t.TempDir(), "dhcpcd.conf")
		if start != nil {
			os.WriteFile(path, []byte(*start), 0o644)
		}
		if err := writeDhcpcdConf(path, global, conf); err != nil {
			t.Fatal(err)
		}
		once, _ := os.ReadFile(path)
		if err := writeDhcpcdConf(path, global, conf); err != nil {
			t.Fatal(err)
		}
		twice, _ := os.ReadFile(path)
		if string(once) != string(twice) {
			t.Errorf("%s: the second write changed it:\n%s\n---\n%s", name, once, twice)
		}
		text := string(once)
		if strings.Count(text, "denyinterfaces") != 1 || strings.Count(text, "interface bond0") != 1 || strings.Contains(text, "private#") {
			t.Errorf("%s:\n%s", name, text)
		}
	}
}

func ptr(s string) *string { return &s }

// dhcpcd reads a global option only before the first block, and a block
// starts at an interface, an ssid or a profile line. And with no global
// option to place, the stanzas still start on a line of their own after a
// file that ends without a newline.
func TestDhcpcdConfBlocksAndLastLine(t *testing.T) {
	global := "\n# members of a bond or bridge, configured by slinstaller\ndenyinterfaces eth0 eth1\n"
	stanzas := "\n# static interfaces configured by slinstaller\ninterface bond0\nstatic ip_address=10.0.0.2/24\n"
	for _, block := range []string{"ssid home", "profile static_eth0", "interface wlan0"} {
		path := filepath.Join(t.TempDir(), "dhcpcd.conf")
		os.WriteFile(path, []byte("hostname\n"+block+"\nenv x=1\n"), 0o644)
		if err := writeDhcpcdConf(path, global, global+stanzas); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(path)
		want := "hostname\n# members of a bond or bridge, configured by slinstaller\ndenyinterfaces eth0 eth1\n\n" + block + "\nenv x=1\n" + stanzas
		if string(got) != want {
			t.Errorf("%s:\n%s\nwant:\n%s", block, got, want)
		}
	}
	path := filepath.Join(t.TempDir(), "dhcpcd.conf")
	os.WriteFile(path, []byte("hostname\nslaac private"), 0o644)
	if err := writeDhcpcdConf(path, "", stanzas); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != "hostname\nslaac private\n"+stanzas {
		t.Errorf("no global, no last newline:\n%s", got)
	}
}

// An init= the config adds is the one the system boots with.
func TestConfigInitWins(t *testing.T) {
	cfg := twoPartConfig()
	cfg.KernelArguments = &config.KernelArguments{Add: []string{"init=/usr/bin/runit-init"}}
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	mkTarget(t, in, "etc", "default")
	os.WriteFile(filepath.Join(mkTarget(t, in, "usr", "bin"), "slinit"), nil, 0o755)
	os.WriteFile(filepath.Join(mkTarget(t, in, "usr", "lib", "slinit.d"), "boot"), nil, 0o644)
	if err := in.bootloader(); err != nil {
		t.Fatal(err)
	}
	if line := grubCmdline(t, in); !strings.Contains(line, "init=/usr/bin/runit-init") || strings.Contains(line, slinitInitArg) {
		t.Errorf("kernel command line: %s", line)
	}
}

// A link at /swapfile (a reused root, an image) is replaced, not followed by
// truncate and mkswap.
func TestSwapfileReplacesALink(t *testing.T) {
	cfg := twoPartConfig()
	cfg.SwapFileSize = "2G"
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	mkTarget(t, in, "etc")
	outside := filepath.Join(t.TempDir(), "precious")
	os.WriteFile(outside, []byte("data"), 0o644)
	os.Symlink(outside, filepath.Join(in.opts.Root, "swapfile"))
	if err := in.swapfile(); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(filepath.Join(in.opts.Root, "swapfile")); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		t.Error("the link is still there")
	}
	if got, _ := os.ReadFile(outside); string(got) != "data" {
		t.Error("the file behind the link was touched")
	}
}

// An account the target already has (an image that carries it, or the first
// attempt of a resumed install) is not made again; but what the config says
// of it is still applied. Skipped whole, an image's "ion" kept the image's
// password and stayed out of wheel while root was locked for there being an
// administrator: nobody could become root on the installed system.
func TestFirstBootAppliesTheConfigToAnExistingAccount(t *testing.T) {
	cfg := twoPartConfig()
	cfg.Users = []*config.User{{Login: "ion", UserName: "Ion", Password: "$6$hash", Admin: true}}
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	etc := mkTarget(t, in, "etc")
	if err := os.WriteFile(filepath.Join(etc, "passwd"), []byte("root:x:0:0::/root:/bin/sh\nion:x:1000:1000::/home/ion:/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := in.firstBoot(); err != nil {
		t.Fatalf("firstBoot: %v", err)
	}
	flat := r.flat()
	if strings.Contains(flat, "useradd") {
		t.Errorf("useradd ran for an account that exists:\n%s", flat)
	}
	if want := "chroot " + in.opts.Root + " usermod -a -G wheel -c Ion -p $6$hash ion"; !strings.Contains(flat, want) {
		t.Errorf("the existing account was not given the config's settings: want %q\n%s", want, flat)
	}
}

// sshd is enabled on a slinit system for remote use, a convenience: a
// target without its service (no openssh in the packages) failed the
// network stage, after the bootloader was in place, and the install with
// it. It is skipped with a warning; the rest of the stage still runs.
func TestNetworkWithoutSshdService(t *testing.T) {
	var r recorder
	in := stagedInstaller(t, twoPartConfig(), &r)
	var log bytes.Buffer
	in.opts.Log = &log
	os.WriteFile(filepath.Join(mkTarget(t, in, "usr", "lib", "slinit.d"), "boot"), nil, 0o644)
	if err := in.network(); err != nil {
		t.Fatalf("network without an sshd service: %v", err)
	}
	if !strings.Contains(log.String(), "sshd") {
		t.Errorf("no word of sshd in the log:\n%s", log.String())
	}
	if _, err := os.Lstat(filepath.Join(in.opts.Root, "etc", "slinit.d", "boot.d", "sshd")); err == nil {
		t.Error("a link to a service that does not exist was made")
	}
	// The update service, after sshd in the stage, is still installed.
	if _, err := os.Lstat(filepath.Join(in.opts.Root, "etc", "slinit.d", "boot.d", system.AutoUpdateServiceName)); err != nil {
		t.Errorf("the update service was not enabled: %v", err)
	}
}

// services: enables each named slinit service in the target, beside
// sshd. One the target has no service for is a warning, as sshd is (the
// bootloader is already in place); the others are enabled all the same.
func TestNetworkEnablesConfigServices(t *testing.T) {
	cfg := twoPartConfig()
	cfg.Services = []string{"docker", "no-such-daemon", "local-svc"}
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	var log bytes.Buffer
	in.opts.Log = &log
	dir := mkTarget(t, in, "usr", "lib", "slinit.d")
	for _, svc := range []string{"boot", "sshd", "docker"} {
		if err := os.WriteFile(filepath.Join(dir, svc), []byte("type = process\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// The administrator's service in /etc/slinit.d counts, as for sshd.
	if err := os.WriteFile(filepath.Join(mkTarget(t, in, "etc", "slinit.d"), "local-svc"), []byte("type = process\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := in.network(); err != nil {
		t.Fatalf("network: %v", err)
	}
	bootd := filepath.Join(in.opts.Root, "etc", "slinit.d", "boot.d")
	for name, want := range map[string]string{
		"sshd":      "/usr/lib/slinit.d/sshd",
		"docker":    "/usr/lib/slinit.d/docker",
		"local-svc": "/etc/slinit.d/local-svc",
	} {
		if got, err := os.Readlink(filepath.Join(bootd, name)); err != nil || got != want {
			t.Errorf("boot.d/%s -> %q, %v; want %s", name, got, err, want)
		}
	}
	if _, err := os.Lstat(filepath.Join(bootd, "no-such-daemon")); err == nil {
		t.Error("a link to a service that does not exist was made")
	}
	if !strings.Contains(log.String(), "warning: the target has no no-such-daemon service") {
		t.Errorf("no warning for the missing service in the log:\n%s", log.String())
	}
	if _, err := os.Lstat(filepath.Join(bootd, system.AutoUpdateServiceName)); err != nil {
		t.Errorf("the update service was not enabled: %v", err)
	}
}

// A service that is there but cannot be enabled is an error, not a
// warning: only a missing service file is passed over.
func TestNetworkConfigServiceLinkFails(t *testing.T) {
	cfg := twoPartConfig()
	cfg.Services = []string{"docker"}
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	dir := mkTarget(t, in, "usr", "lib", "slinit.d")
	for _, svc := range []string{"boot", "sshd", "docker"} {
		os.WriteFile(filepath.Join(dir, svc), nil, 0o644)
	}
	if err := in.network(); err != nil {
		t.Fatalf("network: %v", err)
	}
	// boot.d/docker a non-empty directory: the link cannot replace it.
	if err := os.Remove(filepath.Join(in.opts.Root, "etc", "slinit.d", "boot.d", "docker")); err != nil {
		t.Fatal(err)
	}
	mkTarget(t, in, "etc", "slinit.d", "boot.d", "docker", "x")
	if err := in.network(); err == nil || !strings.Contains(err.Error(), "enable slinit service docker") {
		t.Errorf("network with boot.d/docker unlinkable: %v", err)
	}
}

// services: names slinit services; a runit target boots none of them. The
// key is passed over with a warning, and the install goes on.
func TestNetworkServicesOnARunitTarget(t *testing.T) {
	cfg := twoPartConfig()
	cfg.Services = []string{"docker"}
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	var log bytes.Buffer
	in.opts.Log = &log
	if err := in.network(); err != nil {
		t.Fatalf("network: %v", err)
	}
	if !strings.Contains(log.String(), "does not boot slinit; services (docker) are not enabled") {
		t.Errorf("no warning for services on a runit target:\n%s", log.String())
	}
	if _, err := os.Lstat(filepath.Join(in.opts.Root, "etc", "slinit.d")); err == nil {
		t.Error("slinit service links made on a runit target")
	}
	if _, err := os.Readlink(filepath.Join(in.opts.Root, "etc", "runit", "runsvdir", "default", "dhcpcd")); err != nil {
		t.Errorf("runit's dhcpcd not enabled: %v", err)
	}
}

// dracut.conf.d linked absolutely inside an image (to /usr/lib/dracut/...)
// is followed inside the target, as the keyfile's drop-in is: joined
// plainly, the module drop-in was refused or written onto the live system.
func TestDracutModuleThroughALink(t *testing.T) {
	var r recorder
	in := stagedInstaller(t, twoPartConfig(), &r)
	real := mkTarget(t, in, "usr", "lib", "dracut", "dracut.conf.d")
	mkTarget(t, in, "etc")
	if err := os.Symlink("/usr/lib/dracut/dracut.conf.d", filepath.Join(in.opts.Root, "etc", "dracut.conf.d")); err != nil {
		t.Fatal(err)
	}
	if err := in.forceDracutModule("mdraid"); err != nil {
		t.Fatalf("forceDracutModule: %v", err)
	}
	if _, err := os.Stat(filepath.Join(real, "10-slinstaller-mdraid.conf")); err != nil {
		t.Errorf("the drop-in is not where the installed system's dracut reads: %v", err)
	}
}
