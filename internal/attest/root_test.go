package attest

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sigstore/sigstore/pkg/signature"
	"github.com/theupdateframework/go-tuf/v2/metadata"
)

// testTUF serves a TUF repository in the layout of tuf-repo-cdn.sigstore.dev.
type testTUF struct {
	*httptest.Server
	t         *testing.T
	files     map[string][]byte
	requests  int
	down      bool
	firstRoot []byte
	rootKey   ed25519.PrivateKey
	roleKey   ed25519.PrivateKey
	root      *metadata.Metadata[metadata.RootType]
	version   int64
}

func newTestTUF(t *testing.T) *testTUF {
	t.Helper()
	s := &testTUF{t: t, files: make(map[string][]byte), rootKey: newTUFKey(t), roleKey: newTUFKey(t)}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requests++
		data, ok := s.files[strings.TrimPrefix(r.URL.Path, "/")]
		switch {
		case s.down:
			http.Error(w, "down", http.StatusServiceUnavailable)
		case !ok:
			http.NotFound(w, r)
		default:
			_, _ = w.Write(data)
		}
	}))
	t.Cleanup(s.Close)
	// The first root, the one in the binary, has already expired.
	s.root = metadata.Root(time.Now().Add(-time.Hour))
	s.must(s.root.Signed.AddKey(s.tufKey(s.rootKey), metadata.ROOT))
	for _, role := range []string{metadata.TARGETS, metadata.SNAPSHOT, metadata.TIMESTAMP} {
		s.must(s.root.Signed.AddKey(s.tufKey(s.roleKey), role))
	}
	s.firstRoot = s.writeRoot(s.rootKey)
	s.rotateRoot()
	return s
}

func newTUFKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func (s *testTUF) must(err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
}

func (s *testTUF) tufKey(key ed25519.PrivateKey) *metadata.Key {
	s.t.Helper()
	public, err := metadata.KeyFromPublicKey(key.Public())
	s.must(err)
	return public
}

// rotateRoot replaces the root key; the old and the new key sign the change.
func (s *testTUF) rotateRoot() {
	s.t.Helper()
	old := s.rootKey
	s.rootKey = newTUFKey(s.t)
	id, err := s.tufKey(old).ID()
	s.must(err)
	s.must(s.root.Signed.RevokeKey(id, metadata.ROOT))
	s.must(s.root.Signed.AddKey(s.tufKey(s.rootKey), metadata.ROOT))
	s.root.Signed.Version++
	s.root.Signed.Expires = time.Now().Add(time.Hour)
	s.writeRoot(old, s.rootKey)
}

func (s *testTUF) writeRoot(keys ...ed25519.PrivateKey) []byte {
	s.t.Helper()
	return writeTUF(s, s.root, fmt.Sprintf("%d.root.json", s.root.Signed.Version), keys...)
}

func writeTUF[T metadata.Roles](s *testTUF, m *metadata.Metadata[T], name string, keys ...ed25519.PrivateKey) []byte {
	s.t.Helper()
	m.ClearSignatures()
	for _, key := range keys {
		signer, err := signature.LoadSigner(key, crypto.Hash(0))
		s.must(err)
		_, err = m.Sign(signer)
		s.must(err)
	}
	data, err := m.ToBytes(false)
	s.must(err)
	s.files[name] = data
	return data
}

// publish offers a trusted root under the next version of the targets metadata.
func (s *testTUF) publish(trustedRoot []byte, timestampExpires time.Time) {
	s.t.Helper()
	s.version++
	s.publishVersion(s.version, trustedRoot, timestampExpires)
}

func (s *testTUF) publishVersion(version int64, trustedRoot []byte, timestampExpires time.Time) {
	s.t.Helper()
	later := time.Now().Add(time.Hour)
	targets := metadata.Targets(later)
	targets.Signed.Version = version
	file, err := metadata.TargetFile().FromBytes(rootTarget, trustedRoot, "sha256")
	s.must(err)
	targets.Signed.Targets[rootTarget] = file
	sum := sha256.Sum256(trustedRoot)
	s.files["targets/"+hex.EncodeToString(sum[:])+"."+rootTarget] = trustedRoot
	writeTUF(s, targets, fmt.Sprintf("%d.targets.json", version), s.roleKey)
	snapshot := metadata.Snapshot(later)
	snapshot.Signed.Version = version
	snapshot.Signed.Meta["targets.json"] = metadata.MetaFile(version)
	writeTUF(s, snapshot, fmt.Sprintf("%d.snapshot.json", version), s.roleKey)
	timestamp := metadata.Timestamp(timestampExpires)
	timestamp.Signed.Version = version
	timestamp.Signed.Meta["snapshot.json"] = metadata.MetaFile(version)
	writeTUF(s, timestamp, "timestamp.json", s.roleKey)
}

// oldBinary is an mtpm whose embedded root knows only another Sigstore.
func (s *testTUF) oldBinary(embedded *testSigstore) Roots {
	return Roots{
		Dir: filepath.Join(s.t.TempDir(), ".mtpm", "sigstore"), mirror: s.URL, tufRoot: s.firstRoot,
		embedded: &snapshot{data: embedded.trustedRoot(), version: 1},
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
	old, current := newTestSigstore(t, "old"), newTestSigstore(t, "current")
	subject := testSubject()
	bundle := current.attest(goodClaims(subject.ManifestSHA256, subject.PackageSHA256))
	server := newTestTUF(t)
	server.version = 1
	server.publish(current.trustedRoot(), time.Now().Add(time.Hour))
	roots := server.oldBinary(old)
	locked := roots
	locked.Offline = true

	// Unknown before the refresh.
	trusted, err := locked.verify(t, bundle)
	wantError(t, err, "unknown to the stored Sigstore trusted root", "without --locked", "--trusted-root PATH")
	if trusted.Notice() != "" || server.requests != 0 {
		t.Fatalf("offline: notice %q, %d requests", trusted.Notice(), server.requests)
	}

	// No refresh possible: a clear error, and nothing stored.
	server.down = true
	trusted, err = roots.verify(t, bundle)
	wantError(t, err, "could not be refreshed from 127.0.0.1", "Allow HTTPS access to 127.0.0.1 and retry", "--trusted-root PATH", "503")
	if notice := trusted.Notice(); !strings.Contains(notice, "Could not refresh") || strings.Contains(notice, "\n") {
		t.Fatalf("notice %q", notice)
	}
	if _, err := os.Stat(roots.Dir); !os.IsNotExist(err) {
		t.Fatalf("a failed refresh left %s: %v", roots.Dir, err)
	}
	// What the embedded root knows still installs.
	known := old.attest(goodClaims(subject.ManifestSHA256, subject.PackageSHA256))
	if _, err := roots.verify(t, known); err != nil {
		t.Fatal(err)
	}

	// The refresh delivers the newer root, across a rotation of the TUF root.
	server.down = false
	server.rotateRoot()
	if trusted, err = roots.verify(t, bundle); err != nil || trusted.Notice() != "" {
		t.Fatalf("after refresh: %v, notice %q", err, trusted.Notice())
	}
	stored, err := os.ReadFile(filepath.Join(roots.Dir, rootTarget))
	if err != nil || string(stored) != string(current.trustedRoot()) {
		t.Fatalf("the refreshed root was not stored: %v", err)
	}

	// --locked works from now on without any request.
	server.requests = 0
	if _, err := locked.verify(t, bundle); err != nil {
		t.Fatal(err)
	}
	if server.requests != 0 {
		t.Fatalf("offline mode sent %d requests", server.requests)
	}

	// Expired TUF metadata and an unreachable host leave the stored root usable.
	server.publish(current.trustedRoot(), time.Now().Add(-time.Minute))
	trusted, err = roots.verify(t, bundle)
	if err != nil || !strings.Contains(trusted.Notice(), "expired") {
		t.Fatalf("expired timestamp: %v, notice %q", err, trusted.Notice())
	}
	server.Close()
	trusted, err = roots.verify(t, bundle)
	if err != nil || trusted.Notice() == "" {
		t.Fatalf("unreachable host: %v, notice %q", err, trusted.Notice())
	}
	if _, err := locked.verify(t, bundle); err != nil {
		t.Fatal(err)
	}
}

func TestUnknownMaterialIsNamed(t *testing.T) {
	full, other := newTestSigstore(t, "full"), newTestSigstore(t, "other")
	subject := testSubject()
	bundle := full.attest(goodClaims(subject.ManifestSHA256, subject.PackageSHA256))
	for field, want := range map[string]string{
		"certificateAuthorities": "the certificate authority", "ctlogs": "the certificate log", "tlogs": "the transparency log",
	} {
		known := full.trustedRootObject()
		known[field] = other.trustedRootObject()[field]
		_, err := (Roots{Offline: true, embedded: &snapshot{data: full.json(known), version: 1}}).verify(t, bundle)
		wantError(t, err, want, "is unknown to")
	}
}

func TestRefreshRejects(t *testing.T) {
	old, current := newTestSigstore(t, "old"), newTestSigstore(t, "current")
	later := time.Now().Add(time.Hour)
	for _, test := range []struct {
		name, want string
		change     func(*testTUF)
	}{
		{"older version", "older than the known version", func(s *testTUF) { s.publishVersion(1, old.trustedRoot(), later) }},
		{"changed target", "", func(s *testTUF) {
			for name := range s.files {
				if strings.HasPrefix(name, "targets/") {
					s.files[name] = old.trustedRoot()
				}
			}
		}},
		{"foreign metadata", "", func(s *testTUF) {
			s.roleKey = newTUFKey(s.t)
			s.publish(current.trustedRoot(), later)
		}},
		{"unusable root", "no usable certificate authority", func(s *testTUF) {
			s.publish([]byte(`{"mediaType":"application/vnd.dev.sigstore.trustedroot+json;version=0.1"}`), later)
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := newTestTUF(t)
			server.version = 1
			server.publish(current.trustedRoot(), later)
			roots := server.oldBinary(old)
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

func TestRefreshStaysOnOneHost(t *testing.T) {
	contacted := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { contacted = true }))
	defer other.Close()
	mirror := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer mirror.Close()
	tuf := newTestTUF(t)
	roots := tuf.oldBinary(newTestSigstore(t, "old"))
	roots.mirror = mirror.URL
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
	server := newTestTUF(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := server.oldBinary(newTestSigstore(t, "old")).Open(ctx); err != context.Canceled {
		t.Fatalf("got %v", err)
	}
}

func TestStoredRootOrder(t *testing.T) {
	embedded, stored := newTestSigstore(t, "embedded"), newTestSigstore(t, "stored")
	subject := testSubject()
	c := goodClaims(subject.ManifestSHA256, subject.PackageSHA256)
	roots := Roots{Dir: t.TempDir(), Offline: true, embedded: &snapshot{data: embedded.trustedRoot(), version: 5}}
	for _, test := range []struct {
		name    string
		version int64
		damage  bool
		signer  *testSigstore
	}{
		{"newer stored root", 6, false, stored},
		{"older stored root after an mtpm update", 4, false, embedded},
		{"damaged stored root", 6, true, embedded},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := roots.store(snapshot{data: stored.trustedRoot(), version: test.version}); err != nil {
				t.Fatal(err)
			}
			if test.damage {
				if err := os.WriteFile(filepath.Join(roots.Dir, rootTarget), []byte("{"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := roots.verify(t, test.signer.attest(c)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestTrustedRootOverride(t *testing.T) {
	old, current := newTestSigstore(t, "old"), newTestSigstore(t, "current")
	subject := testSubject()
	c := goodClaims(subject.ManifestSHA256, subject.PackageSHA256)
	server := newTestTUF(t)
	roots := server.oldBinary(old)
	roots.Override = filepath.Join(t.TempDir(), "root.json")
	if _, err := roots.Open(t.Context()); err == nil {
		t.Fatal("ignored a missing --trusted-root file")
	}
	if err := os.WriteFile(roots.Override, current.trustedRoot(), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := roots.verify(t, current.attest(c)); err != nil {
		t.Fatal(err)
	}
	// The override replaces the embedded root instead of adding to it.
	_, err := roots.verify(t, old.attest(c))
	wantError(t, err, "unknown to the trusted root "+roots.Override)
	if server.requests != 0 {
		t.Fatalf("the override sent %d requests", server.requests)
	}
}

// Sigstore may add a log with a key type or field that an old mtpm cannot read.
func TestOldBinarySkipsUnreadableEntries(t *testing.T) {
	sigstore := newTestSigstore(t, "sigstore")
	subject := testSubject()
	bundle := sigstore.attest(goodClaims(subject.ManifestSHA256, subject.PackageSHA256))
	object := sigstore.trustedRootObject()
	object["newField"] = "x"
	object["tlogs"] = append(object["tlogs"].([]any), map[string]any{
		"baseUrl": "https://future.test", "hashAlgorithm": "SHA2_256", "logId": map[string]any{"keyId": []byte("future")},
		"publicKey": map[string]any{"rawBytes": []byte("key"), "keyDetails": "PKIX_FUTURE"},
	})
	trusted, err := (Roots{Offline: true, embedded: &snapshot{data: sigstore.json(object), version: 1}}).verify(t, bundle)
	if err != nil || trusted.skipped != 1 {
		t.Fatalf("%v, skipped %d", err, trusted.skipped)
	}
	_, err = trusted.Verify(newTestSigstore(t, "other").attest(goodClaims(subject.ManifestSHA256, subject.PackageSHA256)), subject)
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
