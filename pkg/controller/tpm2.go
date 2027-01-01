package controller

import (
	"github.com/sunlightlinux/slinstaller/pkg/luks"
	"github.com/sunlightlinux/slinstaller/pkg/storage"
)

// defaultPCRs is what the key is bound to when the config does not say: the
// state of Secure Boot, which does not change with a kernel or GRUB update.
const defaultPCRs = "7"

// bindTPM2 has the TPM unlock the volumes the initramfs opens, for
// tpm2-unlock: a key slot of clevis's on each, and its dracut module in the
// initramfs the stage builds next. The other encrypted volumes are opened
// with the keyfile on the root, as without it.
func (in *installer) bindTPM2() error {
	if !in.cfg.TPM2Unlock {
		return nil
	}
	pcrs := in.cfg.TPM2PCRs
	if pcrs == "" {
		pcrs = defaultPCRs
	}
	for _, p := range in.plan.Parts {
		// Resumed, the first attempt may have bound it: once is enough.
		if !p.Encrypted || !in.isRootCrypt(p) || luks.BoundToTPM2(in.opts.Root, p.Device) {
			continue
		}
		if err := luks.BindTPM2(in.opts.Root, p.Device, pcrs, in.opts.Passphrase, in.output()); err != nil {
			return err
		}
	}
	return in.forceDracutModule("clevis-pin-tpm2")
}

// CheckTPM2Layout says why tpm2-unlock cannot do anything for the plan, or "".
func CheckTPM2Layout(pl *storage.Plan) string {
	in := &installer{plan: pl}
	root := false
	for _, p := range pl.Parts {
		root = root || p.Encrypted && in.isRootCrypt(p)
	}
	switch {
	case !root:
		return "the root is not encrypted"
	case in.bootOnEncrypted():
		return "/boot is encrypted, and GRUB, which opens it, cannot use the TPM; give /boot a partition of its own that is not"
	}
	return ""
}
