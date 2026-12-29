package manifest

import (
	"crypto/sha256"
	"encoding/hex"
)

// SHA256 reports the lowercase hexadecimal SHA-256 digest of data.
func SHA256(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}
