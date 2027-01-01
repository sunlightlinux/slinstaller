#!/usr/bin/python3 -I
"""Installs from a Sunlight live-minimal ISO in a VM and boots the result.

  tests/vm/run.py [--repo URL] [--swtpm CMD] SCENARIO ISO SLINSTALLER NEW_WORKDIR

Scenarios:
  twin  a btrfs install over the whole disk, then a second one with a
        bootloader id of its own beside it: the first is shrunk, its ESP
        kept. Each boots, and the first one's data is whole.
  lts   slinit: lts, with linux6.18 in place of the base system's kernel.
  tpm   an encrypted root with tpm2-unlock (needs swtpm). It boots with no
        question; with an empty TPM it asks for the passphrase, and boots.

Needs KVM, qemu-system-x86_64 and OVMF. Writes only under NEW_WORKDIR, and
touches no disk but the image it makes there. About two minutes a scenario beside a fast mirror.
Serial logs stay in NEW_WORKDIR; exits 0 when every check passed.
"""
import argparse
import os
import re
import shutil
import socket
import subprocess
import sys
import time

ap = argparse.ArgumentParser(usage=__doc__)
ap.add_argument("--repo", default="https://repo-default.ionutnechita.ro/current")
ap.add_argument("--swtpm", default="swtpm")
ap.add_argument("--ovmf", default="/usr/share/edk2/x64")
ap.add_argument("scenario", choices=["twin", "lts", "tpm"])
ap.add_argument("iso")
ap.add_argument("binary")
ap.add_argument("workdir")
a = ap.parse_args()
os.mkdir(a.workdir)
procs = []
buf = b""
PASSPHRASE = "a test passphrase"
# "demo", as in demo/vm.
HASH = "$6$VSGJJlJ4HsRjJiL0$iOD.YPsE3bTdnzcjVnRcTiskHk8Qi3H2s9H6.p.b7N9n/OTajSFtM1B1j46w5L6wZiLyAmxmyXTzILnIvhetM0"


def path(n):
    return os.path.join(a.workdir, n)


def say(*what):
    print(time.strftime("%H:%M:%S"), *what, flush=True)


def stop_all():
    for q in procs:
        if q.poll() is None:
            q.kill()
            q.wait()


def fail(msg):
    say("FAIL:", msg)
    print(buf[-3000:].decode(errors="replace"), flush=True)
    stop_all()
    sys.exit(1)


def config(host, layout):
    return layout + f"""
hostname: {host}
timezone: UTC
keyboard: us
language: en_US.UTF-8
swupdMirror: {a.repo}
allowInsecureHTTP: {"true" if a.repo.startswith("http://") else "false"}
users:
- login: demo
  password: "{HASH}"
  admin: true
post-install:
- chroot: true
  cmd: "echo 'demo ALL=(ALL) NOPASSWD: ALL' > /etc/sudoers.d/demo && chmod 0440 /etc/sudoers.d/demo"
"""


ONE = """
targetMedia:
- name: vda
  type: disk
  children:
  - { name: vda1, type: part, fstype: vfat, mountpoint: /boot, size: 1G }
  - { name: vda2, type: part, fstype: btrfs, mountpoint: / }
"""
TWO = """
reusePartitions: true
targetMedia:
- name: vda
  type: disk
  children:
  - { name: vda1, type: part, fstype: vfat, mountpoint: /boot/efi, preserve: true }
  - { name: vda2, type: part, fstype: btrfs, preserve: true, resize: 10G }
  - { name: vda3, type: part, fstype: ext4, mountpoint: /, create: true }
bootloader:
  id: Sunlight-test
"""
TPM = """
tpm2-unlock: true
kernel-arguments:
  add: [console=tty0, "console=ttyS0,115200"]
targetMedia:
- name: vda
  type: disk
  children:
  - { name: vda1, type: part, fstype: vfat, mountpoint: /boot, size: 1G }
  - { name: vda2, type: crypt, fstype: ext4, mountpoint: / }
"""

LTS = ONE + """
slinit: lts
kernel: linux6.18
kernel-remove: [linux-next-full]
"""

# The installer comes on a second disk: read through fw_cfg, its megabytes
# take the guest an hour.
SETUP = f"""
cd /tmp; F=/sys/firmware/qemu_fw_cfg/by_name/opt/ivm
head -c {os.path.getsize(a.binary)} /dev/vdb > si; chmod +x si
inst() {{ echo "installing $1"; cat $F/$1/raw > $1.yaml
  echo /dev/vda | ./si --apply --extra-repo {a.repo} $2 $1.yaml > $1.log 2>&1; r=$?
  grep -i warning $1.log; tail -5 $1.log; echo "IVM-RC $1 $r"; [ $r = 0 ] || {{ tail -40 $1.log; echo IVM-INSTALL=failed; exit 1; }}; }}
"""
INSTALL = {
    "twin": SETUP + """
inst one
mkdir -p m; mount /dev/vda2 m; head -c 300M /dev/urandom > m/root/payload; (cd m/root; sha256sum payload > payload.sum); umount m
inst two
lsblk -o NAME,SIZE,FSTYPE /dev/vda; efibootmgr; sync; echo IVM-INSTALL=ok
""",
    "lts": SETUP + "inst one; sync; echo IVM-INSTALL=ok\n",
    "tpm": SETUP + f"""
printf '%s' '{PASSPHRASE}' > pass
inst one '--crypt-file pass'
cryptsetup luksDump /dev/vda2 | grep -E 'Keyslots|Tokens|clevis|^  [0-9]: '; sync; echo IVM-INSTALL=ok
""",
}
CHECK = r"""
ck() { if [ "$2" = "$3" ]; then echo "IVM ok: $1 ($2)"; else echo "IVM BAD: $1: got '$2', want '$3'"; fi; }
ck "PID 1" "$(readlink /proc/1/exe)" /usr/bin/slinit
ck "filesystem errors" "$(dmesg | grep -iE 'btrfs|ext4' | grep -ciE 'error|corrupt')" 0
E=/boot; [ -d /boot/efi/EFI ] && E=/boot/efi; ls $E/EFI; efibootmgr
case "$(hostname)" in
two)
  ck "both loaders" "$(ls $E/EFI/Sunlight/grubx64.efi $E/EFI/Sunlight-test/grubx64.efi | wc -l)" 2
  n=$(efibootmgr | sed -n 's/^Boot\([0-9A-F]*\)\*\{0,1\} Sunlight[[:space:]].*/\1/p' | head -1)
  ck "the first system's entry" "$([ -n "$n" ] && echo there)" there
  efibootmgr --bootnext "$n" | grep BootNext;;
one)
  ck "root" "$(findmnt -no SOURCE,FSTYPE / | tr -s ' ')" "/dev/vda2 btrfs"
  ck "its partition, MiB" "$(($(blockdev --getsize64 /dev/vda2) >> 20))" 10240
  ck "data after the shrink" "$(cd /root; sha256sum -c payload.sum 2>&1)" "payload: OK";;
lts)
  ck "kernels" "$(ls /usr/lib/modules | cut -d. -f1,2 | tr '\n' ' ')" "6.18 "
  ck "running kernel" "$(uname -r | cut -d. -f1,2)" 6.18
  ck "slinit" "$(slinit --version | grep -oE '4\.0\.[0-9]+' | head -1 | cut -d. -f1,2)" 4.0
  ck "services not up" "$(slinitctl --system list | grep -vE '\{\+\}|\[\+\]' | tr '\n' ' ')" ""
  ck "sshd" "$(pgrep -x sshd >/dev/null && echo up)" up
  ck "an update keeps the kernel out" "$(xbps-install -Sun 2>&1 | grep -c linux-next-full)" 0;;
crypt)
  ck "root" "$(lsblk -no TYPE "$(findmnt -no SOURCE /)" | head -1)" crypt
  ck "no keyfile in the initramfs" "$(lsinitrd /boot/initramfs-$(uname -r).img | grep -c cryptkeys)" 0;;
esac
echo IVM-CHECK=done
"""


def write(name, text):
    with open(path(name), "w") as f:
        f.write(text)


def start_tpm(state):
    os.makedirs(path(state), exist_ok=True)  # there already: the same TPM again
    sock = path(state + ".sock")
    if os.path.exists(sock):
        os.remove(sock)
    procs.append(subprocess.Popen(a.swtpm.split() + [
        "socket", "--tpm2", "--terminate", "--tpmstate", "dir=" + path(state),
        "--ctrl", "type=unixio,path=" + sock], stdout=open(path(state + ".log"), "w"), stderr=subprocess.STDOUT))
    for _ in range(50):
        if os.path.exists(sock):
            return sock
        time.sleep(0.1)
    fail("swtpm did not start")


def qemu(name, tpm=None, files=(), extra=()):
    """Boots the VM; tpm names a TPM's state: a new one is an empty TPM."""
    global buf
    buf = b""
    sock = path(name + ".sock")
    cmd = ["qemu-system-x86_64", "-enable-kvm", "-cpu", "host", "-m", "3072", "-smp", "4", "-machine", "q35",
           "-drive", f"if=pflash,format=raw,readonly=on,file={a.ovmf}/OVMF_CODE.4m.fd",
           "-drive", f"if=pflash,format=raw,file={path('vars.fd')}",
           "-drive", f"file={path('disk.raw')},format=raw,if=virtio",
           "-display", "none", "-vga", "std", "-monitor", "none",
           "-chardev", f"socket,id=s0,path={sock},server=on,wait=off,logfile={path(name + '.log')}",
           "-serial", "chardev:s0", "-nic", "user,model=virtio-net-pci", *extra]
    for f in files:
        cmd += ["-fw_cfg", f"name=opt/ivm/{f},file={path(f)}"]
    if tpm:
        cmd += ["-chardev", f"socket,id=tpm,path={start_tpm(tpm)}", "-tpmdev", "emulator,id=t0,chardev=tpm",
                "-device", "tpm-crb,tpmdev=t0"]
    vm = subprocess.Popen(cmd, stdout=open(path(name + ".qemu"), "w"), stderr=subprocess.STDOUT)
    procs.append(vm)
    for _ in range(100):
        s = socket.socket(socket.AF_UNIX)
        try:
            s.connect(sock)
            s.settimeout(1)
            return vm, s
        except OSError:
            s.close()
            time.sleep(0.1)
    fail("no serial socket: " + open(path(name + ".qemu")).read())


def expect(m, pat, timeout, what, never=None):
    """Waits for the regexp and drops what came up to it; never is one that
    must not come first."""
    global buf
    vm, s = m
    end = time.time() + timeout
    while True:
        found = re.search(pat, buf)
        if never and re.search(never, buf[:found.start()] if found else buf):
            fail(f"{never!r} while waiting for {what}")
        if found:
            buf = buf[found.end():]
            return found
        if time.time() > end or vm.poll() is not None:
            fail("waiting for " + what)
        try:
            buf += s.recv(65536)
        except socket.timeout:
            pass


def send(m, text):
    for ch in text:
        m[1].send(ch.encode())
        time.sleep(0.02)


def powered_off(m):
    end = time.time() + 120
    while m[0].poll() is None:
        if time.time() > end:
            fail("the machine did not power off")
        try:
            m[1].recv(65536)
        except socket.timeout:
            pass
    m[1].close()


bad = 0


def login_and_check(m, host, then, never=None):
    global bad
    expect(m, host.encode() + rb" login: ", 240, f"the login prompt of {host}", never)
    say("login prompt of", host)
    send(m, "demo\r")
    expect(m, rb"[Pp]assword: ?", 30, "the password prompt")
    send(m, "demo\r")
    expect(m, rb"[$] ", 60, "the shell")
    send(m, "sudo -n sh -c 'modprobe qemu_fw_cfg; sh /sys/firmware/qemu_fw_cfg/by_name/opt/ivm/check.sh/raw'\r")
    found = expect(m, rb"(?s).*IVM-CHECK=done\r", 150, "the checks")
    out = found[0].decode(errors="replace").replace("\r", "")
    print(out, flush=True)
    bad += out.count("IVM BAD") + (out.count("IVM ok") < 4)
    expect(m, rb"[$] ", 30, "the prompt")
    send(m, f"sudo -n {then}\r")


PASSPHRASE_PROMPT = rb"(?i)(passphrase|password)[^\r\n]*(luks|vda2|cryptroot|/dev/)"
write("install.sh", INSTALL[a.scenario])
write("check.sh", CHECK)
write("one", {"twin": config("one", ONE), "lts": config("lts", LTS), "tpm": config("crypt", TPM)}[a.scenario])
write("two", config("two", TWO))
shutil.copy(a.ovmf + "/OVMF_VARS.4m.fd", path("vars.fd"))
with open(path("disk.raw"), "wb") as f:
    f.truncate(24 << 30)
shutil.copy(a.binary, path("binary.raw"))
with open(path("binary.raw"), "r+b") as f:
    f.truncate((os.path.getsize(a.binary) + (1 << 20)) >> 20 << 20)

tpm = "tpm-own" if a.scenario == "tpm" else None
m = qemu("install", tpm, ["one", "two", "install.sh"], [
    "-drive", f"file={path('binary.raw')},format=raw,if=virtio,readonly=on", "-cdrom", a.iso, "-boot", "order=d"])
expect(m, rb"will be executed automatically", 90, "the GRUB menu")
send(m, "\x0e\x0e\x0e")  # the live shell on the serial console
time.sleep(0.5)
send(m, "\r")
expect(m, rb"\x1b\]3008;start=[^\x07\x1b]*;user=root;[^\x07\x1b]*type=session", 240, "the live shell")
expect(m, rb"[#$] ", 60, "the live prompt")
send(m, "modprobe qemu_fw_cfg; sh /sys/firmware/qemu_fw_cfg/by_name/opt/ivm/install.sh/raw\r")
say("installing")
done = expect(m, rb"(?s).*IVM-INSTALL=(\w+)\r", 2400, "the install to end")
print(done[0].decode(errors="replace").replace("\r", "")[-5000:], flush=True)
if done[1] != b"ok":
    fail("slinstaller failed")
say("installed")
send(m, "\rpoweroff\r")
powered_off(m)

if a.scenario == "twin":
    m = qemu("disk", None, ["check.sh"])
    login_and_check(m, "two", "reboot")
    login_and_check(m, "one", "poweroff")
    powered_off(m)
elif a.scenario == "lts":
    m = qemu("disk", None, ["check.sh"])
    login_and_check(m, "lts", "poweroff")
    powered_off(m)
else:
    m = qemu("same-tpm", "tpm-own", ["check.sh"])
    login_and_check(m, "crypt", "poweroff", never=PASSPHRASE_PROMPT)
    powered_off(m)
    say("unlocked by the TPM")
    m = qemu("empty-tpm", "tpm-empty", ["check.sh"])
    expect(m, PASSPHRASE_PROMPT, 180, "the passphrase prompt")
    say("an empty TPM: asked for the passphrase")
    time.sleep(8)  # clevis gives up on the first prompt with an empty answer
    send(m, PASSPHRASE + "\r")
    login_and_check(m, "crypt", "poweroff")
    powered_off(m)
stop_all()
os.remove(path("disk.raw"))
say("RESULT:", "all checks passed" if not bad else f"{bad} problem(s)")
sys.exit(1 if bad else 0)
