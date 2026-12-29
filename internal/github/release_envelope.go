package github

import (
	"context"
	"fmt"
	"os"
)

// releaseEnvelope returns a copy of the session reading files from the one
// Federation asset. Call cleanup after all reads from that copy finish.
func (s session) releaseEnvelope(ctx context.Context, r release) (session, func(), error) {
	body, err := s.asset(ctx, r, EnvelopeName)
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
