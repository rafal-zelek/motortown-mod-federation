package commands

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/rafal-zelek/motortown-mod-federation/internal/lockfile"
	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
	"github.com/rafal-zelek/motortown-mod-federation/internal/resolver"
	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
	"github.com/rafal-zelek/motortown-mod-federation/internal/vt"
)

const reportAsset = "virustotal.attestation.json"

// scanFixture signs a scan report into the fixture's release 1.0.0 (index 0) or
// 1.1.0 (index 1), as mtmod bundle does, and returns the package digest. No
// report leaves the release unscanned.
func (r *fixtureRegistry) scanFixture(t *testing.T, index, engines int, flagged ...string) string {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	root, err := manifest.ParseRelease(r.assets[index*3+1])
	if err != nil {
		t.Fatal(err)
	}
	sha := root.Artifacts[0].ArchiveSHA256
	root.Security = nil
	if engines > 0 {
		report := vt.VTReport{State: vt.Clean, ArtifactSHA256: sha, ReportID: sha, ReportTimestamp: "2026-12-29T10:00:00Z", Engines: engines}
		root.Security = &manifest.ReleaseSecurity{}
		for _, engine := range flagged {
			finding := security.Finding{Provider: "virustotal", ArtifactSHA256: sha, DetectorID: engine, Category: "malicious",
				Engine: engine, Result: "Trojan." + engine, ReportID: sha, ReportTimestamp: report.ReportTimestamp}
			report.State, report.Findings = vt.Findings, append(report.Findings, finding)
			root.Security.Findings = append(root.Security.Findings, manifest.ReleaseFinding{
				ID: security.Fingerprint(finding), Provider: finding.Provider, Artifact: "demo.zip", ArtifactSHA256: sha,
				DetectorID: engine, Engine: engine, Category: finding.Category, Label: finding.Result, ReportID: sha, ObservedAt: finding.ReportTimestamp,
			})
		}
		data, err := json.Marshal(map[string]any{"provider": "virustotal", "records": []any{map[string]any{"report": report}}})
		if err != nil {
			t.Fatal(err)
		}
		root.Security.ScanAttestations = []manifest.ScanAttestation{{Provider: "virustotal", Mode: "advisory", ReportAsset: reportAsset,
			ReportSHA256: hash(data), ReportSize: int64(len(data)), CoversArtifacts: []string{"demo.zip"}}}
		r.assets[100+index] = data
		r.releases[index].Assets = append(r.releases[index].Assets, fixtureAsset{100 + index, reportAsset})
	}
	data, err := manifest.CanonicalRelease(root)
	if err != nil {
		t.Fatal(err)
	}
	r.assets[index*3+1] = data
	r.assets[index*3+2] = ed25519.Sign(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)), data)
	return sha
}

func readPin(t *testing.T, project string) manifest.LockedPackage {
	t.Helper()
	lock, err := lockfile.Decode(mustRead(t, strings.TrimSuffix(project, ".toml")+".lock"))
	if err != nil || len(lock.Packages) != 1 {
		t.Fatalf("lock %+v, %v", lock, err)
	}
	return lock.Packages[0]
}

func readPolicy(t *testing.T, project string) manifest.SecurityPolicy {
	t.Helper()
	parsed, err := manifest.ParseProject(mustRead(t, project))
	if err != nil {
		t.Fatal(err)
	}
	return parsed.Dependencies[fixtureID].Security
}

// newServer copies the profile and its lock to an empty server, as a container
// deployment does.
func newServer(t *testing.T, project string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"server.toml", "server.lock"} {
		if err := os.WriteFile(filepath.Join(dir, name), mustRead(t, filepath.Join(filepath.Dir(project), name)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "server.toml")
}

func demo(version string) resolver.SourceSelector {
	return resolver.SourceSelector{RepositoryURL: fixtureRepo, PackagePath: "runtime", Selector: version}
}

func TestCleanScanInstallsWithOneLine(t *testing.T) {
	svc, registry, project := newFixture(t)
	sha := registry.scanFixture(t, 0, 70)
	var output bytes.Buffer
	svc.Allow, svc.Output = nil, &output
	if err := svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}); err != nil {
		t.Fatal(err)
	}
	want := "VirusTotal: 0 of 70 engines flag this package (scanned 2026-12-29) https://www.virustotal.com/gui/file/" + sha + "\n"
	if !strings.Contains(output.String(), want) || strings.Count(output.String(), "VirusTotal") != 1 {
		t.Fatalf("output %q", output.String())
	}
	if pin := readPin(t, project); pin.Scan != scanClean {
		t.Fatalf("locked scan %q", pin.Scan)
	}
	if err := svc.Install(t.Context(), newServer(t, project), true); err != nil {
		t.Fatal(err)
	}
}

func TestChangedScanReportIsRejected(t *testing.T) {
	svc, registry, project := newFixture(t)
	registry.scanFixture(t, 0, 70)
	registry.assets[100] = bytes.Replace(registry.assets[100], []byte("70"), []byte("99"), 1)
	if err := svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}); err == nil || !strings.Contains(err.Error(), "does not match signed size or SHA-256") {
		t.Fatalf("changed report: %v", err)
	}
}

func TestScanDecisions(t *testing.T) {
	for _, test := range []struct {
		name    string
		engines int
		flagged []string
		scan    string
		refusal []string
	}{
		{"no scan", 0, nil, scanNone, []string{"publisher.demo@1.0.0 has no VirusTotal scan result", "gui/home/upload", "Nothing was installed", "--allow no-scan"}},
		{"one engine", 70, []string{"First"}, scanFlagged, []string{"is flagged on VirusTotal", "First: Trojan.First (malicious)", "Nothing was installed"}},
		{"two engines", 70, []string{"First", "Second"}, scanFlagged, []string{"First: Trojan.First (malicious)", "Second: Trojan.Second (malicious)"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			svc, registry, project := newFixture(t)
			sha := registry.scanFixture(t, 0, test.engines, test.flagged...)
			before := mustRead(t, project)
			svc.Allow = nil
			refused := svc.Add(t.Context(), project, demo("1.0.0"), Overrides{})
			for _, want := range test.refusal {
				if refused == nil || !strings.Contains(refused.Error(), want) {
					t.Fatalf("missing %q in %v", want, refused)
				}
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(project), "mods")); !os.IsNotExist(err) || !bytes.Equal(before, mustRead(t, project)) {
				t.Fatalf("a refused add changed something: %v", err)
			}
			allow := allowValues(refused)
			if len(allow) != 1 {
				t.Fatalf("expected one --allow value: %v", refused)
			}
			svc.Allow = allow
			if err := svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}); err != nil {
				t.Fatal(err)
			}
			policy, pin := readPolicy(t, project), readPin(t, project)
			if pin.Scan != test.scan || len(policy.AcknowledgeFindings) != len(test.flagged) ||
				slices.Equal(policy.AllowUnscanned, []string{sha}) != (test.engines == 0) {
				t.Fatalf("policy %+v, locked scan %q", policy, pin.Scan)
			}

			// The recorded decision is all that CI needs.
			svc.Allow = nil
			for _, locked := range []bool{true, false} {
				if err := svc.Install(t.Context(), newServer(t, project), locked); err != nil {
					t.Fatalf("install --locked=%t: %v", locked, err)
				}
			}

			// Without it, the lock alone is not a decision.
			server := newServer(t, project)
			edited, err := manifest.ParseProject(mustRead(t, server))
			if err != nil {
				t.Fatal(err)
			}
			dependency := edited.Dependencies[fixtureID]
			dependency.Security = manifest.SecurityPolicy{}
			edited.Dependencies[fixtureID] = dependency
			data, err := toml.Marshal(edited)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(server, data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := svc.Install(t.Context(), server, true); err == nil || !strings.Contains(err.Error(), "run mtpm install --allow "+allow[0]) {
				t.Fatalf("locked install without a recorded decision: %v", err)
			}
		})
	}
}

func TestDecisionDoesNotCoverNewVersion(t *testing.T) {
	for _, test := range []struct {
		name    string
		flagged []string
	}{{"no scan", nil}, {"flagged", []string{"First"}}} {
		t.Run(test.name, func(t *testing.T) {
			svc, registry, project := newFixture(t)
			for index := range 2 {
				registry.scanFixture(t, index, 70*len(test.flagged), test.flagged...)
			}
			svc.Allow = nil
			svc.Allow = allowValues(svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}))
			if err := svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}); err != nil {
				t.Fatal(err)
			}
			if test.flagged == nil {
				svc.Allow = nil // no-scan names no package, so only the record could carry over
			}
			before := mustRead(t, project)
			err := svc.UpdateTo(t.Context(), project, fixtureID, "1.1.0")
			if err == nil || !strings.Contains(err.Error(), "publisher.demo@1.1.0") || !bytes.Equal(before, mustRead(t, project)) {
				t.Fatalf("the old decision covered a new package: %v", err)
			}
			svc.Allow = allowValues(err)
			if err := svc.UpdateTo(t.Context(), project, fixtureID, "1.1.0"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// An older mtpm wrote neither the scan nor a decision about a missing one.
func TestOlderLockCountsAsDecision(t *testing.T) {
	svc, registry, project := newFixture(t)
	sha := registry.scanFixture(t, 0, 0)
	registry.scanFixture(t, 1, 0)
	if err := svc.Add(t.Context(), project, demo("1.0.0"), Overrides{}); err != nil {
		t.Fatal(err)
	}
	old := newServer(t, project)
	desired := string(mustRead(t, old))
	at := strings.Index(desired, "allow_unscanned")
	if at < 0 {
		t.Fatalf("no recorded decision in %s", desired)
	}
	end := at + strings.Index(desired[at:], "\n") + 1
	lockPath := strings.TrimSuffix(old, ".toml") + ".lock"
	lock := strings.Replace(string(mustRead(t, lockPath)), "scan = 'none'\n", "", 1)
	if strings.Contains(lock, "scan = ") {
		t.Fatalf("lock still records a scan: %s", lock)
	}
	for name, data := range map[string]string{old: desired[:at] + desired[end:], lockPath: lock} {
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var output bytes.Buffer
	svc.Allow, svc.Output = nil, &output
	const notice = "allowed because the lock file of an older mtpm already contains this exact package"
	if err := svc.Install(t.Context(), old, true); err != nil || strings.Count(output.String(), notice) != 1 {
		t.Fatalf("locked install: %v, output %q", err, output.String())
	}
	if string(mustRead(t, lockPath)) != lock || len(readPolicy(t, old).AllowUnscanned) != 0 {
		t.Fatal("--locked wrote the profile or the lock")
	}
	if err := svc.UpdateTo(t.Context(), old, fixtureID, "1.1.0"); err == nil || !strings.Contains(err.Error(), "--allow no-scan") {
		t.Fatalf("the older lock covered a new package: %v", err)
	}
	// The next unlocked install turns it into a recorded decision.
	if err := svc.Install(t.Context(), old, false); err != nil {
		t.Fatal(err)
	}
	if policy := readPolicy(t, old); !slices.Equal(policy.AllowUnscanned, []string{sha}) || readPin(t, old).Scan != scanNone {
		t.Fatalf("decision not recorded: %+v", policy)
	}
	output.Reset()
	if err := svc.Install(t.Context(), newServer(t, old), true); err != nil || strings.Contains(output.String(), notice) {
		t.Fatalf("after the record: %v, output %q", err, output.String())
	}
}
