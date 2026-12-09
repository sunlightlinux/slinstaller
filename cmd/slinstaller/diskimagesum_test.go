package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sunlightlinux/slinstaller/pkg/blockdev"
	"github.com/sunlightlinux/slinstaller/pkg/config"
)

const noSuchSum = "0000000000000000000000000000000000000000000000000000000000000000"

func sumOf(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// Without a sum, or for a local image (checked in Go before the
// confirmation), the commands are those without; from a URL with one, the
// stream is hashed after curl and the sum is the shell's third argument.
func TestDiskImageCommandsSHA256(t *testing.T) {
	devs := []blockdev.Device{{Name: "sda", Path: "/dev/sda", Type: "disk"}}
	flat := func(cmds [][]string) string {
		var s []string
		for _, c := range cmds {
			s = append(s, strings.Join(c, "|"))
		}
		return strings.Join(s, "\n")
	}
	for _, image := range []string{"/img/disk.raw.zst", "https://img.example/disk.raw.xz"} {
		if got, want := flat(diskImageCommandsSHA256(devs, image, "", "/dev/sda", false)), flat(diskImageCommands(devs, image, "/dev/sda", false)); got != want {
			t.Errorf("%s without a sum:\n%s\nwant:\n%s", image, got, want)
		}
	}
	if got, want := flat(diskImageCommandsSHA256(devs, "/img/disk.raw.zst", noSuchSum, "/dev/sda", false)), flat(diskImageCommands(devs, "/img/disk.raw.zst", "/dev/sda", false)); got != want {
		t.Errorf("a local image with a sum:\n%s", got)
	}
	cmds := diskImageCommandsSHA256(devs, "https://img.example/disk.raw.xz", noSuchSum, "/dev/sda", false)
	w := cmds[len(cmds)-2]
	if strings.Join(w[3:], "|") != "sh|https://img.example/disk.raw.xz|/dev/sda|"+noSuchSum ||
		!strings.Contains(w[2], checkedPipeline([]string{`curl -fsSL --speed-limit 1024 --speed-time 600 --proto-redir =https "$1"`, `tee "$h/f"`, "xz -dc", `dd of="$2" bs=4M conv=fsync status=none`})) ||
		!strings.Contains(w[2], `wipefs -a -f "$2"`) {
		t.Errorf("remote with a sum: %q", w)
	}
	if got := cmds[len(cmds)-1]; strings.Join(got, " ") != "partprobe /dev/sda" {
		t.Errorf("last: %q", got)
	}
}

// The remote write, run with stand-ins for curl and wipefs: a match is
// written whole and nothing wiped; a mismatch is written, then its
// partition table wiped, and fails; a download cut short or a dd that
// fails still fails the write, the sum notwithstanding.
func TestDiskImageSHA256Runs(t *testing.T) {
	for _, tool := range append([]string{"sh", "xz", "dd", "cat"}, config.SHA256Tools...) {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s here", tool)
		}
	}
	bin, dir := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(bin, "curl"), []byte("#!/bin/sh\ncat \"$FAKE_IMAGE\"\nexit \"${FAKE_CURL_EXIT:-0}\"\n"), 0o755)
	os.WriteFile(filepath.Join(bin, "wipefs"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >>\""+bin+"/wipefs.args\"\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	raw := bytes.Repeat([]byte("sunlight"), 1<<16)
	os.WriteFile(filepath.Join(dir, "disk.raw"), raw, 0o644)
	if out, err := exec.Command("xz", "-k", filepath.Join(dir, "disk.raw")).CombinedOutput(); err != nil {
		t.Fatalf("xz: %v %s", err, out)
	}
	xz, _ := os.ReadFile(filepath.Join(dir, "disk.raw.xz"))
	good := sumOf(xz) // of the file as stored, compressed
	write := func(image []byte, sum, curlExit, target string) (string, error) {
		os.Remove(filepath.Join(bin, "wipefs.args"))
		f := filepath.Join(t.TempDir(), "img")
		os.WriteFile(f, image, 0o644)
		t.Setenv("FAKE_IMAGE", f)
		t.Setenv("FAKE_CURL_EXIT", curlExit)
		c := diskImageWrite("https://img.example/disk.raw.xz", sum, target, false)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, c[0], c[1:]...).CombinedOutput()
		if ctx.Err() != nil {
			t.Fatal("the write hung")
		}
		return string(out), err
	}
	wiped := func() string { b, _ := os.ReadFile(filepath.Join(bin, "wipefs.args")); return string(b) }
	target := filepath.Join(dir, "target")

	if out, err := write(xz, good, "", target); err != nil {
		t.Fatalf("a match: %v\n%s", err, out)
	}
	if got, _ := os.ReadFile(target); !bytes.Equal(got, raw) {
		t.Error("a match was not written whole")
	}
	if w := wiped(); w != "" {
		t.Errorf("a match was wiped: %s", w)
	}

	out, err := write(xz, noSuchSum, "", target)
	if err == nil || !strings.Contains(out, noSuchSum+" expected, "+good+" read") || !strings.Contains(out, "partition table written to "+target+" is wiped") {
		t.Errorf("a mismatch: %v\n%s", err, out)
	}
	if w := wiped(); w != "-a -f "+target+"\n" {
		t.Errorf("a mismatch: wipefs %q, want the target's partition table", w)
	}
	// wipefs failing is said.
	os.WriteFile(filepath.Join(bin, "wipefs"), []byte("#!/bin/sh\nexit 1\n"), 0o755)
	if out, err := write(xz, noSuchSum, "", target); err == nil || !strings.Contains(out, "wiping the partition table of "+target+" failed: do not boot it") {
		t.Errorf("a mismatch, wipefs failing: %v\n%s", err, out)
	}
	os.WriteFile(filepath.Join(bin, "wipefs"), []byte("#!/bin/sh\nprintf '%s\\n' \"$*\" >>\""+bin+"/wipefs.args\"\n"), 0o755)

	// curl failing: the stage check of the write says so, sum or not.
	if out, err := write(xz, good, "18", target); err == nil || !strings.Contains(out, "a step of the write failed") {
		t.Errorf("curl failing: %v\n%s", err, out)
	}
	// Cut short, curl failing too: xz and the sum say it.
	if _, err := write(xz[:len(xz)/2], good, "18", target); err == nil {
		t.Error("a cut download passed")
	}
	// dd failing, the image as given: still a failure, and no wipe — the
	// write did not finish (as without a sum).
	if out, err := write(xz, good, "", filepath.Join(dir, "absent", "target")); err == nil || !strings.Contains(out, "a step of the write failed") {
		t.Errorf("dd failing: %v\n%s", err, out)
	}
	if w := wiped(); w != "" {
		t.Errorf("a failed write was wiped: %s", w)
	}
}

// The dry run says the image will be checked, and when.
func TestDryRunSaysTheSumIsChecked(t *testing.T) {
	dir := t.TempDir()
	onlyTools(t, dir)
	image := filepath.Join(dir, "disk.raw.xz")
	os.WriteFile(image, []byte("image"), 0o644)
	upper := "SHA256:" + strings.ToUpper(sumOf([]byte("image")))

	cfg := imageConfig(image)
	cfg.DiskImageSHA256 = upper
	_, errOut, err := runWith(t, "", writeConfig(t, dir, cfg))
	if err != nil || !strings.Contains(errOut, image+" will be checked against sha256 "+sumOf([]byte("image"))+": before anything is written") {
		t.Errorf("local disk-image: %v\n%s", err, errOut)
	}
	cfg = imageConfig("https://img.example/disk.raw.xz")
	cfg.DiskImageSHA256 = upper
	out, errOut, err := runWith(t, "", writeConfig(t, dir, cfg))
	if err != nil || !strings.Contains(errOut, "as it downloads; on a mismatch the partition table written is wiped") || !strings.Contains(out, sumOf([]byte("image"))) {
		t.Errorf("remote disk-image: %v\n%s\n%s", err, out, errOut)
	}
	// Without a sum, not a word of one.
	if _, errOut, _ = runWith(t, "", writeConfig(t, dir, imageConfig(image))); strings.Contains(errOut, "sha256") {
		t.Errorf("no sum:\n%s", errOut)
	}

	c := plainConfig()
	c.Image, c.ImageSHA256 = image, upper
	_, errOut, err = runWith(t, "", writeConfig(t, dir, c))
	if err != nil || !strings.Contains(errOut, image+" will be checked against sha256 "+sumOf([]byte("image"))+": before anything is written") {
		t.Errorf("local image: %v\n%s", err, errOut)
	}
	_, errOut, err = runWith(t, "", "--image", "https://img.example/base.tar", "--image-sha256", upper, writeConfig(t, dir, plainConfig()))
	if err != nil || !strings.Contains(errOut, "https://img.example/base.tar will be checked against sha256 "+sumOf([]byte("image"))+": as it downloads; on a mismatch the install fails before the bootloader") {
		t.Errorf("--image-sha256: %v\n%s", err, errOut)
	}
	if _, errOut, _ = runWith(t, "", writeConfig(t, dir, plainConfig())); strings.Contains(errOut, "sha256") {
		t.Errorf("no sum:\n%s", errOut)
	}
	// A sum with no image, or not a sum: refused, skipValidationAll too.
	_, _, err = runWith(t, "", "--image-sha256", upper, writeConfig(t, dir, plainConfig()))
	wantRunErr(t, "a sum without an image", err, "image-sha256 is given, but image is not")
	_, _, err = runWith(t, "", "--image", image, "--image-sha256", "abc", "--skip-validation-all", writeConfig(t, dir, plainConfig()))
	wantRunErr(t, "not a sum", err, `image-sha256: "abc" is not a sha256`)
}

// applyImageSHA256 runs from the namespace child (apply_ns_test.go): a
// local image whose sum is not the one given is refused before anything is
// written — a disk-image before its confirmation, an image before the
// partition stage — and one whose sum is, is written.
func applyImageSHA256(t *testing.T, confirmed string) {
	e := newApplyEnv(t, "sh", "dd", "cat")
	image := filepath.Join(e.base, "disk.raw")
	os.WriteFile(image, []byte("image"), 0o644)
	cfg := imageConfig(image)
	cfg.DiskImageSHA256 = noSuchSum
	run := func(stdin string, c *config.Config, extra ...string) (string, error) {
		_, errOut, err := runWith(t, stdin, append(append([]string{"--apply"}, extra...), writeConfig(t, e.base, c))...)
		return errOut, err
	}
	errOut, err := run(confirmed, cfg)
	e.refused("disk-image, another sum", err, noSuchSum+" expected, "+sumOf([]byte("image"))+" read; nothing was written")
	if got := e.ran("sh"); got != "" || strings.Contains(errOut, "Type the disk path") {
		t.Errorf("a mismatched disk-image was written or confirmed:\n%s\n%s", got, errOut)
	}
	cfg.DiskImageSHA256 = sumOf([]byte("image"))
	if errOut, err = run(confirmed, cfg); err != nil || !strings.Contains(e.ran("sh"), image+" "+testDisk) {
		t.Errorf("disk-image, its sum: %v\n%s", err, errOut)
	}

	e = newApplyEnv(t, "tar")
	c := plainConfig()
	c.Image, c.ImageSHA256 = image, noSuchSum
	_, err = e.run(confirmed, c)
	e.refused("image, another sum", err, noSuchSum+" expected, "+sumOf([]byte("image"))+" read")
	if got := e.ran("tar"); got != "" {
		t.Errorf("a mismatched image was unpacked:\n%s", got)
	}

	// From a URL, what hashes it on the way is needed on the live system.
	e = newApplyEnv(t, "sh", "dd", "cat", "curl")
	cfg = imageConfig("https://img.example/disk.raw")
	cfg.DiskImageSHA256 = noSuchSum
	_, err = run(confirmed, cfg)
	e.refused("disk-image, no sha256sum", err, "missing tools on the live system: mktemp, mkfifo, sha256sum, tee")
	e = newApplyEnv(t, "sh", "curl", "tar", "cat")
	var online []string
	for _, a := range e.args {
		if a != "--offline" { // an offline install takes no image from a URL
			online = append(online, a)
		}
	}
	e.args = online
	c.Image = "https://img.example/base.tar"
	_, err = e.run(confirmed, c)
	e.refused("image, no sha256sum", err, "missing tools on the live system: mktemp, mkfifo, sha256sum, tee")
}
