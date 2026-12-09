package controller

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

	"github.com/sunlightlinux/slinstaller/pkg/config"
)

func sumOf(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

const noSuchSum = "0000000000000000000000000000000000000000000000000000000000000000"

// Without a sum, or for a local image (checked before it is unpacked), the
// command is ImageCommand's; from a URL with one, the sum is the shell's
// third argument and the stream is hashed on its way to tar.
func TestImageCommandSHA256(t *testing.T) {
	for _, image := range []string{"/run/img/base.tar.zst", "/run/img/root.squashfs", "https://img.example/base.tar.zst", "http://img.example/base.tgz"} {
		for _, insecure := range []bool{false, true} {
			if got, want := ImageCommandSHA256(image, "", "/mnt", insecure), ImageCommand(image, "/mnt", insecure); strings.Join(got, "\x00") != strings.Join(want, "\x00") {
				t.Errorf("%s without a sum: %q, want %q", image, got, want)
			}
		}
	}
	for _, image := range []string{"/run/img/base.tar.zst", "/run/img/root.squashfs"} {
		if got, want := ImageCommandSHA256(image, noSuchSum, "/mnt", false), ImageCommand(image, "/mnt", false); strings.Join(got, "\x00") != strings.Join(want, "\x00") {
			t.Errorf("%s, local, with a sum: %q", image, got)
		}
	}
	got := ImageCommandSHA256("https://img.example/base.tar.zst", noSuchSum, "/mnt", false)
	if len(got) != 7 || got[0] != "sh" || got[3] != "sh" || got[4] != "https://img.example/base.tar.zst" || got[5] != "/mnt" {
		t.Fatalf("remote with a sum: %q", got)
	}
	if got := ImageCommandSHA256("https://img.example/base.tar.zst", noSuchSum, "/mnt", false); got[len(got)-1] != noSuchSum ||
		!strings.Contains(got[2], `--proto-redir =https "$1" | tee "$h/f" | { tar -xpf - --zstd -C "$2" --numeric-owner && cat >/dev/null; }`) {
		t.Errorf("remote with a sum: %q", got)
	}
}

func TestImageToolsSHA256(t *testing.T) {
	for _, tc := range []struct{ image, sum, want string }{
		{"/img/base.tar", "", "tar"},
		{"/img/base.tar", noSuchSum, "tar"}, // hashed in Go
		{"https://img.example/base.tar", "", "sh curl tar"},
		{"https://img.example/base.tar", noSuchSum, "sh curl tar mktemp mkfifo sha256sum tee cat"},
	} {
		if got := strings.Join(ImageToolsSHA256(tc.image, tc.sum), " "); got != tc.want {
			t.Errorf("ImageToolsSHA256(%s, %q) = %s, want %s", tc.image, tc.sum, got, tc.want)
		}
	}
}

// fakeCurl puts a curl first in PATH that writes the file $FAKE_IMAGE
// whatever the URL, then exits with $FAKE_CURL_EXIT (0 when unset): what
// the image stream would be.
func fakeCurl(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "curl"), []byte("#!/bin/sh\ncat \"$FAKE_IMAGE\"\nexit \"${FAKE_CURL_EXIT:-0}\"\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// The remote command, run, with a stand-in curl: a match unpacks, and a
// mismatch, a failed download or a tar that fails fails it. The archive
// carries data after tar's end marker, which tar does not read: the sum is
// still of the whole file.
func TestRemoteImageSHA256Runs(t *testing.T) {
	for _, tool := range append([]string{"sh", "tar", "gzip", "cat"}, config.SHA256Tools...) {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s here", tool)
		}
	}
	fakeCurl(t)
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "os-release"), []byte("NAME=Sunlight\n"), 0o644)
	dir := t.TempDir()
	tarball := filepath.Join(dir, "base.tar")
	if out, err := exec.Command("tar", "-cf", tarball, "-C", src, ".").CombinedOutput(); err != nil {
		t.Skipf("cannot make a test image: %v\n%s", err, out)
	}
	data, _ := os.ReadFile(tarball)
	data = append(data, bytes.Repeat([]byte{0}, 4<<20)...) // past the end marker
	os.WriteFile(tarball, data, 0o644)
	good := sumOf(data)

	run := func(image []byte, sum string, curlExit string) (string, string, error) {
		f := filepath.Join(t.TempDir(), "img")
		os.WriteFile(f, image, 0o644)
		t.Setenv("FAKE_IMAGE", f)
		t.Setenv("FAKE_CURL_EXIT", curlExit)
		root := t.TempDir()
		cmd := ImageCommandSHA256("https://img.example/base.tar", sum, root, false)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, cmd[0], cmd[1:]...).CombinedOutput()
		if ctx.Err() != nil {
			t.Fatal("the command hung")
		}
		return root, string(out), err
	}
	root, out, err := run(data, good, "")
	if err != nil {
		t.Fatalf("a match: %v\n%s", err, out)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "os-release")); string(got) != "NAME=Sunlight\n" {
		t.Errorf("not unpacked: %q", got)
	}
	if _, out, err = run(data, strings.ToUpper(good), ""); err == nil {
		t.Error("an upper-case sum reached the shell: ParseSHA256's form only")
	}
	_, out, err = run(data, noSuchSum, "")
	if err == nil || !strings.Contains(out, noSuchSum+" expected, "+good+" read") {
		t.Errorf("a mismatch: %v\n%s", err, out)
	}
	// A download cut short, curl failing: tar alone did not see it.
	if _, out, err = run(data[:len(data)-1<<20], good, "18"); err == nil {
		t.Errorf("a cut download passed:\n%s", out)
	}
	// tar failing on what has the given sum still fails.
	junk := bytes.Repeat([]byte("not a tar archive "), 1000)
	if _, out, err = run(junk, sumOf(junk), ""); err == nil {
		t.Errorf("a failed tar passed:\n%s", out)
	}
}

// A local image's sum is checked before anything is unpacked.
func TestUnpackImageChecksTheSum(t *testing.T) {
	image := filepath.Join(t.TempDir(), "base.tar.gz")
	os.WriteFile(image, []byte("an image"), 0o644)
	cfg := twoPartConfig()
	cfg.Image, cfg.ImageSHA256 = image, noSuchSum
	var r recorder
	in := stagedInstaller(t, cfg, &r)
	wantErr(t, in.baseInstall(), noSuchSum+" expected, "+sumOf([]byte("an image"))+" read")
	if got := r.flat(); got != "" {
		t.Errorf("ran with a mismatched image:\n%s", got)
	}
	cfg.ImageSHA256 = "sha256:" + strings.ToUpper(sumOf([]byte("an image")))
	in = stagedInstaller(t, cfg, &r)
	mkTarget(t, in, "usr", "bin")
	os.WriteFile(filepath.Join(in.opts.Root, "usr", "bin", "grub-install"), nil, 0o755)
	if err := in.baseInstall(); err != nil {
		t.Fatal(err)
	}
	if got := r.flat(); !strings.HasPrefix(got, "tar -xpf "+image+" ") {
		t.Errorf("commands:\n%s", got)
	}
	// A URL's is handed to the shell, in the one form sha256sum prints.
	cfg.Image = "https://img.example/base.tar"
	in = stagedInstaller(t, cfg, &r)
	_ = in.baseInstall()
	if got := r.flat(); !strings.Contains(got, "https://img.example/base.tar "+in.opts.Root+" "+sumOf([]byte("an image"))+"\n") {
		t.Errorf("remote commands:\n%s", got)
	}
	cfg.ImageSHA256 = "nope"
	in = stagedInstaller(t, cfg, &r)
	wantErr(t, in.baseInstall(), "image-sha256")
}
