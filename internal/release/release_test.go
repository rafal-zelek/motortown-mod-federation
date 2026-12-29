package release

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rafal-zelek/motortown-mod-federation/internal/canonical"
	"github.com/rafal-zelek/motortown-mod-federation/internal/credentials"
	"github.com/rafal-zelek/motortown-mod-federation/internal/install"
	"github.com/rafal-zelek/motortown-mod-federation/internal/ownership"
	"github.com/rafal-zelek/motortown-mod-federation/internal/security"
	"github.com/rafal-zelek/motortown-mod-federation/internal/signing"
	"github.com/rafal-zelek/motortown-mod-federation/internal/vt"
)

func releaseFixture(t *testing.T) (CreatorRelease, string) {
	t.Helper()
	directory := t.TempDir()
	input := filepath.Join(directory, "dist")
	commit := strings.Repeat("a", 40)
	spec := CreatorRelease{Schema: "motortown/release/v1", base: directory}
	spec.Release.Version = "1.0.0"
	spec.Release.Tag = "v1.0.0"
	spec.Release.Commit, spec.Release.SourceSnapshot = commit, commit
	spec.Release.Repository = "example/mods"
	spec.Bundle.VT, spec.Bundle.Sign = "off", "required"
	for _, name := range []string{"alpha", "beta"} {
		root := filepath.Join(input, name)
		if err := os.MkdirAll(root, 0755); err != nil {
			t.Fatal(err)
		}
		filename := filepath.Join(directory, name+".toml")
		manifestText := fmt.Sprintf(`schema = "motortown/package/v1"
id = "example.%s"
version = "1.0.0"
tested_builds = ["0.7.21-B1194"]

[engine]
game = "MotorTown"

[[compatibility]]
min_build = "0.7.21-B1100"
max_build = "0.7.21-B1199"
status = "supported"

[[managed_paths]]
source = "payload.txt"
target = "plugins/%s.txt"
strategy = "file"
`, name, name)
		if name == "alpha" {
			manifestText += "\n[dependencies]\n\"example.beta\" = \"1.0.0\"\n"
		}
		mustWrite(t, filename, []byte(manifestText))
		mustWrite(t, filepath.Join(root, "payload.txt"), []byte(name))
		spec.Artifacts = append(spec.Artifacts, ArtifactSpec{SourceRoot: root, PackageManifest: filename,
			Asset: name + ".zip", PackagePath: name})
	}
	return spec, input
}

func mustWrite(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func testKey(t *testing.T) (string, *signing.Keyring) {
	t.Helper()
	filename := filepath.Join(t.TempDir(), "test.seed")
	seed := bytes.Repeat([]byte{0x42}, 32)
	mustWrite(t, filename, seed)
	public, err := signing.PublicKey(seed)
	if err != nil {
		t.Fatal(err)
	}
	keyring := &signing.Keyring{Revision: 1, Keys: []signing.Key{{
		ID: signing.KeyID(public), PublicKey: public, Repository: "https://github.com/example/mods",
		Status: signing.Active, IntroducedRevision: 1,
	}}}
	return filename, keyring
}

func TestBundleAndVerifyMultiPackage(t *testing.T) {
	spec, input := releaseFixture(t)
	keyFile, keyring := testKey(t)
	spec.Bundle.Sign = "required"
	output := filepath.Join(input, "release")
	extra := filepath.Join(input, "undeclared.zip")
	mustWrite(t, extra, []byte("stray file"))
	if _, err := Bundle(context.Background(), input, spec, BundleOptions{KeyFile: keyFile}); err == nil || !strings.Contains(err.Error(), "undeclared") {
		t.Fatalf("undeclared input: %v", err)
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	result, err := Bundle(context.Background(), input, spec, BundleOptions{KeyFile: keyFile})
	if err != nil {
		t.Fatal(err)
	}
	if result.SignStatus != "signed" || result.VTStatus != "skipped_by_policy" {
		t.Fatalf("unexpected bundle statuses %+v", result)
	}
	verified, err := Verify(result.ReleaseRootPath, keyring)
	if err != nil || len(verified.Packages) != 2 {
		t.Fatalf("verify: %+v %v", verified, err)
	}
	if _, err := Diff(result.ReleaseRootPath, result.ReleaseRootPath, keyring); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(output, "beta.zip")
	mustWrite(t, archive, []byte("changed asset"))
	if _, err := Verify(result.ReleaseRootPath, keyring); err == nil || !strings.Contains(err.Error(), "signed SHA-256") {
		t.Fatalf("changed archive accepted: %v", err)
	}
	if _, err := Diff(result.ReleaseRootPath, result.ReleaseRootPath, keyring); err == nil {
		t.Fatal("diff accepted changed asset")
	}
}

func TestValidateInconsistentPackageAndBreakingContract(t *testing.T) {
	spec, _ := releaseFixture(t)
	filename := spec.Artifacts[0].PackageManifest
	original, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	bad := bytes.Replace(original, []byte("example.beta\" = \"1.0.0"), []byte("example.beta\" = \"1.0.1"), 1)
	mustWrite(t, filename, bad)
	if _, err := Validate(spec, BundleOptions{}); err == nil || !strings.Contains(err.Error(), "requires example.beta@1.0.1") {
		t.Fatalf("inconsistent release: %v", err)
	}
	previous := filepath.Join(t.TempDir(), "previous.toml")
	mustWrite(t, previous, original)
	narrow := bytes.Replace(original, []byte("B1199"), []byte("B1198"), 1)
	narrow = bytes.Replace(narrow, []byte("version = \"1.0.0\""), []byte("version = \"1.0.1\""), 1)
	mustWrite(t, filename, narrow)
	if _, err := Validate(spec, BundleOptions{Previous: previous}); err == nil || !strings.Contains(err.Error(), "2.0.0") {
		t.Fatalf("insufficient bump accepted: %v", err)
	}
	narrow = bytes.Replace(narrow, []byte("version = \"1.0.1\""), []byte("version = \"2.0.0\""), 1)
	mustWrite(t, filename, narrow)
	if _, err := Validate(spec, BundleOptions{Previous: previous}); err != nil {
		t.Fatal(err)
	}
}

func TestPublisherFindingAckAndSign(t *testing.T) {
	spec, _ := releaseFixture(t)
	keyFile, trust := testKey(t)
	root, err := Validate(spec, BundleOptions{})
	if err != nil {
		t.Fatal(err)
	}
	artifact := root.Artifacts[0]
	finding := security.Finding{Provider: "virustotal", ArtifactSHA256: artifact.ArchiveSHA256, DetectorID: "scanner-a",
		Category: "malicious", Engine: "Scanner A", EngineVersion: "1.0", Result: "Synthetic fixture",
		ReportID: artifact.ArchiveSHA256, ReportTimestamp: "2026-12-29T11:00:00Z"}
	attestation, err := canonical.JSON(security.Attestation{
		Provider: "virustotal", ArtifactSHA256: artifact.ArchiveSHA256, Findings: []security.Finding{finding},
	})
	if err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(spec.base, "scan.json")
	mustWrite(t, report, attestation)
	spec.Security.ScanAttestations = []ScanSpec{{Provider: "virustotal", Report: report}}
	result, err := Build(spec, BundleOptions{})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Dir(result.ReleaseRootPath)
	id := security.Fingerprint(finding)
	if err := Ack(path, id, "likely_false_positive", "Synthetic detector fixture", []string{"source-review"}); err != nil {
		t.Fatal(err)
	}
	if err := Sign(path, spec, keyFile); err != nil {
		t.Fatal(err)
	}
	built, err := Verify(result.ReleaseRootPath, trust)
	if err != nil {
		t.Fatal(err)
	}
	got := built.Root.Security.Findings[0]
	if got.ArtifactSHA256 != finding.ArtifactSHA256 || got.Category != finding.Category || got.AuthorDisposition.Claim != "likely_false_positive" ||
		got.AuthorDisposition.Status != "acknowledged" || got.AuthorDisposition.ReviewedAt == "" {
		t.Fatalf("invalid finding after ACK %+v", got)
	}
	if _, err := Diff(result.ReleaseRootPath, result.ReleaseRootPath, &signing.Keyring{}); err == nil {
		t.Fatal("diff accepted an untrusted release")
	}
}

func TestReleaseAllowsAlternativePackageTargets(t *testing.T) {
	spec, input := releaseFixture(t)
	alpha, err := os.ReadFile(spec.Artifacts[0].PackageManifest)
	if err != nil {
		t.Fatal(err)
	}
	beta, err := os.ReadFile(spec.Artifacts[1].PackageManifest)
	if err != nil {
		t.Fatal(err)
	}
	beta = bytes.Replace(beta, []byte("plugins/beta.txt"), []byte("plugins/alpha.txt"), 1)
	mustWrite(t, spec.Artifacts[1].PackageManifest, beta)
	if _, err := Validate(spec, BundleOptions{}); err == nil || !strings.Contains(err.Error(), "ownership conflict") {
		t.Fatalf("dependency closure with competing packages: %v", err)
	}
	alpha, _, _ = bytes.Cut(alpha, []byte("[dependencies]"))
	mustWrite(t, spec.Artifacts[0].PackageManifest, alpha)
	key, ring := testKey(t)
	result, err := Bundle(context.Background(), input, spec, BundleOptions{KeyFile: key})
	if err != nil {
		t.Fatal(err)
	}
	verified, err := Verify(result.ReleaseRootPath, ring)
	if err != nil {
		t.Fatal(err)
	}
	targetRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := install.Target{Root: targetRoot}
	var packages []install.Package
	for _, artifact := range verified.Root.Artifacts {
		archive, err := install.VerifyArchive(filepath.Join(filepath.Dir(result.ReleaseRootPath), artifact.Asset), artifact)
		if err != nil {
			t.Fatal(err)
		}
		pkg := install.Package{Archive: archive}
		if _, _, err := install.Preview(context.Background(), target, []install.Package{pkg}, nil, ownership.Index{}); err != nil {
			t.Fatalf("select only %s: %v", artifact.PackageID, err)
		}
		packages = append(packages, pkg)
	}
	if len(packages) != 2 {
		t.Fatal("expected both selectable packages")
	}
	if _, _, err := install.Preview(context.Background(), target, packages, nil, ownership.Index{}); err == nil || !strings.Contains(err.Error(), "ownership conflict") {
		t.Fatalf("co-installing competing alternatives: %v", err)
	}
}

func TestLookupOnlyAttestationRecordsUnknownWithoutUpload(t *testing.T) {
	for _, test := range []struct {
		name       string
		key        credentials.Secret
		httpStatus int
		wantState  vt.State
		wantStatus string
	}{
		{"missing key", nil, 0, vt.NoCredential, "skipped_no_credentials"},
		{"missing report", credentials.Secret("test-key"), http.StatusNotFound, vt.Absent, "report_absent"},
		{"provider rate limit", credentials.Secret("test-key"), http.StatusTooManyRequests, vt.Unavailable, "report_unavailable"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, "/api/v3/files/") {
					t.Errorf("lookup-only sent %s %s", r.Method, r.URL.Path)
					http.Error(w, "unexpected method", http.StatusBadRequest)
					return
				}
				w.WriteHeader(test.httpStatus)
			}))
			defer server.Close()
			spec, _ := releaseFixture(t)
			spec.Bundle.VT = "lookup-only"
			result, err := Build(spec, BundleOptions{})
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Dir(result.ReleaseRootPath)
			root, err := Inspect(dir)
			if err != nil {
				t.Fatal(err)
			}
			status, err := collectVT(context.Background(), &root, dir, spec.Bundle.VT, test.key, vt.Client{BaseURL: server.URL})
			if err != nil || status != test.wantStatus {
				t.Fatalf("status %s, error %v", status, err)
			}
			expectedCalls := int32(len(root.Artifacts))
			if len(test.key) == 0 {
				expectedCalls = 0
			}
			if calls.Load() != expectedCalls {
				t.Fatalf("sent %d requests, wanted %d", calls.Load(), expectedCalls)
			}
			data, err := os.ReadFile(filepath.Join(dir, VTName))
			if err != nil {
				t.Fatal(err)
			}
			var records snapshot
			if err := json.Unmarshal(data, &records); err != nil {
				t.Fatal(err)
			}
			if len(records.Records) != len(root.Artifacts) {
				t.Fatalf("snapshot lacks per-artifact records: %+v", records)
			}
			for _, record := range records.Records {
				if record.Upload != nil || record.Report.State != test.wantState || len(record.Report.Findings) != 0 {
					t.Fatalf("unexpected report %+v", record)
				}
			}
			filename, trust := testKey(t)
			key, err := os.ReadFile(filename)
			if err != nil {
				t.Fatal(err)
			}
			signature, err := sign(&root, spec, key)
			if err != nil {
				t.Fatal(err)
			}
			if err := writeRelease(dir, root, signature); err != nil {
				t.Fatal(err)
			}
			if _, err := Verify(result.ReleaseRootPath, trust); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A new package is unknown to VirusTotal, so bundle has to wait for the scan of
// its own upload, or the signed release would say "not scanned".
func TestUploadedPackageIsReleasedWithItsScan(t *testing.T) {
	uploaded := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sha, lookup := strings.CutPrefix(r.URL.Path, "/api/v3/files/")
		switch {
		case r.Method == http.MethodPost:
			uploaded++
			fmt.Fprint(w, `{"data":{"id":"analysis"}}`)
		case r.URL.Path == "/api/v3/analyses/analysis":
			fmt.Fprint(w, `{"data":{"attributes":{"status":"completed"}}}`)
		case lookup && uploaded > 0:
			fmt.Fprintf(w, `{"data":{"id":%q,"attributes":{"sha256":%q,"last_analysis_date":1798502400,"last_analysis_stats":{"undetected":2,"malicious":1,"timeout":1},"last_analysis_results":{
				"A":{"engine_name":"A","category":"undetected"},"B":{"engine_name":"B","category":"undetected"},
				"C":{"engine_name":"C","category":"malicious","result":"Trojan"},"D":{"engine_name":"D","category":"timeout"}}}}}`, sha, sha)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	spec, _ := releaseFixture(t)
	spec.Artifacts = spec.Artifacts[:1]
	result, err := Build(spec, BundleOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(result.ReleaseRootPath)
	root, err := Inspect(dir)
	if err != nil {
		t.Fatal(err)
	}
	status, err := collectVT(t.Context(), &root, dir, "if-available", credentials.Secret("key"), vt.Client{BaseURL: server.URL, PollInterval: time.Millisecond})
	if err != nil || status != "completed" || uploaded != 1 {
		t.Fatalf("status %s, %d uploads, %v", status, uploaded, err)
	}
	if _, err := verifyAssets(root, dir); err != nil {
		t.Fatal(err)
	}
	report, err := SignedScan(root, root.Artifacts[0], func(name string, _ int64) ([]byte, error) { return os.ReadFile(filepath.Join(dir, name)) })
	if err != nil || report == nil || !strings.HasPrefix(report.Summary(), "VirusTotal: 1 of 3 engines flags this package (scanned 2026-12-29) ") {
		t.Fatalf("signed scan %+v, %v", report, err)
	}
}

func TestDeclaredExecutableModeSurvivesInstallation(t *testing.T) {
	spec, _ := releaseFixture(t)
	spec.Artifacts[0].Executables = []string{"payload.txt"}
	result, err := Build(spec, BundleOptions{})
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Dir(result.ReleaseRootPath)
	root, err := Inspect(output)
	if err != nil {
		t.Fatal(err)
	}
	alpha := root.Artifacts[0]
	verified, err := install.VerifyArchive(filepath.Join(output, alpha.Asset), alpha)
	if err != nil {
		t.Fatal(err)
	}
	target, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := install.Apply(context.Background(), verified, install.Target{Root: target}, install.ConfigValues{}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(target, "plugins", "alpha.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0111 != 0111 {
		t.Fatalf("installed executable has mode %o", info.Mode().Perm())
	}
}
