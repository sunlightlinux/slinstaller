package tui

import (
	"os"
	"testing"
)

// TestMain keeps the tests off the machine's own settings: the front-ends
// start from the live system's time zone, keymap and language, and the
// machine running the tests is not a live medium. An empty root sets
// none, so the defaults apply unless a test makes a root of its own.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "slinstaller-live-")
	if err != nil {
		panic(err)
	}
	liveRoot = dir
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
