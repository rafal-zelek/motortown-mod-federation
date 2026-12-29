package manifest

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestTemplateSchemas(t *testing.T) {
	if _, err := ParseProject([]byte(fixture(t, "motortown.toml"))); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseLock([]byte(fixture(t, "motortown.lock"))); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mod.toml", "memory-bridge.mod.toml"} {
		pkg, err := ParsePackage([]byte(fixture(t, name)))
		if err != nil {
			t.Fatal(err)
		}
		first, err := CanonicalPackage(pkg)
		if err != nil {
			t.Fatal(err)
		}
		copy, err := ParsePackage(first)
		if err != nil {
			t.Fatal(err)
		}
		second, err := CanonicalPackage(copy)
		if err != nil || !bytes.Equal(first, second) {
			t.Fatalf("package round trip: %v", err)
		}
	}
	root, err := ParseRelease([]byte(fixture(t, "release-manifest.json")))
	if err != nil {
		t.Fatal(err)
	}
	first, err := CanonicalRelease(root)
	if err != nil {
		t.Fatal(err)
	}
	copy, err := ParseRelease(first)
	if err != nil {
		t.Fatal(err)
	}
	second, err := CanonicalRelease(copy)
	if err != nil || !bytes.Equal(first, second) {
		t.Fatalf("release round trip: %v", err)
	}
}

func TestSchemaRejectsInvalidFields(t *testing.T) {
	parseProject := func(b []byte) error { _, err := ParseProject(b); return err }
	parsePackage := func(b []byte) error { _, err := ParsePackage(b); return err }
	parseRelease := func(b []byte) error { _, err := ParseRelease(b); return err }
	parseLock := func(b []byte) error { _, err := ParseLock(b); return err }
	for _, tc := range []struct {
		name, file, before, after, field string
		parse                            func([]byte) error
	}{
		{"range", "motortown.toml", `version = "1.3.2"`, `version = "^1.3.2"`, "version", parseProject},
		{"selector", "motortown.toml", `version = "1.3.2"`, `version = "latest-compatible"`, "version", parseProject},
		{"wildcard", "motortown.toml", `version = "1.3.2"`, `version = "1.3.*"`, "version", parseProject},
		{"url", "motortown.toml", `rafal-zelek/motortown-companion"`, `https://attacker.example/name/repo"`, "repository", parseProject},
		{"feature-type", "motortown.toml", `resume = true`, `resume = "true"`, "resume", parseProject},
		{"unknown-toml", "motortown.toml", `restart_policy = "report"`, `restart_policcy = "report"`, "restart_policcy", parseProject},
		{"plaintext-secret", "motortown.toml", `file:/run/secrets/motortown-api-key`, `plaintext`, "secrets", parseProject},
		{"missing-id", "mod.toml", `id = "rafal.production-export"`, "", "id", parsePackage},
		{"build-syntax", "mod.toml", `0.7.21-B1100`, `0.7.21-beta`, "min_build", parsePackage},
		{"range-order", "mod.toml", `0.7.21-B1100`, `0.7.21-B1300`, "max_build", parsePackage},
		{"unsafe-mapping", "mod.toml", `source = "Win64"`, `source = "../Win64"`, "source", parsePackage},
		{"unknown-json", "release-manifest.json", `"schema": 1`, `"schema": 1, "other": true`, "other", parseRelease},
		{"duplicate-json", "release-manifest.json", `"schema": 1`, `"schema": 1, "schema": 1`, "schema", parseRelease},
		{"mis-cased-json", "release-manifest.json", `"packageId"`, `"PackageId"`, "packageId", parseRelease},
		{"lock-url", "motortown.lock", `https://github.com/`, `http://github.com/`, "url", parseLock},
		{"lock-separate-asset", "motortown.lock", `mtmod-federation.zip`, `MTMemoryBridge-0.4.1.zip`, "url", parseLock},
		{"lock-repository-id", "motortown.lock", `source_repository_id = "1508953090"`, "", "source_repository_id", parseLock},
		{"lock-signer-branch", "motortown.lock", `@refs/tags/v0.1.0"`, `@refs/heads/main"`, "signer_workflow", parseLock},
		{"lock-signer-digest", "motortown.lock", `signer_digest = "f0`, `signer_digest = "g0`, "signer_digest", parseLock},
		{"old-lock-key", "motortown.lock", `size = 1024`, "size = 1024\nsignature_key = \"key\"", "without --locked", parseLock},
		{"old-lock-policy", "motortown.lock", `lockfile_version = 1`, "lockfile_version = 1\ntrust_policy_revision = 1", "without --locked", parseLock},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := strings.Replace(fixture(t, tc.file), tc.before, tc.after, 1)
			err := tc.parse([]byte(data))
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.field)) {
				t.Fatalf("want field %q error, got %v", tc.field, err)
			}
		})
	}
}

func TestProjectWithoutDefaultSourceRoundTrip(t *testing.T) {
	project := Project{Schema: "motortown/v1", Project: ProjectInfo{Name: "project"}, Target: Target{Game: "MotorTown"}, Dependencies: map[string]Dependency{"example.mod": {Version: "1.0.0", Source: "github:owner/repo"}}}
	data, err := toml.Marshal(project)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseProject(data); err != nil {
		t.Fatalf("%v\n%s", err, data)
	}
}

func TestCanonicalReleaseRejectsInexactJSONIntegers(t *testing.T) {
	root, err := ParseRelease([]byte(fixture(t, "release-manifest.json")))
	if err != nil {
		t.Fatal(err)
	}
	root.Artifacts[0].ArchiveSize = 9007199254740993
	if _, err := CanonicalRelease(root); err == nil || !strings.Contains(err.Error(), "size") {
		t.Fatalf("expected oversize error, got %v", err)
	}
}
