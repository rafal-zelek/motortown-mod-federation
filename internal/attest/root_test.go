package attest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/attest/attesttest"
)

// oldBinary is an mtpm whose embedded root knows only another Sigstore.
func oldBinary(t *testing.T, s *attesttest.TUF, embedded *attesttest.Sigstore) Roots {
	return Roots{
		Dir:    filepath.Join(t.TempDir(), ".mtpm", "sigstore"),
		Source: &Source{Mirror: s.URL, TUFRoot: s.FirstRoot, Embedded: embedded.TrustedRoot(), Version: 1},
	}
}

func (r Roots) verify(t *testing.T, bundle []byte) (*TrustedRoot, error) {
	t.Helper()
	trusted, err := r.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, err = trusted.Verify(bundle, testSubject())
	return trusted, err
}

func TestOldBinaryLearnsNewSigstore(t *testing.T) {
	old, current := attesttest.New(t, "old"), attesttest.New(t, "current")
	subject := testSubject()
	bundle := current.Attest(goodClaims(subject))
	server := attesttest.NewTUF(t)
	server.Version = 1
	server.Publish(current.TrustedRoot(), time.Now().Add(time.Hour))
	roots := oldBinary(t, server, old)
	locked := roots
	locked.Offline = true

	// Unknown before the refresh.
	trusted, err := locked.verify(t, bundle)
	wantError(t, err, "unknown to the stored Sigstore trusted root", "without --locked", "--trusted-root PATH")
	if trusted.refreshErr != nil || server.Requests != 0 {
		t.Fatalf("offline: refresh error %v, %d requests", trusted.refreshErr, server.Requests)
	}

	// No refresh possible: a clear error, and nothing stored.
	server.Down = true
	trusted, err = roots.verify(t, bundle)
	wantError(t, err, "could not be refreshed from 127.0.0.1", "Allow HTTPS access to 127.0.0.1 and retry", "--trusted-root PATH", "503")
	if strings.Contains(err.Error(), "\n") {
		t.Fatalf("more than one line: %q", err)
	}
	if _, err := os.Stat(roots.Dir); !os.IsNotExist(err) {
		t.Fatalf("a failed refresh left %s: %v", roots.Dir, err)
	}
	// What the embedded root knows still installs.
	known := old.Attest(goodClaims(subject))
	if _, err := roots.verify(t, known); err != nil {
		t.Fatal(err)
	}

	// The refresh delivers the newer root, across a rotation of the TUF root.
	server.Down = false
	server.RotateRoot()
	if trusted, err = roots.verify(t, bundle); err != nil || trusted.refreshErr != nil {
		t.Fatalf("after refresh: %v, refresh error %v", err, trusted.refreshErr)
	}
	stored, err := os.ReadFile(filepath.Join(roots.Dir, rootTarget))
	if err != nil || string(stored) != string(current.TrustedRoot()) {
		t.Fatalf("the refreshed root was not stored: %v", err)
	}

	// --locked works from now on without any request.
	server.Requests = 0
	if _, err := locked.verify(t, bundle); err != nil {
		t.Fatal(err)
	}
	if server.Requests != 0 {
		t.Fatalf("offline mode sent %d requests", server.Requests)
	}

	// Expired TUF metadata and an unreachable host leave the stored root usable.
	server.Publish(current.TrustedRoot(), time.Now().Add(-time.Minute))
	trusted, err = roots.verify(t, bundle)
	if err != nil || trusted.refreshErr == nil || !strings.Contains(trusted.refreshErr.Error(), "expired") {
		t.Fatalf("expired timestamp: %v, refresh error %v", err, trusted.refreshErr)
	}
	server.Close()
	trusted, err = roots.verify(t, bundle)
	if err != nil || trusted.refreshErr == nil {
		t.Fatalf("unreachable host: %v, refresh error %v", err, trusted.refreshErr)
	}
	if _, err := locked.verify(t, bundle); err != nil {
		t.Fatal(err)
	}
}

func TestUnknownMaterialIsNamed(t *testing.T) {
	full, other := attesttest.New(t, "full"), attesttest.New(t, "other")
	subject := testSubject()
	bundle := full.Attest(goodClaims(subject))
	for field, want := range map[string]string{
		"certificateAuthorities": "the certificate authority", "ctlogs": "the certificate log", "tlogs": "the transparency log",
	} {
		known := full.TrustedRootObject()
		known[field] = other.TrustedRootObject()[field]
		_, err := (Roots{Offline: true, Source: &Source{Embedded: full.JSON(known), Version: 1}}).verify(t, bundle)
		wantError(t, err, want, "is unknown to")
	}
}

func TestPrivateRepositoryIsNamed(t *testing.T) {
	subject := testSubject()
	private := attesttest.New(t, "GitHub, Inc.").Attest(goodClaims(subject))
	_, err := openRoot(t, attesttest.New(t, "public")).Verify(private, subject)
	wantError(t, err, "made in a private repository")
}

func TestRefreshRejects(t *testing.T) {
	old, current := attesttest.New(t, "old"), attesttest.New(t, "current")
	later := time.Now().Add(time.Hour)
	for _, test := range []struct {
		name, want string
		change     func(*attesttest.TUF)
	}{
		{"changed target", "", func(s *attesttest.TUF) {
			for name := range s.Files {
				if strings.HasPrefix(name, "targets/") {
					s.Files[name] = old.TrustedRoot()
				}
			}
		}},
		{"foreign metadata", "", func(s *attesttest.TUF) {
			s.ReplaceRoleKey()
			s.Publish(current.TrustedRoot(), later)
		}},
		{"unusable root", "no usable certificate authority", func(s *attesttest.TUF) {
			s.Publish([]byte(`{"mediaType":"application/vnd.dev.sigstore.trustedroot+json;version=0.1"}`), later)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := attesttest.NewTUF(t)
			server.Version = 1
			server.Publish(current.TrustedRoot(), later)
			roots := oldBinary(t, server, old)
			if _, err := roots.Open(t.Context()); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(filepath.Join(roots.Dir, rootTarget))
			if err != nil {
				t.Fatal(err)
			}
			test.change(server)
			trusted, err := roots.Open(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			wantError(t, trusted.refreshErr, test.want)
			after, err := os.ReadFile(filepath.Join(roots.Dir, rootTarget))
			if err != nil || string(after) != string(before) {
				t.Fatalf("stored root changed: %v", err)
			}
		})
	}
}

// Whoever can write the state directory can plant a root that claims a version no
// refresh will ever reach. It must not outlive the next contact with Sigstore.
func TestPlantedRootIsReplaced(t *testing.T) {
	embedded, current, forged := attesttest.New(t, "embedded"), attesttest.New(t, "current"), attesttest.New(t, "forged")
	claims := goodClaims(testSubject())
	later := time.Now().Add(time.Hour)
	server := attesttest.NewTUF(t)
	server.PublishVersion(5, current.TrustedRoot(), later)
	roots := oldBinary(t, server, embedded)
	roots.Source.Version = 3
	plant := func() {
		t.Helper()
		if err := roots.store(snapshot{data: forged.TrustedRoot(), version: 1 << 60}); err != nil {
			t.Fatal(err)
		}
	}
	plant()
	verifier := NewVerifier(roots)
	if _, err := verifier.Verify(t.Context(), forged.Attest(claims), testSubject()); err == nil {
		t.Fatal("the planted root still verifies")
	}
	if !strings.Contains(verifier.Warning(), "ignored the stored") {
		t.Fatalf("warning %q", verifier.Warning())
	}
	if _, err := roots.verify(t, current.Attest(claims)); err != nil {
		t.Fatal(err)
	}
	if stored, err := roots.stored(); err != nil || stored.version != 5 {
		t.Fatalf("stored version %d, %v", stored.version, err)
	}
	// The mirror has nothing that the embedded root would accept.
	plant()
	server.PublishVersion(2, current.TrustedRoot(), later)
	if _, err := roots.Open(t.Context()); err == nil || !strings.Contains(err.Error(), "older than the built-in version 3") || !strings.Contains(err.Error(), roots.Dir) || !errors.Is(err, ErrRootUnavailable) {
		t.Fatalf("got %v", err)
	}
	// Without a planted root that is only a stale mirror.
	if err := os.RemoveAll(roots.Dir); err != nil {
		t.Fatal(err)
	}
	if _, err := roots.verify(t, embedded.Attest(claims)); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshStaysOnOneHost(t *testing.T) {
	contacted := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { contacted = true }))
	defer other.Close()
	mirror := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer mirror.Close()
	tuf := attesttest.NewTUF(t)
	roots := oldBinary(t, tuf, attesttest.New(t, "old"))
	roots.Source.Mirror = mirror.URL
	trusted, err := roots.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wantError(t, trusted.refreshErr, "redirect to another host")
	if contacted {
		t.Fatal("followed a redirect to another host")
	}
}

func TestOpenStopsWhenCancelled(t *testing.T) {
	server := attesttest.NewTUF(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := oldBinary(t, server, attesttest.New(t, "old")).Open(ctx); err != context.Canceled {
		t.Fatalf("got %v", err)
	}
}

func TestStoredRootOrder(t *testing.T) {
	embedded, stored := attesttest.New(t, "embedded"), attesttest.New(t, "stored")
	subject := testSubject()
	c := goodClaims(subject)
	roots := Roots{Dir: t.TempDir(), Offline: true, Source: &Source{Embedded: embedded.TrustedRoot(), Version: 5}}
	for _, test := range []struct {
		name    string
		version int64
		damage  bool
		signer  *attesttest.Sigstore
	}{
		{"newer stored root", 6, false, stored},
		{"older stored root after an mtpm update", 4, false, embedded},
		{"damaged stored root", 6, true, embedded},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := roots.store(snapshot{data: stored.TrustedRoot(), version: test.version}); err != nil {
				t.Fatal(err)
			}
			if test.damage {
				if err := os.WriteFile(filepath.Join(roots.Dir, rootTarget), []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := roots.verify(t, test.signer.Attest(c)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTrustedRootOverride(t *testing.T) {
	old, current := attesttest.New(t, "old"), attesttest.New(t, "current")
	subject := testSubject()
	c := goodClaims(subject)
	server := attesttest.NewTUF(t)
	roots := oldBinary(t, server, old)
	roots.Override = filepath.Join(t.TempDir(), "root.json")
	if _, err := roots.Open(t.Context()); err == nil {
		t.Fatal("ignored a missing --trusted-root file")
	}
	if err := os.WriteFile(roots.Override, current.TrustedRoot(), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := roots.verify(t, current.Attest(c)); err != nil {
		t.Fatal(err)
	}
	// The override replaces the embedded root instead of adding to it.
	_, err := roots.verify(t, old.Attest(c))
	wantError(t, err, "unknown to the trusted root "+roots.Override)
	if server.Requests != 0 {
		t.Fatalf("the override sent %d requests", server.Requests)
	}
}

// Sigstore may add a log with a key type or field that an old mtpm cannot read.
func TestOldBinarySkipsUnreadableEntries(t *testing.T) {
	sigstore := attesttest.New(t, "sigstore")
	subject := testSubject()
	bundle := sigstore.Attest(goodClaims(subject))
	object := sigstore.TrustedRootObject()
	object["newField"] = "x"
	object["tlogs"] = append(object["tlogs"].([]any), map[string]any{
		"baseUrl": "https://future.test", "hashAlgorithm": "SHA2_256", "logId": map[string]any{"keyId": []byte("future")},
		"publicKey": map[string]any{"rawBytes": []byte("key"), "keyDetails": "PKIX_FUTURE"},
	})
	trusted, err := (Roots{Offline: true, Source: &Source{Embedded: sigstore.JSON(object), Version: 1}}).verify(t, bundle)
	if err != nil || trusted.skipped != 1 {
		t.Fatalf("%v, skipped %d", err, trusted.skipped)
	}
	_, err = trusted.Verify(attesttest.New(t, "other").Attest(goodClaims(subject)), subject)
	wantError(t, err, "cannot read 1 entries")
}

func TestEmbeddedRoot(t *testing.T) {
	trusted, err := Roots{Dir: t.TempDir(), Offline: true}.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if trusted.skipped != 0 || len(trusted.material.RekorLogs()) == 0 {
		t.Fatalf("embedded root: %d unreadable entries", trusted.skipped)
	}
}
