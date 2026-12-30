package attest

import (
	"context"
	"errors"
	"fmt"
	"regexp"
)

// Origin is the workflow run that must have attested a file.
type Origin struct {
	// RepositoryID and OwnerID are GitHub's numbers of the repository and of
	// its owner. They survive a rename; a new repository under the old name has
	// others.
	RepositoryID, OwnerID string
	// Workflow is the path of the workflow in that same repository, such as
	// ".github/workflows/publish.yml".
	Workflow string
	// Ref is the exact Git ref that the workflow ran at, such as
	// "refs/tags/v1.2.3".
	Ref string
}

var workflowPath = regexp.MustCompile(`^\.github/workflows/[A-Za-z0-9_-][A-Za-z0-9._-]*\.ya?ml$`)

// VerifyFile checks that a workflow of the origin itself, not a reusable one of
// another repository, attested the file with this SHA-256. It uses no network.
func (t *TrustedRoot) VerifyFile(bundleJSON []byte, sha256 string, origin Origin) error {
	if !numericID.MatchString(origin.RepositoryID) || !numericID.MatchString(origin.OwnerID) ||
		!workflowPath.MatchString(origin.Workflow) || origin.Ref == "" {
		return errors.New("the expected origin of the attestation is incomplete")
	}
	result, err := t.verifyBundle(bundleJSON, sha256)
	if err != nil {
		return err
	}
	cert := result.Signature.Certificate
	if cert.Issuer != issuer {
		return fmt.Errorf("the attestation was not made by GitHub Actions but by %q", cert.Issuer)
	}
	if err := checkSource(cert, cert.SourceRepositoryURI); err != nil {
		return err
	}
	if cert.SourceRepositoryIdentifier != origin.RepositoryID || cert.SourceRepositoryOwnerIdentifier != origin.OwnerID {
		return fmt.Errorf("the attestation belongs to the repository %q (GitHub ID %s, owner %s), not to %s of owner %s", cert.SourceRepositoryURI,
			cert.SourceRepositoryIdentifier, cert.SourceRepositoryOwnerIdentifier, origin.RepositoryID, origin.OwnerID)
	}
	if want := cert.SourceRepositoryURI + "/" + origin.Workflow + "@" + origin.Ref; cert.SubjectAlternativeName != want {
		return fmt.Errorf("the attestation was made by the workflow %q, not by %q", cert.SubjectAlternativeName, want)
	}
	if result.Statement.GetPredicateType() != predicateType {
		return fmt.Errorf("the attestation has the type %q, not build provenance", result.Statement.GetPredicateType())
	}
	return nil
}

// VerifyFile is TrustedRoot.VerifyFile with the root of this command.
func (v *Verifier) VerifyFile(ctx context.Context, bundleJSON []byte, sha256 string, origin Origin) error {
	if err := v.open(ctx); err != nil {
		return err
	}
	return v.root.VerifyFile(bundleJSON, sha256, origin)
}
