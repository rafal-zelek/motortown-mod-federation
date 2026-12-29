package signing

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RotateKeyring verifies a candidate against an independently pinned Ed25519
// authority and atomically advances the currently installed local policy.
// The authority input accepts SubjectPublicKeyInfo PEM or raw public bytes.
func RotateKeyring(currentPath, candidatePath, signaturePath, authorityPath string) (uint64, error) {
	candidateBytes, err := readTrustFile(candidatePath, maxKeyringSize)
	if err != nil {
		return 0, err
	}
	signature, err := readTrustFile(signaturePath, ed25519.SignatureSize)
	if err != nil {
		return 0, err
	}
	authorityBytes, err := readTrustFile(authorityPath, 4096)
	if err != nil {
		return 0, err
	}
	authority, err := parsePolicyAuthority(authorityBytes)
	if err != nil {
		return 0, err
	}
	if err := VerifyCanonical(authority, candidateBytes, signature); err != nil {
		return 0, fmt.Errorf("candidate trust policy signature: %w", err)
	}
	candidate, err := parseKeyring(candidateBytes)
	if err != nil {
		return 0, err
	}

	path, err := filepath.EvalSymlinks(currentPath)
	if err != nil {
		return 0, err
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return 0, err
	}
	defer lock.Close()
	if err := lockPolicyFile(lock); err != nil {
		return 0, fmt.Errorf("acquire policy rotation lock: %w", err)
	}
	current, err := LoadKeyring(path)
	if err != nil {
		return 0, err
	}
	if err := validateTransition(current, candidate, authority); err != nil {
		return 0, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".mtpm-policy-*")
	if err != nil {
		return 0, err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(candidateBytes)
	if err := errors.Join(writeErr, temp.Chmod(info.Mode().Perm()), temp.Sync(), temp.Close()); err != nil {
		return 0, err
	}
	if err := os.Rename(temp.Name(), path); err != nil {
		return 0, err
	}
	if err := syncPolicyDirectory(filepath.Dir(path)); err != nil {
		return candidate.Revision, fmt.Errorf("policy updated to revision %d but directory sync failed: %w", candidate.Revision, err)
	}
	return candidate.Revision, nil
}

func parsePolicyAuthority(data []byte) (ed25519.PublicKey, error) {
	if len(data) == ed25519.PublicKeySize {
		return ed25519.PublicKey(data), nil
	}
	data = bytes.TrimSpace(data)
	if !bytes.HasPrefix(data, []byte("-----BEGIN PUBLIC KEY-----")) ||
		bytes.Count(data, []byte("-----BEGIN ")) != 1 {
		return nil, errors.New("expected a raw Ed25519 public key or one SubjectPublicKeyInfo PEM block")
	}
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "PUBLIC KEY" || len(block.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("invalid policy authority PEM")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, errors.New("invalid policy authority public key")
	}
	authority, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("policy authority public key is not Ed25519")
	}
	return authority, nil
}

func validateTransition(current, candidate *Keyring, authority ed25519.PublicKey) error {
	if candidate.Revision <= current.Revision {
		return fmt.Errorf("candidate revision %d must be greater than installed revision %d", candidate.Revision, current.Revision)
	}
	identity := func(key Key) string {
		return strings.ToLower(key.Repository) + "/" + key.ID
	}
	previous := make(map[string]Key, len(current.Keys))
	authorityID := KeyID(authority)
	for _, key := range current.Keys {
		if key.ID == authorityID {
			return errors.New("policy authority must be independent of release signing keys")
		}
		previous[identity(key)] = key
	}
	for _, key := range candidate.Keys {
		if key.ID == authorityID {
			return errors.New("policy authority must be independent of release signing keys")
		}
		id := identity(key)
		if known, exists := previous[id]; exists {
			if key.IntroducedRevision != known.IntroducedRevision {
				return fmt.Errorf("key %s introduction revision is immutable", id)
			}
			if known.Status == Revoked && key.Status != Revoked {
				return fmt.Errorf("revoked key %s cannot be restored", id)
			}
			delete(previous, id)
		} else if key.IntroducedRevision != candidate.Revision {
			return fmt.Errorf("new key %s must be introduced at the candidate revision", id)
		}
	}
	if len(previous) != 0 {
		return errors.New("candidate policy must retain all previous key records, including revoked keys")
	}
	return nil
}
