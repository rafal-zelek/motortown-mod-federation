package vt

import (
	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
	"sort"
)

func sortFindings(f []security.Finding) {
	sort.Slice(f, func(i, j int) bool { return security.Fingerprint(f[i]) < security.Fingerprint(f[j]) })
}

type Comparison struct {
	Matched []security.Finding
	Stale   []security.Finding
	New     []security.Finding
	Missing []security.Finding
	Unknown bool
}

func Compare(report VTReport, snapshot []security.Finding) Comparison {
	var c Comparison
	if report.State != Clean && report.State != Findings {
		c.Unknown = true
		return c
	}
	current := map[string]security.Finding{}
	for _, f := range report.Findings {
		current[security.Fingerprint(f)] = f
	}
	seen := map[string]bool{}
	for _, old := range snapshot {
		if _, ok := current[security.Fingerprint(old)]; ok {
			c.Matched = append(c.Matched, old)
			seen[security.Fingerprint(old)] = true
			continue
		}
		stale := false
		for _, f := range report.Findings {
			if f.Provider == old.Provider && f.ArtifactSHA256 == old.ArtifactSHA256 && f.DetectorID == old.DetectorID {
				stale = true
				break
			}
		}
		if stale {
			c.Stale = append(c.Stale, old)
		} else {
			c.Missing = append(c.Missing, old)
		}
	}
	for _, f := range report.Findings {
		if !seen[security.Fingerprint(f)] {
			c.New = append(c.New, f)
		}
	}
	return c
}
