package config

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	sumOfHello = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824" // sha256("hello")
	sumOfOther = "0000000000000000000000000000000000000000000000000000000000000000"
)

func TestParseSHA256(t *testing.T) {
	for in, want := range map[string]string{
		sumOfHello:                              sumOfHello,
		strings.ToUpper(sumOfHello):             sumOfHello,
		"sha256:" + sumOfHello:                  sumOfHello,
		"SHA256:" + strings.ToUpper(sumOfHello): sumOfHello,
		" " + sumOfHello + "\n":                 sumOfHello,
	} {
		if got, err := ParseSHA256(in); err != nil || got != want {
			t.Errorf("ParseSHA256(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "sha256:", sumOfHello[:63], sumOfHello + "0", "g" + sumOfHello[1:],
		"md5:" + sumOfHello, sumOfHello[:32] + " " + sumOfHello[33:], "sha256:sha256:" + sumOfHello, `"; reboot; "` + sumOfHello[12:]} {
		if got, err := ParseSHA256(in); err == nil {
			t.Errorf("ParseSHA256(%q) = %q, accepted", in, got)
		}
	}
}

// A checksum that cannot be checked is refused, skipValidationAll or not:
// malformed, or with no image for it to be of.
func TestValidateSHA256(t *testing.T) {
	image := func(sum string) *Config {
		c := sdaLayout(&Media{Name: "sda1", Type: "part", FsType: "vfat", Mountpoint: "/boot", Size: "512M"},
			&Media{Name: "sda2", Type: "part", FsType: "ext4", Mountpoint: "/", Size: "0"})
		c.Image, c.ImageSHA256 = "/run/img/base.tar", sum
		return c
	}
	diskImage := func(sum string) *Config {
		return &Config{DiskImage: "/run/img/disk.raw", DiskImageSHA256: sum, TargetMedia: []*Media{{Name: "sda", Type: "disk"}}}
	}
	for _, skip := range []bool{false, true} {
		for name, tc := range map[string]struct {
			c    *Config
			want string
		}{
			"image, good":          {image("sha256:" + strings.ToUpper(sumOfHello)), ""},
			"image, short":         {image(sumOfHello[:40]), "image-sha256: \"" + sumOfHello[:40] + "\" is not a sha256"},
			"image, not hex":       {image("z" + sumOfHello[1:]), "is not a sha256"},
			"disk-image, good":     {diskImage(sumOfHello), ""},
			"disk-image, not hex":  {diskImage(sumOfHello[1:] + "-"), "disk-image-sha256: "},
			"disk-image, no image": {&Config{DiskImage: "/d.raw", ImageSHA256: sumOfHello, TargetMedia: []*Media{{Name: "sda", Type: "disk"}}}, "image-sha256 is given, but image is not"},
			"image, no image": {func() *Config {
				c := image("")
				c.Image, c.DiskImageSHA256 = "", sumOfHello
				return c
			}(), "disk-image-sha256 is given, but disk-image is not"},
		} {
			tc.c.SkipValidationAll = skip
			validateWants(t, name, tc.c, tc.want)
		}
	}
}

func TestCheckFileSHA256(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "base.tar")
	os.WriteFile(f, []byte("hello"), 0o644)
	for _, want := range []string{sumOfHello, strings.ToUpper(sumOfHello), "sha256:" + sumOfHello} {
		if err := CheckFileSHA256("image", f, want); err != nil {
			t.Errorf("%s: %v", want, err)
		}
	}
	err := CheckFileSHA256("image", filepath.Join(dir, "other"), sumOfHello)
	if err == nil {
		t.Error("a missing file was checked")
	}
	os.WriteFile(filepath.Join(dir, "other"), []byte("hello"), 0o644)
	err = CheckFileSHA256("disk-image", filepath.Join(dir, "other"), sumOfOther)
	if err == nil || !strings.Contains(err.Error(), sumOfOther+" expected, "+sumOfHello+" read") || !strings.Contains(err.Error(), "disk-image-sha256") {
		t.Errorf("a mismatch: %v", err)
	}
	if err := CheckFileSHA256("image", f, "abc"); err == nil || !strings.Contains(err.Error(), "image-sha256") {
		t.Errorf("a malformed sum: %v", err)
	}
	// Checked once, it is not read again — unless it changed: rewritten,
	// it is hashed anew, and refused.
	os.WriteFile(f, []byte("jello"), 0o644)
	if err := CheckFileSHA256("image", f, sumOfHello); err == nil {
		t.Error("a file changed since it was checked passed on the old check")
	}
}

// The generated shell, run: the sum of what passed the tee stage is
// compared, a mismatch runs onMismatch and fails, and a pipeline that
// failed before tee opened the FIFO does not leave the shell waiting.
func TestSHA256Script(t *testing.T) {
	for _, tool := range append([]string{"sh", "cat"}, SHA256Tools...) {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s here", tool)
		}
	}
	dir := t.TempDir()
	src, dst, mark := filepath.Join(dir, "src"), filepath.Join(dir, "dst"), filepath.Join(dir, "mismatch")
	os.WriteFile(src, []byte("hello"), 0o644)
	tmp := filepath.Join(dir, "tmp")
	os.Mkdir(tmp, 0o755)
	run := func(pipeline, sum string) (string, error) {
		os.Remove(dst)
		os.Remove(mark)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", SHA256Script("image", pipeline, `"$3"`, `: >"$4"`), "sh", src, dst, sum, mark)
		cmd.Env = append(os.Environ(), "TMPDIR="+tmp)
		out, err := cmd.CombinedOutput()
		if ctx.Err() != nil {
			t.Fatalf("%s: the shell hung", pipeline)
		}
		return string(out), err
	}
	copyThrough := `cat "$1" | ` + SHA256Tee + ` | cat >"$2"`
	if out, err := run(copyThrough, sumOfHello); err != nil {
		t.Errorf("a match: %v\n%s", err, out)
	}
	if got, _ := os.ReadFile(dst); string(got) != "hello" {
		t.Errorf("not passed through: %q", got)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("onMismatch ran on a match")
	}
	out, err := run(copyThrough, sumOfOther)
	if err == nil || !strings.Contains(out, sumOfOther+" expected, "+sumOfHello+" read") {
		t.Errorf("a mismatch: %v\n%s", err, out)
	}
	if _, err := os.Stat(mark); err != nil {
		t.Error("onMismatch did not run on a mismatch")
	}
	// The last stage failing fails it, the sum matching or not, and is no
	// mismatch: onMismatch is for what was written whole.
	if _, err := run(`cat "$1" | `+SHA256Tee+` | { cat >/dev/null; exit 3; }`, sumOfHello); err == nil {
		t.Error("a failed pipeline passed")
	}
	// No tee: sha256sum still waits on the FIFO, and is killed.
	if _, err := run(`false`, sumOfHello); err == nil {
		t.Error("a failed pipeline passed")
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("onMismatch ran for a pipeline that failed")
	}
	// The FIFO's directory is gone after each.
	if left, _ := os.ReadDir(tmp); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
	if h := sha256.Sum256([]byte("hello")); hex.EncodeToString(h[:]) != sumOfHello {
		t.Fatal("sumOfHello is not the sha256 of hello")
	}
}
