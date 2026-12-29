// Package signing signs release roots with external Ed25519 keys and verifies
// them against repository-scoped public keys.
package signing

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
)

func privateKey(input []byte) (ed25519.PrivateKey, error) {
	if len(input) == ed25519.SeedSize {
		return ed25519.NewKeyFromSeed(input), nil
	}
	input = bytes.TrimSpace(input)
	if !bytes.HasPrefix(input, []byte("-----BEGIN PRIVATE KEY-----")) ||
		bytes.Count(input, []byte("-----BEGIN ")) != 1 {
		return nil, errors.New("expected a 32-byte Ed25519 seed or one unencrypted PKCS#8 PEM block")
	}
	block, rest := pem.Decode(input)
	if block == nil || block.Type != "PRIVATE KEY" || len(block.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("invalid PKCS#8 PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("invalid PKCS#8 private key")
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("PKCS#8 private key is not Ed25519")
	}
	return key, nil
}

func PublicKey(input []byte) (ed25519.PublicKey, error) {
	key, err := privateKey(input)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return key.Public().(ed25519.PublicKey), nil
}

func KeyID(publicKey []byte) string {
	digest := sha256.Sum256(publicKey)
	return hex.EncodeToString(digest[:])
}

func SignCanonical(input []byte, payload []byte) ([]byte, error) {
	key, err := privateKey(input)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return ed25519.Sign(key, payload), nil
}

func VerifyCanonical(publicKey []byte, payload, signature []byte) error {
	if len(publicKey) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize {
		return errors.New("invalid Ed25519 public key or signature size")
	}
	if !ed25519.Verify(ed25519.PublicKey(publicKey), payload, signature) {
		return errors.New("Ed25519 signature verification failed")
	}
	return nil
}
