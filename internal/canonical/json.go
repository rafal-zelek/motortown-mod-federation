// Package canonical defines the JSON wire format used for signed metadata.
package canonical

import (
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
)

// JSON encodes a value according to RFC 8785, without a trailing newline.
func JSON(value any) ([]byte, error) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(encoded) {
		return nil, errors.New("invalid UTF-8 in JSON")
	}
	if encoded[0] == '{' || encoded[0] == '[' {
		return jsoncanonicalizer.Transform(encoded)
	}
	// The canonicalizer accepts objects and arrays at the top level.
	wrapped := make([]byte, 0, len(encoded)+2)
	wrapped = append(wrapped, '[')
	wrapped = append(wrapped, encoded...)
	wrapped = append(wrapped, ']')
	canonical, err := jsoncanonicalizer.Transform(wrapped)
	if err != nil {
		return nil, err
	}
	return canonical[1 : len(canonical)-1], nil
}
