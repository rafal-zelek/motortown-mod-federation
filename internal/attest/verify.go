package attest

import (
	"crypto/x509"
	"encoding/asn1"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/fulcio/certificate"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

const (
	issuer         = "https://token.actions.githubusercontent.com"
	signerWorkflow = "https://github.com/rafal-zelek/motortown-mod-federation/.github/workflows/mod-release.yml"
	predicateType  = "https://slsa.dev/provenance/v1"
	githubHosted   = "github-hosted"
)

var (
	// signerIdentity requires a release tag. A tag can only name a commit that
	// the repository's owner put there, while a commit SHA may also come from a
	// fork, which GitHub serves under the same repository name.
	signerIdentity = regexp.MustCompile(`^https://github\.com/rafal-zelek/motortown-mod-federation/\.github/workflows/mod-release\.yml` +
		`@refs/tags/v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)` +
		`(?:-(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)(?:\.(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*))*)?$`)
	numericID = regexp.MustCompile(`^[1-9][0-9]*$`)
	commitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// Subject is what an attestation must be about.
type Subject struct {
	// Repository is the URL that the operator gave.
	Repository string
	// ManifestRepository is the repository named in the release manifest.
	ManifestRepository string
	// RepositoryID is the GitHub ID that Repository had when it was first
	// trusted, or empty. With it the ID decides, not the name: a renamed
	// repository is accepted, and another one under the old name is not.
	RepositoryID   string
	ManifestSHA256 string
	// PackageSHA256 lists the digests of the package ZIPs in the manifest.
	PackageSHA256 []string
}

// RepositoryChangedError means that the attestation is valid, but for another
// repository than the one that was first trusted.
type RepositoryChangedError struct {
	Repository, RepositoryID, WantID string
}

func (e *RepositoryChangedError) Error() string {
	return fmt.Sprintf("%s is another repository than the one trusted first (GitHub ID %s, expected %s)", e.Repository, e.RepositoryID, e.WantID)
}

// ErrRootUnavailable means that the attestation needs newer Sigstore keys, which
// could not be downloaded. It says nothing about the release.
var ErrRootUnavailable = errors.New("current Sigstore trusted root unavailable")

// Signer is the verified origin of a release, for the lock file.
type Signer struct {
	// Repository is the URL of the repository that ran the release workflow.
	Repository string
	// RepositoryID is GitHub's number of the source repository. It survives a
	// rename and differs if someone else takes over the old name.
	RepositoryID string
	// WorkflowRef is the release workflow with its tag.
	WorkflowRef string
	// WorkflowSHA is the commit of the release workflow.
	WorkflowSHA string
}

// Verify checks a Sigstore bundle against the trusted root and the policy. It
// uses no network.
func (t *TrustedRoot) Verify(bundleJSON []byte, subject Subject) (Signer, error) {
	if subject.RepositoryID == "" && !strings.EqualFold(subject.Repository, subject.ManifestRepository) {
		return Signer{}, fmt.Errorf("the release manifest names the repository %q, not %q", subject.ManifestRepository, subject.Repository)
	}
	if len(subject.PackageSHA256) == 0 {
		return Signer{}, errors.New("the release has no package to verify")
	}
	result, err := t.verifyBundle(bundleJSON, append([]string{subject.ManifestSHA256}, subject.PackageSHA256...)...)
	if err != nil {
		return Signer{}, err
	}
	signer, err := checkPolicy(result, subject.ManifestRepository)
	if err != nil {
		return Signer{}, err
	}
	if subject.RepositoryID != "" && signer.RepositoryID != subject.RepositoryID {
		return Signer{}, &RepositoryChangedError{signer.Repository, signer.RepositoryID, subject.RepositoryID}
	}
	return signer, nil
}

// verifyBundle checks everything except who signed: the certificate chain, its
// entry in a certificate log, the entry in a transparency log, a time observed
// by a trusted party, the signature, and that all digests are subjects.
func (t *TrustedRoot) verifyBundle(bundleJSON []byte, digests ...string) (*verify.VerificationResult, error) {
	var b bundle.Bundle
	if err := b.UnmarshalJSON(bundleJSON); err != nil {
		return nil, fmt.Errorf("invalid attestation: %w", err)
	}
	verifier, err := verify.NewVerifier(t.material,
		verify.WithSignedCertificateTimestamps(1), verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1))
	if err != nil {
		return nil, err
	}
	// checkPolicy decides on the identity, with errors that name the reason.
	result, err := verifier.Verify(&b, verify.NewPolicy(verify.WithoutArtifactUnsafe(), verify.WithoutIdentitiesUnsafe()))
	if err != nil {
		if fromPrivateRepository(&b) {
			return nil, errors.New("the attestation was made in a private repository; only releases of public repositories can be installed")
		}
		if unknown := t.unknownMaterial(&b); unknown != "" {
			return nil, t.unknownError(unknown)
		}
		return nil, fmt.Errorf("the attestation is not valid: %w", err)
	}
	if result.Statement == nil || result.Signature == nil || result.Signature.Certificate == nil {
		return nil, errors.New("the attestation has no signed statement or certificate")
	}
	for _, digest := range digests {
		if !hasSubject(result, digest) {
			return nil, fmt.Errorf("the attestation does not cover the file with SHA-256 %q; the file was changed or belongs to another release", digest)
		}
	}
	return result, nil
}

func hasSubject(result *verify.VerificationResult, digest string) bool {
	if raw, err := hex.DecodeString(digest); err != nil || len(raw) != 32 {
		return false
	}
	for _, subject := range result.Statement.GetSubject() {
		if strings.EqualFold(subject.GetDigest()["sha256"], digest) {
			return true
		}
	}
	return false
}

func checkPolicy(result *verify.VerificationResult, repository string) (Signer, error) {
	cert := result.Signature.Certificate
	if cert.Issuer != issuer {
		return Signer{}, fmt.Errorf("the attestation was not made by GitHub Actions but by %q", cert.Issuer)
	}
	if !signerIdentity.MatchString(cert.SubjectAlternativeName) {
		workflow, ref, _ := strings.Cut(cert.SubjectAlternativeName, "@")
		if workflow == signerWorkflow {
			return Signer{}, fmt.Errorf("the release workflow was called at %q; only a release tag of Federation, such as @v1.2.3, is accepted", ref)
		}
		return Signer{}, fmt.Errorf("the attestation was made by the workflow %q, not by the release workflow of Federation", cert.SubjectAlternativeName)
	}
	if err := checkSource(cert, repository); err != nil {
		return Signer{}, err
	}
	if result.Statement.GetPredicateType() != predicateType {
		return Signer{}, fmt.Errorf("the attestation has the type %q, not build provenance", result.Statement.GetPredicateType())
	}
	return Signer{
		Repository:   cert.SourceRepositoryURI,
		RepositoryID: cert.SourceRepositoryIdentifier,
		WorkflowRef:  strings.TrimPrefix(cert.SubjectAlternativeName, "https://github.com/"),
		WorkflowSHA:  cert.BuildSignerDigest,
	}, nil
}

// checkSource does not compare the source commit with the manifest: a final
// release that promotes a test release runs on a later commit.
func checkSource(cert *certificate.Summary, repository string) error {
	if cert.RunnerEnvironment != githubHosted {
		return fmt.Errorf("the release was made on a %q runner; only GitHub-hosted runners are accepted", cert.RunnerEnvironment)
	}
	if !strings.EqualFold(cert.SourceRepositoryURI, repository) {
		return fmt.Errorf("the attestation belongs to the repository %q, not %q", cert.SourceRepositoryURI, repository)
	}
	if !numericID.MatchString(cert.SourceRepositoryIdentifier) || !commitSHA.MatchString(cert.BuildSignerDigest) {
		return errors.New("the attestation lacks the repository ID or the workflow commit")
	}
	return nil
}

// fromPrivateRepository reports whether the Sigstore instance that GitHub runs
// for private repositories issued the certificate. It serves the error message
// only.
func fromPrivateRepository(b *bundle.Bundle) bool {
	content, err := b.VerificationContent()
	return err == nil && content.Certificate() != nil && slices.Contains(content.Certificate().Issuer.Organization, "GitHub, Inc.")
}

// unknownMaterial names the first signing material of the bundle that the root
// does not know, or returns an empty string if a failure has another reason.
func (t *TrustedRoot) unknownMaterial(b *bundle.Bundle) string {
	content, err := b.VerificationContent()
	if err != nil || content.Certificate() == nil {
		return ""
	}
	leaf := content.Certificate()
	known := false
	for _, ca := range t.material.FulcioCertificateAuthorities() {
		if _, err := ca.Verify(leaf, leaf.NotBefore); err == nil {
			known = true
		}
	}
	if !known {
		return fmt.Sprintf("the certificate authority %q", leaf.Issuer.String())
	}
	if ids := certificateLogs(leaf); len(ids) != 0 {
		known = false
		for _, id := range ids {
			known = known || t.material.CTLogs()[id] != nil
		}
		if !known {
			return "the certificate log " + ids[0]
		}
	}
	entries, err := b.TlogEntries()
	if err != nil || len(entries) == 0 {
		return ""
	}
	known, timed := false, false
	for _, entry := range entries {
		known = known || t.material.RekorLogs()[hex.EncodeToString([]byte(entry.LogKeyID()))] != nil
		timed = timed || entry.HasInclusionPromise()
	}
	if !known {
		return "the transparency log " + hex.EncodeToString([]byte(entries[0].LogKeyID()))
	}
	// Entries of newer logs carry no time of their own.
	if stamps, err := b.Timestamps(); err == nil && len(stamps) != 0 && !timed {
		if _, err := verify.VerifySignedTimestampWithThreshold(b, t.material, 1); err != nil {
			return "the timestamp authority"
		}
	}
	return ""
}

func (t *TrustedRoot) unknownError(unknown string) error {
	message := fmt.Sprintf("cannot verify the attestation: %s that signed it is unknown to ", unknown)
	switch {
	case t.override != "":
		message += fmt.Sprintf("the trusted root %s", t.override)
	case t.offline:
		message += fmt.Sprintf("the stored Sigstore trusted root, and offline mode does not refresh it. "+
			"Run the command once without --locked, with HTTPS access to %s, or pass --trusted-root PATH", t.host)
	case t.refreshErr != nil:
		message += fmt.Sprintf("the last known Sigstore trusted root, and the trusted root could not be refreshed from %s. "+
			"Allow HTTPS access to %s and retry, or pass --trusted-root PATH", t.host, t.host)
	default:
		message += "the current Sigstore trusted root"
	}
	if t.skipped != 0 {
		message += fmt.Sprintf(". This version cannot read %d entries of that root; a newer version may", t.skipped)
	}
	if t.refreshErr != nil {
		return &rootError{message, t.refreshErr}
	}
	return errors.New(message)
}

type rootError struct {
	message string
	cause   error
}

func (e *rootError) Error() string   { return e.message + ": " + e.cause.Error() }
func (e *rootError) Unwrap() []error { return []error{ErrRootUnavailable, e.cause} }

var sctExtension = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11129, 2, 4, 2}

// certificateLogs lists the IDs of the logs named in the certificate (RFC 6962,
// section 3.3). It serves error messages only; sigstore-go verifies the entries.
func certificateLogs(cert *x509.Certificate) []string {
	var ids []string
	for _, extension := range cert.Extensions {
		var list []byte
		if !extension.Id.Equal(sctExtension) {
			continue
		}
		if _, err := asn1.Unmarshal(extension.Value, &list); err != nil || len(list) < 2 {
			return nil
		}
		for list = list[2:]; len(list) > 2; {
			size := int(binary.BigEndian.Uint16(list))
			if size < 33 || len(list) < 2+size {
				return ids
			}
			ids = append(ids, hex.EncodeToString(list[3:35]))
			list = list[2+size:]
		}
	}
	return ids
}
