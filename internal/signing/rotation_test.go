package signing

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRotateKeyring(t *testing.T) {
	dir := t.TempDir()
	currentPath := filepath.Join(dir, "current.json")
	nextPath := filepath.Join(dir, "next.json")
	signaturePath := filepath.Join(dir, "next.sig")
	authorityPath := filepath.Join(dir, "authority.pem")
	publisher, publisherKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	replacement, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	authority, authorityKey, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	write := func(path string, value []byte) {
		t.Helper()
		if err := os.WriteFile(path, value, 0600); err != nil {
			t.Fatal(err)
		}
	}
	encode := func(policy Keyring) []byte {
		t.Helper()
		data, err := json.MarshalIndent(policy, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	setAuthority := func(key ed25519.PublicKey) {
		t.Helper()
		authorityDER, err := x509.MarshalPKIXPublicKey(key)
		if err != nil {
			t.Fatal(err)
		}
		write(authorityPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: authorityDER}))
	}
	setAuthority(authority)
	const repository = "https://github.com/acme/project"
	oldKey := Key{ID: KeyID(publisher), Repository: repository, PublicKey: publisher, Status: Active, IntroducedRevision: 1}
	newKey := Key{ID: KeyID(replacement), Repository: repository, PublicKey: replacement, Status: Active, IntroducedRevision: 2}

	current := encode(Keyring{Revision: 1, Keys: []Key{oldKey}})
	write(currentPath, current)
	revoked := oldKey
	revoked.Status = Revoked
	next := encode(Keyring{Revision: 2, Keys: []Key{revoked, newKey}})
	write(nextPath, next)
	write(signaturePath, ed25519.Sign(publisherKey, next))
	rotate := func() (uint64, error) {
		t.Helper()
		return RotateKeyring(currentPath, nextPath, signaturePath, authorityPath)
	}
	assertUnchanged := func(expected []byte) {
		t.Helper()
		actual, err := os.ReadFile(currentPath)
		if err != nil || !bytes.Equal(actual, expected) {
			t.Fatalf("installed policy was changed: %q, %v", actual, err)
		}
	}
	if _, err := rotate(); err == nil {
		t.Fatal("publisher unilaterally rotated policy")
	}
	assertUnchanged(current)
	setAuthority(publisher)
	if _, err := rotate(); err == nil {
		t.Fatal("accepted a publisher key as the policy authority")
	}
	assertUnchanged(current)

	setAuthority(authority)
	write(signaturePath, ed25519.Sign(authorityKey, next))
	if revision, err := rotate(); err != nil || revision != 2 {
		t.Fatalf("rotation returned %d, %v", revision, err)
	}
	assertUnchanged(next)
	if _, err := rotate(); err == nil {
		t.Fatal("replayed current revision")
	}
	for name, policy := range map[string]Keyring{
		"rollback":           {Revision: 1, Keys: []Key{oldKey}},
		"resurrection":       {Revision: 3, Keys: []Key{oldKey, newKey}},
		"revocation removal": {Revision: 3, Keys: []Key{newKey}},
		"epoch backdate": {Revision: 3, Keys: []Key{revoked, Key{
			ID: newKey.ID, Repository: repository, PublicKey: replacement, Status: Active, IntroducedRevision: 1,
		}}},
	} {
		t.Run(name, func(t *testing.T) {
			data := encode(policy)
			write(nextPath, data)
			write(signaturePath, ed25519.Sign(authorityKey, data))
			if _, err := rotate(); err == nil {
				t.Fatal("invalid transition accepted")
			}
			assertUnchanged(next)
		})
	}
}

func TestUsableMatchesVerificationAtNotAfter(t *testing.T) {
	public := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)).Public().(ed25519.PublicKey)
	now := time.Now()
	keyring := &Keyring{Revision: 1, Keys: []Key{{ID: KeyID(public), Repository: "https://github.com/o/r", PublicKey: public, Status: Active, IntroducedRevision: 1, NotAfter: &now}}}
	if keyring.usableAt("https://github.com/o/r", KeyID(public), now) {
		t.Fatal("key usable at its NotAfter instant")
	}
}
