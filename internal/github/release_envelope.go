package github

import (
	"context"
	"fmt"
	"os"
	"strconv"
)

func (r release) hasEnvelope() bool {
	for _, asset := range r.Assets {
		if asset.Name == EnvelopeName {
			return true
		}
	}
	return false
}

// hasSignedFiles reports whether a Release carries anything history can verify.
// A federation- tag alone, such as an author's empty placeholder or the Release
// still waiting for its envelope, does not. Partial trust files do count, so
// that reading them fails closed.
func (r release) hasSignedFiles() bool {
	for _, asset := range r.Assets {
		switch asset.Name {
		case EnvelopeName, manifestAsset, signatureAsset:
			return true
		}
	}
	return false
}

// releaseEnvelope returns a copy of the session reading files from the one
// Federation asset. Call cleanup after all reads from that copy finish.
func (s session) releaseEnvelope(ctx context.Context, r release) (session, func(), error) {
	asset, err := r.asset(EnvelopeName)
	if err != nil {
		return session{}, nil, err
	}
	body, err := s.get(ctx, "/releases/assets/"+strconv.FormatInt(asset.ID, 10), "application/octet-stream", true)
	if err != nil {
		return session{}, nil, fmt.Errorf("download Federation envelope: %w", err)
	}
	defer body.Close()
	file, bundle, err := openEnvelope(body)
	if err != nil {
		return session{}, nil, fmt.Errorf("invalid Federation envelope: %w", err)
	}
	s.bundle = bundle
	return s, func() { file.Close(); os.Remove(file.Name()) }, nil
}
