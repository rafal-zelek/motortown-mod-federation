// Package security records scanner statements independently from publisher claims.
package security

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

type Finding struct {
	Provider          string             `json:"provider"`
	ArtifactSHA256    string             `json:"artifactSha256"`
	DetectorID        string             `json:"detectorId"`
	Category          string             `json:"category"`
	Engine            string             `json:"engine"`
	EngineVersion     string             `json:"engineVersion"`
	Result            string             `json:"result"`
	ReportID          string             `json:"reportId"`
	ReportTimestamp   string             `json:"reportTimestamp"`
	AuthorDisposition *AuthorDisposition `json:"authorDisposition,omitempty"`
}
type AuthorDisposition struct {
	ReviewedAt string   `json:"reviewedAt,omitempty"`
	FindingID  string   `json:"findingId"`
	Claim      string   `json:"claim"`
	Rationale  string   `json:"rationale"`
	Evidence   []string `json:"evidence,omitempty"`
}
type Attestation struct {
	Provider       string    `json:"provider"`
	ArtifactSHA256 string    `json:"artifactSha256"`
	Findings       []Finding `json:"findings"`
}

func ValidSHA256(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && s == strings.ToLower(s)
}
func Fingerprint(f Finding) string {
	fields := []string{f.Provider, f.ArtifactSHA256, f.DetectorID, f.Category, f.Engine, f.EngineVersion, f.Result, f.ReportID, f.ReportTimestamp}
	b, _ := json.Marshal(fields)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Combined is one fingerprint for a set of findings: that of the only one, or
// the digest of all of them.
func Combined(fingerprints []string) string {
	if len(fingerprints) == 1 {
		return fingerprints[0]
	}
	b, _ := json.Marshal(slices.Sorted(slices.Values(fingerprints)))
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func ValidateFinding(f Finding) error {
	if !ValidSHA256(f.ArtifactSHA256) {
		return fmt.Errorf("finding requires lowercase artifact SHA-256")
	}
	if f.Provider == "" || f.DetectorID == "" || f.Category == "" || f.Engine == "" || f.ReportID == "" || f.ReportTimestamp == "" {
		return fmt.Errorf("finding identity fields are required")
	}
	return nil
}
func ValidateDisposition(f Finding, d AuthorDisposition) error {
	if err := ValidateFinding(f); err != nil {
		return err
	}
	if d.FindingID != Fingerprint(f) {
		return fmt.Errorf("disposition finding fingerprint mismatch")
	}
	switch d.Claim {
	case "likely_false_positive", "false-positive", "accepted-risk", "under-investigation", "confirmed":
	default:
		return fmt.Errorf("unsupported author claim %q", d.Claim)
	}
	if strings.TrimSpace(d.Rationale) == "" {
		return fmt.Errorf("disposition requires rationale")
	}
	for _, e := range d.Evidence {
		if strings.TrimSpace(e) == "" {
			return fmt.Errorf("empty evidence reference")
		}
	}
	return nil
}
func Acknowledge(a *Attestation, id, claim, rationale string, evidence []string) error {
	for i := range a.Findings {
		f := &a.Findings[i]
		if Fingerprint(*f) == id {
			d := AuthorDisposition{FindingID: id, Claim: claim, Rationale: rationale, Evidence: evidence}
			if err := ValidateDisposition(*f, d); err != nil {
				return err
			}
			f.AuthorDisposition = &d
			return nil
		}
	}
	return fmt.Errorf("finding not found")
}
func ParseAttestation(data []byte) (Attestation, error) {
	var a Attestation
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return a, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return a, fmt.Errorf("trailing attestation data")
	}
	if a.Provider == "" || !ValidSHA256(a.ArtifactSHA256) {
		return a, fmt.Errorf("invalid attestation identity")
	}
	for _, f := range a.Findings {
		if f.ArtifactSHA256 != a.ArtifactSHA256 || f.Provider != a.Provider {
			return a, fmt.Errorf("finding does not match attestation")
		}
		if err := ValidateFinding(f); err != nil {
			return a, err
		}
		if f.AuthorDisposition != nil {
			if err := ValidateDisposition(f, *f.AuthorDisposition); err != nil {
				return a, err
			}
		}
	}
	return a, nil
}
