package security

import (
	"encoding/json"
	"strings"
	"testing"
)

func fixture() Finding {
	return Finding{Provider: "virustotal", ArtifactSHA256: strings.Repeat("a", 64), DetectorID: "engine", Category: "malicious", Engine: "Engine", EngineVersion: "1", Result: "Threat", ReportID: "report", ReportTimestamp: "2026-01-01T00:00:00Z"}
}
func TestFingerprintAndDisposition(t *testing.T) {
	f := fixture()
	id := Fingerprint(f)
	d := AuthorDisposition{FindingID: id, Claim: "likely_false_positive", Rationale: "reviewed", Evidence: []string{"analysis.txt"}}
	if e := ValidateDisposition(f, d); e != nil {
		t.Fatal(e)
	}
	f.Result = "New"
	if ValidateDisposition(f, d) == nil {
		t.Fatal("accepted changed result")
	}
	f = fixture()
	f.ArtifactSHA256 = ""
	if ValidateDisposition(f, d) == nil {
		t.Fatal("accepted missing hash")
	}
	f = fixture()
	d.Claim = "safe"
	if ValidateDisposition(f, d) == nil {
		t.Fatal("accepted unsupported claim")
	}
	d.Claim = "confirmed"
	d.Evidence = []string{""}
	if ValidateDisposition(f, d) == nil {
		t.Fatal("accepted empty evidence")
	}
}
func TestAckPreservesStatement(t *testing.T) {
	f := fixture()
	a := Attestation{Provider: f.Provider, ArtifactSHA256: f.ArtifactSHA256, Findings: []Finding{f}}
	if e := Acknowledge(&a, Fingerprint(f), "confirmed", "examined", nil); e != nil {
		t.Fatal(e)
	}
	if Fingerprint(a.Findings[0]) != Fingerprint(f) {
		t.Fatal("ACK changed statement")
	}
	b, _ := json.Marshal(a)
	if _, e := ParseAttestation(b); e != nil {
		t.Fatal(e)
	}
}
