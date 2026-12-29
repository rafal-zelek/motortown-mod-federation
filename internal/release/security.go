package release

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/archive"
	"github.com/rafal-zelek/motortown-mod-federation/internal/canonical"
	"github.com/rafal-zelek/motortown-mod-federation/internal/credentials"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
	"github.com/rafal-zelek/motortown-mod-federation/internal/vt"
)

type snapshot struct {
	Provider string       `json:"provider"`
	Records  []scanRecord `json:"records"`
}

type scanRecord struct {
	Report vt.VTReport      `json:"report"`
	Upload *vt.UploadResult `json:"upload,omitempty"`
}

func staticSecurity(root *manifest.ReleaseRoot, spec CreatorRelease, directory string, reserve func(string) error) error {
	if spec.Security.SBOM == "" && spec.Security.Provenance == "" && len(spec.Security.ScanAttestations) == 0 {
		return nil
	}
	root.Security = new(manifest.ReleaseSecurity)
	bind := func(filename string) (*manifest.ReleaseAsset, error) {
		name := filepath.Base(filename)
		if err := reserve(name); err != nil {
			return nil, err
		}
		target := filepath.Join(directory, name)
		if err := copyAsset(spec.resolve(filename), target); err != nil {
			return nil, err
		}
		info, err := archive.Digest(target)
		if err != nil {
			return nil, err
		}
		return &manifest.ReleaseAsset{Asset: name, SHA256: info.SHA256, Size: info.Size}, nil
	}
	var err error
	if spec.Security.SBOM != "" {
		root.Security.SBOM, err = bind(spec.Security.SBOM)
		if err != nil {
			return err
		}
	}
	if spec.Security.Provenance != "" {
		root.Security.Provenance, err = bind(spec.Security.Provenance)
		if err != nil {
			return err
		}
	}
	for _, spec := range spec.Security.ScanAttestations {
		binding, err := bind(spec.Report)
		if err != nil {
			return err
		}
		scan := manifest.ScanAttestation{Provider: spec.Provider, Mode: spec.Mode,
			ReportAsset: binding.Asset, ReportSHA256: binding.SHA256, ReportSize: binding.Size,
			CoversArtifacts: slices.Clone(spec.CoversArtifacts)}
		if scan.Mode == "" {
			scan.Mode = "advisory"
		}
		if err := addScan(root, directory, scan); err != nil {
			return err
		}
	}
	return nil
}

func scanBundle(ctx context.Context, root *manifest.ReleaseRoot, directory, mode string) (string, error) {
	if mode == "off" {
		return "skipped_by_policy", nil
	}
	key, _, err := credentials.Resolve(credentials.ServiceVT, "default")
	if err != nil && mode == "required" {
		return "failed", err
	}
	if len(key) == 0 && mode != "lookup-only" {
		if mode == "required" {
			return "failed", fmt.Errorf("VirusTotal policy requires credentials")
		}
		return "skipped_no_credentials", nil
	}
	defer clear(key)
	return collectVT(ctx, root, directory, mode, key, vt.Client{})
}

func collectVT(ctx context.Context, root *manifest.ReleaseRoot, directory, mode string, key credentials.Secret, client vt.Client) (string, error) {
	for _, asset := range releaseAssets(*root) {
		if asset.Asset == VTName {
			return "failed", fmt.Errorf("generated VirusTotal snapshot conflicts with declared asset %s", VTName)
		}
	}
	output := snapshot{Provider: "virustotal"}
	var covers []string
	status := "completed"
	for _, artifact := range root.Artifacts {
		covers = append(covers, artifact.Asset)
		report, lookupErr := client.GetFile(ctx, artifact.ArchiveSHA256, key)
		record := scanRecord{Report: report}
		if mode == "lookup-only" {
			switch report.State {
			case vt.NoCredential:
				status = "skipped_no_credentials"
			case vt.Unavailable:
				status = "report_unavailable"
			case vt.Absent:
				if status == "completed" {
					status = "report_absent"
				}
			}
		} else if lookupErr == nil && report.State == vt.Absent {
			result, err := client.ExecutePolicy(ctx, mode, filepath.Join(directory, artifact.Asset), key)
			if err != nil {
				if mode == "required" {
					return "failed", err
				}
				status = "failed"
			} else {
				if result.Upload.ArtifactSHA256 != artifact.ArchiveSHA256 {
					return "failed", fmt.Errorf("VirusTotal upload digest differs from release asset %s", artifact.Asset)
				}
				record.Upload = &result.Upload
				fresh, err := client.GetFile(ctx, artifact.ArchiveSHA256, key)
				if err == nil {
					record.Report = fresh
				}
				if record.Report.State != vt.Clean && record.Report.State != vt.Findings && status != "failed" {
					status = "pending_analysis"
				}
			}
		} else if lookupErr != nil {
			if mode == "required" {
				return "failed", lookupErr
			}
			status = "failed"
		}
		output.Records = append(output.Records, record)
	}
	data, err := canonical.JSON(output)
	if err != nil {
		return "failed", err
	}
	filename := filepath.Join(directory, VTName)
	if err := writeFile(filename, data); err != nil {
		return "failed", err
	}
	scan := manifest.ScanAttestation{Provider: "virustotal", Mode: "advisory", ReportAsset: VTName,
		ReportSHA256: digest(data), ReportSize: int64(len(data)), CoversArtifacts: covers}
	if err := addScan(root, directory, scan); err != nil {
		os.Remove(filename)
		return "failed", err
	}
	return status, nil
}

func addScan(root *manifest.ReleaseRoot, directory string, scan manifest.ScanAttestation) error {
	findings, covers, err := readScan(*root, directory, scan)
	if err != nil {
		return err
	}
	if root.Security == nil {
		root.Security = new(manifest.ReleaseSecurity)
	}
	if len(scan.CoversArtifacts) == 0 {
		scan.CoversArtifacts = covers
	}
	root.Security.ScanAttestations = append(root.Security.ScanAttestations, scan)
	for _, finding := range findings {
		index := slices.IndexFunc(root.Security.Findings, func(existing manifest.ReleaseFinding) bool {
			return existing.ID == finding.ID
		})
		if index < 0 {
			root.Security.Findings = append(root.Security.Findings, finding)
		} else {
			existing := root.Security.Findings[index]
			if existing.AuthorDisposition == nil {
				root.Security.Findings[index].AuthorDisposition = finding.AuthorDisposition
			} else if finding.AuthorDisposition != nil && !reflect.DeepEqual(existing.AuthorDisposition, finding.AuthorDisposition) {
				return fmt.Errorf("conflicting publisher dispositions for %s", finding.ID)
			}
		}
	}
	sort.Slice(root.Security.Findings, func(i, j int) bool {
		return root.Security.Findings[i].ID < root.Security.Findings[j].ID
	})
	return nil
}

func readScan(root manifest.ReleaseRoot, directory string, scan manifest.ScanAttestation) ([]manifest.ReleaseFinding, []string, error) {
	if scan.Provider != "virustotal" {
		covers := scan.CoversArtifacts
		if len(covers) == 0 {
			for _, artifact := range root.Artifacts {
				covers = append(covers, artifact.Asset)
			}
		}
		return nil, covers, nil
	}
	if scan.ReportSize > 8<<20 {
		return nil, nil, fmt.Errorf("VirusTotal snapshot exceeds size limit")
	}
	data, err := os.ReadFile(filepath.Join(directory, scan.ReportAsset))
	if err != nil {
		return nil, nil, err
	}
	var reports []vt.VTReport
	var normalized snapshot
	if err := json.Unmarshal(data, &normalized); err == nil && normalized.Provider == "virustotal" && len(normalized.Records) > 0 {
		for _, record := range normalized.Records {
			if record.Upload != nil && (record.Upload.ArtifactSHA256 != record.Report.ArtifactSHA256 || record.Upload.AnalysisID == "") {
				return nil, nil, fmt.Errorf("invalid VirusTotal submission metadata")
			}
			reports = append(reports, record.Report)
		}
	} else if attestation, err := security.ParseAttestation(data); err == nil && attestation.Provider == "virustotal" {
		state := vt.Clean
		if len(attestation.Findings) > 0 {
			state = vt.Findings
		}
		reports = append(reports, vt.VTReport{State: state, ArtifactSHA256: attestation.ArtifactSHA256, Findings: attestation.Findings})
	} else {
		report, err := vt.ParseReport(bytes.NewReader(data), "")
		if err != nil {
			return nil, nil, fmt.Errorf("parse VirusTotal snapshot %s: %w", scan.ReportAsset, err)
		}
		reports = append(reports, report)
	}
	var findings []manifest.ReleaseFinding
	var covers []string
	for _, report := range reports {
		var asset string
		for _, artifact := range root.Artifacts {
			if artifact.ArchiveSHA256 == report.ArtifactSHA256 {
				asset = artifact.Asset
				break
			}
		}
		if asset == "" {
			return nil, nil, fmt.Errorf("VirusTotal snapshot SHA-256 %s does not match a package ZIP", report.ArtifactSHA256)
		}
		if slices.Contains(covers, asset) {
			return nil, nil, fmt.Errorf("duplicate VirusTotal snapshot for %s", asset)
		}
		covers = append(covers, asset)
		switch report.State {
		case vt.Clean, vt.Findings, vt.Absent, vt.Unavailable, vt.NoCredential:
		default:
			return nil, nil, fmt.Errorf("invalid VirusTotal publisher report state %q", report.State)
		}
		if (len(report.Findings) > 0) != (report.State == vt.Findings) {
			return nil, nil, fmt.Errorf("VirusTotal snapshot findings contradict report state")
		}
		for _, finding := range report.Findings {
			if err := security.ValidateFinding(finding); err != nil {
				return nil, nil, err
			}
			if finding.Provider != "virustotal" || finding.ArtifactSHA256 != report.ArtifactSHA256 ||
				(report.ReportID != "" && finding.ReportID != report.ReportID) ||
				(report.ReportTimestamp != "" && finding.ReportTimestamp != report.ReportTimestamp) {
				return nil, nil, fmt.Errorf("VirusTotal finding differs from its report")
			}
			wire := manifest.ReleaseFinding{
				ID: security.Fingerprint(finding), Provider: finding.Provider, Artifact: asset, ArtifactSHA256: finding.ArtifactSHA256,
				DetectorID: finding.DetectorID, Engine: finding.Engine, EngineVersion: finding.EngineVersion,
				Category: finding.Category, Label: finding.Result, ReportID: finding.ReportID, ObservedAt: finding.ReportTimestamp,
			}
			if d := finding.AuthorDisposition; d != nil {
				if err := security.ValidateDisposition(finding, *d); err != nil {
					return nil, nil, err
				}
				wire.AuthorDisposition = &manifest.AuthorDisposition{Status: "acknowledged", Claim: d.Claim,
					Rationale: d.Rationale, Evidence: d.Evidence, ReviewedAt: d.ReviewedAt}
			}
			findings = append(findings, wire)
		}
	}
	sort.Strings(covers)
	if len(scan.CoversArtifacts) > 0 {
		expected := slices.Clone(scan.CoversArtifacts)
		sort.Strings(expected)
		if !slices.Equal(covers, expected) {
			return nil, nil, fmt.Errorf("snapshot %s digest does not match covers_artifacts", scan.ReportAsset)
		}
	}
	return findings, covers, nil
}

func verifyFindings(root manifest.ReleaseRoot, directory string) error {
	if root.Security == nil {
		return nil
	}
	expected := make(map[string]manifest.ReleaseFinding)
	for _, scan := range root.Security.ScanAttestations {
		findings, _, err := readScan(root, directory, scan)
		if err != nil {
			return err
		}
		for _, finding := range findings {
			expected[finding.ID] = finding
		}
	}
	for _, wire := range root.Security.Findings {
		finding := scannerFinding(wire)
		if err := security.ValidateFinding(finding); err != nil {
			return err
		}
		if d := wire.AuthorDisposition; d != nil {
			disposition := security.AuthorDisposition{FindingID: wire.ID, Claim: d.Claim, Rationale: d.Rationale,
				Evidence: d.Evidence, ReviewedAt: d.ReviewedAt}
			if err := security.ValidateDisposition(finding, disposition); err != nil {
				return err
			}
		}
		want, ok := expected[wire.ID]
		want.AuthorDisposition, wire.AuthorDisposition = nil, nil
		if !ok || !reflect.DeepEqual(want, wire) {
			return fmt.Errorf("finding %s differs from signed publisher snapshot", wire.ID)
		}
		delete(expected, wire.ID)
	}
	if len(expected) != 0 {
		return fmt.Errorf("release root omits findings from signed publisher snapshot")
	}
	return nil
}

func scannerFinding(wire manifest.ReleaseFinding) security.Finding {
	return security.Finding{
		Provider: wire.Provider, ArtifactSHA256: wire.ArtifactSHA256, DetectorID: wire.DetectorID,
		Category: wire.Category, Engine: wire.Engine, EngineVersion: wire.EngineVersion, Result: wire.Label,
		ReportID: wire.ReportID, ReportTimestamp: wire.ObservedAt,
	}
}

func Attest(ctx context.Context, directory string) (string, error) {
	root, err := Inspect(directory)
	if err != nil {
		return "", err
	}
	if _, err := verifyAssets(root, directory); err != nil {
		return "", err
	}
	if root.Signature != nil {
		return "", fmt.Errorf("release attest requires an unsigned release build")
	}
	status, err := scanBundle(ctx, &root, directory, "required")
	if err != nil {
		return status, err
	}
	return status, writeRelease(directory, root, nil)
}

func Ack(directory, id, claim, rationale string, evidence []string) error {
	root, err := Inspect(directory)
	if err != nil {
		return err
	}
	if root.Signature != nil {
		return fmt.Errorf("release ack requires an unsigned release build")
	}
	if _, err := verifyAssets(root, directory); err != nil {
		return err
	}
	if root.Security == nil {
		return fmt.Errorf("finding %s not found", id)
	}
	for i, entry := range root.Security.Findings {
		if entry.ID != id {
			continue
		}
		finding := scannerFinding(entry)
		report := security.Attestation{Findings: []security.Finding{finding}}
		if err := security.Acknowledge(&report, id, claim, rationale, evidence); err != nil {
			return err
		}
		d := report.Findings[0].AuthorDisposition
		d.ReviewedAt = time.Now().UTC().Format(time.RFC3339)
		root.Security.Findings[i].AuthorDisposition = &manifest.AuthorDisposition{
			Status: "acknowledged", Claim: d.Claim, Rationale: d.Rationale, Evidence: d.Evidence, ReviewedAt: d.ReviewedAt,
		}
		return writeRelease(directory, root, nil)
	}
	return fmt.Errorf("finding %s not found", id)
}
