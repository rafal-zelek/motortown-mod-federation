package attest

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
)

const testRepository = "https://github.com/acme/game-mod"

func testSubject() Subject {
	return Subject{
		Repository: testRepository, ManifestRepository: "https://github.com/acme/Game-Mod",
		ManifestSHA256: sha256Hex([]byte("manifest")), PackageSHA256: []string{sha256Hex([]byte("package"))},
	}
}

// goodClaims are those of a release that covers the subject.
func goodClaims(subject Subject) attesttest.Claims {
	return attesttest.Good("https://github.com/Acme/Game-Mod", append([]string{subject.ManifestSHA256}, subject.PackageSHA256...)...)
}

func openRoot(t *testing.T, s *attesttest.Sigstore) *TrustedRoot {
	t.Helper()
	trusted, err := Roots{Offline: true, Source: &Source{Embedded: s.TrustedRoot(), Version: 1}}.Open(t.Context())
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
	sigstore := attesttest.New(t, "sigstore")
	trusted := openRoot(t, sigstore)
	base := testSubject()
	workflow := func(value string) func(*attesttest.Claims, *Subject) {
		return func(c *attesttest.Claims, _ *Subject) { c.Workflow = value }
	}
	for _, test := range []struct {
		name   string
		change func(*attesttest.Claims, *Subject)
		want   string // empty: accepted
	}{
		{"release tag", func(*attesttest.Claims, *Subject) {}, ""},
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
		{"other issuer", func(c *attesttest.Claims, _ *Subject) { c.Issuer = "https://accounts.google.com" }, "not made by GitHub Actions"},
		{"self-hosted runner", func(c *attesttest.Claims, _ *Subject) { c.Runner = "self-hosted" }, "only GitHub-hosted"},
		{"signed for another repository", func(c *attesttest.Claims, _ *Subject) { c.Repository = "https://github.com/evil/game-mod" }, `belongs to the repository "https://github.com/evil/game-mod"`},
		{"manifest of another repository", func(_ *attesttest.Claims, s *Subject) { s.ManifestRepository = "https://github.com/evil/game-mod" }, "the release manifest names the repository"},
		{"operator asked for another repository", func(_ *attesttest.Claims, s *Subject) {
			s.Repository, s.ManifestRepository = "https://github.com/acme/other", "https://github.com/acme/other"
		}, "belongs to the repository"},
		{"no repository ID", func(c *attesttest.Claims, _ *Subject) { c.RepositoryID = "" }, "lacks the repository ID"},
		{"other predicate", func(c *attesttest.Claims, _ *Subject) { c.Predicate = "https://spdx.dev/Document" }, "not build provenance"},
		{"changed manifest", func(_ *attesttest.Claims, s *Subject) { s.ManifestSHA256 = sha256Hex([]byte("manifesT")) }, "does not cover the file"},
		{"changed package", func(_ *attesttest.Claims, s *Subject) { s.PackageSHA256 = []string{sha256Hex([]byte("packagE"))} }, "does not cover the file"},
		{"no package digest", func(_ *attesttest.Claims, s *Subject) { s.PackageSHA256 = nil }, "no package to verify"},
		{"second package not covered", func(_ *attesttest.Claims, s *Subject) {
			s.PackageSHA256 = append(slices.Clone(s.PackageSHA256), sha256Hex([]byte("second")))
		}, "does not cover the file"},
		{"no transparency log entry", func(c *attesttest.Claims, _ *Subject) { c.NoLogEntry = true }, "the attestation is not valid"},
		{"no certificate log entry", func(c *attesttest.Claims, _ *Subject) { c.NoCertificateLog = true }, "certificate timestamp"},
	} {
		t.Run(test.name, func(t *testing.T) {
			subject := base
			c := goodClaims(base)
			test.change(&c, &subject)
			signer, err := trusted.Verify(sigstore.Attest(c), subject)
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
			want := Signer{Repository: "https://github.com/Acme/Game-Mod", RepositoryID: attesttest.RepositoryID, WorkflowRef: strings.TrimPrefix(c.Workflow, "https://github.com/"), WorkflowSHA: c.WorkflowSHA}
			if signer != want {
				t.Fatalf("signer %+v, want %+v", signer, want)
			}
		})
	}
}

func TestVerifyRejectsChangedBundle(t *testing.T) {
	sigstore := attesttest.New(t, "sigstore")
	trusted := openRoot(t, sigstore)
	subject := testSubject()
	bundle := string(sigstore.Attest(goodClaims(subject)))
	other := string(sigstore.Attest(attesttest.Good(testRepository, sha256Hex([]byte("other")))))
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
	_, err = trusted.Verify(data, Subject{Repository: repository, ManifestRepository: repository, ManifestSHA256: digest, PackageSHA256: []string{digest}})
	wantError(t, err, "not by the release workflow of Federation")
	_, err = trusted.verifyBundle(data, strings.Replace(digest, "49", "48", 1))
	wantError(t, err, "does not cover the file")
}

// The first release that was made with the release workflow of Federation:
// rafal-zelek/motortown-companion v0.1.0-rc.3. Nothing about it is relaxed.
func TestVerifyRealFederationRelease(t *testing.T) {
	directory := filepath.Join("testdata", "companion-v0.1.0-rc.3")
	manifestBytes, err := os.ReadFile(filepath.Join(directory, "release-manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := os.ReadFile(filepath.Join(directory, "release-manifest.sigstore.json"))
	if err != nil {
		t.Fatal(err)
	}
	trusted, err := Roots{Dir: t.TempDir(), Offline: true}.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	const repository = "https://github.com/rafal-zelek/motortown-companion"
	const archive = "8a7fe09e4cea10d437f567805ce84e810e114bf64729c637ece14152e86d192f"
	subject := Subject{Repository: repository, ManifestRepository: repository, ManifestSHA256: sha256Hex(manifestBytes), PackageSHA256: []string{archive}}
	signer, err := trusted.Verify(bundle, subject)
	if err != nil {
		t.Fatal(err)
	}
	want := Signer{
		Repository: repository, RepositoryID: "1508953090",
		WorkflowRef: "rafal-zelek/motortown-mod-federation/.github/workflows/mod-release.yml@refs/tags/v0.0.1-rc.6",
		WorkflowSHA: "f0b8969c84c5ec43a6dfc3123ced63b3fbd9c1ca",
	}
	if signer != want {
		t.Fatalf("signer %+v, want %+v", signer, want)
	}
	for _, change := range []func(*Subject){
		func(s *Subject) { s.PackageSHA256 = []string{strings.Replace(archive, "8a", "8b", 1)} },
		func(s *Subject) { s.ManifestSHA256 = sha256Hex(append(manifestBytes, '\n')) },
		func(s *Subject) {
			s.Repository, s.ManifestRepository = "https://github.com/rafal-zelek/other", "https://github.com/rafal-zelek/other"
		},
	} {
		changed := subject
		change(&changed)
		if _, err := trusted.Verify(bundle, changed); err == nil {
			t.Fatalf("accepted %+v", changed)
		}
	}
}
