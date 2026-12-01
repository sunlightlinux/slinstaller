package main

import (
	"github.com/sunlightlinux/slinstaller/pkg/config"
	"github.com/sunlightlinux/slinstaller/pkg/system"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestPresentRepos(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "x86_64-repodata"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	notRepo := t.TempDir() // a directory with no index
	missing := filepath.Join(t.TempDir(), "absent")

	got := presentRepos([]string{missing, " " + repo + " ", "", notRepo})
	if len(got) != 1 || got[0] != repo {
		t.Errorf("presentRepos = %q, want only %q", got, repo)
	}
}

func TestCheckLocalPackages(t *testing.T) {
	withSlinit := []string{"sunlight-base", "grub-x86_64-efi"}
	runitOnly := []string{"base-system", "grub-x86_64-efi"}

	// The case this exists for: slinit asked for, no repository to take
	// it from. It must fail here, before the disk is touched.
	err := checkLocalPackages(withSlinit, nil, defaultLocalRepo)
	if err == nil {
		t.Fatal("sunlight-base with no local repository: got nil, want an error")
	}
	if !strings.Contains(err.Error(), defaultLocalRepo) || !strings.Contains(err.Error(), "--local-repo") {
		t.Errorf("error should name the path tried and the flag: %v", err)
	}

	if err := checkLocalPackages(withSlinit, []string{"/repo"}, defaultLocalRepo); err != nil {
		t.Errorf("with a local repository: %v", err)
	}
	if err := checkLocalPackages(runitOnly, nil, defaultLocalRepo); err != nil {
		t.Errorf("runit-only package set needs no local repository: %v", err)
	}
}

func TestDefaultPackagesBootSlinit(t *testing.T) {
	// The default install must be a slinit system. sunlight-base is what
	// brings slinit; base-system would bring runit-void, which conflicts
	// with it, so the two must never both be in the default set.
	set := "," + defaultPackages + ","
	if !strings.Contains(set, ",sunlight-base,") {
		t.Errorf("defaultPackages = %q, want sunlight-base in it", defaultPackages)
	}
	if strings.Contains(set, ",base-system,") {
		t.Errorf("defaultPackages = %q: base-system pulls runit-void, which conflicts with slinit", defaultPackages)
	}
	// pam-base's system-login names pam_slinit.so; without slpam a login
	// opens no session at all, silently, as the line is "-session".
	if !strings.Contains(set, ",slpam,") {
		t.Errorf("defaultPackages = %q, want slpam in it", defaultPackages)
	}
}

func TestUnderRoot(t *testing.T) {
	cases := []struct {
		path, root string
		want       bool
	}{
		{"/mnt/share/repo", "/mnt", true},    // the shadowed case
		{"/mnt", "/mnt", true},               // exactly the root
		{"/run/slshare/repo", "/mnt", false}, // the fix: outside the root
		{"/mnt-other/repo", "/mnt", false},   // prefix but not a path boundary
		{"https://repo.example/current", "/mnt", false},
		{"/anything", "/", false}, // root "/" never shadows
		{"/usr/share/slinstaller/repo", "/mnt", false},
	}
	for _, c := range cases {
		if got := underRoot(c.path, c.root); got != c.want {
			t.Errorf("underRoot(%q, %q) = %v, want %v", c.path, c.root, got, c.want)
		}
	}
}

// An empty timezone or keymap means "leave the target's default", and is
// not checked; a value that is set must name something the live system
// has. v1.10.0 checked "" as a name and refused every install that did not
// set both, the serial text flow included.
func TestCheckLocale(t *testing.T) {
	if err := checkLocale("", "", ""); err != nil {
		t.Errorf("empty timezone and keymap refused: %v", err)
	}
	if _, err := os.Stat("/usr/share/zoneinfo"); err == nil {
		if err := checkLocale("Not/AZone", "", ""); err == nil {
			t.Error("an unknown timezone was accepted")
		}
		if err := checkLocale("UTC", "", ""); err != nil {
			t.Errorf("UTC refused: %v", err)
		}
	}
	if ok, checked := system.ValidLocale("xx_YY.garbage"); checked && !ok {
		if err := checkLocale("", "", "xx_YY.garbage"); err == nil || !strings.Contains(err.Error(), "language") {
			t.Errorf("an unknown language was accepted: %v", err)
		}
	}
}

// --template writes a config that loads, plans the standard layout on the
// aliased disk, and that --block-device points elsewhere.
func TestTemplate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.yaml")
	if err := run([]string{"--template", path}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--template", path}); err == nil {
		t.Error("--template overwrote an existing file")
	}
	if err := run([]string{"--template", path + ".txt"}); err == nil {
		t.Error("--template accepted a file not ending in .yaml")
	}
	for alias, want := range map[string]string{"": "/dev/sda3", "disk:/dev/nvme0n1": "/dev/nvme0n1p3"} {
		var over []*config.StorageAlias
		if alias != "" {
			var a aliasFlag
			if err := a.Set(alias); err != nil {
				t.Fatal(err)
			}
			over = a
		}
		cfg, err := config.LoadWith(path, over)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := cfg.Plan()
		if err != nil {
			t.Fatal(err)
		}
		if root := plan.Parts[2]; root.Device != want || root.Mountpoint != "/" {
			t.Errorf("alias %q: root is %s at %s, want %s", alias, root.Device, root.Mountpoint, want)
		}
	}
}

// -c and --config name the config as the argument does; both at once is
// an error. A dry run of the template exercises the path end to end.
func TestConfigFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.yaml")
	if err := run([]string{"--template", path}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-c", path, path}); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Errorf("-c with an argument: %v", err)
	}
	if err := run([]string{"--config", path}); err != nil {
		t.Errorf("--config dry run: %v", err)
	}
}

func TestGenpassRejectsShortPassword(t *testing.T) {
	if err := run([]string{"--genpass", "short"}); err == nil || !strings.Contains(err.Error(), "at least 8") {
		t.Errorf("--genpass short: %v", err)
	}
}

// The installer must default to the Sunlight mirror, layered over Void.
func TestExtraRepoDefaultsToMirror(t *testing.T) {
	if defaultExtraRepo != "https://repo-default.ionutnechita.ro/current" {
		t.Errorf("defaultExtraRepo = %q, want the Sunlight mirror", defaultExtraRepo)
	}
	// The embedded key must be a real plist, named by its fingerprint.
	key, err := sunlightKeyFS.ReadFile("keys/sunlight-repo.plist")
	if err != nil || len(key) == 0 {
		t.Fatalf("embedded Sunlight key missing: %v", err)
	}
	if !strings.Contains(string(key), "public-key") {
		t.Error("embedded key is not an xbps key plist")
	}
	if !strings.HasSuffix(sunlightKeyFile, ".plist") || !strings.Contains(sunlightKeyFile, ":") {
		t.Errorf("sunlightKeyFile = %q, want a fingerprint .plist", sunlightKeyFile)
	}
}

// seedSunlightKey must merge the live medium's keys with the Sunlight key.
func TestSeedSunlightKey(t *testing.T) {
	live := t.TempDir()
	if err := os.WriteFile(filepath.Join(live, "void-a.plist"), []byte("void key"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir, err := seedSunlightKey(live)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	// Void's key carried over.
	if b, err := os.ReadFile(filepath.Join(dir, "void-a.plist")); err != nil || string(b) != "void key" {
		t.Errorf("live key not merged: %v", err)
	}
	// Sunlight key added, matching the embedded content.
	got, err := os.ReadFile(filepath.Join(dir, sunlightKeyFile))
	if err != nil {
		t.Fatalf("Sunlight key not seeded: %v", err)
	}
	want, _ := sunlightKeyFS.ReadFile("keys/sunlight-repo.plist")
	if string(got) != string(want) {
		t.Error("seeded Sunlight key differs from the embedded one")
	}
}

// The keys directory is cp -a'd into the target's /var/db/xbps/keys, so its
// mode becomes that directory's: it must be 0755 as xbps has it, not the
// 0700 MkdirTemp gives. The keys are public and written 0644, whatever mode
// the live medium's copy had.
func TestSeedSunlightKeyModes(t *testing.T) {
	live := t.TempDir()
	if err := os.WriteFile(filepath.Join(live, "void-a.plist"), []byte("void key"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := seedSunlightKey(live)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	for name, want := range map[string]os.FileMode{".": 0o755, "void-a.plist": 0o644, sunlightKeyFile: 0o644} {
		st, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != want {
			t.Errorf("%s: mode %v, want %v", name, st.Mode().Perm(), want)
		}
	}
}

// Each Go architecture maps to the name xbps gives it (the repodata file
// is <arch>-repodata), and this machine's is looked up the same way.
func TestXBPSArch(t *testing.T) {
	for goarch, want := range map[string]string{
		"amd64":   "x86_64",
		"arm64":   "aarch64",
		"386":     "i686",
		"riscv64": "riscv64", // named the same by both
		"ppc64le": "ppc64le",
	} {
		if got := xbpsArch(goarch); got != want {
			t.Errorf("xbpsArch(%q) = %q, want %q", goarch, got, want)
		}
	}
	if got := hostXBPSArch(); got != xbpsArch(runtime.GOARCH) {
		t.Errorf("hostXBPSArch() = %q, not the xbps name of %s", got, runtime.GOARCH)
	}
}

// A missing live keys dir is not fatal — the Sunlight key is still seeded.
func TestSeedSunlightKeyNoLiveDir(t *testing.T) {
	dir, err := seedSunlightKey(filepath.Join(t.TempDir(), "does-not-exist"))
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if _, err := os.Stat(filepath.Join(dir, sunlightKeyFile)); err != nil {
		t.Errorf("Sunlight key not seeded without a live dir: %v", err)
	}
}

func TestInstallPackagesEdition(t *testing.T) {
	cfg := plainConfig()
	plan, err := cfg.Plan()
	if err != nil {
		t.Fatal(err)
	}
	base := installPackages(defaultPackages, plan, cfg)
	if strings.Contains(strings.Join(base, " "), "plasma") || slices.Contains(base, "NetworkManager") {
		t.Errorf("minimal server: %v", base)
	}

	cfg.Edition = config.EditionKDEMinimal
	cfg.Packages = []string{"firefox", "sddm"}
	kde := installPackages(defaultPackages, plan, cfg)
	for _, p := range []string{"sunlight-base", "plasma-desktop", "sddm", "pipewire", "NetworkManager", "firefox"} {
		if !slices.Contains(kde, p) {
			t.Errorf("kde-minimal lacks %s: %v", p, kde)
		}
	}
	seen := map[string]bool{}
	for _, p := range kde {
		if seen[p] {
			t.Errorf("%s twice: %v", p, kde)
		}
		seen[p] = true
	}

	cfg.Edition, cfg.Packages = config.EditionServer, nil
	if srv := installPackages(defaultPackages, plan, cfg); !slices.Contains(srv, "smartmontools") || slices.Contains(srv, "NetworkManager") {
		t.Errorf("server: %v", srv)
	}
}
