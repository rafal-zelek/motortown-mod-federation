package client

import (
	"context"
	"errors"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
)

// AssetOrigin is the workflow run that must have attested a file. All fields
// are required and compared exactly.
type AssetOrigin struct {
	// RepositoryID and OwnerID are GitHub's numbers, which survive a rename.
	RepositoryID, OwnerID string
	// Workflow is a file of that repository: ".github/workflows/publish.yml".
	Workflow string
	// Ref is what the workflow ran at: "refs/tags/v1.2.3".
	Ref string
}

// VerifyAsset checks that GitHub attested the file with this SHA-256 (hex) for
// the origin. It is for files that are not mods, such as the program itself.
// bundle is what actions/attest writes to bundle-path.
//
// It refreshes the Sigstore trusted root and keeps it in dir. Without a network
// the last known root decides. The errors are of type *Error:
// KindAttestationInvalid, KindOffline if the attestation needs newer Sigstore
// keys that could not be downloaded, or KindCanceled.
func VerifyAsset(ctx context.Context, dir string, bundle []byte, sha256 string, origin AssetOrigin) error {
	return verifyAsset(ctx, attest.Roots{Dir: dir}, bundle, sha256, origin)
}

func verifyAsset(ctx context.Context, roots attest.Roots, bundle []byte, sha256 string, origin AssetOrigin) error {
	err := attest.NewVerifier(roots).VerifyFile(ctx, bundle, sha256, attest.Origin(origin))
	if err == nil {
		return nil
	}
	if canceled := canceled(ctx); canceled != nil {
		return canceled
	}
	if errors.Is(err, attest.ErrRootUnavailable) {
		return &Error{Kind: KindOffline, Host: "tuf-repo-cdn.sigstore.dev", Err: err}
	}
	return &Error{Kind: KindAttestationInvalid, Err: err}
}
