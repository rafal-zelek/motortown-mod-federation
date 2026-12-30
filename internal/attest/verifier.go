package attest

import (
	"context"
	"fmt"
)

// Verifier opens the trusted root when the first attestation needs it, and
// keeps it for the rest of the command.
type Verifier struct {
	roots Roots
	root  *TrustedRoot
}

func NewVerifier(roots Roots) *Verifier { return &Verifier{roots: roots} }

// Use sets how the next attestation finds its trusted root: the directory that
// keeps the last known one, if a newer one may be stored there, and if the
// network may be asked for one.
func (v *Verifier) Use(directory string, readOnly, offline bool) {
	v.roots.Dir, v.roots.ReadOnly, v.roots.Offline, v.root = directory, readOnly, offline, nil
}

// Verify is TrustedRoot.Verify with the root of this command.
func (v *Verifier) Verify(ctx context.Context, bundleJSON []byte, subject Subject) (Signer, error) {
	if err := v.open(ctx); err != nil {
		return Signer{}, err
	}
	return v.root.Verify(bundleJSON, subject)
}

func (v *Verifier) open(ctx context.Context) error {
	if v.root != nil {
		return nil
	}
	root, err := v.roots.Open(ctx)
	if err == nil {
		v.root = root
	}
	return err
}

// Warning is one line for the user if a refreshed root could not be stored, or
// empty.
func (v *Verifier) Warning() string {
	if v.root == nil || v.root.storeErr == nil {
		return ""
	}
	return fmt.Sprintf("could not keep the refreshed Sigstore trusted root for --locked: %v", v.root.storeErr)
}
