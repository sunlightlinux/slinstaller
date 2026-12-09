package system

import (
	"os"
	"path/filepath"
	"testing"
)

// liveData points the validators at a small made-up data set: the zones
// Europe/Berlin and UTC, the keymaps de and us, the locales de_DE.UTF-8
// and en_US.UTF-8.
func liveData(t *testing.T) {
	t.Helper()
	sz, sk, sl, sc := zoneinfoDir, keymapsDir, localesFile, libcLocalesFile
	t.Cleanup(func() { zoneinfoDir, keymapsDir, localesFile, libcLocalesFile = sz, sk, sl, sc })
	d := t.TempDir()
	zoneinfoDir, keymapsDir = filepath.Join(d, "zoneinfo"), filepath.Join(d, "keymaps")
	localesFile, libcLocalesFile = filepath.Join(d, "SUPPORTED"), filepath.Join(d, "none")
	for _, f := range []string{"zoneinfo/Europe/Berlin", "zoneinfo/UTC", "keymaps/i386/qwertz/de.map.gz", "keymaps/i386/qwerty/us.map.gz"} {
		os.MkdirAll(filepath.Join(d, filepath.Dir(f)), 0o755)
		os.WriteFile(filepath.Join(d, f), []byte("x"), 0o644)
	}
	os.WriteFile(localesFile, []byte("de_DE.UTF-8 UTF-8\nen_US.UTF-8 UTF-8\n"), 0o644)
}

func liveRoot(t *testing.T, files map[string]string, localtime string) string {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "etc"), 0o755)
	for name, content := range files {
		os.WriteFile(filepath.Join(root, "etc", name), []byte(content), 0o644)
	}
	if localtime != "" {
		os.Symlink(localtime, filepath.Join(root, "etc", "localtime"))
	}
	return root
}

func TestLiveLocale(t *testing.T) {
	liveData(t)
	for _, tc := range []struct {
		name             string
		files            map[string]string
		localtime        string
		tz, keymap, lang string
	}{
		{"as slinstaller writes them", map[string]string{
			"rc.conf":     "# rc.conf\nKEYMAP=\"us\"\n# console keymap set by slinstaller\nKEYMAP=\"de\"\n",
			"locale.conf": "LANG=de_DE.UTF-8\n",
		}, "/usr/share/zoneinfo/Europe/Berlin", "Europe/Berlin", "de", "de_DE.UTF-8"},
		{"a relative link, vconsole.conf, single quotes", map[string]string{
			"vconsole.conf": "KEYMAP='de'\nFONT=eurlatgr\n",
			"locale.conf":   "LANG='en_US.UTF-8'\n",
		}, "../usr/share/zoneinfo/posix/Europe/Berlin", "Europe/Berlin", "de", "en_US.UTF-8"},
		{"rc.conf over vconsole.conf", map[string]string{
			"vconsole.conf": "KEYMAP=de\n", "rc.conf": "KEYMAP=us\n",
		}, "", "", "us", ""},
		{"nothing set", nil, "", "", "", ""},
		{"unknown to this system's data", map[string]string{
			"rc.conf": "KEYMAP=dvorak-xx\n", "locale.conf": "LANG=xx_YY.UTF-8\n",
		}, "/usr/share/zoneinfo/Mars/Olympus", "", "", ""},
		{"not plain values", map[string]string{
			"rc.conf": "KEYMAP=$(reboot)\n", "locale.conf": "LANG=\"$LC_ALL\"\n",
		}, "/etc/zones/Europe/Berlin", "", "", ""},
		{"commented out", map[string]string{"rc.conf": "#KEYMAP=de\n"}, "", "", "", ""},
		// The shell takes the last: one it cannot copy is not the earlier.
		{"a plain value, then a command", map[string]string{"rc.conf": "KEYMAP=de\nKEYMAP=$(pick)\n"}, "", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tz, km, lang := LiveLocale(liveRoot(t, tc.files, tc.localtime))
			if tz != tc.tz || km != tc.keymap || lang != tc.lang {
				t.Errorf("LiveLocale = %q %q %q, want %q %q %q", tz, km, lang, tc.tz, tc.keymap, tc.lang)
			}
		})
	}
}
