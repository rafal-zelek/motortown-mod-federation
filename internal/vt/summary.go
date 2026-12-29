package vt

import (
	"fmt"
	"sort"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
)

func sortFindings(f []security.Finding) {
	sort.Slice(f, func(i, j int) bool { return security.Fingerprint(f[i]) < security.Fingerprint(f[j]) })
}

// Link is the public report page of a file, which needs no account.
func Link(sha string) string { return "https://www.virustotal.com/gui/file/" + sha }

// Conclusive reports whether the report is a dated result of a finished scan.
func (r VTReport) Conclusive() bool {
	_, err := time.Parse(time.RFC3339, r.ReportTimestamp)
	return err == nil && (r.State == Clean || r.State == Findings)
}

// Summary describes a conclusive report in one line, with its link.
func (r VTReport) Summary() string {
	flagged := make(map[string]bool)
	for _, finding := range r.Findings {
		flagged[finding.Engine] = true
	}
	count, noun, verb := fmt.Sprint(len(flagged)), "engines", "flag"
	if len(flagged) == 1 {
		verb = "flags"
	}
	switch {
	case r.Engines >= len(flagged) && r.Engines > 0:
		count += fmt.Sprintf(" of %d", r.Engines)
	case len(flagged) == 0:
		count = "no"
	case len(flagged) == 1:
		noun = "engine"
	}
	date := r.ReportTimestamp
	if parsed, err := time.Parse(time.RFC3339, date); err == nil {
		date = parsed.UTC().Format(time.DateOnly)
	}
	return fmt.Sprintf("VirusTotal: %s %s %s this package (scanned %s) %s", count, noun, verb, date, Link(r.ArtifactSHA256))
}
