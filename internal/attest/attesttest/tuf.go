package attesttest

import (
	"crypto"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sigstore/sigstore/pkg/signature"
	"github.com/theupdateframework/go-tuf/v2/metadata"
)

const targetName = "trusted_root.json"

// TUF serves a TUF repository in the layout of tuf-repo-cdn.sigstore.dev.
type TUF struct {
	*httptest.Server
	t         testing.TB
	Files     map[string][]byte
	Requests  int
	Down      bool
	FirstRoot []byte // the TUF root in the binary
	rootKey   ed25519.PrivateKey
	roleKey   ed25519.PrivateKey
	root      *metadata.Metadata[metadata.RootType]
	Version   int64
}

func NewTUF(t testing.TB) *TUF {
	t.Helper()
	s := &TUF{t: t, Files: make(map[string][]byte), rootKey: newTUFKey(t), roleKey: newTUFKey(t)}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.Requests++
		data, ok := s.Files[strings.TrimPrefix(r.URL.Path, "/")]
		switch {
		case s.Down:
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
	s.FirstRoot = s.writeRoot(s.rootKey)
	s.RotateRoot()
	return s
}

func newTUFKey(t testing.TB) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// ReplaceRoleKey signs later metadata with a key that the root does not name.
func (s *TUF) ReplaceRoleKey() { s.roleKey = newTUFKey(s.t) }

func (s *TUF) must(err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
}

func (s *TUF) tufKey(key ed25519.PrivateKey) *metadata.Key {
	s.t.Helper()
	public, err := metadata.KeyFromPublicKey(key.Public())
	s.must(err)
	return public
}

// RotateRoot replaces the root key; the old and the new key sign the change.
func (s *TUF) RotateRoot() {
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

func (s *TUF) writeRoot(keys ...ed25519.PrivateKey) []byte {
	s.t.Helper()
	return writeTUF(s, s.root, fmt.Sprintf("%d.root.json", s.root.Signed.Version), keys...)
}

func writeTUF[T metadata.Roles](s *TUF, m *metadata.Metadata[T], name string, keys ...ed25519.PrivateKey) []byte {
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
	s.Files[name] = data
	return data
}

// Publish offers a trusted root under the next version of the targets metadata.
func (s *TUF) Publish(trustedRoot []byte, timestampExpires time.Time) {
	s.t.Helper()
	s.Version++
	s.PublishVersion(s.Version, trustedRoot, timestampExpires)
}

func (s *TUF) PublishVersion(version int64, trustedRoot []byte, timestampExpires time.Time) {
	s.t.Helper()
	later := time.Now().Add(time.Hour)
	targets := metadata.Targets(later)
	targets.Signed.Version = version
	file, err := metadata.TargetFile().FromBytes(targetName, trustedRoot, "sha256")
	s.must(err)
	targets.Signed.Targets[targetName] = file
	sum := sha256.Sum256(trustedRoot)
	s.Files["targets/"+hex.EncodeToString(sum[:])+"."+targetName] = trustedRoot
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
