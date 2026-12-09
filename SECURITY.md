# Security Policy

## Scope

slinstaller is the Sunlight Linux system installer. It runs with **root privileges** on the installation medium and performs **destructive, irreversible operations** — partitioning, formatting, and writing the bootloader to the target disk. Security-relevant areas include:

- **Disk / partition selection** — writing to the wrong device destroys data.
- **Filesystem creation and mounting** — path traversal, mount-option injection.
- **Files written into the target** — an image or a reused root whose links point out of it, onto the live system.
- **Config values that reach a command** — disk, package and env names, kernel arguments, fstab and crypttab fields.
- **Bootloader / EFI manipulation** — `efibootmgr`, ESP contents, boot entries.
- **Package download and verification** — mirror integrity and signature checking.
- **Credential handling during install** — root password, user accounts, disk-encryption passphrases.
- **Network mirror selection** — HTTPS, trust decisions.

What slinstaller trusts, what it checks and what it does with secrets is described in [doc/security.md](doc/security.md).

## Supported versions

There is no list of supported versions yet: every release is cut from
`main`, and a fix ships in the next one ([STABILITY.md](STABILITY.md)).
Report against the latest release, or say which one you ran
(`slinstaller --version`).

## Reporting a Vulnerability

If you discover a security vulnerability in slinstaller, please report it responsibly.

**Do NOT open a public GitHub issue for security vulnerabilities.**

Instead, please send an email to: ionut_n2001@yahoo.com

Include:
- Description of the vulnerability
- Steps to reproduce
- Potential impact
- Suggested fix (if any)

You should receive a response within 48 hours. We will work with you to understand the issue and coordinate a fix before any public disclosure.

## Reporting tips

- Never paste passphrases, private keys, or other secrets from an install log into a report.
- The diagnostics archive a failed install leaves in `/tmp` removes from its copy of the config the password hashes, the passwords in URLs, `env` values whose names look secret and the contents of `write-files`; the install log in it and the hook commands are as they were. Read them before attaching the archive.
- Note the firmware mode (Sunlight Linux is UEFI-only), the target disk layout, and whether disk encryption was in use.
