package compatibility

import (
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

func TestBuildOrdering(t *testing.T) {
	for _, pair := range [][2]string{{"0.7.21-B9999", "0.7.22-B0000"}, {"0.7.21-B99", "0.7.21-B100"}, {"0.9.9-B1199", "1.0.0-B1"}} {
		a, err := ParseBuild(pair[0])
		if err != nil {
			t.Fatal(err)
		}
		b, err := ParseBuild(pair[1])
		if err != nil {
			t.Fatal(err)
		}
		if Compare(a, b) != -1 || Compare(b, a) != 1 || Compare(a, a) != 0 {
			t.Errorf("ordering %s, %s", a, b)
		}
	}
	if _, err := ParseBuild("0.7.21-1199"); err == nil {
		t.Fatal("accepted malformed build")
	}
}

func policyFixture() manifest.PackageManifest {
	return manifest.PackageManifest{
		Version:      "1.3.2",
		Engine:       manifest.Engine{Game: "MotorTown", Loader: "ue4ss", LoaderVersion: "4.0.0", Platforms: []string{"linux-wine-x86_64", "windows-x86_64"}},
		TestedBuilds: []string{"0.7.21-B1194"},
		Compatibility: []manifest.BuildRange{
			{MinBuild: "0.7.21-B1100", MaxBuild: "0.7.21-B1199", Status: "supported"},
			{MinBuild: "0.7.22-B0000", MaxBuild: "0.7.22-B9999", Status: "untested"},
		},
		KnownIncompatible: []manifest.BuildRange{{MinBuild: "0.7.20-B0000", MaxBuild: "0.7.20-B9999"}},
	}
}

func targetFixture(build string) manifest.Target {
	return manifest.Target{Game: "MotorTown", GameBuild: build, Loader: "ue4ss", LoaderVersion: "4.0.0", Platform: "linux-wine-x86_64"}
}

func TestEvaluateCompatibilityAndStrict(t *testing.T) {
	m := policyFixture()
	for _, tc := range []struct{ build, status string }{
		{"0.7.21-B1194", Tested}, {"0.7.21-B1199", Supported}, {"0.7.22-B0", Untested}, {"0.7.20-B1", Incompatible}, {"", Unknown}, {"0.8.0-B1", Unknown},
	} {
		r := Evaluate(m, targetFixture(tc.build))
		warning := tc.status != Tested && tc.status != Supported
		if r.Status != tc.status || r.Warn != warning || r.Check(false) != nil || (r.Check(true) != nil) != warning || len(r.ContractSHA256) != 64 {
			t.Errorf("build %q: %+v", tc.build, r)
		}
	}
	target := targetFixture("0.7.21-B1194")
	target.Platform = "unsupported"
	if r := Evaluate(m, target); r.Status != Incompatible {
		t.Errorf("platform: %+v", r)
	}
	target.Platform = ""
	if r := Evaluate(m, target); r.Status != Unknown {
		t.Errorf("missing platform: %+v", r)
	}
}

func TestSelectLatestCompatible(t *testing.T) {
	older := policyFixture()
	older.Version = "1.0.0"
	newestTested := policyFixture()
	newestTested.Version = "1.1.0"
	supported := policyFixture()
	supported.TestedBuilds = nil
	supported.Version = "1.2.0"
	untested := policyFixture()
	untested.TestedBuilds = nil
	untested.Compatibility[0].Status = Untested
	untested.Version = "1.3.0"
	releases := []PackageVersion{{Manifest: older}, {Manifest: newestTested}, {Manifest: supported}, {Manifest: untested}}
	target := targetFixture("0.7.21-B1194")
	for i, want := range []string{"1.1.0", "1.1.0", "1.2.0", "1.3.0"} {
		selected, err := SelectLatestCompatible(releases[i:], target)
		if err != nil || selected.Version != want {
			t.Fatalf("offset %d: want %s, got %+v: %v", i, want, selected, err)
		}
	}
	if _, err := SelectLatestCompatible(releases, targetFixture("0.7.20-B1")); err == nil {
		t.Fatal("selected known-incompatible release")
	}
	if _, err := SelectLatestCompatible(releases, targetFixture("0.8.0-B1")); err == nil {
		t.Fatal("selected a release outside declared ranges")
	}

	target.GameBuild = ""
	if selected, err := SelectLatestCompatible(releases, target); err != nil || selected.Version != "1.3.0" || !Evaluate(selected.Manifest, target).Warn {
		t.Fatalf("unknown build fallback: %+v %v", selected, err)
	}
}

func TestCompareContract(t *testing.T) {
	previous := policyFixture()
	candidate := policyFixture()
	candidate.Version = "1.3.3"
	candidate.TestedBuilds = append(candidate.TestedBuilds, "0.7.21-B1195")
	candidate.Engine.Platforms[0], candidate.Engine.Platforms[1] = candidate.Engine.Platforms[1], candidate.Engine.Platforms[0]
	candidate.Compatibility[1].MinBuild = "0.7.22-B0"
	change, err := CompareContract(previous, candidate)
	if err != nil || change.PreviousSHA256 != change.CandidateSHA256 || len(change.ChangedFields) > 0 {
		t.Fatalf("evidence-only change: %+v %v", change, err)
	}
	candidate.Compatibility[0].MaxBuild = "0.7.21-B1200"
	change, err = CompareContract(previous, candidate)
	if err == nil || !strings.Contains(err.Error(), "2.0.0") || change.RequiredVersion != "2.0.0" || len(change.ChangedFields) != 1 || change.ChangedFields[0] != "supportedRanges" {
		t.Fatalf("insufficient bump: %+v %v", change, err)
	}
	candidate.Version = "2.0.0"
	if _, err = CompareContract(previous, candidate); err != nil {
		t.Fatal(err)
	}
	previous.Version, candidate.Version = "0.4.1", "0.5.0"
	if change, err = CompareContract(previous, candidate); err != nil || change.RequiredVersion != "0.5.0" {
		t.Fatalf("pre-1.0 bump: %+v %v", change, err)
	}
}

func TestExactEvidenceOutsideSupportedRangeChangesContract(t *testing.T) {
	previous := policyFixture()
	for _, build := range []string{"0.7.21-B1200", "0.7.22-B1"} {
		candidate := policyFixture()
		candidate.Version = "1.3.3"
		candidate.TestedBuilds = append(candidate.TestedBuilds, build)
		change, err := CompareContract(previous, candidate)
		if err == nil || change.RequiredVersion != "2.0.0" {
			t.Fatalf("new support for %s did not require a compatibility bump: %+v %v", build, change, err)
		}
	}
}

func TestModLoaderRangeContractAndPrerelease(t *testing.T) {
	previous := policyFixture()
	previous.Version = "1.4.0"
	previous.Engine.ModLoader = "1.x"
	target := targetFixture("0.7.21-B1194")
	target.ModLoaderVersion = "1.5.0"
	if got := Evaluate(previous, target); got.Status == Incompatible || got.Reason == "target mod loader version is unavailable, package requires 1.x" {
		t.Fatalf("matching target: %+v", got)
	}
	target.ModLoaderVersion = "2.0.0"
	if got := Evaluate(previous, target); got.Status != Incompatible {
		t.Fatalf("outside range: %+v", got)
	}
	target.ModLoaderVersion = ""
	if got := Evaluate(previous, target); got.Status != Unknown {
		t.Fatalf("missing target: %+v", got)
	}
	candidate := previous
	candidate.Engine.ModLoader = ">=1.0.0 <3.0.0"
	candidate.Version = "1.5.0-rc.1"
	if _, err := CompareContract(previous, candidate); err != nil {
		t.Fatalf("expansion RC: %v", err)
	}
	candidate.Engine.ModLoader = ">=1.4.0 <2.0.0"
	if _, err := CompareContract(previous, candidate); err == nil {
		t.Fatal("narrowing accepted without major bump")
	}
	candidate.Version = "2.0.0-rc.1"
	if _, err := CompareContract(previous, candidate); err != nil {
		t.Fatalf("major RC: %v", err)
	}
}

func TestLatestCompatibleExcludesPrereleases(t *testing.T) {
	stable := policyFixture()
	prerelease := stable
	prerelease.Version = "2.0.0-rc.1"
	got, err := SelectLatestCompatible([]PackageVersion{{Version: prerelease.Version, Manifest: prerelease}, {Version: stable.Version, Manifest: stable}}, targetFixture("0.7.21-B1194"))
	if err != nil || got.Version != stable.Version {
		t.Fatalf("got %q, %v", got.Version, err)
	}
}
