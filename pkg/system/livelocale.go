package system

import (
	"os"
	"path/filepath"
	"strings"
)

// LiveLocale reads the time zone, console keymap and language the system
// at root is set to — where Timezone, Keymap and Locale write them: the
// /etc/localtime link, KEYMAP in /etc/rc.conf (or /etc/vconsole.conf),
// LANG in /etc/locale.conf. A value is returned only when it is one this
// system's data knows (ValidTimezone, ValidKeymap, ValidLocale, where
// there is data to tell); "" otherwise, for the caller's default.
//
// The front-ends start from them, so an install from a live system set up
// for its operator (a German keyboard, Europe/Berlin) installs a system
// set the same way, rather than one that reads the keyboard as us and the
// clock as UTC.
func LiveLocale(root string) (tz, keymap, lang string) {
	if link, err := os.Readlink(filepath.Join(root, "etc", "localtime")); err == nil {
		if i := strings.LastIndex(link, "zoneinfo/"); i >= 0 {
			tz = link[i+len("zoneinfo/"):]
			// The posix/ and right/ trees hold the same zones again.
			tz = strings.TrimPrefix(strings.TrimPrefix(tz, "posix/"), "right/")
		}
	}
	for _, f := range []string{"vconsole.conf", "rc.conf"} { // rc.conf wins
		if v := assignment(filepath.Join(root, "etc", f), "KEYMAP"); v != "" {
			keymap = v
		}
	}
	lang = assignment(filepath.Join(root, "etc", "locale.conf"), "LANG")

	if ok, checked := ValidTimezone(tz); tz != "" && checked && !ok {
		tz = ""
	}
	if ok, checked := ValidKeymap(keymap); keymap != "" && checked && !ok {
		keymap = ""
	}
	if ok, checked := ValidLocale(lang); lang != "" && checked && !ok {
		lang = ""
	}
	return tz, keymap, lang
}

// assignment is the value of the last uncommented name=value line of a
// shell-style file, its quotes taken off; "" when there is none. A value
// that is more than a word (a command substitution, a variable) is not
// read: it is not a setting this can copy.
func assignment(path, name string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	v := ""
	for _, line := range strings.Split(string(data), "\n") {
		s, ok := strings.CutPrefix(strings.TrimSpace(line), name+"=")
		if !ok {
			continue
		}
		if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
			s = s[1 : len(s)-1]
		}
		if s == "" || strings.ContainsAny(s, "$`\\\"' \t;&|<>()") {
			v = ""
			continue
		}
		v = s
	}
	return v
}
