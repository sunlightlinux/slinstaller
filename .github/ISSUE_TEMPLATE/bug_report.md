---
name: Bug Report
about: Report a bug in slinstaller
title: "[BUG] "
labels: bug
assignees: ''
---

## Description

A clear description of the bug.

## Steps to Reproduce

1. ...
2. ...
3. ...

## Expected Behavior

What you expected to happen.

## Actual Behavior

What actually happened.

## Environment

- slinstaller version / commit: (`slinstaller --version`)
- Front-end: full-screen installer / `--text` prompt flow / `--apply` with a config
- Edition: minimal-server / server / kde-minimal
- Firmware mode: UEFI (Sunlight Linux is UEFI-only)
- Tested in: QEMU + OVMF / real hardware
- Target disk layout: (e.g. GPT, ESP + ext4 root; encryption yes/no)
- Installed from: (live medium / build)

## Logs

A failed install prints where it saved a diagnostics archive
(`/tmp/slinstaller-diagnostics-<date>-<time>.tar.gz`): the error, the
log, the disks and the config. Password hashes, URL passwords, the
`env` values whose names look secret and `write-files` contents are
removed from that config, but hook commands are kept as written — check
them before attaching.
The full log is `/tmp/slinstaller.log` on the live system.

```
Paste relevant installer output here — REMOVE any passphrases or secrets.
```

## Additional Context

Any other information that might help diagnose the issue.
