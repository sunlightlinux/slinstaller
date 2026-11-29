package tui

import (
	"strings"
	"testing"
)

func TestTitleShowsVersion(t *testing.T) {
	old := Version
	defer func() { Version = old }()
	for _, c := range []struct{ in, want string }{
		{"", "[Sunlight Linux Installer]"},
		{"v2.4.0", "[Sunlight Linux Installer v2.4.0]"},
		{"2.4.0", "[Sunlight Linux Installer v2.4.0]"},
		{"v2.4.0-1-g2401676-dirty", "[Sunlight Linux Installer v2.4.0-1-g2401676-dirty]"},
		{"0.0.0-dev", "[Sunlight Linux Installer v0.0.0-dev]"},
	} {
		Version = c.in
		if got := titleText(); got != c.want {
			t.Errorf("Version %q: title %q, want %q", c.in, got, c.want)
		}
	}
}

func TestTitleVersionOnScreen(t *testing.T) {
	old := Version
	defer func() { Version = old }()
	Version = "v2.4.0"
	view := stripANSIForTest(frameScreen(80, 24, []string{"body"}, "foot"))
	if !strings.Contains(view, "[Sunlight Linux Installer v2.4.0]") {
		t.Fatalf("version not in the title:\n%s", view)
	}
}
