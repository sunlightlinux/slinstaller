# slinstaller VM demo

A reproducible QEMU environment for testing the install flow end to end
under UEFI — the only honest test for partitioning, `mkfs`, mounting and
the bootloader. It is the installer's counterpart to slinit's QEMU demo.

```bash
./build.sh        # build slinstaller, fetch a Void live ISO, make a blank disk
./run.sh          # boot the live ISO with a blank /dev/vda + a 9p share
# ... install from inside the guest (below) ...
./run.sh --installed   # boot the disk you just installed, to prove it comes up
```

## How it works

slinstaller drives standard tools (`xbps`, `parted`, `mkfs.*`, `grub`,
`efibootmgr`). Rather than build a live medium that carries them,
the demo boots a **Void Linux live ISO**, which already has them, and
hands the guest the slinstaller binary and config over a **9p share** —
the ISO is never modified. QEMU runs under **OVMF**, so the guest is in
real UEFI mode and the bootloader step exercises the same `efibootmgr`
path a physical machine would.

The target is a blank qcow2 attached as virtio (`/dev/vda`); the demo
`config.yaml` targets exactly that, so an `--apply` inside the VM can
only touch the scratch disk. OVMF's NVRAM is a writable copy under
`_output`, so the boot entry the install registers survives into
`./run.sh --installed`.

## Installing inside the guest

Log in at the live prompt as `root` (Void live password: `voidlinux`),
then:

```sh
# Mount the share OUTSIDE /mnt: slinstaller installs the target at /mnt, so
# anything under it (e.g. a --local-repo) would be hidden once the target is
# mounted. /run/slshare is safe.
mkdir -p /run/slshare
mount -t 9p -o trans=virtio slshare /run/slshare

# The base live ISO ships mkfs.*, mkswap, grub and efibootmgr, but not
# parted, cryptsetup, lvm2 or mdadm. guest-prep.sh refreshes xbps and
# installs them.
sh /run/slshare/guest-prep.sh

/run/slshare/slinstaller /run/slshare/config.yaml           # dry run: print the plan
/run/slshare/slinstaller --apply /run/slshare/config.yaml   # do it (retype /dev/vda to confirm)
poweroff
```

slinstaller checks for the tools it needs before touching the disk, so if
you skip the prep it stops with a clear "missing tools" message rather
than failing partway through.

Then `./run.sh --installed` boots the freshly installed disk.

The share holds every demo config (`build.sh` copies `config*.yaml`), each
targeting the VM's virtio disks only, and each with a `demo` user whose
password is `demo`:

| Config | Layout |
|---|---|
| `config.yaml` | ESP, swap and an ext4 root |
| `config-luks.yaml` | an encrypted root and swap |
| `config-luks-split.yaml` | a LUKS btrfs root and a LUKS xfs `/home` |
| `config-lvm.yaml` | root and home as LVM logical volumes |
| `config-lvm-luks.yaml` | LVM on LUKS |
| `config-raid1.yaml` | a RAID 1 root over `/dev/vda` and `/dev/vdb` (`./run.sh --two-disks`) |
| `config-reuse.yaml` | `reusePartitions` into what `config.yaml` laid down: the ESP kept, root reformatted |

An encrypted install asks for the passphrase, or takes it from
`--crypt-file` or `SLINSTALLER_LUKS_PASSPHRASE`. When the share also
carries a local repository (`repo/`) and its signing keys (`keys/`), the
hint `run.sh` prints installs from it first:
`cp /run/slshare/keys/*.plist /var/db/xbps/keys/` and then
`--local-repo /run/slshare/repo`.

> **Packages:** the Void live ISO carries no local Sunlight repository,
> so the Sunlight packages (`sunlight-base`, slinit, `slpam`) come from
> the signed Sunlight mirror (`--extra-repo`, on by default) and the rest
> from Void's repo: what installs boots **slinit**, and the guest needs
> to reach the mirror. `--packages base-system,grub-x86_64-efi,glibc-locales`
> installs a plain Void base with runit instead.

## Requirements

- `qemu-system-x86_64` and `qemu-img`
- OVMF / edk2 firmware (`OVMF_CODE.fd`); set `OVMF_CODE=...` if it is not
  in a standard location
- `curl` (to fetch the ISO), and network in the guest (the base install
  pulls packages) — QEMU user networking provides it
- KVM recommended; falls back to software emulation

## Knobs

| Where | Variable / flag | Effect |
|-------|-----------------|--------|
| build.sh | `VOID_ISO=/path.iso` | use a local ISO instead of downloading |
| build.sh | `DISK_SIZE=20G` | size of the blank target disk |
| build.sh | `--cleanupdisk` | wipe the target disk + OVMF NVRAM for a clean reinstall |
| build.sh | `--clean` | remove everything in `_output` (keeps the cached ISO) |
| run.sh | `--fresh` | wipe the target disk back to blank first |
| run.sh | `--two-disks` | add a second disk (`/dev/vdb`), for the RAID 1 demo (`config-raid1.yaml`) |
| run.sh | `--mem=N` | guest memory in MB (default 2048) |
| run.sh | `--installed` | boot the installed disk instead of the ISO |
| run.sh | `--vnc` | show the guest over VNC on :0 (headless) |
| run.sh | `--serial` | serial-only (`-nographic`); needs `console=ttyS0` added at the ISO's GRUB menu to show anything past the firmware |
| run.sh | `--display=gtk` | force a QEMU UI backend |
| run.sh | `OVMF_CODE=/path` | point at your OVMF firmware |

The live ISO uses a graphical console, so run.sh opens a QEMU window when
a desktop is present and falls back to VNC otherwise — serial-only shows
only the firmware and then goes quiet. Interact in the window or VNC.

Artifacts live in `_output/` and `_cache/`, both gitignored.
