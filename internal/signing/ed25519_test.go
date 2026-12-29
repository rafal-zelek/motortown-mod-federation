package signing

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"
)

func TestCanonicalSignature(t *testing.T) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	input := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	payload := []byte("{\"schema\":1}\n")
	signature, err := SignCanonical(input, payload)
	if err != nil {
		t.Fatal(err)
	}
	bySeed, err := SignCanonical(private.Seed(), payload)
	if err != nil || !bytes.Equal(signature, bySeed) {
		t.Fatalf("the same private key in PKCS#8 and seed format must sign identically: %v", err)
	}
	if err := VerifyCanonical(public, payload, signature); err != nil {
		t.Fatal(err)
	}
	wrong, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"wrong key":       VerifyCanonical(wrong, payload, signature),
		"changed payload": VerifyCanonical(public, bytes.TrimSpace(payload), signature),
		"empty signature": VerifyCanonical(public, payload, nil),
	} {
		if err == nil {
			t.Errorf("%s unexpectedly verified", name)
		}
	}
	for _, bad := range [][]byte{private, der, append(input, input...)} {
		if _, err := SignCanonical(bad, payload); err == nil {
			t.Errorf("accepted ambiguous or unsupported signing key format")
		}
	}
}

func TestKeyringRepositoryRevisionAndRevocation(t *testing.T) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	repository := "https://github.com/owner/release"
	key := Key{ID: KeyID(public), PublicKey: public, Repository: repository, Status: Active, IntroducedRevision: 2}
	policy := &Keyring{Revision: 3, Keys: []Key{key}}
	payload := []byte("signed root")
	signature := ed25519.Sign(private, payload)
	if err := policy.Verify(repository, key.ID, 2, payload, signature); err != nil {
		t.Fatal(err)
	}
	for name, err := range map[string]error{
		"cross repository":      policy.Verify(repository+"-other", key.ID, 2, payload, signature),
		"unknown key":           policy.Verify(repository, "abcdef", 2, payload, signature),
		"predates introduction": policy.Verify(repository, key.ID, 1, payload, signature),
		"future policy":         policy.Verify(repository, key.ID, 4, payload, signature),
	} {
		if err == nil {
			t.Errorf("%s unexpectedly passed", name)
		}
	}
	past := time.Now().Add(-time.Hour)
	policy.Keys[0].NotAfter = &past
	if err := policy.Verify(repository, key.ID, 2, payload, signature); err == nil {
		t.Error("expired key unexpectedly passed")
	}
	policy.Keys[0].NotAfter = nil
	policy.Keys[0].Status = Revoked
	if err := policy.Verify(repository, key.ID, 2, payload, signature); err == nil {
		t.Error("revoked key unexpectedly passed")
	}
}
