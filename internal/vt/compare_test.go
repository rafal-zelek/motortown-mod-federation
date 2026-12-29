package vt

import (
	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
	"testing"
)

func TestCompare(t *testing.T) {
	f := security.Finding{Provider: "virustotal", ArtifactSHA256: "a", DetectorID: "E", Result: "old", ReportID: "r", ReportTimestamp: "t"}
	c := Compare(VTReport{State: Findings, Findings: []security.Finding{f}}, []security.Finding{f})
	if len(c.Matched) != 1 {
		t.Fatal("match")
	}
	g := f
	g.Result = "new"
	c = Compare(VTReport{State: Findings, Findings: []security.Finding{g}}, []security.Finding{f})
	if len(c.Stale) != 1 || len(c.New) != 1 {
		t.Fatal("changed detector result")
	}
	c = Compare(VTReport{State: Clean}, []security.Finding{f})
	if len(c.Missing) != 1 {
		t.Fatal("missing")
	}
	c = Compare(VTReport{State: Unavailable}, []security.Finding{f})
	if !c.Unknown || len(c.Missing) > 0 {
		t.Fatal("unavailable cannot imply removed finding")
	}
}
