# Architecture

slinstaller is built around one document and one boundary.

## The config is the document

Everything in slinstaller either produces a config or consumes one. The
config describes an installation completely: the target disk and its
partition layout, identity, accounts, network, software and hooks. It is
YAML, so it is also the file an unattended install is driven by.

The config is **clr-installer's format**, not a format of our own. A
clr-installer `config.yaml` loads here and describes the same install —
that compatibility is the point. `pkg/config` is slinstaller's own
parser for that schema (`targetMedia` and its partition children, plus
`users`, `networkInterfaces`, `keyboard`, `language`, `timezone`,
`kernel-arguments`, `bundles`, pre/post hooks); only the file format is
shared, not the code. Parsing is tolerant: the lsblk probe fields a real
clr-installer config carries and the Clear Linux specifics it names load
without error, and sizes are accepted in every form clr-installer writes.

Like slinit and dinit, it stays compatible with the upstream's config with
code of its own; unlike that pair, the upstream's licence (GPL-3.0) also rules
out deriving code from it.

## Front-ends produce, the core consumes

That is the boundary, and it is the architecture rather than a
convention:

```
  front-ends                    core
  ----------                    ----
  cmd/slinstaller  --\
  (a config file)     \
                       >--->  config.Config  --->  controller  --->  pkg/storage, ...
  pkg/tui             /        (validated)
  (wizard, prompts)--/
```

A front-end's only job is to produce a valid config. It must not perform
an installation step, and it must not know how a step is carried out —
how slinit materialises a service, how a partition is formatted. A
front-end that does either has crossed the boundary this design exists to
hold. There are three front-ends: `cmd/slinstaller` reading a config
file, and `pkg/tui`'s full-screen wizard and plain prompt flow, which
return the same document (`tui.RunFullscreen`, `tui.Run`). The wizard
also shows the install's progress, but the install itself is the
controller's (`tui.RunInstall` calls `controller.Install`). There is no
graphical front-end.

## The core covers clr-installer's feature set in its own code

The core — the subsystems that actually install — provides what
[clr-installer](https://github.com/clearlinux/clr-installer) does as a disk
installer, under `pkg/`. The mechanisms (parted, mkfs, cryptsetup, a
chrooted bootstrap) and the config semantics follow clr-installer; the code,
the structure and the scope are slinstaller's own.

clr-installer is GPL-3.0 and slinstaller is Apache-2.0, so clr-installer
is a design reference only, a rule the first commit (`b54aac8`) records: its
code is not copied, translated or used as a module, and behaviour is taken
from its documentation and example configs. [CLAUDE.md](../CLAUDE.md)
states the rule as contributors apply it. Older commits and documents call
the core "a port"; they mean the mechanisms and semantics, not the code.

What that means in practice:

- It is driven by `config.Config` (clr-installer's schema), reduced to a
  `storage.Plan`, not by clr-installer's `BlockDevice` model.
- It is reduced to what Sunlight installs — UEFI + GPT + an ESP, with
  LUKS, LVM and software RAID layered under the filesystems. clr's
  install into an image file is not carried over.
- Clear Linux specifics — `swupd`, telemetry, bundles — are dropped in
  favour of the Void lineage slinstaller inherits (`xbps`, slinit).

### The packages

- **`pkg/config`** — reads clr-installer's config schema and produces a
  `storage.Plan` from the target disk's layout. It also holds the checks
  front-ends share: the weak-secret check the prompts apply
  (`WeakSecret`), and the image sums (`sha256.go`: parsing, the local
  check, the shell code that hashes a streamed image).
- **`pkg/storage`** — partition the disk and make its filesystems.
  `parted` for the GPT label, the partitions and the ESP type,
  `mkfs.*` / `mkswap` for filesystems. The destructive work is a command
  list computed purely from the plan (`Plan.Commands`) and run by
  `RunCommands`. The arrays and volume groups have lists of their own
  (`mdadm.Commands`, `lvm.Commands`), and `cryptsetup` is run by the
  controller itself because it is fed the passphrase on stdin.
- **`pkg/luks`, `pkg/lvm`, `pkg/mdadm`** — encrypted volumes, volume groups
  and software RAID arrays, layered under the filesystems.
- **`pkg/blockdev`** — discovers the machine's disks and what is in use.
- **`pkg/controller`** — sequences the install from a `config.Config`:
  partition, mount (parent-first, with `proc`/`sys`/`dev` bound for chroot),
  base install, `fstab` by UUID, bootloader, first boot, network
  (NetworkManager and the edition's desktop setup included), and last
  `verify`, which reads the boot chain back from the target without
  running a command (`verify.go`). When the firmware does not keep the
  boot entry `grub-install` made, the bootloader stage also installs the
  loader at the removable-media path of an ESP it formatted
  (`bootentry.go`).
- **`pkg/xbps`** — the base-system install.
- **`pkg/grub`** — GRUB for UEFI and the kernel command line; the files
  `grub-install` writes (`LoaderFiles`), and the default entry of the
  target's `grub.cfg` (`DefaultEntry`), which `verify` and `kexec` read.
- **`pkg/system`** — first-boot configuration (hostname, time zone, keymap,
  locale, accounts, slinit services), the machine detection the wizard's
  kernel sections use, and the live system's own time zone, keymap and
  language (`LiveLocale`), which both interactive front-ends start from.
- **`pkg/network`** — `dhcpcd` configuration and the connectivity check.
- **`pkg/tui`** — the full-screen wizard and the plain prompt flow. Its
  bubbletea is a vendored copy, `third_party/bubbletea` (v1.2.4 without
  its terminal query at start; see `README.slinstaller.md` there), wired
  in with a `replace` in `go.mod`.

What is still to port is tracked in [port-status.md](port-status.md).

## Safety

An installer destroys data by design, so the destructive path is kept
narrow and visible:

- **Dry run by default.** `cmd/slinstaller` prints the plan and touches
  nothing; `--apply` runs exactly that plan. The plan is every command
  of the partition stage, `cryptsetup`, `mdadm` and LVM's included, in
  the order the stage runs them (`controller.PartitionCommands`); a test
  checks the stage runs that list and nothing else.
- **Gated apply.** `--apply` requires root and makes the operator retype
  the target disk path.
- **Repartition is explicit.** A config that declares a `targetMedia`
  layout repartitions that disk — the same meaning clr-installer gives
  it — so the plan wipes it, and the apply gate above is what stands
  between that plan and the disk.
