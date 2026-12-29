package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"syscall"
)

// ParseSHA256 is a sha256 as image-sha256 and disk-image-sha256 take it —
// 64 hex digits, either case, with or without a "sha256:" prefix — in the
// one form sha256sum prints: lower case, no prefix.
func ParseSHA256(v string) (string, error) {
	s := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(v)), "sha256:")
	if len(s) != 64 {
		return "", fmt.Errorf("%q is not a sha256 (64 hex digits)", v)
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", fmt.Errorf("%q is not a sha256 (64 hex digits)", v)
	}
	return s, nil
}

// checkSHA256 is kept under skipValidationAll (checkArgs): the sum reaches
// sh as an argument, and a checksum that cannot be checked — malformed, or
// given without the image it is of — must not let the image go unchecked.
func (c *Config) checkSHA256() []string {
	var probs []string
	for _, k := range []struct{ key, sum, image string }{
		{"image-sha256", c.ImageSHA256, c.Image},
		{"disk-image-sha256", c.DiskImageSHA256, c.DiskImage},
	} {
		if k.sum == "" {
			continue
		}
		if _, err := ParseSHA256(k.sum); err != nil {
			probs = append(probs, fmt.Sprintf("%s: %v", k.key, err))
		} else if k.image == "" {
			probs = append(probs, fmt.Sprintf("%s is given, but %s is not: there is no image for it to check", k.key, strings.TrimSuffix(k.key, "-sha256")))
		}
	}
	return probs
}

// SHA256Tee is the stage of a shell pipeline, right after the image is
// read, that passes it on while a copy goes to the sha256sum SHA256Script
// starts.
const SHA256Tee = `tee "$h/f"`

// SHA256Tools are the programs SHA256Script needs on the live system.
var SHA256Tools = []string{"mktemp", "mkfifo", "sha256sum", "tee"}

// SHA256Script is sh code that runs pipeline — a pipeline with a SHA256Tee
// stage — and fails unless it succeeded and the sha256 of what passed
// SHA256Tee is the shell's argument want ("$3": a value ParseSHA256 gave,
// so hex alone). The copy reaches sha256sum through a FIFO, as the image
// is streamed: it is never stored. onMismatch (sh code, may be empty) runs
// before the failure when the pipeline finished but its sum could not be
// shown to be want — what it wrote is then not to be trusted. key names
// the config key in the messages; "$1" is the image.
func SHA256Script(key, pipeline, want, onMismatch string) string {
	if onMismatch != "" {
		onMismatch += "; "
	}
	// A pipeline that failed before tee opened the FIFO would leave
	// sha256sum waiting on it for ever: it is killed then. With KILL: right
	// after the fork a TERM still meets the handler bash set for its EXIT
	// trap, which only notes it, and the open of the FIFO goes on waiting.
	return `h=$(mktemp -d) || exit 1
trap 'rm -rf "$h"' EXIT
mkfifo "$h/f" || exit 1
sha256sum <"$h/f" >"$h/sum" & p=$!
` + pipeline + ` || { kill -KILL $p 2>/dev/null; exit 1; }
wait $p || { echo "` + key + `: the sha256 of $1 could not be computed" >&2; ` + onMismatch + `exit 1; }
got=; read -r got rest <"$h/sum"
[ "$got" = ` + want + ` ] || { echo "` + key + `: $1 is not the image ` + key + `-sha256 names: sha256 ` + want + ` expected, $got read" >&2; ` + onMismatch + `exit 1; }`
}

// verified are the files CheckFileSHA256 has found to have a sum, by what
// would change were the file rewritten: one image is checked once, though
// both the command's preflight and the install itself ask.
var (
	verifiedMu sync.Mutex
	verified   = map[fileSum]bool{}
)

type fileSum struct {
	path, sum         string
	dev, ino          uint64
	size, mtime, ctim int64
}

func fileSumOf(fi os.FileInfo, path, sum string) fileSum {
	k := fileSum{path: path, sum: sum, size: fi.Size(), mtime: fi.ModTime().UnixNano()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		k.dev, k.ino, k.ctim = uint64(st.Dev), st.Ino, st.Ctim.Nano()
	}
	return k
}

// CheckFileSHA256 refuses the file at path unless its sha256 is want (in
// any form ParseSHA256 takes). key names the config key in the message.
// A local image is checked with it before anything is written, so a
// mismatch leaves the disk as it was.
func CheckFileSHA256(key, path, want string) error {
	sum, err := ParseSHA256(want)
	if err != nil {
		return fmt.Errorf("%s-sha256: %w", key, err)
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	k := fileSumOf(before, path, sum)
	verifiedMu.Lock()
	done := verified[k]
	verifiedMu.Unlock()
	if done {
		return nil
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return fmt.Errorf("%s: %s: %w", key, path, err)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != sum {
		return fmt.Errorf("%s: %s is not the image %s-sha256 names: sha256 %s expected, %s read", key, path, key, sum, got)
	}
	// Remembered only if the file did not change while it was read.
	if after, err := f.Stat(); err == nil && fileSumOf(after, path, sum) == k {
		verifiedMu.Lock()
		verified[k] = true
		verifiedMu.Unlock()
	}
	return nil
}
