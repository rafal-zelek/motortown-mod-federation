package signing

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/canonical"
)

type KeyStatus string

const (
	Active  KeyStatus = "active"
	Revoked KeyStatus = "revoked"
)

var (
	ErrRevokedKey = errors.New("release signing key is revoked")
	ErrExpiredKey = errors.New("release signing key has expired")
)

type Key struct {
	ID                 string     `json:"id"`
	Repository         string     `json:"repository"`
	PublicKey          []byte     `json:"publicKey"`
	Status             KeyStatus  `json:"status"`
	IntroducedRevision uint64     `json:"introducedRevision"`
	NotBefore          *time.Time `json:"notBefore,omitempty"`
	NotAfter           *time.Time `json:"notAfter,omitempty"`
}

type Keyring struct {
	Revision uint64 `json:"revision"`
	Keys     []Key  `json:"keys"`
}

var repositoryPattern = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_.-]+$`)

func repositoryIdentity(value string) (string, error) {
	if !repositoryPattern.MatchString(value) || strings.HasSuffix(value, "/.") || strings.HasSuffix(value, "/..") {
		return "", errors.New("expected a GitHub repository URL")
	}
	return strings.ToLower(value), nil
}

const maxKeyringSize = 1 << 20

func LoadKeyring(path string) (*Keyring, error) {
	data, err := readTrustFile(path, maxKeyringSize)
	if err != nil {
		return nil, err
	}
	return parseKeyring(data)
}

func parseKeyring(data []byte) (*Keyring, error) {
	// Check JSON identity before Go's typed decoder can collapse duplicate keys.
	if _, err := canonical.JSON(json.RawMessage(data)); err != nil {
		return nil, fmt.Errorf("invalid trust policy JSON: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var keyring Keyring
	if err := decoder.Decode(&keyring); err != nil {
		return nil, err
	}
	if err := keyring.Validate(); err != nil {
		return nil, err
	}
	return &keyring, nil
}

func readTrustFile(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("trust input %q must be a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("trust input %q exceeds its size limit", path)
	}
	return data, nil
}

func (k *Keyring) PolicyRevision() uint64 {
	if k == nil {
		return 0
	}
	return k.Revision
}

// Usable reports whether the repository's key is currently trusted: present,
// active and within its validity window. It verifies no signature.
func (k *Keyring) Usable(repositoryURL, keyID string) bool {
	return k.usableAt(repositoryURL, keyID, time.Now())
}

func (k *Keyring) usableAt(repositoryURL, keyID string, now time.Time) bool {
	if k.Validate() != nil {
		return false
	}
	for _, key := range k.Keys {
		if key.ID == keyID && strings.EqualFold(key.Repository, repositoryURL) {
			// The same window as Verify: NotAfter itself is already expired.
			return key.Status == Active &&
				(key.NotBefore == nil || !now.Before(*key.NotBefore)) &&
				(key.NotAfter == nil || now.Before(*key.NotAfter))
		}
	}
	return false
}

func (k *Keyring) Validate() error {
	if k == nil || k.Revision == 0 || len(k.Keys) == 0 {
		return errors.New("a trusted keyring with a positive revision is required")
	}
	seen := map[string]bool{}
	for _, key := range k.Keys {
		repository, err := repositoryIdentity(key.Repository)
		if err != nil {
			return err
		}
		if len(key.PublicKey) != ed25519.PublicKeySize || key.ID != KeyID(key.PublicKey) {
			return fmt.Errorf("invalid public key or key ID for %s", repository)
		}
		identity := repository + "/" + key.ID
		if seen[identity] {
			return fmt.Errorf("duplicate trusted key for %s", repository)
		}
		seen[identity] = true
		if key.IntroducedRevision == 0 || key.IntroducedRevision > k.Revision {
			return fmt.Errorf("invalid key introduction revision for %s", repository)
		}
		if key.Status != Active && key.Status != Revoked {
			return fmt.Errorf("invalid trusted key status for %s", repository)
		}
		if key.NotBefore != nil && key.NotAfter != nil && !key.NotAfter.After(*key.NotBefore) {
			return fmt.Errorf("invalid key validity window for %s", repository)
		}
	}
	return nil
}

func (k *Keyring) Verify(repositoryURL, keyID string, revision uint64, payload, signature []byte) error {
	if err := k.Validate(); err != nil {
		return err
	}
	repository, err := repositoryIdentity(repositoryURL)
	if err != nil {
		return err
	}
	if revision == 0 || revision > k.Revision {
		return fmt.Errorf("release policy revision %d outside trusted policy revision %d", revision, k.Revision)
	}
	for _, key := range k.Keys {
		if !strings.EqualFold(key.Repository, repository) || key.ID != keyID {
			continue
		}
		if revision < key.IntroducedRevision {
			return errors.New("release policy revision predates signing key")
		}
		if err := VerifyCanonical(key.PublicKey, payload, signature); err != nil {
			return err
		}
		if key.Status == Revoked {
			return ErrRevokedKey
		}
		now := time.Now()
		if key.NotBefore != nil && now.Before(*key.NotBefore) {
			return errors.New("release signing key is not yet valid")
		}
		if key.NotAfter != nil && !now.Before(*key.NotAfter) {
			return ErrExpiredKey
		}
		return nil
	}
	return fmt.Errorf("unknown signing key for %s", repository)
}
