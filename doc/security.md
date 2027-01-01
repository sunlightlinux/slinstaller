# Security model

What slinstaller trusts, what it checks, and what it does with secrets.
This is the design. To report a vulnerability, read
[SECURITY.md](../SECURITY.md). For the config itself, read
[config.md](config.md); for how the packages fit together,
[architecture.md](architecture.md).

slinstaller runs as root on the live medium and erases disks. Its
checks exist to stop the wrong disk, a hostile value or a leaked secret
from doing damage. They do not make a hostile config safe: see
[What is not protected](#what-is-not-protected).

## What the operator is trusted for

- **The config.** It names the disk to erase, the packages, the image
  and the hooks, and the hooks run as root. A config is the operator's
  own instruction. slinstaller validates its values; it does not sandbox
  its intent.
- **The live medium.** The tools, the xbps keys under `/var/db/xbps/keys`
  and the network settings come from the medium slinstaller runs on.
- **The mirror and the keys.** Packages are trusted if they verify
  against a key slinstaller seeded. See [Software and
  images](#software-and-images).

## Destructive scope

- **Dry run by default.** Without `--apply`, slinstaller validates the
  config, prints the plan and the commands, and touches nothing
  (`cmd/slinstaller`). The interactive installer applies, but only after
  its own confirmation.
- **Retyped confirmation.** The file and serial flows print the disk
  with its size and model and ask for its path to be typed back. A
  yes/no answer is not accepted. A reuse install lists each partition as
  FORMAT, KEEP, SHRINK or CREATE first. A terminal gets three tries; a
  pipe gets one (`cmd/slinstaller`). The full-screen front-end confirms
  with an Install and a Cancel button over the same list of what will be
  erased (`pkg/tui`). A resumed install erases nothing and is not asked.
- **No second install on the same disks.** An install takes an exclusive
  lock on `/run/slinstaller.lock` from the moment it may touch a disk
  (`cmd/slinstaller`).
- **The disks are checked again after the confirmation.** The disk
  checks run on one listing of the devices and keep it as
  `Options.Confirmed`. The partition stage, and the teardown after it,
  compare against it by serial, WWN, model and size, and, for a reuse
  install, by type, size, filesystem and UUID of each partition they
  touch. A disk swapped under the same name while a prompt waited stops
  the install before anything is written (`pkg/controller`,
  `sinceConfirmed`).
- **Disks in use are not offered and are refused.** A disk with a
  mounted filesystem, an active swap area, or a partition holding the
  live medium (iso9660, squashfs) is left out of the interactive choices
  and refused when a config names it (`pkg/blockdev`, `InUse`). A
  zram device, a card reader of size 0 and an eMMC boot or RPMB area are
  not offered either (`Installable`).
- **Shared disks.** Wiping a disk that is a member of a RAID array or
  volume group with a disk that is not wiped would break that one too.
  This is refused unless `--force-destructive` is given
  (`pkg/blockdev`, `pkg/controller`). The same flag covers a reuse
  install that would format or shrink a member. A disk-image write is
  held to the same rule.
- **Disk names.** Names in a config must be one path component under
  `/dev` with nothing a shell reads (`pkg/config`).
- **A disk image replaces a whole disk**, so a config that also gives a
  layout, or names several disks, is refused (`pkg/config`,
  `DiskImageTarget`).

## What reaches a shell or a command

- **Arguments, not splicing.** Where a command needs `sh -c`, the values
  (the image URL, the target root, the disk, the sum) are passed as
  positional arguments (`$1`, `$2`, `$3`) and never built into the
  command text (`pkg/controller`, `ImageCommand`; `cmd/slinstaller`,
  `diskImageCommands`; `pkg/config`, `CurlFetch`).
- **Values that become arguments are checked even when validation is
  off.** `skipValidationAll` turns off most of `Validate`. `checkArgs`
  is kept under it: package names (none with a space, a `/` or a leading
  `-`, so a package cannot be an option to `xbps-install`), environment
  names (none empty, with `=`, with a leading `-`, a space or a control
  character), service names (each becomes a link name under
  `/etc/slinit.d/boot.d`) and the image sums (`pkg/config`).
- **Values written into files the installed system runs are checked
  even when validation is off.** `checkWritten` adds to `checkArgs` the
  interface names and bond modes that go unquoted into `/etc/rc.local`,
  and the line breaks in the hostname and the network addresses,
  gateways, DNS servers and domains that would start a new directive in
  `/etc/hosts` or `dhcpcd.conf` (`pkg/config`).
- **Shell quoting.** A value written as `KEY=value` into a file a shell
  sources at boot (`/etc/rc.conf`, `/etc/locale.conf`) goes through
  `shellValue`, which single-quotes anything that is not a plain keymap
  or locale name, so `$(...)`, a backtick and `;` stay text
  (`pkg/system`).
- **Hooks are shell.** A hook's `cmd` is run by a shell as written, with
  the config's `env` substituted. Hooks are the operator's code. Nothing
  here limits them.

## Writing into the target

- **Links inside the target stay inside it.** An image or a reused root
  may hold an absolute link (`/home -> /data/home`). Joined plainly, it
  names the live system. `system.TargetPath` resolves each component as
  the installed system will: an absolute link starts from the target's
  root, `..` goes no higher than it, and more than 40 links is an error.
  Files the installer writes go through it (`pkg/system`). Where a
  directory is only checked, `existingInside` and `insideTarget` do it
  (`pkg/controller`).
- **umask 022 for the whole install.** The controller sets it and puts it
  back, so an inherited umask of 0 cannot leave a key directory
  group- or world-writable in the target (`pkg/controller`).
- **Root-private records.** `/root/slinstaller.yaml` (the config the
  system was installed from, with the password hashes) and
  `/root/slinstaller.log` are written 0600 into the target's `/root`, as
  a new file renamed into place. An existing link or a looser mode is not
  kept, and a `/root` that leads out of the target is refused
  (`pkg/controller`, `writeRootPrivate`).

## Secrets

- **Passwords in a config are hashes.** A user's `password` must look
  like a crypt(3) hash (`$id$...$...`). Plaintext is a validation error
  (`pkg/config`, `looksHashed`). This is a shape check, not a strength
  check.
- **Hashing.** The interactive installer and `--genpass` hash with
  `openssl passwd -6 -stdin`. The password goes in on stdin, so it never
  shows in a process list (`pkg/tui`, `CryptHash`).
- **The LUKS passphrase** is fed to `cryptsetup` on stdin, with `-` as
  the key file, for format, open and key addition (`pkg/luks`). It comes
  from the interactive prompt, from `--crypt-file`, or from the
  `SLINSTALLER_LUKS_PASSPHRASE` environment variable. The variable is
  read once and unset at once, encrypted layout or not, so that
  `xbps-install`, package scripts and hooks do not inherit it
  (`cmd/slinstaller`).
- **Masking.** Every command shown, logged or put in an error passes
  through `storage.MaskSecret`: a crypt hash becomes `<password hash>`
  and the password in a URL (or a bare `user:pw@host` proxy setting)
  becomes `***`. A hook's environment value whose name looks like a
  secret (`config.SecretName`: token, password, key, PSK and the like) is
  registered with `storage.AddSecret`, and masked in the commands and
  in the output the streaming runner writes (`pkg/storage`,
  `pkg/controller`). Values under four characters are not registered.
- **The diagnostics archive** a failed install leaves is 0600, created
  with `O_EXCL` and `O_NOFOLLOW` in its default place in `/tmp`. Its copy
  of the config has the password hashes, the passwords in URLs, the
  secret-named `env` values and the contents of `write-files` removed
  (`cmd/slinstaller`, `diag.go`). Hook commands and the install log are
  included as they were, apart from the masking above. Read the archive
  before handing it on.
- **Weak secrets are refused at the prompts only.** `config.WeakSecret`
  refuses a password or passphrase that holds the login or hostname, is
  one repeated character, is a keyboard, alphabet or digit run, or is
  one of a short list of common passwords. The interactive front-ends
  apply it (`pkg/tui`). A config's hashes, `--genpass` and `--crypt-file`
  are not run through it. `--genpass` and the prompts do enforce length
  (`ValidPassword`). An unattended passphrase is not refused, but one
  GRUB's console could not type is warned about.
- **The keyfile.** With an encrypted root, non-root encrypted volumes are
  unlocked at boot by a random 2048-byte key at
  `/etc/cryptkeys/slinstaller.key`, in a 0700 directory, mode 0400,
  added as a second key slot to each volume. It exists only on an
  encrypted root. A plain root gets none, so a key never lies in the
  clear beside the volumes it opens. It is embedded in the initramfs
  only when `/boot` is encrypted, where the initramfs sits on storage
  GRUB has unlocked (`pkg/controller`, `setupKeyfile`; `pkg/luks`).
  `/etc/crypttab` lists only the non-root volumes.
- **Encrypted swap.** In the interactive layouts, choosing encryption
  makes the swap partition a LUKS volume too. A config that leaves a swap
  area plain beside an encrypted root installs as written, but the plan
  warns that what is swapped out is written in the clear
  (`pkg/tui`; `pkg/storage`, `PlainSwaps`; `cmd/slinstaller`). A swap file
  shares the root's encryption.

## Software and images

- **Package signatures.** Packages come from xbps repositories and are
  signature-checked. Before installing, the keys in `--keys` (default
  the live medium's `/var/db/xbps/keys`) are copied into the target
  (`pkg/xbps`). The Sunlight mirror's public key is built into the
  binary and added to that set, so the default mirror verifies without
  the medium trusting it already (`cmd/slinstaller`, `seedSunlightKey`).
  A repository on the medium (`LocalRepos`) is not signature-checked by
  xbps; it is as trusted as the medium.
- **https for the mirror.** The default Sunlight mirror is https. The
  signature says what a package is; https also says which version is
  current, since an old but correctly signed index could be served over
  http (`cmd/slinstaller`).
- **Plain http needs a switch.** A repository, an `--extra-repo`, a
  config URL, an image or disk-image URL, a `report-url` and a swupd
  mirror over `http://` are refused unless `allowInsecureHTTP` (or
  `--allow-insecure-http`) is set. For an https URL, curl is run with
  `--proto-redir =https` so a server cannot send it on to http, unless
  the switch is set (`pkg/config`, `CurlFetch`; `cmd/slinstaller`).
- **Package dry run before the wipe.** Before the disk is touched,
  slinstaller seeds the keys into a scratch root, syncs the repositories
  and runs `xbps-install -n` there, so a typo or a package no repository
  carries fails before the erase. Only "cannot be resolved" is a
  verdict: if xbps is missing or the network fails, that is a warning
  (`cmd/slinstaller`, `resolvePackages`; `pkg/xbps`, `ResolveCommands`).
- **Image checksums.** `image-sha256` and `disk-image-sha256` take 64
  hex digits. A malformed sum, or a sum without its image, is a
  validation error that `skipValidationAll` does not skip
  (`pkg/config`, `sha256.go`).
  - A local image is hashed before anything is written (a local
    `disk-image` before the disk is confirmed, a local `image` before it
    is unpacked).
  - A remote image is hashed as it streams, through a FIFO, and is never
    stored. A mismatch fails the install before the bootloader is set up.
  - For a `disk-image`, a mismatch also runs `wipefs -a -f` on the disk,
    so the firmware finds no partition table to boot. If the wipe fails,
    the message says not to boot the disk (`cmd/slinstaller`,
    `diskimage.go`).
  - Without a sum, an image is as trusted as the URL or path it came
    from. https protects the transfer, not the content.
- **Image identity is reset.** After a root-filesystem image is
  unpacked, its `machine-id`, its saved random seed and its SSH host
  keys are removed, and host keys are made anew when the image has
  `ssh-keygen`. A first boot then writes this machine's own ids. Removal
  is limited to directories inside the target (`pkg/controller`,
  `forgetImageIdentity`). This is not done for a `disk-image`, which is
  written as it is.

## Boot chain

- **The verify stage.** The last stage reads back the target and checks
  what the firmware will follow: the loader files on the ESP, the default
  entry of `grub.cfg`, its kernel and initramfs (non-empty), that the
  root it names is the filesystem `fstab` mounts at `/`, and the init.
  It runs no command and changes nothing. A failure lists every problem
  and leaves the install unfinished and resumable. It runs after the
  post-install hooks, which can undo anything (`pkg/controller`,
  `verify.go`).
- **The removable fallback.** If the firmware kept no boot entry, the
  loader is also installed at `EFI/BOOT`, but only on an ESP this install
  formatted. On a kept ESP that path may be another system's, so it is
  left alone, and the install only warns and says which entry to choose
  (`pkg/controller`, `bootentry.go`). `bootloader: removable` asks for
  the fallback explicitly.
- **`tpm2-unlock` trusts the whole machine.** The key is bound to PCR 7 by
  default, and with Secure Boot off that is the same for any system
  started on the machine, an edited GRUB entry or a USB stick included. It
  keeps the data from someone with the disk alone.
- **Secure Boot is not supported.** The installed GRUB is unsigned. When
  the firmware enforces Secure Boot, the installer warns on the
  full-screen confirmation and before a text install, and goes on
  (`pkg/system`, `SecureBoot`; `cmd/slinstaller`; `pkg/tui`). Turn it off
  in the firmware setup, or the installed system will not start.

## What is not protected

- **A hostile config is not contained.** Hooks run as root, `write-files`
  writes any file into the target, and `packages` and `bundles` choose
  what is installed. A config from a URL is acted on as the operator's:
  `https` protects it in transit, nothing authenticates who wrote it.
  Run only configs you have read. A fetched config is limited to 4 MiB.
- **No signature on a config or an image.** There is a checksum for
  images, but the checksum comes from the same config. It guards against
  corruption and a swapped download, not against a config that was
  changed.
- **`allowInsecureHTTP` removes the transport protection** for everything
  it covers. Package signatures still apply; configs, images and
  reports have none.
- **`message-url` may be http.** The config check accepts `http://` and
  `https://`, and the message is fetched without `allowInsecureHTTP`. A
  redirect from https down to http is refused. The text is shown just
  before the confirmation, so a message over http could be altered on
  the way. Use https (`pkg/config`, `cmd/slinstaller`).
- **Plain swap beside an encrypted root** is a warning, not a refusal.
- **Secrets in the log.** Masking covers crypt hashes, URL passwords and
  secret-named hook values. Anything else a hook prints, or a secret in
  a hook's command that the name check did not catch, is logged as it
  is. The diagnostics archive carries the log.
- **Hashes stay on disk.** `/root/slinstaller.yaml` holds the users'
  password hashes, 0600 and root only. Remove it if the system should
  not keep them.
- **Secure Boot is not used.** See [Boot chain](#boot-chain).
- **Not a sandbox.** The checks catch mistakes and malformed values. An
  operator who passes `--force-destructive` and `skipValidationAll`
  has asked for fewer of them.
