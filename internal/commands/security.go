package commands

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
	"github.com/rafal-zelek/motortown-mod-federation/internal/vt"
)

func (s Service) review(ctx context.Context, global, local manifest.SecurityPolicy, release *github.Resolved, findingsOnly, accept bool) ([]string, []string, error) {
	sha := strings.ToLower(release.Artifact.ArchiveSHA256)
	s.printf("%s Check on VirusTotal: https://www.virustotal.com/gui/file/%s/detection\n", release.Artifact.Asset, sha)
	var snapshot []security.Finding
	if release.Root.Security != nil {
		for _, signed := range release.Root.Security.Findings {
			if signed.Artifact != release.Artifact.Asset || !strings.EqualFold(signed.ArtifactSHA256, sha) {
				continue
			}
			finding := security.Finding{
				Provider: signed.Provider, ArtifactSHA256: sha, DetectorID: signed.DetectorID,
				Category: signed.Category, Engine: signed.Engine, EngineVersion: signed.EngineVersion,
				Result: signed.Label, ReportID: signed.ReportID, ReportTimestamp: signed.ObservedAt,
			}
			snapshot = append(snapshot, finding)
			s.printf("publisher finding %s %s %s %q (%s)\n", signed.Provider, signed.Category, signed.Engine, signed.Label, security.Fingerprint(finding))
			if disposition := signed.AuthorDisposition; disposition != nil {
				s.printf("publisher ACK %s: %s (%s) evidence=%q\n", disposition.Status, disposition.Claim, disposition.Rationale, disposition.Evidence)
			}
		}
	}
	client := vt.Client{}
	if s.VT != nil {
		client = *s.VT
	}
	report, err := client.GetFile(ctx, sha, s.VTKey)
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if err != nil {
		s.printf("direct VirusTotal %s: %v\n", report.State, err)
	} else {
		s.printf("direct VirusTotal %s\n", report.State)
	}
	comparison := vt.Compare(report, snapshot)
	if !comparison.Unknown {
		s.printf("VirusTotal comparison matched=%d stale=%d new=%d missing=%d\n", len(comparison.Matched), len(comparison.Stale), len(comparison.New), len(comparison.Missing))
		for _, current := range report.Findings {
			s.printf("direct finding %s %s %q (%s)\n", current.Category, current.Engine, current.Result, security.Fingerprint(current))
		}
	}
	if findingsOnly {
		return nil, nil, nil
	}
	if comparison.Unknown && (global.RequireIndependent || local.RequireIndependent) {
		return nil, nil, fmt.Errorf("independent VirusTotal report required (state %s)", report.State)
	}
	// Supersede publisher evidence only with a strictly newer analysis.
	active := snapshot
	if !comparison.Unknown {
		reportTime, reportTimeErr := time.Parse(time.RFC3339, report.ReportTimestamp)
		active = slices.DeleteFunc(slices.Clone(snapshot), func(f security.Finding) bool {
			if f.Provider != "virustotal" {
				return false
			}
			observed, observedErr := time.Parse(time.RFC3339, f.ReportTimestamp)
			return reportTimeErr == nil && observedErr == nil && reportTime.After(observed)
		})
		active = append(active, report.Findings...)
	}
	available := make(map[string]bool)
	for _, finding := range active {
		available[security.Fingerprint(finding)] = true
	}
	var acknowledged, newConsent []string
	for _, fingerprint := range slices.Sorted(maps.Keys(available)) {
		if slices.Contains(global.AcknowledgeFindings, fingerprint) || slices.Contains(local.AcknowledgeFindings, fingerprint) {
			acknowledged = append(acknowledged, fingerprint)
			continue
		}
		if !accept {
			return nil, nil, fmt.Errorf("finding %s requires operator consent", fingerprint)
		}
		if s.Consent == nil {
			return nil, nil, fmt.Errorf("finding %s requires an acknowledge_findings declaration", fingerprint)
		}
		allowed, err := s.Consent(fingerprint)
		if err != nil {
			return nil, nil, err
		}
		if !allowed {
			return nil, nil, fmt.Errorf("operator declined finding %s", fingerprint)
		}
		acknowledged = append(acknowledged, fingerprint)
		newConsent = append(newConsent, fingerprint)
	}
	return acknowledged, newConsent, nil
}
