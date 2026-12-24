# Packaging slinstaller onto a live ISO

This is the hand-off for putting slinstaller onto a Sunlight Linux live
ISO. slinstaller is the installer that runs *on* the live medium; it
partitions the target, installs the base system into it, sets up the
bootloader, and configures first boot. It does none of that work itself —
it drives the system's own tools (`parted`, `cryptsetup`, `xbps-install`,
`grub-install`, …), so the live ISO must carry those tools, and the target
packages must carry theirs.

## 1. The binary

slinstaller is a single static Go binary with no shared-library
dependencies — drop it anywhere on the ISO (`/usr/bin/slinstaller`):

```sh
CGO_ENABLED=0 go build -ldflags "-s -w -X main.version=<version>" \
    -o slinstaller ./cmd/slinstaller
```

`CGO_ENABLED=0` keeps it statically linked; `-s -w` strips it;
`-X main.version=` stamps `slinstaller --version`. It builds for the ISO's
architecture (set `GOARCH` to cross-build).

Build it with a current Go: `go.mod` names `toolchain go1.27.5`, and the
binary carries the standard library of whatever Go compiled it. slinstaller
fetches configs, images and the mirror over TLS, so a Go with known
`net/http`, `crypto/tls` or `crypto/x509` holes ships them: `govulncheck`
counts 35 reachable ones in Go 1.25.0, the `go` line, four in 1.27.4
(`net/http`, its HTTP/2 code and `encoding/json`) and none in 1.27.5.
The `go` line stays a floor for building, not a recommendation. Check a
built binary with `govulncheck -mode=binary slinstaller`.

Sunlight packages it the same way: the
[`slinstaller` template](https://github.com/sunlightlinux/slpkgs/blob/21a8fc38ba87061cb9328e69643749ba6e5f66a6/srcpkgs/slinstaller/template)
on slpkgs' `next` branch (2.3.1_1 at that commit) builds
`./cmd/slinstaller` from the release tarball with `CGO_ENABLED=0` and
`-X main.version`, compiled by the tree's Go (1.27.4 there), and
`depends` on the "Always" packages of section 2 plus `ca-certificates`.
Installing that package is the alternative to dropping a hand-built
binary onto the ISO, and it is what Sunlight's own images do: the
`live-minimal` and `live-kde-minimal` definitions of
[sldist](https://github.com/sunlightlinux/sldist/tree/0ea77f32c09cc491ff5c80aa5c0830123736371b/images)
list `slinstaller` under `packages`, beside the tools of section 2.
On 2026-12-24 the template was at 2.12.0_1 and the tree's Go at 1.27.5
(slpkgs `next`, commit `0a8f65ab16ec`).

## 2. Tools the live ISO must carry

slinstaller shells out to these on the live system; the install fails in
preflight (before touching a disk) if one needed for the chosen layout is
missing. Package names below are Void's — the interim base — and move with
the repo.

**Always:**

- `parted` — partitioning, and `partprobe` (on Void it ships with
  parted, not util-linux; no `sgdisk`/`gptfdisk` needed)
- `util-linux` — `blkid`, `lsblk`, `wipefs`, `mkswap`, `fallocate`
- `dosfstools` — `mkfs.vfat` for the ESP
- `e2fsprogs` — `mkfs.ext4` (and fsck at boot on the target)
- `xbps` — `xbps-install` fetches the base system
- `coreutils` — `chroot`, `chmod`
- `openssl` — hashes the password typed in the interactive installer
- `eudev` — `udevadm settle` after partitioning
- a network stack **and CA certificates** — the base system is fetched over
  HTTPS, so DNS, a route and trust anchors must be up on the live system

**Per layout (only if the operator picks that filesystem/feature):**

- `btrfs-progs` — btrfs · `xfsprogs` — xfs · `f2fs-tools` — f2fs
- `cryptsetup` — LUKS (any `type: crypt`, or an encrypted LVM/`/boot`)
- `lvm2` — LVM (`pvcreate`/`vgcreate`/`lvcreate`); worth shipping for every
  layout: without `pvs`, a disk holding an old physical volume is refused
  (its group might span another disk)
- `mdadm` — RAID
- for a Safe install's shrink (`resize`): `sfdisk` and `setsid` from
  `util-linux` (2.21 or later, for `-w`), `e2fsck`/`resize2fs` from
  `e2fsprogs` for ext2/3/4, `btrfs-progs` for btrfs, `ntfs-3g`
  (`ntfsresize`) for ntfs
- `sfdisk` (`util-linux`) — also for `partition-type`, `partition-uuid`
  and `partition-name`
- `wipe:` other than `superblock` — `blkdiscard` (`util-linux`) for
  `zero` and `discard`, `shred` (`coreutils`) for `random`
- `kexec-tools` — `kexec`, for `power-state: kexec`
- `tar` (`squashfs-tools`'s `unsquashfs` for a squashfs) — an `image`
  install; `zstd` too for a `.tar.zst`, and `curl` when the image is a URL
- `dd` (`coreutils`) — a `disk-image` install, with `zstd`, `xz`, `gzip`
  or `bzip2` for a compressed one and `curl` when it is a URL
- `sha256sum`, `mkfifo`, `mktemp` and `tee` (`coreutils`) — an `image` or
  `disk-image` from a URL with `image-sha256` / `disk-image-sha256`
  (`wipefs` too for a disk-image)

If the ISO should handle every layout out of the box, include all of
these. The installer's preflight names any that are missing.

## 3. xbps signing keys

The base-system install verifies package signatures, so the repository's
signing keys must be present on the live system at **`/var/db/xbps/keys`**.
For `--repo` (Void's repo by default) these are Void's keys. The signed
Sunlight mirror's key is built into slinstaller
(`cmd/slinstaller/keys/sunlight-repo.plist`) and seeded into the target,
so it need not be shipped here.

## 3a. The local repository: slinit

The signed Sunlight mirror (`--extra-repo`, on by default) carries these
packages; the ISO carries its own copy too, for offline installs and as a
first source:
an xbps repository at **`/usr/share/slinstaller/repo`** holding the
`slinit`, `slinit-services`, `sunlight-base` and `slpam` packages from
slpkgs, with its index. The commands below are the whole of what an
ISO build has to do to fill it.

Sunlight's ISO build is public since 2026-12-12: it is
[sldist](https://github.com/sunlightlinux/sldist), which builds an
image from a YAML definition. Its definitions carry no such repository
(nothing in sldist writes to `/usr/share/slinstaller/repo`), so an
install from those images takes these packages from the mirror and
needs the network; an image meant for offline installs has to add the
repository itself:

```sh
mkdir -p <rootfs>/usr/share/slinstaller/repo
cp slinit-*.xbps slinit-services-*.xbps sunlight-base-*.xbps slpam-*.xbps \
    <rootfs>/usr/share/slinstaller/repo/
xbps-rindex -a <rootfs>/usr/share/slinstaller/repo/*.xbps
```

slinstaller passes it to `xbps-install` ahead of the remote repository
(`--local-repo` names others; a path without an index is skipped). A
local repository needs no signing key — xbps verifies signatures only
for remote ones. If the package set asks for one of these and neither a
local repository nor the mirror is there, the install stops in preflight,
before any disk is touched (and with xbps on the live system, the whole
package set is dry-run against the repositories first).

## 4. Tools that run in the target, not on the ISO

These are invoked **inside the chroot** of the freshly installed system, so
they come from the *target* packages, not the live ISO:

- `grub-install`, `grub-mkconfig`, `efibootmgr` — from `grub-x86_64-efi`
- `xbps-reconfigure` — from `xbps`
- `useradd`, `usermod`, `chage` — from `shadow` (accounts, and locking
  root's password)
- `xbps-remove` — from `xbps`, for `kernel-remove`
- `ssh-keygen` — from `openssh`, host keys for an `image` install that
  carries sshd
- `dracut` — builds the initramfs (crypt/lvm/mdraid modules, keyfile embed)

The default target package set (`--packages`) is `sunlight-base,
grub-x86_64-efi, slpam` (`slpam` is `pam_slinit.so`, which registers
logins with slinit-logind). Besides the configured kernel and the
config's own `packages`, slinstaller adds the filesystem/feature tools the
layout needs (`btrfs-progs`, `xfsprogs`, `f2fs-tools`, `cryptsetup`,
`lvm2`, `mdadm`) to what the target installs, so the installed system can
fsck, mount, unlock and assemble its own storage at boot — plus
`os-prober` with `probe-other-os`, the edition's packages (none for
`minimal-server`; `server`'s tools and `kde-minimal`'s Plasma desktop,
both with `linux-firmware` — the lists are in `pkg/config/edition.go`
and [config.md](config.md#beyond-clr-installers-format)),
`NetworkManager` with `networkManager` or `kde-minimal`, and `iproute2`
for bonds, VLANs and bridges.

An encrypted, LVM or RAID install rebuilds the initramfs in the target
with `dracut --regenerate-all --force` once crypttab and mdadm.conf are
written, so the target needs `dracut` (a target without it falls back to
`xbps-reconfigure -fa`).

## 5. Firmware: UEFI only

Sunlight Linux is UEFI-only. The ISO **must boot in UEFI mode**, so that
`/sys/firmware/efi/efivars` exists — slinstaller bind-mounts it into the
chroot and `grub-install`/`efibootmgr` need it to register the boot entry.
A legacy/BIOS boot of the ISO cannot install.

## 6. Running it

- `slinstaller` with no arguments → the interactive installer. On a real
  terminal it is the full-screen menu; over a serial console or a pipe it
  falls back to the text prompt flow. `--text` forces the text flow. The
  full-screen menu starts on the Minimal KDE edition when the live system
  has Plasma's shell (`/usr/bin/plasmashell`), and installs NetworkManager
  with the live Wi-Fi profiles (from `/etc/NetworkManager/system-connections`)
  when the live system runs NetworkManager (`/run/NetworkManager`
  exists) and no interface was given a static address. Neither takes a
  flag or a tool on the live system beyond what section 2 lists.
- `slinstaller --apply config.yaml` → an unattended install from a config
  file (clr-installer's format; see `demo/vm/*.yaml` for worked examples,
  including LUKS, LVM, LVM-on-LUKS and RAID). Without `--apply` it prints
  the partitioning plan and touches nothing — a dry run.
- It must run as **root**, and it confirms the target disk before wiping.
- The LUKS passphrase is never in the config. For an unattended encrypted
  install it is read from `--crypt-file <file>` (a trailing newline is not
  part of it), else from `SLINSTALLER_LUKS_PASSPHRASE`; otherwise it is
  prompted with echo off — twice on a terminal for a new install, once
  for a `--resume` (it opens volumes that exist) or from a pipe. The
  variable is cleared as soon as it is read, so nothing the install runs
  inherits it.

To autostart it on the live medium, launch `slinstaller` on the console
login (e.g. from the live user's shell profile or a getty), leaving a
shell available if the operator exits it.

## 7. Offline and hybrid installs

The base system is fetched with `xbps-install`, which can read several
repositories at once (`-R` per repository) and takes each package from the
**first** repository listed that has it, whatever version another one has
(xbps without `bestmatching`). slinstaller drives this with three
knobs:

- `--repo <url>` — the remote mirror (defaults to the config's `swupdMirror`,
  else Void's official repo).
- `--extra-repo <url>[,<url>…]` — remote repositories searched ahead of
  `--repo`; by default the signed Sunlight mirror, whose key is built into
  slinstaller and seeded into the target. The installed system's
  `/etc/xbps.d/10-sunlight.conf` names them, so it updates from them too.
- `--local-repo <path>[,<path>…]` — repositories carried **on the live ISO**,
  searched alongside the remote one. Paths without an xbps repository index
  are skipped.

This gives three modes:

- **Online** (the default): the local repository when there is one, then the
  Sunlight mirror, then Void. Needs working networking and CA certificates
  (see §2).
- **Hybrid — ISO packages + network updates**: pass **both** a `--local-repo`
  on the ISO and a `--repo`. What the ISO carries comes from it (first
  repository listed wins), the rest from the network. This
  is already the default shape whenever the ISO carries a local repo and the
  remote is left at its default — no extra flag.
- **Offline — ISO only**: `--offline` (or `offline: true` in the config)
  together with `--local-repo`. The remote mirror is dropped entirely: every
  repository is local and xbps never touches the network. Preflight refuses
  an offline install that has no local repository, before the disk is wiped.

**What the ISO must carry for a *full* offline install.** The live repo that
ships `slinit`/`slinit-services`/`sunlight-base` (§2–§3) is enough for an
online or hybrid install, but an offline install resolves **every**
dependency from the ISO. The on-ISO repository must therefore be a complete
set for the layouts it should handle:

- `sunlight-base` and its full dependency closure (including the kernel);
- `grub-x86_64-efi` (the target bootloader) and `shadow`, `dracut`, `xbps`
  (the chroot tools from §4);
- the per-layout filesystem/feature packages — `btrfs-progs`, `xfsprogs`,
  `f2fs-tools`, `cryptsetup`, `lvm2`, `mdadm` — for any layout offered;
- for an `edition` other than `minimal-server`, its packages and their
  dependencies (`kde-minimal` is a whole Plasma desktop, `NetworkManager`
  and `firefox` included), and `NetworkManager` for `networkManager`.

Build it with `xbps` the usual way (`xbps-rindex` over a directory of
`.xbps` packages). If it is signed, ship its signing key in
`/var/db/xbps/keys` (§3) just like the remote mirror's. A hybrid ISO can
carry a smaller local repo (just the essentials) and rely on the mirror for
the rest.

## 8. Interim vs. target state

The installed system boots **slinit**, and has no runit. Its base is
**`sunlight-base`**: Void's `base-system` with runit-void taken out and
`slinit-services` put in. The two cannot share a system — both own
`/usr/bin/init` and `halt`/`poweroff`/`reboot`/`shutdown` — and
`slinit-services` declares the conflict, so xbps refuses the pair
rather than letting one silently overwrite the other. Everything else
in the base, and the packages themselves, still come from Void's
official repository; slinit, its services and the metapackage — and
whatever else the mirror carries — come from the local repository or the
mirror.

slinstaller puts `init=/usr/bin/slinit` on the kernel command line
only when the target has slinit and its boot service, `/sbin/init` is
not slinit, and the config names no `init=` of its own. On a default
install `/sbin/init` is slinit (`slinit-services` provides
`/usr/bin/init` as the "init" group of xbps-alternatives) and the
command line names no init: one there would outlast a switch of the
group to `runit-void`. Without `init=`, the verify stage checks that
`/sbin/init` is a program in the installed system. slinstaller also
writes `/etc/machine-id`: slinit reads it as PID 1 before any service
runs, and Void creates none.

Two checks decide "the target is a slinit system", and they do not look
in the same places. The bootloader stage (`init=`, where it is still
written) wants
`/usr/bin/slinit` and a `boot` service in any of `/usr/lib/slinit.d`,
`/etc/slinit.d`, `/lib/slinit.d` or `/usr/local/lib/slinit.d`. The
first-boot and network stages look only for `/usr/lib/slinit.d/boot`,
where `slinit-services` installs it; on that answer hang the RNG seed,
sshd and the daily update service enabled as slinit services, and bonds
and VLANs set up at boot by slinit rather than from `/etc/rc.local`. A
default install passes both. An image whose boot service is only in
`/etc/slinit.d` boots slinit but gets the runit setup: no seed,
dhcpcd enabled under `/etc/runit/runsvdir/default`, no sshd.

`--packages base-system,grub-x86_64-efi,glibc-locales` still installs a
plain runit system, with no local repository and no mirror needed.

The Sunlight mirror is that remote repository: its key is built into
slinstaller and seeded into the target, and it is written to the target's
`/etc/xbps.d/10-sunlight.conf` (offline and image installs too) for later
updates. The local repository is needed only offline.

Nothing in slinstaller's code is Void-specific beyond these defaults (the
repo URL, the keys path, and the package names in
`cmd/slinstaller/main.go`); the mechanisms — parted, mkfs, xbps bootstrap,
GRUB-EFI, dracut, crypttab — are Sunlight's own.
