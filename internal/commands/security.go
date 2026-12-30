package commands

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/compatibility"
	"github.com/rafal-zelek/motortown-mod-federation/internal/github"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
	"github.com/rafal-zelek/motortown-mod-federation/internal/termtext"
	"github.com/rafal-zelek/motortown-mod-federation/internal/vt"
)

// NoScan is the --allow value that accepts packages without a scan result.
const NoScan = "no-scan"

// UnknownBuild is the --allow value that accepts packages which were not tested
// with the installed game client, where strict compatibility refuses them.
const UnknownBuild = "unknown-build"

// Scan results recorded in the lock.
const (
	scanClean   = "clean"
	scanFlagged = "flagged"
	scanNone    = "none"
)

// verdict is the result of reviewing the scan of one package.
type verdict struct {
	scan         string
	acknowledged []string
	// newFindings and newUnscanned are decisions the profile does not hold yet.
	newFindings  []string
	newUnscanned bool
	// report and findings are what the decision is based on, and open the
	// fingerprints that nobody accepted.
	report   *vt.VTReport
	findings []security.Finding
	open     []string
	// refusal explains why the package may not be installed, and allow is the
	// --allow value that accepts it.
	refusal, allow string
}

// blocked collects the packages that need a decision, so that the operator can
// take all of them at once.
type blocked struct {
	reasons, allow []string
}

func (b *blocked) add(v verdict) {
	if v.refusal == "" {
		return
	}
	b.reasons = append(b.reasons, v.refusal)
	if !slices.Contains(b.allow, v.allow) {
		b.allow = append(b.allow, v.allow)
	}
}

// err names the flags to rerun with. Only a command that writes the profile can
// record the decision.
func (b *blocked) err(writes bool) error {
	if len(b.reasons) == 0 {
		return nil
	}
	flags := " --allow " + strings.Join(b.allow, " --allow ")
	rerun := "run the same command again with" + flags
	if !writes {
		rerun = "run mtpm install" + flags + "\nThat records the decision in the settings file and the lock file, and this command then passes"
	}
	return fmt.Errorf("%s\nNothing was installed. To accept this anyway, %s", strings.Join(b.reasons, "\n"), rerun)
}

// reviewBuild decides if a package may be installed for a client EXE that it was
// not tested with. It returns the decision to record, if there is a new one.
func (s Service) reviewBuild(global, local manifest.SecurityPolicy, strict bool, name, sha string, rating compatibility.CompatibilityResult) (string, verdict) {
	decision := strings.ToLower(sha) + ":" + rating.UntestedEXE
	switch {
	case slices.Contains(global.AllowUnknownBuild, decision) || slices.Contains(local.AllowUnknownBuild, decision):
	case slices.Contains(s.Allow, UnknownBuild):
		return decision, verdict{}
	case strict:
		return "", verdict{allow: UnknownBuild, refusal: fmt.Sprintf("%s: compatibility %s: %s.\n  Look for a version of the mod that was tested with it", termtext.Line(name), rating.Status, rating.Reason)}
	}
	return "", verdict{}
}

// review shows the scan result of one package and decides if it may be
// installed. pin is the lock entry for the same package bytes, or nil.
func (s Service) review(ctx context.Context, global, local manifest.SecurityPolicy, release *github.Resolved, pin *manifest.LockedPackage, details bool) (verdict, error) {
	sha := strings.ToLower(release.Artifact.ArchiveSHA256)
	var signed []security.Finding
	comments := make(map[string]string)
	if release.Root.Security != nil {
		for _, wire := range release.Root.Security.Findings {
			if wire.Artifact != release.Artifact.Asset || !strings.EqualFold(wire.ArtifactSHA256, sha) {
				continue
			}
			finding := security.Finding{
				Provider: wire.Provider, ArtifactSHA256: sha, DetectorID: wire.DetectorID,
				Category: wire.Category, Engine: wire.Engine, EngineVersion: wire.EngineVersion,
				Result: wire.Label, ReportID: wire.ReportID, ReportTimestamp: wire.ObservedAt,
			}
			signed = append(signed, finding)
			if d := wire.AuthorDisposition; d != nil {
				comments[security.Fingerprint(finding)] = fmt.Sprintf("%s (%s)", d.Claim, d.Rationale)
			}
		}
	}
	published := release.Scan
	if published == nil && len(signed) > 0 {
		published = &vt.VTReport{State: vt.Findings, ArtifactSHA256: sha, ReportTimestamp: signed[0].ReportTimestamp}
	}
	if release.Scan != nil {
		for _, finding := range release.Scan.Findings {
			if !slices.ContainsFunc(signed, func(f security.Finding) bool {
				return security.Fingerprint(f) == security.Fingerprint(finding)
			}) {
				signed = append(signed, finding)
			}
		}
	}

	client := vt.Client{}
	if s.VT != nil {
		client = *s.VT
	}
	own, err := client.GetFile(ctx, sha, s.VTKey)
	if ctx.Err() != nil {
		return verdict{}, ctx.Err()
	}
	if err != nil {
		s.printf("Your own VirusTotal lookup failed: %v\n", err)
	}
	// Supersede publisher evidence only with a strictly newer analysis.
	active, shown := signed, published
	if own.Conclusive() {
		ownTime, _ := time.Parse(time.RFC3339, own.ReportTimestamp)
		older := func(timestamp string) bool {
			observed, err := time.Parse(time.RFC3339, timestamp)
			return err == nil && ownTime.After(observed)
		}
		publishedLater := func() bool {
			observed, err := time.Parse(time.RFC3339, published.ReportTimestamp)
			return err == nil && observed.After(ownTime)
		}
		active = slices.DeleteFunc(slices.Clone(signed), func(f security.Finding) bool {
			return f.Provider == "virustotal" && older(f.ReportTimestamp)
		})
		if published == nil || !publishedLater() {
			shown = &own
		}
		for _, finding := range own.Findings {
			if !slices.ContainsFunc(active, func(f security.Finding) bool {
				return security.Fingerprint(f) == security.Fingerprint(finding)
			}) {
				active = append(active, finding)
			}
		}
	}

	result := verdict{scan: scanNone, report: shown, findings: active}
	if shown != nil {
		result.scan = scanClean
		if len(active) > 0 {
			result.scan = scanFlagged
		}
		line := *shown
		line.ArtifactSHA256, line.Findings = sha, active
		s.printf("%s\n", line.Summary())
	} else {
		s.printf("VirusTotal: no scan result for this package %s\n", vt.Link(sha))
	}
	list := findingList(active, comments)
	available := make(map[string]bool)
	for _, finding := range active {
		available[security.Fingerprint(finding)] = true
	}
	if details {
		for _, line := range list {
			s.printf("%s\n", line)
		}
		if len(available) > 0 {
			s.printf("  fingerprint: %s\n", security.Combined(slices.Collect(maps.Keys(available))))
		}
		return result, nil
	}
	if !own.Conclusive() && (global.RequireIndependent || local.RequireIndependent) {
		return result, fmt.Errorf("independent VirusTotal report required (state %s)", own.State)
	}

	name := release.Package.ID + "@" + release.Package.Version
	// An mtpm that did not require a scan wrote this lock entry. Installing
	// those bytes was the operator's decision.
	migrated := pin != nil && pin.Scan == ""
	if result.scan == scanNone {
		switch {
		case slices.Contains(global.AllowUnscanned, sha) || slices.Contains(local.AllowUnscanned, sha):
		case slices.Contains(s.Allow, NoScan):
			result.newUnscanned = true
		case migrated:
			s.printf("%s has no scan result; allowed because the lock file of an older mtpm already contains this exact package\n", name)
			result.newUnscanned = true
		default:
			download := release.ArchiveURL
			if !strings.HasSuffix(download, "/"+release.Artifact.Asset) {
				download += " (contains " + release.Artifact.Asset + ")"
			}
			result.allow = NoScan
			result.refusal = fmt.Sprintf("%s has no VirusTotal scan result.\n  Look it up: %s\n  Or upload it yourself at https://www.virustotal.com/gui/home/upload\n  Download: %s",
				termtext.Line(name), vt.Link(sha), termtext.Line(download))
		}
		return result, nil
	}

	var open []string
	for _, fingerprint := range slices.Sorted(maps.Keys(available)) {
		if slices.Contains(global.AcknowledgeFindings, fingerprint) || slices.Contains(local.AcknowledgeFindings, fingerprint) {
			result.acknowledged = append(result.acknowledged, fingerprint)
		} else if migrated && slices.Contains(pin.AcknowledgedFindings, fingerprint) {
			result.acknowledged = append(result.acknowledged, fingerprint)
			result.newFindings = append(result.newFindings, fingerprint)
		} else {
			open = append(open, fingerprint)
		}
	}
	if len(open) == 0 {
		return result, nil
	}
	result.open = open
	all := security.Combined(open)
	if slices.Contains(s.Allow, all) || !slices.ContainsFunc(open, func(f string) bool { return !slices.Contains(s.Allow, f) }) {
		result.newFindings = append(result.newFindings, open...)
		result.acknowledged = slices.Sorted(maps.Keys(available))
		return result, nil
	}
	result.allow = all
	result.refusal = fmt.Sprintf("%s is flagged on VirusTotal:\n%s\n  Report: %s",
		termtext.Line(name), strings.Join(list, "\n"), vt.Link(sha))
	return result, nil
}

// findingList describes each finding on one line. The text is the publisher's
// or the scanner's, so it is made safe before lines are joined.
func findingList(findings []security.Finding, comments map[string]string) []string {
	var lines []string
	for _, finding := range findings {
		line := fmt.Sprintf("  %s: %s (%s)", finding.Engine, finding.Result, finding.Category)
		if comment := comments[security.Fingerprint(finding)]; comment != "" {
			line += "; the author says: " + comment
		}
		lines = append(lines, termtext.Line(line))
	}
	return lines
}
