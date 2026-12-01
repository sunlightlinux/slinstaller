package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sunlightlinux/slinstaller/pkg/config"
)

func TestEditionSection(t *testing.T) {
	m := sized(openSectionInTab(newModel(oneDisk()), 0, secEdition), 100, 40)
	if m.view != viewSectionChoice {
		t.Fatalf("view = %v", m.view)
	}
	v := stripANSIForTest(m.View())
	for _, e := range config.Editions {
		if !strings.Contains(v, e.Title) {
			t.Errorf("%s not offered:\n%s", e.Title, v)
		}
	}
	if !strings.Contains(v, "(X) Sunlight Linux Minimal Server") || !strings.Contains(v, "( ) Sunlight Linux Minimal KDE") {
		t.Errorf("the chosen edition not marked:\n%s", v)
	}
	// Each edition's description is on the page, not only the highlighted one's.
	if !strings.Contains(v, "Plasma desktop") || !strings.Contains(v, "core tools") {
		t.Errorf("descriptions missing:\n%s", v)
	}

	m = send(send(send(m, down), down), enter)
	if m.view != viewHub || m.edition != config.EditionKDEMinimal {
		t.Fatalf("after choosing: view %v edition %q", m.view, m.edition)
	}
	if !strings.Contains(stripANSIForTest(m.View()), "Sunlight Linux Minimal KDE") {
		t.Error("the hub does not show the chosen edition")
	}

	// Esc leaves the choice as it was.
	m = send(send(sized(openSectionInTab(m, 0, secEdition), 100, 40), up), escKey)
	if m.edition != config.EditionKDEMinimal {
		t.Errorf("Esc changed the edition to %q", m.edition)
	}
}

func TestBuildConfigEdition(t *testing.T) {
	m := readyModel()
	if cfg, _ := m.buildConfig(); cfg.Edition != "" {
		t.Errorf("the default edition written as %q", cfg.Edition)
	}
	m.edition = config.EditionServer
	cfg, err := m.buildConfig()
	if err != nil || cfg.Edition != config.EditionServer {
		t.Fatalf("edition %q, %v", cfg.Edition, err)
	}
	if err := cfg.Validate(); err != nil {
		t.Error(err)
	}
}

// The KDE live medium installs KDE unless told otherwise.
func TestLiveEdition(t *testing.T) {
	old := liveDesktopBin
	defer func() { liveDesktopBin = old }()
	if liveEdition() != config.EditionMinimalServer {
		t.Error("a live system with no Plasma defaults to a desktop")
	}
	liveDesktopBin = filepath.Join(t.TempDir(), "plasmashell")
	os.WriteFile(liveDesktopBin, nil, 0o755)
	if liveEdition() != config.EditionKDEMinimal || newModel(oneDisk()).edition != config.EditionKDEMinimal {
		t.Error("the KDE live medium does not default to the KDE edition")
	}
}

// The page fits the smallest terminal the installer supports, all three
// editions and the last description included.
func TestEditionSectionFits80x24(t *testing.T) {
	m := sized(openSectionInTab(newModel(oneDisk()), 0, secEdition), 80, 24)
	v := stripANSIForTest(m.View())
	if n := len(strings.Split(strings.TrimRight(v, "\n"), "\n")); n > 24 {
		t.Errorf("%d lines", n)
	}
	for _, s := range []string{"Minimal Server", "Sunlight Linux Server", "Minimal KDE", "[Up/Down] move"} {
		if !strings.Contains(v, s) {
			t.Errorf("%q cut off at 80x24:\n%s", s, v)
		}
	}
}
