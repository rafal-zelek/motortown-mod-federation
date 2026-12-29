package attest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testRepository = "https://github.com/acme/game-mod"

func testSubject() Subject {
	return Subject{
		Repository: testRepository, ManifestRepository: "https://github.com/acme/Game-Mod",
		ManifestSHA256: sha256Hex([]byte("manifest")), PackageSHA256: sha256Hex([]byte("package")),
	}
}

func (s *testSigstore) open(t *testing.T) *TrustedRoot {
	t.Helper()
	trusted, err := Roots{Offline: true, embedded: &snapshot{data: s.trustedRoot(), version: 1}}.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return trusted
}

func wantError(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted; want an error with %q", parts)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("error %q lacks %q", err, part)
		}
	}
}

func TestVerifyPolicy(t *testing.T) {
	sigstore := newTestSigstore(t, "sigstore")
	trusted := sigstore.open(t)
	base := testSubject()
	workflow := func(value string) func(*claims, *Subject) {
		return func(c *claims, _ *Subject) { c.workflow = value }
	}
	for _, test := range []struct {
		name   string
		change func(*claims, *Subject)
		want   string // empty: accepted
	}{
		{"release tag", func(*claims, *Subject) {}, ""},
		{"prerelease tag", workflow(signerWorkflow + "@refs/tags/v0.1.0-rc.4"), ""},
		{"branch", workflow(signerWorkflow + "@refs/heads/main"), `called at "refs/heads/main"`},
		{"branch named like a tag", workflow(signerWorkflow + "@refs/heads/v1.2.3"), "only a release tag"},
		{"commit", workflow(signerWorkflow + "@0123456789abcdef0123456789abcdef01234567"), "only a release tag"},
		{"tag that is no version", workflow(signerWorkflow + "@refs/tags/latest"), "only a release tag"},
		{"moving major tag", workflow(signerWorkflow + "@refs/tags/v1"), "only a release tag"},
		{"text after the version", workflow(signerWorkflow + "@refs/tags/v1.2.3/x"), "only a release tag"},
		{"other workflow of Federation", workflow(strings.Replace(signerWorkflow, "mod-release", "ci", 1) + "@refs/tags/v1.2.3"), "not by the release workflow"},
		{"workflow of another repository", workflow("https://github.com/evil/motortown-mod-federation/.github/workflows/mod-release.yml@refs/tags/v1.2.3"), "not by the release workflow"},
		{"look-alike host", workflow("https://githubxcom/rafal-zelek/motortown-mod-federation/.github/workflows/mod-release.yml@refs/tags/v1.2.3"), "not by the release workflow"},
		{"author's own workflow", workflow("https://github.com/Acme/Game-Mod/.github/workflows/release.yml@refs/tags/v1.2.3"), "not by the release workflow"},
		{"other issuer", func(c *claims, _ *Subject) { c.issuer = "https://accounts.google.com" }, "not made by GitHub Actions"},
		{"self-hosted runner", func(c *claims, _ *Subject) { c.runner = "self-hosted" }, "only GitHub-hosted"},
		{"signed for another repository", func(c *claims, _ *Subject) { c.repository = "https://github.com/evil/game-mod" }, `belongs to the repository "https://github.com/evil/game-mod"`},
		{"manifest of another repository", func(_ *claims, s *Subject) { s.ManifestRepository = "https://github.com/evil/game-mod" }, "the release manifest names the repository"},
		{"operator asked for another repository", func(_ *claims, s *Subject) {
			s.Repository, s.ManifestRepository = "https://github.com/acme/other", "https://github.com/acme/other"
		}, "belongs to the repository"},
		{"no repository ID", func(c *claims, _ *Subject) { c.repositoryID = "" }, "lacks the repository ID"},
		{"other predicate", func(c *claims, _ *Subject) { c.predicate = "https://spdx.dev/Document" }, "not build provenance"},
		{"changed manifest", func(_ *claims, s *Subject) { s.ManifestSHA256 = sha256Hex([]byte("manifesT")) }, "does not cover the file"},
		{"changed package", func(_ *claims, s *Subject) { s.PackageSHA256 = sha256Hex([]byte("packagE")) }, "does not cover the file"},
		{"no package digest", func(_ *claims, s *Subject) { s.PackageSHA256 = "" }, "does not cover the file"},
		{"no transparency log entry", func(c *claims, _ *Subject) { c.noLogEntry = true }, "the attestation is not valid"},
		{"no certificate log entry", func(c *claims, _ *Subject) { c.noCertificateLog = true }, "certificate timestamp"},
	} {
		t.Run(test.name, func(t *testing.T) {
			subject := base
			c := goodClaims(base.ManifestSHA256, base.PackageSHA256)
			test.change(&c, &subject)
			signer, err := trusted.Verify(sigstore.attest(c), subject)
			if test.want != "" {
				wantError(t, err, test.want)
				if signer != (Signer{}) {
					t.Fatalf("a rejected attestation returned %+v", signer)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := Signer{RepositoryID: "804070735", WorkflowRef: strings.TrimPrefix(c.workflow, "https://github.com/"), WorkflowSHA: c.workflowSHA}
			if signer != want {
				t.Fatalf("signer %+v, want %+v", signer, want)
			}
		})
	}
}

func TestVerifyRejectsChangedBundle(t *testing.T) {
	sigstore := newTestSigstore(t, "sigstore")
	trusted := sigstore.open(t)
	subject := testSubject()
	bundle := string(sigstore.attest(goodClaims(subject.ManifestSHA256, subject.PackageSHA256)))
	other := string(sigstore.attest(goodClaims(sha256Hex([]byte("other")))))
	// Another signed payload under this signature.
	payload := func(bundle string) string {
		_, rest, _ := strings.Cut(bundle, `"payload":"`)
		value, _, _ := strings.Cut(rest, `"`)
		return value
	}
	_, err := trusted.Verify([]byte(strings.Replace(bundle, payload(bundle), payload(other), 1)), subject)
	wantError(t, err, "the attestation is not valid")
	for _, broken := range []string{"", "{}", "null", bundle[:len(bundle)/2]} {
		if _, err := trusted.Verify([]byte(broken), subject); err == nil {
			t.Fatalf("accepted the bundle %.20q", broken)
		}
	}
}

// The bundle was made by actions/attest in the public repository
// malancas/attest-demo through a reusable workflow that was called by commit. It
// comes from the test data of the GitHub CLI (github.com/cli/cli, MIT).
func TestVerifyRealGitHubBundle(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "github-reusable-workflow.sigstore.json"))
	if err != nil {
		t.Fatal(err)
	}
	trusted, err := Roots{Dir: t.TempDir(), Offline: true}.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const digest = "49a3aa6075e0f49f82843e74b5baa614ad2a588e6675612bf108a0a008c5ac25"
	const repository = "https://github.com/malancas/attest-demo"
	result, err := trusted.verifyBundle(data, digest)
	if err != nil {
		t.Fatal(err)
	}
	cert := result.Signature.Certificate
	if err := checkSource(cert, repository); err != nil {
		t.Fatal(err)
	}
	if cert.Issuer != issuer || cert.SourceRepositoryIdentifier != "804070735" || result.Statement.GetPredicateType() != predicateType ||
		cert.SubjectAlternativeName != "https://github.com/github/artifact-attestations-workflows/.github/workflows/attest.yml@09b495c3f12c7881b3cc17209a327792065c1a1d" {
		t.Fatalf("unexpected identity %+v", cert)
	}
	_, err = trusted.Verify(data, Subject{Repository: repository, ManifestRepository: repository, ManifestSHA256: digest, PackageSHA256: digest})
	wantError(t, err, "not by the release workflow of Federation")
	_, err = trusted.verifyBundle(data, strings.Replace(digest, "49", "48", 1))
	wantError(t, err, "does not cover the file")
}
