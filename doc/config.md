# The config

The reference for slinstaller's config: the format, the rules it is
checked against before any disk is touched, how clr-installer's keys
that name Clear Linux things are read, the keys slinstaller adds to
clr-installer's format, and the kernel settings. Up to v2.3.1 it was
part of the README; the section headings are the ones it had there, but
for *clr-installer's keys on Sunlight*, which is new.
`slinstaller --help` lists every flag.

## The format

The config is clr-installer's format. A minimal UEFI install:

```yaml
targetMedia:
- name: sda
  type: disk
  children:
  - { name: sda1, type: part,  fstype: vfat, mountpoint: /boot, size: 1G }
  - { name: sda2, type: part,  fstype: swap, size: 2G }
  - { name: sda3, type: part,  fstype: ext4, mountpoint: / }   # no size = fill
hostname: sunlight
keyboard: us
language: en_US.UTF-8
users:
- login: me
  password: "$6$...crypt hash..."   # never a plaintext password
  admin: true                        # wheel + sudo
```

The example leaves out some of clr-installer's keys, read here as
there: `timezone` (a zone name such as `Europe/Bucharest`; without it
the installer leaves the target's time zone as the packages made it), a
user's `username` (the full name) and `ssh-keys` (a list of public keys,
written to `/home/<login>/.ssh/authorized_keys`), `label` on a partition
(the filesystem's label), and the `pre-install` and `post-install`
hooks:

```yaml
timezone: Europe/Bucharest
users:
- login: me
  username: My Name
  ssh-keys: ["ssh-ed25519 AAAA... me@laptop"]
post-install:
- chroot: true     # inside the target; without it, on the live system
  cmd: "echo 'Installed for $site.' > /etc/motd"
env: { site: lab }   # more variables for the hook commands
```

A hook command runs under `bash -l -c` (`sh -c` where there is no bash)
with `$chrootDir`, `$chrooted`, `$yamlDir` (the config file's directory)
and the `env` names put in, as `$name` or `${name}`.

Mark a partition `type: crypt` to encrypt it. `Validate` reports every
problem at once before any disk is touched. See
[`demo/uefi-basic.yaml`](../demo/uefi-basic.yaml)
and [architecture.md](architecture.md).

A config can also start from:

- `slinstaller --template file.yaml` — a 1G ESP, a 2G swap and an ext4
  root on a `${disk}` alias (`block-devices`, `/dev/sda` until edited or
  replaced with `--block-device disk:/dev/...`); add users before an
  install;
- `slinstaller --discover /dev/sdX` — the disk's present layout, every
  partition kept, for an install beside what is there (below);
- the full-screen installer's *Save Configuration Settings* (Advanced
  tab), which writes `slinstaller-config.yaml` in the current directory;
- an installed system's `/root/slinstaller.yaml`, the config it was
  installed from.

`slinstaller --genpass -` reads a password without echo and prints the
crypt hash for `users[].password`. `slinstaller config.yaml` without
`--apply` prints the plan and touches nothing; `--system-check
config.yaml` also checks this machine (tools, disks, repository).

The interactive installers (prompt flow and full-screen wizard) also refuse
an obviously weak account password or LUKS passphrase: one holding the login
name or hostname, one character repeated, a straight keyboard, alphabet or
digit run (`12345678`, `qwertyui`), or one of a short list of the most
common passwords. Config files and `--genpass` are not held to this.

## Validation rules

Besides the obvious (one root, an ESP, known filesystems, crypt hashes
rather than passwords), these are refused before any disk is touched,
because each used to fail after the wipe or install a system that did not
work:

- **Disk names** are kernel device names (`sda`, `nvme0n1`, `dm-0`):
  letters, digits and `. _ : + -`, beginning with a letter, a digit or
  `_`; to name a disk by serial or path use
  `match:`. No two devices of the layout may end up at one path (a disk
  `md0` beside an array `md0`).
- **Partition names.** On a new table a disk's partitions are named 1..n,
  in order, on their own disk (`sda1`, `sda2`, …), and the partition that
  fills the disk is the last on it. On a Safe/`reusePartitions` install, a
  `create` partition is named with the number parted will give it (the
  lowest free one); the dry run says so when it is not. New partitions
  are only added to a GPT disk. A partition is not both `create` (cut
  now) and `preserve` (kept).
- **Encryption.** `encrypted:` is read on `type: lvm` partitions and on
  raid arrays only; a plain partition is encrypted with `type: crypt`. A
  volume group's physical volumes are all encrypted or none. A keyfile
  is only made on an encrypted root: an encrypted `/home`, swap or
  `/boot` on a plain root asks for its passphrase at boot. A swap
  partition or volume left plain beside an encrypted root is warned
  about, not refused: what is swapped out is written there in the
  clear. `type: crypt` on it encrypts it, unlocked at boot with the
  root's keyfile; the interactive installers do that themselves.
- **LVM.** Volume group and logical volume names are ones LVM accepts
  (letters, digits, `+ _ . -`, not starting with `-`, not a name LVM keeps
  for itself). Logical volume sizes are checked; a number without a unit
  is bytes, as everywhere else in the config. A group name the machine
  already has on a disk the install does not wipe is refused.
- **Sizes** are bytes, or a number with a unit as clr-installer reads it:
  `K`, `M`, `G`, `T`, `P`, alone or followed by `B` or `iB`, any case, all
  powers of 1024 (`512M`, `150MiB`, `2.6GiB`, `10GB` = 10 × 2^30).
  `swapFileSize: 0` makes no swap file; otherwise it is at least 1 MiB.
  An xfs filesystem is at least 300 MiB (mkfs.xfs's minimum), on the LUKS
  mapper when it is encrypted.
- **Mountpoints** are clean absolute paths without spaces (`/home`, not
  `/home/`), not under `/proc`, `/sys`, `/dev` or `/run`. A swap has no
  mountpoint, and vfat cannot be the root. `mount-options` and
  `crypt-options` are comma-separated without spaces.
- **Administrators.** At least one administrator has a password, unless
  the config sees to sudo itself: a `write-files` entry under
  `/etc/sudoers*`, or post-install or stage hooks. (Root is locked once
  there is an administrator, and sudo asks for a password.) The wheel
  group's rule is `/etc/sudoers.d/00-wheel`: sudo reads that directory in
  lexical order and the last rule that matches decides, so a config's own
  `/etc/sudoers.d/<login>` overrides it. A config that names
  `/etc/sudoers.d/wheel` itself, in `write-files` or a hook, gets the
  group's rule under that name, to replace or remove.
- **Other disks.** Wiping a disk (or formatting a partition, in a reuse
  install) that is one member of a RAID array, ZFS pool or multi-device
  btrfs with a member on another disk is refused — assembled or not — as
  is a disk sharing an active array or volume group; `--force-destructive`
  overrides it. The teardown checks its own listing again, so a disk
  plugged in after the confirmation cannot slip an array in. RAID array
  names are one path component (`md0`, `root`).
- **Packages.** With `xbps-install` on the live system, the package set
  is dry-run against the repositories (`-n`, into a scratch root); a
  package xbps cannot find or resolve is refused. The Sunlight mirror
  and `swupdMirror` must be reachable; `swupdMirror` is an `https://`
  URL (`http://` with `allowInsecureHTTP`) or an absolute directory.
- **Network.** `gateway` and `routes` are IPv4 (IPv6 routes come from
  router advertisements); `dns` is IP addresses separated by spaces;
  interface names are letters, digits and `. _ : -`.
- **Packages and hooks.** `packages`, `kernel`, `kernel-fallback` and
  `kernel-remove` are package names (not beginning with `-`, no space or
  `/`); an `env:` name is not empty and holds no `=`, space or control
  character, nor begins with `-`.
- **Kernel arguments.** An argument holding `'`, `$`, `;`, `\`, `` ` ``
  or a line break is refused: GRUB's own parser of `grub.cfg` breaks it.
- **Plain http.** A `report-url`, an `image` or a `disk-image` over
  `http://` needs `allowInsecureHTTP` (`--allow-insecure-http`), as a
  repository and a config named by a URL do.
- **Image checksums.** `image-sha256` and `disk-image-sha256` are 64 hex
  digits (either case, `sha256:` before them or not), and each needs its
  image; this is checked under `skipValidationAll` too.

`skipValidationSize` (`--skip-validation-size`) turns off the size and
disk-fit checks. `skipValidationAll` (`--skip-validation-all`) also turns
off the rest of the config check, the package dry run, and the time zone,
keymap, language and kernel arguments checked against this machine. It
does not turn off what keeps a value from reaching a device or a boot
script it should not: disk, RAID, volume group and logical volume names,
interface names, bond modes, package and env names, fstab and crypttab
fields, and control characters (a line break) in the hostname and network
fields are still checked, and so are the other disks, a plain http
repository and an image checksum.

Config keys nothing reads are not refused, but each is named in a warning
(`encryptd: true` would otherwise install unencrypted without a word).

## clr-installer's keys on Sunlight

A clr-installer key means here what it means there, but some of them name
Clear Linux things, and slinstaller reads those as their Sunlight
counterpart:

| key | on Sunlight |
|---|---|
| `swupdMirror` | the xbps repository for the base system; `--repo` overrides it, and without either it is Void's official repository |
| `kernel` | clr's `kernel-lts` bundle (and its dated forms, `kernel-lts2018`) installs `linux-lts`, another `kernel-…` bundle name (`kernel-native`, `kernel-kvm`) installs `linux`; anything else is a package name, `lts` in it or not |
| `bundles` | read and ignored: Clear's bundle names are not Sunlight packages, which `packages` names |
| `autoUpdate` | the installed system updates itself from its xbps repositories once a day, through the `sunlight-autoupdate` slinit service; `false` installs that service disabled |
| `offline` | the base system only from the live medium's repositories (`--local-repo`); a remote repository is dropped (`--offline`) |
| `httpsProxy` | the proxy for downloads: `https_proxy`, and `http_proxy` as well unless `httpProxy` is set |
| `copyNetwork` | the live system's `/etc/wpa_supplicant` and `/etc/dhcpcd.conf`, those that exist, copied into the target before the `networkInterfaces` stanzas are added to its `dhcpcd.conf` (`--copy-network`); the full-screen installer sets it once *Test Network Settings* succeeds. NetworkManager's profiles are carried by `networkManager` (below) |
| `postArchive` | `false` keeps the install log off the target; otherwise it is `/root/slinstaller.log` there |
| `postReboot` | a reboot when the install ends, as `power-state: reboot` (below) |

Clear's telemetry, image and ISO settings, swupd's own options and the
bundle lists clr-installer saves (`targetBundles`, `userBundles`) are
ignored without a warning.

## Beyond clr-installer's format

These keys are slinstaller's own. All are optional, and a config that uses
none of them is a plain clr-installer config.

```yaml
targetMedia:
- type: disk
  match: { serial: S5GXNX0T123456 }     # or wwn, model, path: /dev/disk/by-id/...
  wipe: discard                          # superblock (default), zero, random, discard
  children:
  - { type: part, fstype: vfat, mountpoint: /boot, size: 1G }
  - { type: part, fstype: swap, size: auto, mount-options: discard }
  - type: part
    fstype: btrfs
    mountpoint: /
    mount-options: noatime,compress=zstd
    subvolumes:
    - { name: "@",     mountpoint: / }
    - { name: "@home", mountpoint: /home }
bootloader:
  id: Sunlight            # EFI/<id> on the ESP and the firmware entry's name
  terminal: serial        # the boot menu on the kernel's serial console too
  removable: true         # also install at EFI/BOOT/BOOTX64.EFI
  update-nvram: true      # false leaves the firmware's boot entries alone
  probe-other-os: false   # true lists other systems in the menu
httpProxy: http://proxy:3128
noProxy: localhost,10.0.0.0/8
power-state: poweroff     # reboot, poweroff, halt or kexec when the install ends
write-files:
- { path: /etc/motd, content: "Welcome.\n", permissions: "0644" }
services: [docker]        # slinit services enabled in the target
tpm2-unlock: false        # true: the TPM 2.0 unlocks an encrypted root
initramfs: hostonly       # or generic; hostonly is the default
networkManager: true      # NetworkManager in place of dhcpcd, live Wi-Fi carried over
edition: server           # minimal-server (default), server or kde-minimal
```

- **`match`** names the disk by what does not change between boots. Exactly
  one disk has to fit; none, or several, stops the install.
- **`size: auto`** (a swap partition or volume, or `swapFileSize`) is sized
  from the machine's memory, between 1 and 8 GiB.
- **`spare: true`** on a `type: raid` partition makes it a hot spare.
- **`tpm2-unlock: true`** has the machine's TPM 2.0 unlock the encrypted
  root at boot, with no question asked. The passphrase keeps its own key
  slot and is asked for when the TPM does not answer: after Secure Boot is
  switched or the TPM cleared, or with the disk in another machine. It
  needs a `/boot` that is not encrypted; GRUB cannot use the TPM.
  **It protects a disk that leaves the machine, not a machine that is
  taken whole:** Secure Boot is not supported, so whoever holds the
  machine can start it, or start another system on it, and the TPM gives
  the key. Where that matters, leave it off.
- **`tpm2-pcrs`** are the PCRs the key is bound to, `"7"` (the state of
  Secure Boot) when not set; 0, 2 and 3 (the firmware and its extensions)
  can be added, as `"0,7"`, and a firmware update then asks for the
  passphrase. Bind again, after such a change, with
  `clevis luks regen -d DEVICE -s SLOT` (`clevis luks list -d DEVICE` shows
  the slot).
- **`bootloader: id`** is the loader's directory on the EFI System
  Partition (`EFI/<id>`) and the name of its entry in the firmware's boot
  menu, `Sunlight` when not set. A second Sunlight that keeps the ESP of
  the first needs another one (`Sunlight-test`): with the same id its
  loader replaces the first's, which then no longer boots by itself.
  Letters, digits, `-` and `_`, up to 32; not `boot` or `microsoft`.
- **`bootloader: removable`** installs the loader at the removable-media
  path as well, for firmware that has no entry for the disk. Without it,
  the install still checks that the firmware kept the entry
  `grub-install` made (some do not: a VM without persistent EFI
  variables, a board that drops entries it did not make); when it did
  not, the loader goes to the removable-media path too, with a warning,
  on an ESP the install formatted. A kept ESP's removable path may be
  another system's (Windows' fallback) and is left alone, with a
  warning saying how to boot the disk. `removable: true` with a kept ESP
  does replace it, and the plan warns of that.
- **`wipe`** other than `superblock` goes over the whole disk and takes as
  long as the disk is large.
- **`services`** enables slinit services in the target, as `slinitctl
  enable` would: each gets a link in `/etc/slinit.d/boot.d`, so it starts at
  boot. A package installs its service without enabling it (docker's
  package ships `/usr/lib/slinit.d/docker`, and nothing starts it), so a
  daemon to run at boot is named here as well as in `packages`. A name is a
  plain service name — no `/`, no leading `.` or `@`, no spaces — or the
  config is refused before any disk is touched. A service the target has no
  file for is a warning, not a failure; on a target that boots runit the
  key is ignored, with a warning. sshd is enabled without being named.
- **`edition`** is what the installed system is for, the way Ubuntu
  Server's installer asks for its base:
  - `minimal-server` (the default): the base system alone
    (`sunlight-base`: slinit, OpenSSH, chrony, cronie, dhcpcd,
    wpa_supplicant, xbps and the core tools);
  - `server`: that plus the tools a server is run with: editors and shell
    helpers (vim, nano, tmux, screen, bash-completion, jq), fetching
    (curl, wget, git, rsync), monitoring and tracing (htop, lsof, lshw,
    strace, sysstat, lm_sensors), storage (cryptsetup, lvm2, mdadm,
    parted, gptfdisk, smartmontools, nvme-cli, hdparm, exfat and NTFS),
    network (nftables, tcpdump, mtr, bind-utils) and `linux-firmware`;
  - `kde-minimal`: a Plasma desktop (Wayland) with SDDM, Konsole,
    Dolphin, plasma-nm and plasma-pa, PipeWire with WirePlumber, Mesa,
    About this System (kinfocenter), KWrite, Spectacle, Ark, the system
    monitor, Gwenview, Okular, Firefox, Bluetooth (bluez and bluedevil),
    power-profiles-daemon, the KDE daemon (`kf6-kded`, for the volume
    keys, the Wi-Fi password prompt and automount), the wallet's settings
    (`kwalletmanager`), higher kernel limits for a desktop
    (`sunlight-desktop-sysctl`), `io-tune` (disk write tuning, installed
    but not enabled: `slinitctl --system enable io-tune`),
    `linux-firmware` and
    the Wi-Fi regulatory database (`wireless-regdb`). It implies
    `networkManager`, enables `sddm`, `polkitd`, `bluetoothd` and
    `power-profiles-daemon`, adds the users to the `bluetooth` group
    (bluez's D-Bus policy lets only its members use Bluetooth) and to
    `kvm` (only its members may open `/dev/kvm`; without it QEMU run by
    a user emulates the processor, much slower), gives
    SDDM the Breeze theme, makes Breeze Dark the default look
    (`/etc/xdg/kdeglobals` and GTK's `/etc/gtk-{3,4}.0/settings.ini`,
    since 2.10.2; a file already there is kept, and a user's own choice
    wins) and sets PipeWire up as Void documents it (started in the
    session, WirePlumber and its PulseAudio
    server started by it, ALSA through it). It cannot be combined with
    `networkInterfaces`.

  The edition's packages and services come on top of `packages` and
  `services`; any other name is refused before any disk is touched. The
  full-screen installer asks for it under *Choose Edition*, and starts on
  `kde-minimal` on the KDE live medium; the plain prompt flow (`--text`)
  does not ask, and installs `minimal-server`.
- **`networkManager`** makes NetworkManager the installed system's
  network instead of dhcpcd: the `NetworkManager` package is installed
  and its slinit service enabled, dhcpcd is kept from starting (with
  `/etc/slinit.d/dhcpcd` holding `type = internal`, since dhcpcd's package
  enables it itself), and the live system's NetworkManager profiles in
  `/etc/NetworkManager/system-connections`, Wi-Fi networks and their
  passwords included, are copied over with their private modes. A laptop
  installed over Wi-Fi from the live KDE medium so comes up on that Wi-Fi.
  The full-screen installer sets it when the live system runs
  NetworkManager and no interface was given a static address. It cannot be
  combined with `networkInterfaces`, which configure dhcpcd; a target with
  no NetworkManager service keeps dhcpcd, with a warning, and a runit
  target ignores the key, with a warning.
- **`initramfs`** is how the installed system's initramfs is built.
  `hostonly`, the default, builds it for this machine alone (dracut's
  strict hostonly mode): on a Sunlight VM it went from 606 modules and
  25 MB to 133 modules and 11 MB, and booted 0.2 s faster. A generic
  image is built beside it as `/boot/initramfs-<version>-generic.img`
  (`dracut --no-hostonly --omit drm`: every storage driver, about 49 MB;
  the graphics drivers load from the root once it is mounted) with its
  own boot menu entry ("… (generic initramfs)"), to boot from after a disk
  or controller change or on another machine, and kernel hooks build one
  for every later kernel too. If dracut cannot build it, base-install's
  image is kept in its place, with a warning. `generic` keeps dracut's
  default for any hardware. hostonly applies to a plain root only: an
  encrypted, LVM or RAID root, or a DKMS module, keeps the generic
  initramfs. A hostonly rebuild that fails puts the generic image back
  and the install goes on, with a warning. To go back to generic on an
  installed system, delete `/etc/dracut.conf.d/20-slinstaller-hostonly.conf`
  and run `dracut --regenerate-all --force`.

**Installing from an image.** `image: base.tar.zst` (or `--image`) unpacks a
root filesystem image — a tar archive or a squashfs — instead of installing
packages. The image is the whole base system: kernel, GRUB and whatever the
layout needs to boot have to be in it.
`image-sha256: <64 hex digits>` (or `--image-sha256`; slinstaller's own key)
is the sha256 the image file must have. A local image is checked before the
disk is touched, and a mismatch refuses the install; one from a URL is
hashed as it downloads, and a mismatch fails the base install, before the
bootloader is set up, so the target is never made bootable. The dry run
says the image will be checked. Without it the image is used unchecked.

**Installing beside what is there.** `--discover /dev/sda` prints the disk's
present layout as a config that keeps every partition; edit it to say where
the new system goes. An existing ext2/3/4, ntfs or btrfs partition can give
up room for it:

```yaml
reusePartitions: true
targetMedia:
- name: sda
  type: disk
  children:
  - { name: sda1, type: part, fstype: vfat, mountpoint: /boot/efi, preserve: true }
  - { name: sda2, type: part, fstype: ext4, preserve: true, resize: 40G }   # shrunk, data kept
  - { name: sda3, type: part, fstype: ext4, mountpoint: /, create: true }   # in the room that leaves
```

The filesystem is shrunk first and the partition after it, and a `create`
partition with no `start` goes in the largest free region. Shrinking a
filesystem is not something to do without a backup.

**Servers.** A root on RAID is only redundant if the machine can still boot
with a disk gone, so a second disk can carry a spare ESP; and an array can
hold a volume group or an encrypted volume rather than a filesystem:

```yaml
targetMedia:
- name: sda
  type: disk
  children:
  - { name: sda1, type: part, fstype: vfat, mountpoint: /boot/efi, size: 512M }
  - { name: sda2, type: raid, raid: md0 }
- name: sdb
  type: disk
  children:
  - { name: sdb1, type: part, fstype: vfat, size: 512M, esp: true }   # spare ESP
  - { name: sdb2, type: raid, raid: md0 }
raid:
- name: md0
  level: 1
  encrypted: true            # LUKS on the array (optional)
  volumeGroup: vg0           # the array is the group's physical volume
  children:
  - { name: root, fstype: ext4, mountpoint: /, size: 40G }
  - { name: var,  fstype: xfs,  mountpoint: /var }
networkInterfaces:
- name: bond0
  bond: { members: [eth0, eth1], mode: 802.3ad }
- name: bond0.100
  vlan: { id: 100, link: bond0 }
  addrs: [{ ip: 10.0.100.2, netmask: 255.255.255.0 }]
  gateway: 10.0.100.1
  routes: [{ to: 10.1.0.0/16, via: 10.0.100.254 }]
report-url: https://deploy.example/events   # progress, stage by stage, as JSON
```

A spare ESP needs the main one at `/boot/efi` (at `/boot` the kernels would
live on one disk only). Several `type: lvm` partitions may share a
`volumeGroup`. Bonds, VLANs and bridges are created at each boot by a
service the installer writes; a `bridge: { members: [...] }` entry works the
same way.

**A whole-disk image.** `disk-image: disk.raw.zst` with a single disk in
`targetMedia` (no layout) writes the image over the disk and stops: the image
already is the partitioned, configured system.
`disk-image-sha256: <64 hex digits>` (slinstaller's own key) is the sha256 of
the image file as it is stored, compressed or not. A local image is checked
before the confirmation, and a mismatch writes nothing. One from a URL is
hashed as it is written: on a mismatch, the disk's partition table — just
written by the image — is wiped (`wipefs -a -f`), so it does not boot what was
written, and the run fails.

More on the command line: the config may be an `https://` URL (`http://`
needs `--allow-insecure-http`); `--resume`
continues an install that failed installing the base system without
partitioning again, and `--resume-from <stage>` does so from any later
stage — also after a reboot of the live medium: the encrypted volumes,
arrays and volume groups are brought back first, and the passphrase is
asked once. A resume needs the mark an unfinished install leaves in its
target (`/.slinstaller-in-progress`, made at the mount, removed when
the install completes): without it the disk holds no install to resume,
and nothing is done to it; `--json-yaml old.json` converts the JSON
descriptor of
clr-installer's predecessor into a config; `--unmount` takes down what a
`--through` run left
mounted and `--in-target "cmd"` runs a command inside it. A partition table
whose partitions are named `CLR_BOOT`, `CLR_ROOT`, `CLR_SWAP`,
`CLR_MNT_/path` (with `_F` to format; one holding no filesystem at all is
formatted anyway, as in clr-installer) comes out of `--discover` already
saying what goes where.

**Finer points**, all optional:

| key | on | what it does |
|---|---|---|
| `crypt-options: discard` | an encrypted volume | extra crypttab options (the kernel command line, for the root) |
| `partition-type`, `partition-uuid`, `partition-name` | a partition | its entry in the GPT |
| `uuid` | a filesystem | its UUID (a volume id for vfat) |
| `passno`, `freq` | a filesystem | its fstab fsck pass and dump frequency |
| `metadata: "1.0"` | a `raid` entry | the array's superblock format |
| `stage-hooks: { partition: [...] }` | the config | commands after a named stage (any but `pre-install`, `post-install` and `verify`) |
| `install-type: server` / `desktop` | the config | a larger smallest root (4 GB / 20 GB) |
| `kernel-fallback: linux-lts` | the config | the kernel to try when the configured one cannot be installed |
| `power-state-delay: 30` | the config | seconds before the machine reboots or powers off |
| `system-upgrade: true` | the config | the installed system brought up to date before the bootloader is set up |
| `kernel-remove: [linux-next-full]` | the config | kernel packages left out of the installed system, also where the base system depends on them, and kept out of its updates (`/etc/xbps.d/20-slinstaller-ignore.conf`); name another with `kernel` |
| `slinit: lts` | the config | the long-term support line of slinit (4.0, fixes only) in place of the current one. For a server: it has no login manager, so the `kde-minimal` edition refuses it |
| `partitions: [...]` | a `raid` entry | a partition table on the array itself (`/dev/md0p1`, …) |
| `message-url` | the config | where installer messages are looked for and shown |
| `image-sha256`, `disk-image-sha256` | the config | the sha256 the image must have; any other is refused (see above) |

`power-state: kexec` loads the installed kernel and starts it directly,
without going back through the firmware.

`image` and `disk-image` may be `https://` URLs: the image is unpacked or
written as it downloads, so it only has to fit on the target; give its
sha256 with it when the image comes over plain http or from a mirror you do
not control. `resize` also
works on btrfs, and Safe Installation in the full-screen installer offers to
shrink a partition when the disk has no unallocated space. `--log-level 2`
keeps the terminal to the stages and the result.

On the command line, `--system-check config.yaml` runs every pre-install
check and stops without changing anything. A failed install leaves a
diagnostics archive in `/tmp` (`--diagnostics` names it): the error, the log,
the disks, and the config without its password hashes. Only one `--apply`
runs at a time.

## Kernel settings

The wizard's kernel sections all end up as ordinary config, so a saved
config replays them:

```yaml
kernel-profile: Server            # which profile the arguments came from
kernel-arguments:
  add:
  - mitigations=auto
  - transparent_hugepage=madvise
  - cpufreq.default_governor=schedutil
  - console=ttyS0,115200          # mirrored from the live system
console-log-level: 3              # 0 (emergency) to 7 (debug)
```

| Key / section | What it does |
|---------------|--------------|
| `kernel-arguments` | `add` goes on the GRUB command line; `remove` is left out of it |
| `kernel-profile` | names the Kernel Command Line profile used (Server by default). The install recomputes what the profile derives from the hardware — see below |
| `console-log-level` | sets `loglevel=N` on the command line and `kernel.printk = N 4 1 7` in `/etc/sysctl.d/10-printk.conf`; overrides a `loglevel=` among the arguments |
| Kernel Command Line | a profile picker (Server, Desktop, Realtime, Telco/RAN, virtualization, GPU, …) or Custom arguments; Details shows what a profile adds |
| CPU Frequency Governor | `cpufreq.default_governor=`; only the governors the chosen driver mode has are offered |
| AMD / Intel P-State Driver | `amd_pstate=` / `intel_pstate=` for the isolation profiles; shown only on the matching CPU |
| Crash Dump (kdump) | `crashkernel=` and `panic=`. Reserves the memory only — see the limit below |

`kernel-profile` and `console-log-level` are Sunlight extensions to
clr-installer's format; both are optional and a clr-installer config without
them is unaffected.

Three things to know:

- **Arguments are adapted to the machine the wizard runs on.** IOMMU and
  nested-KVM arguments are written for the detected CPU vendor, and the
  Realtime and Telco/RAN profiles compute `isolcpus=`, `nohz_full=`,
  `rcu_nocbs=`, `irqaffinity=` and the hugepages (1 GiB pages, or 2 MiB
  ones on an x86 CPU without them) from that
  machine's CPUs, NUMA nodes and RAM, and the saved config holds the result.
  Those values belong to the hardware, so when `kernel-profile` names a
  profile, `--apply` recomputes them for the machine it runs on and reports
  what changed: the vendor arguments for any profile (`intel_iommu`↔`amd_iommu`,
  `kvm-intel`↔`kvm-amd`, and the P-State mode where the other vendor has the
  same one), and the CPU lists and hugepages for the isolating profiles. Every
  other argument is installed as written, so a saved config moves between
  machines, and between Intel and AMD. A config with `kernel-profile: Custom`
  (or none) is never rewritten — there `--apply` only refuses, before
  touching the disk, a CPU list naming CPUs the machine lacks or hugepages
  that would leave it under 1 GiB.

  Two things the install does not put right, left to services on the
  installed system: `intel_idle.max_cstate`, dropped when a config goes to
  AMD, is not restored if it later returns to Intel; and a governor chosen
  for a P-State mode the other vendor lacks is kept as written.
- **The profiles run on the stock kernel.** They rely on dynamic preemption
  (`preempt=full`), `nohz_full` and RCU callback offloading, which the
  packaged `linux` kernel has. That is low-latency tuning, not a
  `PREEMPT_RT` kernel.
- **kdump is not complete yet.** `crashkernel=` reserves the memory, but
  nothing on the installed system loads a crash kernel into it or saves the
  dump: that needs `kexec-tools`, `makedumpfile` and a boot service, which
  the installer does not set up.

