package client

import (
	"strings"
	"testing"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
)

func TestVerifyAsset(t *testing.T) {
	const repository = "https://github.com/acme/app"
	origin := AssetOrigin{RepositoryID: attesttest.RepositoryID, OwnerID: "77", Workflow: ".github/workflows/publish.yml", Ref: "refs/tags/v1.2.3"}
	file := digest([]byte("program"))
	old, current := attesttest.New(t, "old"), attesttest.New(t, "current")
	roots := attest.Roots{Offline: true, Source: &attest.Source{Embedded: current.TrustedRoot(), Version: 1}}
	claims := func(change func(*attesttest.Claims)) []byte {
		c := attesttest.Good(repository, digest([]byte("notes")), file)
		c.OwnerID, c.Workflow = "77", repository+"/.github/workflows/publish.yml@refs/tags/v1.2.3"
		change(&c)
		return current.Attest(c)
	}
	good := claims(func(*attesttest.Claims) {})
	if err := verifyAsset(t.Context(), roots, good, file, origin); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*attesttest.Claims){
		"other repository": func(c *attesttest.Claims) { c.RepositoryID = "1" },
		"other owner":      func(c *attesttest.Claims) { c.OwnerID = "78" },
		"no owner":         func(c *attesttest.Claims) { c.OwnerID = "" },
		"other workflow":   func(c *attesttest.Claims) { c.Workflow = strings.Replace(c.Workflow, "publish", "ci", 1) },
		"foreign workflow": func(c *attesttest.Claims) { c.Workflow = strings.Replace(c.Workflow, "acme", "evil", 1) },
		"branch":           func(c *attesttest.Claims) { c.Workflow = strings.Replace(c.Workflow, "tags", "heads", 1) },
		"older tag":        func(c *attesttest.Claims) { c.Workflow = strings.Replace(c.Workflow, "1.2.3", "1.2.2", 1) },
		"prerelease tag":   func(c *attesttest.Claims) { c.Workflow += "-rc.1" },
		"self-hosted":      func(c *attesttest.Claims) { c.Runner = "self-hosted" },
		"other issuer":     func(c *attesttest.Claims) { c.Issuer = "https://accounts.google.com" },
		"other predicate":  func(c *attesttest.Claims) { c.Predicate = "https://spdx.dev/Document" },
		"other file":       func(c *attesttest.Claims) { c.Subjects = c.Subjects[:1] },
		"no public log":    func(c *attesttest.Claims) { c.NoLogEntry = true },
	} {
		if err := verifyAsset(t.Context(), roots, claims(change), file, origin); KindOf(err) != KindAttestationInvalid {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, bad := range map[string]AssetOrigin{
		"empty":     {},
		"no owner":  {RepositoryID: origin.RepositoryID, Workflow: origin.Workflow, Ref: origin.Ref},
		"no ref":    {RepositoryID: origin.RepositoryID, OwnerID: "77", Workflow: origin.Workflow},
		"path only": {RepositoryID: origin.RepositoryID, OwnerID: "77", Workflow: "publish.yml", Ref: origin.Ref},
	} {
		if err := verifyAsset(t.Context(), roots, good, file, bad); KindOf(err) != KindAttestationInvalid {
			t.Errorf("origin %s: %v", name, err)
		}
	}

	// Sigstore replaced its keys after this program was built.
	tuf := attesttest.NewTUF(t)
	tuf.Publish(current.TrustedRoot(), time.Now().Add(time.Hour))
	stale := attest.Roots{Dir: t.TempDir(), Source: &attest.Source{Mirror: tuf.URL, TUFRoot: tuf.FirstRoot, Embedded: old.TrustedRoot(), Version: 1}}
	tuf.Down = true
	if err := verifyAsset(t.Context(), stale, good, file, origin); KindOf(err) != KindOffline {
		t.Fatalf("offline: %v", err)
	}
	tuf.Down = false
	if err := verifyAsset(t.Context(), stale, good, file, origin); err != nil {
		t.Fatal(err)
	}
	tuf.Down = true // the stored root is enough from now on
	if err := verifyAsset(t.Context(), stale, good, file, origin); err != nil {
		t.Fatal(err)
	}
}
