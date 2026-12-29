package compatibility

import (
	"strings"
	"testing"

	"github.com/rafal-zelek/motortown-mod-federation/internal/manifest"
)

func TestClientEXE(t *testing.T) {
	listed, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	pkg := manifest.PackageManifest{
		Version: "1.0.0", Engine: manifest.Engine{Game: "MotorTown"}, Targets: []string{"client"},
		TestedBuilds: []string{"0.7.21-B1194"}, TestedClientEXEs: []string{listed},
	}
	withoutList := pkg
	withoutList.TestedClientEXEs = nil
	for name, test := range map[string]struct {
		pkg               manifest.PackageManifest
		kind, build, hash string
		status, reason    string
	}{
		"listed":                      {pkg, "client", "", listed, Tested, listed},
		"not listed":                  {pkg, "client", "", other, Unknown, other},
		"EXE outranks declared build": {pkg, "client", "0.7.21-B1194", other, Unknown, other},
		"no list, tested build":       {withoutList, "client", "0.7.21-B1194", other, Tested, "exact tested build"},
		"no list, no build":           {withoutList, "client", "", other, Unknown, other},
		"other target":                {pkg, "", "0.7.21-B1194", "", Incompatible, `for target "client"`},
	} {
		t.Run(name, func(t *testing.T) {
			got := Evaluate(test.pkg, manifest.Target{Type: test.kind, Game: "MotorTown", GameBuild: test.build, ClientEXESHA256: test.hash})
			if got.Status != test.status || !strings.Contains(got.Reason, test.reason) {
				t.Fatalf("%s: %s", got.Status, got.Reason)
			}
			if got.EligibleForLatestCompatible() != (test.status != Incompatible) {
				t.Fatal("wrong eligibility for latest-compatible")
			}
		})
	}
}

func TestTargetsAreInTheContract(t *testing.T) {
	old := manifest.PackageManifest{Version: "1.0.0", Engine: manifest.Engine{Game: "MotorTown"}}
	hash := func(pkg manifest.PackageManifest) string {
		t.Helper()
		value, err := ContractSHA256(pkg)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	stated := old
	stated.Targets = []string{"dedicated"}
	if hash(old) != hash(stated) || hash(old) != "77aa1f6f91c4654bc217465c9ac4f52ba3d682e66baba3f7a503ad9f788b073a" {
		t.Fatalf("a package without targets changed its contract: %s, %s", hash(old), hash(stated))
	}
	client := stated
	client.Targets = []string{"dedicated", "client"}
	change, err := CompareContract(old, client)
	if err == nil || strings.Join(change.ChangedFields, ",") != "targets" || change.RequiredVersion != "2.0.0" {
		t.Fatalf("%+v, %v", change, err)
	}
	more := client
	more.TestedClientEXEs = []string{strings.Repeat("a", 64)}
	if change, _ := CompareContract(client, more); strings.Join(change.ChangedFields, ",") != "clientExes" {
		t.Fatalf("%+v", change)
	}
}
