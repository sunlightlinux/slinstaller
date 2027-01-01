package system

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHasTPM2(t *testing.T) {
	saved := tpmClass
	defer func() { tpmClass = saved }()
	tpmClass = t.TempDir()
	if HasTPM2() {
		t.Error("a TPM where there is none")
	}
	os.Mkdir(filepath.Join(tpmClass, "tpm0"), 0o755)
	for version, want := range map[string]bool{"1\n": false, "2\n": true} {
		os.WriteFile(filepath.Join(tpmClass, "tpm0", "tpm_version_major"), []byte(version), 0o644)
		if got := HasTPM2(); got != want {
			t.Errorf("version %q: %v", version, got)
		}
	}
}
